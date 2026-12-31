// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/sdk/go/observehttp"
)

type spanMetricsProbeConfig struct {
	IngestURL   string `json:"ingest_url"`
	QueryURL    string `json:"query_url"`
	ProjectID   string `json:"project_id"`
	ProjectSlug string `json:"project_slug"`
	ProjectKey  string `json:"project_key"`
	QueryToken  string `json:"query_token"`
}

func runSpanMetricsCommand(args []string, stdout, stderr io.Writer) error {
	help, err := parseSubcommandNoFlags("span-metrics", args, stdout)
	if err != nil || help {
		return err
	}

	rawConfig := os.Getenv("OBSERVE_SPAN_METRICS_PROBE_CONFIG")
	if rawConfig == "" {
		return errors.New("OBSERVE_SPAN_METRICS_PROBE_CONFIG is required")
	}
	var cfg spanMetricsProbeConfig
	if err := json.Unmarshal([]byte(rawConfig), &cfg); err != nil {
		return fmt.Errorf("decode probe config: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	observeClient, err := observe.New(observe.Config{
		Endpoint:      cfg.IngestURL,
		ProjectID:     cfg.ProjectID,
		ProjectKey:    cfg.ProjectKey,
		Service:       "orders-http",
		ServerID:      "orders-node-1",
		Environment:   "integration",
		Release:       "probe-v1",
		FlushInterval: 25 * time.Millisecond,
		OnError:       func(err error) { _, _ = fmt.Fprintln(stderr, "tools span-metrics delivery failure:", err) },
	})
	if err != nil {
		return fmt.Errorf("new observe client: %w", err)
	}

	const (
		muxOKRoute         = "/orders/{id}"
		muxErrorRoute      = "/orders/{id}/cancel"
		customRoute        = "/checkout/{cart_id}"
		spanOpHTTP         = "http.server"
		spanCallsName      = "span.calls"
		spanDurationName   = "span.duration"
		spanOpAttribute    = "span.op"
		spanOutcomeKey     = "span.outcome"
		spanRouteAttribute = "span.route"
	)

	// 1. Go 1.22+ http.ServeMux path-only patterns: observehttp sets transaction Name
	//    to "<METHOD> <pattern>" (e.g. "GET /orders/{id}") while setting http.route
	//    to "<pattern>" ("/orders/{id}"), proving http.route survives rather than
	//    falling back to transaction Name.
	mux := http.NewServeMux()
	mux.HandleFunc(muxOKRoute, func(writer http.ResponseWriter, _ *http.Request) {
		time.Sleep(5 * time.Millisecond)
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("ok"))
	})
	mux.HandleFunc(muxErrorRoute, func(writer http.ResponseWriter, _ *http.Request) {
		time.Sleep(5 * time.Millisecond)
		writer.WriteHeader(http.StatusInternalServerError)
		_, _ = writer.Write([]byte("boom"))
	})
	muxServer := httptest.NewServer(observehttp.Middleware(observeClient, nil)(mux))
	defer muxServer.Close()

	// 2. Explicit RouteNamer: observehttp populates http.route from the custom route template.
	customHandler := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		time.Sleep(5 * time.Millisecond)
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("checked-out"))
	})
	customServer := httptest.NewServer(observehttp.Middleware(observeClient, &observehttp.MiddlewareOptions{
		RouteNamer: func(*http.Request) string {
			return customRoute
		},
	})(customHandler))
	defer customServer.Close()

	started := time.Now().UTC().Add(-time.Minute)
	httpClient := &http.Client{Timeout: 10 * time.Second}

	requests := []struct {
		method     string
		url        string
		wantStatus int
	}{
		{http.MethodGet, muxServer.URL + "/orders/987654321", http.StatusOK},
		{http.MethodPost, muxServer.URL + "/orders/550e8400-e29b-41d4-a716-446655440000/cancel", http.StatusInternalServerError},
		{http.MethodGet, customServer.URL + "/checkout/112233", http.StatusOK},
	}
	for _, spec := range requests {
		request, requestErr := http.NewRequestWithContext(ctx, spec.method, spec.url, http.NoBody)
		if requestErr != nil {
			return fmt.Errorf("build request %s %s: %w", spec.method, spec.url, requestErr)
		}
		response, httpErr := httpClient.Do(request)
		if httpErr != nil {
			return fmt.Errorf("do request %s %s: %w", spec.method, spec.url, httpErr)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		if response.StatusCode != spec.wantStatus {
			return fmt.Errorf("%s %s returned status %d, want %d", spec.method, spec.url, response.StatusCode, spec.wantStatus)
		}
	}

	if err := observeClient.Flush(ctx); err != nil {
		return fmt.Errorf("flush observe client: %w", err)
	}
	if err := observeClient.Shutdown(ctx); err != nil {
		return fmt.Errorf("shutdown observe client: %w", err)
	}
	stats := observeClient.Stats()
	if stats.Failed != 0 || stats.Sent != stats.Enqueued {
		return fmt.Errorf("incomplete span delivery: %+v", stats)
	}

	api := client.New(cfg.QueryURL, cfg.QueryToken)
	expectedRoutes := []string{muxOKRoute, muxErrorRoute, customRoute}
	disallowedFallbackRoutes := []string{"GET " + muxOKRoute, "POST " + muxErrorRoute}

	if err := pollSpanMetricProbe(ctx, 30*time.Second, spanDurationName, func() (time.Time, time.Time, error) {
		windowTo := time.Now().UTC().Add(time.Minute)
		durationResult, queryErr := api.QueryMetrics(ctx, client.MetricQuery{
			Project:      cfg.ProjectSlug,
			Name:         spanDurationName,
			From:         started,
			To:           windowTo,
			Step:         time.Minute,
			Aggregations: []string{"p95", "count"},
			Where:        map[string]string{spanOpAttribute: spanOpHTTP},
			GroupBy:      []string{spanRouteAttribute},
		})
		if queryErr != nil {
			return started, windowTo, fmt.Errorf("query %s [%s..%s]: %w",
				spanDurationName, started.Format(time.RFC3339), windowTo.Format(time.RFC3339), queryErr)
		}
		byRoute := make(map[string]client.MetricSeriesResult, len(durationResult.Series))
		for _, series := range durationResult.Series {
			byRoute[series.Labels[spanRouteAttribute]] = series
		}
		for _, fallbackRoute := range disallowedFallbackRoutes {
			if _, leaked := byRoute[fallbackRoute]; leaked {
				return started, windowTo, fmt.Errorf("metric %s fell back to transaction Name %q instead of http.route in window [%s..%s]",
					spanDurationName, fallbackRoute, started.Format(time.RFC3339), windowTo.Format(time.RFC3339))
			}
		}
		for _, route := range expectedRoutes {
			series, exists := byRoute[route]
			if !exists {
				return started, windowTo, fmt.Errorf("metric %s missing route %q in window [%s..%s] (got routes: %v)",
					spanDurationName, route, started.Format(time.RFC3339), windowTo.Format(time.RFC3339), mapKeys(byRoute))
			}
			if series.Type != client.MetricTypeDistribution {
				return started, windowTo, fmt.Errorf("metric %s route %q type=%q, want %q", spanDurationName, route, series.Type, client.MetricTypeDistribution)
			}
			if series.Unit != "millisecond" {
				return started, windowTo, fmt.Errorf("metric %s route %q unit=%q, want millisecond", spanDurationName, route, series.Unit)
			}
			if series.Summary["p95"] <= 0 {
				return started, windowTo, fmt.Errorf("metric %s route %q p95=%.4f, want > 0", spanDurationName, route, series.Summary["p95"])
			}
		}
		if len(byRoute) != len(expectedRoutes) {
			return started, windowTo, fmt.Errorf("metric %s returned unexpected extra routes %v (want only %v)",
				spanDurationName, mapKeys(byRoute), expectedRoutes)
		}
		return started, windowTo, nil
	}); err != nil {
		return err
	}

	windowTo := time.Now().UTC().Add(time.Minute)
	callsResult, err := api.QueryMetrics(ctx, client.MetricQuery{
		Project:      cfg.ProjectSlug,
		Name:         spanCallsName,
		From:         started,
		To:           windowTo,
		Step:         time.Minute,
		Aggregations: []string{"sum"},
		Where:        map[string]string{spanOpAttribute: spanOpHTTP},
		GroupBy:      []string{spanRouteAttribute, spanOutcomeKey},
	})
	if err != nil {
		return fmt.Errorf("query %s [%s..%s]: %w", spanCallsName, started.Format(time.RFC3339), windowTo.Format(time.RFC3339), err)
	}
	type routeOutcome struct {
		route   string
		outcome string
	}
	gotCalls := make(map[routeOutcome]float64, len(callsResult.Series))
	for _, series := range callsResult.Series {
		if series.Type != client.MetricTypeCounter {
			return fmt.Errorf("metric %s type=%q, want %q", spanCallsName, series.Type, client.MetricTypeCounter)
		}
		key := routeOutcome{
			route:   series.Labels[spanRouteAttribute],
			outcome: series.Labels[spanOutcomeKey],
		}
		gotCalls[key] = series.Summary["sum"]
	}
	wantCalls := map[routeOutcome]float64{
		{route: muxOKRoute, outcome: "ok"}:       1,
		{route: muxErrorRoute, outcome: "error"}: 1,
		{route: customRoute, outcome: "ok"}:      1,
	}
	if len(gotCalls) != len(wantCalls) {
		return fmt.Errorf("metric %s series mismatch: got %v, want %v", spanCallsName, gotCalls, wantCalls)
	}
	for key, wantSum := range wantCalls {
		if gotSum, ok := gotCalls[key]; !ok || gotSum != wantSum {
			return fmt.Errorf("metric %s %+v sum=%v (present=%v), want %v", spanCallsName, key, gotSum, ok, wantSum)
		}
	}

	names, err := api.ListMetricNames(ctx, cfg.ProjectSlug)
	if err != nil {
		return fmt.Errorf("list metric names: %w", err)
	}
	byName := make(map[string]client.MetricNameInfo, len(names))
	for _, info := range names {
		byName[info.Name] = info
	}
	for _, want := range []struct {
		name string
		kind client.MetricType
		unit string
	}{
		{spanCallsName, client.MetricTypeCounter, ""},
		{spanDurationName, client.MetricTypeDistribution, "millisecond"},
	} {
		info, ok := byName[want.name]
		if !ok {
			return fmt.Errorf("/v1/metrics/names missing %q", want.name)
		}
		if info.Origin != client.MetricOriginDerived {
			return fmt.Errorf("/v1/metrics/names %q origin=%q, want %q", want.name, info.Origin, client.MetricOriginDerived)
		}
		if info.Type != want.kind || info.Unit != want.unit {
			return fmt.Errorf("/v1/metrics/names %q type=%q unit=%q, want type=%q unit=%q",
				want.name, info.Type, info.Unit, want.kind, want.unit)
		}
	}

	return nil
}

func pollSpanMetricProbe(
	ctx context.Context,
	timeout time.Duration,
	metricName string,
	check func() (time.Time, time.Time, error),
) error {
	deadline := time.Now().Add(timeout)
	var (
		lastFrom time.Time
		lastTo   time.Time
		lastErr  error
	)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			break
		}
		lastFrom, lastTo, lastErr = check()
		if lastErr == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if lastErr == nil {
		lastErr = ctx.Err()
	}
	return fmt.Errorf("timed out waiting for metric %s in window [%s..%s]: %w",
		metricName, lastFrom.UTC().Format(time.RFC3339), lastTo.UTC().Format(time.RFC3339), lastErr)
}

func mapKeys[V any](entries map[string]V) []string {
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	return keys
}
