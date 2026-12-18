package optimizer

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// The optimizer is a stochastic dynamic program over discretised battery
// state of charge (SoC).
//
// Each hour the grid is up with probability 1-p or down with probability p:
//
//	grid up   (1-p): the plan's action applies. Cost = import price (or export
//	                 credit) + battery wear; SoC moves to the chosen level.
//	grid down (p):   the inverter islands and runs the house from PV and the
//	                 battery regardless of the plan. Cost = unserved energy x
//	                 outage cost; SoC drops by what the house used.
//
//	V[i][s] = min over s2 of (1-p) * (upCost(s, s2) + V[i+1][s2])
//	        +                  p  * (downCost(s)    + V[i+1][sDown(s)])
//
// Because the down branch drains the battery, several likely outage hours in
// a row make the plan hold a proportionally larger reserve beforehand, while
// pure tariff arbitrage still happens when outages are unlikely.

const (
	levels       = 100 // SoC resolution: 1% of capacity
	hardFloorPct = 5.0 // the inverter's own cut-off during an outage
	tieTolerance = 0.5 // currency units: smaller gains don't justify leaving self-use
)

// Battery describes the storage being scheduled.
type Battery struct {
	CapacityKWh    float64
	MinSoCPct      float64 // floor in normal operation (outage may go lower)
	MaxChargeKW    float64 // AC side
	MaxDischargeKW float64 // AC side
	RoundTripEff   float64
	InitialSoCPct  float64
}

// Slot is one planning interval (normally an hour; the first may be partial).
type Slot struct {
	Start       time.Time
	Hours       float64
	PVKWh       float64
	LoadKWh     float64
	ImportPrice float64
	ExportPrice float64
	POutage     float64
}

// Costs are the non-tariff cost parameters.
type Costs struct {
	OutageCostPerKWh float64 // value of lost load
	WearPerKWh       float64 // battery degradation per kWh cycled
}

// Input is a complete optimisation problem.
type Input struct {
	Battery Battery
	Slots   []Slot
	Costs   Costs
}

// Actions, mapped to inverter work modes by the plan service.
const (
	ActionSelfUse   = "self_use"  // let the inverter balance the house
	ActionCharge    = "charge"    // force charge (from solar surplus and/or grid)
	ActionDischarge = "discharge" // force discharge (cover load, export the rest)
	ActionHold      = "hold"      // keep the battery idle: save energy for later
)

// Step is the plan for one slot (the grid-up branch: what the inverter is told).
type Step struct {
	Start        time.Time `json:"start"`
	Action       string    `json:"action"`
	SoCStartPct  float64   `json:"soc_start_pct"`
	SoCEndPct    float64   `json:"soc_end_pct"`
	BatteryACKW  float64   `json:"battery_ac_kw"` // + charging, - discharging (average)
	GridKWh      float64   `json:"grid_kwh"`      // if the grid is up: + import, - export
	PVKWh        float64   `json:"pv_kwh"`
	LoadKWh      float64   `json:"load_kwh"`
	ImportPrice  float64   `json:"import_price"`
	POutage      float64   `json:"p_outage"`
	ExpectedCost float64   `json:"expected_cost"` // both branches, this hour only
}

// Result is the optimised schedule and its comparison with plain self-use.
type Result struct {
	Steps        []Step  `json:"steps"`
	ExpectedCost float64 `json:"expected_cost"` // whole horizon, incl. terminal battery value
	BaselineCost float64 `json:"baseline_cost"` // same model, inverter left in self-use
	Savings      float64 `json:"savings"`
}

type model struct {
	in        Input
	eta       float64 // one-way efficiency
	cap       float64
	unit      float64 // kWh per SoC level
	minLevel  int
	floor     float64 // kWh below which the inverter shuts down in an outage
	termPrice float64 // value per kWh left in the battery at the end
}

func (b Battery) validate() error {
	switch {
	case b.CapacityKWh <= 0:
		return errors.New("battery capacity must be > 0")
	case b.MaxChargeKW <= 0 || b.MaxDischargeKW <= 0:
		return errors.New("battery power limits must be > 0")
	case b.RoundTripEff <= 0.5 || b.RoundTripEff > 1:
		return errors.New("round-trip efficiency must be in (0.5, 1]")
	case b.MinSoCPct < 0 || b.MinSoCPct > 95:
		return errors.New("min SoC must be in [0, 95]")
	case b.InitialSoCPct < 0 || b.InitialSoCPct > 100:
		return errors.New("initial SoC must be in [0, 100]")
	}
	return nil
}

