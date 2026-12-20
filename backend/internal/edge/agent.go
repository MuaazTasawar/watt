// Package edge implements the agent that runs inside the home (e.g. on a
// Raspberry Pi next to the inverter). It polls the inverter over Modbus,
// buffers readings locally, and ships them to the cloud as signed MQTT batches.
package edge

import (
	"context"
	"encoding/hex"
	"encoding/json"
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
const Version = "1.0.0"

// maxBuffer holds ~24h of readings at a 5s poll interval, so a home that loses
// internet during a long outage still uploads its full history afterwards.
const maxBuffer = 17_280

// Agent is the edge process.
type Agent struct {
	cfg    config.Edge
	secret []byte
	rmap   *modbus.RegisterMap
	reader *modbus.Reader
	logger *slog.Logger

	mq  atomic.Pointer[mqttx.Client]
	seq atomic.Uint64

	buf    *buffer
	upload *uploader

	// Control state (guarded by ctrlMu).
	ctrlMu          sync.Mutex
	active          *mqttx.Command // command currently driving the inverter
	recent          *recentIDs
	failsafePending bool // revert to self-use as soon as the inverter answers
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
		buf:    &buffer{max: maxBuffer},
		recent: newRecentIDs(256),
		// After a reboot we can't know what the last command was or whether
		// it is still valid, so start from the safe default.
		failsafePending: true,
	}
	// Sequence numbers start at the boot time so they keep increasing across
	// restarts without persisting state.
	a.seq.Store(uint64(time.Now().UnixMilli()))
	a.upload = newUploader(a.buf, a.logger)
	a.upload.nextSeq = func() uint64 { return a.seq.Add(1) }
	a.upload.connected = func() bool { mq := a.mq.Load(); return mq != nil && mq.Connected() }
	a.upload.send = a.sendBatch
	return a, nil
}

// Run polls the inverter until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	defer a.reader.Close()
	a.logger.Info("edge agent starting", "version", Version, "inverter", a.cfg.ModbusURL,
		"register_map", a.rmap.Name, "poll", a.cfg.PollInterval)

	go a.connect(ctx)

	// Uploading has its own goroutine: a hanging connection must never delay
	// the next reading or the watchdog below.
	uploaderDone := make(chan struct{})
	go func() {
		defer close(uploaderDone)
		a.upload.run(ctx)
	}()

	poll := time.NewTicker(a.cfg.PollInterval)
	defer poll.Stop()
	var lastReadErr time.Time
	for {
		select {
		case <-ctx.Done():
			<-uploaderDone
			a.shutdown()
			return nil
		case <-poll.C:
			a.enforceControl()
			s, err := a.readSample()
			if err != nil {
				if time.Since(lastReadErr) > time.Minute { // don't flood logs while the inverter is down
					a.logger.Warn("inverter read failed", "err", err)
					lastReadErr = time.Now()
				}
				continue
			}
			if dropped := a.buf.push(s); dropped > 0 {
				a.logger.Warn("offline buffer full, dropping oldest readings", "dropped", dropped)
			}
			signal(a.upload.newReading)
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
		// The production broker only lets a client use the topics of the home
		// named by its client ID (deploy/mosquitto/acl).
		ClientID: a.cfg.HomeID,
		Will:     &mqttx.Will{Topic: mqttx.StatusTopic(a.cfg.HomeID), Payload: will, Retained: true},
		OnConnect: func() {
			a.announce(ctx, true)
			signal(a.upload.reconnected)
		},
	}, a.logger)
	if err != nil {
		if ctx.Err() == nil {
			a.logger.Error("mqtt connect failed", "err", err)
		}
		return
	}
	a.mq.Store(mq)
	if err := mq.Subscribe(mqttx.CommandTopic(a.cfg.HomeID), 1, func(_ string, payload []byte) {
		a.onCommand(ctx, payload)
	}); err != nil {
		a.logger.Error("subscribe to commands failed", "err", err)
	}
	if err := mq.Subscribe(mqttx.ReceiptTopic(a.cfg.HomeID), 0, func(_ string, payload []byte) {
		a.onReceipt(payload)
	}); err != nil {
		a.logger.Error("subscribe to receipts failed", "err", err)
	}
}

// ---- Control ----

