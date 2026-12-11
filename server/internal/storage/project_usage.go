// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sync"

	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	logRowFixedBytes           = 128
	eventRowFixedBytes         = 256
	feedbackRowFixedBytes      = 128
	transactionRowFixedBytes   = 256
	sessionRollupRowFixedBytes = 128
	metricBucketRowFixedBytes  = 64
	approxMetricSketchBytes    = 64
)

// ErrProjectUsageUnavailable is returned when per-project retained byte
// accounting cannot be trusted (for example, because startup rebuild or
// partition reconciliation encountered an I/O or SQLite error). Callers
// enforcing per-project storage quotas must fail closed until reconciliation
// succeeds.
var ErrProjectUsageUnavailable = errors.New("per-project retained storage accounting is unavailable")

// ProjectUsageObserver receives updated committed retained byte totals for a
// project whenever storage commits, seals, prunes, deletes, or reconciles data.
type ProjectUsageObserver func(projectID string, retainedBytes int64)

type projectUsageUpdate struct {
	projectID     string
	retainedBytes int64
}

// projectUsageTracker maintains exact per-project logical retained byte totals
// across daily SQLite partitions and attachment payloads, partitioned by day so
// retention pruning removes a day without drift and startup/reconciliation
// rebuilds match live write accounting byte-for-byte.
//
// mu is a leaf lock: it is never held across SQLite queries, filesystem I/O,
// other Store locks, or observer callbacks.
type projectUsageTracker struct {
	mu             sync.RWMutex
	byDay          map[string]map[string]int64
	totals         map[string]int64
	unavailable    bool
	unavailableErr error
	observer       ProjectUsageObserver
}

func newProjectUsageTracker() *projectUsageTracker {
	return &projectUsageTracker{
		byDay:  make(map[string]map[string]int64),
		totals: make(map[string]int64),
	}
}

func (t *projectUsageTracker) setObserver(observer ProjectUsageObserver) []projectUsageUpdate {
	t.mu.Lock()
	t.observer = observer
	if observer == nil || t.unavailable {
		t.mu.Unlock()
		return nil
	}
	updates := make([]projectUsageUpdate, 0, len(t.totals))
	for projectID, total := range t.totals {
		updates = append(updates, projectUsageUpdate{projectID: projectID, retainedBytes: total})
	}
	t.mu.Unlock()
	return updates
}

func (t *projectUsageTracker) retainedBytes(projectID string) (int64, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.unavailable {
		if t.unavailableErr != nil {
			return 0, fmt.Errorf("%w: %w", ErrProjectUsageUnavailable, t.unavailableErr)
		}
		return 0, ErrProjectUsageUnavailable
	}
	return t.totals[projectID], nil
}

func (t *projectUsageTracker) snapshot() (map[string]int64, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.unavailable {
		if t.unavailableErr != nil {
			return nil, fmt.Errorf("%w: %w", ErrProjectUsageUnavailable, t.unavailableErr)
		}
		return nil, ErrProjectUsageUnavailable
	}
	return maps.Clone(t.totals), nil
}

func (t *projectUsageTracker) isUnavailable() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.unavailable
}

func (t *projectUsageTracker) markUnavailable(err error) {
	t.mu.Lock()
	t.unavailable = true
	t.unavailableErr = err
	t.mu.Unlock()
}

func (t *projectUsageTracker) replaceAll(byDay map[string]map[string]int64) (ProjectUsageObserver, []projectUsageUpdate) {
	t.mu.Lock()
	affected := make(map[string]struct{}, len(t.totals))
	for projectID := range t.totals {
		affected[projectID] = struct{}{}
	}
	newTotals := make(map[string]int64)
	copiedByDay := make(map[string]map[string]int64, len(byDay))
	for day, dayUsage := range byDay {
		if len(dayUsage) == 0 {
			continue
		}
		dayCopy := make(map[string]int64, len(dayUsage))
		for projectID, bytes := range dayUsage {
			if bytes <= 0 {
				continue
			}
			dayCopy[projectID] = bytes
			newTotals[projectID] += bytes
			affected[projectID] = struct{}{}
		}
		if len(dayCopy) > 0 {
			copiedByDay[day] = dayCopy
		}
	}
	t.byDay = copiedByDay
	t.totals = newTotals
	t.unavailable = false
	t.unavailableErr = nil
	observer := t.observer
	var updates []projectUsageUpdate
	if observer != nil {
		updates = make([]projectUsageUpdate, 0, len(affected))
		for projectID := range affected {
			updates = append(updates, projectUsageUpdate{
				projectID:     projectID,
				retainedBytes: newTotals[projectID],
			})
		}
	}
	t.mu.Unlock()
	return observer, updates
}

