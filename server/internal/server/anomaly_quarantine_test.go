// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type anomalyFakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newAnomalyFakeClock(start time.Time) *anomalyFakeClock {
	return &anomalyFakeClock{now: start.UTC()}
}

func (c *anomalyFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *anomalyFakeClock) Advance(delta time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delta)
}

func buildMetricEnvelopeAt(ts time.Time, samples []map[string]any) []byte {
	payload, _ := json.Marshal(map[string]any{"items": samples})
	header := fmt.Sprintf(`{"sent_at":%q}`, ts.UTC().Format(time.RFC3339Nano))
	itemHeader := fmt.Sprintf(`{"type":"trace_metric","length":%d}`, len(payload))
	var buf bytes.Buffer
	buf.WriteString(header + "\n")
	buf.WriteString(itemHeader + "\n")
	buf.Write(payload)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func buildFPSMetricItem(ts time.Time, value float64, extraAttrs map[string]any) map[string]any {
	attrs := map[string]any{
		"service": map[string]any{"type": "string", "value": "game-client"},
	}
	maps.Copy(attrs, extraAttrs)
	return map[string]any{
		"timestamp":  float64(ts.UTC().UnixNano()) / 1e9,
		"name":       "client.fps",
		"type":       "distribution",
		"value":      value,
		"unit":       "none",
		"attributes": attrs,
	}
}

func buildMultiItemSuspectEnvelope(
	t *testing.T,
	ts time.Time,
	fpsValue float64,
	eventID string,
	attachmentBytes []byte,
) []byte {
	t.Helper()

	metricPayload, err := json.Marshal(map[string]any{
		"items": []map[string]any{
			buildFPSMetricItem(ts, fpsValue, map[string]any{
				"ip_address": map[string]any{"type": "string", "value": "203.0.113.42"},
				"api_key":    map[string]any{"type": "string", "value": "super-secret-api-key"},
			}),
		},
	})
	require.NoError(t, err)

	logPayload, err := json.Marshal(map[string]any{
		"items": []map[string]any{
			{
				"timestamp":       float64(ts.UTC().UnixNano()) / 1e9,
				"level":           "error",
				"severity_number": 17,
				"body": map[string]any{
					"msg":        "suspect telemetry burst log",
					"password":   "json-body-secret",
					"ip_address": "203.0.113.88",
				},
				"attributes": map[string]any{
					"service":       map[string]any{"type": "string", "value": "game-client"},
					"x-sentry-auth": map[string]any{"type": "string", "value": "Sentry sentry_key=leaked-dsn-key"},
					"password":      map[string]any{"type": "string", "value": "hunter2-secret"},
				},
			},
		},
	})
	require.NoError(t, err)

	eventPayload, err := json.Marshal(map[string]any{
		"event_id":  eventID,
		"timestamp": float64(ts.UTC().UnixNano()) / 1e9,
		"level":     "error",
		"message":   "suspect crash event",
		"tags": [][]string{
			{"service", "game-client"},
			{"ip_address", "198.51.100.99"},
			{"token", "secret-tag-token"},
			{"env", "prod"},
		},
		"user": map[string]any{
			"id":         "player-42",
			"ip_address": "203.0.113.42",
		},
		"request": map[string]any{
			"url":     "https://game.example.com/session",
			"cookies": "sid=supersecret-raw-cookie",
			"env": map[string]any{
				"REMOTE_ADDR": "198.51.100.7",
			},
			"headers": [][]string{
				{"X-Forwarded-For", "203.0.113.42"},
				{"Authorization", "Bearer top-secret-bearer-token"},
				{"Cookie", "session=supersecret-cookie"},
				{"User-Agent", "GameClient/1.0"},
			},
		},
	})
	require.NoError(t, err)

	var buf bytes.Buffer
	fmt.Fprintf(&buf, `{"event_id":%q,"sent_at":%q}`+"\n", eventID, ts.UTC().Format(time.RFC3339Nano))
	fmt.Fprintf(&buf, `{"type":"trace_metric","length":%d}`+"\n", len(metricPayload))
	buf.Write(metricPayload)
	buf.WriteByte('\n')
	fmt.Fprintf(&buf, `{"type":"log","length":%d}`+"\n", len(logPayload))
	buf.Write(logPayload)
	buf.WriteByte('\n')
	fmt.Fprintf(&buf, `{"type":"event","length":%d}`+"\n", len(eventPayload))
	buf.Write(eventPayload)
	buf.WriteByte('\n')
	if len(attachmentBytes) > 0 {
		fmt.Fprintf(&buf, `{"type":"attachment","filename":"crash.dmp","content_type":"application/octet-stream","attachment_type":"event.minidump","length":%d}`+"\n", len(attachmentBytes))
		buf.Write(attachmentBytes)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

func postIngestEnvelope(t *testing.T, baseURL, projectID, key string, body []byte) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, baseURL+"/api/"+projectID+"/envelope/", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+key)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	return resp
}

func findSelfMetricValue(samples []selfmetrics.Sample, name string, wantAttrs map[string]string) (float64, bool) {
	for _, sample := range samples {
		if sample.Name != name {
			continue
		}
		matched := true
		for key, wantVal := range wantAttrs {
			if sample.Attributes[key] != wantVal {
				matched = false
				break
			}
		}
		if matched {
			return sample.Value, true
		}
	}
	return 0, false
}

func startAnomalyTestServer(
	t *testing.T,
	projects []config.ProjectConfig,
	alertRules []config.AlertRuleEntry,
	clock *anomalyFakeClock,
) (*Server, *storage.Store, *alerts.Evaluator, *recordingNotifier) {
	t.Helper()

	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:               "127.0.0.1:0",
			QueryAddr:                "127.0.0.1:0",
			QueryToken:               "anomaly-query-token",
			AdminToken:               "anomaly-admin-token",
			MaxEnvelopeBytes:         config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes:       config.DefaultMaxAttachmentBytes,
			MaxAttachmentsTotalBytes: config.DefaultMaxAttachmentsTotalBytes,
			MaxInflightBytes:         config.DefaultMaxInflightBytes,
			MaxProjectInflightBytes:  config.DefaultMaxProjectInflightBytes,
			QueueSize:                256,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 5000,
			FlushInterval:       20 * time.Millisecond,
			MaxQueuedBytes:      config.DefaultMaxQueuedBytes,
		},
		Projects: projects,
		Alerts: config.AlertsConfig{
			EvalInterval: time.Hour,
			Notifier:     config.NotifierConfig{Type: "noop"},
			Rules:        alertRules,
		},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	notifier := &recordingNotifier{}
	evaluator := alerts.NewEvaluator(cfg.Alerts, store, store, alerts.NewSingleNotifierRegistry(notifier))

	opts := []Option{WithEvaluator(evaluator)}
	if clock != nil {
		opts = append(opts, WithAnomalyQuarantineClock(clock.Now), WithMetricContractClock(clock.Now))
	}

	srv, err := New(cfg, store, opts...)
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})
	return srv, store, evaluator, notifier
}

