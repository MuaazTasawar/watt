package outage

import (
	"context"
	"fmt"
	"math"
	"time"
)

// Model parameters.
//
// Load-shedding in Pakistan follows feeder schedules that repeat by hour of
// day and day of week, but change every few weeks. The model is a
// hierarchical Beta-Binomial:
//
//	area rate r      ~ shrunk toward a national prior
//	hour-of-day p_h  ~ Beta(prior mean r)
//	hour-of-week p_k ~ Beta(prior mean p_h)
//
// so sparse hour-of-week cells borrow strength from the hour-of-day pattern,
// which borrows from the area rate. Observations are weighted by recency.
const (
	nationalPrior      = 0.12 // ~3 h/day of load-shedding: a cautious default
	areaPriorHours     = 24.0
	hourOfDayStrength  = 8.0
	hourOfWeekStrength = 4.0
	recencyDays        = 14.0
	defaultDurationMin = 75.0
	historyWindow      = 28 * 24 * time.Hour
)

// PredictInput is everything the pure prediction needs.
type PredictInput struct {
	Now          time.Time
	Loc          *time.Location // the home's time zone: schedules are local
	Observations []Observation
	DurationsMin []float64
	// Live evidence: is the grid down at this home right now, and what share
	// of reporting neighbours (or user reports) say the grid is down.
	OwnDown      bool
	AreaDownFrac float64
	Horizon      int // hours
}

// Predict computes hourly outage probabilities. It is a pure function so it
// can be unit-tested without a database.
func Predict(in PredictInput) Prediction {
	if in.Loc == nil {
		in.Loc = time.UTC
	}
	if in.Horizon <= 0 {
		in.Horizon = 48
	}

	var sumHOD, nHOD [24]float64
	var sumHOW, nHOW [168]float64
	var sumAll, nAll float64
	for _, o := range in.Observations {
		ageDays := in.Now.Sub(o.Start).Hours() / 24
		if ageDays < 0 {
			continue
		}
		w := math.Exp(-ageDays / recencyDays)
		local := o.Start.In(in.Loc)
		h := local.Hour()
		k := int(local.Weekday())*24 + h
		sumHOD[h] += w * o.DownFraction
		nHOD[h] += w
		sumHOW[k] += w * o.DownFraction
		nHOW[k] += w
		sumAll += w * o.DownFraction
		nAll += w
	}

	rate := (sumAll + nationalPrior*areaPriorHours) / (nAll + areaPriorHours)
	var pHOD [24]float64
	for h := range pHOD {
		pHOD[h] = (sumHOD[h] + hourOfDayStrength*rate) / (nHOD[h] + hourOfDayStrength)
	}
	pHOW := func(t time.Time) float64 {
		local := t.In(in.Loc)
		h := local.Hour()
		k := int(local.Weekday())*24 + h
		return (sumHOW[k] + hourOfWeekStrength*pHOD[h]) / (nHOW[k] + hourOfWeekStrength)
	}

	tau := meanDuration(in.DurationsMin)

	// Live evidence decays exponentially with the typical outage duration:
	// an outage happening now probably continues into the next hour, but says
	// little about tomorrow.
	live := 0.0
	ongoing := in.OwnDown || in.AreaDownFrac >= 0.5
	if in.OwnDown {
		live = 1
	} else if in.AreaDownFrac >= 0.5 {
		live = in.AreaDownFrac
	}

	start := in.Now.Truncate(time.Hour)
	slots := make([]SlotProb, 0, in.Horizon)
	var expected24 float64
	for i := 0; i < in.Horizon; i++ {
		t := start.Add(time.Duration(i) * time.Hour)
		base := pHOW(t)
		p := base
		if live > 0 {
			mid := t.Add(30 * time.Minute)
			deltaMin := math.Max(0, mid.Sub(in.Now).Minutes())
			survive := live * math.Exp(-deltaMin/tau)
			p = 1 - (1-base)*(1-survive)
		}
		p = math.Round(p*1000) / 1000
		slots = append(slots, SlotProb{Start: t, POutage: p})
		if i < 24 {
			expected24 += p
		}
	}

	return Prediction{
		Slots:                 slots,
		BaselineRate:          math.Round(rate*1000) / 1000,
		TypicalDurationMin:    math.Round(tau),
		ExpectedOutageHours24: math.Round(expected24*10) / 10,
		ObservedHours:         math.Round(nAll),
		Confidence:            confidence(nAll),
		OngoingOutage:         ongoing,
	}
}

// meanDuration is a shrunk mean of observed outage durations (minutes).
func meanDuration(d []float64) float64 {
	const priorN = 3.0
	var sum float64
	for _, v := range d {
		sum += math.Min(v, maxEventHours*60)
	}
	return (sum + priorN*defaultDurationMin) / (float64(len(d)) + priorN)
}

