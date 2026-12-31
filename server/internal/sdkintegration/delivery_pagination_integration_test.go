// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package sdkintegration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/server"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type deliveryProbeConfig struct {
	Mode string `json:"mode"`

	AmbiguousRetryEndpoint    string `json:"ambiguous_retry_endpoint,omitempty"`
	ExhaustedRecoveryEndpoint string `json:"exhausted_recovery_endpoint,omitempty"`
	WaitTimeoutEndpoint       string `json:"wait_timeout_endpoint,omitempty"`
	ProjectID                 string `json:"project_id,omitempty"`
	ProjectKey                string `json:"project_key,omitempty"`
	Service                   string `json:"service,omitempty"`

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

type deliveryRetryReport struct {
	InternalRetryDelivered uint64 `json:"internal_retry_delivered"`
	InternalRetryFailed    uint64 `json:"internal_retry_failed"`
	ExhaustedFailed        uint64 `json:"exhausted_failed"`
	RecoveredDelivered     uint64 `json:"recovered_delivered"`
	WaitIncompletePending  uint64 `json:"wait_incomplete_pending"`
	WaitResumedDelivered   uint64 `json:"wait_resumed_delivered"`
}

func TestGoSDKDeliveryRetryAndRecoveryEndToEnd(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task sdk:integration`) to run the SDK retry and recovery suite", integrationEnvVar)
	}

	const (
		projectID   = "1"
		projectSlug = "sdk-retry-project"
		projectKey  = "1234567890abcdef1234567890abcdef"
		queryToken  = "sdk-retry-query-token"
		serviceName = "sdk-retry-svc"
	)

	srv, store := startLiveLogServer(t, projectID, projectSlug, projectKey, queryToken, nil)
	ingestBaseURL := "http://" + srv.IngestAddr()

	var (
		ambiguousRetryAttempts    atomic.Int32
		exhaustedRecoveryAttempts atomic.Int32
		waitTimeoutAttempts       atomic.Int32
	)

	// Proxy 1: accepts attempt 1 on the real server, then delays the HTTP
	// response past the SDK's RequestTimeout (80ms) so the SDK performs an
	// internal at-least-once retry on attempt 2.
	ambiguousRetryProxy := newAmbiguousResponseProxy(t, ingestBaseURL, &ambiguousRetryAttempts, 1, 350*time.Millisecond)
	// Proxy 2: accepts attempt 1 on the real server, then delays past the SDK's
	// RequestTimeout so MaxAttempts=1 exhausts and retains a terminal failure;
	// subsequent recovery requests pass through immediately.
	exhaustedRecoveryProxy := newAmbiguousResponseProxy(t, ingestBaseURL, &exhaustedRecoveryAttempts, 1, 350*time.Millisecond)
	// Proxy 3: delays the first response longer than the caller's 40ms flush
	// wait but well inside the SDK's 5s RequestTimeout, exercising
	// ErrFlushIncomplete followed by clean single-delivery completion.
	waitTimeoutProxy := newAmbiguousResponseProxy(t, ingestBaseURL, &waitTimeoutAttempts, 1, 180*time.Millisecond)

	windowStart := time.Now().UTC().Add(-time.Minute)

	stdout := runDeliveryProbe(t, deliveryProbeConfig{
		Mode:                      "retry",
		AmbiguousRetryEndpoint:    ambiguousRetryProxy.URL,
		ExhaustedRecoveryEndpoint: exhaustedRecoveryProxy.URL,
		WaitTimeoutEndpoint:       waitTimeoutProxy.URL,
		ProjectID:                 projectID,
		ProjectKey:                projectKey,
		Service:                   serviceName,
	})

	var report deliveryRetryReport
	require.NoError(t, json.Unmarshal(stdout, &report), "sdk tools delivery retry output: %s", string(stdout))
	assert.Equal(t, uint64(2), report.InternalRetryDelivered)
	assert.Equal(t, uint64(0), report.InternalRetryFailed)
	assert.Equal(t, uint64(1), report.ExhaustedFailed)
	assert.Equal(t, uint64(2), report.RecoveredDelivered)
	assert.Equal(t, uint64(1), report.WaitIncompletePending)
	assert.Equal(t, uint64(1), report.WaitResumedDelivered)

	assert.Equal(t, int32(3), ambiguousRetryAttempts.Load(), "expected 2 attempts for ambiguous retry + 1 follow-up")
	// Two separately enqueued recovery records may be drained together in one
	// batch of 2 or across two single-record batches depending on worker
	// scheduling, so recovery takes 1 timed-out attempt plus 1 or 2 healthy
	// attempts.
	exhaustedAttempts := exhaustedRecoveryAttempts.Load()
	assert.GreaterOrEqual(t, exhaustedAttempts, int32(2), "expected at least 1 timed-out attempt + 1 recovery attempt")
	assert.LessOrEqual(t, exhaustedAttempts, int32(3), "expected at most 1 timed-out attempt + 2 single-record recovery attempts")
	assert.Equal(t, int32(1), waitTimeoutAttempts.Load(), "expected single HTTP attempt for ErrFlushIncomplete resume")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	require.NoError(t, store.Flush(ctx))

	var records []model.LogRecord
	requireEventually(t, ctx, "SDK retry and recovery logs", func() error {
		fetched, queryErr := queryAllLogsViaHTTP(ctx, srv, queryToken, model.LogQuery{
			Project: projectSlug,
			Service: serviceName,
			From:    windowStart,
			To:      time.Now().UTC().Add(time.Minute),
			Limit:   50,
		})
		if queryErr != nil {
			return queryErr
		}
		if len(fetched) < 7 {
			return fmt.Errorf("got %d stored logs, want 7", len(fetched))
		}
		records = fetched
		return nil
	})

	counts := make(map[string]int, len(records))
	for _, rec := range records {
		counts[rec.Body]++
	}

	assert.Equal(t, 2, counts["ambiguous-internal-retry-1"], "internal retry after server-accepted timeout must record documented at-least-once duplicate")
	assert.Equal(t, 1, counts["after-internal-retry-1"], "follow-up record after internal retry must appear once")
	assert.Equal(t, 2, counts["ambiguous-exhausted-1"], "replay after ambiguous exhausted timeout must record documented at-least-once duplicate")
	assert.Equal(t, 1, counts["recovery-progress-1"], "subsequent record after FlushWithResult recovery must appear once")
	assert.Equal(t, 1, counts["wait-timeout-once-1"], "caller wait timeout resumed with ErrFlushIncomplete must not duplicate")
	assert.Len(t, records, 7)
}

func TestGoSDKLogPaginationAcrossMidnightEndToEnd(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task sdk:integration`) to run the SDK midnight pagination suite", integrationEnvVar)
	}

	const (
		projectID   = "1"
		projectSlug = "sdk-midnight-project"
		projectKey  = "abcdefabcdef1234567890abcdef1234"
		queryToken  = "sdk-midnight-query-token"
	)

	day2Midnight := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	day1End := day2Midnight.Add(-time.Nanosecond) // 2026-12-08T23:59:59.999999999Z
	day1Earlier := time.Date(2026, 12, 8, 23, 59, 0, 0, time.UTC)

	srv, store := startLiveLogServer(t, projectID, projectSlug, projectKey, queryToken, nil, storage.WithClock(func() time.Time {
		return day2Midnight.Add(time.Hour)
	}))
	ctx := context.Background()

	seedLogs := []model.LogRecord{
		{
			Timestamp:  day1Earlier,
			ProjectID:  projectID,
			Level:      "info",
			Severity:   9,
			Service:    "midnight-api",
			Body:       "d1-earlier-keep",
			Attributes: map[string]any{"keep": "yes"},
		},
		{
			Timestamp:  day1End,
			ProjectID:  projectID,
			Level:      "warn",
			Severity:   13,
			Service:    "midnight-api",
			Body:       "d1-end-1-keep",
			Attributes: map[string]any{"keep": "yes"},
		},
		{
			Timestamp:  day1End,
			ProjectID:  projectID,
			Level:      "warn",
			Severity:   13,
			Service:    "midnight-api",
			Body:       "d1-end-2-drop",
			Attributes: map[string]any{"keep": "no"},
		},
		{
			Timestamp:  day1End,
			ProjectID:  projectID,
			Level:      "warn",
			Severity:   13,
			Service:    "midnight-api",
			Body:       "d1-end-3-keep",
			Attributes: map[string]any{"keep": "yes"},
		},
		{
			Timestamp:  day2Midnight,
			ProjectID:  projectID,
			Level:      "error",
			Severity:   17,
			Service:    "midnight-api",
			Body:       "d2-mid-1-keep",
			Attributes: map[string]any{"keep": "yes"},
		},
		{
			Timestamp:  day2Midnight,
			ProjectID:  projectID,
			Level:      "error",
			Severity:   17,
			Service:    "midnight-api",
			Body:       "d2-mid-2-drop",
			Attributes: map[string]any{"keep": "no"},
		},
		{
			Timestamp:  day2Midnight,
			ProjectID:  projectID,
			Level:      "error",
			Severity:   17,
			Service:    "midnight-api",
			Body:       "d2-mid-3-keep",
			Attributes: map[string]any{"keep": "yes"},
		},
	}

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: projectID,
		Logs:      seedLogs,
	}))
	require.NoError(t, store.Flush(ctx))

	runDeliveryProbe(t, deliveryProbeConfig{
		Mode:           "pagination",
		QueryURL:       "http://" + srv.QueryAddr(),
		QueryToken:     queryToken,
		ProjectSlug:    projectSlug,
		From:           day1Earlier,
		To:             day2Midnight,
		LegacyCutoffTS: day2Midnight,
		ExpectedUnfilteredBodies: []string{
			"d2-mid-3-keep",
			"d2-mid-2-drop",
			"d2-mid-1-keep",
			"d1-end-3-keep",
			"d1-end-2-drop",
			"d1-end-1-keep",
			"d1-earlier-keep",
		},
		ExpectedFilteredBodies: []string{
			"d2-mid-3-keep",
			"d2-mid-1-keep",
			"d1-end-3-keep",
			"d1-end-1-keep",
			"d1-earlier-keep",
		},
		ExpectedLegacyBodies: []string{
			"d1-end-3-keep",
			"d1-end-2-drop",
			"d1-end-1-keep",
			"d1-earlier-keep",
		},
		Day1UTC: "2026-12-08",
		Day2UTC: "2026-12-09",
	})
}

