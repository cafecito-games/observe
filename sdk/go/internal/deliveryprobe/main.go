// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Command deliveryprobe is the real-SDK half of Observe's cross-module delivery
// retry and log pagination integration suites. It runs in the sdk/go module
// with GOWORK=off so it exercises the current public observe producer and
// sdk/go/client packages directly against a live Observe server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/client"
)

type probeConfig struct {
	Mode string `json:"mode"`

	// Retry mode configuration.
	AmbiguousRetryEndpoint    string `json:"ambiguous_retry_endpoint,omitempty"`
	ExhaustedRecoveryEndpoint string `json:"exhausted_recovery_endpoint,omitempty"`
	WaitTimeoutEndpoint       string `json:"wait_timeout_endpoint,omitempty"`
	ProjectID                 string `json:"project_id,omitempty"`
	ProjectKey                string `json:"project_key,omitempty"`
	Service                   string `json:"service,omitempty"`

	// Pagination mode configuration.
	QueryURL                 string    `json:"query_url,omitempty"`
	QueryToken               string    `json:"query_token,omitempty"`
	ProjectSlug              string    `json:"project_slug,omitempty"`
	From                     time.Time `json:"from,omitzero"`
	To                       time.Time `json:"to,omitzero"`
	LegacyCutoffTS           time.Time `json:"legacy_cutoff_ts,omitzero"`
	ExpectedUnfilteredBodies []string  `json:"expected_unfiltered_bodies,omitempty"`
	ExpectedFilteredBodies   []string  `json:"expected_filtered_bodies,omitempty"`
	ExpectedLegacyBodies     []string  `json:"expected_legacy_bodies,omitempty"`
	Day1UTC                  string    `json:"day1_utc,omitempty"`
	Day2UTC                  string    `json:"day2_utc,omitempty"`
}

