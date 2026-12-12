// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	defaultLogLimit         = 100
	maxLogLimit             = 5000
	defaultIssueLimit       = 100
	defaultIssueEventLimit  = 20
	defaultFeedbackLimit    = 100
	defaultTransactionLimit = 100
)

// Stats returns Observe self-observability counters, queue depth, series count, and disk usage.
func (s *Store) Stats(ctx context.Context) (*model.ServerStats, error) {
	s.seriesMu.RLock()
	seriesCount := s.totalSeriesCnt
	s.seriesMu.RUnlock()

	s.discardMu.Lock()
	sdkDiscardedEvents := s.sdkDiscardedEvents.Load()
	var sdkDiscards []model.SDKDiscardCount
	if len(s.sdkDiscards) > 0 {
		sdkDiscards = make([]model.SDKDiscardCount, 0, len(s.sdkDiscards))
		for key, quantity := range s.sdkDiscards {
			sdkDiscards = append(sdkDiscards, model.SDKDiscardCount{
				ProjectID: key.projectID,
				Reason:    key.reason,
				Category:  key.category,
				Quantity:  quantity,
			})
		}
	}
	s.discardMu.Unlock()
	slices.SortFunc(sdkDiscards, func(a, b model.SDKDiscardCount) int {
		if cmp := strings.Compare(a.ProjectID, b.ProjectID); cmp != 0 {
			return cmp
		}
		if cmp := strings.Compare(a.Reason, b.Reason); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Category, b.Category)
	})

	stats := &model.ServerStats{
		UptimeSeconds:      int64(time.Since(s.startedAt).Seconds()),
		EnvelopesAccepted:  s.envelopesAccepted.Load(),
		EnvelopesRejected:  s.envelopesRejected.Load(),
		MetricsIngested:    s.metricsIngested.Load(),
		LogsIngested:       s.logsIngested.Load(),
		EventsIngested:     s.eventsIngested.Load(),
		AttachmentsStored:  s.attachmentsStored.Load(),
		FeedbackIngested:   s.feedbackIngested.Load(),
		TransactionsStored: s.transactionsStored.Load(),
		SessionsIngested:   s.sessionsIngested.Load(),
		SDKDiscardedEvents: sdkDiscardedEvents,
		SDKDiscards:        sdkDiscards,
		UnknownItems:       s.unknownItems.Load(),
		DroppedOnBackpress: s.droppedOnBackpress.Load(),
		QueueDepth:         len(s.ingestCh),
		IngestQueuedBytes:  s.ingestGate.queuedBytes(),
		SeriesCount:        seriesCount,
		Partitions:         []model.PartitionInfo{},
	}

	if s.archiveMode {
		totalBytes, partitions, err := s.measureDiskUsage(true, nil)
		if err != nil {
			return nil, err
		}
		stats.TotalDiskBytes = totalBytes
		stats.Partitions = partitions
		return stats, nil
	}

	manifest := s.loadArchiveManifest(ctx)
	totalBytes, partitions, err := s.measureDiskUsage(true, manifest)
	if err != nil {
		return nil, err
	}
	stats.TotalDiskBytes = totalBytes
	stats.Partitions = partitions
	return stats, nil
}

// DiskUsageBytes returns the total bytes currently occupied by the store's
// metadata database, daily partitions (including active write-ahead logs), and
// attachments directory, using the same accounting as Stats.TotalDiskBytes.
func (s *Store) DiskUsageBytes() (int64, error) {
	totalBytes, _, err := s.measureDiskUsage(false, nil)
	return totalBytes, err
}

func (s *Store) measureDiskUsage(includePartitions bool, manifest map[string]manifestStatus) (int64, []model.PartitionInfo, error) {
	if s.archiveMode {
		var sizeBytes int64
		if info, err := os.Stat(s.archivePath); err == nil {
			sizeBytes = info.Size()
		}
		if !includePartitions {
			return sizeBytes, nil, nil
		}
		return sizeBytes, []model.PartitionInfo{{
			Day:       s.archiveDay,
			Path:      s.archivePath,
			SizeBytes: sizeBytes,
			Sealed:    true,
			Archived:  true,
		}}, nil
	}

	days, err := s.listPartitionDays()
	if err != nil {
		return 0, nil, err
	}

	var totalBytes int64
	metaPath := filepath.Join(s.cfg.DataDir, "meta.db")
	if info, statErr := os.Stat(metaPath); statErr == nil {
		totalBytes += info.Size()
	}
	if info, statErr := os.Stat(metaPath + "-wal"); statErr == nil {
		totalBytes += info.Size()
	}
	totalBytes += dirSizeBytes(filepath.Join(s.cfg.DataDir, "attachments"))

	var partitions []model.PartitionInfo
	if includePartitions {
		partitions = make([]model.PartitionInfo, 0, len(days))
	}
	for _, day := range days {
		partPath := s.partitionPath(day)
		var size int64
		if info, statErr := os.Stat(partPath); statErr == nil {
			size += info.Size()
		}
		if info, statErr := os.Stat(partPath + "-wal"); statErr == nil {
			size += info.Size()
		}
		totalBytes += size

		if includePartitions {
			entry := manifest[day]
			partitions = append(partitions, model.PartitionInfo{
				Day:       day,
				Path:      partPath,
				SizeBytes: size,
				Sealed:    entry.sealed,
				Archived:  entry.archived,
			})
		}
	}
	return totalBytes, partitions, nil
}

type manifestStatus struct {
	sealed              bool
	archived            bool
	partitionUploaded   bool
	attachmentsUploaded bool
}

