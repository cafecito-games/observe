// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/metadb"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
)

const (
	// DefaultFutureTimestampTolerance is the maximum positive clock skew
	// accepted for incoming telemetry timestamps relative to the server's
	// trusted UTC clock. Timestamps are evaluated before rounding and are
	// additionally capped strictly before the next UTC midnight so a slightly
	// fast clock near 23:59:59 UTC never creates tomorrow's partition.
	DefaultFutureTimestampTolerance = 5 * time.Minute

	// StorageEnvelopesRejectedMetricName is the self-telemetry counter for
	// decoded envelopes rejected by storage partition admission control.
	StorageEnvelopesRejectedMetricName = "observe.storage.envelopes_rejected"

	// StorageItemsRejectedMetricName is the self-telemetry counter for
	// telemetry items dropped with envelopes rejected by storage partition
	// admission control, labeled by project_id, reason, and kind.
	StorageItemsRejectedMetricName = "observe.storage.items_rejected"

	// PartitionAdmissionReasonBeforeRetention records an item whose exact UTC
	// timestamp falls strictly before the retention cutoff.
	PartitionAdmissionReasonBeforeRetention = "before_retention"

	// PartitionAdmissionReasonFutureTimestamp records an item whose exact UTC
	// timestamp exceeds the future skew tolerance or crosses UTC midnight into
	// a future partition day.
	PartitionAdmissionReasonFutureTimestamp = "future_timestamp"

	// PartitionAdmissionReasonDaySealed records an item targeting a UTC day
	// already durably sealed in archive_manifest.
	PartitionAdmissionReasonDaySealed = "day_sealed"

	// PartitionAdmissionReasonDayClosing records an item targeting a UTC day
	// currently closing on the storage writer for seal or prune.
	PartitionAdmissionReasonDayClosing = "day_closing"

	// PartitionAdmissionReasonDayPruned records an item targeting a UTC day
	// carrying a durable prune tombstone in pruned_partition_days.
	PartitionAdmissionReasonDayPruned = "day_pruned"

	// PartitionAdmissionReasonManifestUnavailable records an item targeting an
	// in-window UTC day whose authoritative seal/prune state could not be
	// strictly loaded from meta.db (fail-closed).
	PartitionAdmissionReasonManifestUnavailable = "manifest_unavailable"

	// PartitionAdmissionReasonEnvelopeRejected records a valid in-window item
	// deliberately sacrificed because another item in the same envelope
	// violated storage partition admission control.
	PartitionAdmissionReasonEnvelopeRejected = "envelope_rejected"

	admissionItemKindMetric       = "metric"
	admissionItemKindLog          = "log"
	admissionItemKindEvent        = "event"
	admissionItemKindAttachment   = "attachment"
	admissionItemKindFeedback     = "feedback"
	admissionItemKindTransaction  = "transaction"
	admissionItemKindSession      = "session"
	admissionItemKindClientReport = "client_report"
)

// PartitionAdmissionReasons is the closed vocabulary of reason attribute values
// emitted by observe.storage.envelopes_rejected and observe.storage.items_rejected.
var PartitionAdmissionReasons = []string{
	PartitionAdmissionReasonBeforeRetention,
	PartitionAdmissionReasonFutureTimestamp,
	PartitionAdmissionReasonDaySealed,
	PartitionAdmissionReasonDayClosing,
	PartitionAdmissionReasonDayPruned,
	PartitionAdmissionReasonManifestUnavailable,
	PartitionAdmissionReasonEnvelopeRejected,
}

// PartitionAdmissionItemKinds is the closed vocabulary of kind attribute values
// emitted by observe.storage.items_rejected.
var PartitionAdmissionItemKinds = []string{
	admissionItemKindMetric,
	admissionItemKindLog,
	admissionItemKindEvent,
	admissionItemKindAttachment,
	admissionItemKindFeedback,
	admissionItemKindTransaction,
	admissionItemKindSession,
	admissionItemKindClientReport,
}