func (t *projectUsageTracker) replaceDay(day string, dayUsage map[string]int64) (ProjectUsageObserver, []projectUsageUpdate) {
	t.mu.Lock()
	affected := make(map[string]struct{})
	if oldDay, ok := t.byDay[day]; ok {
		for projectID, oldBytes := range oldDay {
			affected[projectID] = struct{}{}
			t.totals[projectID] -= oldBytes
			if t.totals[projectID] <= 0 {
				delete(t.totals, projectID)
			}
		}
		delete(t.byDay, day)
	}
	if len(dayUsage) > 0 {
		dayCopy := make(map[string]int64, len(dayUsage))
		for projectID, bytes := range dayUsage {
			if bytes <= 0 {
				continue
			}
			dayCopy[projectID] = bytes
			t.totals[projectID] += bytes
			affected[projectID] = struct{}{}
		}
		if len(dayCopy) > 0 {
			t.byDay[day] = dayCopy
		}
	}
	observer := t.observer
	var updates []projectUsageUpdate
	if observer != nil && !t.unavailable {
		updates = make([]projectUsageUpdate, 0, len(affected))
		for projectID := range affected {
			updates = append(updates, projectUsageUpdate{
				projectID:     projectID,
				retainedBytes: t.totals[projectID],
			})
		}
	}
	t.mu.Unlock()
	return observer, updates
}

func (t *projectUsageTracker) applyDayDelta(day string, deltas map[string]int64) (ProjectUsageObserver, []projectUsageUpdate) {
	if len(deltas) == 0 {
		return nil, nil
	}
	t.mu.Lock()
	dayUsage := t.byDay[day]
	if dayUsage == nil {
		dayUsage = make(map[string]int64, len(deltas))
		t.byDay[day] = dayUsage
	}
	affected := make(map[string]struct{}, len(deltas))
	for projectID, delta := range deltas {
		if delta == 0 {
			continue
		}
		oldDayBytes := dayUsage[projectID]
		newDayBytes := oldDayBytes + delta
		if newDayBytes <= 0 {
			delete(dayUsage, projectID)
			newDayBytes = 0
		} else {
			dayUsage[projectID] = newDayBytes
		}
		actualDelta := newDayBytes - oldDayBytes
		newTotal := t.totals[projectID] + actualDelta
		if newTotal <= 0 {
			delete(t.totals, projectID)
		} else {
			t.totals[projectID] = newTotal
		}
		affected[projectID] = struct{}{}
	}
	if len(dayUsage) == 0 {
		delete(t.byDay, day)
	}
	observer := t.observer
	var updates []projectUsageUpdate
	if observer != nil && !t.unavailable {
		updates = make([]projectUsageUpdate, 0, len(affected))
		for projectID := range affected {
			updates = append(updates, projectUsageUpdate{
				projectID:     projectID,
				retainedBytes: t.totals[projectID],
			})
		}
	}
	t.mu.Unlock()
	return observer, updates
}

func notifyProjectUsageObserver(observer ProjectUsageObserver, updates []projectUsageUpdate) {
	if observer == nil {
		return
	}
	for _, update := range updates {
		observer(update.projectID, update.retainedBytes)
	}
}

// EnvelopeQueueBytes estimates the writer-queue resident bytes of a decoded
// envelope using the same accounting as the storage byte gate.
func EnvelopeQueueBytes(env *model.DecodedEnvelope) int64 {
	return envelopeApproxBytes(env)
}