// onCommand verifies, validates and applies a command from the cloud.
func (a *Agent) onCommand(ctx context.Context, payload []byte) {
	body, err := mqttx.Open(a.secret, payload)
	if err != nil {
		a.logger.Warn("rejected command: bad signature or envelope", "err", err)
		return // can't trust the ID in an unsigned message, so no ack
	}
	var c mqttx.Command
	if err := json.Unmarshal(body, &c); err != nil {
		a.logger.Warn("rejected command: bad body", "err", err)
		return
	}

	a.ctrlMu.Lock()
	isNew := a.recent.Add(c.ID)
	a.ctrlMu.Unlock()
	if !isNew {
		return // MQTT redelivery
	}

	if err := ValidateCommand(c, a.cfg.HomeID, time.Now()); err != nil {
		a.logger.Warn("rejected command", "command_id", c.ID, "err", err)
		a.ack(ctx, c.ID, mqttx.AckRejected, err.Error())
		return
	}
	if err := a.applyToInverter(c.Mode, c.PowerW, c.MinSoC); err != nil {
		a.logger.Error("apply command failed", "command_id", c.ID, "err", err)
		a.ack(ctx, c.ID, mqttx.AckFailed, err.Error())
		return
	}

	a.ctrlMu.Lock()
	a.active = &c
	a.failsafePending = false
	a.ctrlMu.Unlock()
	a.logger.Info("command applied", "command_id", c.ID, "mode", c.Mode, "power_w", c.PowerW,
		"min_soc", c.MinSoC, "expires_at", c.ExpiresAt, "reason", c.Reason)
	a.ack(ctx, c.ID, mqttx.AckApplied, "")
}

// applyToInverter writes limits first and the mode last, so the inverter
// never runs a new mode with a stale setpoint.
func (a *Agent) applyToInverter(mode string, powerW, minSoC float64) error {
	if err := a.reader.WriteControl("min_soc_pct", minSoC); err != nil {
		return err
	}
	if err := a.reader.WriteControl("battery_power_setpoint_w", powerW); err != nil {
		return err
	}
	return a.reader.WriteControl("work_mode", modeRegister[mode])
}

// enforceControl is the watchdog, run every poll: it reverts to self-use when
// the active command expires (e.g. the cloud is unreachable) and completes a
// pending boot-time fail-safe once the inverter is reachable.
func (a *Agent) enforceControl() {
	a.ctrlMu.Lock()
	expired := a.active != nil && time.Now().After(a.active.ExpiresAt)
	pending := a.failsafePending
	var expiredID string
	if expired {
		expiredID = a.active.ID
	}
	a.ctrlMu.Unlock()
	if !expired && !pending {
		return
	}

	if err := a.applyToInverter(mqttx.ModeSelfUse, 0, minAllowedSoC*2); err != nil {
		return // inverter unreachable; try again next poll
	}
	a.ctrlMu.Lock()
	if expired && a.active != nil && a.active.ID == expiredID {
		a.active = nil
	}
	a.failsafePending = false
	a.ctrlMu.Unlock()
	if expired {
		a.logger.Warn("command expired without renewal; reverted to self-use", "command_id", expiredID)
	} else {
		a.logger.Info("fail-safe: inverter set to self-use at startup")
	}
}

func (a *Agent) ack(ctx context.Context, commandID, status, reason string) {
	mq := a.mq.Load()
	if mq == nil {
		return
	}
	payload, err := mqttx.Seal(a.secret, mqttx.Ack{
		CommandID: commandID, HomeID: a.cfg.HomeID, Status: status, Reason: reason, At: time.Now().UTC(),
	})
	if err != nil {
		return
	}
	if err := mq.Publish(ctx, mqttx.AckTopic(a.cfg.HomeID), 1, false, payload); err != nil {
		a.logger.Warn("publish ack failed", "command_id", commandID, "err", err)
	}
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

// sendBatch publishes one signed batch and waits for the broker to take it.
func (a *Agent) sendBatch(ctx context.Context, seq uint64, batch []telemetry.Sample) error {
	mq := a.mq.Load()
	if mq == nil {
		return mqttx.ErrNotConnected
	}
	payload, err := mqttx.Seal(a.secret, telemetry.Batch{
		HomeID:       a.cfg.HomeID,
		Seq:          seq,
		SentAt:       time.Now().UTC(),
		AgentVersion: Version,
		Samples:      batch,
	})
	if err != nil {
		return err
	}
	return mq.Publish(ctx, mqttx.TelemetryTopic(a.cfg.HomeID), 1, false, payload)
}

// onReceipt handles the API's confirmation that a batch is stored. It is
// signed, because acting on a forged one would delete unsent readings.
func (a *Agent) onReceipt(payload []byte) {
	body, err := mqttx.Open(a.secret, payload)
	if err != nil {
		a.logger.Warn("ignored a receipt", "err", err)
		return
	}
	var r mqttx.Receipt
	if err := json.Unmarshal(body, &r); err != nil || r.HomeID != a.cfg.HomeID {
		return
	}
	select {
	case a.upload.receipts <- r.Seq:
	default: // the batch will be sent again
	}
}

// shutdown announces "offline" and disconnects cleanly.
func (a *Agent) shutdown() {
	mq := a.mq.Load()
	if mq == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if batch, _ := a.buf.peek(telemetry.MaxBatchSamples); len(batch) > 0 {
		_ = a.sendBatch(ctx, a.seq.Add(1), batch) // last chance before the buffer is gone
	}
	a.announce(ctx, false)
	mq.Close()
	a.logger.Info("edge agent stopped", "unsent", a.buf.len())
}
