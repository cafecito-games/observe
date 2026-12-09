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
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/cafecito-games/observe/server/internal/model"
)

const minLogCountStep = 10 * time.Second

type logColumnFilter struct {
	set   bool
	value string
}

type logFilterSpec struct {
	projectID   string
	from        time.Time
	to          time.Time
	exclusiveTo bool
	cursor      int64
	search      string
	levels      []string
	service     logColumnFilter
	serverID    logColumnFilter
	environment logColumnFilter
	release     logColumnFilter
	traceID     logColumnFilter
	attributes  map[string]string
}

func (s *Store) buildLogFilterFromLogQuery(query model.LogQuery) logFilterSpec {
	var levels []string
	if len(query.Levels) > 0 {
		levels = make([]string, 0, len(query.Levels))
		for _, level := range query.Levels {
			levels = append(levels, strings.ToLower(strings.TrimSpace(level)))
		}
	}
	return logFilterSpec{
		projectID:   s.resolveProjectID(query.Project),
		from:        query.From,
		to:          query.To,
		cursor:      query.Cursor,
		search:      strings.TrimSpace(query.Search),
		levels:      levels,
		service:     logColumnFilter{set: query.Service != "", value: query.Service},
		serverID:    logColumnFilter{set: query.ServerID != "", value: query.ServerID},
		environment: logColumnFilter{set: query.Environment != "", value: query.Environment},
		release:     logColumnFilter{set: query.Release != "", value: query.Release},
		traceID:     logColumnFilter{set: query.TraceID != "", value: query.TraceID},
		attributes:  query.Attributes,
	}
}

func (s *Store) buildLogFilterFromCountQuery(query model.LogCountQuery, from, to time.Time) (logFilterSpec, error) {
	filter := logFilterSpec{
		projectID: s.resolveProjectID(query.Project),
		from:      from,
		to:        to,
		search:    strings.TrimSpace(query.Search),
	}

	if len(query.Levels) > 0 {
		seenLevels := make(map[string]struct{}, len(query.Levels))
		levels := make([]string, 0, len(query.Levels))
		for _, rawLevel := range query.Levels {
			normalized := strings.ToLower(strings.TrimSpace(rawLevel))
			if !isValidLogLevel(normalized) {
				return logFilterSpec{}, fmt.Errorf("invalid log level %q", rawLevel)
			}
			if _, duplicate := seenLevels[normalized]; duplicate {
				continue
			}
			seenLevels[normalized] = struct{}{}
			levels = append(levels, normalized)
		}
		filter.levels = levels
	}

	if len(query.Where) > 0 {
		attributes := make(map[string]string)
		for _, key := range slices.Sorted(maps.Keys(query.Where)) {
			if err := validateLogFilterKey(key); err != nil {
				return logFilterSpec{}, err
			}
			value := query.Where[key]
			switch key {
			case "service":
				filter.service = logColumnFilter{set: true, value: value}
			case "server_id":
				filter.serverID = logColumnFilter{set: true, value: value}
			case "env", "environment":
				if filter.environment.set && filter.environment.value != value {
					return logFilterSpec{}, fmt.Errorf("conflicting 'env' and 'environment' filters: %q and %q", filter.environment.value, value)
				}
				filter.environment = logColumnFilter{set: true, value: value}
			case "release":
				filter.release = logColumnFilter{set: true, value: value}
			case "trace_id":
				filter.traceID = logColumnFilter{set: true, value: value}
			default:
				attributes[key] = value
			}
		}
		if len(attributes) > 0 {
			filter.attributes = attributes
		}
	}

	return filter, nil
}

func isValidLogLevel(level string) bool {
	switch level {
	case "trace", "debug", "info", "warn", "warning", "error", "fatal":
		return true
	default:
		return false
	}
}

func validateLogFilterKey(key string) error {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return errors.New("log filter key must not be empty")
	}
	if key != trimmed {
		return fmt.Errorf("invalid log filter key %q: leading or trailing whitespace is not allowed", key)
	}
	for _, r := range key {
		if unicode.IsControl(r) {
			return fmt.Errorf("invalid log filter key %q: control characters are not allowed", key)
		}
	}
	return nil
}

