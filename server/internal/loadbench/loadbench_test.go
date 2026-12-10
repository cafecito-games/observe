// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package loadbench holds the repository's sustained concurrent load harness.
//
// It drives the real ingest and query HTTP servers against a real on-disk store
// so that throughput, query latency, and memory behaviour can be measured and
// profiled together. The harness is a long-running test and stays skipped
// unless OBSERVE_LOADBENCH=1 is set, so `task ci` is unaffected.
package loadbench

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/server"
	"github.com/cafecito-games/observe/server/internal/storage"
)

const (
	publicKey  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	queryToken = "loadbench-query-token"
	projectID  = "1"
)

// settings are the harness knobs, all overridable by environment variable so a
// baseline run and a comparison run are the same command.
type settings struct {
	duration           time.Duration
	writers            int
	queriers           int
	logsPerEnvelope    int
	metricsPerBatch    int
	servers            int
	routes             int
	burstEvery         time.Duration
	burstFor           time.Duration
	burstFactor        int
	templates          int
	maxDiskBytes       int64
	diskSampleInterval time.Duration
	profileDir         string
	outPath            string
}

func loadSettings() settings {
	return settings{
		duration:           envDuration("OBSERVE_LOADBENCH_DURATION", 150*time.Second),
		writers:            envInt("OBSERVE_LOADBENCH_WRITERS", 6),
		queriers:           envInt("OBSERVE_LOADBENCH_QUERIERS", 4),
		logsPerEnvelope:    envInt("OBSERVE_LOADBENCH_LOGS", 40),
		metricsPerBatch:    envInt("OBSERVE_LOADBENCH_METRICS", 40),
		servers:            envInt("OBSERVE_LOADBENCH_SERVERS", 24),
		routes:             envInt("OBSERVE_LOADBENCH_ROUTES", 8),
		burstEvery:         envDuration("OBSERVE_LOADBENCH_BURST_EVERY", 20*time.Second),
		burstFor:           envDuration("OBSERVE_LOADBENCH_BURST_FOR", 4*time.Second),
		burstFactor:        envInt("OBSERVE_LOADBENCH_BURST_FACTOR", 3),
		templates:          envInt("OBSERVE_LOADBENCH_TEMPLATES", 8),
		maxDiskBytes:       envInt64("OBSERVE_LOADBENCH_MAX_DISK_BYTES", 0),
		diskSampleInterval: envDuration("OBSERVE_LOADBENCH_DISK_SAMPLE_INTERVAL", 0),
		profileDir:         os.Getenv("OBSERVE_LOADBENCH_PROFILE_DIR"),
		outPath:            os.Getenv("OBSERVE_LOADBENCH_OUT"),
	}
}

func envInt(name string, fallback int) int {
	if raw := os.Getenv(name); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			return parsed
		}
	}
	return fallback
}

func envInt64(name string, fallback int64) int64 {
	if raw := os.Getenv(name); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return parsed
		}
	}
	return fallback
}

func envDuration(name string, fallback time.Duration) time.Duration {
	if raw := os.Getenv(name); raw != "" {
		if parsed, err := time.ParseDuration(raw); err == nil {
			return parsed
		}
	}
	return fallback
}

