package forecast

import (
	"math"
	"testing"
	"time"

	"github.com/MuaazTasawar/watt/backend/internal/weather"
)

const lahoreLat, lahoreLon = 31.5204, 74.3587

func TestSolarNoonElevationAtSummerSolstice(t *testing.T) {
	// Expected max elevation = 90 - lat + declination(23.44) ≈ 81.9°.
	day := time.Date(2026, 6, 21, 0, 0, 0, 0, time.UTC)
	best := 0.0
	for m := 0; m < 24*60; m++ {
		el := SolarPosition(day.Add(time.Duration(m)*time.Minute), lahoreLat, lahoreLon).ElevationDeg()
		best = math.Max(best, el)
	}
	if math.Abs(best-81.9) > 0.7 {
		t.Fatalf("max elevation = %.2f°, want ≈ 81.9°", best)
	}
}

func TestSunBelowHorizonAtNight(t *testing.T) {
	// 00:00 PKT = 19:00 UTC the previous day.
	night := time.Date(2026, 3, 20, 19, 0, 0, 0, time.UTC)
	if el := SolarPosition(night, lahoreLat, lahoreLon).ElevationDeg(); el > -20 {
		t.Fatalf("midnight elevation = %.1f°, want well below horizon", el)
	}
}

func TestAzimuthEastMorningWestAfternoon(t *testing.T) {
	morning := time.Date(2026, 3, 20, 3, 0, 0, 0, time.UTC)    // 08:00 PKT
	afternoon := time.Date(2026, 3, 20, 11, 0, 0, 0, time.UTC) // 16:00 PKT
	am := SolarPosition(morning, lahoreLat, lahoreLon).AzimuthDeg
	pm := SolarPosition(afternoon, lahoreLat, lahoreLon).AzimuthDeg
	if am < 60 || am > 150 {
		t.Errorf("morning azimuth = %.1f°, want east-ish (60-150)", am)
	}
	if pm < 210 || pm > 300 {
		t.Errorf("afternoon azimuth = %.1f°, want west-ish (210-300)", pm)
	}
}

func testSystem() PVSystem {
	return PVSystem{Lat: lahoreLat, Lon: lahoreLon, KWp: 5, TiltDeg: 20, AzimuthDeg: 180, InverterMaxKW: 6}
}

func TestEstimateNightIsZero(t *testing.T) {
	w := weather.Hour{Start: time.Date(2026, 6, 21, 20, 0, 0, 0, time.UTC), TempC: 30}
	if p, _ := testSystem().Estimate(w); p != 0 {
		t.Fatalf("night power = %.1f W, want 0", p)
	}
}

func TestEstimateClearNoonIsPlausible(t *testing.T) {
	// 07:00 UTC = 12:00 PKT, near solar noon.
	w := weather.Hour{Start: time.Date(2026, 4, 15, 7, 0, 0, 0, time.UTC), GHI: 900, DNI: 850, DHI: 100, TempC: 25}
	p, zen := testSystem().Estimate(w)
	if zen > 40 {
		t.Fatalf("noon zenith = %.1f°, unexpected", zen)
	}
	// A 5 kWp array in strong sun typically delivers 3.3-4.6 kW AC.
	if p < 3300 || p > 4600 {
		t.Fatalf("clear-noon power = %.0f W, want 3300-4600 W", p)
	}
}

func TestHotCellsProduceLess(t *testing.T) {
	base := weather.Hour{Start: time.Date(2026, 4, 15, 7, 0, 0, 0, time.UTC), GHI: 900, DNI: 850, DHI: 100}
	cool, hot := base, base
	cool.TempC, hot.TempC = 15, 45
	pc, _ := testSystem().Estimate(cool)
	ph, _ := testSystem().Estimate(hot)
	if ph >= pc {
		t.Fatalf("hot (%.0f W) should produce less than cool (%.0f W)", ph, pc)
	}
}

func TestClipAtInverterLimit(t *testing.T) {
	s := testSystem()
	if got := s.Clip(7500); got != 6000 {
		t.Fatalf("Clip(7500) = %.0f, want 6000", got)
	}
	if got := s.Clip(4000); got != 4000 {
		t.Fatalf("Clip(4000) = %.0f, want 4000", got)
	}
}

func TestTiltedPanelsBeatFlatInWinter(t *testing.T) {
	sun := SolarPosition(time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC), lahoreLat, lahoreLon)
	tilted := PVSystem{TiltDeg: 30, AzimuthDeg: 180}
	flat := PVSystem{TiltDeg: 0, AzimuthDeg: 180}
	pt := tilted.POA(sun, 550, 750, 90)
	pf := flat.POA(sun, 550, 750, 90)
	if pt <= pf*1.1 {
		t.Fatalf("winter POA tilted=%.0f flat=%.0f, expected tilted clearly higher", pt, pf)
	}
}

func TestCalibrationLearnsUnderperformance(t *testing.T) {
	var pairs []CalPair
	for i := 0; i < 300; i++ {
		pairs = append(pairs, CalPair{ModelW: 3000, ActualW: 2400, ZenithDeg: 40})
	}
	c := FitCalibration(pairs)
	if math.Abs(c.Global-0.8) > 0.01 {
		t.Fatalf("global factor = %.3f, want ≈ 0.80", c.Global)
	}
}

func TestCalibrationDetectsLowSunShading(t *testing.T) {
	var pairs []CalPair
	for i := 0; i < 200; i++ {
		pairs = append(pairs, CalPair{ModelW: 3000, ActualW: 3000, ZenithDeg: 30}) // high sun: fine
		pairs = append(pairs, CalPair{ModelW: 800, ActualW: 320, ZenithDeg: 82})   // low sun: shaded
	}
	c := FitCalibration(pairs)
	if c.Factor(82) > 0.5 {
		t.Errorf("low-sun factor = %.2f, want ≈ 0.4", c.Factor(82))
	}
	if c.Factor(30) < 0.95 {
		t.Errorf("high-sun factor = %.2f, want ≈ 1.0", c.Factor(30))
	}
}

func TestCalibrationWarnsOnImplausibleFactor(t *testing.T) {
	var pairs []CalPair
	for i := 0; i < 100; i++ {
		pairs = append(pairs, CalPair{ModelW: 1000, ActualW: 400, ZenithDeg: 40}) // 40% of expected
	}
	if c := FitCalibration(pairs); c.Warning == "" {
		t.Fatalf("expected a warning for factor %.2f", c.Global)
	}
	if c := FitCalibration(pairs[:5]); c.Warning != "" {
		t.Fatalf("should not warn on only %.1f kWh of evidence", c.TrainedKWh)
	}
}

func TestCalibrationWithoutDataTrustsPhysics(t *testing.T) {
	c := FitCalibration(nil)
	if c.Global != 1 || c.Factor(30) != 1 {
		t.Fatalf("empty calibration = %+v, want all factors 1", c)
	}
}
