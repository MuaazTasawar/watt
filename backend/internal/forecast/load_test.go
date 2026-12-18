package forecast

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

var pkt = time.FixedZone("PKT", 5*3600)

// synthHome generates hourly load for a home whose evening AC use grows with
// temperature. Ending at the current hour mirrors production, where the model
// is always trained on the most recent history.
func synthHome(days int, rng *rand.Rand) []LoadObs {
	end := time.Now().UTC().Truncate(time.Hour)
	start := end.Add(-time.Duration(days) * 24 * time.Hour)
	var out []LoadObs
	for t := start; t.Before(end); t = t.Add(time.Hour) {
		h := float64(t.In(pkt).Hour()) + 0.5
		day := t.Sub(start).Hours() / 24
		temp := 30 + 6*math.Sin(2*math.Pi*(h-9)/24) + 3*math.Sin(day) // diurnal + weather swings
		evening := math.Exp(-0.5 * math.Pow((h-21)/2, 2))
		load := 400 + 900*evening + 70*math.Max(0, temp-24)*(0.5+evening) + 40*rng.NormFloat64()
		out = append(out, LoadObs{Start: t, LoadW: load, TempC: temp})
	}
	return out
}

func TestLoadNoHistoryUsesDefaultProfile(t *testing.T) {
	m := TrainLoad(nil, pkt)
	if m.Kind != LoadKindDefaultProfile {
		t.Fatalf("kind = %s, want %s", m.Kind, LoadKindDefaultProfile)
	}
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, pkt)
	evening, _, _ := m.Predict(day.Add(21*time.Hour), 30)
	dawn, _, _ := m.Predict(day.Add(4*time.Hour), 30)
	if evening <= dawn {
		t.Fatalf("default profile evening %.0f W should exceed dawn %.0f W", evening, dawn)
	}
}

func TestLoadOneDayUsesHourlyMean(t *testing.T) {
	m := TrainLoad(synthHome(2, rand.New(rand.NewPCG(3, 4))), pkt)
	if m.Kind != LoadKindHourlyMean {
		t.Fatalf("kind = %s, want %s", m.Kind, LoadKindHourlyMean)
	}
}

func TestLoadRidgeIsAccurateAndTemperatureAware(t *testing.T) {
	m := TrainLoad(synthHome(21, rand.New(rand.NewPCG(5, 6))), pkt)
	if m.Kind != LoadKindRidge {
		t.Fatalf("kind = %s, want %s", m.Kind, LoadKindRidge)
	}
	if m.HoldoutMAPE == nil || *m.HoldoutMAPE > 0.12 {
		t.Fatalf("holdout MAPE = %v, want < 12%%", m.HoldoutMAPE)
	}

	// Local midnight (Truncate(24h) would truncate in UTC, i.e. 05:00 PKT).
	now := time.Now().In(pkt)
	tomorrow := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, pkt)
	evening := tomorrow.Add(21 * time.Hour)
	cool, _, _ := m.Predict(evening, 26)
	hot, lo, hi := m.Predict(evening, 40)
	if hot <= cool {
		t.Errorf("hot evening (%.0f W) should need more power than cool evening (%.0f W)", hot, cool)
	}
	if !(lo < hot && hot < hi) {
		t.Errorf("interval [%.0f, %.0f] should contain median %.0f", lo, hi, hot)
	}
	dawn, _, _ := m.Predict(tomorrow.Add(4*time.Hour), 30)
	if dawn >= cool {
		t.Errorf("dawn (%.0f W) should be below evening (%.0f W)", dawn, cool)
	}
}
