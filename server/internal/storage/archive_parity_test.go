// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type archiveParitySnapshot struct {
	MetricNames         []model.MetricNameInfo
	MetricsShort        *model.MetricQueryResult
	MetricsRollup1m     *model.MetricQueryResult
	MetricsGrouped      *model.MetricQueryResult
	DistShort           *model.MetricDistributionResult
	DistRollup1m        *model.MetricDistributionResult
	LogsUnfiltered      *model.LogPage
	LogsSearch          *model.LogPage
	LogsPredicates      *model.LogPage
	LogsPagedLimit1     []model.LogPage
	LogsPagedLimit2     []model.LogPage
	LogCounts           *model.LogCountResult
	LogFacets           *model.LogFacetsResponse
	Event               *model.EventRecord
	Feedback            []model.FeedbackRecord
	FeedbackByEvent     []model.FeedbackRecord
	Transactions        []model.TransactionRecord
	TraceSummaries      *model.TracePage
	TraceSummariesPaged []model.TracePage
	TraceFacets         *model.TraceFacetsResponse
	TraceBundle         *model.TraceBundle
	Sessions            []model.SessionRollup
}

func TestSealedLiveVsRestoredArchiveQueryParity(t *testing.T) {
	ctx := context.Background()

	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
	)
	mockS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			objects[r.URL.Path] = body
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[r.URL.Path]
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer mockS3.Close()

	s3Archiver, err := archive.NewS3Archiver(config.ArchiveConfig{
		Enabled:   true,
		Endpoint:  mockS3.URL,
		Region:    "us-ord-1",
		Bucket:    "observe-parity",
		Prefix:    "prod",
		AccessKey: "ak",
		SecretKey: "sk",
	})
	require.NoError(t, err)

	fixtureDay := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	clock := newMutableTestClock(fixtureDay.Add(time.Hour))
	liveStore := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 7
		cfg.Archive.RequireBeforeDelete = true
	}, WithClock(clock.Now))

	seedDeterministicArchiveParityFixture(t, ctx, liveStore, fixtureDay)

	// Step 1: Seal 2026-12-05 locally without pruning (as of the next day).
	sealNow := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	clock.Set(sealNow)
	require.NoError(t, liveStore.RunMaintenance(ctx, sealNow, nil))
	_, err = os.Stat(liveStore.partitionPath("2026-12-05"))
	require.NoError(t, err, "sealed partition must still be local before retention expiry")

	// Capture every supported query result against the sealed live partition.
	sealed := captureArchiveParitySnapshot(t, ctx, liveStore, fixtureDay)

	// Sanity-check that the fixture actually populated non-trivial ordered data:
	// 3 explicit metrics plus the 2 writer-derived span metrics (span.calls and span.duration).
	require.Len(t, sealed.MetricNames, 5)
	require.NotEmpty(t, sealed.MetricsShort.Series)
	require.NotEmpty(t, sealed.MetricsRollup1m.Series)
	require.Len(t, sealed.MetricsGrouped.Series, 2)
	require.NotEmpty(t, sealed.DistShort.Series)
	require.NotEmpty(t, sealed.DistRollup1m.Series)
	require.Len(t, sealed.LogsUnfiltered.Logs, 6)
	require.Len(t, sealed.LogsSearch.Logs, 3)
	require.Len(t, sealed.LogsPredicates.Logs, 4)
	require.Len(t, sealed.LogsPagedLimit1, 6)
	require.Len(t, sealed.LogsPagedLimit2, 3)
	require.NotEmpty(t, sealed.LogCounts.Points)
	require.Equal(t, int64(6), sealed.LogFacets.MatchingLogs)
	require.Equal(t, "evt-parity-01", sealed.Event.EventID)
	require.Len(t, sealed.Event.Attachments, 1)
	require.Len(t, sealed.Feedback, 2)
	require.Len(t, sealed.FeedbackByEvent, 1)
	require.Len(t, sealed.Transactions, 3)
	require.Len(t, sealed.TraceSummaries.Traces, 2)
	require.Len(t, sealed.TraceSummariesPaged, 2)
	require.Equal(t, int64(2), sealed.TraceFacets.MatchingTraces)
	require.Len(t, sealed.TraceBundle.Transactions, 2)
	require.Len(t, sealed.TraceBundle.Logs, 3)
	require.Len(t, sealed.TraceBundle.Events, 1)
	require.Len(t, sealed.Sessions, 2)

	// Step 2: Upload to mock S3 and prune the local partition once past retention.
	pruneNow := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	require.NoError(t, liveStore.RunMaintenance(ctx, pruneNow, s3Archiver))
	_, err = os.Stat(liveStore.partitionPath("2026-12-05"))
	require.True(t, os.IsNotExist(err), "archived partition should be pruned locally after upload")

	// Step 3: Restore from S3 in both .db.zst and .db formats and assert exact
	// ordered query parity for every supported archive query.
	restoreDir := t.TempDir()
	restoredZstPath := filepath.Join(restoreDir, "2026-12-05.db.zst")
	restoredDBPath := filepath.Join(restoreDir, "2026-12-05.db")
	require.NoError(t, s3Archiver.DownloadPartition(ctx, "2026-12-05", restoredZstPath))
	require.NoError(t, s3Archiver.DownloadPartition(ctx, "2026-12-05", restoredDBPath))

	for _, tc := range []struct {
		name string
		path string
	}{
		{name: "restored_zst", path: restoredZstPath},
		{name: "restored_db", path: restoredDBPath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archiveStore, openErr := OpenArchive(tc.path)
			require.NoError(t, openErr)
			require.True(t, archiveStore.IsArchiveMode())
			tempFile := archiveStore.tempCleanup

			restored := captureArchiveParitySnapshot(t, ctx, archiveStore, fixtureDay)
			assertArchiveParityEqual(t, sealed, restored)

			require.NoError(t, archiveStore.Close())
			if tempFile != "" {
				_, statErr := os.Stat(tempFile)
				assert.True(t, os.IsNotExist(statErr), "OpenArchive(.db.zst) must clean up temp file on Close")
			}
		})
	}
}

