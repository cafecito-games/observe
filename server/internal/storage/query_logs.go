// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	defaultLogLimit = 100
	maxLogLimit     = 5000
)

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

	effectiveTo := query.To
	if filter.hasCursor {
		cursorTime := time.Unix(0, filter.cursor.TimestampNS).UTC()
		if effectiveTo.IsZero() || cursorTime.Before(effectiveTo) {
			effectiveTo = cursorTime
		}
	}

	page := &model.LogPage{
		Logs: []model.LogRecord{},
	}
	if !query.From.IsZero() && !effectiveTo.IsZero() && effectiveTo.Before(query.From.UTC()) {
		return page, nil
	}

	days, err := s.partitionDaysInRange(query.From, effectiveTo)
	if err != nil {
		return nil, err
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
		last := collected[len(collected)-1]
		nextCursor, encodeErr := model.EncodeLogCursor(model.LogCursor{
			Version:     model.LogCursorVersionCurrent,
			TimestampNS: last.Timestamp.UTC().UnixNano(),
			ID:          last.ID,
		})
		if encodeErr != nil {
			return nil, fmt.Errorf("encode log cursor: %w", encodeErr)
		}
		page.NextCursor = nextCursor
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
	b := logSelect(filter, ftsSearch).
		Columns("l.id, l.ts_ns, l.project_id, l.level, l.severity, l.service, l.server_id, l.environment, l.release, l.trace_id, l.span_id, l.body, l.attrs_json").
		OrderBy("l.ts_ns DESC, l.id DESC")

	// When any predicate requires Go post-filtering, scan beyond limit so we don't truncate early.
	if !filter.requiresGoPostFilter() {
		b = b.Suffix("LIMIT ?", limit)
	}

	return queryRows(ctx, db, b)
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
