// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"

	"github.com/cafecito-games/observe/sdk/go/internal/wire"
)

// Queue benchmark comparison between the slice-shifting baseline and the
// production circular-buffer recordQueue across backlog depths, batch sizes,
// burst drains, and concurrent producer counts.
//
// Representative measurements (linux/amd64, AMD Ryzen 9 8945HS, -benchmem):
//   - Allocations are identical across both designs (1 alloc/op per dequeued
//     batch: 896 B/op for batch=16, 4864 B/op for batch=100, 13568 B/op for
//     batch=256), while circular backing capacity stays strictly <= queueSize.
//   - Empty-backlog fast path (depth=0, batch=100): parity (~2.18 us/op,
//     ~46M records/s).
//   - Steady-state backlog (batch=100): circular stays flat at ~2.2-2.4 us/op
//     (~41-46M records/s) across depth=1024..16384, whereas slice-shifting
//     degrades linearly with depth (~2.6 us/op at 1024, ~3.8 us/op at 4096,
//     ~10.3 us/op at 16384 — 4.2x slower; and 4.2x slower at depth=4096,
//     batch=16).
//   - Burst fill and drain (batch=100): circular is 1.06x faster at depth=1024,
//     1.29x faster at depth=4096, and 2.35x faster at depth=16384 with
//     identical allocations.
//   - Concurrent producers (1/4/16 producers, batch=100): parity to +7% at
//     depth=1024 and 1.18x-1.29x faster at depth=8192 because the lock is no
//     longer held while shifting the remaining backlog.

type benchmarkQueue interface {
	enqueue(record wire.Record) (bool, error)
	dequeue(drainAll bool) []queuedRecord
	release(count int)
}

// lockedBenchmarkQueue wraps a caller-synchronized queue implementation with a
// mutex matching Client.mu so both variants benchmark under identical locking.
type lockedBenchmarkQueue struct {
	mu    sync.Mutex
	inner benchmarkQueue
}

func (q *lockedBenchmarkQueue) enqueue(record wire.Record) (bool, error) {
	q.mu.Lock()
	ready, err := q.inner.enqueue(record)
	q.mu.Unlock()
	return ready, err
}

func (q *lockedBenchmarkQueue) dequeue(drainAll bool) []queuedRecord {
	q.mu.Lock()
	batch := q.inner.dequeue(drainAll)
	q.mu.Unlock()
	return batch
}

func (q *lockedBenchmarkQueue) release(count int) {
	q.mu.Lock()
	q.inner.release(count)
	q.mu.Unlock()
}

// sliceRecordQueue preserves the slice-shifting implementation as a benchmark
// baseline against the production circular recordQueue.
type sliceRecordQueue struct {
	queueSize    int
	batchSize    int
	pending      []queuedRecord
	inFlight     int
	nextSequence uint64
	closing      bool
	flushPending bool
}

func newSliceRecordQueue(queueSize, batchSize int) *sliceRecordQueue {
	if queueSize < 0 {
		queueSize = 0
	}
	if batchSize <= 0 {
		batchSize = 1
	}
	if batchSize > queueSize {
		batchSize = queueSize
	}
	return &sliceRecordQueue{
		queueSize: queueSize,
		batchSize: batchSize,
		pending:   make([]queuedRecord, 0, batchSize),
	}
}

func (q *sliceRecordQueue) enqueue(record wire.Record) (bool, error) {
	if q.closing {
		return false, ErrClosed
	}
	if len(q.pending)+q.inFlight >= q.queueSize {
		return false, ErrQueueFull
	}

	q.nextSequence++
	q.pending = append(q.pending, queuedRecord{sequence: q.nextSequence, record: record})
	return len(q.pending) >= q.batchSize, nil
}

func (q *sliceRecordQueue) dequeue(drainAll bool) []queuedRecord {
	if !drainAll && len(q.pending) < q.batchSize {
		return nil
	}
	if len(q.pending) == 0 {
		q.flushPending = false
		return nil
	}

	size := min(len(q.pending), q.batchSize)
	batch := make([]queuedRecord, size)
	copy(batch, q.pending[:size])
	remaining := copy(q.pending, q.pending[size:])
	clear(q.pending[remaining:])
	q.pending = q.pending[:remaining]
	q.inFlight += size
	return batch
}

func (q *sliceRecordQueue) release(count int) {
	if count <= 0 {
		return
	}
	q.inFlight -= count
	if q.inFlight < 0 {
		q.inFlight = 0
	}
}

func benchmarkSampleRecord() wire.Record {
	return wire.Record{
		Kind: wire.KindLog,
		Log: &wire.Log{
			Level: "info",
			Body:  "queue benchmark record",
		},
	}
}

type queueVariant struct {
	name string
	make func(queueSize, batchSize int) benchmarkQueue
}

var queueVariants = []queueVariant{
	{
		name: "slice",
		make: func(queueSize, batchSize int) benchmarkQueue {
			return &lockedBenchmarkQueue{inner: newSliceRecordQueue(queueSize, batchSize)}
		},
	},
	{
		name: "circular",
		make: func(queueSize, batchSize int) benchmarkQueue {
			queue := newRecordQueue(queueSize, batchSize)
			return &lockedBenchmarkQueue{inner: &queue}
		},
	},
}

