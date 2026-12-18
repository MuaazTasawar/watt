package plan

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/MuaazTasawar/watt/backend/internal/home"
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

	pts, err := s.telemetry.Range(ctx, h.ID, from, now, time.Hour)
	if err != nil {
		return nil, err
	}
	byDay := map[string]*DaySavings{}
	for _, p := range pts {
		hours := math.Min(1, now.Sub(p.TS).Hours()) // the current hour is partial
		if hours <= 0 {
			continue
		}
		local := p.TS.In(loc)
		key := local.Format("2006-01-02")
		d, ok := byDay[key]
		if !ok {
			d = &DaySavings{Date: key}
			byDay[key] = d
		}
		price := settings.ImportPrice(local)
		load := p.LoadW / 1000 * hours
		imp := math.Max(p.GridW, 0) / 1000 * hours
		exp := math.Max(-p.GridW, 0) / 1000 * hours
		d.LoadKWh += load
		d.PVKWh += p.PVW / 1000 * hours
		d.ImportKWh += imp
		d.ExportKWh += exp
		d.CostWithoutSystem += load * price
		d.ActualCost += imp*price - exp*settings.Export
	}

	r := &SavingsReport{
		Days: days, Currency: Currency, Total: DaySavings{Date: "total"}, Daily: []DaySavings{},
		Method: "Hourly averages from inverter telemetry priced with your tariff. Baseline: all household load bought from the grid.",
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
	return r, nil
}

func roundDay(d DaySavings) DaySavings {
	r := func(v float64) float64 { return math.Round(v*100) / 100 }
	d.LoadKWh, d.PVKWh, d.ImportKWh, d.ExportKWh = r(d.LoadKWh), r(d.PVKWh), r(d.ImportKWh), r(d.ExportKWh)
	d.CostWithoutSystem, d.ActualCost, d.Saved = r(d.CostWithoutSystem), r(d.ActualCost), r(d.Saved)
	return d
}
