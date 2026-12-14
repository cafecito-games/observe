// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"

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
	disableRecentFastPath bool
	beforeHydrateBatch    func(batchIndex int)
}

type traceQueryWorkStats struct {
	usedRecentFastPath bool
	probeQueries       int
	probeRows          int
	streamRows         int
	hydrationRows      int
	totalScannedRows   int
	candidatesExamined int
	hydrationBatches   int
}

var errTraceRecentUnprovenOrder = errors.New("unproven trace stream order")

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

func (f normalizedTraceFilter) isUnfiltered() bool {
	return f.searchLower == "" &&
		len(f.services) == 0 &&
		f.environment == "" &&
		f.release == "" &&
		len(f.ops) == 0 &&
		f.serverID == "" &&
		!f.errorsOnly &&
		f.minDurationMs == nil &&
		f.maxDurationMs == nil &&
		len(f.tags) == 0
}

type normalizedTraceSummaryQuery struct {
	normalizedTraceFilter
	limit        int
	allowPartial bool
	hasCursor    bool
	cursor       model.TraceCursor
	filterHash   string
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
		if value == 0 {
			value = 0
		}
		minDurationMs = &value
	}
	var maxDurationMs *float64
	if input.MaxDurationMs != nil {
		value := *input.MaxDurationMs
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return normalizedTraceFilter{}, fmt.Errorf("%w: max_ms must be a finite non-negative number", ErrInvalidQuery)
		}
		if value == 0 {
			value = 0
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

type traceCursorFilterKey struct {
	ProjectID       string                 `json:"project_id"`
	SearchLower     string                 `json:"search_lower"`
	Services        []string               `json:"services"`
	Environment     string                 `json:"environment"`
	Release         string                 `json:"release"`
	Ops             []string               `json:"ops"`
	ServerID        string                 `json:"server_id"`
	ErrorsOnly      bool                   `json:"errors_only"`
	MinDurationBits *uint64                `json:"min_duration_bits,omitempty"`
	MaxDurationBits *uint64                `json:"max_duration_bits,omitempty"`
	Tags            []model.TraceTagFilter `json:"tags"`
}

func computeTraceCursorFilterHash(filter normalizedTraceFilter) (string, error) {
	var minBits *uint64
	if filter.minDurationMs != nil {
		value := *filter.minDurationMs
		if value == 0 {
			value = 0
		}
		bits := math.Float64bits(value)
		minBits = &bits
	}
	var maxBits *uint64
	if filter.maxDurationMs != nil {
		value := *filter.maxDurationMs
		if value == 0 {
			value = 0
		}
		bits := math.Float64bits(value)
		maxBits = &bits
	}

	var services []string
	if len(filter.services) > 0 {
		services = filter.services
	}
	var ops []string
	if len(filter.ops) > 0 {
		ops = filter.ops
	}
	var tags []model.TraceTagFilter
	if len(filter.tags) > 0 {
		tags = filter.tags
	}

	key := traceCursorFilterKey{
		ProjectID:       filter.projectID,
		SearchLower:     filter.searchLower,
		Services:        services,
		Environment:     filter.environment,
		Release:         filter.release,
		Ops:             ops,
		ServerID:        filter.serverID,
		ErrorsOnly:      filter.errorsOnly,
		MinDurationBits: minBits,
		MaxDurationBits: maxBits,
		Tags:            tags,
	}

	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(key); err != nil {
		return "", fmt.Errorf("encode trace cursor filter binding: %w", err)
	}
	sum := sha256.Sum256(bytes.TrimSuffix(buffer.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:]), nil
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
		if query.AllowPartial {
			if decoded.Version != model.TraceCursorVersionCoverage {
				return normalizedTraceSummaryQuery{}, fmt.Errorf(
					"%w: trace cursor version %d is incompatible with allow_partial=true",
					ErrInvalidQuery, decoded.Version,
				)
			}
		} else if decoded.Version != model.TraceCursorVersionCurrent {
			return normalizedTraceSummaryQuery{}, fmt.Errorf(
				"%w: trace cursor version %d requires allow_partial=true",
				ErrInvalidQuery, decoded.Version,
			)
		}
		hasCursor = true
		cursor = decoded
	}

	effectiveFrom := query.From
	effectiveTo := query.To
	if query.AllowPartial && hasCursor {
		if !query.From.IsZero() && !query.To.IsZero() && query.To.UTC().Before(query.From.UTC()) {
			return normalizedTraceSummaryQuery{}, fmt.Errorf(
				"%w: query window is reversed (from=%s, to=%s)",
				ErrInvalidQuery, query.From.UTC().Format(time.RFC3339Nano), query.To.UTC().Format(time.RFC3339Nano),
			)
		}
		if !query.From.IsZero() {
			explicitFromNS, fromErr := timeToSafeUnixNano(query.From.UTC())
			if fromErr != nil {
				return normalizedTraceSummaryQuery{}, fmt.Errorf("%w: invalid from timestamp: %v", ErrInvalidQuery, fromErr)
			}
			if explicitFromNS != cursor.RequestedFromNS {
				return normalizedTraceSummaryQuery{}, fmt.Errorf(
					"%w: trace cursor does not match the requested 'from' bound",
					ErrInvalidQuery,
				)
			}
		}
		if !query.To.IsZero() {
			explicitToNS, toErr := timeToSafeUnixNano(query.To.UTC())
			if toErr != nil {
				return normalizedTraceSummaryQuery{}, fmt.Errorf("%w: invalid to timestamp: %v", ErrInvalidQuery, toErr)
			}
			if explicitToNS != cursor.RequestedToNS {
				return normalizedTraceSummaryQuery{}, fmt.Errorf(
					"%w: trace cursor does not match the requested 'to' bound",
					ErrInvalidQuery,
				)
			}
		}
		effectiveFrom = time.Unix(0, cursor.RequestedFromNS).UTC()
		effectiveTo = time.Unix(0, cursor.RequestedToNS).UTC()
	}

	filter, err := normalizeTraceFilter(traceFilterInput{
		Project:       query.Project,
		From:          effectiveFrom,
		To:            effectiveTo,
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

	filterHash := ""
	if query.AllowPartial {
		filterHash, err = computeTraceCursorFilterHash(filter)
		if err != nil {
			return normalizedTraceSummaryQuery{}, err
		}
		if hasCursor && filterHash != cursor.FilterHash {
			return normalizedTraceSummaryQuery{}, fmt.Errorf(
				"%w: trace cursor does not match the active project or query filters",
				ErrInvalidQuery,
			)
		}
	}

	return normalizedTraceSummaryQuery{
		normalizedTraceFilter: filter,
		limit:                 limit,
		allowPartial:          query.AllowPartial,
		hasCursor:             hasCursor,
		cursor:                cursor,
		filterHash:            filterHash,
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

type candidateDiscoveryRequest struct {
	projectID        string
	discoveryFrom    time.Time
	discoveryFromNS  int64
	discoveryTo      time.Time
	discoveryToNS    int64
	allowPartialDrop bool
	pinnedRange      bool
	pinnedPartial    bool
	useV1Cursor      bool
	v1Cursor         model.TraceCursor
}

type discoveredTraceCandidates struct {
	candidateIDs    []string
	effectiveFrom   time.Time
	effectiveFromNS int64
	effectiveTo     time.Time
	partial         bool
	candidateCap    int
}

func buildTraceQueryCoverage(
	requestedFrom time.Time,
	requestedTo time.Time,
	discovered discoveredTraceCandidates,
) *model.TraceQueryCoverage {
	coverage := &model.TraceQueryCoverage{
		Partial:            discovered.partial,
		RequestedFrom:      requestedFrom.UTC(),
		RequestedTo:        requestedTo.UTC(),
		EffectiveFrom:      discovered.effectiveFrom.UTC(),
		EffectiveTo:        discovered.effectiveTo.UTC(),
		CandidatesExamined: len(discovered.candidateIDs),
		CandidateLimit:     discovered.candidateCap,
	}
	if discovered.partial {
		coverage.Reason = model.TraceCoverageReasonMaterializedTraceLimit
	}
	return coverage
}

type rankedTrace struct {
	lastActivityNS int64
	summary        model.TraceSummary
}

func compareRankedTraces(left, right rankedTrace) int {
	if left.lastActivityNS != right.lastActivityNS {
		return cmp.Compare(right.lastActivityNS, left.lastActivityNS)
	}
	return cmp.Compare(left.summary.TraceID, right.summary.TraceID)
}

func buildTracePage(
	normalized normalizedTraceSummaryQuery,
	matched []rankedTrace,
	effectiveFromNS int64,
	coverage *model.TraceQueryCoverage,
) (*model.TracePage, error) {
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
		var cursorStruct model.TraceCursor
		if normalized.allowPartial {
			cursorStruct = model.TraceCursor{
				Version:         model.TraceCursorVersionCoverage,
				LastActivityNS:  last.lastActivityNS,
				TraceID:         last.summary.TraceID,
				RequestedFromNS: normalized.fromNS,
				RequestedToNS:   normalized.toNS,
				EffectiveFromNS: effectiveFromNS,
				FilterHash:      normalized.filterHash,
			}
		} else {
			cursorStruct = model.TraceCursor{
				Version:        model.TraceCursorVersionCurrent,
				LastActivityNS: last.lastActivityNS,
				TraceID:        last.summary.TraceID,
			}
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
		Coverage:   coverage,
	}, nil
}

func (s *Store) queryTraceSummariesWithOptions(
	ctx context.Context,
	query model.TraceSummaryQuery,
	options traceQueryOptions,
) (*model.TracePage, error) {
	page, _, err := s.queryTraceSummariesWithStats(ctx, query, options)
	return page, err
}

func (s *Store) queryTraceSummariesWithStats(
	ctx context.Context,
	query model.TraceSummaryQuery,
	options traceQueryOptions,
) (*model.TracePage, traceQueryWorkStats, error) {
	normalized, err := normalizeTraceSummaryQuery(query, s.resolveProjectID, s.currentTimeUTC(), s.cfg.MaxQueryWindow)
	if err != nil {
		return nil, traceQueryWorkStats{}, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, traceQueryWorkStats{}, ctxErr
	}

	candidateCap := options.maxMaterializedTraces
	if candidateCap <= 0 {
		candidateCap = config.DefaultMaxTraceMaterializedTraces
	}

	scannedRows := 0
	legacyBudget := newLegacyTransactionDerivationBudget(options.maxLegacyRows, options.maxLegacyPayloadBytes)
	var stats traceQueryWorkStats

	isPinnedPartialContinuation := normalized.allowPartial &&
		normalized.hasCursor &&
		normalized.cursor.EffectiveFromNS > normalized.cursor.RequestedFromNS

	if !options.disableRecentFastPath &&
		normalized.isUnfiltered() &&
		!isPinnedPartialContinuation &&
		candidateCap >= normalized.limit+1 {
		page, handled, fastErr := s.tryQueryRecentTraceSummaries(
			ctx,
			normalized,
			options,
			candidateCap,
			&scannedRows,
			legacyBudget,
			&stats,
		)
		stats.totalScannedRows = scannedRows
		if fastErr != nil {
			return nil, stats, fastErr
		}
		if handled {
			stats.usedRecentFastPath = true
			return page, stats, nil
		}
	}

	page, baselineCandidates, baselineErr := s.queryTraceSummariesBaseline(
		ctx,
		normalized,
		options,
		&scannedRows,
		legacyBudget,
	)
	stats.totalScannedRows = scannedRows
	stats.candidatesExamined = baselineCandidates
	if baselineErr != nil {
		return nil, stats, baselineErr
	}
	return page, stats, nil
}

func (s *Store) queryTraceSummariesBaseline(
	ctx context.Context,
	normalized normalizedTraceSummaryQuery,
	options traceQueryOptions,
	scannedRows *int,
	legacyBudget *legacyTransactionDerivationBudget,
) (*model.TracePage, int, error) {
	discoveryReq := candidateDiscoveryRequest{
		projectID:       normalized.projectID,
		discoveryFrom:   normalized.from,
		discoveryFromNS: normalized.fromNS,
		discoveryTo:     normalized.to,
		discoveryToNS:   normalized.toNS,
	}
	if normalized.allowPartial {
		if normalized.hasCursor {
			discoveryReq.discoveryFrom = time.Unix(0, normalized.cursor.EffectiveFromNS).UTC()
			discoveryReq.discoveryFromNS = normalized.cursor.EffectiveFromNS
			discoveryReq.discoveryTo = time.Unix(0, normalized.cursor.RequestedToNS).UTC()
			discoveryReq.discoveryToNS = normalized.cursor.RequestedToNS
			discoveryReq.pinnedRange = true
			discoveryReq.pinnedPartial = normalized.cursor.EffectiveFromNS > normalized.cursor.RequestedFromNS
		} else {
			discoveryReq.allowPartialDrop = true
		}
	} else if normalized.hasCursor {
		discoveryReq.useV1Cursor = true
		discoveryReq.v1Cursor = normalized.cursor
	}

	discovered, err := s.discoverCandidateTraceIDs(ctx, discoveryReq, options, scannedRows)
	if err != nil {
		return nil, 0, err
	}

	var coverage *model.TraceQueryCoverage
	if normalized.allowPartial {
		coverage = buildTraceQueryCoverage(normalized.from, normalized.to, discovered)
	}

	if len(discovered.candidateIDs) == 0 {
		return &model.TracePage{
			Traces:   []model.TraceSummary{},
			HasMore:  false,
			Coverage: coverage,
		}, 0, nil
	}

	aggregates, err := s.loadTraceAggregatesWithBudget(
		ctx,
		normalized.normalizedTraceFilter,
		discovered.candidateIDs,
		options,
		false,
		scannedRows,
		legacyBudget,
	)
	if err != nil {
		return nil, len(discovered.candidateIDs), err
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

	slices.SortFunc(matched, compareRankedTraces)

	page, err := buildTracePage(normalized, matched, discovered.effectiveFromNS, coverage)
	if err != nil {
		return nil, len(discovered.candidateIDs), err
	}
	return page, len(discovered.candidateIDs), nil
}

type streamedTraceCandidate struct {
	traceID    string
	streamedTS int64
}

type recentTraceStreamState struct {
	windowDays        []string
	dayIndex          int
	fromNS            int64
	toNS              int64
	projectID         string
	hasCursorBound    bool
	cursor            model.TraceCursor
	cursorDay         string
	hasDayResume      bool
	dayResumeTS       int64
	dayResumeTraceID  string
	hasPrevStreamRow  bool
	prevStreamTS      int64
	prevStreamTraceID string
}

func (s *Store) tryQueryRecentTraceSummaries(
	ctx context.Context,
	normalized normalizedTraceSummaryQuery,
	options traceQueryOptions,
	candidateCap int,
	scannedRows *int,
	legacyBudget *legacyTransactionDerivationBudget,
	stats *traceQueryWorkStats,
) (*model.TracePage, bool, error) {
	effectiveTo := normalized.to
	effectiveToNS := normalized.toNS
	hasCursorBound := false
	cursorDay := ""
	if normalized.hasCursor && normalized.cursor.LastActivityNS <= normalized.toNS {
		hasCursorBound = true
		effectiveToNS = normalized.cursor.LastActivityNS
		effectiveTo = time.Unix(0, effectiveToNS).UTC()
		cursorDay = effectiveTo.Format(dayLayout)
	}

	var emptyCoverage *model.TraceQueryCoverage
	if normalized.allowPartial {
		emptyCoverage = &model.TraceQueryCoverage{
			Partial:            false,
			RequestedFrom:      normalized.from.UTC(),
			RequestedTo:        normalized.to.UTC(),
			EffectiveFrom:      normalized.from.UTC(),
			EffectiveTo:        normalized.to.UTC(),
			CandidatesExamined: 0,
			CandidateLimit:     candidateCap,
		}
	}

	if effectiveToNS < normalized.fromNS {
		return &model.TracePage{
			Traces:   []model.TraceSummary{},
			HasMore:  false,
			Coverage: emptyCoverage,
		}, true, nil
	}

	allDays, err := s.listPartitionDays()
	if err != nil {
		return nil, false, err
	}
	windowDays := filterPartitionDaysInRange(allDays, s.archiveMode, normalized.from, effectiveTo)
	if len(windowDays) == 0 {
		return &model.TracePage{
			Traces:   []model.TraceSummary{},
			HasMore:  false,
			Coverage: emptyCoverage,
		}, true, nil
	}
	probeDays := filterPartitionDaysInRange(allDays, s.archiveMode, normalized.to, time.Time{})

	indexed, err := s.partitionsSupportRecentTraceOrder(ctx, probeDays, windowDays, normalized.projectID)
	if err != nil {
		return nil, false, err
	}
	if !indexed {
		return nil, false, nil
	}

	hasLaterActivity, err := s.probeTransactionsAfterTo(
		ctx,
		probeDays,
		normalized.projectID,
		normalized.toNS,
		options,
		scannedRows,
		stats,
	)
	if err != nil {
		return nil, false, err
	}
	if hasLaterActivity {
		return nil, false, nil
	}

	stream := &recentTraceStreamState{
		windowDays:     windowDays,
		fromNS:         normalized.fromNS,
		toNS:           normalized.toNS,
		projectID:      normalized.projectID,
		hasCursorBound: hasCursorBound,
		cursor:         normalized.cursor,
		cursorDay:      cursorDay,
	}

	targetCount := normalized.limit + 1
	seenCandidates := make(map[string]struct{}, targetCount)
	eligible := make([]rankedTrace, 0, targetCount)
	batchScale := 1
	batchIndex := 0

	for len(eligible) < targetCount && stream.dayIndex < len(stream.windowDays) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, false, ctxErr
		}

		remaining := targetCount - len(eligible)
		batchGoal := remaining
		if batchIndex > 0 && batchScale > batchGoal {
			batchGoal = batchScale
		}
		if batchGoal > traceBatchLoadChunkSize {
			batchGoal = traceBatchLoadChunkSize
		}
		if maxUntilCapOverflow := (candidateCap - len(seenCandidates)) + 1; batchGoal > maxUntilCapOverflow {
			batchGoal = maxUntilCapOverflow
		}

		batch, batchErr := s.collectRecentTraceCandidateBatch(
			ctx,
			stream,
			normalized,
			batchGoal,
			candidateCap,
			seenCandidates,
			options,
			scannedRows,
			stats,
		)
		if batchErr != nil {
			if errors.Is(batchErr, errTraceRecentUnprovenOrder) {
				return nil, false, nil
			}
			return nil, false, batchErr
		}
		if len(batch) == 0 {
			break
		}

		if options.beforeHydrateBatch != nil {
			options.beforeHydrateBatch(batchIndex)
		}

		batchIDs := make([]string, len(batch))
		for index, candidate := range batch {
			batchIDs[index] = candidate.traceID
		}

		scannedBeforeHydrate := *scannedRows
		aggregates, loadErr := s.loadTraceAggregatesWithBudget(
			ctx,
			normalized.normalizedTraceFilter,
			batchIDs,
			options,
			false,
			scannedRows,
			legacyBudget,
		)
		stats.hydrationRows += *scannedRows - scannedBeforeHydrate
		stats.hydrationBatches++
		if loadErr != nil {
			return nil, false, loadErr
		}

		acceptedInBatch := 0
		for _, candidate := range batch {
			aggregate := aggregates[candidate.traceID]
			if aggregate == nil {
				return nil, false, nil
			}
			if aggregate.lastActivityNS > normalized.toNS {
				return nil, false, nil
			}
			if normalized.hasCursor && !isAfterTraceCursor(aggregate.lastActivityNS, candidate.traceID, normalized.cursor) {
				if aggregate.lastActivityNS < candidate.streamedTS {
					return nil, false, nil
				}
				continue
			}
			if aggregate.lastActivityNS != candidate.streamedTS {
				return nil, false, nil
			}

			ranked := rankedTrace{
				lastActivityNS: aggregate.lastActivityNS,
				summary:        aggregate.summary(),
			}
			if len(eligible) > 0 && compareRankedTraces(eligible[len(eligible)-1], ranked) >= 0 {
				return nil, false, nil
			}
			eligible = append(eligible, ranked)
			acceptedInBatch++
			if len(eligible) >= targetCount {
				break
			}
		}

		if acceptedInBatch == 0 {
			if batchScale < targetCount {
				batchScale = targetCount
			} else if batchScale < traceBatchLoadChunkSize {
				batchScale = min(batchScale*2, traceBatchLoadChunkSize)
			}
		}
		batchIndex++
	}

	stats.candidatesExamined = len(seenCandidates)

	var coverage *model.TraceQueryCoverage
	if normalized.allowPartial {
		coverage = &model.TraceQueryCoverage{
			Partial:            false,
			RequestedFrom:      normalized.from.UTC(),
			RequestedTo:        normalized.to.UTC(),
			EffectiveFrom:      normalized.from.UTC(),
			EffectiveTo:        normalized.to.UTC(),
			CandidatesExamined: len(seenCandidates),
			CandidateLimit:     candidateCap,
		}
	}

	page, err := buildTracePage(normalized, eligible, normalized.fromNS, coverage)
	if err != nil {
		return nil, false, err
	}
	return page, true, nil
}

func (s *Store) partitionsSupportRecentTraceOrder(
	ctx context.Context,
	probeDays []string,
	windowDays []string,
	projectID string,
) (bool, error) {
	checked := make(map[string]struct{}, len(probeDays)+len(windowDays))
	checkDay := func(day string) (bool, error) {
		if _, alreadyChecked := checked[day]; alreadyChecked {
			return true, nil
		}
		checked[day] = struct{}{}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		supported := true
		err := s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
			if projectID == "" {
				supported = handle.hasTxTimeOrderIndex
			} else {
				supported = handle.hasTxProjectTimeOrderIndex
			}
			return nil
		})
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return false, err
			}
			return false, fmt.Errorf("inspect ordered trace index in partition %q: %w", day, err)
		}
		return supported, nil
	}

	for _, day := range probeDays {
		supported, err := checkDay(day)
		if err != nil || !supported {
			return supported, err
		}
	}
	for _, day := range windowDays {
		supported, err := checkDay(day)
		if err != nil || !supported {
			return supported, err
		}
	}
	return true, nil
}

