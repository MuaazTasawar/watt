// Package modbus maps inverter Modbus registers to engineering values using
// per-brand YAML register maps, and reads/writes them over Modbus TCP.
package modbus

import (
	"errors"
	"fmt"
	"math"
	"os"
	"sort"

	"gopkg.in/yaml.v3"
)

// Register describes one value in the inverter's register space.
type Register struct {
	Address uint16  `yaml:"address"`
	Type    string  `yaml:"type"`  // uint16 | int16 | uint32 | int32
	Scale   float64 `yaml:"scale"` // engineering = raw * scale
	Kind    string  `yaml:"kind"`  // holding | input
}

// Width returns how many 16-bit registers the value occupies.
func (r Register) Width() uint16 {
	if r.Type == "uint32" || r.Type == "int32" {
		return 2
	}
	return 1
}

// RegisterMap is a parsed inverter register map file.
type RegisterMap struct {
	Name                  string              `yaml:"name"`
	Description           string              `yaml:"description"`
	UnitID                uint8               `yaml:"unit_id"`
	WordOrder             string              `yaml:"word_order"`
	GridPresentMinVoltage float64             `yaml:"grid_present_min_voltage"`
	Registers             map[string]Register `yaml:"registers"`
	Controls              map[string]Register `yaml:"controls"`
}

// Telemetry register names every map must define.
var requiredRegisters = []string{
	"pv_power_w", "load_power_w", "grid_power_w",
	"battery_power_w", "battery_soc_pct", "grid_voltage_v",
}

// LoadRegisterMap reads and validates a register map YAML file.
func LoadRegisterMap(path string) (*RegisterMap, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read register map: %w", err)
	}
	var m RegisterMap
	if err := yaml.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse register map %s: %w", path, err)
	}
	if err := m.validate(); err != nil {
		return nil, fmt.Errorf("register map %s: %w", path, err)
	}
	return &m, nil
}

func (m *RegisterMap) validate() error {
	var errs []error
	if m.UnitID == 0 {
		m.UnitID = 1
	}
	if m.WordOrder == "" {
		m.WordOrder = "high_first"
	}
	if m.WordOrder != "high_first" && m.WordOrder != "low_first" {
		errs = append(errs, fmt.Errorf("word_order must be high_first or low_first"))
	}
	if m.GridPresentMinVoltage <= 0 {
		m.GridPresentMinVoltage = 150
	}
	for _, name := range requiredRegisters {
		if _, ok := m.Registers[name]; !ok {
			errs = append(errs, fmt.Errorf("missing required register %q", name))
		}
	}
	check := func(group string, regs map[string]Register) {
		for name, r := range regs {
			switch r.Type {
			case "uint16", "int16", "uint32", "int32":
			default:
				errs = append(errs, fmt.Errorf("%s.%s: unknown type %q", group, name, r.Type))
			}
			if r.Scale == 0 {
				r.Scale = 1
			}
			if r.Kind == "" {
				r.Kind = "holding"
			}
			if r.Kind != "holding" && r.Kind != "input" {
				errs = append(errs, fmt.Errorf("%s.%s: kind must be holding or input", group, name))
			}
			regs[name] = r
		}
	}
	check("registers", m.Registers)
	check("controls", m.Controls)

	// One telemetry read must stay within the Modbus limit of 125 registers
	// and use a single register kind.
	if lo, hi, kind, err := m.TelemetrySpan(); err != nil {
		errs = append(errs, err)
	} else if hi-lo > 125 {
		errs = append(errs, fmt.Errorf("telemetry registers span %d registers (%s), max 125", hi-lo, kind))
	}
	return errors.Join(errs...)
}

// TelemetrySpan returns [lo, hi) covering all telemetry registers so they can
// be fetched in a single Modbus request.
func (m *RegisterMap) TelemetrySpan() (lo, hi uint16, kind string, err error) {
	lo = math.MaxUint16
	for name, r := range m.Registers {
		if kind == "" {
			kind = r.Kind
		} else if kind != r.Kind {
			return 0, 0, "", fmt.Errorf("register %q: all telemetry registers must share one kind", name)
		}
		if r.Address < lo {
			lo = r.Address
		}
		if end := r.Address + r.Width(); end > hi {
			hi = end
		}
	}
	if len(m.Registers) == 0 {
		return 0, 0, "", errors.New("no telemetry registers")
	}
	return lo, hi, kind, nil
}

// Decode extracts register r from a block of raw registers that starts at base.
func (m *RegisterMap) Decode(block []uint16, base uint16, r Register) (float64, error) {
	off := int(r.Address) - int(base)
	if off < 0 || off+int(r.Width()) > len(block) {
		return 0, fmt.Errorf("register %d outside read block", r.Address)
	}
	var raw float64
	switch r.Type {
	case "uint16":
		raw = float64(block[off])
	case "int16":
		raw = float64(int16(block[off]))
	case "uint32", "int32":
		hiW, loW := block[off], block[off+1]
		if m.WordOrder == "low_first" {
			hiW, loW = loW, hiW
		}
		u := uint32(hiW)<<16 | uint32(loW)
		if r.Type == "int32" {
			raw = float64(int32(u))
		} else {
			raw = float64(u)
		}
	}
	return roundToScale(raw*r.Scale, r.Scale), nil
}

// roundToScale removes float artifacts introduced by scaling (554 * 0.1 =
// 55.400000000000006) by rounding to the scale's decimal precision.
func roundToScale(v, scale float64) float64 {
	if scale >= 1 {
		return v
	}
	decimals := math.Ceil(-math.Log10(scale))
	p := math.Pow(10, decimals)
	return math.Round(v*p) / p
}

// Encode converts an engineering value to raw registers for r, clamping to the
// type's range.
func (m *RegisterMap) Encode(r Register, value float64) []uint16 {
	raw := math.Round(value / r.Scale)
	switch r.Type {
	case "uint16":
		return []uint16{uint16(clamp(raw, 0, math.MaxUint16))}
	case "int16":
		return []uint16{uint16(int16(clamp(raw, math.MinInt16, math.MaxInt16)))}
	default:
		var u uint32
		if r.Type == "int32" {
			u = uint32(int32(clamp(raw, math.MinInt32, math.MaxInt32)))
		} else {
			u = uint32(clamp(raw, 0, math.MaxUint32))
		}
		hiW, loW := uint16(u>>16), uint16(u)
		if m.WordOrder == "low_first" {
			return []uint16{loW, hiW}
		}
		return []uint16{hiW, loW}
	}
}

// Names returns the sorted telemetry register names (stable iteration).
func (m *RegisterMap) Names() []string {
	names := make([]string, 0, len(m.Registers))
	for n := range m.Registers {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func clamp(v, lo, hi float64) float64 {
	return math.Max(lo, math.Min(hi, v))
}