var errMetaReadDBUnavailable = errors.New("meta reader db is unavailable")

type partitionDayAdmissionState struct {
	sealed bool
	pruned bool
}

type dayWritableCache struct {
	hasLast    bool
	lastDay    string
	lastReason string
	extra      map[string]string
}

func (c *dayWritableCache) get(day string) (string, bool) {
	if c.hasLast && c.lastDay == day {
		return c.lastReason, true
	}
	if c.extra != nil {
		reason, ok := c.extra[day]
		return reason, ok
	}
	return "", false
}

func (c *dayWritableCache) set(day, reason string) {
	if !c.hasLast {
		c.hasLast = true
		c.lastDay = day
		c.lastReason = reason
		return
	}
	if c.lastDay == day {
		c.lastReason = reason
		return
	}
	if c.extra == nil {
		c.extra = make(map[string]string, 4)
	}
	c.extra[day] = reason
}

// nowUTC returns the store's trusted UTC clock. Tests may inject a per-store
// clock via WithClock; production always uses time.Now().UTC().
func (s *Store) nowUTC() time.Time {
	if s != nil && s.nowFunc != nil {
		return s.nowFunc().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) fallbackTimestamp(sentAt time.Time) time.Time {
	if !sentAt.IsZero() {
		return sentAt.UTC()
	}
	return s.nowUTC()
}

// retentionCutoff returns the oldest UTC day start still within RetentionDays
// at now. Both maintenance pruning and storage partition admission derive the
// retention horizon from this single function.
func (s *Store) retentionCutoff(now time.Time) time.Time {
	return now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -s.cfg.RetentionDays)
}

// checkTimestampWritable is the single writable-window predicate consulted by
// every storage admission path. It evaluates the exact UTC timestamp before
// any bucketing or rounding against the trusted server clock now, the
// retention cutoff, the UTC-midnight-capped future tolerance, the writer's
// closing set, and the authoritative meta.db seal/prune state. It returns ""
// when writable or a bounded rejection reason otherwise.
func (s *Store) checkTimestampWritable(
	ctx context.Context,
	ts time.Time,
	now time.Time,
	cache *dayWritableCache,
) string {
	nowUTC := now.UTC()
	tsUTC := ts.UTC()

	todayStart := nowUTC.Truncate(24 * time.Hour)
	cutoff := s.retentionCutoff(nowUTC)
	if tsUTC.Before(cutoff) {
		return PartitionAdmissionReasonBeforeRetention
	}

	tomorrowStart := todayStart.AddDate(0, 0, 1)
	futureBound := nowUTC.Add(DefaultFutureTimestampTolerance)
	if !tsUTC.Before(tomorrowStart) || tsUTC.After(futureBound) {
		return PartitionAdmissionReasonFutureTimestamp
	}

	day := tsUTC.Format(dayLayout)
	if cache != nil {
		if reason, ok := cache.get(day); ok {
			return reason
		}
	}

	reason := s.checkDayWritable(ctx, day)
	if cache != nil {
		cache.set(day, reason)
	}
	return reason
}

func (s *Store) checkDayWritable(ctx context.Context, day string) string {
	s.partWriteMu.Lock()
	_, closing := s.closingDays[day]
	s.partWriteMu.Unlock()
	if closing {
		return PartitionAdmissionReasonDayClosing
	}

	state, err := s.loadPartitionDayAdmissionStateStrict(ctx, day)
	if err != nil {
		return PartitionAdmissionReasonManifestUnavailable
	}
	if state.pruned {
		return PartitionAdmissionReasonDayPruned
	}
	if state.sealed {
		return PartitionAdmissionReasonDaySealed
	}
	return ""
}

func (s *Store) loadPartitionDayAdmissionStateStrict(ctx context.Context, day string) (partitionDayAdmissionState, error) {
	if s.metaReadDB == nil {
		return partitionDayAdmissionState{}, errMetaReadDBUnavailable
	}
	row, err := metadb.New(s.metaReadDB).GetPartitionAdmissionState(ctx, day)
	if err != nil {
		return partitionDayAdmissionState{}, err
	}
	return partitionDayAdmissionState{
		sealed: row.SealedAt > 0,
		pruned: row.PrunedAt > 0,
	}, nil
}

