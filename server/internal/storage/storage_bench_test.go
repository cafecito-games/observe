// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/partitiondb"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

// cloneEnvelopeWithIterIDs returns a shallow copy of env with unique event and
// transaction IDs for iteration iter so repeated sustained ingestion appends
// distinct rows without mutating the template envelope.
func cloneEnvelopeWithIterIDs(env *model.DecodedEnvelope, iter, envIdx int) *model.DecodedEnvelope {
	cloned := *env
	cloned.EventID = fmt.Sprintf("env-%04x-%04x", iter, envIdx)
	if len(env.Events) > 0 {
		cloned.Events = make([]model.EventRecord, len(env.Events))
		copy(cloned.Events, env.Events)
		for idx := range cloned.Events {
			cloned.Events[idx].EventID = fmt.Sprintf("e%07x%08x%016x", uint32(iter+1), uint32(envIdx+1), uint64(idx+1))
		}
	}
	if len(env.Transactions) > 0 {
		cloned.Transactions = make([]model.TransactionRecord, len(env.Transactions))
		copy(cloned.Transactions, env.Transactions)
		for idx := range cloned.Transactions {
			cloned.Transactions[idx].EventID = fmt.Sprintf("t%07x%08x%016x", uint32(iter+1), uint32(envIdx+1), uint64(idx+1))
		}
	}
	return &cloned
}

// BenchmarkStorageSustainedIngest measures sustained mixed-telemetry ingestion
// (metrics, structured logs, events, transactions, and sessions) across
// multiple target arrival rates plus an unpaced saturation run.
func BenchmarkStorageSustainedIngest(b *testing.B) {
	spec := loadBenchProfileSpec(b)

	cases := []struct {
		name              string
		targetRateRecSec  int
		totalRecords      int
		paced             bool
		flushEveryBatches int
	}{
		{
			name:              "LowRate",
			targetRateRecSec:  spec.SustainedLowRateRecordsPerSec,
			totalRecords:      max(spec.SustainedEnvelopeRecords*4, spec.SustainedLowRateRecordsPerSec*spec.SustainedWindowMS/1000),
			paced:             true,
			flushEveryBatches: 2,
		},
		{
			name:              "HighRate",
			targetRateRecSec:  spec.SustainedHighRateRecordsPerSec,
			totalRecords:      max(spec.SustainedEnvelopeRecords*4, spec.SustainedHighRateRecordsPerSec*spec.SustainedWindowMS/1000),
			paced:             true,
			flushEveryBatches: 4,
		},
		{
			name:              "UnpacedMax",
			targetRateRecSec:  0,
			totalRecords:      spec.SustainedUnpacedRecords,
			paced:             false,
			flushEveryBatches: 10,
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			envelopeCount := max(2, tc.totalRecords/spec.SustainedEnvelopeRecords)
			recordsPerIter := envelopeCount * spec.SustainedEnvelopeRecords

			rng := rand.New(rand.NewPCG(spec.Seed, uint64(tc.targetRateRecSec+17)))
			envelopes := make([]*model.DecodedEnvelope, envelopeCount)
			var rawBytesPerIter int64
			for index := range envelopeCount {
				ts := benchReferenceTime.Add(time.Duration(index*250) * time.Millisecond)
				env := buildMixedTelemetryEnvelope(rng, ts, index, spec.SustainedEnvelopeRecords)
				envelopes[index] = env
				rawBytes, err := measureEnvelopeRawBytes(env)
				if err != nil {
					b.Fatalf("measure envelope raw bytes: %v", err)
				}
				rawBytesPerIter += rawBytes
			}

			// Open one active store and run configured warmup writes before timing.
			ctx := context.Background()
			store, dataDir := openBenchStore(b, 14, false, time.Hour)
			var totalRawBytes int64
			for index := range spec.WarmupIterations {
				warmEnv := cloneEnvelopeWithIterIDs(envelopes[index%len(envelopes)], 0, index)
				if err := store.Ingest(ctx, warmEnv); err != nil {
					b.Fatalf("warmup ingest: %v", err)
				}
				rawBytes, err := measureEnvelopeRawBytes(warmEnv)
				if err != nil {
					b.Fatalf("measure warmup envelope raw bytes: %v", err)
				}
				totalRawBytes += rawBytes
			}
			if spec.WarmupIterations > 0 {
				if err := store.Flush(ctx); err != nil {
					b.Fatalf("warmup flush: %v", err)
				}
			}

			var pacingInterval time.Duration
			if tc.paced && tc.targetRateRecSec > 0 {
				pacingInterval = time.Duration(float64(spec.SustainedEnvelopeRecords) / float64(tc.targetRateRecSec) * float64(time.Second))
			}
			var pacedWindow time.Duration
			if tc.paced && pacingInterval > 0 {
				pacedWindow = time.Duration(envelopeCount) * pacingInterval
			}

			memTracker := newPeakMemoryTracker()
			latencies := make([]time.Duration, 0, b.N*(envelopeCount/tc.flushEveryBatches+1))
			var totalWall time.Duration
			var totalRecordsCommitted int64

			b.SetBytes(rawBytesPerIter)
			b.ReportAllocs()
			b.ResetTimer()

			for iter := range b.N {
				iterStart := time.Now()
				nextSend := iterStart
				var batchWork time.Duration

				for index, env := range envelopes {
					if tc.paced && index > 0 {
						nextSend = nextSend.Add(pacingInterval)
						if sleep := time.Until(nextSend); sleep > 0 {
							time.Sleep(sleep)
						}
					}

					iterEnv := cloneEnvelopeWithIterIDs(env, iter+1, index)
					opStart := time.Now()
					if err := store.Ingest(ctx, iterEnv); err != nil {
						b.Fatalf("ingest envelope %d: %v", index, err)
					}
					batchWork += time.Since(opStart)

					isFlushBoundary := (index+1)%tc.flushEveryBatches == 0 || index == len(envelopes)-1
					if isFlushBoundary {
						flushStart := time.Now()
						if err := store.Flush(ctx); err != nil {
							b.Fatalf("flush at envelope %d: %v", index, err)
						}
						batchWork += time.Since(flushStart)
						latencies = append(latencies, batchWork)
						batchWork = 0
					}
				}

				if tc.paced && pacedWindow > 0 {
					if remaining := time.Until(iterStart.Add(pacedWindow)); remaining > 0 {
						time.Sleep(remaining)
					}
				}

				totalWall += time.Since(iterStart)
				totalRecordsCommitted += int64(recordsPerIter)
				totalRawBytes += rawBytesPerIter
				memTracker.sample()
			}

			b.StopTimer()
			diskBytes, err := directorySizeBytes(dataDir)
			if err != nil {
				b.Fatalf("measure disk bytes: %v", err)
			}
			reportLatencyMetrics(b, latencies)
			if totalWall > 0 {
				b.ReportMetric(float64(totalRecordsCommitted)/totalWall.Seconds(), "records/s")
			}
			reportDiskAmplification(b, diskBytes, totalRawBytes)
			memTracker.finishAndReport(b)
		})
	}
}

type historicalReadFixture struct {
	store          *Store
	from           time.Time
	to             time.Time
	knownTraceIDs  []string
	missingTraceID string
	rawBytes       int64
	diskBytes      int64
}

