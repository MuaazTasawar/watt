package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/MuaazTasawar/watt/backend/internal/home"
	"github.com/MuaazTasawar/watt/backend/internal/metrics"
	"github.com/MuaazTasawar/watt/backend/internal/mqttx"
)

// SecretSource looks up a home's device secret.
type SecretSource interface {
	DeviceSecret(ctx context.Context, homeID string) ([]byte, error)
}

// Listener is notified after a batch of samples is stored (e.g. outage detection).
type Listener func(ctx context.Context, homeID string, samples []Sample)

// maxClockSkew is how far ahead of the server a batch may claim to be sent.
// There is deliberately no tight limit on age: the broker queues batches while
// the API is down, and they must still count when it returns. Replaying an old
// batch changes nothing, because inserts are idempotent and neither live views
// nor "last seen" move backwards.
const maxClockSkew = 5 * time.Minute

// liveWindow is how recent a reading must be to be pushed to live views, so
// an uploading backlog doesn't play back as if it were happening now.
const liveWindow = 2 * time.Minute

// Retry delays for temporary failures such as a database restart.
const (
	firstRetry = 500 * time.Millisecond
	maxRetry   = 10 * time.Second
)

// rejection marks a message that can never be stored, however often it is
// retried (bad signature, malformed, unknown home).
type rejection struct{ reason string }

func (r rejection) Error() string { return r.reason }

func reject(format string, args ...any) error {
	return rejection{fmt.Sprintf(format, args...)}
}

const secretTTL = 5 * time.Minute

type message struct {
	topic   string
	payload []byte
	ack     func()
}

// Ingestor verifies, validates and stores telemetry arriving over MQTT.
type Ingestor struct {
	store   *Store
	secrets SecretSource
	hub     *Hub
	logger  *slog.Logger

	queue   chan message
	publish func(ctx context.Context, topic string, payload []byte) error // sends receipts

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
		publish: func(context.Context, string, []byte) error { return nil }, // set by Start
		cache:   map[string]cachedSecret{},
	}
}

// OnSamples registers a listener called after each stored batch.
func (in *Ingestor) OnSamples(l Listener) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.listeners = append(in.listeners, l)
}

// Queued is the number of messages waiting to be processed.
func (in *Ingestor) Queued() int { return len(in.queue) }

// Start subscribes to telemetry/status topics and runs `workers` processors
// until ctx is cancelled.
//
// A message is acknowledged only once it is stored (or can never be). The
// broker keeps everything unacknowledged and delivers it again after a crash
// or restart, and stops sending when too much is outstanding, so a database
// outage slows ingestion down instead of losing readings.
func (in *Ingestor) Start(ctx context.Context, mq *mqttx.Client, workers int) error {
	in.publish = func(ctx context.Context, topic string, payload []byte) error {
		return mq.Publish(ctx, topic, 0, false, payload)
	}
	enqueue := func(topic string, payload []byte, ack func()) {
		select {
		case in.queue <- message{topic: topic, payload: payload, ack: ack}:
		case <-ctx.Done():
		}
	}
	if err := mq.SubscribeManualAck(mqttx.AllTelemetry, 1, enqueue); err != nil {
		return err
	}
	if err := mq.SubscribeManualAck(mqttx.AllStatus, 1, enqueue); err != nil {
		return err
	}
	for i := 0; i < workers; i++ {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case m := <-in.queue:
					in.process(ctx, m, in.handle)
				}
			}
		}()
	}
	return nil
}

// process runs handle until the message is stored or rejected, then
// acknowledges it. It returns without acknowledging if ctx ends first.
func (in *Ingestor) process(ctx context.Context, m message, handle func(context.Context, message) error) {
	homeID, kind, _ := mqttx.ParseHomeTopic(m.topic)
	if kind != mqttx.KindTelemetry && kind != mqttx.KindStatus {
		kind = "unknown"
	}
	log := in.logger.With("home_id", homeID, "kind", kind)
	delay := firstRetry
	for {
		err := handle(ctx, m)
		var rejected rejection
		switch {
		case err == nil:
			metrics.IngestMessages.WithLabelValues(kind, "stored").Inc()
			m.ack()
			return
		case errors.As(err, &rejected):
			log.Warn("message rejected", "reason", rejected.reason)
			metrics.IngestMessages.WithLabelValues(kind, "rejected").Inc()
			m.ack()
			return
		case ctx.Err() != nil:
			return
		}
		log.Error("message not stored yet, will retry", "err", err, "retry_in", delay.String())
		metrics.IngestMessages.WithLabelValues(kind, "retried").Inc()
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, maxRetry)
	}
}

// permanent turns database errors that retrying can't fix (bad data, or the
// home was deleted) into rejections.
func permanent(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (strings.HasPrefix(pg.Code, "22") || strings.HasPrefix(pg.Code, "23")) {
		return reject("database refused it: %s", pg.Message)
	}
	return err
}

