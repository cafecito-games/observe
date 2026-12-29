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

	sq "github.com/Masterminds/squirrel"

	"github.com/cafecito-games/observe/server/internal/logpredicate"
	"github.com/cafecito-games/observe/server/internal/model"
)

const minLogCountStep = 10 * time.Second

type logFilterSpec struct {
	projectID   string
	from        time.Time
	to          time.Time
	exclusiveTo bool
	hasCursor   bool
	cursor      model.LogCursor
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
	var (
		hasCursor bool
		cursor    model.LogCursor
	)
	if query.Cursor != "" {
		decoded, cursorErr := model.DecodeLogCursor(query.Cursor)
		if cursorErr != nil {
			return logFilterSpec{}, cursorErr
		}
		if !decoded.Legacy || decoded.TimestampNS > 0 {
			hasCursor = true
			cursor = decoded
		}
	}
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
		hasCursor:  hasCursor,
		cursor:     cursor,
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

func applyLogTimeAndCursorFilters(b sq.SelectBuilder, filter logFilterSpec) sq.SelectBuilder {
	if !filter.from.IsZero() {
		b = b.Where("l.ts_ns >= ?", filter.from.UTC().UnixNano())
	}
	if !filter.to.IsZero() {
		if filter.exclusiveTo {
			b = b.Where("l.ts_ns < ?", filter.to.UTC().UnixNano())
		} else {
			b = b.Where("l.ts_ns <= ?", filter.to.UTC().UnixNano())
		}
	}
	if filter.hasCursor {
		if filter.cursor.Legacy {
			b = b.Where("l.ts_ns < ?", filter.cursor.TimestampNS)
		} else {
			b = b.Where(
				"l.ts_ns <= ? AND (l.ts_ns < ? OR l.id < ?)",
				filter.cursor.TimestampNS,
				filter.cursor.TimestampNS,
				filter.cursor.ID,
			)
		}
	}
	return b
}

func applyLogFilterClauses(b sq.SelectBuilder, filter logFilterSpec) sq.SelectBuilder {
	if filter.projectID != "" {
		b = b.Where("l.project_id = ?", filter.projectID)
	}
	b = applyLogTimeAndCursorFilters(b, filter)
	if len(filter.levels) > 0 {
		b = b.Where(sq.Eq{"LOWER(l.level)": filter.levels})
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
				b = b.Where(sq.Eq{column: prefilter.Value})
			case logpredicate.SQLPrefilterNotExact:
				b = b.Where(sq.NotEq{column: prefilter.Value})
			case logpredicate.SQLPrefilterPrefixRange:
				b = b.Where(sq.GtOrEq{column: prefilter.Prefix})
				if prefilter.UpperBound != "" {
					b = b.Where(sq.Lt{column: prefilter.UpperBound})
				}
			case logpredicate.SQLPrefilterNonEmpty:
				b = b.Where(sq.NotEq{column: ""})
			}
		}
	}
	return b
}

func logSelect(filter logFilterSpec) sq.SelectBuilder {
	return applyLogFilterClauses(sq.Select().From("logs l"), filter)
}

func logFTSSelect(filter logFilterSpec, ftsSearch string, minID, maxID int64) sq.SelectBuilder {
	b := sq.Select().
		From("logs_fts").
		JoinClause("CROSS JOIN logs l ON l.id = logs_fts.rowid").
		Where("logs_fts MATCH ?", ftsSearch).
		Where("logs_fts.rowid >= ? AND logs_fts.rowid <= ?", minID, maxID)
	return applyLogFilterClauses(b, filter)
}

func logRowIDRangeQuery(filter logFilterSpec, projectID string) sq.SelectBuilder {
	b := sq.Select("MIN(l.id), MAX(l.id)").
		From("logs l").
		Where("l.project_id = ?", projectID)
	return applyLogTimeAndCursorFilters(b, filter)
}

func listPartitionLogProjects(ctx context.Context, db *sql.DB) ([]string, error) {
	var (
		projects []string
		next     sql.NullString
	)
	if err := db.QueryRowContext(ctx, `SELECT MIN(project_id) FROM logs`).Scan(&next); err != nil {
		return nil, err
	}
	for next.Valid {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		projects = append(projects, next.String)
		prev := next.String
		next = sql.NullString{}
		if err := db.QueryRowContext(ctx, `SELECT MIN(project_id) FROM logs WHERE project_id > ?`, prev).Scan(&next); err != nil {
			return nil, err
		}
	}
	return projects, nil
}