func buildLogFilterSQL(filter logFilterSpec, ftsSearch string) (string, string, []any) {
	var (
		conditions []string
		args       []any
	)

	fromClause := "FROM logs l"
	if ftsSearch != "" {
		fromClause = "FROM logs l JOIN logs_fts ON logs_fts.rowid = l.id"
		conditions = append(conditions, "logs_fts MATCH ?")
		args = append(args, ftsSearch)
	}
	if filter.projectID != "" {
		conditions = append(conditions, "l.project_id = ?")
		args = append(args, filter.projectID)
	}
	if !filter.from.IsZero() {
		conditions = append(conditions, "l.ts_ns >= ?")
		args = append(args, filter.from.UTC().UnixNano())
	}
	if !filter.to.IsZero() {
		if filter.exclusiveTo {
			conditions = append(conditions, "l.ts_ns < ?")
		} else {
			conditions = append(conditions, "l.ts_ns <= ?")
		}
		args = append(args, filter.to.UTC().UnixNano())
	}
	if filter.cursor > 0 {
		conditions = append(conditions, "l.ts_ns < ?")
		args = append(args, filter.cursor)
	}
	if len(filter.levels) > 0 {
		placeholders := make([]string, 0, len(filter.levels))
		for _, level := range filter.levels {
			placeholders = append(placeholders, "?")
			args = append(args, level)
		}
		conditions = append(conditions, "LOWER(l.level) IN ("+strings.Join(placeholders, ",")+")")
	}
	if filter.service.set {
		conditions = append(conditions, "l.service = ?")
		args = append(args, filter.service.value)
	}
	if filter.serverID.set {
		conditions = append(conditions, "l.server_id = ?")
		args = append(args, filter.serverID.value)
	}
	if filter.environment.set {
		conditions = append(conditions, "l.environment = ?")
		args = append(args, filter.environment.value)
	}
	if filter.release.set {
		conditions = append(conditions, "l.release = ?")
		args = append(args, filter.release.value)
	}
	if filter.traceID.set {
		conditions = append(conditions, "l.trace_id = ?")
		args = append(args, filter.traceID.value)
	}

	whereClause := ""
	if len(conditions) > 0 {
		whereClause = " WHERE " + strings.Join(conditions, " AND ")
	}
	return fromClause, whereClause, args
}

func queryLogsWithFTSFallback(
	ctx context.Context,
	search string,
	run func(ftsSearch string) (*sql.Rows, error),
) (*sql.Rows, error) {
	trimmed := strings.TrimSpace(search)
	rows, err := run(trimmed)
	if err != nil && trimmed != "" && ctx.Err() == nil {
		// Fallback to safely quoted FTS5 terms when user search contains punctuation (e.g. hyphens or colons).
		quoted := quoteFTS5Query(trimmed)
		if quoted != "" && quoted != trimmed {
			rows, err = run(quoted)
		}
	}
	return rows, err
}

func parseLogAttributesStrict(raw string) (map[string]any, error) {
	if raw == "{}" {
		return nil, nil
	}
	var attrs map[string]any
	if err := json.Unmarshal([]byte(raw), &attrs); err != nil {
		return nil, fmt.Errorf("malformed log attrs_json: %w", err)
	}
	if attrs == nil {
		return nil, errors.New("malformed log attrs_json: expected JSON object")
	}
	return attrs, nil
}

func alignLogBucketNanos(timestampNanos, stepNanos int64) int64 {
	return (timestampNanos / stepNanos) * stepNanos
}

// QueryLogCounts aggregates matching structured logs into sparse UTC-aligned
// time buckets using the same filter and FTS fallback semantics as QueryLogs.
func (s *Store) QueryLogCounts(ctx context.Context, query model.LogCountQuery) (*model.LogCountResult, error) {
	return s.queryLogCounts(ctx, query, model.QueryOptions{})
}

