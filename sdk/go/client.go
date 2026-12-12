// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package observe is the first-party Go producer SDK for Observe.
//
// A Client accepts metrics, structured logs, captured errors, and manually
// instrumented traces, and delivers them to an Observe ingest server
// asynchronously in bounded batches. Producer calls validate their input
// synchronously and then enqueue without blocking; delivery, retry
// classification, and backoff happen on a background worker.
//
// # Lifecycle
//
//	client, err := observe.New(observe.Config{
//		Endpoint:   "https://observe.example.com",
//		ProjectID:  "1",
//		ProjectKey: os.Getenv("OBSERVE_PROJECT_KEY"),
//		Service:    "checkout",
//	})
//	if err != nil {
//		return err
//	}
//	defer func() {
//		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
//		defer cancel()
//		_ = client.Shutdown(shutdownCtx)
//	}()
//
// # Delivery guarantees
//
// Delivery is at-least-once. Telemetry is never silently discarded: a rejected
// enqueue returns a sentinel error and increments a counter, and a permanent
// delivery failure is reported to Config.OnError, counted in Stats, and
// returned from the Flush call that covers it. An ambiguous network failure
// after the server has already accepted an envelope can produce a duplicate,
// because the ingest server offers no idempotency ledger.
//
// # Transport
//
// v0.1 delivers over the ingest server's existing envelope endpoint as a
// private compatibility transport. No part of that wire format appears in this
// package's API, and a future native endpoint will not change it.
package observe

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cafecito-games/observe/sdk/go/internal/transport"
	"github.com/cafecito-games/observe/sdk/go/internal/wire"
)

// retainedFailures bounds how many permanent delivery failures are kept for
// reporting through Flush. Older entries are dropped once the bound is
// reached; Stats().Failed still counts every failed record.
const retainedFailures = 256

// Client is a producer connection to an Observe ingest server. A Client is
// safe for concurrent use and must be shut down to release its worker.
type Client struct {
	noop      bool
	config    resolvedConfig
	transport *transport.Transport

	counters counters

	mu                    sync.Mutex
	pending               []queuedRecord
	inFlight              int
	nextSequence          uint64
	completed             uint64
	failures              []failureRange
	droppedFails          uint64
	evictedFailureLowest  uint64
	evictedFailureHighest uint64
	evictedFailedRecords  uint64
	closing               bool
	flushPending          bool
	progress              chan struct{}

	wake         chan struct{}
	stop         chan struct{}
	stopOnce     sync.Once
	workerDone   chan struct{}
	workerCtx    context.Context
	workerCancel context.CancelFunc
}

type queuedRecord struct {
	sequence uint64
	record   wire.Record
}

// failureRange records a permanently failed batch so that any Flush whose
// watermark covers part of its sequence range reports it.
type failureRange struct {
	lowest  uint64
	highest uint64
	err     error
}

type counters struct {
	enqueued  atomic.Uint64
	sent      atomic.Uint64
	retried   atomic.Uint64
	queueFull atomic.Uint64
	failed    atomic.Uint64
}

// New validates config, starts the delivery worker, and returns a ready
// Client. On any configuration error it returns an ErrInvalidConfig-wrapping
// error and starts no goroutine.
func New(config Config) (*Client, error) {
	resolved, err := resolveConfig(config)
	if err != nil {
		return nil, err
	}

	workerCtx, workerCancel := context.WithCancel(context.Background())

	client := &Client{
		config:       resolved,
		pending:      make([]queuedRecord, 0, min(resolved.batchSize, resolved.queueSize)),
		progress:     make(chan struct{}),
		wake:         make(chan struct{}, 1),
		stop:         make(chan struct{}),
		workerDone:   make(chan struct{}),
		workerCtx:    workerCtx,
		workerCancel: workerCancel,
	}

	var authHeaderName, authHeaderValue string
	var secrets []string
	if resolved.projectKey != "" {
		authHeaderName = wire.AuthHeaderName
		authHeaderValue = wire.AuthHeader(resolved.projectKey, Version)
		secrets = append(secrets, resolved.projectKey)
	}

	var credentialProvider transport.CredentialProvider
	if resolved.credentialProvider != nil {
		provider := resolved.credentialProvider
		credentialProvider = func(ctx context.Context) (transport.Credential, error) {
			credential, tokenErr := provider.Token(ctx)
			return transport.Credential{
				Token:     credential.Token,
				ExpiresAt: credential.ExpiresAt,
			}, tokenErr
		}
	}

	client.transport = transport.New(transport.Config{
		URL:                     resolved.envelopeURL,
		AuthHeaderName:          authHeaderName,
		AuthHeaderValue:         authHeaderValue,
		CredentialProvider:      credentialProvider,
		CredentialRefreshLeeway: resolved.credentialRefreshLeeway,
		ContentType:             wire.EnvelopeContentType,
		UserAgent:               wire.ClientIdentifier + "/" + Version,
		HTTPClient:              resolved.httpClient,
		RequestTimeout:          resolved.requestTimeout,
		MaxAttempts:             resolved.maxAttempts,
		Secrets:                 secrets,
		OnRetry:                 func() { client.counters.retried.Add(1) },
		Sleep:                   resolved.sleep,
		Random:                  resolved.random,
		Clock:                   resolved.clock,
	})

	go client.run()
	return client, nil
}

