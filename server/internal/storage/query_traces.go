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
	"io"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	// DefaultTraceSummaryLimit is the default page size for QueryTraceSummaries
	// when Limit is omitted or zero.
	DefaultTraceSummaryLimit = 50

	// MaxTraceSummaryLimit is the hard upper bound on page size for
	// QueryTraceSummaries.
	MaxTraceSummaryLimit = 200

	traceBatchLoadChunkSize              = 500
	defaultMaxLegacyTraceDerivationRows  = 2000
	defaultMaxLegacyTraceDerivationBytes = 32 << 20 // 32 MiB
)

type traceQueryOptions struct {
	maxScanRows           int
	maxMaterializedTraces int
	maxLegacyRows         int
	maxLegacyPayloadBytes int64
}

type traceFilterInput struct {
	Project       string
	From          time.Time
	To            time.Time
	Search        string
	Services      []string
	Environment   string
	Release       string
	Ops           []string
	ServerID      string
	ErrorsOnly    bool
	MinDurationMs *float64
	MaxDurationMs *float64
	Tags          []model.TraceTagFilter
}

type normalizedTraceFilter struct {
	projectID     string
	from          time.Time
	to            time.Time
	fromNS        int64
	toNS          int64
	searchLower   string
	services      []string
	serviceSet    map[string]struct{}
	environment   string
	release       string
	ops           []string
	opSet         map[string]struct{}
	serverID      string
	errorsOnly    bool
	minDurationMs *float64
	maxDurationMs *float64
	tags          []model.TraceTagFilter
}

type normalizedTraceSummaryQuery struct {
	normalizedTraceFilter
	limit     int
	hasCursor bool
	cursor    model.TraceCursor
}

func normalizeTraceFilter(
	input traceFilterInput,
	resolveProject func(string) string,
	now time.Time,
	maxWindow time.Duration,
) (normalizedTraceFilter, error) {
	if input.Project != "" && strings.TrimSpace(input.Project) == "" {
		return normalizedTraceFilter{}, fmt.Errorf("%w: project must not be whitespace-only", ErrInvalidQuery)
	}
	projectID := ""
	if resolveProject != nil {
		projectID = resolveProject(input.Project)
	} else {
		projectID = strings.TrimSpace(input.Project)
	}

	services, serviceSet, err := normalizeTraceRepeatedFilter("service", input.Services)
	if err != nil {
		return normalizedTraceFilter{}, err
	}
	ops, opSet, err := normalizeTraceRepeatedFilter("op", input.Ops)
	if err != nil {
		return normalizedTraceFilter{}, err
	}

	environment, err := normalizeTraceOptionalExactFilter("env", input.Environment)
	if err != nil {
		return normalizedTraceFilter{}, err
	}
	release, err := normalizeTraceOptionalExactFilter("release", input.Release)
	if err != nil {
		return normalizedTraceFilter{}, err
	}
	serverID, err := normalizeTraceOptionalExactFilter("server_id", input.ServerID)
	if err != nil {
		return normalizedTraceFilter{}, err
	}

	var minDurationMs *float64
	if input.MinDurationMs != nil {
		value := *input.MinDurationMs
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return normalizedTraceFilter{}, fmt.Errorf("%w: min_ms must be a finite non-negative number", ErrInvalidQuery)
		}
		minDurationMs = &value
	}
	var maxDurationMs *float64
	if input.MaxDurationMs != nil {
		value := *input.MaxDurationMs
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return normalizedTraceFilter{}, fmt.Errorf("%w: max_ms must be a finite non-negative number", ErrInvalidQuery)
		}
		maxDurationMs = &value
	}
	if minDurationMs != nil && maxDurationMs != nil && *minDurationMs > *maxDurationMs {
		return normalizedTraceFilter{}, fmt.Errorf(
			"%w: min_ms (%g) exceeds max_ms (%g)",
			ErrInvalidQuery, *minDurationMs, *maxDurationMs,
		)
	}

	tags, err := model.NormalizeTraceTagFilters(input.Tags)
	if err != nil {
		return normalizedTraceFilter{}, err
	}

	to := input.To.UTC()
	from := input.From.UTC()
	if to.IsZero() {
		to = now.UTC()
	}
	if from.IsZero() {
		from = to.Add(-time.Hour)
	}
	if to.Before(from) {
		return normalizedTraceFilter{}, fmt.Errorf(
			"%w: query window is reversed (from=%s, to=%s)",
			ErrInvalidQuery, from.Format(time.RFC3339Nano), to.Format(time.RFC3339Nano),
		)
	}
	fromNS, err := timeToSafeUnixNano(from)
	if err != nil {
		return normalizedTraceFilter{}, fmt.Errorf("%w: invalid from timestamp: %v", ErrInvalidQuery, err)
	}
	toNS, err := timeToSafeUnixNano(to)
	if err != nil {
		return normalizedTraceFilter{}, fmt.Errorf("%w: invalid to timestamp: %v", ErrInvalidQuery, err)
	}
	if maxWindow > 0 && to.Sub(from) > maxWindow {
		return normalizedTraceFilter{}, fmt.Errorf(
			"%w: requested range %s exceeds the maximum query window of %s",
			ErrQueryBudgetExceeded, to.Sub(from).Round(time.Second), maxWindow,
		)
	}

	return normalizedTraceFilter{
		projectID:     projectID,
		from:          from,
		to:            to,
		fromNS:        fromNS,
		toNS:          toNS,
		searchLower:   strings.ToLower(strings.TrimSpace(input.Search)),
		services:      services,
		serviceSet:    serviceSet,
		environment:   environment,
		release:       release,
		ops:           ops,
		opSet:         opSet,
		serverID:      serverID,
		errorsOnly:    input.ErrorsOnly,
		minDurationMs: minDurationMs,
		maxDurationMs: maxDurationMs,
		tags:          tags,
	}, nil
}

