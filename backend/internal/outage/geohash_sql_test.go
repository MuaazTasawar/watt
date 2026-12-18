package outage

import (
	"context"
	"math/rand/v2"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestSQLGeohashMatchesGo checks that the geohash_encode() SQL function from
// migration 005 produces exactly the same cells as Encode. Homes are grouped
// by the SQL version while neighbours are computed in Go, so any mismatch
// would silently put homes in the wrong area.
//
// Runs only when WATT_TEST_DATABASE_URL points at a migrated database.
func TestSQLGeohashMatchesGo(t *testing.T) {
	url := os.Getenv("WATT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set WATT_TEST_DATABASE_URL to run database tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)

	rng := rand.New(rand.NewPCG(7, 8))
	points := [][2]float64{{31.5204, 74.3587}, {0, 0}, {-90, -180}, {90, 180}, {24.8607, 67.0011}}
	for i := 0; i < 500; i++ {
		points = append(points, [2]float64{rng.Float64()*180 - 90, rng.Float64()*360 - 180})
	}
	for _, p := range points {
		for _, prec := range []int{AreaPrecision, HomePrecision, 9} {
			var got string
			if err := conn.QueryRow(ctx, `SELECT geohash_encode($1, $2, $3)`, p[0], p[1], prec).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if want := Encode(p[0], p[1], prec); got != want {
				t.Fatalf("(%v, %v) precision %d: SQL %s, Go %s", p[0], p[1], prec, got, want)
			}
		}
	}
}
