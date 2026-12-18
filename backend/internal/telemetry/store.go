package telemetry

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNoData is returned when a home has no telemetry yet.
var ErrNoData = errors.New("no telemetry yet")

// Store persists telemetry in TimescaleDB.
type Store struct{ pool *pgxpool.Pool }

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// InsertSamples writes samples in one round trip using array unnesting.
// Duplicate (home_id, ts) rows are ignored, which makes MQTT redeliveries and
// replays harmless. Returns the number of new rows.
func (s *Store) InsertSamples(ctx context.Context, homeID string, samples []Sample) (int64, error) {
	if len(samples) == 0 {
		return 0, nil
	}
	n := len(samples)
	ts := make([]time.Time, n)
	pv, load, grid, bat, soc, volt := make([]float32, n), make([]float32, n), make([]float32, n),
		make([]float32, n), make([]float32, n), make([]float32, n)
	temp := make([]*float32, n)
	avail := make([]bool, n)
	for i, sm := range samples {
		ts[i] = sm.TS
		pv[i], load[i], grid[i] = float32(sm.PVW), float32(sm.LoadW), float32(sm.GridW)
		bat[i], soc[i], volt[i] = float32(sm.BatteryW), float32(sm.BatterySoC), float32(sm.GridVoltageV)
		if sm.InverterTempC != nil {
			t := float32(*sm.InverterTempC)
			temp[i] = &t
		}
		avail[i] = sm.GridAvailable
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO telemetry (home_id, ts, pv_w, load_w, grid_w, battery_w, battery_soc,
			grid_voltage_v, inverter_temp_c, grid_available)
		SELECT $1, * FROM unnest($2::timestamptz[], $3::real[], $4::real[], $5::real[],
			$6::real[], $7::real[], $8::real[], $9::real[], $10::boolean[])
		ON CONFLICT (home_id, ts) DO NOTHING`,
		homeID, ts, pv, load, grid, bat, soc, volt, temp, avail)
	if err != nil {
		return 0, fmt.Errorf("insert telemetry: %w", err)
	}
	return tag.RowsAffected(), nil
}

// TouchStatus records the agent's online state and latest sequence number.
// at (last seen) may be nil; GREATEST ignores NULL, so it never moves backwards.
func (s *Store) TouchStatus(ctx context.Context, homeID string, online bool, version string, seq uint64, at *time.Time) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO device_status (home_id, online, agent_version, last_seq, last_seen_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (home_id) DO UPDATE SET
			online        = EXCLUDED.online,
			agent_version = CASE WHEN EXCLUDED.agent_version = '' THEN device_status.agent_version
			                     ELSE EXCLUDED.agent_version END,
			last_seq      = GREATEST(device_status.last_seq, EXCLUDED.last_seq),
			last_seen_at  = GREATEST(device_status.last_seen_at, EXCLUDED.last_seen_at)`,
		homeID, online, version, int64(seq), at)
	return err
}

// Status returns the agent status; a never-seen agent reports offline.
func (s *Store) Status(ctx context.Context, homeID string) (DeviceStatus, error) {
	var st DeviceStatus
	err := s.pool.QueryRow(ctx, `
		SELECT online, agent_version, last_seq, last_seen_at
		FROM device_status WHERE home_id = $1`, homeID,
	).Scan(&st.Online, &st.AgentVersion, &st.LastSeq, &st.LastSeenAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return DeviceStatus{}, nil
	}
	if err != nil {
		return st, err
	}
	// An agent that has gone quiet is offline even if its LWT hasn't fired yet.
	if st.LastSeenAt == nil || time.Since(*st.LastSeenAt) > 2*time.Minute {
		st.Online = false
	}
	return st, nil
}

// Latest returns the most recent sample.
func (s *Store) Latest(ctx context.Context, homeID string) (*Sample, error) {
	var sm Sample
	var pv, load, grid, bat, soc, volt float32
	var temp *float32
	err := s.pool.QueryRow(ctx, `
		SELECT ts, pv_w, load_w, grid_w, battery_w, battery_soc, grid_voltage_v,
			inverter_temp_c, grid_available
		FROM telemetry WHERE home_id = $1 ORDER BY ts DESC LIMIT 1`, homeID,
	).Scan(&sm.TS, &pv, &load, &grid, &bat, &soc, &volt, &temp, &sm.GridAvailable)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoData
	}
	if err != nil {
		return nil, err
	}
	sm.PVW, sm.LoadW, sm.GridW = round2(pv), round2(load), round2(grid)
	sm.BatteryW, sm.BatterySoC, sm.GridVoltageV = round2(bat), round2(soc), round2(volt)
	if temp != nil {
		t := round2(*temp)
		sm.InverterTempC = &t
	}
	return &sm, nil
}

