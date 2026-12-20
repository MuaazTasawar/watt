package plan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/MuaazTasawar/watt/backend/internal/forecast"
	"github.com/MuaazTasawar/watt/backend/internal/home"
	"github.com/MuaazTasawar/watt/backend/internal/metrics"
	"github.com/MuaazTasawar/watt/backend/internal/mqttx"
	"github.com/MuaazTasawar/watt/backend/internal/optimizer"
	"github.com/MuaazTasawar/watt/backend/internal/outage"
	"github.com/MuaazTasawar/watt/backend/internal/telemetry"
)

const (
	forecastMaxAge  = 90 * time.Minute
	defaultPOutage  = 0.12 // used only if the outage service is unavailable
	defaultSoC      = 50.0
	commandGrace    = 15 * time.Minute // validity beyond the end of the hour
	minForcePowerW  = 100.0
	planRetention   = 7 * 24 * time.Hour
	autopilotPeriod = 15 * time.Minute
)

// Dependencies (interfaces keep the service testable and decoupled).
type (
	HomeSource interface {
		Get(ctx context.Context, id string) (*home.Home, error)
		DeviceSecret(ctx context.Context, id string) ([]byte, error)
	}
	ForecastSource interface {
		Latest(ctx context.Context, homeID string) (*forecast.Forecast, error)
	}
	Forecaster interface {
		Generate(ctx context.Context, h *home.Home) (*forecast.Forecast, error)
	}
	OutageSource interface {
		Outlook(ctx context.Context, homeID string, loc *time.Location, horizon int) (*outage.Outlook, error)
	}
	TelemetrySource interface {
		Latest(ctx context.Context, homeID string) (*telemetry.Sample, error)
		HourlyEnergy(ctx context.Context, homeID string, from, to time.Time) ([]telemetry.HourEnergy, error)
	}
)

// Service builds plans and controls homes.
type Service struct {
	homes      HomeSource
	store      *Store
	forecasts  ForecastSource
	forecaster Forecaster
	outages    OutageSource
	telemetry  TelemetrySource
	mq         *mqttx.Client
	logger     *slog.Logger

	mu    sync.Mutex
	locks map[string]*sync.Mutex // one plan run per home at a time
}

func NewService(homes HomeSource, store *Store, forecasts ForecastSource, forecaster Forecaster,
	outages OutageSource, tel TelemetrySource, mq *mqttx.Client, logger *slog.Logger) *Service {
	return &Service{
		homes: homes, store: store, forecasts: forecasts, forecaster: forecaster, outages: outages,
		telemetry: tel, mq: mq, logger: logger.With("component", "plan"), locks: map[string]*sync.Mutex{},
	}
}

func (s *Service) homeLock(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.locks[id]
	if !ok {
		l = &sync.Mutex{}
		s.locks[id] = l
	}
	return l
}

// Run builds and stores a fresh plan. With dispatch=true and autopilot on,
// the current hour's action is sent to the edge agent.
func (s *Service) Run(ctx context.Context, h *home.Home, dispatch bool) (*Plan, *CommandRecord, error) {
	lock := s.homeLock(h.ID)
	lock.Lock()
	defer lock.Unlock()

	settings, err := s.store.Settings(ctx, h.ID)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	p := &Plan{HomeID: h.ID, CreatedAt: now, HorizonStart: now.Truncate(time.Hour), Currency: Currency, Notes: []string{}}

	if !h.HasBattery() {
		p.Notes = append(p.Notes, "This home has no battery, so there is nothing to schedule.")
		p.Steps = []optimizer.Step{}
		if err := s.store.SavePlan(ctx, p); err != nil {
			return nil, nil, err
		}
		return p, nil, nil
	}

	fc, note, err := s.forecast(ctx, h)
	if err != nil {
		return nil, nil, err
	}
	if note != "" {
		p.Notes = append(p.Notes, note)
	}

	pOutage := map[int64]float64{}
	if ol, err := s.outages.Outlook(ctx, h.ID, h.Location(), 48); err != nil {
		s.logger.Warn("outage outlook unavailable", "home_id", h.ID, "err", err)
		p.Notes = append(p.Notes, "Outage forecast unavailable; assuming a typical outage rate.")
	} else {
		for _, sl := range ol.Slots {
			pOutage[sl.Start.Unix()] = sl.POutage
		}
	}

	p.InitialSoC = defaultSoC
	if latest, err := s.telemetry.Latest(ctx, h.ID); err == nil && now.Sub(latest.TS) < 10*time.Minute {
		p.InitialSoC = latest.BatterySoC
	} else {
		p.Notes = append(p.Notes, "No live battery reading; assuming 50% state of charge.")
	}

	loc := h.Location()
	var slots []optimizer.Slot
	for _, fs := range fc.Slots {
		end := fs.Start.Add(time.Hour)
		if !end.After(now) {
			continue
		}
		hours := end.Sub(maxTime(fs.Start, now)).Hours()
		if hours < 0.05 {
			continue
		}
		p0, ok := pOutage[fs.Start.Unix()]
		if !ok {
			p0 = defaultPOutage
		}
		slots = append(slots, optimizer.Slot{
			Start:       fs.Start,
			Hours:       hours,
			PVKWh:       fs.PVW / 1000 * hours,
			LoadKWh:     fs.LoadW / 1000 * hours,
			ImportPrice: settings.ImportPrice(fs.Start.In(loc)),
			ExportPrice: settings.Export,
			POutage:     p0,
		})
	}
	if len(slots) == 0 {
		return nil, nil, errors.New("forecast does not cover the coming hours")
	}

	res, err := optimizer.Optimize(optimizer.Input{
		Battery: optimizer.Battery{
			CapacityKWh:    h.BatteryKWh,
			MinSoCPct:      h.BatteryMinSoC,
			MaxChargeKW:    h.BatteryMaxChargeKW,
			MaxDischargeKW: h.BatteryMaxDischargeKW,
			RoundTripEff:   h.BatteryRoundTripEff,
			InitialSoCPct:  math.Max(0, math.Min(100, p.InitialSoC)),
		},
		Slots: slots,
		Costs: optimizer.Costs{OutageCostPerKWh: settings.OutageCostRate, WearPerKWh: settings.BatteryWearRate},
	})
	if err != nil {
		return nil, nil, fmt.Errorf("optimize: %w", err)
	}
	p.Steps, p.ExpectedCost, p.BaselineCost, p.Savings = res.Steps, res.ExpectedCost, res.BaselineCost, res.Savings
	if err := s.store.SavePlan(ctx, p); err != nil {
		return nil, nil, err
	}
	s.logger.Info("plan created", "home_id", h.ID, "plan_id", p.ID, "steps", len(p.Steps),
		"first_action", p.Steps[0].Action, "expected_savings", p.Savings)

	if !dispatch || !settings.Autopilot {
		return p, nil, nil
	}
	cmd := s.commandFor(h, p, now)
	rec, err := s.Dispatch(ctx, &p.ID, cmd)
	return p, rec, err
}

