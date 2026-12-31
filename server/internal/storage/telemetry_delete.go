// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"

	"github.com/cafecito-games/observe/server/internal/metadb"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/partitiondb"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

const deleteSQLChunkSize = 500

// DeleteMetrics deletes metric buckets matching filter within a single project,
// rebuilds any partially-affected 1-minute rollups from surviving 10-second
// buckets, reconciles configured coarse rollup tiers (rebuilding from surviving
// 1-minute buckets when possible and destroying unrebuildable buckets
// fail-closed), and prunes matched series from metric_series (and in-memory
// caches) when they have zero remaining points across all daily and coarse
// partitions.
func (s *Store) DeleteMetrics(ctx context.Context, filter model.MetricDeleteFilter) (*model.MetricDeleteResult, error) {
	if s.readOnly {
		return nil, ErrReadOnly
	}
	projectID := s.resolveProjectID(filter.Project)
	if projectID == "" {
		return nil, errors.New("project is required")
	}
	name := strings.TrimSpace(filter.Name)
	environment := strings.TrimSpace(filter.Environment)
	release := strings.TrimSpace(filter.Release)
	if name == "" && environment == "" && release == "" {
		return nil, errors.New("at least one of name, environment, or release is required")
	}
	if !filter.From.IsZero() && !filter.To.IsZero() && filter.To.Before(filter.From) {
		return nil, errors.New("'to' must not be before 'from'")
	}

	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()

	if filter.DryRun {
		if err := s.Flush(ctx); err != nil {
			return nil, fmt.Errorf("flush before metric delete preview: %w", err)
		}
		return s.deleteMetricsLocked(ctx, projectID, name, environment, release, filter)
	}

	var result *model.MetricDeleteResult
	err := s.runWithWriterBarrier(ctx, func() error {
		var delErr error
		result, delErr = s.deleteMetricsLocked(ctx, projectID, name, environment, release, filter)
		return delErr
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) deleteMetricsLocked(
	ctx context.Context,
	projectID, name, environment, release string,
	filter model.MetricDeleteFilter,
) (*model.MetricDeleteResult, error) {
	where := make(map[string]string, 2)
	if environment != "" {
		where["environment"] = environment
	}
	if release != "" {
		where["release"] = release
	}
	matchedMeta := s.cachedSeriesMatching(projectID, name, where)

	result := &model.MetricDeleteResult{
		DryRun:        filter.DryRun,
		ProjectID:     projectID,
		SeriesMatched: len(matchedMeta),
	}
	if len(matchedMeta) == 0 {
		return result, nil
	}

	matchedIDs := make([]int64, 0, len(matchedMeta))
	matchedByID := make(map[int64]*seriesMeta, len(matchedMeta))
	for _, meta := range matchedMeta {
		matchedIDs = append(matchedIDs, meta.id)
		matchedByID[meta.id] = meta
	}

	targetDays, err := s.partitionDaysInRange(filter.From, filter.To)
	if err != nil {
		return nil, err
	}
	allDays, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}

	var (
		hasFrom bool
		hasTo   bool
		fromSec int64
		toSec   int64
	)
	if !filter.From.IsZero() {
		hasFrom = true
		fromSec = filter.From.UTC().Unix()
	}
	if !filter.To.IsZero() {
		hasTo = true
		toSec = filter.To.UTC().Unix()
	}

	if filter.DryRun {
		reconciledDays := make(map[string]bool, len(targetDays))
		for _, day := range targetDays {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var day10s, day1m int64
			var dayTouched bool
			partErr := s.withReadPartition(day, func(db *sql.DB) error {
				var countErr error
				day10s, countErr = countMetricBucketsInRange(ctx, db, "metric_buckets_10s", matchedIDs, hasFrom, fromSec, hasTo, toSec)
				if countErr != nil {
					return countErr
				}
				if !hasFrom && !hasTo {
					day1m, countErr = countMetricBucketsInRange(ctx, db, "metric_buckets_1m", matchedIDs, false, 0, false, 0)
					dayTouched = day10s > 0 || day1m > 0
					return countErr
				}
				day1m, _, countErr = countDeleted1mRollupsInRange(ctx, db, matchedIDs, hasFrom, fromSec, hasTo, toSec)
				dayTouched = day10s > 0 || day1m > 0
				return countErr
			})
			if partErr != nil {
				return nil, fmt.Errorf("count metrics in partition %q: %w", day, partErr)
			}
			if dayTouched {
				reconciledDays[day] = true
				result.PartitionsAffected++
				result.Buckets10sDeleted += day10s
				result.Buckets1mDeleted += day1m
			}
		}

		if err := s.deleteMetricsCoarsePass(ctx, matchedIDs, matchedByID, allDays, reconciledDays, hasFrom, fromSec, hasTo, toSec, true, nil, nil, result); err != nil {
			return nil, err
		}

		surviving, err := s.findSeriesWithSurvivingPoints(ctx, allDays, matchedIDs, matchedByID, hasFrom, fromSec, hasTo, toSec, true)
		if err != nil {
			return nil, err
		}
		for _, id := range matchedIDs {
			if !surviving[id] {
				result.SeriesPruned++
			}
		}
		return result, nil
	}

	manifest, err := s.loadArchiveManifestStrict(ctx)
	if err != nil {
		return nil, err
	}
	daysToMutate := make([]string, 0, len(targetDays))
	for _, day := range targetDays {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var (
			preview10s       int64
			preview1mDeleted int64
		)
		previewErr := s.withReadPartition(day, func(db *sql.DB) error {
			var countErr error
			preview10s, countErr = countMetricBucketsInRange(ctx, db, "metric_buckets_10s", matchedIDs, hasFrom, fromSec, hasTo, toSec)
			if countErr != nil {
				return countErr
			}
			if !hasFrom && !hasTo {
				preview1mDeleted, countErr = countMetricBucketsInRange(ctx, db, "metric_buckets_1m", matchedIDs, false, 0, false, 0)
				return countErr
			}
			preview1mDeleted, _, countErr = countDeleted1mRollupsInRange(ctx, db, matchedIDs, hasFrom, fromSec, hasTo, toSec)
			return countErr
		})
		if previewErr != nil {
			return nil, fmt.Errorf("inspect metrics in partition %q: %w", day, previewErr)
		}
		if preview10s == 0 && preview1mDeleted == 0 {
			continue
		}
		daysToMutate = append(daysToMutate, day)
	}
	for _, day := range daysToMutate {
		if err := s.clearArchivePartitionUploaded(ctx, day, manifest); err != nil {
			return nil, err
		}
	}
	for _, day := range daysToMutate {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		var day10s, day1m int64
		var dayTouched bool
		partErr := s.withExistingWritePartition(ctx, day, manifest[day].sealed, func(db *sql.DB) error {
			tx, txErr := db.BeginTx(ctx, nil)
			if txErr != nil {
				return txErr
			}
			defer func() { _ = tx.Rollback() }()

			var delErr error
			day10s, delErr = deleteMetricBucketsInRange(ctx, tx, "metric_buckets_10s", matchedIDs, hasFrom, fromSec, hasTo, toSec)
			if delErr != nil {
				return delErr
			}
			if !hasFrom && !hasTo {
				day1m, delErr = deleteMetricBucketsInRange(ctx, tx, "metric_buckets_1m", matchedIDs, false, 0, false, 0)
				if delErr != nil {
					return delErr
				}
				dayTouched = day10s > 0 || day1m > 0
			} else {
				var affected1m int64
				day1m, affected1m, delErr = reconcile1mRollupsInRange(ctx, tx, matchedIDs, hasFrom, fromSec, hasTo, toSec)
				if delErr != nil {
					return delErr
				}
				dayTouched = day10s > 0 || affected1m > 0
			}
			return tx.Commit()
		})
		if partErr != nil {
			return nil, fmt.Errorf("delete metrics in partition %q: %w", day, partErr)
		}
		if dayTouched {
			if err := s.reconcilePartitionDaysOnWriter(context.WithoutCancel(ctx), []string{day}); err != nil {
				return nil, err
			}
			result.PartitionsAffected++
			result.Buckets10sDeleted += day10s
			result.Buckets1mDeleted += day1m
		}
	}

	// Determine which matched series still have surviving daily points before
	// committing any coarse plan, so non-overlapping coarse periods needed for
	// series pruning are pre-validated fail-closed before any coarse mutation.
	surviving, err := s.findSeriesWithSurvivingDailyPoints(ctx, allDays, matchedIDs, false, 0, false, 0, false)
	if err != nil {
		return nil, err
	}
	remainingAfterDaily := make([]int64, 0, len(matchedIDs))
	for _, id := range matchedIDs {
		if !surviving[id] {
			remainingAfterDaily = append(remainingAfterDaily, id)
		}
	}

	if err := s.deleteMetricsCoarsePass(ctx, matchedIDs, matchedByID, allDays, nil, hasFrom, fromSec, hasTo, toSec, false, remainingAfterDaily, surviving, result); err != nil {
		return nil, err
	}

	remainingAfterNonOverlapping := make([]int64, 0, len(remainingAfterDaily))
	for _, id := range remainingAfterDaily {
		if !surviving[id] {
			remainingAfterNonOverlapping = append(remainingAfterNonOverlapping, id)
		}
	}
	if err := s.findSeriesWithSurvivingCoarsePoints(ctx, remainingAfterNonOverlapping, matchedByID, surviving, hasFrom, fromSec, hasTo, toSec, false); err != nil {
		return nil, err
	}
	toPrune := make([]int64, 0, len(matchedIDs))
	for _, id := range matchedIDs {
		if !surviving[id] {
			toPrune = append(toPrune, id)
		}
	}
	if len(toPrune) > 0 {
		if err := s.pruneSeriesMetadata(ctx, toPrune, matchedByID, allDays, manifest); err != nil {
			return nil, err
		}
		result.SeriesPruned = len(toPrune)
	}
	return result, nil
}

// DeleteLogs deletes log records matching filter within a single project,
// keeping the external-content FTS5 index synchronized.
func (s *Store) DeleteLogs(ctx context.Context, filter model.LogDeleteFilter) (*model.LogDeleteResult, error) {
	if s.readOnly {
		return nil, ErrReadOnly
	}
	projectID := s.resolveProjectID(filter.Project)
	if projectID == "" {
		return nil, errors.New("project is required")
	}
	environment := strings.TrimSpace(filter.Environment)
	release := strings.TrimSpace(filter.Release)
	service := strings.TrimSpace(filter.Service)
	if environment == "" && release == "" && service == "" {
		return nil, errors.New("at least one of environment, release, or service is required")
	}
	if !filter.From.IsZero() && !filter.To.IsZero() && filter.To.Before(filter.From) {
		return nil, errors.New("'to' must not be before 'from'")
	}

	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()

	if filter.DryRun {
		if err := s.Flush(ctx); err != nil {
			return nil, fmt.Errorf("flush before log delete preview: %w", err)
		}
		return s.deleteLogsLocked(ctx, projectID, environment, release, service, filter)
	}

	var result *model.LogDeleteResult
	err := s.runWithWriterBarrier(ctx, func() error {
		var delErr error
		result, delErr = s.deleteLogsLocked(ctx, projectID, environment, release, service, filter)
		return delErr
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) deleteLogsLocked(
	ctx context.Context,
	projectID, environment, release, service string,
	filter model.LogDeleteFilter,
) (*model.LogDeleteResult, error) {
	days, err := s.partitionDaysInRange(filter.From, filter.To)
	if err != nil {
		return nil, err
	}

	predicate := buildTelemetryDeleteWhere(projectID, environment, release, service, filter.From, filter.To)
	result := &model.LogDeleteResult{
		DryRun:    filter.DryRun,
		ProjectID: projectID,
	}

	if filter.DryRun {
		querySQL, args, err := sq.Select("COUNT(*)").From("logs").Where(predicate).ToSql()
		if err != nil {
			return nil, err
		}
		for _, day := range days {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var count int64
			partErr := s.withReadPartition(day, func(db *sql.DB) error {
				return db.QueryRowContext(ctx, querySQL, args...).Scan(&count)
			})
			if partErr != nil {
				return nil, fmt.Errorf("count logs in partition %q: %w", day, partErr)
			}
			if count > 0 {
				result.PartitionsAffected++
				result.LogsDeleted += count
			}
		}
		return result, nil
	}

	manifest, err := s.loadArchiveManifestStrict(ctx)
	if err != nil {
		return nil, err
	}
	existsSQL, existsArgs, err := sq.Select("1").From("logs").Where(predicate).Limit(1).ToSql()
	if err != nil {
		return nil, err
	}
	deleteSQL, args, err := sq.Delete("logs").Where(predicate).ToSql()
	if err != nil {
		return nil, err
	}
	daysToMutate := make([]string, 0, len(days))
	for _, day := range days {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		hasMatches, previewErr := s.partitionHasMatch(ctx, day, existsSQL, existsArgs)
		if previewErr != nil {
			return nil, fmt.Errorf("inspect logs in partition %q: %w", day, previewErr)
		}
		if !hasMatches {
			continue
		}
		daysToMutate = append(daysToMutate, day)
	}
	for _, day := range daysToMutate {
		if err := s.clearArchivePartitionUploaded(ctx, day, manifest); err != nil {
			return nil, err
		}
	}
	for _, day := range daysToMutate {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		var deleted int64
		partErr := s.withExistingWritePartition(ctx, day, manifest[day].sealed, func(db *sql.DB) error {
			tx, txErr := db.BeginTx(ctx, nil)
			if txErr != nil {
				return txErr
			}
			defer func() { _ = tx.Rollback() }()

			if trigErr := ensureLogsDeleteTrigger(ctx, tx); trigErr != nil {
				return trigErr
			}
			execRes, execErr := tx.ExecContext(ctx, deleteSQL, args...)
			if execErr != nil {
				return execErr
			}
			affected, affErr := execRes.RowsAffected()
			if affErr != nil {
				return affErr
			}
			deleted = affected
			return tx.Commit()
		})
		if partErr != nil {
			return nil, fmt.Errorf("delete logs in partition %q: %w", day, partErr)
		}
		if deleted > 0 {
			if err := s.reconcilePartitionDaysOnWriter(context.WithoutCancel(ctx), []string{day}); err != nil {
				return nil, err
			}
			result.PartitionsAffected++
			result.LogsDeleted += deleted
		}
	}
	return result, nil
}

// DeleteEvents deletes error events and their attachments (across all daily
// partitions) matching filter within a single project, and deletes or
// recomputes affected issue_groups in meta.db.
func (s *Store) DeleteEvents(ctx context.Context, filter model.EventDeleteFilter) (*model.EventDeleteResult, error) {
	if s.readOnly {
		return nil, ErrReadOnly
	}
	projectID := s.resolveProjectID(filter.Project)
	if projectID == "" {
		return nil, errors.New("project is required")
	}
	environment := strings.TrimSpace(filter.Environment)
	release := strings.TrimSpace(filter.Release)
	service := strings.TrimSpace(filter.Service)
	if environment == "" && release == "" && service == "" {
		return nil, errors.New("at least one of environment, release, or service is required")
	}
	if !filter.From.IsZero() && !filter.To.IsZero() && filter.To.Before(filter.From) {
		return nil, errors.New("'to' must not be before 'from'")
	}

	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()

	if filter.DryRun {
		if err := s.Flush(ctx); err != nil {
			return nil, fmt.Errorf("flush before event delete preview: %w", err)
		}
		return s.deleteEventsLocked(ctx, projectID, environment, release, service, filter)
	}

	var result *model.EventDeleteResult
	err := s.runWithWriterBarrier(ctx, func() error {
		var delErr error
		result, delErr = s.deleteEventsLocked(ctx, projectID, environment, release, service, filter)
		return delErr
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) deleteEventsLocked(
	ctx context.Context,
	projectID, environment, release, service string,
	filter model.EventDeleteFilter,
) (*model.EventDeleteResult, error) {
	targetDays, err := s.partitionDaysInRange(filter.From, filter.To)
	if err != nil {
		return nil, err
	}
	allDays, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}

	predicate := buildTelemetryDeleteWhere(projectID, environment, release, service, filter.From, filter.To)
	result := &model.EventDeleteResult{
		DryRun:    filter.DryRun,
		ProjectID: projectID,
	}

	affectedGroups := make(map[string]struct{})
	affectedPartitions := make(map[string]struct{})
	var allEventIDs []string

	if filter.DryRun {
		deletedEventIDs := make(map[string]struct{})
		selectSQL, args, err := sq.Select("event_id, group_id").From("events").Where(predicate).ToSql()
		if err != nil {
			return nil, err
		}
		for _, day := range targetDays {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var dayEvents []string
			partErr := s.withReadPartition(day, func(db *sql.DB) error {
				rows, queryErr := db.QueryContext(ctx, selectSQL, args...)
				if queryErr != nil {
					return queryErr
				}
				defer func() { _ = rows.Close() }()
				for rows.Next() {
					var eventID, groupID string
					if scanErr := rows.Scan(&eventID, &groupID); scanErr != nil {
						return scanErr
					}
					dayEvents = append(dayEvents, eventID)
					deletedEventIDs[eventID] = struct{}{}
					if groupID != "" {
						affectedGroups[groupID] = struct{}{}
					}
				}
				return rows.Err()
			})
			if partErr != nil {
				return nil, fmt.Errorf("count events in partition %q: %w", day, partErr)
			}
			if len(dayEvents) > 0 {
				affectedPartitions[day] = struct{}{}
				allEventIDs = append(allEventIDs, dayEvents...)
				result.EventsDeleted += int64(len(dayEvents))
			}
		}

		if len(allEventIDs) > 0 {
			attCount, attDays, attErr := s.countAttachmentsAcrossPartitions(ctx, allDays, allEventIDs)
			if attErr != nil {
				return nil, attErr
			}
			result.AttachmentsDeleted = attCount
			for _, day := range attDays {
				affectedPartitions[day] = struct{}{}
			}
		}
		result.PartitionsAffected = len(affectedPartitions)

		groupsDeleted, groupsUpdated, recErr := s.reconcileIssueGroups(ctx, projectID, affectedGroups, allDays, true, deletedEventIDs)
		if recErr != nil {
			return nil, recErr
		}
		result.IssueGroupsDeleted = groupsDeleted
		result.IssueGroupsUpdated = groupsUpdated
		return result, nil
	}

	manifest, err := s.loadArchiveManifestStrict(ctx)
	if err != nil {
		return nil, err
	}
	selectSQL, args, err := sq.Select("event_id, group_id").From("events").Where(predicate).ToSql()
	if err != nil {
		return nil, err
	}
	eventDaysToMutate := make([]string, 0, len(targetDays))
	var previewEventIDs []string
	for _, day := range targetDays {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var dayPreviewIDs []string
		previewErr := s.withReadPartition(day, func(db *sql.DB) error {
			rows, queryErr := db.QueryContext(ctx, selectSQL, args...)
			if queryErr != nil {
				return queryErr
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var eventID, groupID string
				if scanErr := rows.Scan(&eventID, &groupID); scanErr != nil {
					return scanErr
				}
				dayPreviewIDs = append(dayPreviewIDs, eventID)
			}
			return rows.Err()
		})
		if previewErr != nil {
			return nil, fmt.Errorf("inspect events in partition %q: %w", day, previewErr)
		}
		if len(dayPreviewIDs) == 0 {
			continue
		}
		eventDaysToMutate = append(eventDaysToMutate, day)
		previewEventIDs = append(previewEventIDs, dayPreviewIDs...)
	}

	var attachmentDaysToMutate []string
	if len(previewEventIDs) > 0 {
		var attErr error
		_, attachmentDaysToMutate, attErr = s.countAttachmentsAcrossPartitions(ctx, allDays, previewEventIDs)
		if attErr != nil {
			return nil, attErr
		}
	}
	// Clear every required archive marker before committing any event or
	// attachment deletion so a marker-clear failure leaves events intact and
	// retrying the identical delete converges without orphaning attachments.
	for _, day := range attachmentDaysToMutate {
		if err := s.clearArchiveDayUploaded(ctx, day, manifest); err != nil {
			return nil, err
		}
	}
	for _, day := range eventDaysToMutate {
		if err := s.clearArchivePartitionUploaded(ctx, day, manifest); err != nil {
			return nil, err
		}
	}

	for _, day := range eventDaysToMutate {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		var dayEvents []string
		partErr := s.withExistingWritePartition(ctx, day, manifest[day].sealed, func(db *sql.DB) error {
			tx, txErr := db.BeginTx(ctx, nil)
			if txErr != nil {
				return txErr
			}
			defer func() { _ = tx.Rollback() }()

			rows, queryErr := tx.QueryContext(ctx, selectSQL, args...)
			if queryErr != nil {
				return queryErr
			}
			for rows.Next() {
				var eventID, groupID string
				if scanErr := rows.Scan(&eventID, &groupID); scanErr != nil {
					_ = rows.Close()
					return scanErr
				}
				dayEvents = append(dayEvents, eventID)
				if groupID != "" {
					affectedGroups[groupID] = struct{}{}
				}
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			_ = rows.Close()

			if len(dayEvents) == 0 {
				return nil
			}
			if err := deleteEventsByID(ctx, tx, dayEvents); err != nil {
				return err
			}
			return tx.Commit()
		})
		if partErr != nil {
			return nil, fmt.Errorf("delete events in partition %q: %w", day, partErr)
		}
		if len(dayEvents) > 0 {
			if err := s.reconcilePartitionDaysOnWriter(context.WithoutCancel(ctx), []string{day}); err != nil {
				return nil, err
			}
			affectedPartitions[day] = struct{}{}
			allEventIDs = append(allEventIDs, dayEvents...)
			result.EventsDeleted += int64(len(dayEvents))
		}
	}

	if len(allEventIDs) > 0 && len(attachmentDaysToMutate) > 0 {
		attCount, attDays, attErr := s.deleteAttachmentsAcrossPartitions(ctx, attachmentDaysToMutate, manifest, allEventIDs)
		if attErr != nil {
			return nil, attErr
		}
		result.AttachmentsDeleted = attCount
		for _, day := range attDays {
			affectedPartitions[day] = struct{}{}
		}
	}
	result.PartitionsAffected = len(affectedPartitions)

	groupsDeleted, groupsUpdated, recErr := s.reconcileIssueGroups(ctx, projectID, affectedGroups, allDays, false, nil)
	if recErr != nil {
		return nil, recErr
	}
	result.IssueGroupsDeleted = groupsDeleted
	result.IssueGroupsUpdated = groupsUpdated
	return result, nil
}

// DeleteTraces deletes performance transactions matching filter within a single project.
func (s *Store) DeleteTraces(ctx context.Context, filter model.TraceDeleteFilter) (*model.TraceDeleteResult, error) {
	if s.readOnly {
		return nil, ErrReadOnly
	}
	projectID := s.resolveProjectID(filter.Project)
	if projectID == "" {
		return nil, errors.New("project is required")
	}
	environment := strings.TrimSpace(filter.Environment)
	release := strings.TrimSpace(filter.Release)
	service := strings.TrimSpace(filter.Service)
	if environment == "" && release == "" && service == "" {
		return nil, errors.New("at least one of environment, release, or service is required")
	}
	if !filter.From.IsZero() && !filter.To.IsZero() && filter.To.Before(filter.From) {
		return nil, errors.New("'to' must not be before 'from'")
	}

	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()

	if filter.DryRun {
		if err := s.Flush(ctx); err != nil {
			return nil, fmt.Errorf("flush before trace delete preview: %w", err)
		}
		return s.deleteTracesLocked(ctx, projectID, environment, release, service, filter)
	}

	var result *model.TraceDeleteResult
	err := s.runWithWriterBarrier(ctx, func() error {
		var delErr error
		result, delErr = s.deleteTracesLocked(ctx, projectID, environment, release, service, filter)
		return delErr
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) deleteTracesLocked(
	ctx context.Context,
	projectID, environment, release, service string,
	filter model.TraceDeleteFilter,
) (*model.TraceDeleteResult, error) {
	days, err := s.partitionDaysInRange(filter.From, filter.To)
	if err != nil {
		return nil, err
	}

	predicate := buildTelemetryDeleteWhere(projectID, environment, release, service, filter.From, filter.To)
	result := &model.TraceDeleteResult{
		DryRun:    filter.DryRun,
		ProjectID: projectID,
	}

	if filter.DryRun {
		querySQL, args, err := sq.Select("COUNT(*)").From("transactions").Where(predicate).ToSql()
		if err != nil {
			return nil, err
		}
		for _, day := range days {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var count int64
			partErr := s.withReadPartition(day, func(db *sql.DB) error {
				return db.QueryRowContext(ctx, querySQL, args...).Scan(&count)
			})
			if partErr != nil {
				return nil, fmt.Errorf("count transactions in partition %q: %w", day, partErr)
			}
			if count > 0 {
				result.PartitionsAffected++
				result.TransactionsDeleted += count
			}
		}
		return result, nil
	}

	manifest, err := s.loadArchiveManifestStrict(ctx)
	if err != nil {
		return nil, err
	}
	existsSQL, existsArgs, err := sq.Select("1").From("transactions").Where(predicate).Limit(1).ToSql()
	if err != nil {
		return nil, err
	}
	deleteSQL, args, err := sq.Delete("transactions").Where(predicate).ToSql()
	if err != nil {
		return nil, err
	}
	daysToMutate := make([]string, 0, len(days))
	for _, day := range days {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		hasMatches, previewErr := s.partitionHasMatch(ctx, day, existsSQL, existsArgs)
		if previewErr != nil {
			return nil, fmt.Errorf("inspect transactions in partition %q: %w", day, previewErr)
		}
		if !hasMatches {
			continue
		}
		daysToMutate = append(daysToMutate, day)
	}
	for _, day := range daysToMutate {
		if err := s.clearArchivePartitionUploaded(ctx, day, manifest); err != nil {
			return nil, err
		}
	}
	for _, day := range daysToMutate {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		var deleted int64
		partErr := s.withExistingWritePartition(ctx, day, manifest[day].sealed, func(db *sql.DB) error {
			tx, txErr := db.BeginTx(ctx, nil)
			if txErr != nil {
				return txErr
			}
			defer func() { _ = tx.Rollback() }()

			execRes, execErr := tx.ExecContext(ctx, deleteSQL, args...)
			if execErr != nil {
				return execErr
			}
			affected, affErr := execRes.RowsAffected()
			if affErr != nil {
				return affErr
			}
			deleted = affected
			return tx.Commit()
		})
		if partErr != nil {
			return nil, fmt.Errorf("delete transactions in partition %q: %w", day, partErr)
		}
		if deleted > 0 {
			if err := s.reconcilePartitionDaysOnWriter(context.WithoutCancel(ctx), []string{day}); err != nil {
				return nil, err
			}
			result.PartitionsAffected++
			result.TransactionsDeleted += deleted
		}
	}
	return result, nil
}

// DeleteIssue deletes an issue group, its GitHub links, and all of its events
// and attachments across all daily partitions.
func (s *Store) DeleteIssue(ctx context.Context, groupID string, options model.IssueDeleteOptions) (*model.IssueDeleteResult, error) {
	if s.readOnly {
		return nil, ErrReadOnly
	}
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return nil, ErrNotFound
	}

	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()

	if options.DryRun {
		if err := s.Flush(ctx); err != nil {
			return nil, fmt.Errorf("flush before issue delete preview: %w", err)
		}
		return s.deleteIssueLocked(ctx, groupID, options)
	}

	var result *model.IssueDeleteResult
	err := s.runWithWriterBarrier(ctx, func() error {
		var delErr error
		result, delErr = s.deleteIssueLocked(ctx, groupID, options)
		return delErr
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) deleteIssueLocked(
	ctx context.Context,
	groupID string,
	options model.IssueDeleteOptions,
) (*model.IssueDeleteResult, error) {
	issueProjectID, err := metadb.New(s.metaReadDB).IssueProject(ctx, groupID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lookup issue group %q: %w", groupID, err)
	}

	if requestedProject := s.resolveProjectID(options.Project); requestedProject != "" && requestedProject != issueProjectID {
		return nil, ErrNotFound
	}

	allDays, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}

	result := &model.IssueDeleteResult{
		DryRun:    options.DryRun,
		GroupID:   groupID,
		ProjectID: issueProjectID,
		Deleted:   !options.DryRun,
	}

	affectedPartitions := make(map[string]struct{})
	var allEventIDs []string

	if options.DryRun {
		for _, day := range allDays {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var dayEvents []string
			partErr := s.withReadPartition(day, func(db *sql.DB) error {
				var queryErr error
				dayEvents, queryErr = partitiondb.New(db).IssueEventIDs(ctx, partitiondb.IssueEventIDsParams{GroupID: groupID, ProjectID: issueProjectID})
				return queryErr
			})
			if partErr != nil {
				return nil, fmt.Errorf("count issue events in partition %q: %w", day, partErr)
			}
			if len(dayEvents) > 0 {
				affectedPartitions[day] = struct{}{}
				allEventIDs = append(allEventIDs, dayEvents...)
				result.EventsDeleted += int64(len(dayEvents))
			}
		}

		if len(allEventIDs) > 0 {
			attCount, attDays, attErr := s.countAttachmentsAcrossPartitions(ctx, allDays, allEventIDs)
			if attErr != nil {
				return nil, attErr
			}
			result.AttachmentsDeleted = attCount
			for _, day := range attDays {
				affectedPartitions[day] = struct{}{}
			}
		}
		result.PartitionsAffected = len(affectedPartitions)
		return result, nil
	}

	manifest, err := s.loadArchiveManifestStrict(ctx)
	if err != nil {
		return nil, err
	}
	eventDaysToMutate := make([]string, 0, len(allDays))
	var previewEventIDs []string
	for _, day := range allDays {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var previewEvents []string
		previewErr := s.withReadPartition(day, func(db *sql.DB) error {
			var queryErr error
			previewEvents, queryErr = partitiondb.New(db).IssueEventIDs(ctx, partitiondb.IssueEventIDsParams{GroupID: groupID, ProjectID: issueProjectID})
			return queryErr
		})
		if previewErr != nil {
			return nil, fmt.Errorf("inspect issue events in partition %q: %w", day, previewErr)
		}
		if len(previewEvents) == 0 {
			continue
		}
		eventDaysToMutate = append(eventDaysToMutate, day)
		previewEventIDs = append(previewEventIDs, previewEvents...)
	}

	var attachmentDaysToMutate []string
	if len(previewEventIDs) > 0 {
		var attErr error
		_, attachmentDaysToMutate, attErr = s.countAttachmentsAcrossPartitions(ctx, allDays, previewEventIDs)
		if attErr != nil {
			return nil, attErr
		}
	}
	// Clear every required archive marker before committing any event or
	// attachment deletion so a marker-clear failure leaves events intact and
	// retrying the identical issue delete removes both events and attachments.
	for _, day := range attachmentDaysToMutate {
		if err := s.clearArchiveDayUploaded(ctx, day, manifest); err != nil {
			return nil, err
		}
	}
	for _, day := range eventDaysToMutate {
		if err := s.clearArchivePartitionUploaded(ctx, day, manifest); err != nil {
			return nil, err
		}
	}

	for _, day := range eventDaysToMutate {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		var dayEvents []string
		partErr := s.withExistingWritePartition(ctx, day, manifest[day].sealed, func(db *sql.DB) error {
			tx, txErr := db.BeginTx(ctx, nil)
			if txErr != nil {
				return txErr
			}
			defer func() { _ = tx.Rollback() }()

			var queryErr error
			dayEvents, queryErr = partitiondb.New(tx).IssueEventIDs(ctx, partitiondb.IssueEventIDsParams{GroupID: groupID, ProjectID: issueProjectID})
			if queryErr != nil {
				return queryErr
			}

			if len(dayEvents) == 0 {
				return nil
			}
			if err := deleteEventsByID(ctx, tx, dayEvents); err != nil {
				return err
			}
			return tx.Commit()
		})
		if partErr != nil {
			return nil, fmt.Errorf("delete issue events in partition %q: %w", day, partErr)
		}
		if len(dayEvents) > 0 {
			if err := s.reconcilePartitionDaysOnWriter(context.WithoutCancel(ctx), []string{day}); err != nil {
				return nil, err
			}
			affectedPartitions[day] = struct{}{}
			allEventIDs = append(allEventIDs, dayEvents...)
			result.EventsDeleted += int64(len(dayEvents))
		}
	}

	if len(allEventIDs) > 0 && len(attachmentDaysToMutate) > 0 {
		attCount, attDays, attErr := s.deleteAttachmentsAcrossPartitions(ctx, attachmentDaysToMutate, manifest, allEventIDs)
		if attErr != nil {
			return nil, attErr
		}
		result.AttachmentsDeleted = attCount
		for _, day := range attDays {
			affectedPartitions[day] = struct{}{}
		}
	}
	result.PartitionsAffected = len(affectedPartitions)

	if err := s.deleteIssueGroupRow(ctx, groupID, issueProjectID); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) partitionHasMatch(ctx context.Context, day, existsSQL string, existsArgs []any) (bool, error) {
	var hasMatches bool
	err := s.withReadPartition(day, func(db *sql.DB) error {
		var marker int
		scanErr := db.QueryRowContext(ctx, existsSQL, existsArgs...).Scan(&marker)
		if errors.Is(scanErr, sql.ErrNoRows) {
			return nil
		}
		if scanErr != nil {
			return scanErr
		}
		hasMatches = true
		return nil
	})
	return hasMatches, err
}

func (s *Store) clearArchivePartitionUploaded(
	ctx context.Context,
	day string,
	manifest map[string]manifestStatus,
) error {
	status := manifest[day]
	if !status.partitionUploaded {
		return nil
	}
	if err := s.resetArchiveManifestPartition(ctx, day); err != nil {
		return fmt.Errorf("reset archive_manifest partition upload marker for %q: %w", day, err)
	}
	status.partitionUploaded = false
	status.archived = false
	manifest[day] = status
	return nil
}

func (s *Store) clearArchiveDayUploaded(
	ctx context.Context,
	day string,
	manifest map[string]manifestStatus,
) error {
	status := manifest[day]
	if !status.partitionUploaded && !status.attachmentsUploaded {
		return nil
	}
	if err := s.resetArchiveManifestDay(ctx, day); err != nil {
		return fmt.Errorf("reset archive_manifest upload markers for %q: %w", day, err)
	}
	status.partitionUploaded = false
	status.archived = false
	status.attachmentsUploaded = false
	manifest[day] = status
	return nil
}

func (s *Store) withExistingWritePartition(ctx context.Context, day string, isSealed bool, fn func(db *sql.DB) error) error {
	path := s.partitionPath(day)
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}

	if !isSealed {
		db, err := s.getOrOpenWritePartition(day)
		if err != nil {
			return err
		}
		return fn(db)
	}

	// Sealed partitions are in DELETE journal mode and have no open write handle.
	// Close any cached reader/writer, apply the mutation, and restore DELETE mode.
	if err := s.closeReadPartition(day); err != nil {
		return err
	}
	if err := s.closeWritePartition(day); err != nil {
		return err
	}
	db, err := openWriterDB(path)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	if err := fn(db); err != nil {
		return err
	}
	// A concurrent reader (such as background project-usage warmup or a live
	// query) can reopen and cache a read handle for day while fn ran in WAL
	// mode. SQLite refuses to switch WAL -> DELETE while any other connection
	// holds the database open, so close cached readers before checkpointing and
	// retry briefly if another reader slips in during the transition.
	const maxSealedJournalRestoreAttempts = 8
	var restoreErr error
	for attempt := range maxSealedJournalRestoreAttempts {
		if closeErr := s.closeReadPartition(day); closeErr != nil {
			return closeErr
		}
		if _, chkErr := db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`); chkErr != nil {
			return fmt.Errorf("checkpoint sealed partition %q: %w", day, chkErr)
		}
		_, restoreErr = db.ExecContext(ctx, `PRAGMA journal_mode = DELETE;`)
		if restoreErr == nil {
			break
		}
		if ctx.Err() != nil || (!strings.Contains(restoreErr.Error(), "SQLITE_BUSY") && !strings.Contains(restoreErr.Error(), "database is locked")) {
			return fmt.Errorf("restore journal_mode for sealed partition %q: %w", day, restoreErr)
		}
		if attempt+1 < maxSealedJournalRestoreAttempts {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if restoreErr != nil {
		return fmt.Errorf("restore journal_mode for sealed partition %q: %w", day, restoreErr)
	}
	if err := db.Close(); err != nil {
		return err
	}
	_ = os.Remove(path + "-wal")
	_ = os.Remove(path + "-shm")
	return s.closeReadPartition(day)
}

func ensureLogsDeleteTrigger(ctx context.Context, tx *sql.Tx) error {
	var present int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' AND name = 'logs_fts'`,
	).Scan(&present); err != nil {
		return fmt.Errorf("probe logs_fts: %w", err)
	}
	if present == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, logsDeleteTriggerSQL)

	return err
}

func buildTelemetryDeleteWhere(projectID, environment, release, service string, from, to time.Time) sq.And {
	b := sq.And{sq.Eq{"project_id": projectID}}

	if environment != "" {
		b = append(b, sq.Expr("environment = ?", environment))
	}
	if release != "" {
		b = append(b, sq.Expr("release = ?", release))
	}
	if service != "" {
		b = append(b, sq.Expr("service = ?", service))
	}
	if !from.IsZero() {
		b = append(b, sq.Expr("ts_ns >= ?", from.UTC().UnixNano()))
	}
	if !to.IsZero() {
		b = append(b, sq.Expr("ts_ns <= ?", to.UTC().UnixNano()))
	}
	return b
}

func floorMinuteSec(ts int64) int64 {
	return floorToResolution(ts, 60)
}

func outsideBucketRange(hasFrom bool, fromSec int64, hasTo bool, toSec int64) sq.Or {
	var outside sq.Or
	if hasFrom {
		outside = append(outside, sq.Lt{"bucket_ts": fromSec})
	}
	if hasTo {
		outside = append(outside, sq.Gt{"bucket_ts": toSec})
	}
	return outside
}

func metricBucketTimeClauses(hasFrom bool, fromSec int64, hasTo bool, toSec int64) sq.And {
	var b sq.And

	if hasFrom {
		b = append(b, sq.Expr("bucket_ts >= ?", fromSec))
	}
	if hasTo {
		b = append(b, sq.Expr("bucket_ts <= ?", toSec))
	}
	return b
}

func countMetricBucketsInRange(
	ctx context.Context,
	db *sql.DB,
	table string,
	seriesIDs []int64,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
) (int64, error) {
	bounds := metricBucketTimeClauses(hasFrom, fromSec, hasTo, toSec)
	var total int64
	for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
		chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
		var count int64
		querySQL, args, err := sq.Select("COUNT(*)").From(table).Where(sq.Eq{"series_id": chunk}).Where(bounds).ToSql()
		if err != nil {
			return 0, err
		}

		if err := db.QueryRowContext(ctx, querySQL, args...).Scan(&count); err != nil {
			return 0, err
		}
		total += count
	}
	return total, nil
}

func deleteMetricBucketsInRange(
	ctx context.Context,
	tx *sql.Tx,
	table string,
	seriesIDs []int64,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
) (int64, error) {
	bounds := metricBucketTimeClauses(hasFrom, fromSec, hasTo, toSec)
	var total int64
	for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
		chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
		deleteSQL, args, err := sq.Delete(table).Where(sq.Eq{"series_id": chunk}).Where(bounds).ToSql()
		if err != nil {
			return 0, err
		}

		res, err := tx.ExecContext(ctx, deleteSQL, args...)
		if err != nil {
			return 0, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		total += affected
	}
	return total, nil
}

type rollup1mTarget struct {
	seriesID int64
	bucket1m int64
}

func listAffected1mTargets(
	ctx context.Context,
	queryer rowQueryer,
	seriesIDs []int64,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
) ([]rollup1mTarget, error) {
	from1m := floorMinuteSec(fromSec)
	to1m := floorMinuteSec(toSec)
	bounds := metricBucketTimeClauses(hasFrom, from1m, hasTo, to1m)

	var targets []rollup1mTarget
	for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
		chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
		rows, err := queryRows(ctx, queryer, sq.Select("series_id, bucket_ts").
			From("metric_buckets_1m").
			Where(sq.Eq{"series_id": chunk}).
			Where(bounds))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var target rollup1mTarget
			if scanErr := rows.Scan(&target.seriesID, &target.bucket1m); scanErr != nil {
				_ = rows.Close()
				return nil, scanErr
			}
			targets = append(targets, target)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return targets, nil
}

// countDeleted1mRollupsInRange projects how many existing 1-minute rollup rows
// overlapping [fromSec, toSec] would have zero surviving 10-second buckets
// after deletion (and returns total affected 1m rows as the second value).
func countDeleted1mRollupsInRange(
	ctx context.Context,
	db *sql.DB,
	seriesIDs []int64,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
) (int64, int64, error) {
	targets, err := listAffected1mTargets(ctx, db, seriesIDs, hasFrom, fromSec, hasTo, toSec)
	if err != nil {
		return 0, 0, err
	}
	var deletedCount int64
	for _, target := range targets {
		b := sq.Select("COUNT(*)").
			From("metric_buckets_10s").
			Where("series_id = ? AND bucket_ts >= ? AND bucket_ts < ?", target.seriesID, target.bucket1m, target.bucket1m+60)
		if hasFrom || hasTo {
			b = b.Where(outsideBucketRange(hasFrom, fromSec, hasTo, toSec))
		}
		query, args, err := b.ToSql()
		if err != nil {
			return 0, 0, err
		}

		var surviving int64
		if err := db.QueryRowContext(ctx, query, args...).Scan(&surviving); err != nil {
			return 0, 0, err
		}
		if surviving == 0 {
			deletedCount++
		}
	}
	return deletedCount, int64(len(targets)), nil
}

// reconcile1mRollupsInRange rebuilds every existing 1-minute rollup row
// overlapping [fromSec, toSec] from the surviving 10-second buckets in that
// minute, deleting the 1-minute row whenever no 10-second buckets remain.
func reconcile1mRollupsInRange(
	ctx context.Context,
	tx *sql.Tx,
	seriesIDs []int64,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
) (int64, int64, error) {
	targets, err := listAffected1mTargets(ctx, tx, seriesIDs, hasFrom, fromSec, hasTo, toSec)
	if err != nil {
		return 0, 0, err
	}
	var deletedCount int64
	for _, target := range targets {
		rows, err := tx.QueryContext(ctx, partitiondb.SurvivingBuckets, target.seriesID, target.bucket1m, target.bucket1m+60)
		if err != nil {
			return 0, 0, err
		}

		var (
			hasRows    bool
			totalCount int64
			totalSum   float64
			minVal     float64
			maxVal     float64
			lastVal    float64
			lastBucket int64
			merged     *sketch.DDSketch
		)
		for rows.Next() {
			var (
				bucketTS   int64
				count      int64
				sumVal     float64
				rowMin     float64
				rowMax     float64
				rowLast    float64
				sketchBlob []byte
			)
			if scanErr := rows.Scan(&bucketTS, &count, &sumVal, &rowMin, &rowMax, &rowLast, &sketchBlob); scanErr != nil {
				_ = rows.Close()
				return 0, 0, scanErr
			}
			var rowSketch *sketch.DDSketch
			if len(sketchBlob) > 0 {
				decoded := sketch.New()
				if unmarshalErr := decoded.UnmarshalBinary(sketchBlob); unmarshalErr == nil {
					rowSketch = decoded
				}
			}
			if !hasRows {
				hasRows = true
				totalCount = count
				totalSum = sumVal
				minVal = rowMin
				maxVal = rowMax
				lastVal = rowLast
				lastBucket = bucketTS
				merged = rowSketch
				continue
			}
			totalCount += count
			totalSum += sumVal
			if rowMin < minVal {
				minVal = rowMin
			}
			if rowMax > maxVal {
				maxVal = rowMax
			}
			if bucketTS >= lastBucket {
				lastVal = rowLast
				lastBucket = bucketTS
			}
			if rowSketch != nil {
				if merged == nil {
					merged = rowSketch
				} else {
					merged.Merge(rowSketch)
				}
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return 0, 0, err
		}
		_ = rows.Close()

		if !hasRows {
			res, delErr := partitiondb.New(tx).DeleteMinuteBucket(ctx, partitiondb.DeleteMinuteBucketParams{
				SeriesID: target.seriesID,
				BucketTs: target.bucket1m,
			})
			if delErr != nil {
				return 0, 0, delErr
			}
			if affected, affErr := res.RowsAffected(); affErr == nil {
				deletedCount += affected
			}
			continue
		}

		var blob []byte
		if merged != nil && merged.Count() > 0 {
			encoded, marshalErr := merged.MarshalBinary()
			if marshalErr != nil {
				return 0, 0, marshalErr
			}
			blob = encoded
		}
		if _, upErr := partitiondb.New(tx).WriteMinuteBucket(ctx, partitiondb.WriteMinuteBucketParams{
			SeriesID: target.seriesID,
			BucketTs: target.bucket1m,
			Count:    totalCount,
			Sum:      totalSum,
			Min:      minVal,
			Max:      maxVal,
			Last:     lastVal,
			Sketch:   blob,
		}); upErr != nil {
			return 0, 0, upErr
		}
	}
	return deletedCount, int64(len(targets)), nil
}

// findSeriesWithSurvivingPoints scans all daily and coarse partitions and
// returns the subset of candidateIDs that still have at least one bucket row.
// When excludeRange is true (used for dry-run), rows falling inside
// [fromSec, toSec] (and 1m/coarse rollups inside the overlapping bucket span)
// are ignored so the result predicts which series will survive after deletion.
func (s *Store) findSeriesWithSurvivingPoints(
	ctx context.Context,
	allDays []string,
	candidateIDs []int64,
	matchedByID map[int64]*seriesMeta,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
	excludeRange bool,
) (map[int64]bool, error) {
	surviving, err := s.findSeriesWithSurvivingDailyPoints(ctx, allDays, candidateIDs, hasFrom, fromSec, hasTo, toSec, excludeRange)
	if err != nil {
		return nil, err
	}
	remaining := make([]int64, 0, len(candidateIDs))
	for _, id := range candidateIDs {
		if !surviving[id] {
			remaining = append(remaining, id)
		}
	}
	if err := s.findSeriesWithSurvivingCoarsePoints(ctx, remaining, matchedByID, surviving, hasFrom, fromSec, hasTo, toSec, excludeRange); err != nil {
		return nil, err
	}
	return surviving, nil
}

func (s *Store) findSeriesWithSurvivingDailyPoints(
	ctx context.Context,
	allDays []string,
	candidateIDs []int64,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
	excludeRange bool,
) (map[int64]bool, error) {
	surviving := make(map[int64]bool)
	if len(candidateIDs) == 0 {
		return surviving, nil
	}
	if excludeRange && !hasFrom && !hasTo {
		return surviving, nil
	}

	remaining := slices.Clone(candidateIDs)
	checks := []sq.SelectBuilder{
		sq.Select("DISTINCT series_id").From("metric_buckets_10s"),
		sq.Select("DISTINCT series_id").From("metric_buckets_1m"),
	}
	if excludeRange {
		checks[0] = checks[0].Where(outsideBucketRange(hasFrom, fromSec, hasTo, toSec))
		checks[1] = checks[1].Where(outsideBucketRange(hasFrom, floorMinuteSec(fromSec), hasTo, floorMinuteSec(toSec)))
	}

	for _, day := range allDays {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(remaining) == 0 {
			break
		}
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			for _, check := range checks {
				for start := 0; start < len(remaining); start += deleteSQLChunkSize {
					chunk := remaining[start:min(start+deleteSQLChunkSize, len(remaining))]
					rows, err := queryRows(ctx, db, check.Where(sq.Eq{"series_id": chunk}))
					if err != nil {
						return err
					}
					for rows.Next() {
						var id int64
						if scanErr := rows.Scan(&id); scanErr != nil {
							_ = rows.Close()
							return scanErr
						}
						surviving[id] = true
					}
					if err := rows.Err(); err != nil {
						_ = rows.Close()
						return err
					}
					_ = rows.Close()
				}
			}
			return nil
		})
		if partErr != nil {
			return nil, fmt.Errorf("check surviving metric series in partition %q: %w", day, partErr)
		}
		nextRemaining := remaining[:0]
		for _, id := range remaining {
			if !surviving[id] {
				nextRemaining = append(nextRemaining, id)
			}
		}
		remaining = nextRemaining
	}
	return surviving, nil
}

func (s *Store) pruneSeriesMetadata(
	ctx context.Context,
	seriesIDs []int64,
	matchedByID map[int64]*seriesMeta,
	allDays []string,
	manifest map[string]manifestStatus,
) error {
	// Prune coarse and sealed partition metric_series snapshots BEFORE
	// committing the authoritative meta.db delete and evicting caches, so a
	// cancellation or write error during snapshot cleanup leaves meta.db
	// intact and repeating the identical delete retries and converges cleanly.
	if err := s.pruneCoarseSeriesMetadata(ctx, seriesIDs, matchedByID); err != nil {
		return err
	}

	snapshotDaysToMutate := make([]string, 0, len(allDays))
	for _, day := range allDays {
		if !manifest[day].sealed {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var snapshotMatches int64
		previewErr := s.withReadPartition(day, func(db *sql.DB) error {
			var present int
			if probeErr := db.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' AND name = 'metric_series'`,
			).Scan(&present); probeErr != nil {
				return probeErr
			}
			if present == 0 {
				return nil
			}
			for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
				chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
				countSQL, countArgs, buildErr := sq.Select("COUNT(*)").
					From("metric_series").
					Where(sq.Eq{"series_id": chunk}).
					ToSql()
				if buildErr != nil {
					return buildErr
				}
				var count int64
				if scanErr := db.QueryRowContext(ctx, countSQL, countArgs...).Scan(&count); scanErr != nil {
					return scanErr
				}
				snapshotMatches += count
				if snapshotMatches > 0 {
					return nil
				}
			}
			return nil
		})
		if previewErr != nil {
			return fmt.Errorf("inspect metric_series snapshot in partition %q: %w", day, previewErr)
		}
		if snapshotMatches == 0 {
			continue
		}
		snapshotDaysToMutate = append(snapshotDaysToMutate, day)
	}
	for _, day := range snapshotDaysToMutate {
		if err := s.clearArchivePartitionUploaded(ctx, day, manifest); err != nil {
			return fmt.Errorf("prune metric_series snapshot in partition %q: %w", day, err)
		}
	}
	for _, day := range snapshotDaysToMutate {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		partErr := s.withExistingWritePartition(ctx, day, true, func(db *sql.DB) error {
			var present int
			if probeErr := db.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' AND name = 'metric_series'`,
			).Scan(&present); probeErr != nil {
				return probeErr
			}
			if present == 0 {
				return nil
			}
			tx, txErr := db.BeginTx(ctx, nil)
			if txErr != nil {
				return txErr
			}
			defer func() { _ = tx.Rollback() }()
			for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
				chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
				if execErr := partitiondb.New(tx).DeleteMetricSeries(ctx, chunk); execErr != nil {
					return execErr
				}
			}
			return tx.Commit()
		})
		if partErr != nil {
			return fmt.Errorf("prune metric_series snapshot in partition %q: %w", day, partErr)
		}
	}

	idSet := make(map[int64]struct{}, len(seriesIDs))
	for _, id := range seriesIDs {
		idSet[id] = struct{}{}
	}

	// Preserve lock order: maintenanceMu (held) -> seriesMu -> metaWriteMu.
	s.seriesMu.Lock()
	s.metaWriteMu.Lock()
	err := func() error {
		tx, txErr := s.metaWriteDB.BeginTx(ctx, nil)
		if txErr != nil {
			return txErr
		}
		defer func() { _ = tx.Rollback() }()

		for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
			chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
			if execErr := metadb.New(tx).DeleteMetricSeries(ctx, chunk); execErr != nil {
				return execErr
			}
		}
		return tx.Commit()
	}()
	s.metaWriteMu.Unlock()
	if err != nil {
		s.seriesMu.Unlock()
		return fmt.Errorf("prune metric_series from meta.db: %w", err)
	}
	s.evictSeriesCacheLocked(idSet)
	s.seriesMu.Unlock()
	return nil
}