func logWindowRowIDRange(ctx context.Context, db *sql.DB, filter logFilterSpec) (minID int64, maxID int64, ok bool, err error) {
	var projectIDs []string
	if filter.projectID != "" {
		projectIDs = []string{filter.projectID}
	} else {
		projectIDs, err = listPartitionLogProjects(ctx, db)
		if err != nil {
			return 0, 0, false, err
		}
		if len(projectIDs) == 0 {
			return 0, 0, false, nil
		}
	}

	for _, projectID := range projectIDs {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return 0, 0, false, ctxErr
		}
		statement, args, buildErr := logRowIDRangeQuery(filter, projectID).ToSql()
		if buildErr != nil {
			return 0, 0, false, buildErr
		}
		var projMin, projMax sql.NullInt64
		if scanErr := db.QueryRowContext(ctx, statement, args...).Scan(&projMin, &projMax); scanErr != nil {
			return 0, 0, false, scanErr
		}
		if !projMin.Valid || !projMax.Valid {
			continue
		}
		if !ok {
			minID = projMin.Int64
			maxID = projMax.Int64
			ok = true
			continue
		}
		if projMin.Int64 < minID {
			minID = projMin.Int64
		}
		if projMax.Int64 > maxID {
			maxID = projMax.Int64
		}
	}
	return minID, maxID, ok, nil
}

// resolvePartitionFTSSearch validates search against the partition's logs_fts
// virtual table once and returns either the raw expression or its safely quoted
// fallback when raw FTS5 syntax is rejected (e.g. punctuation such as hyphens
// or colons).
func resolvePartitionFTSSearch(ctx context.Context, db *sql.DB, search string) (string, error) {
	trimmed := strings.TrimSpace(search)
	if trimmed == "" {
		return "", nil
	}
	probe := func(expr string) error {
		rows, err := db.QueryContext(ctx, `SELECT 1 FROM logs_fts WHERE logs_fts MATCH ? AND rowid = -1`, expr)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
		}
		return rows.Err()
	}

	err := probe(trimmed)
	if err == nil {
		return trimmed, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	quoted := quoteFTS5Query(trimmed)
	if quoted != "" && quoted != trimmed {
		if quotedErr := probe(quoted); quotedErr == nil {
			return quoted, nil
		} else {
			return "", quotedErr
		}
	}
	return "", err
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
		var (
			ftsSearch string
			minID     int64
			maxID     int64
		)
		if filter.search != "" {
			var resolveErr error
			ftsSearch, resolveErr = resolvePartitionFTSSearch(ctx, db, filter.search)
			if resolveErr != nil {
				return resolveErr
			}
			var hasRows bool
			minID, maxID, hasRows, resolveErr = logWindowRowIDRange(ctx, db, filter)
			if resolveErr != nil {
				return resolveErr
			}
			if !hasRows {
				return nil
			}
		}

		if !filter.requiresGoPostFilter() {
			rows, queryErr := runLogCountSQLQuery(ctx, db, filter, ftsSearch, minID, maxID, stepNanos)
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
		rows, queryErr := runLogCountScanQuery(ctx, db, filter, ftsSearch, minID, maxID)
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

func buildLogCountSQLQuery(filter logFilterSpec, ftsSearch string, minID, maxID, stepNanos int64) sq.SelectBuilder {
	base := logSelect(filter)
	if ftsSearch != "" {
		base = logFTSSelect(filter, ftsSearch, minID, maxID)
	}
	return base.
		Column("(l.ts_ns / ?) * ? AS bucket_ns", stepNanos, stepNanos).
		Column("COUNT(*)").
		GroupBy("bucket_ns")
}

func runLogCountSQLQuery(
	ctx context.Context,
	db *sql.DB,
	filter logFilterSpec,
	ftsSearch string,
	minID, maxID, stepNanos int64,
) (*sql.Rows, error) {
	return queryRows(ctx, db, buildLogCountSQLQuery(filter, ftsSearch, minID, maxID, stepNanos))
}

func buildLogCountScanQuery(filter logFilterSpec, ftsSearch string, minID, maxID int64) sq.SelectBuilder {
	base := logSelect(filter)
	if ftsSearch != "" {
		base = logFTSSelect(filter, ftsSearch, minID, maxID)
	}
	return base.Columns("l.id, l.ts_ns, l.service, l.server_id, l.environment, l.release, l.trace_id, l.attrs_json")
}

func runLogCountScanQuery(
	ctx context.Context,
	db *sql.DB,
	filter logFilterSpec,
	ftsSearch string,
	minID, maxID int64,
) (*sql.Rows, error) {
	return queryRows(ctx, db, buildLogCountScanQuery(filter, ftsSearch, minID, maxID))
}
