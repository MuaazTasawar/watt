package home

import (
	"bytes"
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/MuaazTasawar/watt/backend/internal/secretbox"
	"github.com/MuaazTasawar/watt/backend/internal/testdb"
)

func TestDeviceSecretsAreEncryptedAtRest(t *testing.T) {
	pool := testdb.Pool(t)
	ctx := t.Context()
	box, err := secretbox.New(bytes.Repeat([]byte{9}, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(pool, box)
	var owner string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ($1, 'T', '') RETURNING id`,
		uuid.NewString()+"@test.invalid").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, owner) })

	spec := Home{Name: "T", Timezone: "UTC", PVKWp: 5, BatteryRoundTripEff: 0.9, InverterMaxKW: 5, RegisterMap: "m"}
	stored := func(id string) (b []byte) {
		if err := pool.QueryRow(ctx, `SELECT device_secret FROM homes WHERE id = $1`, id).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}

	a, secretA, err := store.Create(ctx, owner, spec)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored(a.ID), secretA) {
		t.Fatal("the database holds the plain secret")
	}
	if got, err := store.DeviceSecret(ctx, a.ID); err != nil || !bytes.Equal(got, secretA) {
		t.Fatalf("DeviceSecret = %x, %v", got, err)
	}

	rotated, err := store.RotateSecret(ctx, a.ID)
	if err != nil || bytes.Equal(rotated, secretA) {
		t.Fatalf("RotateSecret: %v (changed: %v)", err, !bytes.Equal(rotated, secretA))
	}
	if got, _ := store.DeviceSecret(ctx, a.ID); !bytes.Equal(got, rotated) {
		t.Error("the rotated secret is not the stored one")
	}

	// Someone with database access copies their own key onto another home.
	b, _, err := store.Create(ctx, owner, spec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE homes SET device_secret = $2 WHERE id = $1`, b.ID, stored(a.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeviceSecret(ctx, b.ID); err == nil {
		t.Error("a secret copied from another home was accepted")
	}

	// A row written before encryption was added keeps working after upgrade.
	legacy := bytes.Repeat([]byte{5}, deviceSecretLen)
	if _, err := pool.Exec(ctx, `UPDATE homes SET device_secret = $2 WHERE id = $1`, b.ID, legacy); err != nil {
		t.Fatal(err)
	}
	if n, err := store.SealPlaintextSecrets(ctx); err != nil || n < 1 {
		t.Fatalf("SealPlaintextSecrets = %d, %v", n, err)
	}
	if bytes.Contains(stored(b.ID), legacy) {
		t.Error("the old plain secret is still in the database")
	}
	if got, err := store.DeviceSecret(ctx, b.ID); err != nil || !bytes.Equal(got, legacy) {
		t.Errorf("after upgrade: %x, %v", got, err)
	}
	if n, err := store.SealPlaintextSecrets(ctx); err != nil || n != 0 {
		t.Errorf("second run sealed %d, %v; want 0", n, err)
	}
}