func TestAnomalyQuarantine_NoBaselineInsufficientBaselineNeverQuarantines(t *testing.T) {
	t.Parallel()

	const clientKey = "11111111111111111111111111111111"
	minSamples := 5
	maxZ := 2.0
	maxRatio := 2.0
	clock := newAnomalyFakeClock(time.Now().UTC().Truncate(time.Minute))

	srv, store, _, _ := startAnomalyTestServer(t, []config.ProjectConfig{
		{
			ID:         "2",
			Slug:       "game-client",
			PublicKeys: []string{clientKey},
			AnomalyQuarantine: &config.AnomalyQuarantineConfig{
				Mode:               config.AnomalyQuarantineModeIsolate,
				BaselineWindow:     15 * time.Minute,
				MinBaselineSamples: &minSamples,
				MaxQuarantineBytes: config.DefaultMaxQuarantineBytes,
				TTL:                time.Hour,
				RateRules: []config.AnomalyRateRuleConfig{
					{
						Category:        config.CategoryTraceMetric,
						Window:          time.Minute,
						MaxMultiplier:   2.0,
						MinAbsoluteRate: 1,
					},
				},
				DistributionRules: []config.AnomalyDistributionRuleConfig{
					{
						Metric:                 "client.fps",
						MaxZScore:              &maxZ,
						MinStddev:              1.0,
						MaxRatioToBaselineMean: &maxRatio,
					},
				},
			},
		},
	}, nil, clock)

	ingestURL := "http://" + srv.IngestAddr()

	// Send 4 samples (< min_baseline_samples=5), including a large value on the 4th.
	// None may be classified anomalous or quarantined while baseline is incomplete.
	for index, value := range []float64{60, 61, 59, 9999} {
		env := buildMetricEnvelopeAt(clock.Now(), []map[string]any{
			buildFPSMetricItem(clock.Now(), value, nil),
		})
		resp := postIngestEnvelope(t, ingestURL, "2", clientKey, env)
		assert.Equal(t, http.StatusOK, resp.StatusCode, "sample %d under min_baseline_samples must return 200", index)
		_ = resp.Body.Close()
	}

	require.NoError(t, srv.Flush(context.Background()))

	samples := srv.SelfMetricsRegistry().Collect()
	insufficientCount, ok := findSelfMetricValue(samples, "observe.ingest.anomalies_detected", map[string]string{
		"project_id": "2",
		"outcome":    anomalyOutcomeInsufficientBaseline,
	})
	require.True(t, ok)
	assert.InDelta(t, 4.0, insufficientCount, 1e-9)

	_, hasQuarantined := findSelfMetricValue(samples, "observe.ingest.anomalies_detected", map[string]string{
		"project_id": "2",
		"outcome":    anomalyOutcomeQuarantined,
	})
	assert.False(t, hasQuarantined)

	quarantined, err := store.ListQuarantineSamples(context.Background(), "2", 50, clock.Now())
	require.NoError(t, err)
	assert.Empty(t, quarantined)
}