func buildHistoricalReadFixture(b *testing.B, spec benchProfileSpec) historicalReadFixture {
	b.Helper()
	ctx := context.Background()
	store, dataDir := openBenchStore(b, spec.ConcurrentReadDays+14, false, time.Hour)

	rng := rand.New(rand.NewPCG(spec.Seed+101, 0xabcdef1234567890))
	days := spec.ConcurrentReadDays
	firstDay := benchReferenceTime.AddDate(0, 0, -(days - 1))
	knownTraceIDs := make([]string, 0, days*spec.ConcurrentReadTracesPerDay)
	var totalRawBytes int64

	for dayOffset := range days {
		dayBase := firstDay.AddDate(0, 0, dayOffset)

		// Metrics for the day.
		for bucket := range spec.ConcurrentReadMetricBuckets {
			ts := dayBase.Add(time.Duration(bucket*10) * time.Second)
			samples := make([]model.MetricSample, 0, spec.ConcurrentReadMetricSeries*2)
			for series := range spec.ConcurrentReadMetricSeries {
				for repeat := range 2 {
					samples = append(samples, model.MetricSample{
						Timestamp:   ts,
						ProjectID:   benchProjectID,
						Name:        "http.server.request.duration",
						Type:        model.MetricTypeDistribution,
						Value:       float64((series*11+repeat*7+bucket*5)%240) + 1.0,
						Unit:        "millisecond",
						Service:     benchServices[series%len(benchServices)],
						ServerID:    fmt.Sprintf("node-%02d", series%16),
						Environment: "prod",
						Release:     "v2.4.0",
						Attributes: map[string]any{
							"region":     benchRegions[(series/16)%len(benchRegions)],
							"http.route": benchRoutes[(series/32)%len(benchRoutes)],
						},
					})
				}
			}
			env := &model.DecodedEnvelope{
				ProjectID: benchProjectID,
				SentAt:    ts,
				Metrics:   samples,
			}
			rawBytes, err := measureEnvelopeRawBytes(env)
			if err != nil {
				b.Fatalf("measure metric envelope: %v", err)
			}
			totalRawBytes += rawBytes
			if err := store.Ingest(ctx, env); err != nil {
				b.Fatalf("ingest historical metrics day %d: %v", dayOffset, err)
			}
		}

		// Correlated traces (transactions + logs + error events) and general logs.
		logs := make([]model.LogRecord, 0, spec.ConcurrentReadLogsPerDay+spec.ConcurrentReadTracesPerDay)
		transactions := make([]model.TransactionRecord, 0, spec.ConcurrentReadTracesPerDay)
		events := make([]model.EventRecord, 0, spec.ConcurrentReadTracesPerDay/4+1)

		for traceIdx := range spec.ConcurrentReadTracesPerDay {
			traceID := fmt.Sprintf("a1%014x%016x", uint64(dayOffset+1), uint64(traceIdx+1))
			knownTraceIDs = append(knownTraceIDs, traceID)
			ts := dayBase.Add(time.Duration(traceIdx*5) * time.Second)
			eventID := fmt.Sprintf("t1%014x%016x", uint64(dayOffset+1), uint64(traceIdx+1))
			spanID := fmt.Sprintf("%016x", uint64(dayOffset*1000+traceIdx+1))
			route := benchRoutes[traceIdx%len(benchRoutes)]
			service := benchServices[traceIdx%len(benchServices)]
			region := benchRegions[traceIdx%len(benchRegions)]

			transactions = append(transactions, model.TransactionRecord{
				EventID:     eventID,
				TraceID:     traceID,
				SpanID:      spanID,
				Timestamp:   ts,
				ProjectID:   benchProjectID,
				Name:        route,
				Op:          "http.server",
				Status:      "ok",
				DurationMs:  15.0 + float64(rng.IntN(220)),
				Service:     service,
				ServerID:    fmt.Sprintf("node-%02d", traceIdx%16),
				Environment: "prod",
				Release:     "v2.4.0",
				SpanCount:   8,
				Tags:        map[string]string{"region": region},
				RawPayload:  json.RawMessage(fmt.Sprintf(`{"event_id":%q,"type":"transaction","transaction":%q}`, eventID, route)),
			})
			logs = append(logs, model.LogRecord{
				Timestamp:   ts.Add(20 * time.Millisecond),
				ProjectID:   benchProjectID,
				Level:       "info",
				Severity:    9,
				Service:     service,
				ServerID:    fmt.Sprintf("node-%02d", traceIdx%16),
				Environment: "prod",
				Release:     "v2.4.0",
				TraceID:     traceID,
				SpanID:      spanID,
				Body:        fmt.Sprintf("trace request completed route=%s region=%s shard=%d", route, region, traceIdx%32),
				Attributes:  map[string]any{"region": region, "http.route": route},
			})
			if traceIdx%4 == 0 {
				errEventID := fmt.Sprintf("e1%014x%016x", uint64(dayOffset+1), uint64(traceIdx+1))
				groupBucket := traceIdx % 6
				events = append(events, model.EventRecord{
					EventID:        errEventID,
					GroupID:        fmt.Sprintf("hist-group-%02d", groupBucket),
					Timestamp:      ts.Add(35 * time.Millisecond),
					ProjectID:      benchProjectID,
					Level:          "error",
					Service:        service,
					ServerID:       fmt.Sprintf("node-%02d", traceIdx%16),
					Environment:    "prod",
					Release:        "v2.4.0",
					Title:          fmt.Sprintf("MatchTimeoutError: shard %d", groupBucket),
					Culprit:        "internal/match/worker.go:88",
					ExceptionType:  "MatchTimeoutError",
					ExceptionValue: "downstream reply timeout",
					TraceID:        traceID,
					Tags:           map[string]string{"region": region},
					RawPayload:     json.RawMessage(fmt.Sprintf(`{"event_id":%q,"level":"error","message":"timeout"}`, errEventID)),
				})
			}
		}

		for logIdx := range spec.ConcurrentReadLogsPerDay {
			level := benchLevels[(dayOffset+logIdx)%len(benchLevels)]
			service := benchServices[(dayOffset+logIdx)%len(benchServices)]
			region := benchRegions[(dayOffset+logIdx)%len(benchRegions)]
			shard := (dayOffset*spec.ConcurrentReadLogsPerDay + logIdx) % 64
			logs = append(logs, model.LogRecord{
				Timestamp:   dayBase.Add(time.Duration(logIdx*3) * time.Second),
				ProjectID:   benchProjectID,
				Level:       level,
				Severity:    severityForLevel(level),
				Service:     service,
				ServerID:    fmt.Sprintf("node-%02d", logIdx%16),
				Environment: "prod",
				Release:     "v2.4.0",
				Body:        formatBenchLogBody((dayOffset+logIdx)%len(benchLogTemplates), shard, region, logIdx, rng),
				Attributes:  map[string]any{"region": region, "shard": fmt.Sprintf("%d", shard)},
			})
		}

		env := &model.DecodedEnvelope{
			ProjectID:    benchProjectID,
			SentAt:       dayBase,
			Logs:         logs,
			Transactions: transactions,
			Events:       events,
		}
		rawBytes, err := measureEnvelopeRawBytes(env)
		if err != nil {
			b.Fatalf("measure historical envelope: %v", err)
		}
		totalRawBytes += rawBytes
		if err := store.Ingest(ctx, env); err != nil {
			b.Fatalf("ingest historical day %d: %v", dayOffset, err)
		}
		if err := store.Flush(ctx); err != nil {
			b.Fatalf("flush historical day %d: %v", dayOffset, err)
		}
	}

	// Seal all historical days prior to benchReferenceTime's UTC day.
	if err := store.RunMaintenance(ctx, benchReferenceTime, nil); err != nil {
		b.Fatalf("seal historical fixture: %v", err)
	}

	diskBytes, err := directorySizeBytes(dataDir)
	if err != nil {
		b.Fatalf("measure historical fixture disk bytes: %v", err)
	}

	return historicalReadFixture{
		store:          store,
		from:           firstDay.Add(-time.Minute),
		to:             benchReferenceTime.Add(2 * time.Hour),
		knownTraceIDs:  knownTraceIDs,
		missingTraceID: "ffffffffffffffffffffffffffffffff",
		rawBytes:       totalRawBytes,
		diskBytes:      diskBytes,
	}
}

func runHistoricalReadOp(ctx context.Context, fixture historicalReadFixture, opSeq int) error {
	switch opSeq % 6 {
	case 0:
		res, err := fixture.store.QueryMetrics(ctx, model.MetricQuery{
			Project:      benchProjectSlug,
			Name:         "http.server.request.duration",
			From:         fixture.from,
			To:           fixture.to,
			Step:         time.Hour,
			Aggregations: []string{"avg", "p95", "p99"},
			GroupBy:      []string{"region"},
		})
		if err != nil {
			return err
		}
		if len(res.Series) == 0 {
			return errors.New("expected non-empty historical metric series")
		}
		return nil
	case 1:
		page, err := fixture.store.QueryLogs(ctx, model.LogQuery{
			Project: benchProjectSlug,
			From:    fixture.from,
			To:      fixture.to,
			Search:  "timeout reconnect",
			Limit:   50,
		})
		if err != nil {
			return err
		}
		if len(page.Logs) == 0 {
			return errors.New("expected matching historical logs")
		}
		return nil
	case 2:
		traceID := fixture.knownTraceIDs[opSeq%len(fixture.knownTraceIDs)]
		bundle, err := fixture.store.GetTrace(ctx, traceID)
		if err != nil {
			return err
		}
		if len(bundle.Transactions) == 0 {
			return fmt.Errorf("expected transactions for trace %s", traceID)
		}
		return nil
	case 3:
		_, err := fixture.store.GetTrace(ctx, fixture.missingTraceID)
		if !errors.Is(err, ErrNotFound) {
			return fmt.Errorf("expected ErrNotFound for missing trace, got %v", err)
		}
		return nil
	case 4:
		page, err := fixture.store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
			Project: benchProjectSlug,
			From:    fixture.from,
			To:      fixture.to,
			Limit:   25,
		})
		if err != nil {
			return err
		}
		if len(page.Traces) == 0 {
			return errors.New("expected historical trace summaries")
		}
		return nil
	default:
		issues, err := fixture.store.ListIssues(ctx, model.IssueQuery{
			Project: benchProjectSlug,
			Limit:   25,
		})
		if err != nil {
			return err
		}
		if len(issues) == 0 {
			return errors.New("expected historical issues")
		}
		return nil
	}
}

