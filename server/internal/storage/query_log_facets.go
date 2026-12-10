// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/logpredicate"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	// DefaultLogFacetFieldLimit is the default maximum number of facet fields
	// returned by QueryLogFacets when FieldLimit is omitted or zero.
	DefaultLogFacetFieldLimit = 32
	// MaxLogFacetFieldLimit is the hard upper bound for FieldLimit.
	MaxLogFacetFieldLimit = 100
	// DefaultLogFacetValueLimit is the default maximum number of values per facet
	// field returned by QueryLogFacets when ValueLimit is omitted or zero.
	DefaultLogFacetValueLimit = 20
	// MaxLogFacetValueLimit is the hard upper bound for ValueLimit.
	MaxLogFacetValueLimit = 100
)

var discoverablePromotedFacetFields = [...]string{
	"service",
	"environment",
	"server_id",
	"release",
}

type facetFieldAccumulator struct {
	key          string
	kind         model.LogFacetFieldKind
	constrained  bool
	matchingLogs int64
	values       map[string]int64
}

type logFacetAggregator struct {
	maxScanRows       int
	maxDistinctValues int
	scannedRows       int
	distinctValues    int
	matchingLogs      int64
	promoted          [len(discoverablePromotedFacetFields)]facetFieldAccumulator
	attributes        map[string]*facetFieldAccumulator
}

func newLogFacetAggregator(maxScanRows, maxDistinctValues int, predicates *logpredicate.CompiledSet) *logFacetAggregator {
	agg := &logFacetAggregator{
		maxScanRows:       maxScanRows,
		maxDistinctValues: maxDistinctValues,
		attributes:        make(map[string]*facetFieldAccumulator),
	}
	for index, key := range discoverablePromotedFacetFields {
		agg.promoted[index] = facetFieldAccumulator{
			key:  key,
			kind: model.LogFacetFieldPromoted,
		}
	}
	if predicates != nil {
		for _, pred := range predicates.Compiled() {
			switch pred.Kind() {
			case model.LogPredicateFieldPromoted:
				for index, key := range discoverablePromotedFacetFields {
					if pred.Field() == key {
						agg.promoted[index].constrained = true
						break
					}
				}
			case model.LogPredicateFieldAttribute:
				attrKey := pred.AttributeKey()
				if attrKey != "" {
					agg.attributes[attrKey] = &facetFieldAccumulator{
						key:         attrKey,
						kind:        model.LogFacetFieldAttribute,
						constrained: true,
					}
				}
			}
		}
	}
	return agg
}

func (a *logFacetAggregator) chargeScannedRow() error {
	a.scannedRows++
	if a.maxScanRows > 0 && a.scannedRows > a.maxScanRows {
		return fmt.Errorf(
			"%w: log facet scan exceeded maximum of %d scanned rows; narrow the time window or add filters",
			ErrQueryBudgetExceeded, a.maxScanRows,
		)
	}
	return nil
}

func (a *logFacetAggregator) chargeDistinctValue() error {
	if a.maxDistinctValues > 0 && a.distinctValues+1 > a.maxDistinctValues {
		return fmt.Errorf(
			"%w: log facet scan exceeded maximum of %d distinct values; narrow the time window or add filters",
			ErrQueryBudgetExceeded, a.maxDistinctValues,
		)
	}
	a.distinctValues++
	return nil
}

func (a *logFacetAggregator) addPromotedValue(index int, value string) error {
	if value == "" {
		return nil
	}
	field := &a.promoted[index]
	if _, exists := field.values[value]; !exists {
		if err := a.chargeDistinctValue(); err != nil {
			return err
		}
		if field.values == nil {
			field.values = make(map[string]int64)
		}
	}
	field.matchingLogs++
	field.values[value]++
	return nil
}

func (a *logFacetAggregator) addAttributeValue(key, value string) error {
	if key == "" || value == "" {
		return nil
	}
	field, exists := a.attributes[key]
	if !exists {
		if err := a.chargeDistinctValue(); err != nil {
			return err
		}
		field = &facetFieldAccumulator{
			key:    key,
			kind:   model.LogFacetFieldAttribute,
			values: make(map[string]int64, 1),
		}
		a.attributes[key] = field
	} else if _, valueExists := field.values[value]; !valueExists {
		if err := a.chargeDistinctValue(); err != nil {
			return err
		}
		if field.values == nil {
			field.values = make(map[string]int64, 1)
		}
	}
	field.matchingLogs++
	field.values[value]++
	return nil
}