func seedDeterministicArchiveParityFixture(t *testing.T, ctx context.Context, store *Store, base time.Time) {
	t.Helper()

	const (
		projectID = "1"
		trace1    = "11111111111111111111111111111111"
		trace2    = "22222222222222222222222222222222"
	)

	var metrics []model.MetricSample
	for sec := range 180 {
		ts := base.Add(time.Duration(sec) * time.Second)
		serverID := "node-1"
		region := "eu"
		if sec%2 == 1 {
			serverID = "node-2"
			region = "us"
		}
		metrics = append(metrics,
			model.MetricSample{
				Timestamp:   ts,
				ProjectID:   projectID,
				Name:        "game.tick.duration_ms",
				Type:        model.MetricTypeDistribution,
				Value:       12.5 + float64(sec%25),
				Unit:        "millisecond",
				Service:     "gameserver",
				ServerID:    serverID,
				Environment: "production",
				Release:     "v1.5.0",
				Attributes:  map[string]any{"region": region},
			},
			model.MetricSample{
				Timestamp:   ts,
				ProjectID:   projectID,
				Name:        "game.orders.total",
				Type:        model.MetricTypeCounter,
				Value:       2,
				Service:     "gameserver",
				ServerID:    serverID,
				Environment: "production",
				Attributes:  map[string]any{"region": region},
			},
		)
	}
	metrics = append(metrics, model.MetricSample{
		Timestamp:   base.Add(30 * time.Second),
		ProjectID:   projectID,
		Name:        "game.players",
		Type:        model.MetricTypeGauge,
		Value:       128,
		Unit:        "item",
		Service:     "gameserver",
		ServerID:    "node-1",
		Environment: "production",
	})

	tiedTS := base.Add(time.Minute + 123456789*time.Nanosecond)
	logs := []model.LogRecord{
		{
			Timestamp:   base.Add(10 * time.Second),
			ProjectID:   projectID,
			Level:       "info",
			Severity:    9,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "production",
			Release:     "v1.5.0",
			TraceID:     trace1,
			SpanID:      "aaaa000000000001",
			Body:        "startup warmup complete",
			Attributes:  map[string]any{"keep": "yes", "region": "eu", "shard": 1},
		},
		{
			Timestamp:   tiedTS,
			ProjectID:   projectID,
			Level:       "warn",
			Severity:    13,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "production",
			Release:     "v1.5.0",
			TraceID:     trace1,
			SpanID:      "aaaa000000000002",
			Body:        "watchdog lag warning alpha",
			Attributes:  map[string]any{"keep": "yes", "region": "eu", "shard": 2},
		},
		{
			Timestamp:   tiedTS,
			ProjectID:   projectID,
			Level:       "warn",
			Severity:    13,
			Service:     "gameserver",
			ServerID:    "node-2",
			Environment: "production",
			Release:     "v1.5.0",
			TraceID:     trace2,
			SpanID:      "bbbb000000000001",
			Body:        "watchdog lag warning beta",
			Attributes:  map[string]any{"keep": "no", "region": "us", "shard": 3},
		},
		{
			Timestamp:   tiedTS,
			ProjectID:   projectID,
			Level:       "error",
			Severity:    17,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "production",
			Release:     "v1.5.0",
			TraceID:     trace1,
			SpanID:      "aaaa000000000002",
			Body:        "watchdog threshold exceeded gamma",
			Attributes:  map[string]any{"keep": "yes", "region": "eu", "shard": 4},
		},
		{
			Timestamp:   base.Add(2 * time.Minute),
			ProjectID:   projectID,
			Level:       "info",
			Severity:    9,
			Service:     "billing",
			ServerID:    "node-2",
			Environment: "staging",
			Release:     "v1.5.1",
			Body:        "billing reconciliation finished",
			Attributes:  map[string]any{"keep": "no", "region": "us"},
		},
		{
			Timestamp:   base.Add(2*time.Minute + 30*time.Second),
			ProjectID:   projectID,
			Level:       "error",
			Severity:    17,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "production",
			Release:     "v1.5.0",
			TraceID:     trace2,
			SpanID:      "bbbb000000000001",
			Body:        "shard write conflict detected",
			Attributes:  map[string]any{"keep": "yes", "region": "eu"},
		},
	}

	events := []model.EventRecord{
		{
			EventID:        "evt-parity-01",
			GroupID:        "grp-parity-01",
			Timestamp:      base.Add(time.Minute + 5*time.Second),
			ProjectID:      projectID,
			Level:          "error",
			Service:        "gameserver",
			ServerID:       "node-1",
			Environment:    "production",
			Release:        "v1.5.0",
			Title:          "RuntimeError: physics broadphase overflow",
			Culprit:        "physics.Step",
			ExceptionType:  "RuntimeError",
			ExceptionValue: "physics broadphase overflow",
			TraceID:        trace1,
			Tags:           map[string]string{"region": "eu", "shard": "4"},
			RawPayload:     json.RawMessage(`{"event_id":"evt-parity-01","message":"physics broadphase overflow"}`),
		},
		{
			EventID:        "evt-parity-02",
			GroupID:        "grp-parity-02",
			Timestamp:      base.Add(2*time.Minute + 15*time.Second),
			ProjectID:      projectID,
			Level:          "error",
			Service:        "gameserver",
			ServerID:       "node-2",
			Environment:    "production",
			Release:        "v1.5.0",
			Title:          "TimeoutError: lock acquisition timed out",
			Culprit:        "world.Save",
			ExceptionType:  "TimeoutError",
			ExceptionValue: "lock acquisition timed out",
			TraceID:        trace2,
			Tags:           map[string]string{"region": "us"},
			RawPayload:     json.RawMessage(`{"event_id":"evt-parity-02","message":"lock acquisition timed out"}`),
		},
	}

	attachments := []model.AttachmentInput{
		{
			EventID:        "evt-parity-01",
			ProjectID:      projectID,
			Timestamp:      base.Add(time.Minute + 5*time.Second),
			Filename:       "telemetry.json",
			ContentType:    "application/json",
			AttachmentType: "event.attachment",
			Data:           []byte(`{"tick":9001,"players":128}`),
		},
	}

	feedback := []model.FeedbackRecord{
		{
			ID:                "fb-parity-01",
			AssociatedEventID: "evt-parity-01",
			ProjectID:         projectID,
			Timestamp:         base.Add(time.Minute + 10*time.Second),
			Name:              "Kael",
			Message:           "stuck behind town fountain after broadphase hitch",
			Release:           "v1.5.0",
			Environment:       "production",
			Payload:           json.RawMessage(`{"scene":"town_square"}`),
		},
		{
			ID:          "fb-parity-02",
			ProjectID:   projectID,
			Timestamp:   base.Add(2*time.Minute + 40*time.Second),
			Name:        "Mira",
			Message:     "audio crackled near fountain plaza",
			Release:     "v1.5.0",
			Environment: "production",
			Payload:     json.RawMessage(`{"scene":"plaza"}`),
		},
	}

	transactions := []model.TransactionRecord{
		{
			EventID:     "tx-parity-01",
			TraceID:     trace1,
			SpanID:      "aaaa000000000001",
			Timestamp:   base.Add(time.Minute),
			ProjectID:   projectID,
			Name:        "world.tick",
			Op:          "game.tick",
			Status:      "ok",
			DurationMs:  42.5,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "production",
			Release:     "v1.5.0",
			SpanCount:   2,
			Tags:        map[string]string{"region": "eu"},
			RawPayload:  json.RawMessage(`{"transaction":"world.tick","spans":[{"span_id":"aaaa000000000002","parent_span_id":"aaaa000000000001","op":"ecs.physics"}]}`),
		},
		{
			EventID:     "tx-parity-02",
			TraceID:     trace1,
			SpanID:      "aaaa000000000002",
			Timestamp:   base.Add(time.Minute + 2*time.Second),
			ProjectID:   projectID,
			Name:        "ecs.physics",
			Op:          "game.physics",
			Status:      "internal_error",
			DurationMs:  19.25,
			Service:     "physics",
			ServerID:    "node-1",
			Environment: "production",
			Release:     "v1.5.0",
			SpanCount:   1,
			Tags:        map[string]string{"region": "eu"},
			RawPayload:  json.RawMessage(`{"transaction":"ecs.physics","spans":[]}`),
		},
		{
			EventID:     "tx-parity-03",
			TraceID:     trace2,
			SpanID:      "bbbb000000000001",
			Timestamp:   base.Add(2 * time.Minute),
			ProjectID:   projectID,
			Name:        "world.save",
			Op:          "game.save",
			Status:      "ok",
			DurationMs:  11.5,
			Service:     "gameserver",
			ServerID:    "node-2",
			Environment: "production",
			Release:     "v1.5.0",
			SpanCount:   1,
			Tags:        map[string]string{"region": "us"},
			RawPayload:  json.RawMessage(`{"transaction":"world.save","spans":[]}`),
		},
	}

	sessions := []model.SessionUpdate{
		{ProjectID: projectID, Timestamp: base.Add(10 * time.Second), Release: "v1.5.0", Environment: "production", Status: "ok"},
		{ProjectID: projectID, Timestamp: base.Add(20 * time.Second), Release: "v1.5.0", Environment: "production", Status: "ok"},
		{ProjectID: projectID, Timestamp: base.Add(30 * time.Second), Release: "v1.5.0", Environment: "production", Status: "errored"},
		{ProjectID: projectID, Timestamp: base.Add(40 * time.Second), Release: "v1.5.0", Environment: "production", Status: "crashed"},
		{ProjectID: projectID, Timestamp: base.Add(50 * time.Second), Release: "v1.5.1", Environment: "staging", Status: "ok"},
	}

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID:    projectID,
		Metrics:      metrics,
		Logs:         logs,
		Events:       events,
		Attachments:  attachments,
		Feedback:     feedback,
		Transactions: transactions,
		Sessions:     sessions,
	}))
	require.NoError(t, store.Flush(ctx))
}

