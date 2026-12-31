// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	benchProfileEnv          = "OBSERVE_BENCH_PROFILE"
	benchWarmupEnv           = "OBSERVE_BENCH_WARMUP"
	benchDescribeFixturesEnv = "OBSERVE_BENCH_DESCRIBE_FIXTURES"

	benchProfileSmoke = "smoke"
	benchProfileFull  = "full"

	benchProjectID   = "1"
	benchProjectSlug = "game-server"
)

// benchReferenceTime is a fixed UTC timestamp shared by all deterministic
// storage benchmark fixtures so partition layouts and timestamps never drift.
var benchReferenceTime = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

// benchProfileSpec defines the deterministic fixture dimensions for a benchmark
// profile. It is serialized to JSON by TestStorageBenchDescribeFixtures so the
// benchmark runner and documentation stay coupled to one source of truth.
type benchProfileSpec struct {
	Profile          string `json:"profile"`
	WarmupIterations int    `json:"warmup_iterations"`
	Seed             uint64 `json:"seed"`
	ReferenceTimeUTC string `json:"reference_time_utc"`

	SustainedLowRateRecordsPerSec  int `json:"sustained_low_rate_records_per_sec"`
	SustainedHighRateRecordsPerSec int `json:"sustained_high_rate_records_per_sec"`
	SustainedWindowMS              int `json:"sustained_window_ms"`
	SustainedEnvelopeRecords       int `json:"sustained_envelope_records"`
	SustainedUnpacedRecords        int `json:"sustained_unpaced_records"`

	ConcurrentReadDays          int `json:"concurrent_read_days"`
	ConcurrentReadLogsPerDay    int `json:"concurrent_read_logs_per_day"`
	ConcurrentReadTracesPerDay  int `json:"concurrent_read_traces_per_day"`
	ConcurrentReadMetricSeries  int `json:"concurrent_read_metric_series"`
	ConcurrentReadMetricBuckets int `json:"concurrent_read_metric_buckets"`
	ConcurrentReaders           int `json:"concurrent_readers"`
	ConcurrentReadOpsPerIter    int `json:"concurrent_read_ops_per_iter"`

	LogSearchDays            int `json:"log_search_days"`
	LogSearchLogsPerDay      int `json:"log_search_logs_per_day"`
	UnsealedLogSearchRows    int `json:"unsealed_log_search_rows"`
	UnsealedLogSearchFlushes int `json:"unsealed_log_search_flushes"`

	HighCardSeries           int `json:"high_card_series"`
	HighCardBuckets          int `json:"high_card_buckets"`
	HighCardSamplesPerBucket int `json:"high_card_samples_per_bucket"`

	SealRetainedPastDays    int `json:"seal_retained_past_days"`
	SealExpiredPastDays     int `json:"seal_expired_past_days"`
	SealLogsPerDay          int `json:"seal_logs_per_day"`
	SealMetricSeries        int `json:"seal_metric_series"`
	SealMetricBucketsPerDay int `json:"seal_metric_buckets_per_day"`

	LargeEventPayloadBytes       int `json:"large_event_payload_bytes"`
	LargeTransactionPayloadBytes int `json:"large_transaction_payload_bytes"`
	LargeAttachmentBytes         int `json:"large_attachment_bytes"`
	LargePayloadBatchCount       int `json:"large_payload_batch_count"`
}

