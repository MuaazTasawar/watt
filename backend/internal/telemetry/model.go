// Package telemetry ingests, stores and streams inverter measurements.
package telemetry

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// Sample is one inverter reading.
//
// Sign conventions (watts):
//
//	GridW     > 0 importing from grid,  < 0 exporting
//	BatteryW  > 0 discharging to home,  < 0 charging
type Sample struct {
	TS            time.Time `json:"ts"`
	PVW           float64   `json:"pv_w"`
	LoadW         float64   `json:"load_w"`
	GridW         float64   `json:"grid_w"`
	BatteryW      float64   `json:"battery_w"`
	BatterySoC    float64   `json:"battery_soc"`
	GridVoltageV  float64   `json:"grid_voltage_v"`
	InverterTempC *float64  `json:"inverter_temp_c,omitempty"`
	GridAvailable bool      `json:"grid_available"`
}

// Validate rejects physically impossible or badly timestamped samples.
// Edge devices without an RTC may report a wrong clock before NTP syncs.
func (s Sample) Validate(now time.Time) error {
	const maxW = 1_000_000 // 1 MW: far above any home system
	vals := []float64{s.PVW, s.LoadW, s.GridW, s.BatteryW, s.BatterySoC, s.GridVoltageV}
	for _, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("non-finite value")
		}
	}
	switch {
	case s.TS.IsZero():
		return errors.New("missing timestamp")
	case s.TS.After(now.Add(time.Minute)):
		return fmt.Errorf("timestamp %s is in the future", s.TS.Format(time.RFC3339))
	case s.TS.Before(now.Add(-7 * 24 * time.Hour)):
		return fmt.Errorf("timestamp %s is older than 7 days", s.TS.Format(time.RFC3339))
	case s.PVW < 0 || s.PVW > maxW:
		return errors.New("pv_w out of range")
	case s.LoadW < 0 || s.LoadW > maxW:
		return errors.New("load_w out of range")
	case math.Abs(s.GridW) > maxW || math.Abs(s.BatteryW) > maxW:
		return errors.New("grid_w/battery_w out of range")
	case s.BatterySoC < 0 || s.BatterySoC > 100:
		return errors.New("battery_soc out of range")
	case s.GridVoltageV < 0 || s.GridVoltageV > 500:
		return errors.New("grid_voltage_v out of range")
	}
	return nil
}

// Batch is the signed body the edge agent publishes on the telemetry topic.
type Batch struct {
	HomeID       string    `json:"home_id"`
	Seq          uint64    `json:"seq"`
	SentAt       time.Time `json:"sent_at"`
	AgentVersion string    `json:"agent_version"`
	Samples      []Sample  `json:"samples"`
}

// MaxBatchSamples bounds a single message.
const MaxBatchSamples = 120

// StatusMsg is the signed body published on the status topic.
type StatusMsg struct {
	HomeID       string    `json:"home_id"`
	Online       bool      `json:"online"`
	AgentVersion string    `json:"agent_version"`
	At           time.Time `json:"at"`
}

// DeviceStatus is the cloud's view of a home's edge agent.
type DeviceStatus struct {
	Online       bool       `json:"online"`
	AgentVersion string     `json:"agent_version"`
	LastSeq      int64      `json:"last_seq"`
	LastSeenAt   *time.Time `json:"last_seen_at"`
}

// Point is a time-bucketed aggregate of samples.
type Point struct {
	TS          time.Time `json:"ts"`
	PVW         float64   `json:"pv_w"`
	LoadW       float64   `json:"load_w"`
	GridW       float64   `json:"grid_w"`
	BatteryW    float64   `json:"battery_w"`
	BatterySoC  float64   `json:"battery_soc"`
	GridUptime  float64   `json:"grid_uptime"` // fraction of samples with grid present, 0..1
	SampleCount int       `json:"sample_count"`
}

// HourEnergy is the energy measured within one clock hour, in kWh.
type HourEnergy struct {
	Start     time.Time
	PVKWh     float64
	LoadKWh   float64
	ImportKWh float64
	ExportKWh float64
}

// Energy totals over a period, in kWh.
type Energy struct {
	From                time.Time `json:"from"`
	To                  time.Time `json:"to"`
	PVKWh               float64   `json:"pv_kwh"`
	LoadKWh             float64   `json:"load_kwh"`
	GridImportKWh       float64   `json:"grid_import_kwh"`
	GridExportKWh       float64   `json:"grid_export_kwh"`
	BatteryChargeKWh    float64   `json:"battery_charge_kwh"`
	BatteryDischargeKWh float64   `json:"battery_discharge_kwh"`
	OutageMinutes       float64   `json:"outage_minutes"`
	SelfSufficiency     float64   `json:"self_sufficiency"` // 1 - import/load
}