func normalizeTraceSummaryQuery(
	query model.TraceSummaryQuery,
	resolveProject func(string) string,
	now time.Time,
	maxWindow time.Duration,
) (normalizedTraceSummaryQuery, error) {
	limit := query.Limit
	if limit < 0 {
		return normalizedTraceSummaryQuery{}, fmt.Errorf("%w: limit must be non-negative", ErrInvalidQuery)
	}
	if limit == 0 {
		limit = DefaultTraceSummaryLimit
	}
	if limit > MaxTraceSummaryLimit {
		return normalizedTraceSummaryQuery{}, fmt.Errorf(
			"%w: limit %d exceeds maximum of %d",
			ErrInvalidQuery, limit, MaxTraceSummaryLimit,
		)
	}

	var (
		hasCursor bool
		cursor    model.TraceCursor
	)
	if query.Cursor != "" {
		decoded, cursorErr := model.DecodeTraceCursor(query.Cursor)
		if cursorErr != nil {
			return normalizedTraceSummaryQuery{}, cursorErr
		}
		hasCursor = true
		cursor = decoded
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
	}, resolveProject, now, maxWindow)
	if err != nil {
		return normalizedTraceSummaryQuery{}, err
	}

	return normalizedTraceSummaryQuery{
		normalizedTraceFilter: filter,
		limit:                 limit,
		hasCursor:             hasCursor,
		cursor:                cursor,
	}, nil
}

func normalizeTraceRepeatedFilter(fieldName string, values []string) ([]string, map[string]struct{}, error) {
	if len(values) == 0 {
		return nil, nil, nil
	}
	set := make(map[string]struct{}, len(values))
	normalized := make([]string, 0, len(values))
	for _, raw := range values {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil, nil, fmt.Errorf("%w: %s filter value must not be empty", ErrInvalidQuery, fieldName)
		}
		if _, exists := set[trimmed]; !exists {
			set[trimmed] = struct{}{}
			normalized = append(normalized, trimmed)
		}
	}
	slices.Sort(normalized)
	return normalized, set, nil
}

