// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"context"
	"math"
	"slices"
	"sort"
	"sync"
	"time"
)

// ScoutCollectorName is the canonical name of the always-on self-observability
// collector. It cannot be disabled via configuration.
const ScoutCollectorName = "scout"

// Self-observability metric names emitted by ScoutCollector.
const (
	MetricScoutSourcesMatched  = "host.scout.sources_matched"
	MetricScoutUnreadableFiles = "host.scout.unreadable_files"
	MetricScoutCollectorErrors = "host.scout.collector_errors"
	MetricScoutCounterResets   = "host.scout.counter_resets"
	MetricScoutLogsShipped     = "host.scout.logs_shipped"
	MetricScoutLinesDropped    = "host.scout.lines_dropped"
	MetricScoutQueueDepth      = "host.scout.queue_depth"
	MetricScoutScrapeErrors    = "host.scout.scrape_errors"
	MetricScoutFlushFailures   = "host.scout.flush_failures"
	MetricScoutUptimeSeconds   = "host.scout.uptime_seconds"
)

// DropReason identifies why a tailed log line or record was dropped.
// The set of drop reasons is intentionally closed so the reason attribute on
// host.scout.lines_dropped cannot grow unbounded.
type DropReason string

const (
	// DropReasonOverLength indicates a line or multiline continuation exceeded
	// the configured byte cap and was dropped by the tail reader.
	DropReasonOverLength DropReason = "over_length"

	// DropReasonValidation indicates a log record failed SDK telemetry
	// validation and was dropped by the log publisher.
	DropReasonValidation DropReason = "validation"

	// DropReasonRotatedWhilePaused indicates a source file rotated or truncated
	// while log delivery was paused under backpressure.
	DropReasonRotatedWhilePaused DropReason = "rotated_while_paused"
)

var validDropReasons = []DropReason{
	DropReasonOverLength,
	DropReasonValidation,
	DropReasonRotatedWhilePaused,
}

// ValidDropReasons returns a fresh copy of the closed set of DropReason values.
func ValidDropReasons() []DropReason {
	return slices.Clone(validDropReasons)
}

// IsValidDropReason reports whether reason belongs to the closed DropReason set.
func IsValidDropReason(reason DropReason) bool {
	return slices.Contains(validDropReasons, reason)
}

// ScoutHealthSnapshot is a point-in-time snapshot of scout's own health
// counters and gauges, used both to publish host.scout.* metrics and to render
// the local CLI --json health summary.
type ScoutHealthSnapshot struct {
	SourcesMatched  map[string]int       `json:"sources_matched"`
	UnreadableFiles map[string]int       `json:"unreadable_files"`
	CollectorErrors map[string]int64     `json:"collector_errors"`
	CounterResets   uint64               `json:"counter_resets"`
	LogsShipped     int64                `json:"logs_shipped"`
	LinesDropped    map[DropReason]int64 `json:"lines_dropped"`
	QueueDepth      uint64               `json:"queue_depth"`
	ScrapeErrors    map[string]int64     `json:"scrape_errors"`
	FlushFailures   int64                `json:"flush_failures"`
	UptimeSeconds   float64              `json:"uptime_seconds"`
}

// ScoutConfig wires live counter and gauge providers into ScoutCollector.
// Every callback is optional; nil callbacks report zero / empty values.
type ScoutConfig struct {
	// StartTime is the process start time used to compute host.scout.uptime_seconds.
	// Defaults to Now() when zero.
	StartTime time.Time

	// Now returns the current time. Defaults to time.Now when nil.
	Now func() time.Time

	// SourcesMatched returns the current matched file count per configured log source.
	SourcesMatched func() map[string]int

	// UnreadableFiles returns the current unreadable file count per configured log source.
	UnreadableFiles func() map[string]int

	// CollectorErrors returns cumulative per-collector error counts.
	CollectorErrors func() map[string]int64

	// CounterResets returns the cumulative counter reset count across all
	// delta.Tracker instances.
	CounterResets func() uint64

	// LogsShipped returns the cumulative number of log records delivered.
	LogsShipped func() int64

	// LinesDropped returns cumulative dropped line counts keyed by DropReason.
	LinesDropped func() map[DropReason]int64

	// QueueDepth returns the current queued record count from sdk.Stats().
	QueueDepth func() uint64

	// ScrapeErrors returns cumulative per-target Prometheus scrape error counts.
	ScrapeErrors func() map[string]int64

	// FlushFailures returns the cumulative number of log flush failures.
	FlushFailures func() int64
}

