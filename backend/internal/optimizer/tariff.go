// Package optimizer schedules a home battery hour by hour to minimise the
// expected cost of electricity, including the cost of being caught by a power
// outage with an empty battery.
package optimizer

import (
	"errors"
	"time"
)

// Tariff is a time-of-use electricity tariff with net-metering export.
// Rates are per kWh in the home's currency (PKR by default). Peak hours are
// local time, [PeakStartHour, PeakEndHour); a window may wrap past midnight.
type Tariff struct {
	ImportOffPeak float64 `json:"import_offpeak_rate"`
	ImportPeak    float64 `json:"import_peak_rate"`
	PeakStartHour int     `json:"peak_start_hour"`
	PeakEndHour   int     `json:"peak_end_hour"`
	Export        float64 `json:"export_rate"`
}

// Validate checks the tariff for impossible values.
func (t Tariff) Validate() error {
	var errs []error
	if t.ImportOffPeak < 0 || t.ImportPeak < 0 || t.Export < 0 {
		errs = append(errs, errors.New("rates must be >= 0"))
	}
	if t.ImportOffPeak > 1000 || t.ImportPeak > 1000 || t.Export > 1000 {
		errs = append(errs, errors.New("rates must be <= 1000 per kWh"))
	}
	if t.PeakStartHour < 0 || t.PeakStartHour > 23 || t.PeakEndHour < 0 || t.PeakEndHour > 24 {
		errs = append(errs, errors.New("peak hours must be within 0-24"))
	}
	if t.Export > t.ImportOffPeak && t.Export > t.ImportPeak {
		errs = append(errs, errors.New("export rate above every import rate is not a valid tariff"))
	}
	return errors.Join(errs...)
}

// IsPeak reports whether local time t falls in the peak window.
func (t Tariff) IsPeak(local time.Time) bool {
	h := local.Hour()
	switch {
	case t.PeakStartHour == t.PeakEndHour:
		return false
	case t.PeakStartHour < t.PeakEndHour:
		return h >= t.PeakStartHour && h < t.PeakEndHour
	default: // wraps midnight, e.g. 22 -> 2
		return h >= t.PeakStartHour || h < t.PeakEndHour
	}
}

// ImportPrice is the price of importing 1 kWh at local time t.
func (t Tariff) ImportPrice(local time.Time) float64 {
	if t.IsPeak(local) {
		return t.ImportPeak
	}
	return t.ImportOffPeak
}