func (s *Store) loadPrunedPartitionDaysStrict(ctx context.Context) (map[string]bool, error) {
	if s.metaReadDB == nil {
		return nil, errMetaReadDBUnavailable
	}
	rows, err := metadb.New(s.metaReadDB).LoadPrunedPartitionDays(ctx)
	if err != nil {
		return nil, err
	}
	result := make(map[string]bool, len(rows))
	for _, row := range rows {
		if row.PrunedAt > 0 {
			result[row.Day] = true
		}
	}
	return result, nil
}

func (s *Store) markPartitionPruned(ctx context.Context, day string, now time.Time) error {
	if s.metaWriteDB == nil {
		return errMetaReadDBUnavailable
	}
	prunedAt := now.UTC().Unix()
	if prunedAt <= 0 {
		prunedAt = 1
	}
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	_, err := metadb.New(s.metaWriteDB).MarkPartitionPruned(ctx, metadb.MarkPartitionPrunedParams{
		Day:      day,
		PrunedAt: prunedAt,
	})
	return err
}

func (s *Store) normalizeEnvelopeForAdmission(env *model.DecodedEnvelope, defaultTS time.Time) {
	for index := range env.Metrics {
		if env.Metrics[index].ProjectID == "" {
			env.Metrics[index].ProjectID = env.ProjectID
		} else {
			env.Metrics[index].ProjectID = s.resolveProjectID(env.Metrics[index].ProjectID)
		}
		if env.Metrics[index].Timestamp.IsZero() {
			env.Metrics[index].Timestamp = defaultTS
		}
		if env.Metrics[index].Type == "" {
			env.Metrics[index].Type = model.MetricTypeGauge
		}
	}

	for index := range env.Logs {
		if env.Logs[index].ProjectID == "" {
			env.Logs[index].ProjectID = env.ProjectID
		} else {
			env.Logs[index].ProjectID = s.resolveProjectID(env.Logs[index].ProjectID)
		}
		if env.Logs[index].Timestamp.IsZero() {
			env.Logs[index].Timestamp = defaultTS
		}
	}

	for index := range env.Events {
		if env.Events[index].ProjectID == "" {
			env.Events[index].ProjectID = env.ProjectID
		} else {
			env.Events[index].ProjectID = s.resolveProjectID(env.Events[index].ProjectID)
		}
		if env.Events[index].Timestamp.IsZero() {
			env.Events[index].Timestamp = defaultTS
		}
		if env.Events[index].GroupID == "" {
			env.Events[index].GroupID = env.Events[index].EventID
		}
	}

	for index := range env.Attachments {
		if env.Attachments[index].ProjectID == "" {
			env.Attachments[index].ProjectID = env.ProjectID
		} else {
			env.Attachments[index].ProjectID = s.resolveProjectID(env.Attachments[index].ProjectID)
		}
		if env.Attachments[index].EventID == "" {
			env.Attachments[index].EventID = env.EventID
		}
		if env.Attachments[index].Timestamp.IsZero() {
			env.Attachments[index].Timestamp = defaultTS
		}
	}

	for index := range env.Feedback {
		if env.Feedback[index].ProjectID == "" {
			env.Feedback[index].ProjectID = env.ProjectID
		} else {
			env.Feedback[index].ProjectID = s.resolveProjectID(env.Feedback[index].ProjectID)
		}
		if env.Feedback[index].Timestamp.IsZero() {
			env.Feedback[index].Timestamp = defaultTS
		}
	}

	for index := range env.Transactions {
		if env.Transactions[index].ProjectID == "" {
			env.Transactions[index].ProjectID = env.ProjectID
		} else {
			env.Transactions[index].ProjectID = s.resolveProjectID(env.Transactions[index].ProjectID)
		}
		if env.Transactions[index].Timestamp.IsZero() {
			env.Transactions[index].Timestamp = defaultTS
		}
	}

	for index := range env.Sessions {
		if env.Sessions[index].ProjectID == "" {
			env.Sessions[index].ProjectID = env.ProjectID
		} else {
			env.Sessions[index].ProjectID = s.resolveProjectID(env.Sessions[index].ProjectID)
		}
		if env.Sessions[index].Timestamp.IsZero() {
			env.Sessions[index].Timestamp = defaultTS
		}
	}

	for index := range env.ClientReports {
		if env.ClientReports[index].ProjectID == "" {
			env.ClientReports[index].ProjectID = env.ProjectID
		} else {
			env.ClientReports[index].ProjectID = s.resolveProjectID(env.ClientReports[index].ProjectID)
		}
	}
}