// round2 widens a REAL column to float64 without exposing float32 noise
// (55.2 instead of 55.20000076293945).
func round2(v float32) float64 {
	return math.Round(float64(v)*100) / 100
}

// Range returns samples aggregated into buckets of the given width.
func (s *Store) Range(ctx context.Context, homeID string, from, to time.Time, bucket time.Duration) ([]Point, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT time_bucket($4::interval, ts) AS b,
			round(avg(pv_w)::numeric, 1)::float8,      round(avg(load_w)::numeric, 1)::float8,
			round(avg(grid_w)::numeric, 1)::float8,    round(avg(battery_w)::numeric, 1)::float8,
			round(avg(battery_soc)::numeric, 2)::float8,
			round(avg(CASE WHEN grid_available THEN 1.0 ELSE 0.0 END), 3)::float8, count(*)
		FROM telemetry
		WHERE home_id = $1 AND ts >= $2 AND ts < $3
		GROUP BY b ORDER BY b`, homeID, from, to, bucket)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Point{}
	for rows.Next() {
		var p Point
		if err := rows.Scan(&p.TS, &p.PVW, &p.LoadW, &p.GridW, &p.BatteryW, &p.BatterySoC,
			&p.GridUptime, &p.SampleCount); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// HourlyEnergy returns measured energy per hour in [from, to), integrated per
// minute like Energy: minutes without readings count as zero, so an hour with
// a few minutes of data is never billed as a full hour. Import and export are
// summed separately and don't cancel out within an hour.
func (s *Store) HourlyEnergy(ctx context.Context, homeID string, from, to time.Time) ([]HourEnergy, error) {
	rows, err := s.pool.Query(ctx, `
		WITH m AS (
			SELECT time_bucket('1 minute', ts) AS b,
				avg(pv_w) AS pv, avg(load_w) AS load,
				avg(GREATEST(grid_w, 0)) AS imp, avg(GREATEST(-grid_w, 0)) AS exp
			FROM telemetry
			WHERE home_id = $1 AND ts >= $2 AND ts < $3
			GROUP BY b
		)
		SELECT time_bucket('1 hour', b) AS h,
			sum(pv) / 60000, sum(load) / 60000, sum(imp) / 60000, sum(exp) / 60000
		FROM m GROUP BY h ORDER BY h`, homeID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HourEnergy
	for rows.Next() {
		var h HourEnergy
		if err := rows.Scan(&h.Start, &h.PVKWh, &h.LoadKWh, &h.ImportKWh, &h.ExportKWh); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// Energy integrates power over [from, to). Each minute's average power is
// treated as constant for that minute, which tolerates gaps and uneven
// sampling intervals better than summing raw samples.
func (s *Store) Energy(ctx context.Context, homeID string, from, to time.Time) (Energy, error) {
	e := Energy{From: from, To: to}
	err := s.pool.QueryRow(ctx, `
		WITH m AS (
			SELECT time_bucket('1 minute', ts) AS b,
				avg(pv_w) AS pv, avg(load_w) AS load,
				avg(GREATEST(grid_w, 0))     AS imp, avg(GREATEST(-grid_w, 0))    AS exp,
				avg(GREATEST(-battery_w, 0)) AS chg, avg(GREATEST(battery_w, 0))  AS dis,
				bool_and(NOT grid_available) AS outage
			FROM telemetry
			WHERE home_id = $1 AND ts >= $2 AND ts < $3
			GROUP BY b
		)
		SELECT COALESCE(sum(pv), 0)  / 60000, COALESCE(sum(load), 0) / 60000,
		       COALESCE(sum(imp), 0) / 60000, COALESCE(sum(exp), 0)  / 60000,
		       COALESCE(sum(chg), 0) / 60000, COALESCE(sum(dis), 0)  / 60000,
		       count(*) FILTER (WHERE outage)
		FROM m`, homeID, from, to,
	).Scan(&e.PVKWh, &e.LoadKWh, &e.GridImportKWh, &e.GridExportKWh,
		&e.BatteryChargeKWh, &e.BatteryDischargeKWh, &e.OutageMinutes)
	if err != nil {
		return e, err
	}
	if e.LoadKWh > 0 {
		e.SelfSufficiency = max(0, 1-e.GridImportKWh/e.LoadKWh)
	}
	return e, nil
}