// ScoutCollector implements Collector for observe-scout's own health metrics
// (host.scout.*). It converts cumulative in-process counters into per-tick
// deltas (starting from zero at process start) and publishes gauges directly.
type ScoutCollector struct {
	startTime       time.Time
	now             func() time.Time
	sourcesMatched  func() map[string]int
	unreadableFiles func() map[string]int
	collectorErrors func() map[string]int64
	counterResets   func() uint64
	logsShipped     func() int64
	linesDropped    func() map[DropReason]int64
	queueDepth      func() uint64
	scrapeErrors    func() map[string]int64
	flushFailures   func() int64

	mu             sync.Mutex
	prevInt64      map[string]int64
	prevResetCount uint64
}

var _ Collector = (*ScoutCollector)(nil)

// NewScoutCollector constructs a ScoutCollector backed by cfg.
func NewScoutCollector(cfg ScoutConfig) *ScoutCollector {
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	startTime := cfg.StartTime
	if startTime.IsZero() {
		startTime = nowFn()
	}

	return &ScoutCollector{
		startTime:       startTime,
		now:             nowFn,
		sourcesMatched:  cfg.SourcesMatched,
		unreadableFiles: cfg.UnreadableFiles,
		collectorErrors: cfg.CollectorErrors,
		counterResets:   cfg.CounterResets,
		logsShipped:     cfg.LogsShipped,
		linesDropped:    cfg.LinesDropped,
		queueDepth:      cfg.QueueDepth,
		scrapeErrors:    cfg.ScrapeErrors,
		flushFailures:   cfg.FlushFailures,
		prevInt64:       make(map[string]int64),
	}
}

// Name returns ScoutCollectorName ("scout").
func (c *ScoutCollector) Name() string {
	return ScoutCollectorName
}

// Snapshot reads all configured providers and returns a complete, deterministic
// ScoutHealthSnapshot. Unknown drop reasons are ignored so the closed reason
// set is always preserved.
func (c *ScoutCollector) Snapshot() ScoutHealthSnapshot {
	sourcesMatched := make(map[string]int)
	if c.sourcesMatched != nil {
		for source, count := range c.sourcesMatched() {
			sourcesMatched[source] = max(count, 0)
		}
	}

	unreadableFiles := make(map[string]int)
	if c.unreadableFiles != nil {
		for source, count := range c.unreadableFiles() {
			unreadableFiles[source] = max(count, 0)
		}
	}

	collectorErrors := make(map[string]int64)
	if c.collectorErrors != nil {
		for collector, count := range c.collectorErrors() {
			collectorErrors[collector] = max(count, 0)
		}
	}

	var counterResets uint64
	if c.counterResets != nil {
		counterResets = c.counterResets()
	}

	var logsShipped int64
	if c.logsShipped != nil {
		logsShipped = max(c.logsShipped(), 0)
	}

	linesDropped := make(map[DropReason]int64, len(validDropReasons))
	for _, reason := range validDropReasons {
		linesDropped[reason] = 0
	}
	if c.linesDropped != nil {
		for reason, count := range c.linesDropped() {
			if IsValidDropReason(reason) {
				linesDropped[reason] = max(count, 0)
			}
		}
	}

	var queueDepth uint64
	if c.queueDepth != nil {
		queueDepth = c.queueDepth()
	}

	scrapeErrors := make(map[string]int64)
	if c.scrapeErrors != nil {
		for target, count := range c.scrapeErrors() {
			scrapeErrors[target] = max(count, 0)
		}
	}

	var flushFailures int64
	if c.flushFailures != nil {
		flushFailures = max(c.flushFailures(), 0)
	}

	uptime := c.now().Sub(c.startTime).Seconds()
	if uptime < 0 || math.IsNaN(uptime) || math.IsInf(uptime, 0) {
		uptime = 0
	}

	return ScoutHealthSnapshot{
		SourcesMatched:  sourcesMatched,
		UnreadableFiles: unreadableFiles,
		CollectorErrors: collectorErrors,
		CounterResets:   counterResets,
		LogsShipped:     logsShipped,
		LinesDropped:    linesDropped,
		QueueDepth:      queueDepth,
		ScrapeErrors:    scrapeErrors,
		FlushFailures:   flushFailures,
		UptimeSeconds:   uptime,
	}
}

