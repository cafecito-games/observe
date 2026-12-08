// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"sync"

	"github.com/cafecito-games/observe/server/internal/model"
)

// approxRecordBytes is the resident cost charged to each decoded record other
// than an attachment payload. Logs, events, transactions, and the rest carry a
// handful of short strings and a small attribute map; a few hundred bytes each
// is the right order of magnitude, and the gate exists to bound the queue, not
// to measure the heap exactly.
const approxRecordBytes = 512

// envelopeApproxBytes estimates the resident size of a decoded envelope.
// Attachment payloads are counted exactly because they are the only records
// whose size is unbounded per record; everything else is charged a flat rate.
func envelopeApproxBytes(env *model.DecodedEnvelope) int64 {
	if env == nil {
		return 0
	}
	total := int64(0)
	for _, attachment := range env.Attachments {
		total += int64(len(attachment.Data))
	}
	records := len(env.Metrics) +
		len(env.Logs) +
		len(env.Events) +
		len(env.Attachments) +
		len(env.Feedback) +
		len(env.Transactions) +
		len(env.Sessions) +
		len(env.ClientReports)
	return total + int64(records)*approxRecordBytes
}

// byteGate is a weighted semaphore that bounds the bytes resident in the writer
// queue. The queue's item count alone does not bound its memory: a full queue of
// maximum-size envelopes would hold queue_capacity * max_envelope_bytes.
type byteGate struct {
	limit int64

	mu      sync.Mutex
	used    int64
	changed chan struct{}
}

func newByteGate(limit int64) *byteGate {
	return &byteGate{
		limit:   limit,
		changed: make(chan struct{}),
	}
}

// acquire blocks until bytes fit within the gate, ctx is cancelled, or stop is
// closed. An envelope larger than the whole limit is admitted when the gate is
// empty, so an operator who configures a small limit gets backpressure rather
// than a permanent stall.
func (g *byteGate) acquire(ctx context.Context, stop <-chan struct{}, bytes int64) error {
	if g == nil || g.limit <= 0 || bytes <= 0 {
		return nil
	}
	for {
		g.mu.Lock()
		if g.used == 0 || g.used+bytes <= g.limit {
			g.used += bytes
			g.mu.Unlock()
			return nil
		}
		waitForRelease := g.changed
		g.mu.Unlock()

		select {
		case <-waitForRelease:
		case <-stop:
			return ErrReadOnly
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// release returns bytes to the gate and wakes every waiter so each can re-check
// whether its own request now fits.
func (g *byteGate) release(bytes int64) {
	if g == nil || g.limit <= 0 || bytes <= 0 {
		return
	}
	g.mu.Lock()
	g.used -= bytes
	if g.used < 0 {
		g.used = 0
	}
	close(g.changed)
	g.changed = make(chan struct{})
	g.mu.Unlock()
}

// queuedBytes reports the bytes currently held by the writer queue.
func (g *byteGate) queuedBytes() int64 {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.used
}
