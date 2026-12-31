// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/selfmetrics"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type archiveMetricsProvider interface {
	CompressDurationSnapshot() *selfmetrics.Histogram
	UploadedBytes() int64
}

func statusClassLabel(statusCode int) string {
	switch {
	case statusCode >= 200 && statusCode < 300:
		return "2xx"
	case statusCode >= 300 && statusCode < 400:
		return "3xx"
	case statusCode >= 400 && statusCode < 500:
		return "4xx"
	case statusCode >= 500 && statusCode < 600:
		return "5xx"
	default:
		return "other"
	}
}

// humaQueryMetricsMiddleware records request count and latency distributions
// for every Query API Huma operation using the registered route template
// (ctx.Operation().Path), never the raw request path.
func (s *Server) humaQueryMetricsMiddleware(ctx huma.Context, next func(huma.Context)) {
	start := time.Now()
	next(ctx)

	endpoint := ""
	if op := ctx.Operation(); op != nil {
		endpoint = op.Path
	}
	if endpoint == "" {
		endpoint = "unknown"
	}
	status := ctx.Status()
	if status == 0 {
		status = 200
	}
	attrs := map[string]string{
		"endpoint":     endpoint,
		"status_class": statusClassLabel(status),
	}
	elapsedMs := float64(time.Since(start)) / float64(time.Millisecond)
	s.queryRequestDurationMs.Observe(attrs, elapsedMs)
	s.queryRequests.Inc(attrs)
}

// SelfMetricsRegistry returns the server's in-process self-telemetry registry.
func (s *Server) SelfMetricsRegistry() *selfmetrics.Registry {
	if s == nil {
		return nil
	}
	return s.selfMetrics
}

// TickSelfMetrics runs a single self-telemetry collection and self-ingest cycle.
// It is a no-op when self-telemetry ingestion is disabled or in archive mode.
func (s *Server) TickSelfMetrics(ctx context.Context) error {
	if s == nil || s.selfIngester == nil {
		return nil
	}
	return s.selfIngester.TickOnce(ctx)
}

