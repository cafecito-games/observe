// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/sdk/go/client"
)

type cliSDKDiscardCount struct {
	ProjectID string `json:"project_id"`
	Reason    string `json:"reason"`
	Category  string `json:"category"`
	Quantity  int64  `json:"quantity"`
}

// cliServerStats mirrors GET /v1/stats locally so the CLI builds cleanly
// against the published sdk/go module under GOWORK=off while decoding
// sdk_discards and ingest_rejections.
type cliServerStats struct {
	UptimeSeconds       int64                  `json:"uptime_seconds"`
	EnvelopesAccepted   int64                  `json:"envelopes_accepted"`
	EnvelopesRejected   int64                  `json:"envelopes_rejected"`
	MetricsIngested     int64                  `json:"metrics_ingested"`
	LogsIngested        int64                  `json:"logs_ingested"`
	EventsIngested      int64                  `json:"events_ingested"`
	AttachmentsStored   int64                  `json:"attachments_stored"`
	FeedbackIngested    int64                  `json:"feedback_ingested"`
	TransactionsStored  int64                  `json:"transactions_stored"`
	SessionsIngested    int64                  `json:"sessions_ingested"`
	SDKDiscardedEvents  int64                  `json:"sdk_discarded_events"`
	SDKDiscards         []cliSDKDiscardCount   `json:"sdk_discards,omitempty"`
	UnknownItems        int64                  `json:"unknown_items"`
	DroppedOnBackpress  int64                  `json:"dropped_on_backpressure"`
	QueueDepth          int                    `json:"queue_depth"`
	IngestInflightBytes int64                  `json:"ingest_inflight_bytes"`
	IngestQueuedBytes   int64                  `json:"ingest_queued_bytes"`
	IngestRejections    map[string]int64       `json:"ingest_rejections,omitempty"`
	SeriesCount         int                    `json:"series_count"`
	TotalDiskBytes      int64                  `json:"total_disk_bytes"`
	Partitions          []client.PartitionInfo `json:"partitions"`
}

func (app *cliApp) fetchServerStats(ctx context.Context) (*cliServerStats, error) {
	if app.backendFactory != nil {
		backend, err := app.backendFactory(false)
		if err != nil {
			return nil, err
		}
		defer func() { _ = backend.Close() }()
		stats, err := backend.Stats(ctx)
		if err != nil {
			return nil, runtimeError(err)
		}
		return &cliServerStats{
			UptimeSeconds:      stats.UptimeSeconds,
			EnvelopesAccepted:  stats.EnvelopesAccepted,
			EnvelopesRejected:  stats.EnvelopesRejected,
			MetricsIngested:    stats.MetricsIngested,
			LogsIngested:       stats.LogsIngested,
			EventsIngested:     stats.EventsIngested,
			AttachmentsStored:  stats.AttachmentsStored,
			FeedbackIngested:   stats.FeedbackIngested,
			TransactionsStored: stats.TransactionsStored,
			SessionsIngested:   stats.SessionsIngested,
			SDKDiscardedEvents: stats.SDKDiscardedEvents,
			UnknownItems:       stats.UnknownItems,
			DroppedOnBackpress: stats.DroppedOnBackpress,
			QueueDepth:         stats.QueueDepth,
			SeriesCount:        stats.SeriesCount,
			TotalDiskBytes:     stats.TotalDiskBytes,
			Partitions:         stats.Partitions,
		}, nil
	}

	if err := app.applyConnectionProfile(); err != nil {
		return nil, err
	}
	targetURL := strings.TrimRight(strings.TrimSpace(app.url), "/")
	if targetURL == "" {
		return nil, usageError("--url (or %s) is required", envObserveURL)
	}
	httpClient := app.httpClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	if app.logger != nil {
		app.logger.Debug("connecting to observe query api", "url", targetURL)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL+"/v1/stats", nil)
	if err != nil {
		return nil, runtimeError(fmt.Errorf("build stats request: %w", err))
	}
	req.Header.Set("Accept", "application/json")
	if token := strings.TrimSpace(app.token); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, runtimeError(fmt.Errorf("request %s /v1/stats: %w", http.MethodGet, err))
	}
	defer func() { _ = resp.Body.Close() }()

	const maxResponseBytes = 4 << 20 // 4 MiB
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, runtimeError(fmt.Errorf("read stats response: %w", err))
	}
	if int64(len(body)) > maxResponseBytes {
		return nil, runtimeError(errors.New("stats response exceeded maximum size"))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, runtimeError(decodeCLIAPIError(resp.StatusCode, body))
	}

	var stats cliServerStats
	if err := json.Unmarshal(body, &stats); err != nil {
		return nil, runtimeError(fmt.Errorf("decode stats response: %w", err))
	}
	return &stats, nil
}

func formatSDKDiscardedValue(total int64, discards []cliSDKDiscardCount) string {
	if len(discards) == 0 {
		return strconv.FormatInt(total, 10)
	}
	var sampled, lost int64
	for _, discard := range discards {
		if discard.Reason == "sample_rate" {
			sampled += discard.Quantity
		} else {
			lost += discard.Quantity
		}
	}
	return fmt.Sprintf("%d (%d sampled, %d lost)", total, sampled, lost)
}

