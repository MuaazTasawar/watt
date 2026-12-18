package forecast

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound is returned when a home has no stored forecast.
var ErrNotFound = errors.New("no forecast yet")

// Store persists forecasts.
type Store struct{ pool *pgxpool.Pool }

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Save inserts a forecast and sets its ID.
func (s *Store) Save(ctx context.Context, f *Forecast) error {
	model, err := json.Marshal(f.Model)
	if err != nil {
		return err
	}
	slots, err := json.Marshal(f.Slots)
	if err != nil {
		return err
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO forecasts (home_id, generated_at, horizon_start, model, slots)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		f.HomeID, f.GeneratedAt, f.HorizonStart, model, slots,
	).Scan(&f.ID)
}

func scanForecast(row pgx.Row) (*Forecast, error) {
	var f Forecast
	var model, slots []byte
	if err := row.Scan(&f.ID, &f.HomeID, &f.GeneratedAt, &f.HorizonStart, &model, &slots); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if err := json.Unmarshal(model, &f.Model); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(slots, &f.Slots); err != nil {
		return nil, err
	}
	return &f, nil
}

const forecastCols = `id, home_id, generated_at, horizon_start, model, slots`

// Latest returns the newest forecast for a home.
func (s *Store) Latest(ctx context.Context, homeID string) (*Forecast, error) {
	return scanForecast(s.pool.QueryRow(ctx, `
		SELECT `+forecastCols+` FROM forecasts
		WHERE home_id = $1 ORDER BY generated_at DESC LIMIT 1`, homeID))
}

// GeneratedBetween returns forecasts generated in [from, to), oldest first.
func (s *Store) GeneratedBetween(ctx context.Context, homeID string, from, to time.Time) ([]Forecast, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+forecastCols+` FROM forecasts
		WHERE home_id = $1 AND generated_at >= $2 AND generated_at < $3
		ORDER BY generated_at`, homeID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Forecast
	for rows.Next() {
		f, err := scanForecast(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

// Prune deletes forecasts generated before cutoff.
func (s *Store) Prune(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM forecasts WHERE generated_at < $1`, cutoff)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
