package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/MuaazTasawar/watt/backend/internal/mqttx"
)

// SecretSource looks up a home's device secret.
type SecretSource interface {
	DeviceSecret(ctx context.Context, homeID string) ([]byte, error)
}

// Listener is notified after a batch of samples is stored (e.g. outage detection).
type Listener func(ctx context.Context, homeID string, samples []Sample)

// maxClockSkew bounds how far a batch's sent_at may be from server time.
// Together with idempotent inserts, this neutralises replayed messages.
const maxClockSkew = 5 * time.Minute

const secretTTL = 5 * time.Minute

type message struct {
	topic   string
	payload []byte
}

// Ingestor verifies, validates and stores telemetry arriving over MQTT.
type Ingestor struct {
	store   *Store
	secrets SecretSource
	hub     *Hub
	logger  *slog.Logger

	queue chan message

	mu        sync.Mutex
	cache     map[string]cachedSecret
	listeners []Listener
}

type cachedSecret struct {
	secret  []byte
	fetched time.Time
}

func NewIngestor(store *Store, secrets SecretSource, hub *Hub, logger *slog.Logger) *Ingestor {
	return &Ingestor{
		store:   store,
		secrets: secrets,
		hub:     hub,
		logger:  logger.With("component", "ingest"),
		queue:   make(chan message, 1024),
		cache:   map[string]cachedSecret{},
	}
}

// OnSamples registers a listener called after each stored batch.
func (in *Ingestor) OnSamples(l Listener) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.listeners = append(in.listeners, l)
}

// Start subscribes to telemetry/status topics and runs `workers` processors
// until ctx is cancelled. A full queue blocks the MQTT callback, which applies
// backpressure to the broker instead of dropping QoS 1 messages.
func (in *Ingestor) Start(ctx context.Context, mq *mqttx.Client, workers int) error {
	enqueue := func(topic string, payload []byte) {
		select {
		case in.queue <- message{topic: topic, payload: payload}:
		case <-ctx.Done():
		}
	}
	if err := mq.Subscribe(mqttx.AllTelemetry, 1, enqueue); err != nil {
		return err
	}
	if err := mq.Subscribe(mqttx.AllStatus, 1, enqueue); err != nil {
		return err
	}
	for i := 0; i < workers; i++ {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case m := <-in.queue:
					in.handle(ctx, m)
				}
			}
		}()
	}
	return nil
}

func (in *Ingestor) handle(ctx context.Context, m message) {
	homeID, kind, ok := mqttx.ParseHomeTopic(m.topic)
	if !ok {
		return
	}
	log := in.logger.With("home_id", homeID, "kind", kind)
	if _, err := uuid.Parse(homeID); err != nil {
		log.Warn("dropping message: bad home id in topic")
		return
	}

	body, err := in.open(ctx, homeID, m.payload)
	if err != nil {
		log.Warn("dropping message", "err", err)
		return
	}

	switch kind {
	case mqttx.KindTelemetry:
		in.handleTelemetry(ctx, log, homeID, body)
	case mqttx.KindStatus:
		in.handleStatus(ctx, log, homeID, body)
	}
}

// open verifies the signature, refetching the secret once on failure so a
// freshly rotated secret is picked up without waiting for the cache TTL.
func (in *Ingestor) open(ctx context.Context, homeID string, payload []byte) (json.RawMessage, error) {
	secret, err := in.secret(ctx, homeID, false)
	if err != nil {
		return nil, err
	}
	body, err := mqttx.Open(secret, payload)
	if errors.Is(err, mqttx.ErrBadSignature) {
		if secret, err = in.secret(ctx, homeID, true); err != nil {
			return nil, err
		}
		body, err = mqttx.Open(secret, payload)
	}
	return body, err
}

func (in *Ingestor) secret(ctx context.Context, homeID string, force bool) ([]byte, error) {
	in.mu.Lock()
	c, ok := in.cache[homeID]
	in.mu.Unlock()
	if ok && !force && time.Since(c.fetched) < secretTTL {
		return c.secret, nil
	}
	secret, err := in.secrets.DeviceSecret(ctx, homeID)
	if err != nil {
		return nil, err
	}
	in.mu.Lock()
	in.cache[homeID] = cachedSecret{secret: secret, fetched: time.Now()}
	in.mu.Unlock()
	return secret, nil
}

func (in *Ingestor) handleTelemetry(ctx context.Context, log *slog.Logger, homeID string, body json.RawMessage) {
	var b Batch
	if err := json.Unmarshal(body, &b); err != nil {
		log.Warn("dropping telemetry: bad body", "err", err)
		return
	}
	now := time.Now()
	if b.HomeID != homeID {
		log.Warn("dropping telemetry: home id mismatch")
		return
	}
	if d := now.Sub(b.SentAt); d > maxClockSkew || d < -maxClockSkew {
		log.Warn("dropping telemetry: sent_at outside allowed skew", "sent_at", b.SentAt)
		return
	}
	if len(b.Samples) > MaxBatchSamples {
		log.Warn("dropping telemetry: batch too large", "samples", len(b.Samples))
		return
	}

	valid := make([]Sample, 0, len(b.Samples))
	for _, s := range b.Samples {
		if err := s.Validate(now); err != nil {
			log.Debug("dropping invalid sample", "err", err)
			continue
		}
		valid = append(valid, s)
	}
	if dropped := len(b.Samples) - len(valid); dropped > 0 {
		log.Warn("invalid samples dropped", "dropped", dropped)
	}
	if len(valid) == 0 {
		return
	}
	sort.Slice(valid, func(i, j int) bool { return valid[i].TS.Before(valid[j].TS) })

	inserted, err := in.store.InsertSamples(ctx, homeID, valid)
	if err != nil {
		log.Error("store telemetry failed", "err", err)
		return
	}
	if err := in.store.TouchStatus(ctx, homeID, true, b.AgentVersion, b.Seq, &now); err != nil {
		log.Error("update device status failed", "err", err)
	}
	log.Debug("telemetry stored", "samples", len(valid), "inserted", inserted, "seq", b.Seq)

	in.hub.Publish(homeID, valid[len(valid)-1])

	in.mu.Lock()
	listeners := append([]Listener(nil), in.listeners...)
	in.mu.Unlock()
	for _, l := range listeners {
		l(ctx, homeID, valid)
	}
}

func (in *Ingestor) handleStatus(ctx context.Context, log *slog.Logger, homeID string, body json.RawMessage) {
	var st StatusMsg
	if err := json.Unmarshal(body, &st); err != nil || st.HomeID != homeID {
		log.Warn("dropping status: bad body")
		return
	}
	// Status messages are retained and the "offline" will is signed when the
	// agent connects, so they are not subject to the freshness window.
	// last_seen_at only moves forward for "online", and never into the future.
	var at *time.Time
	if st.Online {
		t := st.At
		if now := time.Now(); t.After(now) {
			t = now
		}
		at = &t
	}
	if err := in.store.TouchStatus(ctx, homeID, st.Online, st.AgentVersion, 0, at); err != nil {
		log.Error("update device status failed", "err", err)
		return
	}
	log.Info("device status", "online", st.Online, "version", st.AgentVersion)
}