func (in *Ingestor) handle(ctx context.Context, m message) error {
	homeID, kind, ok := mqttx.ParseHomeTopic(m.topic)
	if !ok {
		return reject("unexpected topic")
	}
	if _, err := uuid.Parse(homeID); err != nil {
		return reject("bad home id in topic")
	}
	body, err := in.open(ctx, homeID, m.payload)
	if err != nil {
		return err
	}
	switch kind {
	case mqttx.KindTelemetry:
		var b Batch
		if err := json.Unmarshal(body, &b); err != nil {
			return reject("bad body: %v", err)
		}
		err := permanent(in.storeBatch(ctx, homeID, b))
		var rejected rejection
		if err == nil || errors.As(err, &rejected) {
			// Also for a batch that can never be stored: the device must not
			// keep sending it, with everything newer waiting behind it.
			in.sendReceipt(ctx, homeID, b.Seq)
		}
		return err
	case mqttx.KindStatus:
		return permanent(in.handleStatus(ctx, homeID, body))
	}
	return reject("unexpected message kind")
}

// open verifies the signature, refetching the secret once on failure so a
// freshly rotated secret is picked up without waiting for the cache TTL.
func (in *Ingestor) open(ctx context.Context, homeID string, payload []byte) (json.RawMessage, error) {
	for _, refetch := range []bool{false, true} {
		secret, err := in.secret(ctx, homeID, refetch)
		if err != nil {
			return nil, err
		}
		body, err := mqttx.Open(secret, payload)
		if err == nil {
			return body, nil
		}
		if !errors.Is(err, mqttx.ErrBadSignature) {
			return nil, reject("%v", err)
		}
	}
	return nil, reject("invalid signature")
}

func (in *Ingestor) secret(ctx context.Context, homeID string, force bool) ([]byte, error) {
	in.mu.Lock()
	c, ok := in.cache[homeID]
	in.mu.Unlock()
	if ok && !force && time.Since(c.fetched) < secretTTL {
		return c.secret, nil
	}
	secret, err := in.secrets.DeviceSecret(ctx, homeID)
	if errors.Is(err, home.ErrNotFound) {
		return nil, reject("unknown home")
	}
	if err != nil {
		return nil, err
	}
	in.mu.Lock()
	in.cache[homeID] = cachedSecret{secret: secret, fetched: time.Now()}
	in.mu.Unlock()
	return secret, nil
}

// sendReceipt is best effort: without it the device sends the batch again.
func (in *Ingestor) sendReceipt(ctx context.Context, homeID string, seq uint64) {
	secret, err := in.secret(ctx, homeID, false)
	if err != nil {
		return
	}
	payload, err := mqttx.Seal(secret, mqttx.Receipt{HomeID: homeID, Seq: seq})
	if err != nil {
		return
	}
	if err := in.publish(ctx, mqttx.ReceiptTopic(homeID), payload); err != nil {
		in.logger.Warn("receipt not sent", "home_id", homeID, "seq", seq, "err", err)
	}
}

// storeBatch validates and stores one batch whose signature has been checked.
func (in *Ingestor) storeBatch(ctx context.Context, homeID string, b Batch) error {
	now := time.Now()
	switch {
	case b.HomeID != homeID:
		return reject("home id does not match the topic")
	case b.SentAt.After(now.Add(maxClockSkew)):
		return reject("sent_at %s is in the future", b.SentAt.Format(time.RFC3339))
	case len(b.Samples) > MaxBatchSamples:
		return reject("batch of %d samples is too large", len(b.Samples))
	}

	valid := make([]Sample, 0, len(b.Samples))
	var lastErr error
	for _, s := range b.Samples {
		if err := s.Validate(now); err != nil {
			lastErr = err
			continue
		}
		valid = append(valid, s)
	}
	if dropped := len(b.Samples) - len(valid); dropped > 0 {
		in.logger.Warn("invalid samples dropped", "home_id", homeID, "dropped", dropped, "last_error", lastErr)
	}
	if len(valid) == 0 {
		return reject("no valid samples")
	}
	sort.Slice(valid, func(i, j int) bool { return valid[i].TS.Before(valid[j].TS) })

	inserted, err := in.store.InsertSamples(ctx, homeID, valid)
	if err != nil {
		return err
	}
	// The agent was alive when it sent this, not when a queued copy arrived.
	seen := b.SentAt
	if seen.After(now) {
		seen = now
	}
	if err := in.store.TouchStatus(ctx, homeID, true, b.AgentVersion, b.Seq, &seen); err != nil {
		return fmt.Errorf("update device status: %w", err)
	}
	metrics.IngestSamples.Add(float64(inserted))
	in.logger.Debug("telemetry stored", "home_id", homeID, "samples", len(valid), "inserted", inserted, "seq", b.Seq)

	if newest := valid[len(valid)-1]; now.Sub(newest.TS) < liveWindow {
		in.hub.Publish(homeID, newest)
	}

	in.mu.Lock()
	listeners := append([]Listener(nil), in.listeners...)
	in.mu.Unlock()
	for _, l := range listeners {
		l(ctx, homeID, valid)
	}
	return nil
}

func (in *Ingestor) handleStatus(ctx context.Context, homeID string, body json.RawMessage) error {
	var st StatusMsg
	if err := json.Unmarshal(body, &st); err != nil || st.HomeID != homeID {
		return reject("bad status body")
	}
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
		return err
	}
	in.logger.Info("device status", "home_id", homeID, "online", st.Online, "version", st.AgentVersion)
	return nil
}
