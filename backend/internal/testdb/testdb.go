// Package testdb gives database tests a migrated database.
package testdb

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MuaazTasawar/watt/backend/internal/db"
	"github.com/MuaazTasawar/watt/backend/migrations"
)

// Pool connects to WATT_TEST_DATABASE_URL and applies the migrations. The test
// is skipped when the variable is not set. Tests must clean up their own rows.
func Pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("WATT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set WATT_TEST_DATABASE_URL to run database tests")
	}
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	pool, err := db.Connect(ctx, url, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.Migrate(ctx, pool, migrations.FS, logger); err != nil {
		t.Fatal(err)
	}
	return pool
}
