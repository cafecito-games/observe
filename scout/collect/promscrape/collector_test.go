// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package promscrape

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/collect/delta"
)

func servePromText(t *testing.T, bodyProvider func() string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(bodyProvider()))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestGoldenPostgresExporter(t *testing.T) {
	fixture1, err := os.ReadFile(filepath.Join("testdata", "postgres_exporter.prom"))
	require.NoError(t, err)

	// Second scrape advances counters monotonically while gauges change.
	fixture2 := strings.ReplaceAll(string(fixture1), "104200", "104250")
	fixture2 = strings.ReplaceAll(fixture2, "510", "525")
	fixture2 = strings.ReplaceAll(fixture2, "987654", "987754")

	var scrapeNum atomic.Int32
	srv := servePromText(t, func() string {
		if scrapeNum.Add(1) == 1 {
			return string(fixture1)
		}
		return fixture2
	})

	tracker := delta.New()
	collector, err := New(Config{
		Name: "postgres",
		URL:  srv.URL,
		Allow: []string{
			"pg_up",
			"pg_stat_database_numbackends",
			"pg_stat_database_xact_commit",
			"pg_stat_database_blks_hit",
			"pg_database_size_bytes",
			"pg_stat_activity_count",
		},
		KeepLabels: []string{"datname", "state"},
		Tracker:    tracker,
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()

	// Scrape 1: gauges publish; counters seed tracker and publish nothing.
	require.NoError(t, collector.Collect(context.Background(), sink))
	require.NoError(t, sink.ValidateNoReservedAttributes())

	// Excluded metrics must never appear and must never create tracker keys.
	assert.Empty(t, sink.ByName("pg_stat_statements_calls"))
	assert.Empty(t, sink.ByName("go_goroutines"))
	assert.Empty(t, sink.ByName("pg_stat_database_xact_rollback"))

	// Only 3 counter series are in Allow: xact_commit(app_prod), xact_commit(postgres), blks_hit(app_prod).
	assert.Equal(t, 3, tracker.Len())

	pgUp, ok := sink.Find("pg_up", nil)
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindGauge, pgUp.Kind)
	assert.Equal(t, 1.0, pgUp.Value)

	// Labels outside keep_labels (datid, server) must be dropped.
	backendsApp, ok := sink.Find("pg_stat_database_numbackends", map[string]string{"datname": "app_prod"})
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindGauge, backendsApp.Kind)
	assert.Equal(t, 14.0, backendsApp.Value)

	activityActive, ok := sink.Find("pg_stat_activity_count", map[string]string{"datname": "app_prod", "state": "active"})
	require.True(t, ok)
	assert.Equal(t, 5.0, activityActive.Value)

	assert.Empty(t, sink.ByName("pg_stat_database_xact_commit"))

	// Scrape 2: counters now emit exact deltas.
	sink.Reset()
	require.NoError(t, collector.Collect(context.Background(), sink))
	require.NoError(t, sink.ValidateNoReservedAttributes())

	commitApp, ok := sink.Find("pg_stat_database_xact_commit", map[string]string{"datname": "app_prod"})
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, commitApp.Kind)
	assert.Equal(t, int64(50), commitApp.Delta)

	commitPG, ok := sink.Find("pg_stat_database_xact_commit", map[string]string{"datname": "postgres"})
	require.True(t, ok)
	assert.Equal(t, int64(15), commitPG.Delta)

	blksHit, ok := sink.Find("pg_stat_database_blks_hit", map[string]string{"datname": "app_prod"})
	require.True(t, ok)
	assert.Equal(t, int64(100), blksHit.Delta)

	// Verify no excluded labels ever leaked into any sample.
	for _, sample := range sink.Samples() {
		_, hasDatid := sample.Attributes["datid"]
		_, hasServer := sample.Attributes["server"]
		assert.False(t, hasDatid, "datid should have been dropped on %s", sample.Name)
		assert.False(t, hasServer, "server should have been dropped on %s", sample.Name)
	}
}