func (s *Store) loadArchiveManifest(ctx context.Context) map[string]manifestStatus {
	result := make(map[string]manifestStatus)
	if s.metaReadDB == nil {
		return result
	}
	rows, err := s.metaReadDB.QueryContext(ctx, `SELECT day, sealed_at, partition_uploaded, attachments_uploaded FROM archive_manifest`)
	if err != nil {
		return result
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			day          string
			sealedAt     int64
			partUploaded int
			attUploaded  int
		)
		if scanErr := rows.Scan(&day, &sealedAt, &partUploaded, &attUploaded); scanErr == nil {
			result[day] = manifestStatus{
				sealed:              sealedAt > 0,
				archived:            partUploaded != 0,
				partitionUploaded:   partUploaded != 0,
				attachmentsUploaded: attUploaded != 0,
			}
		}
	}
	return result
}

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if info, infoErr := entry.Info(); infoErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// QueryLogs searches structured logs across daily partitions using FTS5, canonical predicates, and cursor pagination.
func (s *Store) QueryLogs(ctx context.Context, query model.LogQuery) (*model.LogPage, error) {
	limit := query.Limit
	if limit <= 0 {
		limit = defaultLogLimit
	}
	if limit > maxLogLimit {
		limit = maxLogLimit
	}

	filter, err := s.buildLogFilterFromLogQuery(query)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	days, err := s.partitionDaysInRange(query.From, query.To)
	if err != nil {
		return nil, err
	}

	page := &model.LogPage{
		Logs: []model.LogRecord{},
	}
	if len(days) == 0 {
		return page, nil
	}

	need := limit + 1
	collected := make([]model.LogRecord, 0, min(need, 256))

	for _, day := range days {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(collected) >= need {
			break
		}
		remaining := need - len(collected)
		dayLogs, queryErr := s.queryLogsInPartition(ctx, day, filter, remaining)
		if queryErr != nil {
			if errors.Is(queryErr, context.Canceled) || errors.Is(queryErr, context.DeadlineExceeded) {
				return nil, queryErr
			}
			return nil, fmt.Errorf("query logs partition %q: %w", day, queryErr)
		}
		collected = append(collected, dayLogs...)
	}

	if len(collected) > limit {
		page.HasMore = true
		collected = collected[:limit]
		page.NextCursor = collected[len(collected)-1].Timestamp.UTC().UnixNano()
	}
	page.Logs = collected
	return page, nil
}

func (s *Store) queryLogsInPartition(ctx context.Context, day string, filter logFilterSpec, limit int) ([]model.LogRecord, error) {
	var results []model.LogRecord
	strictAttrs := filter.requiresAttributes()
	err := s.withReadPartition(day, func(db *sql.DB) error {
		rows, qErr := queryLogsWithFTSFallback(ctx, filter.search, func(ftsSearch string) (*sql.Rows, error) {
			return runLogQuery(ctx, db, filter, ftsSearch, limit)
		})
		if qErr != nil {
			return qErr
		}
		defer func() { _ = rows.Close() }()

		scanned := 0
		for rows.Next() {
			scanned++
			if scanned%queryCancellationCheckRows == 0 {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
			}
			rec, scanErr := scanLogRecordWithAttrsMode(rows, strictAttrs)
			if scanErr != nil {
				return scanErr
			}
			if !filter.predicates.MatchRecord(rec) {
				continue
			}
			results = append(results, rec)
			if len(results) >= limit {
				break
			}
		}
		return rows.Err()
	})
	return results, err
}

func runLogQuery(ctx context.Context, db *sql.DB, filter logFilterSpec, ftsSearch string, limit int) (*sql.Rows, error) {
	fromClause, whereClause, args := buildLogFilterSQL(filter, ftsSearch)
	querySQL := `SELECT l.id, l.ts_ns, l.project_id, l.level, l.severity, l.service, l.server_id, l.environment, l.release, l.trace_id, l.span_id, l.body, l.attrs_json ` + fromClause + whereClause + ` ORDER BY l.ts_ns DESC, l.id DESC`
	// When any predicate requires Go post-filtering, scan beyond limit so we don't truncate early.
	if !filter.requiresGoPostFilter() {
		querySQL += " LIMIT ?"
		args = append(args, limit)
	}

	return db.QueryContext(ctx, querySQL, args...)
}

func quoteFTS5Query(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(fields))
	for _, token := range fields {
		escaped := strings.ReplaceAll(token, `"`, `""`)
		quoted = append(quoted, `"`+escaped+`"`)
	}
	return strings.Join(quoted, " ")
}

func scanLogRecord(rows *sql.Rows) (model.LogRecord, error) {
	return scanLogRecordWithAttrsMode(rows, false)
}

func scanLogRecordWithAttrsMode(rows *sql.Rows, strictAttrs bool) (model.LogRecord, error) {
	var (
		rec       model.LogRecord
		tsNS      int64
		attrsJSON string
	)
	if err := rows.Scan(
		&rec.ID, &tsNS, &rec.ProjectID, &rec.Level, &rec.Severity,
		&rec.Service, &rec.ServerID, &rec.Environment, &rec.Release,
		&rec.TraceID, &rec.SpanID, &rec.Body, &attrsJSON,
	); err != nil {
		return model.LogRecord{}, err
	}
	rec.Timestamp = time.Unix(0, tsNS).UTC()
	if strictAttrs {
		attrs, parseErr := parseLogAttributesStrict(attrsJSON)
		if parseErr != nil {
			return model.LogRecord{}, fmt.Errorf("log id %d: %w", rec.ID, parseErr)
		}
		rec.Attributes = attrs
	} else if attrsJSON != "" && attrsJSON != "{}" {
		var attrs map[string]any
		if err := json.Unmarshal([]byte(attrsJSON), &attrs); err == nil {
			rec.Attributes = attrs
		}
	}
	return rec, nil
}