func loadBenchProfileSpec(tb testing.TB) benchProfileSpec {
	tb.Helper()

	profile := strings.TrimSpace(strings.ToLower(os.Getenv(benchProfileEnv)))
	if profile == "" {
		profile = benchProfileSmoke
	}

	var spec benchProfileSpec
	switch profile {
	case benchProfileSmoke:
		spec = benchProfileSpec{
			Profile:                        benchProfileSmoke,
			WarmupIterations:               2,
			Seed:                           20260390,
			ReferenceTimeUTC:               benchReferenceTime.Format(time.RFC3339),
			SustainedLowRateRecordsPerSec:  1000,
			SustainedHighRateRecordsPerSec: 5000,
			SustainedWindowMS:              250,
			SustainedEnvelopeRecords:       50,
			SustainedUnpacedRecords:        2000,
			ConcurrentReadDays:             7,
			ConcurrentReadLogsPerDay:       150,
			ConcurrentReadTracesPerDay:     20,
			ConcurrentReadMetricSeries:     64,
			ConcurrentReadMetricBuckets:    12,
			ConcurrentReaders:              4,
			ConcurrentReadOpsPerIter:       32,
			LogSearchDays:                  30,
			LogSearchLogsPerDay:            200,
			UnsealedLogSearchRows:          12000,
			UnsealedLogSearchFlushes:       40,
			HighCardSeries:                 1000,
			HighCardBuckets:                12,
			HighCardSamplesPerBucket:       2,
			SealRetainedPastDays:           2,
			SealExpiredPastDays:            2,
			SealLogsPerDay:                 250,
			SealMetricSeries:               64,
			SealMetricBucketsPerDay:        18,
			LargeEventPayloadBytes:         64 << 10,
			LargeTransactionPayloadBytes:   128 << 10,
			LargeAttachmentBytes:           256 << 10,
			LargePayloadBatchCount:         4,
		}
	case benchProfileFull:
		spec = benchProfileSpec{
			Profile:                        benchProfileFull,
			WarmupIterations:               3,
			Seed:                           20260390,
			ReferenceTimeUTC:               benchReferenceTime.Format(time.RFC3339),
			SustainedLowRateRecordsPerSec:  2000,
			SustainedHighRateRecordsPerSec: 10000,
			SustainedWindowMS:              1000,
			SustainedEnvelopeRecords:       100,
			SustainedUnpacedRecords:        10000,
			ConcurrentReadDays:             14,
			ConcurrentReadLogsPerDay:       600,
			ConcurrentReadTracesPerDay:     60,
			ConcurrentReadMetricSeries:     256,
			ConcurrentReadMetricBuckets:    30,
			ConcurrentReaders:              8,
			ConcurrentReadOpsPerIter:       128,
			LogSearchDays:                  30,
			LogSearchLogsPerDay:            2000,
			UnsealedLogSearchRows:          240000,
			UnsealedLogSearchFlushes:       400,
			HighCardSeries:                 8000,
			HighCardBuckets:                30,
			HighCardSamplesPerBucket:       4,
			SealRetainedPastDays:           4,
			SealExpiredPastDays:            4,
			SealLogsPerDay:                 1500,
			SealMetricSeries:               256,
			SealMetricBucketsPerDay:        60,
			LargeEventPayloadBytes:         256 << 10,
			LargeTransactionPayloadBytes:   512 << 10,
			LargeAttachmentBytes:           2 << 20,
			LargePayloadBatchCount:         10,
		}
	default:
		tb.Fatalf("unknown %s=%q: expected %q or %q", benchProfileEnv, profile, benchProfileSmoke, benchProfileFull)
	}

	if rawWarmup := strings.TrimSpace(os.Getenv(benchWarmupEnv)); rawWarmup != "" {
		warmup, err := strconv.Atoi(rawWarmup)
		if err != nil || warmup < 0 {
			tb.Fatalf("invalid %s=%q: expected non-negative integer", benchWarmupEnv, rawWarmup)
		}
		spec.WarmupIterations = warmup
	}

	return spec
}

func openBenchStore(tb testing.TB, retentionDays int, compactOnSeal bool, flushInterval time.Duration, opts ...Option) (*Store, string) {
	tb.Helper()
	dataDir := tb.TempDir()
	cfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       retentionDays,
		MaxSeriesPerProject: 100000,
		FlushInterval:       flushInterval,
		CompactOnSeal:       compactOnSeal,
	}
	allOpts := make([]Option, 0, 1+len(opts))
	allOpts = append(allOpts, WithClock(func() time.Time {
		return benchReferenceTime.Truncate(24 * time.Hour).Add(23*time.Hour + 59*time.Minute)
	}))
	allOpts = append(allOpts, opts...)
	store, err := Open(cfg, testProjects(), allOpts...)
	if err != nil {
		tb.Fatalf("open bench store: %v", err)
	}
	tb.Cleanup(func() {
		_ = store.Close()
	})
	return store, dataDir
}