// TestLoadBench runs the sustained mixed read/write workload and prints a
// report. It is skipped unless OBSERVE_LOADBENCH=1.
func TestLoadBench(t *testing.T) {
	if os.Getenv("OBSERVE_LOADBENCH") != "1" {
		t.Skip("set OBSERVE_LOADBENCH=1 to run the sustained load benchmark")
	}

	opts := loadSettings()
	dataDir := os.Getenv("OBSERVE_LOADBENCH_DATA_DIR")
	if dataDir == "" {
		dataDir = t.TempDir()
	} else {
		require.NoError(t, os.MkdirAll(dataDir, 0o755))
	}

	cfg := writeConfig(t, dataDir, opts.maxDiskBytes)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	var serverOpts []server.Option
	if opts.diskSampleInterval > 0 {
		serverOpts = append(serverOpts, server.WithDiskSampleInterval(opts.diskSampleInterval))
	}
	srv, err := server.New(cfg, store, serverOpts...)
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	ingestURL := "http://" + srv.IngestAddr() + "/api/" + projectID + "/envelope/"
	apiClient := client.New("http://"+srv.QueryAddr(), queryToken)

	run := newRun(opts, dataDir)
	ctx, cancel := context.WithTimeout(context.Background(), opts.duration)
	defer cancel()

	var wait sync.WaitGroup
	sampleDone := make(chan struct{})
	wait.Go(func() { run.sampleMemory(ctx, sampleDone) })
	wait.Go(func() { run.sampleDisk(ctx, sampleDone) })

	for worker := range opts.writers {
		wait.Go(func() { run.writeLoop(ctx, t, worker, ingestURL) })
	}
	for worker := range opts.queriers {
		wait.Go(func() { run.queryLoop(ctx, worker, apiClient) })
	}
	if opts.profileDir != "" {
		wait.Go(func() { run.captureProfiles(ctx, t) })
	}

	started := time.Now()
	wait.Wait()
	close(sampleDone)
	elapsed := time.Since(started)

	flushCtx, flushCancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer flushCancel()
	require.NoError(t, store.Flush(flushCtx))

	report := run.report(elapsed, store, srv.QueryAddr())
	encoded, err := json.MarshalIndent(report, "", "  ")
	require.NoError(t, err)
	t.Logf("load benchmark report:\n%s", encoded)
	if opts.outPath != "" {
		require.NoError(t, os.WriteFile(opts.outPath, append(encoded, '\n'), 0o644))
	}
}

func writeConfig(t *testing.T, dataDir string, maxDiskBytes int64) *config.Config {
	t.Helper()
	diskBudgetLine := ""
	if maxDiskBytes > 0 {
		diskBudgetLine = fmt.Sprintf("  max_disk_bytes: %d\n", maxDiskBytes)
	}
	yaml := fmt.Sprintf(`
server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_token: %q
storage:
  data_dir: %q
  retention_days: 7
  max_series_per_project: 200000
  flush_interval: 500ms
  max_query_matched_series: 100000
  max_query_points: 2000000
%sprojects:
  - id: %q
    slug: loadbench
    public_keys: [%q]
`, queryToken, dataDir, diskBudgetLine, projectID, publicKey)

	path := filepath.Join(t.TempDir(), "observe.yaml")
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))
	cfg, err := config.Load(path)
	require.NoError(t, err)
	return cfg
}

func TestLoadBenchConfigMaxDiskBytes(t *testing.T) {
	t.Setenv("OBSERVE_LOADBENCH_MAX_DISK_BYTES", "104857600")
	t.Setenv("OBSERVE_LOADBENCH_DISK_SAMPLE_INTERVAL", "2s")

	opts := loadSettings()
	require.Equal(t, int64(104857600), opts.maxDiskBytes)
	require.Equal(t, 2*time.Second, opts.diskSampleInterval)

	cfg := writeConfig(t, t.TempDir(), opts.maxDiskBytes)
	require.Equal(t, int64(104857600), cfg.Storage.MaxDiskBytes)
	require.Equal(t, config.DefaultResumeDiskBytes(104857600), cfg.Storage.ResumeDiskBytes)
}

// latencyRecorder collects query latencies for one query shape.
type latencyRecorder struct {
	mutex      sync.Mutex
	samples    []time.Duration
	errors     int64
	firstError string
}

func (r *latencyRecorder) observe(elapsed time.Duration, err error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if err != nil {
		r.errors++
		// The first error per shape is kept so a run that reports a nonzero
		// error count says what failed, instead of needing the harness patched
		// and the run repeated to find out.
		if r.firstError == "" {
			r.firstError = err.Error()
		}
		return
	}
	r.samples = append(r.samples, elapsed)
}

func (r *latencyRecorder) summary() latencySummary {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	sorted := slices.Clone(r.samples)
	slices.Sort(sorted)
	return latencySummary{
		Count:      len(sorted),
		Errors:     r.errors,
		FirstError: r.firstError,
		P50Milli:   percentileMilli(sorted, 0.50),
		P95Milli:   percentileMilli(sorted, 0.95),
		P99Milli:   percentileMilli(sorted, 0.99),
		MaxMilli:   percentileMilli(sorted, 1.0),
	}
}