func recentTraceAfterToProbeSelect(projectID string, toNS int64) sq.SelectBuilder {
	builder := sq.Select("1").
		From("transactions").
		Where("trace_id != ''").
		Where("ts_ns > ?", toNS).
		Limit(1)
	if projectID != "" {
		builder = builder.Where("project_id = ?", projectID)
	}
	return builder
}

func (s *Store) probeTransactionsAfterTo(
	ctx context.Context,
	probeDays []string,
	projectID string,
	toNS int64,
	options traceQueryOptions,
	scannedRows *int,
	stats *traceQueryWorkStats,
) (bool, error) {
	builder := recentTraceAfterToProbeSelect(projectID, toNS)
	for _, day := range probeDays {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		foundLater := false
		partErr := s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
			*scannedRows++
			stats.probeQueries++
			if options.maxScanRows > 0 && *scannedRows > options.maxScanRows {
				return fmt.Errorf(
					"%w: trace query exceeded maximum of %d scanned transaction rows; narrow the time window or select a project",
					ErrQueryBudgetExceeded, options.maxScanRows,
				)
			}

			rows, queryErr := queryRows(ctx, handle.db, builder)
			if queryErr != nil {
				return queryErr
			}
			defer func() { _ = rows.Close() }()

			if rows.Next() {
				var exists int
				if scanErr := rows.Scan(&exists); scanErr != nil {
					return scanErr
				}
				stats.probeRows++
				foundLater = true
			}
			return rows.Err()
		})
		if partErr != nil {
			if errors.Is(partErr, context.Canceled) ||
				errors.Is(partErr, context.DeadlineExceeded) ||
				errors.Is(partErr, ErrQueryBudgetExceeded) {
				return false, partErr
			}
			return false, fmt.Errorf("probe later transactions in partition %q: %w", day, partErr)
		}
		if foundLater {
			return true, nil
		}
	}
	return false, nil
}