func (a *logFacetAggregator) recordMatch(record model.LogRecord, attrs map[string]any) error {
	a.matchingLogs++
	if err := a.addPromotedValue(0, record.Service); err != nil {
		return err
	}
	if err := a.addPromotedValue(1, record.Environment); err != nil {
		return err
	}
	if err := a.addPromotedValue(2, record.ServerID); err != nil {
		return err
	}
	if err := a.addPromotedValue(3, record.Release); err != nil {
		return err
	}
	for attrKey, rawVal := range attrs {
		if attrKey == "" || rawVal == nil {
			continue
		}
		stringVal := logpredicate.StringifyAttributeValue(rawVal)
		if stringVal == "" {
			continue
		}
		if err := a.addAttributeValue(attrKey, stringVal); err != nil {
			return err
		}
	}
	return nil
}

func (a *logFacetAggregator) materialize(
	from, to time.Time,
	fieldLimit, valueLimit int,
) *model.LogFacetsResponse {
	if a.matchingLogs == 0 {
		return &model.LogFacetsResponse{
			From:            from,
			To:              to,
			MatchingLogs:    0,
			Fields:          []model.LogFacetField{},
			FieldsTruncated: false,
		}
	}

	ordered := make([]*facetFieldAccumulator, 0, len(a.promoted)+len(a.attributes))
	for index := range a.promoted {
		if a.promoted[index].matchingLogs > 0 || a.promoted[index].constrained {
			ordered = append(ordered, &a.promoted[index])
		}
	}

	if len(a.attributes) > 0 {
		attrFields := make([]*facetFieldAccumulator, 0, len(a.attributes))
		for _, field := range a.attributes {
			if field.matchingLogs > 0 || field.constrained {
				attrFields = append(attrFields, field)
			}
		}
		slices.SortFunc(attrFields, func(left, right *facetFieldAccumulator) int {
			if diff := cmp.Compare(right.matchingLogs, left.matchingLogs); diff != 0 {
				return diff
			}
			return strings.Compare(left.key, right.key)
		})
		ordered = append(ordered, attrFields...)
	}

	fieldsTruncated := len(ordered) > fieldLimit
	if fieldsTruncated {
		ordered = ordered[:fieldLimit]
	}

	fields := make([]model.LogFacetField, 0, len(ordered))
	for _, acc := range ordered {
		values := make([]model.LogFacetValue, 0, len(acc.values))
		for val, count := range acc.values {
			values = append(values, model.LogFacetValue{
				Value: val,
				Count: count,
			})
		}
		slices.SortFunc(values, func(left, right model.LogFacetValue) int {
			if diff := cmp.Compare(right.Count, left.Count); diff != 0 {
				return diff
			}
			return strings.Compare(left.Value, right.Value)
		})
		valuesTruncated := len(values) > valueLimit
		if valuesTruncated {
			values = values[:valueLimit]
		}
		fields = append(fields, model.LogFacetField{
			Key:             acc.key,
			Kind:            acc.kind,
			MatchingLogs:    acc.matchingLogs,
			Values:          values,
			ValuesTruncated: valuesTruncated,
		})
	}

	return &model.LogFacetsResponse{
		From:            from,
		To:              to,
		MatchingLogs:    a.matchingLogs,
		Fields:          fields,
		FieldsTruncated: fieldsTruncated,
	}
}