func percentileMilli(sorted []time.Duration, quantile float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	index := int(float64(len(sorted)-1) * quantile)
	return float64(sorted[index].Microseconds()) / 1000
}

type latencySummary struct {
	Count      int     `json:"count"`
	Errors     int64   `json:"errors"`
	FirstError string  `json:"first_error,omitempty"`
	P50Milli   float64 `json:"p50_ms"`
	P95Milli   float64 `json:"p95_ms"`
	P99Milli   float64 `json:"p99_ms"`
	MaxMilli   float64 `json:"max_ms"`
}

type memorySample struct {
	at           time.Duration
	residentSet  uint64
	heapInUse    uint64
	totalAlloc   uint64
	gcCount      uint32
	gcPauseTotal uint64
}

// diskSample is one observation of how many bytes the store occupies, split so
// that write-ahead log growth can be told apart from the data it will be
// checkpointed into.
type diskSample struct {
	at            time.Duration
	databaseSet   int64
	writeAheadSet int64
	otherSet      int64
}

func (s diskSample) total() int64 { return s.databaseSet + s.writeAheadSet + s.otherSet }

type benchRun struct {
	opts    settings
	started time.Time
	dataDir string

	envelopesOK      atomic.Int64
	envelopesRetried atomic.Int64
	envelopesFailed  atomic.Int64
	recordsSent      atomic.Int64
	bytesSent        atomic.Int64

	queryRecorders map[string]*latencyRecorder

	sampleMutex sync.Mutex
	samples     []memorySample

	diskMutex   sync.Mutex
	diskSamples []diskSample
}

func newRun(opts settings, dataDir string) *benchRun {
	return &benchRun{
		opts:    opts,
		started: time.Now(),
		dataDir: dataDir,
		queryRecorders: map[string]*latencyRecorder{
			"metric_aggregation": {},
			"metric_group_by":    {},
			"log_range_scan":     {},
			"log_search":         {},
		},
	}
}

func (r *benchRun) sampleMemory(ctx context.Context, done <-chan struct{}) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
			var stats runtime.MemStats
			runtime.ReadMemStats(&stats)
			r.sampleMutex.Lock()
			r.samples = append(r.samples, memorySample{
				at:           time.Since(r.started),
				residentSet:  residentSetBytes(),
				heapInUse:    stats.HeapInuse,
				totalAlloc:   stats.TotalAlloc,
				gcCount:      stats.NumGC,
				gcPauseTotal: stats.PauseTotalNs,
			})
			r.sampleMutex.Unlock()
		}
	}
}

// sampleDisk walks the store's data directory on a slow ticker. Bytes on disk
// move far more slowly than the heap does, and the walk costs a handful of
// stat calls, so it samples every two seconds rather than with the memory
// sampler's cadence.
func (r *benchRun) sampleDisk(ctx context.Context, done <-chan struct{}) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
			sample := r.measureDisk()
			r.diskMutex.Lock()
			r.diskSamples = append(r.diskSamples, sample)
			r.diskMutex.Unlock()
		}
	}
}

// measureDisk classifies every file under the data directory as database,
// write-ahead log, or other, so the report can show write-ahead amplification
// rather than one opaque total.
func (r *benchRun) measureDisk() diskSample {
	sample := diskSample{at: time.Since(r.started)}
	_ = filepath.WalkDir(r.dataDir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil //nolint:nilerr // a file removed mid-walk is not a measurement failure.
		}
		info, statErr := entry.Info()
		if statErr != nil {
			return nil
		}
		switch {
		case strings.HasSuffix(path, "-wal"):
			sample.writeAheadSet += info.Size()
		case strings.HasSuffix(path, ".db"):
			sample.databaseSet += info.Size()
		default:
			sample.otherSet += info.Size()
		}
		return nil
	})
	return sample
}

// residentSetBytes reads the process resident set size from /proc, which is the
// number an operator sees for the server process.
func residentSetBytes() uint64 {
	raw, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 2 {
		return 0
	}
	pages, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0
	}
	return pages * uint64(os.Getpagesize())
}