// newAmbiguousResponseProxy forwards every request to upstreamBaseURL and waits
// for the real server to accept the payload before delaying the response for
// the first delayCount requests.
func newAmbiguousResponseProxy(
	t *testing.T,
	upstreamBaseURL string,
	attempts *atomic.Int32,
	delayCount int32,
	responseDelay time.Duration,
) *httptest.Server {
	t.Helper()

	upstreamClient := &http.Client{Timeout: 5 * time.Second}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			http.Error(w, readErr.Error(), http.StatusBadRequest)
			return
		}
		attempt := attempts.Add(1)

		// Forward synchronously to the real Observe ingest server using a
		// detached context so the server stores the envelope even if the client
		// times out waiting for our delayed response.
		upCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		upReq, reqErr := http.NewRequestWithContext(upCtx, r.Method, upstreamBaseURL+r.URL.RequestURI(), bytes.NewReader(body))
		if reqErr != nil {
			http.Error(w, reqErr.Error(), http.StatusInternalServerError)
			return
		}
		for key, values := range r.Header {
			for _, value := range values {
				upReq.Header.Add(key, value)
			}
		}

		upResp, doErr := upstreamClient.Do(upReq)
		if doErr != nil {
			http.Error(w, doErr.Error(), http.StatusBadGateway)
			return
		}
		upBody, upReadErr := io.ReadAll(upResp.Body)
		_ = upResp.Body.Close()
		if upReadErr != nil {
			http.Error(w, upReadErr.Error(), http.StatusBadGateway)
			return
		}

		if attempt <= delayCount {
			timer := time.NewTimer(responseDelay)
			select {
			case <-timer.C:
			case <-r.Context().Done():
				timer.Stop()
				return
			}
		}

		for key, values := range upResp.Header {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(upResp.StatusCode)
		_, _ = w.Write(upBody)
	}))
	t.Cleanup(proxy.Close)
	return proxy
}