// QueryLogFacets discovers bounded, deterministically ordered promoted fields
// and structured attributes with contextual value counts for logs matching query.
func (s *Store) QueryLogFacets(ctx context.Context, query model.LogFacetQuery) (*model.LogFacetsResponse, error) {
	fieldLimit := query.FieldLimit
	if fieldLimit < 0 {
		return nil, fmt.Errorf("%w: field_limit must be non-negative", ErrInvalidQuery)
	}
	if fieldLimit == 0 {
		fieldLimit = DefaultLogFacetFieldLimit
	}
	if fieldLimit > MaxLogFacetFieldLimit {
		return nil, fmt.Errorf("%w: field_limit %d exceeds maximum of %d", ErrInvalidQuery, fieldLimit, MaxLogFacetFieldLimit)
	}

	valueLimit := query.ValueLimit
	if valueLimit < 0 {
		return nil, fmt.Errorf("%w: value_limit must be non-negative", ErrInvalidQuery)
	}
	if valueLimit == 0 {
		valueLimit = DefaultLogFacetValueLimit
	}
	if valueLimit > MaxLogFacetValueLimit {
		return nil, fmt.Errorf("%w: value_limit %d exceeds maximum of %d", ErrInvalidQuery, valueLimit, MaxLogFacetValueLimit)
	}

	now := s.currentTimeUTC()
	to := query.To.UTC()
	from := query.From.UTC()
	if to.IsZero() {
		to = now
	}
	if from.IsZero() {
		from = to.Add(-time.Hour)
	}
	if to.Before(from) {
		return nil, fmt.Errorf(
			"%w: query window is reversed (from=%s, to=%s)",
			ErrInvalidQuery, from.Format(time.RFC3339Nano), to.Format(time.RFC3339Nano),
		)
	}

	filter, err := s.buildLogFilterFromLogQuery(model.LogQuery{
		Project:     query.Project,
		From:        from,
		To:          to,
		Search:      query.Search,
		Levels:      query.Levels,
		Service:     query.Service,
		ServerID:    query.ServerID,
		Environment: query.Environment,
		Release:     query.Release,
		TraceID:     query.TraceID,
		Attributes:  query.Attributes,
		Predicates:  query.Predicates,
	})
	if err != nil {
		return nil, err
	}

	if maxWindow := s.cfg.MaxQueryWindow; maxWindow > 0 && to.Sub(from) > maxWindow {
		return nil, fmt.Errorf(
			"%w: requested range %s exceeds the maximum query window of %s",
			ErrQueryBudgetExceeded, to.Sub(from).Round(time.Second), maxWindow,
		)
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}

	emptyResponse := &model.LogFacetsResponse{
		From:            from,
		To:              to,
		MatchingLogs:    0,
		Fields:          []model.LogFacetField{},
		FieldsTruncated: false,
	}

	days, err := s.partitionDaysInRange(from, to)
	if err != nil {
		return nil, err
	}
	if len(days) == 0 {
		return emptyResponse, nil
	}

	// Process partitions oldest-first for deterministic scan order.
	slices.Reverse(days)

	maxScanRows := s.cfg.MaxLogFacetScanRows
	if maxScanRows <= 0 {
		maxScanRows = config.DefaultMaxLogFacetScanRows
	}
	maxDistinctValues := s.cfg.MaxLogFacetDistinctValues
	if maxDistinctValues <= 0 {
		maxDistinctValues = config.DefaultMaxLogFacetDistinctValues
	}

	agg := newLogFacetAggregator(maxScanRows, maxDistinctValues, filter.predicates)
	for _, day := range days {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if partErr := s.queryLogFacetsInPartition(ctx, day, filter, agg); partErr != nil {
			if errors.Is(partErr, ErrQueryBudgetExceeded) ||
				errors.Is(partErr, context.Canceled) ||
				errors.Is(partErr, context.DeadlineExceeded) {
				return nil, partErr
			}
			return nil, fmt.Errorf("query log facets partition %q: %w", day, partErr)
		}
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}

	return agg.materialize(from, to, fieldLimit, valueLimit), nil
}

func (s *Store) queryLogFacetsInPartition(
	ctx context.Context,
	day string,
	filter logFilterSpec,
	agg *logFacetAggregator,
) error {
	inspectAttrsBeforeMatch := filter.requiresAttributes()
	return s.withReadPartition(day, func(db *sql.DB) error {
		rows, queryErr := queryLogsWithFTSFallback(ctx, filter.search, func(ftsSearch string) (*sql.Rows, error) {
			return runLogFacetScanQuery(ctx, db, filter, ftsSearch)
		})
		if queryErr != nil {
			return queryErr
		}
		defer func() { _ = rows.Close() }()

		partitionScanned := 0
		for rows.Next() {
			partitionScanned++
			if partitionScanned%queryCancellationCheckRows == 0 {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
			}
			if err := agg.chargeScannedRow(); err != nil {
				return err
			}

			var (
				logID     int64
				record    model.LogRecord
				attrsJSON string
			)
			if scanErr := rows.Scan(
				&logID,
				&record.Service,
				&record.ServerID,
				&record.Environment,
				&record.Release,
				&record.TraceID,
				&attrsJSON,
			); scanErr != nil {
				return scanErr
			}

			var (
				attrs       map[string]any
				attrsParsed bool
			)
			if inspectAttrsBeforeMatch {
				parsedAttrs, parseErr := parseLogAttributesStrict(attrsJSON)
				if parseErr != nil {
					return fmt.Errorf("log id %d: %w", logID, parseErr)
				}
				attrs = parsedAttrs
				attrsParsed = true
				record.Attributes = attrs
			}

			if !filter.predicates.MatchRecord(record) {
				continue
			}

			if !attrsParsed {
				parsedAttrs, parseErr := parseLogAttributesStrict(attrsJSON)
				if parseErr != nil {
					return fmt.Errorf("log id %d: %w", logID, parseErr)
				}
				attrs = parsedAttrs
			}

			if err := agg.recordMatch(record, attrs); err != nil {
				return err
			}
		}
		return rows.Err()
	})
}

func runLogFacetScanQuery(
	ctx context.Context,
	db *sql.DB,
	filter logFilterSpec,
	ftsSearch string,
) (*sql.Rows, error) {
	fromClause, whereClause, filterArgs := buildLogFilterSQL(filter, ftsSearch)
	querySQL := `SELECT l.id, l.service, l.server_id, l.environment, l.release, l.trace_id, l.attrs_json ` + fromClause + whereClause
	return db.QueryContext(ctx, querySQL, filterArgs...)
}
