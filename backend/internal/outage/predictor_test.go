package outage

import (
	"math"
	"testing"
	"time"
)

var pkt = time.FixedZone("PKT", 5*3600)

// now is Wednesday 2026-12-16 08:10 PKT.
var now = time.Date(2026, 12, 16, 3, 10, 0, 0, time.UTC)

func slotAt(p Prediction, localHour int) float64 {
	for _, s := range p.Slots {
		if s.Start.In(pkt).Hour() == localHour {
			return s.POutage
		}
	}
	return math.NaN()
}

// schedule builds 28 days of hourly observations for `homes` homes where the
// grid is down during the given local hours every day.
func schedule(homes int, downHours map[int]bool) []Observation {
	var obs []Observation
	start := now.Truncate(time.Hour).Add(-28 * 24 * time.Hour)
	for t := start; t.Before(now.Truncate(time.Hour)); t = t.Add(time.Hour) {
		down := 0.0
		if downHours[t.In(pkt).Hour()] {
			down = 1
		}
		for i := 0; i < homes; i++ {
			obs = append(obs, Observation{Start: t, DownFraction: down})
		}
	}
	return obs
}

func TestNoDataFallsBackToNationalPrior(t *testing.T) {
	p := Predict(PredictInput{Now: now, Loc: pkt, Horizon: 48})
	if len(p.Slots) != 48 {
		t.Fatalf("got %d slots, want 48", len(p.Slots))
	}
	for _, s := range p.Slots {
		if math.Abs(s.POutage-nationalPrior) > 0.001 {
			t.Fatalf("slot %s p=%.3f, want national prior %.2f", s.Start, s.POutage, nationalPrior)
		}
	}
	if p.Confidence != "low" {
		t.Errorf("confidence = %s, want low", p.Confidence)
	}
}

func TestLearnsDailySheddingSchedule(t *testing.T) {
	obs := schedule(5, map[int]bool{18: true, 19: true}) // 6-8 pm every day
	p := Predict(PredictInput{Now: now, Loc: pkt, Observations: obs, Horizon: 48})
	evening, morning := slotAt(p, 18), slotAt(p, 10)
	if evening < 0.85 {
		t.Errorf("p(outage at 18:00) = %.3f, want > 0.85", evening)
	}
	if morning > 0.05 {
		t.Errorf("p(outage at 10:00) = %.3f, want < 0.05", morning)
	}
	if p.Confidence != "high" {
		t.Errorf("confidence = %s, want high", p.Confidence)
	}
	// ~2 outage hours per day expected.
	if p.ExpectedOutageHours24 < 1.5 || p.ExpectedOutageHours24 > 2.6 {
		t.Errorf("expected outage hours/24h = %.1f, want ≈ 2", p.ExpectedOutageHours24)
	}
}

func TestSingleObservationIsShrunk(t *testing.T) {
	obs := []Observation{{Start: now.Add(-24 * time.Hour).Truncate(time.Hour), DownFraction: 1}}
	p := Predict(PredictInput{Now: now, Loc: pkt, Observations: obs, Horizon: 48})
	for _, s := range p.Slots {
		if s.POutage > 0.5 {
			t.Fatalf("one outage hour produced p=%.2f at %s: not enough shrinkage", s.POutage, s.Start)
		}
	}
}

func TestOngoingOutageRaisesNearTermThenDecays(t *testing.T) {
	obs := schedule(5, map[int]bool{18: true}) // normally the grid is up at 08:00
	quiet := Predict(PredictInput{Now: now, Loc: pkt, Observations: obs, Horizon: 48})
	live := Predict(PredictInput{Now: now, Loc: pkt, Observations: obs, OwnDown: true, Horizon: 48})

	if !live.OngoingOutage {
		t.Fatal("expected ongoing_outage")
	}
	if live.Slots[0].POutage < 0.6 {
		t.Errorf("current hour p=%.3f during an outage, want > 0.6", live.Slots[0].POutage)
	}
	if live.Slots[0].POutage <= quiet.Slots[0].POutage {
		t.Error("live outage should raise the current hour's probability")
	}
	if live.Slots[0].POutage <= live.Slots[2].POutage {
		t.Error("live evidence should decay over the following hours")
	}
	// A day later the live signal has fully decayed back to the baseline.
	if d := math.Abs(live.Slots[24].POutage - quiet.Slots[24].POutage); d > 0.01 {
		t.Errorf("24h ahead differs by %.3f, want ≈ 0", d)
	}
}

func TestNeighboursDownCountsAsLiveEvidence(t *testing.T) {
	p := Predict(PredictInput{Now: now, Loc: pkt, AreaDownFrac: 0.8, Horizon: 6})
	if !p.OngoingOutage || p.Slots[0].POutage < 0.5 {
		t.Fatalf("80%% of neighbours down: ongoing=%v p0=%.3f", p.OngoingOutage, p.Slots[0].POutage)
	}
	weak := Predict(PredictInput{Now: now, Loc: pkt, AreaDownFrac: 0.2, Horizon: 6})
	if weak.OngoingOutage {
		t.Fatal("20% of neighbours down should not count as an area outage")
	}
}

func TestTypicalDurationLearnedFromEvents(t *testing.T) {
	durations := make([]float64, 50)
	for i := range durations {
		durations[i] = 120
	}
	p := Predict(PredictInput{Now: now, Loc: pkt, DurationsMin: durations, Horizon: 1})
	if p.TypicalDurationMin < 110 || p.TypicalDurationMin > 120 {
		t.Fatalf("typical duration = %.0f, want ≈ 118", p.TypicalDurationMin)
	}
}