func normalizeTraceOptionalExactFilter(fieldName, raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: %s filter value must not be empty", ErrInvalidQuery, fieldName)
	}
	return trimmed, nil
}

type traceRawTagsEntry struct {
	partitionDay string
	eventID      string
	rawJSON      string
}

type traceContributionRow struct {
	partitionDay string
	eventID      string
	traceID      string
	endNS        int64
	projectID    string
	name         string
	op           string
	serverID     string
	environment  string
	release      string
	spanCount    int
	tags         map[string]string
	rawTagsJSON  string
	hasRawTags   bool
	contribution transactionContribution
}

type traceAggregate struct {
	traceID          string
	seenEvents       map[string]struct{}
	hasRep           bool
	repStartNS       int64
	repEventID       string
	repProjectID     string
	repName          string
	repEnvironment   string
	repRelease       string
	minStartNS       int64
	lastActivityNS   int64
	spanCount        int
	transactionCount int
	errorCount       int
	services         map[string]struct{}
	environments     map[string]struct{}
	releases         map[string]struct{}
	ops              map[string]struct{}
	serverIDs        map[string]struct{}
	matchedSearch    bool
	tagMatches       map[string]map[string]struct{}
	rawTags          []traceRawTagsEntry
}

func newTraceAggregate(traceID string) *traceAggregate {
	return &traceAggregate{
		traceID:      traceID,
		seenEvents:   make(map[string]struct{}),
		services:     make(map[string]struct{}),
		environments: make(map[string]struct{}),
		releases:     make(map[string]struct{}),
		ops:          make(map[string]struct{}),
		serverIDs:    make(map[string]struct{}),
	}
}

func (aggregate *traceAggregate) addRow(row traceContributionRow, searchLower string) {
	if _, alreadySeen := aggregate.seenEvents[row.eventID]; alreadySeen {
		return
	}
	aggregate.seenEvents[row.eventID] = struct{}{}

	startNS := row.contribution.StartNS()
	if !aggregate.hasRep ||
		startNS < aggregate.repStartNS ||
		(startNS == aggregate.repStartNS && row.eventID < aggregate.repEventID) {
		aggregate.hasRep = true
		aggregate.repStartNS = startNS
		aggregate.repEventID = row.eventID
		aggregate.repProjectID = row.projectID
		aggregate.repName = row.name
		aggregate.repEnvironment = row.environment
		aggregate.repRelease = row.release
	}

	if aggregate.transactionCount == 0 || startNS < aggregate.minStartNS {
		aggregate.minStartNS = startNS
	}
	if aggregate.transactionCount == 0 || row.endNS > aggregate.lastActivityNS {
		aggregate.lastActivityNS = row.endNS
	}

	aggregate.transactionCount++
	aggregate.spanCount += row.spanCount
	aggregate.errorCount += row.contribution.ErrorCount()

	for _, service := range row.contribution.Services() {
		aggregate.services[service] = struct{}{}
	}
	if trimmedEnv := strings.TrimSpace(row.environment); trimmedEnv != "" {
		aggregate.environments[trimmedEnv] = struct{}{}
	}
	if trimmedRelease := strings.TrimSpace(row.release); trimmedRelease != "" {
		aggregate.releases[trimmedRelease] = struct{}{}
	}
	if trimmedOp := strings.TrimSpace(row.op); trimmedOp != "" {
		aggregate.ops[trimmedOp] = struct{}{}
	}
	if trimmedServer := strings.TrimSpace(row.serverID); trimmedServer != "" {
		aggregate.serverIDs[trimmedServer] = struct{}{}
	}
	if searchLower != "" && !aggregate.matchedSearch && strings.Contains(strings.ToLower(row.name), searchLower) {
		aggregate.matchedSearch = true
	}
	if len(row.tags) > 0 {
		aggregate.mergeTags(row.tags)
	}
	if row.hasRawTags {
		aggregate.rawTags = append(aggregate.rawTags, traceRawTagsEntry{
			partitionDay: row.partitionDay,
			eventID:      row.eventID,
			rawJSON:      row.rawTagsJSON,
		})
	}
}

