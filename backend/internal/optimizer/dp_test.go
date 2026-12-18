package optimizer

import (
	"math"
	"testing"
	"time"
)

var t0 = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

func battery(initial float64) Battery {
	return Battery{CapacityKWh: 10, MinSoCPct: 20, MaxChargeKW: 5, MaxDischargeKW: 5, RoundTripEff: 0.9, InitialSoCPct: initial}
}

// flat builds `hours` slots with constant load, no PV and a fixed price.
func flat(hours int, load, price float64) []Slot {
	s := make([]Slot, hours)
	for i := range s {
		s[i] = Slot{Start: t0.Add(time.Duration(i) * time.Hour), Hours: 1, LoadKWh: load, ImportPrice: price, ExportPrice: 5}
	}
	return s
}

func socAt(r Result, hour int) float64 { return r.Steps[hour].SoCStartPct }

func TestPeakArbitrageSavesEnergyForPeak(t *testing.T) {
	slots := flat(24, 1, 20)
	for h := 18; h < 22; h++ {
		slots[h].ImportPrice = 80
	}
	r, err := Optimize(Input{Battery: battery(60), Slots: slots, Costs: Costs{OutageCostPerKWh: 150, WearPerKWh: 2}})
	if err != nil {
		t.Fatal(err)
	}
	// Self-use would drain the battery overnight at the cheap rate; the plan
	// should still have energy when the expensive peak starts.
	if socAt(r, 18) < 40 {
		t.Errorf("SoC at start of peak = %.0f%%, want >= 40%%", socAt(r, 18))
	}
	if r.Steps[19].Action == ActionHold || r.Steps[19].BatteryACKW >= 0 {
		t.Errorf("hour 19 should discharge, got %s (%.2f kW)", r.Steps[19].Action, r.Steps[19].BatteryACKW)
	}
	if r.Savings <= 0 {
		t.Errorf("savings = %.2f, want > 0", r.Savings)
	}
}

func TestHoldsReserveBeforeLikelyOutage(t *testing.T) {
	costs := Costs{OutageCostPerKWh: 150, WearPerKWh: 2}
	calm := flat(12, 1, 40)
	risky := flat(12, 1, 40)
	for h := 6; h < 9; h++ {
		risky[h].POutage = 0.9
	}
	rc, err := Optimize(Input{Battery: battery(80), Slots: calm, Costs: costs})
	if err != nil {
		t.Fatal(err)
	}
	rr, err := Optimize(Input{Battery: battery(80), Slots: risky, Costs: costs})
	if err != nil {
		t.Fatal(err)
	}
	// The reserve must carry the house through the three likely outage hours
	// (3 kWh): usable = (SoC - 5% cut-off) * 10 kWh * sqrt(0.9) >= 3 kWh
	// => SoC >= ~36.6%. Holding much more would waste money.
	usable := (socAt(rr, 6) - hardFloorPct) / 100 * 10 * math.Sqrt(0.9)
	if usable < 2.95 {
		t.Fatalf("reserve before outage = %.0f%% (%.2f kWh usable), want >= 3 kWh", socAt(rr, 6), usable)
	}
	if socAt(rr, 6) <= socAt(rc, 6) {
		t.Fatalf("SoC before predicted outage %.0f%% should exceed the no-risk plan's %.0f%%", socAt(rr, 6), socAt(rc, 6))
	}
	if socAt(rr, 6) > 50 {
		t.Errorf("reserve %.0f%% is far more than the outage needs", socAt(rr, 6))
	}
	// Covering the house from the battery beforehand is fine; draining it
	// faster than the house needs (exporting) ahead of an outage is not.
	for h := 0; h < 6; h++ {
		if rr.Steps[h].GridKWh < -0.01 {
			t.Errorf("hour %d exports %.2f kWh ahead of a likely outage", h, -rr.Steps[h].GridKWh)
		}
	}
}

