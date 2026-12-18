// Package edge implements the agent that runs inside the home (e.g. on a
// Raspberry Pi next to the inverter). It polls the inverter over Modbus,
// buffers readings locally, and ships them to the cloud as signed MQTT batches.
package edge

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/MuaazTasawar/watt/backend/internal/config"
	"github.com/MuaazTasawar/watt/backend/internal/modbus"
	"github.com/MuaazTasawar/watt/backend/internal/mqttx"
	"github.com/MuaazTasawar/watt/backend/internal/telemetry"
)

// Version is reported to the cloud in every batch and status message.
const Version = "0.3.0"

// maxBuffer holds ~24h of readings at a 5s poll interval, so a home that loses
// internet during a long outage still uploads its full history afterwards.
const maxBuffer = 17_280

// maxBatchesPerFlush bounds how long one flush can block the poll loop while
// draining a large backlog.
const maxBatchesPerFlush = 20

// Agent is the edge process.
type Agent struct {
	cfg    config.Edge
	secret []byte
	rmap   *modbus.RegisterMap
	reader *modbus.Reader
	logger *slog.Logger

	mq  atomic.Pointer[mqttx.Client]
	seq atomic.Uint64

	mu  sync.Mutex
	buf []telemetry.Sample
}

// New validates configuration and loads the inverter register map.
func New(cfg config.Edge, logger *slog.Logger) (*Agent, error) {
	if _, err := uuid.Parse(cfg.HomeID); err != nil {
		return nil, fmt.Errorf("WATT_EDGE_HOME_ID is not a valid UUID")
	}
	secret, err := hex.DecodeString(string(cfg.DeviceSecret))
	if err != nil || len(secret) != 32 {
		return nil, errors.New("WATT_EDGE_DEVICE_SECRET must be the 64-hex-character secret shown when the home was created")
	}
	rmap, err := modbus.LoadRegisterMap(cfg.RegisterMap)
	if err != nil {
		return nil, err
	}
	a := &Agent{
		cfg:    cfg,
		secret: secret,
		rmap:   rmap,
		reader: modbus.NewReader(cfg.ModbusURL, rmap),
		logger: logger.With("home_id", cfg.HomeID),
	}
	// Sequence numbers start at the boot time so they keep increasing across
	// restarts without persisting state.
	a.seq.Store(uint64(time.Now().UnixMilli()))
	return a, nil
}

// Run polls the inverter until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	defer a.reader.Close()
	a.logger.Info("edge agent starting", "version", Version, "inverter", a.cfg.ModbusURL,
		"register_map", a.rmap.Name, "poll", a.cfg.PollInterval)

	go a.connect(ctx)

	poll := time.NewTicker(a.cfg.PollInterval)
	defer poll.Stop()
	var lastReadErr time.Time
	for {
		select {
		case <-ctx.Done():
			a.shutdown()
			return nil
		case <-poll.C:
			s, err := a.readSample()
			if err != nil {
				if time.Since(lastReadErr) > time.Minute { // don't flood logs while the inverter is down
					a.logger.Warn("inverter read failed", "err", err)
					lastReadErr = time.Now()
				}
				continue
			}
			a.push(s)
			a.flush(ctx)
		}
	}
}

// connect dials the broker in the background; readings keep buffering
// until it succeeds.
func (a *Agent) connect(ctx context.Context) {
	will, err := mqttx.Seal(a.secret, a.status(false))
	if err != nil {
		a.logger.Error("seal will", "err", err)
		return
	}
	mq, err := mqttx.Connect(ctx, a.cfg.MQTT, mqttx.Options{
		ClientID:  "watt-edge-" + a.cfg.HomeID,
		Will:      &mqttx.Will{Topic: mqttx.StatusTopic(a.cfg.HomeID), Payload: will, Retained: true},
		OnConnect: func() { a.announce(ctx, true) },
	}, a.logger)
	if err != nil {
		if ctx.Err() == nil {
			a.logger.Error("mqtt connect failed", "err", err)
		}
		return
	}
	a.mq.Store(mq)
}

