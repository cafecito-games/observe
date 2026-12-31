// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
)

// IngestItemCounts snapshots the process-lifetime per-kind ingested item counters.
type IngestItemCounts struct {
	Metrics      int64
	Logs         int64
	Events       int64
	Attachments  int64
	Feedback     int64
	Transactions int64
	Sessions     int64
}

// IsArchiveMode reports whether the store was opened read-only against a
// standalone .db or .db.zst archive rather than a live data directory.
func (s *Store) IsArchiveMode() bool {
	if s == nil {
		return true
	}
	return s.archiveMode
}

// IsReadOnly reports whether the store refuses writes.
func (s *Store) IsReadOnly() bool {
	if s == nil {
		return true
	}
	return s.readOnly
}

// EnvelopesAccepted returns the process-lifetime accepted envelope count.
func (s *Store) EnvelopesAccepted() int64 {
	return s.envelopesAccepted.Load()
}

// EnvelopesRejected returns the process-lifetime rejected envelope count.
func (s *Store) EnvelopesRejected() int64 {
	return s.envelopesRejected.Load()
}

// IngestItemCounts returns the process-lifetime per-kind ingested item counts,
// reading the same underlying atomics as Store.Stats.
func (s *Store) IngestItemCounts() IngestItemCounts {
	return IngestItemCounts{
		Metrics:      s.metricsIngested.Load(),
		Logs:         s.logsIngested.Load(),
		Events:       s.eventsIngested.Load(),
		Attachments:  s.attachmentsStored.Load(),
		Feedback:     s.feedbackIngested.Load(),
		Transactions: s.transactionsStored.Load(),
		Sessions:     s.sessionsIngested.Load(),
	}
}

// UnknownItems returns the process-lifetime count of ignored unknown envelope items.
func (s *Store) UnknownItems() int64 {
	return s.unknownItems.Load()
}

// DroppedOnBackpressure returns the process-lifetime storage backpressure drop count.
func (s *Store) DroppedOnBackpressure() int64 {
	return s.droppedOnBackpress.Load()
}

// QueueDepth returns the current number of envelopes waiting in the storage writer channel.
func (s *Store) QueueDepth() int {
	return len(s.ingestCh)
}

// QueuedBytes returns the decoded envelope bytes currently held by the storage writer queue.
func (s *Store) QueuedBytes() int64 {
	if s.ingestGate == nil {
		return 0
	}
	return s.ingestGate.queuedBytes()
}

// SeriesCount returns the number of active metric series cached in memory.
func (s *Store) SeriesCount() int {
	s.seriesMu.RLock()
	count := s.totalSeriesCnt
	s.seriesMu.RUnlock()
	return count
}

// SDKDiscardsSnapshot returns a deterministically sorted snapshot of
// SDK-reported discarded telemetry items by (project_id, reason, category),
// reading the same underlying map as Store.Stats.
func (s *Store) SDKDiscardsSnapshot() []model.SDKDiscardCount {
	if s == nil {
		return nil
	}
	s.discardMu.Lock()
	var discards []model.SDKDiscardCount
	if len(s.sdkDiscards) > 0 {
		discards = make([]model.SDKDiscardCount, 0, len(s.sdkDiscards))
		for key, quantity := range s.sdkDiscards {
			discards = append(discards, model.SDKDiscardCount{
				ProjectID: key.projectID,
				Reason:    key.reason,
				Category:  key.category,
				Quantity:  quantity,
			})
		}
	}
	s.discardMu.Unlock()

	slices.SortFunc(discards, func(a, b model.SDKDiscardCount) int {
		if c := strings.Compare(a.ProjectID, b.ProjectID); c != 0 {
			return c
		}
		if c := strings.Compare(a.Reason, b.Reason); c != 0 {
			return c
		}
		return strings.Compare(a.Category, b.Category)
	})
	return discards
}

// DiskUsageByPartition returns disk usage in bytes keyed by partition label
// ("meta", "attachments", "rollups", and each YYYY-MM-DD daily partition),
// using the same accounting as Store.Stats.
func (s *Store) DiskUsageByPartition() (map[string]int64, error) {
	if s.archiveMode {
		return nil, nil
	}
	days, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}

	breakdown := make(map[string]int64, len(days)+3)
	var metaBytes int64
	metaPath := filepath.Join(s.cfg.DataDir, "meta.db")
	if info, statErr := os.Stat(metaPath); statErr == nil {
		metaBytes += info.Size()
	}
	if info, statErr := os.Stat(metaPath + "-wal"); statErr == nil {
		metaBytes += info.Size()
	}
	breakdown["meta"] = metaBytes
	breakdown["attachments"] = dirSizeBytes(filepath.Join(s.cfg.DataDir, "attachments"))
	breakdown["rollups"] = dirSizeBytes(filepath.Join(s.cfg.DataDir, "rollups"))

	for _, day := range days {
		partPath := s.partitionPath(day)
		var size int64
		if info, statErr := os.Stat(partPath); statErr == nil {
			size += info.Size()
		}
		if info, statErr := os.Stat(partPath + "-wal"); statErr == nil {
			size += info.Size()
		}
		breakdown[day] = size
	}
	return breakdown, nil
}

// SealDurationSnapshot returns a cumulative histogram snapshot of partition seal durations in milliseconds.
func (s *Store) SealDurationSnapshot() *selfmetrics.Histogram {
	if s == nil || s.sealDurationMs == nil {
		return nil
	}
	return s.sealDurationMs.Snapshot()
}

