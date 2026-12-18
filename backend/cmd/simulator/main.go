// Command simulator is a virtual hybrid inverter that speaks Modbus TCP.
//
// It models a real home in real time: PV output follows the sun at the
// configured location with drifting cloud cover, household load follows a
// typical Pakistani daily profile (fans/AC afternoons, evening peak), the grid
// suffers random load-shedding, and the battery follows the inverter work mode
// written by the edge agent. It exposes exactly the registers defined in the
// register map, so the edge agent cannot tell it from hardware.
package main

import (
	"context"
	"io"
	"log"
	"log/slog"
	"math"
	"math/rand/v2"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	mb "github.com/simonvetter/modbus"

	"github.com/MuaazTasawar/watt/backend/internal/config"
	"github.com/MuaazTasawar/watt/backend/internal/modbus"
)

// Inverter work modes (control register work_mode).
const (
	modeSelfUse        = 0
	modeForceCharge    = 1
	modeForceDischarge = 2
	modeIdle           = 3
)

func main() {
	if err := run(); err != nil {
		slog.Error("simulator exited with error", "err", err)
		os.Exit(1)
	}
}

func run() error {
	if err := config.LoadDotEnv(); err != nil {
		return err
	}
	cfg, err := config.LoadSim()
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))

	mapPath := os.Getenv("WATT_EDGE_REGISTER_MAP")
	if mapPath == "" {
		mapPath = "configs/inverters/generic_hybrid.yaml"
	}
	rmap, err := modbus.LoadRegisterMap(mapPath)
	if err != nil {
		return err
	}

	p := newPlant(cfg, rmap)
	srv, err := mb.NewServer(&mb.ServerConfiguration{
		URL:        cfg.Listen,
		Timeout:    60 * time.Second,
		MaxClients: 4,
		Logger:     log.New(io.Discard, "", 0),
	}, p)
	if err != nil {
		return err
	}
	if err := srv.Start(); err != nil {
		return err
	}
	defer srv.Stop()
	logger.Info("virtual inverter listening", "url", cfg.Listen, "pv_kwp", cfg.PVKWp, "battery_kwh", cfg.BatteryKWh)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	report := time.NewTicker(30 * time.Second)
	defer report.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			logger.Info("simulator stopped")
			return nil
		case now := <-tick.C:
			p.step(now, now.Sub(last).Seconds())
			last = now
		case <-report.C:
			s := p.snapshot()
			logger.Info("state",
				"pv_w", int(s.pvW), "load_w", int(s.loadW), "grid_w", int(s.gridW),
				"battery_w", int(s.batW), "soc", math.Round(s.soc*10)/10,
				"grid_up", !s.outage, "mode", s.mode)
		}
	}
}

// plant is the simulated physical system. It implements mb.RequestHandler.
type plant struct {
	mu   sync.Mutex
	cfg  config.Sim
	rmap *modbus.RegisterMap
	rng  *rand.Rand
	tz   *time.Location

	capWh, maxChargeW, maxDischargeW, eff float64

	soc, cloud              float64
	pvW, loadW, gridW, batW float64
	voltage, tempC          float64
	outage                  bool
	outageUntil             time.Time
	mode                    uint16
	setpointW, minSoC       float64
}

func newPlant(cfg config.Sim, rmap *modbus.RegisterMap) *plant {
	offset := int(math.Round(cfg.Lon/15)) * 3600
	p := &plant{
		cfg: cfg, rmap: rmap,
		rng:           rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 42)),
		tz:            time.FixedZone("local-solar", offset),
		capWh:         cfg.BatteryKWh * 1000,
		maxChargeW:    cfg.BatteryKWh * 500, // 0.5C
		maxDischargeW: cfg.BatteryKWh * 500,
		eff:           0.92, // round trip
		soc:           55,
		cloud:         0.85,
		voltage:       228,
		tempC:         32,
		mode:          modeSelfUse,
		minSoC:        20,
	}
	p.step(time.Now(), 1)
	return p
}

type snap struct {
	pvW, loadW, gridW, batW, soc float64
	outage                       bool
	mode                         uint16
}

func (p *plant) snapshot() snap {
	p.mu.Lock()
	defer p.mu.Unlock()
	return snap{p.pvW, p.loadW, p.gridW, p.batW, p.soc, p.outage, p.mode}
}