func TestGoldenNodeExporterHistogramSummaryAndUntyped(t *testing.T) {
	fixture1, err := os.ReadFile(filepath.Join("testdata", "node_exporter.prom"))
	require.NoError(t, err)

	fixture2 := strings.ReplaceAll(string(fixture1), "500000", "501200")
	fixture2 = strings.ReplaceAll(fixture2, "12000", "12300")
	fixture2 = strings.ReplaceAll(fixture2, "0.08", "2.08")
	fixture2 = strings.ReplaceAll(fixture2, "node_scrape_collector_duration_seconds_count{collector=\"cpu\"} 12", "node_scrape_collector_duration_seconds_count{collector=\"cpu\"} 17")
	fixture2 = strings.ReplaceAll(fixture2, "15.25", "18.25")
	fixture2 = strings.ReplaceAll(fixture2, "go_gc_duration_seconds_count 100", "go_gc_duration_seconds_count 104")

	var scrapeNum atomic.Int32
	srv := servePromText(t, func() string {
		if scrapeNum.Add(1) == 1 {
			return string(fixture1)
		}
		return fixture2
	})

	collector, err := New(Config{
		Name: "node",
		URL:  srv.URL,
		Allow: []string{
			"node_load1",
			"node_memory_MemAvailable_bytes",
			"node_network_receive_bytes_total",
			"node_scrape_collector_duration_seconds", // family allow covers _sum and _count, ignores _bucket
			"go_gc_duration_seconds_sum",             // explicit _sum allow
			"go_gc_duration_seconds_count",           // explicit _count allow
			"node_untyped_custom",
		},
		KeepLabels: []string{"device", "collector"},
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()
	require.NoError(t, collector.Collect(context.Background(), sink))
	sink.Reset()
	require.NoError(t, collector.Collect(context.Background(), sink))
	require.NoError(t, sink.ValidateNoReservedAttributes())

	// Buckets, quantiles, and excluded metrics must never publish.
	assert.Empty(t, sink.ByName("node_scrape_collector_duration_seconds_bucket"))
	assert.Empty(t, sink.ByName("go_gc_duration_seconds"))
	assert.Empty(t, sink.ByName("node_excluded_metric"))

	// Untyped publishes as gauge.
	untyped, ok := sink.Find("node_untyped_custom", map[string]string{"device": "eth0"})
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindGauge, untyped.Kind)
	assert.Equal(t, 7.0, untyped.Value)

	// Histogram _sum and _count publish as counters with deltas.
	histSum, ok := sink.Find("node_scrape_collector_duration_seconds_sum", map[string]string{"collector": "cpu"})
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, histSum.Kind)
	assert.Equal(t, int64(2), histSum.Delta)

	histCount, ok := sink.Find("node_scrape_collector_duration_seconds_count", map[string]string{"collector": "cpu"})
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, histCount.Kind)
	assert.Equal(t, int64(5), histCount.Delta)

	// Summary _sum and _count publish as counters with deltas.
	sumSum, ok := sink.Find("go_gc_duration_seconds_sum", nil)
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, sumSum.Kind)
	assert.Equal(t, int64(3), sumSum.Delta)

	sumCount, ok := sink.Find("go_gc_duration_seconds_count", nil)
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, sumCount.Kind)
	assert.Equal(t, int64(4), sumCount.Delta)

	// Regular counter deltas.
	rxEth0, ok := sink.Find("node_network_receive_bytes_total", map[string]string{"device": "eth0"})
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, rxEth0.Kind)
	assert.Equal(t, int64(1200), rxEth0.Delta)
}