// directorySizeBytes sums all regular files under root, including meta.db,
// daily partition databases, WAL/SHM sidecars, and attachment files.
func directorySizeBytes(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(_ string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}

// measureEnvelopeRawBytes returns the deterministic uncompressed logical size
// in bytes of a decoded envelope (JSON-encoded telemetry records plus raw
// attachment payloads) for disk amplification reporting.
func measureEnvelopeRawBytes(env *model.DecodedEnvelope) (int64, error) {
	if env == nil {
		return 0, nil
	}
	var total int64
	addJSON := func(value any) error {
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		total += int64(len(encoded))
		return nil
	}
	if len(env.Metrics) > 0 {
		if err := addJSON(env.Metrics); err != nil {
			return 0, err
		}
	}
	if len(env.Logs) > 0 {
		if err := addJSON(env.Logs); err != nil {
			return 0, err
		}
	}
	if len(env.Events) > 0 {
		if err := addJSON(env.Events); err != nil {
			return 0, err
		}
	}
	if len(env.Transactions) > 0 {
		if err := addJSON(env.Transactions); err != nil {
			return 0, err
		}
	}
	if len(env.Sessions) > 0 {
		if err := addJSON(env.Sessions); err != nil {
			return 0, err
		}
	}
	if len(env.Feedback) > 0 {
		if err := addJSON(env.Feedback); err != nil {
			return 0, err
		}
	}
	for _, att := range env.Attachments {
		total += int64(len(att.Data)) + int64(len(att.Filename)) + int64(len(att.ContentType))
	}
	return total, nil
}

type latencyPercentiles struct {
	P50Ms float64
	P95Ms float64
	P99Ms float64
}

func computeLatencyPercentiles(samples []time.Duration) latencyPercentiles {
	if len(samples) == 0 {
		return latencyPercentiles{}
	}
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	return latencyPercentiles{
		P50Ms: durationPercentileMs(sorted, 0.50),
		P95Ms: durationPercentileMs(sorted, 0.95),
		P99Ms: durationPercentileMs(sorted, 0.99),
	}
}

func durationPercentileMs(sorted []time.Duration, quantile float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	index := int(math.Ceil(quantile*float64(len(sorted)))) - 1
	index = max(0, min(index, len(sorted)-1))
	return float64(sorted[index]) / float64(time.Millisecond)
}

func reportLatencyMetrics(b *testing.B, samples []time.Duration) {
	b.Helper()
	percentiles := computeLatencyPercentiles(samples)
	b.ReportMetric(percentiles.P50Ms, "p50-ms/op")
	b.ReportMetric(percentiles.P95Ms, "p95-ms/op")
	b.ReportMetric(percentiles.P99Ms, "p99-ms/op")
}

// peakMemoryTracker tracks peak heap occupancy without triggering stop-the-world
// pauses inside hot loops.
type peakMemoryTracker struct {
	peakBytes uint64
	samples   [2]metrics.Sample
}

func newPeakMemoryTracker() *peakMemoryTracker {
	tracker := &peakMemoryTracker{}
	tracker.samples[0].Name = "/memory/classes/heap/objects:bytes"
	tracker.samples[1].Name = "/memory/classes/heap/unused:bytes"
	runtime.GC()
	tracker.sample()
	return tracker
}

func (t *peakMemoryTracker) sample() {
	metrics.Read(t.samples[:])
	var heapBytes uint64
	for _, sample := range t.samples {
		if sample.Value.Kind() == metrics.KindUint64 {
			heapBytes += sample.Value.Uint64()
		}
	}
	if heapBytes > t.peakBytes {
		t.peakBytes = heapBytes
	}
}

func (t *peakMemoryTracker) samplePeriodic(iter, stride int) {
	if stride <= 1 || iter%stride == 0 {
		t.sample()
	}
}

func (t *peakMemoryTracker) finishAndReport(b *testing.B) {
	b.Helper()
	t.sample()
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)
	if memStats.HeapInuse > t.peakBytes {
		t.peakBytes = memStats.HeapInuse
	}
	if memStats.HeapAlloc > t.peakBytes {
		t.peakBytes = memStats.HeapAlloc
	}
	b.ReportMetric(float64(t.peakBytes)/(1024*1024), "peak-heap-MB")
}

func reportDiskAmplification(b *testing.B, diskBytes, rawBytes int64) {
	b.Helper()
	if rawBytes <= 0 || diskBytes <= 0 {
		return
	}
	b.ReportMetric(float64(diskBytes)/float64(rawBytes), "disk-amp")
	b.ReportMetric(float64(diskBytes)/(1024*1024), "disk-MB")
}