func TestAnomalyQuarantine_DistributionShiftObserveVsIsolateAndAlerts(t *testing.T) {
	t.Parallel()

	const clientKey = "22222222222222222222222222222222"
	minSamples := 5
	maxZ := 4.0
	maxRatio := 3.0
	minRatio := 0.2

	fpsAlertRule := config.AlertRuleEntry{
		ID:             "client-fps-extreme",
		Type:           "metric_threshold",
		Severity:       "critical",
		Project:        "game-client",
		Metric:         "client.fps",
		Agg:            "max",
		Window:         5 * time.Minute,
		Op:             ">",
		Threshold:      200,
		For:            0,
		RepeatInterval: time.Hour,
	}

	runMode := func(t *testing.T, mode string) (*Server, *storage.Store, *alerts.Evaluator, *recordingNotifier, *anomalyFakeClock) {
		t.Helper()
		clock := newAnomalyFakeClock(time.Now().UTC().Truncate(time.Second))
		srv, store, evaluator, notifier := startAnomalyTestServer(t, []config.ProjectConfig{
			{
				ID:         "2",
				Slug:       "game-client",
				PublicKeys: []string{clientKey},
				AnomalyQuarantine: &config.AnomalyQuarantineConfig{
					Mode:               mode,
					BaselineWindow:     15 * time.Minute,
					MinBaselineSamples: &minSamples,
					MaxQuarantineBytes: config.DefaultMaxQuarantineBytes,
					TTL:                time.Hour,
					DistributionRules: []config.AnomalyDistributionRuleConfig{
						{
							Metric:                 "client.fps",
							MaxZScore:              &maxZ,
							MinStddev:              1.0,
							MaxRatioToBaselineMean: &maxRatio,
							MinRatioToBaselineMean: &minRatio,
						},
					},
				},
			},
		}, []config.AlertRuleEntry{fpsAlertRule}, clock)

		ingestURL := "http://" + srv.IngestAddr()

		// Establish baseline with 5 normal samples (~60 FPS).
		for _, val := range []float64{59, 60, 61, 60, 60} {
			env := buildMetricEnvelopeAt(clock.Now(), []map[string]any{buildFPSMetricItem(clock.Now(), val, nil)})
			resp := postIngestEnvelope(t, ingestURL, "2", clientKey, env)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			_ = resp.Body.Close()
		}
		// One additional normal sample after baseline is established must pass cleanly.
		normalEnv := buildMetricEnvelopeAt(clock.Now(), []map[string]any{buildFPSMetricItem(clock.Now(), 60.5, nil)})
		normalResp := postIngestEnvelope(t, ingestURL, "2", clientKey, normalEnv)
		require.Equal(t, http.StatusOK, normalResp.StatusCode)
		_ = normalResp.Body.Close()

		return srv, store, evaluator, notifier, clock
	}

	t.Run("observe mode records telemetry, persists to rollups, and fires normal alerts", func(t *testing.T) {
		t.Parallel()
		srv, store, evaluator, notifier, clock := runMode(t, config.AnomalyQuarantineModeObserve)
		ingestURL := "http://" + srv.IngestAddr()

		spikeEnv := buildMetricEnvelopeAt(clock.Now(), []map[string]any{buildFPSMetricItem(clock.Now(), 500.0, nil)})
		resp := postIngestEnvelope(t, ingestURL, "2", clientKey, spikeEnv)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		_ = resp.Body.Close()

		require.NoError(t, srv.Flush(context.Background()))
		require.NoError(t, evaluator.EvaluateOnce(context.Background()))

		// Observe mode incremented outcome="observed".
		samples := srv.SelfMetricsRegistry().Collect()
		observedCount, ok := findSelfMetricValue(samples, "observe.ingest.anomalies_detected", map[string]string{
			"project_id": "2",
			"outcome":    anomalyOutcomeObserved,
		})
		require.True(t, ok)
		assert.InDelta(t, 1.0, observedCount, 1e-9)

		// Spike persisted into normal QueryMetrics rollups.
		metricsRes, err := store.QueryMetrics(context.Background(), model.MetricQuery{
			Project:      "2",
			Name:         "client.fps",
			From:         clock.Now().Add(-5 * time.Minute),
			To:           clock.Now().Add(time.Minute),
			Step:         5 * time.Minute,
			Aggregations: []string{"max"},
		})
		require.NoError(t, err)
		require.NotEmpty(t, metricsRes.Series)
		assert.InDelta(t, 500.0, metricsRes.Series[0].Summary["max"], 0.01)

		// Alert fired in observe mode.
		snapshot, err := store.GetAlerts(context.Background(), 10)
		require.NoError(t, err)
		require.NotEmpty(t, snapshot.States)
		assert.Equal(t, model.AlertStatusFiring, snapshot.States[0].State)
		assert.NotEmpty(t, notifier.snapshot())
	})

	t.Run("isolate mode returns 202, excludes from rollups/logs/issues/alerts, and prevents baseline poisoning", func(t *testing.T) {
		t.Parallel()
		srv, store, evaluator, notifier, clock := runMode(t, config.AnomalyQuarantineModeIsolate)
		ingestURL := "http://" + srv.IngestAddr()

		require.NoError(t, srv.Flush(context.Background()))
		seriesBefore := store.SeriesCount()

		// Send suspect multi-item envelope with extreme FPS (500), a log, and an error event.
		suspectEnv := buildMultiItemSuspectEnvelope(t, clock.Now(), 500.0, "cccccccccccccccccccccccccccccccc", []byte("minidump-bytes"))
		resp := postIngestEnvelope(t, ingestURL, "2", clientKey, suspectEnv)
		bodyBytes, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		require.NoError(t, readErr)
		assert.Equal(t, http.StatusAccepted, resp.StatusCode)
		assert.JSONEq(t, `{"status":"quarantined"}`, string(bodyBytes))

		// Also send a low-ratio shift (client.fps = 2.0 < 60 * 0.2 = 12).
		lowEnv := buildMetricEnvelopeAt(clock.Now(), []map[string]any{buildFPSMetricItem(clock.Now(), 2.0, nil)})
		lowResp := postIngestEnvelope(t, ingestURL, "2", clientKey, lowEnv)
		assert.Equal(t, http.StatusAccepted, lowResp.StatusCode)
		_ = lowResp.Body.Close()

		// Verify non-poisoning: sending another 500.0 after previous spikes is still isolated!
		repeatSpike := buildMetricEnvelopeAt(clock.Now(), []map[string]any{buildFPSMetricItem(clock.Now(), 500.0, nil)})
		repeatResp := postIngestEnvelope(t, ingestURL, "2", clientKey, repeatSpike)
		assert.Equal(t, http.StatusAccepted, repeatResp.StatusCode)
		_ = repeatResp.Body.Close()

		require.NoError(t, srv.Flush(context.Background()))
		require.NoError(t, evaluator.EvaluateOnce(context.Background()))

		// Inflight byte reservation released cleanly.
		assert.Zero(t, srv.budget.inflightBytes())

		// No new metric series allocated by suspect batches.
		assert.Equal(t, seriesBefore, store.SeriesCount())

		// Normal QueryMetrics only sees baseline ~60 FPS (never 500 or 2).
		metricsRes, err := store.QueryMetrics(context.Background(), model.MetricQuery{
			Project:      "2",
			Name:         "client.fps",
			From:         clock.Now().Add(-5 * time.Minute),
			To:           clock.Now().Add(time.Minute),
			Step:         5 * time.Minute,
			Aggregations: []string{"max", "min"},
		})
		require.NoError(t, err)
		require.NotEmpty(t, metricsRes.Series)
		assert.LessOrEqual(t, metricsRes.Series[0].Summary["max"], 61.5)
		assert.GreaterOrEqual(t, metricsRes.Series[0].Summary["min"], 58.5)

		// Excluded from QueryLogs and ListIssues.
		logsPage, err := store.QueryLogs(context.Background(), model.LogQuery{
			Project: "2",
			From:    clock.Now().Add(-5 * time.Minute),
			To:      clock.Now().Add(time.Minute),
		})
		require.NoError(t, err)
		assert.Empty(t, logsPage.Logs)

		issues, err := store.ListIssues(context.Background(), model.IssueQuery{Project: "2"})
		require.NoError(t, err)
		assert.Empty(t, issues)

		// alerts.Evaluator MUST NOT fire!
		snapshot, err := store.GetAlerts(context.Background(), 10)
		require.NoError(t, err)
		for _, st := range snapshot.States {
			assert.NotEqual(t, model.AlertStatusFiring, st.State, "isolated suspect batch must never fire alerts")
		}
		assert.Empty(t, notifier.snapshot())

		// Self-telemetry counters & quarantine_bytes gauge updated.
		selfSamples := srv.SelfMetricsRegistry().Collect()
		quarantinedCount, ok := findSelfMetricValue(selfSamples, "observe.ingest.anomalies_detected", map[string]string{
			"project_id": "2",
			"outcome":    anomalyOutcomeQuarantined,
		})
		require.True(t, ok)
		assert.InDelta(t, 3.0, quarantinedCount, 1e-9)

		qBytes, ok := findSelfMetricValue(selfSamples, "observe.ingest.quarantine_bytes", map[string]string{
			"project_id": "2",
		})
		require.True(t, ok)
		assert.Positive(t, qBytes)
	})
}

func TestAnomalyQuarantine_RateSpikeWindowRolloverAndMinAbsoluteRate(t *testing.T) {
	t.Parallel()

	const clientKey = "33333333333333333333333333333333"
	minSamples := 3
	clock := newAnomalyFakeClock(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC))

	srv, store, _, _ := startAnomalyTestServer(t, []config.ProjectConfig{
		{
			ID:         "2",
			Slug:       "game-client",
			PublicKeys: []string{clientKey},
			AnomalyQuarantine: &config.AnomalyQuarantineConfig{
				Mode:               config.AnomalyQuarantineModeIsolate,
				BaselineWindow:     15 * time.Minute,
				MinBaselineSamples: &minSamples,
				MaxQuarantineBytes: config.DefaultMaxQuarantineBytes,
				TTL:                time.Hour,
				RateRules: []config.AnomalyRateRuleConfig{
					{
						Category:        config.CategoryTraceMetric,
						Window:          time.Minute,
						MaxMultiplier:   2.0,
						MinAbsoluteRate: 10,
					},
				},
			},
		},
	}, nil, clock)

	ingestURL := "http://" + srv.IngestAddr()

	sendBatch := func(count int) int {
		items := make([]map[string]any, count)
		for index := range count {
			items[index] = buildFPSMetricItem(clock.Now(), 60.0, nil)
		}
		resp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), items))
		code := resp.StatusCode
		_ = resp.Body.Close()
		return code
	}

	// Build 3 completed 1-minute baseline windows with 4 metrics each (avg = 4.0).
	for range 3 {
		assert.Equal(t, http.StatusOK, sendBatch(4))
		clock.Advance(time.Minute)
	}

	// Window 4: 9 metrics > 4*2 (8), but < min_absolute_rate (10) -> NOT flagged.
	assert.Equal(t, http.StatusOK, sendBatch(9))

	// Still in window 4: adding 5 more -> projected 14 >= 10 AND 14 > 8 -> ISOLATED (202)!
	assert.Equal(t, http.StatusAccepted, sendBatch(5))

	// Roll to window 5: baseline avg is now (4+4+4+9)/4 = 5.25 (unpoisoned by the rejected 5).
	// A huge burst of 30 metrics is isolated (202).
	clock.Advance(time.Minute)
	assert.Equal(t, http.StatusAccepted, sendBatch(30))

	quarantined, err := store.ListQuarantineSamples(context.Background(), "2", 50, clock.Now())
	require.NoError(t, err)
	require.Len(t, quarantined, 2)
	assert.Equal(t, model.QuarantineRuleKindRate, quarantined[0].RuleKind)
	assert.Equal(t, config.CategoryTraceMetric, quarantined[0].RuleTarget)
}

