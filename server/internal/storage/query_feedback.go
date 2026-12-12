// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"

	"github.com/cafecito-games/observe/server/internal/model"
)

const defaultFeedbackLimit = 100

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

	results := make([]model.FeedbackRecord, 0, min(limit, len(uniqueEventIDs)))
	for _, day := range days {
		if len(results) >= limit {
			break
		}
		remaining := limit - len(results)
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			b := feedbackSelect().Where(sq.Eq{"associated_event_id": uniqueEventIDs})

			if resolvedProjectID != "" {
				b = b.Where("project_id = ?", resolvedProjectID)
			}
			rows, queryErr := queryRows(ctx, db, b.OrderBy("ts_ns DESC").Suffix("LIMIT ?", remaining))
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
			b := feedbackSelect()

			if projectID != "" {
				b = b.Where("project_id = ?", projectID)
			}
			if !query.From.IsZero() {
				b = b.Where("ts_ns >= ?", query.From.UTC().UnixNano())
			}
			if !query.To.IsZero() {
				b = b.Where("ts_ns <= ?", query.To.UTC().UnixNano())
			}
			if search := strings.TrimSpace(query.Search); search != "" {
				b = b.Where("(INSTR(LOWER(message), LOWER(?)) > 0 OR INSTR(LOWER(name), LOWER(?)) > 0)", search, search)
			}

			rows, qErr := queryRows(ctx, db, b.OrderBy("ts_ns DESC").Suffix("LIMIT ?", remaining))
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

func feedbackSelect() sq.SelectBuilder {
	return sq.Select("id, associated_event_id, project_id, ts_ns, name, message, release, environment, payload_json").
		From("feedback")
}