// BenchmarkStorageConcurrentHistoricalReads measures concurrent historical
// multi-partition reads (metrics, FTS5 logs, trace hits & misses, trace
// summaries, and issues) both in isolation and concurrently with live ingest.
func BenchmarkStorageConcurrentHistoricalReads(b *testing.B) {
	spec := loadBenchProfileSpec(b)
	fixture := buildHistoricalReadFixture(b, spec)
	ctx := context.Background()

	runVariant := func(b *testing.B, withLiveIngest bool) {
		for warmupIdx := range spec.WarmupIterations * 6 {
			if err := runHistoricalReadOp(ctx, fixture, warmupIdx); err != nil {
				b.Fatalf("warmup read op %d: %v", warmupIdx, err)
			}
		}

		var writerCancel context.CancelFunc
		var writerWG sync.WaitGroup
		var writerErr atomic.Value

		if withLiveIngest {
			writerCtx, cancel := context.WithCancel(ctx)
			writerCancel = cancel
			writerWG.Go(func() {
				writerRng := rand.New(rand.NewPCG(spec.Seed+555, 0x13579bdf))
				seq := 100000
				ticker := time.NewTicker(10 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-writerCtx.Done():
						return
					case <-ticker.C:
						env := buildMixedTelemetryEnvelope(writerRng, benchReferenceTime.Add(time.Duration(seq%3600)*time.Second), seq, 25)
						seq++
						if err := fixture.store.Ingest(writerCtx, env); err != nil && !errors.Is(err, context.Canceled) {
							writerErr.Store(err)
							return
						}
					}
				}
			})
		}

		memTracker := newPeakMemoryTracker()
		allLatencies := make([]time.Duration, 0, b.N*spec.ConcurrentReadOpsPerIter)
		var totalQueries int64

		b.ReportAllocs()
		b.ResetTimer()
		wallStart := time.Now()

		for iter := range b.N {
			workers := spec.ConcurrentReaders
			opsTotal := spec.ConcurrentReadOpsPerIter
			workerLatencies := make([][]time.Duration, workers)
			errCh := make(chan error, workers)

			var wg sync.WaitGroup
			for workerID := range workers {
				wg.Add(1)
				go func(id int) {
					defer wg.Done()
					local := make([]time.Duration, 0, opsTotal/workers+1)
					for op := id; op < opsTotal; op += workers {
						opStart := time.Now()
						if err := runHistoricalReadOp(ctx, fixture, iter*opsTotal+op); err != nil {
							errCh <- err
							return
						}
						local = append(local, time.Since(opStart))
					}
					workerLatencies[id] = local
				}(workerID)
			}
			wg.Wait()
			close(errCh)
			if err := <-errCh; err != nil {
				b.Fatalf("concurrent historical read failed: %v", err)
			}
			for _, slice := range workerLatencies {
				allLatencies = append(allLatencies, slice...)
				totalQueries += int64(len(slice))
			}
			memTracker.sample()
		}

		wallElapsed := time.Since(wallStart)
		b.StopTimer()

		if writerCancel != nil {
			writerCancel()
			writerWG.Wait()
			if rawErr := writerErr.Load(); rawErr != nil {
				b.Fatalf("background ingest failed: %v", rawErr)
			}
			if err := fixture.store.Flush(ctx); err != nil {
				b.Fatalf("flush after concurrent ingest: %v", err)
			}
		}

		reportLatencyMetrics(b, allLatencies)
		if wallElapsed > 0 {
			b.ReportMetric(float64(totalQueries)/wallElapsed.Seconds(), "queries/s")
		}
		reportDiskAmplification(b, fixture.diskBytes, fixture.rawBytes)
		memTracker.finishAndReport(b)
	}

	b.Run("ReadOnly", func(b *testing.B) {
		runVariant(b, false)
	})
	b.Run("ReadUnderIngest", func(b *testing.B) {
		runVariant(b, true)
	})
}

// BenchmarkStorageLogSearch builds a deterministic 30-day multi-partition log
// store (29 sealed historical days plus 1 active day) and measures both FTS5
// text search and structured attribute/level queries across 1, 7, and 30 days.
func BenchmarkStorageLogSearch(b *testing.B) {
	spec := loadBenchProfileSpec(b)
	ctx := context.Background()

	store, dataDir := openBenchStore(b, spec.LogSearchDays+30, false, time.Hour)
	rng := rand.New(rand.NewPCG(spec.Seed+202, 0xfeedfacecafebeef))
	firstDay := benchReferenceTime.AddDate(0, 0, -(spec.LogSearchDays - 1))
	var totalRawBytes int64

	rareMatchStride := max(1, spec.LogSearchLogsPerDay/2)
	for dayOffset := range spec.LogSearchDays {
		dayBase := firstDay.AddDate(0, 0, dayOffset)
		logs := make([]model.LogRecord, 0, spec.LogSearchLogsPerDay)
		for logIdx := range spec.LogSearchLogsPerDay {
			level := benchLevels[(dayOffset+logIdx)%len(benchLevels)]
			service := benchServices[(dayOffset+logIdx)%len(benchServices)]
			region := benchRegions[(dayOffset+logIdx)%len(benchRegions)]
			shard := (dayOffset*spec.LogSearchLogsPerDay + logIdx) % 128
			body := formatBenchLogBody((dayOffset+logIdx)%len(benchLogTemplates), shard, region, logIdx, rng)
			if logIdx%rareMatchStride == 0 {
				body += " deadlock_recovery_sentinel"
			}
			logs = append(logs, model.LogRecord{
				Timestamp:   dayBase.Add(time.Duration(logIdx*10) * time.Second),
				ProjectID:   benchProjectID,
				Level:       level,
				Severity:    severityForLevel(level),
				Service:     service,
				ServerID:    fmt.Sprintf("node-%02d", logIdx%32),
				Environment: "prod",
				Release:     fmt.Sprintf("v2.%d.0", dayOffset%5),
				TraceID:     fmt.Sprintf("b2%014x%016x", uint64(dayOffset+1), uint64(logIdx+1)),
				Body:        body,
				Attributes: map[string]any{
					"region":     region,
					"shard":      fmt.Sprintf("%d", shard),
					"http.route": benchRoutes[(dayOffset+logIdx)%len(benchRoutes)],
				},
			})
		}
		env := &model.DecodedEnvelope{
			ProjectID: benchProjectID,
			SentAt:    dayBase,
			Logs:      logs,
		}
		rawBytes, err := measureEnvelopeRawBytes(env)
		if err != nil {
			b.Fatalf("measure log fixture envelope: %v", err)
		}
		totalRawBytes += rawBytes
		if err := store.Ingest(ctx, env); err != nil {
			b.Fatalf("ingest log search day %d: %v", dayOffset, err)
		}
		if err := store.Flush(ctx); err != nil {
			b.Fatalf("flush log search day %d: %v", dayOffset, err)
		}
	}

	if err := store.RunMaintenance(ctx, benchReferenceTime, nil); err != nil {
		b.Fatalf("seal 30d log fixture: %v", err)
	}
	diskBytes, err := directorySizeBytes(dataDir)
	if err != nil {
		b.Fatalf("measure 30d log fixture disk bytes: %v", err)
	}

	queryEnd := benchReferenceTime.Add(12 * time.Hour)
	windows := []struct {
		label string
		days  int
	}{
		{label: "1d", days: 1},
		{label: "7d", days: 7},
		{label: "30d", days: 30},
	}

	runQueryBench := func(b *testing.B, query model.LogQuery) {
		for range spec.WarmupIterations {
			page, queryErr := store.QueryLogs(ctx, query)
			if queryErr != nil {
				b.Fatalf("warmup QueryLogs: %v", queryErr)
			}
			if len(page.Logs) == 0 {
				b.Fatal("warmup QueryLogs returned no matches")
			}
		}

		memTracker := newPeakMemoryTracker()
		latencies := make([]time.Duration, 0, b.N)

		b.ReportAllocs()
		b.ResetTimer()
		wallStart := time.Now()

		for iter := range b.N {
			opStart := time.Now()
			page, queryErr := store.QueryLogs(ctx, query)
			if queryErr != nil {
				b.Fatalf("QueryLogs: %v", queryErr)
			}
			if len(page.Logs) == 0 {
				b.Fatal("QueryLogs returned no matches")
			}
			latencies = append(latencies, time.Since(opStart))
			memTracker.samplePeriodic(iter, 16)
		}

		wallElapsed := time.Since(wallStart)
		b.StopTimer()

		reportLatencyMetrics(b, latencies)
		if wallElapsed > 0 {
			b.ReportMetric(float64(b.N)/wallElapsed.Seconds(), "queries/s")
		}
		reportDiskAmplification(b, diskBytes, totalRawBytes)
		memTracker.finishAndReport(b)
	}

	for _, win := range windows {
		from := benchReferenceTime.AddDate(0, 0, -(win.days - 1)).Add(-time.Minute)

		b.Run("FTS_"+win.label, func(b *testing.B) {
			runQueryBench(b, model.LogQuery{
				Project: benchProjectSlug,
				From:    from,
				To:      queryEnd,
				Search:  "deadlock_recovery_sentinel",
				Limit:   100,
			})
		})

		b.Run("Structured_"+win.label, func(b *testing.B) {
			runQueryBench(b, model.LogQuery{
				Project:    benchProjectSlug,
				From:       from,
				To:         queryEnd,
				Levels:     []string{"error", "warn"},
				Service:    "matchmaker",
				Attributes: map[string]string{"region": "us-east-1"},
				Limit:      100,
			})
		})
	}
}

