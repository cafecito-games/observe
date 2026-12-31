// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func (app *cliApp) newArchiveCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "archive",
		Short: "Run partition maintenance/archival, download cold-archived partitions, or query offline archives",
	}
	cmd.AddCommand(
		app.newArchiveRunCommand(),
		app.newArchiveDownloadCommand(),
		app.newArchiveQueryMetricsCommand(),
	)
	return cmd
}

func (app *cliApp) newArchiveRunCommand() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "run",
		Short: "Seal past UTC partitions, upload to cold archive (if enabled), and prune expired local data",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(configPath) == "" {
				return usageError("--config is required")
			}

			cfg, err := config.Load(configPath)
			if err != nil {
				return runtimeError(fmt.Errorf("load config: %w", err))
			}

			store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithLogger(app.logger), storage.WithoutProjectUsageWarmup())
			if err != nil {
				return runtimeError(fmt.Errorf("open storage: %w", err))
			}
			defer func() {
				if closeErr := store.Close(); closeErr != nil && app.logger != nil {
					app.logger.Error("close storage failed", "error", closeErr)
				}
			}()

			var archiver archive.Archiver
			if cfg.Storage.Archive.Enabled {
				s3Archiver, archErr := archive.NewS3Archiver(cfg.Storage.Archive)
				if archErr != nil {
					return runtimeError(fmt.Errorf("initialize s3 archiver: %w", archErr))
				}
				archiver = s3Archiver
			}

			now := time.Now().UTC()
			if err := store.RunMaintenance(cmd.Context(), now, archiver); err != nil {
				return runtimeError(fmt.Errorf("run maintenance: %w", err))
			}

			stats, statsErr := store.Stats(cmd.Context())
			if statsErr != nil {
				return runtimeError(statsErr)
			}

			if app.jsonOutput {
				return app.writeJSON(cmd, map[string]any{
					"ok":              true,
					"archive_enabled": cfg.Storage.Archive.Enabled,
					"completed_at":    now.Format(time.RFC3339),
					"partitions":      stats.Partitions,
				})
			}

			_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Maintenance complete (archive_enabled=%t, local_partitions=%d)\n",
				cfg.Storage.Archive.Enabled, len(stats.Partitions))
			return runtimeError(writeErr)
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "", "Path to observe.yaml configuration file (required)")
	return cmd
}

func (app *cliApp) newArchiveDownloadCommand() *cobra.Command {
	var (
		configPath string
		day        string
		outputPath string
	)

	cmd := &cobra.Command{
		Use:   "download",
		Short: "Download a cold-archived daily partition from S3-compatible storage",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(configPath) == "" {
				return usageError("--config is required")
			}
			day = strings.TrimSpace(day)
			if _, err := time.Parse("2006-01-02", day); err != nil {
				return usageError("invalid --day %q: expected YYYY-MM-DD", day)
			}
			outputPath = strings.TrimSpace(outputPath)
			if outputPath == "" {
				return usageError("-o / --output is required")
			}

			cfg, err := config.Load(configPath)
			if err != nil {
				return runtimeError(fmt.Errorf("load config: %w", err))
			}
			if !cfg.Storage.Archive.Enabled {
				return runtimeError(fmt.Errorf("storage.archive.enabled is false in %q", configPath))
			}

			archiver, err := archive.NewS3Archiver(cfg.Storage.Archive)
			if err != nil {
				return runtimeError(fmt.Errorf("initialize s3 archiver: %w", err))
			}

			if err := archiver.DownloadPartition(cmd.Context(), day, outputPath); err != nil {
				return runtimeError(err)
			}

			if app.jsonOutput {
				return app.writeJSON(cmd, map[string]any{
					"ok":          true,
					"day":         day,
					"output_path": outputPath,
				})
			}

			_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Downloaded partition %s to %s\n", day, outputPath)
			return runtimeError(writeErr)
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "", "Path to observe.yaml configuration file (required)")
	cmd.Flags().StringVar(&day, "day", "", "UTC partition date in YYYY-MM-DD format (required)")
	cmd.Flags().StringVarP(&outputPath, "output", "o", "", "Destination file path (.db or .db.zst) (required)")
	return cmd
}

