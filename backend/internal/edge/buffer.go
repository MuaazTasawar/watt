package edge

import (
	"sync"

	"github.com/MuaazTasawar/watt/backend/internal/telemetry"
)

// buffer holds readings until the broker has confirmed them. Reading from the
// inverter and uploading run at the same time, so readings are numbered: a
// confirmation removes exactly what was sent, even if the oldest ones were
// dropped meanwhile because the buffer was full.
type buffer struct {
	max int

	mu    sync.Mutex
	items []telemetry.Sample
	first uint64 // number of items[0]
}

// push adds a reading and returns how many old ones were dropped to fit it.
func (b *buffer) push(s telemetry.Sample) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items = append(b.items, s)
	over := len(b.items) - b.max
	if over <= 0 {
		return 0
	}
	b.items = b.items[over:]
	b.first += uint64(over)
	return over
}

// peek copies up to n of the oldest readings. Pass end to confirm once they
// are safely delivered.
func (b *buffer) peek(n int) (batch []telemetry.Sample, end uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n = min(n, len(b.items))
	return append([]telemetry.Sample(nil), b.items[:n]...), b.first + uint64(n)
}

// confirm removes the readings before end.
func (b *buffer) confirm(end uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if end > b.first {
		b.items = b.items[end-b.first:]
		b.first = end
	}
}

func (b *buffer) len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.items)
}