// step advances the physical model by dt seconds.
func (p *plant) step(now time.Time, dt float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	local := now.In(p.tz)
	hour := float64(local.Hour()) + float64(local.Minute())/60

	// Cloud cover: mean-reverting random walk (Ornstein-Uhlenbeck) in [0.1, 1].
	p.cloud += 0.002*(0.8-p.cloud)*dt + 0.01*math.Sqrt(dt)*p.rng.NormFloat64()
	p.cloud = clamp(p.cloud, 0.1, 1)

	// PV: clear-sky irradiance * system derate * cloud factor.
	ghi := clearSkyGHI(now, p.cfg.Lat, p.cfg.Lon)
	pvAvail := p.cfg.PVKWp * 1000 * (ghi / 1000) * 0.82 * p.cloud

	// Load: daily profile with noise and occasional appliance spikes.
	load := loadProfile(hour) * (1 + 0.08*p.rng.NormFloat64())
	if p.rng.Float64() < 0.002*dt {
		load += 1500 // kettle / iron / water pump
	}
	load = math.Max(load, 80)

	// Load-shedding: hour-long outages, more likely in peak windows.
	if p.outage && now.After(p.outageUntil) {
		p.outage = false
	}
	if !p.outage && p.rng.Float64() < sheddingRatePerHour(hour)*dt/3600 {
		p.outage = true
		p.outageUntil = now.Add(time.Duration(45+p.rng.IntN(60)) * time.Minute)
	}

	// Battery power limits from state of charge.
	usableWh := math.Max(0, (p.soc-p.minSoC)/100*p.capWh)
	roomWh := math.Max(0, (100-p.soc)/100*p.capWh)
	maxDis := math.Min(p.maxDischargeW, usableWh*3600/dt)
	maxChg := math.Min(p.maxChargeW, roomWh*3600/dt)

	pv := pvAvail
	var bat float64 // + discharge, - charge
	net := load - pv
	switch {
	case p.outage:
		// Islanded: the inverter must balance the house on its own.
		if net > 0 {
			bat = math.Min(net, maxDis)
			if bat < net { // not enough energy: house browns out to what's available
				load = pv + bat
			}
		} else {
			bat = -math.Min(-net, maxChg)
			pv = load - bat // curtail PV that can't be stored
		}
	case p.mode == modeForceCharge:
		bat = -math.Min(math.Max(p.setpointW, 0), maxChg)
	case p.mode == modeForceDischarge:
		bat = math.Min(math.Max(p.setpointW, 0), maxDis)
	case p.mode == modeIdle:
		bat = 0
	default: // self-use
		if net > 0 {
			bat = math.Min(net, maxDis)
		} else {
			bat = -math.Min(-net, maxChg)
		}
	}

	grid := 0.0
	if !p.outage {
		grid = load - pv - bat
	}

	// State of charge, with losses split evenly between charge and discharge.
	legEff := math.Sqrt(p.eff)
	if bat > 0 {
		p.soc -= bat * dt / 3600 / legEff / p.capWh * 100
	} else {
		p.soc += -bat * dt / 3600 * legEff / p.capWh * 100
	}
	p.soc = clamp(p.soc, 0, 100)

	p.pvW, p.loadW, p.gridW, p.batW = pv, load, grid, bat
	if p.outage {
		p.voltage = 0
	} else {
		p.voltage = 228 + 4*p.rng.NormFloat64()
	}
	targetTemp := 30 + 0.003*math.Abs(bat) + 0.002*pv
	p.tempC += (targetTemp - p.tempC) * math.Min(1, dt/120)
}

// clearSkyGHI returns global horizontal irradiance (W/m²) using the solar
// elevation and the Haurwitz clear-sky model.
func clearSkyGHI(t time.Time, lat, lon float64) float64 {
	t = t.UTC()
	doy := float64(t.YearDay())
	rad := math.Pi / 180
	decl := 23.45 * math.Sin(rad*360/365*(284+doy))
	b := rad * 360 / 365 * (doy - 81)
	eot := 9.87*math.Sin(2*b) - 7.53*math.Cos(b) - 1.5*math.Sin(b) // minutes
	solarMin := float64(t.Hour()*60+t.Minute()) + float64(t.Second())/60 + 4*lon + eot
	hourAngle := (solarMin/4 - 180) * rad
	sinElev := math.Sin(lat*rad)*math.Sin(decl*rad) + math.Cos(lat*rad)*math.Cos(decl*rad)*math.Cos(hourAngle)
	if sinElev <= 0.01 {
		return 0
	}
	return 1098 * sinElev * math.Exp(-0.057/sinElev)
}

