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

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

const deleteSQLChunkSize = 500

// DeleteMetrics deletes metric buckets matching filter within a single project,
// rebuilds any partially-affected 1-minute rollups from surviving 10-second
// buckets, and prunes matched series from metric_series (and in-memory caches)
// when they have zero remaining points across all partitions.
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
	for _, meta := range matchedMeta {
		matchedIDs = append(matchedIDs, meta.id)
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
				var affected1m int64
				day1m, affected1m, countErr = countDeleted1mRollupsInRange(ctx, db, matchedIDs, hasFrom, fromSec, hasTo, toSec)
				dayTouched = day10s > 0 || affected1m > 0
				return countErr
			})
			if partErr != nil {
				return nil, fmt.Errorf("count metrics in partition %q: %w", day, partErr)
			}
			if dayTouched {
				result.PartitionsAffected++
				result.Buckets10sDeleted += day10s
				result.Buckets1mDeleted += day1m
			}
		}

		surviving, err := s.findSeriesWithSurvivingPoints(ctx, allDays, matchedIDs, hasFrom, fromSec, hasTo, toSec, true)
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

	sealedDays := s.sealedDaysSet(ctx)
	var touchedDays []string
	for _, day := range targetDays {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var day10s, day1m int64
		var dayTouched bool
		partErr := s.withExistingWritePartition(ctx, day, sealedDays[day], func(db *sql.DB) error {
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
			touchedDays = append(touchedDays, day)
			result.PartitionsAffected++
			result.Buckets10sDeleted += day10s
			result.Buckets1mDeleted += day1m
		}
	}

	surviving, err := s.findSeriesWithSurvivingPoints(ctx, allDays, matchedIDs, false, 0, false, 0, false)
	if err != nil {
		return nil, err
	}
	toPrune := make([]int64, 0, len(matchedIDs))
	for _, id := range matchedIDs {
		if !surviving[id] {
			toPrune = append(toPrune, id)
		}
	}
	if len(toPrune) > 0 {
		if err := s.pruneSeriesMetadata(ctx, toPrune, allDays, sealedDays); err != nil {
			return nil, err
		}
		result.SeriesPruned = len(toPrune)
	}
	if len(touchedDays) > 0 {
		if err := s.reconcilePartitionDaysOnWriter(ctx, touchedDays); err != nil {
			return nil, err
		}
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

	whereClause, args := buildTelemetryDeleteWhere(projectID, environment, release, service, filter.From, filter.To)
	result := &model.LogDeleteResult{
		DryRun:    filter.DryRun,
		ProjectID: projectID,
	}

	if filter.DryRun {
		querySQL := "SELECT COUNT(*) FROM logs WHERE " + whereClause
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

	sealedDays := s.sealedDaysSet(ctx)
	deleteSQL := "DELETE FROM logs WHERE " + whereClause
	var touchedDays []string
	for _, day := range days {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var deleted int64
		partErr := s.withExistingWritePartition(ctx, day, sealedDays[day], func(db *sql.DB) error {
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
			touchedDays = append(touchedDays, day)
			result.PartitionsAffected++
			result.LogsDeleted += deleted
		}
	}
	if len(touchedDays) > 0 {
		if err := s.reconcilePartitionDaysOnWriter(ctx, touchedDays); err != nil {
			return nil, err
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

	whereClause, args := buildTelemetryDeleteWhere(projectID, environment, release, service, filter.From, filter.To)
	result := &model.EventDeleteResult{
		DryRun:    filter.DryRun,
		ProjectID: projectID,
	}

	affectedGroups := make(map[string]struct{})
	affectedPartitions := make(map[string]struct{})
	var allEventIDs []string

	if filter.DryRun {
		deletedEventIDs := make(map[string]struct{})
		selectSQL := "SELECT event_id, group_id FROM events WHERE " + whereClause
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

	sealedDays := s.sealedDaysSet(ctx)
	selectSQL := "SELECT event_id, group_id FROM events WHERE " + whereClause
	for _, day := range targetDays {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var dayEvents []string
		partErr := s.withExistingWritePartition(ctx, day, sealedDays[day], func(db *sql.DB) error {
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
			affectedPartitions[day] = struct{}{}
			allEventIDs = append(allEventIDs, dayEvents...)
			result.EventsDeleted += int64(len(dayEvents))
		}
	}

	if len(allEventIDs) > 0 {
		attCount, attDays, attErr := s.deleteAttachmentsAcrossPartitions(ctx, allDays, sealedDays, allEventIDs)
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
	if len(affectedPartitions) > 0 {
		reconcileDays := make([]string, 0, len(affectedPartitions))
		for day := range affectedPartitions {
			reconcileDays = append(reconcileDays, day)
		}
		if err := s.reconcilePartitionDaysOnWriter(ctx, reconcileDays); err != nil {
			return nil, err
		}
	}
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

	whereClause, args := buildTelemetryDeleteWhere(projectID, environment, release, service, filter.From, filter.To)
	result := &model.TraceDeleteResult{
		DryRun:    filter.DryRun,
		ProjectID: projectID,
	}

	if filter.DryRun {
		querySQL := "SELECT COUNT(*) FROM transactions WHERE " + whereClause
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

	sealedDays := s.sealedDaysSet(ctx)
	deleteSQL := "DELETE FROM transactions WHERE " + whereClause
	var touchedDays []string
	for _, day := range days {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var deleted int64
		partErr := s.withExistingWritePartition(ctx, day, sealedDays[day], func(db *sql.DB) error {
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
			touchedDays = append(touchedDays, day)
			result.PartitionsAffected++
			result.TransactionsDeleted += deleted
		}
	}
	if len(touchedDays) > 0 {
		if err := s.reconcilePartitionDaysOnWriter(ctx, touchedDays); err != nil {
			return nil, err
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
	var issueProjectID string
	err := s.metaReadDB.QueryRowContext(ctx, `SELECT project_id FROM issue_groups WHERE group_id = ?`, groupID).Scan(&issueProjectID)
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
				rows, queryErr := db.QueryContext(ctx, `SELECT event_id FROM events WHERE group_id = ? AND project_id = ?`, groupID, issueProjectID)
				if queryErr != nil {
					return queryErr
				}
				defer func() { _ = rows.Close() }()
				for rows.Next() {
					var eventID string
					if scanErr := rows.Scan(&eventID); scanErr != nil {
						return scanErr
					}
					dayEvents = append(dayEvents, eventID)
				}
				return rows.Err()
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

	sealedDays := s.sealedDaysSet(ctx)
	for _, day := range allDays {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var dayEvents []string
		partErr := s.withExistingWritePartition(ctx, day, sealedDays[day], func(db *sql.DB) error {
			tx, txErr := db.BeginTx(ctx, nil)
			if txErr != nil {
				return txErr
			}
			defer func() { _ = tx.Rollback() }()

			rows, queryErr := tx.QueryContext(ctx, `SELECT event_id FROM events WHERE group_id = ? AND project_id = ?`, groupID, issueProjectID)
			if queryErr != nil {
				return queryErr
			}
			for rows.Next() {
				var eventID string
				if scanErr := rows.Scan(&eventID); scanErr != nil {
					_ = rows.Close()
					return scanErr
				}
				dayEvents = append(dayEvents, eventID)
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
			return nil, fmt.Errorf("delete issue events in partition %q: %w", day, partErr)
		}
		if len(dayEvents) > 0 {
			affectedPartitions[day] = struct{}{}
			allEventIDs = append(allEventIDs, dayEvents...)
			result.EventsDeleted += int64(len(dayEvents))
		}
	}

	if len(allEventIDs) > 0 {
		attCount, attDays, attErr := s.deleteAttachmentsAcrossPartitions(ctx, allDays, sealedDays, allEventIDs)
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
	if len(affectedPartitions) > 0 {
		reconcileDays := make([]string, 0, len(affectedPartitions))
		for day := range affectedPartitions {
			reconcileDays = append(reconcileDays, day)
		}
		if err := s.reconcilePartitionDaysOnWriter(ctx, reconcileDays); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (s *Store) sealedDaysSet(ctx context.Context) map[string]bool {
	manifest := s.loadArchiveManifest(ctx)
	sealed := make(map[string]bool, len(manifest))
	for day, status := range manifest {
		if status.sealed {
			sealed[day] = true
		}
	}
	return sealed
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
	if _, err := db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`); err != nil {
		return fmt.Errorf("checkpoint sealed partition %q: %w", day, err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA journal_mode = DELETE;`); err != nil {
		return fmt.Errorf("restore journal_mode for sealed partition %q: %w", day, err)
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
	_, err := tx.ExecContext(ctx, `
		CREATE TRIGGER IF NOT EXISTS logs_ad AFTER DELETE ON logs BEGIN
			INSERT INTO logs_fts(logs_fts, rowid, body, attrs_json) VALUES('delete', old.id, old.body, old.attrs_json);
		END;
	`)
	return err
}

func buildTelemetryDeleteWhere(projectID, environment, release, service string, from, to time.Time) (string, []any) {
	clauses := []string{"project_id = ?"}
	args := []any{projectID}

	if environment != "" {
		clauses = append(clauses, "environment = ?")
		args = append(args, environment)
	}
	if release != "" {
		clauses = append(clauses, "release = ?")
		args = append(args, release)
	}
	if service != "" {
		clauses = append(clauses, "service = ?")
		args = append(args, service)
	}
	if !from.IsZero() {
		clauses = append(clauses, "ts_ns >= ?")
		args = append(args, from.UTC().UnixNano())
	}
	if !to.IsZero() {
		clauses = append(clauses, "ts_ns <= ?")
		args = append(args, to.UTC().UnixNano())
	}
	return strings.Join(clauses, " AND "), args
}

func floorMinuteSec(ts int64) int64 {
	if ts >= 0 {
		return (ts / 60) * 60
	}
	return ((ts - 59) / 60) * 60
}

func metricBucketTimeClauses(hasFrom bool, fromSec int64, hasTo bool, toSec int64) (string, []any) {
	var clauses []string
	var args []any
	if hasFrom {
		clauses = append(clauses, "bucket_ts >= ?")
		args = append(args, fromSec)
	}
	if hasTo {
		clauses = append(clauses, "bucket_ts <= ?")
		args = append(args, toSec)
	}
	if len(clauses) == 0 {
		return "", nil
	}
	return " AND " + strings.Join(clauses, " AND "), args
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
	timeSQL, timeArgs := metricBucketTimeClauses(hasFrom, fromSec, hasTo, toSec)
	var total int64
	for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
		chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
		placeholders := sqlPlaceholders(len(chunk))
		args := make([]any, 0, len(chunk)+len(timeArgs))
		for _, id := range chunk {
			args = append(args, id)
		}
		args = append(args, timeArgs...)

		var count int64
		querySQL := "SELECT COUNT(*) FROM " + table + " WHERE series_id IN (" + placeholders + ")" + timeSQL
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
	timeSQL, timeArgs := metricBucketTimeClauses(hasFrom, fromSec, hasTo, toSec)
	var total int64
	for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
		chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
		placeholders := sqlPlaceholders(len(chunk))
		args := make([]any, 0, len(chunk)+len(timeArgs))
		for _, id := range chunk {
			args = append(args, id)
		}
		args = append(args, timeArgs...)

		deleteSQL := "DELETE FROM " + table + " WHERE series_id IN (" + placeholders + ")" + timeSQL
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
	queryer interface {
		QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	},
	seriesIDs []int64,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
) ([]rollup1mTarget, error) {
	from1m := floorMinuteSec(fromSec)
	to1m := floorMinuteSec(toSec)
	timeSQL, timeArgs := metricBucketTimeClauses(hasFrom, from1m, hasTo, to1m)

	var targets []rollup1mTarget
	for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
		chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
		placeholders := sqlPlaceholders(len(chunk))
		args := make([]any, 0, len(chunk)+len(timeArgs))
		for _, id := range chunk {
			args = append(args, id)
		}
		args = append(args, timeArgs...)

		rows, err := queryer.QueryContext(
			ctx,
			"SELECT series_id, bucket_ts FROM metric_buckets_1m WHERE series_id IN ("+placeholders+")"+timeSQL,
			args...,
		)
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
		args := []any{target.seriesID, target.bucket1m, target.bucket1m + 60}
		query := "SELECT COUNT(*) FROM metric_buckets_10s WHERE series_id = ? AND bucket_ts >= ? AND bucket_ts < ?"
		switch {
		case hasFrom && hasTo:
			query += " AND (bucket_ts < ? OR bucket_ts > ?)"
			args = append(args, fromSec, toSec)
		case hasFrom:
			query += " AND bucket_ts < ?"
			args = append(args, fromSec)
		case hasTo:
			query += " AND bucket_ts > ?"
			args = append(args, toSec)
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
		rows, err := tx.QueryContext(ctx, `
			SELECT bucket_ts, count, sum, min, max, last, sketch
			FROM metric_buckets_10s
			WHERE series_id = ? AND bucket_ts >= ? AND bucket_ts < ?
			ORDER BY bucket_ts ASC
		`, target.seriesID, target.bucket1m, target.bucket1m+60)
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
			res, delErr := tx.ExecContext(ctx, `DELETE FROM metric_buckets_1m WHERE series_id = ? AND bucket_ts = ?`, target.seriesID, target.bucket1m)
			if delErr != nil {
				return 0, 0, delErr
			}
			if affected, affErr := res.RowsAffected(); affErr == nil {
				deletedCount += affected
			}
			continue
		}

		var blob any
		if merged != nil && merged.Count() > 0 {
			encoded, marshalErr := merged.MarshalBinary()
			if marshalErr != nil {
				return 0, 0, marshalErr
			}
			blob = encoded
		}
		if _, upErr := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO metric_buckets_1m (series_id, bucket_ts, count, sum, min, max, last, sketch)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, target.seriesID, target.bucket1m, totalCount, totalSum, minVal, maxVal, lastVal, blob); upErr != nil {
			return 0, 0, upErr
		}
	}
	return deletedCount, int64(len(targets)), nil
}

// findSeriesWithSurvivingPoints scans all partitions and returns the subset of
// candidateIDs that still have at least one bucket row. When excludeRange is true
// (used for dry-run), rows falling inside [fromSec, toSec] (and 1m rollups
// inside the overlapping minute span, which survive iff their 10s rows survive)
// are ignored so the result predicts which series will survive after deletion.
func (s *Store) findSeriesWithSurvivingPoints(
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
	var exclude10sSQL, exclude1mSQL string
	var exclude10sArgs, exclude1mArgs []any
	if excludeRange {
		from1m := floorMinuteSec(fromSec)
		to1m := floorMinuteSec(toSec)
		switch {
		case hasFrom && hasTo:
			exclude10sSQL = " AND (bucket_ts < ? OR bucket_ts > ?)"
			exclude10sArgs = []any{fromSec, toSec}
			exclude1mSQL = " AND (bucket_ts < ? OR bucket_ts > ?)"
			exclude1mArgs = []any{from1m, to1m}
		case hasFrom:
			exclude10sSQL = " AND bucket_ts < ?"
			exclude10sArgs = []any{fromSec}
			exclude1mSQL = " AND bucket_ts < ?"
			exclude1mArgs = []any{from1m}
		case hasTo:
			exclude10sSQL = " AND bucket_ts > ?"
			exclude10sArgs = []any{toSec}
			exclude1mSQL = " AND bucket_ts > ?"
			exclude1mArgs = []any{to1m}
		}
	}

	type tableCheck struct {
		name string
		sql  string
		args []any
	}
	checks := []tableCheck{
		{name: "metric_buckets_10s", sql: exclude10sSQL, args: exclude10sArgs},
		{name: "metric_buckets_1m", sql: exclude1mSQL, args: exclude1mArgs},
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
					placeholders := sqlPlaceholders(len(chunk))
					args := make([]any, 0, len(chunk)+len(check.args))
					for _, id := range chunk {
						args = append(args, id)
					}
					args = append(args, check.args...)

					querySQL := "SELECT DISTINCT series_id FROM " + check.name + " WHERE series_id IN (" + placeholders + ")" + check.sql
					rows, err := db.QueryContext(ctx, querySQL, args...)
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

func (s *Store) pruneSeriesMetadata(ctx context.Context, seriesIDs []int64, allDays []string, sealedDays map[string]bool) error {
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
			placeholders := sqlPlaceholders(len(chunk))
			args := make([]any, 0, len(chunk))
			for _, id := range chunk {
				args = append(args, id)
			}
			if _, execErr := tx.ExecContext(ctx, "DELETE FROM metric_series WHERE series_id IN ("+placeholders+")", args...); execErr != nil {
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

	// Remove pruned series from any sealed partition's metric_series snapshot table.
	for _, day := range allDays {
		if !sealedDays[day] {
			continue
		}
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
				placeholders := sqlPlaceholders(len(chunk))
				args := make([]any, 0, len(chunk))
				for _, id := range chunk {
					args = append(args, id)
				}
				if _, execErr := tx.ExecContext(ctx, "DELETE FROM metric_series WHERE series_id IN ("+placeholders+")", args...); execErr != nil {
					return execErr
				}
			}
			return tx.Commit()
		})
		if partErr != nil {
			return fmt.Errorf("prune metric_series snapshot in partition %q: %w", day, partErr)
		}
	}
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
	sealedDays map[string]bool,
	eventIDs []string,
) (int64, []string, error) {
	var total int64
	var affectedDays []string
	for _, day := range allDays {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		var (
			dayRelPaths []string
			dayDeleted  int64
		)
		partErr := s.withExistingWritePartition(ctx, day, sealedDays[day], func(db *sql.DB) error {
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
		placeholders := sqlPlaceholders(len(chunk))
		args := make([]any, 0, len(chunk))
		for _, id := range chunk {
			args = append(args, id)
		}
		var count int64
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM attachments WHERE event_id IN ("+placeholders+")", args...).Scan(&count); err != nil {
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
		placeholders := sqlPlaceholders(len(chunk))
		args := make([]any, 0, len(chunk))
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := tx.QueryContext(ctx, "SELECT rel_path FROM attachments WHERE event_id IN ("+placeholders+")", args...)
		if err != nil {
			return nil, 0, err
		}
		for rows.Next() {
			var relPath string
			if scanErr := rows.Scan(&relPath); scanErr != nil {
				_ = rows.Close()
				return nil, 0, scanErr
			}
			if relPath != "" {
				relPaths = append(relPaths, relPath)
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, 0, err
		}
		_ = rows.Close()

		res, err := tx.ExecContext(ctx, "DELETE FROM attachments WHERE event_id IN ("+placeholders+")", args...)
		if err != nil {
			return nil, 0, err
		}
		affected, err := res.RowsAffected()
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
		placeholders := sqlPlaceholders(len(chunk))
		args := make([]any, 0, len(chunk))
		for _, id := range chunk {
			args = append(args, id)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM events WHERE event_id IN ("+placeholders+")", args...); err != nil {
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
		if strings.HasPrefix(parentDir, prefix) {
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
				placeholders := sqlPlaceholders(len(chunk))
				args := make([]any, 0, len(chunk)+1)
				args = append(args, projectID)
				for _, id := range chunk {
					args = append(args, id)
				}
				rows, err := db.QueryContext(ctx, `
					SELECT event_id, group_id, ts_ns, level, title, service, release, environment
					FROM events
					WHERE project_id = ? AND group_id IN (`+placeholders+`)
				`, args...)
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
			if _, err := tx.ExecContext(ctx, `DELETE FROM issue_github_links WHERE group_id = ?`, groupID); err != nil {
				return 0, 0, err
			}
			res, err := tx.ExecContext(ctx, `DELETE FROM issue_groups WHERE group_id = ? AND project_id = ?`, groupID, projectID)
			if err != nil {
				return 0, 0, err
			}
			if affected, affErr := res.RowsAffected(); affErr == nil && affected > 0 {
				deletedCount++
			}
			continue
		}
		res, err := tx.ExecContext(ctx, `
			UPDATE issue_groups
			SET level = ?, title = ?, service = ?,
			    event_count = ?, first_seen_ns = ?, last_seen_ns = ?,
			    last_event_id = ?, last_release = ?, last_env = ?
			WHERE group_id = ? AND project_id = ?
		`, sum.level.value, sum.title.value, sum.service.value,
			sum.count, sum.firstSeenNS, sum.lastSeenNS,
			sum.lastEventID, sum.lastRelease.value, sum.lastEnv.value,
			groupID, projectID)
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

	if _, err := tx.ExecContext(ctx, `DELETE FROM issue_github_links WHERE group_id = ?`, groupID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM issue_groups WHERE group_id = ? AND project_id = ?`, groupID, projectID); err != nil {
		return err
	}
	return tx.Commit()
}

func sqlPlaceholders(count int) string {
	if count <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", count), ",")
}