// ListIssues returns fingerprinted issue groups from meta.db matching the query filters.
func (s *Store) ListIssues(ctx context.Context, query model.IssueQuery) ([]model.IssueGroup, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return []model.IssueGroup{}, nil
	}

	limit := query.Limit
	if limit <= 0 {
		limit = defaultIssueLimit
	}
	projectID := s.resolveProjectID(query.Project)

	var (
		conds []string
		args  []any
	)
	if projectID != "" {
		conds = append(conds, "project_id = ?")
		args = append(args, projectID)
	}
	if query.Status != "" {
		conds = append(conds, "status = ?")
		args = append(args, string(query.Status))
	}
	if query.Level != "" {
		conds = append(conds, "LOWER(level) = LOWER(?)")
		args = append(args, query.Level)
	}
	if query.Service != "" {
		conds = append(conds, "service = ?")
		args = append(args, query.Service)
	}
	if search := strings.TrimSpace(query.Search); search != "" {
		conds = append(conds, "(INSTR(LOWER(title), LOWER(?)) > 0 OR INSTR(LOWER(culprit), LOWER(?)) > 0 OR group_id = ?)")
		args = append(args, search, search, search)
	}

	querySQL := `SELECT group_id, project_id, status, level, title, culprit, service, first_seen_ns, last_seen_ns, event_count, last_event_id, last_release, last_env FROM issue_groups`
	if len(conds) > 0 {
		querySQL += " WHERE " + strings.Join(conds, " AND ")
	}
	querySQL += " ORDER BY last_seen_ns DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.metaReadDB.QueryContext(ctx, querySQL, args...)
	if err != nil {
		return nil, fmt.Errorf("list issue_groups: %w", err)
	}
	defer func() { _ = rows.Close() }()

	issues := []model.IssueGroup{}
	for rows.Next() {
		issue, scanErr := scanIssueGroup(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		issues = append(issues, issue)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(issues) > 0 {
		groupIDs := make([]string, len(issues))
		for index, issue := range issues {
			groupIDs[index] = issue.GroupID
		}
		linksByGroup, linkErr := s.ListIssueGitHubLinksByGroupIDs(ctx, groupIDs)
		if linkErr != nil {
			return nil, linkErr
		}
		for index := range issues {
			if links := linksByGroup[issues[index].GroupID]; len(links) > 0 {
				issues[index].GitHubIssues = links
			}
		}
	}
	return issues, nil
}

// GetIssue returns an issue group and its most recent events across partitions.
func (s *Store) GetIssue(ctx context.Context, groupID string, eventLimit int) (*model.IssueDetail, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return nil, ErrNotFound
	}
	if eventLimit <= 0 {
		eventLimit = defaultIssueEventLimit
	}

	row := s.metaReadDB.QueryRowContext(ctx, `
		SELECT group_id, project_id, status, level, title, culprit, service, first_seen_ns, last_seen_ns, event_count, last_event_id, last_release, last_env
		FROM issue_groups WHERE group_id = ?
	`, groupID)
	issue, err := scanIssueGroupRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get issue_group %q: %w", groupID, err)
	}

	githubLinks, linkErr := s.ListIssueGitHubLinks(ctx, issue.GroupID)
	if linkErr != nil {
		return nil, linkErr
	}
	if len(githubLinks) > 0 {
		issue.GitHubIssues = githubLinks
	}

	days, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}

	events := make([]model.EventRecord, 0, min(eventLimit, 32))
	for _, day := range days {
		if len(events) >= eventLimit {
			break
		}
		remaining := eventLimit - len(events)
		partErr := s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
			rows, qErr := handle.db.QueryContext(ctx, eventSelectSQL(handle.hasSymbolicationCols)+`
				WHERE group_id = ?
				ORDER BY ts_ns DESC
				LIMIT ?
			`, groupID, remaining)
			if qErr != nil {
				return qErr
			}
			defer func() { _ = rows.Close() }()

			var dayEvents []model.EventRecord
			for rows.Next() {
				ev, scanErr := scanEventRecord(rows)
				if scanErr != nil {
					return scanErr
				}
				dayEvents = append(dayEvents, ev)
			}
			if rowsErr := rows.Err(); rowsErr != nil {
				return rowsErr
			}

			for index := range dayEvents {
				atts, attErr := loadEventAttachments(ctx, handle.db, dayEvents[index].EventID)
				if attErr != nil {
					return attErr
				}
				dayEvents[index].Attachments = atts
			}
			events = append(events, dayEvents...)
			return nil
		})
		if partErr != nil {
			return nil, fmt.Errorf("query issue events in %q: %w", day, partErr)
		}
	}

	return &model.IssueDetail{
		Issue:  issue,
		Events: events,
	}, nil
}

