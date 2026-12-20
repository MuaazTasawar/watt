// Package scheduler runs periodic background jobs. Each run takes a Postgres
// advisory lock named after the job, so with several API replicas a job runs
// on exactly one of them at a time.
package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MuaazTasawar/watt/backend/internal/metrics"
)

// Job is one unit of periodic work.
type Job func(ctx context.Context) error

// Scheduler runs jobs on fixed intervals.
type Scheduler struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
}

func New(pool *pgxpool.Pool, logger *slog.Logger) *Scheduler {
	return &Scheduler{pool: pool, logger: logger.With("component", "scheduler")}
}

// Every runs job after initialDelay and then every interval until ctx ends.
// A run is cancelled if it exceeds timeout. Panics are recovered and logged
// so one bad run never kills the process.
func (s *Scheduler) Every(ctx context.Context, name string, initialDelay, interval, timeout time.Duration, job Job) {
	go func() {
		select {
		case <-time.After(initialDelay):
		case <-ctx.Done():
			return
		}
		s.runOnce(ctx, name, timeout, job)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.runOnce(ctx, name, timeout, job)
			}
		}
	}()
}

func (s *Scheduler) runOnce(ctx context.Context, name string, timeout time.Duration, job Job) {
	log := s.logger.With("job", name)
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		log.Error("acquire connection", "err", err)
		return
	}
	defer conn.Release()

	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, "job:"+name).Scan(&locked); err != nil {
		log.Error("advisory lock", "err", err)
		return
	}
	if !locked {
		log.Debug("skipped: running on another replica")
		return
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtext($1))`, "job:"+name)
	}()

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	err = safeRun(runCtx, job)
	metrics.ObserveJob(name, err)
	if err != nil {
		log.Error("job failed", "err", err, "duration_ms", time.Since(start).Milliseconds())
		return
	}
	log.Info("job finished", "duration_ms", time.Since(start).Milliseconds())
}

func safeRun(ctx context.Context, job Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
	}()
	return job(ctx)
}
