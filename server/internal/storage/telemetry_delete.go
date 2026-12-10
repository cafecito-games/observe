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
)

const deleteSQLChunkSize = 500

// DeleteMetrics deletes metric buckets matching filter within a single project,
// and prunes matched series from metric_series (and in-memory caches) when they
// have zero remaining points across all partitions.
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

	if err := s.Flush(ctx); err != nil {
		return nil, fmt.Errorf("flush before metric delete: %w", err)
	}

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
			partErr := s.withReadPartition(day, func(db *sql.DB) error {
				var countErr error
				day10s, countErr = countMetricBucketsInRange(ctx, db, "metric_buckets_10s", matchedIDs, hasFrom, fromSec, hasTo, toSec)
				if countErr != nil {
					return countErr
				}
				day1m, countErr = countMetricBucketsInRange(ctx, db, "metric_buckets_1m", matchedIDs, hasFrom, fromSec, hasTo, toSec)
				return countErr
			})
			if partErr != nil {
				return nil, fmt.Errorf("count metrics in partition %q: %w", day, partErr)
			}
			if day10s > 0 || day1m > 0 {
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
	for _, day := range targetDays {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var day10s, day1m int64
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
			day1m, delErr = deleteMetricBucketsInRange(ctx, tx, "metric_buckets_1m", matchedIDs, hasFrom, fromSec, hasTo, toSec)
			if delErr != nil {
				return delErr
			}
			return tx.Commit()
		})
		if partErr != nil {
			return nil, fmt.Errorf("delete metrics in partition %q: %w", day, partErr)
		}
		if day10s > 0 || day1m > 0 {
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

	if err := s.Flush(ctx); err != nil {
		return nil, fmt.Errorf("flush before log delete: %w", err)
	}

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
			result.PartitionsAffected++
			result.LogsDeleted += deleted
		}
	}
	return result, nil
}