// BenchmarkStorageLogSearchUnsealed measures rare, absent, and common FTS5
// phrases over a half-day window on a single unsealed, multi-segment partition
// written across many flushes.
func BenchmarkStorageLogSearchUnsealed(b *testing.B) {
	spec := loadBenchProfileSpec(b)
	ctx := context.Background()

	store, dataDir := openBenchStore(b, 14, false, time.Hour)
	dayBase := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	totalRows := max(spec.UnsealedLogSearchRows, 100)
	flushes := max(spec.UnsealedLogSearchFlushes, 4)
	rowsPerFlush := max(1, totalRows/flushes)
	span := 12 * time.Hour
	step := span / time.Duration(totalRows)
	if step <= 0 {
		step = time.Millisecond
	}

	windowFrom := dayBase
	windowTo := dayBase.Add(6 * time.Hour)
	rareIndices := map[int]struct{}{
		totalRows / 10: {},
		totalRows / 6:  {},
		totalRows / 4:  {},
		totalRows / 3:  {},
	}

	var totalRawBytes int64
	written := 0
	for flushIndex := range flushes {
		batchSize := rowsPerFlush
		if flushIndex == flushes-1 {
			batchSize = totalRows - written
		}
		if batchSize <= 0 {
			break
		}
		logs := make([]model.LogRecord, 0, batchSize)
		for offset := range batchSize {
			rowIndex := written + offset
			level := benchLevels[rowIndex%len(benchLevels)]
			service := benchServices[rowIndex%len(benchServices)]
			body := fmt.Sprintf("upstream dependency returned status for request %d shard %d", rowIndex, rowIndex%64)
			if _, isRare := rareIndices[rowIndex]; isRare {
				body += " purple walrus dance"
			}
			logs = append(logs, model.LogRecord{
				Timestamp:   dayBase.Add(time.Duration(rowIndex) * step),
				ProjectID:   benchProjectID,
				Level:       level,
				Severity:    severityForLevel(level),
				Service:     service,
				ServerID:    fmt.Sprintf("node-%02d", rowIndex%16),
				Environment: "prod",
				Release:     "v2.4.0",
				Body:        body,
				Attributes: map[string]any{
					"region": benchRegions[rowIndex%len(benchRegions)],
					"shard":  fmt.Sprintf("%d", rowIndex%64),
				},
			})
		}
		written += batchSize
		env := &model.DecodedEnvelope{
			ProjectID: benchProjectID,
			SentAt:    dayBase,
			Logs:      logs,
		}
		rawBytes, err := measureEnvelopeRawBytes(env)
		if err != nil {
			b.Fatalf("measure unsealed log envelope: %v", err)
		}
		totalRawBytes += rawBytes
		if err := store.Ingest(ctx, env); err != nil {
			b.Fatalf("ingest unsealed log flush %d: %v", flushIndex, err)
		}
		if err := store.Flush(ctx); err != nil {
			b.Fatalf("flush unsealed log flush %d: %v", flushIndex, err)
		}
	}

	_, segments := logSearchIndexSegments(b, store, dayBase.Format(dayLayout))
	if segments <= 1 {
		b.Fatalf("expected unsealed partition to have > 1 FTS segment, got %d", segments)
	}

	diskBytes, err := directorySizeBytes(dataDir)
	if err != nil {
		b.Fatalf("measure unsealed log fixture disk bytes: %v", err)
	}

	cases := []struct {
		name        string
		search      string
		wantMatches int
		wantHasMore bool
	}{
		{
			name:        "RarePhrase",
			search:      `"purple walrus dance"`,
			wantMatches: len(rareIndices),
			wantHasMore: false,
		},
		{
			name:        "AbsentPhrase",
			search:      `"zebra absent phrase"`,
			wantMatches: 0,
			wantHasMore: false,
		},
		{
			name:        "CommonPhrase",
			search:      `"upstream dependency"`,
			wantMatches: 20,
			wantHasMore: true,
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			query := model.LogQuery{
				Project: benchProjectSlug,
				From:    windowFrom,
				To:      windowTo,
				Search:  tc.search,
				Limit:   20,
			}
			for range spec.WarmupIterations {
				page, queryErr := store.QueryLogs(ctx, query)
				if queryErr != nil {
					b.Fatalf("warmup QueryLogs(%s): %v", tc.name, queryErr)
				}
				if len(page.Logs) != tc.wantMatches || page.HasMore != tc.wantHasMore {
					b.Fatalf("warmup QueryLogs(%s): got len=%d hasMore=%v, want len=%d hasMore=%v",
						tc.name, len(page.Logs), page.HasMore, tc.wantMatches, tc.wantHasMore)
				}
			}

			memTracker := newPeakMemoryTracker()
			latencies := make([]time.Duration, 0, b.N)

			b.ReportAllocs()
			b.ResetTimer()
			wallStart := time.Now()

			for iter := range b.N {
				opStart := time.Now()
				page, queryErr := store.QueryLogs(ctx, query)
				if queryErr != nil {
					b.Fatalf("QueryLogs(%s): %v", tc.name, queryErr)
				}
				if len(page.Logs) != tc.wantMatches || page.HasMore != tc.wantHasMore {
					b.Fatalf("QueryLogs(%s): got len=%d hasMore=%v, want len=%d hasMore=%v",
						tc.name, len(page.Logs), page.HasMore, tc.wantMatches, tc.wantHasMore)
				}
				latencies = append(latencies, time.Since(opStart))
				memTracker.samplePeriodic(iter, 16)
			}

			wallElapsed := time.Since(wallStart)
			b.StopTimer()

			reportLatencyMetrics(b, latencies)
			if wallElapsed > 0 {
				b.ReportMetric(float64(b.N)/wallElapsed.Seconds(), "queries/s")
			}
			reportDiskAmplification(b, diskBytes, totalRawBytes)
			memTracker.finishAndReport(b)
		})
	}
}

