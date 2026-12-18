package modbus

import (
	"fmt"
	"io"
	"log"
	"sync"
	"time"

	mb "github.com/simonvetter/modbus"
)

// Reader reads telemetry from and writes controls to one inverter.
// It (re)connects lazily: after any I/O error the connection is dropped and
// re-opened on the next call, so a rebooting inverter heals by itself.
type Reader struct {
	url  string
	rmap *RegisterMap

	mu     sync.Mutex
	client *mb.ModbusClient
}

// NewReader creates a reader for the inverter at url (e.g. tcp://192.168.1.50:502).
func NewReader(url string, rmap *RegisterMap) *Reader {
	return &Reader{url: url, rmap: rmap}
}

func (r *Reader) ensureOpen() error {
	if r.client != nil {
		return nil
	}
	c, err := mb.NewClient(&mb.ClientConfiguration{
		URL:     r.url,
		Timeout: 2 * time.Second,
		Logger:  log.New(io.Discard, "", 0),
	})
	if err != nil {
		return fmt.Errorf("modbus client: %w", err)
	}
	if err := c.Open(); err != nil {
		return fmt.Errorf("modbus open %s: %w", r.url, err)
	}
	if err := c.SetUnitId(r.rmap.UnitID); err != nil {
		_ = c.Close()
		return err
	}
	r.client = c
	return nil
}

func (r *Reader) drop() {
	if r.client != nil {
		_ = r.client.Close()
		r.client = nil
	}
}

func regType(kind string) mb.RegType {
	if kind == "input" {
		return mb.INPUT_REGISTER
	}
	return mb.HOLDING_REGISTER
}

// ReadTelemetry reads every telemetry register in one request and returns
// engineering values keyed by register name.
func (r *Reader) ReadTelemetry() (map[string]float64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ensureOpen(); err != nil {
		return nil, err
	}
	lo, hi, kind, err := r.rmap.TelemetrySpan()
	if err != nil {
		return nil, err
	}
	block, err := r.client.ReadRegisters(lo, hi-lo, regType(kind))
	if err != nil {
		r.drop()
		return nil, fmt.Errorf("modbus read: %w", err)
	}
	out := make(map[string]float64, len(r.rmap.Registers))
	for _, name := range r.rmap.Names() {
		v, err := r.rmap.Decode(block, lo, r.rmap.Registers[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out[name] = v
	}
	return out, nil
}

// WriteControl writes an engineering value to a named control register.
func (r *Reader) WriteControl(name string, value float64) error {
	reg, ok := r.rmap.Controls[name]
	if !ok {
		return fmt.Errorf("register map %q has no control %q", r.rmap.Name, name)
	}
	if reg.Kind != "holding" {
		return fmt.Errorf("control %q is not a holding register", name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ensureOpen(); err != nil {
		return err
	}
	regs := r.rmap.Encode(reg, value)
	var err error
	if len(regs) == 1 {
		err = r.client.WriteRegister(reg.Address, regs[0])
	} else {
		err = r.client.WriteRegisters(reg.Address, regs)
	}
	if err != nil {
		r.drop()
		return fmt.Errorf("modbus write %s: %w", name, err)
	}
	return nil
}

// Close releases the connection.
func (r *Reader) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.drop()
}