// NewNoop returns a no-op Client that discards all telemetry without starting
// a delivery worker or allocating a transport or queue. Every method on a
// no-op or nil Client is safe for concurrent use and returns a nil error and
// zero values.
func NewNoop() *Client {
	return &Client{noop: true}
}

func (c *Client) isNoop() bool {
	return c == nil || c.noop
}

// now returns the SDK's clock reading in UTC.
func (c *Client) now() time.Time {
	return c.config.clock()
}

// enqueue validates nothing: callers validate first. It assigns the record's
// sequence and appends it to the bounded queue, or reports why it could not.
func (c *Client) enqueue(record wire.Record) error {
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return ErrClosed
	}
	// QueueSize bounds every accepted record that is not yet terminal, so a
	// batch the worker is still delivering continues to occupy its share. The
	// alternative frees capacity the moment delivery starts, which lets the
	// number of accepted, undelivered records exceed the configured bound.
	if len(c.pending)+c.inFlight >= c.config.queueSize {
		c.mu.Unlock()
		c.counters.queueFull.Add(1)
		return ErrQueueFull
	}

	c.nextSequence++
	c.pending = append(c.pending, queuedRecord{sequence: c.nextSequence, record: record})
	readyForBatch := len(c.pending) >= c.config.batchSize
	c.mu.Unlock()

	c.counters.enqueued.Add(1)
	if readyForBatch {
		c.signalWake()
	}
	return nil
}

func (c *Client) signalWake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// run is the delivery worker. It drains a full batch as soon as one exists, a
// partial batch once FlushInterval elapses, and everything still queued when
// Flush or Shutdown asks for it.
func (c *Client) run() {
	defer close(c.workerDone)
	defer c.workerCancel()

	ticker := time.NewTicker(c.config.flushInterval)
	defer ticker.Stop()

	for {
		select {
		case <-c.wake:
			c.drain(c.flushRequested())
		case <-ticker.C:
			c.drain(true)
		case <-c.stop:
			c.drain(true)
			return
		}
	}
}

func (c *Client) flushRequested() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.flushPending
}

// drain delivers queued records. When drainAll is false it stops as soon as
// fewer than BatchSize records remain, leaving the partial batch for the next
// interval tick.
func (c *Client) drain(drainAll bool) {
	for {
		c.mu.Lock()
		if !drainAll && len(c.pending) < c.config.batchSize {
			c.mu.Unlock()
			return
		}
		if len(c.pending) == 0 {
			c.flushPending = false
			c.mu.Unlock()
			return
		}

		size := min(len(c.pending), c.config.batchSize)
		batch := make([]queuedRecord, size)
		copy(batch, c.pending[:size])
		remaining := copy(c.pending, c.pending[size:])
		clear(c.pending[remaining:])
		c.pending = c.pending[:remaining]
		c.inFlight += size
		c.mu.Unlock()

		c.deliver(batch)
	}
}

// deliver encodes one batch, sends it, and marks the batch terminal whether it
// succeeded or failed.
func (c *Client) deliver(batch []queuedRecord) {
	lowest := batch[0].sequence
	highest := batch[len(batch)-1].sequence

	records := make([]wire.Record, len(batch))
	for index, queued := range batch {
		records[index] = queued.record
	}

	// The envelope bytes, item IDs, and timestamps are serialized once so that
	// every retry of this delivery sends byte-identical content.
	body, err := wire.EncodeEnvelope(c.now(), c.config.common, records)
	if err == nil {
		err = c.transport.Send(c.workerCtx, body, wire.Categories(records))
	}

	if err == nil {
		c.counters.sent.Add(uint64(len(batch)))
		c.markTerminal(len(batch), lowest, highest, nil)
		return
	}

	c.counters.failed.Add(uint64(len(batch)))
	failure := fmt.Errorf("observe: dropped %d record(s) after delivery failure: %w", len(batch), err)
	c.markTerminal(len(batch), lowest, highest, failure)
	c.reportError(failure)
}