func (aggregate *traceAggregate) mergeTags(tags map[string]string) {
	if len(tags) == 0 {
		return
	}
	if aggregate.tagMatches == nil {
		aggregate.tagMatches = make(map[string]map[string]struct{}, len(tags))
	}
	for key, value := range tags {
		values, exists := aggregate.tagMatches[key]
		if !exists {
			values = make(map[string]struct{}, 1)
			aggregate.tagMatches[key] = values
		}
		values[value] = struct{}{}
	}
}

func (aggregate *traceAggregate) resolveRawTags() error {
	for _, entry := range aggregate.rawTags {
		parsedTags, err := decodeStrictTransactionTagsJSON(entry.partitionDay, entry.eventID, entry.rawJSON)
		if err != nil {
			return err
		}
		aggregate.mergeTags(parsedTags)
	}
	aggregate.rawTags = nil
	return nil
}

func (aggregate *traceAggregate) durationMs() float64 {
	durationNS := aggregate.lastActivityNS - aggregate.minStartNS
	if durationNS <= 0 {
		return 0
	}
	return float64(durationNS) / 1_000_000
}

func (aggregate *traceAggregate) matches(filter normalizedTraceFilter) bool {
	if filter.searchLower != "" && !aggregate.matchedSearch {
		return false
	}
	if len(filter.serviceSet) > 0 && !intersectsStringSet(aggregate.services, filter.serviceSet) {
		return false
	}
	if len(filter.opSet) > 0 && !intersectsStringSet(aggregate.ops, filter.opSet) {
		return false
	}
	if filter.environment != "" {
		if _, ok := aggregate.environments[filter.environment]; !ok {
			return false
		}
	}
	if filter.release != "" {
		if _, ok := aggregate.releases[filter.release]; !ok {
			return false
		}
	}
	if filter.serverID != "" {
		if _, ok := aggregate.serverIDs[filter.serverID]; !ok {
			return false
		}
	}
	if filter.errorsOnly && aggregate.errorCount == 0 {
		return false
	}
	durationMs := aggregate.durationMs()
	if filter.minDurationMs != nil && durationMs < *filter.minDurationMs {
		return false
	}
	if filter.maxDurationMs != nil && durationMs > *filter.maxDurationMs {
		return false
	}
	for _, tag := range filter.tags {
		values, exists := aggregate.tagMatches[tag.Key]
		if !exists {
			return false
		}
		if _, ok := values[tag.Value]; !ok {
			return false
		}
	}
	return true
}

func (aggregate *traceAggregate) summary() model.TraceSummary {
	services := make([]string, 0, len(aggregate.services))
	for service := range aggregate.services {
		services = append(services, service)
	}
	slices.Sort(services)

	return model.TraceSummary{
		TraceID:          aggregate.traceID,
		ProjectID:        aggregate.repProjectID,
		Name:             aggregate.repName,
		StartedAt:        time.Unix(0, aggregate.minStartNS).UTC(),
		LastActivityAt:   time.Unix(0, aggregate.lastActivityNS).UTC(),
		DurationMs:       aggregate.durationMs(),
		Services:         services,
		SpanCount:        aggregate.spanCount,
		TransactionCount: aggregate.transactionCount,
		ErrorCount:       aggregate.errorCount,
		Environment:      aggregate.repEnvironment,
		Release:          aggregate.repRelease,
	}
}

func intersectsStringSet(have, want map[string]struct{}) bool {
	if len(have) > len(want) {
		have, want = want, have
	}
	for value := range have {
		if _, ok := want[value]; ok {
			return true
		}
	}
	return false
}

