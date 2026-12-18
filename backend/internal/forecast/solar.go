// Package forecast predicts a home's solar generation and household load
// for the next 48 hours.
//
// Solar: a physics model (sun position -> plane-of-array irradiance -> cell
// temperature -> AC power) driven by Open-Meteo irradiance, multiplied by a
// per-home calibration learned from the home's own telemetry (captures
// shading, soiling, panel degradation and nameplate optimism).
//
// Load: ridge regression on calendar, temperature and lagged-load features,
// with graceful fallbacks for homes that have little history.
package forecast

import (
	"math"
	"time"

	"github.com/MuaazTasawar/watt/backend/internal/home"
	"github.com/MuaazTasawar/watt/backend/internal/weather"
)

// Physical constants and typical system losses.
const (
	systemDerate = 0.86   // inverter, wiring, soiling, mismatch
	tempCoeff    = -0.004 // power change per °C above 25 °C (crystalline silicon)
	noctC        = 45.0   // nominal operating cell temperature
	albedo       = 0.2    // ground reflectance
	deg          = math.Pi / 180
)

// PVSystem holds what the physics model needs about a home.
type PVSystem struct {
	Lat, Lon      float64
	KWp           float64
	TiltDeg       float64
	AzimuthDeg    float64 // compass bearing the panels face; 180 = south
	InverterMaxKW float64
}

// SystemFromHome builds a PVSystem from a home's specs.
func SystemFromHome(h *home.Home) PVSystem {
	return PVSystem{
		Lat: h.Lat, Lon: h.Lon, KWp: h.PVKWp, TiltDeg: h.PanelTiltDeg,
		AzimuthDeg: h.PanelAzimuthDeg, InverterMaxKW: h.InverterMaxKW,
	}
}

// SunPosition is the sun's apparent position.
type SunPosition struct {
	ZenithDeg  float64 // 0 = overhead, >90 = below horizon
	AzimuthDeg float64 // compass bearing, 0 = north, 90 = east
}

// ElevationDeg is 90 - zenith.
func (s SunPosition) ElevationDeg() float64 { return 90 - s.ZenithDeg }

// SolarPosition computes the sun's position using the NOAA general solar
// position equations (accurate to well under a degree, plenty for PV).
func SolarPosition(t time.Time, lat, lon float64) SunPosition {
	t = t.UTC()
	hour := float64(t.Hour()) + float64(t.Minute())/60 + float64(t.Second())/3600
	gamma := 2 * math.Pi / 365 * (float64(t.YearDay()-1) + (hour-12)/24)

	eqTime := 229.18 * (0.000075 + 0.001868*math.Cos(gamma) - 0.032077*math.Sin(gamma) -
		0.014615*math.Cos(2*gamma) - 0.040849*math.Sin(2*gamma)) // minutes
	decl := 0.006918 - 0.399912*math.Cos(gamma) + 0.070257*math.Sin(gamma) -
		0.006758*math.Cos(2*gamma) + 0.000907*math.Sin(2*gamma) -
		0.002697*math.Cos(3*gamma) + 0.00148*math.Sin(3*gamma) // radians

	trueSolarMin := hour*60 + eqTime + 4*lon
	hourAngle := (trueSolarMin/4 - 180) * deg
	phi := lat * deg

	cosZ := math.Sin(phi)*math.Sin(decl) + math.Cos(phi)*math.Cos(decl)*math.Cos(hourAngle)
	zenith := math.Acos(math.Max(-1, math.Min(1, cosZ)))

	// Azimuth measured from south (positive west), then converted to compass.
	azSouth := math.Atan2(math.Sin(hourAngle), math.Cos(hourAngle)*math.Sin(phi)-math.Tan(decl)*math.Cos(phi))
	az := math.Mod(azSouth/deg+180, 360)
	if az < 0 {
		az += 360
	}
	return SunPosition{ZenithDeg: zenith / deg, AzimuthDeg: az}
}

// POA transposes horizontal irradiance onto the tilted panel plane using the
// isotropic-sky (Liu-Jordan) model: beam + sky diffuse + ground-reflected.
func (s PVSystem) POA(sun SunPosition, ghi, dni, dhi float64) float64 {
	if ghi <= 0 {
		return 0
	}
	beta := s.TiltDeg * deg
	if sun.ZenithDeg > 88 {
		// Sun at/below the horizon at the slot midpoint (sunrise/sunset hour):
		// the geometry is unreliable, so use horizontal irradiance as-is.
		return ghi
	}
	z := sun.ZenithDeg * deg
	cosAOI := math.Cos(z)*math.Cos(beta) +
		math.Sin(z)*math.Sin(beta)*math.Cos((sun.AzimuthDeg-s.AzimuthDeg)*deg)
	beam := dni * math.Max(cosAOI, 0)
	skyDiffuse := dhi * (1 + math.Cos(beta)) / 2
	ground := ghi * albedo * (1 - math.Cos(beta)) / 2
	return math.Max(0, beam+skyDiffuse+ground)
}