// QueryIssueHourlyCounts aggregates hourly event counts for groupID across partitions within [from, to].
func (s *Store) QueryIssueHourlyCounts(ctx context.Context, groupID string, from, to time.Time) ([]model.DiagnosticHourlyBucket, error) {
	trimmedGroupID := strings.TrimSpace(groupID)
	if trimmedGroupID == "" {
		return []model.DiagnosticHourlyBucket{}, nil
	}

	days, err := s.partitionDaysInRange(from, to)
	if err != nil {
		return nil, err
	}

	countsByHour := make(map[int64]int64)
	const nanosPerHour int64 = int64(time.Hour)

	for _, day := range days {
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			var (
				conditions []string
				args       []any
			)
			conditions = append(conditions, "group_id = ?")
			args = append(args, trimmedGroupID)
			if !from.IsZero() {
				conditions = append(conditions, "ts_ns >= ?")
				args = append(args, from.UTC().UnixNano())
			}
			if !to.IsZero() {
				conditions = append(conditions, "ts_ns <= ?")
				args = append(args, to.UTC().UnixNano())
			}

			querySQL := fmt.Sprintf(
				`SELECT (ts_ns / %d) * 3600 AS bucket_sec, COUNT(*) FROM events WHERE %s GROUP BY bucket_sec`,
				nanosPerHour,
				strings.Join(conditions, " AND "),
			)
			rows, queryErr := db.QueryContext(ctx, querySQL, args...)
			if queryErr != nil {
				return queryErr
			}
			defer func() { _ = rows.Close() }()

			for rows.Next() {
				var (
					bucketSec int64
					count     int64
				)
				if scanErr := rows.Scan(&bucketSec, &count); scanErr != nil {
					return scanErr
				}
				countsByHour[bucketSec] += count
			}
			return rows.Err()
		})
		if partErr != nil {
			return nil, fmt.Errorf("query issue hourly counts in partition %q: %w", day, partErr)
		}
	}

	buckets := make([]model.DiagnosticHourlyBucket, 0, len(countsByHour))
	for bucketSec, count := range countsByHour {
		buckets = append(buckets, model.DiagnosticHourlyBucket{
			Hour:  time.Unix(bucketSec, 0).UTC(),
			Count: count,
		})
	}
	slices.SortFunc(buckets, func(left, right model.DiagnosticHourlyBucket) int {
		return left.Hour.Compare(right.Hour)
	})
	return buckets, nil
}

// QueryFeedbackByEventIDs returns feedback records associated with any of the given eventIDs across partitions.
func (s *Store) QueryFeedbackByEventIDs(ctx context.Context, projectID string, eventIDs []string, limit int) ([]model.FeedbackRecord, error) {
	if limit <= 0 {
		limit = defaultFeedbackLimit
	}
	uniqueEventIDs := make([]string, 0, len(eventIDs))
	seen := make(map[string]struct{}, len(eventIDs))
	for _, rawID := range eventIDs {
		trimmed := strings.TrimSpace(rawID)
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		uniqueEventIDs = append(uniqueEventIDs, trimmed)
	}
	if len(uniqueEventIDs) == 0 {
		return []model.FeedbackRecord{}, nil
	}

	resolvedProjectID := s.resolveProjectID(projectID)
	days, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}

	placeholders := make([]string, len(uniqueEventIDs))
	for index := range uniqueEventIDs {
		placeholders[index] = "?"
	}
	inClause := "associated_event_id IN (" + strings.Join(placeholders, ",") + ")"

	results := make([]model.FeedbackRecord, 0, min(limit, len(uniqueEventIDs)))
	for _, day := range days {
		if len(results) >= limit {
			break
		}
		remaining := limit - len(results)
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			var (
				conditions []string
				args       []any
			)
			if resolvedProjectID != "" {
				conditions = append(conditions, "project_id = ?")
				args = append(args, resolvedProjectID)
			}
			conditions = append(conditions, inClause)
			for _, eventID := range uniqueEventIDs {
				args = append(args, eventID)
			}
			args = append(args, remaining)

			querySQL := `SELECT id, associated_event_id, project_id, ts_ns, name, message, release, environment, payload_json FROM feedback WHERE ` +
				strings.Join(conditions, " AND ") +
				` ORDER BY ts_ns DESC LIMIT ?`
			rows, queryErr := db.QueryContext(ctx, querySQL, args...)
			if queryErr != nil {
				return queryErr
			}
			defer func() { _ = rows.Close() }()

			for rows.Next() {
				var (
					record      model.FeedbackRecord
					tsNS        int64
					payloadJSON string
				)
				if scanErr := rows.Scan(
					&record.ID, &record.AssociatedEventID, &record.ProjectID, &tsNS,
					&record.Name, &record.Message, &record.Release, &record.Environment, &payloadJSON,
				); scanErr != nil {
					return scanErr
				}
				record.Timestamp = time.Unix(0, tsNS).UTC()
				if payloadJSON != "" {
					record.Payload = json.RawMessage(payloadJSON)
				}
				results = append(results, record)
			}
			return rows.Err()
		})
		if partErr != nil {
			return nil, fmt.Errorf("query feedback by event ids in partition %q: %w", day, partErr)
		}
	}

	slices.SortFunc(results, func(left, right model.FeedbackRecord) int {
		if cmp := right.Timestamp.Compare(left.Timestamp); cmp != 0 {
			return cmp
		}
		return strings.Compare(left.ID, right.ID)
	})
	if len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

// UpdateIssueStatus transitions an issue group's status (unresolved, resolved, ignored).
func (s *Store) UpdateIssueStatus(ctx context.Context, groupID string, status model.IssueStatus) (*model.IssueGroup, error) {
	if s.readOnly || s.metaWriteDB == nil {
		return nil, ErrReadOnly
	}
	switch status {
	case model.IssueStatusUnresolved, model.IssueStatusResolved, model.IssueStatusIgnored:
	default:
		return nil, fmt.Errorf("invalid issue status %q", status)
	}

	s.metaWriteMu.Lock()
	res, err := s.metaWriteDB.ExecContext(ctx, `UPDATE issue_groups SET status = ? WHERE group_id = ?`, string(status), groupID)
	s.metaWriteMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("update issue status %q: %w", groupID, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrNotFound
	}

	row := s.metaReadDB.QueryRowContext(ctx, `
		SELECT group_id, project_id, status, level, title, culprit, service, first_seen_ns, last_seen_ns, event_count, last_event_id, last_release, last_env
		FROM issue_groups WHERE group_id = ?
	`, groupID)
	issue, err := scanIssueGroupRow(row)
	if err != nil {
		return nil, err
	}
	githubLinks, linkErr := s.ListIssueGitHubLinks(ctx, issue.GroupID)
	if linkErr != nil {
		return nil, linkErr
	}
	if len(githubLinks) > 0 {
		issue.GitHubIssues = githubLinks
	}
	return &issue, nil
}

