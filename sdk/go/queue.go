// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"sync"

	"github.com/cafecito-games/observe/sdk/go/internal/wire"
)

type queuedRecord struct {
	sequence uint64
	record   wire.Record
}

// recordQueue owns the bounded FIFO backlog, monotonic sequence assignment,
// in-flight capacity accounting, flush request flag, and close state for a
// Client. Transport delivery and completion/failure tracking live outside the
// queue.
//
// Pending records are stored in a growable circular buffer (initial capacity
// min(batchSize, queueSize), growing up to queueSize) so dequeue work scales
// with batchSize rather than remaining backlog depth under the queue lock.
// Vacated slots are cleared immediately on dequeue so drained records can be
// garbage collected while the client is idle.
type recordQueue struct {
	mu           sync.Mutex
	queueSize    int
	batchSize    int
	slots        []queuedRecord
	head         int
	count        int
	inFlight     int
	nextSequence uint64
	closing      bool
	flushPending bool
}

func newRecordQueue(queueSize, batchSize int) recordQueue {
	if queueSize < 0 {
		queueSize = 0
	}
	if batchSize <= 0 {
		batchSize = 1
	}
	if batchSize > queueSize {
		batchSize = queueSize
	}
	var slots []queuedRecord
	if batchSize > 0 {
		slots = make([]queuedRecord, batchSize)
	}
	return recordQueue{
		queueSize: queueSize,
		batchSize: batchSize,
		slots:     slots,
	}
}

// enqueue assigns a monotonic 1-based sequence number and appends record when
// the queue is open and within its configured capacity. It reports whether the
// pending backlog has reached a full batch.
func (q *recordQueue) enqueue(record wire.Record) (bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closing {
		return false, ErrClosed
	}
	// QueueSize bounds every accepted record that is not yet terminal, so a
	// batch the worker is still delivering continues to occupy its share. The
	// alternative frees capacity the moment delivery starts, which lets the
	// number of accepted, undelivered records exceed the configured bound.
	if q.count+q.inFlight >= q.queueSize {
		return false, ErrQueueFull
	}

	if q.count == len(q.slots) {
		q.growLocked()
	}

	q.nextSequence++
	tail := q.head + q.count
	if tail >= len(q.slots) {
		tail -= len(q.slots)
	}
	q.slots[tail] = queuedRecord{sequence: q.nextSequence, record: record}
	q.count++
	return q.count >= q.batchSize, nil
}

// growLocked doubles the circular buffer up to queueSize, linearizing active
// entries from head into index 0 so FIFO order is preserved.
func (q *recordQueue) growLocked() {
	nextCapacity := min(max(len(q.slots)*2, 1), q.queueSize)
	next := make([]queuedRecord, nextCapacity)
	if q.count > 0 {
		if q.head+q.count <= len(q.slots) {
			copy(next, q.slots[q.head:q.head+q.count])
		} else {
			first := copy(next, q.slots[q.head:])
			copy(next[first:], q.slots[:q.count-first])
		}
	}
	q.slots = next
	q.head = 0
}

// dequeue removes up to batchSize records in FIFO order and transfers them to
// in-flight accounting. When drainAll is false it returns nil unless at least
// batchSize records are pending. Vacated slots are cleared so drained records
// can be garbage collected while the client is idle.
func (q *recordQueue) dequeue(drainAll bool) []queuedRecord {
	q.mu.Lock()
	defer q.mu.Unlock()

	if !drainAll && q.count < q.batchSize {
		return nil
	}
	if q.count == 0 {
		q.flushPending = false
		return nil
	}

	size := min(q.count, q.batchSize)
	batch := make([]queuedRecord, size)
	first := min(size, len(q.slots)-q.head)
	copy(batch, q.slots[q.head:q.head+first])
	clear(q.slots[q.head : q.head+first])
	if second := size - first; second > 0 {
		copy(batch[first:], q.slots[:second])
		clear(q.slots[:second])
		q.head = second
	} else {
		q.head += first
		if q.head == len(q.slots) {
			q.head = 0
		}
	}
	q.count -= size
	if q.count == 0 {
		q.head = 0
	}
	q.inFlight += size
	return batch
}

// release returns in-flight capacity after a dequeued batch reaches a terminal
// outcome.
func (q *recordQueue) release(count int) {
	if count <= 0 {
		return
	}
	q.mu.Lock()
	q.inFlight -= count
	if q.inFlight < 0 {
		q.inFlight = 0
	}
	q.mu.Unlock()
}

// sequence returns the highest accepted record sequence number so far.
func (q *recordQueue) sequence() uint64 {
	q.mu.Lock()
	sequence := q.nextSequence
	q.mu.Unlock()
	return sequence
}

// requestFlush marks a partial-batch drain as requested and returns the
// current accepted sequence watermark.
func (q *recordQueue) requestFlush() uint64 {
	q.mu.Lock()
	q.flushPending = true
	watermark := q.nextSequence
	q.mu.Unlock()
	return watermark
}

// flushRequested reports whether a flush or shutdown requested draining
// partial batches.
func (q *recordQueue) flushRequested() bool {
	q.mu.Lock()
	requested := q.flushPending
	q.mu.Unlock()
	return requested
}

// close stops accepting new records, requests draining any remaining backlog,
// and returns the final accepted sequence watermark.
func (q *recordQueue) close() uint64 {
	q.mu.Lock()
	q.closing = true
	q.flushPending = true
	watermark := q.nextSequence
	q.mu.Unlock()
	return watermark
}
