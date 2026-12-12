// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/internal/wire"
)

func testLogWireRecord(body string) wire.Record {
	return wire.Record{
		Kind: wire.KindLog,
		Log: &wire.Log{
			Level: "info",
			Body:  body,
		},
	}
}

func assertQueueInvariants(t *testing.T, queue *recordQueue, wantSequences []uint64, wantInFlight int) {
	t.Helper()

	require.Equal(t, wantInFlight, queue.inFlight, "inFlight")
	require.Equal(t, len(wantSequences), queue.count, "pending count")
	require.LessOrEqual(t, len(queue.slots), queue.queueSize, "backing capacity must never exceed queueSize")

	slotCount := len(queue.slots)
	if slotCount == 0 {
		require.Empty(t, wantSequences)
		return
	}

	require.GreaterOrEqual(t, queue.head, 0)
	require.Less(t, queue.head, slotCount)

	for offset, wantSequence := range wantSequences {
		slotIndex := (queue.head + offset) % slotCount
		assert.Equal(t, wantSequence, queue.slots[slotIndex].sequence, "active slot offset %d sequence", offset)
		assert.NotZero(t, queue.slots[slotIndex].record.Kind, "active slot offset %d record kind", offset)
	}

	for slotIndex := range slotCount {
		offset := slotIndex - queue.head
		if offset < 0 {
			offset += slotCount
		}
		if offset >= queue.count {
			assert.Equal(t, queuedRecord{}, queue.slots[slotIndex],
				"vacated slot %d must be zeroed", slotIndex)
		}
	}
}

func TestRecordQueueFIFOAndWraparoundClearing(t *testing.T) {
	t.Parallel()

	queue := newRecordQueue(5, 3)

	// Fill initial 3 slots (indices 0, 1, 2).
	for index := 1; index <= 3; index++ {
		ready, err := queue.enqueue(testLogWireRecord(fmt.Sprintf("r-%d", index)))
		require.NoError(t, err)
		assert.Equal(t, index == 3, ready)
	}
	assertQueueInvariants(t, &queue, []uint64{1, 2, 3}, 0)

	// Enqueue 2 more to grow backing storage from 3 -> 5 (clamped to queueSize).
	for index := 4; index <= 5; index++ {
		ready, err := queue.enqueue(testLogWireRecord(fmt.Sprintf("r-%d", index)))
		require.NoError(t, err)
		assert.True(t, ready)
	}
	require.Equal(t, 5, len(queue.slots))
	assertQueueInvariants(t, &queue, []uint64{1, 2, 3, 4, 5}, 0)

	// Queue is now full; another enqueue must fail without mutating state.
	ready, err := queue.enqueue(testLogWireRecord("overflow"))
	require.ErrorIs(t, err, ErrQueueFull)
	assert.False(t, ready)
	assert.Equal(t, uint64(5), queue.sequence())

	// Dequeue first batch of 3: head advances from 0 -> 3; slots [0..2] are cleared.
	batch1 := queue.dequeue(false)
	require.Len(t, batch1, 3)
	assert.Equal(t, []uint64{1, 2, 3}, []uint64{batch1[0].sequence, batch1[1].sequence, batch1[2].sequence})
	assert.Equal(t, "r-1", batch1[0].record.Log.Body)
	assert.Equal(t, "r-3", batch1[2].record.Log.Body)
	assert.Equal(t, 3, queue.head)
	assertQueueInvariants(t, &queue, []uint64{4, 5}, 3)

	// In-flight records still occupy capacity, so enqueue must still return ErrQueueFull.
	_, err = queue.enqueue(testLogWireRecord("still-full"))
	require.ErrorIs(t, err, ErrQueueFull)

	// Release batch1; enqueue 3 more records so indices wrap around [3, 4, 0, 1, 2].
	queue.release(len(batch1))
	for index := 6; index <= 8; index++ {
		_, err = queue.enqueue(testLogWireRecord(fmt.Sprintf("r-%d", index)))
		require.NoError(t, err)
	}
	assert.Equal(t, 3, queue.head)
	assertQueueInvariants(t, &queue, []uint64{4, 5, 6, 7, 8}, 0)

	// Dequeue across the wraparound boundary (indices 3, 4, and 0).
	batch2 := queue.dequeue(false)
	require.Len(t, batch2, 3)
	assert.Equal(t, []uint64{4, 5, 6}, []uint64{batch2[0].sequence, batch2[1].sequence, batch2[2].sequence})
	assert.Equal(t, "r-4", batch2[0].record.Log.Body)
	assert.Equal(t, "r-6", batch2[2].record.Log.Body)
	assert.Equal(t, 1, queue.head)
	assertQueueInvariants(t, &queue, []uint64{7, 8}, 3)

	// Fewer than batchSize remain, so dequeue(false) returns nil.
	assert.Nil(t, queue.dequeue(false))

	// dequeue(true) drains the remaining 2 records and resets head to 0.
	batch3 := queue.dequeue(true)
	require.Len(t, batch3, 2)
	assert.Equal(t, []uint64{7, 8}, []uint64{batch3[0].sequence, batch3[1].sequence})
	assert.Equal(t, 0, queue.head)
	assertQueueInvariants(t, &queue, nil, 5)

	queue.release(len(batch2) + len(batch3))
	assertQueueInvariants(t, &queue, nil, 0)
}