// inBurst reports whether the harness is inside a burst window, which raises
// the per-envelope record counts to exercise flush stalls.
func (r *benchRun) inBurst(now time.Time) bool {
	if r.opts.burstEvery <= 0 || r.opts.burstFor <= 0 {
		return false
	}
	phase := now.Sub(r.started) % r.opts.burstEvery
	return phase < r.opts.burstFor
}

// envelopeTemplate is a pre-rendered envelope body plus the byte offsets of its
// fixed-width timestamp fields. Patching those offsets in place keeps the
// record timestamps current without re-rendering the JSON, so the harness
// contributes almost no allocation to a profile of the server.
type envelopeTemplate struct {
	body            []byte
	timestampOffset []int
}

// timestampWidth is the byte width of the fixed-width `<10 digits>.<9 digits>`
// epoch timestamps the templates embed.
const timestampWidth = 20

func (t *envelopeTemplate) patchTimestamps(now time.Time) {
	var scratch [timestampWidth]byte
	rendered := strconv.AppendInt(scratch[:0], now.Unix(), 10)
	rendered = append(rendered, '.')
	nanos := strconv.AppendInt(nil, int64(now.Nanosecond()), 10)
	for padding := len(nanos); padding < 9; padding++ {
		rendered = append(rendered, '0')
	}
	rendered = append(rendered, nanos...)
	if len(rendered) != timestampWidth {
		return
	}
	for _, offset := range t.timestampOffset {
		copy(t.body[offset:offset+timestampWidth], rendered)
	}
}

func (r *benchRun) writeLoop(ctx context.Context, t *testing.T, worker int, ingestURL string) {
	t.Helper()
	httpClient := &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{MaxIdleConnsPerHost: 4},
	}
	random := rand.New(rand.NewPCG(uint64(worker)+1, 0x9E3779B97F4A7C15))

	steady := make([]*envelopeTemplate, r.opts.templates)
	burst := make([]*envelopeTemplate, r.opts.templates)
	for index := range steady {
		steady[index] = r.buildTemplate(random, worker, r.opts.logsPerEnvelope, r.opts.metricsPerBatch)
		burst[index] = r.buildTemplate(random, worker,
			r.opts.logsPerEnvelope*max(r.opts.burstFactor, 1),
			r.opts.metricsPerBatch*max(r.opts.burstFactor, 1))
	}

	// Writers back off on the server's Retry-After signal the way a well-behaved
	// SDK does, so the offered load settles at the server's accepted capacity
	// instead of spending most of the run decoding envelopes that are then
	// dropped at a full queue.
	const (
		minBackoff = 2 * time.Millisecond
		maxBackoff = 250 * time.Millisecond
	)
	backoff := time.Duration(0)

	pick := 0
	for ctx.Err() == nil {
		now := time.Now()
		pool, records := steady, r.opts.logsPerEnvelope+r.opts.metricsPerBatch
		if r.inBurst(now) {
			pool = burst
			records *= max(r.opts.burstFactor, 1)
		}
		template := pool[pick%len(pool)]
		pick++
		template.patchTimestamps(now.UTC())

		request, err := http.NewRequestWithContext(ctx, http.MethodPost, ingestURL, bytes.NewReader(template.body))
		if err != nil {
			return
		}
		request.ContentLength = int64(len(template.body))
		request.Header.Set("Content-Type", "application/x-sentry-envelope")
		request.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+publicKey)

		response, err := httpClient.Do(request)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			r.envelopesFailed.Add(1)
			continue
		}
		// The body is drained before closing so the connection returns to the
		// idle pool; leaving it unread forces a new connection per envelope.
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()

		switch {
		case response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusServiceUnavailable:
			r.envelopesRetried.Add(1)
			backoff = min(max(backoff*2, minBackoff), maxBackoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
		case response.StatusCode >= 300:
			r.envelopesFailed.Add(1)
		default:
			r.envelopesOK.Add(1)
			r.recordsSent.Add(int64(records))
			r.bytesSent.Add(int64(len(template.body)))
			backoff /= 2
		}
	}
}