func recentTraceTieSeekSelect(projectID string, exactTS int64, afterTraceID string) sq.SelectBuilder {
	builder := sq.Select("trace_id", "ts_ns").
		From("transactions").
		Where("trace_id != ''").
		Where("ts_ns = ?", exactTS).
		Where("trace_id > ?", afterTraceID).
		OrderBy("ts_ns DESC", "trace_id ASC")
	if projectID != "" {
		builder = builder.Where("project_id = ?", projectID)
	}
	return builder
}

func recentTraceRangeSeekSelect(projectID string, fromNS int64, upperNS int64, upperExclusive bool) sq.SelectBuilder {
	builder := sq.Select("trace_id", "ts_ns").
		From("transactions").
		Where("trace_id != ''").
		Where("ts_ns >= ?", fromNS)
	if upperExclusive {
		builder = builder.Where("ts_ns < ?", upperNS)
	} else {
		builder = builder.Where("ts_ns <= ?", upperNS)
	}
	if projectID != "" {
		builder = builder.Where("project_id = ?", projectID)
	}
	return builder.OrderBy("ts_ns DESC", "trace_id ASC")
}

func (s *Store) collectRecentTraceCandidateBatch(
	ctx context.Context,
	stream *recentTraceStreamState,
	normalized normalizedTraceSummaryQuery,
	batchGoal int,
	candidateCap int,
	seenCandidates map[string]struct{},
	options traceQueryOptions,
	scannedRows *int,
	stats *traceQueryWorkStats,
) ([]streamedTraceCandidate, error) {
	batch := make([]streamedTraceCandidate, 0, batchGoal)

	for len(batch) < batchGoal && stream.dayIndex < len(stream.windowDays) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		day := stream.windowDays[stream.dayIndex]
		filledBatch := false

		partErr := s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
			scanStreamQuery := func(builder sq.SelectBuilder) error {
				rows, queryErr := queryRows(ctx, handle.db, builder)
				if queryErr != nil {
					return queryErr
				}
				defer func() { _ = rows.Close() }()

				for rows.Next() {
					*scannedRows++
					stats.streamRows++
					if *scannedRows%queryCancellationCheckRows == 0 {
						if ctxErr := ctx.Err(); ctxErr != nil {
							return ctxErr
						}
					}
					if options.maxScanRows > 0 && *scannedRows > options.maxScanRows {
						return fmt.Errorf(
							"%w: trace query exceeded maximum of %d scanned transaction rows; narrow the time window or select a project",
							ErrQueryBudgetExceeded, options.maxScanRows,
						)
					}

					var (
						traceID string
						tsNS    int64
					)
					if scanErr := rows.Scan(&traceID, &tsNS); scanErr != nil {
						return scanErr
					}
					if tsNS < stream.fromNS || tsNS > stream.toNS {
						return errTraceRecentUnprovenOrder
					}
					if stream.hasCursorBound && !isAfterTraceCursor(tsNS, traceID, stream.cursor) {
						return errTraceRecentUnprovenOrder
					}
					if stream.hasPrevStreamRow && (tsNS > stream.prevStreamTS || (tsNS == stream.prevStreamTS && traceID < stream.prevStreamTraceID)) {
						return errTraceRecentUnprovenOrder
					}
					stream.hasPrevStreamRow = true
					stream.prevStreamTS = tsNS
					stream.prevStreamTraceID = traceID
					stream.hasDayResume = true
					stream.dayResumeTS = tsNS
					stream.dayResumeTraceID = traceID

					if _, exists := seenCandidates[traceID]; exists {
						continue
					}
					if len(seenCandidates)+1 > candidateCap {
						if normalized.allowPartial && normalized.hasCursor {
							return fmt.Errorf(
								"%w: pinned trace cursor window exceeded maximum of %d materialized traces; narrow the time window, select a project, or restart from the first page",
								ErrQueryBudgetExceeded, candidateCap,
							)
						}
						return fmt.Errorf(
							"%w: trace query exceeded maximum of %d materialized traces; narrow the time window or select a project",
							ErrQueryBudgetExceeded, candidateCap,
						)
					}
					seenCandidates[traceID] = struct{}{}
					batch = append(batch, streamedTraceCandidate{
						traceID:    traceID,
						streamedTS: tsNS,
					})
					if len(batch) >= batchGoal {
						filledBatch = true
						break
					}
				}
				return rows.Err()
			}

			switch {
			case stream.hasDayResume:
				resumeTS := stream.dayResumeTS
				resumeTraceID := stream.dayResumeTraceID
				if err := scanStreamQuery(recentTraceTieSeekSelect(stream.projectID, resumeTS, resumeTraceID)); err != nil {
					return err
				}
				if !filledBatch && resumeTS > stream.fromNS {
					if err := scanStreamQuery(recentTraceRangeSeekSelect(stream.projectID, stream.fromNS, resumeTS, true)); err != nil {
						return err
					}
				}
			case stream.hasCursorBound && (s.archiveMode || day == stream.cursorDay):
				cursorTS := stream.cursor.LastActivityNS
				cursorTraceID := stream.cursor.TraceID
				if err := scanStreamQuery(recentTraceTieSeekSelect(stream.projectID, cursorTS, cursorTraceID)); err != nil {
					return err
				}
				if !filledBatch && cursorTS > stream.fromNS {
					if err := scanStreamQuery(recentTraceRangeSeekSelect(stream.projectID, stream.fromNS, cursorTS, true)); err != nil {
						return err
					}
				}
			case stream.hasCursorBound:
				if stream.cursor.LastActivityNS > stream.fromNS {
					if err := scanStreamQuery(recentTraceRangeSeekSelect(stream.projectID, stream.fromNS, stream.cursor.LastActivityNS, true)); err != nil {
						return err
					}
				}
			default:
				if err := scanStreamQuery(recentTraceRangeSeekSelect(stream.projectID, stream.fromNS, stream.toNS, false)); err != nil {
					return err
				}
			}
			return nil
		})
		if partErr != nil {
			if errors.Is(partErr, context.Canceled) ||
				errors.Is(partErr, context.DeadlineExceeded) ||
				errors.Is(partErr, ErrQueryBudgetExceeded) ||
				errors.Is(partErr, errTraceRecentUnprovenOrder) {
				return nil, partErr
			}
			return nil, fmt.Errorf("stream recent traces in partition %q: %w", day, partErr)
		}
		if filledBatch {
			break
		}
		stream.dayIndex++
		stream.hasDayResume = false
	}

	return batch, nil
}