// forecast returns a recent forecast, generating one if needed. A stale
// forecast is used (with a note) rather than failing when generation fails.
func (s *Service) forecast(ctx context.Context, h *home.Home) (*forecast.Forecast, string, error) {
	latest, err := s.forecasts.Latest(ctx, h.ID)
	if err == nil && time.Since(latest.GeneratedAt) < forecastMaxAge {
		return latest, "", nil
	}
	fresh, genErr := s.forecaster.Generate(ctx, h)
	if genErr == nil {
		return fresh, "", nil
	}
	if latest != nil {
		return latest, "Using an older forecast because a new one could not be generated.", nil
	}
	return nil, "", fmt.Errorf("no forecast available: %w", genErr)
}

// commandFor turns the plan's first step into an inverter command.
func (s *Service) commandFor(h *home.Home, p *Plan, now time.Time) mqttx.Command {
	st := p.Steps[0]
	c := mqttx.Command{
		ID:        uuid.NewString(),
		HomeID:    h.ID,
		Mode:      mqttx.ModeSelfUse,
		MinSoC:    math.Max(10, math.Min(90, h.BatteryMinSoC)),
		IssuedAt:  now,
		ExpiresAt: st.Start.Add(time.Hour + commandGrace),
		Reason:    explain(p, h.Location()),
	}
	switch st.Action {
	case optimizer.ActionCharge:
		if w := st.BatteryACKW * 1000; w >= minForcePowerW {
			c.Mode, c.PowerW = mqttx.ModeForceCharge, math.Round(w)
		}
	case optimizer.ActionDischarge:
		if w := -st.BatteryACKW * 1000; w >= minForcePowerW {
			c.Mode, c.PowerW = mqttx.ModeForceDischarge, math.Round(w)
		}
	case optimizer.ActionHold:
		c.Mode = mqttx.ModeIdle
	}
	return c
}

// explain gives a short human reason for the current action.
func explain(p *Plan, loc *time.Location) string {
	st := p.Steps[0]
	var nextOutage, nextPeak *optimizer.Step
	for i := 1; i < len(p.Steps) && i < 24; i++ {
		s := &p.Steps[i]
		if nextOutage == nil && s.POutage >= 0.4 {
			nextOutage = s
		}
		if nextPeak == nil && s.ImportPrice > st.ImportPrice {
			nextPeak = s
		}
	}
	at := func(s *optimizer.Step) string { return s.Start.In(loc).Format("15:04") }
	switch st.Action {
	case optimizer.ActionCharge:
		if nextOutage != nil {
			return fmt.Sprintf("Charging to %.0f%% ahead of a likely outage around %s.", st.SoCEndPct, at(nextOutage))
		}
		if nextPeak != nil {
			return fmt.Sprintf("Charging at the cheaper rate before the %s peak.", at(nextPeak))
		}
		return "Charging while energy is cheap."
	case optimizer.ActionHold:
		if nextOutage != nil {
			return fmt.Sprintf("Holding battery charge for a likely outage around %s.", at(nextOutage))
		}
		if nextPeak != nil {
			return fmt.Sprintf("Saving battery for the %s peak rate.", at(nextPeak))
		}
		return "Holding battery charge for later."
	case optimizer.ActionDischarge:
		return "Discharging during the expensive peak."
	default:
		return "Normal self-use: solar first, battery covers the rest."
	}
}

