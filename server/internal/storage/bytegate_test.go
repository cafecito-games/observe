// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestByteGateBlocksUntilBytesAreReleased(t *testing.T) {
	t.Parallel()

	gate := newByteGate(1000)
	ctx := context.Background()
	stop := make(chan struct{})

	require.NoError(t, gate.acquire(ctx, stop, 800))
	assert.Equal(t, int64(800), gate.queuedBytes())

	acquired := make(chan error, 1)
	go func() { acquired <- gate.acquire(ctx, stop, 400) }()

	select {
	case <-acquired:
		t.Fatal("acquire must block while the gate is over budget")
	case <-time.After(50 * time.Millisecond):
	}

	gate.release(800)
	select {
	case err := <-acquired:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("acquire must proceed once bytes are released")
	}
	assert.Equal(t, int64(400), gate.queuedBytes())
}

func TestByteGateAdmitsOversizedRequestWhenEmpty(t *testing.T) {
	t.Parallel()

	gate := newByteGate(100)
	// A single item larger than the whole limit must still make progress, or a
	// small configured limit would stall ingest permanently.
	require.NoError(t, gate.acquire(context.Background(), make(chan struct{}), 10_000))
	assert.Equal(t, int64(10_000), gate.queuedBytes())
}

func TestByteGateHonoursCancellationAndStop(t *testing.T) {
	t.Parallel()

	gate := newByteGate(100)
	stop := make(chan struct{})
	require.NoError(t, gate.acquire(context.Background(), stop, 100))

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, gate.acquire(ctx, stop, 100), context.DeadlineExceeded)

	close(stop)
	assert.ErrorIs(t, gate.acquire(context.Background(), stop, 100), ErrReadOnly)
}

func TestIngestAppliesWriterQueueByteBudget(t *testing.T) {
	t.Parallel()

	// A tiny byte budget with the usual large item capacity: the channel would
	// accept this envelope, so any backpressure must come from the byte gate.
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.MaxQueuedBytes = 64 << 10
	})

	// Hold the whole budget so the gate is the only thing standing in the way.
	// Taking it directly keeps the test independent of writer drain timing.
	require.NoError(t, store.ingestGate.acquire(context.Background(), make(chan struct{}), 64<<10))

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	err := store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    time.Now().UTC(),
		Attachments: []model.AttachmentInput{{
			ProjectID: "1", EventID: "e", Timestamp: time.Now().UTC(),
			Filename: "big.bin", Data: make([]byte, 32<<10),
		}},
	})
	require.ErrorIs(t, err, context.DeadlineExceeded, "Ingest must wait for writer queue bytes rather than queue unbounded payload")

	store.ingestGate.release(64 << 10)
	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    time.Now().UTC(),
		Logs:      []model.LogRecord{{ProjectID: "1", Timestamp: time.Now().UTC(), Level: "info", Body: "after release"}},
	}))
}

func TestEnvelopeApproxBytesCountsAttachmentPayloadsExactly(t *testing.T) {
	t.Parallel()

	env := &model.DecodedEnvelope{
		Attachments: []model.AttachmentInput{
			{Data: make([]byte, 1024)},
			{Data: make([]byte, 2048)},
		},
		Logs: make([]model.LogRecord, 3),
	}
	// 3072 attachment bytes, plus a flat charge for 2 attachments and 3 logs.
	assert.Equal(t, int64(3072+5*approxRecordBytes), envelopeApproxBytes(env))
	assert.Zero(t, envelopeApproxBytes(nil))
}

// TestIngestGateChargeHeldUntilBatchFlush proves the queue charge follows the
// data instead of being released when folding returns. The write batch keeps
// every attachment payload until it is flushed, so releasing the charge as soon
// as an envelope was folded would let the queue keep admitting work while the
// batch still owns all of it — the queue byte bound would read as empty while
// memory kept growing.
//
// The discriminator is backpressure that persists: with a flush interval long
// enough that no timed flush intervenes, a second envelope that does not fit
// alongside the first must stay blocked until an explicit flush clears the
// batch. Releasing the charge after folding would admit it within microseconds.
func TestIngestGateChargeHeldUntilBatchFlush(t *testing.T) {
	t.Parallel()

	const attachmentBytes = 2 << 20
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		// Long enough that only the explicit Flush below can clear the batch.
		cfg.FlushInterval = time.Hour
		// Room for one envelope but not two.
		cfg.MaxQueuedBytes = 3 << 20
	})

	attachmentEnvelope := func(eventID string) *model.DecodedEnvelope {
		return &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    time.Now().UTC(),
			Attachments: []model.AttachmentInput{{
				EventID:   eventID,
				ProjectID: "1",
				Timestamp: time.Now().UTC(),
				Filename:  eventID + ".bin",
				Data:      make([]byte, attachmentBytes),
			}},
		}
	}

	ctx := context.Background()
	require.NoError(t, store.Ingest(ctx, attachmentEnvelope("first")))

	// The second envelope cannot fit while the batch still holds the first.
	secondDone := make(chan error, 1)
	go func() { secondDone <- store.Ingest(ctx, attachmentEnvelope("second")) }()

	select {
	case err := <-secondDone:
		t.Fatalf("second envelope was admitted while the batch still held the first: %v", err)
	case <-time.After(300 * time.Millisecond):
		// Still blocked, which is the point.
	}

	// Flushing writes the batch out and releases its charge, which unblocks it.
	require.NoError(t, store.Flush(ctx))

	select {
	case err := <-secondDone:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("second envelope stayed blocked after the batch was flushed; the charge was not released")
	}

	require.NoError(t, store.Flush(ctx))
	assert.Zero(t, store.ingestGate.queuedBytes(), "every charge must be released once the batch is flushed")
}