// EstimateEnvelopeRetainedBytes returns a conservative upper-bound estimate of
// the retained logical bytes a decoded envelope will occupy across daily SQLite
// partitions and attachment files. Reservations hold this estimate while an
// envelope is in flight; once committed, exact committed row bytes replace it.
func EstimateEnvelopeRetainedBytes(env *model.DecodedEnvelope) int64 {
	if env == nil {
		return 0
	}
	total := EstimateEnvelopeBatchRetainedBytes(env)
	for _, sample := range env.Metrics {
		total += estimateMetricSampleRetainedBytes(sample)
	}
	return total
}

// EstimateEnvelopeBatchRetainedBytes returns the estimated retained logical
// bytes for the non-metric items in env (logs, events, attachments, feedback,
// transactions, and sessions) that flush via writeBatch.
func EstimateEnvelopeBatchRetainedBytes(env *model.DecodedEnvelope) int64 {
	if env == nil {
		return 0
	}
	var total int64
	for _, rec := range env.Logs {
		attrsJSON := "{}"
		if len(rec.Attributes) > 0 {
			if encoded, err := json.Marshal(rec.Attributes); err == nil {
				attrsJSON = string(encoded)
			}
		}
		total += logRowRetainedBytes(rec.Body, attrsJSON)
	}
	for _, ev := range env.Events {
		tagsJSON := "{}"
		if len(ev.Tags) > 0 {
			if encoded, err := json.Marshal(ev.Tags); err == nil {
				tagsJSON = string(encoded)
			}
		}
		payloadBytes := int64(len(ev.RawPayload))
		if payloadBytes == 0 {
			payloadBytes = 2
		}
		resolvedJSON, _ := marshalResolvedFrames(ev.ResolvedExceptions, ev.ResolvedThreads)
		total += eventRowFixedBytes + int64(len(tagsJSON)+len(resolvedJSON)) + payloadBytes
	}
	for _, att := range env.Attachments {
		total += int64(len(att.Data))
	}
	for _, fb := range env.Feedback {
		payloadJSON := "{}"
		if len(fb.Payload) > 0 {
			payloadJSON = string(fb.Payload)
		}
		total += feedbackRowRetainedBytes(fb.Message, payloadJSON)
	}
	for _, txRec := range env.Transactions {
		tagsJSON := "{}"
		if len(txRec.Tags) > 0 {
			if encoded, err := json.Marshal(txRec.Tags); err == nil {
				tagsJSON = string(encoded)
			}
		}
		payloadBytes := int64(len(txRec.RawPayload))
		if payloadBytes == 0 {
			payloadBytes = 2
		}
		total += transactionRowFixedBytes + int64(len(tagsJSON)) + payloadBytes + 2 // minimum services_json "[]"
	}
	for range env.Sessions {
		total += sessionRollupRowFixedBytes
	}
	return total
}

func estimateMetricSampleRetainedBytes(sample model.MetricSample) int64 {
	total := int64(metricBucketRowFixedBytes)
	if sample.Type == model.MetricTypeDistribution {
		total += approxMetricSketchBytes
	}
	return total
}

func logRowRetainedBytes(body, attrsJSON string) int64 {
	return logRowFixedBytes + int64(len(body)+len(attrsJSON))
}

func eventRowRetainedBytes(tagsJSON string, payloadZstd []byte, resolvedFramesJSON string) int64 {
	return eventRowFixedBytes + int64(len(payloadZstd)+len(tagsJSON)+len(resolvedFramesJSON))
}

func attachmentRowRetainedBytes(sizeBytes int64) int64 {
	if sizeBytes < 0 {
		return 0
	}
	return sizeBytes
}

func feedbackRowRetainedBytes(message, payloadJSON string) int64 {
	return feedbackRowFixedBytes + int64(len(payloadJSON)+len(message))
}

func transactionRowRetainedBytes(tagsJSON string, payloadZstd []byte, servicesJSON string) int64 {
	return transactionRowFixedBytes + int64(len(payloadZstd)+len(tagsJSON)+len(servicesJSON))
}

// SetProjectUsageObserver registers a callback invoked with updated committed
// retained bytes per project. If accounting is already available, the observer
// is immediately seeded with current per-project totals.
func (s *Store) SetProjectUsageObserver(observer ProjectUsageObserver) {
	if s == nil || s.projectUsage == nil {
		return
	}
	updates := s.projectUsage.setObserver(observer)
	notifyProjectUsageObserver(observer, updates)
}

