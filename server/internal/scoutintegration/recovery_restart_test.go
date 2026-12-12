// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package scoutintegration

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
)

type persistedCheckpointState struct {
	Version          int                        `json:"version"`
	FingerprintBytes int                        `json:"fingerprint_bytes"`
	Entries          []persistedCheckpointEntry `json:"entries"`
}

type persistedCheckpointEntry struct {
	Fingerprint string `json:"fingerprint"`
	Size        int64  `json:"size"`
	Offset      int64  `json:"offset"`
}

// testAmbiguousRecoveryAndRestart reproduces #385 end to end with the real
// observe-scout binary, a live Observe server, and an HTTP fault-injection
// proxy:
//  1. Attempt 1 for the log batch is forwarded and accepted by the live server,
//     then the proxy closes the client connection without a response.
//  2. Attempts 2 and 3 return HTTP 503 so the SDK client exhausts MaxAttempts
//     and retains a terminal failure without advancing offsets.json.
//  3. observe-scout recovers its log publisher client, replays the batch,
//     persists offsets.json, and delivers a follow-up batch cleanly.
//  4. After SIGTERM and restart against the same offsets.json, lines appended
//     while stopped are delivered once with zero replay of checkpointed lines.
func testAmbiguousRecoveryAndRestart(t *testing.T, binaryPath string) {
	ts := startTestServer(t)
	proc := newProcFixture(t)
	workDir := t.TempDir()

	logPath := filepath.Join(workDir, "recovery.log")
	checkpointPath := filepath.Join(workDir, "offsets.json")
	require.NoError(t, os.WriteFile(logPath, nil, 0o600))

	const serviceName = "recovery-svc"

	var (
		logAttempts            atomic.Int32
		ambiguousAcceptedCount atomic.Int32
		checkpointBeforeRetry  atomic.Bool
	)

	upstreamClient := &http.Client{Timeout: 5 * time.Second}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			http.Error(w, readErr.Error(), http.StatusBadRequest)
			return
		}

		isRecoveryLog := isLogEnvelopeForService(rawBody, r.Header.Get("Content-Encoding"), serviceName)
		if isRecoveryLog {
			attempt := logAttempts.Add(1)
			switch attempt {
			case 1:
				// Forward to the real live server so the batch is accepted and
				// stored, then hijack-close the TCP socket so observe-scout
				// receives an ambiguous connection drop instead of 200 OK.
				statusCode, _, fwdErr := forwardRequest(r, upstreamClient, ts.ingestURL(), rawBody)
				if fwdErr != nil || statusCode != http.StatusOK {
					http.Error(w, fmt.Sprintf("upstream status=%d err=%v", statusCode, fwdErr), http.StatusBadGateway)
					return
				}
				ambiguousAcceptedCount.Add(1)
				if hijacker, ok := w.(http.Hijacker); ok {
					conn, _, hijackErr := hijacker.Hijack()
					if hijackErr == nil {
						_ = conn.Close()
						return
					}
				}
				http.Error(w, "ambiguous response fallback", http.StatusBadGateway)
				return
			case 2, 3:
				// Exhaust the SDK's remaining retry budget quickly so the
				// client retains a terminal delivery failure (#385).
				if attempt == 3 {
					if offset, ok := readMaxCheckpointOffset(checkpointPath); ok && offset > 0 {
						checkpointBeforeRetry.Store(true)
					}
				}
				http.Error(w, "injected transient failure", http.StatusServiceUnavailable)
				return
			}
		}

		statusCode, respBody, respHeaders, fwdErr := forwardRequestWithHeaders(r, upstreamClient, ts.ingestURL(), rawBody)
		if fwdErr != nil {
			http.Error(w, fwdErr.Error(), http.StatusBadGateway)
			return
		}
		for key, values := range respHeaders {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(statusCode)
		_, _ = w.Write(respBody)
	}))
	t.Cleanup(proxy.Close)

	cfgPath := writeConfig(t, workDir, "observe-scout.yaml", fmt.Sprintf(`
observe:
  endpoint: %q
  project_id: %q
  project_key_env: %q
  service: "host"
  server_id: "recovery-node"
  environment: "test"

metrics:
  interval: 500ms
  collectors: [host]

logs:
  checkpoint_path: %q
  fingerprint_bytes: 64
  batch_size: 2
  flush_interval: 150ms
  backoff_initial: 50ms
  backoff_max: 200ms
  sources:
    - name: recovery
      paths: [%q]
      service: %s
      format: plain
      default_severity: info
`, proxy.URL, testProjectID, testKeyEnvName, checkpointPath, logPath, serviceName))

	windowStart := time.Now().UTC().Add(-10 * time.Second)
	window := func() (time.Time, time.Time) { return windowStart, time.Now().UTC().Add(time.Minute) }

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Run 1: deliver phase 1 through ambiguous drop + retained failure recovery.
	scout1 := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)

	phase1Lines := []string{
		"recovery-phase1-line-01-padding-for-stable-64-byte-fingerprint-header",
		"recovery-phase1-line-02-after-ambiguous-response",
	}
	appendFile(t, logPath, strings.Join(phase1Lines, "\n")+"\n")
	phase1Size := fileSize(t, logPath)

	requireEventually(t, ctx, 25*time.Second, "phase 1 recovery and checkpoint persistence", func() error {
		if logAttempts.Load() < 4 {
			return fmt.Errorf("logAttempts=%d, waiting for recovery attempt >= 4", logAttempts.Load())
		}
		offset, ok := readMaxCheckpointOffset(checkpointPath)
		if !ok || offset != phase1Size {
			return fmt.Errorf("checkpoint offset=%d (ok=%v), want %d", offset, ok, phase1Size)
		}
		from, to := window()
		records, err := queryAllLogs(ctx, ts, model.LogQuery{
			Project: testProjectSlug,
			Service: serviceName,
			From:    from,
			To:      to,
		})
		if err != nil {
			return err
		}
		counts := countBodies(records)
		for _, line := range phase1Lines {
			if counts[line] < 2 {
				return fmt.Errorf("line %q count=%d, want 2 (ambiguous accept + recovery replay)", line, counts[line])
			}
		}
		return nil
	})

	assert.Equal(t, int32(1), ambiguousAcceptedCount.Load(), "attempt 1 must have been accepted by live server before connection drop")
	assert.False(t, checkpointBeforeRetry.Load(), "checkpoint must not advance before confirmed delivery")

	// Phase 2: append fresh lines on the recovered publisher and verify
	// eventual progress with single delivery and updated persisted offset.
	phase2Lines := []string{
		"recovery-phase2-line-03-eventual-progress-after-reset",
		"recovery-phase2-line-04-eventual-progress-after-reset",
	}
	appendFile(t, logPath, strings.Join(phase2Lines, "\n")+"\n")
	phase2Size := fileSize(t, logPath)

	requireEventually(t, ctx, 20*time.Second, "phase 2 eventual progress and checkpoint", func() error {
		offset, ok := readMaxCheckpointOffset(checkpointPath)
		if !ok || offset != phase2Size {
			return fmt.Errorf("checkpoint offset=%d (ok=%v), want %d", offset, ok, phase2Size)
		}
		from, to := window()
		records, err := queryAllLogs(ctx, ts, model.LogQuery{
			Project: testProjectSlug,
			Service: serviceName,
			From:    from,
			To:      to,
		})
		if err != nil {
			return err
		}
		counts := countBodies(records)
		for _, line := range phase2Lines {
			if counts[line] != 1 {
				return fmt.Errorf("phase 2 line %q count=%d, want 1", line, counts[line])
			}
		}
		return nil
	})

	scout1.stopSIGTERM(t)

	// Verify checkpoint durability on disk before restarting observe-scout.
	stateBeforeRestart := readCheckpointState(t, checkpointPath)
	require.Equal(t, 1, stateBeforeRestart.Version)
	require.Equal(t, 64, stateBeforeRestart.FingerprintBytes)
	require.NotEmpty(t, stateBeforeRestart.Entries)
	assert.Equal(t, phase2Size, maxCheckpointOffset(stateBeforeRestart))

	// Phase 3: append new lines while stopped, restart observe-scout against
	// the persisted offsets.json, and assert only new lines are shipped.
	phase3Lines := []string{
		"recovery-phase3-line-05-written-while-stopped",
		"recovery-phase3-line-06-written-while-stopped",
	}
	appendFile(t, logPath, strings.Join(phase3Lines, "\n")+"\n")
	phase3Size := fileSize(t, logPath)

	scout2 := startScout(t, binaryPath, cfgPath, "HOST_PROC="+proc.dir)

	requireEventually(t, ctx, 20*time.Second, "phase 3 post-restart delivery and checkpoint", func() error {
		offset, ok := readMaxCheckpointOffset(checkpointPath)
		if !ok || offset != phase3Size {
			return fmt.Errorf("checkpoint offset=%d (ok=%v), want %d", offset, ok, phase3Size)
		}
		from, to := window()
		records, err := queryAllLogs(ctx, ts, model.LogQuery{
			Project: testProjectSlug,
			Service: serviceName,
			From:    from,
			To:      to,
		})
		if err != nil {
			return err
		}
		counts := countBodies(records)
		for _, line := range phase3Lines {
			if counts[line] != 1 {
				return fmt.Errorf("phase 3 line %q count=%d, want 1", line, counts[line])
			}
		}
		return nil
	})

	scout2.stopSIGTERM(t)

	from, to := window()
	finalRecords, err := queryAllLogs(ctx, ts, model.LogQuery{
		Project: testProjectSlug,
		Service: serviceName,
		From:    from,
		To:      to,
	})
	require.NoError(t, err)

	counts := countBodies(finalRecords)
	for _, line := range phase1Lines {
		assert.Equal(t, 2, counts[line], "phase 1 line %q must reflect ambiguous accept + single recovery replay with no post-restart duplicate", line)
	}
	for _, line := range phase2Lines {
		assert.Equal(t, 1, counts[line], "phase 2 line %q must appear exactly once across restart", line)
	}
	for _, line := range phase3Lines {
		assert.Equal(t, 1, counts[line], "phase 3 line %q must appear exactly once after restart", line)
	}
	assert.Len(t, finalRecords, 8)

	finalState := readCheckpointState(t, checkpointPath)
	require.NotEmpty(t, finalState.Entries)
	assert.Equal(t, phase3Size, maxCheckpointOffset(finalState))
}