func TestAnomalyQuarantine_ScrubbingAndAuthorizedInspection(t *testing.T) {
	t.Parallel()

	const clientKey = "44444444444444444444444444444444"
	minSamples := 3
	maxRatio := 2.0
	clock := newAnomalyFakeClock(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC))

	srv, store, _, _ := startAnomalyTestServer(t, []config.ProjectConfig{
		{
			ID:         "2",
			Slug:       "game-client",
			PublicKeys: []string{clientKey},
			AnomalyQuarantine: &config.AnomalyQuarantineConfig{
				Mode:               config.AnomalyQuarantineModeIsolate,
				MinBaselineSamples: &minSamples,
				MaxQuarantineBytes: config.DefaultMaxQuarantineBytes,
				TTL:                time.Hour,
				DistributionRules: []config.AnomalyDistributionRuleConfig{
					{
						Metric:                 "client.fps",
						MaxRatioToBaselineMean: &maxRatio,
					},
				},
			},
		},
	}, nil, clock)

	ingestURL := "http://" + srv.IngestAddr()
	queryURL := "http://" + srv.QueryAddr()

	// Warm up baseline.
	for range 3 {
		resp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
			buildFPSMetricItem(clock.Now(), 60.0, nil),
		}))
		require.Equal(t, http.StatusOK, resp.StatusCode)
		_ = resp.Body.Close()
	}

	// Send suspect batch laden with IPs, credentials, and binary minidump payload.
	rawAttachment := []byte("RAW-BINARY-MINIDUMP-SECRET-BYTES")
	suspectEnv := buildMultiItemSuspectEnvelope(t, clock.Now(), 500.0, "dddddddddddddddddddddddddddddddd", rawAttachment)
	resp := postIngestEnvelope(t, ingestURL, "2", clientKey, suspectEnv)
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	_ = resp.Body.Close()

	// Unauthenticated GET /v1/quarantine fails closed with 401.
	unauthResp, err := http.Get(queryURL + "/v1/quarantine")
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, unauthResp.StatusCode)
	assert.Equal(t, "Bearer", unauthResp.Header.Get("WWW-Authenticate"))
	_ = unauthResp.Body.Close()

	// Device without query grant fails closed with 403.
	pushOnlyDevice := enrollDeviceWithGrants(t, store, "push-only", []string{model.DeviceGrantAlertPush})
	forbidReq, err := http.NewRequestWithContext(context.Background(), http.MethodGet, queryURL+"/v1/quarantine", nil)
	require.NoError(t, err)
	forbidReq.Header.Set("Authorization", "Bearer "+pushOnlyDevice.Token)
	forbidResp, err := http.DefaultClient.Do(forbidReq)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, forbidResp.StatusCode)
	_ = forbidResp.Body.Close()

	// Authorized GET /v1/quarantine returns scrubbed sample and byte usage.
	authReq, err := http.NewRequestWithContext(context.Background(), http.MethodGet, queryURL+"/v1/quarantine?project=game-client&limit=10", nil)
	require.NoError(t, err)
	authReq.Header.Set("Authorization", "Bearer anomaly-query-token")
	authResp, err := http.DefaultClient.Do(authReq)
	require.NoError(t, err)
	rawBody, readErr := io.ReadAll(authResp.Body)
	_ = authResp.Body.Close()
	require.NoError(t, readErr)
	require.Equal(t, http.StatusOK, authResp.StatusCode)

	bodyText := string(rawBody)
	// Verify zero leakage of IPs, credentials, DSN key, or raw attachment bytes.
	for _, forbidden := range []string{
		"203.0.113.42",
		"203.0.113.88",
		"198.51.100.7",
		"198.51.100.99",
		"top-secret-bearer-token",
		"supersecret-cookie",
		"supersecret-raw-cookie",
		"super-secret-api-key",
		"leaked-dsn-key",
		"hunter2-secret",
		"json-body-secret",
		"secret-tag-token",
		"RAW-BINARY-MINIDUMP-SECRET-BYTES",
		clientKey,
	} {
		assert.NotContains(t, bodyText, forbidden, "quarantine response must never leak %q", forbidden)
	}

	var listResp quarantineListResponse
	require.NoError(t, json.Unmarshal(rawBody, &listResp))
	require.Len(t, listResp.Samples, 1)
	assert.Equal(t, "2", listResp.Samples[0].ProjectID)
	assert.Equal(t, listResp.Samples[0].SizeBytes, listResp.UsedBytesByProject["2"])
	assert.Contains(t, string(listResp.Samples[0].Payload), `"filename":"crash.dmp"`)
	assert.Contains(t, string(listResp.Samples[0].Payload), fmt.Sprintf(`"size_bytes":%d`, len(rawAttachment)))
}

func TestAnomalyQuarantine_FakeClockTTLExpiryAndMaintenancePruning(t *testing.T) {
	t.Parallel()

	const clientKey = "55555555555555555555555555555555"
	minSamples := 2
	maxRatio := 2.0
	clock := newAnomalyFakeClock(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC))

	srv, store, _, _ := startAnomalyTestServer(t, []config.ProjectConfig{
		{
			ID:         "2",
			Slug:       "game-client",
			PublicKeys: []string{clientKey},
			AnomalyQuarantine: &config.AnomalyQuarantineConfig{
				Mode:               config.AnomalyQuarantineModeIsolate,
				MinBaselineSamples: &minSamples,
				MaxQuarantineBytes: 350, // room for one small scrubbed sample, not two
				TTL:                time.Hour,
				DistributionRules: []config.AnomalyDistributionRuleConfig{
					{
						Metric:                 "client.fps",
						MaxRatioToBaselineMean: &maxRatio,
					},
				},
			},
		},
	}, nil, clock)

	ingestURL := "http://" + srv.IngestAddr()
	queryURL := "http://" + srv.QueryAddr()

	// Warm up baseline.
	for range 2 {
		resp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
			buildFPSMetricItem(clock.Now(), 60.0, nil),
		}))
		require.Equal(t, http.StatusOK, resp.StatusCode)
		_ = resp.Body.Close()
	}

	// First suspect batch fits in budget (202).
	resp1 := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
		buildFPSMetricItem(clock.Now(), 500.0, nil),
	}))
	require.Equal(t, http.StatusAccepted, resp1.StatusCode)
	_ = resp1.Body.Close()

	// Second suspect batch exceeds tight 600-byte budget -> 429.
	respFull := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
		buildFPSMetricItem(clock.Now(), 500.0, nil),
	}))
	require.Equal(t, http.StatusTooManyRequests, respFull.StatusCode)
	_ = respFull.Body.Close()

	// Advance fake clock past 1h TTL.
	clock.Advance(time.Hour + time.Second)

	// GET /v1/quarantine hides expired sample and shows empty usage.
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, queryURL+"/v1/quarantine", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer anomaly-query-token")
	qResp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	rawBody, err := io.ReadAll(qResp.Body)
	_ = qResp.Body.Close()
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, qResp.StatusCode)

	var listResp quarantineListResponse
	require.NoError(t, json.Unmarshal(rawBody, &listResp))
	assert.Empty(t, listResp.Samples)
	assert.Empty(t, listResp.UsedBytesByProject)

	// Self-telemetry gauge reports 0 bytes after TTL expiry.
	qBytes, ok := findSelfMetricValue(srv.SelfMetricsRegistry().Collect(), "observe.ingest.quarantine_bytes", map[string]string{"project_id": "2"})
	require.True(t, ok)
	assert.Zero(t, qBytes)

	// RunMaintenance prunes the expired sample and reports retention_pruned.
	require.NoError(t, store.RunMaintenance(context.Background(), clock.Now(), nil))
	prunedCount, ok := findSelfMetricValue(srv.SelfMetricsRegistry().Collect(), "observe.retention.pruned", map[string]string{"kind": "quarantine_samples"})
	require.True(t, ok)
	assert.InDelta(t, 1.0, prunedCount, 1e-9)

	// Budget is reclaimed: a new suspect batch now succeeds with 202!
	respAfter := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
		buildFPSMetricItem(clock.Now(), 500.0, nil),
	}))
	assert.Equal(t, http.StatusAccepted, respAfter.StatusCode)
	_ = respAfter.Body.Close()

	// Advance past TTL again WITHOUT running RunMaintenance: pre-insert cleanup
	// must atomically reclaim expired rows so the next suspect batch succeeds with 202.
	clock.Advance(time.Hour + time.Second)
	respReclaimed := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
		buildFPSMetricItem(clock.Now(), 500.0, nil),
	}))
	assert.Equal(t, http.StatusAccepted, respReclaimed.StatusCode)
	_ = respReclaimed.Body.Close()
}

