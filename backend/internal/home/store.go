package home

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound is returned when a home does not exist.
var ErrNotFound = errors.New("home not found")

const deviceSecretLen = 32

const homeCols = `id, owner_id, name, lat, lon, timezone, pv_kwp, panel_tilt_deg,
	panel_azimuth_deg, battery_kwh, battery_max_charge_kw, battery_max_discharge_kw,
	battery_min_soc, battery_round_trip_eff, inverter_max_kw, register_map,
	created_at, updated_at`

// Store persists homes.
type Store struct{ pool *pgxpool.Pool }

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func scanHome(row pgx.Row) (*Home, error) {
	var h Home
	err := row.Scan(&h.ID, &h.OwnerID, &h.Name, &h.Lat, &h.Lon, &h.Timezone, &h.PVKWp,
		&h.PanelTiltDeg, &h.PanelAzimuthDeg, &h.BatteryKWh, &h.BatteryMaxChargeKW,
		&h.BatteryMaxDischargeKW, &h.BatteryMinSoC, &h.BatteryRoundTripEff, &h.InverterMaxKW,
		&h.RegisterMap, &h.CreatedAt, &h.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &h, err
}

func (s *Store) collect(ctx context.Context, sql string, args ...any) ([]Home, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Home{}
	for rows.Next() {
		h, err := scanHome(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *h)
	}
	return out, rows.Err()
}

// ListByOwner returns the user's homes, oldest first.
func (s *Store) ListByOwner(ctx context.Context, ownerID string) ([]Home, error) {
	return s.collect(ctx, `SELECT `+homeCols+` FROM homes WHERE owner_id = $1 ORDER BY created_at`, ownerID)
}

// ListAll returns every home (used by background jobs).
func (s *Store) ListAll(ctx context.Context) ([]Home, error) {
	return s.collect(ctx, `SELECT `+homeCols+` FROM homes ORDER BY created_at`)
}

// Get returns a home by ID regardless of owner.
func (s *Store) Get(ctx context.Context, id string) (*Home, error) {
	return scanHome(s.pool.QueryRow(ctx, `SELECT `+homeCols+` FROM homes WHERE id = $1`, id))
}

// Create inserts a home and returns it with its freshly generated device secret.
func (s *Store) Create(ctx context.Context, ownerID string, h Home) (*Home, []byte, error) {
	secret, err := newSecret()
	if err != nil {
		return nil, nil, err
	}
	created, err := scanHome(s.pool.QueryRow(ctx, `
		INSERT INTO homes (owner_id, name, lat, lon, timezone, pv_kwp, panel_tilt_deg,
			panel_azimuth_deg, battery_kwh, battery_max_charge_kw, battery_max_discharge_kw,
			battery_min_soc, battery_round_trip_eff, inverter_max_kw, register_map, device_secret)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		RETURNING `+homeCols,
		ownerID, h.Name, h.Lat, h.Lon, h.Timezone, h.PVKWp, h.PanelTiltDeg, h.PanelAzimuthDeg,
		h.BatteryKWh, h.BatteryMaxChargeKW, h.BatteryMaxDischargeKW, h.BatteryMinSoC,
		h.BatteryRoundTripEff, h.InverterMaxKW, h.RegisterMap, secret))
	if err != nil {
		return nil, nil, fmt.Errorf("insert home: %w", err)
	}
	return created, secret, nil
}

// Update replaces a home's spec.
func (s *Store) Update(ctx context.Context, id string, h Home) (*Home, error) {
	return scanHome(s.pool.QueryRow(ctx, `
		UPDATE homes SET name=$2, lat=$3, lon=$4, timezone=$5, pv_kwp=$6, panel_tilt_deg=$7,
			panel_azimuth_deg=$8, battery_kwh=$9, battery_max_charge_kw=$10,
			battery_max_discharge_kw=$11, battery_min_soc=$12, battery_round_trip_eff=$13,
			inverter_max_kw=$14, register_map=$15
		WHERE id = $1
		RETURNING `+homeCols,
		id, h.Name, h.Lat, h.Lon, h.Timezone, h.PVKWp, h.PanelTiltDeg, h.PanelAzimuthDeg,
		h.BatteryKWh, h.BatteryMaxChargeKW, h.BatteryMaxDischargeKW, h.BatteryMinSoC,
		h.BatteryRoundTripEff, h.InverterMaxKW, h.RegisterMap))
}

// Delete removes a home and (via cascades) all its data.
func (s *Store) Delete(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM homes WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RotateSecret replaces the device secret; the old edge config stops working.
func (s *Store) RotateSecret(ctx context.Context, id string) ([]byte, error) {
	secret, err := newSecret()
	if err != nil {
		return nil, err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE homes SET device_secret = $2 WHERE id = $1`, id, secret)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return secret, nil
}

// DeviceSecret returns the HMAC key shared with the home's edge agent.
func (s *Store) DeviceSecret(ctx context.Context, id string) ([]byte, error) {
	var secret []byte
	err := s.pool.QueryRow(ctx, `SELECT device_secret FROM homes WHERE id = $1`, id).Scan(&secret)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return secret, err
}

func newSecret() ([]byte, error) {
	b := make([]byte, deviceSecretLen)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}
