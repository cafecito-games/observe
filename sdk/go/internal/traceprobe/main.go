// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Command traceprobe exercises sdk/go/client's aggregated trace summary and
// contextual trace facet APIs against live Observe servers with GOWORK=off.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/cafecito-games/observe/sdk/go/client"
)

type traceProbeConfig struct {
	QueryURL            string    `json:"query_url"`
	EmptyQueryURL       string    `json:"empty_query_url"`
	RowBudgetQueryURL   string    `json:"row_budget_query_url"`
	CardBudgetQueryURL  string    `json:"card_budget_query_url"`
	SlowURL             string    `json:"slow_url"`
	QueryToken          string    `json:"query_token"`
	QueryDeviceToken    string    `json:"query_device_token"`
	PushOnlyDeviceToken string    `json:"push_only_device_token"`
	ProjectSlug         string    `json:"project_slug"`
	CrossTraceID        string    `json:"cross_trace_id"`
	MiddleTraceID       string    `json:"middle_trace_id"`
	OldestTraceID       string    `json:"oldest_trace_id"`
	From                time.Time `json:"from"`
	To                  time.Time `json:"to"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "traceprobe failed: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	rawConfig := os.Getenv("OBSERVE_TRACE_PROBE_CONFIG")
	if rawConfig == "" {
		return errors.New("OBSERVE_TRACE_PROBE_CONFIG is required")
	}
	var cfg traceProbeConfig
	if err := json.Unmarshal([]byte(rawConfig), &cfg); err != nil {
		return fmt.Errorf("decode probe config: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	api := client.New(cfg.QueryURL, cfg.QueryToken)

	if err := checkPopulatedAndCrossPartition(ctx, api, cfg); err != nil {
		return fmt.Errorf("populated and cross-partition: %w", err)
	}
	if err := checkPagination(ctx, api, cfg); err != nil {
		return fmt.Errorf("pagination: %w", err)
	}
	if err := checkFilters(ctx, api, cfg); err != nil {
		return fmt.Errorf("filters: %w", err)
	}
	if err := checkFacetsAndTruncation(ctx, api, cfg); err != nil {
		return fmt.Errorf("facets and truncation: %w", err)
	}
	if err := checkEmptyResponses(ctx, api, cfg); err != nil {
		return fmt.Errorf("empty responses: %w", err)
	}
	if err := checkAuthAndMalformed(ctx, api, cfg); err != nil {
		return fmt.Errorf("auth and malformed: %w", err)
	}
	if err := checkBudgetsAndCancellation(ctx, cfg); err != nil {
		return fmt.Errorf("budgets and cancellation: %w", err)
	}
	if err := checkExistingTransactionsAndGetTraceCompatibility(ctx, api, cfg); err != nil {
		return fmt.Errorf("existing compatibility: %w", err)
	}
	return nil
}

func checkPopulatedAndCrossPartition(ctx context.Context, api *client.Client, cfg traceProbeConfig) error {
	page, err := api.QueryTraceSummaries(ctx, client.TraceSummaryQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Limit:   10,
	})
	if err != nil {
		return err
	}
	if len(page.Traces) != 3 {
		return fmt.Errorf("expected 3 trace summaries, got %d", len(page.Traces))
	}
	if page.HasMore || page.NextCursor != "" {
		return fmt.Errorf("expected single page with has_more=false, got has_more=%v next_cursor=%q", page.HasMore, page.NextCursor)
	}

	cross := page.Traces[0]
	if cross.TraceID != cfg.CrossTraceID {
		return fmt.Errorf("expected newest trace %s, got %s", cfg.CrossTraceID, cross.TraceID)
	}
	if cross.Name != "POST /checkout" {
		return fmt.Errorf("expected representative name POST /checkout, got %q", cross.Name)
	}
	if cross.TransactionCount != 2 {
		return fmt.Errorf("expected transaction_count=2, got %d", cross.TransactionCount)
	}
	if cross.ErrorCount != 1 {
		return fmt.Errorf("expected error_count=1 from child span, got %d", cross.ErrorCount)
	}
	expectedServices := []string{"checkout-api", "payments-api", "postgres"}
	if !slices.Equal(cross.Services, expectedServices) {
		return fmt.Errorf("expected services %v, got %v", expectedServices, cross.Services)
	}
	if cross.Environment != "production" || cross.Release != "2026.12.09" {
		return fmt.Errorf("unexpected environment/release: %q/%q", cross.Environment, cross.Release)
	}
	return nil
}

func checkPagination(ctx context.Context, api *client.Client, cfg traceProbeConfig) error {
	var collected []string
	var cursor string
	for pageNum := 1; pageNum <= 5; pageNum++ {
		page, err := api.QueryTraceSummaries(ctx, client.TraceSummaryQuery{
			Project: cfg.ProjectSlug,
			From:    cfg.From,
			To:      cfg.To,
			Limit:   1,
			Cursor:  cursor,
		})
		if err != nil {
			return fmt.Errorf("page %d: %w", pageNum, err)
		}
		if len(page.Traces) != 1 {
			return fmt.Errorf("page %d: expected 1 trace, got %d", pageNum, len(page.Traces))
		}
		collected = append(collected, page.Traces[0].TraceID)
		if !page.HasMore {
			if page.NextCursor != "" {
				return fmt.Errorf("page %d: has_more=false but next_cursor=%q", pageNum, page.NextCursor)
			}
			break
		}
		if page.NextCursor == "" {
			return fmt.Errorf("page %d: has_more=true with empty next_cursor", pageNum)
		}
		cursor = page.NextCursor
	}

	expectedOrder := []string{cfg.CrossTraceID, cfg.MiddleTraceID, cfg.OldestTraceID}
	if !slices.Equal(collected, expectedOrder) {
		return fmt.Errorf("paginated trace IDs mismatch: got %v want %v", collected, expectedOrder)
	}
	return nil
}

func checkFilters(ctx context.Context, api *client.Client, cfg traceProbeConfig) error {
	// Repeated service OR filter + errors_only + tag + duration bounds.
	page, err := api.QueryTraceSummaries(ctx, client.TraceSummaryQuery{
		Project:       cfg.ProjectSlug,
		From:          cfg.From,
		To:            cfg.To,
		Search:        "checkout",
		Services:      []string{"postgres", "nonexistent-svc"},
		Environment:   "production",
		Release:       "2026.12.09",
		Ops:           []string{"http.client", "grpc.client"},
		ServerID:      "node-2",
		ErrorsOnly:    true,
		MinDurationMs: new(float64(100)),
		MaxDurationMs: new(float64(10000)),
		Tags: []client.TraceTagFilter{
			{Key: "tier", Value: "edge"},
			{Key: "region", Value: "eu-west"},
		},
	})
	if err != nil {
		return err
	}
	if len(page.Traces) != 1 || page.Traces[0].TraceID != cfg.CrossTraceID {
		return fmt.Errorf("expected only %s for combined filters, got %+v", cfg.CrossTraceID, page.Traces)
	}
	return nil
}

func checkFacetsAndTruncation(ctx context.Context, api *client.Client, cfg traceProbeConfig) error {
	facets, err := api.QueryTraceFacets(ctx, client.TraceFacetQuery{
		Project:    cfg.ProjectSlug,
		From:       cfg.From,
		To:         cfg.To,
		ErrorsOnly: true,
		FieldLimit: 3,
		ValueLimit: 1,
	})
	if err != nil {
		return err
	}
	if facets.MatchingTraces != 1 {
		return fmt.Errorf("expected matching_traces=1 for errors_only facets, got %d", facets.MatchingTraces)
	}
	if !facets.FieldsTruncated {
		return errors.New("expected fields_truncated=true with field_limit=3")
	}
	if len(facets.Fields) != 3 {
		return fmt.Errorf("expected 3 facet fields, got %d", len(facets.Fields))
	}
	if facets.Fields[0].Key != "service" || facets.Fields[0].Kind != client.TraceFacetFieldPromoted {
		return fmt.Errorf("unexpected first facet field: %+v", facets.Fields[0])
	}
	if !facets.Fields[0].ValuesTruncated || len(facets.Fields[0].Values) != 1 {
		return fmt.Errorf("expected service values truncated to 1, got %+v", facets.Fields[0])
	}
	return nil
}

func checkEmptyResponses(ctx context.Context, api *client.Client, cfg traceProbeConfig) error {
	filteredPage, err := api.QueryTraceSummaries(ctx, client.TraceSummaryQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Ops:     []string{"no.such.op"},
	})
	if err != nil {
		return err
	}
	if filteredPage.Traces == nil || len(filteredPage.Traces) != 0 {
		return fmt.Errorf("expected empty non-nil traces slice, got %+v", filteredPage.Traces)
	}

	emptyAPI := client.New(cfg.EmptyQueryURL, cfg.QueryToken)
	emptyPage, err := emptyAPI.QueryTraceSummaries(ctx, client.TraceSummaryQuery{
		From: cfg.From,
		To:   cfg.To,
	})
	if err != nil {
		return err
	}
	if emptyPage.Traces == nil || len(emptyPage.Traces) != 0 {
		return fmt.Errorf("expected empty non-nil traces slice from empty server, got %+v", emptyPage.Traces)
	}

	emptyFacets, err := emptyAPI.QueryTraceFacets(ctx, client.TraceFacetQuery{
		From: cfg.From,
		To:   cfg.To,
	})
	if err != nil {
		return err
	}
	if emptyFacets.MatchingTraces != 0 || emptyFacets.Fields == nil || len(emptyFacets.Fields) != 0 {
		return fmt.Errorf("expected empty facets response, got %+v", emptyFacets)
	}
	return nil
}

func checkAuthAndMalformed(ctx context.Context, api *client.Client, cfg traceProbeConfig) error {
	// 401 unauthorized.
	unauth := client.New(cfg.QueryURL, "wrong-token")
	for _, call := range []func() error{
		func() error { _, err := unauth.QueryTraceSummaries(ctx, client.TraceSummaryQuery{}); return err },
		func() error { _, err := unauth.QueryTraceFacets(ctx, client.TraceFacetQuery{}); return err },
	} {
		var apiErr *client.APIError
		if err := call(); !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnauthorized {
			return fmt.Errorf("expected 401 APIError, got %v", err)
		}
	}

	// 403 forbidden for push-only device.
	pushClient := client.New(cfg.QueryURL, cfg.PushOnlyDeviceToken)
	for _, call := range []func() error{
		func() error { _, err := pushClient.QueryTraceSummaries(ctx, client.TraceSummaryQuery{}); return err },
		func() error { _, err := pushClient.QueryTraceFacets(ctx, client.TraceFacetQuery{}); return err },
	} {
		var apiErr *client.APIError
		if err := call(); !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden {
			return fmt.Errorf("expected 403 APIError, got %v", err)
		}
	}

	// 200 for query-grant device.
	queryDeviceClient := client.New(cfg.QueryURL, cfg.QueryDeviceToken)
	if _, err := queryDeviceClient.QueryTraceSummaries(ctx, client.TraceSummaryQuery{From: cfg.From, To: cfg.To}); err != nil {
		return fmt.Errorf("query-grant device QueryTraceSummaries failed: %w", err)
	}
	if _, err := queryDeviceClient.QueryTraceFacets(ctx, client.TraceFacetQuery{From: cfg.From, To: cfg.To}); err != nil {
		return fmt.Errorf("query-grant device QueryTraceFacets failed: %w", err)
	}

	// 400 for malformed cursor and over-max limits sent to live server.
	for _, call := range []func() error{
		func() error {
			_, err := api.QueryTraceSummaries(ctx, client.TraceSummaryQuery{Cursor: "bad-cursor"})
			return err
		},
		func() error {
			_, err := api.QueryTraceSummaries(ctx, client.TraceSummaryQuery{Limit: 201})
			return err
		},
		func() error {
			_, err := api.QueryTraceFacets(ctx, client.TraceFacetQuery{FieldLimit: 101})
			return err
		},
		func() error {
			_, err := api.QueryTraceFacets(ctx, client.TraceFacetQuery{ValueLimit: 101})
			return err
		},
	} {
		var apiErr *client.APIError
		if err := call(); !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
			return fmt.Errorf("expected 400 APIError, got %v", err)
		}
	}
	return nil
}

func checkBudgetsAndCancellation(ctx context.Context, cfg traceProbeConfig) error {
	rowBudgetAPI := client.New(cfg.RowBudgetQueryURL, cfg.QueryToken)
	var apiErr *client.APIError
	if _, err := rowBudgetAPI.QueryTraceSummaries(ctx, client.TraceSummaryQuery{From: cfg.From, To: cfg.To}); !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
		return fmt.Errorf("expected 400 for trace row scan budget, got %v", err)
	}

	cardBudgetAPI := client.New(cfg.CardBudgetQueryURL, cfg.QueryToken)
	apiErr = nil
	if _, err := cardBudgetAPI.QueryTraceFacets(ctx, client.TraceFacetQuery{From: cfg.From, To: cfg.To}); !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
		return fmt.Errorf("expected 400 for trace facet distinct budget, got %v", err)
	}

	slowAPI := client.New(cfg.SlowURL, cfg.QueryToken)
	cancelCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	if _, err := slowAPI.QueryTraceSummaries(cancelCtx, client.TraceSummaryQuery{From: cfg.From, To: cfg.To}); !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("expected context cancellation on slow trace endpoint, got %v", err)
	}
	return nil
}

func checkExistingTransactionsAndGetTraceCompatibility(ctx context.Context, api *client.Client, cfg traceProbeConfig) error {
	transactions, err := api.QueryTransactions(ctx, client.TransactionQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Limit:   10,
	})
	if err != nil {
		return fmt.Errorf("QueryTransactions: %w", err)
	}
	if len(transactions) != 4 {
		return fmt.Errorf("expected 4 individual transactions, got %d", len(transactions))
	}

	bundle, err := api.GetTrace(ctx, cfg.CrossTraceID)
	if err != nil {
		return fmt.Errorf("GetTrace: %w", err)
	}
	if bundle.TraceID != cfg.CrossTraceID || len(bundle.Transactions) != 2 {
		return fmt.Errorf("unexpected trace bundle: trace_id=%s txns=%d", bundle.TraceID, len(bundle.Transactions))
	}
	return nil
}
