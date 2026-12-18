package forecast

import (
	"math"
	"sort"
	"time"
)

// LoadObs is one hour of observed household load.
type LoadObs struct {
	Start time.Time // hour start, UTC
	LoadW float64   // mean load over the hour
	TempC float64   // outdoor temperature for the hour
}

// Load model kinds, from most to least data-hungry.
const (
	LoadKindRidge          = "ridge"
	LoadKindHourlyMean     = "hourly_mean"
	LoadKindDefaultProfile = "default_profile"
)

const (
	minRidgeRows   = 72  // 3 days of usable hours
	minHourlyObs   = 24  // 1 day
	holdoutRows    = 48  // last 2 days held out to measure accuracy
	ridgeLambda    = 3.0 // on standardised features
	minLoadW       = 50.0
	levelWindowHrs = 168
)

// LoadModel forecasts hourly mean household load.
type LoadModel struct {
	Kind        string   `json:"kind"`
	TrainHours  int      `json:"train_hours"`
	HoldoutMAPE *float64 `json:"holdout_mape,omitempty"` // mean abs % error on the last 48h, before refit
	Sigma       float64  `json:"sigma_w"`                // residual std dev used for p10/p90

	loc         *time.Location
	ridge       *Ridge
	hourMean    [24]float64
	recentLevel float64
	byHour      map[int64]float64 // unix hour index -> observed load
}

// TrainLoad fits the best model the available history supports.
func TrainLoad(history []LoadObs, loc *time.Location) *LoadModel {
	sort.Slice(history, func(i, j int) bool { return history[i].Start.Before(history[j].Start) })
	m := &LoadModel{loc: loc, byHour: make(map[int64]float64, len(history))}
	for _, o := range history {
		m.byHour[hourIndex(o.Start)] = o.LoadW
	}
	m.recentLevel = m.levelBefore(time.Now().UTC().Truncate(time.Hour))

	if len(history) < minHourlyObs {
		m.Kind = LoadKindDefaultProfile
		m.TrainHours = len(history)
		m.Sigma = 250
		if m.recentLevel > 0 {
			// Scale the default shape to this home's observed level.
			m.Sigma = 0.3 * m.recentLevel
		}
		return m
	}

	// Hourly-mean model: always fitted, used as fallback.
	var sums, counts [24]float64
	var total float64
	for _, o := range history {
		h := o.Start.In(loc).Hour()
		sums[h] += o.LoadW
		counts[h]++
		total += o.LoadW
	}
	overall := total / float64(len(history))
	for h := 0; h < 24; h++ {
		if counts[h] > 0 {
			m.hourMean[h] = sums[h] / counts[h]
		} else {
			m.hourMean[h] = overall
		}
	}

	X, y := m.buildRows(history)
	if len(X) < minRidgeRows {
		m.Kind = LoadKindHourlyMean
		m.TrainHours = len(history)
		m.Sigma = residualStd(history, func(o LoadObs) float64 { return m.hourMean[o.Start.In(loc).Hour()] })
		return m
	}

	// Measure honest accuracy on a time-ordered holdout, then refit on all data.
	if len(X) >= minRidgeRows+holdoutRows {
		split := len(X) - holdoutRows
		if r, err := FitRidge(X[:split], y[:split], ridgeLambda); err == nil {
			var sumPct float64
			var n int
			var sq float64
			for i := split; i < len(X); i++ {
				pred := math.Max(minLoadW, r.Predict(X[i]))
				sq += (pred - y[i]) * (pred - y[i])
				if y[i] > 100 {
					sumPct += math.Abs(pred-y[i]) / y[i]
					n++
				}
			}
			if n > 0 {
				mape := sumPct / float64(n)
				m.HoldoutMAPE = &mape
			}
			m.Sigma = math.Sqrt(sq / float64(holdoutRows))
		}
	}

	r, err := FitRidge(X, y, ridgeLambda)
	if err != nil {
		m.Kind = LoadKindHourlyMean
		m.TrainHours = len(history)
		m.Sigma = residualStd(history, func(o LoadObs) float64 { return m.hourMean[o.Start.In(loc).Hour()] })
		return m
	}
	m.ridge = r
	m.Kind = LoadKindRidge
	m.TrainHours = len(X)
	if m.Sigma == 0 {
		var sq float64
		for i := range X {
			d := r.Predict(X[i]) - y[i]
			sq += d * d
		}
		m.Sigma = 1.15 * math.Sqrt(sq/float64(len(X))) // inflate in-sample error
	}
	return m
}