func (app *cliApp) newArchiveQueryMetricsCommand() *cobra.Command {
	var (
		dbPath     string
		metricName string
		project    string
		fromRaw    string
		toRaw      string
		sinceRaw   string
		stepRaw    string
		aggFlags   []string
		whereFlags []string
		groupFlags []string
		topN       int
	)

	cmd := &cobra.Command{
		Use:   "query-metrics [metric]",
		Short: "Query metric time series directly from an offline daily or coarse rollup archive (.db or .db.zst)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dbPath = strings.TrimSpace(dbPath)
			if dbPath == "" {
				return usageError("--db is required")
			}

			name := strings.TrimSpace(metricName)
			if len(args) == 1 {
				argName := strings.TrimSpace(args[0])
				if name != "" && argName != "" && name != argName {
					return usageError("metric name provided both positionally (%q) and via --metric (%q)", argName, name)
				}
				if name == "" {
					name = argName
				}
			}
			if name == "" {
				return usageError("metric name is required (pass --metric <name> or positional <name>)")
			}
			if topN < 0 {
				return usageError("--top must be non-negative")
			}

			whereMap, err := parseArchiveKeyValues(whereFlags, "--where")
			if err != nil {
				return err
			}
			aggs := parseArchiveCSV(aggFlags)
			if len(aggs) == 0 {
				aggs = []string{"avg"}
			}
			groupBy := parseArchiveCSV(groupFlags)

			var stepDur time.Duration
			if strings.TrimSpace(stepRaw) != "" {
				parsedStep, stepErr := parseArchiveDuration(stepRaw)
				if stepErr != nil {
					return usageError("invalid --step %q: %v", stepRaw, stepErr)
				}
				stepDur = parsedStep
			}

			from, err := parseArchiveTimestamp(fromRaw)
			if err != nil {
				return usageError("invalid --from %q: %v", fromRaw, err)
			}
			to, err := parseArchiveTimestamp(toRaw)
			if err != nil {
				return usageError("invalid --to %q: %v", toRaw, err)
			}

			var sinceDur time.Duration
			sinceChanged := cmd.Flags().Changed("since")
			if sinceChanged || strings.TrimSpace(sinceRaw) != "" {
				parsedSince, sinceErr := parseArchiveDuration(sinceRaw)
				if sinceErr != nil {
					return usageError("invalid --since %q: %v", sinceRaw, sinceErr)
				}
				sinceDur = parsedSince
			}

			archStore, err := storage.OpenArchive(dbPath)
			if err != nil {
				return runtimeError(err)
			}
			defer func() {
				if closeErr := archStore.Close(); closeErr != nil && app.logger != nil {
					app.logger.Error("close archive storage failed", "error", closeErr)
				}
			}()

			explicitTime := sinceChanged || !from.IsZero() || !to.IsZero()
			if !explicitTime {
				if periodStart, periodEnd, ok := archStore.ArchivePeriodBounds(); ok {
					from = periodStart
					to = periodEnd
				}
			}
			if to.IsZero() {
				to = time.Now().UTC()
			}
			if from.IsZero() {
				if sinceDur <= 0 {
					sinceDur = time.Hour
				}
				from = to.Add(-sinceDur)
			}
			if to.Before(from) {
				return usageError("--to (%s) must not be before --from (%s)", to.Format(time.RFC3339), from.Format(time.RFC3339))
			}

			result, err := archStore.QueryMetrics(cmd.Context(), model.MetricQuery{
				Project:      project,
				Name:         name,
				From:         from,
				To:           to,
				Step:         stepDur,
				Aggregations: aggs,
				Where:        whereMap,
				GroupBy:      groupBy,
				Top:          topN,
			})
			if err != nil {
				return runtimeError(err)
			}

			if app.jsonOutput {
				return app.writeJSON(cmd, result)
			}

			out := cmd.OutOrStdout()
			if _, writeErr := fmt.Fprintf(
				out,
				"metric=%s from=%s to=%s step=%s resolution=%s series=%d\n",
				result.Name,
				result.From.UTC().Format(time.RFC3339),
				result.To.UTC().Format(time.RFC3339),
				result.Step,
				result.Resolution,
				len(result.Series),
			); writeErr != nil {
				return runtimeError(writeErr)
			}
			for _, series := range result.Series {
				if _, writeErr := fmt.Fprintf(out, "  series points=%d labels=%v\n", len(series.Points), series.Labels); writeErr != nil {
					return runtimeError(writeErr)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&dbPath, "db", "", "Path to offline .db or .db.zst archive file (required)")
	cmd.Flags().StringVar(&metricName, "metric", "", "Metric name to query (or pass as positional argument)")
	cmd.Flags().StringVar(&project, "project", "", "Filter by project ID or slug")
	cmd.Flags().StringVar(&fromRaw, "from", "", "Window start timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&toRaw, "to", "", "Window end timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&sinceRaw, "since", "", "Relative lookback window (e.g. 15m, 1h, 7d, 2w)")
	cmd.Flags().StringVar(&stepRaw, "step", "", "Bucket step duration (e.g. 10s, 1m, 1h, 24h, 1d)")
	cmd.Flags().StringSliceVar(&aggFlags, "agg", []string{"avg"}, "Aggregations (avg,sum,min,max,last,count,rate,p50,p90,p95,p99)")
	cmd.Flags().StringArrayVar(&whereFlags, "where", nil, "Attribute filter in key=value form (repeatable)")
	cmd.Flags().StringArrayVar(&groupFlags, "group-by", nil, "Group series by attribute key (repeatable)")
	cmd.Flags().IntVar(&topN, "top", 0, "Limit grouped results to top N series")
	return cmd
}

func parseArchiveTimestamp(raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if ts, err := time.Parse(layout, trimmed); err == nil {
			return ts.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("expected RFC3339 or YYYY-MM-DD")
}

func parseArchiveDuration(raw string) (time.Duration, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, fmt.Errorf("duration cannot be empty")
	}
	if strings.HasPrefix(trimmed, "-") {
		return 0, fmt.Errorf("duration must be positive")
	}
	if d, err := time.ParseDuration(trimmed); err == nil {
		if d <= 0 {
			return 0, fmt.Errorf("duration must be positive")
		}
		return d, nil
	}

	const (
		dayDur  = 24 * time.Hour
		weekDur = 7 * dayDur
	)
	var total time.Duration
	remaining := trimmed
	for len(remaining) > 0 {
		numEnd := 0
		seenDot := false
		for numEnd < len(remaining) {
			ch := remaining[numEnd]
			if ch >= '0' && ch <= '9' {
				numEnd++
				continue
			}
			if ch == '.' && !seenDot {
				seenDot = true
				numEnd++
				continue
			}
			break
		}
		if numEnd == 0 || (numEnd == 1 && remaining[0] == '.') {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		value, err := strconv.ParseFloat(remaining[:numEnd], 64)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", raw, err)
		}
		remaining = remaining[numEnd:]

		unitEnd := 0
		for unitEnd < len(remaining) {
			ch := remaining[unitEnd]
			if (ch >= '0' && ch <= '9') || ch == '.' {
				break
			}
			unitEnd++
		}
		if unitEnd == 0 {
			return 0, fmt.Errorf("missing unit in duration %q", raw)
		}
		unit := remaining[:unitEnd]
		remaining = remaining[unitEnd:]

		var unitDur time.Duration
		switch unit {
		case "w":
			unitDur = weekDur
		case "d":
			unitDur = dayDur
		case "h":
			unitDur = time.Hour
		case "m":
			unitDur = time.Minute
		case "s":
			unitDur = time.Second
		case "ms":
			unitDur = time.Millisecond
		case "us", "µs":
			unitDur = time.Microsecond
		case "ns":
			unitDur = time.Nanosecond
		default:
			return 0, fmt.Errorf("unknown duration unit %q", unit)
		}
		total += time.Duration(value * float64(unitDur))
	}
	if total <= 0 {
		return 0, fmt.Errorf("duration must be positive")
	}
	return total, nil
}

func parseArchiveKeyValues(entries []string, flagName string) (map[string]string, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(entries))
	for _, entry := range entries {
		key, value, ok := strings.Cut(entry, "=")
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !ok || key == "" {
			return nil, usageError("invalid %s value %q: expected key=value", flagName, entry)
		}
		out[key] = value
	}
	return out, nil
}

func parseArchiveCSV(entries []string) []string {
	var out []string
	for _, entry := range entries {
		for item := range strings.SplitSeq(entry, ",") {
			trimmed := strings.TrimSpace(item)
			if trimmed != "" {
				out = append(out, trimmed)
			}
		}
	}
	return out
}