func TestRecordQueueGrowPreservesOrderAcrossWraparound(t *testing.T) {
	t.Parallel()

	// Start with capacity 2 (batchSize=2), max capacity 10.
	queue := newRecordQueue(10, 2)
	require.Len(t, queue.slots, 2)

	// Enqueue 1, 2 -> slots [1, 2], head=0, count=2.
	_, err := queue.enqueue(testLogWireRecord("r-1"))
	require.NoError(t, err)
	_, err = queue.enqueue(testLogWireRecord("r-2"))
	require.NoError(t, err)

	// Enqueue 3 -> grows to capacity 4: slots [1, 2, 3, _], head=0, count=3.
	_, err = queue.enqueue(testLogWireRecord("r-3"))
	require.NoError(t, err)
	require.Len(t, queue.slots, 4)

	// Dequeue batch of 2 -> removes 1, 2; head=2, count=1 (slot 2 holds 3).
	batch1 := queue.dequeue(false)
	require.Len(t, batch1, 2)
	assert.Equal(t, uint64(1), batch1[0].sequence)
	assert.Equal(t, uint64(2), batch1[1].sequence)
	queue.release(len(batch1))
	assert.Equal(t, 2, queue.head)

	// Enqueue 4, 5, 6 -> wraps around to fill all 4 slots: [5, 6, 3, 4], head=2, count=4.
	for index := 4; index <= 6; index++ {
		_, err = queue.enqueue(testLogWireRecord(fmt.Sprintf("r-%d", index)))
		require.NoError(t, err)
	}
	assert.Equal(t, 2, queue.head)
	assertQueueInvariants(t, &queue, []uint64{3, 4, 5, 6}, 0)

	// Enqueue 7 -> forces growLocked while wrapped around (head=2, count=4, len=4).
	// Capacity doubles to 8, linearized at head=0: [3, 4, 5, 6, 7, _, _, _].
	_, err = queue.enqueue(testLogWireRecord("r-7"))
	require.NoError(t, err)
	require.Len(t, queue.slots, 8)
	assert.Equal(t, 0, queue.head)
	assertQueueInvariants(t, &queue, []uint64{3, 4, 5, 6, 7}, 0)

	// Drain all remaining records and verify exact FIFO sequence and bodies.
	var gotSequences []uint64
	var gotBodies []string
	for {
		batch := queue.dequeue(true)
		if len(batch) == 0 {
			break
		}
		for _, item := range batch {
			gotSequences = append(gotSequences, item.sequence)
			gotBodies = append(gotBodies, item.record.Log.Body)
		}
		queue.release(len(batch))
	}

	assert.Equal(t, []uint64{3, 4, 5, 6, 7}, gotSequences)
	assert.Equal(t, []string{"r-3", "r-4", "r-5", "r-6", "r-7"}, gotBodies)
	assertQueueInvariants(t, &queue, nil, 0)
}

