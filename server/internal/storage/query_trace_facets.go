// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	// DefaultTraceFacetFieldLimit is the default maximum number of facet fields
	// returned by QueryTraceFacets when FieldLimit is omitted or zero.
	DefaultTraceFacetFieldLimit = 32
	// MaxTraceFacetFieldLimit is the hard upper bound for FieldLimit.
	MaxTraceFacetFieldLimit = 100
	// DefaultTraceFacetValueLimit is the default maximum number of values per
	// facet field returned by QueryTraceFacets when ValueLimit is omitted or zero.
	DefaultTraceFacetValueLimit = 20
	// MaxTraceFacetValueLimit is the hard upper bound for ValueLimit.
	MaxTraceFacetValueLimit = 100
)

const (
	traceFacetPromotedServiceIndex = iota
	traceFacetPromotedEnvironmentIndex
	traceFacetPromotedOperationIndex
	traceFacetPromotedReleaseIndex
	traceFacetPromotedServerIDIndex
	traceFacetPromotedOutcomeIndex
)

var discoverableTracePromotedFacetFields = [...]string{
	"service",
	"environment",
	"operation",
	"release",
	"server_id",
	"outcome",
}

type traceFacetFieldAccumulator struct {
	key            string
	kind           model.TraceFacetFieldKind
	constrained    bool
	matchingTraces int64
	values         map[string]int64
}

type traceFacetAggregator struct {
	distinctBudget facetDistinctBudget
	matchingTraces int64
	promoted       [len(discoverableTracePromotedFacetFields)]traceFacetFieldAccumulator
	tags           map[string]*traceFacetFieldAccumulator
}

func newTraceFacetAggregator(maxDistinctValues int, filter normalizedTraceFilter) *traceFacetAggregator {
	aggregator := &traceFacetAggregator{
		distinctBudget: newFacetDistinctBudget(maxDistinctValues, "trace facet scan"),
		tags:           make(map[string]*traceFacetFieldAccumulator),
	}
	for index, key := range discoverableTracePromotedFacetFields {
		aggregator.promoted[index] = traceFacetFieldAccumulator{
			key:  key,
			kind: model.TraceFacetFieldPromoted,
		}
	}

	if len(filter.services) > 0 {
		aggregator.promoted[traceFacetPromotedServiceIndex].constrained = true
	}
	if filter.environment != "" {
		aggregator.promoted[traceFacetPromotedEnvironmentIndex].constrained = true
	}
	if len(filter.ops) > 0 {
		aggregator.promoted[traceFacetPromotedOperationIndex].constrained = true
	}
	if filter.release != "" {
		aggregator.promoted[traceFacetPromotedReleaseIndex].constrained = true
	}
	if filter.serverID != "" {
		aggregator.promoted[traceFacetPromotedServerIDIndex].constrained = true
	}
	if filter.errorsOnly {
		aggregator.promoted[traceFacetPromotedOutcomeIndex].constrained = true
	}
	for _, tag := range filter.tags {
		if isDiscoverableTraceTagKey(tag.Key) {
			aggregator.tags[tag.Key] = &traceFacetFieldAccumulator{
				key:         tag.Key,
				kind:        model.TraceFacetFieldTag,
				constrained: true,
			}
		}
	}

	return aggregator
}

func isDiscoverableTraceTagKey(key string) bool {
	trimmed := strings.TrimSpace(key)
	return trimmed != "" && trimmed != "trace_id"
}

func (aggregator *traceFacetAggregator) addPromotedValueSet(index int, valueSet map[string]struct{}) error {
	if len(valueSet) == 0 {
		return nil
	}
	field := &aggregator.promoted[index]
	matchedAny := false
	for value := range valueSet {
		if strings.TrimSpace(value) == "" {
			continue
		}
		if _, exists := field.values[value]; !exists {
			if err := aggregator.distinctBudget.charge(); err != nil {
				return err
			}
			if field.values == nil {
				field.values = make(map[string]int64, 1)
			}
		}
		field.values[value]++
		matchedAny = true
	}
	if matchedAny {
		field.matchingTraces++
	}
	return nil
}

func (aggregator *traceFacetAggregator) addPromotedSingleValue(index int, value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	field := &aggregator.promoted[index]
	if _, exists := field.values[value]; !exists {
		if err := aggregator.distinctBudget.charge(); err != nil {
			return err
		}
		if field.values == nil {
			field.values = make(map[string]int64, 1)
		}
	}
	field.values[value]++
	field.matchingTraces++
	return nil
}