// GetEvent retrieves a full decompressed event record and its attachment metadata by event_id.
func (s *Store) GetEvent(ctx context.Context, eventID string) (*model.EventRecord, error) {
	days, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}

	for _, day := range days {
		var found *model.EventRecord
		partErr := s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
			rows, qErr := handle.db.QueryContext(ctx, eventSelectSQL(handle.hasSymbolicationCols)+`
				WHERE event_id = ?
				LIMIT 1
			`, eventID)
			if qErr != nil {
				return qErr
			}
			defer func() { _ = rows.Close() }()

			if !rows.Next() {
				return rows.Err()
			}
			ev, scanErr := scanEventRecord(rows)
			if scanErr != nil {
				return scanErr
			}
			if closeErr := rows.Close(); closeErr != nil {
				return closeErr
			}
			atts, attErr := loadEventAttachments(ctx, handle.db, ev.EventID)
			if attErr != nil {
				return attErr
			}
			ev.Attachments = atts
			found = &ev
			return nil
		})
		if partErr != nil {
			return nil, fmt.Errorf("get event in partition %q: %w", day, partErr)
		}
		if found != nil {
			return found, nil
		}
	}
	return nil, ErrNotFound
}

// GetAttachment retrieves an attachment's metadata and raw payload bytes.
func (s *Store) GetAttachment(ctx context.Context, eventID, filename string) (*model.AttachmentMeta, []byte, error) {
	days, err := s.listPartitionDays()
	if err != nil {
		return nil, nil, err
	}

	for _, day := range days {
		var meta *model.AttachmentMeta
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			var (
				row  model.AttachmentMeta
				tsNS int64
			)
			scanErr := db.QueryRowContext(ctx, `
				SELECT id, event_id, project_id, ts_ns, filename, content_type, attachment_type, size_bytes, sha256, rel_path
				FROM attachments
				WHERE event_id = ? AND filename = ?
				ORDER BY id DESC
				LIMIT 1
			`, eventID, filename).Scan(
				&row.ID, &row.EventID, &row.ProjectID, &tsNS, &row.Filename,
				&row.ContentType, &row.AttachmentType, &row.SizeBytes, &row.SHA256, &row.RelPath,
			)
			if errors.Is(scanErr, sql.ErrNoRows) {
				return nil
			}
			if scanErr != nil {
				return scanErr
			}
			row.Timestamp = time.Unix(0, tsNS).UTC()
			meta = &row
			return nil
		})
		if partErr != nil {
			return nil, nil, fmt.Errorf("query attachment in partition %q: %w", day, partErr)
		}
		if meta == nil {
			continue
		}

		if s.archiveMode {
			return meta, nil, fmt.Errorf("attachment payload %q unavailable in standalone archive mode", meta.RelPath)
		}

		baseDir := filepath.Clean(s.cfg.DataDir)
		fullPath := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(meta.RelPath)))
		if !strings.HasPrefix(fullPath, baseDir+string(filepath.Separator)) {
			return nil, nil, fmt.Errorf("invalid attachment path %q", meta.RelPath)
		}

		data, readErr := os.ReadFile(fullPath)
		if readErr != nil {
			if errors.Is(readErr, os.ErrNotExist) {
				return nil, nil, ErrNotFound
			}
			return nil, nil, fmt.Errorf("read attachment %q: %w", meta.RelPath, readErr)
		}
		return meta, data, nil
	}

	return nil, nil, ErrNotFound
}

// QueryFeedback returns player feedback and legacy user_report records across partitions.
func (s *Store) QueryFeedback(ctx context.Context, query model.FeedbackQuery) ([]model.FeedbackRecord, error) {
	limit := query.Limit
	if limit <= 0 {
		limit = defaultFeedbackLimit
	}
	projectID := s.resolveProjectID(query.Project)
	days, err := s.partitionDaysInRange(query.From, query.To)
	if err != nil {
		return nil, err
	}

	results := []model.FeedbackRecord{}
	for _, day := range days {
		if len(results) >= limit {
			break
		}
		remaining := limit - len(results)
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			var (
				conds []string
				args  []any
			)
			if projectID != "" {
				conds = append(conds, "project_id = ?")
				args = append(args, projectID)
			}
			if !query.From.IsZero() {
				conds = append(conds, "ts_ns >= ?")
				args = append(args, query.From.UTC().UnixNano())
			}
			if !query.To.IsZero() {
				conds = append(conds, "ts_ns <= ?")
				args = append(args, query.To.UTC().UnixNano())
			}
			if search := strings.TrimSpace(query.Search); search != "" {
				conds = append(conds, "(INSTR(LOWER(message), LOWER(?)) > 0 OR INSTR(LOWER(name), LOWER(?)) > 0)")
				args = append(args, search, search)
			}

			querySQL := `SELECT id, associated_event_id, project_id, ts_ns, name, message, release, environment, payload_json FROM feedback`
			if len(conds) > 0 {
				querySQL += " WHERE " + strings.Join(conds, " AND ")
			}
			querySQL += " ORDER BY ts_ns DESC LIMIT ?"
			args = append(args, remaining)

			rows, qErr := db.QueryContext(ctx, querySQL, args...)
			if qErr != nil {
				return qErr
			}
			defer func() { _ = rows.Close() }()

			for rows.Next() {
				var (
					rec         model.FeedbackRecord
					tsNS        int64
					payloadJSON string
				)
				if scanErr := rows.Scan(
					&rec.ID, &rec.AssociatedEventID, &rec.ProjectID, &tsNS,
					&rec.Name, &rec.Message, &rec.Release, &rec.Environment, &payloadJSON,
				); scanErr != nil {
					return scanErr
				}
				rec.Timestamp = time.Unix(0, tsNS).UTC()
				if payloadJSON != "" {
					rec.Payload = json.RawMessage(payloadJSON)
				}
				results = append(results, rec)
			}
			return rows.Err()
		})
		if partErr != nil {
			return nil, fmt.Errorf("query feedback in partition %q: %w", day, partErr)
		}
	}
	return results, nil
}