// Optimize computes the minimum expected-cost battery schedule.
func Optimize(in Input) (Result, error) {
	if err := in.Battery.validate(); err != nil {
		return Result{}, err
	}
	if len(in.Slots) == 0 {
		return Result{}, errors.New("no slots to plan")
	}
	for i, s := range in.Slots {
		if s.Hours <= 0 || s.Hours > 1.0001 || s.PVKWh < 0 || s.LoadKWh < 0 || s.POutage < 0 || s.POutage > 1 {
			return Result{}, fmt.Errorf("slot %d has invalid values", i)
		}
	}

	m := newModel(in)
	n := len(in.Slots)
	start := int(math.Round(in.Battery.InitialSoCPct / 100 * levels))

	// Backward pass over every level (outages can push SoC below the normal minimum).
	V := make([][]float64, n+1)
	choice := make([][]int, n)
	V[n] = make([]float64, levels+1)
	for s := 0; s <= levels; s++ {
		V[n][s] = m.terminal(s)
	}
	for i := n - 1; i >= 0; i-- {
		sl := in.Slots[i]
		V[i] = make([]float64, levels+1)
		choice[i] = make([]int, levels+1)
		for s := 0; s <= levels; s++ {
			best, arg := math.Inf(1), s
			for s2 := m.lowest(s); s2 <= levels; s2++ {
				c, _, _, ok := m.upCost(sl, s, s2)
				if !ok {
					continue
				}
				if v := c + V[i+1][s2]; v < best {
					best, arg = v, s2
				}
			}
			// Prefer plain self-use unless deviating saves a meaningful amount:
			// it is more robust to forecast error and avoids needless commands.
			if su := m.selfUse(sl, s); su != arg {
				if c, _, _, ok := m.upCost(sl, s, su); ok && c+V[i+1][su] <= best+tieTolerance {
					best, arg = c+V[i+1][su], su
				}
			}
			downCost, sDown := m.down(sl, s)
			V[i][s] = (1-sl.POutage)*best + sl.POutage*(downCost+V[i+1][sDown])
			choice[i][s] = arg
		}
	}

	// Forward pass along the grid-up branch: the schedule the inverter follows.
	res := Result{Steps: make([]Step, 0, n)}
	s := start
	for i, sl := range in.Slots {
		s2 := choice[i][s]
		up, grid, ac, _ := m.upCost(sl, s, s2)
		downCost, _ := m.down(sl, s)
		res.Steps = append(res.Steps, Step{
			Start:        sl.Start,
			Action:       m.classify(sl, s, s2),
			SoCStartPct:  round2(float64(s) / levels * 100),
			SoCEndPct:    round2(float64(s2) / levels * 100),
			BatteryACKW:  round2(ac / sl.Hours),
			GridKWh:      round2(grid),
			PVKWh:        round2(sl.PVKWh),
			LoadKWh:      round2(sl.LoadKWh),
			ImportPrice:  sl.ImportPrice,
			POutage:      sl.POutage,
			ExpectedCost: round2((1-sl.POutage)*up + sl.POutage*downCost),
		})
		s = s2
	}
	res.ExpectedCost = round2(V[0][start])
	res.BaselineCost = round2(m.baseline(start))
	res.Savings = round2(res.BaselineCost - res.ExpectedCost)
	return res, nil
}

func newModel(in Input) model {
	var sum float64
	for _, s := range in.Slots {
		sum += s.ImportPrice
	}
	return model{
		in:       in,
		eta:      math.Sqrt(in.Battery.RoundTripEff),
		cap:      in.Battery.CapacityKWh,
		unit:     in.Battery.CapacityKWh / levels,
		minLevel: int(math.Ceil(in.Battery.MinSoCPct / 100 * levels)),
		floor:    hardFloorPct / 100 * in.Battery.CapacityKWh,
		// Energy left at the end displaces future imports, valued slightly
		// below the average price so the plan doesn't hoard by default.
		termPrice: 0.9 * sum / float64(len(in.Slots)),
	}
}

// lowest is the lowest level a plan may move to from s: never below the
// normal minimum, unless the battery is already below it.
func (m model) lowest(s int) int { return min(m.minLevel, s) }

func (m model) terminal(s int) float64 {
	return -float64(s) * m.unit * m.eta * m.termPrice
}