func TestKeepLabelsAbsentDropsAllLabels(t *testing.T) {
	srv := servePromText(t, func() string {
		return "# TYPE pg_up gauge\npg_up{datname=\"app\",instance=\"box1\"} 1\n"
	})

	collector, err := New(Config{
		Name:  "postgres",
		URL:   srv.URL,
		Allow: []string{"pg_up"},
		// KeepLabels intentionally omitted.
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()
	require.NoError(t, collector.Collect(context.Background(), sink))

	sample, ok := sink.Find("pg_up", nil)
	require.True(t, ok)
	assert.Empty(t, sample.Attributes)
}

func TestNaNInfAndDuplicateLabelSets(t *testing.T) {
	body := "" +
		"# TYPE m_gauge gauge\n" +
		"m_gauge{a=\"1\",drop=\"x\"} 10\n" +
		"m_gauge{a=\"1\",drop=\"y\"} 99\n" + // duplicate after dropping "drop" label -> keep first (10), count malformed
		"m_nan NaN\n" +
		"m_pos_inf +Inf\n" +
		"m_neg_inf -Inf\n" +
		"bad malformed line\n"

	srv := servePromText(t, func() string { return body })

	collector, err := New(Config{
		Name:       "svc",
		URL:        srv.URL,
		Allow:      []string{"m_gauge", "m_nan", "m_pos_inf", "m_neg_inf"},
		KeepLabels: []string{"a"},
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()
	require.NoError(t, collector.Collect(context.Background(), sink))

	require.Equal(t, 1, sink.Len())
	sample, ok := sink.Find("m_gauge", map[string]string{"a": "1"})
	require.True(t, ok)
	assert.Equal(t, 10.0, sample.Value, "duplicate label set must publish first value, never sum")

	assert.Empty(t, sink.ByName("m_nan"))
	assert.Empty(t, sink.ByName("m_pos_inf"))
	assert.Empty(t, sink.ByName("m_neg_inf"))

	stats := collector.Stats()
	assert.Equal(t, int64(2), stats.MalformedLines, "1 malformed line + 1 duplicate label set")
	assert.Equal(t, int64(2), stats.InfSamples)
	assert.Equal(t, int64(1), stats.NaNSamples)
	assert.Zero(t, stats.ScrapeErrors)
}

func TestExporterRestartResetAndRecoveryAfterDowntime(t *testing.T) {
	var stage atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch stage.Load() {
		case 1:
			w.Header().Set("Content-Type", "text/plain; version=0.0.4")
			_, _ = w.Write([]byte("# TYPE req_total counter\nreq_total 100\n"))
		case 2:
			w.Header().Set("Content-Type", "text/plain; version=0.0.4")
			_, _ = w.Write([]byte("# TYPE req_total counter\nreq_total 140\n"))
		case 3:
			// Target down (HTTP 500) for several intervals.
			w.WriteHeader(http.StatusInternalServerError)
		case 4:
			// Target recovered: counter continued monotonically from 140 -> 200.
			w.Header().Set("Content-Type", "text/plain; version=0.0.4")
			_, _ = w.Write([]byte("# TYPE req_total counter\nreq_total 200\n"))
		case 5:
			// Exporter restarted: counter reset to 5 (< 200).
			w.Header().Set("Content-Type", "text/plain; version=0.0.4")
			_, _ = w.Write([]byte("# TYPE req_total counter\nreq_total 5\n"))
		case 6:
			// Post-restart normal increase: 5 -> 20.
			w.Header().Set("Content-Type", "text/plain; version=0.0.4")
			_, _ = w.Write([]byte("# TYPE req_total counter\nreq_total 20\n"))
		}
	}))
	defer srv.Close()

	tracker := delta.New()
	collector, err := New(Config{
		Name:    "api",
		URL:     srv.URL,
		Allow:   []string{"req_total"},
		Tracker: tracker,
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()

	// Stage 1: initial seed -> nothing published.
	stage.Store(1)
	require.NoError(t, collector.Collect(context.Background(), sink))
	assert.Zero(t, sink.Len())

	// Stage 2: normal delta 140 - 100 = 40.
	stage.Store(2)
	require.NoError(t, collector.Collect(context.Background(), sink))
	s, ok := sink.Find("req_total", nil)
	require.True(t, ok)
	assert.Equal(t, int64(40), s.Delta)

	// Stage 3: target down for 3 consecutive scrapes -> errors, tracker untouched.
	stage.Store(3)
	sink.Reset()
	for range 3 {
		err := collector.Collect(context.Background(), sink)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrHTTPStatus)
	}
	assert.Zero(t, sink.Len())
	assert.Equal(t, int64(3), collector.Stats().ScrapeErrors)
	assert.Zero(t, tracker.Resets())

	// Stage 4: target recovers -> exact delta 200 - 140 = 60 (not a spike of 200).
	stage.Store(4)
	require.NoError(t, collector.Collect(context.Background(), sink))
	s, ok = sink.Find("req_total", nil)
	require.True(t, ok)
	assert.Equal(t, int64(60), s.Delta)
	assert.Zero(t, tracker.Resets())

	// Stage 5: exporter restarts (counter resets to 5) -> nothing published, Resets == 1.
	stage.Store(5)
	sink.Reset()
	require.NoError(t, collector.Collect(context.Background(), sink))
	assert.Zero(t, sink.Len())
	assert.Equal(t, uint64(1), tracker.Resets())

	// Stage 6: next scrape after reset -> exact delta 20 - 5 = 15.
	stage.Store(6)
	require.NoError(t, collector.Collect(context.Background(), sink))
	s, ok = sink.Find("req_total", nil)
	require.True(t, ok)
	assert.Equal(t, int64(15), s.Delta)
}

func TestFailureModesPublishNothingAndLeaveTrackerUntouched(t *testing.T) {
	// Server that hijacks and closes mid-body with mismatched Content-Length.
	hijackTruncated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", http.StatusInternalServerError)
			return
		}
		conn, buf, hijackErr := hj.Hijack()
		if hijackErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: text/plain; version=0.0.4\r\nContent-Length: 500\r\n\r\n# TYPE req_total counter\nreq_total 999\n")
		_ = buf.Flush()
	}))
	defer hijackTruncated.Close()

	slowServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(500 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("req_total 1\n"))
	}))
	defer slowServer.Close()

	statusServer := func(code int) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(code)
			_, _ = w.Write([]byte("req_total 1\n"))
		}))
		t.Cleanup(s.Close)
		return s
	}

	contentTypeServer := func(ct string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if ct != "" {
				w.Header().Set("Content-Type", ct)
			} else {
				w.Header()["Content-Type"] = nil
			}
			_, _ = w.Write([]byte("req_total 1\n"))
		}))
		t.Cleanup(s.Close)
		return s
	}

	errConnRefused := errors.New("connection refused")
	connRefusedClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(_ context.Context, network, _ string) (net.Conn, error) {
				return nil, &net.OpError{Op: "dial", Net: network, Err: errConnRefused}
			},
		},
	}

	dnsFailClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
				return nil, &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
			},
		},
	}

	var redirectTargetHits atomic.Int32
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirectTargetHits.Add(1)
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = w.Write([]byte("# TYPE req_total counter\nreq_total 999\n"))
	}))
	defer redirectTarget.Close()

	redirectingServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, redirectTarget.URL, http.StatusFound)
	}))
	defer redirectingServer.Close()

	cases := []struct {
		name         string
		url          string
		client       *http.Client
		timeout      time.Duration
		maxBodyBytes int64
		maxSamples   int
		wantErr      error
	}{
		{
			name:    "connection refused",
			url:     "http://127.0.0.1:1/metrics",
			client:  connRefusedClient,
			wantErr: errConnRefused,
		},
		{
			name:   "DNS failure",
			url:    "http://nonexistent.invalid/metrics",
			client: dnsFailClient,
		},
		{
			name:    "timeout",
			url:     slowServer.URL,
			timeout: 40 * time.Millisecond,
		},
		{
			name:    "HTTP 302 redirect rejected fail-closed",
			url:     redirectingServer.URL,
			wantErr: ErrHTTPStatus,
		},
		{
			name:    "HTTP 500",
			url:     statusServer(http.StatusInternalServerError).URL,
			wantErr: ErrHTTPStatus,
		},
		{
			name:    "HTTP 404",
			url:     statusServer(http.StatusNotFound).URL,
			wantErr: ErrHTTPStatus,
		},
		{
			name:    "Content-Type mismatch json",
			url:     contentTypeServer("application/json").URL,
			wantErr: ErrContentType,
		},
		{
			name:    "Content-Type missing",
			url:     contentTypeServer("").URL,
			wantErr: ErrContentType,
		},
		{
			name:    "HTTP truncated body via Content-Length mismatch",
			url:     hijackTruncated.URL,
			wantErr: ErrTruncatedBody,
		},
		{
			name:    "payload truncated mid-line",
			url:     servePromText(t, func() string { return "# TYPE req_total counter\nreq_total 10\nreq_total" }).URL,
			wantErr: ErrTruncatedBody,
		},
		{
			name:    "payload truncated mid-label",
			url:     servePromText(t, func() string { return "# TYPE req_total counter\nreq_total 10\nreq_total{k=\"val" }).URL,
			wantErr: ErrTruncatedBody,
		},
		{
			name:         "oversized body",
			url:          servePromText(t, func() string { return "# TYPE req_total counter\n" + strings.Repeat("req_total 1\n", 100) }).URL,
			maxBodyBytes: 64,
			wantErr:      ErrOversizedBody,
		},
		{
			name:    "wholly unparseable body",
			url:     servePromText(t, func() string { return "<html><body>error</body></html>\n" }).URL,
			wantErr: ErrUnparseableBody,
		},
		{
			name: "filtered sample count over cap",
			url: servePromText(t, func() string {
				return "# TYPE req_total counter\nreq_total{k=\"1\"} 1\nreq_total{k=\"2\"} 2\nreq_total{k=\"3\"} 3\n"
			}).URL,
			maxSamples: 2,
			wantErr:    ErrSampleCapExceeded,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tracker := delta.New()
			// Seed tracker with an unrelated key to verify Len stays unchanged.
			tracker.Delta("seed", 10)
			initialLen := tracker.Len()

			collector, err := New(Config{
				Name:         "test-target",
				URL:          tc.url,
				Allow:        []string{"req_total"},
				KeepLabels:   []string{"k"},
				Timeout:      tc.timeout,
				MaxBodyBytes: tc.maxBodyBytes,
				MaxSamples:   tc.maxSamples,
				Tracker:      tracker,
				HTTPClient:   tc.client,
			})
			require.NoError(t, err)

			sink := collect.NewRecordingSink()
			err = collector.Collect(context.Background(), sink)
			require.Error(t, err)
			if tc.wantErr != nil {
				assert.ErrorIs(t, err, tc.wantErr)
			}
			assert.Zero(t, sink.Len(), "failed scrape must publish nothing")
			assert.Equal(t, initialLen, tracker.Len(), "failed scrape must leave delta.Tracker untouched")
			assert.Equal(t, int64(1), collector.Stats().ScrapeErrors)
		})
	}

	assert.Zero(t, redirectTargetHits.Load(), "collector must never follow HTTP redirects")
}

