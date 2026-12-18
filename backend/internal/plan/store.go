// Package plan turns forecasts and outage predictions into an optimised
// battery schedule, dispatches it to the home's edge agent, and reports the
// money the system saves.
package plan

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MuaazTasawar/watt/backend/internal/mqttx"
	"github.com/MuaazTasawar/watt/backend/internal/optimizer"
)

// ErrNotFound is returned when a home has no plan yet.
var ErrNotFound = errors.New("no plan yet")

// Currency used for all rates and costs.
const Currency = "PKR"

// Settings are a home's tariff and control preferences.
type Settings struct {
	Autopilot bool `json:"autopilot"`
	optimizer.Tariff
	OutageCostRate  float64    `json:"outage_cost_rate"`
	BatteryWearRate float64    `json:"battery_wear_rate"`
	Currency        string     `json:"currency"`
	UpdatedAt       *time.Time `json:"updated_at,omitempty"`
}

// DefaultSettings mirrors the column defaults in migration 006.
func DefaultSettings() Settings {
	return Settings{
		Tariff: optimizer.Tariff{
			ImportOffPeak: 45, ImportPeak: 56, PeakStartHour: 18, PeakEndHour: 22, Export: 10,
		},
		OutageCostRate:  120,
		BatteryWearRate: 6,
		Currency:        Currency,
	}
}

// Plan is a stored optimisation result.
type Plan struct {
	ID           int64            `json:"id"`
	HomeID       string           `json:"home_id"`
	CreatedAt    time.Time        `json:"created_at"`
	HorizonStart time.Time        `json:"horizon_start"`
	InitialSoC   float64          `json:"initial_soc"`
	ExpectedCost float64          `json:"expected_cost"`
	BaselineCost float64          `json:"baseline_cost"`
	Savings      float64          `json:"savings"`
	Currency     string           `json:"currency"`
	Steps        []optimizer.Step `json:"steps"`
	Notes        []string         `json:"notes"`
}

// CommandRecord is the audit trail of one command.
type CommandRecord struct {
	ID           string     `json:"id"`
	PlanID       *int64     `json:"plan_id"`
	Mode         string     `json:"mode"`
	PowerW       float64    `json:"power_w"`
	MinSoC       float64    `json:"min_soc"`
	IssuedAt     time.Time  `json:"issued_at"`
	ExpiresAt    time.Time  `json:"expires_at"`
	Status       string     `json:"status"`
	StatusReason string     `json:"status_reason"`
	AckedAt      *time.Time `json:"acked_at"`
}

// Store persists settings, plans and commands.
type Store struct{ pool *pgxpool.Pool }

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

const settingsCols = `autopilot, import_offpeak_rate, import_peak_rate, peak_start_hour,
	peak_end_hour, export_rate, outage_cost_rate, battery_wear_rate, updated_at`

func scanSettings(row pgx.Row) (Settings, error) {
	s := Settings{Currency: Currency}
	var updated time.Time
	err := row.Scan(&s.Autopilot, &s.ImportOffPeak, &s.ImportPeak, &s.PeakStartHour, &s.PeakEndHour,
		&s.Export, &s.OutageCostRate, &s.BatteryWearRate, &updated)
	if err != nil {
		return s, err
	}
	s.UpdatedAt = &updated
	return s, nil
}

// Settings returns the home's settings, or defaults if never saved.
func (s *Store) Settings(ctx context.Context, homeID string) (Settings, error) {
	st, err := scanSettings(s.pool.QueryRow(ctx, `SELECT `+settingsCols+` FROM home_settings WHERE home_id = $1`, homeID))
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultSettings(), nil
	}
	return st, err
}