func (s *Store) discoverCandidateTraceIDs(
	ctx context.Context,
	req candidateDiscoveryRequest,
	options traceQueryOptions,
	scannedRows *int,
) (discoveredTraceCandidates, error) {
	candidateCap := options.maxMaterializedTraces
	if candidateCap <= 0 {
		candidateCap = config.DefaultMaxTraceMaterializedTraces
	}

	emptyResult := discoveredTraceCandidates{
		effectiveFrom:   req.discoveryFrom.UTC(),
		effectiveFromNS: req.discoveryFromNS,
		effectiveTo:     req.discoveryTo.UTC(),
		partial:         req.pinnedPartial,
		candidateCap:    candidateCap,
	}

	effectiveTo := req.discoveryTo
	if req.useV1Cursor {
		cursorTime := time.Unix(0, req.v1Cursor.LastActivityNS).UTC()
		if cursorTime.Before(effectiveTo) {
			effectiveTo = cursorTime
		}
	}
	if effectiveTo.Before(req.discoveryFrom) {
		return emptyResult, nil
	}

	windowDays, err := s.partitionDaysInRange(req.discoveryFrom, effectiveTo)
	if err != nil {
		return discoveredTraceCandidates{}, err
	}
	if len(windowDays) == 0 {
		return emptyResult, nil
	}

	candidateSet := make(map[string]struct{})
	if req.allowPartialDrop {
		return s.discoverPartialCandidateTraceIDs(ctx, req, windowDays, options, candidateCap, scannedRows)
	}

	for _, day := range windowDays {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return discoveredTraceCandidates{}, ctxErr
		}
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			b := sq.Select("trace_id").
				From("transactions").
				Where("trace_id != ''").
				Where("ts_ns >= ?", req.discoveryFromNS).
				Where("ts_ns <= ?", req.discoveryToNS)

			if req.projectID != "" {
				b = b.Where("project_id = ?", req.projectID)
			}
			if req.useV1Cursor {
				b = b.Where("(ts_ns < ? OR (ts_ns = ? AND trace_id > ?))", req.v1Cursor.LastActivityNS, req.v1Cursor.LastActivityNS, req.v1Cursor.TraceID)
			}

			rows, queryErr := queryRows(ctx, db, b)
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
						"%w: trace query exceeded maximum of %d scanned transaction rows; narrow the time window or select a project",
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
				if len(candidateSet)+1 > candidateCap {
					if req.pinnedRange {
						return fmt.Errorf(
							"%w: pinned trace cursor window exceeded maximum of %d materialized traces; narrow the time window, select a project, or restart from the first page",
							ErrQueryBudgetExceeded, candidateCap,
						)
					}
					return fmt.Errorf(
						"%w: trace query exceeded maximum of %d materialized traces; narrow the time window or select a project",
						ErrQueryBudgetExceeded, candidateCap,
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
				return discoveredTraceCandidates{}, partErr
			}
			return discoveredTraceCandidates{}, fmt.Errorf("discover candidate traces in partition %q: %w", day, partErr)
		}
	}

	candidateIDs := make([]string, 0, len(candidateSet))
	for traceID := range candidateSet {
		candidateIDs = append(candidateIDs, traceID)
	}
	slices.Sort(candidateIDs)
	return discoveredTraceCandidates{
		candidateIDs:    candidateIDs,
		effectiveFrom:   req.discoveryFrom.UTC(),
		effectiveFromNS: req.discoveryFromNS,
		effectiveTo:     req.discoveryTo.UTC(),
		partial:         req.pinnedPartial,
		candidateCap:    candidateCap,
	}, nil
}

