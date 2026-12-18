package outage

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// maxEventHours caps how long an event counts for. An event left open because
// the edge device died mid-outage must not distort statistics for days.
const maxEventHours = 12

// Store persists outage events and runs the aggregate queries.
type Store struct{ pool *pgxpool.Pool }

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// HomeGeohash returns the home's stored geohash (precision 7).
func (s *Store) HomeGeohash(ctx context.Context, homeID string) (string, error) {
	var gh string
	err := s.pool.QueryRow(ctx, `SELECT geohash FROM homes WHERE id = $1`, homeID).Scan(&gh)
	return gh, err
}

// AreaHomes returns IDs of homes whose geohash starts with any prefix.
func (s *Store) AreaHomes(ctx context.Context, prefixes []string) ([]string, error) {
	patterns := make([]string, len(prefixes))
	for i, p := range prefixes {
		patterns[i] = p + "%"
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM homes WHERE geohash LIKE ANY($1)`, patterns)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// OpenEvent starts an event unless one is already open for this home/source.
func (s *Store) OpenEvent(ctx context.Context, homeID, source string, at time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO outage_events (home_id, geohash, source, started_at)
		SELECT id, geohash, $2, $3 FROM homes WHERE id = $1
		ON CONFLICT (home_id, source) WHERE ended_at IS NULL DO NOTHING`, homeID, source, at)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// CloseEvent ends the open event for this home/source, if any.
func (s *Store) CloseEvent(ctx context.Context, homeID, source string, at time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE outage_events SET ended_at = GREATEST($3, started_at)
		WHERE home_id = $1 AND source = $2 AND ended_at IS NULL`, homeID, source, at)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// OpenDetected returns homes that currently have an open detected outage,
// used to restore detector state after a restart.
func (s *Store) OpenDetected(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT home_id FROM outage_events WHERE source = 'detected' AND ended_at IS NULL`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// HomeEvents returns the home's events started since `since`, newest first.
func (s *Store) HomeEvents(ctx context.Context, homeID string, since time.Time) ([]Event, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, source, started_at, ended_at FROM outage_events
		WHERE home_id = $1 AND started_at >= $2
		ORDER BY started_at DESC LIMIT 500`, homeID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Source, &e.StartedAt, &e.EndedAt); err != nil {
			return nil, err
		}
		if e.EndedAt != nil {
			d := e.EndedAt.Sub(e.StartedAt).Minutes()
			e.DurationMin = &d
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AreaObservations returns hourly grid availability for each home in homeIDs.
// The number of distinct homes with data is returned too.
func (s *Store) AreaObservations(ctx context.Context, homeIDs []string, since time.Time) ([]Observation, int, error) {
	if len(homeIDs) == 0 {
		return nil, 0, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT home_id, time_bucket('1 hour', ts) AS b,
			avg(CASE WHEN grid_available THEN 0.0 ELSE 1.0 END)::float8
		FROM telemetry
		WHERE home_id = ANY($1) AND ts >= $2
		GROUP BY home_id, b
		HAVING count(*) >= 3`, homeIDs, since)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	homes := map[string]bool{}
	var obs []Observation
	for rows.Next() {
		var id string
		var o Observation
		if err := rows.Scan(&id, &o.Start, &o.DownFraction); err != nil {
			return nil, 0, err
		}
		homes[id] = true
		obs = append(obs, o)
	}
	return obs, len(homes), rows.Err()
}

// AreaDurations returns completed outage durations (minutes) in the area.
func (s *Store) AreaDurations(ctx context.Context, prefixes []string, since time.Time) ([]float64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT extract(epoch FROM least(ended_at, started_at + make_interval(hours => $3)) - started_at) / 60
		FROM outage_events
		WHERE geohash LIKE ANY($1) AND started_at >= $2 AND ended_at IS NOT NULL`,
		likePatterns(prefixes), since, maxEventHours)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[float64])
}

// LiveGrid returns, for homes that sent telemetry in the last 2 minutes,
// whether their grid is currently available.
func (s *Store) LiveGrid(ctx context.Context, homeIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(homeIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (home_id) home_id, grid_available
		FROM telemetry
		WHERE home_id = ANY($1) AND ts > now() - interval '2 minutes'
		ORDER BY home_id, ts DESC`, homeIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var up bool
		if err := rows.Scan(&id, &up); err != nil {
			return nil, err
		}
		out[id] = up
	}
	return out, rows.Err()
}

// OpenReports counts distinct homes with a currently open user report in the
// area that started within maxAge (stale reports are ignored).
func (s *Store) OpenReports(ctx context.Context, prefixes []string, maxAge time.Duration) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		SELECT count(DISTINCT home_id) FROM outage_events
		WHERE geohash LIKE ANY($1) AND source = 'reported' AND ended_at IS NULL
		  AND started_at > now() - $2::interval`, likePatterns(prefixes), maxAge).Scan(&n)
	return n, err
}

// HomeOpenReport reports whether this home has an open user report.
func (s *Store) HomeOpenReport(ctx context.Context, homeID string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM outage_events
		WHERE home_id = $1 AND source = 'reported' AND ended_at IS NULL
		  AND started_at > now() - make_interval(hours => $2))`, homeID, maxEventHours).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return exists, err
}

// AreaEvents returns recent anonymised events in the area, newest first.
func (s *Store) AreaEvents(ctx context.Context, prefixes []string, since time.Time, limit int) ([]AreaEvent, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT source, started_at, ended_at FROM outage_events
		WHERE geohash LIKE ANY($1) AND started_at >= $2
		ORDER BY started_at DESC LIMIT $3`, likePatterns(prefixes), since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AreaEvent{}
	for rows.Next() {
		var e AreaEvent
		if err := rows.Scan(&e.Source, &e.StartedAt, &e.EndedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func likePatterns(prefixes []string) []string {
	out := make([]string, len(prefixes))
	for i, p := range prefixes {
		out[i] = p + "%"
	}
	return out
}
