package plan

import (
	"testing"
	"time"

	"github.com/MuaazTasawar/watt/backend/internal/optimizer"
	"github.com/MuaazTasawar/watt/backend/internal/telemetry"
)

func TestSummarizePricesMeasuredEnergyByLocalDay(t *testing.T) {
	pkt := time.FixedZone("PKT", 5*3600)
	tariff := optimizer.Tariff{ImportOffPeak: 40, ImportPeak: 60, PeakStartHour: 18, PeakEndHour: 22, Export: 10}
	at := func(day, hour int) time.Time { return time.Date(2026, 6, day, hour, 0, 0, 0, pkt).UTC() }

	r := summarize([]telemetry.HourEnergy{
		// Off-peak: 2 kWh used, 0.5 bought, 1 sold -> 80 - (20 - 10) = 70 saved.
		{Start: at(1, 12), PVKWh: 2.5, LoadKWh: 2, ImportKWh: 0.5, ExportKWh: 1},
		// Peak, all from the battery: 1 kWh -> 60 saved.
		{Start: at(1, 19), LoadKWh: 1},
		// 00:00 local is still the previous day in UTC. Only 0.1 kWh was
		// measured in this hour, so only 0.1 kWh may count: 4 saved.
		{Start: at(2, 0), LoadKWh: 0.1},
	}, tariff, pkt)

	if len(r.Daily) != 2 || r.Daily[0].Date != "2026-06-01" || r.Daily[1].Date != "2026-06-02" {
		t.Fatalf("days = %+v, want 2026-06-01 and 2026-06-02", r.Daily)
	}
	if got := r.Daily[0].Saved; got != 130 {
		t.Errorf("day 1 saved = %v, want 130", got)
	}
	if got := r.Daily[1].Saved; got != 4 {
		t.Errorf("day 2 saved = %v, want 4", got)
	}
	if got := r.Total.Saved; got != 134 {
		t.Errorf("total saved = %v, want 134", got)
	}
}

func TestSummarizeWithoutReadings(t *testing.T) {
	r := summarize(nil, optimizer.Tariff{ImportOffPeak: 40}, time.UTC)
	if r.Total.Saved != 0 || r.Daily == nil || len(r.Daily) != 0 {
		t.Fatalf("empty report = %+v, want zero total and an empty (not null) list", r)
	}
}