// BenchmarkStorageHighCardinalityMetrics measures ingestion, grouped quantile
// queries, filtered queries, and metadata listing at high series cardinality.
func BenchmarkStorageHighCardinalityMetrics(b *testing.B) {
	spec := loadBenchProfileSpec(b)
	ctx := context.Background()

	// Pre-build deterministic high-cardinality bucket envelopes once.
	bucketEnvelopes := make([]*model.DecodedEnvelope, spec.HighCardBuckets)
	var totalRawBytes int64
	samplesPerIter := spec.HighCardSeries * spec.HighCardBuckets * spec.HighCardSamplesPerBucket

	for bucket := range spec.HighCardBuckets {
		ts := benchReferenceTime.Add(time.Duration(bucket*10) * time.Second)
		samples := make([]model.MetricSample, 0, spec.HighCardSeries*spec.HighCardSamplesPerBucket)
		for series := range spec.HighCardSeries {
			for repeat := range spec.HighCardSamplesPerBucket {
				samples = append(samples, model.MetricSample{
					Timestamp:   ts,
					ProjectID:   benchProjectID,
					Name:        "game.match.tick.duration",
					Type:        model.MetricTypeDistribution,
					Value:       float64((series*13+repeat*17+bucket*7)%400) + 0.5,
					Unit:        "millisecond",
					Service:     benchServices[series%len(benchServices)],
					ServerID:    fmt.Sprintf("node-%02d", series%64),
					Environment: "prod",
					Release:     "v2.4.0",
					Attributes: map[string]any{
						"region":     benchRegions[(series/64)%len(benchRegions)],
						"http.route": benchRoutes[(series/256)%len(benchRoutes)],
						"shard":      fmt.Sprintf("shard-%04d", series),
					},
				})
			}
		}
		env := &model.DecodedEnvelope{
			ProjectID: benchProjectID,
			SentAt:    ts,
			Metrics:   samples,
		}
		rawBytes, err := measureEnvelopeRawBytes(env)
		if err != nil {
			b.Fatalf("measure high-cardinality envelope: %v", err)
		}
		totalRawBytes += rawBytes
		bucketEnvelopes[bucket] = env
	}

	b.Run("Ingest", func(b *testing.B) {
		if spec.WarmupIterations > 0 {
			warmStore, _ := openBenchStore(b, 14, false, time.Hour)
			for warmupIdx := range spec.WarmupIterations {
				if err := warmStore.Ingest(ctx, bucketEnvelopes[warmupIdx%len(bucketEnvelopes)]); err != nil {
					b.Fatalf("warmup high-card ingest: %v", err)
				}
				if err := warmStore.Flush(ctx); err != nil {
					b.Fatalf("warmup high-card flush: %v", err)
				}
			}
			_ = warmStore.Close()
		}

		memTracker := newPeakMemoryTracker()
		latencies := make([]time.Duration, 0, b.N*len(bucketEnvelopes))
		var totalWall time.Duration
		var lastDiskBytes int64

		b.SetBytes(totalRawBytes)
		b.ReportAllocs()
		b.ResetTimer()

		for range b.N {
			b.StopTimer()
			store, dataDir := openBenchStore(b, 14, false, time.Hour)
			b.StartTimer()

			iterStart := time.Now()
			for _, env := range bucketEnvelopes {
				opStart := time.Now()
				if err := store.Ingest(ctx, env); err != nil {
					b.Fatalf("high-card ingest: %v", err)
				}
				if err := store.Flush(ctx); err != nil {
					b.Fatalf("high-card flush: %v", err)
				}
				latencies = append(latencies, time.Since(opStart))
			}
			totalWall += time.Since(iterStart)
			memTracker.sample()

			b.StopTimer()
			diskBytes, err := directorySizeBytes(dataDir)
			if err != nil {
				b.Fatalf("measure high-card disk bytes: %v", err)
			}
			lastDiskBytes = diskBytes
			if err := store.Close(); err != nil {
				b.Fatalf("close high-card store: %v", err)
			}
			b.StartTimer()
		}

		b.StopTimer()
		reportLatencyMetrics(b, latencies)
		if totalWall > 0 {
			b.ReportMetric(float64(int64(b.N)*int64(samplesPerIter))/totalWall.Seconds(), "samples/s")
		}
		reportDiskAmplification(b, lastDiskBytes, totalRawBytes)
		memTracker.finishAndReport(b)
	})

	// Build one populated high-cardinality store shared by the read subbenchmarks.
	readStore, readDataDir := openBenchStore(b, 14, false, time.Hour)
	for _, env := range bucketEnvelopes {
		if err := readStore.Ingest(ctx, env); err != nil {
			b.Fatalf("setup high-card read store: %v", err)
		}
		if err := readStore.Flush(ctx); err != nil {
			b.Fatalf("flush high-card read store: %v", err)
		}
	}
	readDiskBytes, err := directorySizeBytes(readDataDir)
	if err != nil {
		b.Fatalf("measure high-card read store disk bytes: %v", err)
	}

	from := benchReferenceTime.Add(-time.Minute)
	to := benchReferenceTime.Add(time.Duration(spec.HighCardBuckets*10) * time.Second).Add(time.Minute)

	runMetricRead := func(b *testing.B, fn func() error) {
		for range spec.WarmupIterations {
			if err := fn(); err != nil {
				b.Fatalf("warmup high-card query: %v", err)
			}
		}

		memTracker := newPeakMemoryTracker()
		latencies := make([]time.Duration, 0, b.N)

		b.ReportAllocs()
		b.ResetTimer()
		wallStart := time.Now()

		for iter := range b.N {
			opStart := time.Now()
			if err := fn(); err != nil {
				b.Fatalf("high-card query: %v", err)
			}
			latencies = append(latencies, time.Since(opStart))
			memTracker.samplePeriodic(iter, 16)
		}

		wallElapsed := time.Since(wallStart)
		b.StopTimer()

		reportLatencyMetrics(b, latencies)
		if wallElapsed > 0 {
			b.ReportMetric(float64(b.N)/wallElapsed.Seconds(), "queries/s")
		}
		reportDiskAmplification(b, readDiskBytes, totalRawBytes)
		memTracker.finishAndReport(b)
	}

	b.Run("QueryGroupedQuantiles", func(b *testing.B) {
		query := model.MetricQuery{
			Project:      benchProjectSlug,
			Name:         "game.match.tick.duration",
			From:         from,
			To:           to,
			Step:         time.Minute,
			Aggregations: []string{"avg", "p95", "p99"},
			GroupBy:      []string{"server_id"},
		}
		runMetricRead(b, func() error {
			res, queryErr := readStore.QueryMetrics(ctx, query)
			if queryErr != nil {
				return queryErr
			}
			if len(res.Series) == 0 {
				return errors.New("expected grouped series")
			}
			return nil
		})
	})

	b.Run("QueryFilteredSeries", func(b *testing.B) {
		query := model.MetricQuery{
			Project:      benchProjectSlug,
			Name:         "game.match.tick.duration",
			From:         from,
			To:           to,
			Step:         time.Minute,
			Aggregations: []string{"avg", "p95", "p99"},
			Where:        map[string]string{"region": "us-east-1"},
			GroupBy:      []string{"http.route"},
		}
		runMetricRead(b, func() error {
			res, queryErr := readStore.QueryMetrics(ctx, query)
			if queryErr != nil {
				return queryErr
			}
			if len(res.Series) == 0 {
				return errors.New("expected filtered series")
			}
			return nil
		})
	})

	b.Run("ListMetricNames", func(b *testing.B) {
		runMetricRead(b, func() error {
			names, queryErr := readStore.ListMetricNames(ctx, benchProjectSlug)
			if queryErr != nil {
				return queryErr
			}
			if len(names) == 0 || names[0].Series != spec.HighCardSeries {
				return fmt.Errorf("unexpected high-card series metadata: %+v", names)
			}
			return nil
		})
	})
}

type sealFixtureTemplate struct {
	dayEnvelopes     [][]*model.DecodedEnvelope
	dayClocks        []time.Time
	totalRawBytes    int64
	retainedRawBytes int64
	maintenanceNow   time.Time
	queryFrom        time.Time
	queryTo          time.Time
}

func buildSealFixtureTemplate(b *testing.B, spec benchProfileSpec) sealFixtureTemplate {
	b.Helper()
	totalPastDays := spec.SealExpiredPastDays + spec.SealRetainedPastDays
	totalDays := totalPastDays + 1 // past days + active today
	firstDay := benchReferenceTime.AddDate(0, 0, -totalPastDays)
	rng := rand.New(rand.NewPCG(spec.Seed+303, 0x1122334455667788))

	dayEnvelopes := make([][]*model.DecodedEnvelope, totalDays)
	dayClocks := make([]time.Time, totalDays)
	var totalRawBytes int64
	var retainedRawBytes int64

	for dayOffset := range totalDays {
		dayBase := firstDay.AddDate(0, 0, dayOffset)
		dayClocks[dayOffset] = dayBase.Truncate(24 * time.Hour).Add(23*time.Hour + 59*time.Minute)
		envelopes := make([]*model.DecodedEnvelope, 0, spec.SealMetricBucketsPerDay+1)
		var dayRawBytes int64

		logs := make([]model.LogRecord, 0, spec.SealLogsPerDay)
		for logIdx := range spec.SealLogsPerDay {
			level := benchLevels[(dayOffset+logIdx)%len(benchLevels)]
			service := benchServices[(dayOffset+logIdx)%len(benchServices)]
			region := benchRegions[(dayOffset+logIdx)%len(benchRegions)]
			shard := (dayOffset*spec.SealLogsPerDay + logIdx) % 64
			logs = append(logs, model.LogRecord{
				Timestamp:   dayBase.Add(time.Duration(logIdx*5) * time.Second),
				ProjectID:   benchProjectID,
				Level:       level,
				Severity:    severityForLevel(level),
				Service:     service,
				ServerID:    fmt.Sprintf("node-%02d", logIdx%16),
				Environment: "prod",
				Release:     "v2.4.0",
				TraceID:     fmt.Sprintf("c3%014x%016x", uint64(dayOffset+1), uint64(logIdx+1)),
				Body:        formatBenchLogBody((dayOffset+logIdx)%len(benchLogTemplates), shard, region, logIdx, rng),
				Attributes:  map[string]any{"region": region, "shard": fmt.Sprintf("%d", shard)},
			})
		}
		logEnv := &model.DecodedEnvelope{
			ProjectID: benchProjectID,
			SentAt:    dayBase,
			Logs:      logs,
		}
		rawBytes, err := measureEnvelopeRawBytes(logEnv)
		if err != nil {
			b.Fatalf("measure seal log envelope: %v", err)
		}
		dayRawBytes += rawBytes
		envelopes = append(envelopes, logEnv)

		for bucket := range spec.SealMetricBucketsPerDay {
			ts := dayBase.Add(time.Duration(bucket*10) * time.Second)
			samples := make([]model.MetricSample, 0, spec.SealMetricSeries)
			for series := range spec.SealMetricSeries {
				samples = append(samples, model.MetricSample{
					Timestamp:   ts,
					ProjectID:   benchProjectID,
					Name:        "http.server.request.duration",
					Type:        model.MetricTypeDistribution,
					Value:       float64((series*9+bucket*11)%200) + 1.0,
					Unit:        "millisecond",
					Service:     benchServices[series%len(benchServices)],
					ServerID:    fmt.Sprintf("node-%02d", series%16),
					Environment: "prod",
					Release:     "v2.4.0",
					Attributes:  map[string]any{"region": benchRegions[(series/16)%len(benchRegions)]},
				})
			}
			metricEnv := &model.DecodedEnvelope{
				ProjectID: benchProjectID,
				SentAt:    ts,
				Metrics:   samples,
			}
			metricRaw, err := measureEnvelopeRawBytes(metricEnv)
			if err != nil {
				b.Fatalf("measure seal metric envelope: %v", err)
			}
			dayRawBytes += metricRaw
			envelopes = append(envelopes, metricEnv)
		}

		totalRawBytes += dayRawBytes
		if dayOffset >= spec.SealExpiredPastDays {
			retainedRawBytes += dayRawBytes
		}
		dayEnvelopes[dayOffset] = envelopes
	}

	return sealFixtureTemplate{
		dayEnvelopes:     dayEnvelopes,
		dayClocks:        dayClocks,
		totalRawBytes:    totalRawBytes,
		retainedRawBytes: retainedRawBytes,
		maintenanceNow:   benchReferenceTime,
		queryFrom:        benchReferenceTime.Truncate(24 * time.Hour),
		queryTo:          benchReferenceTime.Add(2 * time.Hour),
	}
}