func (s *Store) discoverPartialCandidateTraceIDs(
	ctx context.Context,
	req candidateDiscoveryRequest,
	windowDays []string,
	options traceQueryOptions,
	candidateCap int,
	scannedRows *int,
) (discoveredTraceCandidates, error) {
	candidateSet := make(map[string]struct{})
	var (
		hasGroup   bool
		groupTS    int64
		groupAdded []string
		overflowed bool
		boundaryNS int64
	)

	for _, day := range windowDays {
		if overflowed {
			break
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return discoveredTraceCandidates{}, ctxErr
		}
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			b := sq.Select("trace_id", "ts_ns").
				From("transactions").
				Where("trace_id != ''").
				Where("ts_ns >= ?", req.discoveryFromNS).
				Where("ts_ns <= ?", req.discoveryToNS)
			if req.projectID != "" {
				b = b.Where("project_id = ?", req.projectID)
			}
			b = b.OrderBy("ts_ns DESC", "trace_id ASC")

			rows, queryErr := queryRows(ctx, db, b)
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
						"%w: trace query exceeded maximum of %d scanned transaction rows; narrow the time window or select a project",
						ErrQueryBudgetExceeded, options.maxScanRows,
					)
				}

				var (
					traceID string
					tsNS    int64
				)
				if scanErr := rows.Scan(&traceID, &tsNS); scanErr != nil {
					return scanErr
				}
				if !hasGroup || tsNS != groupTS {
					hasGroup = true
					groupTS = tsNS
					groupAdded = groupAdded[:0]
				}
				if _, exists := candidateSet[traceID]; exists {
					continue
				}
				if len(candidateSet)+1 > candidateCap {
					for _, droppedID := range groupAdded {
						delete(candidateSet, droppedID)
					}
					groupAdded = groupAdded[:0]
					overflowed = true
					boundaryNS = groupTS
					break
				}
				candidateSet[traceID] = struct{}{}
				groupAdded = append(groupAdded, traceID)
			}
			return rows.Err()
		})
		if partErr != nil {
			if errors.Is(partErr, context.Canceled) ||
				errors.Is(partErr, context.DeadlineExceeded) ||
				errors.Is(partErr, ErrQueryBudgetExceeded) {
				return discoveredTraceCandidates{}, partErr
			}
			return discoveredTraceCandidates{}, fmt.Errorf("discover candidate traces in partition %q: %w", day, partErr)
		}
	}

	effectiveFrom := req.discoveryFrom.UTC()
	effectiveFromNS := req.discoveryFromNS
	if overflowed {
		if len(candidateSet) == 0 {
			return discoveredTraceCandidates{}, fmt.Errorf(
				"%w: trace query exceeded maximum of %d materialized traces at the newest timestamp; narrow the time window or select a project",
				ErrQueryBudgetExceeded, candidateCap,
			)
		}
		effectiveFromNS = boundaryNS + 1
		effectiveFrom = time.Unix(0, effectiveFromNS).UTC()
	}

	candidateIDs := make([]string, 0, len(candidateSet))
	for traceID := range candidateSet {
		candidateIDs = append(candidateIDs, traceID)
	}
	slices.Sort(candidateIDs)
	return discoveredTraceCandidates{
		candidateIDs:    candidateIDs,
		effectiveFrom:   effectiveFrom,
		effectiveFromNS: effectiveFromNS,
		effectiveTo:     req.discoveryTo.UTC(),
		partial:         overflowed,
		candidateCap:    candidateCap,
	}, nil
}

