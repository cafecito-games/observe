// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/storage"
)

const backfillDayLayout = "2006-01-02"

func (app *cliApp) newRollupCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rollup",
		Short: "Backfill and manage long-horizon coarse metric rollup tiers",
	}
	cmd.AddCommand(app.newRollupBackfillCommand())
	return cmd
}

func (app *cliApp) newRollupBackfillCommand() *cobra.Command {
	var (
		configPath   string
		fromStr      string
		toStr        string
		tiers        []string
		sourceStr    string
		dryRun       bool
		allowPartial bool
	)

	cmd := &cobra.Command{
		Use:   "backfill",
		Short: "Populate coarse metric rollup tiers from local or archived daily partitions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(configPath) == "" {
				return usageError("--config is required")
			}

			fromTime, err := parseStrictUTCDate("--from", fromStr)
			if err != nil {
				return err
			}
			toTime, err := parseStrictUTCDate("--to", toStr)
			if err != nil {
				return err
			}
			if toTime.Before(fromTime) {
				return usageError("--from %s must not be after --to %s", fromTime.Format(backfillDayLayout), toTime.Format(backfillDayLayout))
			}

			sourceMode, err := storage.ParseBackfillSource(sourceStr)
			if err != nil {
				return usageError("%v", err)
			}
			if err := storage.ValidateBackfillTierNames(tiers); err != nil {
				return usageError("%v", err)
			}

			cfg, err := config.Load(configPath)
			if err != nil {
				return runtimeError(fmt.Errorf("load config: %w", err))
			}
			if _, err := storage.ResolveBackfillTiers(cfg.Storage, tiers); err != nil {
				return usageError("%v", err)
			}

			var archiver archive.Archiver
			if sourceMode != storage.BackfillSourceLocal && cfg.Storage.Archive.Enabled {
				s3Archiver, archErr := archive.NewS3Archiver(cfg.Storage.Archive)
				if archErr != nil {
					return runtimeError(fmt.Errorf("initialize s3 archiver: %w", archErr))
				}
				archiver = s3Archiver
			}

			var store *storage.Store
			if dryRun {
				store, err = storage.OpenReadOnly(
					cfg.Storage,
					cfg.Projects,
					storage.WithLogger(app.logger),
				)
			} else {
				store, err = storage.Open(
					cfg.Storage,
					cfg.Projects,
					storage.WithLogger(app.logger),
					storage.WithoutProjectUsageWarmup(),
				)
			}
			if err != nil {
				return runtimeError(fmt.Errorf("open storage: %w", err))
			}
			defer func() {
				if closeErr := store.Close(); closeErr != nil && app.logger != nil {
					app.logger.Error("close storage failed", "error", closeErr)
				}
			}()

			sigCtx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			report, backfillErr := store.BackfillRollupTiers(sigCtx, storage.BackfillOptions{
				From:         fromTime,
				To:           toTime,
				Tiers:        tiers,
				Source:       sourceMode,
				Archiver:     archiver,
				DryRun:       dryRun,
				AllowPartial: allowPartial,
				Progress: func(p storage.BackfillProgress) {
					switch p.Status {
					case "skipped":
						_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%d/%d] %s: skipped (already rolled up)\n", p.Index, p.Total, p.Day)
					case "unavailable":
						_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%d/%d] %s: unavailable (%s)\n", p.Index, p.Total, p.Day, p.Reason)
					default:
						verb := "wrote"
						if dryRun {
							verb = "would write"
						}
						_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%d/%d] %s: %s %d bucket(s) from %s\n", p.Index, p.Total, p.Day, verb, p.BucketsWritten, p.Source)
					}
				},
			})

			if backfillErr != nil && !errors.Is(backfillErr, storage.ErrBackfillIncomplete) {
				if errors.Is(backfillErr, storage.ErrInvalidBackfillOption) {
					return usageError("%v", backfillErr)
				}
				return runtimeError(backfillErr)
			}

			if app.jsonOutput {
				if writeErr := app.writeJSON(cmd, report); writeErr != nil {
					return writeErr
				}
			} else {
				if writeErr := writeBackfillSummaryText(cmd, report); writeErr != nil {
					return runtimeError(writeErr)
				}
			}

			if backfillErr != nil {
				return runtimeError(backfillErr)
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "", "Path to observe.yaml configuration file (required)")
	cmd.Flags().StringVar(&fromStr, "from", "", "Inclusive UTC start date in YYYY-MM-DD format (required)")
	cmd.Flags().StringVar(&toStr, "to", "", "Inclusive UTC end date in YYYY-MM-DD format (required)")
	cmd.Flags().StringSliceVar(&tiers, "tier", nil, "Coarse rollup tier(s) to backfill (repeatable; defaults to all configured tiers)")
	cmd.Flags().StringVar(&sourceStr, "source", string(storage.BackfillSourceAuto), "Partition source: local, archive, or auto")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview days and bucket counts without creating or writing rollup files")
	cmd.Flags().BoolVar(&allowPartial, "allow-partial", false, "Allow writing coarse buckets with incomplete covered windows or days")
	return cmd
}

func parseStrictUTCDate(flagName, raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, usageError("%s is required (expected YYYY-MM-DD)", flagName)
	}
	parsed, err := time.Parse(backfillDayLayout, trimmed)
	if err != nil || parsed.Format(backfillDayLayout) != trimmed {
		return time.Time{}, usageError("invalid %s %q: expected YYYY-MM-DD", flagName, raw)
	}
	return parsed.UTC(), nil
}

func writeBackfillSummaryText(cmd *cobra.Command, report storage.BackfillReport) error {
	out := cmd.OutOrStdout()
	mode := "Backfill"
	bucketVerb := "buckets_written"
	if report.DryRun {
		mode = "Backfill dry-run"
		bucketVerb = "buckets_planned"
	}
	if _, err := fmt.Fprintf(
		out,
		"%s %s..%s (source=%s): days_total=%d processed=%d skipped=%d unavailable=%d %s=%d\n",
		mode, report.From, report.To, report.Source,
		report.DaysTotal, report.DaysProcessed, report.DaysSkipped, report.DaysUnavailable,
		bucketVerb, report.BucketsWritten,
	); err != nil {
		return err
	}
	for _, tier := range report.Tiers {
		if _, err := fmt.Fprintf(
			out,
			"  tier %s: processed=%d skipped=%d failed=%d %s=%d\n",
			tier.Tier, tier.DaysProcessed, tier.DaysSkipped, tier.DaysFailed, bucketVerb, tier.BucketsWritten,
		); err != nil {
			return err
		}
	}
	if len(report.PartialBuckets) > 0 {
		if _, err := fmt.Fprintf(out, "Partial buckets (%d):\n", len(report.PartialBuckets)); err != nil {
			return err
		}
		for _, pb := range report.PartialBuckets {
			if _, err := fmt.Fprintf(out, "  - %s %s (%s): %s\n", pb.Tier, pb.BucketStart, pb.PeriodKey, pb.Reason); err != nil {
				return err
			}
		}
	}
	if len(report.UnavailableDays) > 0 {
		if _, err := fmt.Fprintf(out, "Unavailable days (%d):\n", len(report.UnavailableDays)); err != nil {
			return err
		}
		for _, ud := range report.UnavailableDays {
			if _, err := fmt.Fprintf(out, "  - %s: %s\n", ud.Day, ud.Reason); err != nil {
				return err
			}
		}
	}
	for _, warning := range report.Warnings {
		if _, err := fmt.Fprintf(out, "Warning: %s\n", warning); err != nil {
			return err
		}
	}
	return nil
}