// admitEnvelope evaluates every timestamped item in env against the single
// writable-window predicate before any observable effect (series creation,
// live log broadcast, issue upsert, or partition creation). If any item
// violates admission, the entire envelope is rejected and every item is
// counted in self-telemetry under its violation reason or, for sacrificed valid
// items, PartitionAdmissionReasonEnvelopeRejected.
func (s *Store) admitEnvelope(ctx context.Context, env *model.DecodedEnvelope, now time.Time) bool {
	var cache dayWritableCache
	firstViolation := ""

	check := func(ts time.Time) {
		if firstViolation != "" {
			return
		}
		if reason := s.checkTimestampWritable(ctx, ts, now, &cache); reason != "" {
			firstViolation = reason
		}
	}

	for index := range env.Metrics {
		check(env.Metrics[index].Timestamp)
	}
	for index := range env.Logs {
		check(env.Logs[index].Timestamp)
	}
	for index := range env.Events {
		check(env.Events[index].Timestamp)
	}
	for index := range env.Attachments {
		check(env.Attachments[index].Timestamp)
	}
	for index := range env.Feedback {
		check(env.Feedback[index].Timestamp)
	}
	for index := range env.Transactions {
		check(env.Transactions[index].Timestamp)
	}
	for index := range env.Sessions {
		check(env.Sessions[index].Timestamp)
	}

	if firstViolation == "" {
		return true
	}

	type itemCountKey struct {
		projectID string
		reason    string
		kind      string
	}
	itemCounts := make(map[itemCountKey]int64, 4)
	tally := func(projectID string, ts time.Time, kind string) {
		reason := s.checkTimestampWritable(ctx, ts, now, &cache)
		if reason == "" {
			reason = PartitionAdmissionReasonEnvelopeRejected
		}
		key := itemCountKey{
			projectID: s.normalizeAdmissionProjectID(projectID),
			reason:    reason,
			kind:      kind,
		}
		itemCounts[key]++
	}

	for index := range env.Metrics {
		tally(env.Metrics[index].ProjectID, env.Metrics[index].Timestamp, admissionItemKindMetric)
	}
	for index := range env.Logs {
		tally(env.Logs[index].ProjectID, env.Logs[index].Timestamp, admissionItemKindLog)
	}
	for index := range env.Events {
		tally(env.Events[index].ProjectID, env.Events[index].Timestamp, admissionItemKindEvent)
	}
	for index := range env.Attachments {
		tally(env.Attachments[index].ProjectID, env.Attachments[index].Timestamp, admissionItemKindAttachment)
	}
	for index := range env.Feedback {
		tally(env.Feedback[index].ProjectID, env.Feedback[index].Timestamp, admissionItemKindFeedback)
	}
	for index := range env.Transactions {
		tally(env.Transactions[index].ProjectID, env.Transactions[index].Timestamp, admissionItemKindTransaction)
	}
	for index := range env.Sessions {
		tally(env.Sessions[index].ProjectID, env.Sessions[index].Timestamp, admissionItemKindSession)
	}
	for index := range env.ClientReports {
		key := itemCountKey{
			projectID: s.normalizeAdmissionProjectID(env.ClientReports[index].ProjectID),
			reason:    PartitionAdmissionReasonEnvelopeRejected,
			kind:      admissionItemKindClientReport,
		}
		itemCounts[key]++
	}

	s.recordStorageEnvelopeRejected(s.normalizeAdmissionProjectID(env.ProjectID), firstViolation)
	for key, count := range itemCounts {
		s.recordStorageItemRejected(key.projectID, key.reason, key.kind, count)
	}
	return false
}