func isAfterTraceCursor(lastActivityNS int64, traceID string, cursor model.TraceCursor) bool {
	if lastActivityNS < cursor.LastActivityNS {
		return true
	}
	if lastActivityNS == cursor.LastActivityNS && traceID > cursor.TraceID {
		return true
	}
	return false
}

func (s *Store) defaultTraceQueryOptions() traceQueryOptions {
	maxScanRows := s.cfg.MaxTraceScanRows
	if maxScanRows <= 0 {
		maxScanRows = config.DefaultMaxTraceScanRows
	}
	maxMaterializedTraces := s.cfg.MaxTraceMaterializedTraces
	if maxMaterializedTraces <= 0 {
		maxMaterializedTraces = config.DefaultMaxTraceMaterializedTraces
	}
	return traceQueryOptions{
		maxScanRows:           maxScanRows,
		maxMaterializedTraces: maxMaterializedTraces,
		maxLegacyRows:         defaultMaxLegacyTraceDerivationRows,
		maxLegacyPayloadBytes: defaultMaxLegacyTraceDerivationBytes,
	}
}

// QueryTraceSummaries returns one deterministic summary per retained distributed
// trace matching query, ordered by (last_activity_ns DESC, trace_id ASC) with
// opaque keyset cursor pagination.
func (s *Store) QueryTraceSummaries(ctx context.Context, query model.TraceSummaryQuery) (*model.TracePage, error) {
	return s.queryTraceSummariesWithOptions(ctx, query, s.defaultTraceQueryOptions())
}