// evictSeriesCacheLocked removes deleted series from all in-memory caches.
// Caller must hold seriesMu for writing.
func (s *Store) evictSeriesCacheLocked(deletedIDs map[int64]struct{}) {
	if len(deletedIDs) == 0 {
		return
	}
	for key, id := range s.seriesCache {
		if _, removed := deletedIDs[id]; removed {
			delete(s.seriesCache, key)
			if count := s.seriesPerProj[key.projectID]; count <= 1 {
				delete(s.seriesPerProj, key.projectID)
			} else {
				s.seriesPerProj[key.projectID] = count - 1
			}
			if s.totalSeriesCnt > 0 {
				s.totalSeriesCnt--
			}
		}
	}

	affectedNames := make(map[seriesNameKey]struct{})
	affectedProjects := make(map[string]struct{})
	for id := range deletedIDs {
		if meta, ok := s.seriesMetaByID[id]; ok {
			affectedNames[seriesNameKey{projectID: meta.projectID, name: meta.name}] = struct{}{}
			affectedProjects[meta.projectID] = struct{}{}
			delete(s.seriesMetaByID, id)
		}
	}

	filteredOrder := s.seriesMetaOrder[:0]
	for _, meta := range s.seriesMetaOrder {
		if _, removed := deletedIDs[meta.id]; !removed {
			filteredOrder = append(filteredOrder, meta)
		}
	}
	s.seriesMetaOrder = filteredOrder

	for nameKey := range affectedNames {
		list := s.seriesMetaByName[nameKey]
		kept := list[:0]
		for _, meta := range list {
			if _, removed := deletedIDs[meta.id]; !removed {
				kept = append(kept, meta)
			}
		}
		if len(kept) == 0 {
			delete(s.seriesMetaByName, nameKey)
		} else {
			s.seriesMetaByName[nameKey] = kept
		}
	}

	for projectID := range affectedProjects {
		list := s.seriesMetaByProject[projectID]
		kept := list[:0]
		for _, meta := range list {
			if _, removed := deletedIDs[meta.id]; !removed {
				kept = append(kept, meta)
			}
		}
		if len(kept) == 0 {
			delete(s.seriesMetaByProject, projectID)
		} else {
			s.seriesMetaByProject[projectID] = kept
		}
	}
}