// DeleteEvents deletes error events and their attachments matching filter within
// a single project, and deletes or recomputes affected issue_groups in meta.db.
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

	if err := s.Flush(ctx); err != nil {
		return nil, fmt.Errorf("flush before event delete: %w", err)
	}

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
	deletedEventIDs := make(map[string]struct{})

	if filter.DryRun {
		selectSQL := "SELECT event_id, group_id FROM events WHERE " + whereClause
		for _, day := range targetDays {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var (
				dayEvents      []string
				dayAttachments int64
			)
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
				if err := rows.Err(); err != nil {
					return err
				}
				if len(dayEvents) == 0 {
					return nil
				}
				var countErr error
				dayAttachments, countErr = countAttachmentsForEvents(ctx, db, dayEvents)
				return countErr
			})
			if partErr != nil {
				return nil, fmt.Errorf("count events in partition %q: %w", day, partErr)
			}
			if len(dayEvents) > 0 {
				result.PartitionsAffected++
				result.EventsDeleted += int64(len(dayEvents))
				result.AttachmentsDeleted += dayAttachments
			}
		}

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
		var (
			dayEvents      []string
			dayRelPaths    []string
			dayAttachments int64
		)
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

			var attErr error
			dayRelPaths, dayAttachments, attErr = deleteAttachmentsForEvents(ctx, tx, dayEvents)
			if attErr != nil {
				return attErr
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
			s.removeAttachmentFiles(dayRelPaths)
			result.PartitionsAffected++
			result.EventsDeleted += int64(len(dayEvents))
			result.AttachmentsDeleted += dayAttachments
		}
	}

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

	if err := s.Flush(ctx); err != nil {
		return nil, fmt.Errorf("flush before trace delete: %w", err)
	}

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

	if err := s.Flush(ctx); err != nil {
		return nil, fmt.Errorf("flush before issue delete: %w", err)
	}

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

	if options.DryRun {
		for _, day := range allDays {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var (
				dayEvents      []string
				dayAttachments int64
			)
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
				if err := rows.Err(); err != nil {
					return err
				}
				if len(dayEvents) == 0 {
					return nil
				}
				var countErr error
				dayAttachments, countErr = countAttachmentsForEvents(ctx, db, dayEvents)
				return countErr
			})
			if partErr != nil {
				return nil, fmt.Errorf("count issue events in partition %q: %w", day, partErr)
			}
			if len(dayEvents) > 0 {
				result.PartitionsAffected++
				result.EventsDeleted += int64(len(dayEvents))
				result.AttachmentsDeleted += dayAttachments
			}
		}
		return result, nil
	}

	sealedDays := s.sealedDaysSet(ctx)
	for _, day := range allDays {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var (
			dayEvents      []string
			dayRelPaths    []string
			dayAttachments int64
		)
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
			var attErr error
			dayRelPaths, dayAttachments, attErr = deleteAttachmentsForEvents(ctx, tx, dayEvents)
			if attErr != nil {
				return attErr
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
			s.removeAttachmentFiles(dayRelPaths)
			result.PartitionsAffected++
			result.EventsDeleted += int64(len(dayEvents))
			result.AttachmentsDeleted += dayAttachments
		}
	}

	if err := s.deleteIssueGroupRow(ctx, groupID, issueProjectID); err != nil {
		return nil, err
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

// findSeriesWithSurvivingPoints scans all partitions and returns the subset of
// candidateIDs that still have at least one bucket row. When excludeRange is true
// (used for dry-run), rows falling inside [fromSec, toSec] are ignored so the
// result predicts which series will survive after deletion.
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
	// If dry-run deletes unbounded time range, no points can survive.
	if excludeRange && !hasFrom && !hasTo {
		return surviving, nil
	}

	remaining := slices.Clone(candidateIDs)
	var excludeSQL string
	var excludeArgs []any
	if excludeRange {
		switch {
		case hasFrom && hasTo:
			excludeSQL = " AND (bucket_ts < ? OR bucket_ts > ?)"
			excludeArgs = []any{fromSec, toSec}
		case hasFrom:
			excludeSQL = " AND bucket_ts < ?"
			excludeArgs = []any{fromSec}
		case hasTo:
			excludeSQL = " AND bucket_ts > ?"
			excludeArgs = []any{toSec}
		}
	}

	for _, day := range allDays {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(remaining) == 0 {
			break
		}
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			for _, table := range []string{"metric_buckets_10s", "metric_buckets_1m"} {
				for start := 0; start < len(remaining); start += deleteSQLChunkSize {
					chunk := remaining[start:min(start+deleteSQLChunkSize, len(remaining))]
					placeholders := sqlPlaceholders(len(chunk))
					args := make([]any, 0, len(chunk)+len(excludeArgs))
					for _, id := range chunk {
						args = append(args, id)
					}
					args = append(args, excludeArgs...)

					querySQL := "SELECT DISTINCT series_id FROM " + table + " WHERE series_id IN (" + placeholders + ")" + excludeSQL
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

type groupSummary struct {
	count       int64
	firstSeenNS int64
	lastSeenNS  int64
	lastEventID string
	lastRelease string
	lastEnv     string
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
					SELECT event_id, group_id, ts_ns, release, environment
					FROM events
					WHERE project_id = ? AND group_id IN (`+placeholders+`)
				`, args...)
				if err != nil {
					return err
				}
				for rows.Next() {
					var (
						eventID, groupID, rel, env string
						tsNS                       int64
					)
					if scanErr := rows.Scan(&eventID, &groupID, &tsNS, &rel, &env); scanErr != nil {
						_ = rows.Close()
						return scanErr
					}
					if _, excluded := excludedEventIDs[eventID]; excluded {
						continue
					}
					sum, exists := summaries[groupID]
					if !exists {
						summaries[groupID] = &groupSummary{
							count:       1,
							firstSeenNS: tsNS,
							lastSeenNS:  tsNS,
							lastEventID: eventID,
							lastRelease: rel,
							lastEnv:     env,
						}
						continue
					}
					sum.count++
					if tsNS < sum.firstSeenNS {
						sum.firstSeenNS = tsNS
					}
					if tsNS > sum.lastSeenNS || (tsNS == sum.lastSeenNS && eventID > sum.lastEventID) {
						sum.lastSeenNS = tsNS
						sum.lastEventID = eventID
						sum.lastRelease = rel
						sum.lastEnv = env
					}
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
			SET event_count = ?, first_seen_ns = ?, last_seen_ns = ?,
			    last_event_id = ?, last_release = ?, last_env = ?
			WHERE group_id = ? AND project_id = ?
		`, sum.count, sum.firstSeenNS, sum.lastSeenNS, sum.lastEventID, sum.lastRelease, sum.lastEnv, groupID, projectID)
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