func TestStoresSolarSurplusInsteadOfCheapExport(t *testing.T) {
	slots := flat(24, 0.5, 40)
	for h := 9; h < 15; h++ {
		slots[h].PVKWh = 3
	}
	r, err := Optimize(Input{Battery: battery(20), Slots: slots, Costs: Costs{OutageCostPerKWh: 150, WearPerKWh: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if socAt(r, 15) < 80 {
		t.Errorf("SoC after sunny hours = %.0f%%, want >= 80%% (store surplus, don't export at 5)", socAt(r, 15))
	}
}

func TestRespectsLimits(t *testing.T) {
	slots := flat(48, 2, 30)
	for h := 0; h < 48; h += 7 {
		slots[h].ImportPrice = 90
		slots[h].POutage = 0.5
	}
	b := battery(50)
	r, err := Optimize(Input{Battery: b, Slots: slots, Costs: Costs{OutageCostPerKWh: 200, WearPerKWh: 3}})
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range r.Steps {
		if s.SoCEndPct < b.MinSoCPct-1e-9 || s.SoCEndPct > 100 {
			t.Fatalf("step %d SoC %.1f%% outside [%.0f, 100]", i, s.SoCEndPct, b.MinSoCPct)
		}
		if s.BatteryACKW > b.MaxChargeKW+1e-6 || -s.BatteryACKW > b.MaxDischargeKW+1e-6 {
			t.Fatalf("step %d battery power %.2f kW exceeds limits", i, s.BatteryACKW)
		}
		if i > 0 && math.Abs(s.SoCStartPct-r.Steps[i-1].SoCEndPct) > 1e-9 {
			t.Fatalf("step %d SoC does not continue from step %d", i, i-1)
		}
	}
}

func TestNeverWorseThanSelfUse(t *testing.T) {
	scenarios := [][]Slot{flat(24, 1, 40), flat(24, 0.2, 10)}
	sunny := flat(24, 1, 45)
	for h := 8; h < 16; h++ {
		sunny[h].PVKWh = 4
	}
	scenarios = append(scenarios, sunny)
	for i, slots := range scenarios {
		r, err := Optimize(Input{Battery: battery(50), Slots: slots, Costs: Costs{OutageCostPerKWh: 150, WearPerKWh: 2}})
		if err != nil {
			t.Fatal(err)
		}
		// Allow for the 1% SoC discretisation.
		if r.ExpectedCost > r.BaselineCost+0.5 {
			t.Errorf("scenario %d: optimised %.2f worse than self-use %.2f", i, r.ExpectedCost, r.BaselineCost)
		}
	}
}

func TestPrefersSelfUseWhenNothingToGain(t *testing.T) {
	// Flat price, no outage risk: there is nothing to optimise, so every hour
	// should be plain self-use (no needless commands to the inverter).
	slots := flat(24, 1, 40)
	for h := 9; h < 15; h++ {
		slots[h].PVKWh = 3
	}
	r, err := Optimize(Input{Battery: battery(50), Slots: slots, Costs: Costs{OutageCostPerKWh: 150, WearPerKWh: 2}})
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range r.Steps {
		if s.Action != ActionSelfUse {
			t.Errorf("hour %d: action %s, want self_use", i, s.Action)
		}
	}
}

func TestHoldIsLabelledHold(t *testing.T) {
	// Battery should sit idle through cheap hours and discharge at the peak.
	slots := flat(8, 1, 20)
	for h := 5; h < 8; h++ {
		slots[h].ImportPrice = 90
	}
	r, err := Optimize(Input{Battery: battery(50), Slots: slots, Costs: Costs{OutageCostPerKWh: 150, WearPerKWh: 2}})
	if err != nil {
		t.Fatal(err)
	}
	for h := 0; h < 2; h++ {
		if s := r.Steps[h]; s.Action != ActionHold || s.SoCEndPct != s.SoCStartPct {
			t.Errorf("hour %d: %s %.0f->%.0f%%, want hold at constant SoC", h, s.Action, s.SoCStartPct, s.SoCEndPct)
		}
	}
}

func TestStartingBelowMinimumIsAllowed(t *testing.T) {
	r, err := Optimize(Input{Battery: battery(8), Slots: flat(6, 1, 40), Costs: Costs{OutageCostPerKWh: 150, WearPerKWh: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Steps[0].SoCStartPct != 8 {
		t.Fatalf("first step SoC = %.0f, want 8", r.Steps[0].SoCStartPct)
	}
}

func TestRejectsInvalidInput(t *testing.T) {
	bad := battery(50)
	bad.CapacityKWh = 0
	if _, err := Optimize(Input{Battery: bad, Slots: flat(2, 1, 1)}); err == nil {
		t.Error("expected error for zero capacity")
	}
	if _, err := Optimize(Input{Battery: battery(50)}); err == nil {
		t.Error("expected error for no slots")
	}
	s := flat(2, 1, 1)
	s[1].POutage = 1.5
	if _, err := Optimize(Input{Battery: battery(50), Slots: s}); err == nil {
		t.Error("expected error for probability > 1")
	}
}

func TestTariffPeakWindows(t *testing.T) {
	day := Tariff{ImportOffPeak: 40, ImportPeak: 55, PeakStartHour: 18, PeakEndHour: 22}
	wrap := Tariff{ImportOffPeak: 40, ImportPeak: 55, PeakStartHour: 22, PeakEndHour: 2}
	at := func(h int) time.Time { return time.Date(2026, 1, 1, h, 30, 0, 0, time.UTC) }
	cases := []struct {
		t    Tariff
		hour int
		peak bool
	}{
		{day, 17, false}, {day, 18, true}, {day, 21, true}, {day, 22, false},
		{wrap, 21, false}, {wrap, 23, true}, {wrap, 1, true}, {wrap, 2, false},
	}
	for _, c := range cases {
		if got := c.t.IsPeak(at(c.hour)); got != c.peak {
			t.Errorf("tariff %d-%d hour %d: peak=%v, want %v", c.t.PeakStartHour, c.t.PeakEndHour, c.hour, got, c.peak)
		}
	}
	if day.ImportPrice(at(19)) != 55 || day.ImportPrice(at(9)) != 40 {
		t.Error("ImportPrice picks the wrong rate")
	}
	if err := (Tariff{ImportOffPeak: 10, ImportPeak: 10, Export: 50}).Validate(); err == nil {
		t.Error("expected error when export exceeds every import rate")
	}
}