func runDeliveryProbe(t *testing.T, probeCfg deliveryProbeConfig) []byte {
	t.Helper()

	sdkDir := filepath.Join(repositoryRoot(t), "sdk", "go")
	require.DirExists(t, sdkDir)

	encodedCfg, err := json.Marshal(probeCfg)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	command := exec.CommandContext(ctx, "go", "run", "./internal/tools", "delivery")
	command.Dir = sdkDir
	command.Env = append(os.Environ(),
		"GOWORK=off",
		"CGO_ENABLED=0",
		"OBSERVE_DELIVERY_PROBE_CONFIG="+string(encodedCfg),
	)

	var stderr []byte
	stdout, err := command.Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		stderr = exitErr.Stderr
	}
	require.NoError(t, err, "sdk tools delivery (%s) failed:\nstdout: %s\nstderr: %s", probeCfg.Mode, stdout, stderr)
	return stdout
}

func queryAllLogsViaHTTP(ctx context.Context, srv *server.Server, queryToken string, query model.LogQuery) ([]model.LogRecord, error) {
	if query.Limit <= 0 {
		query.Limit = 200
	}
	httpClient := &http.Client{Timeout: 10 * time.Second}
	queryURL := "http://" + srv.QueryAddr() + "/v1/logs"
	var all []model.LogRecord
	for {
		params := url.Values{}
		if query.Project != "" {
			params.Set("project", query.Project)
		}
		if query.Service != "" {
			params.Set("service", query.Service)
		}
		if !query.From.IsZero() {
			params.Set("from", query.From.UTC().Format(time.RFC3339Nano))
		}
		if !query.To.IsZero() {
			params.Set("to", query.To.UTC().Format(time.RFC3339Nano))
		}
		params.Set("limit", strconv.Itoa(query.Limit))
		if query.Cursor != "" {
			params.Set("cursor", query.Cursor)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, queryURL+"?"+params.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+queryToken)

		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		body, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("GET /v1/logs returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		var page model.LogPage
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Logs...)
		if !page.HasMore || page.NextCursor == "" {
			break
		}
		query.Cursor = page.NextCursor
	}
	return all, nil
}