// upCost is the grid-up cost of moving from level s to s2 during sl.
func (m model) upCost(sl Slot, s, s2 int) (cost, gridKWh, batteryACKWh float64, ok bool) {
	b := m.in.Battery
	d := float64(s2-s) * m.unit // battery side, + charge
	var acIn, acOut float64
	if d > 0 {
		acIn = d / m.eta
		if acIn > b.MaxChargeKW*sl.Hours+1e-9 {
			return 0, 0, 0, false
		}
	} else if d < 0 {
		acOut = -d * m.eta
		if acOut > b.MaxDischargeKW*sl.Hours+1e-9 {
			return 0, 0, 0, false
		}
	}
	grid := sl.LoadKWh - sl.PVKWh + acIn - acOut
	cost = grid * sl.ImportPrice
	if grid < 0 {
		cost = grid * sl.ExportPrice
	}
	cost += math.Abs(d) * m.in.Costs.WearPerKWh
	return cost, grid, acIn - acOut, true
}

// down is the outage branch from level s: the house runs on PV + battery down
// to the inverter cut-off; surplus PV charges the battery; anything unmet is
// unserved. The resulting level is rounded down (conservative).
func (m model) down(sl Slot, s int) (cost float64, sDown int) {
	b := m.in.Battery
	soc := float64(s) * m.unit
	net := sl.LoadKWh - sl.PVKWh
	var d, unserved float64
	if net > 0 {
		out := math.Min(net, math.Min(b.MaxDischargeKW*sl.Hours, math.Max(0, soc-m.floor)*m.eta))
		d = -out / m.eta
		unserved = net - out
	} else {
		in := math.Min(-net, math.Min(b.MaxChargeKW*sl.Hours, (m.cap-soc)/m.eta))
		d = in * m.eta
	}
	sDown = int(math.Floor((soc+d)/m.unit + 1e-9))
	sDown = max(0, min(levels, sDown))
	return unserved*m.in.Costs.OutageCostPerKWh + math.Abs(d)*m.in.Costs.WearPerKWh, sDown
}

// selfUse is the level a self-use inverter would reach from s with the grid
// up: cover the deficit from the battery (down to the minimum), store surplus.
func (m model) selfUse(sl Slot, s int) int {
	b := m.in.Battery
	soc := float64(s) * m.unit
	net := sl.LoadKWh - sl.PVKWh
	var d float64
	if net > 0 {
		minKWh := float64(m.lowest(s)) * m.unit
		out := math.Min(net, math.Min(b.MaxDischargeKW*sl.Hours, math.Max(0, soc-minKWh)*m.eta))
		d = -out / m.eta
	} else {
		in := math.Min(-net, math.Min(b.MaxChargeKW*sl.Hours, (m.cap-soc)/m.eta))
		d = in * m.eta
	}
	return max(m.lowest(s), min(levels, int(math.Round((soc+d)/m.unit))))
}

func (m model) classify(sl Slot, s, s2 int) string {
	tol := max(3, int(math.Ceil(0.05/m.unit))) // 3% of capacity, at least 50 Wh
	su := m.selfUse(sl, s)
	switch {
	case abs(s2-su) <= tol:
		return ActionSelfUse
	case s2 > s+tol:
		return ActionCharge
	case s2 >= s-tol:
		return ActionHold
	default:
		return ActionDischarge
	}
}

// baseline evaluates the self-use policy under the same stochastic model.
func (m model) baseline(start int) float64 {
	n := len(m.in.Slots)
	next := make([]float64, levels+1)
	for s := range next {
		next[s] = m.terminal(s)
	}
	for i := n - 1; i >= 0; i-- {
		sl := m.in.Slots[i]
		cur := make([]float64, levels+1)
		for s := 0; s <= levels; s++ {
			su := m.selfUse(sl, s)
			up, _, _, ok := m.upCost(sl, s, su)
			if !ok { // rounding nudged past a power limit: evaluate unclamped
				up, _, _, _ = m.upCostUnchecked(sl, s, su)
			}
			downCost, sDown := m.down(sl, s)
			cur[s] = (1-sl.POutage)*(up+next[su]) + sl.POutage*(downCost+next[sDown])
		}
		next = cur
	}
	return next[start]
}

func (m model) upCostUnchecked(sl Slot, s, s2 int) (float64, float64, float64, bool) {
	saved := m.in.Battery
	m.in.Battery.MaxChargeKW *= 1.1
	m.in.Battery.MaxDischargeKW *= 1.1
	c, g, a, ok := m.upCost(sl, s, s2)
	m.in.Battery = saved
	return c, g, a, ok
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