// QueryTransactions searches performance transactions across partitions.
func (s *Store) QueryTransactions(ctx context.Context, query model.TransactionQuery) ([]model.TransactionRecord, error) {
	limit := query.Limit
	if limit <= 0 {
		limit = defaultTransactionLimit
	}
	projectID := s.resolveProjectID(query.Project)
	days, err := s.partitionDaysInRange(query.From, query.To)
	if err != nil {
		return nil, err
	}

	results := []model.TransactionRecord{}
	for _, day := range days {
		if len(results) >= limit {
			break
		}
		remaining := limit - len(results)
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			var (
				conds []string
				args  []any
			)
			if projectID != "" {
				conds = append(conds, "project_id = ?")
				args = append(args, projectID)
			}
			if !query.From.IsZero() {
				conds = append(conds, "ts_ns >= ?")
				args = append(args, query.From.UTC().UnixNano())
			}
			if !query.To.IsZero() {
				conds = append(conds, "ts_ns <= ?")
				args = append(args, query.To.UTC().UnixNano())
			}
			if query.Op != "" {
				conds = append(conds, "op = ?")
				args = append(args, query.Op)
			}
			if query.Name != "" {
				conds = append(conds, "INSTR(LOWER(name), LOWER(?)) > 0")
				args = append(args, query.Name)
			}
			if query.Service != "" {
				conds = append(conds, "service = ?")
				args = append(args, query.Service)
			}
			if query.ServerID != "" {
				conds = append(conds, "server_id = ?")
				args = append(args, query.ServerID)
			}
			if query.MinDurationMs > 0 {
				conds = append(conds, "duration_ms >= ?")
				args = append(args, query.MinDurationMs)
			}

			querySQL := `
				SELECT event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms,
				       service, server_id, environment, release, span_count, tags_json, payload_zstd
				FROM transactions
			`
			if len(conds) > 0 {
				querySQL += " WHERE " + strings.Join(conds, " AND ")
			}
			querySQL += " ORDER BY ts_ns DESC LIMIT ?"
			args = append(args, remaining)

			rows, qErr := db.QueryContext(ctx, querySQL, args...)
			if qErr != nil {
				return qErr
			}
			defer func() { _ = rows.Close() }()

			for rows.Next() {
				rec, scanErr := scanTransactionRecord(rows)
				if scanErr != nil {
					return scanErr
				}
				results = append(results, rec)
			}
			return rows.Err()
		})
		if partErr != nil {
			return nil, fmt.Errorf("query transactions in partition %q: %w", day, partErr)
		}
	}
	return results, nil
}

const (
	traceTransactionsSelectSQL = `
		SELECT event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms,
		       service, server_id, environment, release, span_count, tags_json, payload_zstd
		FROM transactions
		WHERE trace_id = ?
		ORDER BY ts_ns ASC
	`
	traceLogsSelectSQL = `
		SELECT id, ts_ns, project_id, level, severity, service, server_id, environment, release, trace_id, span_id, body, attrs_json
		FROM logs
		WHERE trace_id = ? AND trace_id != ''
		ORDER BY ts_ns ASC
	`
)

func traceEventsSelectSQL(hasSymbolicationColumns bool) string {
	return eventSelectSQL(hasSymbolicationColumns) + `
		WHERE trace_id = ? AND trace_id != ''
		ORDER BY ts_ns ASC
	`
}

// GetTrace correlates all transactions, logs, and events sharing traceID across partitions.
func (s *Store) GetTrace(ctx context.Context, traceID string) (*model.TraceBundle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if traceID == "" {
		return nil, ErrNotFound
	}

	days, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}

	bundle := &model.TraceBundle{
		TraceID:      traceID,
		Transactions: []model.TransactionRecord{},
		Logs:         []model.LogRecord{},
		Events:       []model.EventRecord{},
	}

	for _, day := range days {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		partErr := s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
			// Transactions.
			txRows, qErr := handle.db.QueryContext(ctx, traceTransactionsSelectSQL, traceID)
			if qErr != nil {
				return qErr
			}
			for txRows.Next() {
				rec, scanErr := scanTransactionRecord(txRows)
				if scanErr != nil {
					_ = txRows.Close()
					return scanErr
				}
				bundle.Transactions = append(bundle.Transactions, rec)
			}
			if rowsErr := txRows.Err(); rowsErr != nil {
				_ = txRows.Close()
				return rowsErr
			}
			_ = txRows.Close()

			// Logs.
			logRows, qErr := handle.db.QueryContext(ctx, traceLogsSelectSQL, traceID)
			if qErr != nil {
				return qErr
			}
			for logRows.Next() {
				rec, scanErr := scanLogRecord(logRows)
				if scanErr != nil {
					_ = logRows.Close()
					return scanErr
				}
				bundle.Logs = append(bundle.Logs, rec)
			}
			if rowsErr := logRows.Err(); rowsErr != nil {
				_ = logRows.Close()
				return rowsErr
			}
			_ = logRows.Close()

			// Events.
			evRows, qErr := handle.db.QueryContext(ctx, traceEventsSelectSQL(handle.hasSymbolicationCols), traceID)
			if qErr != nil {
				return qErr
			}
			var dayEvents []model.EventRecord
			for evRows.Next() {
				rec, scanErr := scanEventRecord(evRows)
				if scanErr != nil {
					_ = evRows.Close()
					return scanErr
				}
				dayEvents = append(dayEvents, rec)
			}
			if rowsErr := evRows.Err(); rowsErr != nil {
				_ = evRows.Close()
				return rowsErr
			}
			_ = evRows.Close()

			for index := range dayEvents {
				atts, attErr := loadEventAttachments(ctx, handle.db, dayEvents[index].EventID)
				if attErr != nil {
					return attErr
				}
				dayEvents[index].Attachments = atts
			}
			bundle.Events = append(bundle.Events, dayEvents...)
			return nil
		})
		if partErr != nil {
			return nil, fmt.Errorf("get trace %q in partition %q: %w", traceID, day, partErr)
		}
	}

	if len(bundle.Transactions) == 0 && len(bundle.Logs) == 0 && len(bundle.Events) == 0 {
		return nil, ErrNotFound
	}

	slices.SortFunc(bundle.Transactions, func(left, right model.TransactionRecord) int {
		return left.Timestamp.Compare(right.Timestamp)
	})
	slices.SortFunc(bundle.Logs, func(left, right model.LogRecord) int {
		return left.Timestamp.Compare(right.Timestamp)
	})
	slices.SortFunc(bundle.Events, func(left, right model.EventRecord) int {
		return left.Timestamp.Compare(right.Timestamp)
	})

	return bundle, nil
}