var logMessages = []string{
	"request completed",
	"cache miss while resolving entity",
	"player session reconciled against authoritative state",
	"background job finished with retries",
	"upstream dependency returned a degraded response",
}

var logLevels = []string{"info", "info", "info", "warn", "debug", "error"}

var (
	metricNames = []string{"game.tick.duration_ms", "http.server.request.duration", "game.players.online", "db.query.duration_ms"}
	metricTypes = []string{"distribution", "distribution", "gauge", "distribution"}
)

// buildTemplate renders one envelope carrying a log batch and a metric batch
// with high label cardinality, recording where its timestamps live.
func (r *benchRun) buildTemplate(random *rand.Rand, worker, logCount, metricCount int) *envelopeTemplate {
	template := &envelopeTemplate{}
	buffer := &bytes.Buffer{}
	now := time.Now().UTC()

	fmt.Fprintf(buffer, `{"event_id":"%016x%016x","sent_at":%q}`+"\n", random.Uint64(), random.Uint64(), now.Format(time.RFC3339Nano))

	logPayload := &bytes.Buffer{}
	logPayload.WriteString(`{"items":[`)
	for index := range logCount {
		if index > 0 {
			logPayload.WriteByte(',')
		}
		logPayload.WriteString(`{"timestamp":`)
		template.timestampOffset = append(template.timestampOffset, logPayload.Len())
		fmt.Fprintf(logPayload, "%010d.%09d", now.Unix(), now.Nanosecond())
		fmt.Fprintf(logPayload,
			`,"trace_id":"%016x%016x","span_id":"%016x","level":%q,"body":{"stringValue":%q},`+
				`"attributes":{"service":{"type":"string","value":"gameserver"},`+
				`"server_id":{"type":"string","value":"srv-%03d"},`+
				`"environment":{"type":"string","value":"production"},`+
				`"release":{"type":"string","value":"1.4.%d"},`+
				`"http.route":{"type":"string","value":"/api/v1/resource/%d"},`+
				`"http.status_code":{"type":"integer","value":%d},`+
				`"duration_ms":{"type":"double","value":%.3f},`+
				`"user_id":{"type":"string","value":"user-%d"}}}`,
			random.Uint64(), random.Uint64(), random.Uint64(),
			logLevels[random.IntN(len(logLevels))],
			logMessages[random.IntN(len(logMessages))],
			random.IntN(r.opts.servers), worker%5, random.IntN(r.opts.routes),
			200+10*random.IntN(5),
			random.Float64()*250,
			random.IntN(50000),
		)
	}
	logPayload.WriteString(`]}`)

	metricPayload := &bytes.Buffer{}
	metricPayload.WriteString(`{"items":[`)
	for index := range metricCount {
		if index > 0 {
			metricPayload.WriteByte(',')
		}
		pick := random.IntN(len(metricNames))
		metricPayload.WriteString(`{"timestamp":`)
		template.timestampOffset = append(template.timestampOffset, metricPayload.Len())
		fmt.Fprintf(metricPayload, "%010d.%09d", now.Unix(), now.Nanosecond())
		fmt.Fprintf(metricPayload,
			`,"name":%q,"type":%q,"value":%.4f,"unit":"millisecond",`+
				`"attributes":{"service":{"type":"string","value":"gameserver"},`+
				`"server_id":{"type":"string","value":"srv-%03d"},`+
				`"environment":{"type":"string","value":"production"},`+
				`"release":{"type":"string","value":"1.4.%d"},`+
				`"http.route":{"type":"string","value":"/api/v1/resource/%d"},`+
				`"region":{"type":"string","value":"us-east-%d"}}}`,
			metricNames[pick], metricTypes[pick], random.Float64()*120,
			random.IntN(r.opts.servers), worker%5, random.IntN(r.opts.routes), random.IntN(4),
		)
	}
	metricPayload.WriteString(`]}`)

	// Offsets recorded against each item payload are rebased onto the assembled
	// envelope as the payloads are appended.
	fmt.Fprintf(buffer, `{"type":"log","item_count":%d,"content_type":"application/vnd.sentry.items.log+json","length":%d}`+"\n", logCount, logPayload.Len())
	logBase := buffer.Len()
	buffer.Write(logPayload.Bytes())
	buffer.WriteByte('\n')
	fmt.Fprintf(buffer, `{"type":"trace_metric","item_count":%d,"content_type":"application/vnd.sentry.items.trace-metric+json","length":%d}`+"\n", metricCount, metricPayload.Len())
	metricBase := buffer.Len()
	buffer.Write(metricPayload.Bytes())
	buffer.WriteByte('\n')

	rebased := make([]int, 0, len(template.timestampOffset))
	for index, offset := range template.timestampOffset {
		if index < logCount {
			rebased = append(rebased, logBase+offset)
		} else {
			rebased = append(rebased, metricBase+offset)
		}
	}
	template.timestampOffset = rebased
	template.body = buffer.Bytes()
	return template
}