type retryReport struct {
	InternalRetryDelivered uint64 `json:"internal_retry_delivered"`
	InternalRetryFailed    uint64 `json:"internal_retry_failed"`
	ExhaustedFailed        uint64 `json:"exhausted_failed"`
	RecoveredDelivered     uint64 `json:"recovered_delivered"`
	WaitIncompletePending  uint64 `json:"wait_incomplete_pending"`
	WaitResumedDelivered   uint64 `json:"wait_resumed_delivered"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "deliveryprobe: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	raw := os.Getenv("OBSERVE_DELIVERY_PROBE_CONFIG")
	if raw == "" {
		return errors.New("OBSERVE_DELIVERY_PROBE_CONFIG is required")
	}
	var cfg probeConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return fmt.Errorf("decode probe config: %w", err)
	}

	switch cfg.Mode {
	case "retry":
		report, err := runRetryScenarios(cfg)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	case "pagination":
		return runPaginationScenarios(cfg)
	default:
		return fmt.Errorf("unsupported mode %q", cfg.Mode)
	}
}

func runRetryScenarios(cfg probeConfig) (retryReport, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var report retryReport

	// Scenario 1: Ambiguous HTTP timeout after server acceptance with internal
	// SDK retry (MaxAttempts: 2). The SDK retries the serialized envelope
	// byte-for-byte, succeeding on attempt 2, and subsequent records make clean
	// progress.
	{
		c, err := observe.New(observe.Config{
			Endpoint:       cfg.AmbiguousRetryEndpoint,
			ProjectID:      cfg.ProjectID,
			ProjectKey:     cfg.ProjectKey,
			Service:        cfg.Service,
			BatchSize:      1,
			FlushInterval:  10 * time.Second,
			RequestTimeout: 80 * time.Millisecond,
			MaxAttempts:    2,
		})
		if err != nil {
			return report, fmt.Errorf("scenario 1 new client: %w", err)
		}
		defer func() {
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer shutdownCancel()
			_ = c.Shutdown(shutdownCtx)
		}()

		cursor := c.Sequence()
		if err := c.Log(ctx, observe.LogRecord{
			Level: observe.LogWarn,
			Body:  "ambiguous-internal-retry-1",
		}); err != nil {
			return report, fmt.Errorf("scenario 1 enqueue: %w", err)
		}
		res1, err := c.FlushWithResult(ctx, observe.FlushOptions{AfterSequence: cursor})
		if err != nil {
			return report, fmt.Errorf("scenario 1 flush: %w (result=%+v)", err, res1)
		}
		if res1.Delivered != 1 || res1.Failed != 0 || res1.Pending != 0 {
			return report, fmt.Errorf("scenario 1 unexpected result: %+v", res1)
		}

		cursor = res1.Watermark
		if err := c.Log(ctx, observe.LogRecord{
			Level: observe.LogInfo,
			Body:  "after-internal-retry-1",
		}); err != nil {
			return report, fmt.Errorf("scenario 1 follow-up enqueue: %w", err)
		}
		res2, err := c.FlushWithResult(ctx, observe.FlushOptions{AfterSequence: cursor})
		if err != nil {
			return report, fmt.Errorf("scenario 1 follow-up flush: %w (result=%+v)", err, res2)
		}
		if res2.Delivered != 1 || res2.Failed != 0 || res2.Pending != 0 {
			return report, fmt.Errorf("scenario 1 follow-up unexpected result: %+v", res2)
		}
		report.InternalRetryDelivered = res1.Delivered + res2.Delivered
		report.InternalRetryFailed = res1.Failed + res2.Failed
	}

	// Scenario 2: Ambiguous HTTP timeout exhausting MaxAttempts: 1, leaving a
	// retained terminal failure in the SDK client. Following the documented
	// FlushWithResult recovery pattern (advancing AfterSequence past the failed
	// watermark, re-enqueuing the failed record plus a new record on the same
	// client), delivery recovers and makes eventual progress.
	{
		c, err := observe.New(observe.Config{
			Endpoint:       cfg.ExhaustedRecoveryEndpoint,
			ProjectID:      cfg.ProjectID,
			ProjectKey:     cfg.ProjectKey,
			Service:        cfg.Service,
			BatchSize:      2,
			FlushInterval:  10 * time.Second,
			RequestTimeout: 80 * time.Millisecond,
			MaxAttempts:    1,
		})
		if err != nil {
			return report, fmt.Errorf("scenario 2 new client: %w", err)
		}
		defer func() {
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer shutdownCancel()
			_ = c.Shutdown(shutdownCtx)
		}()

		cursor := c.Sequence()
		if err := c.Log(ctx, observe.LogRecord{
			Level: observe.LogError,
			Body:  "ambiguous-exhausted-1",
		}); err != nil {
			return report, fmt.Errorf("scenario 2 enqueue: %w", err)
		}
		failedRes, err := c.FlushWithResult(ctx, observe.FlushOptions{AfterSequence: cursor})
		if !errors.Is(err, observe.ErrDeliveryFailed) {
			return report, fmt.Errorf("scenario 2 expected ErrDeliveryFailed, got %v (result=%+v)", err, failedRes)
		}
		if failedRes.Failed != 1 || failedRes.Delivered != 0 || failedRes.Pending != 0 {
			return report, fmt.Errorf("scenario 2 unexpected failure breakdown: %+v", failedRes)
		}
		report.ExhaustedFailed = failedRes.Failed

		// Advance past the failed watermark, replay the failed record, and add a
		// follow-up record on the same client to verify recovery without reset.
		cursor = failedRes.Watermark
		if err := c.Log(ctx, observe.LogRecord{
			Level: observe.LogError,
			Body:  "ambiguous-exhausted-1",
		}); err != nil {
			return report, fmt.Errorf("scenario 2 replay enqueue: %w", err)
		}
		if err := c.Log(ctx, observe.LogRecord{
			Level: observe.LogInfo,
			Body:  "recovery-progress-1",
		}); err != nil {
			return report, fmt.Errorf("scenario 2 progress enqueue: %w", err)
		}
		recoveredRes, err := c.FlushWithResult(ctx, observe.FlushOptions{AfterSequence: cursor})
		if err != nil {
			return report, fmt.Errorf("scenario 2 recovery flush: %w (result=%+v)", err, recoveredRes)
		}
		if recoveredRes.Delivered != 2 || recoveredRes.Failed != 0 || recoveredRes.Pending != 0 {
			return report, fmt.Errorf("scenario 2 unexpected recovery result: %+v", recoveredRes)
		}
		report.RecoveredDelivered = recoveredRes.Delivered
	}

	// Scenario 3: Caller flush context expires while the single HTTP attempt is
	// still in flight (ambiguous wait timeout). FlushWithResult returns
	// ErrFlushIncomplete with Pending == 1; resuming the same range waits for
	// the in-flight attempt to finish cleanly without duplicating the record.
	{
		c, err := observe.New(observe.Config{
			Endpoint:       cfg.WaitTimeoutEndpoint,
			ProjectID:      cfg.ProjectID,
			ProjectKey:     cfg.ProjectKey,
			Service:        cfg.Service,
			BatchSize:      1,
			FlushInterval:  10 * time.Second,
			RequestTimeout: 5 * time.Second,
			MaxAttempts:    1,
		})
		if err != nil {
			return report, fmt.Errorf("scenario 3 new client: %w", err)
		}
		defer func() {
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer shutdownCancel()
			_ = c.Shutdown(shutdownCtx)
		}()

		cursor := c.Sequence()
		if err := c.Log(ctx, observe.LogRecord{
			Level: observe.LogInfo,
			Body:  "wait-timeout-once-1",
		}); err != nil {
			return report, fmt.Errorf("scenario 3 enqueue: %w", err)
		}

		shortCtx, shortCancel := context.WithTimeout(ctx, 40*time.Millisecond)
		incompleteRes, err := c.FlushWithResult(shortCtx, observe.FlushOptions{AfterSequence: cursor})
		shortCancel()
		if !errors.Is(err, observe.ErrFlushIncomplete) {
			return report, fmt.Errorf("scenario 3 expected ErrFlushIncomplete, got %v (result=%+v)", err, incompleteRes)
		}
		if incompleteRes.Pending != 1 || incompleteRes.Delivered != 0 || incompleteRes.Failed != 0 {
			return report, fmt.Errorf("scenario 3 unexpected incomplete result: %+v", incompleteRes)
		}
		report.WaitIncompletePending = incompleteRes.Pending

		resumedRes, err := c.FlushWithResult(ctx, observe.FlushOptions{
			AfterSequence: cursor,
			Watermark:     incompleteRes.Watermark,
		})
		if err != nil {
			return report, fmt.Errorf("scenario 3 resume flush: %w (result=%+v)", err, resumedRes)
		}
		if resumedRes.Delivered != 1 || resumedRes.Failed != 0 || resumedRes.Pending != 0 {
			return report, fmt.Errorf("scenario 3 unexpected resumed result: %+v", resumedRes)
		}
		report.WaitResumedDelivered = resumedRes.Delivered
	}

	return report, nil
}

func runPaginationScenarios(cfg probeConfig) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	api := client.New(cfg.QueryURL, cfg.QueryToken)

	// 1. Unfiltered pagination across UTC midnight and tied timestamps at limits 1 and 2.
	for _, limit := range []int{1, 2} {
		records, err := collectPagedLogs(ctx, api, client.LogQuery{
			Project: cfg.ProjectSlug,
			From:    cfg.From,
			To:      cfg.To,
			Limit:   limit,
		})
		if err != nil {
			return fmt.Errorf("unfiltered limit=%d: %w", limit, err)
		}
		if err := verifyExpectedBodies(records, cfg.ExpectedUnfilteredBodies, fmt.Sprintf("unfiltered limit=%d", limit)); err != nil {
			return err
		}
		if err := verifyPartitionLocalIDReset(records, cfg.Day1UTC, cfg.Day2UTC); err != nil {
			return fmt.Errorf("unfiltered limit=%d partition ID check: %w", limit, err)
		}
	}

	// 2. Filtered pagination across UTC midnight and tied timestamps at limits 1 and 2.
	for _, limit := range []int{1, 2} {
		records, err := collectPagedLogs(ctx, api, client.LogQuery{
			Project: cfg.ProjectSlug,
			From:    cfg.From,
			To:      cfg.To,
			Service: "midnight-*",
			Predicates: []client.LogPredicate{
				{Field: "attr.keep", Operator: client.LogPredicateOperatorMatch, Value: "yes"},
			},
			Limit: limit,
		})
		if err != nil {
			return fmt.Errorf("filtered limit=%d: %w", limit, err)
		}
		if err := verifyExpectedBodies(records, cfg.ExpectedFilteredBodies, fmt.Sprintf("filtered limit=%d", limit)); err != nil {
			return err
		}
		if err := verifyPartitionLocalIDReset(records, cfg.Day1UTC, cfg.Day2UTC); err != nil {
			return fmt.Errorf("filtered limit=%d partition ID check: %w", limit, err)
		}
	}

	// 3. Legacy numeric cursor compatibility ("0" and nanosecond timestamp).
	zeroPage, err := api.QueryLogs(ctx, client.LogQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Limit:   2,
		Cursor:  "0",
	})
	if err != nil {
		return fmt.Errorf("legacy cursor=0: %w", err)
	}
	if len(zeroPage.Logs) != 2 || !zeroPage.HasMore || zeroPage.NextCursor == "" {
		return fmt.Errorf("legacy cursor=0 unexpected page: logs=%d hasMore=%v next=%q", len(zeroPage.Logs), zeroPage.HasMore, zeroPage.NextCursor)
	}
	if _, numErr := strconv.ParseInt(zeroPage.NextCursor, 10, 64); numErr == nil {
		return fmt.Errorf("expected opaque next_cursor from cursor=0, got numeric %q", zeroPage.NextCursor)
	}

	legacyPage, err := api.QueryLogs(ctx, client.LogQuery{
		Project: cfg.ProjectSlug,
		From:    cfg.From,
		To:      cfg.To,
		Limit:   20,
		Cursor:  strconv.FormatInt(cfg.LegacyCutoffTS.UTC().UnixNano(), 10),
	})
	if err != nil {
		return fmt.Errorf("legacy numeric timestamp cursor: %w", err)
	}
	if err := verifyExpectedBodies(legacyPage.Logs, cfg.ExpectedLegacyBodies, "legacy numeric timestamp cursor"); err != nil {
		return err
	}

	// 4. Malformed cursors fail closed with HTTP 400 Bad Request.
	for _, bad := range []string{"-1", "not-a-cursor", "eyJ2IjoyLCJ0IjoxMDAsImlkIjoxfQ"} {
		_, queryErr := api.QueryLogs(ctx, client.LogQuery{
			Project: cfg.ProjectSlug,
			From:    cfg.From,
			To:      cfg.To,
			Limit:   2,
			Cursor:  bad,
		})
		var apiErr *client.APIError
		if !errors.As(queryErr, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
			return fmt.Errorf("malformed cursor %q: expected 400 APIError, got %v", bad, queryErr)
		}
	}

	return nil
}

func collectPagedLogs(ctx context.Context, api *client.Client, base client.LogQuery) ([]client.LogRecord, error) {
	var (
		all         []client.LogRecord
		seenCursors = make(map[string]struct{})
		seenKeys    = make(map[string]struct{})
	)
	query := base
	for pageNum := range 32 {
		page, err := api.QueryLogs(ctx, query)
		if err != nil {
			return nil, fmt.Errorf("page %d: %w", pageNum, err)
		}
		if len(page.Logs) > base.Limit {
			return nil, fmt.Errorf("page %d returned %d rows, exceeding limit %d", pageNum, len(page.Logs), base.Limit)
		}
		for _, rec := range page.Logs {
			key := fmt.Sprintf("%s:%d", rec.Timestamp.UTC().Format("2006-01-02"), rec.ID)
			if _, dup := seenKeys[key]; dup {
				return nil, fmt.Errorf("duplicate persisted row %s (%q) on page %d", key, rec.Body, pageNum)
			}
			seenKeys[key] = struct{}{}
			all = append(all, rec)
		}
		if !page.HasMore {
			if page.NextCursor != "" {
				return nil, fmt.Errorf("final page %d had HasMore=false with non-empty NextCursor %q", pageNum, page.NextCursor)
			}
			return all, nil
		}
		if page.NextCursor == "" {
			return nil, fmt.Errorf("page %d had HasMore=true with empty NextCursor", pageNum)
		}
		if _, numErr := strconv.ParseInt(page.NextCursor, 10, 64); numErr == nil {
			return nil, fmt.Errorf("page %d returned non-opaque numeric NextCursor %q", pageNum, page.NextCursor)
		}
		if _, repeated := seenCursors[page.NextCursor]; repeated {
			return nil, fmt.Errorf("page %d repeated NextCursor %q", pageNum, page.NextCursor)
		}
		seenCursors[page.NextCursor] = struct{}{}
		query.Cursor = page.NextCursor
	}
	return nil, fmt.Errorf("pagination did not terminate within 32 pages (collected %d rows)", len(all))
}

func verifyExpectedBodies(records []client.LogRecord, want []string, label string) error {
	got := make([]string, 0, len(records))
	for _, rec := range records {
		got = append(got, rec.Body)
	}
	if !slices.Equal(got, want) {
		return fmt.Errorf("%s: got bodies %v, want %v", label, got, want)
	}
	return nil
}

func verifyPartitionLocalIDReset(records []client.LogRecord, day1UTC, day2UTC string) error {
	var seenDay1ID1, seenDay2ID1 bool
	for _, rec := range records {
		day := rec.Timestamp.UTC().Format("2006-01-02")
		if day == day1UTC && rec.ID == 1 {
			seenDay1ID1 = true
		}
		if day == day2UTC && rec.ID == 1 {
			seenDay2ID1 = true
		}
	}
	if !seenDay1ID1 || !seenDay2ID1 {
		return fmt.Errorf("expected partition-local id=1 on both %s (%v) and %s (%v)", day1UTC, seenDay1ID1, day2UTC, seenDay2ID1)
	}
	return nil
}