func isLogEnvelopeForService(rawBody []byte, contentEncoding, service string) bool {
	payload := rawBody
	if strings.EqualFold(strings.TrimSpace(contentEncoding), "gzip") {
		gz, err := gzip.NewReader(bytes.NewReader(rawBody))
		if err != nil {
			return false
		}
		decoded, readErr := io.ReadAll(gz)
		_ = gz.Close()
		if readErr != nil {
			return false
		}
		payload = decoded
	}
	return bytes.Contains(payload, []byte(`"type":"log"`)) && bytes.Contains(payload, []byte(service))
}

func forwardRequest(r *http.Request, client *http.Client, upstreamBaseURL string, body []byte) (int, []byte, error) {
	status, respBody, _, err := forwardRequestWithHeaders(r, client, upstreamBaseURL, body)
	return status, respBody, err
}

func forwardRequestWithHeaders(
	r *http.Request,
	client *http.Client,
	upstreamBaseURL string,
	body []byte,
) (int, []byte, http.Header, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, r.Method, upstreamBaseURL+r.URL.RequestURI(), bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, err
	}
	for key, values := range r.Header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	respBody, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		return 0, nil, nil, readErr
	}
	return resp.StatusCode, respBody, resp.Header.Clone(), nil
}

func readMaxCheckpointOffset(path string) (int64, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	var state persistedCheckpointState
	if err := json.Unmarshal(raw, &state); err != nil {
		return 0, false
	}
	if len(state.Entries) == 0 {
		return 0, false
	}
	return maxCheckpointOffset(state), true
}

func maxCheckpointOffset(state persistedCheckpointState) int64 {
	var maxOffset int64
	for _, entry := range state.Entries {
		if entry.Offset > maxOffset {
			maxOffset = entry.Offset
		}
	}
	return maxOffset
}

func readCheckpointState(t *testing.T, path string) persistedCheckpointState {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var state persistedCheckpointState
	require.NoError(t, json.Unmarshal(raw, &state))
	return state
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	return info.Size()
}

func countBodies(records []model.LogRecord) map[string]int {
	counts := make(map[string]int, len(records))
	for _, rec := range records {
		counts[rec.Body]++
	}
	return counts
}