func TestRecordQueueExactEndBoundaryAndLongWraparound(t *testing.T) {
	t.Parallel()

	queue := newRecordQueue(7, 3)

	// Run enough cycles to wrap head around the buffer dozens of times across
	// both exact-boundary and split-boundary dequeues.
	var nextEnqueue uint64
	var nextExpect uint64 = 1

	for cycle := range 200 {
		for range 3 {
			nextEnqueue++
			_, err := queue.enqueue(testLogWireRecord(fmt.Sprintf("msg-%d", nextEnqueue)))
			if errors.Is(err, ErrQueueFull) {
				nextEnqueue--
				break
			}
			require.NoError(t, err)
		}

		// Keep some backlog in the queue on odd cycles to force repeated wraparound.
		if cycle%2 == 1 {
			batch := queue.dequeue(false)
			require.Len(t, batch, 3)
			for _, item := range batch {
				assert.Equal(t, nextExpect, item.sequence)
				assert.Equal(t, fmt.Sprintf("msg-%d", nextExpect), item.record.Log.Body)
				nextExpect++
			}
			queue.release(len(batch))
		}
	}

	for {
		batch := queue.dequeue(true)
		if len(batch) == 0 {
			break
		}
		for _, item := range batch {
			assert.Equal(t, nextExpect, item.sequence)
			assert.Equal(t, fmt.Sprintf("msg-%d", nextExpect), item.record.Log.Body)
			nextExpect++
		}
		queue.release(len(batch))
	}

	assert.Equal(t, nextEnqueue+1, nextExpect)
	assertQueueInvariants(t, &queue, nil, 0)
}

func TestRecordQueueInFlightAccountingAndFlushCloseFlags(t *testing.T) {
	t.Parallel()

	queue := newRecordQueue(4, 2)

	// Request flush on an empty queue sets flushPending; dequeue(true) clears it.
	assert.False(t, queue.flushRequested())
	assert.Equal(t, uint64(0), queue.requestFlush())
	assert.True(t, queue.flushRequested())
	// dequeue(false) does not clear flushPending because fewer than batchSize remain.
	assert.Nil(t, queue.dequeue(false))
	assert.True(t, queue.flushRequested())
	// dequeue(true) clears flushPending once the queue is empty.
	assert.Nil(t, queue.dequeue(true))
	assert.False(t, queue.flushRequested())

	// Enqueue 3 records, requestFlush returns watermark 3.
	for index := 1; index <= 3; index++ {
		_, err := queue.enqueue(testLogWireRecord(fmt.Sprintf("r-%d", index)))
		require.NoError(t, err)
	}
	assert.Equal(t, uint64(3), queue.requestFlush())
	assert.True(t, queue.flushRequested())

	// Dequeue 2 records -> 2 inFlight, 1 pending -> only 1 slot free out of 4.
	batch1 := queue.dequeue(true)
	require.Len(t, batch1, 2)
	assert.True(t, queue.flushRequested())
	assertQueueInvariants(t, &queue, []uint64{3}, 2)

	_, err := queue.enqueue(testLogWireRecord("r-4"))
	require.NoError(t, err)
	_, err = queue.enqueue(testLogWireRecord("r-5-rejected"))
	require.ErrorIs(t, err, ErrQueueFull)

	// Releasing 1 frees exactly 1 slot; releasing 0 or negative is a no-op.
	queue.release(0)
	queue.release(-1)
	queue.release(1)
	assertQueueInvariants(t, &queue, []uint64{3, 4}, 1)

	// Closing stops further enqueues, keeps flushPending set, and returns watermark 4.
	assert.Equal(t, uint64(4), queue.close())
	assert.True(t, queue.flushRequested())
	_, err = queue.enqueue(testLogWireRecord("after-close"))
	require.ErrorIs(t, err, ErrClosed)

	// Drain remaining records and confirm flushPending clears when empty.
	batch2 := queue.dequeue(true)
	require.Len(t, batch2, 2)
	assert.Equal(t, []uint64{3, 4}, []uint64{batch2[0].sequence, batch2[1].sequence})
	assert.Nil(t, queue.dequeue(true))
	assert.False(t, queue.flushRequested())

	// Over-release clamps cleanly to 0 without going negative.
	queue.release(10)
	assertQueueInvariants(t, &queue, nil, 0)
}