func captureArchiveParitySnapshot(t *testing.T, ctx context.Context, store *Store, base time.Time) archiveParitySnapshot {
	t.Helper()

	fromShort := base.Add(-time.Minute)
	toShort := base.Add(10 * time.Minute)
	fromLong := base.Add(-2 * time.Hour)
	toLong := base.Add(6 * time.Hour)

	metricNames, err := store.ListMetricNames(ctx, "1")
	require.NoError(t, err)

	metricsShort, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "game.tick.duration_ms",
		From:         fromShort,
		To:           toShort,
		Step:         10 * time.Second,
		Aggregations: []string{"avg", "min", "max", "count", "p50", "p95", "p99"},
	})
	require.NoError(t, err)

	metricsRollup1m, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "game.tick.duration_ms",
		From:         fromLong,
		To:           toLong,
		Step:         time.Minute,
		Aggregations: []string{"avg", "min", "max", "count", "p95", "p99"},
	})
	require.NoError(t, err)

	metricsGrouped, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "game.orders.total",
		From:         fromLong,
		To:           toLong,
		Step:         time.Minute,
		Aggregations: []string{"sum", "count"},
		Where:        map[string]string{"service": "gameserver"},
		GroupBy:      []string{"server_id", "region"},
		Top:          5,
	})
	require.NoError(t, err)

	distShort, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "game.tick.duration_ms",
		From:    fromShort,
		To:      toShort,
		Where:   map[string]string{"service": "gameserver"},
		GroupBy: []string{"server_id"},
		Top:     5,
	})
	require.NoError(t, err)

	distRollup1m, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "game.tick.duration_ms",
		From:    fromLong,
		To:      toLong,
		GroupBy: []string{"region"},
	})
	require.NoError(t, err)

	logsUnfiltered, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    fromShort,
		To:      toShort,
		Limit:   50,
	})
	require.NoError(t, err)

	logsSearch, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    fromShort,
		To:      toShort,
		Search:  "watchdog",
		Limit:   50,
	})
	require.NoError(t, err)

	logsPredicates, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    fromShort,
		To:      toShort,
		Predicates: []model.LogPredicate{
			{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "game*"},
			{Field: "attr.keep", Operator: model.LogPredicateOperatorMatch, Value: "yes"},
		},
		Limit: 50,
	})
	require.NoError(t, err)

	logsPaged1 := collectLogPages(t, ctx, store, model.LogQuery{
		Project: "1",
		From:    fromShort,
		To:      toShort,
		Limit:   1,
	})
	logsPaged2 := collectLogPages(t, ctx, store, model.LogQuery{
		Project: "1",
		From:    fromShort,
		To:      toShort,
		Limit:   2,
	})

	logCounts, err := store.QueryLogCounts(ctx, model.LogCountQuery{
		Project: "1",
		From:    fromShort,
		To:      toShort,
		Step:    time.Minute,
		Levels:  []string{"warn", "error"},
		Where:   map[string]string{"service": "gameserver"},
	})
	require.NoError(t, err)

	logFacets, err := store.QueryLogFacets(ctx, model.LogFacetQuery{
		Project:    "1",
		From:       fromShort,
		To:         toShort,
		FieldLimit: 16,
		ValueLimit: 10,
	})
	require.NoError(t, err)

	ev, err := store.GetEvent(ctx, "evt-parity-01")
	require.NoError(t, err)

	fb, err := store.QueryFeedback(ctx, model.FeedbackQuery{
		Project: "1",
		From:    fromShort,
		To:      toShort,
		Search:  "fountain",
		Limit:   10,
	})
	require.NoError(t, err)

	fbByEvent, err := store.QueryFeedbackByEventIDs(ctx, "1", []string{"evt-parity-01"}, 10)
	require.NoError(t, err)

	txs, err := store.QueryTransactions(ctx, model.TransactionQuery{
		Project: "1",
		From:    fromShort,
		To:      toShort,
		Limit:   10,
	})
	require.NoError(t, err)

	traceSummaries, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
		Project: "1",
		From:    fromShort,
		To:      toShort,
		Limit:   10,
	})
	require.NoError(t, err)

	traceSummariesPaged := collectTracePages(t, ctx, store, model.TraceSummaryQuery{
		Project: "1",
		From:    fromShort,
		To:      toShort,
		Limit:   1,
	})

	traceFacets, err := store.QueryTraceFacets(ctx, model.TraceFacetQuery{
		Project:    "1",
		From:       fromShort,
		To:         toShort,
		FieldLimit: 16,
		ValueLimit: 10,
	})
	require.NoError(t, err)

	traceBundle, err := store.GetTrace(ctx, "11111111111111111111111111111111")
	require.NoError(t, err)

	sessions, err := store.QuerySessions(ctx, model.SessionQuery{
		Project: "1",
		From:    fromShort,
		To:      toShort,
	})
	require.NoError(t, err)

	return archiveParitySnapshot{
		MetricNames:         metricNames,
		MetricsShort:        metricsShort,
		MetricsRollup1m:     metricsRollup1m,
		MetricsGrouped:      metricsGrouped,
		DistShort:           distShort,
		DistRollup1m:        distRollup1m,
		LogsUnfiltered:      logsUnfiltered,
		LogsSearch:          logsSearch,
		LogsPredicates:      logsPredicates,
		LogsPagedLimit1:     logsPaged1,
		LogsPagedLimit2:     logsPaged2,
		LogCounts:           logCounts,
		LogFacets:           logFacets,
		Event:               ev,
		Feedback:            fb,
		FeedbackByEvent:     fbByEvent,
		Transactions:        txs,
		TraceSummaries:      traceSummaries,
		TraceSummariesPaged: traceSummariesPaged,
		TraceFacets:         traceFacets,
		TraceBundle:         traceBundle,
		Sessions:            sessions,
	}
}