// ProjectRetainedBytes returns the exact logical retained bytes attributed to
// projectID across all daily SQLite partitions and attachments, or
// ErrProjectUsageUnavailable when accounting cannot currently be trusted.
func (s *Store) ProjectRetainedBytes(projectID string) (int64, error) {
	if s == nil || s.projectUsage == nil {
		return 0, ErrProjectUsageUnavailable
	}
	return s.projectUsage.retainedBytes(s.resolveProjectID(projectID))
}

// ProjectRetainedUsage returns a snapshot of logical retained bytes per project
// across all daily SQLite partitions and attachments.
func (s *Store) ProjectRetainedUsage() (map[string]int64, error) {
	if s == nil || s.projectUsage == nil {
		return nil, ErrProjectUsageUnavailable
	}
	return s.projectUsage.snapshot()
}

// IsProjectUsageUnavailable reports whether retained byte accounting is
// currently unavailable and must fail closed for quota-enforced projects.
func (s *Store) IsProjectUsageUnavailable() bool {
	if s == nil || s.projectUsage == nil {
		return true
	}
	return s.projectUsage.isUnavailable()
}

// LoadProjectQuotaShedding loads persisted per-project storage quota shedding
// flags from meta.db so established hysteresis survives server restarts.
func (s *Store) LoadProjectQuotaShedding() (map[string]bool, error) {
	result := make(map[string]bool)
	if s == nil || s.archiveMode || s.metaReadDB == nil {
		return result, nil
	}
	rows, err := s.metaReadDB.Query(`SELECT project_id, shedding FROM project_quota_states WHERE shedding != 0`)
	if err != nil {
		return nil, fmt.Errorf("load project_quota_states: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			projectID string
			shedding  int
		)
		if scanErr := rows.Scan(&projectID, &shedding); scanErr != nil {
			return nil, fmt.Errorf("scan project_quota_states: %w", scanErr)
		}
		if projectID != "" && shedding != 0 {
			result[projectID] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate project_quota_states: %w", err)
	}
	return result, nil
}

// SetProjectQuotaShedding persists a project's storage quota shedding hysteresis
// flag in meta.db so restarts preserve shedding state while usage remains at or
// above resume_retained_bytes.
func (s *Store) SetProjectQuotaShedding(projectID string, shedding bool) error {
	if s == nil || s.archiveMode || s.readOnly || s.closed.Load() || s.metaWriteDB == nil {
		return nil
	}
	resolved := s.resolveProjectID(projectID)
	if resolved == "" {
		return nil
	}
	flag := 0
	if shedding {
		flag = 1
	}
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()
	if s.closed.Load() {
		return nil
	}
	_, err := s.metaWriteDB.Exec(`
		INSERT INTO project_quota_states (project_id, shedding)
		VALUES (?, ?)
		ON CONFLICT(project_id) DO UPDATE SET shedding = excluded.shedding
	`, resolved, flag)
	if err != nil {
		return fmt.Errorf("persist project_quota_states for %q: %w", resolved, err)
	}
	return nil
}

// ReconcileProjectUsage flushes pending writes and rebuilds per-project
// retained byte accounting from all existing daily SQLite partitions. On
// failure, accounting is marked unavailable so quota-enforced projects fail
// closed until a subsequent reconciliation succeeds.
func (s *Store) ReconcileProjectUsage(ctx context.Context) error {
	if s == nil || s.projectUsage == nil {
		return ErrProjectUsageUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if s.archiveMode || s.readOnly {
		return s.rebuildProjectUsageDirect(ctx)
	}
	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()
	return s.reconcileProjectUsageLocked(ctx)
}

func (s *Store) reconcileProjectUsageLocked(ctx context.Context) error {
	err := s.runWithWriterBarrier(ctx, func() error {
		return s.rebuildProjectUsageDirect(ctx)
	})
	if err != nil {
		s.projectUsage.markUnavailable(err)
	}
	return err
}

// initProjectUsage populates per-project retained usage at Store.Open before
// writerLoop starts. Failures mark accounting unavailable rather than aborting
// store startup so queries and unquota'd projects continue operating while
// quota-enforced projects fail closed until reconciled.
func (s *Store) initProjectUsage(ctx context.Context) error {
	if s == nil || s.projectUsage == nil {
		return nil
	}
	if err := s.rebuildProjectUsageDirect(ctx); err != nil {
		s.projectUsage.markUnavailable(err)
		return err
	}
	return nil
}

func (s *Store) rebuildProjectUsageDirect(ctx context.Context) error {
	days, err := s.listPartitionDays()
	if err != nil {
		s.projectUsage.markUnavailable(err)
		return err
	}
	byDay := make(map[string]map[string]int64, len(days))
	for _, day := range days {
		if ctxErr := ctx.Err(); ctxErr != nil {
			s.projectUsage.markUnavailable(ctxErr)
			return ctxErr
		}
		dayUsage, partErr := s.computePartitionDayUsage(ctx, day)
		if partErr != nil {
			s.projectUsage.markUnavailable(partErr)
			return fmt.Errorf("reconcile project usage for partition %q: %w", day, partErr)
		}
		if len(dayUsage) > 0 {
			byDay[day] = dayUsage
		}
	}
	observer, updates := s.projectUsage.replaceAll(byDay)
	notifyProjectUsageObserver(observer, updates)
	return nil
}

// reconcilePartitionDaysOnWriter recomputes retained byte totals for the given
// partition days. Callers must hold the writer barrier (or run before
// writerLoop starts) so no concurrent writes race on those days.
func (s *Store) reconcilePartitionDaysOnWriter(ctx context.Context, days []string) error {
	if s == nil || s.projectUsage == nil || len(days) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(days))
	for _, day := range days {
		if day == "" {
			continue
		}
		if _, dup := seen[day]; dup {
			continue
		}
		seen[day] = struct{}{}
		dayUsage, err := s.computePartitionDayUsage(ctx, day)
		if err != nil {
			s.projectUsage.markUnavailable(err)
			return fmt.Errorf("reconcile project usage for partition %q: %w", day, err)
		}
		observer, updates := s.projectUsage.replaceDay(day, dayUsage)
		notifyProjectUsageObserver(observer, updates)
	}
	return nil
}

func (s *Store) reconcilePartitionDayWithBarrier(ctx context.Context, day string) error {
	if s == nil || s.projectUsage == nil || day == "" {
		return nil
	}
	if s.readOnly || s.archiveMode {
		return s.reconcilePartitionDaysOnWriter(ctx, []string{day})
	}
	err := s.runWithWriterBarrier(ctx, func() error {
		return s.reconcilePartitionDaysOnWriter(ctx, []string{day})
	})
	if err != nil {
		s.projectUsage.markUnavailable(err)
	}
	return err
}

func (s *Store) applyPartitionUsageDelta(day string, deltas map[string]int64) {
	if s == nil || s.projectUsage == nil || len(deltas) == 0 {
		return
	}
	observer, updates := s.projectUsage.applyDayDelta(day, deltas)
	notifyProjectUsageObserver(observer, updates)
}

func (s *Store) removePartitionUsage(day string) {
	if s == nil || s.projectUsage == nil || day == "" {
		return
	}
	observer, updates := s.projectUsage.replaceDay(day, nil)
	notifyProjectUsageObserver(observer, updates)
}

func (s *Store) seriesProjectID(seriesID int64) (string, bool) {
	s.seriesMu.RLock()
	meta, ok := s.seriesMetaByID[seriesID]
	s.seriesMu.RUnlock()
	if !ok || meta == nil {
		return "", false
	}
	return meta.projectID, true
}

func (s *Store) computePartitionDayUsage(ctx context.Context, day string) (map[string]int64, error) {
	usage := make(map[string]int64)
	err := s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
		tables, err := listPartitionTables(ctx, handle.db)
		if err != nil {
			return err
		}

		if tables["logs"] {
			if err := accumulateProjectBytesQuery(ctx, handle.db, usage, `
				SELECT project_id, COALESCE(SUM(
					LENGTH(CAST(body AS BLOB)) +
					LENGTH(CAST(attrs_json AS BLOB)) +
					128
				), 0)
				FROM logs
				GROUP BY project_id
			`); err != nil {
				return fmt.Errorf("sum logs usage: %w", err)
			}
		}

		if tables["events"] {
			eventsQuery := `
				SELECT project_id, COALESCE(SUM(
					LENGTH(payload_zstd) +
					LENGTH(CAST(tags_json AS BLOB)) +
					LENGTH(CAST(resolved_frames_json AS BLOB)) +
					256
				), 0)
				FROM events
				GROUP BY project_id
			`
			if !handle.hasSymbolicationCols {
				eventsQuery = `
					SELECT project_id, COALESCE(SUM(
						LENGTH(payload_zstd) +
						LENGTH(CAST(tags_json AS BLOB)) +
						256
					), 0)
					FROM events
					GROUP BY project_id
				`
			}
			if err := accumulateProjectBytesQuery(ctx, handle.db, usage, eventsQuery); err != nil {
				return fmt.Errorf("sum events usage: %w", err)
			}
		}

		if tables["attachments"] {
			if err := accumulateProjectBytesQuery(ctx, handle.db, usage, `
				SELECT project_id, COALESCE(SUM(size_bytes), 0)
				FROM attachments
				GROUP BY project_id
			`); err != nil {
				return fmt.Errorf("sum attachments usage: %w", err)
			}
		}

		if tables["feedback"] {
			if err := accumulateProjectBytesQuery(ctx, handle.db, usage, `
				SELECT project_id, COALESCE(SUM(
					LENGTH(CAST(payload_json AS BLOB)) +
					LENGTH(CAST(message AS BLOB)) +
					128
				), 0)
				FROM feedback
				GROUP BY project_id
			`); err != nil {
				return fmt.Errorf("sum feedback usage: %w", err)
			}
		}

		if tables["transactions"] {
			txQuery := `
				SELECT project_id, COALESCE(SUM(
					LENGTH(payload_zstd) +
					LENGTH(CAST(tags_json AS BLOB)) +
					LENGTH(CAST(services_json AS BLOB)) +
					256
				), 0)
				FROM transactions
				GROUP BY project_id
			`
			if !handle.hasTransactionSummaryCols {
				txQuery = `
					SELECT project_id, COALESCE(SUM(
						LENGTH(payload_zstd) +
						LENGTH(CAST(tags_json AS BLOB)) +
						256
					), 0)
					FROM transactions
					GROUP BY project_id
				`
			}
			if err := accumulateProjectBytesQuery(ctx, handle.db, usage, txQuery); err != nil {
				return fmt.Errorf("sum transactions usage: %w", err)
			}
		}

		if tables["session_rollups"] {
			if err := accumulateProjectBytesQuery(ctx, handle.db, usage, `
				SELECT project_id, COUNT(*) * 128
				FROM session_rollups
				GROUP BY project_id
			`); err != nil {
				return fmt.Errorf("sum session_rollups usage: %w", err)
			}
		}

		var partSeries map[int64]string
		loadPartSeries := func() (map[int64]string, error) {
			if partSeries != nil {
				return partSeries, nil
			}
			partSeries = make(map[int64]string)
			if !tables["metric_series"] {
				return partSeries, nil
			}
			rows, err := handle.db.QueryContext(ctx, `SELECT series_id, project_id FROM metric_series`)
			if err != nil {
				return nil, err
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var (
					seriesID  int64
					projectID string
				)
				if scanErr := rows.Scan(&seriesID, &projectID); scanErr != nil {
					return nil, scanErr
				}
				partSeries[seriesID] = projectID
			}
			return partSeries, rows.Err()
		}

		for _, metricTable := range []string{"metric_buckets_10s", "metric_buckets_1m"} {
			if !tables[metricTable] {
				continue
			}
			var querySQL string
			switch metricTable {
			case "metric_buckets_10s":
				querySQL = `SELECT series_id, COUNT(*), COALESCE(SUM(COALESCE(LENGTH(sketch), 0)), 0) FROM metric_buckets_10s GROUP BY series_id`
			case "metric_buckets_1m":
				querySQL = `SELECT series_id, COUNT(*), COALESCE(SUM(COALESCE(LENGTH(sketch), 0)), 0) FROM metric_buckets_1m GROUP BY series_id`
			}
			rows, err := handle.db.QueryContext(ctx, querySQL)
			if err != nil {
				return fmt.Errorf("sum %s usage: %w", metricTable, err)
			}
			for rows.Next() {
				var (
					seriesID    int64
					rowCount    int64
					sketchBytes int64
				)
				if scanErr := rows.Scan(&seriesID, &rowCount, &sketchBytes); scanErr != nil {
					_ = rows.Close()
					return fmt.Errorf("scan %s usage: %w", metricTable, scanErr)
				}
				projectID, ok := s.seriesProjectID(seriesID)
				if !ok {
					snapshotSeries, loadErr := loadPartSeries()
					if loadErr != nil {
						_ = rows.Close()
						return fmt.Errorf("load partition metric_series snapshot: %w", loadErr)
					}
					projectID, ok = snapshotSeries[seriesID]
				}
				if !ok || projectID == "" {
					if rowCount > 0 {
						_ = rows.Close()
						return fmt.Errorf("attribute %s series_id %d in partition %q: unknown project", metricTable, seriesID, day)
					}
					continue
				}
				usage[projectID] += rowCount*metricBucketRowFixedBytes + sketchBytes
			}
			if rowsErr := rows.Err(); rowsErr != nil {
				_ = rows.Close()
				return fmt.Errorf("iterate %s usage: %w", metricTable, rowsErr)
			}
			_ = rows.Close()
		}

		return nil
	})
	if err != nil {
		return nil, err
	}
	return usage, nil
}