func (s *Store) queryLogCounts(
	ctx context.Context,
	query model.LogCountQuery,
	opts model.QueryOptions,
) (*model.LogCountResult, error) {
	if query.From.IsZero() || query.To.IsZero() {
		return nil, errors.New("log count query requires non-zero 'from' and 'to' timestamps")
	}
	from := query.From.UTC()
	to := query.To.UTC()
	if to.Before(from) {
		return nil, errors.New("invalid log count query window: 'to' must not be before 'from'")
	}
	if query.Step <= 0 {
		return nil, errors.New("log count query 'step' must be positive")
	}

	step := max(query.Step, minLogCountStep)
	stepNanos := int64(step)

	filter, err := s.buildLogFilterFromCountQuery(query, from, to)
	if err != nil {
		return nil, err
	}
	filter.exclusiveTo = opts.ExclusiveTo

	if maxWindow := s.cfg.MaxQueryWindow; maxWindow > 0 && to.Sub(from) > maxWindow {
		return nil, fmt.Errorf(
			"%w: requested range %s exceeds the maximum query window of %s",
			ErrQueryBudgetExceeded, to.Sub(from).Round(time.Second), maxWindow,
		)
	}
	if err := opts.Budget.CheckWindow(from, to); err != nil {
		return nil, err
	}

	effectiveTo := to
	if opts.ExclusiveTo {
		if !to.After(from) {
			return &model.LogCountResult{
				From:   from,
				To:     to,
				Step:   step,
				Points: []model.LogCountPoint{},
			}, nil
		}
		effectiveTo = to.Add(-time.Nanosecond)
	}

	fromBucketIndex := from.UnixNano() / stepNanos
	toBucketIndex := effectiveTo.UnixNano() / stepNanos
	bucketsInRange := (toBucketIndex - fromBucketIndex) + 1
	maxPoints := s.cfg.MaxQueryPoints
	effectiveMaxPoints := maxPoints
	if opts.Budget != nil {
		if budgetMax := opts.Budget.Limits().MaxPoints; budgetMax > 0 && (effectiveMaxPoints <= 0 || budgetMax < effectiveMaxPoints) {
			effectiveMaxPoints = budgetMax
		}
	}
	if effectiveMaxPoints > 0 && bucketsInRange > int64(effectiveMaxPoints) {
		return nil, fmt.Errorf(
			"%w: %d time buckets exceeds the maximum of %d points; widen 'step' or narrow the range",
			ErrQueryBudgetExceeded, bucketsInRange, effectiveMaxPoints,
		)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	result := &model.LogCountResult{
		From:   from,
		To:     to,
		Step:   step,
		Points: []model.LogCountPoint{},
	}

	days, err := s.partitionDaysInRange(from, effectiveTo)
	if err != nil {
		return nil, err
	}
	if len(days) == 0 {
		return result, nil
	}

	// Process partitions oldest-first for deterministic scan order.
	slices.Reverse(days)

	countsByBucket := make(map[int64]int64)
	var total int64

	for _, day := range days {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dayTotal, partErr := s.queryLogCountsInPartition(ctx, day, filter, stepNanos, maxPoints, opts.Budget, countsByBucket)
		if partErr != nil {
			if errors.Is(partErr, errQueryPointBudget) {
				return nil, fmt.Errorf(
					"%w: result exceeds the maximum of %d points; widen 'step' or narrow the range",
					ErrQueryBudgetExceeded, maxPoints,
				)
			}
			if errors.Is(partErr, ErrQueryBudgetExceeded) {
				return nil, partErr
			}
			if errors.Is(partErr, context.Canceled) || errors.Is(partErr, context.DeadlineExceeded) {
				return nil, partErr
			}
			return nil, fmt.Errorf("query log counts partition %q: %w", day, partErr)
		}
		total += dayTotal
	}

	if len(countsByBucket) == 0 {
		return result, nil
	}

	timestamps := make([]int64, 0, len(countsByBucket))
	for bucketNanos := range countsByBucket {
		timestamps = append(timestamps, bucketNanos)
	}
	slices.Sort(timestamps)

	points := make([]model.LogCountPoint, 0, len(timestamps))
	for _, bucketNanos := range timestamps {
		points = append(points, model.LogCountPoint{
			Timestamp: time.Unix(0, bucketNanos).UTC(),
			Count:     countsByBucket[bucketNanos],
		})
	}
	result.Points = points
	result.Total = total
	return result, nil
}

func (s *Store) queryLogCountsInPartition(
	ctx context.Context,
	day string,
	filter logFilterSpec,
	stepNanos int64,
	maxPoints int,
	budget *model.QueryBudget,
	countsByBucket map[int64]int64,
) (int64, error) {
	var dayTotal int64
	err := s.withReadPartition(day, func(db *sql.DB) error {
		if len(filter.attributes) == 0 {
			rows, queryErr := queryLogsWithFTSFallback(ctx, filter.search, func(ftsSearch string) (*sql.Rows, error) {
				return runLogCountSQLQuery(ctx, db, filter, ftsSearch, stepNanos)
			})
			if queryErr != nil {
				return queryErr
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

				var (
					bucketNanos int64
					count       int64
				)
				if scanErr := rows.Scan(&bucketNanos, &count); scanErr != nil {
					return scanErr
				}
				if count <= 0 {
					continue
				}
				if _, exists := countsByBucket[bucketNanos]; !exists {
					if maxPoints > 0 && len(countsByBucket)+1 > maxPoints {
						return errQueryPointBudget
					}
					if len(countsByBucket) == 0 {
						if err := budget.ChargeMatchedSeries(1); err != nil {
							return err
						}
					}
					if err := budget.ChargePoints(1); err != nil {
						return err
					}
				}
				countsByBucket[bucketNanos] += count
				dayTotal += count
			}
			return rows.Err()
		}

		rows, queryErr := queryLogsWithFTSFallback(ctx, filter.search, func(ftsSearch string) (*sql.Rows, error) {
			return runLogCountAttrScanQuery(ctx, db, filter, ftsSearch)
		})
		if queryErr != nil {
			return queryErr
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

			var (
				timestampNanos int64
				attrsJSON      string
			)
			if scanErr := rows.Scan(&timestampNanos, &attrsJSON); scanErr != nil {
				return scanErr
			}
			attrs, parseErr := parseLogAttributesStrict(attrsJSON)
			if parseErr != nil {
				return parseErr
			}
			if !matchesLogAttributes(attrs, filter.attributes) {
				continue
			}

			bucketNanos := alignLogBucketNanos(timestampNanos, stepNanos)
			if _, exists := countsByBucket[bucketNanos]; !exists {
				if maxPoints > 0 && len(countsByBucket)+1 > maxPoints {
					return errQueryPointBudget
				}
				if len(countsByBucket) == 0 {
					if err := budget.ChargeMatchedSeries(1); err != nil {
						return err
					}
				}
				if err := budget.ChargePoints(1); err != nil {
					return err
				}
			}
			countsByBucket[bucketNanos]++
			dayTotal++
		}
		return rows.Err()
	})
	return dayTotal, err
}

func runLogCountSQLQuery(
	ctx context.Context,
	db *sql.DB,
	filter logFilterSpec,
	ftsSearch string,
	stepNanos int64,
) (*sql.Rows, error) {
	fromClause, whereClause, filterArgs := buildLogFilterSQL(filter, ftsSearch)
	args := make([]any, 0, 2+len(filterArgs))
	args = append(args, stepNanos, stepNanos)
	args = append(args, filterArgs...)
	querySQL := `SELECT (l.ts_ns / ?) * ? AS bucket_ns, COUNT(*) ` + fromClause + whereClause + ` GROUP BY bucket_ns`
	return db.QueryContext(ctx, querySQL, args...)
}

func runLogCountAttrScanQuery(
	ctx context.Context,
	db *sql.DB,
	filter logFilterSpec,
	ftsSearch string,
) (*sql.Rows, error) {
	fromClause, whereClause, filterArgs := buildLogFilterSQL(filter, ftsSearch)
	querySQL := `SELECT l.ts_ns, l.attrs_json ` + fromClause + whereClause
	return db.QueryContext(ctx, querySQL, filterArgs...)
}
