package plan

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/MuaazTasawar/watt/backend/internal/home"
	"github.com/MuaazTasawar/watt/backend/internal/optimizer"
	"github.com/MuaazTasawar/watt/backend/internal/telemetry"
)

// DaySavings is the money picture for one local day (or the total).
type DaySavings struct {
	Date              string  `json:"date"`
	LoadKWh           float64 `json:"load_kwh"`
	PVKWh             float64 `json:"pv_kwh"`
	ImportKWh         float64 `json:"import_kwh"`
	ExportKWh         float64 `json:"export_kwh"`
	CostWithoutSystem float64 `json:"cost_without_system"` // all load bought from the grid
	ActualCost        float64 `json:"actual_cost"`         // imports minus export credit
	Saved             float64 `json:"saved"`
}

// SavingsReport covers the last N days.
type SavingsReport struct {
	Days     int          `json:"days"`
	Currency string       `json:"currency"`
	Total    DaySavings   `json:"total"`
	Daily    []DaySavings `json:"daily"`
	Method   string       `json:"method"`
}

// Savings compares what the home actually paid with what it would have paid
// buying all its electricity from the grid, using the home's own tariff.
func (s *Service) Savings(ctx context.Context, h *home.Home, days int) (*SavingsReport, error) {
	settings, err := s.store.Settings(ctx, h.ID)
	if err != nil {
		return nil, err
	}
	loc := h.Location()
	now := time.Now()
	today := time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(), 0, 0, 0, 0, loc)
	from := today.AddDate(0, 0, -(days - 1))

	energy, err := s.telemetry.HourlyEnergy(ctx, h.ID, from, now)
	if err != nil {
		return nil, err
	}
	r := summarize(energy, settings.Tariff, loc)
	r.Days = days
	return r, nil
}

// summarize prices measured hourly energy and groups it by local day.
func summarize(energy []telemetry.HourEnergy, tariff optimizer.Tariff, loc *time.Location) *SavingsReport {
	byDay := map[string]*DaySavings{}
	for _, e := range energy {
		local := e.Start.In(loc)
		key := local.Format("2006-01-02")
		d, ok := byDay[key]
		if !ok {
			d = &DaySavings{Date: key}
			byDay[key] = d
		}
		price := tariff.ImportPrice(local)
		d.LoadKWh += e.LoadKWh
		d.PVKWh += e.PVKWh
		d.ImportKWh += e.ImportKWh
		d.ExportKWh += e.ExportKWh
		d.CostWithoutSystem += e.LoadKWh * price
		d.ActualCost += e.ImportKWh*price - e.ExportKWh*tariff.Export
	}

	r := &SavingsReport{
		Currency: Currency, Total: DaySavings{Date: "total"}, Daily: []DaySavings{},
		Method: "Measured energy priced with your tariff; periods without readings are left out. Baseline: all household load bought from the grid.",
	}
	for _, d := range byDay {
		d.Saved = d.CostWithoutSystem - d.ActualCost
		r.Total.LoadKWh += d.LoadKWh
		r.Total.PVKWh += d.PVKWh
		r.Total.ImportKWh += d.ImportKWh
		r.Total.ExportKWh += d.ExportKWh
		r.Total.CostWithoutSystem += d.CostWithoutSystem
		r.Total.ActualCost += d.ActualCost
		r.Total.Saved += d.Saved
		r.Daily = append(r.Daily, roundDay(*d))
	}
	sort.Slice(r.Daily, func(i, j int) bool { return r.Daily[i].Date < r.Daily[j].Date })
	r.Total = roundDay(r.Total)
	return r
}

func roundDay(d DaySavings) DaySavings {
	r := func(v float64) float64 { return math.Round(v*100) / 100 }
	d.LoadKWh, d.PVKWh, d.ImportKWh, d.ExportKWh = r(d.LoadKWh), r(d.PVKWh), r(d.ImportKWh), r(d.ExportKWh)
	d.CostWithoutSystem, d.ActualCost, d.Saved = r(d.CostWithoutSystem), r(d.ActualCost), r(d.Saved)
	return d
}
