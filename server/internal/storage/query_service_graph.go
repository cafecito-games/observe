// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/partitiondb"
)

const (
	maxGraphSpans    = 100_000
	maxGraphExamples = 3
)

// The entire scan is restricted to a single canonical project in SQL.
type graphSpanID struct{ trace, span string }
type graphSpan struct {
	parent, service, status string
	start, duration         int64
	orphan                  bool
}
type graphScan struct {
	filter               normalizedTraceFilter
	coverage             model.ServiceGraphCoverage
	rowsLeft, traceLimit int
	bytes                *legacyTransactionDerivationBudget
	traces               map[string]bool
	spans                map[graphSpanID]graphSpan
	ambiguous            map[graphSpanID]bool
}

// QueryServiceGraph aggregates direct cross-service calls from retained transactions.
func (s *Store) QueryServiceGraph(ctx context.Context, q model.ServiceGraphQuery) (*model.ServiceGraph, error) {
	window := s.cfg.MaxQueryWindow
	if window <= 0 {
		window = config.DefaultMaxQueryWindow
	}
	filter, err := normalizeTraceFilter(traceFilterInput{Project: q.Project, From: q.From, To: q.To}, s.resolveProjectID, s.currentTimeUTC(), window)
	if err != nil {
		return nil, err
	}
	if _, ok := s.projectByID[filter.projectID]; !ok {
		return nil, fmt.Errorf("%w: a configured project is required", ErrInvalidQuery)
	}
	if filter.fromNS == filter.toNS {
		return nil, fmt.Errorf("%w: from must precede to", ErrInvalidQuery)
	}
	if q.Limit < 0 || q.Limit > MaxTraceSummaryLimit {
		return nil, fmt.Errorf("%w: limit must be between 0 and %d", ErrInvalidQuery, MaxTraceSummaryLimit)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opts := s.defaultTraceQueryOptions()
	scan := graphScan{
		filter: filter, rowsLeft: min(opts.maxScanRows, maxGraphSpans), traceLimit: opts.maxMaterializedTraces,
		bytes:  newLegacyTransactionDerivationBudget(-1, opts.maxLegacyPayloadBytes),
		traces: make(map[string]bool), spans: make(map[graphSpanID]graphSpan), ambiguous: make(map[graphSpanID]bool),
	}
	if err := scan.load(ctx, s); err != nil {
		if !errors.Is(err, ErrQueryBudgetExceeded) {
			return nil, err
		}
		scan.coverage.ScanTruncated = true
	}
	return scan.aggregate(ctx, cmp.Or(q.Limit, DefaultTraceSummaryLimit))
}

func (g *graphScan) load(ctx context.Context, s *Store) error {
	// A transaction can finish after the requested window. Visit overlapping
	// candidates in end-time order, then fetch earlier parents for the subset
	// of traces with children in the window, in one query per partition.
	days, err := s.partitionDaysInRange(g.filter.from, time.Time{})
	if err != nil {
		return err
	}
	slices.Reverse(days)
	if err := g.read(ctx, s, days, ""); err != nil {
		return err
	}
	var ids []string
	for id, hasChild := range g.traces {
		if hasChild {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	encoded, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	days, err = s.partitionDaysInRange(time.Time{}, g.filter.from)
	if err != nil {
		return err
	}
	return g.read(ctx, s, days, string(encoded))
}

func (g *graphScan) read(ctx context.Context, s *Store, days []string, ancestorIDs string) error {
	for _, day := range days {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
			// Stream the exported sqlc statements so all partitions share one
			// row, span, trace and decompression budget. One extra row detects overflow.
			query := partitiondb.ServiceGraphLegacyCandidates
			args := []any{g.filter.projectID, g.filter.fromNS, g.rowsLeft + 1}
			if ancestorIDs != "" {
				query = partitiondb.ServiceGraphAncestors
				args = append(args, ancestorIDs)
			} else if handle.hasTransactionSummaryCols {
				query = partitiondb.ServiceGraphCandidates
				args = []any{g.filter.projectID, g.filter.fromNS, g.filter.toNS, g.rowsLeft + 1}
			}
			rows, err := handle.db.QueryContext(ctx, query, args...)
			if err != nil {
				return err
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				if g.rowsLeft == 0 {
					return ErrQueryBudgetExceeded
				}
				g.rowsLeft--
				var row partitiondb.ServiceGraphCandidatesRow
				if err := rows.Scan(&row.EventID, &row.TraceID, &row.SpanID, &row.Status, &row.Service, &row.PayloadZstd); err != nil {
					return err
				}
				if err := g.transaction(ctx, day, row); err != nil {
					return err
				}
			}
			return rows.Err()
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (g *graphScan) transaction(ctx context.Context, day string, row partitiondb.ServiceGraphCandidatesRow) error {
	trace := strings.TrimSpace(row.TraceID)
	if _, ok := g.traces[trace]; !ok {
		if len(g.traces) >= g.traceLimit {
			return ErrQueryBudgetExceeded
		}
		g.traces[trace] = false
	}
	remaining, bounded := g.bytes.remainingPayloadBytes()
	raw, err := decompressLegacyPayload(ctx, day, row.EventID, row.PayloadZstd, remaining, bounded, g.bytes)
	if err != nil {
		return err
	}
	if err := g.bytes.chargePayloadBytes(int64(len(raw))); err != nil {
		return err
	}
	payload, err := decodeTransactionPayloadObject(raw)
	if err != nil {
		return corruptTransactionError(day, row.EventID, "malformed transaction payload: %v", err)
	}
	contexts, _ := payload["contexts"].(map[string]any)
	root, _ := contexts["trace"].(map[string]any)
	span := graphSpan{
		parent:  trimmedStringValue(root["parent_span_id"]),
		service: strings.TrimSpace(row.Service),
		status:  strings.ToLower(cmp.Or(strings.TrimSpace(row.Status), trimmedStringValue(root["status"]))),
	}
	span.readTimes(payload)
	if err := g.add(graphSpanID{trace, strings.TrimSpace(row.SpanID)}, span); err != nil {
		return err
	}
	children, _ := payload["spans"].([]any)
	for _, child := range children {
		if err := ctx.Err(); err != nil {
			return err
		}
		m, _ := child.(map[string]any)
		nestedTrace := cmp.Or(trimmedStringValue(m["trace_id"]), trace)
		span := graphSpan{
			parent:  trimmedStringValue(m["parent_span_id"]),
			service: extractChildSpanService(m),
			status:  strings.ToLower(trimmedStringValue(m["status"])),
		}
		span.orphan = span.parent == ""
		span.readTimes(m)
		if nestedTrace != trace {
			nestedTrace = ""
		}
		if err := g.add(graphSpanID{nestedTrace, trimmedStringValue(m["span_id"])}, span); err != nil {
			return err
		}
	}
	return nil
}

// Storage can fall back to the envelope timestamp and zero duration when
// either timestamp is missing. Only use observed times to attribute calls.
func (span *graphSpan) readTimes(payload map[string]any) {
	span.start, span.duration = -1, -1
	if start, err := parsePayloadTimestampNS(payload["start_timestamp"]); err == nil {
		span.start = start
		if end, err := parsePayloadTimestampNS(payload["timestamp"]); err == nil && end >= start {
			span.duration = end - start
		}
	}
}

func (g *graphScan) add(id graphSpanID, span graphSpan) error {
	if g.coverage.ScannedSpans >= maxGraphSpans {
		return ErrQueryBudgetExceeded
	}
	g.coverage.ScannedSpans++
	if id.trace == "" || id.span == "" || span.parent == id.span {
		g.coverage.InvalidSpans++
		return nil
	}
	if span.parent != "" && span.start >= g.filter.fromNS && span.start <= g.filter.toNS {
		g.traces[id.trace] = true
	}
	if existing, ok := g.spans[id]; ok {
		if existing == span {
			g.coverage.Duplicates++
		} else if !g.ambiguous[id] {
			g.ambiguous[id] = true
			g.coverage.AmbiguousSpans++
		}
		return nil
	}
	g.spans[id] = span
	return nil
}

type graphPair struct{ source, target string }
type graphCalls struct {
	edge      model.ServiceGraphEdge
	durations []int64
	traces    map[string]struct{}
}

func (g *graphScan) aggregate(ctx context.Context, limit int) (*model.ServiceGraph, error) {
	pairs := make(map[graphPair]*graphCalls)
	for id, child := range g.spans {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if g.ambiguous[id] || (child.parent == "" && !child.orphan) {
			continue
		}
		if child.start < 0 {
			g.coverage.InvalidSpans++
			continue
		}
		if child.start < g.filter.fromNS || child.start > g.filter.toNS {
			continue
		}
		parentID := graphSpanID{id.trace, child.parent}
		parent, found := g.spans[parentID]
		switch {
		case !found:
			g.coverage.Orphans++
			continue
		case g.ambiguous[parentID]:
			g.coverage.AmbiguousParents++
			continue
		case parent.service == "" || child.service == "":
			g.coverage.MissingService++
			continue
		case parent.service == child.service:
			g.coverage.SameService++
			continue
		}
		pair := graphPair{parent.service, child.service}
		calls := pairs[pair]
		if calls == nil {
			calls = &graphCalls{edge: model.ServiceGraphEdge{Source: pair.source, Target: pair.target}, traces: make(map[string]struct{})}
			pairs[pair] = calls
		}
		calls.traces[id.trace] = struct{}{}
		calls.edge.Calls++
		if isErrorTransactionStatus(child.status) {
			calls.edge.Errors++
		} else if child.status != "ok" {
			calls.edge.UnknownOutcomes++
		}
		if child.duration >= 0 {
			calls.durations = append(calls.durations, child.duration)
		} else {
			calls.edge.MissingDurations++
		}
	}
	ranked := slices.Collect(maps.Values(pairs))
	slices.SortFunc(ranked, func(a, b *graphCalls) int {
		return cmp.Or(cmp.Compare(b.edge.Calls, a.edge.Calls), cmp.Compare(a.edge.Source, b.edge.Source), cmp.Compare(a.edge.Target, b.edge.Target))
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
		g.coverage.EdgesTruncated = true
	}
	graph := &model.ServiceGraph{
		ProjectID: g.filter.projectID, From: g.filter.from, To: g.filter.to,
		Edges: []model.ServiceGraphEdge{}, SamplingUnknown: true, Coverage: g.coverage,
		Truncated: g.coverage.ScanTruncated || g.coverage.EdgesTruncated,
	}
	for _, calls := range ranked {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		edge := calls.edge
		edge.CallsPerSecond = float64(edge.Calls) / graph.To.Sub(graph.From).Seconds()
		if known := edge.Calls - edge.UnknownOutcomes; known > 0 {
			edge.ErrorFraction = new(float64(edge.Errors) / float64(known))
		}
		if n := len(calls.durations); n > 0 {
			slices.Sort(calls.durations)
			edge.P95Ms = new(float64(calls.durations[(95*n-1)/100]) / float64(time.Millisecond))
		}
		examples := slices.Sorted(maps.Keys(calls.traces))
		if len(examples) > maxGraphExamples {
			examples = examples[:maxGraphExamples]
			edge.ExamplesTruncated = true
			graph.Truncated = true
		}
		for _, trace := range examples {
			edge.Examples = append(edge.Examples, model.ServiceGraphExample{ProjectID: graph.ProjectID, TraceID: trace})
		}
		graph.Edges = append(graph.Edges, edge)
	}
	return graph, ctx.Err()
}
