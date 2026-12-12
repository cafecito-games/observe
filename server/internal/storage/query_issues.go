// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"

	"github.com/cafecito-games/observe/server/internal/metadb"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	defaultIssueLimit      = 100
	defaultIssueEventLimit = 20
)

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

	b := sq.Select(`group_id, project_id, status, level, title, culprit, service, first_seen_ns, last_seen_ns, event_count, last_event_id, last_release, last_env`).
		From("issue_groups")

	if projectID != "" {
		b = b.Where("project_id = ?", projectID)
	}
	if query.Status != "" {
		b = b.Where("status = ?", string(query.Status))
	}
	if query.Level != "" {
		b = b.Where("LOWER(level) = LOWER(?)", query.Level)
	}
	if query.Service != "" {
		b = b.Where("service = ?", query.Service)
	}
	if search := strings.TrimSpace(query.Search); search != "" {
		b = b.Where("(INSTR(LOWER(title), LOWER(?)) > 0 OR INSTR(LOWER(culprit), LOWER(?)) > 0 OR group_id = ?)", search, search, search)
	}

	rows, err := queryRows(ctx, s.metaReadDB, b.OrderBy("last_seen_ns DESC").Suffix("LIMIT ?", limit))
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

	row := s.metaReadDB.QueryRowContext(ctx, metadb.GetIssue, groupID)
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
			rows, qErr := queryRows(ctx, handle.db, eventSelect(handle.hasSymbolicationCols).Where("group_id = ?", groupID).OrderBy("ts_ns DESC").Suffix("LIMIT ?", remaining))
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
			b := sq.Select().Column("(ts_ns / ?) * 3600 AS bucket_sec", nanosPerHour).Column("COUNT(*)").From("events")

			b = b.Where("group_id = ?", trimmedGroupID)
			if !from.IsZero() {
				b = b.Where("ts_ns >= ?", from.UTC().UnixNano())
			}
			if !to.IsZero() {
				b = b.Where("ts_ns <= ?", to.UTC().UnixNano())
			}

			rows, queryErr := queryRows(ctx, db, b.GroupBy("bucket_sec"))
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
	res, err := metadb.New(s.metaWriteDB).UpdateIssueStatus(ctx, metadb.UpdateIssueStatusParams{
		Status:  string(status),
		GroupID: groupID,
	})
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

	row := s.metaReadDB.QueryRowContext(ctx, metadb.GetIssue, groupID)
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