func (aggregator *traceFacetAggregator) addTagValues(tagMatches map[string]map[string]struct{}) error {
	for key, rawValues := range tagMatches {
		if !isDiscoverableTraceTagKey(key) || len(rawValues) == 0 {
			continue
		}

		matchedAny := false
		for value := range rawValues {
			if strings.TrimSpace(value) == "" {
				continue
			}
			field, exists := aggregator.tags[key]
			if !exists {
				if err := aggregator.distinctBudget.charge(); err != nil {
					return err
				}
				field = &traceFacetFieldAccumulator{
					key:    key,
					kind:   model.TraceFacetFieldTag,
					values: make(map[string]int64, 1),
				}
				aggregator.tags[key] = field
			} else if _, valueExists := field.values[value]; !valueExists {
				if err := aggregator.distinctBudget.charge(); err != nil {
					return err
				}
				if field.values == nil {
					field.values = make(map[string]int64, 1)
				}
			}
			field.values[value]++
			matchedAny = true
		}

		if matchedAny {
			aggregator.tags[key].matchingTraces++
		}
	}
	return nil
}

func (aggregator *traceFacetAggregator) recordMatch(aggregate *traceAggregate) error {
	aggregator.matchingTraces++

	if err := aggregator.addPromotedValueSet(traceFacetPromotedServiceIndex, aggregate.services); err != nil {
		return err
	}
	if err := aggregator.addPromotedValueSet(traceFacetPromotedEnvironmentIndex, aggregate.environments); err != nil {
		return err
	}
	if err := aggregator.addPromotedValueSet(traceFacetPromotedOperationIndex, aggregate.ops); err != nil {
		return err
	}
	if err := aggregator.addPromotedValueSet(traceFacetPromotedReleaseIndex, aggregate.releases); err != nil {
		return err
	}
	if err := aggregator.addPromotedValueSet(traceFacetPromotedServerIDIndex, aggregate.serverIDs); err != nil {
		return err
	}

	outcome := model.TraceFacetOutcomeOK
	if aggregate.errorCount > 0 {
		outcome = model.TraceFacetOutcomeError
	}
	if err := aggregator.addPromotedSingleValue(traceFacetPromotedOutcomeIndex, outcome); err != nil {
		return err
	}

	return aggregator.addTagValues(aggregate.tagMatches)
}

func (aggregator *traceFacetAggregator) materialize(
	from time.Time,
	to time.Time,
	fieldLimit int,
	valueLimit int,
) *model.TraceFacetsResponse {
	if aggregator.matchingTraces == 0 {
		return &model.TraceFacetsResponse{
			From:            from,
			To:              to,
			MatchingTraces:  0,
			Fields:          []model.TraceFacetField{},
			FieldsTruncated: false,
		}
	}

	ordered := make([]*traceFacetFieldAccumulator, 0, len(aggregator.promoted)+len(aggregator.tags))
	for index := range aggregator.promoted {
		if aggregator.promoted[index].matchingTraces > 0 || aggregator.promoted[index].constrained {
			ordered = append(ordered, &aggregator.promoted[index])
		}
	}

	if len(aggregator.tags) > 0 {
		tagFields := make([]*traceFacetFieldAccumulator, 0, len(aggregator.tags))
		for _, field := range aggregator.tags {
			if field.matchingTraces > 0 || field.constrained {
				tagFields = append(tagFields, field)
			}
		}
		slices.SortFunc(tagFields, func(left, right *traceFacetFieldAccumulator) int {
			if diff := cmp.Compare(right.matchingTraces, left.matchingTraces); diff != 0 {
				return diff
			}
			return strings.Compare(left.key, right.key)
		})
		ordered = append(ordered, tagFields...)
	}

	fieldsTruncated := len(ordered) > fieldLimit
	if fieldsTruncated {
		ordered = ordered[:fieldLimit]
	}

	fields := make([]model.TraceFacetField, 0, len(ordered))
	for _, acc := range ordered {
		values := make([]model.TraceFacetValue, 0, len(acc.values))
		for value, count := range acc.values {
			values = append(values, model.TraceFacetValue{
				Value: value,
				Count: count,
			})
		}
		slices.SortFunc(values, func(left, right model.TraceFacetValue) int {
			if diff := cmp.Compare(right.Count, left.Count); diff != 0 {
				return diff
			}
			return strings.Compare(left.Value, right.Value)
		})
		valuesTruncated := len(values) > valueLimit
		if valuesTruncated {
			values = values[:valueLimit]
		}
		fields = append(fields, model.TraceFacetField{
			Key:             acc.key,
			Kind:            acc.kind,
			MatchingTraces:  acc.matchingTraces,
			Values:          values,
			ValuesTruncated: valuesTruncated,
		})
	}

	return &model.TraceFacetsResponse{
		From:            from,
		To:              to,
		MatchingTraces:  aggregator.matchingTraces,
		Fields:          fields,
		FieldsTruncated: fieldsTruncated,
	}
}

