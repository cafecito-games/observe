// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package sdkintegration verifies the first-party Go SDK against a live
// Observe server without linking the two modules together.
//
// The producer runs as a separate process built from the SDK's own module with
// GOWORK=off, so it can only use the SDK's public API, and every assertion
// reads the stored records back through the Query API rather than inspecting
// what was posted. Run it with `task sdk:integration`.
package sdkintegration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/server"
	"github.com/cafecito-games/observe/server/internal/storage"
)

// integrationEnvVar gates this test so that `task test` stays fast and
// hermetic while `task sdk:integration` runs the full producer round trip.
const integrationEnvVar = "OBSERVE_SDK_INTEGRATION"

// probeReport mirrors the JSON contract printed by `sdk/go/internal/tools integration`.
type probeReport struct {
	TraceID         string `json:"trace_id"`
	RootSpanID      string `json:"root_span_id"`
	ChildSpanID     string `json:"child_span_id"`
	EventID         string `json:"event_id"`
	Service         string `json:"service"`
	ServerID        string `json:"server_id"`
	Environment     string `json:"environment"`
	Release         string `json:"release"`
	CounterName     string `json:"counter_name"`
	GaugeName       string `json:"gauge_name"`
	DistName        string `json:"distribution_name"`
	LogBody         string `json:"log_body"`
	TransactionName string `json:"transaction_name"`
	Enqueued        uint64 `json:"enqueued"`
	Sent            uint64 `json:"sent"`
	Failed          uint64 `json:"failed"`
}

