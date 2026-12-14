// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/cafecito-games/observe/sdk/go/client"
)

// ExampleClient_QueryTraceSummaries_partialCoverage demonstrates opting in to
// bounded partial trace coverage, preserving all query options while following
// opaque continuation cursors, and inspecting Coverage even when HasMore is
// false.
func ExampleClient_QueryTraceSummaries_partialCoverage() {
	requestedFrom := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	requestedTo := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	effectiveFrom := time.Date(2026, 12, 10, 10, 45, 0, 1, time.UTC)
	pageTwoCursor := "eyJ2IjoyLCJ0IjoxNzY1MzY1NjAwMDAwMDAwMDAxLCJpZCI6InRyYWNlLTEifQ"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("cursor") == "" {
			_, _ = fmt.Fprintf(
				w,
				`{"traces":[{"trace_id":"trace-1","name":"POST /checkout","started_at":"2026-12-10T10:59:00Z","last_activity_at":"2026-12-10T10:59:01Z","duration_ms":1000,"services":["checkout-api"],"span_count":3,"transaction_count":1,"error_count":1}],"next_cursor":%q,"has_more":true,"coverage":{"partial":true,"reason":"materialized_trace_limit","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":2,"candidate_limit":2}}`,
				pageTwoCursor,
				requestedFrom.Format(time.RFC3339Nano),
				requestedTo.Format(time.RFC3339Nano),
				effectiveFrom.Format(time.RFC3339Nano),
				requestedTo.Format(time.RFC3339Nano),
			)
			return
		}
		_, _ = fmt.Fprintf(
			w,
			`{"traces":[{"trace_id":"trace-2","name":"POST /checkout","started_at":"2026-12-10T10:50:00Z","last_activity_at":"2026-12-10T10:50:01Z","duration_ms":500,"services":["checkout-api"],"span_count":2,"transaction_count":1,"error_count":1}],"has_more":false,"coverage":{"partial":true,"reason":"materialized_trace_limit","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":2,"candidate_limit":2}}`,
			requestedFrom.Format(time.RFC3339Nano),
			requestedTo.Format(time.RFC3339Nano),
			effectiveFrom.Format(time.RFC3339Nano),
			requestedTo.Format(time.RFC3339Nano),
		)
	}))
	defer server.Close()

	apiClient := client.New(server.URL, "query-token", client.WithHTTPClient(server.Client()))
	query := client.TraceSummaryQuery{
		Project:      "game-server",
		From:         requestedFrom,
		To:           requestedTo,
		ErrorsOnly:   true,
		Limit:        1,
		AllowPartial: true,
	}

	var (
		collected    []string
		lastCoverage *client.TraceQueryCoverage
	)
	for {
		page, err := apiClient.QueryTraceSummaries(context.Background(), query)
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		for _, trace := range page.Traces {
			collected = append(collected, trace.TraceID)
		}
		lastCoverage = page.Coverage
		if !page.HasMore {
			break
		}
		// Preserve every query option (including AllowPartial, From, To, and
		// filters) and pass the opaque cursor verbatim to fetch the next page.
		query.Cursor = page.NextCursor
	}

	fmt.Printf("traces=%v\n", collected)
	// Even when HasMore is false, check Coverage.Partial to see whether history
	// strictly before Coverage.EffectiveFrom remained unsearched.
	if lastCoverage != nil && lastCoverage.Partial {
		fmt.Printf(
			"partial=true reason=%s covered=%s..%s examined=%d/%d\n",
			lastCoverage.Reason,
			lastCoverage.EffectiveFrom.Format(time.RFC3339Nano),
			lastCoverage.EffectiveTo.Format(time.RFC3339Nano),
			lastCoverage.CandidatesExamined,
			lastCoverage.CandidateLimit,
		)
	}

	// Output:
	// traces=[trace-1 trace-2]
	// partial=true reason=materialized_trace_limit covered=2026-12-10T10:45:00.000000001Z..2026-12-10T11:00:00Z examined=2/2
}