func BenchmarkQueueSteadyDepth(b *testing.B) {
	cases := []struct {
		depth     int
		batchSize int
	}{
		{depth: 0, batchSize: 100},
		{depth: 1024, batchSize: 16},
		{depth: 1024, batchSize: 100},
		{depth: 1024, batchSize: 256},
		{depth: 4096, batchSize: 16},
		{depth: 4096, batchSize: 100},
		{depth: 4096, batchSize: 256},
		{depth: 16384, batchSize: 100},
		{depth: 16384, batchSize: 256},
	}

	record := benchmarkSampleRecord()
	for _, testCase := range cases {
		queueSize := testCase.depth + testCase.batchSize
		for _, variant := range queueVariants {
			name := fmt.Sprintf("depth=%d/batch=%d/%s", testCase.depth, testCase.batchSize, variant.name)
			b.Run(name, func(b *testing.B) {
				queue := variant.make(queueSize, testCase.batchSize)
				for range testCase.depth {
					if _, err := queue.enqueue(record); err != nil {
						b.Fatalf("prefill enqueue: %v", err)
					}
				}

				b.ReportAllocs()
				b.ResetTimer()
				for range b.N {
					for range testCase.batchSize {
						if _, err := queue.enqueue(record); err != nil {
							b.Fatalf("enqueue: %v", err)
						}
					}
					batch := queue.dequeue(false)
					if len(batch) != testCase.batchSize {
						b.Fatalf("dequeue returned %d records, want %d", len(batch), testCase.batchSize)
					}
					queue.release(len(batch))
				}
				b.StopTimer()

				totalRecords := float64(b.N) * float64(testCase.batchSize)
				if elapsed := b.Elapsed().Seconds(); elapsed > 0 {
					b.ReportMetric(totalRecords/elapsed, "records/s")
				}
			})
		}
	}
}

func BenchmarkQueueBurstDrain(b *testing.B) {
	cases := []struct {
		queueSize int
		batchSize int
	}{
		{queueSize: 1024, batchSize: 100},
		{queueSize: 4096, batchSize: 100},
		{queueSize: 16384, batchSize: 100},
	}

	record := benchmarkSampleRecord()
	for _, testCase := range cases {
		for _, variant := range queueVariants {
			name := fmt.Sprintf("depth=%d/batch=%d/%s", testCase.queueSize, testCase.batchSize, variant.name)
			b.Run(name, func(b *testing.B) {
				queue := variant.make(testCase.queueSize, testCase.batchSize)

				b.ReportAllocs()
				b.ResetTimer()
				for range b.N {
					for range testCase.queueSize {
						if _, err := queue.enqueue(record); err != nil {
							b.Fatalf("enqueue: %v", err)
						}
					}
					drained := 0
					for drained < testCase.queueSize {
						batch := queue.dequeue(true)
						if len(batch) == 0 {
							b.Fatalf("unexpected empty dequeue after %d/%d records", drained, testCase.queueSize)
						}
						drained += len(batch)
						queue.release(len(batch))
					}
				}
				b.StopTimer()

				totalRecords := float64(b.N) * float64(testCase.queueSize)
				if elapsed := b.Elapsed().Seconds(); elapsed > 0 {
					b.ReportMetric(totalRecords/elapsed, "records/s")
				}
			})
		}
	}
}

func BenchmarkQueueConcurrentProducers(b *testing.B) {
	cases := []struct {
		producers int
		queueSize int
		batchSize int
	}{
		{producers: 1, queueSize: 1024, batchSize: 100},
		{producers: 4, queueSize: 1024, batchSize: 100},
		{producers: 16, queueSize: 1024, batchSize: 100},
		{producers: 1, queueSize: 8192, batchSize: 100},
		{producers: 4, queueSize: 8192, batchSize: 100},
		{producers: 16, queueSize: 8192, batchSize: 100},
	}

	record := benchmarkSampleRecord()
	for _, testCase := range cases {
		initialDepth := testCase.queueSize / 2
		for _, variant := range queueVariants {
			name := fmt.Sprintf("producers=%d/depth=%d/batch=%d/%s",
				testCase.producers, testCase.queueSize, testCase.batchSize, variant.name)
			b.Run(name, func(b *testing.B) {
				queue := variant.make(testCase.queueSize, testCase.batchSize)
				for range initialDepth {
					if _, err := queue.enqueue(record); err != nil {
						b.Fatalf("prefill enqueue: %v", err)
					}
				}

				totalRecords := b.N * testCase.batchSize
				perProducer := totalRecords / testCase.producers
				remainder := totalRecords % testCase.producers

				var producersWG sync.WaitGroup
				producersWG.Add(testCase.producers)
				start := make(chan struct{})

				for producer := range testCase.producers {
					quota := perProducer
					if producer < remainder {
						quota++
					}
					go func(quota int) {
						defer producersWG.Done()
						<-start
						for produced := 0; produced < quota; {
							_, err := queue.enqueue(record)
							if err == nil {
								produced++
								continue
							}
							if errors.Is(err, ErrQueueFull) {
								runtime.Gosched()
								continue
							}
							b.Errorf("unexpected enqueue error: %v", err)
							return
						}
					}(quota)
				}

				b.ReportAllocs()
				b.ResetTimer()
				close(start)

				drained := 0
				for drained < totalRecords {
					batch := queue.dequeue(false)
					if len(batch) == 0 {
						runtime.Gosched()
						continue
					}
					drained += len(batch)
					queue.release(len(batch))
				}
				producersWG.Wait()
				b.StopTimer()

				if elapsed := b.Elapsed().Seconds(); elapsed > 0 {
					b.ReportMetric(float64(totalRecords)/elapsed, "records/s")
				}
			})
		}
	}
}
