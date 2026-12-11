// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

type metricSketchState = sketch.DDSketch

var volatileMetricAttrKeys = map[string]struct{}{
	"sentry.sdk.name":       {},
	"sentry.sdk.version":    {},
	"sentry.server.address": {},
	"trace_id":              {},
	"span_id":               {},
	"service":               {},
	"server_id":             {},
	"environment":           {},
	"release":               {},
}

var (
	zstdCodecOnce sync.Once
	zstdEncoder   *zstd.Encoder
	zstdDecoder   *zstd.Decoder
	zstdCodecErr  error
)

func getZstdCodecs() (*zstd.Encoder, *zstd.Decoder, error) {
	zstdCodecOnce.Do(func() {
		zstdEncoder, zstdCodecErr = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
		if zstdCodecErr != nil {
			return
		}
		zstdDecoder, zstdCodecErr = zstd.NewReader(nil)
	})
	return zstdEncoder, zstdDecoder, zstdCodecErr
}

func compressPayload(raw []byte) ([]byte, error) {
	encoder, _, err := getZstdCodecs()
	if err != nil {
		return nil, fmt.Errorf("init zstd encoder: %w", err)
	}
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	return encoder.EncodeAll(raw, make([]byte, 0, len(raw)/2)), nil
}

func decompressPayload(compressed []byte) ([]byte, error) {
	if len(compressed) == 0 {
		return nil, nil
	}
	_, decoder, err := getZstdCodecs()
	if err != nil {
		return nil, fmt.Errorf("init zstd decoder: %w", err)
	}
	return decoder.DecodeAll(compressed, nil)
}

// IngestCallbacks receives lifecycle notifications for one enqueued envelope.
// OnStorageRelease releases partial pending storage reservations as soon as a
// write batch or metric day flushes, preventing mixed envelopes from
// double-counting committed bytes while other parts remain pending. OnComplete
// runs once every part of the envelope finishes persisting or draining to
// release the queue reservation and any remaining storage reservation.
type IngestCallbacks struct {
	OnStorageRelease func(bytes int64)
	OnComplete       func()
}

type envelopeCompletion struct {
	remaining int
	fn        func()
}

func (c *envelopeCompletion) done() {
	if c == nil || c.fn == nil {
		return
	}
	c.remaining--
	if c.remaining <= 0 {
		fn := c.fn
		c.fn = nil
		fn()
	}
}

type storagePartCompletion struct {
	comp             *envelopeCompletion
	onStorageRelease func(bytes int64)
	storageBytes     int64
}

func (p storagePartCompletion) finish() {
	if p.onStorageRelease != nil && p.storageBytes > 0 {
		p.onStorageRelease(p.storageBytes)
	}
	p.comp.done()
}

type writeBatch struct {
	logs         []model.LogRecord
	events       []model.EventRecord
	attachments  []model.AttachmentInput
	feedback     []model.FeedbackRecord
	transactions []model.TransactionRecord
	sessions     []model.SessionUpdate

	// retainedBytes is the ingest-gate charge for the envelopes folded into
	// this batch. The batch holds attachment payloads and records until it is
	// flushed, so the charge has to follow the data rather than being released
	// when folding returns: releasing early lets the queue admit more work
	// while the batch still owns every byte of the last.
	retainedBytes int64

	completions []storagePartCompletion
}

// completeAll notifies every envelope completion attached to this batch and
// clears the slice. Called after flushWriteBatch completes (on commit or error)
// so reservations never leak on failed writes.
func (b *writeBatch) completeAll() {
	for index, part := range b.completions {
		part.finish()
		b.completions[index] = storagePartCompletion{}
	}
	b.completions = b.completions[:0]
}

// takeRetainedBytes returns the accumulated gate charge and clears it, so the
// caller can release exactly once.
func (b *writeBatch) takeRetainedBytes() int64 {
	retained := b.retainedBytes
	b.retainedBytes = 0
	return retained
}

func (b *writeBatch) itemCount() int {
	return len(b.logs) + len(b.events) + len(b.attachments) + len(b.feedback) + len(b.transactions) + len(b.sessions)
}

func (b *writeBatch) reset() {
	b.logs = b.logs[:0]
	b.events = b.events[:0]
	b.attachments = b.attachments[:0]
	b.feedback = b.feedback[:0]
	b.transactions = b.transactions[:0]
	b.sessions = b.sessions[:0]
}

// Ingest enqueues a decoded Sentry envelope for asynchronous batched persistence
// and immediately fans out any log records to live tail subscribers.
func (s *Store) Ingest(ctx context.Context, env *model.DecodedEnvelope) error {
	return s.IngestWithCallbacks(ctx, env, IngestCallbacks{})
}

// IngestWithCallback enqueues a decoded Sentry envelope for asynchronous
// batched persistence and invokes onComplete once the storage writer has
// finished attempting to persist it (on commit, write error, or shutdown drain).
// When IngestWithCallback returns a non-nil error, onComplete is not invoked
// and remains the caller's responsibility.
func (s *Store) IngestWithCallback(ctx context.Context, env *model.DecodedEnvelope, onComplete func()) error {
	return s.IngestWithCallbacks(ctx, env, IngestCallbacks{OnComplete: onComplete})
}