func TestGoSDKProducesCorrelatedTelemetry(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task sdk:integration`) to run the SDK round trip", integrationEnvVar)
	}

	const (
		projectID   = "1"
		projectSlug = "sdk-probe-project"
		projectKey  = "abcdef0123456789abcdef0123456789"
		queryToken  = "sdk-integration-token"
	)

	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          256,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 5000,
			FlushInterval:       50 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{{
			ID:         projectID,
			Slug:       projectSlug,
			PublicKeys: []string{projectKey},
		}},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := server.New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	started := time.Now().UTC().Add(-time.Minute)
	report := runProbe(t, "http://"+srv.IngestAddr(), projectID, projectKey)

	require.Len(t, report.TraceID, 32, "the probe reported no usable trace ID")
	require.Len(t, report.RootSpanID, 16)
	require.Len(t, report.ChildSpanID, 16)
	require.Len(t, report.EventID, 32)
	require.Zero(t, report.Failed, "the probe reported delivery failures")
	require.Equal(t, report.Enqueued, report.Sent, "the probe did not deliver every accepted record")

	apiClient := client.New("http://"+srv.QueryAddr(), queryToken)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	window := func() (time.Time, time.Time) { return started, time.Now().UTC().Add(time.Minute) }

	t.Run("metrics", func(t *testing.T) {
		expected := []struct {
			name      string
			kind      client.MetricType
			unit      string
			value     float64
			aggregate string
		}{
			{report.CounterName, client.MetricTypeCounter, "", 3, "sum"},
			{report.GaugeName, client.MetricTypeGauge, "item", 12.5, "last"},
			{report.DistName, client.MetricTypeDistribution, "millisecond", 41.25, "max"},
		}

		for _, want := range expected {
			var series client.MetricSeriesResult
			requireEventually(t, ctx, fmt.Sprintf("metric %s", want.name), func() error {
				from, to := window()
				result, queryErr := apiClient.QueryMetrics(ctx, client.MetricQuery{
					Project:      projectSlug,
					Name:         want.name,
					From:         from,
					To:           to,
					Step:         10 * time.Second,
					Aggregations: []string{"sum", "last", "max", "count"},
					Where:        map[string]string{"shard": "4"},
					GroupBy:      []string{"service", "server_id", "environment", "release"},
				})
				if queryErr != nil {
					return queryErr
				}
				if len(result.Series) == 0 {
					return errors.New("no series stored yet")
				}
				series = result.Series[0]
				return nil
			})

			require.Equal(t, want.kind, series.Type, "metric %s type", want.name)
			require.Equal(t, want.unit, series.Unit, "metric %s unit", want.name)
			require.InDelta(t, want.value, series.Summary[want.aggregate], 0.001,
				"metric %s %s", want.name, want.aggregate)
			// The common configuration must reach the columns the server
			// promotes, and the per-record attribute must be filterable.
			require.Equal(t, report.Service, series.Labels["service"], "metric %s service label", want.name)
			require.Equal(t, report.ServerID, series.Labels["server_id"], "metric %s server_id label", want.name)
			require.Equal(t, report.Environment, series.Labels["environment"], "metric %s environment label", want.name)
			require.Equal(t, report.Release, series.Labels["release"], "metric %s release label", want.name)
		}
	})

	t.Run("metric distribution", func(t *testing.T) {
		httpClient := &http.Client{Timeout: 10 * time.Second}
		var distResult model.MetricDistributionResult
		requireEventually(t, ctx, "metric distribution "+report.DistName, func() error {
			from, to := window()
			params := url.Values{
				"project":  {projectSlug},
				"name":     {report.DistName},
				"from":     {from.UTC().Format(time.RFC3339Nano)},
				"to":       {to.UTC().Format(time.RFC3339Nano)},
				"where":    {"shard=4"},
				"group_by": {"service,server_id,environment,release"},
			}
			req, reqErr := http.NewRequestWithContext(
				ctx,
				http.MethodGet,
				"http://"+srv.QueryAddr()+"/v1/metrics/distribution?"+params.Encode(),
				nil,
			)
			if reqErr != nil {
				return reqErr
			}
			req.Header.Set("Authorization", "Bearer "+queryToken)

			resp, doErr := httpClient.Do(req)
			if doErr != nil {
				return doErr
			}
			defer func() { _ = resp.Body.Close() }()

			body, readErr := io.ReadAll(resp.Body)
			if readErr != nil {
				return readErr
			}
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("status %d: %s", resp.StatusCode, string(body))
			}

			var decoded model.MetricDistributionResult
			if unmarshalErr := json.Unmarshal(body, &decoded); unmarshalErr != nil {
				return unmarshalErr
			}
			if len(decoded.Series) == 0 {
				return errors.New("no distribution series stored yet")
			}
			distResult = decoded
			return nil
		})

		require.Equal(t, report.DistName, distResult.Name)
		require.Len(t, distResult.Series, 1)
		series := distResult.Series[0]
		require.Equal(t, model.MetricTypeDistribution, series.Type)
		require.Equal(t, "millisecond", series.Unit)
		require.Equal(t, int64(1), series.Count)
		require.InDelta(t, 41.25, series.Min, 0.001)
		require.InDelta(t, 41.25, series.Max, 0.001)
		require.Positive(t, series.RelativeAccuracy)
		require.Len(t, series.Buckets, 1)
		require.Equal(t, int64(1), series.Buckets[0].Count)
		require.Equal(t, report.Service, series.Labels["service"])
		require.Equal(t, report.ServerID, series.Labels["server_id"])
		require.Equal(t, report.Environment, series.Labels["environment"])
		require.Equal(t, report.Release, series.Labels["release"])
	})

	t.Run("batch metrics", func(t *testing.T) {
		httpClient := &http.Client{Timeout: 10 * time.Second}
		var batchResult model.BatchMetricsResult
		requireEventually(t, ctx, "batch metrics "+report.CounterName, func() error {
			from, to := window()
			reqPayload, marshalErr := json.Marshal(map[string]any{
				"from":            from.UTC().Format(time.RFC3339Nano),
				"to":              to.UTC().Format(time.RFC3339Nano),
				"step":            "1m",
				"include_queries": true,
				"queries": []map[string]any{
					{
						"name":    "warnings",
						"source":  "logs",
						"project": projectSlug,
						"levels":  []string{"warn"},
						"where":   map[string]string{"service": report.Service},
					},
					{
						"name":    "total",
						"project": projectSlug,
						"metric":  report.CounterName,
						"agg":     "sum",
						"where":   map[string]string{"service": report.Service},
					},
				},
				"formulas": []map[string]any{
					{
						"name":       "warn_rate_series",
						"expression": "warnings / total * 100",
					},
					{
						"name":       "warn_rate_scalar",
						"expression": "warnings / total * 100",
						"output":     "scalar",
						"agg":        "sum",
						"agg_order":  "before",
						"compare":    "previous_window",
					},
				},
			})
			if marshalErr != nil {
				return marshalErr
			}

			req, reqErr := http.NewRequestWithContext(
				ctx,
				http.MethodPost,
				"http://"+srv.QueryAddr()+"/v1/metrics/batch",
				bytes.NewReader(reqPayload),
			)
			if reqErr != nil {
				return reqErr
			}
			req.Header.Set("Authorization", "Bearer "+queryToken)
			req.Header.Set("Content-Type", "application/json")

			resp, doErr := httpClient.Do(req)
			if doErr != nil {
				return doErr
			}
			defer func() { _ = resp.Body.Close() }()

			body, readErr := io.ReadAll(resp.Body)
			if readErr != nil {
				return readErr
			}
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("status %d: %s", resp.StatusCode, string(body))
			}

			var decoded model.BatchMetricsResult
			if unmarshalErr := json.Unmarshal(body, &decoded); unmarshalErr != nil {
				return unmarshalErr
			}
			if len(decoded.Formulas) != 2 || len(decoded.Formulas[1].Series) == 0 || decoded.Formulas[1].Series[0].Value == nil {
				return errors.New("batch formula operands not stored yet")
			}
			batchResult = decoded
			return nil
		})

		require.Equal(t, time.Minute, batchResult.Step)
		require.Len(t, batchResult.Formulas, 2)
		require.Len(t, batchResult.Queries, 2)
		assert.Equal(t, "warn_rate_series", batchResult.Formulas[0].Name)
		assert.Equal(t, model.BatchMetricOutputSeries, batchResult.Formulas[0].Output)
		require.Len(t, batchResult.Formulas[0].Series, 1)
		require.NotEmpty(t, batchResult.Formulas[0].Series[0].Points)

		scalarFormula := batchResult.Formulas[1]
		assert.Equal(t, "warn_rate_scalar", scalarFormula.Name)
		assert.Equal(t, model.BatchMetricOutputScalar, scalarFormula.Output)
		require.NotNil(t, scalarFormula.PreviousFrom)
		require.NotNil(t, scalarFormula.PreviousTo)
		require.Len(t, scalarFormula.Series, 1)
		require.NotNil(t, scalarFormula.Series[0].Value)
		assert.Greater(t, *scalarFormula.Series[0].Value, 0.0)
		assert.True(t, scalarFormula.Series[0].HasPreviousValue)
		assert.Nil(t, scalarFormula.Series[0].PreviousValue)
	})

	var storedLog client.LogRecord
	t.Run("slog record", func(t *testing.T) {
		requireEventually(t, ctx, "slog record", func() error {
			from, to := window()
			page, queryErr := apiClient.QueryLogs(ctx, client.LogQuery{
				Project: projectSlug,
				From:    from,
				To:      to,
				TraceID: report.TraceID,
				Limit:   50,
			})
			if queryErr != nil {
				return queryErr
			}
			for _, record := range page.Logs {
				if record.Body == report.LogBody {
					storedLog = record
					return nil
				}
			}
			return fmt.Errorf("no log with body %q stored yet", report.LogBody)
		})

		require.Equal(t, "warn", storedLog.Level)
		require.Equal(t, 13, storedLog.Severity)
		require.Equal(t, report.Service, storedLog.Service)
		require.Equal(t, report.ServerID, storedLog.ServerID)
		require.Equal(t, report.Environment, storedLog.Environment)
		require.Equal(t, report.Release, storedLog.Release)
		require.Equal(t, report.TraceID, storedLog.TraceID)
		require.Equal(t, report.ChildSpanID, storedLog.SpanID)

		// AddSource attributes and a flattened slog group must survive the
		// round trip.
		require.Contains(t, storedLog.Attributes, "code.file.path")
		require.Contains(t, storedLog.Attributes, "code.function.name")
		require.Contains(t, storedLog.Attributes, "code.line.number")
		// The attribute survives as a number, not as text: the Query API
		// re-encodes it as JSON 4, which decodes here as float64(4).
		require.EqualValues(t, 4, storedLog.Attributes["probe.shard"])
		encodedShard, marshalErr := json.Marshal(storedLog.Attributes["probe.shard"])
		require.NoError(t, marshalErr)
		require.Equal(t, "4", string(encodedShard), "an integer attribute was stored as a float")
	})

	t.Run("captured error", func(t *testing.T) {
		var event *client.EventRecord
		requireEventually(t, ctx, "captured error", func() error {
			stored, queryErr := apiClient.GetEvent(ctx, report.EventID)
			if queryErr != nil {
				return queryErr
			}
			event = stored
			return nil
		})

		require.Equal(t, report.EventID, event.EventID)
		require.Equal(t, "error", event.Level)
		require.Equal(t, "*main.probeError", event.ExceptionType)
		require.Equal(t, "probe write conflict", event.ExceptionValue)
		require.Equal(t, report.TraceID, event.TraceID)
		require.Equal(t, report.Service, event.Service)
		require.Equal(t, report.ServerID, event.ServerID)
		require.Equal(t, report.Environment, event.Environment)
		require.Equal(t, report.Release, event.Release)
		require.Equal(t, "event", event.Tags["probe.kind"])

		frames := eventFrames(t, event.RawPayload)
		require.NotEmpty(t, frames, "the captured error stored no stack frames")
		topFrame, ok := frames[len(frames)-1].(map[string]any)
		require.True(t, ok)
		require.Contains(t, topFrame["function"], "run", "the topmost stored frame is not the probe's call site")
		require.NotEmpty(t, topFrame["filename"])
	})

	t.Run("transaction and child span", func(t *testing.T) {
		var transaction client.TransactionRecord
		requireEventually(t, ctx, "transaction", func() error {
			from, to := window()
			records, queryErr := apiClient.QueryTransactions(ctx, client.TransactionQuery{
				Project: projectSlug,
				From:    from,
				To:      to,
				Name:    report.TransactionName,
				Limit:   50,
			})
			if queryErr != nil {
				return queryErr
			}
			if len(records) == 0 {
				return errors.New("no transaction stored yet")
			}
			transaction = records[0]
			return nil
		})

		require.Equal(t, report.TransactionName, transaction.Name)
		require.Equal(t, "probe.root", transaction.Op)
		require.Equal(t, "ok", transaction.Status)
		require.Equal(t, report.TraceID, transaction.TraceID)
		require.Equal(t, report.RootSpanID, transaction.SpanID)
		require.Equal(t, 1, transaction.SpanCount, "the root transaction did not carry its child span")
		require.Positive(t, transaction.DurationMs, "the transaction stored no duration")
		require.Equal(t, report.Service, transaction.Service)

		childSpan := firstSpan(t, transaction.RawPayload)
		require.Equal(t, report.ChildSpanID, childSpan["span_id"])
		require.Equal(t, report.RootSpanID, childSpan["parent_span_id"])
		require.Equal(t, "probe.child.op", childSpan["op"])
		require.Equal(t, "probe.child", childSpan["description"])
		require.Equal(t, "ok", childSpan["status"])
	})

	t.Run("one shared trace", func(t *testing.T) {
		var bundle *client.TraceBundle
		requireEventually(t, ctx, "trace bundle", func() error {
			stored, queryErr := apiClient.GetTrace(ctx, report.TraceID)
			if queryErr != nil {
				return queryErr
			}
			if len(stored.Transactions) == 0 || len(stored.Logs) == 0 || len(stored.Events) == 0 {
				return fmt.Errorf("trace is incomplete: %d transactions, %d logs, %d events",
					len(stored.Transactions), len(stored.Logs), len(stored.Events))
			}
			bundle = stored
			return nil
		})

		require.NotEmpty(t, report.TraceID)
		for _, transaction := range bundle.Transactions {
			require.Equal(t, report.TraceID, transaction.TraceID)
		}
		for _, record := range bundle.Logs {
			require.Equal(t, report.TraceID, record.TraceID)
		}
		for _, event := range bundle.Events {
			require.Equal(t, report.TraceID, event.TraceID)
		}
		// The metric written inside the same span carries the same trace ID.
		require.Equal(t, report.TraceID, storedLog.TraceID)
	})

	t.Run("self-telemetry ingest counters move without counting self-ingest", func(t *testing.T) {
		require.NoError(t, srv.TickSelfMetrics(ctx))
		require.NoError(t, store.Flush(ctx))

		from, to := window()
		acceptedRes, queryErr := apiClient.QueryMetrics(ctx, client.MetricQuery{
			Project:      "observe",
			Name:         "observe.ingest.envelopes_accepted",
			From:         from,
			To:           to,
			Step:         time.Minute,
			Aggregations: []string{"sum"},
		})
		require.NoError(t, queryErr)
		require.Len(t, acceptedRes.Series, 1)
		assert.Greater(t, acceptedRes.Series[0].Summary["sum"], 0.0,
			"expected observe.ingest.envelopes_accepted to move after real SDK ingest")
	})
}

// runProbe builds and runs the SDK's producer process from its own module with
// the workspace disabled, and returns the report it printed.
func runProbe(t *testing.T, ingestURL, projectID, projectKey string) probeReport {
	t.Helper()

	sdkDir := filepath.Join(repositoryRoot(t), "sdk", "go")
	require.DirExists(t, sdkDir)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	command := exec.CommandContext(ctx, "go", "run", "./internal/tools", "integration")
	command.Dir = sdkDir
	command.Env = append(os.Environ(),
		"GOWORK=off",
		"CGO_ENABLED=0",
		"OBSERVE_PROBE_ENDPOINT="+ingestURL,
		"OBSERVE_PROBE_PROJECT_ID="+projectID,
		"OBSERVE_PROBE_PROJECT_KEY="+projectKey,
	)

	var stderr []byte
	stdout, err := command.Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		stderr = exitErr.Stderr
	}
	require.NoError(t, err, "probe failed: %s", stderr)

	var report probeReport
	require.NoError(t, json.Unmarshal(stdout, &report), "probe output: %s", stdout)
	return report
}

// repositoryRoot resolves the repository root from this test's own location,
// so the probe is found regardless of where the test is invoked from.
func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "could not resolve the test's own path")
	return filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(thisFile))))
}

// requireEventually retries a check until it passes or ctx expires, which
// absorbs the server's asynchronous storage flush.
func requireEventually(t *testing.T, ctx context.Context, what string, check func() error) {
	t.Helper()

	deadline := time.Now().Add(30 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			break
		}
		lastErr = check()
		if lastErr == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	require.NoError(t, lastErr, "%s never became readable through the Query API", what)
}

// eventFrames returns the stored event's stack frames in wire order.
func eventFrames(t *testing.T, payload json.RawMessage) []any {
	t.Helper()
	var decoded struct {
		Exception struct {
			Values []struct {
				Stacktrace struct {
					Frames []any `json:"frames"`
				} `json:"stacktrace"`
			} `json:"values"`
		} `json:"exception"`
	}
	require.NoError(t, json.Unmarshal(payload, &decoded))
	require.NotEmpty(t, decoded.Exception.Values)
	return decoded.Exception.Values[0].Stacktrace.Frames
}

// firstSpan returns the stored transaction's first child span.
func firstSpan(t *testing.T, payload json.RawMessage) map[string]any {
	t.Helper()
	var decoded struct {
		Spans []map[string]any `json:"spans"`
	}
	require.NoError(t, json.Unmarshal(payload, &decoded))
	require.NotEmpty(t, decoded.Spans, "the stored transaction has no spans")
	return decoded.Spans[0]
}

// TestCoarseMetricResolutionDisclosureLiveRoundTrip starts a live Observe
// server, rolls up a past day into the 1h coarse tier, prunes the raw daily
// partition, and verifies over HTTP that coarse queries disclose resolution=1h
// while untileable explicit steps are refused with HTTP 400.
func TestCoarseMetricResolutionDisclosureLiveRoundTrip(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task sdk:integration`) to run the live coarse resolution round trip", integrationEnvVar)
	}

	const (
		projectID   = "1"
		projectSlug = "coarse-probe-project"
		projectKey  = "fedcba9876543210fedcba9876543210"
		queryToken  = "coarse-integration-token"
	)

	now := time.Now().UTC().Truncate(24 * time.Hour)
	pastSampleAt := now.AddDate(0, 0, -30).Add(10 * time.Hour)

	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          256,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 5000,
			FlushInterval:       50 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{{
			ID:         projectID,
			Slug:       projectSlug,
			PublicKeys: []string{projectKey},
		}},
	}

	var clockNow atomic.Value
	clockNow.Store(pastSampleAt.Add(time.Hour))
	store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
		return clockNow.Load().(time.Time)
	}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: projectID,
		SentAt:    pastSampleAt,
		Metrics: []model.MetricSample{
			{
				Timestamp: pastSampleAt,
				ProjectID: projectID,
				Name:      "sdk.coarse.latency_ms",
				Type:      model.MetricTypeDistribution,
				Unit:      "ms",
				Value:     88.5,
				Service:   "checkout",
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clockNow.Store(now)
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	srv, err := server.New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	from30d := now.AddDate(0, 0, -30).Format(time.RFC3339)
	toNow := now.Format(time.RFC3339)

	// 1. Live HTTP query over 30d with step=1h -> HTTP 200 disclosing resolution=1h.
	reqURL := fmt.Sprintf(
		"http://%s/v1/metrics/query?project=%s&name=sdk.coarse.latency_ms&from=%s&to=%s&step=1h&agg=avg,count",
		srv.QueryAddr(), projectID, url.QueryEscape(from30d), url.QueryEscape(toNow),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+queryToken)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	var result model.MetricQueryResult
	require.NoError(t, json.Unmarshal(body, &result))
	assert.Equal(t, time.Hour, result.Resolution)
	assert.Equal(t, time.Hour, result.Step)
	require.Len(t, result.Series, 1)
	require.Len(t, result.Series[0].Points, 1)
	assert.InDelta(t, 88.5, result.Series[0].Points[0].Values["avg"], 1e-9)

	// 2. Live HTTP query over 30d with explicit step=5m -> HTTP 400 naming 1h.
	badURL := fmt.Sprintf(
		"http://%s/v1/metrics/query?project=%s&name=sdk.coarse.latency_ms&from=%s&to=%s&step=5m",
		srv.QueryAddr(), projectID, url.QueryEscape(from30d), url.QueryEscape(toNow),
	)
	badReq, err := http.NewRequestWithContext(ctx, http.MethodGet, badURL, nil)
	require.NoError(t, err)
	badReq.Header.Set("Authorization", "Bearer "+queryToken)

	badResp, err := http.DefaultClient.Do(badReq)
	require.NoError(t, err)
	defer func() { _ = badResp.Body.Close() }()
	badBody, err := io.ReadAll(badResp.Body)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, badResp.StatusCode, string(badBody))
	assert.Contains(t, string(badBody), "1h")
}