// BenchmarkStorageSealAndRetentionUnderLoad measures RunMaintenance sealing
// unsealed past daily partitions (10s -> 1m metric rollup, WAL checkpoint,
// optional VACUUM compaction) and pruning expired partitions while live
// ingestion and historical queries execute concurrently.
func BenchmarkStorageSealAndRetentionUnderLoad(b *testing.B) {
	spec := loadBenchProfileSpec(b)
	template := buildSealFixtureTemplate(b, spec)
	ctx := context.Background()

	runVariant := func(b *testing.B, compactOnSeal bool) {
		populateStore := func(tb testing.TB) (*Store, string) {
			tb.Helper()
			clock := newMutableTestClock(template.dayClocks[0])
			store, dataDir := openBenchStore(tb, spec.SealRetainedPastDays, compactOnSeal, 50*time.Millisecond, WithClock(clock.Now))
			for dayIdx, dayBatch := range template.dayEnvelopes {
				clock.Set(template.dayClocks[dayIdx])
				for _, env := range dayBatch {
					if err := store.Ingest(ctx, env); err != nil {
						tb.Fatalf("populate seal fixture: %v", err)
					}
				}
				if err := store.Flush(ctx); err != nil {
					tb.Fatalf("flush seal fixture day: %v", err)
				}
			}
			clock.Set(template.maintenanceNow.Truncate(24 * time.Hour).Add(23*time.Hour + 59*time.Minute))
			populatedDays, err := store.listPartitionDays()
			if err != nil {
				tb.Fatalf("list populated seal fixture days: %v", err)
			}
			if len(populatedDays) != len(template.dayEnvelopes) {
				tb.Fatalf("expected %d populated fixture partitions before maintenance, got %d (%v)",
					len(template.dayEnvelopes), len(populatedDays), populatedDays)
			}
			return store, dataDir
		}

		for range spec.WarmupIterations {
			warmStore, _ := populateStore(b)
			if err := warmStore.RunMaintenance(ctx, template.maintenanceNow, nil); err != nil {
				b.Fatalf("warmup maintenance: %v", err)
			}
			_ = warmStore.Close()
		}

		memTracker := newPeakMemoryTracker()
		maintLatencies := make([]time.Duration, 0, b.N)
		ingestLatencies := make([]time.Duration, 0, b.N*32)
		queryLatencies := make([]time.Duration, 0, b.N*32)
		var lastDiskBefore, lastDiskAfter, lastLiveRawBytes int64
		var totalWall time.Duration

		b.ReportAllocs()
		b.ResetTimer()

		for iter := range b.N {
			b.StopTimer()
			store, dataDir := populateStore(b)
			diskBefore, err := directorySizeBytes(dataDir)
			if err != nil {
				b.Fatalf("measure disk before maintenance: %v", err)
			}

			loadCtx, cancelLoad := context.WithCancel(ctx)
			var loadWG sync.WaitGroup
			var localIngestLatencies []time.Duration
			var localLiveRawBytes int64
			localQueryLatencies := make([][]time.Duration, 2)
			var loadErr atomic.Value

			// Background live writer targeting today's active partition.
			loadWG.Add(1)
			go func(seedOffset int) {
				defer loadWG.Done()
				rng := rand.New(rand.NewPCG(spec.Seed+700+uint64(seedOffset), 0xdeadbeef))
				seq := 500000 + seedOffset*10000
				ticker := time.NewTicker(5 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-loadCtx.Done():
						return
					case <-ticker.C:
						env := buildMixedTelemetryEnvelope(rng, template.maintenanceNow.Add(time.Duration(seq%3600)*time.Second), seq, 25)
						envRawBytes, rawErr := measureEnvelopeRawBytes(env)
						if rawErr != nil {
							loadErr.Store(rawErr)
							return
						}
						seq++
						opStart := time.Now()
						if ingestErr := store.Ingest(loadCtx, env); ingestErr != nil {
							if !errors.Is(ingestErr, context.Canceled) {
								loadErr.Store(ingestErr)
							}
							return
						}
						localIngestLatencies = append(localIngestLatencies, time.Since(opStart))
						localLiveRawBytes += envRawBytes
					}
				}
			}(iter)

			// Background concurrent readers querying retained historical days and today.
			for readerID := range 2 {
				loadWG.Add(1)
				go func(id int) {
					defer loadWG.Done()
					local := make([]time.Duration, 0, 32)
					step := 0
					for loadCtx.Err() == nil {
						opStart := time.Now()
						var queryErr error
						if (step+id)%2 == 0 {
							_, queryErr = store.QueryLogs(loadCtx, model.LogQuery{
								Project: benchProjectSlug,
								From:    template.queryFrom,
								To:      template.queryTo,
								Search:  "timeout reconnect",
								Limit:   50,
							})
						} else {
							_, queryErr = store.QueryMetrics(loadCtx, model.MetricQuery{
								Project:      benchProjectSlug,
								Name:         "http.server.request.duration",
								From:         template.queryFrom,
								To:           template.queryTo,
								Step:         time.Hour,
								Aggregations: []string{"avg", "p95"},
								GroupBy:      []string{"region"},
							})
						}
						if queryErr != nil {
							if !errors.Is(queryErr, context.Canceled) {
								loadErr.Store(queryErr)
							}
							break
						}
						local = append(local, time.Since(opStart))
						step++
					}
					localQueryLatencies[id] = local
				}(readerID)
			}

			b.StartTimer()
			maintStart := time.Now()
			maintErr := store.RunMaintenance(ctx, template.maintenanceNow, nil)
			maintElapsed := time.Since(maintStart)
			b.StopTimer()

			cancelLoad()
			loadWG.Wait()
			if maintErr != nil {
				b.Fatalf("RunMaintenance failed: %v", maintErr)
			}
			if rawErr := loadErr.Load(); rawErr != nil {
				b.Fatalf("concurrent load during maintenance failed: %v", rawErr)
			}

			if err := store.Flush(ctx); err != nil {
				b.Fatalf("flush after maintenance: %v", err)
			}
			diskAfter, err := directorySizeBytes(dataDir)
			if err != nil {
				b.Fatalf("measure disk after maintenance: %v", err)
			}

			// Verify expired partitions were actually pruned and retained ones remain.
			remainingDays, err := store.listPartitionDays()
			if err != nil {
				b.Fatalf("list remaining partition days: %v", err)
			}
			expectedDays := spec.SealRetainedPastDays + 1
			if len(remainingDays) != expectedDays {
				b.Fatalf("got %d remaining partition days after retention, want %d (%v)", len(remainingDays), expectedDays, remainingDays)
			}

			maintLatencies = append(maintLatencies, maintElapsed)
			totalWall += maintElapsed
			ingestLatencies = append(ingestLatencies, localIngestLatencies...)
			for _, slice := range localQueryLatencies {
				queryLatencies = append(queryLatencies, slice...)
			}
			lastDiskBefore = diskBefore
			lastDiskAfter = diskAfter
			lastLiveRawBytes = localLiveRawBytes
			memTracker.sample()

			if err := store.Close(); err != nil {
				b.Fatalf("close maintenance store: %v", err)
			}
			b.StartTimer()
		}

		b.StopTimer()
		reportLatencyMetrics(b, maintLatencies)
		if totalWall > 0 {
			b.ReportMetric(float64(b.N)/totalWall.Seconds(), "ops/s")
		}
		if len(ingestLatencies) > 0 {
			b.ReportMetric(computeLatencyPercentiles(ingestLatencies).P99Ms, "ingest-p99-ms")
		}
		if len(queryLatencies) > 0 {
			b.ReportMetric(computeLatencyPercentiles(queryLatencies).P99Ms, "query-p99-ms")
		}
		if lastDiskBefore > 0 {
			reclaimedPct := (float64(lastDiskBefore-lastDiskAfter) / float64(lastDiskBefore)) * 100.0
			b.ReportMetric(reclaimedPct, "disk-reclaimed-pct")
		}
		reportDiskAmplification(b, lastDiskAfter, template.retainedRawBytes+lastLiveRawBytes)
		memTracker.finishAndReport(b)
	}

	b.Run("Standard", func(b *testing.B) {
		runVariant(b, false)
	})
	b.Run("WithCompaction", func(b *testing.B) {
		runVariant(b, true)
	})
}

