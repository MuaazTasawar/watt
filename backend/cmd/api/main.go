// Command api runs the Watt cloud API server.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // embed IANA zones so time.LoadLocation works on Windows/scratch images

	"github.com/go-chi/chi/v5"

	"github.com/MuaazTasawar/watt/backend/internal/auth"
	"github.com/MuaazTasawar/watt/backend/internal/config"
	"github.com/MuaazTasawar/watt/backend/internal/db"
	"github.com/MuaazTasawar/watt/backend/internal/forecast"
	"github.com/MuaazTasawar/watt/backend/internal/home"
	"github.com/MuaazTasawar/watt/backend/internal/httpx"
	"github.com/MuaazTasawar/watt/backend/internal/metrics"
	"github.com/MuaazTasawar/watt/backend/internal/mqttx"
	"github.com/MuaazTasawar/watt/backend/internal/outage"
	"github.com/MuaazTasawar/watt/backend/internal/plan"
	"github.com/MuaazTasawar/watt/backend/internal/scheduler"
	"github.com/MuaazTasawar/watt/backend/internal/secretbox"
	"github.com/MuaazTasawar/watt/backend/internal/telemetry"
	"github.com/MuaazTasawar/watt/backend/internal/weather"
	"github.com/MuaazTasawar/watt/backend/migrations"
)

func main() {
	if err := run(); err != nil {
		slog.Error("api exited with error", "err", err)
		os.Exit(1)
	}
}

func run() error {
	if err := config.LoadDotEnv(); err != nil {
		return err
	}
	cfg, err := config.LoadAPI()
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Connect(ctx, cfg.DatabaseURL, logger)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool, migrations.FS, logger); err != nil {
		return err
	}

	// Persistent session: telemetry published while the API restarts (deploys,
	// crashes) is queued by the broker and delivered when it comes back.
	mq, err := mqttx.Connect(ctx, cfg.MQTT, mqttx.Options{
		ClientID:          apiClientID(),
		PersistentSession: true,
	}, logger)
	if err != nil {
		return err
	}
	defer mq.Close()

	// --- Domain services ---
	tokens := auth.NewTokens(cfg.JWTSecret, cfg.JWTTTL)
	authHandler := auth.NewHandler(auth.NewStore(pool), tokens)
	box, err := secretbox.New(cfg.SecretsKey)
	if err != nil {
		return err
	}
	homeStore := home.NewStore(pool, box)
	if n, err := homeStore.SealPlaintextSecrets(ctx); err != nil {
		return fmt.Errorf("encrypt stored device secrets: %w", err)
	} else if n > 0 {
		logger.Info("encrypted device secrets that were stored in plain text", "count", n)
	}
	homeHandler := home.NewHandler(homeStore)

	telemetryStore := telemetry.NewStore(pool)
	hub := telemetry.NewHub()
	ingestor := telemetry.NewIngestor(telemetryStore, homeStore, hub, logger)

	outageStore := outage.NewStore(pool)
	detector := outage.NewDetector(outageStore, logger)
	if err := detector.Restore(ctx); err != nil {
		return err
	}
	ingestor.OnSamples(detector.Observe)
	outageSvc := outage.NewService(outageStore, detector)
	outageHandler := outage.NewHandler(outageSvc, outageStore)

	if err := ingestor.Start(ctx, mq, 4); err != nil {
		return err
	}
	telemetryHandler := telemetry.NewHandler(telemetryStore, hub)

	forecastStore := forecast.NewStore(pool)
	forecastSvc := forecast.NewService(homeStore, telemetryStore, weather.NewClient(cfg.OpenMeteoURL), forecastStore, logger)
	forecastHandler := forecast.NewHandler(forecastSvc, forecastStore)

	planStore := plan.NewStore(pool)
	planSvc := plan.NewService(homeStore, planStore, forecastStore, forecastSvc, outageSvc, telemetryStore, mq, logger)
	if err := planSvc.StartAcks(ctx); err != nil {
		return err
	}
	planHandler := plan.NewHandler(planSvc, planStore)

	// --- Background jobs ---
	jobs := scheduler.New(pool, logger)
	jobs.Every(ctx, "forecasts", 15*time.Second, time.Hour, 10*time.Minute, forecastSvc.RunAll)
	jobs.Every(ctx, "autopilot", 30*time.Second, plan.AutopilotPeriod(), 10*time.Minute, planSvc.RunAutopilot)

	// --- Metrics: a separate listener, so they are never public by accident ---
	metrics.RegisterDependencies(pool, mq.Connected, ingestor.Queued)
	if cfg.MetricsAddr != "" {
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", metrics.Handler())
		go func() {
			if err := httpx.Serve(ctx, cfg.MetricsAddr, mux, logger.With("listener", "metrics")); err != nil {
				logger.Error("metrics listener stopped", "err", err)
			}
		}()
	}

	// --- HTTP ---
	r := httpx.NewRouter(logger, cfg.TrustProxy)

	// Liveness: the process is up.
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	// Readiness: dependencies are reachable.
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		pingCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := pool.Ping(pingCtx); err != nil {
			httpx.Error(w, http.StatusServiceUnavailable, "database unavailable")
			return
		}
		if !mq.Connected() {
			httpx.Error(w, http.StatusServiceUnavailable, "mqtt broker unavailable")
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})

	r.Route("/api/v1", func(api chi.Router) {
		api.Mount("/auth", authHandler.Routes())

		api.Group(func(p chi.Router) {
			p.Use(auth.Require(tokens))
			p.Get("/me", authHandler.Me)
			p.Mount("/homes", homeHandler.Routes(
				telemetryHandler.Mount, forecastHandler.Mount, outageHandler.Mount, planHandler.Mount))
		})
	})

	return httpx.Serve(ctx, cfg.HTTPAddr, r, logger)
}

// apiClientID must be stable across restarts so the broker can resume the
// persistent session, and unique per replica (two clients with one ID keep
// kicking each other off). WATT_MQTT_CLIENT_ID overrides the hostname-based
// default, e.g. for a fixed replica name in Kubernetes StatefulSets.
func apiClientID() string {
	if id := os.Getenv("WATT_MQTT_CLIENT_ID"); id != "" {
		return id
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		b := make([]byte, 4)
		_, _ = rand.Read(b)
		host = hex.EncodeToString(b)
	}
	return "watt-api-" + host
}
