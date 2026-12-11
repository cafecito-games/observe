// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/selfmetrics"
)

type archiveMetricsProvider interface {
	CompressDurationSnapshot() *selfmetrics.Histogram
	UploadedBytes() int64
}

var knownRejectionReasons = map[string]struct{}{
	rejectReasonGlobalBytes:                         {},
	rejectReasonProjectBytes:                        {},
	rejectReasonContentLength:                       {},
	rejectReasonBodyTooLarge:                        {},
	rejectReasonBodyTimeout:                         {},
	rejectReasonRateLimit:                           {},
	rejectReasonRateLimitOversize:                   {},
	rejectReasonQueueFull:                           {},
	rejectReasonDiskBudget:                          {},
	rejectReasonProjectQueueBytes:                   {},
	rejectReasonProjectQueueEnvelopes:               {},
	rejectReasonProjectStorageQuota:                 {},
	rejectReasonProjectStorageAccountingUnavailable: {},
	rejectReasonDecodeFailed:                        {},
	rejectReasonCategoryDisallowed:                  {},
	rejectReasonUnauthorized:                        {},
	rejectReasonIngestPolicyForbidden:               {},
	rejectReasonUnknownProject:                      {},
	rejectReasonIngressInstanceRequests:             {},
	rejectReasonIngressInstanceBytes:                {},
	rejectReasonIngressProjectRequests:              {},
	rejectReasonIngressProjectBytes:                 {},
	rejectReasonIngressSourceRequests:               {},
	rejectReasonIngressSourceBytes:                  {},
	rejectReasonIngressSourceTableFull:              {},
}

func normalizeRejectionReason(reason string) string {
	if _, ok := knownRejectionReasons[reason]; ok {
		return reason
	}
	return "other"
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
		Help: "Total external Sentry envelopes accepted for storage.",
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
		counts := s.budget.rejectionCounts()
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
		Name: "observe.ingest.queue_depth",
		Kind: selfmetrics.KindGauge,
		Help: "Current number of envelopes queued across the ingest pipeline and storage writer.",
	}, func() []selfmetrics.Sample {
		depth := s.store.QueueDepth() + s.queueDepth()
		return []selfmetrics.Sample{{Value: float64(depth)}}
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
		Name: "observe.ingest.queued_bytes",
		Kind: selfmetrics.KindGauge,
		Unit: "byte",
		Help: "Decoded envelope bytes currently held by the storage writer queue.",
	}, func() []selfmetrics.Sample {
		return []selfmetrics.Sample{{Value: float64(s.store.QueuedBytes())}}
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
		Name: "observe.storage.series",
		Kind: selfmetrics.KindGauge,
		Help: "Active metric series cached in meta.db.",
	}, func() []selfmetrics.Sample {
		return []selfmetrics.Sample{{Value: float64(s.store.SeriesCount())}}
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