func (r *benchRun) queryLoop(ctx context.Context, worker int, apiClient *client.Client) {
	random := rand.New(rand.NewPCG(uint64(worker)+1001, 0x2545F4914F6CDD1D))
	shapes := []string{"metric_aggregation", "metric_group_by", "log_range_scan", "log_search"}

	for ctx.Err() == nil {
		shape := shapes[random.IntN(len(shapes))]
		started := time.Now()
		var err error
		switch shape {
		case "metric_aggregation":
			_, err = apiClient.QueryMetrics(ctx, client.MetricQuery{
				Project:      "loadbench",
				Name:         "game.tick.duration_ms",
				From:         started.Add(-5 * time.Minute),
				To:           started,
				Step:         10 * time.Second,
				Aggregations: []string{"avg", "p95", "p99", "count"},
			})
		case "metric_group_by":
			_, err = apiClient.QueryMetrics(ctx, client.MetricQuery{
				Project:      "loadbench",
				Name:         "http.server.request.duration",
				From:         started.Add(-5 * time.Minute),
				To:           started,
				Step:         time.Minute,
				Aggregations: []string{"avg", "p95"},
				GroupBy:      []string{"server_id"},
				Top:          10,
			})
		case "log_range_scan":
			_, err = apiClient.QueryLogs(ctx, client.LogQuery{
				Project: "loadbench",
				From:    started.Add(-2 * time.Minute),
				To:      started,
				Levels:  []string{"error", "warn"},
				Limit:   200,
			})
		case "log_search":
			_, err = apiClient.QueryLogs(ctx, client.LogQuery{
				Project: "loadbench",
				From:    started.Add(-2 * time.Minute),
				To:      started,
				Search:  "degraded",
				Limit:   100,
			})
		}
		if ctx.Err() != nil {
			return
		}
		r.queryRecorders[shape].observe(time.Since(started), err)
	}
}

// captureProfiles writes steady-state CPU, heap, allocation, mutex, and block
// profiles. The CPU profile covers the middle of the run so neither warm-up nor
// shutdown is folded into it.
func (r *benchRun) captureProfiles(ctx context.Context, t *testing.T) {
	t.Helper()
	dir := r.opts.profileDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Logf("profile dir: %v", err)
		return
	}

	runtime.SetMutexProfileFraction(1)
	runtime.SetBlockProfileRate(10000)

	warmup := r.opts.duration / 4
	select {
	case <-ctx.Done():
		return
	case <-time.After(warmup):
	}

	cpuFile, err := os.Create(filepath.Join(dir, "cpu.pprof"))
	if err != nil {
		t.Logf("cpu profile: %v", err)
		return
	}
	if err := pprof.StartCPUProfile(cpuFile); err != nil {
		t.Logf("start cpu profile: %v", err)
		_ = cpuFile.Close()
		return
	}

	select {
	case <-ctx.Done():
	case <-time.After(r.opts.duration / 2):
	}
	pprof.StopCPUProfile()
	_ = cpuFile.Close()

	for name, profile := range map[string]string{
		"heap.pprof":      "heap",
		"allocs.pprof":    "allocs",
		"mutex.pprof":     "mutex",
		"block.pprof":     "block",
		"goroutine.pprof": "goroutine",
	} {
		file, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Logf("create %s: %v", name, err)
			continue
		}
		if err := pprof.Lookup(profile).WriteTo(file, 0); err != nil {
			t.Logf("write %s: %v", name, err)
		}
		_ = file.Close()
	}
}

