package forecast

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/MuaazTasawar/watt/backend/internal/home"
	"github.com/MuaazTasawar/watt/backend/internal/telemetry"
	"github.com/MuaazTasawar/watt/backend/internal/weather"
)

const (
	historyDays  = 28
	horizonHours = 48
	retention    = 7 * 24 * time.Hour
)

// Slot is one forecast hour. Power values are mean watts over the hour.
type Slot struct {
	Start      time.Time `json:"start"`
	PVW        float64   `json:"pv_w"`
	PVP10      float64   `json:"pv_p10"`
	PVP90      float64   `json:"pv_p90"`
	LoadW      float64   `json:"load_w"`
	LoadP10    float64   `json:"load_p10"`
	LoadP90    float64   `json:"load_p90"`
	TempC      float64   `json:"temp_c"`
	CloudCover float64   `json:"cloud_cover"`
	GHI        float64   `json:"ghi"`
}

// ModelInfo explains how a forecast was produced.
type ModelInfo struct {
	PVCalibration Calibration `json:"pv_calibration"`
	Load          *LoadModel  `json:"load"`
	WeatherSource string      `json:"weather_source"`
}

// Forecast is a 48-hour solar + load forecast.
type Forecast struct {
	ID           int64     `json:"id"`
	HomeID       string    `json:"home_id"`
	GeneratedAt  time.Time `json:"generated_at"`
	HorizonStart time.Time `json:"horizon_start"`
	Model        ModelInfo `json:"model"`
	Slots        []Slot    `json:"slots"`
}

// HomeSource provides homes.
type HomeSource interface {
	ListAll(ctx context.Context) ([]home.Home, error)
}

// TelemetrySource provides hourly history.
type TelemetrySource interface {
	Range(ctx context.Context, homeID string, from, to time.Time, bucket time.Duration) ([]telemetry.Point, error)
}

// WeatherSource provides hourly weather.
type WeatherSource interface {
	Hourly(ctx context.Context, lat, lon float64, pastDays, forecastDays int) ([]weather.Hour, error)
}

// Service generates and stores forecasts.
type Service struct {
	homes     HomeSource
	telemetry TelemetrySource
	weather   WeatherSource
	store     *Store
	logger    *slog.Logger
}

func NewService(homes HomeSource, tel TelemetrySource, wx WeatherSource, store *Store, logger *slog.Logger) *Service {
	return &Service{homes: homes, telemetry: tel, weather: wx, store: store, logger: logger.With("component", "forecast")}
}

// Generate builds a fresh forecast for h and stores it.
func (s *Service) Generate(ctx context.Context, h *home.Home) (*Forecast, error) {
	hours, err := s.weather.Hourly(ctx, h.Lat, h.Lon, historyDays, 3)
	if err != nil {
		return nil, fmt.Errorf("weather: %w", err)
	}
	now := time.Now().UTC()
	horizonStart := now.Truncate(time.Hour)

	pts, err := s.telemetry.Range(ctx, h.ID, horizonStart.Add(-historyDays*24*time.Hour), horizonStart, time.Hour)
	if err != nil {
		return nil, fmt.Errorf("telemetry history: %w", err)
	}
	actual := make(map[int64]telemetry.Point, len(pts))
	for _, p := range pts {
		actual[hourIndex(p.TS)] = p
	}
	wx := make(map[int64]weather.Hour, len(hours))
	for _, w := range hours {
		wx[hourIndex(w.Start)] = w
	}

	sys := SystemFromHome(h)
	cal := FitCalibration(calibrationPairs(sys, hours, actual, horizonStart))
	loadModel := TrainLoad(loadHistory(pts, wx), h.Location())

	slots := make([]Slot, 0, horizonHours)
	for i := 0; i < horizonHours; i++ {
		t := horizonStart.Add(time.Duration(i) * time.Hour)
		w, ok := wx[hourIndex(t)]
		if !ok {
			continue
		}
		raw, zenith := sys.Estimate(w)
		pv := sys.Clip(raw * cal.Factor(zenith))
		// Uncertainty grows with cloud cover: clear skies are predictable,
		// broken cloud is not.
		rel := 0.08 + 0.35*w.CloudCover/100
		load, loadLo, loadHi := loadModel.Predict(t, w.TempC)
		slots = append(slots, Slot{
			Start:      t,
			PVW:        round1(pv),
			PVP10:      round1(math.Max(0, pv*(1-1.2816*rel))),
			PVP90:      round1(sys.Clip(pv * (1 + 1.2816*rel))),
			LoadW:      round1(load),
			LoadP10:    round1(loadLo),
			LoadP90:    round1(loadHi),
			TempC:      w.TempC,
			CloudCover: w.CloudCover,
			GHI:        w.GHI,
		})
	}
	if len(slots) == 0 {
		return nil, fmt.Errorf("weather data does not cover the forecast horizon")
	}

	f := &Forecast{
		HomeID:       h.ID,
		GeneratedAt:  now,
		HorizonStart: horizonStart,
		Model:        ModelInfo{PVCalibration: cal, Load: loadModel, WeatherSource: "open-meteo"},
		Slots:        slots,
	}
	if err := s.store.Save(ctx, f); err != nil {
		return nil, fmt.Errorf("save forecast: %w", err)
	}
	s.logger.Info("forecast generated", "home_id", h.ID, "slots", len(slots),
		"pv_cal", round3(cal.Global), "load_model", loadModel.Kind, "train_hours", loadModel.TrainHours)
	return f, nil
}

