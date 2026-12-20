package edge

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MuaazTasawar/watt/backend/internal/telemetry"
)

// cloud is a broker plus API whose failures the test controls. The broker
// always confirms, like a real one; only the API stores and sends receipts.
type cloud struct {
	mu       sync.Mutex // the uploader and the test both use it
	u        *uploader
	apiUp    bool
	keeps    bool // the broker queues for an absent API (false: it forgot it)
	queue    []func()
	stored   map[float64]bool
	messages int
}

func (c *cloud) send(_ context.Context, seq uint64, batch []telemetry.Sample) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.messages++
	store := func() {
		for _, s := range batch {
			c.stored[s.LoadW] = true
		}
		select {
		case c.u.receipts <- seq:
		default: // like Agent.onReceipt: never block, the batch is sent again
		}
	}
	switch {
	case c.apiUp:
		store()
	case c.keeps:
		c.queue = append(c.queue, store)
	}
	return nil
}

func (c *cloud) apiReturns() {
	// c.mu is held by simulate, as for every at() callback.
	c.apiUp = true
	for _, deliver := range c.queue {
		deliver()
	}
	c.queue = nil
}

// simulate reads every 5 seconds for a total of n readings, calling at(i)
// before reading i, and returns the cloud once the device is idle again.
func simulate(t *testing.T, n int, at func(i int, c *cloud)) *cloud {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	buf := &buffer{max: 1000}
	u := newUploader(buf, slog.New(slog.DiscardHandler))
	c := &cloud{u: u, apiUp: true, stored: map[float64]bool{}}
	seq := uint64(0)
	u.nextSeq = func() uint64 { seq++; return seq }
	u.connected = func() bool { return true }
	u.send = c.send
	go u.run(ctx)
	for i := 0; i < n; i++ {
		c.mu.Lock()
		at(i, c)
		c.mu.Unlock()
		buf.push(telemetry.Sample{LoadW: float64(i)})
		signal(u.newReading)
		time.Sleep(5 * time.Second)
	}
	time.Sleep(2 * time.Minute)
	synctest.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.stored) != n || buf.len() != 0 {
		t.Errorf("stored %d of %d readings, %d still buffered", len(c.stored), n, buf.len())
	}
	cancel()
	return c
}

func TestUploadNormally(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := simulate(t, 20, func(int, *cloud) {})
		if c.messages != 20 {
			t.Errorf("%d messages for 20 readings, want one each", c.messages)
		}
	})
}

func TestNothingLostWhenTheBrokerForgetsTheAPI(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		simulate(t, 40, func(i int, c *cloud) {
			if i == 10 { // broker and API crash: messages are confirmed, then dropped
				c.apiUp, c.keeps = false, false
			}
			if i == 20 {
				c.apiReturns()
			}
		})
	})
}

func TestLongAPIOutageDoesNotFloodTheBroker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const hour = 720 // readings at 5 s
		before, during := 0, 0
		c := simulate(t, 20+hour, func(i int, c *cloud) {
			switch i {
			case 10:
				c.apiUp, c.keeps = false, true
				before = c.messages
			case 10 + hour:
				during = c.messages - before
				c.apiReturns()
			}
		})
		after := c.messages - before - during
		t.Logf("messages: %d before, %d during, %d after", before, during, after)
		if during > 65 {
			t.Errorf("%d messages during a one-hour outage, want about one a minute", during)
		}
		if after > 30 { // 6 full batches of backlog and the 10 readings that follow
			t.Errorf("%d messages to catch up, want about 16", after)
		}
	})
}