func (s *Store) queryTraceSummariesWithOptions(
	ctx context.Context,
	query model.TraceSummaryQuery,
	options traceQueryOptions,
) (*model.TracePage, error) {
	normalized, err := normalizeTraceSummaryQuery(query, s.resolveProjectID, s.currentTimeUTC(), s.cfg.MaxQueryWindow)
	if err != nil {
		return nil, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}

	emptyPage := &model.TracePage{
		Traces:  []model.TraceSummary{},
		HasMore: false,
	}

	scannedRows := 0
	candidateIDs, err := s.discoverCandidateTraceIDs(ctx, normalized, options, &scannedRows)
	if err != nil {
		return nil, err
	}
	if len(candidateIDs) == 0 {
		return emptyPage, nil
	}

	aggregates, err := s.loadTraceAggregates(ctx, normalized.normalizedTraceFilter, candidateIDs, options, false, &scannedRows)
	if err != nil {
		return nil, err
	}

	type rankedTrace struct {
		lastActivityNS int64
		summary        model.TraceSummary
	}
	matched := make([]rankedTrace, 0, min(len(aggregates), normalized.limit+1))
	for _, aggregate := range aggregates {
		if !aggregate.matches(normalized.normalizedTraceFilter) {
			continue
		}
		if normalized.hasCursor && !isAfterTraceCursor(aggregate.lastActivityNS, aggregate.traceID, normalized.cursor) {
			continue
		}
		matched = append(matched, rankedTrace{
			lastActivityNS: aggregate.lastActivityNS,
			summary:        aggregate.summary(),
		})
	}

	slices.SortFunc(matched, func(left, right rankedTrace) int {
		if left.lastActivityNS != right.lastActivityNS {
			return cmp.Compare(right.lastActivityNS, left.lastActivityNS)
		}
		return cmp.Compare(left.summary.TraceID, right.summary.TraceID)
	})

	hasMore := len(matched) > normalized.limit
	if hasMore {
		matched = matched[:normalized.limit]
	}

	summaries := make([]model.TraceSummary, len(matched))
	for index, item := range matched {
		summaries[index] = item.summary
	}

	nextCursor := ""
	if hasMore && len(matched) > 0 {
		last := matched[len(matched)-1]
		cursorStruct := model.TraceCursor{
			Version:        model.TraceCursorVersionCurrent,
			LastActivityNS: last.lastActivityNS,
			TraceID:        last.summary.TraceID,
		}
		if normalized.hasCursor && !isAfterTraceCursor(cursorStruct.LastActivityNS, cursorStruct.TraceID, normalized.cursor) {
			return nil, fmt.Errorf("%w: non-advancing trace cursor", ErrInvalidQuery)
		}
		encoded, encodeErr := model.EncodeTraceCursor(cursorStruct)
		if encodeErr != nil {
			return nil, encodeErr
		}
		nextCursor = encoded
	}

	return &model.TracePage{
		Traces:     summaries,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

func (s *Store) discoverCandidateTraceIDs(
	ctx context.Context,
	query normalizedTraceSummaryQuery,
	options traceQueryOptions,
	scannedRows *int,
) ([]string, error) {
	effectiveTo := query.to
	if query.hasCursor {
		cursorTime := time.Unix(0, query.cursor.LastActivityNS).UTC()
		if cursorTime.Before(effectiveTo) {
			effectiveTo = cursorTime
		}
	}
	if effectiveTo.Before(query.from) {
		return nil, nil
	}

	windowDays, err := s.partitionDaysInRange(query.from, effectiveTo)
	if err != nil {
		return nil, err
	}
	if len(windowDays) == 0 {
		return nil, nil
	}

	candidateSet := make(map[string]struct{})
	for _, day := range windowDays {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			conds := []string{"trace_id != ''", "ts_ns >= ?", "ts_ns <= ?"}
			args := []any{query.fromNS, query.toNS}
			if query.projectID != "" {
				conds = append(conds, "project_id = ?")
				args = append(args, query.projectID)
			}
			if query.hasCursor {
				conds = append(conds, "(ts_ns < ? OR (ts_ns = ? AND trace_id > ?))")
				args = append(args, query.cursor.LastActivityNS, query.cursor.LastActivityNS, query.cursor.TraceID)
			}

			querySQL := "SELECT trace_id FROM transactions WHERE " + strings.Join(conds, " AND ")
			rows, queryErr := db.QueryContext(ctx, querySQL, args...)
			if queryErr != nil {
				return queryErr
			}
			defer func() { _ = rows.Close() }()

			for rows.Next() {
				*scannedRows++
				if *scannedRows%queryCancellationCheckRows == 0 {
					if ctxErr := ctx.Err(); ctxErr != nil {
						return ctxErr
					}
				}
				if options.maxScanRows > 0 && *scannedRows > options.maxScanRows {
					return fmt.Errorf(
						"%w: trace query exceeded maximum of %d scanned transaction rows; narrow the time window or add filters",
						ErrQueryBudgetExceeded, options.maxScanRows,
					)
				}
				var traceID string
				if scanErr := rows.Scan(&traceID); scanErr != nil {
					return scanErr
				}
				if _, exists := candidateSet[traceID]; exists {
					continue
				}
				if options.maxMaterializedTraces > 0 && len(candidateSet)+1 > options.maxMaterializedTraces {
					return fmt.Errorf(
						"%w: trace query exceeded maximum of %d materialized traces; narrow the time window or add filters",
						ErrQueryBudgetExceeded, options.maxMaterializedTraces,
					)
				}
				candidateSet[traceID] = struct{}{}
			}
			return rows.Err()
		})
		if partErr != nil {
			if errors.Is(partErr, context.Canceled) ||
				errors.Is(partErr, context.DeadlineExceeded) ||
				errors.Is(partErr, ErrQueryBudgetExceeded) {
				return nil, partErr
			}
			return nil, fmt.Errorf("discover candidate traces in partition %q: %w", day, partErr)
		}
	}

	candidateIDs := make([]string, 0, len(candidateSet))
	for traceID := range candidateSet {
		candidateIDs = append(candidateIDs, traceID)
	}
	slices.Sort(candidateIDs)
	return candidateIDs, nil
}

