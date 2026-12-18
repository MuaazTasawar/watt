package edge

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/MuaazTasawar/watt/backend/internal/mqttx"
)

// Safety limits enforced locally, whatever the cloud says. The edge agent is
// the last line of defence between software and high-current hardware.
const (
	maxCommandPowerW   = 15_000          // no home battery should be driven harder
	maxCommandValidity = 3 * time.Hour   // commands must be renewed regularly
	maxIssueSkew       = 2 * time.Minute // rejects replayed or badly-clocked commands
	minAllowedSoC      = 10.0            // protect the pack from deep discharge
	maxAllowedSoC      = 90.0
)

// Inverter work_mode register values (see configs/inverters/*.yaml).
var modeRegister = map[string]float64{
	mqttx.ModeSelfUse:        0,
	mqttx.ModeForceCharge:    1,
	mqttx.ModeForceDischarge: 2,
	mqttx.ModeIdle:           3,
}

// ValidateCommand checks a decoded command before it reaches the inverter.
func ValidateCommand(c mqttx.Command, homeID string, now time.Time) error {
	if c.ID == "" {
		return errors.New("missing command id")
	}
	if c.HomeID != homeID {
		return errors.New("command is for a different home")
	}
	if _, ok := modeRegister[c.Mode]; !ok {
		return fmt.Errorf("unknown mode %q", c.Mode)
	}
	if d := now.Sub(c.IssuedAt); d > maxIssueSkew || d < -maxIssueSkew {
		return fmt.Errorf("issued_at %s outside allowed clock skew", c.IssuedAt.Format(time.RFC3339))
	}
	if !c.ExpiresAt.After(now) {
		return errors.New("command already expired")
	}
	if c.ExpiresAt.Sub(c.IssuedAt) > maxCommandValidity {
		return fmt.Errorf("validity exceeds %s", maxCommandValidity)
	}
	if math.IsNaN(c.PowerW) || c.PowerW < 0 || c.PowerW > maxCommandPowerW {
		return fmt.Errorf("power_w must be within 0-%d", maxCommandPowerW)
	}
	if (c.Mode == mqttx.ModeForceCharge || c.Mode == mqttx.ModeForceDischarge) && c.PowerW == 0 {
		return errors.New("force modes need a non-zero power_w")
	}
	if math.IsNaN(c.MinSoC) || c.MinSoC < minAllowedSoC || c.MinSoC > maxAllowedSoC {
		return fmt.Errorf("min_soc must be within %.0f-%.0f", minAllowedSoC, maxAllowedSoC)
	}
	return nil
}

// recentIDs remembers the last N command IDs to drop MQTT redeliveries.
type recentIDs struct {
	ids  []string
	seen map[string]bool
	max  int
}

func newRecentIDs(n int) *recentIDs { return &recentIDs{seen: map[string]bool{}, max: n} }

// Add records id and reports whether it was new.
func (r *recentIDs) Add(id string) bool {
	if r.seen[id] {
		return false
	}
	r.seen[id] = true
	r.ids = append(r.ids, id)
	if len(r.ids) > r.max {
		delete(r.seen, r.ids[0])
		r.ids = r.ids[1:]
	}
	return true
}