func (s *Store) countAttachmentsAcrossPartitions(ctx context.Context, allDays, eventIDs []string) (int64, []string, error) {
	var total int64
	var affectedDays []string
	for _, day := range allDays {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		var dayCount int64
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			var err error
			dayCount, err = countAttachmentsForEvents(ctx, db, eventIDs)
			return err
		})
		if partErr != nil {
			return 0, nil, fmt.Errorf("count attachments in partition %q: %w", day, partErr)
		}
		if dayCount > 0 {
			total += dayCount
			affectedDays = append(affectedDays, day)
		}
	}
	return total, affectedDays, nil
}

func (s *Store) deleteAttachmentsAcrossPartitions(
	ctx context.Context,
	allDays []string,
	manifest map[string]manifestStatus,
	eventIDs []string,
) (int64, []string, error) {
	var total int64
	var affectedDays []string
	for _, day := range allDays {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		var previewCount int64
		previewErr := s.withReadPartition(day, func(db *sql.DB) error {
			var countErr error
			previewCount, countErr = countAttachmentsForEvents(ctx, db, eventIDs)
			return countErr
		})
		if previewErr != nil {
			return 0, nil, fmt.Errorf("inspect attachments in partition %q: %w", day, previewErr)
		}
		if previewCount == 0 {
			continue
		}
		if err := s.clearArchiveDayUploaded(ctx, day, manifest); err != nil {
			return 0, nil, err
		}

		var (
			dayRelPaths []string
			dayDeleted  int64
		)
		partErr := s.withExistingWritePartition(ctx, day, manifest[day].sealed, func(db *sql.DB) error {
			tx, txErr := db.BeginTx(ctx, nil)
			if txErr != nil {
				return txErr
			}
			defer func() { _ = tx.Rollback() }()

			var delErr error
			dayRelPaths, dayDeleted, delErr = deleteAttachmentsForEvents(ctx, tx, eventIDs)
			if delErr != nil {
				return delErr
			}
			if dayDeleted == 0 {
				return nil
			}
			return tx.Commit()
		})
		if partErr != nil {
			return 0, nil, fmt.Errorf("delete attachments in partition %q: %w", day, partErr)
		}
		if dayDeleted > 0 {
			s.removeAttachmentFiles(dayRelPaths)
			if err := s.reconcilePartitionDaysOnWriter(context.WithoutCancel(ctx), []string{day}); err != nil {
				return 0, nil, err
			}
			total += dayDeleted
			affectedDays = append(affectedDays, day)
		}
	}
	return total, affectedDays, nil
}