func TestClientConcurrentFlushFlushWithResultAndShutdownUnderWraparound(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, func(config *Config) {
		config.QueueSize = 32
		config.BatchSize = 5
		config.FlushInterval = 2 * time.Millisecond
	})

	const (
		producerCount    = 6
		recordsPerWorker = 40
	)

	var accepted atomic.Uint64
	var queueFull atomic.Uint64
	var closed atomic.Uint64

	var wg sync.WaitGroup
	start := make(chan struct{})

	for producer := range producerCount {
		wg.Add(1)
		go func(producer int) {
			defer wg.Done()
			<-start
			for index := range recordsPerWorker {
				err := client.Log(context.Background(), LogRecord{
					Level: LogInfo,
					Body:  fmt.Sprintf("p%d-%d", producer, index),
				})
				switch {
				case err == nil:
					accepted.Add(1)
				case errors.Is(err, ErrQueueFull):
					queueFull.Add(1)
				case errors.Is(err, ErrClosed):
					closed.Add(1)
				default:
					assert.NoError(t, err, "unexpected Log error")
				}
			}
		}(producer)
	}

	// Run concurrent Flush and FlushWithResult callers while producers wrap the queue.
	for range 3 {
		wg.Go(func() {
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			assert.NoError(t, client.Flush(ctx), "concurrent Flush")
		})
		wg.Go(func() {
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			after := client.Sequence()
			result, err := client.FlushWithResult(ctx, FlushOptions{AfterSequence: after})
			assert.NoError(t, err, "concurrent FlushWithResult")
			assert.Equal(t, result.Total(), result.Delivered)
			assert.Zero(t, result.Failed)
			assert.Zero(t, result.Pending)
		})
	}

	// Trigger concurrent Shutdown calls mid-stream after a brief head start.
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-start
		time.Sleep(3 * time.Millisecond)
		var shutdownWG sync.WaitGroup
		for range 3 {
			shutdownWG.Go(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				assert.NoError(t, client.Shutdown(ctx), "concurrent Shutdown")
			})
		}
		shutdownWG.Wait()
	}()

	close(start)
	wg.Wait()
	<-shutdownDone

	// Every accepted record must be delivered and all backing slots cleared.
	stats := client.Stats()
	assert.Equal(t, accepted.Load(), stats.Enqueued, "Enqueued")
	assert.Equal(t, accepted.Load(), stats.Sent, "Sent")
	assert.Equal(t, queueFull.Load(), stats.QueueFull, "QueueFull")
	assert.Zero(t, stats.Failed, "Failed")
	assert.Equal(t, uint64(producerCount*recordsPerWorker), accepted.Load()+queueFull.Load()+closed.Load())

	assertClientQueueInvariants(t, client, nil, 0)

	// Verify FlushWithResult over the full accepted range confirms all delivered.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	finalResult, err := client.FlushWithResult(ctx, FlushOptions{})
	require.NoError(t, err)
	assert.Equal(t, accepted.Load(), finalResult.Watermark)
	assert.Equal(t, accepted.Load(), finalResult.Delivered)
	assert.Zero(t, finalResult.Failed)
	assert.Zero(t, finalResult.Pending)
}