func confidence(weightedHours float64) string {
	switch {
	case weightedHours >= 300:
		return "high"
	case weightedHours >= 48:
		return "medium"
	default:
		return "low"
	}
}

// Service assembles inputs from the database and runs Predict.
type Service struct {
	store    *Store
	detector *Detector
}

func NewService(store *Store, detector *Detector) *Service {
	return &Service{store: store, detector: detector}
}

// area resolves the neighbourhood cells for a home, widening to the 8
// neighbouring cells when its own cell has too few reporting homes.
func (s *Service) area(ctx context.Context, homeID string, since time.Time) (cell string, prefixes, homes []string, obs []Observation, expanded bool, err error) {
	gh, err := s.store.HomeGeohash(ctx, homeID)
	if err != nil {
		return "", nil, nil, nil, false, fmt.Errorf("home geohash: %w", err)
	}
	cell = gh[:AreaPrecision]
	prefixes = []string{cell}
	if homes, err = s.store.AreaHomes(ctx, prefixes); err != nil {
		return
	}
	var reporting int
	if obs, reporting, err = s.store.AreaObservations(ctx, homes, since); err != nil {
		return
	}
	if reporting < minAreaHomes {
		nb, nerr := Neighbors(cell)
		if nerr != nil {
			err = nerr
			return
		}
		prefixes = append(prefixes, nb...)
		if homes, err = s.store.AreaHomes(ctx, prefixes); err != nil {
			return
		}
		if obs, _, err = s.store.AreaObservations(ctx, homes, since); err != nil {
			return
		}
		expanded = true
	}
	return cell, prefixes, homes, obs, expanded, nil
}

// Outlook predicts outages for the next `horizon` hours at a home.
func (s *Service) Outlook(ctx context.Context, homeID string, loc *time.Location, horizon int) (*Outlook, error) {
	now := time.Now().UTC()
	cell, prefixes, homes, obs, expanded, err := s.area(ctx, homeID, now.Add(-historyWindow))
	if err != nil {
		return nil, err
	}
	durations, err := s.store.AreaDurations(ctx, prefixes, now.Add(-historyWindow))
	if err != nil {
		return nil, err
	}
	live, err := s.store.LiveGrid(ctx, homes)
	if err != nil {
		return nil, err
	}
	reports, err := s.store.OpenReports(ctx, prefixes, 2*time.Hour)
	if err != nil {
		return nil, err
	}

	ownDown := false
	if up, ok := live[homeID]; ok {
		ownDown = !up
	} else if down, known := s.detector.GridDown(homeID); known {
		ownDown = down
	}
	if !ownDown {
		if reported, err := s.store.HomeOpenReport(ctx, homeID); err == nil && reported {
			ownDown = true
		}
	}

	var downNow int
	for id, up := range live {
		if !up && id != homeID {
			downNow++
		}
	}
	others := len(live)
	if _, self := live[homeID]; self {
		others--
	}
	areaFrac := 0.0
	if others >= minAreaHomes-1 {
		areaFrac = float64(downNow) / float64(others)
	}
	if reports >= 2 { // several neighbours without devices say the power is out
		areaFrac = math.Max(areaFrac, 0.6)
	}

	pred := Predict(PredictInput{
		Now: now, Loc: loc, Observations: obs, DurationsMin: durations,
		OwnDown: ownDown, AreaDownFrac: areaFrac, Horizon: horizon,
	})

	info := AreaInfo{Cell: cell, ExpandedToNear: expanded}
	if len(homes) >= minAreaHomes {
		n := len(homes)
		info.Homes = &n
	}
	if len(live) >= minAreaHomes {
		r, d := len(live), 0
		for _, up := range live {
			if !up {
				d++
			}
		}
		info.ReportingNow, info.DownNow = &r, &d
	}
	return &Outlook{Prediction: pred, Area: info, GeneratedAt: now}, nil
}

// AreaFeed returns recent anonymised outages near a home, or nil when the
// neighbourhood is too sparse to share without identifying individuals.
func (s *Service) AreaFeed(ctx context.Context, homeID string, since time.Time) ([]AreaEvent, AreaInfo, error) {
	cell, prefixes, homes, _, expanded, err := s.area(ctx, homeID, since)
	if err != nil {
		return nil, AreaInfo{}, err
	}
	info := AreaInfo{Cell: cell, ExpandedToNear: expanded}
	if len(homes) < minAreaHomes {
		return []AreaEvent{}, info, nil
	}
	n := len(homes)
	info.Homes = &n
	events, err := s.store.AreaEvents(ctx, prefixes, since, 100)
	return events, info, err
}