var (
	benchServices     = []string{"gameserver", "matchmaker", "gateway", "inventory", "chat"}
	benchRegions      = []string{"us-east-1", "us-west-2", "eu-central-1", "ap-northeast-1"}
	benchRoutes       = []string{"/v1/match/join", "/v1/match/leave", "/v1/session/sync", "/v1/inventory/grant", "/v1/lobby/list", "/v1/chat/send", "/v1/player/profile", "/v1/telemetry/ping"}
	benchLevels       = []string{"debug", "info", "info", "info", "warn", "error"}
	benchLogTemplates = []string{
		"match tick completed cleanly on shard=%d players=%d duration_ms=%d",
		"player session authenticated region=%s shard=%d session_id=%08x",
		"timeout reconnect attempt=%d shard=%d peer=node-%d waiting for handshake",
		"inventory transaction committed shard=%d items=%d latency_ms=%d",
		"replication checkpoint synchronized shard=%d sequence=%d bytes=%d",
		"circuit breaker half-open timeout reconnect degraded shard=%d region=%s",
	}
)

func severityForLevel(level string) int {
	switch level {
	case "debug":
		return 5
	case "info":
		return 9
	case "warn":
		return 13
	case "error":
		return 17
	default:
		return 9
	}
}

// buildMixedTelemetryEnvelope generates a deterministic mixed envelope holding
// metrics, structured logs, an error event, a transaction, and a session update
// totaling recordCount logical records.
func buildMixedTelemetryEnvelope(rng *rand.Rand, baseTime time.Time, seq int, recordCount int) *model.DecodedEnvelope {
	metricCount := max(1, recordCount*45/100)
	logCount := max(1, recordCount*45/100)
	eventCount := max(1, recordCount*3/100)
	txCount := max(1, recordCount*4/100)
	sessionCount := max(1, recordCount-metricCount-logCount-eventCount-txCount)

	metricsSlice := make([]model.MetricSample, 0, metricCount)
	for index := range metricCount {
		seriesIndex := (seq*metricCount + index) % 128
		ts := baseTime.Add(time.Duration(index%10) * time.Second)
		metricsSlice = append(metricsSlice, model.MetricSample{
			Timestamp:   ts,
			ProjectID:   benchProjectID,
			Name:        "http.server.request.duration",
			Type:        model.MetricTypeDistribution,
			Value:       1.5 + float64(rng.IntN(250)) + rng.Float64(),
			Unit:        "millisecond",
			Service:     benchServices[seriesIndex%len(benchServices)],
			ServerID:    fmt.Sprintf("node-%02d", seriesIndex%16),
			Environment: "prod",
			Release:     "v2.4.0",
			Attributes: map[string]any{
				"region":     benchRegions[seriesIndex%len(benchRegions)],
				"http.route": benchRoutes[seriesIndex%len(benchRoutes)],
			},
		})
	}

	logsSlice := make([]model.LogRecord, 0, logCount)
	for index := range logCount {
		level := benchLevels[(seq+index)%len(benchLevels)]
		service := benchServices[(seq+index)%len(benchServices)]
		region := benchRegions[(seq+index)%len(benchRegions)]
		shard := (seq*logCount + index) % 64
		body := formatBenchLogBody((seq+index)%len(benchLogTemplates), shard, region, index, rng)
		logsSlice = append(logsSlice, model.LogRecord{
			Timestamp:   baseTime.Add(time.Duration(index) * time.Millisecond),
			ProjectID:   benchProjectID,
			Level:       level,
			Severity:    severityForLevel(level),
			Service:     service,
			ServerID:    fmt.Sprintf("node-%02d", (seq+index)%16),
			Environment: "prod",
			Release:     "v2.4.0",
			TraceID:     fmt.Sprintf("%016x%016x", uint64(seq+1), uint64(index+1)),
			SpanID:      fmt.Sprintf("%016x", uint64(index+100)),
			Body:        body,
			Attributes: map[string]any{
				"region":     region,
				"shard":      strconv.Itoa(shard),
				"http.route": benchRoutes[(seq+index)%len(benchRoutes)],
			},
		})
	}

	eventsSlice := make([]model.EventRecord, 0, eventCount)
	for index := range eventCount {
		groupBucket := (seq + index) % 8
		eventID := fmt.Sprintf("e%015x%016x", uint64(seq+1), uint64(index+1))
		traceID := fmt.Sprintf("%016x%016x", uint64(seq+1), uint64(index+1))
		payload := fmt.Sprintf(
			`{"event_id":"%s","level":"error","message":"match sync failed on shard %d","tags":{"region":"%s","service":"%s"}}`,
			eventID, groupBucket, benchRegions[groupBucket%len(benchRegions)], benchServices[groupBucket%len(benchServices)],
		)
		eventsSlice = append(eventsSlice, model.EventRecord{
			EventID:        eventID,
			GroupID:        fmt.Sprintf("group-%02d", groupBucket),
			Timestamp:      baseTime.Add(time.Duration(index*5) * time.Millisecond),
			ProjectID:      benchProjectID,
			Level:          "error",
			Service:        benchServices[groupBucket%len(benchServices)],
			ServerID:       fmt.Sprintf("node-%02d", groupBucket%16),
			Environment:    "prod",
			Release:        "v2.4.0",
			Title:          fmt.Sprintf("SyncError: match shard %d timeout", groupBucket),
			Culprit:        "internal/match/sync.go:142",
			ExceptionType:  "SyncError",
			ExceptionValue: fmt.Sprintf("shard %d commit timeout", groupBucket),
			TraceID:        traceID,
			Tags: map[string]string{
				"region": benchRegions[groupBucket%len(benchRegions)],
			},
			RawPayload: json.RawMessage(payload),
		})
	}

	txSlice := make([]model.TransactionRecord, 0, txCount)
	for index := range txCount {
		traceID := fmt.Sprintf("%016x%016x", uint64(seq+1), uint64(index+1))
		eventID := fmt.Sprintf("t%015x%016x", uint64(seq+1), uint64(index+1))
		spanID := fmt.Sprintf("%016x", uint64(seq*100+index+1))
		durationMs := 12.0 + float64(rng.IntN(180))
		payload := fmt.Sprintf(
			`{"event_id":"%s","type":"transaction","transaction":"%s","spans":[{"span_id":"%s","op":"db.query","duration_ms":%.1f}]}`,
			eventID, benchRoutes[index%len(benchRoutes)], spanID, durationMs/3.0,
		)
		txSlice = append(txSlice, model.TransactionRecord{
			EventID:     eventID,
			TraceID:     traceID,
			SpanID:      spanID,
			Timestamp:   baseTime.Add(time.Duration(index*7) * time.Millisecond),
			ProjectID:   benchProjectID,
			Name:        benchRoutes[(seq+index)%len(benchRoutes)],
			Op:          "http.server",
			Status:      "ok",
			DurationMs:  durationMs,
			Service:     benchServices[(seq+index)%len(benchServices)],
			ServerID:    fmt.Sprintf("node-%02d", (seq+index)%16),
			Environment: "prod",
			Release:     "v2.4.0",
			SpanCount:   6,
			Tags: map[string]string{
				"region": benchRegions[(seq+index)%len(benchRegions)],
			},
			RawPayload: json.RawMessage(payload),
		})
	}

	sessionsSlice := make([]model.SessionUpdate, 0, sessionCount)
	for index := range sessionCount {
		status := "ok"
		if (seq+index)%25 == 0 {
			status = "errored"
		}
		sessionsSlice = append(sessionsSlice, model.SessionUpdate{
			ProjectID:   benchProjectID,
			Timestamp:   baseTime,
			Release:     "v2.4.0",
			Environment: "prod",
			Status:      status,
		})
	}

	return &model.DecodedEnvelope{
		ProjectID:    benchProjectID,
		EventID:      fmt.Sprintf("env-%08x", seq),
		SentAt:       baseTime,
		Metrics:      metricsSlice,
		Logs:         logsSlice,
		Events:       eventsSlice,
		Transactions: txSlice,
		Sessions:     sessionsSlice,
	}
}