func TestClientFIFOOrderAcrossWraparoundBatches(t *testing.T) {
	t.Parallel()

	arrived := make(chan int, 32)
	release := make(chan struct{})
	done := make(chan struct{})
	var closeDone sync.Once
	stopBlocking := func() { closeDone.Do(func() { close(done) }) }

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, attempt int) {
		arrived <- attempt
		select {
		case <-release:
		case <-done:
		}
		w.WriteHeader(http.StatusOK)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.QueueSize = 8
		config.BatchSize = 3
		config.FlushInterval = time.Hour
	})
	t.Cleanup(stopBlocking)

	awaitAttempt := func(wantAttempt int) {
		t.Helper()
		select {
		case gotAttempt := <-arrived:
			require.Equal(t, wantAttempt, gotAttempt)
		case <-time.After(5 * time.Second):
			require.FailNowf(t, "timed out waiting for delivery attempt", "attempt %d", wantAttempt)
		}
	}

	// Enqueue 3 records (batch 1 in flight), then fill remaining 5 slots.
	for index := range 3 {
		require.NoError(t, client.Log(context.Background(), LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("item-%02d", index),
		}))
	}
	awaitAttempt(1)

	for index := 3; index < 8; index++ {
		require.NoError(t, client.Log(context.Background(), LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("item-%02d", index),
		}))
	}
	require.ErrorIs(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "overflow"}), ErrQueueFull)

	// Release batch 1 -> batch 2 dequeues (head advances), then enqueue 3 more to wrap around.
	release <- struct{}{}
	awaitAttempt(2)
	for index := 8; index < 11; index++ {
		require.NoError(t, client.Log(context.Background(), LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("item-%02d", index),
		}))
	}

	// Release batch 2 -> batch 3 dequeues across wraparound boundary, then enqueue 3 more.
	release <- struct{}{}
	awaitAttempt(3)
	for index := 11; index < 14; index++ {
		require.NoError(t, client.Log(context.Background(), LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("item-%02d", index),
		}))
	}

	stopBlocking()
	require.NoError(t, flush(t, client))

	var delivered []string
	for _, body := range rec.envelopes() {
		for _, entry := range parseEnvelope(t, body).itemsOfType(t, "log") {
			text, _ := entry["body"].(string)
			delivered = append(delivered, text)
		}
	}

	want := make([]string, 14)
	for index := range want {
		want[index] = fmt.Sprintf("item-%02d", index)
	}
	assert.Equal(t, want, delivered)
	assertClientQueueInvariants(t, client, nil, 0)
}

func assertClientQueueInvariants(t *testing.T, client *Client, wantSequences []uint64, wantInFlight int) {
	t.Helper()
	client.mu.Lock()
	defer client.mu.Unlock()
	assertQueueInvariants(t, &client.queue, wantSequences, wantInFlight)
}

func TestClientFlushWithResultPendingNeverExceedsQueueSize(t *testing.T) {
	t.Parallel()

	const queueSize = 1

	rec := newRecorder(t)
	client := newTestClient(t, rec, func(config *Config) {
		config.QueueSize = queueSize
		config.BatchSize = 1
		config.FlushInterval = time.Millisecond
	})

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	var producerWG sync.WaitGroup
	producerWG.Go(func() {
		for index := range 200 {
			for {
				err := client.Log(context.Background(), LogRecord{
					Level: LogInfo,
					Body:  fmt.Sprintf("item-%d", index),
				})
				if err == nil {
					break
				}
				if errors.Is(err, ErrQueueFull) {
					time.Sleep(50 * time.Microsecond)
					continue
				}
				assert.NoError(t, err)
				return
			}
		}
		close(done)
	})

	// Repeatedly observe canceled-context FlushWithResult snapshots while the
	// worker completes batches and the producer immediately refills QueueSize=1.
	// Capacity release and completion publication must be atomic so Pending
	// never exceeds QueueSize.
	for {
		result, err := client.FlushWithResult(canceledCtx, FlushOptions{})
		if err != nil {
			require.ErrorIs(t, err, ErrFlushIncomplete)
		}
		require.LessOrEqualf(t, result.Pending, uint64(queueSize),
			"Pending=%d exceeded QueueSize=%d (watermark=%d delivered=%d)",
			result.Pending, queueSize, result.Watermark, result.Delivered)
		require.Equal(t, result.Total(), result.Delivered+result.Failed+result.Pending)

		select {
		case <-done:
			producerWG.Wait()
			require.NoError(t, flush(t, client))
			// Immediately after Flush returns on a QueueSize=1 queue, capacity
			// must already be released so the next enqueue succeeds.
			require.NoError(t, client.Log(context.Background(), LogRecord{
				Level: LogInfo,
				Body:  "post-flush",
			}))
			require.NoError(t, flush(t, client))
			assertClientQueueInvariants(t, client, nil, 0)
			return
		default:
		}
	}
}