// IngestWithCallbacks enqueues a decoded Sentry envelope for asynchronous
// batched persistence with partial storage release and final completion hooks.
// When IngestWithCallbacks returns a non-nil error, neither callback is invoked
// and cleanup remains the caller's responsibility.
func (s *Store) IngestWithCallbacks(ctx context.Context, env *model.DecodedEnvelope, callbacks IngestCallbacks) error {
	if env == nil {
		if callbacks.OnComplete != nil {
			callbacks.OnComplete()
		}
		return nil
	}
	if s.readOnly || s.closed.Load() {
		return ErrReadOnly
	}

	// Copy and normalize project ID so caller mutations cannot race with the writer goroutine.
	projectID := s.resolveProjectID(env.ProjectID)
	normalized := &model.DecodedEnvelope{
		ProjectID:     projectID,
		EventID:       env.EventID,
		SentAt:        env.SentAt,
		SelfTelemetry: env.SelfTelemetry,
		Metrics:       slices.Clone(env.Metrics),
		Logs:          slices.Clone(env.Logs),
		Events:        slices.Clone(env.Events),
		Attachments:   slices.Clone(env.Attachments),
		Feedback:      slices.Clone(env.Feedback),
		Transactions:  slices.Clone(env.Transactions),
		Sessions:      slices.Clone(env.Sessions),
		ClientReports: slices.Clone(env.ClientReports),
		UnknownItems:  env.UnknownItems,
	}

	for index := range normalized.Logs {
		if normalized.Logs[index].ProjectID == "" {
			normalized.Logs[index].ProjectID = projectID
		} else {
			normalized.Logs[index].ProjectID = s.resolveProjectID(normalized.Logs[index].ProjectID)
		}
		if normalized.Logs[index].Timestamp.IsZero() {
			normalized.Logs[index].Timestamp = fallbackTimestamp(normalized.SentAt)
		}
	}

	// Acquire the envelope's share of the writer queue's byte budget before
	// enqueueing it. The channel's item capacity alone does not bound how much
	// payload the queue holds. Internal self-telemetry is already trusted in
	// memory and bypasses the external ingest byte budget.
	var approxBytes int64
	if !normalized.SelfTelemetry {
		approxBytes = envelopeApproxBytes(normalized)
		if err := s.ingestGate.acquire(ctx, s.stopCh, approxBytes); err != nil {
			if !errors.Is(err, ErrReadOnly) {
				s.droppedOnBackpress.Add(1)
			}
			return err
		}
	}

	select {
	case s.ingestCh <- ingestRequest{envelope: normalized, approxBytes: approxBytes, callbacks: callbacks}:
		if !normalized.SelfTelemetry {
			s.envelopesAccepted.Add(1)
		}
		for _, logRecord := range normalized.Logs {
			s.publishLog(logRecord)
		}
		return nil
	case <-s.stopCh:
		if approxBytes > 0 {
			s.ingestGate.release(approxBytes)
		}
		return ErrReadOnly
	case <-ctx.Done():
		if approxBytes > 0 {
			s.ingestGate.release(approxBytes)
		}
		if !normalized.SelfTelemetry {
			s.droppedOnBackpress.Add(1)
		}
		return ctx.Err()
	}
}