func TestOverlappingSlowFetchSkipsInsteadOfConcurrentlyScraping(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var requests atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := requests.Add(1)
		if n == 1 {
			close(started)
			<-release
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = w.Write([]byte("# TYPE pg_up gauge\npg_up 1\n"))
	}))
	defer srv.Close()

	collector, err := New(Config{
		Name:  "slow-pg",
		URL:   srv.URL,
		Allow: []string{"pg_up"},
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()
	var wg sync.WaitGroup
	var firstErr error
	wg.Go(func() {
		firstErr = collector.Collect(context.Background(), sink)
	})

	<-started

	// Overlapping invocation while first is in flight must return nil immediately
	// without issuing a second HTTP request.
	secondErr := collector.Collect(context.Background(), sink)
	require.NoError(t, secondErr)
	assert.Equal(t, int64(1), collector.Stats().SkippedOverlaps)
	assert.Equal(t, int32(1), requests.Load())

	close(release)
	wg.Wait()
	require.NoError(t, firstErr)
	assert.Equal(t, 1, sink.Len())
}

func TestTargetIsolationAndTrackerKeySeparation(t *testing.T) {
	failingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failingSrv.Close()

	var targetAVal atomic.Int64
	targetAVal.Store(100)
	srvA := servePromText(t, func() string {
		return "# TYPE shared_counter counter\nshared_counter{env=\"a\"} " + strconv.FormatInt(targetAVal.Load(), 10) + "\n"
	})

	var targetBVal atomic.Int64
	targetBVal.Store(1000)
	srvB := servePromText(t, func() string {
		return "# TYPE shared_counter counter\nshared_counter{env=\"a\"} " + strconv.FormatInt(targetBVal.Load(), 10) + "\n"
	})

	sharedTracker := delta.New()

	colFail, err := New(Config{
		Name:       "failing",
		URL:        failingSrv.URL,
		Allow:      []string{"shared_counter"},
		KeepLabels: []string{"env"},
		Tracker:    sharedTracker,
	})
	require.NoError(t, err)

	colA, err := New(Config{
		Name:       "target-a",
		URL:        srvA.URL,
		Allow:      []string{"shared_counter"},
		KeepLabels: []string{"env"},
		Tracker:    sharedTracker,
	})
	require.NoError(t, err)

	colB, err := New(Config{
		Name:       "target-b",
		URL:        srvB.URL,
		Allow:      []string{"shared_counter"},
		KeepLabels: []string{"env"},
		Tracker:    sharedTracker,
	})
	require.NoError(t, err)

	sinkA := collect.NewRecordingSink()
	sinkB := collect.NewRecordingSink()

	// Failing target returns error; healthy targets seed independently without key collision.
	require.Error(t, colFail.Collect(context.Background(), sinkA))
	require.NoError(t, colA.Collect(context.Background(), sinkA))
	require.NoError(t, colB.Collect(context.Background(), sinkB))
	assert.Equal(t, 2, sharedTracker.Len(), "same metric+labels on two targets must produce distinct tracker keys")

	targetAVal.Store(125)
	targetBVal.Store(1070)

	require.NoError(t, colA.Collect(context.Background(), sinkA))
	require.NoError(t, colB.Collect(context.Background(), sinkB))

	sampleA, ok := sinkA.Find("shared_counter", map[string]string{"env": "a"})
	require.True(t, ok)
	assert.Equal(t, int64(25), sampleA.Delta)

	sampleB, ok := sinkB.Find("shared_counter", map[string]string{"env": "a"})
	require.True(t, ok)
	assert.Equal(t, int64(70), sampleB.Delta)
}

func TestStaleCounterSeriesEvictedAfterWindow(t *testing.T) {
	var body atomic.Value
	var fail atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = w.Write([]byte(body.Load().(string)))
	}))
	defer srv.Close()

	tracker := delta.New(delta.WithEvictAfterTicks(2))
	collector, err := New(Config{
		Name:       "jobs",
		URL:        srv.URL,
		Allow:      []string{"jobs_total"},
		KeepLabels: []string{"worker"},
		Tracker:    tracker,
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()

	// Scrape 1: both active and ephemeral workers appear.
	body.Store("# TYPE jobs_total counter\njobs_total{worker=\"active\"} 10\njobs_total{worker=\"ephemeral\"} 5\n")
	require.NoError(t, collector.Collect(context.Background(), sink))
	assert.Equal(t, 2, tracker.Len())

	// Failed scrapes must NOT advance the eviction clock.
	fail.Store(true)
	for range 5 {
		require.Error(t, collector.Collect(context.Background(), sink))
	}
	assert.Equal(t, 2, tracker.Len(), "failed scrapes must not evict tracked series")
	fail.Store(false)

	// Scrape 2 & 3: only active worker remains; ephemeral disappears and is evicted
	// after 2 consecutive missed successful scrapes.
	body.Store("# TYPE jobs_total counter\njobs_total{worker=\"active\"} 20\n")
	require.NoError(t, collector.Collect(context.Background(), sink))
	assert.Equal(t, 2, tracker.Len(), "ephemeral should still be retained within 2-tick window")

	body.Store("# TYPE jobs_total counter\njobs_total{worker=\"active\"} 35\n")
	require.NoError(t, collector.Collect(context.Background(), sink))
	assert.Equal(t, 1, tracker.Len(), "ephemeral should be evicted after exceeding 2-tick window")

	// Active worker continues producing exact deltas unaffected.
	activeSample, ok := sink.Find("jobs_total", map[string]string{"worker": "active"})
	require.True(t, ok)
	assert.Equal(t, int64(15), activeSample.Delta)
}

func TestDryRunDiscoveryAndFiltering(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "postgres_exporter.prom"))
	require.NoError(t, err)
	srv := servePromText(t, func() string { return string(fixture) })

	// Discovery mode (no --allow): returns all valid series.
	discovery, err := DryRun(context.Background(), DryRunOptions{URL: srv.URL})
	require.NoError(t, err)
	assert.Equal(t, srv.URL, discovery.URL)
	assert.Equal(t, discovery.TotalParsed, len(discovery.Series))
	assert.Zero(t, discovery.FilteredOut)

	// Filtered mode: reports exact kept series and filtered_out count.
	filtered, err := DryRun(context.Background(), DryRunOptions{
		URL:        srv.URL,
		Allow:      []string{"pg_up", "pg_database_size_bytes"},
		KeepLabels: []string{"datname"},
	})
	require.NoError(t, err)
	require.Len(t, filtered.Series, 2)
	assert.Equal(t, filtered.TotalParsed-2, filtered.FilteredOut)
	assert.Equal(t, "pg_up", filtered.Series[0].Name)
	assert.Equal(t, "pg_database_size_bytes", filtered.Series[1].Name)
	assert.Equal(t, map[string]string{"datname": "app_prod"}, filtered.Series[1].Attributes)
}