func TestAnomalyQuarantine_BudgetExhaustionAndUnavailableStorageFailClosed(t *testing.T) {
	t.Parallel()

	const clientKey = "66666666666666666666666666666666"
	minSamples := 2
	maxRatio := 2.0

	alertRule := config.AlertRuleEntry{
		ID:             "fps-spike-alert",
		Type:           "metric_threshold",
		Severity:       "critical",
		Project:        "game-client",
		Metric:         "client.fps",
		Agg:            "max",
		Window:         5 * time.Minute,
		Op:             ">",
		Threshold:      200,
		For:            0,
		RepeatInterval: time.Hour,
	}

	cases := []struct {
		name               string
		maxQuarantineBytes int64
		injectUnavailable  bool
	}{
		{
			name:               "budget exhausted drops fail-closed",
			maxQuarantineBytes: 32, // smaller than any scrubbed JSON summary
		},
		{
			name:               "unavailable quarantine storage drops fail-closed",
			maxQuarantineBytes: config.DefaultMaxQuarantineBytes,
			injectUnavailable:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			clock := newAnomalyFakeClock(time.Now().UTC().Truncate(time.Second))
			srv, store, evaluator, notifier := startAnomalyTestServer(t, []config.ProjectConfig{
				{
					ID:         "2",
					Slug:       "game-client",
					PublicKeys: []string{clientKey},
					AnomalyQuarantine: &config.AnomalyQuarantineConfig{
						Mode:               config.AnomalyQuarantineModeIsolate,
						MinBaselineSamples: &minSamples,
						MaxQuarantineBytes: tc.maxQuarantineBytes,
						TTL:                time.Hour,
						DistributionRules: []config.AnomalyDistributionRuleConfig{
							{
								Metric:                 "client.fps",
								MaxRatioToBaselineMean: &maxRatio,
							},
						},
					},
				},
			}, []config.AlertRuleEntry{alertRule}, clock)

			if tc.injectUnavailable {
				srv.storeQuarantineSampleFunc = func(context.Context, model.QuarantineSample, int64, time.Time) (model.QuarantineSample, error) {
					return model.QuarantineSample{}, errors.New("meta.db unavailable")
				}
			}

			ingestURL := "http://" + srv.IngestAddr()

			// Warm up baseline with normal 60 FPS samples.
			for range 2 {
				resp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
					buildFPSMetricItem(clock.Now(), 60.0, nil),
				}))
				require.Equal(t, http.StatusOK, resp.StatusCode)
				_ = resp.Body.Close()
			}

			// Send suspect batch: must be dropped with 429 and exact headers/body.
			resp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
				buildFPSMetricItem(clock.Now(), 900.0, nil),
			}))
			bodyBytes, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			require.NoError(t, readErr)

			assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
			assert.Equal(t, "30", resp.Header.Get("Retry-After"))
			assert.Equal(t, "30::project", resp.Header.Get("X-Sentry-Rate-Limits"))
			assert.JSONEq(t, `{"error":"quarantine budget exhausted"}`, string(bodyBytes))

			require.NoError(t, srv.Flush(context.Background()))
			require.NoError(t, evaluator.EvaluateOnce(context.Background()))

			// Zero reservation leak.
			assert.Zero(t, srv.budget.inflightBytes())

			// Counters incremented: quarantine_budget_exhausted + dropped.
			selfSamples := srv.SelfMetricsRegistry().Collect()
			rejCount, ok := findSelfMetricValue(selfSamples, "observe.ingest.rejections", map[string]string{
				"reason": rejectReasonQuarantineBudgetExhausted,
			})
			require.True(t, ok)
			assert.InDelta(t, 1.0, rejCount, 1e-9)

			projRejCount, ok := findSelfMetricValue(selfSamples, "observe.ingest.project_rejections", map[string]string{
				"project_id": "2",
				"reason":     rejectReasonQuarantineBudgetExhausted,
			})
			require.True(t, ok)
			assert.InDelta(t, 1.0, projRejCount, 1e-9)

			rejBytes, ok := findSelfMetricValue(selfSamples, "observe.ingest.rejected_bytes", map[string]string{
				"project_id": "2",
				"reason":     rejectReasonQuarantineBudgetExhausted,
			})
			require.True(t, ok)
			assert.Positive(t, rejBytes)

			droppedCount, ok := findSelfMetricValue(selfSamples, "observe.ingest.anomalies_detected", map[string]string{
				"project_id": "2",
				"outcome":    anomalyOutcomeDropped,
			})
			require.True(t, ok)
			assert.InDelta(t, 1.0, droppedCount, 1e-9)

			// Zero leakage into normal rollups or alerts.
			metricsRes, err := store.QueryMetrics(context.Background(), model.MetricQuery{
				Project:      "2",
				Name:         "client.fps",
				From:         clock.Now().Add(-5 * time.Minute),
				To:           clock.Now().Add(time.Minute),
				Step:         5 * time.Minute,
				Aggregations: []string{"max"},
			})
			require.NoError(t, err)
			require.NotEmpty(t, metricsRes.Series)
			assert.InDelta(t, 60.0, metricsRes.Series[0].Summary["max"], 0.01)

			snapshot, err := store.GetAlerts(context.Background(), 10)
			require.NoError(t, err)
			for _, st := range snapshot.States {
				assert.NotEqual(t, model.AlertStatusFiring, st.State)
			}
			assert.Empty(t, notifier.snapshot())
		})
	}
}