func formatBenchLogBody(templateIndex, shard int, region string, seq int, rng *rand.Rand) string {
	switch templateIndex {
	case 0:
		return fmt.Sprintf(benchLogTemplates[0], shard, 8+rng.IntN(56), 2+rng.IntN(45))
	case 1:
		return fmt.Sprintf(benchLogTemplates[1], region, shard, uint32(seq*2654435761))
	case 2:
		return fmt.Sprintf(benchLogTemplates[2], 1+seq%5, shard, shard%16)
	case 3:
		return fmt.Sprintf(benchLogTemplates[3], shard, 1+rng.IntN(12), 4+rng.IntN(90))
	case 4:
		return fmt.Sprintf(benchLogTemplates[4], shard, seq*17, 1024+rng.IntN(32768))
	default:
		return fmt.Sprintf(benchLogTemplates[5], shard, region)
	}
}

// buildLargeJSONPayload constructs a deterministic, valid JSON object with
// structured stack frames and attributes sized to approximately targetBytes.
func buildLargeJSONPayload(kind, eventID string, targetBytes int, seed uint64) json.RawMessage {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	var builder strings.Builder
	builder.Grow(targetBytes + 512)
	fmt.Fprintf(&builder, `{"event_id":%q,"kind":%q,"service":"gameserver","release":"v2.4.0","entries":[`, eventID, kind)

	entryIndex := 0
	for builder.Len() < targetBytes-128 {
		if entryIndex > 0 {
			builder.WriteByte(',')
		}
		fmt.Fprintf(
			&builder,
			`{"index":%d,"module":"engine/sim/step_%02d.go","line":%d,"op":"tick.step","duration_ms":%.2f,"detail":"deterministic payload frame %04d token=%08x"}`,
			entryIndex,
			entryIndex%32,
			40+entryIndex%400,
			0.25+float64(rng.IntN(1000))/100.0,
			entryIndex,
			rng.Uint32(),
		)
		entryIndex++
	}
	builder.WriteString(`]}`)
	return json.RawMessage(builder.String())
}