func listPartitionTables(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type = 'table'`)
	if err != nil {
		return nil, fmt.Errorf("list partition tables: %w", err)
	}
	defer func() { _ = rows.Close() }()

	tables := make(map[string]bool)
	for rows.Next() {
		var name string
		if scanErr := rows.Scan(&name); scanErr != nil {
			return nil, scanErr
		}
		tables[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return tables, nil
}

func accumulateProjectBytesQuery(ctx context.Context, db *sql.DB, usage map[string]int64, querySQL string) error {
	rows, err := db.QueryContext(ctx, querySQL)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			projectID string
			sizeBytes int64
		)
		if scanErr := rows.Scan(&projectID, &sizeBytes); scanErr != nil {
			return scanErr
		}
		if projectID != "" && sizeBytes > 0 {
			usage[projectID] += sizeBytes
		}
	}
	return rows.Err()
}

// queryExistingEventRowBytes returns the owning project ID and retained byte
// count for an existing events row inside tx, or ok=false when absent.
func queryExistingEventRowBytes(tx *sql.Tx, eventID string) (projectID string, sizeBytes int64, ok bool, err error) {
	err = tx.QueryRow(`
		SELECT project_id,
			LENGTH(payload_zstd) +
			LENGTH(CAST(tags_json AS BLOB)) +
			LENGTH(CAST(resolved_frames_json AS BLOB)) +
			256
		FROM events WHERE event_id = ?
	`, eventID).Scan(&projectID, &sizeBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, err
	}
	return projectID, sizeBytes, true, nil
}

func queryExistingFeedbackRowBytes(tx *sql.Tx, feedbackID string) (projectID string, sizeBytes int64, ok bool, err error) {
	err = tx.QueryRow(`
		SELECT project_id,
			LENGTH(CAST(payload_json AS BLOB)) +
			LENGTH(CAST(message AS BLOB)) +
			128
		FROM feedback WHERE id = ?
	`, feedbackID).Scan(&projectID, &sizeBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, err
	}
	return projectID, sizeBytes, true, nil
}

func queryExistingTransactionRowBytes(tx *sql.Tx, eventID string) (projectID string, sizeBytes int64, ok bool, err error) {
	err = tx.QueryRow(`
		SELECT project_id,
			LENGTH(payload_zstd) +
			LENGTH(CAST(tags_json AS BLOB)) +
			LENGTH(CAST(services_json AS BLOB)) +
			256
		FROM transactions WHERE event_id = ?
	`, eventID).Scan(&projectID, &sizeBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, err
	}
	return projectID, sizeBytes, true, nil
}

func sessionRollupExists(tx *sql.Tx, projectID string, bucketHour int64, release, environment string) (bool, error) {
	var present int
	err := tx.QueryRow(`
		SELECT 1 FROM session_rollups
		WHERE project_id = ? AND bucket_hour = ? AND release = ? AND environment = ?
	`, projectID, bucketHour, release, environment).Scan(&present)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
