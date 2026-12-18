// Package db manages the PostgreSQL/TimescaleDB connection pool and migrations.
package db

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Connect opens a pool and waits (up to ~60s) for the database to accept
// connections, so the API can start alongside a freshly booting container.
func Connect(ctx context.Context, url string, logger *slog.Logger) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = 20
	cfg.MinConns = 2
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.MaxConnLifetime = time.Hour
	cfg.HealthCheckPeriod = 30 * time.Second

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}

	// A fresh TimescaleDB container runs initdb with a socket-only temporary
	// server first, so TCP can be refused for ~40s on the very first boot.
	const attempts = 60
	for i := 1; i <= attempts; i++ {
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err = pool.Ping(pingCtx)
		cancel()
		if err == nil {
			logger.Info("database connected")
			return pool, nil
		}
		if ctx.Err() != nil {
			break
		}
		logger.Warn("database not ready, retrying", "attempt", i, "err", err)
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
		}
	}
	pool.Close()
	return nil, fmt.Errorf("database unreachable: %w", err)
}