func TestAnomalyQuarantine_LegacyUnconfiguredProjectUnchanged(t *testing.T) {
	t.Parallel()

	const key = "77777777777777777777777777777777"
	clock := newAnomalyFakeClock(time.Now().UTC().Truncate(time.Second))

	srv, store, _, _ := startAnomalyTestServer(t, []config.ProjectConfig{
		{
			ID:         "1",
			Slug:       "game-server",
			PublicKeys: []string{key},
		},
	}, nil, clock)

	ingestURL := "http://" + srv.IngestAddr()

	for _, value := range []float64{60, 60, 60, 99999} {
		resp := postIngestEnvelope(t, ingestURL, "1", key, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
			buildFPSMetricItem(clock.Now(), value, nil),
		}))
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		_ = resp.Body.Close()
	}

	require.NoError(t, srv.Flush(context.Background()))

	metricsRes, err := store.QueryMetrics(context.Background(), model.MetricQuery{
		Project:      "1",
		Name:         "client.fps",
		From:         clock.Now().Add(-5 * time.Minute),
		To:           clock.Now().Add(time.Minute),
		Step:         5 * time.Minute,
		Aggregations: []string{"max"},
	})
	require.NoError(t, err)
	require.NotEmpty(t, metricsRes.Series)
	assert.InDelta(t, 99999.0, metricsRes.Series[0].Summary["max"], 0.01)

	for _, sample := range srv.SelfMetricsRegistry().Collect() {
		assert.NotEqual(t, "observe.ingest.anomalies_detected", sample.Name)
		assert.NotEqual(t, "observe.ingest.quarantine_bytes", sample.Name)
	}
}

func TestAnomalyQuarantine_RunsBeforeMetricSeriesAdmissionAndExposesPrometheusMetrics(t *testing.T) {
	t.Parallel()

	const clientKey = "88888888888888888888888888888888"
	minSamples := 2
	maxRatio := 2.0
	strict := true
	minFPS := 0.0
	maxFPS := 1000.0
	clock := newAnomalyFakeClock(time.Now().UTC().Truncate(time.Second))

	srv, store, _, _ := startAnomalyTestServer(t, []config.ProjectConfig{
		{
			ID:         "2",
			Slug:       "game-client",
			PublicKeys: []string{clientKey},
			MetricContract: &config.MetricContractConfig{
				Strict:       &strict,
				SeriesWindow: 24 * time.Hour,
				Metrics: []config.MetricRuleConfig{
					{
						Name:             "client.fps",
						Kind:             config.MetricKindDistribution,
						Min:              &minFPS,
						Max:              &maxFPS,
						AllowUnknownTags: true,
						MaxSeries:        2,
					},
				},
			},
			AnomalyQuarantine: &config.AnomalyQuarantineConfig{
				Mode:               config.AnomalyQuarantineModeIsolate,
				MinBaselineSamples: &minSamples,
				MaxQuarantineBytes: config.DefaultMaxQuarantineBytes,
				TTL:                time.Hour,
				DistributionRules: []config.AnomalyDistributionRuleConfig{
					{
						Metric:                 "client.fps",
						MaxRatioToBaselineMean: &maxRatio,
					},
				},
			},
		},
	}, nil, clock)

	ingestURL := "http://" + srv.IngestAddr()
	queryURL := "http://" + srv.QueryAddr()

	// Warm up baseline using series #1 (region=us).
	for range 2 {
		resp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
			buildFPSMetricItem(clock.Now(), 60.0, map[string]any{
				"region": map[string]any{"type": "string", "value": "us"},
			}),
		}))
		require.Equal(t, http.StatusOK, resp.StatusCode)
		_ = resp.Body.Close()
	}

	// Send anomalous schema-valid sample (value=500 <= max 1000) with a brand-new series (region=attack).
	// Because anomaly quarantine runs BEFORE metricContracts.admitSeries, it must be
	// isolated (202) without consuming the 2nd series slot!
	attackResp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
		buildFPSMetricItem(clock.Now(), 500.0, map[string]any{
			"region": map[string]any{"type": "string", "value": "attack"},
		}),
	}))
	assert.Equal(t, http.StatusAccepted, attackResp.StatusCode)
	_ = attackResp.Body.Close()

	// Normal sample for legitimate series #2 (region=eu) MUST still succeed (slot #2 was not consumed).
	euResp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
		buildFPSMetricItem(clock.Now(), 60.0, map[string]any{
			"region": map[string]any{"type": "string", "value": "eu"},
		}),
	}))
	assert.Equal(t, http.StatusOK, euResp.StatusCode)
	_ = euResp.Body.Close()

	require.NoError(t, srv.Flush(context.Background()))
	assert.Equal(t, 2, store.SeriesCount())

	// Verify Prometheus /metrics exposition includes bounded anomaly & quarantine metrics.
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, queryURL+"/metrics", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer anomaly-query-token")
	promResp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	promBytes, readErr := io.ReadAll(promResp.Body)
	_ = promResp.Body.Close()
	require.NoError(t, readErr)
	require.Equal(t, http.StatusOK, promResp.StatusCode)

	promText := string(promBytes)
	assert.Contains(t, promText, `observe_ingest_anomalies_detected{outcome="insufficient_baseline",project_id="2"} 2`)
	assert.Contains(t, promText, `observe_ingest_anomalies_detected{outcome="quarantined",project_id="2"} 1`)
	assert.Contains(t, promText, `observe_ingest_quarantine_bytes{project_id="2"} `)
}

func TestAnomalyQuarantine_GlobalDiskSheddingBlocksQuarantineWrites(t *testing.T) {
	t.Parallel()

	const clientKey = "99999999999999999999999999999991"
	minSamples := 2
	maxRatio := 2.0
	clock := newAnomalyFakeClock(time.Now().UTC().Truncate(time.Second))

	srv, store, _, _ := startAnomalyTestServer(t, []config.ProjectConfig{
		{
			ID:         "2",
			Slug:       "game-client",
			PublicKeys: []string{clientKey},
			AnomalyQuarantine: &config.AnomalyQuarantineConfig{
				Mode:               config.AnomalyQuarantineModeIsolate,
				MinBaselineSamples: &minSamples,
				MaxQuarantineBytes: config.DefaultMaxQuarantineBytes,
				TTL:                time.Hour,
				DistributionRules: []config.AnomalyDistributionRuleConfig{
					{
						Metric:                 "client.fps",
						MaxRatioToBaselineMean: &maxRatio,
					},
				},
			},
		},
	}, nil, clock)

	ingestURL := "http://" + srv.IngestAddr()

	// Warm up baseline with normal 60 FPS samples.
	for range 2 {
		resp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
			buildFPSMetricItem(clock.Now(), 60.0, nil),
		}))
		require.Equal(t, http.StatusOK, resp.StatusCode)
		_ = resp.Body.Close()
	}

	// Activate global disk-budget shedding.
	srv.diskBudget = newDiskBudget(1024, 512)
	srv.diskBudget.observe(2048)
	require.True(t, srv.diskBudgetExceeded())

	// Suspect batch in isolate mode MUST be dropped with 429 and write ZERO rows to meta.db.
	resp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
		buildFPSMetricItem(clock.Now(), 500.0, nil),
	}))
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	_ = resp.Body.Close()

	assert.Zero(t, srv.budget.inflightBytes())
	quarantined, err := store.ListQuarantineSamples(context.Background(), "2", 50, clock.Now())
	require.NoError(t, err)
	assert.Empty(t, quarantined, "global disk shedding must prevent quarantine writes to meta.db")
}