// loadProfile is a typical Pakistani middle-class home in summer (watts).
func loadProfile(hour float64) float64 {
	base := 350.0                                               // fridge, router, lights
	morning := 600 * gauss(hour, 7.5, 1.2)                      // breakfast, water pump
	afternoon := 1500 * gauss(hour, 15, 2.5)                    // AC / fans in the heat
	evening := 1900 * gauss(hour, 21, 2.2)                      // AC, TV, cooking, lights
	night := 700 * (gauss(hour, 1, 2.5) + gauss(hour, 25, 2.5)) // AC/fans overnight
	return base + morning + afternoon + evening + night
}

// sheddingRatePerHour is the chance per hour that an outage starts.
func sheddingRatePerHour(hour float64) float64 {
	switch {
	case hour >= 9 && hour < 12, hour >= 15 && hour < 18, hour >= 20 && hour < 23:
		return 0.35
	default:
		return 0.06
	}
}

func gauss(x, mu, sigma float64) float64 {
	d := (x - mu) / sigma
	return math.Exp(-0.5 * d * d)
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// ---- Modbus register image ----

func (p *plant) image() map[uint16]uint16 {
	p.mu.Lock()
	defer p.mu.Unlock()
	values := map[string]float64{
		"pv_power_w":      p.pvW,
		"load_power_w":    p.loadW,
		"grid_power_w":    p.gridW,
		"battery_power_w": p.batW,
		"battery_soc_pct": p.soc,
		"grid_voltage_v":  p.voltage,
		"inverter_temp_c": p.tempC,
	}
	ctrl := map[string]float64{
		"work_mode":                float64(p.mode),
		"battery_power_setpoint_w": p.setpointW,
		"min_soc_pct":              p.minSoC,
	}
	img := map[uint16]uint16{}
	put := func(regs map[string]modbus.Register, vals map[string]float64) {
		for name, r := range regs {
			v, ok := vals[name]
			if !ok {
				continue
			}
			for i, w := range p.rmap.Encode(r, v) {
				img[r.Address+uint16(i)] = w
			}
		}
	}
	put(p.rmap.Registers, values)
	put(p.rmap.Controls, ctrl)
	return img
}

func (p *plant) read(addr, qty uint16) ([]uint16, error) {
	img := p.image()
	out := make([]uint16, qty)
	for i := range out {
		out[i] = img[addr+uint16(i)] // unmapped addresses read as 0, like most inverters
	}
	return out, nil
}

func (p *plant) HandleHoldingRegisters(req *mb.HoldingRegistersRequest) ([]uint16, error) {
	if !req.IsWrite {
		return p.read(req.Addr, req.Quantity)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, raw := range req.Args {
		addr := req.Addr + uint16(i)
		matched := false
		for name, r := range p.rmap.Controls {
			if r.Address != addr {
				continue
			}
			matched = true
			v, _ := p.rmap.Decode([]uint16{raw}, addr, r)
			switch name {
			case "work_mode":
				if v < 0 || v > 3 {
					return nil, mb.ErrIllegalDataValue
				}
				p.mode = uint16(v)
			case "battery_power_setpoint_w":
				p.setpointW = v
			case "min_soc_pct":
				if v > 90 {
					return nil, mb.ErrIllegalDataValue
				}
				p.minSoC = v
			}
		}
		if !matched {
			return nil, mb.ErrIllegalDataAddress // telemetry registers are read-only
		}
	}
	return nil, nil
}

func (p *plant) HandleInputRegisters(req *mb.InputRegistersRequest) ([]uint16, error) {
	return p.read(req.Addr, req.Quantity)
}

func (p *plant) HandleCoils(*mb.CoilsRequest) ([]bool, error) {
	return nil, mb.ErrIllegalFunction
}

func (p *plant) HandleDiscreteInputs(*mb.DiscreteInputsRequest) ([]bool, error) {
	return nil, mb.ErrIllegalFunction
}
