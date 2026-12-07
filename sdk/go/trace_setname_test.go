// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpanSetNameUpdatesRootAndChild(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	rootCtx, root, err := client.StartSpan(context.Background(), SpanOptions{
		Name:      "GET",
		Operation: "http.server",
	})
	require.NoError(t, err, "StartSpan(root)")

	_, child, err := client.StartSpan(rootCtx, SpanOptions{
		Name:      "query",
		Operation: "db.query",
	})
	require.NoError(t, err, "StartSpan(child)")

	require.NoError(t, child.SetName("  SELECT users  "), "SetName(child)")
	require.NoError(t, child.End(SpanStatusOK), "End(child)")

	require.NoError(t, root.SetName("  GET /users/{id}  "), "SetName(root)")
	require.NoError(t, root.End(SpanStatusOK), "End(root)")
	require.NoError(t, flush(t, client), "Flush")

	payload := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "transaction")[0]
	assert.Equal(t, "GET /users/{id}", payload["transaction"], "updated transaction name")

	spans, _ := payload["spans"].([]any)
	require.Len(t, spans, 1)
	childMap, _ := spans[0].(map[string]any)
	assert.Equal(t, "SELECT users", childMap["description"], "updated child span description")
}

func TestSpanSetNameValidationAndEnded(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	_, span, err := client.StartSpan(context.Background(), SpanOptions{Name: "initial"})
	require.NoError(t, err, "StartSpan")

	require.ErrorIs(t, span.SetName(""), ErrInvalidTelemetry)
	require.ErrorIs(t, span.SetName("   \t\n  "), ErrInvalidTelemetry)

	require.NoError(t, span.End(SpanStatusOK), "End")
	require.ErrorIs(t, span.SetName("after-end"), ErrSpanEnded)
	require.NoError(t, flush(t, client), "Flush")

	payload := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "transaction")[0]
	assert.Equal(t, "initial", payload["transaction"], "invalid and post-end SetName calls must not change the name")
}

func TestSpanSetNameNilReceiver(t *testing.T) {
	t.Parallel()

	var span *Span
	require.NoError(t, span.SetName("GET /health"))
	require.NoError(t, span.SetName(""))
}

func TestSpanSetNameConcurrent(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	_, span, err := client.StartSpan(context.Background(), SpanOptions{Name: "initial"})
	require.NoError(t, err, "StartSpan")

	var group sync.WaitGroup
	for worker := range 8 {
		group.Add(1)
		go func(id int) {
			defer group.Done()
			for iteration := range 50 {
				_ = span.SetName(fmt.Sprintf("worker-%d-%d", id, iteration))
				_ = span.SetAttribute("iteration", iteration)
			}
		}(worker)
	}

	require.NoError(t, span.End(SpanStatusOK), "End")
	group.Wait()
	require.NoError(t, flush(t, client), "Flush")

	payload := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "transaction")[0]
	name, _ := payload["transaction"].(string)
	assert.NotEmpty(t, name)
}