func (s *Store) loadTraceAggregates(
	ctx context.Context,
	filter normalizedTraceFilter,
	candidateIDs []string,
	options traceQueryOptions,
	collectRawTags bool,
	scannedRows *int,
) (map[string]*traceAggregate, error) {
	allDays, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}

	aggregates := make(map[string]*traceAggregate, len(candidateIDs))
	legacyBudget := newLegacyTransactionDerivationBudget(options.maxLegacyRows, options.maxLegacyPayloadBytes)
	needTags := len(filter.tags) > 0

	for _, day := range allDays {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		partErr := s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
			for chunkStart := 0; chunkStart < len(candidateIDs); chunkStart += traceBatchLoadChunkSize {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				chunkEnd := min(chunkStart+traceBatchLoadChunkSize, len(candidateIDs))
				chunk := candidateIDs[chunkStart:chunkEnd]

				querySQL, args := buildTraceBatchSelectSQL(handle.hasTransactionSummaryCols, filter.projectID, chunk)
				rows, queryErr := handle.db.QueryContext(ctx, querySQL, args...)
				if queryErr != nil {
					return queryErr
				}

				chunkErr := scanTraceBatchRows(
					ctx,
					rows,
					day,
					filter.searchLower,
					needTags,
					collectRawTags,
					options.maxScanRows,
					scannedRows,
					legacyBudget,
					aggregates,
				)
				_ = rows.Close()
				if chunkErr != nil {
					return chunkErr
				}
			}
			return nil
		})
		if partErr != nil {
			if errors.Is(partErr, context.Canceled) ||
				errors.Is(partErr, context.DeadlineExceeded) ||
				errors.Is(partErr, ErrQueryBudgetExceeded) ||
				errors.Is(partErr, ErrCorruptTransactionData) ||
				errors.Is(partErr, ErrUnsupportedTransactionSummaryVersion) {
				return nil, partErr
			}
			return nil, fmt.Errorf("load traces in partition %q: %w", day, partErr)
		}
	}

	return aggregates, nil
}

func buildTraceBatchSelectSQL(hasSummaryCols bool, projectID string, traceIDs []string) (string, []any) {
	placeholders := strings.Repeat("?,", len(traceIDs))
	placeholders = placeholders[:len(placeholders)-1]

	var selectCols string
	if hasSummaryCols {
		selectCols = `event_id, trace_id, ts_ns, project_id, name, op, status, duration_ms,
		              service, server_id, environment, release, span_count, tags_json,
		              summary_version, start_ns, error_count, services_json,
		              CASE WHEN summary_version = 1 THEN NULL ELSE payload_zstd END`
	} else {
		selectCols = `event_id, trace_id, ts_ns, project_id, name, op, status, duration_ms,
		              service, server_id, environment, release, span_count, tags_json,
		              0, 0, 0, '[]', payload_zstd`
	}

	args := make([]any, 0, len(traceIDs)+1)
	for _, traceID := range traceIDs {
		args = append(args, traceID)
	}

	whereClause := " WHERE trace_id IN (" + placeholders + ")"
	if projectID != "" {
		whereClause += " AND project_id = ?"
		args = append(args, projectID)
	}

	return "SELECT " + selectCols + " FROM transactions" + whereClause, args
}