// QuerySessions returns hourly release-health session rollups and crash-free rates across partitions.
func (s *Store) QuerySessions(ctx context.Context, query model.SessionQuery) ([]model.SessionRollup, error) {
	projectID := s.resolveProjectID(query.Project)
	days, err := s.partitionDaysInRange(query.From, query.To)
	if err != nil {
		return nil, err
	}

	type rollupKey struct {
		projectID   string
		bucketHour  int64
		release     string
		environment string
	}
	merged := make(map[rollupKey]*model.SessionRollup)

	for _, day := range days {
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			var (
				conds []string
				args  []any
			)
			if projectID != "" {
				conds = append(conds, "project_id = ?")
				args = append(args, projectID)
			}
			if !query.From.IsZero() {
				conds = append(conds, "bucket_hour >= ?")
				args = append(args, (query.From.UTC().Unix()/3600)*3600)
			}
			if !query.To.IsZero() {
				conds = append(conds, "bucket_hour <= ?")
				args = append(args, query.To.UTC().Unix())
			}
			if query.Release != "" {
				conds = append(conds, "release = ?")
				args = append(args, query.Release)
			}
			if query.Environment != "" {
				conds = append(conds, "environment = ?")
				args = append(args, query.Environment)
			}

			querySQL := `SELECT project_id, bucket_hour, release, environment, total, ok, errored, crashed, abnormal FROM session_rollups`
			if len(conds) > 0 {
				querySQL += " WHERE " + strings.Join(conds, " AND ")
			}

			rows, qErr := db.QueryContext(ctx, querySQL, args...)
			if qErr != nil {
				return qErr
			}
			defer func() { _ = rows.Close() }()

			for rows.Next() {
				var (
					proj, rel, env               string
					hour                         int64
					total, ok, errored, cr, abnr int64
				)
				if scanErr := rows.Scan(&proj, &hour, &rel, &env, &total, &ok, &errored, &cr, &abnr); scanErr != nil {
					return scanErr
				}
				key := rollupKey{projectID: proj, bucketHour: hour, release: rel, environment: env}
				entry, exists := merged[key]
				if !exists {
					entry = &model.SessionRollup{
						ProjectID:   proj,
						BucketHour:  time.Unix(hour, 0).UTC(),
						Release:     rel,
						Environment: env,
					}
					merged[key] = entry
				}
				entry.Total += total
				entry.OK += ok
				entry.Errored += errored
				entry.Crashed += cr
				entry.Abnormal += abnr
			}
			return rows.Err()
		})
		if partErr != nil {
			return nil, fmt.Errorf("query sessions in partition %q: %w", day, partErr)
		}
	}

	result := make([]model.SessionRollup, 0, len(merged))
	for _, entry := range merged {
		if entry.Total > 0 {
			entry.CrashFreeRate = float64(entry.Total-entry.Crashed) / float64(entry.Total)
		} else {
			entry.CrashFreeRate = 1.0
		}
		result = append(result, *entry)
	}

	slices.SortFunc(result, func(left, right model.SessionRollup) int {
		if cmp := left.BucketHour.Compare(right.BucketHour); cmp != 0 {
			return cmp
		}
		if left.Release != right.Release {
			return strings.Compare(left.Release, right.Release)
		}
		return strings.Compare(left.Environment, right.Environment)
	})
	return result, nil
}

func scanIssueGroup(rows *sql.Rows) (model.IssueGroup, error) {
	var (
		issue       model.IssueGroup
		statusStr   string
		firstSeenNS int64
		lastSeenNS  int64
	)
	if err := rows.Scan(
		&issue.GroupID, &issue.ProjectID, &statusStr, &issue.Level, &issue.Title, &issue.Culprit, &issue.Service,
		&firstSeenNS, &lastSeenNS, &issue.EventCount, &issue.LastEventID, &issue.LastRelease, &issue.LastEnv,
	); err != nil {
		return model.IssueGroup{}, err
	}
	issue.Status = model.IssueStatus(statusStr)
	issue.FirstSeen = time.Unix(0, firstSeenNS).UTC()
	issue.LastSeen = time.Unix(0, lastSeenNS).UTC()
	return issue, nil
}