type benchReport struct {
	DurationSeconds       float64                   `json:"duration_s"`
	Writers               int                       `json:"writers"`
	Queriers              int                       `json:"queriers"`
	EnvelopesOK           int64                     `json:"envelopes_ok"`
	EnvelopesRetried      int64                     `json:"envelopes_retried"`
	EnvelopesFailed       int64                     `json:"envelopes_failed"`
	EnvelopesPerSecond    float64                   `json:"envelopes_per_s"`
	RecordsPerSecond      float64                   `json:"records_per_s"`
	IngestMegabytesPerSec float64                   `json:"ingest_mb_per_s"`
	Queries               map[string]latencySummary `json:"queries"`
	SteadyResidentSetMiB  float64                   `json:"steady_rss_mib"`
	PeakResidentSetMiB    float64                   `json:"peak_rss_mib"`
	SteadyHeapInUseMiB    float64                   `json:"steady_heap_inuse_mib"`
	PeakHeapInUseMiB      float64                   `json:"peak_heap_inuse_mib"`
	AllocRateMiBPerSec    float64                   `json:"alloc_rate_mib_per_s"`
	GCCount               uint32                    `json:"gc_count"`
	GCPauseFraction       float64                   `json:"gc_pause_fraction"`
	DroppedOnBackpressure int64                     `json:"dropped_on_backpressure"`
	IngestRejections      map[string]int64          `json:"ingest_rejections,omitempty"`
	MaxDiskBytes          int64                     `json:"max_disk_bytes,omitempty"`
	LogsIngested          int64                     `json:"logs_ingested"`
	MetricsIngested       int64                     `json:"metrics_ingested"`
	SeriesCount           int                       `json:"series_count"`

	// Disk figures describe the store at the end of the run, except for the
	// peak, which is the largest total any sample saw. BytesPerRecord and
	// BytesPerSeries divide the final total by what the run actually stored, so
	// a storage change can be judged without comparing raw directory sizes
	// across runs of different throughput.
	FinalDatabaseMiB   float64 `json:"final_database_mib"`
	FinalWriteAheadMiB float64 `json:"final_write_ahead_mib"`
	FinalOtherMiB      float64 `json:"final_other_mib"`
	FinalDiskMiB       float64 `json:"final_disk_mib"`
	PeakDiskMiB        float64 `json:"peak_disk_mib"`
	WriteAheadRatio    float64 `json:"write_ahead_ratio"`
	DiskBytesPerRecord float64 `json:"disk_bytes_per_record"`
	DiskBytesPerSeries float64 `json:"disk_bytes_per_series"`
}

// collectDiskSamples returns the samples taken during the run plus one final
// measurement, so the report describes the store as it was left rather than up
// to two seconds before the writers stopped.
func (r *benchRun) collectDiskSamples() []diskSample {
	r.diskMutex.Lock()
	samples := make([]diskSample, len(r.diskSamples), len(r.diskSamples)+1)
	copy(samples, r.diskSamples)
	r.diskMutex.Unlock()
	return append(samples, r.measureDisk())
}

func (report *benchReport) applyDiskSamples(samples []diskSample) {
	if len(samples) == 0 {
		return
	}
	const mebibyte = 1 << 20
	final := samples[len(samples)-1]
	report.FinalDatabaseMiB = float64(final.databaseSet) / mebibyte
	report.FinalWriteAheadMiB = float64(final.writeAheadSet) / mebibyte
	report.FinalOtherMiB = float64(final.otherSet) / mebibyte
	report.FinalDiskMiB = float64(final.total()) / mebibyte
	for _, sample := range samples {
		report.PeakDiskMiB = max(report.PeakDiskMiB, float64(sample.total())/mebibyte)
	}
	if final.databaseSet > 0 {
		report.WriteAheadRatio = float64(final.writeAheadSet) / float64(final.databaseSet)
	}
	if records := report.LogsIngested + report.MetricsIngested; records > 0 {
		report.DiskBytesPerRecord = float64(final.total()) / float64(records)
	}
	if report.SeriesCount > 0 {
		report.DiskBytesPerSeries = float64(final.total()) / float64(report.SeriesCount)
	}
}