// SaveSettings upserts the home's settings.
func (s *Store) SaveSettings(ctx context.Context, homeID string, st Settings) (Settings, error) {
	return scanSettings(s.pool.QueryRow(ctx, `
		INSERT INTO home_settings (home_id, autopilot, import_offpeak_rate, import_peak_rate,
			peak_start_hour, peak_end_hour, export_rate, outage_cost_rate, battery_wear_rate)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (home_id) DO UPDATE SET
			autopilot = EXCLUDED.autopilot, import_offpeak_rate = EXCLUDED.import_offpeak_rate,
			import_peak_rate = EXCLUDED.import_peak_rate, peak_start_hour = EXCLUDED.peak_start_hour,
			peak_end_hour = EXCLUDED.peak_end_hour, export_rate = EXCLUDED.export_rate,
			outage_cost_rate = EXCLUDED.outage_cost_rate, battery_wear_rate = EXCLUDED.battery_wear_rate
		RETURNING `+settingsCols,
		homeID, st.Autopilot, st.ImportOffPeak, st.ImportPeak, st.PeakStartHour, st.PeakEndHour,
		st.Export, st.OutageCostRate, st.BatteryWearRate))
}

// AutopilotHomes returns IDs of homes with autopilot enabled.
func (s *Store) AutopilotHomes(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT home_id FROM home_settings WHERE autopilot`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SavePlan stores a plan and sets its ID.
func (s *Store) SavePlan(ctx context.Context, p *Plan) error {
	steps, err := json.Marshal(p.Steps)
	if err != nil {
		return err
	}
	notes, err := json.Marshal(p.Notes)
	if err != nil {
		return err
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO plans (home_id, created_at, horizon_start, initial_soc, expected_cost, baseline_cost, steps, notes)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`,
		p.HomeID, p.CreatedAt, p.HorizonStart, p.InitialSoC, p.ExpectedCost, p.BaselineCost, steps, notes,
	).Scan(&p.ID)
}

// LatestPlan returns the newest plan for a home.
func (s *Store) LatestPlan(ctx context.Context, homeID string) (*Plan, error) {
	p := Plan{Currency: Currency}
	var steps, notes []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, home_id, created_at, horizon_start, initial_soc, expected_cost, baseline_cost, steps, notes
		FROM plans WHERE home_id = $1 ORDER BY created_at DESC LIMIT 1`, homeID,
	).Scan(&p.ID, &p.HomeID, &p.CreatedAt, &p.HorizonStart, &p.InitialSoC, &p.ExpectedCost, &p.BaselineCost, &steps, &notes)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(steps, &p.Steps); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(notes, &p.Notes); err != nil {
		return nil, err
	}
	p.Savings = p.BaselineCost - p.ExpectedCost
	return &p, nil
}

// PrunePlans deletes plans older than cutoff (commands keep their audit rows).
func (s *Store) PrunePlans(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM plans WHERE created_at < $1`, cutoff)
	return tag.RowsAffected(), err
}

// InsertCommand records a command before it is sent.
func (s *Store) InsertCommand(ctx context.Context, planID *int64, c mqttx.Command) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO commands (id, home_id, plan_id, mode, power_w, min_soc, issued_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		c.ID, c.HomeID, planID, c.Mode, c.PowerW, c.MinSoC, c.IssuedAt, c.ExpiresAt)
	return err
}

// SetCommandStatus moves a command out of 'sent'. The first outcome wins, so
// a late duplicate ack can't overwrite an earlier result.
func (s *Store) SetCommandStatus(ctx context.Context, id, homeID, status, reason string, at time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE commands SET status = $3, status_reason = $4, acked_at = $5
		WHERE id = $1 AND home_id = $2 AND status = 'sent'`, id, homeID, status, reason, at)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ExpireCommands marks never-acknowledged commands past their expiry.
func (s *Store) ExpireCommands(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE commands SET status = 'expired', status_reason = 'no acknowledgement from edge agent'
		WHERE status = 'sent' AND expires_at < now()`)
	return tag.RowsAffected(), err
}

// Commands returns the home's most recent commands.
func (s *Store) Commands(ctx context.Context, homeID string, limit int) ([]CommandRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, plan_id, mode, power_w, min_soc, issued_at, expires_at, status, status_reason, acked_at
		FROM commands WHERE home_id = $1 ORDER BY issued_at DESC LIMIT $2`, homeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CommandRecord{}
	for rows.Next() {
		var c CommandRecord
		if err := rows.Scan(&c.ID, &c.PlanID, &c.Mode, &c.PowerW, &c.MinSoC, &c.IssuedAt, &c.ExpiresAt,
			&c.Status, &c.StatusReason, &c.AckedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