// markTerminal releases the batch's queue capacity, advances the completion
// watermark, and records a failure for the range the batch covered.
func (c *Client) markTerminal(size int, lowest, highest uint64, failure error) {
	c.mu.Lock()
	c.inFlight -= size
	if highest > c.completed {
		c.completed = highest
	}
	if failure != nil {
		if len(c.failures) >= retainedFailures {
			evicted := c.failures[0]
			if c.evictedFailureLowest == 0 || (evicted.lowest > 0 && evicted.lowest < c.evictedFailureLowest) {
				c.evictedFailureLowest = evicted.lowest
			}
			if evicted.highest > c.evictedFailureHighest {
				c.evictedFailureHighest = evicted.highest
			}
			if evicted.highest >= evicted.lowest {
				c.evictedFailedRecords += evicted.highest - evicted.lowest + 1
			}
			c.failures = append(c.failures[:0], c.failures[1:]...)
			c.droppedFails++
		}
		c.failures = append(c.failures, failureRange{lowest: lowest, highest: highest, err: failure})
	}
	close(c.progress)
	c.progress = make(chan struct{})
	c.mu.Unlock()
}

// reportError hands a permanent failure to Config.OnError outside every
// internal lock, surviving a panic from the callback. It runs after the batch
// has been marked terminal, so a Flush covering the batch can return before
// the callback has been invoked; the failure is reported by that Flush either
// way.
func (c *Client) reportError(err error) {
	if c.config.onError == nil {
		return
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			// A panicking callback must not take the worker down. There is
			// nowhere left to report it, so it is counted and dropped.
			c.counters.failed.Add(1)
		}
	}()
	c.config.onError(err)
}

// Flush waits until every record accepted before the call has been delivered
// or permanently failed, and returns the failures covering that range.
//
// A context timeout or cancellation returns the context's error and deletes no
// pending work; a later Flush may continue waiting for the same records.
//
// Callers that need per-range delivery counts, unambiguous classification
// between caller wait expiry and permanent delivery failure, or recovery
// detection after a historical failure should use FlushWithResult.
func (c *Client) Flush(ctx context.Context) error {
	if c.isNoop() {
		return nil
	}
	c.mu.Lock()
	watermark := c.nextSequence
	c.flushPending = true
	c.mu.Unlock()

	c.signalWake()
	return c.waitFor(ctx, watermark)
}

// waitFor blocks until the completion watermark reaches sequence, then returns
// the retained failures that cover it.
func (c *Client) waitFor(ctx context.Context, sequence uint64) error {
	for {
		c.mu.Lock()
		if c.completed >= sequence {
			err := c.failuresUpToLocked(sequence)
			c.mu.Unlock()
			return err
		}
		progress := c.progress
		c.mu.Unlock()

		select {
		case <-progress:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *Client) failuresUpToLocked(sequence uint64) error {
	var covered []error
	for _, failure := range c.failures {
		// A batch can extend past the watermark, because records accepted
		// after Flush was called may have joined it. Any overlap with the
		// covered range must still be reported, so the comparison is on the
		// batch's first sequence.
		if failure.lowest <= sequence {
			covered = append(covered, failure.err)
		}
	}
	if c.droppedFails > 0 {
		covered = append(covered, fmt.Errorf(
			"observe: %d earlier delivery failure(s) were dropped from the retained failure list",
			c.droppedFails,
		))
	}
	return errors.Join(covered...)
}

// Shutdown stops accepting telemetry, delivers everything already accepted,
// and terminates the delivery worker. It is safe to call concurrently and
// repeatedly; a repeated call after a successful shutdown returns the same
// outcome.
//
// If ctx expires, Shutdown returns the context's error without discarding
// queued or in-flight records and without reporting shutdown as complete.
// Producer calls after Shutdown return ErrClosed.
func (c *Client) Shutdown(ctx context.Context) error {
	if c.isNoop() {
		return nil
	}
	c.mu.Lock()
	c.closing = true
	c.flushPending = true
	watermark := c.nextSequence
	c.mu.Unlock()

	c.signalWake()
	if err := c.waitFor(ctx, watermark); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.stopWorker()
		if waitErr := c.waitForWorker(ctx); waitErr != nil {
			return waitErr
		}
		return err
	}

	c.stopWorker()
	return c.waitForWorker(ctx)
}

func (c *Client) stopWorker() {
	c.stopOnce.Do(func() {
		close(c.stop)
		c.workerCancel()
	})
}

func (c *Client) waitForWorker(ctx context.Context) error {
	select {
	case <-c.workerDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
