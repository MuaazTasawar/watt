package telemetry

import (
	"encoding/json"
	"sync"
)

// Hub fans live samples out to WebSocket subscribers, per home.
// Publishing never blocks: a subscriber that falls behind drops messages
// rather than slowing ingestion for everyone.
type Hub struct {
	mu   sync.RWMutex
	subs map[string]map[chan []byte]struct{}
}

func NewHub() *Hub { return &Hub{subs: map[string]map[chan []byte]struct{}{}} }

// Subscribe returns a channel of JSON-encoded samples and an unsubscribe func.
func (h *Hub) Subscribe(homeID string) (<-chan []byte, func()) {
	ch := make(chan []byte, 32)
	h.mu.Lock()
	if h.subs[homeID] == nil {
		h.subs[homeID] = map[chan []byte]struct{}{}
	}
	h.subs[homeID][ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs[homeID], ch)
			if len(h.subs[homeID]) == 0 {
				delete(h.subs, homeID)
			}
			h.mu.Unlock()
		})
	}
}

// Publish sends sample to every subscriber of homeID.
func (h *Hub) Publish(homeID string, sample Sample) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	subs := h.subs[homeID]
	if len(subs) == 0 {
		return
	}
	msg, err := json.Marshal(sample)
	if err != nil {
		return
	}
	for ch := range subs {
		select {
		case ch <- msg:
		default: // slow consumer: drop
		}
	}
}

// Subscribers returns the number of live connections for a home.
func (h *Hub) Subscribers(homeID string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs[homeID])
}