// buildRows creates training rows. Each row's "level" feature uses only data
// from before that hour, so training never peeks into the future.
func (m *LoadModel) buildRows(history []LoadObs) ([][]float64, []float64) {
	X := make([][]float64, 0, len(history))
	y := make([]float64, 0, len(history))
	for _, o := range history {
		level := m.levelBefore(o.Start)
		if level <= 0 {
			continue
		}
		X = append(X, m.features(o.Start, o.TempC, level))
		y = append(y, o.LoadW)
	}
	return X, y
}

// levelBefore is the mean load over the week before t (0 if < 24 observations).
func (m *LoadModel) levelBefore(t time.Time) float64 {
	end := hourIndex(t)
	var sum float64
	var n int
	for i := end - levelWindowHrs; i < end; i++ {
		if v, ok := m.byHour[i]; ok {
			sum += v
			n++
		}
	}
	if n < 24 {
		return 0
	}
	return sum / float64(n)
}

// features: daily Fourier shape, weekend flags, heating/cooling degrees (and
// cooling × time-of-day, since AC runs mostly afternoon/evening), the same
// hour last week, and the home's recent load level.
func (m *LoadModel) features(start time.Time, tempC, level float64) []float64 {
	local := start.In(m.loc)
	h := float64(local.Hour()) + 0.5
	f := make([]float64, 0, 14)
	for k := 1.0; k <= 3; k++ {
		f = append(f, math.Sin(2*math.Pi*k*h/24), math.Cos(2*math.Pi*k*h/24))
	}
	sunday, saturday := 0.0, 0.0
	switch local.Weekday() {
	case time.Sunday:
		sunday = 1
	case time.Saturday:
		saturday = 1
	}
	cdd := math.Max(0, tempC-24)
	hdd := math.Max(0, 16-tempC)
	lag, ok := m.byHour[hourIndex(start)-168]
	if !ok {
		lag = level
	}
	f = append(f, sunday, saturday, cdd, hdd,
		cdd*math.Sin(2*math.Pi*h/24), cdd*math.Cos(2*math.Pi*h/24),
		lag, level)
	return f
}

// Predict returns the median and 10th/90th percentile load for an hour.
func (m *LoadModel) Predict(start time.Time, tempC float64) (p50, p10, p90 float64) {
	switch m.Kind {
	case LoadKindRidge:
		level := m.recentLevel
		if level <= 0 {
			level = m.hourMean[start.In(m.loc).Hour()]
		}
		p50 = m.ridge.Predict(m.features(start, tempC, level))
	case LoadKindHourlyMean:
		p50 = m.hourMean[start.In(m.loc).Hour()]
	default:
		local := start.In(m.loc)
		p50 = typicalLoad(float64(local.Hour()) + 0.5)
		if m.recentLevel > 0 {
			p50 *= m.recentLevel / typicalMean
		}
	}
	p50 = math.Max(minLoadW, p50)
	spread := 1.2816 * m.Sigma // z-score of the 90th percentile
	return p50, math.Max(minLoadW*0.5, p50-spread), p50 + spread
}

// typicalLoad is a typical Pakistani home's hourly load (W), used before a
// home has any history.
func typicalLoad(hour float64) float64 {
	g := func(mu, sigma float64) float64 {
		d := (hour - mu) / sigma
		return math.Exp(-0.5 * d * d)
	}
	return 350 + 600*g(7.5, 1.2) + 1500*g(15, 2.5) + 1900*g(21, 2.2) + 700*(g(1, 2.5)+g(25, 2.5))
}

// typicalMean is the daily mean of typicalLoad.
var typicalMean = func() float64 {
	var s float64
	for h := 0; h < 24; h++ {
		s += typicalLoad(float64(h) + 0.5)
	}
	return s / 24
}()

func residualStd(history []LoadObs, pred func(LoadObs) float64) float64 {
	var sq float64
	for _, o := range history {
		d := o.LoadW - pred(o)
		sq += d * d
	}
	return math.Sqrt(sq / float64(len(history)))
}

func hourIndex(t time.Time) int64 { return t.Unix() / 3600 }
