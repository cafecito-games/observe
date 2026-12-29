// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"

	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	defaultLogLimit                  = 100
	maxLogLimit                      = 5000
	defaultLogSearchInitialSliceSize = 1024
	defaultLogSearchMaxSliceSize     = 65536
)

const logSelectColumns = "l.id, l.ts_ns, l.project_id, l.level, l.severity, l.service, l.server_id, l.environment, l.release, l.trace_id, l.span_id, l.body, l.attrs_json"

type logPosition struct {
	id          int64
	timestampNS int64
}

func (s *Store) logSearchSliceBounds() (initial, maxSize int) {
	initial = s.logSearchInitialSliceSize
	if initial <= 0 {
		initial = defaultLogSearchInitialSliceSize
	}
	maxSize = s.logSearchMaxSliceSize
	if maxSize <= 0 {
		maxSize = defaultLogSearchMaxSliceSize
	}
	if maxSize < initial {
		maxSize = initial
	}
	return initial, maxSize
}

func (s *Store) currentMonotonicTime() time.Time {
	if s.nowFunc != nil {
		return s.nowFunc()
	}
	return time.Now()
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

	if filter.search != "" {
		return s.queryLogsSliced(ctx, days, filter, limit, query.SearchBudget)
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

func (s *Store) queryLogsSliced(
	ctx context.Context,
	days []string,
	filter logFilterSpec,
	limit int,
	searchBudget time.Duration,
) (*model.LogPage, error) {
	need := limit + 1
	collected := make([]model.LogRecord, 0, min(need, 256))
	initialSliceSize, maxSliceSize := s.logSearchSliceBounds()
	strictAttrs := filter.requiresAttributes()

	searchStart := s.currentMonotonicTime()
	budgetExpired := func() bool {
		return searchBudget > 0 && s.currentMonotonicTime().Sub(searchStart) >= searchBudget
	}

	var (
		hasScannedSlice bool
		lastScannedPos  logPosition
		budgetReached   bool
	)

	for _, day := range days {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(collected) >= need {
			break
		}
		if hasScannedSlice && budgetExpired() {
			budgetReached = true
			break
		}

		dayErr := s.withReadPartition(day, func(db *sql.DB) error {
			ftsSearch, resolveErr := resolvePartitionFTSSearch(ctx, db, filter.search)
			if resolveErr != nil {
				return resolveErr
			}

			var partitionProjects []string
			if filter.projectID == "" {
				var projErr error
				partitionProjects, projErr = listPartitionLogProjects(ctx, db)
				if projErr != nil {
					return projErr
				}
				if len(partitionProjects) == 0 {
					return nil
				}
			}

			sliceSize := initialSliceSize
			sliceFilter := filter
			for len(collected) < need {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				positions, hasMoreInDay, posErr := readLogPositionSlice(ctx, db, sliceFilter, partitionProjects, sliceSize)
				if posErr != nil {
					return posErr
				}
				if len(positions) == 0 {
					return nil
				}

				minID, maxID := positions[0].id, positions[0].id
				for _, pos := range positions[1:] {
					if pos.id < minID {
						minID = pos.id
					}
					if pos.id > maxID {
						maxID = pos.id
					}
				}
				lastPos := positions[len(positions)-1]

				remaining := need - len(collected)
				sliceMatches, sliceErr := runLogSliceFTSQuery(ctx, db, sliceFilter, ftsSearch, minID, maxID, lastPos, remaining, strictAttrs)
				if sliceErr != nil {
					return sliceErr
				}

				collected = append(collected, sliceMatches...)
				hasScannedSlice = true
				lastScannedPos = lastPos

				if len(collected) >= need {
					return nil
				}
				if !hasMoreInDay {
					return nil
				}
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				if budgetExpired() {
					budgetReached = true
					return nil
				}

				sliceFilter.hasCursor = true
				sliceFilter.cursor = model.LogCursor{
					Version:     model.LogCursorVersionCurrent,
					TimestampNS: lastPos.timestampNS,
					ID:          lastPos.id,
					Legacy:      false,
				}
				sliceSize = min(sliceSize*2, maxSliceSize)
			}
			return nil
		})
		if dayErr != nil {
			if errors.Is(dayErr, context.Canceled) || errors.Is(dayErr, context.DeadlineExceeded) {
				return nil, dayErr
			}
			return nil, fmt.Errorf("query logs partition %q: %w", day, dayErr)
		}
		if budgetReached {
			break
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	page := &model.LogPage{
		Logs: collected,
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
		page.Logs = collected
		return page, nil
	}
	if budgetReached {
		page.HasMore = true
		nextCursor, encodeErr := model.EncodeLogCursor(model.LogCursor{
			Version:     model.LogCursorVersionCurrent,
			TimestampNS: lastScannedPos.timestampNS,
			ID:          lastScannedPos.id,
		})
		if encodeErr != nil {
			return nil, fmt.Errorf("encode log cursor: %w", encodeErr)
		}
		page.NextCursor = nextCursor
	}
	return page, nil
}

func buildLogPositionSliceQuery(filter logFilterSpec, projectID string, limit int) sq.SelectBuilder {
	b := sq.Select("l.id, l.ts_ns").
		From("logs l").
		Where("l.project_id = ?", projectID)
	return applyLogTimeAndCursorFilters(b, filter).
		OrderBy("l.ts_ns DESC, l.id DESC").
		Suffix("LIMIT ?", limit)
}

func readLogPositionSlice(
	ctx context.Context,
	db *sql.DB,
	filter logFilterSpec,
	partitionProjects []string,
	sliceSize int,
) ([]logPosition, bool, error) {
	probeLimit := sliceSize + 1
	if filter.projectID != "" {
		positions, err := readProjectLogPositions(ctx, db, filter, filter.projectID, probeLimit)
		if err != nil {
			return nil, false, err
		}
		if len(positions) > sliceSize {
			return positions[:sliceSize], true, nil
		}
		return positions, false, nil
	}

	var merged []logPosition
	for _, projectID := range partitionProjects {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, false, ctxErr
		}
		projectPositions, err := readProjectLogPositions(ctx, db, filter, projectID, probeLimit)
		if err != nil {
			return nil, false, err
		}
		merged = append(merged, projectPositions...)
	}
	if len(merged) == 0 {
		return nil, false, nil
	}

	slices.SortFunc(merged, func(left, right logPosition) int {
		if diff := cmp.Compare(right.timestampNS, left.timestampNS); diff != 0 {
			return diff
		}
		return cmp.Compare(right.id, left.id)
	})
	if len(merged) > sliceSize {
		return merged[:sliceSize], true, nil
	}
	return merged, false, nil
}

func readProjectLogPositions(
	ctx context.Context,
	db *sql.DB,
	filter logFilterSpec,
	projectID string,
	limit int,
) ([]logPosition, error) {
	rows, err := queryRows(ctx, db, buildLogPositionSliceQuery(filter, projectID, limit))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	positions := make([]logPosition, 0, min(limit, 1024))
	scanned := 0
	for rows.Next() {
		scanned++
		if scanned%queryCancellationCheckRows == 0 {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
		}
		var pos logPosition
		if scanErr := rows.Scan(&pos.id, &pos.timestampNS); scanErr != nil {
			return nil, scanErr
		}
		positions = append(positions, pos)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return positions, nil
}

func buildLogSliceFTSQuery(
	filter logFilterSpec,
	ftsSearch string,
	minID, maxID int64,
	lastPos logPosition,
	limit int,
) sq.SelectBuilder {
	b := logFTSSelect(filter, ftsSearch, minID, maxID).
		Where("l.ts_ns >= ? AND (l.ts_ns > ? OR l.id >= ?)", lastPos.timestampNS, lastPos.timestampNS, lastPos.id).
		Columns(logSelectColumns).
		OrderBy("l.ts_ns DESC, l.id DESC")

	// When any predicate requires Go post-filtering, scan beyond limit so we don't truncate early.
	if !filter.requiresGoPostFilter() {
		b = b.Suffix("LIMIT ?", limit)
	}
	return b
}

func runLogSliceFTSQuery(
	ctx context.Context,
	db *sql.DB,
	filter logFilterSpec,
	ftsSearch string,
	minID, maxID int64,
	lastPos logPosition,
	limit int,
	strictAttrs bool,
) ([]model.LogRecord, error) {
	rows, err := queryRows(ctx, db, buildLogSliceFTSQuery(filter, ftsSearch, minID, maxID, lastPos, limit))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var results []model.LogRecord
	scanned := 0
	for rows.Next() {
		scanned++
		if scanned%queryCancellationCheckRows == 0 {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
		}
		rec, scanErr := scanLogRecordWithAttrsMode(rows, strictAttrs)
		if scanErr != nil {
			return nil, scanErr
		}
		if !filter.predicates.MatchRecord(rec) {
			continue
		}
		results = append(results, rec)
		if len(results) >= limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func (s *Store) queryLogsInPartition(ctx context.Context, day string, filter logFilterSpec, limit int) ([]model.LogRecord, error) {
	var results []model.LogRecord
	strictAttrs := filter.requiresAttributes()
	err := s.withReadPartition(day, func(db *sql.DB) error {
		rows, qErr := runLogQuery(ctx, db, filter, limit)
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

func buildLogQuery(filter logFilterSpec, limit int) sq.SelectBuilder {
	b := logSelect(filter).
		Columns(logSelectColumns).
		OrderBy("l.ts_ns DESC, l.id DESC")

	// When any predicate requires Go post-filtering, scan beyond limit so we don't truncate early.
	if !filter.requiresGoPostFilter() {
		b = b.Suffix("LIMIT ?", limit)
	}
	return b
}

func runLogQuery(ctx context.Context, db *sql.DB, filter logFilterSpec, limit int) (*sql.Rows, error) {
	return queryRows(ctx, db, buildLogQuery(filter, limit))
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
