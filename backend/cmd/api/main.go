// Command api runs the Watt cloud API server.
package main

import (
	"context"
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
	"github.com/MuaazTasawar/watt/backend/internal/home"
	"github.com/MuaazTasawar/watt/backend/internal/httpx"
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

	r := httpx.NewRouter(logger)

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
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})

	// --- Domain services ---
	tokens := auth.NewTokens(cfg.JWTSecret, cfg.JWTTTL)
	authHandler := auth.NewHandler(auth.NewStore(pool), tokens)
	homeHandler := home.NewHandler(home.NewStore(pool))

	r.Route("/api/v1", func(api chi.Router) {
		api.Mount("/auth", authHandler.Routes())

		api.Group(func(p chi.Router) {
			p.Use(auth.Require(tokens))
			p.Get("/me", authHandler.Me)
			p.Mount("/homes", homeHandler.Routes())
		})
	})

	return httpx.Serve(ctx, cfg.HTTPAddr, r, logger)
}