func scanIssueGroupRow(row *sql.Row) (model.IssueGroup, error) {
	var (
		issue       model.IssueGroup
		statusStr   string
		firstSeenNS int64
		lastSeenNS  int64
	)
	if err := row.Scan(
		&issue.GroupID, &issue.ProjectID, &statusStr, &issue.Level, &issue.Title, &issue.Culprit, &issue.Service,
		&firstSeenNS, &lastSeenNS, &issue.EventCount, &issue.LastEventID, &issue.LastRelease, &issue.LastEnv,
	); err != nil {
		return model.IssueGroup{}, err
	}
	issue.Status = model.IssueStatus(statusStr)
	issue.FirstSeen = time.Unix(0, firstSeenNS).UTC()
	issue.LastSeen = time.Unix(0, lastSeenNS).UTC()
	return issue, nil
}

type resolvedStacktracesPayload struct {
	Exceptions []model.ExceptionInfo `json:"exceptions,omitempty"`
	Threads    []model.ThreadInfo    `json:"threads,omitempty"`
}

func marshalResolvedFrames(exceptions []model.ExceptionInfo, threads []model.ThreadInfo) (string, error) {
	if len(exceptions) == 0 && len(threads) == 0 {
		return "", nil
	}
	encoded, err := json.Marshal(resolvedStacktracesPayload{
		Exceptions: exceptions,
		Threads:    threads,
	})
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func eventSelectSQL(hasSymbolicationCols bool) string {
	if hasSymbolicationCols {
		return `SELECT event_id, group_id, ts_ns, project_id, level, service, server_id, environment, release,
			       title, exception_type, exception_value, trace_id, tags_json, payload_zstd,
			       symbolication_status, resolved_frames_json
			FROM events`
	}
	return `SELECT event_id, group_id, ts_ns, project_id, level, service, server_id, environment, release,
		       title, exception_type, exception_value, trace_id, tags_json, payload_zstd,
		       'not_applicable', ''
		FROM events`
}

func scanEventRecord(rows *sql.Rows) (model.EventRecord, error) {
	var (
		ev                 model.EventRecord
		tsNS               int64
		tagsJSON           string
		payloadZstd        []byte
		symStatus          string
		resolvedFramesJSON string
	)
	if err := rows.Scan(
		&ev.EventID, &ev.GroupID, &tsNS, &ev.ProjectID, &ev.Level,
		&ev.Service, &ev.ServerID, &ev.Environment, &ev.Release,
		&ev.Title, &ev.ExceptionType, &ev.ExceptionValue, &ev.TraceID, &tagsJSON, &payloadZstd,
		&symStatus, &resolvedFramesJSON,
	); err != nil {
		return model.EventRecord{}, err
	}
	ev.Timestamp = time.Unix(0, tsNS).UTC()
	if symStatus != "" {
		ev.SymbolicationStatus = model.SymbolicationStatus(symStatus)
	}
	if resolvedFramesJSON != "" {
		var resolved resolvedStacktracesPayload
		if err := json.Unmarshal([]byte(resolvedFramesJSON), &resolved); err == nil {
			ev.ResolvedExceptions = resolved.Exceptions
			ev.ResolvedThreads = resolved.Threads
		}
	}
	if tagsJSON != "" && tagsJSON != "{}" {
		var tags map[string]string
		if err := json.Unmarshal([]byte(tagsJSON), &tags); err == nil {
			ev.Tags = tags
		}
	}
	if len(payloadZstd) > 0 {
		raw, err := decompressPayload(payloadZstd)
		if err != nil {
			return model.EventRecord{}, fmt.Errorf("decompress event %q payload: %w", ev.EventID, err)
		}
		ev.RawPayload = json.RawMessage(raw)
	}
	return ev, nil
}

func loadEventAttachments(ctx context.Context, db *sql.DB, eventID string) ([]model.AttachmentMeta, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT id, event_id, project_id, ts_ns, filename, content_type, attachment_type, size_bytes, sha256, rel_path
		FROM attachments
		WHERE event_id = ?
		ORDER BY id ASC
	`, eventID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var attachments []model.AttachmentMeta
	for rows.Next() {
		var (
			att  model.AttachmentMeta
			tsNS int64
		)
		if scanErr := rows.Scan(
			&att.ID, &att.EventID, &att.ProjectID, &tsNS, &att.Filename,
			&att.ContentType, &att.AttachmentType, &att.SizeBytes, &att.SHA256, &att.RelPath,
		); scanErr != nil {
			return nil, scanErr
		}
		att.Timestamp = time.Unix(0, tsNS).UTC()
		attachments = append(attachments, att)
	}
	return attachments, rows.Err()
}

func scanTransactionRecord(rows *sql.Rows) (model.TransactionRecord, error) {
	var (
		rec         model.TransactionRecord
		tsNS        int64
		tagsJSON    string
		payloadZstd []byte
	)
	if err := rows.Scan(
		&rec.EventID, &rec.TraceID, &rec.SpanID, &tsNS, &rec.ProjectID,
		&rec.Name, &rec.Op, &rec.Status, &rec.DurationMs,
		&rec.Service, &rec.ServerID, &rec.Environment, &rec.Release,
		&rec.SpanCount, &tagsJSON, &payloadZstd,
	); err != nil {
		return model.TransactionRecord{}, err
	}
	rec.Timestamp = time.Unix(0, tsNS).UTC()
	if tagsJSON != "" && tagsJSON != "{}" {
		var tags map[string]string
		if err := json.Unmarshal([]byte(tagsJSON), &tags); err == nil {
			rec.Tags = tags
		}
	}
	if len(payloadZstd) > 0 {
		raw, err := decompressPayload(payloadZstd)
		if err != nil {
			return model.TransactionRecord{}, fmt.Errorf("decompress transaction %q payload: %w", rec.EventID, err)
		}
		rec.RawPayload = json.RawMessage(raw)
	}
	return rec, nil
}