func collectLogPages(t *testing.T, ctx context.Context, store *Store, base model.LogQuery) []model.LogPage {
	t.Helper()
	var pages []model.LogPage
	query := base
	for range 32 {
		page, err := store.QueryLogs(ctx, query)
		require.NoError(t, err)
		pages = append(pages, *page)
		if !page.HasMore || page.NextCursor == "" {
			return pages
		}
		query.Cursor = page.NextCursor
	}
	t.Fatalf("log pagination did not terminate within 32 pages")
	return nil
}

func collectTracePages(t *testing.T, ctx context.Context, store *Store, base model.TraceSummaryQuery) []model.TracePage {
	t.Helper()
	var pages []model.TracePage
	query := base
	for range 16 {
		page, err := store.QueryTraceSummaries(ctx, query)
		require.NoError(t, err)
		pages = append(pages, *page)
		if !page.HasMore || page.NextCursor == "" {
			return pages
		}
		query.Cursor = page.NextCursor
	}
	t.Fatalf("trace pagination did not terminate within 16 pages")
	return nil
}

func assertArchiveParityEqual(t *testing.T, want, got archiveParitySnapshot) {
	t.Helper()
	assert.Equal(t, want.MetricNames, got.MetricNames, "ListMetricNames parity")
	assert.Equal(t, want.MetricsShort, got.MetricsShort, "QueryMetrics (10s window) parity")
	assert.Equal(t, want.MetricsRollup1m, got.MetricsRollup1m, "QueryMetrics (1m rollup window) parity")
	assert.Equal(t, want.MetricsGrouped, got.MetricsGrouped, "QueryMetrics (grouped) parity")
	assert.Equal(t, want.DistShort, got.DistShort, "QueryMetricDistribution (10s window) parity")
	assert.Equal(t, want.DistRollup1m, got.DistRollup1m, "QueryMetricDistribution (1m rollup window) parity")
	assert.Equal(t, want.LogsUnfiltered, got.LogsUnfiltered, "QueryLogs (unfiltered) parity")
	assert.Equal(t, want.LogsSearch, got.LogsSearch, "QueryLogs (FTS5 search) parity")
	assert.Equal(t, want.LogsPredicates, got.LogsPredicates, "QueryLogs (predicates) parity")
	assert.Equal(t, want.LogsPagedLimit1, got.LogsPagedLimit1, "QueryLogs (paginated limit=1) parity")
	assert.Equal(t, want.LogsPagedLimit2, got.LogsPagedLimit2, "QueryLogs (paginated limit=2) parity")
	assert.Equal(t, want.LogCounts, got.LogCounts, "QueryLogCounts parity")
	assert.Equal(t, want.LogFacets, got.LogFacets, "QueryLogFacets parity")
	assert.Equal(t, want.Event, got.Event, "GetEvent parity")
	assert.Equal(t, want.Feedback, got.Feedback, "QueryFeedback parity")
	assert.Equal(t, want.FeedbackByEvent, got.FeedbackByEvent, "QueryFeedbackByEventIDs parity")
	assert.Equal(t, want.Transactions, got.Transactions, "QueryTransactions parity")
	assert.Equal(t, want.TraceSummaries, got.TraceSummaries, "QueryTraceSummaries parity")
	assert.Equal(t, want.TraceSummariesPaged, got.TraceSummariesPaged, "QueryTraceSummaries (paginated) parity")
	assert.Equal(t, want.TraceFacets, got.TraceFacets, "QueryTraceFacets parity")
	assert.Equal(t, want.TraceBundle, got.TraceBundle, "GetTrace parity")
	assert.Equal(t, want.Sessions, got.Sessions, "QuerySessions parity")
}