func TestAnomalyQuarantine_RejectedBatchDoesNotEstablishBaseline(t *testing.T) {
	t.Parallel()

	const clientKey = "99999999999999999999999999999992"
	minSamples := 11
	maxRatio := 2.0
	clock := newAnomalyFakeClock(time.Now().UTC().Truncate(time.Second))

	srv, store, _, _ := startAnomalyTestServer(t, []config.ProjectConfig{
		{
			ID:         "2",
			Slug:       "game-client",
			PublicKeys: []string{clientKey},
			RateLimits: config.RateLimitConfig{
				MetricsPerSec: 1, // 10s burst = 10 metrics; 11-metric batch rejected with 413
			},
			AnomalyQuarantine: &config.AnomalyQuarantineConfig{
				Mode:               config.AnomalyQuarantineModeIsolate,
				MinBaselineSamples: &minSamples,
				MaxQuarantineBytes: config.DefaultMaxQuarantineBytes,
				TTL:                time.Hour,
				DistributionRules: []config.AnomalyDistributionRuleConfig{
					{
						Metric:                 "client.fps",
						MaxRatioToBaselineMean: &maxRatio,
					},
				},
			},
		},
	}, nil, clock)

	ingestURL := "http://" + srv.IngestAddr()

	// Oversize 11-sample batch of value 1.0 is rejected with 413 rate_limit_batch_oversize.
	items := make([]map[string]any, 11)
	for index := range items {
		items[index] = buildFPSMetricItem(clock.Now(), 1.0, nil)
	}
	rejectedResp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), items))
	assert.Equal(t, http.StatusRequestEntityTooLarge, rejectedResp.StatusCode)
	_ = rejectedResp.Body.Close()

	// Next single legitimate sample valued 60.0 must still see insufficient_baseline (200 OK),
	// NOT a baseline poisoned by the rejected 11-sample batch!
	legitResp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), []map[string]any{
		buildFPSMetricItem(clock.Now(), 60.0, nil),
	}))
	assert.Equal(t, http.StatusOK, legitResp.StatusCode)
	_ = legitResp.Body.Close()

	quarantined, err := store.ListQuarantineSamples(context.Background(), "2", 50, clock.Now())
	require.NoError(t, err)
	assert.Empty(t, quarantined)

	insufficientCount, ok := findSelfMetricValue(srv.SelfMetricsRegistry().Collect(), "observe.ingest.anomalies_detected", map[string]string{
		"project_id": "2",
		"outcome":    anomalyOutcomeInsufficientBaseline,
	})
	require.True(t, ok)
	assert.InDelta(t, 1.0, insufficientCount, 1e-9)
}

func TestAnomalyQuarantine_RateBaselineExpiresAcrossIdleGap(t *testing.T) {
	t.Parallel()

	const clientKey = "99999999999999999999999999999993"
	minSamples := 2
	clock := newAnomalyFakeClock(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC))

	srv, store, _, _ := startAnomalyTestServer(t, []config.ProjectConfig{
		{
			ID:         "2",
			Slug:       "game-client",
			PublicKeys: []string{clientKey},
			AnomalyQuarantine: &config.AnomalyQuarantineConfig{
				Mode:               config.AnomalyQuarantineModeIsolate,
				BaselineWindow:     10 * time.Second,
				MinBaselineSamples: &minSamples,
				MaxQuarantineBytes: config.DefaultMaxQuarantineBytes,
				TTL:                time.Hour,
				RateRules: []config.AnomalyRateRuleConfig{
					{
						Category:        config.CategoryTraceMetric,
						Window:          time.Second,
						MaxMultiplier:   2.0,
						MinAbsoluteRate: 1,
					},
				},
			},
		},
	}, nil, clock)

	ingestURL := "http://" + srv.IngestAddr()

	sendCount := func(n int) int {
		items := make([]map[string]any, n)
		for index := range n {
			items[index] = buildFPSMetricItem(clock.Now(), 60.0, nil)
		}
		resp := postIngestEnvelope(t, ingestURL, "2", clientKey, buildMetricEnvelopeAt(clock.Now(), items))
		code := resp.StatusCode
		_ = resp.Body.Close()
		return code
	}

	// Record 1 sample at t=0s and 1 sample at t=1s.
	assert.Equal(t, http.StatusOK, sendCount(1))
	clock.Advance(time.Second)
	assert.Equal(t, http.StatusOK, sendCount(1))

	// Remain idle for 1 hour (far past baseline_window=10s).
	clock.Advance(time.Hour)

	// Resuming with 3 samples must report insufficient_baseline (200 OK), not isolate
	// based on stale 1-hour-old observations!
	assert.Equal(t, http.StatusOK, sendCount(3))

	quarantined, err := store.ListQuarantineSamples(context.Background(), "2", 50, clock.Now())
	require.NoError(t, err)
	assert.Empty(t, quarantined)
}

func TestAnomalyQuarantine_RateHistoryStrictlyBoundedByBaselineWindow(t *testing.T) {
	t.Parallel()

	minSamples := 20
	clock := newAnomalyFakeClock(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC))

	mgr, err := newAnomalyQuarantineManager([]config.ProjectConfig{
		{
			ID: "2",
			AnomalyQuarantine: &config.AnomalyQuarantineConfig{
				Mode:               config.AnomalyQuarantineModeIsolate,
				BaselineWindow:     10 * time.Second,
				MinBaselineSamples: &minSamples,
				RateRules: []config.AnomalyRateRuleConfig{
					{
						Category:        config.CategoryTraceMetric,
						Window:          time.Second,
						MaxMultiplier:   2.0,
						MinAbsoluteRate: 1,
					},
				},
			},
		},
	}, clock.Now)
	require.NoError(t, err)

	oneMetric := &model.DecodedEnvelope{
		ProjectID: "2",
		Metrics:   []model.MetricSample{{Name: "client.fps", Value: 60}},
	}

	// Admit 1 sample per second across 20 consecutive seconds. Only the last
	// baseline_window (10s) of completed windows may survive, so len(completed)
	// stays <= 10 (< min_baseline_samples=20) and never flags using stale history.
	for range 20 {
		eval := mgr.admit("2", oneMetric, clock.Now(), func() bool { return true })
		assert.False(t, eval.matched)
		assert.True(t, eval.insufficientBaseline)
		clock.Advance(time.Second)
	}

	spike := &model.DecodedEnvelope{
		ProjectID: "2",
		Metrics: []model.MetricSample{
			{Name: "client.fps", Value: 60},
			{Name: "client.fps", Value: 60},
			{Name: "client.fps", Value: 60},
		},
	}
	eval := mgr.admit("2", spike, clock.Now(), func() bool { return true })
	assert.False(t, eval.matched, "expired observations older than baseline_window must not enable detection")
	assert.True(t, eval.insufficientBaseline)
	assert.LessOrEqual(t, len(mgr.projects["2"].rateRules[0].completed), 10)
}