func (s *Server) registerSelfMetrics() {
	if s == nil || s.selfMetrics == nil || s.store == nil || s.store.IsArchiveMode() {
		return
	}

	reg := s.selfMetrics

	// Stage 4: ServerStats instrumentation reading the same atomics/state as GET /v1/stats.
	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.ingest.envelopes_accepted",
		Kind: selfmetrics.KindCounter,
		Help: "Total external Sentry envelopes admitted for storage persistence.",
	}, func() []selfmetrics.Sample {
		return []selfmetrics.Sample{{Value: float64(s.store.EnvelopesAccepted())}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.ingest.envelopes_rejected",
		Kind: selfmetrics.KindCounter,
		Help: "Total Sentry envelopes rejected by the ingest listener.",
	}, func() []selfmetrics.Sample {
		return []selfmetrics.Sample{{Value: float64(s.store.EnvelopesRejected())}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.ingest.items",
		Kind:              selfmetrics.KindCounter,
		Help:              "Total external telemetry items persisted by kind.",
		AllowedAttributes: []string{"kind"},
	}, func() []selfmetrics.Sample {
		counts := s.store.IngestItemCounts()
		return []selfmetrics.Sample{
			{Attributes: map[string]string{"kind": "metric"}, Value: float64(counts.Metrics)},
			{Attributes: map[string]string{"kind": "log"}, Value: float64(counts.Logs)},
			{Attributes: map[string]string{"kind": "event"}, Value: float64(counts.Events)},
			{Attributes: map[string]string{"kind": "attachment"}, Value: float64(counts.Attachments)},
			{Attributes: map[string]string{"kind": "feedback"}, Value: float64(counts.Feedback)},
			{Attributes: map[string]string{"kind": "transaction"}, Value: float64(counts.Transactions)},
			{Attributes: map[string]string{"kind": "session"}, Value: float64(counts.Sessions)},
		}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.ingest.unknown_items",
		Kind: selfmetrics.KindCounter,
		Help: "Total unrecognized Sentry envelope items ignored during decode.",
	}, func() []selfmetrics.Sample {
		return []selfmetrics.Sample{{Value: float64(s.store.UnknownItems())}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.ingest.dropped_on_backpressure",
		Kind: selfmetrics.KindCounter,
		Help: "Total envelopes or series dropped due to backpressure, rate limits, or series caps.",
	}, func() []selfmetrics.Sample {
		total := s.store.DroppedOnBackpressure() + s.droppedOnBackpressure.Load()
		return []selfmetrics.Sample{{Value: float64(total)}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.ingest.rejections",
		Kind:              selfmetrics.KindCounter,
		Help:              "Rejected ingest requests counted by rejection reason.",
		AllowedAttributes: []string{"reason"},
	}, func() []selfmetrics.Sample {
		counts := s.ingestTelemetry.rejectionCounts()
		if len(counts) == 0 {
			return nil
		}
		folded := make(map[string]int64, len(counts))
		for reason, count := range counts {
			folded[normalizeRejectionReason(reason)] += count
		}
		samples := make([]selfmetrics.Sample, 0, len(folded))
		for reason, count := range folded {
			samples = append(samples, selfmetrics.Sample{
				Attributes: map[string]string{"reason": reason},
				Value:      float64(count),
			})
		}
		return samples
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.ingest.project_rejections",
		Kind:              selfmetrics.KindCounter,
		Help:              "Rejected ingest requests counted by configured project and rejection reason.",
		AllowedAttributes: []string{"project_id", "reason"},
	}, func() []selfmetrics.Sample {
		return s.ingestTelemetry.projectRejectionSamples()
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.ingest.rejected_bytes",
		Kind:              selfmetrics.KindCounter,
		Unit:              "byte",
		Help:              "Known rejected ingest bytes counted by configured project and rejection reason.",
		AllowedAttributes: []string{"project_id", "reason"},
	}, func() []selfmetrics.Sample {
		return s.ingestTelemetry.rejectedBytesSamples()
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.ingest.anomalies_detected",
		Kind:              selfmetrics.KindCounter,
		Help:              "Ingest anomaly detection outcomes counted by configured project and outcome.",
		AllowedAttributes: []string{"project_id", "outcome"},
	}, func() []selfmetrics.Sample {
		return s.anomalyQuarantine.anomalySamples()
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.ingest.quarantine_bytes",
		Kind:              selfmetrics.KindGauge,
		Unit:              "byte",
		Help:              "Non-expired quarantined telemetry payload bytes stored per project in meta.db.",
		AllowedAttributes: []string{"project_id"},
	}, func() []selfmetrics.Sample {
		usedByProject, err := s.store.QuarantineUsedBytes(context.Background(), "", s.anomalyQuarantineNow())
		if err != nil {
			return nil
		}
		seen := make(map[string]struct{}, len(usedByProject))
		var samples []selfmetrics.Sample
		if s.cfg != nil {
			for _, project := range s.cfg.Projects {
				if project.System || project.ID == "" || project.AnomalyQuarantine == nil {
					continue
				}
				seen[project.ID] = struct{}{}
				samples = append(samples, selfmetrics.Sample{
					Attributes: map[string]string{"project_id": project.ID},
					Value:      float64(usedByProject[project.ID]),
				})
			}
		}
		for projectID, usedBytes := range usedByProject {
			if _, recorded := seen[projectID]; recorded {
				continue
			}
			samples = append(samples, selfmetrics.Sample{
				Attributes: map[string]string{"project_id": projectID},
				Value:      float64(usedBytes),
			})
		}
		return samples
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.ingest.queue_depth",
		Kind: selfmetrics.KindGauge,
		Help: "Current number of envelopes queued across the ingest pipeline and storage writer.",
	}, func() []selfmetrics.Sample {
		depth := s.store.QueueDepth() + s.queueDepth()
		return []selfmetrics.Sample{{Value: float64(depth)}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.ingest.queue_depth_utilization",
		Kind: selfmetrics.KindGauge,
		Help: "Ratio of buffered envelopes in the ingest queue to the configured ingest queue capacity.",
	}, func() []selfmetrics.Sample {
		depth, capacity := s.ingestQueueOccupancy()
		return []selfmetrics.Sample{{Value: utilizationRatio(int64(depth), int64(capacity))}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.ingest.inflight_bytes",
		Kind: selfmetrics.KindGauge,
		Unit: "byte",
		Help: "Envelope bytes currently reserved by the ingest admission budget.",
	}, func() []selfmetrics.Sample {
		return []selfmetrics.Sample{{Value: float64(s.budget.inflightBytes())}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.ingest.inflight_utilization",
		Kind: selfmetrics.KindGauge,
		Help: "Ratio of currently reserved ingest in-flight bytes to the global in-flight byte limit.",
	}, func() []selfmetrics.Sample {
		return []selfmetrics.Sample{{Value: utilizationRatio(s.budget.inflightBytes(), s.budget.globalLimitBytes())}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.ingest.project_inflight_bytes",
		Kind:              selfmetrics.KindGauge,
		Unit:              "byte",
		Help:              "Envelope bytes currently reserved by the ingest admission budget per configured project.",
		AllowedAttributes: []string{"project_id"},
	}, func() []selfmetrics.Sample {
		if s.cfg == nil || len(s.cfg.Projects) == 0 {
			return nil
		}
		usedByProject := s.budget.projectInflightSnapshot()
		samples := make([]selfmetrics.Sample, 0, len(s.cfg.Projects))
		for _, project := range s.cfg.Projects {
			if project.System || project.ID == "" {
				continue
			}
			samples = append(samples, selfmetrics.Sample{
				Attributes: map[string]string{"project_id": project.ID},
				Value:      float64(usedByProject[project.ID]),
			})
		}
		return samples
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.ingest.project_inflight_utilization",
		Kind:              selfmetrics.KindGauge,
		Help:              "Ratio of currently reserved ingest in-flight bytes to the per-project in-flight byte limit.",
		AllowedAttributes: []string{"project_id"},
	}, func() []selfmetrics.Sample {
		if s.cfg == nil || len(s.cfg.Projects) == 0 {
			return nil
		}
		usedByProject := s.budget.projectInflightSnapshot()
		projectLimit := s.budget.projectLimitBytes()
		samples := make([]selfmetrics.Sample, 0, len(s.cfg.Projects))
		for _, project := range s.cfg.Projects {
			if project.System || project.ID == "" {
				continue
			}
			samples = append(samples, selfmetrics.Sample{
				Attributes: map[string]string{"project_id": project.ID},
				Value:      utilizationRatio(usedByProject[project.ID], projectLimit),
			})
		}
		return samples
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.ingest.queued_bytes",
		Kind: selfmetrics.KindGauge,
		Unit: "byte",
		Help: "Decoded envelope bytes currently held by the storage writer queue.",
	}, func() []selfmetrics.Sample {
		return []selfmetrics.Sample{{Value: float64(s.store.QueuedBytes())}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.ingest.queued_bytes_utilization",
		Kind: selfmetrics.KindGauge,
		Help: "Ratio of decoded envelope bytes queued in storage to storage.max_queued_bytes.",
	}, func() []selfmetrics.Sample {
		return []selfmetrics.Sample{{Value: utilizationRatio(s.store.QueuedBytes(), s.maxQueuedBytes())}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.sdk.discarded",
		Kind:              selfmetrics.KindCounter,
		Help:              "Telemetry items reported discarded by SDK client reports by project, reason, and category.",
		AllowedAttributes: []string{"project_id", "reason", "category"},
	}, func() []selfmetrics.Sample {
		discards := s.store.SDKDiscardsSnapshot()
		if len(discards) == 0 {
			return nil
		}
		samples := make([]selfmetrics.Sample, 0, len(discards))
		for _, item := range discards {
			samples = append(samples, selfmetrics.Sample{
				Attributes: map[string]string{
					"project_id": item.ProjectID,
					"reason":     item.Reason,
					"category":   item.Category,
				},
				Value: float64(item.Quantity),
			})
		}
		return samples
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              storage.StorageEnvelopesRejectedMetricName,
		Kind:              selfmetrics.KindCounter,
		Help:              "Total decoded envelopes rejected by storage partition admission control by project and reason.",
		AllowedAttributes: []string{"project_id", "reason"},
	}, func() []selfmetrics.Sample {
		return s.store.StorageEnvelopesRejectedSamples()
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              storage.StorageItemsRejectedMetricName,
		Kind:              selfmetrics.KindCounter,
		Help:              "Total telemetry items dropped with envelopes rejected by storage partition admission control by project, reason, and kind.",
		AllowedAttributes: []string{"project_id", "reason", "kind"},
	}, func() []selfmetrics.Sample {
		return s.store.StorageItemsRejectedSamples()
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.storage.series",
		Kind: selfmetrics.KindGauge,
		Help: "Active metric series cached in meta.db.",
	}, func() []selfmetrics.Sample {
		return []selfmetrics.Sample{{Value: float64(s.store.SeriesCount())}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              storage.SpanMetricsDerivedMetricName,
		Kind:              selfmetrics.KindCounter,
		Help:              "Derived span metric samples folded into 10-second metric accumulators by derived metric name.",
		AllowedAttributes: []string{"metric"},
	}, func() []selfmetrics.Sample {
		return s.store.SpanMetricsDerivedSamples()
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              storage.SpanMetricsDroppedMetricName,
		Kind:              selfmetrics.KindCounter,
		Help:              "Derived span metric samples skipped or normalized by reason.",
		AllowedAttributes: []string{"reason"},
	}, func() []selfmetrics.Sample {
		return s.store.SpanMetricsDroppedSamples()
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              storage.SpanMetricsRoutesMetricName,
		Kind:              selfmetrics.KindGauge,
		Help:              "Distinct span.route values currently tracked per project by the span metrics route budget.",
		AllowedAttributes: []string{"project_id"},
	}, func() []selfmetrics.Sample {
		return s.store.SpanMetricsRoutesSamples()
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              storage.RollupBuildDurationMetricName,
		Kind:              selfmetrics.KindDistribution,
		Unit:              "millisecond",
		Help:              "Duration of coarse metric rollup tier builds per day in milliseconds by target tier.",
		AllowedAttributes: []string{"tier"},
	}, func() []selfmetrics.Sample {
		return s.store.RollupBuildDurationSamples()
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              storage.RollupRowsWrittenMetricName,
		Kind:              selfmetrics.KindCounter,
		Help:              "Total coarse metric bucket rows written by target tier.",
		AllowedAttributes: []string{"tier"},
	}, func() []selfmetrics.Sample {
		return s.store.RollupRowsWrittenSamples()
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              storage.RollupSketchDecodeFailedMetricName,
		Kind:              selfmetrics.KindCounter,
		Help:              "Total 1m metric sketch blobs that failed to decode during coarse rollup builds by target tier.",
		AllowedAttributes: []string{"tier"},
	}, func() []selfmetrics.Sample {
		return s.store.RollupSketchDecodeFailedSamples()
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.storage.disk_bytes",
		Kind:              selfmetrics.KindGauge,
		Unit:              "byte",
		Help:              "Local storage disk usage in bytes by partition component.",
		AllowedAttributes: []string{"partition"},
	}, func() []selfmetrics.Sample {
		breakdown, err := s.store.DiskUsageByPartition()
		if err != nil || len(breakdown) == 0 {
			return nil
		}
		samples := make([]selfmetrics.Sample, 0, len(breakdown))
		for partition, sizeBytes := range breakdown {
			samples = append(samples, selfmetrics.Sample{
				Attributes: map[string]string{"partition": partition},
				Value:      float64(sizeBytes),
			})
		}
		return samples
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.storage.disk_budget_utilization",
		Kind: selfmetrics.KindGauge,
		Help: "Ratio of sampled local storage disk usage to storage.max_disk_bytes.",
	}, func() []selfmetrics.Sample {
		enabled, lastBytes, maxBytes, _ := s.diskBudget.snapshot()
		if !enabled {
			return nil
		}
		return []selfmetrics.Sample{{Value: utilizationRatio(lastBytes, maxBytes)}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.storage.disk_budget_shedding",
		Kind: selfmetrics.KindGauge,
		Help: "Whether ingest is currently shedding traffic due to storage.max_disk_bytes (1 while shedding, 0 otherwise).",
	}, func() []selfmetrics.Sample {
		enabled, _, _, shedding := s.diskBudget.snapshot()
		if !enabled {
			return nil
		}
		value := 0.0
		if shedding {
			value = 1.0
		}
		return []selfmetrics.Sample{{Value: value}}
	})

	// Stage 5: Query API latency and request counts.
	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.query.request_duration_ms",
		Kind:              selfmetrics.KindDistribution,
		Unit:              "millisecond",
		Help:              "Query API request duration in milliseconds by route template and status class.",
		AllowedAttributes: []string{"endpoint", "status_class"},
	}, func() []selfmetrics.Sample {
		return s.queryRequestDurationMs.Samples("observe.query.request_duration_ms", "millisecond")
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.query.requests",
		Kind:              selfmetrics.KindCounter,
		Help:              "Total Query API requests served by route template and status class.",
		AllowedAttributes: []string{"endpoint", "status_class"},
	}, func() []selfmetrics.Sample {
		return s.queryRequests.Samples("observe.query.requests", "")
	})

	// Stage 5: Alert submission warnings (for example, lookback exceeding retention).
	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.alerts.submit_warnings",
		Kind:              selfmetrics.KindCounter,
		Help:              "Alert rule submission warnings by rule type and reason.",
		AllowedAttributes: []string{"rule_type", "reason"},
	}, func() []selfmetrics.Sample {
		return s.alertSubmitWarnings.Samples("observe.alerts.submit_warnings", "")
	})

	// Stage 5: Alert evaluation health.
	if s.evaluator != nil {
		s.evaluator.RegisterSelfMetrics(reg)
	}

	// Stage 5: Archive sync and retention health.
	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.archive.seal_duration_ms",
		Kind: selfmetrics.KindDistribution,
		Unit: "millisecond",
		Help: "Duration of daily SQLite partition seal operations in milliseconds.",
	}, func() []selfmetrics.Sample {
		hist := s.store.SealDurationSnapshot()
		if hist == nil {
			return nil
		}
		return []selfmetrics.Sample{{Histogram: hist}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.archive.compress_duration_ms",
		Kind: selfmetrics.KindDistribution,
		Unit: "millisecond",
		Help: "Duration of zstd archive compression operations in milliseconds.",
	}, func() []selfmetrics.Sample {
		if provider, ok := s.archiver.(archiveMetricsProvider); ok {
			if hist := provider.CompressDurationSnapshot(); hist != nil {
				return []selfmetrics.Sample{{Histogram: hist}}
			}
		}
		return nil
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.archive.sync",
		Kind:              selfmetrics.KindCounter,
		Help:              "Archive upload attempts to object storage by outcome.",
		AllowedAttributes: []string{"outcome"},
	}, func() []selfmetrics.Sample {
		okCount, failedCount := s.store.ArchiveSyncCounts()
		return []selfmetrics.Sample{
			{Attributes: map[string]string{"outcome": "ok"}, Value: float64(okCount)},
			{Attributes: map[string]string{"outcome": "failed"}, Value: float64(failedCount)},
		}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name: "observe.archive.uploaded_bytes",
		Kind: selfmetrics.KindCounter,
		Unit: "byte",
		Help: "Total compressed bytes uploaded to object storage.",
	}, func() []selfmetrics.Sample {
		var uploaded int64
		if provider, ok := s.archiver.(archiveMetricsProvider); ok {
			uploaded = provider.UploadedBytes()
		}
		return []selfmetrics.Sample{{Value: float64(uploaded)}}
	})

	reg.RegisterSpec(selfmetrics.Spec{
		Name:              "observe.retention.pruned",
		Kind:              selfmetrics.KindCounter,
		Help:              "Total retention-pruned partitions and expired metadata items by kind.",
		AllowedAttributes: []string{"kind"},
	}, func() []selfmetrics.Sample {
		return s.store.RetentionPrunedSamples()
	})
}