// ArchiveSyncCounts returns the cumulative ok and failed archive sync counts.
func (s *Store) ArchiveSyncCounts() (okCount, failedCount int64) {
	if s == nil {
		return 0, 0
	}
	return s.archiveSyncOK.Load(), s.archiveSyncFailed.Load()
}

// RetentionPrunedSamples returns the cumulative retention-pruned counter samples by kind.
func (s *Store) RetentionPrunedSamples() []selfmetrics.Sample {
	if s == nil || s.retentionPruned == nil {
		return nil
	}
	return s.retentionPruned.Samples("observe.retention.pruned", "")
}

func (s *Store) recordRetentionPruned(kind string, count int64) {
	if s == nil || s.retentionPruned == nil || count <= 0 {
		return
	}
	s.retentionPruned.Add(map[string]string{"kind": kind}, count)
}

// SpanMetricsDerivedSamples returns the cumulative derived span metric sample
// counts labeled by derived metric name.
func (s *Store) SpanMetricsDerivedSamples() []selfmetrics.Sample {
	if s == nil || s.spanMetricsDerived == nil {
		return nil
	}
	return s.spanMetricsDerived.Samples(SpanMetricsDerivedMetricName, "")
}

// SpanMetricsDroppedSamples returns the cumulative dropped or normalized span
// metric sample counts labeled by reason.
func (s *Store) SpanMetricsDroppedSamples() []selfmetrics.Sample {
	if s == nil || s.spanMetricsDropped == nil {
		return nil
	}
	return s.spanMetricsDropped.Samples(SpanMetricsDroppedMetricName, "")
}

// SpanMetricsRoutesSamples returns the current number of distinct span.route
// values tracked in memory per project across operations.
func (s *Store) SpanMetricsRoutesSamples() []selfmetrics.Sample {
	if s == nil || s.spanRoutes == nil {
		return nil
	}
	counts := s.spanRoutes.snapshotProjectCounts()
	seen := make(map[string]struct{}, len(s.projects)+len(counts))
	projectIDs := make([]string, 0, len(s.projects)+len(counts))
	for _, project := range s.projects {
		if project.System || project.ID == "" {
			continue
		}
		if _, exists := seen[project.ID]; !exists {
			seen[project.ID] = struct{}{}
			projectIDs = append(projectIDs, project.ID)
		}
	}
	for projectID := range counts {
		if projectID == "" {
			continue
		}
		if _, exists := seen[projectID]; !exists {
			seen[projectID] = struct{}{}
			projectIDs = append(projectIDs, projectID)
		}
	}
	slices.Sort(projectIDs)

	samples := make([]selfmetrics.Sample, 0, len(projectIDs))
	for _, projectID := range projectIDs {
		samples = append(samples, selfmetrics.Sample{
			Name:       SpanMetricsRoutesMetricName,
			Kind:       selfmetrics.KindGauge,
			Attributes: map[string]string{"project_id": projectID},
			Value:      float64(counts[projectID]),
		})
	}
	return samples
}

func (s *Store) recordSpanMetricDerived(metricName string) {
	if s == nil || s.spanMetricsDerived == nil || metricName == "" {
		return
	}
	s.spanMetricsDerived.Inc(map[string]string{"metric": metricName})
}

func (s *Store) recordSpanMetricDropped(reason string) {
	if s == nil || s.spanMetricsDropped == nil || reason == "" {
		return
	}
	s.spanMetricsDropped.Inc(map[string]string{"reason": reason})
}

// RollupBuildDurationSamples returns cumulative per-tier coarse metric rollup
// build duration histograms in milliseconds.
func (s *Store) RollupBuildDurationSamples() []selfmetrics.Sample {
	if s == nil || s.rollupBuildDurationMs == nil {
		return nil
	}
	return s.rollupBuildDurationMs.Samples(RollupBuildDurationMetricName, "millisecond")
}

// RollupRowsWrittenSamples returns cumulative per-tier coarse metric bucket
// row write counts.
func (s *Store) RollupRowsWrittenSamples() []selfmetrics.Sample {
	if s == nil || s.rollupRowsWritten == nil {
		return nil
	}
	return s.rollupRowsWritten.Samples(RollupRowsWrittenMetricName, "")
}

// RollupSketchDecodeFailedSamples returns cumulative per-tier counts of 1m
// sketch blobs that failed UnmarshalBinary during coarse rollup builds.
func (s *Store) RollupSketchDecodeFailedSamples() []selfmetrics.Sample {
	if s == nil || s.rollupSketchDecodeFailed == nil {
		return nil
	}
	return s.rollupSketchDecodeFailed.Samples(RollupSketchDecodeFailedMetricName, "")
}

func (s *Store) recordRollupBuildDuration(tier string, elapsed time.Duration) {
	if s == nil || s.rollupBuildDurationMs == nil || tier == "" {
		return
	}
	s.rollupBuildDurationMs.Observe(map[string]string{"tier": tier}, float64(elapsed)/float64(time.Millisecond))
}

func (s *Store) recordRollupRowsWritten(tier string, rows int64) {
	if s == nil || s.rollupRowsWritten == nil || tier == "" || rows <= 0 {
		return
	}
	s.rollupRowsWritten.Add(map[string]string{"tier": tier}, rows)
}

func (s *Store) recordRollupSketchDecodeFailed(tier string, count int64) {
	if s == nil || s.rollupSketchDecodeFailed == nil || tier == "" || count <= 0 {
		return
	}
	s.rollupSketchDecodeFailed.Add(map[string]string{"tier": tier}, count)
}