func formatIngestRejectionsValue(rejections map[string]int64) string {
	if len(rejections) == 0 {
		return ""
	}
	reasons := make([]string, 0, len(rejections))
	for reason, count := range rejections {
		if count > 0 {
			reasons = append(reasons, reason)
		}
	}
	if len(reasons) == 0 {
		return ""
	}
	slices.Sort(reasons)
	parts := make([]string, 0, len(reasons))
	for _, reason := range reasons {
		parts = append(parts, fmt.Sprintf("%s=%d", reason, rejections[reason]))
	}
	return strings.Join(parts, ", ")
}

func (app *cliApp) newStatsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "stats",
		Short: "Show Observe server self-observability telemetry and partition disk usage",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			stats, err := app.fetchServerStats(cmd.Context())
			if err != nil {
				return err
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, stats)
			}

			out := cmd.OutOrStdout()
			uptime := (time.Duration(stats.UptimeSeconds) * time.Second).String()
			rows := [][]string{
				{"Uptime", uptime},
				{"Envelopes", fmt.Sprintf("%d accepted / %d rejected", stats.EnvelopesAccepted, stats.EnvelopesRejected)},
			}
			if rejections := formatIngestRejectionsValue(stats.IngestRejections); rejections != "" {
				rows = append(rows, []string{"Ingest rejections", rejections})
			}
			rows = append(rows,
				[]string{"Metrics ingested", strconv.FormatInt(stats.MetricsIngested, 10)},
				[]string{"Logs ingested", strconv.FormatInt(stats.LogsIngested, 10)},
				[]string{"Events ingested", strconv.FormatInt(stats.EventsIngested, 10)},
				[]string{"Attachments stored", strconv.FormatInt(stats.AttachmentsStored, 10)},
				[]string{"Feedback ingested", strconv.FormatInt(stats.FeedbackIngested, 10)},
				[]string{"Transactions stored", strconv.FormatInt(stats.TransactionsStored, 10)},
				[]string{"Sessions ingested", strconv.FormatInt(stats.SessionsIngested, 10)},
				[]string{"SDK discarded", formatSDKDiscardedValue(stats.SDKDiscardedEvents, stats.SDKDiscards)},
				[]string{"Unknown items", strconv.FormatInt(stats.UnknownItems, 10)},
				[]string{"Dropped (backpressure)", strconv.FormatInt(stats.DroppedOnBackpress, 10)},
				[]string{"Queue depth", strconv.Itoa(stats.QueueDepth)},
				[]string{"Active series", strconv.Itoa(stats.SeriesCount)},
				[]string{"Total disk", formatBytesHuman(stats.TotalDiskBytes)},
			)
			if err := writeTable(out, []string{"METRIC", "VALUE"}, rows); err != nil {
				return runtimeError(err)
			}

			if len(stats.SDKDiscards) > 0 {
				_, _ = fmt.Fprintln(out)
				discardRows := make([][]string, 0, len(stats.SDKDiscards))
				for _, discard := range stats.SDKDiscards {
					discardRows = append(discardRows, []string{
						discard.ProjectID,
						discard.Reason,
						discard.Category,
						strconv.FormatInt(discard.Quantity, 10),
					})
				}
				if err := writeTable(out, []string{"PROJECT", "REASON", "CATEGORY", "QUANTITY"}, discardRows); err != nil {
					return runtimeError(err)
				}
			}

			if len(stats.Partitions) > 0 {
				_, _ = fmt.Fprintln(out)
				partRows := make([][]string, 0, len(stats.Partitions))
				for _, part := range stats.Partitions {
					partRows = append(partRows, []string{
						part.Day,
						formatBytesHuman(part.SizeBytes),
						strconv.FormatBool(part.Sealed),
						strconv.FormatBool(part.Archived),
						part.Path,
					})
				}
				if err := writeTable(out, []string{"DAY", "SIZE", "SEALED", "ARCHIVED", "PATH"}, partRows); err != nil {
					return runtimeError(err)
				}
			}
			return nil
		},
	}
}

func (app *cliApp) newProjectsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "projects",
		Short: "List configured Sentry projects",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.withBackend(cmd, func(backend cliBackend) error {
				projects, err := backend.ListProjects(cmd.Context())
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, projects)
				}

				out := cmd.OutOrStdout()
				if len(projects) == 0 {
					_, _ = fmt.Fprintln(out, "No projects found.")
					return nil
				}

				rows := make([][]string, 0, len(projects))
				for _, project := range projects {
					origins := "-"
					if len(project.AllowedOrigins) > 0 {
						origins = strings.Join(project.AllowedOrigins, ",")
					}
					rows = append(rows, []string{
						project.ID,
						project.Slug,
						strconv.FormatBool(project.StripIP),
						nonEmptyOrDash(project.GitHubRepo),
						origins,
					})
				}
				return runtimeError(writeTable(out, []string{"ID", "SLUG", "STRIP_IP", "GITHUB_REPO", "ALLOWED_ORIGINS"}, rows))
			})
		},
	}
}