// BenchmarkStorageLargePayloads measures ingestion, compression/disk
// amplification, memory footprint, and read-back throughput for large JSON
// error events, large multi-span transactions, and large binary attachments.
func BenchmarkStorageLargePayloads(b *testing.B) {
	spec := loadBenchProfileSpec(b)
	ctx := context.Background()

	batchCount := spec.LargePayloadBatchCount
	jsonEnvelopes := make([]*model.DecodedEnvelope, batchCount)
	attachmentEnvelopes := make([]*model.DecodedEnvelope, batchCount)
	eventIDs := make([]string, batchCount)
	attachmentEventIDs := make([]string, batchCount)
	attachmentNames := make([]string, batchCount)

	var jsonRawBytes int64
	var attachmentRawBytes int64

	for index := range batchCount {
		ts := benchReferenceTime.Add(time.Duration(index*2) * time.Second)
		eventID := fmt.Sprintf("le%014x%016x", uint64(1), uint64(index+1))
		txEventID := fmt.Sprintf("lt%014x%016x", uint64(1), uint64(index+1))
		traceID := fmt.Sprintf("f0%014x%016x", uint64(1), uint64(index+1))
		eventIDs[index] = eventID

		largeEventPayload := buildLargeJSONPayload("event", eventID, spec.LargeEventPayloadBytes, spec.Seed+uint64(index*2+1))
		largeTxPayload := buildLargeJSONPayload("transaction", txEventID, spec.LargeTransactionPayloadBytes, spec.Seed+uint64(index*2+2))

		jsonEnv := &model.DecodedEnvelope{
			ProjectID: benchProjectID,
			EventID:   eventID,
			SentAt:    ts,
			Events: []model.EventRecord{{
				EventID:        eventID,
				GroupID:        fmt.Sprintf("large-group-%02d", index%4),
				Timestamp:      ts,
				ProjectID:      benchProjectID,
				Level:          "error",
				Service:        "gameserver",
				ServerID:       fmt.Sprintf("node-%02d", index%8),
				Environment:    "prod",
				Release:        "v2.4.0",
				Title:          fmt.Sprintf("NativeCrash: large stack snapshot %d", index),
				Culprit:        "engine/sim/step_00.go:42",
				ExceptionType:  "SIGSEGV",
				ExceptionValue: "invalid memory address dereference",
				TraceID:        traceID,
				Tags:           map[string]string{"region": "us-east-1"},
				RawPayload:     largeEventPayload,
			}},
			Transactions: []model.TransactionRecord{{
				EventID:     txEventID,
				TraceID:     traceID,
				SpanID:      fmt.Sprintf("%016x", uint64(index+1)),
				Timestamp:   ts,
				ProjectID:   benchProjectID,
				Name:        "/v1/match/simulate",
				Op:          "game.tick",
				Status:      "ok",
				DurationMs:  142.5,
				Service:     "gameserver",
				ServerID:    fmt.Sprintf("node-%02d", index%8),
				Environment: "prod",
				Release:     "v2.4.0",
				SpanCount:   250,
				Tags:        map[string]string{"region": "us-east-1"},
				RawPayload:  largeTxPayload,
			}},
		}
		rawBytes, err := measureEnvelopeRawBytes(jsonEnv)
		if err != nil {
			b.Fatalf("measure large json envelope: %v", err)
		}
		jsonRawBytes += rawBytes
		jsonEnvelopes[index] = jsonEnv

		attEventID := fmt.Sprintf("la%014x%016x", uint64(2), uint64(index+1))
		attName := fmt.Sprintf("crash-%02d.dmp", index)
		attachmentEventIDs[index] = attEventID
		attachmentNames[index] = attName
		binaryPayload := buildDeterministicBinaryPayload(spec.LargeAttachmentBytes, spec.Seed+1000+uint64(index))

		attEnv := &model.DecodedEnvelope{
			ProjectID: benchProjectID,
			EventID:   attEventID,
			SentAt:    ts,
			Events: []model.EventRecord{{
				EventID:     attEventID,
				GroupID:     "large-attachment-group",
				Timestamp:   ts,
				ProjectID:   benchProjectID,
				Level:       "fatal",
				Service:     "gameclient",
				Environment: "prod",
				Release:     "v2.4.0",
				Title:       "Minidump attached crash",
				RawPayload:  json.RawMessage(fmt.Sprintf(`{"event_id":%q,"level":"fatal"}`, attEventID)),
			}},
			Attachments: []model.AttachmentInput{{
				EventID:        attEventID,
				ProjectID:      benchProjectID,
				Timestamp:      ts,
				Filename:       attName,
				ContentType:    "application/octet-stream",
				AttachmentType: "event.minidump",
				Data:           binaryPayload,
			}},
		}
		attRaw, err := measureEnvelopeRawBytes(attEnv)
		if err != nil {
			b.Fatalf("measure large attachment envelope: %v", err)
		}
		attachmentRawBytes += attRaw
		attachmentEnvelopes[index] = attEnv
	}

	b.Run("IngestLargeEventsAndTransactions", func(b *testing.B) {
		if spec.WarmupIterations > 0 {
			warmStore, _ := openBenchStore(b, 14, false, time.Hour)
			for warmupIdx := range spec.WarmupIterations {
				if err := warmStore.Ingest(ctx, jsonEnvelopes[warmupIdx%len(jsonEnvelopes)]); err != nil {
					b.Fatalf("warmup large json ingest: %v", err)
				}
				if err := warmStore.Flush(ctx); err != nil {
					b.Fatalf("warmup large json flush: %v", err)
				}
			}
			_ = warmStore.Close()
		}

		memTracker := newPeakMemoryTracker()
		latencies := make([]time.Duration, 0, b.N*batchCount)
		var totalWall time.Duration
		var lastDiskBytes int64

		b.SetBytes(jsonRawBytes)
		b.ReportAllocs()
		b.ResetTimer()

		for range b.N {
			b.StopTimer()
			store, dataDir := openBenchStore(b, 14, false, time.Hour)
			b.StartTimer()

			iterStart := time.Now()
			for _, env := range jsonEnvelopes {
				opStart := time.Now()
				if err := store.Ingest(ctx, env); err != nil {
					b.Fatalf("ingest large json: %v", err)
				}
				if err := store.Flush(ctx); err != nil {
					b.Fatalf("flush large json: %v", err)
				}
				latencies = append(latencies, time.Since(opStart))
			}
			totalWall += time.Since(iterStart)
			memTracker.sample()

			b.StopTimer()
			diskBytes, err := directorySizeBytes(dataDir)
			if err != nil {
				b.Fatalf("measure large json disk bytes: %v", err)
			}
			lastDiskBytes = diskBytes
			if err := store.Close(); err != nil {
				b.Fatalf("close large json store: %v", err)
			}
			b.StartTimer()
		}

		b.StopTimer()
		reportLatencyMetrics(b, latencies)
		if totalWall > 0 {
			b.ReportMetric(float64(int64(b.N)*int64(batchCount))/totalWall.Seconds(), "envelopes/s")
		}
		reportDiskAmplification(b, lastDiskBytes, jsonRawBytes)
		memTracker.finishAndReport(b)
	})

	b.Run("IngestLargeAttachments", func(b *testing.B) {
		if spec.WarmupIterations > 0 {
			warmStore, _ := openBenchStore(b, 14, false, time.Hour)
			for warmupIdx := range spec.WarmupIterations {
				if err := warmStore.Ingest(ctx, attachmentEnvelopes[warmupIdx%len(attachmentEnvelopes)]); err != nil {
					b.Fatalf("warmup large attachment ingest: %v", err)
				}
				if err := warmStore.Flush(ctx); err != nil {
					b.Fatalf("warmup large attachment flush: %v", err)
				}
			}
			_ = warmStore.Close()
		}

		memTracker := newPeakMemoryTracker()
		latencies := make([]time.Duration, 0, b.N*batchCount)
		var totalWall time.Duration
		var lastDiskBytes int64

		b.SetBytes(attachmentRawBytes)
		b.ReportAllocs()
		b.ResetTimer()

		for range b.N {
			b.StopTimer()
			store, dataDir := openBenchStore(b, 14, false, time.Hour)
			b.StartTimer()

			iterStart := time.Now()
			for _, env := range attachmentEnvelopes {
				opStart := time.Now()
				if err := store.Ingest(ctx, env); err != nil {
					b.Fatalf("ingest large attachment: %v", err)
				}
				if err := store.Flush(ctx); err != nil {
					b.Fatalf("flush large attachment: %v", err)
				}
				latencies = append(latencies, time.Since(opStart))
			}
			totalWall += time.Since(iterStart)
			memTracker.sample()

			b.StopTimer()
			diskBytes, err := directorySizeBytes(dataDir)
			if err != nil {
				b.Fatalf("measure large attachment disk bytes: %v", err)
			}
			lastDiskBytes = diskBytes
			if err := store.Close(); err != nil {
				b.Fatalf("close large attachment store: %v", err)
			}
			b.StartTimer()
		}

		b.StopTimer()
		reportLatencyMetrics(b, latencies)
		if totalWall > 0 {
			b.ReportMetric(float64(int64(b.N)*int64(batchCount))/totalWall.Seconds(), "envelopes/s")
		}
		reportDiskAmplification(b, lastDiskBytes, attachmentRawBytes)
		memTracker.finishAndReport(b)
	})

	b.Run("ReadLargeEventsAndAttachments", func(b *testing.B) {
		store, dataDir := openBenchStore(b, 14, false, time.Hour)
		for _, env := range jsonEnvelopes {
			if err := store.Ingest(ctx, env); err != nil {
				b.Fatalf("setup large json read store: %v", err)
			}
			if err := store.Flush(ctx); err != nil {
				b.Fatalf("flush large json read store: %v", err)
			}
		}
		for _, env := range attachmentEnvelopes {
			if err := store.Ingest(ctx, env); err != nil {
				b.Fatalf("setup large attachment read store: %v", err)
			}
			if err := store.Flush(ctx); err != nil {
				b.Fatalf("flush large attachment read store: %v", err)
			}
		}
		diskBytes, err := directorySizeBytes(dataDir)
		if err != nil {
			b.Fatalf("measure large payload read disk bytes: %v", err)
		}

		readOnePair := func(index int) (int64, error) {
			slot := index % batchCount
			ev, evErr := store.GetEvent(ctx, eventIDs[slot])
			if evErr != nil {
				return 0, evErr
			}
			_, data, attErr := store.GetAttachment(ctx, attachmentEventIDs[slot], attachmentNames[slot])
			if attErr != nil {
				return 0, attErr
			}
			return int64(len(ev.RawPayload) + len(data)), nil
		}

		bytesPerPair := int64(len(jsonEnvelopes[0].Events[0].RawPayload) + len(attachmentEnvelopes[0].Attachments[0].Data))
		for warmupIdx := range spec.WarmupIterations {
			if _, readErr := readOnePair(warmupIdx); readErr != nil {
				b.Fatalf("warmup large payload read: %v", readErr)
			}
		}

		memTracker := newPeakMemoryTracker()
		latencies := make([]time.Duration, 0, b.N)

		b.SetBytes(bytesPerPair)
		b.ReportAllocs()
		b.ResetTimer()
		wallStart := time.Now()

		for iter := range b.N {
			opStart := time.Now()
			if _, readErr := readOnePair(iter); readErr != nil {
				b.Fatalf("read large payload pair: %v", readErr)
			}
			latencies = append(latencies, time.Since(opStart))
			memTracker.samplePeriodic(iter, 16)
		}

		wallElapsed := time.Since(wallStart)
		b.StopTimer()

		reportLatencyMetrics(b, latencies)
		if wallElapsed > 0 {
			b.ReportMetric(float64(b.N)/wallElapsed.Seconds(), "ops/s")
		}
		reportDiskAmplification(b, diskBytes, jsonRawBytes+attachmentRawBytes)
		memTracker.finishAndReport(b)
	})
}

