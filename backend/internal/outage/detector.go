package outage

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/MuaazTasawar/watt/backend/internal/telemetry"
)

// debounceSamples consecutive samples must agree before the grid state flips.
// At a 5 s poll interval this ignores sub-10 s voltage dips and flicker.
const debounceSamples = 2

// EventSink receives outage transitions (e.g. for push notifications).
type EventSink func(ctx context.Context, homeID string, down bool, at time.Time)

// Detector turns the telemetry stream into outage events. It plugs into the
// ingestor as a listener and keeps a small state machine per home.
type Detector struct {
	store  *Store
	logger *slog.Logger

	mu     sync.Mutex
	states map[string]*gridState
	sinks  []EventSink
}

type gridState struct {
	down        bool
	streak      int       // consecutive samples disagreeing with `down`
	streakStart time.Time // timestamp of the first disagreeing sample
	lastTS      time.Time // newest sample processed (drop out-of-order data)
}

func NewDetector(store *Store, logger *slog.Logger) *Detector {
	return &Detector{store: store, logger: logger.With("component", "outage-detector"), states: map[string]*gridState{}}
}

// Restore loads open outages so a restart doesn't forget homes that are
// currently without grid power.
func (d *Detector) Restore(ctx context.Context) error {
	ids, err := d.store.OpenDetected(ctx)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, id := range ids {
		d.states[id] = &gridState{down: true}
	}
	d.logger.Info("detector state restored", "open_outages", len(ids))
	return nil
}

// OnTransition registers a callback for grid down/up transitions.
func (d *Detector) OnTransition(s EventSink) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sinks = append(d.sinks, s)
}

type transition struct {
	down bool
	at   time.Time
}

// Observe is a telemetry.Listener. Samples arrive sorted within a batch;
// samples older than the newest already seen are ignored, because parallel
// ingest workers may deliver batches slightly out of order.
func (d *Detector) Observe(ctx context.Context, homeID string, samples []telemetry.Sample) {
	d.mu.Lock()
	st, ok := d.states[homeID]
	if !ok {
		st = &gridState{}
		d.states[homeID] = st
	}
	var changes []transition
	for _, s := range samples {
		if !s.TS.After(st.lastTS) {
			continue
		}
		st.lastTS = s.TS
		sampleDown := !s.GridAvailable
		if sampleDown == st.down {
			st.streak = 0
			continue
		}
		if st.streak == 0 {
			st.streakStart = s.TS
		}
		st.streak++
		if st.streak >= debounceSamples {
			st.down = sampleDown
			st.streak = 0
			changes = append(changes, transition{down: st.down, at: st.streakStart})
		}
	}
	sinks := append([]EventSink(nil), d.sinks...)
	d.mu.Unlock()

	for _, c := range changes {
		d.apply(ctx, homeID, c, sinks)
	}
}

func (d *Detector) apply(ctx context.Context, homeID string, c transition, sinks []EventSink) {
	log := d.logger.With("home_id", homeID)
	var changed bool
	var err error
	if c.down {
		changed, err = d.store.OpenEvent(ctx, homeID, SourceDetected, c.at)
	} else {
		changed, err = d.store.CloseEvent(ctx, homeID, SourceDetected, c.at)
	}
	if err != nil {
		log.Error("persist outage transition", "down", c.down, "err", err)
		return
	}
	if !changed {
		return
	}
	if c.down {
		log.Info("grid outage started", "at", c.at)
	} else {
		log.Info("grid restored", "at", c.at)
	}
	for _, s := range sinks {
		s(ctx, homeID, c.down, c.at)
	}
}

// GridDown reports the detector's current view of a home's grid.
func (d *Detector) GridDown(homeID string) (down, known bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, ok := d.states[homeID]
	if !ok {
		return false, false
	}
	return st.down, true
}