func TestAnomalyQuarantine_RateWindowLongerThanBaselineWindowExpiresCorrectly(t *testing.T) {
	t.Parallel()

	minSamples := 1
	start := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	mgr, err := newAnomalyQuarantineManager([]config.ProjectConfig{
		{
			ID: "2",
			AnomalyQuarantine: &config.AnomalyQuarantineConfig{
				Mode:               config.AnomalyQuarantineModeIsolate,
				BaselineWindow:     10 * time.Second,
				MinBaselineSamples: &minSamples,
				RateRules: []config.AnomalyRateRuleConfig{
					{
						Category:        config.CategoryTraceMetric,
						Window:          time.Minute,
						MaxMultiplier:   2.0,
						MinAbsoluteRate: 1,
					},
				},
			},
		},
	}, func() time.Time { return start })
	require.NoError(t, err)

	makeBatch := func(n int) *model.DecodedEnvelope {
		samples := make([]model.MetricSample, n)
		for index := range samples {
			samples[index] = model.MetricSample{Name: "client.fps", Value: 60}
		}
		return &model.DecodedEnvelope{ProjectID: "2", Metrics: samples}
	}

	// Admit 1 record at 12:00:00.
	eval1 := mgr.admit("2", makeBatch(1), start, func() bool { return true })
	assert.False(t, eval1.matched)
	assert.True(t, eval1.insufficientBaseline)

	// Receive 3 records at 12:01:59: the 12:00:00 window is 119s old (>> baseline_window=10s)
	// and must be expired, reporting insufficient_baseline rather than isolating.
	eval2 := mgr.admit("2", makeBatch(3), start.Add(time.Minute+59*time.Second), func() bool { return true })
	assert.False(t, eval2.matched)
	assert.True(t, eval2.insufficientBaseline)
	assert.Empty(t, mgr.projects["2"].rateRules[0].completed)
}

func TestAnomalyQuarantine_ConcurrentRateRequestsSerializeAgainstThreshold(t *testing.T) {
	t.Parallel()

	minSamples := 2
	t0 := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	mgr, err := newAnomalyQuarantineManager([]config.ProjectConfig{
		{
			ID: "2",
			AnomalyQuarantine: &config.AnomalyQuarantineConfig{
				Mode:               config.AnomalyQuarantineModeIsolate,
				BaselineWindow:     15 * time.Minute,
				MinBaselineSamples: &minSamples,
				RateRules: []config.AnomalyRateRuleConfig{
					{
						Category:        config.CategoryTraceMetric,
						Window:          time.Minute,
						MaxMultiplier:   2.0,
						MinAbsoluteRate: 1,
					},
				},
			},
		},
	}, func() time.Time { return t0 })
	require.NoError(t, err)

	makeBatch := func(n int) *model.DecodedEnvelope {
		samples := make([]model.MetricSample, n)
		for index := range samples {
			samples[index] = model.MetricSample{Name: "client.fps", Value: 60}
		}
		return &model.DecodedEnvelope{ProjectID: "2", Metrics: samples}
	}

	// Establish baseline average = 4 across two completed 1m windows (threshold = 4 * 2 = 8).
	require.False(t, mgr.admit("2", makeBatch(4), t0, func() bool { return true }).matched)
	require.False(t, mgr.admit("2", makeBatch(4), t0.Add(time.Minute), func() bool { return true }).matched)

	// Window 2: fire two concurrent 5-record batches (5 <= 8 individually, 10 > 8 combined).
	// Request A enters downstreamAdmit and signals before finishing; Request B runs concurrently.
	// Strictly one must be admitted and the other must be isolated (never both admitted!).
	window2 := t0.Add(2 * time.Minute)
	inDownstream := make(chan struct{})
	releaseA := make(chan struct{})

	var (
		wg            sync.WaitGroup
		evalA, evalB  anomalyEvaluation
		admittedCount int
		countMu       sync.Mutex
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		evalA = mgr.admit("2", makeBatch(5), window2, func() bool {
			close(inDownstream)
			<-releaseA
			countMu.Lock()
			admittedCount++
			countMu.Unlock()
			return true
		})
	}()
	<-inDownstream
	go func() {
		defer wg.Done()
		evalB = mgr.admit("2", makeBatch(5), window2, func() bool {
			countMu.Lock()
			admittedCount++
			countMu.Unlock()
			return true
		})
	}()
	// Give B time to block on detector.mu, then release A.
	time.Sleep(15 * time.Millisecond)
	close(releaseA)
	wg.Wait()

	assert.False(t, evalA.matched, "first batch (5 <= 8) must be admitted")
	assert.True(t, evalB.matched, "second concurrent batch (5+5=10 > 8) must be isolated")
	assert.Equal(t, 1, admittedCount, "only one batch may reach downstream admission")
}

func TestAnomalyQuarantine_OutOfOrderTimestampDoesNotInflateNewerWindow(t *testing.T) {
	t.Parallel()

	minSamples := 2
	t0 := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	mgr, err := newAnomalyQuarantineManager([]config.ProjectConfig{
		{
			ID: "2",
			AnomalyQuarantine: &config.AnomalyQuarantineConfig{
				Mode:               config.AnomalyQuarantineModeIsolate,
				BaselineWindow:     15 * time.Minute,
				MinBaselineSamples: &minSamples,
				RateRules: []config.AnomalyRateRuleConfig{
					{
						Category:        config.CategoryTraceMetric,
						Window:          time.Minute,
						MaxMultiplier:   2.0,
						MinAbsoluteRate: 1,
					},
				},
			},
		},
	}, func() time.Time { return t0 })
	require.NoError(t, err)

	makeBatch := func(n int) *model.DecodedEnvelope {
		samples := make([]model.MetricSample, n)
		for index := range samples {
			samples[index] = model.MetricSample{Name: "client.fps", Value: 60}
		}
		return &model.DecodedEnvelope{ProjectID: "2", Metrics: samples}
	}

	// Establish baseline average = 4 across windows 12:00 and 12:01 (threshold = 8).
	require.False(t, mgr.admit("2", makeBatch(4), t0, func() bool { return true }).matched)
	require.False(t, mgr.admit("2", makeBatch(4), t0.Add(time.Minute), func() bool { return true }).matched)

	// Window 12:03 advances first with 3 records.
	require.False(t, mgr.admit("2", makeBatch(3), t0.Add(3*time.Minute), func() bool { return true }).matched)

	// An older timestamp (12:02:59) arrives with 3 records: it must credit 12:02, NOT 12:03!
	require.False(t, mgr.admit("2", makeBatch(3), t0.Add(2*time.Minute+59*time.Second), func() bool { return true }).matched)

	// Another 3 records at 12:03:01 brings 12:03 to 6 (<= threshold), NOT 9!
	eval := mgr.admit("2", makeBatch(3), t0.Add(3*time.Minute+time.Second), func() bool { return true })
	assert.False(t, eval.matched, "older window 12:02 traffic must not inflate active window 12:03")
	assert.Equal(t, int64(6), mgr.projects["2"].rateRules[0].activeCount)
}