// Estimate returns the physics-only AC power for a weather hour (unclipped,
// uncalibrated) and the sun's zenith at the slot midpoint.
func (s PVSystem) Estimate(w weather.Hour) (watts, zenithDeg float64) {
	mid := w.Start.Add(30 * time.Minute)
	sun := SolarPosition(mid, s.Lat, s.Lon)
	poa := s.POA(sun, w.GHI, w.DNI, w.DHI)
	if poa <= 0 {
		return 0, sun.ZenithDeg
	}
	cellTemp := w.TempC + poa*(noctC-20)/800
	dc := s.KWp * 1000 * (poa / 1000) * (1 + tempCoeff*(cellTemp-25))
	return math.Max(0, dc*systemDerate), sun.ZenithDeg
}

// Clip limits power to the inverter's AC rating.
func (s PVSystem) Clip(watts float64) float64 {
	if s.InverterMaxKW <= 0 {
		return watts
	}
	return math.Min(watts, s.InverterMaxKW*1000)
}

// ---- Calibration ----

// Calibration scales the physics model to match what this home actually
// produces. Separate factors per sun-elevation band capture effects like
// morning/evening shading from neighbouring buildings or water tanks.
type Calibration struct {
	Global     float64    `json:"global"`
	Bins       [3]float64 `json:"bins"` // elevation <15°, 15-35°, >35°
	TrainedKWh float64    `json:"trained_kwh"`
	Hours      int        `json:"hours"`
	// Warning is set when the learned factor is so far from 1 that the home's
	// specs or hardware are likely wrong; the app surfaces it to the user.
	Warning string `json:"warning,omitempty"`
}

// CalPair is one hour of modelled vs actual PV (mean watts over the hour).
type CalPair struct {
	ModelW, ActualW, ZenithDeg float64
}

// DefaultCalibration trusts the physics model as-is.
func DefaultCalibration() Calibration {
	return Calibration{Global: 1, Bins: [3]float64{1, 1, 1}}
}

func elevationBin(zenithDeg float64) int {
	switch el := 90 - zenithDeg; {
	case el < 15:
		return 0
	case el < 35:
		return 1
	default:
		return 2
	}
}

// Prior strengths (kWh) for Bayesian shrinkage: with little data the factors
// stay close to 1 (global) or to the global factor (bins).
const (
	globalPriorKWh = 5.0
	binPriorKWh    = 2.0
)

// FitCalibration estimates calibration factors from modelled/actual pairs.
// Energy-weighted ratios with shrinkage are robust to noisy individual hours.
func FitCalibration(pairs []CalPair) Calibration {
	var sumA, sumM float64
	var binA, binM [3]float64
	for _, p := range pairs {
		a, m := p.ActualW/1000, p.ModelW/1000 // kWh for a one-hour slot
		sumA += a
		sumM += m
		b := elevationBin(p.ZenithDeg)
		binA[b] += a
		binM[b] += m
	}
	c := Calibration{TrainedKWh: sumA, Hours: len(pairs)}
	c.Global = clampF((sumA+globalPriorKWh)/(sumM+globalPriorKWh), 0.3, 1.3)
	for b := 0; b < 3; b++ {
		c.Bins[b] = clampF((binA[b]+binPriorKWh*c.Global)/(binM[b]+binPriorKWh), 0.2, 1.4)
	}
	if sumA >= 20 { // only warn with enough evidence (~4 sunny days for 5 kWp)
		switch {
		case c.Global >= 1.25:
			c.Warning = "Panels produce far more than expected: check the panel capacity (pv_kwp), tilt and direction in your home settings."
		case c.Global <= 0.6:
			c.Warning = "Panels produce far less than expected: possible shading, heavy dust, a faulty string, or wrong panel capacity in settings."
		}
	}
	return c
}

// Factor returns the multiplier for a given sun zenith.
func (c Calibration) Factor(zenithDeg float64) float64 {
	return c.Bins[elevationBin(zenithDeg)]
}

func clampF(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }
