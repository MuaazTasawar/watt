package edge

import (
	"context"
	"log/slog"
	"time"

	"github.com/MuaazTasawar/watt/backend/internal/telemetry"
)

const (
	firstReceiptWait = 10 * time.Second
	maxReceiptWait   = time.Minute
)

// uploader moves readings from the buffer to the cloud.
//
// The broker's own confirmation is not enough to delete a reading: a broker
// that crashed forgets that the API was subscribed, and until the API is back
// it confirms messages and throws them away. So a batch counts as delivered
// only when the API says it is stored (a receipt). Without one, it is sent
// again; storing twice is harmless.
type uploader struct {
	buf       *buffer
	connected func() bool
	send      func(ctx context.Context, seq uint64, batch []telemetry.Sample) error
	nextSeq   func() uint64
	logger    *slog.Logger

	newReading  chan struct{} // a reading was buffered
	reconnected chan struct{} // the broker connection was re-established
	receipts    chan uint64   // sequence numbers the API has stored
}

func newUploader(buf *buffer, logger *slog.Logger) *uploader {
	return &uploader{
		buf:         buf,
		logger:      logger,
		newReading:  make(chan struct{}, 1),
		reconnected: make(chan struct{}, 1),
		receipts:    make(chan uint64, 64),
	}
}

// signal wakes a waiting goroutine without ever blocking the caller.
func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// run uploads until ctx is cancelled, one batch at a time. The wait for a
// receipt grows while none arrive, so a long API outage doesn't fill the
// broker with copies of the same backlog.
func (u *uploader) run(ctx context.Context) {
	sent := map[uint64]uint64{} // batch number -> number of its last reading + 1
	wait := firstReceiptWait
	for ctx.Err() == nil {
		batch, end := u.buf.peek(telemetry.MaxBatchSamples)
		if len(batch) == 0 || !u.connected() {
			select {
			case <-ctx.Done():
			case <-u.newReading:
			case <-u.reconnected:
				wait = firstReceiptWait
			}
			continue
		}

		seq := u.nextSeq()
		if err := u.send(ctx, seq, batch); err != nil {
			if ctx.Err() == nil {
				u.logger.Warn("upload failed; readings stay buffered", "err", err, "buffered", u.buf.len())
			}
			select { // don't spin: try again with the next reading
			case <-ctx.Done():
			case <-u.newReading:
			case <-u.reconnected:
			}
			continue
		}
		sent[seq] = end

		result := u.awaitReceipt(ctx, sent, wait)
		if result == stored {
			// After an outage, receipts for several overlapping copies come in
			// together. Collect them all before sending more; answering each
			// one with a new batch would keep the duplicates going.
			for len(sent) > 0 && u.awaitReceipt(ctx, sent, firstReceiptWait) == stored {
			}
		}
		switch result {
		case stored:
			wait = firstReceiptWait
			if len(batch) > 1 {
				u.logger.Info("backlog batch stored", "samples", len(batch), "remaining", u.buf.len())
			}
		case noReceipt:
			u.logger.Warn("no receipt from the cloud yet; sending again", "waited", wait.String(), "buffered", u.buf.len())
			wait = min(wait*2, maxReceiptWait)
		case connectionReset:
			wait = firstReceiptWait
		}
	}
}

type receiptResult int

const (
	stored receiptResult = iota
	noReceipt
	connectionReset
)

// awaitReceipt waits until any sent batch is confirmed. After an API outage
// that is usually an earlier copy, which the broker had kept.
func (u *uploader) awaitReceipt(ctx context.Context, sent map[uint64]uint64, wait time.Duration) receiptResult {
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for {
		select {
		case <-ctx.Done():
			return noReceipt
		case <-timeout.C:
			return noReceipt
		case <-u.reconnected:
			return connectionReset
		case seq := <-u.receipts:
			end, ok := sent[seq]
			if !ok {
				continue // a duplicate, or from before a restart
			}
			u.buf.confirm(end)
			for s, e := range sent {
				if e <= end {
					delete(sent, s)
				}
			}
			return stored
		}
	}
}