// Dispatch records a command and publishes it, signed, to the edge agent.
func (s *Service) Dispatch(ctx context.Context, planID *int64, c mqttx.Command) (*CommandRecord, error) {
	if err := s.store.InsertCommand(ctx, planID, c); err != nil {
		return nil, err
	}
	rec := &CommandRecord{ID: c.ID, PlanID: planID, Mode: c.Mode, PowerW: c.PowerW, MinSoC: c.MinSoC,
		IssuedAt: c.IssuedAt, ExpiresAt: c.ExpiresAt, Status: "sent"}

	secret, err := s.homes.DeviceSecret(ctx, c.HomeID)
	if err == nil {
		var payload []byte
		if payload, err = mqttx.Seal(secret, c); err == nil {
			err = s.mq.Publish(ctx, mqttx.CommandTopic(c.HomeID), 1, false, payload)
		}
	}
	if err != nil {
		_, _ = s.store.SetCommandStatus(ctx, c.ID, c.HomeID, "failed", "publish failed: "+err.Error(), time.Now())
		metrics.Commands.WithLabelValues("failed").Inc()
		rec.Status, rec.StatusReason = "failed", err.Error()
		return rec, fmt.Errorf("dispatch command: %w", err)
	}
	metrics.Commands.WithLabelValues("sent").Inc()
	s.logger.Info("command dispatched", "home_id", c.HomeID, "command_id", c.ID, "mode", c.Mode, "power_w", c.PowerW)
	return rec, nil
}

// ReleaseControl returns the inverter to self-use (autopilot switched off).
func (s *Service) ReleaseControl(ctx context.Context, h *home.Home) (*CommandRecord, error) {
	now := time.Now().UTC()
	return s.Dispatch(ctx, nil, mqttx.Command{
		ID: uuid.NewString(), HomeID: h.ID, Mode: mqttx.ModeSelfUse,
		MinSoC: math.Max(10, math.Min(90, h.BatteryMinSoC)), IssuedAt: now,
		ExpiresAt: now.Add(time.Hour), Reason: "Autopilot turned off.",
	})
}

// StartAcks subscribes to command acknowledgements from all edge agents.
func (s *Service) StartAcks(ctx context.Context) error {
	return s.mq.Subscribe(mqttx.AllAcks, 1, func(topic string, payload []byte) {
		homeID, _, ok := mqttx.ParseHomeTopic(topic)
		if !ok {
			return
		}
		if _, err := uuid.Parse(homeID); err != nil {
			return
		}
		secret, err := s.homes.DeviceSecret(ctx, homeID)
		if err != nil {
			return
		}
		body, err := mqttx.Open(secret, payload)
		if err != nil {
			s.logger.Warn("dropping ack", "home_id", homeID, "err", err)
			return
		}
		var a mqttx.Ack
		if err := json.Unmarshal(body, &a); err != nil || a.HomeID != homeID {
			return
		}
		switch a.Status {
		case mqttx.AckApplied, mqttx.AckRejected, mqttx.AckFailed:
		default:
			return
		}
		updated, err := s.store.SetCommandStatus(ctx, a.CommandID, homeID, a.Status, a.Reason, time.Now().UTC())
		if err != nil {
			s.logger.Error("store ack", "err", err)
			return
		}
		if updated {
			metrics.Commands.WithLabelValues(a.Status).Inc()
			s.logger.Info("command acknowledged", "home_id", homeID, "command_id", a.CommandID,
				"status", a.Status, "reason", a.Reason)
		}
	})
}

// RunAutopilot re-plans and re-dispatches every autopilot home, then expires
// unacknowledged commands and prunes old plans. Runs every 15 minutes, so
// commands (valid to the end of the hour + 15 min) are always renewed in time.
func (s *Service) RunAutopilot(ctx context.Context) error {
	ids, err := s.store.AutopilotHomes(ctx)
	if err != nil {
		return err
	}
	var failed int
	for _, id := range ids {
		h, err := s.homes.Get(ctx, id)
		if err != nil {
			failed++
			continue
		}
		if _, _, err := s.Run(ctx, h, true); err != nil {
			s.logger.Error("autopilot run failed", "home_id", id, "err", err)
			failed++
		}
	}
	if n, err := s.store.ExpireCommands(ctx); err == nil && n > 0 {
		metrics.Commands.WithLabelValues("expired").Add(float64(n))
		s.logger.Warn("commands expired without acknowledgement", "count", n)
	}
	_, _ = s.store.PrunePlans(ctx, time.Now().Add(-planRetention))
	s.logger.Info("autopilot run complete", "homes", len(ids), "failed", failed)
	return nil
}

// AutopilotPeriod is how often RunAutopilot should be scheduled.
func AutopilotPeriod() time.Duration { return autopilotPeriod }

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
