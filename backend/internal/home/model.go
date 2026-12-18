// Package home manages homes and the specs of their solar + battery systems.
package home

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Home is a site with a PV array, an inverter and (optionally) a battery.
type Home struct {
	ID                    string    `json:"id"`
	OwnerID               string    `json:"-"`
	Name                  string    `json:"name"`
	Lat                   float64   `json:"lat"`
	Lon                   float64   `json:"lon"`
	Timezone              string    `json:"timezone"`
	PVKWp                 float64   `json:"pv_kwp"`
	PanelTiltDeg          float64   `json:"panel_tilt_deg"`
	PanelAzimuthDeg       float64   `json:"panel_azimuth_deg"`
	BatteryKWh            float64   `json:"battery_kwh"`
	BatteryMaxChargeKW    float64   `json:"battery_max_charge_kw"`
	BatteryMaxDischargeKW float64   `json:"battery_max_discharge_kw"`
	BatteryMinSoC         float64   `json:"battery_min_soc"`
	BatteryRoundTripEff   float64   `json:"battery_round_trip_eff"`
	InverterMaxKW         float64   `json:"inverter_max_kw"`
	RegisterMap           string    `json:"register_map"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

// Location returns the home's time zone (UTC if it somehow fails to load).
func (h *Home) Location() *time.Location {
	loc, err := time.LoadLocation(h.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// HasBattery reports whether the system has usable battery storage.
func (h *Home) HasBattery() bool { return h.BatteryKWh > 0 }

// Spec is the client-supplied description of a home's system.
// Optional fields (pointers) fall back to sensible defaults for Pakistan.
type Spec struct {
	Name                  string   `json:"name"`
	Lat                   float64  `json:"lat"`
	Lon                   float64  `json:"lon"`
	Timezone              *string  `json:"timezone,omitempty"`
	PVKWp                 float64  `json:"pv_kwp"`
	PanelTiltDeg          *float64 `json:"panel_tilt_deg,omitempty"`
	PanelAzimuthDeg       *float64 `json:"panel_azimuth_deg,omitempty"`
	BatteryKWh            float64  `json:"battery_kwh"`
	BatteryMaxChargeKW    float64  `json:"battery_max_charge_kw"`
	BatteryMaxDischargeKW float64  `json:"battery_max_discharge_kw"`
	BatteryMinSoC         *float64 `json:"battery_min_soc,omitempty"`
	BatteryRoundTripEff   *float64 `json:"battery_round_trip_eff,omitempty"`
	InverterMaxKW         float64  `json:"inverter_max_kw"`
	RegisterMap           *string  `json:"register_map,omitempty"`
}

var registerMapRe = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// normalize applies defaults and validates; it returns a fully-populated Home
// (without ID/owner/timestamps).
func (s Spec) normalize() (Home, error) {
	h := Home{
		Name:                  strings.TrimSpace(s.Name),
		Lat:                   s.Lat,
		Lon:                   s.Lon,
		Timezone:              deref(s.Timezone, "Asia/Karachi"),
		PVKWp:                 s.PVKWp,
		PanelTiltDeg:          deref(s.PanelTiltDeg, 20),
		PanelAzimuthDeg:       deref(s.PanelAzimuthDeg, 180),
		BatteryKWh:            s.BatteryKWh,
		BatteryMaxChargeKW:    s.BatteryMaxChargeKW,
		BatteryMaxDischargeKW: s.BatteryMaxDischargeKW,
		BatteryMinSoC:         deref(s.BatteryMinSoC, 20),
		BatteryRoundTripEff:   deref(s.BatteryRoundTripEff, 0.9),
		InverterMaxKW:         s.InverterMaxKW,
		RegisterMap:           deref(s.RegisterMap, "generic_hybrid"),
	}

	var errs []error
	check := func(ok bool, msg string) {
		if !ok {
			errs = append(errs, errors.New(msg))
		}
	}
	check(h.Name != "" && len(h.Name) <= 80, "name must be 1-80 characters")
	check(h.Lat >= -90 && h.Lat <= 90, "lat must be between -90 and 90")
	check(h.Lon >= -180 && h.Lon <= 180, "lon must be between -180 and 180")
	if _, err := time.LoadLocation(h.Timezone); err != nil || h.Timezone == "" {
		errs = append(errs, fmt.Errorf("unknown timezone %q", h.Timezone))
	}
	check(h.PVKWp > 0 && h.PVKWp <= 1000, "pv_kwp must be in (0, 1000]")
	check(h.PanelTiltDeg >= 0 && h.PanelTiltDeg <= 90, "panel_tilt_deg must be in [0, 90]")
	check(h.PanelAzimuthDeg >= 0 && h.PanelAzimuthDeg < 360, "panel_azimuth_deg must be in [0, 360)")
	check(h.BatteryKWh >= 0 && h.BatteryKWh <= 1000, "battery_kwh must be in [0, 1000]")
	if h.BatteryKWh > 0 {
		check(h.BatteryMaxChargeKW > 0, "battery_max_charge_kw must be > 0 when a battery is present")
		check(h.BatteryMaxDischargeKW > 0, "battery_max_discharge_kw must be > 0 when a battery is present")
	}
	check(h.BatteryMaxChargeKW >= 0 && h.BatteryMaxDischargeKW >= 0, "battery power limits must be >= 0")
	check(h.BatteryMinSoC >= 0 && h.BatteryMinSoC <= 90, "battery_min_soc must be in [0, 90] percent")
	check(h.BatteryRoundTripEff > 0.5 && h.BatteryRoundTripEff <= 1, "battery_round_trip_eff must be in (0.5, 1]")
	check(h.InverterMaxKW > 0 && h.InverterMaxKW <= 1000, "inverter_max_kw must be in (0, 1000]")
	check(registerMapRe.MatchString(h.RegisterMap), "register_map must match [a-z0-9_]{1,64}")
	if len(errs) == 0 {
		return h, nil
	}
	msgs := make([]string, len(errs))
	for i, e := range errs {
		msgs[i] = e.Error()
	}
	return h, errors.New(strings.Join(msgs, "; "))
}

func deref[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}

type homeKey struct{}

// FromContext returns the home loaded by the ownership middleware.
func FromContext(ctx context.Context) *Home {
	h, _ := ctx.Value(homeKey{}).(*Home)
	return h
}

// WithHome stores h in ctx.
func WithHome(ctx context.Context, h *Home) context.Context {
	return context.WithValue(ctx, homeKey{}, h)
}
