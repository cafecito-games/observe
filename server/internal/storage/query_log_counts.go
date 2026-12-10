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

	"github.com/cafecito-games/observe/server/internal/logpredicate"
	"github.com/cafecito-games/observe/server/internal/model"
)

const minLogCountStep = 10 * time.Second

type logFilterSpec struct {
	projectID   string
	from        time.Time
	to          time.Time
	exclusiveTo bool
	cursor      int64
	search      string
	levels      []string
	predicates  *logpredicate.CompiledSet
}

func (f logFilterSpec) requiresGoPostFilter() bool {
	if f.predicates == nil {
		return false
	}
	for _, pred := range f.predicates.Compiled() {
		switch pred.SQLPrefilter().Kind {
		case logpredicate.SQLPrefilterExact,
			logpredicate.SQLPrefilterNotExact,
			logpredicate.SQLPrefilterNonEmpty:
			// Fully enforced by SQLite BINARY comparison on NOT NULL promoted columns.
		default:
			return true
		}
	}
	return false
}

func (f logFilterSpec) requiresAttributes() bool {
	if f.predicates == nil {
		return false
	}
	for _, pred := range f.predicates.Compiled() {
		if pred.Kind() == model.LogPredicateFieldAttribute {
			return true
		}
	}
	return false
}

func (s *Store) buildLogFilterFromLogQuery(query model.LogQuery) (logFilterSpec, error) {
	compiled, err := logpredicate.CompileLogQuery(query)
	if err != nil {
		return logFilterSpec{}, err
	}
	var levels []string
	if len(query.Levels) > 0 {
		levels = make([]string, 0, len(query.Levels))
		for _, level := range query.Levels {
			levels = append(levels, strings.ToLower(strings.TrimSpace(level)))
		}
	}
	return logFilterSpec{
		projectID:  s.resolveProjectID(query.Project),
		from:       query.From,
		to:         query.To,
		cursor:     query.Cursor,
		search:     strings.TrimSpace(query.Search),
		levels:     levels,
		predicates: compiled,
	}, nil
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

	predicates := make([]model.LogPredicate, 0, len(query.Where)+len(query.Predicates))
	if len(query.Where) > 0 {
		var (
			hasEnv         bool
			envValue       string
			hasEnvironment bool
			environmentVal string
		)
		for _, key := range slices.Sorted(maps.Keys(query.Where)) {
			if err := validateLogFilterKey(key); err != nil {
				return logFilterSpec{}, err
			}
			value := query.Where[key]
			switch key {
			case "service", "server_id", "release", "trace_id":
				predicates = append(predicates, model.LogPredicate{
					Field:    key,
					Kind:     model.LogPredicateFieldPromoted,
					Operator: model.LogPredicateOperatorMatch,
					Value:    value,
				})
			case "env":
				hasEnv = true
				envValue = value
			case "environment":
				hasEnvironment = true
				environmentVal = value
			default:
				if err := logpredicate.ValidateAttributeKey(key); err != nil {
					return logFilterSpec{}, err
				}
				predicates = append(predicates, model.LogPredicate{
					Field:    "attr." + key,
					Kind:     model.LogPredicateFieldAttribute,
					Operator: model.LogPredicateOperatorMatch,
					Value:    value,
				})
			}
		}
		if hasEnv && hasEnvironment && envValue != environmentVal {
			return logFilterSpec{}, fmt.Errorf("conflicting 'env' and 'environment' filters: %q and %q", envValue, environmentVal)
		}
		if hasEnv {
			predicates = append(predicates, model.LogPredicate{
				Field:    "environment",
				Kind:     model.LogPredicateFieldPromoted,
				Operator: model.LogPredicateOperatorMatch,
				Value:    envValue,
			})
		} else if hasEnvironment {
			predicates = append(predicates, model.LogPredicate{
				Field:    "environment",
				Kind:     model.LogPredicateFieldPromoted,
				Operator: model.LogPredicateOperatorMatch,
				Value:    environmentVal,
			})
		}
	}

	predicates = append(predicates, query.Predicates...)
	compiled, err := logpredicate.Compile(predicates)
	if err != nil {
		return logFilterSpec{}, err
	}
	filter.predicates = compiled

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
	if filter.predicates != nil {
		for _, pred := range filter.predicates.Compiled() {
			if pred.Kind() != model.LogPredicateFieldPromoted {
				continue
			}
			column, ok := promotedLogColumnSQL(pred.Field())
			if !ok {
				continue
			}
			prefilter := pred.SQLPrefilter()
			switch prefilter.Kind {
			case logpredicate.SQLPrefilterExact:
				conditions = append(conditions, column+" = ?")
				args = append(args, prefilter.Value)
			case logpredicate.SQLPrefilterNotExact:
				conditions = append(conditions, column+" != ?")
				args = append(args, prefilter.Value)
			case logpredicate.SQLPrefilterPrefixRange:
				conditions = append(conditions, column+" >= ?")
				args = append(args, prefilter.Prefix)
				if prefilter.UpperBound != "" {
					conditions = append(conditions, column+" < ?")
					args = append(args, prefilter.UpperBound)
				}
			case logpredicate.SQLPrefilterNonEmpty:
				conditions = append(conditions, column+" != ''")
			}
		}
	}

	whereClause := ""
	if len(conditions) > 0 {
		whereClause = " WHERE " + strings.Join(conditions, " AND ")
	}
	return fromClause, whereClause, args
}

func promotedLogColumnSQL(field string) (string, bool) {
	switch field {
	case "service":
		return "l.service", true
	case "server_id":
		return "l.server_id", true
	case "environment":
		return "l.environment", true
	case "release":
		return "l.release", true
	case "trace_id":
		return "l.trace_id", true
	default:
		return "", false
	}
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
		if !filter.requiresGoPostFilter() {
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

		inspectAttrs := filter.requiresAttributes()
		rows, queryErr := queryLogsWithFTSFallback(ctx, filter.search, func(ftsSearch string) (*sql.Rows, error) {
			return runLogCountScanQuery(ctx, db, filter, ftsSearch)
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
				logID          int64
				timestampNanos int64
				record         model.LogRecord
				attrsJSON      string
			)
			if scanErr := rows.Scan(
				&logID,
				&timestampNanos,
				&record.Service,
				&record.ServerID,
				&record.Environment,
				&record.Release,
				&record.TraceID,
				&attrsJSON,
			); scanErr != nil {
				return scanErr
			}
			if inspectAttrs {
				attrs, parseErr := parseLogAttributesStrict(attrsJSON)
				if parseErr != nil {
					return fmt.Errorf("log id %d: %w", logID, parseErr)
				}
				record.Attributes = attrs
			}
			if !filter.predicates.MatchRecord(record) {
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

func runLogCountScanQuery(
	ctx context.Context,
	db *sql.DB,
	filter logFilterSpec,
	ftsSearch string,
) (*sql.Rows, error) {
	fromClause, whereClause, filterArgs := buildLogFilterSQL(filter, ftsSearch)
	querySQL := `SELECT l.id, l.ts_ns, l.service, l.server_id, l.environment, l.release, l.trace_id, l.attrs_json ` + fromClause + whereClause
	return db.QueryContext(ctx, querySQL, filterArgs...)
}
