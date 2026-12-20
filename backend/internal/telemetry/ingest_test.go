package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/MuaazTasawar/watt/backend/internal/home"
	"github.com/MuaazTasawar/watt/backend/internal/mqttx"
	"github.com/MuaazTasawar/watt/backend/internal/secretbox"
	"github.com/MuaazTasawar/watt/backend/internal/testdb"
)

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

func TestMessageIsAcknowledgedOnlyOnceStored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in := NewIngestor(nil, nil, NewHub(), quiet())
		attempts, acked := 0, false
		in.process(t.Context(), message{ack: func() { acked = true }}, func(context.Context, message) error {
			if acked {
				t.Error("acknowledged before it was stored")
			}
			if attempts++; attempts < 6 {
				return errors.New("database is down")
			}
			return nil
		})
		if attempts != 6 || !acked {
			t.Errorf("attempts = %d, acked = %v; want 6 and true", attempts, acked)
		}
	})
}

func TestRejectedMessageIsNotRetried(t *testing.T) {
	in := NewIngestor(nil, nil, NewHub(), quiet())
	attempts, acked := 0, false
	in.process(t.Context(), message{ack: func() { acked = true }}, func(context.Context, message) error {
		attempts++
		return permanent(&pgconn.PgError{Code: "23503", Message: "home was deleted"})
	})
	if attempts != 1 || !acked {
		t.Errorf("attempts = %d, acked = %v; want 1 and true", attempts, acked)
	}
}

func TestShutdownLeavesMessageForTheBroker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		in := NewIngestor(nil, nil, NewHub(), quiet())
		acked := false
		go func() {
			time.Sleep(3 * time.Second)
			cancel()
		}()
		in.process(ctx, message{ack: func() { acked = true }}, func(context.Context, message) error {
			return errors.New("database is down")
		})
		if acked {
			t.Error("an unstored message was acknowledged at shutdown: it would be lost")
		}
	})
}

// TestQueuedTelemetryIsStored runs the real path against a database.
func TestQueuedTelemetryIsStored(t *testing.T) {
	pool := testdb.Pool(t)
	ctx := t.Context()
	box, err := secretbox.New(make([]byte, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	var owner string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ($1, 'T', '') RETURNING id`,
		uuid.NewString()+"@test.invalid").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, owner) })
	homes := home.NewStore(pool, box)
	h, secret, err := homes.Create(ctx, owner, home.Home{Name: "T", Timezone: "UTC", PVKWp: 5,
		BatteryRoundTripEff: 0.9, InverterMaxKW: 5, RegisterMap: "generic_hybrid"})
	if err != nil {
		t.Fatal(err)
	}

	store, hub := NewStore(pool), NewHub()
	in := NewIngestor(store, homes, hub, quiet())
	receipts := 0
	in.publish = func(_ context.Context, topic string, payload []byte) error {
		body, err := mqttx.Open(secret, payload)
		var r mqttx.Receipt
		if err != nil || json.Unmarshal(body, &r) != nil || r.Seq != 1 || topic != mqttx.ReceiptTopic(h.ID) {
			t.Errorf("bad receipt on %s: %s (%v)", topic, body, err)
		}
		receipts++
		return nil
	}
	live, stop := hub.Subscribe(h.ID)
	defer stop()

	send := func(key []byte, sent, ts time.Time) error {
		payload, err := mqttx.Seal(key, Batch{HomeID: h.ID, Seq: 1, SentAt: sent, Samples: []Sample{
			{TS: ts, LoadW: 500, BatterySoC: 50, GridVoltageV: 230, GridAvailable: true}}})
		if err != nil {
			t.Fatal(err)
		}
		return in.handle(ctx, message{topic: mqttx.TelemetryTopic(h.ID), payload: payload})
	}
	count := func() (n int) {
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM telemetry WHERE home_id = $1`, h.ID).Scan(&n)
		return n
	}
	var rejected rejection

	// Sent two hours ago, waiting in the broker while the API was down.
	old := time.Now().Add(-2 * time.Hour).Truncate(time.Millisecond)
	if err := send(secret, old, old); err != nil {
		t.Fatalf("queued batch: %v", err)
	}
	if receipts != 1 {
		t.Errorf("%d receipts for a stored batch, want 1", receipts)
	}
	if n := count(); n != 1 {
		t.Fatalf("stored %d rows, want 1", n)
	}
	if len(live) != 0 {
		t.Error("a two-hour-old reading was shown as live")
	}
	if st, _ := store.Status(ctx, h.ID); st.Online {
		t.Error("an old batch marked the device as online")
	}

	if err := send(secret, old, old); err != nil || count() != 1 {
		t.Errorf("replay: err = %v, rows = %d; want no error and still 1 row", err, count())
	}
	if err := send(make([]byte, 32), old, old.Add(time.Second)); !errors.As(err, &rejected) {
		t.Errorf("forged batch: %v, want a rejection", err)
	}
	if receipts != 2 {
		t.Errorf("%d receipts, want 2: one per genuine batch, none for a forged one", receipts)
	}
	if err := send(secret, time.Now().Add(time.Hour), time.Now()); !errors.As(err, &rejected) {
		t.Errorf("batch from the future: %v, want a rejection", err)
	}
	if receipts != 3 {
		t.Error("a genuine batch that can't be stored got no receipt: the device would resend it forever")
	}

	now := time.Now()
	if err := send(secret, now, now); err != nil {
		t.Fatal(err)
	}
	var got Sample
	if len(live) != 1 || json.Unmarshal(<-live, &got) != nil || got.LoadW != 500 {
		t.Error("a fresh reading did not reach the live view")
	}
	if st, _ := store.Status(ctx, h.ID); !st.Online {
		t.Error("a fresh batch did not mark the device as online")
	}

	if err := homes.Delete(ctx, h.ID); err != nil {
		t.Fatal(err)
	}
	if err := send(secret, now, now.Add(time.Second)); !errors.As(err, &rejected) {
		t.Errorf("deleted home: %v, want a rejection (not endless retries)", err)
	}
	in = NewIngestor(store, homes, hub, quiet()) // without the key in its cache
	if err := send(secret, now, now.Add(time.Second)); !errors.As(err, &rejected) {
		t.Errorf("deleted home after a restart: %v, want a rejection", err)
	}
}
