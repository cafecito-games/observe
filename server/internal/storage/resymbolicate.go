// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
)

// DefaultResymbolicateStatuses is the set of event symbolication statuses repaired
// when a resymbolication request does not specify an explicit subset.
var DefaultResymbolicateStatuses = []model.SymbolicationStatus{
	model.SymbolicationStatusMissingSymbols,
	model.SymbolicationStatusPartial,
	model.SymbolicationStatusFailed,
}

// IsRepairableSymbolicationStatus reports whether status is eligible for repair resymbolication.
// Already-symbolicated and not_applicable events are never repaired.
func IsRepairableSymbolicationStatus(status model.SymbolicationStatus) bool {
	switch status {
	case model.SymbolicationStatusMissingSymbols,
		model.SymbolicationStatusPartial,
		model.SymbolicationStatusFailed:
		return true
	default:
		return false
	}
}

// ResymbolicateFilter selects stored events eligible for repair symbolication.
type ResymbolicateFilter struct {
	ProjectID string
	Release   string
	Statuses  []model.SymbolicationStatus
	DryRun    bool
}

// EventEnrichFunc re-runs symbolication and fingerprinting on an event record in place.
type EventEnrichFunc func(ctx context.Context, event *model.EventRecord)

type resymbolicateCandidate struct {
	event           model.EventRecord
	oldGroupID      string
	oldStatus       model.SymbolicationStatus
	oldResolvedJSON string
}

type resymbolicateEventUpdate struct {
	eventID      string
	groupID      string
	status       model.SymbolicationStatus
	resolvedJSON string
}

type resymbolicateGroupMove struct {
	oldGroupID string
	event      model.EventRecord
}

// ResymbolicateEvents scans stored events matching filter whose symbolication_status is
// repairable (missing_symbols, partial, or failed), re-runs enrich on each event, updates
// changed event rows in place without altering raw payloads, and reconciles issue_groups.
func (s *Store) ResymbolicateEvents(
	ctx context.Context,
	filter ResymbolicateFilter,
	enrich EventEnrichFunc,
) (model.ResymbolicateEventsResult, error) {
	result := model.ResymbolicateEventsResult{
		AbandonedGroups: []string{},
		DryRun:          filter.DryRun,
	}
	if enrich == nil {
		return result, errors.New("event enricher is required")
	}
	if s.readOnly && !filter.DryRun {
		return result, ErrReadOnly
	}

	statuses, err := normalizeRepairStatuses(filter.Statuses)
	if err != nil {
		return result, err
	}

	if !filter.DryRun {
		s.resymbolicateMu.Lock()
		defer s.resymbolicateMu.Unlock()
	}

	if !s.readOnly {
		if flushErr := s.Flush(ctx); flushErr != nil {
			return result, fmt.Errorf("flush pending writes before resymbolicate: %w", flushErr)
		}
	}

	projectID := s.resolveProjectID(filter.ProjectID)
	release := strings.TrimSpace(filter.Release)

	days, err := s.listPartitionDays()
	if err != nil {
		return result, err
	}

	var groupMoves []resymbolicateGroupMove

	for _, day := range days {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return result, ctxErr
		}

		candidates, loadErr := s.loadResymbolicateCandidates(ctx, day, projectID, release, statuses)
		if loadErr != nil {
			return result, loadErr
		}
		if len(candidates) == 0 {
			continue
		}

		updates := make([]resymbolicateEventUpdate, 0, len(candidates))
		for index := range candidates {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return result, ctxErr
			}

			candidate := &candidates[index]
			result.EventsScanned++

			enrich(ctx, &candidate.event)
			if candidate.event.GroupID == "" {
				candidate.event.GroupID = candidate.event.EventID
			}
			if !candidate.event.SymbolicationStatus.Valid() {
				candidate.event.SymbolicationStatus = model.SymbolicationStatusNotApplicable
			}

			newResolvedJSON, marshalErr := marshalResolvedFrames(candidate.event.ResolvedExceptions, candidate.event.ResolvedThreads)
			if marshalErr != nil {
				return result, fmt.Errorf("marshal resolved frames for event %q: %w", candidate.event.EventID, marshalErr)
			}

			statusChanged := candidate.event.SymbolicationStatus != candidate.oldStatus
			framesChanged := newResolvedJSON != candidate.oldResolvedJSON
			groupChanged := candidate.event.GroupID != candidate.oldGroupID

			if statusChanged || framesChanged {
				result.EventsResymbolicated++
			}
			if groupChanged {
				result.EventsMoved++
				groupMoves = append(groupMoves, resymbolicateGroupMove{
					oldGroupID: candidate.oldGroupID,
					event:      candidate.event,
				})
			}
			if !statusChanged && !framesChanged && !groupChanged {
				result.Unchanged++
				continue
			}

			updates = append(updates, resymbolicateEventUpdate{
				eventID:      candidate.event.EventID,
				groupID:      candidate.event.GroupID,
				status:       candidate.event.SymbolicationStatus,
				resolvedJSON: newResolvedJSON,
			})
		}

		if !filter.DryRun && len(updates) > 0 {
			if writeErr := s.applyResymbolicateUpdates(ctx, day, updates); writeErr != nil {
				return result, writeErr
			}
			if reconcileErr := s.reconcilePartitionDayWithBarrier(context.WithoutCancel(ctx), day); reconcileErr != nil {
				return result, reconcileErr
			}
		}
	}

	if len(groupMoves) > 0 {
		var (
			abandoned []string
			reconcErr error
		)
		if filter.DryRun {
			abandoned, reconcErr = s.previewAbandonedGroups(ctx, groupMoves)
		} else {
			abandoned, reconcErr = s.reconcileMovedIssueGroups(ctx, groupMoves)
		}
		if reconcErr != nil {
			return result, reconcErr
		}
		if abandoned != nil {
			result.AbandonedGroups = abandoned
		}
	}

	return result, nil
}