// Collect publishes the host.scout.* self-observability series to sink.
func (c *ScoutCollector) Collect(ctx context.Context, sink Sink) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	snap := c.Snapshot()

	for _, source := range sortedIntKeys(snap.SourcesMatched) {
		sink.Gauge(MetricScoutSourcesMatched, float64(snap.SourcesMatched[source]), UnitNone, map[string]string{
			"source": source,
		})
	}

	for _, source := range sortedIntKeys(snap.UnreadableFiles) {
		sink.Gauge(MetricScoutUnreadableFiles, float64(snap.UnreadableFiles[source]), UnitNone, map[string]string{
			"source": source,
		})
	}

	for _, collector := range sortedInt64Keys(snap.CollectorErrors) {
		deltaValue := c.deltaInt64Locked("collector_errors:"+collector, snap.CollectorErrors[collector])
		sink.Counter(MetricScoutCollectorErrors, deltaValue, map[string]string{
			"collector": collector,
		})
	}

	resetDelta := c.deltaResetCountLocked(snap.CounterResets)
	sink.Counter(MetricScoutCounterResets, resetDelta, nil)

	logsShippedDelta := c.deltaInt64Locked("logs_shipped", snap.LogsShipped)
	sink.Counter(MetricScoutLogsShipped, logsShippedDelta, nil)

	for _, reason := range validDropReasons {
		dropDelta := c.deltaInt64Locked("lines_dropped:"+string(reason), snap.LinesDropped[reason])
		sink.Counter(MetricScoutLinesDropped, dropDelta, map[string]string{
			"reason": string(reason),
		})
	}

	sink.Gauge(MetricScoutQueueDepth, float64(snap.QueueDepth), UnitNone, nil)

	for _, target := range sortedInt64Keys(snap.ScrapeErrors) {
		scrapeDelta := c.deltaInt64Locked("scrape_errors:"+target, snap.ScrapeErrors[target])
		sink.Counter(MetricScoutScrapeErrors, scrapeDelta, map[string]string{
			"target": target,
		})
	}

	flushFailuresDelta := c.deltaInt64Locked("flush_failures", snap.FlushFailures)
	sink.Counter(MetricScoutFlushFailures, flushFailuresDelta, nil)

	sink.Gauge(MetricScoutUptimeSeconds, snap.UptimeSeconds, UnitSecond, nil)

	return nil
}

func (c *ScoutCollector) deltaInt64Locked(key string, current int64) int64 {
	if current < 0 {
		current = 0
	}
	previous := c.prevInt64[key]
	c.prevInt64[key] = current
	if current < previous {
		return 0
	}
	return current - previous
}

func (c *ScoutCollector) deltaResetCountLocked(current uint64) int64 {
	previous := c.prevResetCount
	c.prevResetCount = current
	if current < previous {
		return 0
	}
	diff := current - previous
	if diff > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(diff)
}

func sortedIntKeys(values map[string]int) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedInt64Keys(values map[string]int64) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
