// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Command logprobe exercises sdk/go/client's log predicate, SSE tail, and
// contextual log facet APIs against a live Observe server with GOWORK=off.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/sdk/go/client"
)

type probeConfig struct {
	QueryURL            string    `json:"query_url"`
	RowBudgetQueryURL   string    `json:"row_budget_query_url"`
	CardBudgetQueryURL  string    `json:"card_budget_query_url"`
	SlowFacetsURL       string    `json:"slow_facets_url"`
	TriggerSSEIngestURL string    `json:"trigger_sse_ingest_url"`
	QueryToken          string    `json:"query_token"`
	QueryDeviceToken    string    `json:"query_device_token"`
	PushOnlyDeviceToken string    `json:"push_only_device_token"`
	ProjectSlug         string    `json:"project_slug"`
	From                time.Time `json:"from"`
	To                  time.Time `json:"to"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "logprobe failed: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	rawConfig := os.Getenv("OBSERVE_LOG_PROBE_CONFIG")
	if rawConfig == "" {
		return errors.New("OBSERVE_LOG_PROBE_CONFIG is required")
	}
	var cfg probeConfig
	if err := json.Unmarshal([]byte(rawConfig), &cfg); err != nil {
		return fmt.Errorf("decode probe config: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	api := client.New(cfg.QueryURL, cfg.QueryToken)

	if err := checkBackwardCompatibleExact(ctx, api, cfg); err != nil {
		return fmt.Errorf("backward-compatible exact queries: %w", err)
	}
	if err := checkWildcardsAndEscapes(ctx, api, cfg); err != nil {
		return fmt.Errorf("wildcards and escapes: %w", err)
	}
	if err := checkNotAndExistsPredicates(ctx, api, cfg); err != nil {
		return fmt.Errorf("not and exists predicates: %w", err)
	}
	if err := checkMalformedAndAuthErrors(ctx, api, cfg); err != nil {
		return fmt.Errorf("malformed and auth errors: %w", err)
	}
	if err := checkKeysetPaginationUnderPostFiltering(ctx, api, cfg); err != nil {
		return fmt.Errorf("keyset pagination under post-filtering: %w", err)
	}
	if err := checkHistoryAndSSEParity(ctx, api, cfg); err != nil {
		return fmt.Errorf("history vs SSE parity: %w", err)
	}
	if err := checkContextualLogFacets(ctx, api, cfg); err != nil {
		return fmt.Errorf("contextual log facets: %w", err)
	}
	if err := checkFacetBudgetsAndCancellation(ctx, cfg); err != nil {
		return fmt.Errorf("facet budgets and cancellation: %w", err)
	}

	return nil
}

func checkBackwardCompatibleExact(ctx context.Context, api *client.Client, cfg probeConfig) error {
	page, err := api.QueryLogs(ctx, client.LogQuery{
		Project:     cfg.ProjectSlug,
		From:        cfg.From,
		To:          cfg.To,
		Service:     "uzir-api",
		Environment: "prod",
		ServerID:    "node-1",
		Release:     "v1.0.0",
		TraceID:     "trace-exact-1",
		Attributes:  map[string]string{"region": "eu-west", "tier": "edge"},
		Limit:       20,
	})
	if err != nil {
		return err
	}
	if len(page.Logs) != 1 || page.Logs[0].Body != "uzir-api exact prod" {
		return fmt.Errorf("unexpected exact query result: %+v", page.Logs)
	}
	return nil
}

func checkWildcardsAndEscapes(ctx context.Context, api *client.Client, cfg probeConfig) error {
	// Full-value wildcard: uzir-* matches uzir-api and uzir-world, not my-uzir-api or billing-api.
	wildcardPage, err := api.QueryLogs(ctx, client.LogQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Service: "uzir-*",
		Limit:   50,
	})
	if err != nil {
		return err
	}
	services := collectServices(wildcardPage.Logs)
	for _, svc := range services {
		if !strings.HasPrefix(svc, "uzir-") {
			return fmt.Errorf("service=uzir-* matched non-prefixed service %q", svc)
		}
	}
	if !slices.Contains(services, "uzir-api") || !slices.Contains(services, "uzir-world") {
		return fmt.Errorf("service=uzir-* missing expected services, got %v", services)
	}

	// Single-rune wildcard '?': node-? matches node-1, node-2, not node-10.
	qMarkPage, err := api.QueryLogs(ctx, client.LogQuery{
		Project:  cfg.ProjectSlug,
		From:     cfg.From,
		To:       cfg.To,
		ServerID: "node-?",
		Limit:    50,
	})
	if err != nil {
		return err
	}
	if len(qMarkPage.Logs) == 0 {
		return errors.New("server_id=node-? returned no logs")
	}
	for _, rec := range qMarkPage.Logs {
		if len(rec.ServerID) != len("node-1") || !strings.HasPrefix(rec.ServerID, "node-") {
			return fmt.Errorf("server_id=node-? matched unexpected server_id %q", rec.ServerID)
		}
	}

	// Escaped literals: \*, \?, \\ match literal characters only.
	escapedStarPage, err := api.QueryLogs(ctx, client.LogQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Service: `svc\*literal`,
		Limit:   20,
	})
	if err != nil {
		return err
	}
	if len(escapedStarPage.Logs) != 1 || escapedStarPage.Logs[0].Service != "svc*literal" {
		return fmt.Errorf("escaped star mismatch: %+v", escapedStarPage.Logs)
	}

	escapedQuestionPage, err := api.QueryLogs(ctx, client.LogQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Service: `svc\?one`,
		Limit:   20,
	})
	if err != nil {
		return err
	}
	if len(escapedQuestionPage.Logs) != 1 || escapedQuestionPage.Logs[0].Service != "svc?one" {
		return fmt.Errorf("escaped question mismatch: %+v", escapedQuestionPage.Logs)
	}

	escapedBackslashPage, err := api.QueryLogs(ctx, client.LogQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Predicates: []client.LogPredicate{
			{Field: "attr.path", Operator: client.LogPredicateOperatorMatch, Value: `dir\\file`},
		},
		Limit: 20,
	})
	if err != nil {
		return err
	}
	if len(escapedBackslashPage.Logs) != 1 || escapedBackslashPage.Logs[0].Body != "escaped backslash literal" {
		return fmt.Errorf("escaped backslash mismatch: %+v", escapedBackslashPage.Logs)
	}

	return nil
}

func checkNotAndExistsPredicates(ctx context.Context, api *client.Client, cfg probeConfig) error {
	// Combine promoted wildcard match, promoted not_match, attribute not_match, and attribute exists.
	page, err := api.QueryLogs(ctx, client.LogQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Predicates: []client.LogPredicate{
			{Field: "service", Operator: client.LogPredicateOperatorMatch, Value: "uzir-*"},
			{Field: "environment", Operator: client.LogPredicateOperatorNotMatch, Value: "staging"},
			{Field: "attr.region", Operator: client.LogPredicateOperatorNotMatch, Value: "us-*"},
			{Field: "attr.tier", Operator: client.LogPredicateOperatorExists},
			{Field: "trace_id", Operator: client.LogPredicateOperatorExists},
		},
		Limit: 50,
	})
	if err != nil {
		return err
	}
	if len(page.Logs) != 1 || page.Logs[0].Body != "uzir-api exact prod" {
		return fmt.Errorf("not+exists predicate mismatch: %+v", page.Logs)
	}

	// exists on promoted field release excludes logs without release.
	releasePage, err := api.QueryLogs(ctx, client.LogQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Predicates: []client.LogPredicate{
			{Field: "service", Operator: client.LogPredicateOperatorMatch, Value: "billing-api"},
			{Field: "release", Operator: client.LogPredicateOperatorExists},
		},
		Limit: 50,
	})
	if err != nil {
		return err
	}
	if len(releasePage.Logs) != 0 {
		return fmt.Errorf("expected 0 billing-api logs with release, got %d", len(releasePage.Logs))
	}

	return nil
}

func checkMalformedAndAuthErrors(ctx context.Context, api *client.Client, cfg probeConfig) error {
	// Malformed glob patterns return 400 from QueryLogs, TailLogs, and QueryLogFacets.
	for _, badPattern := range []string{`bad\`, `\x`} {
		_, err := api.QueryLogs(ctx, client.LogQuery{
			Project: cfg.ProjectSlug,
			From:    cfg.From,
			To:      cfg.To,
			Service: badPattern,
		})
		if err := requireAPIStatus(err, http.StatusBadRequest); err != nil {
			return fmt.Errorf("QueryLogs(%q): %w", badPattern, err)
		}

		_, err = api.QueryLogFacets(ctx, client.LogFacetQuery{
			Project: cfg.ProjectSlug,
			From:    cfg.From,
			To:      cfg.To,
			Service: badPattern,
		})
		if err := requireAPIStatus(err, http.StatusBadRequest); err != nil {
			return fmt.Errorf("QueryLogFacets(%q): %w", badPattern, err)
		}

		recordsCh, errCh := api.TailLogs(ctx, client.LogQuery{
			Project: cfg.ProjectSlug,
			Service: badPattern,
		})
		for range recordsCh {
		}
		if err := requireAPIStatus(<-errCh, http.StatusBadRequest); err != nil {
			return fmt.Errorf("TailLogs(%q): %w", badPattern, err)
		}
	}

	// Client-side duplicate/conflicting predicates fail closed before HTTP.
	_, err := api.QueryLogs(ctx, client.LogQuery{
		Service: "uzir-api",
		Predicates: []client.LogPredicate{
			{Field: "service", Operator: client.LogPredicateOperatorNotMatch, Value: "uzir-world"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "duplicate or conflicting") {
		return fmt.Errorf("expected client duplicate/conflicting error, got %v", err)
	}

	// Unauthorized (401) and forbidden (403) requests.
	unauthClient := client.New(cfg.QueryURL, "wrong-token")
	_, err = unauthClient.QueryLogFacets(ctx, client.LogFacetQuery{From: cfg.From, To: cfg.To})
	if err := requireAPIStatus(err, http.StatusUnauthorized); err != nil {
		return fmt.Errorf("unauth QueryLogFacets: %w", err)
	}

	forbiddenClient := client.New(cfg.QueryURL, cfg.PushOnlyDeviceToken)
	_, err = forbiddenClient.QueryLogFacets(ctx, client.LogFacetQuery{From: cfg.From, To: cfg.To})
	if err := requireAPIStatus(err, http.StatusForbidden); err != nil {
		return fmt.Errorf("forbidden QueryLogFacets: %w", err)
	}

	deviceQueryClient := client.New(cfg.QueryURL, cfg.QueryDeviceToken)
	deviceFacets, err := deviceQueryClient.QueryLogFacets(ctx, client.LogFacetQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
	})
	if err != nil {
		return fmt.Errorf("authorized device QueryLogFacets: %w", err)
	}
	if deviceFacets.MatchingLogs == 0 {
		return errors.New("authorized device QueryLogFacets returned 0 matching logs")
	}

	return nil
}

func checkKeysetPaginationUnderPostFiltering(ctx context.Context, api *client.Client, cfg probeConfig) error {
	// 5 matching pagination logs interleaved with 5 non-matching logs.
	// Requesting limit=2 must yield pages of 2, 2, 1 with no skips or duplicates.
	var collectedBodies []string
	var pageSizes []int
	seenIDs := make(map[int64]bool)

	var cursor string
	for pageNum := range 10 {
		page, err := api.QueryLogs(ctx, client.LogQuery{
			Project: cfg.ProjectSlug,
			From:    cfg.From,
			To:      cfg.To,
			Predicates: []client.LogPredicate{
				{Field: "service", Operator: client.LogPredicateOperatorMatch, Value: "page-svc-*"},
				{Field: "attr.keep", Operator: client.LogPredicateOperatorMatch, Value: "yes-*"},
			},
			Limit:  2,
			Cursor: cursor,
		})
		if err != nil {
			return fmt.Errorf("page %d: %w", pageNum, err)
		}
		pageSizes = append(pageSizes, len(page.Logs))
		for _, rec := range page.Logs {
			if seenIDs[rec.ID] {
				return fmt.Errorf("duplicate log ID %d across pages", rec.ID)
			}
			seenIDs[rec.ID] = true
			collectedBodies = append(collectedBodies, rec.Body)
		}
		if !page.HasMore {
			break
		}
		if page.NextCursor == "" {
			return fmt.Errorf("page %d reported HasMore=true without non-empty NextCursor", pageNum)
		}
		cursor = page.NextCursor
	}

	if !slices.Equal(pageSizes, []int{2, 2, 1}) {
		return fmt.Errorf("expected page sizes [2 2 1], got %v (bodies: %v)", pageSizes, collectedBodies)
	}
	if len(collectedBodies) != 5 {
		return fmt.Errorf("expected 5 paginated records, got %d", len(collectedBodies))
	}
	return nil
}

func checkHistoryAndSSEParity(ctx context.Context, api *client.Client, cfg probeConfig) error {
	parityQuery := client.LogQuery{
		Project: cfg.ProjectSlug,
		Predicates: []client.LogPredicate{
			{Field: "service", Operator: client.LogPredicateOperatorMatch, Value: "sse-uzir-*"},
			{Field: "attr.region", Operator: client.LogPredicateOperatorNotMatch, Value: "us-*"},
			{Field: "attr.live_tag", Operator: client.LogPredicateOperatorExists},
		},
	}

	tailCtx, cancelTail := context.WithTimeout(ctx, 15*time.Second)
	defer cancelTail()

	recordsCh, errCh := api.TailLogs(tailCtx, parityQuery)

	// Give the SSE stream a brief moment to complete SubscribeLogs before triggering ingest.
	time.Sleep(150 * time.Millisecond)

	triggerReq, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TriggerSSEIngestURL, nil)
	if err != nil {
		return err
	}
	triggerResp, err := http.DefaultClient.Do(triggerReq)
	if err != nil {
		return fmt.Errorf("trigger SSE ingest: %w", err)
	}
	_ = triggerResp.Body.Close()
	if triggerResp.StatusCode != http.StatusOK {
		return fmt.Errorf("trigger SSE ingest status %d", triggerResp.StatusCode)
	}

	var sseBodies []string
	deadline := time.After(10 * time.Second)
	for len(sseBodies) < 2 {
		select {
		case rec, open := <-recordsCh:
			if !open {
				return fmt.Errorf("SSE stream closed early after %d records: %v", len(sseBodies), sseBodies)
			}
			sseBodies = append(sseBodies, rec.Body)
		case streamErr, open := <-errCh:
			if open && streamErr != nil {
				return fmt.Errorf("SSE stream error: %w", streamErr)
			}
		case <-deadline:
			return fmt.Errorf("timed out waiting for 2 SSE records, got %v", sseBodies)
		}
	}
	cancelTail()
	for range recordsCh {
	}
	for streamErr := range errCh {
		if streamErr != nil {
			return fmt.Errorf("unexpected tail close error: %w", streamErr)
		}
	}

	// Query history with the exact same predicates and verify parity.
	historyQuery := parityQuery
	historyQuery.From = cfg.From
	historyQuery.To = time.Now().UTC().Add(time.Minute)
	historyQuery.Limit = 50

	historyPage, err := api.QueryLogs(ctx, historyQuery)
	if err != nil {
		return fmt.Errorf("history QueryLogs: %w", err)
	}

	var historyBodies []string
	for _, rec := range historyPage.Logs {
		historyBodies = append(historyBodies, rec.Body)
	}

	slices.Sort(sseBodies)
	slices.Sort(historyBodies)
	if !slices.Equal(sseBodies, historyBodies) {
		return fmt.Errorf("SSE bodies %v != history bodies %v", sseBodies, historyBodies)
	}
	return nil
}

func checkContextualLogFacets(ctx context.Context, api *client.Client, cfg probeConfig) error {
	broad, err := api.QueryLogFacets(ctx, client.LogFacetQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Service: "uzir-*",
	})
	if err != nil {
		return err
	}
	if broad.MatchingLogs < 2 {
		return fmt.Errorf("expected at least 2 matching logs for uzir-*, got %d", broad.MatchingLogs)
	}

	// Narrow with not=attr.region=us-* and verify deterministic ordering and truncation.
	narrow, err := api.QueryLogFacets(ctx, client.LogFacetQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Service: "uzir-*",
		Predicates: []client.LogPredicate{
			{Field: "attr.region", Operator: client.LogPredicateOperatorNotMatch, Value: "us-*"},
		},
		FieldLimit: 3,
		ValueLimit: 1,
	})
	if err != nil {
		return err
	}
	if narrow.MatchingLogs >= broad.MatchingLogs {
		return fmt.Errorf("expected narrowed matching_logs (%d) < broad (%d)", narrow.MatchingLogs, broad.MatchingLogs)
	}
	if !narrow.FieldsTruncated {
		return errors.New("expected FieldsTruncated=true with field_limit=3")
	}
	if len(narrow.Fields) != 3 {
		return fmt.Errorf("expected 3 fields with field_limit=3, got %d", len(narrow.Fields))
	}
	// Canonical promoted order: service, environment, server_id.
	if narrow.Fields[0].Key != "service" || narrow.Fields[0].Kind != client.LogFacetFieldPromoted {
		return fmt.Errorf("unexpected first facet field: %+v", narrow.Fields[0])
	}
	if narrow.Fields[1].Key != "environment" || narrow.Fields[2].Key != "server_id" {
		return fmt.Errorf("unexpected promoted facet order: %+v", narrow.Fields)
	}
	for _, field := range narrow.Fields {
		if len(field.Values) > 1 {
			return fmt.Errorf("field %q exceeded value_limit=1: %+v", field.Key, field.Values)
		}
		for _, val := range field.Values {
			if val.Count > field.MatchingLogs {
				return fmt.Errorf("value count %d > field matching_logs %d for %q", val.Count, field.MatchingLogs, field.Key)
			}
			if val.Value == "uzir-world" {
				return errors.New("narrowed facets leaked value from excluded log (uzir-world)")
			}
		}
	}

	return nil
}

func checkFacetBudgetsAndCancellation(ctx context.Context, cfg probeConfig) error {
	rowBudgetClient := client.New(cfg.RowBudgetQueryURL, cfg.QueryToken)
	_, err := rowBudgetClient.QueryLogFacets(ctx, client.LogFacetQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
	})
	if err := requireAPIStatus(err, http.StatusBadRequest); err != nil {
		return fmt.Errorf("row-scan budget error: %w", err)
	}
	if !strings.Contains(err.Error(), "scanned rows") {
		return fmt.Errorf("expected row-scan budget message, got %v", err)
	}

	cardBudgetClient := client.New(cfg.CardBudgetQueryURL, cfg.QueryToken)
	_, err = cardBudgetClient.QueryLogFacets(ctx, client.LogFacetQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
	})
	if err := requireAPIStatus(err, http.StatusBadRequest); err != nil {
		return fmt.Errorf("cardinality budget error: %w", err)
	}
	if !strings.Contains(err.Error(), "distinct values") {
		return fmt.Errorf("expected cardinality budget message, got %v", err)
	}

	// Context cancellation aborts QueryLogFacets promptly.
	slowClient := client.New(cfg.SlowFacetsURL, cfg.QueryToken)
	cancelCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	_, err = slowClient.QueryLogFacets(cancelCtx, client.LogFacetQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
	})
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("expected context cancellation error, got %v", err)
	}

	return nil
}

func collectServices(logs []client.LogRecord) []string {
	out := make([]string, 0, len(logs))
	for _, rec := range logs {
		out = append(out, rec.Service)
	}
	return out
}

func requireAPIStatus(err error, wantStatus int) error {
	if err == nil {
		return fmt.Errorf("expected APIError status %d, got nil", wantStatus)
	}
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		return fmt.Errorf("expected *client.APIError status %d, got %T (%v)", wantStatus, err, err)
	}
	if apiErr.StatusCode != wantStatus {
		return fmt.Errorf("expected status %d, got %d (%s)", wantStatus, apiErr.StatusCode, apiErr.Message)
	}
	return nil
}