func (s *Store) normalizeAdmissionProjectID(projectID string) string {
	resolved := s.resolveProjectID(projectID)
	if resolved == "" {
		return config.UnknownProjectLabel
	}
	if _, ok := s.projectByID[resolved]; ok {
		return resolved
	}
	if resolved == config.SelfTelemetryProjectID {
		return config.SelfTelemetryProjectID
	}
	return config.UnknownProjectLabel
}

func (s *Store) recordStorageEnvelopeRejected(projectID, reason string) {
	if s == nil || s.storageEnvelopesRejected == nil || reason == "" {
		return
	}
	s.storageEnvelopesRejected.Inc(map[string]string{
		"project_id": projectID,
		"reason":     reason,
	})
}

func (s *Store) recordStorageItemRejected(projectID, reason, kind string, count int64) {
	if s == nil || s.storageItemsRejected == nil || reason == "" || kind == "" || count <= 0 {
		return
	}
	s.storageItemsRejected.Add(map[string]string{
		"project_id": projectID,
		"reason":     reason,
		"kind":       kind,
	}, count)
}

// StorageEnvelopesRejectedSamples returns cumulative counts of decoded
// envelopes rejected by storage partition admission control, labeled by
// project_id and reason.
func (s *Store) StorageEnvelopesRejectedSamples() []selfmetrics.Sample {
	if s == nil || s.storageEnvelopesRejected == nil {
		return nil
	}
	return s.storageEnvelopesRejected.Samples(StorageEnvelopesRejectedMetricName, "")
}

// StorageItemsRejectedSamples returns cumulative counts of telemetry items
// dropped with envelopes rejected by storage partition admission control,
// labeled by project_id, reason, and kind.
func (s *Store) StorageItemsRejectedSamples() []selfmetrics.Sample {
	if s == nil || s.storageItemsRejected == nil {
		return nil
	}
	return s.storageItemsRejected.Samples(StorageItemsRejectedMetricName, "")
}

// dayCloseGuard coordinates the writer-side closing state for a partition day
// across seal and prune transitions, handling cancellation after barrier
// enqueue as well as genuine pre-commit failure without ever unsealing or
// un-tombstoning a durably committed transition.
type dayCloseGuard struct {
	mu        sync.Mutex
	aborted   bool
	marked    bool
	committed bool
}

func (s *Store) beginDayClose(ctx context.Context, day string) (*dayCloseGuard, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	guard := &dayCloseGuard{}
	if err := s.runWithWriterBarrier(ctx, func() error {
		guard.mu.Lock()
		defer guard.mu.Unlock()
		if guard.aborted {
			return context.Canceled
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		s.partWriteMu.Lock()
		s.closingDays[day] = struct{}{}
		s.partWriteMu.Unlock()
		guard.marked = true
		return nil
	}); err != nil {
		guard.abortIfUncommitted(s, day)
		return nil, err
	}
	return guard, nil
}

func (g *dayCloseGuard) commit(s *Store, day string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.committed = true
	if g.marked {
		s.partWriteMu.Lock()
		delete(s.closingDays, day)
		s.partWriteMu.Unlock()
		g.marked = false
	}
}

func (g *dayCloseGuard) abortIfUncommitted(s *Store, day string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.committed {
		return
	}
	g.aborted = true
	if g.marked {
		s.partWriteMu.Lock()
		delete(s.closingDays, day)
		s.partWriteMu.Unlock()
		g.marked = false
	}
}