// QueryTraceFacets discovers bounded, deterministically ordered promoted fields
// and transaction tags with contextual per-trace value counts for traces
// matching query.
func (s *Store) QueryTraceFacets(ctx context.Context, query model.TraceFacetQuery) (*model.TraceFacetsResponse, error) {
	maxDistinctValues := s.cfg.MaxTraceFacetDistinctValues
	if maxDistinctValues <= 0 {
		maxDistinctValues = config.DefaultMaxTraceFacetDistinctValues
	}
	return s.queryTraceFacetsWithOptions(ctx, query, s.defaultTraceQueryOptions(), maxDistinctValues)
}

func (s *Store) queryTraceFacetsWithOptions(
	ctx context.Context,
	query model.TraceFacetQuery,
	options traceQueryOptions,
	maxDistinctValues int,
) (*model.TraceFacetsResponse, error) {
	fieldLimit, valueLimit, err := normalizeFacetOutputLimits(
		query.FieldLimit,
		query.ValueLimit,
		DefaultTraceFacetFieldLimit,
		MaxTraceFacetFieldLimit,
		DefaultTraceFacetValueLimit,
		MaxTraceFacetValueLimit,
	)
	if err != nil {
		return nil, err
	}

	filter, err := normalizeTraceFilter(traceFilterInput{
		Project:       query.Project,
		From:          query.From,
		To:            query.To,
		Search:        query.Search,
		Services:      query.Services,
		Environment:   query.Environment,
		Release:       query.Release,
		Ops:           query.Ops,
		ServerID:      query.ServerID,
		ErrorsOnly:    query.ErrorsOnly,
		MinDurationMs: query.MinDurationMs,
		MaxDurationMs: query.MaxDurationMs,
		Tags:          query.Tags,
	}, s.resolveProjectID, s.currentTimeUTC(), s.cfg.MaxQueryWindow)
	if err != nil {
		return nil, err
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}

	scannedRows := 0
	discovered, err := s.discoverCandidateTraceIDs(ctx, candidateDiscoveryRequest{
		projectID:        filter.projectID,
		discoveryFrom:    filter.from,
		discoveryFromNS:  filter.fromNS,
		discoveryTo:      filter.to,
		discoveryToNS:    filter.toNS,
		allowPartialDrop: query.AllowPartial,
	}, options, &scannedRows)
	if err != nil {
		return nil, err
	}

	var coverage *model.TraceQueryCoverage
	if query.AllowPartial {
		coverage = buildTraceQueryCoverage(filter.from, filter.to, discovered)
	}

	if len(discovered.candidateIDs) == 0 {
		return &model.TraceFacetsResponse{
			From:            filter.from,
			To:              filter.to,
			MatchingTraces:  0,
			Fields:          []model.TraceFacetField{},
			FieldsTruncated: false,
			Coverage:        coverage,
		}, nil
	}

	aggregates, err := s.loadTraceAggregates(ctx, filter, discovered.candidateIDs, options, true, &scannedRows)
	if err != nil {
		return nil, err
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}

	aggregator := newTraceFacetAggregator(maxDistinctValues, filter)
	for index, traceID := range discovered.candidateIDs {
		if index%queryCancellationCheckRows == 0 {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
		}
		aggregate := aggregates[traceID]
		if aggregate == nil || !aggregate.matches(filter) {
			continue
		}
		if len(filter.tags) == 0 {
			if tagErr := aggregate.resolveRawTags(); tagErr != nil {
				return nil, tagErr
			}
		}
		if recordErr := aggregator.recordMatch(aggregate); recordErr != nil {
			return nil, recordErr
		}
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}

	response := aggregator.materialize(filter.from, filter.to, fieldLimit, valueLimit)
	response.Coverage = coverage
	return response, nil
}