func TestSealedCoarseLiveVsRestoredArchiveQueryParity(t *testing.T) {
	ctx := context.Background()

	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
	)
	mockS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			objects[r.URL.Path] = body
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[r.URL.Path]
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer mockS3.Close()

	s3Archiver, err := archive.NewS3Archiver(config.ArchiveConfig{
		Enabled:   true,
		Endpoint:  mockS3.URL,
		Region:    "us-ord-1",
		Bucket:    "observe-coarse-parity",
		Prefix:    "prod",
		AccessKey: "ak",
		SecretKey: "sk",
	})
	require.NoError(t, err)

	// Configure a short daily retention (7d) and long coarse retention so that
	// once maintenance runs in January 2027, November 2026 daily partitions are
	// pruned and live queries for November 2026 route strictly through the
	// sealed coarse rollups.
	day1 := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 11, 18, 14, 0, 0, 0, time.UTC)
	clock := newMutableTestClock(day1.Add(time.Hour))
	liveStore := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 7
		cfg.Archive.RequireBeforeDelete = true
	}, WithClock(clock.Now))

	seedDeterministicArchiveParityFixture(t, ctx, liveStore, day1)
	clock.Set(day2.Add(time.Hour))
	seedDeterministicArchiveParityFixture(t, ctx, liveStore, day2)

	// Run maintenance on 2027-01-05: seals & uploads daily partitions, prunes
	// daily partitions, seals & uploads both 1h/2026-11 and 1d/2026 coarse
	// rollups under rollups/1h/ and rollups/1d/.
	maintNow := time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)
	clock.Set(maintNow)
	require.NoError(t, liveStore.RunMaintenance(ctx, maintNow, s3Archiver))

	mu.Lock()
	_, has1hObj := objects["/observe-coarse-parity/prod/rollups/1h/2026-11.db.zst"]
	_, has1dObj := objects["/observe-coarse-parity/prod/rollups/1d/2026.db.zst"]
	mu.Unlock()
	require.True(t, has1hObj, "sealed 1h/2026-11 coarse rollup must be uploaded")
	require.True(t, has1dObj, "sealed 1d/2026 coarse rollup must be uploaded")

	fromMonth := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	toMonth := time.Date(2026, 11, 30, 23, 59, 59, 0, time.UTC)

	live1hNames, err := liveStore.ListMetricNames(ctx, "1")
	require.NoError(t, err)
	live1hMetrics, err := liveStore.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "game.tick.duration_ms",
		From:         fromMonth,
		To:           toMonth,
		Step:         time.Hour,
		Aggregations: []string{"avg", "min", "max", "count", "p50", "p95", "p99"},
	})
	require.NoError(t, err)
	require.Equal(t, time.Hour, live1hMetrics.Resolution)
	require.NotEmpty(t, live1hMetrics.Series)

	live1hGrouped, err := liveStore.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "game.orders.total",
		From:         fromMonth,
		To:           toMonth,
		Step:         time.Hour,
		Aggregations: []string{"sum", "count"},
		Where:        map[string]string{"service": "gameserver"},
		GroupBy:      []string{"server_id", "region"},
		Top:          5,
	})
	require.NoError(t, err)
	require.Equal(t, time.Hour, live1hGrouped.Resolution)

	live1hDist, err := liveStore.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "game.tick.duration_ms",
		From:    fromMonth,
		To:      toMonth,
		GroupBy: []string{"region"},
	})
	require.NoError(t, err)
	require.Equal(t, time.Hour, live1hDist.Resolution)

	// Download uploaded coarse 1h .db.zst and .db from S3 and assert exact parity.
	restoreDir := t.TempDir()
	restored1hZst := filepath.Join(restoreDir, "rollups-1h-2026-11.db.zst")
	restored1hDB := filepath.Join(restoreDir, "2026-11.db")
	require.NoError(t, s3Archiver.DownloadRollup(ctx, "1h", "2026-11", restored1hZst))
	require.NoError(t, s3Archiver.DownloadRollup(ctx, "1h", "2026-11", restored1hDB))

	for _, tc := range []struct {
		name string
		path string
	}{
		{name: "coarse_1h_zst", path: restored1hZst},
		{name: "coarse_1h_db", path: restored1hDB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archStore, openErr := OpenArchive(tc.path)
			require.NoError(t, openErr)
			defer func() { _ = archStore.Close() }()

			res, isCoarse := archStore.ArchiveResolution()
			require.True(t, isCoarse)
			assert.Equal(t, "1h", res.Name)
			assert.Equal(t, "2026-11", archStore.ArchiveDay())

			gotNames, err := archStore.ListMetricNames(ctx, "1")
			require.NoError(t, err)
			assert.Equal(t, live1hNames, gotNames)

			gotMetrics, err := archStore.QueryMetrics(ctx, model.MetricQuery{
				Project:      "1",
				Name:         "game.tick.duration_ms",
				From:         fromMonth,
				To:           toMonth,
				Step:         time.Hour,
				Aggregations: []string{"avg", "min", "max", "count", "p50", "p95", "p99"},
			})
			require.NoError(t, err)
			assert.Equal(t, live1hMetrics, gotMetrics)

			gotGrouped, err := archStore.QueryMetrics(ctx, model.MetricQuery{
				Project:      "1",
				Name:         "game.orders.total",
				From:         fromMonth,
				To:           toMonth,
				Step:         time.Hour,
				Aggregations: []string{"sum", "count"},
				Where:        map[string]string{"service": "gameserver"},
				GroupBy:      []string{"server_id", "region"},
				Top:          5,
			})
			require.NoError(t, err)
			assert.Equal(t, live1hGrouped, gotGrouped)

			gotDist, err := archStore.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
				Project: "1",
				Name:    "game.tick.duration_ms",
				From:    fromMonth,
				To:      toMonth,
				GroupBy: []string{"region"},
			})
			require.NoError(t, err)
			assert.Equal(t, live1hDist, gotDist)
		})
	}
}