func (s *Store) loadTraceAggregates(
	ctx context.Context,
	filter normalizedTraceFilter,
	candidateIDs []string,
	options traceQueryOptions,
	collectRawTags bool,
	scannedRows *int,
) (map[string]*traceAggregate, error) {
	legacyBudget := newLegacyTransactionDerivationBudget(options.maxLegacyRows, options.maxLegacyPayloadBytes)
	return s.loadTraceAggregatesWithBudget(ctx, filter, candidateIDs, options, collectRawTags, scannedRows, legacyBudget)
}

func (s *Store) loadTraceAggregatesWithBudget(
	ctx context.Context,
	filter normalizedTraceFilter,
	candidateIDs []string,
	options traceQueryOptions,
	collectRawTags bool,
	scannedRows *int,
	legacyBudget *legacyTransactionDerivationBudget,
) (map[string]*traceAggregate, error) {
	allDays, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}

	aggregates := make(map[string]*traceAggregate, len(candidateIDs))
	if legacyBudget == nil {
		legacyBudget = newLegacyTransactionDerivationBudget(options.maxLegacyRows, options.maxLegacyPayloadBytes)
	}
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

				rows, queryErr := queryRows(ctx, handle.db, traceBatchSelect(handle.hasTransactionSummaryCols, filter.projectID, chunk))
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

func traceBatchSelect(hasSummaryCols bool, projectID string, traceIDs []string) sq.SelectBuilder {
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

	b := sq.Select(selectCols).From("transactions").Where(sq.Eq{"trace_id": traceIDs})
	if projectID != "" {
		// Unary + disqualifies idx_tx_proj / idx_tx_proj_ts so SQLite always
		// seeks the small trace_id batch via idx_tx_trace instead of scanning
		// every row in the project when sqlite_stat1 is absent.
		b = b.Where("+project_id = ?", projectID)
	}
	return b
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
				"%w: trace query exceeded maximum of %d scanned transaction rows; narrow the time window or select a project",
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