// buildDeterministicBinaryPayload generates a deterministic pseudo-random
// payload simulating a minidump or binary attachment of exact byte length.
func buildDeterministicBinaryPayload(sizeBytes int, seed uint64) []byte {
	rng := rand.New(rand.NewPCG(seed, seed^0x517cc1b727220a95))
	buf := make([]byte, sizeBytes)
	for offset := 0; offset < len(buf); offset += 8 {
		val := rng.Uint64()
		for shift := range 8 {
			if offset+shift >= len(buf) {
				break
			}
			buf[offset+shift] = byte(val >> (shift * 8))
		}
	}
	return buf
}

// TestStorageBenchDescribeFixtures emits the active profile's fixture
// specification JSON when OBSERVE_BENCH_DESCRIBE_FIXTURES=1 is set so the
// benchmark runner tool can embed exact fixture parameters without duplicating
// constants. During normal unit test runs it validates both profiles silently.
func TestStorageBenchDescribeFixtures(t *testing.T) {
	if os.Getenv(benchDescribeFixturesEnv) == "1" {
		spec := loadBenchProfileSpec(t)
		encoded, err := json.Marshal(spec)
		require.NoError(t, err)
		fmt.Printf("OBSERVE_BENCH_FIXTURES=%s\n", encoded)
		return
	}

	t.Setenv(benchProfileEnv, benchProfileSmoke)
	smokeSpec := loadBenchProfileSpec(t)
	assert.Equal(t, benchProfileSmoke, smokeSpec.Profile)
	assert.Equal(t, 30, smokeSpec.LogSearchDays)
	assert.Positive(t, smokeSpec.HighCardSeries)

	t.Setenv(benchProfileEnv, benchProfileFull)
	fullSpec := loadBenchProfileSpec(t)
	assert.Equal(t, benchProfileFull, fullSpec.Profile)
	assert.Greater(t, fullSpec.HighCardSeries, smokeSpec.HighCardSeries)
	assert.Greater(t, fullSpec.LogSearchLogsPerDay, smokeSpec.LogSearchLogsPerDay)
}

func TestBenchHelpersDeterministicAndPercentiles(t *testing.T) {
	t.Parallel()

	rngA := rand.New(rand.NewPCG(42, 99))
	rngB := rand.New(rand.NewPCG(42, 99))
	envA := buildMixedTelemetryEnvelope(rngA, benchReferenceTime, 7, 50)
	envB := buildMixedTelemetryEnvelope(rngB, benchReferenceTime, 7, 50)

	rawA, err := measureEnvelopeRawBytes(envA)
	require.NoError(t, err)
	rawB, err := measureEnvelopeRawBytes(envB)
	require.NoError(t, err)
	assert.Positive(t, rawA)
	assert.Equal(t, rawA, rawB)
	assert.Equal(t, envA, envB)

	payload := buildLargeJSONPayload("event", "evt-1", 4096, 1234)
	assert.True(t, json.Valid(payload))
	assert.GreaterOrEqual(t, len(payload), 4096-128)

	binaryA := buildDeterministicBinaryPayload(1024, 55)
	binaryB := buildDeterministicBinaryPayload(1024, 55)
	assert.Equal(t, binaryA, binaryB)

	samples := make([]time.Duration, 100)
	for index := range samples {
		samples[index] = time.Duration(index+1) * time.Millisecond
	}
	percentiles := computeLatencyPercentiles(samples)
	assert.InDelta(t, 50.0, percentiles.P50Ms, 0.001)
	assert.InDelta(t, 95.0, percentiles.P95Ms, 0.001)
	assert.InDelta(t, 99.0, percentiles.P99Ms, 0.001)
}