// BenchmarkSealPartitionCoarseRollups measures sealing a synthetic day with
// 10,000 metric series with coarse rollups disabled versus enabled (1h + 1d),
// reporting seal duration alongside a baseline scan of metric_buckets_1m.
func BenchmarkSealPartitionCoarseRollups(b *testing.B) {
	ctx := context.Background()
	const (
		seriesCount    = 10000
		hoursPopulated = 24
	)

	dayStart := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	day := dayStart.Format(dayLayout)
	nextDay := dayStart.AddDate(0, 0, 1).Add(time.Hour)

	// Precompute a representative DDSketch blob once for synthetic 1m buckets.
	templateSketch := sketch.New()
	for sample := 1; sample <= 20; sample++ {
		templateSketch.Add(float64(sample) * 2.5)
	}
	templateBlob, err := templateSketch.MarshalBinary()
	if err != nil {
		b.Fatalf("marshal template sketch: %v", err)
	}

	seedSyntheticDay := func(b *testing.B, rollupsEnabled bool) *Store {
		b.Helper()
		enabled := rollupsEnabled
		store, openErr := Open(config.StorageConfig{
			DataDir:             b.TempDir(),
			RetentionDays:       30,
			MaxSeriesPerProject: seriesCount + 1000,
			FlushInterval:       time.Hour,
			MetricRollups: config.MetricRollupsConfig{
				Enabled: &enabled,
			},
		}, testProjects())
		if openErr != nil {
			b.Fatalf("open bench store: %v", openErr)
		}

		// Seed metric_series in meta.db and 1m buckets in the day partition directly
		// so benchmark setup stays fast while exercising the full 10,000-series seal.
		metaTx, txErr := store.metaWriteDB.BeginTx(ctx, nil)
		if txErr != nil {
			b.Fatalf("begin meta tx: %v", txErr)
		}
		metaStmt, prepErr := metaTx.PrepareContext(ctx, `INSERT INTO metric_series (
			series_id, project_id, name, metric_type, unit, service, server_id,
			environment, release, attrs_canonical, attrs_hash, first_seen_ts, last_seen_ts
		) VALUES (?, '1', ?, 'distribution', 'millisecond', 'api', 'node-01', 'prod', 'v1', ?, ?, ?, ?)`)
		if prepErr != nil {
			b.Fatalf("prepare meta series insert: %v", prepErr)
		}
		for id := int64(1); id <= seriesCount; id++ {
			name := fmt.Sprintf("bench.series.%05d", id)
			attrs := fmt.Sprintf("id=%d", id)
			if _, execErr := metaStmt.ExecContext(ctx, id, name, attrs, []byte(attrs), dayStart.Unix(), nextDay.Unix()); execErr != nil {
				b.Fatalf("insert meta series %d: %v", id, execErr)
			}
		}
		_ = metaStmt.Close()
		if commitErr := metaTx.Commit(); commitErr != nil {
			b.Fatalf("commit meta series: %v", commitErr)
		}

		partDB, partErr := openWriterDB(store.partitionPath(day))
		if partErr != nil {
			b.Fatalf("open synthetic day partition: %v", partErr)
		}
		if err := installPartitionSchema(partDB); err != nil {
			b.Fatalf("install partition schema: %v", err)
		}
		partTx, txErr := partDB.BeginTx(ctx, nil)
		if txErr != nil {
			b.Fatalf("begin partition tx: %v", txErr)
		}
		bucketStmt, prepErr := partTx.PrepareContext(ctx, partitiondb.WriteMinuteBucket)
		if prepErr != nil {
			b.Fatalf("prepare 1m bucket insert: %v", prepErr)
		}
		for hour := range hoursPopulated {
			bucketTS := dayStart.Add(time.Duration(hour) * time.Hour).Unix()
			for id := int64(1); id <= seriesCount; id++ {
				if _, execErr := bucketStmt.ExecContext(ctx, id, bucketTS, 20, 525.0, 2.5, 50.0, 25.0, templateBlob); execErr != nil {
					b.Fatalf("insert 1m bucket: %v", execErr)
				}
			}
		}
		_ = bucketStmt.Close()
		if commitErr := partTx.Commit(); commitErr != nil {
			b.Fatalf("commit 1m buckets: %v", commitErr)
		}
		if closeErr := partDB.Close(); closeErr != nil {
			b.Fatalf("close synthetic day partition: %v", closeErr)
		}
		return store
	}

	// Measure one baseline scan of metric_buckets_1m for comparison.
	baselineStore := seedSyntheticDay(b, false)
	scanStart := time.Now()
	if scanErr := baselineStore.withReadPartition(day, func(db *sql.DB) error {
		rows, queryErr := db.QueryContext(ctx, partitiondb.ReadMinuteBucketsForDay)
		if queryErr != nil {
			return queryErr
		}
		defer func() { _ = rows.Close() }()
		var (
			seriesID, bucketTS, count int64
			sumV, minV, maxV, lastV   float64
			blob                      []byte
		)
		for rows.Next() {
			if err := rows.Scan(&seriesID, &bucketTS, &count, &sumV, &minV, &maxV, &lastV, &blob); err != nil {
				return err
			}
		}
		return rows.Err()
	}); scanErr != nil {
		b.Fatalf("baseline 1m scan: %v", scanErr)
	}
	scan1mMs := float64(time.Since(scanStart)) / float64(time.Millisecond)
	_ = baselineStore.Close()

	for _, tc := range []struct {
		name           string
		rollupsEnabled bool
	}{
		{name: "RollupsDisabled", rollupsEnabled: false},
		{name: "RollupsEnabled", rollupsEnabled: true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			var totalSeal time.Duration
			for range b.N {
				b.StopTimer()
				store := seedSyntheticDay(b, tc.rollupsEnabled)
				b.StartTimer()

				start := time.Now()
				if err := store.sealPartition(ctx, day, nextDay); err != nil {
					b.Fatalf("sealPartition: %v", err)
				}
				totalSeal += time.Since(start)

				b.StopTimer()
				_ = store.Close()
				b.StartTimer()
			}
			b.StopTimer()
			if b.N > 0 {
				b.ReportMetric(float64(totalSeal)/float64(time.Millisecond)/float64(b.N), "seal_ms/op")
			}
			b.ReportMetric(scan1mMs, "scan_1m_ms")
		})
	}
}