func (r *benchRun) report(elapsed time.Duration, store *storage.Store, queryAddr string) benchReport {
	r.sampleMutex.Lock()
	samples := make([]memorySample, len(r.samples))
	copy(samples, r.samples)
	r.sampleMutex.Unlock()

	report := benchReport{
		DurationSeconds:  elapsed.Seconds(),
		Writers:          r.opts.writers,
		Queriers:         r.opts.queriers,
		EnvelopesOK:      r.envelopesOK.Load(),
		EnvelopesRetried: r.envelopesRetried.Load(),
		EnvelopesFailed:  r.envelopesFailed.Load(),
		MaxDiskBytes:     r.opts.maxDiskBytes,
		Queries:          make(map[string]latencySummary, len(r.queryRecorders)),
	}
	report.EnvelopesPerSecond = float64(report.EnvelopesOK) / elapsed.Seconds()
	report.RecordsPerSecond = float64(r.recordsSent.Load()) / elapsed.Seconds()
	report.IngestMegabytesPerSec = float64(r.bytesSent.Load()) / (1 << 20) / elapsed.Seconds()
	for name, recorder := range r.queryRecorders {
		report.Queries[name] = recorder.summary()
	}
	if stats, err := fetchStatsFromQueryAPI(queryAddr); err == nil && stats != nil {
		report.DroppedOnBackpressure = stats.DroppedOnBackpress
		report.IngestRejections = stats.IngestRejections
		report.LogsIngested = stats.LogsIngested
		report.MetricsIngested = stats.MetricsIngested
		report.SeriesCount = stats.SeriesCount
	} else if stats, err := store.Stats(context.Background()); err == nil && stats != nil {
		report.DroppedOnBackpressure = stats.DroppedOnBackpress
		report.LogsIngested = stats.LogsIngested
		report.MetricsIngested = stats.MetricsIngested
		report.SeriesCount = stats.SeriesCount
	}

	report.applyDiskSamples(r.collectDiskSamples())

	if len(samples) == 0 {
		return report
	}

	// Steady state is the last 60% of the run, so warm-up and first-partition
	// creation are excluded from the figure an operator would watch.
	steadyFrom := len(samples) * 2 / 5
	var steadyRSS, steadyHeap float64
	var steadyCount int
	for index := steadyFrom; index < len(samples); index++ {
		steadyRSS += float64(samples[index].residentSet)
		steadyHeap += float64(samples[index].heapInUse)
		steadyCount++
	}
	if steadyCount > 0 {
		report.SteadyResidentSetMiB = steadyRSS / float64(steadyCount) / (1 << 20)
		report.SteadyHeapInUseMiB = steadyHeap / float64(steadyCount) / (1 << 20)
	}
	for _, sample := range samples {
		report.PeakResidentSetMiB = max(report.PeakResidentSetMiB, float64(sample.residentSet)/(1<<20))
		report.PeakHeapInUseMiB = max(report.PeakHeapInUseMiB, float64(sample.heapInUse)/(1<<20))
	}

	first, last := samples[0], samples[len(samples)-1]
	span := (last.at - first.at).Seconds()
	if span > 0 {
		report.AllocRateMiBPerSec = float64(last.totalAlloc-first.totalAlloc) / (1 << 20) / span
		report.GCCount = last.gcCount - first.gcCount
		report.GCPauseFraction = float64(last.gcPauseTotal-first.gcPauseTotal) / float64(span*float64(time.Second))
	}
	return report
}

func fetchStatsFromQueryAPI(queryAddr string) (*model.ServerStats, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+queryAddr+"/v1/stats", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+queryToken)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("stats status %d", response.StatusCode)
	}
	var stats model.ServerStats
	if err := json.NewDecoder(response.Body).Decode(&stats); err != nil {
		return nil, err
	}
	return &stats, nil
}
