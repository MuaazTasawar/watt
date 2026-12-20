package edge

import (
	"testing"
	"time"

	"github.com/MuaazTasawar/watt/backend/internal/mqttx"
	"github.com/MuaazTasawar/watt/backend/internal/telemetry"
)

func loads(b *buffer) (out []float64) {
	batch, _ := b.peek(100)
	for _, s := range batch {
		out = append(out, s.LoadW)
	}
	return out
}

func TestBufferKeepsReadingsThatArriveDuringAnUpload(t *testing.T) {
	b := &buffer{max: 3}
	for i := 1; i <= 3; i++ {
		b.push(telemetry.Sample{LoadW: float64(i)})
	}
	batch, end := b.peek(2) // upload of 1 and 2 starts
	if len(batch) != 2 {
		t.Fatalf("batch of %d, want 2", len(batch))
	}
	// The buffer is full, so 4 pushes out 1 while the upload is running.
	if dropped := b.push(telemetry.Sample{LoadW: 4}); dropped != 1 {
		t.Fatalf("dropped %d, want 1", dropped)
	}
	b.confirm(end)
	if got := loads(b); len(got) != 2 || got[0] != 3 || got[1] != 4 {
		t.Fatalf("left over: %v, want [3 4]: unsent readings were lost", got)
	}
	b.confirm(end) // a late duplicate must change nothing
	if b.len() != 2 {
		t.Fatalf("a repeated confirmation removed readings: %d left", b.len())
	}
}

func TestUnsafeCommandsAreRefused(t *testing.T) {
	now := time.Now()
	good := mqttx.Command{ID: "c", HomeID: "h", Mode: mqttx.ModeForceCharge, PowerW: 2000, MinSoC: 20,
		IssuedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := ValidateCommand(good, "h", now); err != nil {
		t.Fatalf("a valid command was refused: %v", err)
	}
	for name, change := range map[string]func(*mqttx.Command){
		"no id":                    func(c *mqttx.Command) { c.ID = "" },
		"another home":             func(c *mqttx.Command) { c.HomeID = "x" },
		"unknown mode":             func(c *mqttx.Command) { c.Mode = "boost" },
		"too much power":           func(c *mqttx.Command) { c.PowerW = maxCommandPowerW + 1 },
		"negative power":           func(c *mqttx.Command) { c.PowerW = -1 },
		"force mode without power": func(c *mqttx.Command) { c.PowerW = 0 },
		"deep discharge":           func(c *mqttx.Command) { c.MinSoC = minAllowedSoC - 1 },
		"replayed (issued long ago)": func(c *mqttx.Command) {
			c.IssuedAt = now.Add(-maxIssueSkew - time.Second)
		},
		"already expired": func(c *mqttx.Command) { c.ExpiresAt = now },
		"valid for too long": func(c *mqttx.Command) {
			c.ExpiresAt = now.Add(maxCommandValidity + time.Minute)
		},
	} {
		c := good
		change(&c)
		if err := ValidateCommand(c, "h", now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