func TestNewValidationRejectsInvalidConfig(t *testing.T) {
	_, err := New(Config{Name: "", URL: "http://127.0.0.1:9187/metrics", Allow: []string{"pg_up"}})
	require.Error(t, err)

	_, err = New(Config{Name: "pg", URL: "ftp://127.0.0.1/metrics", Allow: []string{"pg_up"}})
	require.Error(t, err)

	_, err = New(Config{Name: "pg", URL: "http://127.0.0.1:9187/metrics"})
	require.Error(t, err)

	_, err = New(Config{Name: "pg", URL: "http://127.0.0.1:9187/metrics", Allow: []string{"*"}})
	require.Error(t, err)

	_, err = New(Config{Name: "pg", URL: "http://127.0.0.1:9187/metrics", Allow: []string{"pg_up"}, KeepLabels: []string{"*"}})
	require.Error(t, err)

	_, err = New(Config{Name: "pg", URL: "http://127.0.0.1:9187/metrics", Allow: []string{"pg_up"}, KeepLabels: []string{"service"}})
	require.Error(t, err)
}

// TestRegressionZeroThirdPartyRuntimeDependencies enforces that promscrape's
// runtime code depends strictly on the Go standard library and internal scout
// packages, adding zero third-party runtime dependencies.
func TestRegressionZeroThirdPartyRuntimeDependencies(t *testing.T) {
	entries, err := os.ReadDir(".")
	require.NoError(t, err)

	fset := token.NewFileSet()
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		require.NoError(t, parseErr)
		checked++

		for _, imp := range file.Imports {
			importPath, unquoteErr := strconv.Unquote(imp.Path.Value)
			require.NoError(t, unquoteErr)
			if strings.HasPrefix(importPath, "github.com/cafecito-games/observe/scout/") {
				continue
			}
			assert.False(t, strings.Contains(importPath, "."),
				"runtime file %s must not import third-party module %q", name, importPath)
		}
	}
	assert.GreaterOrEqual(t, checked, 2, "expected at least parser.go and collector.go")
}