// Flush acts as a synchronous barrier that drains queued envelopes and persists all pending
// record batches and dirty 10-second metric accumulators to SQLite.
func (s *Store) Flush(ctx context.Context) error {
	if s.readOnly || s.closed.Load() {
		return nil
	}
	req := flushRequest{done: make(chan error, 1)}
	select {
	case s.flushCh <- req:
	case <-s.stopCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}

	select {
	case err := <-req.done:
		return err
	case <-s.writerDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// runWithWriterBarrier drains and flushes all pending batches and in-memory
// metric accumulators on the writer goroutine, then executes fn while no new
// envelopes can be folded into batches or accumulators.
func (s *Store) runWithWriterBarrier(ctx context.Context, fn func() error) error {
	if s.readOnly || s.closed.Load() {
		return ErrReadOnly
	}
	req := writerBarrierRequest{
		fn:   fn,
		done: make(chan error, 1),
	}
	select {
	case s.writerBarrierCh <- req:
	case <-s.stopCh:
		return ErrReadOnly
	case <-ctx.Done():
		return ctx.Err()
	}

	select {
	case err := <-req.done:
		return err
	case <-s.writerDone:
		return ErrReadOnly
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Store) writerLoop() {
	defer close(s.writerDone)

	batch := &writeBatch{}
	accumulators := make(map[metricBucketKey]*metricAccumulator)
	metricCompletionsByDay := make(map[string][]storagePartCompletion)

	batchTicker := time.NewTicker(s.cfg.FlushInterval)
	defer batchTicker.Stop()

	metricTicker := time.NewTicker(defaultMetricFlushPeriod)
	defer metricTicker.Stop()

	// The checkpoint runs on this goroutine so it is serialized with the
	// flushes that share the same write handle, rather than contending with
	// them for the partition's single writer connection.
	checkpointTicker := time.NewTicker(writeAheadCheckpointPeriod)
	defer checkpointTicker.Stop()

	// flushBatch releases the gate charge and per-project isolation
	// reservations held by the batch. It is called in place of flushWriteBatch
	// everywhere in this loop so that no exit path, including failed writes or
	// shutdown, can leak a reservation.
	flushBatch := func() error {
		err := s.flushWriteBatch(batch)
		s.ingestGate.release(batch.takeRetainedBytes())
		batch.completeAll()
		return err
	}

	// flushMetrics flushes accumulated metric buckets per day and completes
	// reservations ONLY for days whose commit succeeded and cleared their
	// accumulators. Days that failed to commit retain their accumulators for
	// retry and therefore keep their reservations held until a later commit
	// succeeds or shutdown exits permanently.
	flushMetrics := func() error {
		return s.flushMetricAccumulators(accumulators, metricCompletionsByDay)
	}

	completeAllRemainingMetrics := func() {
		for day, parts := range metricCompletionsByDay {
			for index, part := range parts {
				part.finish()
				parts[index] = storagePartCompletion{}
			}
			delete(metricCompletionsByDay, day)
		}
	}

	consumeEnvelope := func(req ingestRequest) {
		if req.envelope == nil {
			// Nothing was folded, so nothing is retained and the charge is
			// released immediately rather than waiting for a flush.
			s.ingestGate.release(req.approxBytes)
			if req.callbacks.OnComplete != nil {
				req.callbacks.OnComplete()
			}
			return
		}
		batchItemsBefore := batch.itemCount()
		metricBytesByDay, droppedMetricBytes := s.foldEnvelope(req.envelope, batch, accumulators)
		batch.retainedBytes += req.approxBytes

		if req.callbacks.OnComplete != nil || req.callbacks.OnStorageRelease != nil {
			if req.callbacks.OnStorageRelease != nil && droppedMetricBytes > 0 {
				req.callbacks.OnStorageRelease(droppedMetricBytes)
			}
			batchAdded := batch.itemCount() > batchItemsBefore
			remaining := len(metricBytesByDay)
			if batchAdded {
				remaining++
			}
			if remaining == 0 {
				if req.callbacks.OnComplete != nil {
					req.callbacks.OnComplete()
				}
				return
			}
			comp := &envelopeCompletion{remaining: remaining, fn: req.callbacks.OnComplete}
			if batchAdded {
				var batchStorageBytes int64
				if req.callbacks.OnStorageRelease != nil {
					batchStorageBytes = EstimateEnvelopeBatchRetainedBytes(req.envelope)
				}
				batch.completions = append(batch.completions, storagePartCompletion{
					comp:             comp,
					onStorageRelease: req.callbacks.OnStorageRelease,
					storageBytes:     batchStorageBytes,
				})
			}
			for day, dayBytes := range metricBytesByDay {
				metricCompletionsByDay[day] = append(metricCompletionsByDay[day], storagePartCompletion{
					comp:             comp,
					onStorageRelease: req.callbacks.OnStorageRelease,
					storageBytes:     dayBytes,
				})
			}
		}
	}

	drainQueued := func() {
		for {
			select {
			case req := <-s.ingestCh:
				consumeEnvelope(req)
			default:
				return
			}
		}
	}

	for {
		select {
		case req := <-s.ingestCh:
			consumeEnvelope(req)
			if batch.itemCount() >= defaultBatchFlushSize {
				_ = flushBatch()
			}

		case <-batchTicker.C:
			if batch.itemCount() > 0 || batch.retainedBytes > 0 || len(batch.completions) > 0 {
				_ = flushBatch()
			}

		case <-metricTicker.C:
			if len(accumulators) > 0 || len(metricCompletionsByDay) > 0 {
				_ = flushMetrics()
			}

		case <-checkpointTicker.C:
			s.checkpointOversizedWriteAheadLogs(context.Background())

		case req := <-s.flushCh:
			drainQueued()
			errBatch := flushBatch()
			errMetrics := flushMetrics()
			req.done <- errors.Join(errBatch, errMetrics)

		case req := <-s.writerBarrierCh:
			drainQueued()
			errBatch := flushBatch()
			errMetrics := flushMetrics()
			if flushErr := errors.Join(errBatch, errMetrics); flushErr != nil {
				req.done <- flushErr
			} else {
				req.done <- req.fn()
			}

		case <-s.stopCh:
			drainQueued()
			_ = flushBatch()
			_ = flushMetrics()
			completeAllRemainingMetrics()
			return
		}
	}
}

func (s *Store) foldEnvelope(env *model.DecodedEnvelope, batch *writeBatch, accumulators map[metricBucketKey]*metricAccumulator) (map[string]int64, int64) {
	defaultTS := fallbackTimestamp(env.SentAt)
	var (
		metricBytesByDay   map[string]int64
		droppedMetricBytes int64
	)

	if env.UnknownItems > 0 {
		s.unknownItems.Add(int64(env.UnknownItems))
	}
	if len(env.ClientReports) > 0 {
		s.discardMu.Lock()
		for _, report := range env.ClientReports {
			if report.Quantity > 0 {
				s.sdkDiscardedEvents.Add(report.Quantity)
				s.sdkDiscards[sdkDiscardKey{
					projectID: report.ProjectID,
					reason:    report.Reason,
					category:  report.Category,
				}] += report.Quantity
			}
		}
		s.discardMu.Unlock()
	}

	for _, sample := range env.Metrics {
		if sample.ProjectID == "" {
			sample.ProjectID = env.ProjectID
		} else {
			sample.ProjectID = s.resolveProjectID(sample.ProjectID)
		}
		if sample.Timestamp.IsZero() {
			sample.Timestamp = defaultTS
		}
		if sample.Type == "" {
			sample.Type = model.MetricTypeGauge
		}
		sampleEstBytes := estimateMetricSampleRetainedBytes(sample)
		// Over-budget series (above MaxSeriesPerProject) are skipped and counted
		// in droppedOnBackpress rather than erroring; self-telemetry shares the
		// standard per-project cap (50,000 by default) so an over-budget series
		// would be dropped silently rather than failing ingest.
		seriesID, allowed, err := s.resolveOrCreateSeries(sample)
		if err != nil || !allowed {
			s.droppedOnBackpress.Add(1)
			droppedMetricBytes += sampleEstBytes
			continue
		}
		bucketTS := (sample.Timestamp.UTC().Unix() / 10) * 10
		key := metricBucketKey{seriesID: seriesID, bucketTS: bucketTS}
		acc, exists := accumulators[key]
		if !exists {
			acc = &metricAccumulator{
				day:    time.Unix(bucketTS, 0).UTC().Format(dayLayout),
				count:  1,
				sum:    sample.Value,
				min:    sample.Value,
				max:    sample.Value,
				last:   sample.Value,
				lastTS: sample.Timestamp,
			}
			if sample.Type == model.MetricTypeDistribution {
				acc.sketch = sketch.New()
				acc.sketch.Add(sample.Value)
			}
			accumulators[key] = acc
		} else {
			acc.count++
			acc.sum += sample.Value
			if sample.Value < acc.min {
				acc.min = sample.Value
			}
			if sample.Value > acc.max {
				acc.max = sample.Value
			}
			if !sample.Timestamp.Before(acc.lastTS) {
				acc.last = sample.Value
				acc.lastTS = sample.Timestamp
			}
			if sample.Type == model.MetricTypeDistribution {
				if acc.sketch == nil {
					acc.sketch = sketch.New()
				}
				acc.sketch.Add(sample.Value)
			}
		}
		if metricBytesByDay == nil {
			metricBytesByDay = make(map[string]int64, 1)
		}
		metricBytesByDay[acc.day] += sampleEstBytes
		if !env.SelfTelemetry {
			s.metricsIngested.Add(1)
		}
	}

	for _, record := range env.Logs {
		if record.ProjectID == "" {
			record.ProjectID = env.ProjectID
		} else {
			record.ProjectID = s.resolveProjectID(record.ProjectID)
		}
		if record.Timestamp.IsZero() {
			record.Timestamp = defaultTS
		}
		batch.logs = append(batch.logs, record)
	}

	for _, event := range env.Events {
		if event.ProjectID == "" {
			event.ProjectID = env.ProjectID
		} else {
			event.ProjectID = s.resolveProjectID(event.ProjectID)
		}
		if event.Timestamp.IsZero() {
			event.Timestamp = defaultTS
		}
		if event.GroupID == "" {
			event.GroupID = event.EventID
		}
		batch.events = append(batch.events, event)
	}

	for _, attachment := range env.Attachments {
		if attachment.ProjectID == "" {
			attachment.ProjectID = env.ProjectID
		} else {
			attachment.ProjectID = s.resolveProjectID(attachment.ProjectID)
		}
		if attachment.EventID == "" {
			attachment.EventID = env.EventID
		}
		if attachment.Timestamp.IsZero() {
			attachment.Timestamp = defaultTS
		}
		batch.attachments = append(batch.attachments, attachment)
	}

	for _, feedback := range env.Feedback {
		if feedback.ProjectID == "" {
			feedback.ProjectID = env.ProjectID
		} else {
			feedback.ProjectID = s.resolveProjectID(feedback.ProjectID)
		}
		if feedback.Timestamp.IsZero() {
			feedback.Timestamp = defaultTS
		}
		batch.feedback = append(batch.feedback, feedback)
	}

	for _, txRecord := range env.Transactions {
		if txRecord.ProjectID == "" {
			txRecord.ProjectID = env.ProjectID
		} else {
			txRecord.ProjectID = s.resolveProjectID(txRecord.ProjectID)
		}
		if txRecord.Timestamp.IsZero() {
			txRecord.Timestamp = defaultTS
		}
		batch.transactions = append(batch.transactions, txRecord)
	}

	for _, session := range env.Sessions {
		if session.ProjectID == "" {
			session.ProjectID = env.ProjectID
		} else {
			session.ProjectID = s.resolveProjectID(session.ProjectID)
		}
		if session.Timestamp.IsZero() {
			session.Timestamp = defaultTS
		}
		batch.sessions = append(batch.sessions, session)
	}
	return metricBytesByDay, droppedMetricBytes
}

func (s *Store) resolveOrCreateSeries(sample model.MetricSample) (int64, bool, error) {
	attrsCanonical, attrsFiltered, attrsHash := canonicalizeSeriesAttrs(
		sample.Service, sample.ServerID, sample.Environment, sample.Release, sample.Attributes,
	)

	key := seriesKey{
		projectID:  sample.ProjectID,
		name:       sample.Name,
		metricType: sample.Type,
		unit:       sample.Unit,
		attrsHash:  attrsHash,
	}

	s.seriesMu.RLock()
	if id, ok := s.seriesCache[key]; ok {
		s.seriesMu.RUnlock()
		return id, true, nil
	}
	if s.cfg.MaxSeriesPerProject > 0 && s.seriesPerProj[sample.ProjectID] >= s.cfg.MaxSeriesPerProject {
		s.seriesMu.RUnlock()
		return 0, false, nil
	}
	s.seriesMu.RUnlock()

	s.seriesMu.Lock()
	defer s.seriesMu.Unlock()

	if id, ok := s.seriesCache[key]; ok {
		return id, true, nil
	}
	if s.cfg.MaxSeriesPerProject > 0 && s.seriesPerProj[sample.ProjectID] >= s.cfg.MaxSeriesPerProject {
		return 0, false, nil
	}

	nowSec := sample.Timestamp.UTC().Unix()
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	var seriesID int64
	err := s.metaWriteDB.QueryRow(`
		SELECT series_id FROM metric_series
		WHERE project_id = ? AND name = ? AND metric_type = ? AND unit = ? AND attrs_hash = ?`,
		sample.ProjectID, sample.Name, string(sample.Type), sample.Unit, attrsHash[:],
	).Scan(&seriesID)
	if err == nil {
		s.seriesCache[key] = seriesID
		s.registerSeriesMetaLocked(newSeriesMeta(sample, seriesID, attrsCanonical, attrsFiltered))
		return seriesID, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}

	res, err := s.metaWriteDB.Exec(`
		INSERT INTO metric_series (
			project_id, name, metric_type, unit, service, server_id, environment, release,
			attrs_canonical, attrs_hash, first_seen_ts, last_seen_ts
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sample.ProjectID, sample.Name, string(sample.Type), sample.Unit,
		sample.Service, sample.ServerID, sample.Environment, sample.Release,
		attrsCanonical, attrsHash[:], nowSec, nowSec,
	)
	if err != nil {
		return 0, false, fmt.Errorf("insert metric_series: %w", err)
	}
	seriesID, err = res.LastInsertId()
	if err != nil {
		return 0, false, err
	}

	s.seriesCache[key] = seriesID
	s.registerSeriesMetaLocked(newSeriesMeta(sample, seriesID, attrsCanonical, attrsFiltered))
	s.seriesPerProj[sample.ProjectID]++
	s.totalSeriesCnt++
	return seriesID, true, nil
}

// newSeriesMeta builds the immutable query-cache entry for a series that has
// just been resolved, holding exactly the columns metric_series stores.
func newSeriesMeta(sample model.MetricSample, seriesID int64, attrsCanonical string, attrs map[string]string) *seriesMeta {
	return &seriesMeta{
		id:             seriesID,
		projectID:      sample.ProjectID,
		name:           sample.Name,
		metricType:     sample.Type,
		unit:           sample.Unit,
		service:        sample.Service,
		serverID:       sample.ServerID,
		environment:    sample.Environment,
		release:        sample.Release,
		attrsCanonical: attrsCanonical,
		attrs:          attrs,
	}
}

// canonicalizeSeriesAttrs reduces a sample's attributes to the stable subset
// that identifies a series, returning the canonical JSON stored in
// metric_series, that same subset as a map for the query metadata cache, and
// the identity hash. The map is nil when there are no stable attributes, which
// is how a series read back out of metric_series also presents.
func canonicalizeSeriesAttrs(
	service, serverID, environment, release string,
	attrs map[string]any,
) (string, map[string]string, [16]byte) {
	filtered := make(map[string]string, len(attrs))
	for key, val := range attrs {
		if _, excluded := volatileMetricAttrKeys[key]; excluded {
			continue
		}
		if val == nil {
			continue
		}
		filtered[key] = stringifyAttrValue(val)
	}

	canonicalBytes, err := json.Marshal(filtered)
	if err != nil || len(filtered) == 0 {
		canonicalBytes = []byte("{}")
	}
	canonical := string(canonicalBytes)

	hasher := sha256.New()
	_, _ = hasher.Write([]byte(service))
	_, _ = hasher.Write([]byte{0})
	_, _ = hasher.Write([]byte(serverID))
	_, _ = hasher.Write([]byte{0})
	_, _ = hasher.Write([]byte(environment))
	_, _ = hasher.Write([]byte{0})
	_, _ = hasher.Write([]byte(release))
	_, _ = hasher.Write([]byte{0})
	_, _ = hasher.Write(canonicalBytes)

	var digest [16]byte
	copy(digest[:], hasher.Sum(nil)[:16])
	if len(filtered) == 0 {
		return canonical, nil, digest
	}
	return canonical, filtered, digest
}

func stringifyAttrValue(val any) string {
	switch typed := val.(type) {
	case string:
		return typed
	case bool:
		return strconv.FormatBool(typed)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case json.Number:
		return typed.String()
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		return string(encoded)
	}
}

func (s *Store) flushMetricAccumulators(
	accumulators map[metricBucketKey]*metricAccumulator,
	completionsByDay map[string][]storagePartCompletion,
) error {
	if len(accumulators) == 0 {
		for day, parts := range completionsByDay {
			for index, part := range parts {
				part.finish()
				parts[index] = storagePartCompletion{}
			}
			delete(completionsByDay, day)
		}
		return nil
	}

	type dayBucket struct {
		key metricBucketKey
		acc *metricAccumulator
	}
	byDay := make(map[string][]dayBucket)
	for key, acc := range accumulators {
		byDay[acc.day] = append(byDay[acc.day], dayBucket{key: key, acc: acc})
	}

	var errs []error
	for day, buckets := range byDay {
		db, err := s.getOrOpenWritePartition(day)
		if err != nil {
			errs = append(errs, fmt.Errorf("open partition %q for metrics: %w", day, err))
			continue
		}

		tx, err := db.Begin()
		if err != nil {
			errs = append(errs, fmt.Errorf("begin metric tx for %q: %w", day, err))
			continue
		}

		selectStmt, err := tx.Prepare(`SELECT count, sum, min, max, last, sketch FROM metric_buckets_10s WHERE series_id = ? AND bucket_ts = ?`)
		if err != nil {
			_ = tx.Rollback()
			errs = append(errs, err)
			continue
		}
		upsertStmt, err := tx.Prepare(`
			INSERT INTO metric_buckets_10s (series_id, bucket_ts, count, sum, min, max, last, sketch)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(series_id, bucket_ts) DO UPDATE SET
				count  = excluded.count,
				sum    = excluded.sum,
				min    = excluded.min,
				max    = excluded.max,
				last   = excluded.last,
				sketch = excluded.sketch
		`)
		if err != nil {
			_ = selectStmt.Close()
			_ = tx.Rollback()
			errs = append(errs, err)
			continue
		}

		var dayErr error
		dayDeltas := make(map[string]int64)
		for _, item := range buckets {
			mergedCount := item.acc.count
			mergedSum := item.acc.sum
			mergedMin := item.acc.min
			mergedMax := item.acc.max
			mergedLast := item.acc.last
			mergedSketch := item.acc.sketch

			var (
				existingCount int64
				existingSum   float64
				existingMin   float64
				existingMax   float64
				existingLast  float64
				existingBlob  []byte
			)
			scanErr := selectStmt.QueryRow(item.key.seriesID, item.key.bucketTS).Scan(
				&existingCount, &existingSum, &existingMin, &existingMax, &existingLast, &existingBlob,
			)
			rowExisted := false
			if scanErr == nil {
				rowExisted = true
				mergedCount += existingCount
				mergedSum += existingSum
				if existingMin < mergedMin {
					mergedMin = existingMin
				}
				if existingMax > mergedMax {
					mergedMax = existingMax
				}
				if len(existingBlob) > 0 {
					existingSketch := sketch.New()
					if unmarshalErr := existingSketch.UnmarshalBinary(existingBlob); unmarshalErr == nil {
						if mergedSketch == nil {
							mergedSketch = existingSketch
						} else {
							existingSketch.Merge(mergedSketch)
							mergedSketch = existingSketch
						}
					}
				}
			} else if !errors.Is(scanErr, sql.ErrNoRows) {
				dayErr = scanErr
				break
			}

			var (
				sketchBlob   any
				newSketchLen int64
			)
			if mergedSketch != nil && mergedSketch.Count() > 0 {
				encoded, marshalErr := mergedSketch.MarshalBinary()
				if marshalErr != nil {
					dayErr = marshalErr
					break
				}
				sketchBlob = encoded
				newSketchLen = int64(len(encoded))
			}

			if _, execErr := upsertStmt.Exec(
				item.key.seriesID, item.key.bucketTS,
				mergedCount, mergedSum, mergedMin, mergedMax, mergedLast, sketchBlob,
			); execErr != nil {
				dayErr = execErr
				break
			}

			if projectID, ok := s.seriesProjectID(item.key.seriesID); ok && projectID != "" {
				if rowExisted {
					dayDeltas[projectID] += newSketchLen - int64(len(existingBlob))
				} else {
					dayDeltas[projectID] += metricBucketRowFixedBytes + newSketchLen
				}
			}
		}

		_ = selectStmt.Close()
		_ = upsertStmt.Close()
		if dayErr != nil {
			_ = tx.Rollback()
			errs = append(errs, fmt.Errorf("write metrics for %q: %w", day, dayErr))
			continue
		}
		if err := tx.Commit(); err != nil {
			errs = append(errs, fmt.Errorf("commit metrics for %q: %w", day, err))
			continue
		}
		s.applyPartitionUsageDelta(day, dayDeltas)

		for _, item := range buckets {
			delete(accumulators, item.key)
		}
		if parts, ok := completionsByDay[day]; ok {
			for index, part := range parts {
				part.finish()
				parts[index] = storagePartCompletion{}
			}
			delete(completionsByDay, day)
		}
	}

	return errors.Join(errs...)
}

func (s *Store) flushWriteBatch(batch *writeBatch) error {
	if batch.itemCount() == 0 {
		return nil
	}

	type dayItems struct {
		logs         []model.LogRecord
		events       []model.EventRecord
		attachments  []model.AttachmentInput
		feedback     []model.FeedbackRecord
		transactions []model.TransactionRecord
		sessions     []model.SessionUpdate
	}
	grouped := make(map[string]*dayItems)
	getDay := func(ts time.Time) *dayItems {
		day := ts.UTC().Format(dayLayout)
		items, ok := grouped[day]
		if !ok {
			items = &dayItems{}
			grouped[day] = items
		}
		return items
	}

	for _, logRec := range batch.logs {
		getDay(logRec.Timestamp).logs = append(getDay(logRec.Timestamp).logs, logRec)
	}
	for _, ev := range batch.events {
		getDay(ev.Timestamp).events = append(getDay(ev.Timestamp).events, ev)
	}
	for _, att := range batch.attachments {
		getDay(att.Timestamp).attachments = append(getDay(att.Timestamp).attachments, att)
	}
	for _, fb := range batch.feedback {
		getDay(fb.Timestamp).feedback = append(getDay(fb.Timestamp).feedback, fb)
	}
	for _, txRec := range batch.transactions {
		getDay(txRec.Timestamp).transactions = append(getDay(txRec.Timestamp).transactions, txRec)
	}
	for _, sess := range batch.sessions {
		getDay(sess.Timestamp).sessions = append(getDay(sess.Timestamp).sessions, sess)
	}

	var errs []error
	for day, items := range grouped {
		if err := s.writeDayItems(day, items.logs, items.events, items.attachments, items.feedback, items.transactions, items.sessions); err != nil {
			errs = append(errs, err)
		}
	}

	if len(batch.events) > 0 {
		if err := s.upsertIssueGroups(batch.events); err != nil {
			errs = append(errs, err)
		}
	}

	batch.reset()
	return errors.Join(errs...)
}

func (s *Store) writeDayItems(
	day string,
	logs []model.LogRecord,
	events []model.EventRecord,
	attachments []model.AttachmentInput,
	feedback []model.FeedbackRecord,
	transactions []model.TransactionRecord,
	sessions []model.SessionUpdate,
) error {
	db, err := s.getOrOpenWritePartition(day)
	if err != nil {
		return fmt.Errorf("open partition %q: %w", day, err)
	}

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin partition tx %q: %w", day, err)
	}
	defer func() { _ = tx.Rollback() }()

	dayDeltas := make(map[string]int64)

	if len(logs) > 0 {
		stmt, prepErr := tx.Prepare(`
			INSERT INTO logs (ts_ns, project_id, level, severity, service, server_id, environment, release, trace_id, span_id, body, attrs_json)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`)
		if prepErr != nil {
			return prepErr
		}
		for _, rec := range logs {
			attrsJSON := "{}"
			if len(rec.Attributes) > 0 {
				if encoded, mErr := json.Marshal(rec.Attributes); mErr == nil {
					attrsJSON = string(encoded)
				}
			}
			if _, execErr := stmt.Exec(
				rec.Timestamp.UTC().UnixNano(), rec.ProjectID, rec.Level, rec.Severity,
				rec.Service, rec.ServerID, rec.Environment, rec.Release,
				rec.TraceID, rec.SpanID, rec.Body, attrsJSON,
			); execErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("insert log: %w", execErr)
			}
			dayDeltas[rec.ProjectID] += logRowRetainedBytes(rec.Body, attrsJSON)
		}
		_ = stmt.Close()
	}

	if len(events) > 0 {
		stmt, prepErr := tx.Prepare(`
			INSERT OR REPLACE INTO events (
				event_id, group_id, ts_ns, project_id, level, service, server_id, environment, release,
				title, exception_type, exception_value, trace_id, tags_json, payload_zstd,
				symbolication_status, resolved_frames_json
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`)
		if prepErr != nil {
			return prepErr
		}
		for _, ev := range events {
			oldProj, oldBytes, existed, lookupErr := queryExistingEventRowBytes(tx, ev.EventID)
			if lookupErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("lookup existing event %q: %w", ev.EventID, lookupErr)
			}
			tagsJSON := "{}"
			if len(ev.Tags) > 0 {
				if encoded, mErr := json.Marshal(ev.Tags); mErr == nil {
					tagsJSON = string(encoded)
				}
			}
			compressed, cErr := compressPayload(ev.RawPayload)
			if cErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("compress event payload: %w", cErr)
			}
			symStatus := ev.SymbolicationStatus
			if !symStatus.Valid() {
				symStatus = model.SymbolicationStatusNotApplicable
			}
			resolvedFramesJSON, rfErr := marshalResolvedFrames(ev.ResolvedExceptions, ev.ResolvedThreads)
			if rfErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("marshal resolved frames: %w", rfErr)
			}
			if _, execErr := stmt.Exec(
				ev.EventID, ev.GroupID, ev.Timestamp.UTC().UnixNano(), ev.ProjectID, ev.Level,
				ev.Service, ev.ServerID, ev.Environment, ev.Release,
				ev.Title, ev.ExceptionType, ev.ExceptionValue, ev.TraceID, tagsJSON, compressed,
				string(symStatus), resolvedFramesJSON,
			); execErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("insert event: %w", execErr)
			}
			if existed {
				dayDeltas[oldProj] -= oldBytes
			}
			dayDeltas[ev.ProjectID] += eventRowRetainedBytes(tagsJSON, compressed, resolvedFramesJSON)
		}
		_ = stmt.Close()
	}

	if len(attachments) > 0 {
		stmt, prepErr := tx.Prepare(`
			INSERT INTO attachments (event_id, project_id, ts_ns, filename, content_type, attachment_type, size_bytes, sha256, rel_path)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`)
		if prepErr != nil {
			return prepErr
		}
		for _, att := range attachments {
			meta, writeErr := s.writeAttachmentFile(day, att)
			if writeErr != nil {
				_ = stmt.Close()
				return writeErr
			}
			attachType := att.AttachmentType
			if attachType == "" {
				attachType = "event.attachment"
			}
			if _, execErr := stmt.Exec(
				meta.EventID, meta.ProjectID, meta.Timestamp.UTC().UnixNano(), meta.Filename,
				meta.ContentType, attachType, meta.SizeBytes, meta.SHA256, meta.RelPath,
			); execErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("insert attachment meta: %w", execErr)
			}
			dayDeltas[meta.ProjectID] += attachmentRowRetainedBytes(meta.SizeBytes)
		}
		_ = stmt.Close()
	}

	if len(feedback) > 0 {
		stmt, prepErr := tx.Prepare(`
			INSERT OR REPLACE INTO feedback (id, associated_event_id, project_id, ts_ns, name, message, release, environment, payload_json)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`)
		if prepErr != nil {
			return prepErr
		}
		for _, fb := range feedback {
			oldProj, oldBytes, existed, lookupErr := queryExistingFeedbackRowBytes(tx, fb.ID)
			if lookupErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("lookup existing feedback %q: %w", fb.ID, lookupErr)
			}
			payloadJSON := "{}"
			if len(fb.Payload) > 0 {
				payloadJSON = string(fb.Payload)
			}
			if _, execErr := stmt.Exec(
				fb.ID, fb.AssociatedEventID, fb.ProjectID, fb.Timestamp.UTC().UnixNano(),
				fb.Name, fb.Message, fb.Release, fb.Environment, payloadJSON,
			); execErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("insert feedback: %w", execErr)
			}
			if existed {
				dayDeltas[oldProj] -= oldBytes
			}
			dayDeltas[fb.ProjectID] += feedbackRowRetainedBytes(fb.Message, payloadJSON)
		}
		_ = stmt.Close()
	}

	if len(transactions) > 0 {
		type preparedTransaction struct {
			record       model.TransactionRecord
			endNS        int64
			tagsJSON     string
			compressed   []byte
			contribution transactionContribution
		}
		prepared := make([]preparedTransaction, 0, len(transactions))
		for _, txRec := range transactions {
			endNS, tsErr := timeToSafeUnixNano(txRec.Timestamp)
			if tsErr != nil {
				return corruptTransactionError(day, txRec.EventID, "invalid timestamp: %v", tsErr)
			}
			rawPayload := txRec.RawPayload
			if len(rawPayload) == 0 {
				rawPayload = []byte("{}")
			}
			contribution, deriveErr := deriveTransactionContribution(transactionContributionInput{
				PartitionDay: day,
				EventID:      txRec.EventID,
				EndNS:        endNS,
				DurationMs:   txRec.DurationMs,
				RootStatus:   txRec.Status,
				RootService:  txRec.Service,
				RawPayload:   rawPayload,
			})
			if deriveErr != nil {
				return deriveErr
			}
			tagsJSON := "{}"
			if len(txRec.Tags) > 0 {
				if encoded, mErr := json.Marshal(txRec.Tags); mErr == nil {
					tagsJSON = string(encoded)
				}
			}
			compressed, cErr := compressPayload(rawPayload)
			if cErr != nil {
				return fmt.Errorf("compress transaction payload: %w", cErr)
			}
			prepared = append(prepared, preparedTransaction{
				record:       txRec,
				endNS:        endNS,
				tagsJSON:     tagsJSON,
				compressed:   compressed,
				contribution: contribution,
			})
		}

		stmt, prepErr := tx.Prepare(`
			INSERT OR REPLACE INTO transactions (
				event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms,
				service, server_id, environment, release, span_count, tags_json, payload_zstd,
				summary_version, start_ns, error_count, services_json
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`)
		if prepErr != nil {
			return prepErr
		}
		for _, item := range prepared {
			txRec := item.record
			oldProj, oldBytes, existed, lookupErr := queryExistingTransactionRowBytes(tx, txRec.EventID)
			if lookupErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("lookup existing transaction %q: %w", txRec.EventID, lookupErr)
			}
			if _, execErr := stmt.Exec(
				txRec.EventID, txRec.TraceID, txRec.SpanID, item.endNS,
				txRec.ProjectID, txRec.Name, txRec.Op, txRec.Status, txRec.DurationMs,
				txRec.Service, txRec.ServerID, txRec.Environment, txRec.Release,
				txRec.SpanCount, item.tagsJSON, item.compressed,
				item.contribution.Version(), item.contribution.StartNS(),
				item.contribution.ErrorCount(), item.contribution.ServicesJSON(),
			); execErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("insert transaction: %w", execErr)
			}
			if existed {
				dayDeltas[oldProj] -= oldBytes
			}
			dayDeltas[txRec.ProjectID] += transactionRowRetainedBytes(item.tagsJSON, item.compressed, item.contribution.ServicesJSON())
		}
		_ = stmt.Close()
	}

	if len(sessions) > 0 {
		stmt, prepErr := tx.Prepare(`
			INSERT INTO session_rollups (project_id, bucket_hour, release, environment, total, ok, errored, crashed, abnormal)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(project_id, bucket_hour, release, environment) DO UPDATE SET
				total    = total + excluded.total,
				ok       = ok + excluded.ok,
				errored  = errored + excluded.errored,
				crashed  = crashed + excluded.crashed,
				abnormal = abnormal + excluded.abnormal
		`)
		if prepErr != nil {
			return prepErr
		}
		for _, sess := range sessions {
			bucketHour := (sess.Timestamp.UTC().Unix() / 3600) * 3600
			existed, lookupErr := sessionRollupExists(tx, sess.ProjectID, bucketHour, sess.Release, sess.Environment)
			if lookupErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("lookup existing session_rollup: %w", lookupErr)
			}
			var okCnt, errCnt, crashCnt, abnCnt int64
			switch strings.ToLower(sess.Status) {
			case "ok", "exited", "":
				okCnt = 1
			case "errored":
				errCnt = 1
			case "crashed":
				crashCnt = 1
			case "abnormal":
				abnCnt = 1
			default:
				okCnt = 1
			}
			if _, execErr := stmt.Exec(
				sess.ProjectID, bucketHour, sess.Release, sess.Environment,
				1, okCnt, errCnt, crashCnt, abnCnt,
			); execErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("upsert session_rollup: %w", execErr)
			}
			if !existed {
				dayDeltas[sess.ProjectID] += sessionRollupRowFixedBytes
			}
		}
		_ = stmt.Close()
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit partition tx %q: %w", day, err)
	}
	s.applyPartitionUsageDelta(day, dayDeltas)

	s.logsIngested.Add(int64(len(logs)))
	s.eventsIngested.Add(int64(len(events)))
	s.attachmentsStored.Add(int64(len(attachments)))
	s.feedbackIngested.Add(int64(len(feedback)))
	s.transactionsStored.Add(int64(len(transactions)))
	s.sessionsIngested.Add(int64(len(sessions)))
	return nil
}

func (s *Store) writeAttachmentFile(day string, att model.AttachmentInput) (model.AttachmentMeta, error) {
	safeEventID := sanitizePathComponent(att.EventID, "unknown-event")
	safeFilename := sanitizePathComponent(att.Filename, "attachment")
	relPath := filepath.ToSlash(filepath.Join("attachments", day, safeEventID, safeFilename))
	fullPath := filepath.Join(s.cfg.DataDir, filepath.FromSlash(relPath))

	if err := ensurePrivateDir(filepath.Dir(fullPath)); err != nil {
		return model.AttachmentMeta{}, fmt.Errorf("create attachment directory: %w", err)
	}

	// os.CreateTemp creates the file 0600, and os.Rename preserves that mode.
	tmpFile, err := os.CreateTemp(filepath.Dir(fullPath), ".observe-att-*")
	if err != nil {
		return model.AttachmentMeta{}, fmt.Errorf("create temp attachment file: %w", err)
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(att.Data); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return model.AttachmentMeta{}, fmt.Errorf("write temp attachment file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return model.AttachmentMeta{}, fmt.Errorf("close temp attachment file: %w", err)
	}
	if err := os.Rename(tmpPath, fullPath); err != nil {
		_ = os.Remove(tmpPath)
		return model.AttachmentMeta{}, fmt.Errorf("commit attachment file: %w", err)
	}

	digest := sha256.Sum256(att.Data)
	return model.AttachmentMeta{
		EventID:        att.EventID,
		ProjectID:      att.ProjectID,
		Timestamp:      att.Timestamp,
		Filename:       safeFilename,
		ContentType:    att.ContentType,
		AttachmentType: att.AttachmentType,
		SizeBytes:      int64(len(att.Data)),
		SHA256:         hex.EncodeToString(digest[:]),
		RelPath:        relPath,
	}, nil
}

func sanitizePathComponent(raw, fallback string) string {
	base := filepath.Base(strings.ReplaceAll(raw, "\\", "/"))
	base = strings.TrimSpace(base)
	if base == "" || base == "." || base == ".." {
		return fallback
	}
	var builder strings.Builder
	builder.Grow(len(base))
	for _, r := range base {
		switch {
		case r == '/' || r == '\\' || r == 0 || r < 32:
			builder.WriteByte('_')
		default:
			builder.WriteRune(r)
		}
	}
	cleaned := strings.Trim(builder.String(), ".")
	if cleaned == "" {
		return fallback
	}
	return cleaned
}

func (s *Store) upsertIssueGroups(events []model.EventRecord) error {
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.Begin()
	if err != nil {
		return fmt.Errorf("begin issue upsert tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	selectStmt, err := tx.Prepare(`
		SELECT status, first_seen_ns, last_seen_ns, event_count, last_event_id, last_release, last_env, level, title, culprit, service
		FROM issue_groups WHERE group_id = ?
	`)
	if err != nil {
		return err
	}
	defer func() { _ = selectStmt.Close() }()

	insertStmt, err := tx.Prepare(`
		INSERT INTO issue_groups (
			group_id, project_id, status, level, title, culprit, service,
			first_seen_ns, last_seen_ns, event_count, last_event_id, last_release, last_env
		) VALUES (?, ?, 'unresolved', ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer func() { _ = insertStmt.Close() }()

	updateStmt, err := tx.Prepare(`
		UPDATE issue_groups SET
			status        = ?,
			level         = ?,
			title         = ?,
			culprit       = ?,
			service       = ?,
			first_seen_ns = ?,
			last_seen_ns  = ?,
			event_count   = ?,
			last_event_id = ?,
			last_release  = ?,
			last_env      = ?
		WHERE group_id = ?
	`)
	if err != nil {
		return err
	}
	defer func() { _ = updateStmt.Close() }()

	for _, ev := range events {
		tsNS := ev.Timestamp.UTC().UnixNano()
		var (
			status      string
			firstSeenNS int64
			lastSeenNS  int64
			eventCount  int64
			lastEventID string
			lastRelease string
			lastEnv     string
			level       string
			title       string
			culprit     string
			service     string
		)
		scanErr := selectStmt.QueryRow(ev.GroupID).Scan(
			&status, &firstSeenNS, &lastSeenNS, &eventCount, &lastEventID,
			&lastRelease, &lastEnv, &level, &title, &culprit, &service,
		)
		if errors.Is(scanErr, sql.ErrNoRows) {
			if _, execErr := insertStmt.Exec(
				ev.GroupID, ev.ProjectID, ev.Level, ev.Title, ev.Culprit, ev.Service,
				tsNS, tsNS, ev.EventID, ev.Release, ev.Environment,
			); execErr != nil {
				return fmt.Errorf("insert issue_group %q: %w", ev.GroupID, execErr)
			}
			continue
		}
		if scanErr != nil {
			return fmt.Errorf("select issue_group %q: %w", ev.GroupID, scanErr)
		}

		eventCount++
		if tsNS < firstSeenNS {
			firstSeenNS = tsNS
		}
		if status == string(model.IssueStatusResolved) && isNewerRelease(ev.Release, lastRelease) {
			status = string(model.IssueStatusUnresolved)
		}
		if tsNS >= lastSeenNS {
			lastSeenNS = tsNS
			lastEventID = ev.EventID
			if ev.Level != "" {
				level = ev.Level
			}
			if ev.Title != "" {
				title = ev.Title
			}
			if ev.Culprit != "" {
				culprit = ev.Culprit
			}
			if ev.Service != "" {
				service = ev.Service
			}
			if ev.Environment != "" {
				lastEnv = ev.Environment
			}
			if ev.Release != "" {
				lastRelease = ev.Release
			}
		} else if isNewerRelease(ev.Release, lastRelease) {
			lastRelease = ev.Release
		}

		if _, execErr := updateStmt.Exec(
			status, level, title, culprit, service,
			firstSeenNS, lastSeenNS, eventCount, lastEventID, lastRelease, lastEnv,
			ev.GroupID,
		); execErr != nil {
			return fmt.Errorf("update issue_group %q: %w", ev.GroupID, execErr)
		}
	}

	return tx.Commit()
}

// isNewerRelease determines whether incoming represents a newer release than existing.
// Numeric dotted versions (e.g. "1.2.10" vs "1.2.2", "app@v2.0.0" vs "app@v1.9.0") are compared numerically;
// non-numeric releases (e.g. git SHAs) are treated as newer whenever incoming differs from existing.
func isNewerRelease(incoming, existing string) bool {
	incoming = strings.TrimSpace(incoming)
	existing = strings.TrimSpace(existing)
	if incoming == "" || incoming == existing {
		return false
	}
	if existing == "" {
		return true
	}

	inParts, inOK := parseVersionTuple(incoming)
	exParts, exOK := parseVersionTuple(existing)
	if inOK && exOK {
		maxLen := max(len(inParts), len(exParts))
		for index := range maxLen {
			var left, right int
			if index < len(inParts) {
				left = inParts[index]
			}
			if index < len(exParts) {
				right = exParts[index]
			}
			if left != right {
				return left > right
			}
		}
		return false
	}

	return incoming != existing
}

func parseVersionTuple(raw string) ([]int, bool) {
	cleaned := raw
	if at := strings.LastIndex(cleaned, "@"); at >= 0 {
		cleaned = cleaned[at+1:]
	}
	cleaned = strings.TrimPrefix(cleaned, "v")
	if dash := strings.IndexAny(cleaned, "-+"); dash >= 0 {
		cleaned = cleaned[:dash]
	}
	segments := strings.Split(cleaned, ".")
	if len(segments) < 2 {
		return nil, false
	}
	parts := make([]int, 0, len(segments))
	for _, seg := range segments {
		num, err := strconv.Atoi(seg)
		if err != nil || num < 0 {
			return nil, false
		}
		parts = append(parts, num)
	}
	return parts, true
}

func fallbackTimestamp(sentAt time.Time) time.Time {
	if !sentAt.IsZero() {
		return sentAt.UTC()
	}
	return time.Now().UTC()
}