func (a *Agent) status(online bool) telemetry.StatusMsg {
	return telemetry.StatusMsg{HomeID: a.cfg.HomeID, Online: online, AgentVersion: Version, At: time.Now().UTC()}
}

func (a *Agent) announce(ctx context.Context, online bool) {
	mq := a.mq.Load()
	if mq == nil {
		// OnConnect can fire before Connect returns; wait briefly for the pointer.
		for i := 0; i < 50 && mq == nil; i++ {
			time.Sleep(100 * time.Millisecond)
			mq = a.mq.Load()
		}
		if mq == nil {
			return
		}
	}
	payload, err := mqttx.Seal(a.secret, a.status(online))
	if err != nil {
		return
	}
	if err := mq.Publish(ctx, mqttx.StatusTopic(a.cfg.HomeID), 1, true, payload); err != nil {
		a.logger.Warn("publish status failed", "err", err)
	}
}

func (a *Agent) readSample() (telemetry.Sample, error) {
	v, err := a.reader.ReadTelemetry()
	if err != nil {
		return telemetry.Sample{}, err
	}
	s := telemetry.Sample{
		TS:            time.Now().UTC().Truncate(time.Millisecond),
		PVW:           v["pv_power_w"],
		LoadW:         v["load_power_w"],
		GridW:         v["grid_power_w"],
		BatteryW:      v["battery_power_w"],
		BatterySoC:    v["battery_soc_pct"],
		GridVoltageV:  v["grid_voltage_v"],
		GridAvailable: v["grid_voltage_v"] >= a.rmap.GridPresentMinVoltage,
	}
	if t, ok := v["inverter_temp_c"]; ok {
		s.InverterTempC = &t
	}
	return s, nil
}

func (a *Agent) push(s telemetry.Sample) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.buf = append(a.buf, s)
	if over := len(a.buf) - maxBuffer; over > 0 {
		a.buf = a.buf[over:] // drop the oldest
		a.logger.Warn("offline buffer full, dropping oldest readings", "dropped", over)
	}
}

// flush publishes buffered samples in batches. A batch is removed from the
// buffer only after the broker acknowledges it (QoS 1), so nothing is lost
// if the connection drops mid-flush.
func (a *Agent) flush(ctx context.Context) {
	mq := a.mq.Load()
	if mq == nil || !mq.Connected() {
		return
	}
	for i := 0; i < maxBatchesPerFlush; i++ {
		a.mu.Lock()
		n := min(len(a.buf), telemetry.MaxBatchSamples)
		batch := append([]telemetry.Sample(nil), a.buf[:n]...)
		a.mu.Unlock()
		if n == 0 {
			return
		}

		payload, err := mqttx.Seal(a.secret, telemetry.Batch{
			HomeID:       a.cfg.HomeID,
			Seq:          a.seq.Add(1),
			SentAt:       time.Now().UTC(),
			AgentVersion: Version,
			Samples:      batch,
		})
		if err != nil {
			a.logger.Error("seal batch", "err", err)
			return
		}
		if err := mq.Publish(ctx, mqttx.TelemetryTopic(a.cfg.HomeID), 1, false, payload); err != nil {
			a.logger.Warn("publish failed; will retry", "err", err, "buffered", a.buffered())
			return
		}

		a.mu.Lock()
		a.buf = a.buf[n:]
		a.mu.Unlock()
		if n > 1 {
			a.logger.Info("uploaded backlog batch", "samples", n, "remaining", a.buffered())
		}
	}
}

func (a *Agent) buffered() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.buf)
}

// shutdown announces "offline" and disconnects cleanly.
func (a *Agent) shutdown() {
	mq := a.mq.Load()
	if mq == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	a.flush(ctx)
	a.announce(ctx, false)
	mq.Close()
	a.logger.Info("edge agent stopped", "unsent", a.buffered())
}
