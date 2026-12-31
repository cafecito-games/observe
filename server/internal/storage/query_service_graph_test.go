// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestServiceGraphDirectedCalls(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	midnight := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	query := model.ServiceGraphQuery{Project: "game-server", From: midnight, To: midnight.Add(10 * time.Second)}
	tx := func(id, span, parent, service, project string, start time.Time, duration time.Duration, status string) model.TransactionRecord {
		rec := makeTraceTransaction(id, "trace1", project, id, "http", status, start, start.Add(duration), service, "", "", "", nil, nil)
		rec.SpanID = span
		rec.RawPayload = fmt.Appendf(nil, `{"contexts":{"trace":{"parent_span_id":%q}},"start_timestamp":%q,"timestamp":%q}`, parent, start.Format(time.RFC3339Nano), rec.Timestamp.Format(time.RFC3339Nano))
		return rec
	}
	root := tx("parent", "a", "", "A", "1", midnight.Add(-time.Second), time.Millisecond, "ok")
	collision := tx("collision", "a", "", "C", "2", midnight, time.Millisecond, "ok")
	success := tx("success", "b1", "a", "B", "1", midnight, 2*time.Millisecond, "ok")
	failure := tx("failure", "b2", "a", "B", "1", query.To, 50*time.Millisecond, "deadline_exceeded")
	reverse := map[string]any{"span_id": "return", "parent_span_id": "b1", "start_timestamp": midnight, "attributes": map[string]any{"service.name": "A"}}
	nested := makeTraceTransaction("container", "trace1", "1", "t", "http", "ok", midnight, query.To, "A", "", "", "", nil, []map[string]any{
		reverse, reverse,
		{"span_id": "orphan", "parent_span_id": "lost", "start_timestamp": midnight, "service": "A"},
		{"span_id": "no-parent", "start_timestamp": midnight, "service": "A"},
		{"span_id": "invalid", "parent_span_id": "a", "start_timestamp": "not-a-time", "service": "B"},
		{"span_id": "wrong-trace", "trace_id": "other", "parent_span_id": "a", "start_timestamp": midnight, "service": "B"},
		{"span_id": "same", "parent_span_id": "a", "start_timestamp": midnight, "service": "A"},
		{"span_id": "missing", "parent_span_id": "a", "start_timestamp": midnight},
		{"span_id": "bad", "parent_span_id": "ambiguous", "start_timestamp": midnight, "service": "B"},
		{"span_id": "outside", "parent_span_id": "a", "start_timestamp": query.To.Add(time.Nanosecond), "service": "B"},
	})
	ingestTransactions(t, store, root, collision, success, failure, nested,
		tx("a1", "ambiguous", "", "A", "1", midnight, time.Second, ""),
		tx("a2", "ambiguous", "", "C", "1", midnight, time.Second, ""))
	graph, err := store.QueryServiceGraph(t.Context(), query)
	require.NoError(t, err)
	require.False(t, graph.Truncated)
	require.True(t, graph.SamplingUnknown)
	require.Len(t, graph.Edges, 2)
	edge := graph.Edges[0]
	require.Equal(t, "A", edge.Source)
	require.Equal(t, "B", edge.Target)
	require.Equal(t, 2, edge.Calls)
	require.InDelta(t, 0.2, edge.CallsPerSecond, 1e-9)
	require.Equal(t, 1, edge.Errors)
	require.InDelta(t, 0.5, *edge.ErrorFraction, 1e-9)
	require.InDelta(t, 50.0, *edge.P95Ms, 1e-9)
	require.Len(t, edge.Examples, 1)
	require.Equal(t, "trace1", edge.Examples[0].TraceID)
	require.Equal(t, "1", edge.Examples[0].ProjectID)
	other := graph.Edges[1]
	require.Equal(t, "B", other.Source)
	require.Equal(t, "A", other.Target)
	require.Equal(t, 1, other.Calls)
	require.Nil(t, other.ErrorFraction)
	require.Nil(t, other.P95Ms)
	require.Equal(t, 1, other.UnknownOutcomes)
	require.Equal(t, 1, other.MissingDurations)
	require.Equal(t, 1, graph.Coverage.Duplicates)
	require.Equal(t, 2, graph.Coverage.Orphans)
	require.Equal(t, 2, graph.Coverage.InvalidSpans)
	require.Equal(t, 1, graph.Coverage.SameService)
	require.Equal(t, 1, graph.Coverage.MissingService)
	require.Equal(t, 1, graph.Coverage.AmbiguousParents)
	replay, err := store.QueryServiceGraph(t.Context(), query)
	require.NoError(t, err)
	require.Equal(t, graph, replay)
	query.Limit = 1
	limited, err := store.QueryServiceGraph(t.Context(), query)
	require.NoError(t, err)
	require.True(t, limited.Truncated)
	require.True(t, limited.Coverage.EdgesTruncated)
	require.Equal(t, graph.Edges[:1], limited.Edges)
}

func TestServiceGraphBudgets(t *testing.T) {
	base := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	query := model.ServiceGraphQuery{Project: "1", From: base, To: base.Add(time.Hour)}
	store := openTestStore(t, func(cfg *config.StorageConfig) { cfg.MaxTraceScanRows = 5 }, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	for i := range 6 {
		id := fmt.Sprintf("tx%d", i)
		child := map[string]any{"span_id": "child", "parent_span_id": "span-" + id, "start_timestamp": base, "timestamp": base.Add(time.Second), "service": "B"}
		ingestTransactions(t, store, makeTraceTransaction(id, id, "1", "t", "http", "ok", base, base.Add(time.Second), "A", "", "", "", nil, []map[string]any{child}))
	}
	graph, err := store.QueryServiceGraph(t.Context(), query)
	require.NoError(t, err)
	require.True(t, graph.Truncated)
	require.True(t, graph.Coverage.ScanTruncated)
	require.Len(t, graph.Edges, 1)
	require.Equal(t, 5, graph.Edges[0].Calls)
	require.Len(t, graph.Edges[0].Examples, 3)
	require.True(t, graph.Edges[0].ExamplesTruncated)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = store.QueryServiceGraph(ctx, query)
	require.ErrorIs(t, err, context.Canceled)
}

func TestServiceGraphMissingRootTimes(t *testing.T) {
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	base := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	root := makeTraceTransaction("parent", "shared", "1", "t", "http", "ok", base, base, "A", "", "", "", nil, nil)
	noStart := makeTraceTransaction("no-start", "shared", "1", "t", "http", "ok", base, base, "B", "", "", "", nil, nil)
	noStart.RawPayload = fmt.Appendf(nil, `{"contexts":{"trace":{"parent_span_id":"span-parent"}},"timestamp":%q}`, base.Format(time.RFC3339Nano))
	noEnd := makeTraceTransaction("no-end", "shared", "1", "t", "http", "unknown", base, base, "B", "", "", "", nil, nil)
	noEnd.RawPayload = fmt.Appendf(nil, `{"contexts":{"trace":{"parent_span_id":"span-parent"}},"start_timestamp":%q}`, base.Format(time.RFC3339Nano))
	ingestTransactions(t, store, root, noStart, noEnd)
	graph, err := store.QueryServiceGraph(t.Context(), model.ServiceGraphQuery{Project: "1", From: base, To: base.Add(time.Minute)})
	require.NoError(t, err)
	require.Len(t, graph.Edges, 1)
	require.Equal(t, 1, graph.Edges[0].Calls)
	require.Nil(t, graph.Edges[0].P95Ms)
	require.Equal(t, 1, graph.Coverage.InvalidSpans)
}