// calibrationPairs pairs modelled and measured PV for past hours, skipping
// hours where measured PV understates what the panels could produce:
// sparse data, night, and likely curtailment (battery full and not exporting).
func calibrationPairs(sys PVSystem, hours []weather.Hour, actual map[int64]telemetry.Point, before time.Time) []CalPair {
	var pairs []CalPair
	for _, w := range hours {
		if !w.Start.Before(before) {
			continue
		}
		p, ok := actual[hourIndex(w.Start)]
		if !ok || p.SampleCount < 3 {
			continue
		}
		model, zenith := sys.Estimate(w)
		if model < 50 {
			continue
		}
		if p.BatterySoC >= 97 && p.GridW > -100 {
			continue // curtailed
		}
		if p.PVW > sys.InverterMaxKW*1000*0.98 {
			continue // clipped by the inverter
		}
		pairs = append(pairs, CalPair{ModelW: model, ActualW: p.PVW, ZenithDeg: zenith})
	}
	return pairs
}

// loadHistory converts hourly telemetry into load observations, dropping
// hours dominated by outages (load there was constrained, not chosen).
func loadHistory(pts []telemetry.Point, wx map[int64]weather.Hour) []LoadObs {
	obs := make([]LoadObs, 0, len(pts))
	for _, p := range pts {
		if p.SampleCount < 3 || p.GridUptime < 0.5 {
			continue
		}
		temp := 25.0
		if w, ok := wx[hourIndex(p.TS)]; ok {
			temp = w.TempC
		}
		obs = append(obs, LoadObs{Start: p.TS.UTC(), LoadW: p.LoadW, TempC: temp})
	}
	return obs
}

// RunAll regenerates forecasts for every home (bounded concurrency) and prunes
// old forecasts. Used by the hourly background job.
func (s *Service) RunAll(ctx context.Context) error {
	homes, err := s.homes.ListAll(ctx)
	if err != nil {
		return err
	}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var mu sync.Mutex
	failed := 0
	for i := range homes {
		h := &homes[i]
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if _, err := s.Generate(ctx, h); err != nil {
				s.logger.Error("forecast failed", "home_id", h.ID, "err", err)
				mu.Lock()
				failed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if n, err := s.store.Prune(ctx, time.Now().Add(-retention)); err == nil && n > 0 {
		s.logger.Info("pruned old forecasts", "deleted", n)
	}
	s.logger.Info("forecast run complete", "homes", len(homes), "failed", failed)
	return nil
}

// Accuracy compares day-ahead forecasts with what actually happened.
type Accuracy struct {
	Days      int          `json:"days"`
	Forecasts int          `json:"forecasts"`
	PV        MetricResult `json:"pv"`
	Load      MetricResult `json:"load"`
}

// MetricResult holds error metrics; NMAE = sum|err| / sum(actual).
type MetricResult struct {
	Hours int     `json:"hours"`
	MAEW  float64 `json:"mae_w"`
	NMAE  float64 `json:"nmae"`
}

// Accuracy evaluates the first 24h of each forecast generated in the last
// `days` days against measured hourly telemetry.
func (s *Service) Accuracy(ctx context.Context, h *home.Home, days int) (*Accuracy, error) {
	now := time.Now().UTC()
	from := now.Add(-time.Duration(days) * 24 * time.Hour)
	fcs, err := s.store.GeneratedBetween(ctx, h.ID, from, now)
	if err != nil {
		return nil, err
	}
	pts, err := s.telemetry.Range(ctx, h.ID, from, now, time.Hour)
	if err != nil {
		return nil, err
	}
	actual := make(map[int64]telemetry.Point, len(pts))
	for _, p := range pts {
		actual[hourIndex(p.TS)] = p
	}

	var pvAbs, pvSum, loadAbs, loadSum float64
	var pvN, loadN int
	for _, f := range fcs {
		for _, sl := range f.Slots {
			if sl.Start.Sub(f.HorizonStart) >= 24*time.Hour || !sl.Start.Add(time.Hour).Before(now) {
				continue
			}
			p, ok := actual[hourIndex(sl.Start)]
			if !ok || p.SampleCount < 3 {
				continue
			}
			pvAbs += math.Abs(sl.PVW - p.PVW)
			pvSum += p.PVW
			pvN++
			if p.GridUptime >= 0.5 {
				loadAbs += math.Abs(sl.LoadW - p.LoadW)
				loadSum += p.LoadW
				loadN++
			}
		}
	}
	return &Accuracy{
		Days:      days,
		Forecasts: len(fcs),
		PV:        metric(pvAbs, pvSum, pvN),
		Load:      metric(loadAbs, loadSum, loadN),
	}, nil
}

func metric(absSum, actualSum float64, n int) MetricResult {
	r := MetricResult{Hours: n}
	if n > 0 {
		r.MAEW = round1(absSum / float64(n))
	}
	if actualSum > 0 {
		r.NMAE = round3(absSum / actualSum)
	}
	return r
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