func normalizeRepairStatuses(requested []model.SymbolicationStatus) ([]model.SymbolicationStatus, error) {
	if len(requested) == 0 {
		return slices.Clone(DefaultResymbolicateStatuses), nil
	}
	seen := make(map[model.SymbolicationStatus]struct{}, len(requested))
	normalized := make([]model.SymbolicationStatus, 0, len(requested))
	for _, raw := range requested {
		status := model.SymbolicationStatus(strings.TrimSpace(string(raw)))
		if !IsRepairableSymbolicationStatus(status) {
			return nil, fmt.Errorf("invalid resymbolicate status %q: must be one of missing_symbols, partial, failed", raw)
		}
		if _, exists := seen[status]; exists {
			continue
		}
		seen[status] = struct{}{}
		normalized = append(normalized, status)
	}
	return normalized, nil
}

func (s *Store) loadResymbolicateCandidates(
	ctx context.Context,
	day string,
	projectID string,
	release string,
	statuses []model.SymbolicationStatus,
) ([]resymbolicateCandidate, error) {
	var candidates []resymbolicateCandidate
	err := s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
		if !handle.hasSymbolicationCols {
			return nil
		}

		placeholders := make([]string, len(statuses))
		args := make([]any, 0, len(statuses)+2)
		for index, status := range statuses {
			placeholders[index] = "?"
			args = append(args, string(status))
		}

		conditions := []string{
			"symbolication_status IN (" + strings.Join(placeholders, ", ") + ")",
		}
		if projectID != "" {
			conditions = append(conditions, "project_id = ?")
			args = append(args, projectID)
		}
		if release != "" {
			conditions = append(conditions, "release = ?")
			args = append(args, release)
		}

		querySQL := `
			SELECT event_id, group_id, ts_ns, project_id, level, service, server_id, environment, release,
			       title, exception_type, exception_value, trace_id, tags_json, payload_zstd,
			       symbolication_status, resolved_frames_json
			FROM events
			WHERE ` + strings.Join(conditions, " AND ") + `
			ORDER BY ts_ns ASC, event_id ASC
		`

		rows, queryErr := handle.db.QueryContext(ctx, querySQL, args...)
		if queryErr != nil {
			return fmt.Errorf("query resymbolicate candidates in %q: %w", day, queryErr)
		}
		defer func() { _ = rows.Close() }()

		for rows.Next() {
			var (
				ev                 model.EventRecord
				tsNS               int64
				tagsJSON           string
				payloadZstd        []byte
				symStatus          string
				resolvedFramesJSON string
			)
			if scanErr := rows.Scan(
				&ev.EventID, &ev.GroupID, &tsNS, &ev.ProjectID, &ev.Level,
				&ev.Service, &ev.ServerID, &ev.Environment, &ev.Release,
				&ev.Title, &ev.ExceptionType, &ev.ExceptionValue, &ev.TraceID, &tagsJSON, &payloadZstd,
				&symStatus, &resolvedFramesJSON,
			); scanErr != nil {
				return fmt.Errorf("scan resymbolicate candidate in %q: %w", day, scanErr)
			}
			ev.Timestamp = time.Unix(0, tsNS).UTC()
			ev.SymbolicationStatus = model.SymbolicationStatus(symStatus)
			if tagsJSON != "" && tagsJSON != "{}" {
				var tags map[string]string
				if unmarshalErr := json.Unmarshal([]byte(tagsJSON), &tags); unmarshalErr == nil {
					ev.Tags = tags
				}
			}
			if len(payloadZstd) > 0 {
				raw, decompErr := decompressPayload(payloadZstd)
				if decompErr != nil {
					return fmt.Errorf("decompress event %q payload: %w", ev.EventID, decompErr)
				}
				ev.RawPayload = json.RawMessage(raw)
			}

			candidates = append(candidates, resymbolicateCandidate{
				event:           ev,
				oldGroupID:      ev.GroupID,
				oldStatus:       ev.SymbolicationStatus,
				oldResolvedJSON: resolvedFramesJSON,
			})
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return candidates, nil
}

func (s *Store) applyResymbolicateUpdates(ctx context.Context, day string, updates []resymbolicateEventUpdate) error {
	db, err := s.getOrOpenWritePartition(day)
	if err != nil {
		return fmt.Errorf("open partition %q for resymbolicate: %w", day, err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin resymbolicate tx for %q: %w", day, err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		UPDATE events
		SET symbolication_status = ?, resolved_frames_json = ?, group_id = ?
		WHERE event_id = ?
	`)
	if err != nil {
		return fmt.Errorf("prepare resymbolicate update for %q: %w", day, err)
	}
	defer func() { _ = stmt.Close() }()

	for _, update := range updates {
		if _, execErr := stmt.ExecContext(
			ctx,
			string(update.status),
			update.resolvedJSON,
			update.groupID,
			update.eventID,
		); execErr != nil {
			return fmt.Errorf("update resymbolicated event %q: %w", update.eventID, execErr)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit resymbolicate tx for %q: %w", day, err)
	}
	return nil
}

func (s *Store) previewAbandonedGroups(ctx context.Context, moves []resymbolicateGroupMove) ([]string, error) {
	if s.metaReadDB == nil || len(moves) == 0 {
		return []string{}, nil
	}

	deltaByGroup := make(map[string]int64)
	sourceGroups := make(map[string]struct{})
	for _, move := range moves {
		sourceGroups[move.oldGroupID] = struct{}{}
		deltaByGroup[move.oldGroupID]--
		deltaByGroup[move.event.GroupID]++
	}

	abandoned := make([]string, 0)
	for groupID := range sourceGroups {
		var currentCount int64
		err := s.metaReadDB.QueryRowContext(
			ctx,
			`SELECT event_count FROM issue_groups WHERE group_id = ?`,
			groupID,
		).Scan(&currentCount)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("query issue_group %q count: %w", groupID, err)
		}
		if currentCount+deltaByGroup[groupID] <= 0 {
			abandoned = append(abandoned, groupID)
		}
	}
	slices.Sort(abandoned)
	return abandoned, nil
}

func (s *Store) reconcileMovedIssueGroups(ctx context.Context, moves []resymbolicateGroupMove) ([]string, error) {
	if len(moves) == 0 {
		return []string{}, nil
	}

	movedOut := make(map[string]int64)
	for _, move := range moves {
		movedOut[move.oldGroupID]++
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin resymbolicate issue_groups tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for oldGroupID, outCount := range movedOut {
		var currentCount int64
		scanErr := tx.QueryRowContext(
			ctx,
			`SELECT event_count FROM issue_groups WHERE group_id = ?`,
			oldGroupID,
		).Scan(&currentCount)
		if errors.Is(scanErr, sql.ErrNoRows) {
			continue
		}
		if scanErr != nil {
			return nil, fmt.Errorf("select issue_group %q for decrement: %w", oldGroupID, scanErr)
		}

		nextCount := max(currentCount-outCount, 0)
		if _, execErr := tx.ExecContext(
			ctx,
			`UPDATE issue_groups SET event_count = ? WHERE group_id = ?`,
			nextCount, oldGroupID,
		); execErr != nil {
			return nil, fmt.Errorf("decrement issue_group %q: %w", oldGroupID, execErr)
		}
	}

	selectStmt, err := tx.PrepareContext(ctx, `
		SELECT status, first_seen_ns, last_seen_ns, event_count, last_event_id, last_release, last_env, level, title, culprit, service
		FROM issue_groups WHERE group_id = ?
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = selectStmt.Close() }()

	insertStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO issue_groups (
			group_id, project_id, status, level, title, culprit, service,
			first_seen_ns, last_seen_ns, event_count, last_event_id, last_release, last_env
		) VALUES (?, ?, 'unresolved', ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = insertStmt.Close() }()

	updateStmt, err := tx.PrepareContext(ctx, `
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
		return nil, err
	}
	defer func() { _ = updateStmt.Close() }()

	for _, move := range moves {
		ev := move.event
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
		scanErr := selectStmt.QueryRowContext(ctx, ev.GroupID).Scan(
			&status, &firstSeenNS, &lastSeenNS, &eventCount, &lastEventID,
			&lastRelease, &lastEnv, &level, &title, &culprit, &service,
		)
		if errors.Is(scanErr, sql.ErrNoRows) {
			if _, execErr := insertStmt.ExecContext(
				ctx,
				ev.GroupID, ev.ProjectID, ev.Level, ev.Title, ev.Culprit, ev.Service,
				tsNS, tsNS, ev.EventID, ev.Release, ev.Environment,
			); execErr != nil {
				return nil, fmt.Errorf("insert issue_group %q: %w", ev.GroupID, execErr)
			}
			continue
		}
		if scanErr != nil {
			return nil, fmt.Errorf("select issue_group %q: %w", ev.GroupID, scanErr)
		}

		eventCount++
		if tsNS < firstSeenNS {
			firstSeenNS = tsNS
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

		if _, execErr := updateStmt.ExecContext(
			ctx,
			status, level, title, culprit, service,
			firstSeenNS, lastSeenNS, eventCount, lastEventID, lastRelease, lastEnv,
			ev.GroupID,
		); execErr != nil {
			return nil, fmt.Errorf("update issue_group %q: %w", ev.GroupID, execErr)
		}
	}

	abandoned := make([]string, 0)
	for oldGroupID := range movedOut {
		var finalCount int64
		scanErr := tx.QueryRowContext(
			ctx,
			`SELECT event_count FROM issue_groups WHERE group_id = ?`,
			oldGroupID,
		).Scan(&finalCount)
		if errors.Is(scanErr, sql.ErrNoRows) {
			continue
		}
		if scanErr != nil {
			return nil, fmt.Errorf("verify final event_count for issue_group %q: %w", oldGroupID, scanErr)
		}
		if finalCount == 0 {
			abandoned = append(abandoned, oldGroupID)
		}
	}
	slices.Sort(abandoned)

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit resymbolicate issue_groups tx: %w", err)
	}
	return abandoned, nil
}