func scanTraceBatchRows(
	ctx context.Context,
	rows *sql.Rows,
	partitionDay string,
	searchLower string,
	needTags bool,
	collectRawTags bool,
	maxScanRows int,
	scannedRows *int,
	legacyBudget *legacyTransactionDerivationBudget,
	aggregates map[string]*traceAggregate,
) error {
	for rows.Next() {
		*scannedRows++
		if *scannedRows%queryCancellationCheckRows == 0 {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
		}
		if maxScanRows > 0 && *scannedRows > maxScanRows {
			return fmt.Errorf(
				"%w: trace query exceeded maximum of %d scanned transaction rows; narrow the time window or add filters",
				ErrQueryBudgetExceeded, maxScanRows,
			)
		}

		var (
			eventID        string
			traceID        string
			endNS          int64
			projectID      string
			name           string
			op             string
			rootStatus     string
			durationMs     float64
			rootService    string
			serverID       string
			environment    string
			release        string
			spanCount      int
			tagsJSON       string
			summaryVersion int
			startNS        int64
			errorCount     int
			servicesJSON   string
			payloadZstd    []byte
		)
		if scanErr := rows.Scan(
			&eventID,
			&traceID,
			&endNS,
			&projectID,
			&name,
			&op,
			&rootStatus,
			&durationMs,
			&rootService,
			&serverID,
			&environment,
			&release,
			&spanCount,
			&tagsJSON,
			&summaryVersion,
			&startNS,
			&errorCount,
			&servicesJSON,
			&payloadZstd,
		); scanErr != nil {
			return scanErr
		}

		if endNS < 0 {
			return corruptTransactionError(partitionDay, eventID, "negative end timestamp %d", endNS)
		}
		if spanCount < 0 {
			return corruptTransactionError(partitionDay, eventID, "negative span_count %d", spanCount)
		}

		contribution, resolveErr := resolveTransactionContribution(ctx, storedTransactionSummaryRow{
			PartitionDay:   partitionDay,
			EventID:        eventID,
			EndNS:          endNS,
			DurationMs:     durationMs,
			RootStatus:     rootStatus,
			RootService:    rootService,
			SummaryVersion: summaryVersion,
			StartNS:        startNS,
			ErrorCount:     errorCount,
			ServicesJSON:   servicesJSON,
			PayloadZstd:    payloadZstd,
		}, legacyBudget)
		if resolveErr != nil {
			return resolveErr
		}

		var (
			parsedTags  map[string]string
			rawTagsJSON string
			hasRawTags  bool
		)
		if needTags {
			var tagErr error
			parsedTags, tagErr = decodeStrictTransactionTagsJSON(partitionDay, eventID, tagsJSON)
			if tagErr != nil {
				return tagErr
			}
		} else if collectRawTags && strings.TrimSpace(tagsJSON) != "{}" {
			rawTagsJSON = tagsJSON
			hasRawTags = true
		}

		aggregate, exists := aggregates[traceID]
		if !exists {
			aggregate = newTraceAggregate(traceID)
			aggregates[traceID] = aggregate
		}
		aggregate.addRow(traceContributionRow{
			partitionDay: partitionDay,
			eventID:      eventID,
			traceID:      traceID,
			endNS:        endNS,
			projectID:    projectID,
			name:         name,
			op:           op,
			serverID:     serverID,
			environment:  environment,
			release:      release,
			spanCount:    spanCount,
			tags:         parsedTags,
			rawTagsJSON:  rawTagsJSON,
			hasRawTags:   hasRawTags,
			contribution: contribution,
		}, searchLower)
	}
	return rows.Err()
}

func decodeStrictTransactionTagsJSON(partitionDay, eventID, raw string) (map[string]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, corruptTransactionError(partitionDay, eventID, "malformed tags_json: empty string")
	}
	if trimmed == "{}" {
		return nil, nil
	}

	decoder := json.NewDecoder(strings.NewReader(trimmed))
	var rawMap map[string]any
	if err := decoder.Decode(&rawMap); err != nil {
		return nil, corruptTransactionError(partitionDay, eventID, "malformed tags_json: %v", err)
	}
	if rawMap == nil {
		return nil, corruptTransactionError(partitionDay, eventID, "malformed tags_json: must be a JSON object")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, corruptTransactionError(partitionDay, eventID, "malformed tags_json: unexpected trailing JSON token")
		}
		return nil, corruptTransactionError(partitionDay, eventID, "malformed tags_json: %v", err)
	}

	tags := make(map[string]string, len(rawMap))
	for key, rawValue := range rawMap {
		strValue, ok := rawValue.(string)
		if !ok {
			return nil, corruptTransactionError(partitionDay, eventID, "malformed tags_json: tag %q value must be a string", key)
		}
		tags[key] = strValue
	}
	return tags, nil
}