func countAttachmentsForEvents(ctx context.Context, db *sql.DB, eventIDs []string) (int64, error) {
	var total int64
	for start := 0; start < len(eventIDs); start += deleteSQLChunkSize {
		chunk := eventIDs[start:min(start+deleteSQLChunkSize, len(eventIDs))]
		count, err := partitiondb.New(db).CountAttachments(ctx, chunk)
		if err != nil {
			return 0, err
		}
		total += count
	}
	return total, nil
}

func deleteAttachmentsForEvents(ctx context.Context, tx *sql.Tx, eventIDs []string) ([]string, int64, error) {
	var relPaths []string
	var total int64
	for start := 0; start < len(eventIDs); start += deleteSQLChunkSize {
		chunk := eventIDs[start:min(start+deleteSQLChunkSize, len(eventIDs))]
		paths, err := partitiondb.New(tx).AttachmentPaths(ctx, chunk)
		if err != nil {
			return nil, 0, err
		}
		for _, relPath := range paths {
			if relPath != "" {
				relPaths = append(relPaths, relPath)
			}
		}
		affected, err := partitiondb.New(tx).DeleteAttachments(ctx, chunk)
		if err != nil {
			return nil, 0, err
		}

		total += affected
	}
	return relPaths, total, nil
}

func deleteEventsByID(ctx context.Context, tx *sql.Tx, eventIDs []string) error {
	for start := 0; start < len(eventIDs); start += deleteSQLChunkSize {
		chunk := eventIDs[start:min(start+deleteSQLChunkSize, len(eventIDs))]
		if err := partitiondb.New(tx).DeleteEvents(ctx, chunk); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) removeAttachmentFiles(relPaths []string) {
	if len(relPaths) == 0 {
		return
	}
	attachmentsRoot := filepath.Clean(filepath.Join(s.cfg.DataDir, "attachments"))
	prefix := attachmentsRoot + string(filepath.Separator)
	for _, relPath := range relPaths {
		fullPath := filepath.Clean(filepath.Join(s.cfg.DataDir, filepath.FromSlash(relPath)))
		if !strings.HasPrefix(fullPath, prefix) {
			continue
		}
		_ = os.Remove(fullPath)
		parentDir := filepath.Dir(fullPath)
		if strings.HasPrefix(filepath.Dir(parentDir), prefix) {
			_ = os.Remove(parentDir)
		}
	}
}

type latestFieldValue struct {
	set     bool
	tsNS    int64
	eventID string
	value   string
}

func (f *latestFieldValue) observe(tsNS int64, eventID, value string) {
	if value == "" {
		return
	}
	if !f.set || tsNS > f.tsNS || (tsNS == f.tsNS && eventID > f.eventID) {
		f.set = true
		f.tsNS = tsNS
		f.eventID = eventID
		f.value = value
	}
}

type groupSummary struct {
	count       int64
	firstSeenNS int64
	lastSeenNS  int64
	lastEventID string
	level       latestFieldValue
	title       latestFieldValue
	service     latestFieldValue
	lastRelease latestFieldValue
	lastEnv     latestFieldValue
}

func (s *Store) reconcileIssueGroups(
	ctx context.Context,
	projectID string,
	groupSet map[string]struct{},
	allDays []string,
	dryRun bool,
	excludedEventIDs map[string]struct{},
) (int, int, error) {
	if len(groupSet) == 0 {
		return 0, 0, nil
	}

	groupIDs := make([]string, 0, len(groupSet))
	for groupID := range groupSet {
		groupIDs = append(groupIDs, groupID)
	}
	slices.Sort(groupIDs)

	summaries := make(map[string]*groupSummary, len(groupIDs))
	for _, day := range allDays {
		if ctx.Err() != nil {
			return 0, 0, ctx.Err()
		}
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			for start := 0; start < len(groupIDs); start += deleteSQLChunkSize {
				chunk := groupIDs[start:min(start+deleteSQLChunkSize, len(groupIDs))]
				rows, err := queryRows(ctx, db, sq.Select("event_id, group_id, ts_ns, level, title, service, release, environment").
					From("events").
					Where(sq.Eq{"project_id": projectID, "group_id": chunk}))
				if err != nil {
					return err
				}
				for rows.Next() {
					var (
						eventID, groupID, level, title, service, rel, env string
						tsNS                                              int64
					)
					if scanErr := rows.Scan(&eventID, &groupID, &tsNS, &level, &title, &service, &rel, &env); scanErr != nil {
						_ = rows.Close()
						return scanErr
					}
					if _, excluded := excludedEventIDs[eventID]; excluded {
						continue
					}
					sum, exists := summaries[groupID]
					if !exists {
						sum = &groupSummary{
							count:       1,
							firstSeenNS: tsNS,
							lastSeenNS:  tsNS,
							lastEventID: eventID,
						}
						summaries[groupID] = sum
					} else {
						sum.count++
						if tsNS < sum.firstSeenNS {
							sum.firstSeenNS = tsNS
						}
						if tsNS > sum.lastSeenNS || (tsNS == sum.lastSeenNS && eventID > sum.lastEventID) {
							sum.lastSeenNS = tsNS
							sum.lastEventID = eventID
						}
					}
					sum.level.observe(tsNS, eventID, level)
					sum.title.observe(tsNS, eventID, title)
					sum.service.observe(tsNS, eventID, service)
					sum.lastRelease.observe(tsNS, eventID, rel)
					sum.lastEnv.observe(tsNS, eventID, env)
				}
				if err := rows.Err(); err != nil {
					_ = rows.Close()
					return err
				}
				_ = rows.Close()
			}
			return nil
		})
		if partErr != nil {
			return 0, 0, fmt.Errorf("reconcile issue groups in partition %q: %w", day, partErr)
		}
	}

	var deletedCount, updatedCount int
	if dryRun {
		for _, groupID := range groupIDs {
			if _, ok := summaries[groupID]; !ok {
				deletedCount++
			} else {
				updatedCount++
			}
		}
		return deletedCount, updatedCount, nil
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	for _, groupID := range groupIDs {
		sum, exists := summaries[groupID]
		if !exists {
			if _, err := metadb.New(tx).DeleteIssueLinks(ctx, groupID); err != nil {
				return 0, 0, err
			}
			res, err := metadb.New(tx).DeleteIssueGroup(ctx, metadb.DeleteIssueGroupParams{
				GroupID:   groupID,
				ProjectID: projectID,
			})
			if err != nil {
				return 0, 0, err
			}
			if affected, affErr := res.RowsAffected(); affErr == nil && affected > 0 {
				deletedCount++
			}
			continue
		}
		res, err := metadb.New(tx).RefreshIssueGroup(ctx, metadb.RefreshIssueGroupParams{
			Level:       sum.level.value,
			Title:       sum.title.value,
			Service:     sum.service.value,
			EventCount:  sum.count,
			FirstSeenNs: sum.firstSeenNS,
			LastSeenNs:  sum.lastSeenNS,
			LastEventID: sum.lastEventID,
			LastRelease: sum.lastRelease.value,
			LastEnv:     sum.lastEnv.value,
			GroupID:     groupID,
			ProjectID:   projectID,
		})
		if err != nil {
			return 0, 0, err
		}
		if affected, affErr := res.RowsAffected(); affErr == nil && affected > 0 {
			updatedCount++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return deletedCount, updatedCount, nil
}

func (s *Store) deleteIssueGroupRow(ctx context.Context, groupID, projectID string) error {
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := metadb.New(tx).DeleteIssueLinks(ctx, groupID); err != nil {
		return err
	}
	if _, err := metadb.New(tx).DeleteIssueGroup(ctx, metadb.DeleteIssueGroupParams{
		GroupID:   groupID,
		ProjectID: projectID,
	}); err != nil {
		return err
	}
	return tx.Commit()
}
