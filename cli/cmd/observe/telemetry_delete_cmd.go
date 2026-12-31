// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func (app *cliApp) newIssuesDeleteCommand() *cobra.Command {
	var (
		project string
		dryRun  bool
		yes     bool
	)

	cmd := &cobra.Command{
		Use:   "delete <group_id>",
		Short: "Permanently delete an issue group and all of its events",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			groupID := strings.TrimSpace(args[0])
			if groupID == "" {
				return usageError("group_id is required")
			}

			deleteClient, err := app.newTelemetryDeleteClient()
			if err != nil {
				return err
			}

			options := cliIssueDeleteOptions{
				Project: strings.TrimSpace(project),
				DryRun:  dryRun,
			}

			if !dryRun && !yes {
				previewOpts := options
				previewOpts.DryRun = true
				preview, previewErr := deleteClient.deleteIssue(cmd.Context(), groupID, previewOpts)
				if previewErr != nil {
					return runtimeError(previewErr)
				}
				prompt := fmt.Sprintf(
					"Delete issue group %q (project %s: %d event(s), %d attachment(s) across %d partition(s))? [y/N]: ",
					preview.GroupID, preview.ProjectID, preview.EventsDeleted, preview.AttachmentsDeleted, preview.PartitionsAffected,
				)
				if confirmErr := confirmDeletion(cmd, prompt); confirmErr != nil {
					return confirmErr
				}
			}

			result, err := deleteClient.deleteIssue(cmd.Context(), groupID, options)
			if err != nil {
				return runtimeError(err)
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, result)
			}

			verb := "Deleted"
			if result.DryRun {
				verb = "Would delete"
			}
			_, writeErr := fmt.Fprintf(
				cmd.OutOrStdout(),
				"%s issue %s (project %s): %d event(s), %d attachment(s) across %d partition(s)\n",
				verb, result.GroupID, result.ProjectID, result.EventsDeleted, result.AttachmentsDeleted, result.PartitionsAffected,
			)
			return runtimeError(writeErr)
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Optional project ID or slug guard")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview what would be deleted without modifying storage")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip interactive confirmation prompt")
	return cmd
}

func (app *cliApp) newMetricsDeleteCommand() *cobra.Command {
	var (
		project     string
		name        string
		env         string
		environment string
		release     string
		sinceRaw    string
		fromRaw     string
		toRaw       string
		dryRun      bool
		yes         bool
	)

	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete ingested metric buckets and now-empty series metadata",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			projectVal := strings.TrimSpace(project)
			if projectVal == "" {
				return usageError("--project is required")
			}
			envVal, err := resolveDeleteEnvFlag(env, environment)
			if err != nil {
				return err
			}
			nameVal := strings.TrimSpace(name)
			releaseVal := strings.TrimSpace(release)
			if nameVal == "" && envVal == "" && releaseVal == "" {
				return usageError("at least one of --name, --env/--environment, or --release is required")
			}
			from, to, err := app.resolveOptionalDeleteTimeRange(cmd, sinceRaw, fromRaw, toRaw)
			if err != nil {
				return err
			}

			deleteClient, err := app.newTelemetryDeleteClient()
			if err != nil {
				return err
			}

			filter := cliMetricDeleteFilter{
				Project:     projectVal,
				Name:        nameVal,
				Environment: envVal,
				Release:     releaseVal,
				From:        from,
				To:          to,
				DryRun:      dryRun,
			}

			if !dryRun && !yes {
				previewFilter := filter
				previewFilter.DryRun = true
				preview, previewErr := deleteClient.deleteMetrics(cmd.Context(), previewFilter)
				if previewErr != nil {
					return runtimeError(previewErr)
				}
				coarseSuffix := formatCLICoarseMetricDeleteSummary(preview)
				prompt := fmt.Sprintf(
					"Delete %d 10s bucket(s), %d 1m bucket(s) across %d partition(s)%s and prune %d of %d matched series for project %s? [y/N]: ",
					preview.Buckets10sDeleted, preview.Buckets1mDeleted, preview.PartitionsAffected,
					coarseSuffix, preview.SeriesPruned, preview.SeriesMatched, preview.ProjectID,
				)
				if confirmErr := confirmDeletion(cmd, prompt); confirmErr != nil {
					return confirmErr
				}
			}

			result, err := deleteClient.deleteMetrics(cmd.Context(), filter)
			if err != nil {
				return runtimeError(err)
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, result)
			}

			verb := "Deleted"
			if result.DryRun {
				verb = "Would delete"
			}
			coarseSuffix := formatCLICoarseMetricDeleteSummary(result)
			_, writeErr := fmt.Fprintf(
				cmd.OutOrStdout(),
				"%s metrics (project %s): %d 10s bucket(s), %d 1m bucket(s) across %d partition(s)%s; %d/%d series pruned\n",
				verb, result.ProjectID, result.Buckets10sDeleted, result.Buckets1mDeleted,
				result.PartitionsAffected, coarseSuffix, result.SeriesPruned, result.SeriesMatched,
			)
			return runtimeError(writeErr)
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Project ID or slug (required)")
	cmd.Flags().StringVar(&name, "name", "", "Exact metric name to delete")
	cmd.Flags().StringVar(&env, "env", "", "Filter by environment")
	cmd.Flags().StringVar(&environment, "environment", "", "Filter by environment (alias for --env)")
	cmd.Flags().StringVar(&release, "release", "", "Filter by release")
	cmd.Flags().StringVar(&sinceRaw, "since", "", "Relative lookback window (e.g. 1h, 24h, 7d)")
	cmd.Flags().StringVar(&fromRaw, "from", "", "Inclusive start timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&toRaw, "to", "", "Inclusive end timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview what would be deleted without modifying storage")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip interactive confirmation prompt")
	return cmd
}

func (app *cliApp) newLogsDeleteCommand() *cobra.Command {
	var (
		project     string
		env         string
		environment string
		release     string
		service     string
		sinceRaw    string
		fromRaw     string
		toRaw       string
		dryRun      bool
		yes         bool
	)

	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete ingested log records matching a project and selector",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			projectVal := strings.TrimSpace(project)
			if projectVal == "" {
				return usageError("--project is required")
			}
			envVal, err := resolveDeleteEnvFlag(env, environment)
			if err != nil {
				return err
			}
			releaseVal := strings.TrimSpace(release)
			serviceVal := strings.TrimSpace(service)
			if envVal == "" && releaseVal == "" && serviceVal == "" {
				return usageError("at least one of --env/--environment, --release, or --service is required")
			}
			from, to, err := app.resolveOptionalDeleteTimeRange(cmd, sinceRaw, fromRaw, toRaw)
			if err != nil {
				return err
			}

			deleteClient, err := app.newTelemetryDeleteClient()
			if err != nil {
				return err
			}

			filter := cliLogDeleteFilter{
				Project:     projectVal,
				Environment: envVal,
				Release:     releaseVal,
				Service:     serviceVal,
				From:        from,
				To:          to,
				DryRun:      dryRun,
			}

			if !dryRun && !yes {
				previewFilter := filter
				previewFilter.DryRun = true
				preview, previewErr := deleteClient.deleteLogs(cmd.Context(), previewFilter)
				if previewErr != nil {
					return runtimeError(previewErr)
				}
				prompt := fmt.Sprintf(
					"Delete %d log(s) across %d partition(s) for project %s? [y/N]: ",
					preview.LogsDeleted, preview.PartitionsAffected, preview.ProjectID,
				)
				if confirmErr := confirmDeletion(cmd, prompt); confirmErr != nil {
					return confirmErr
				}
			}

			result, err := deleteClient.deleteLogs(cmd.Context(), filter)
			if err != nil {
				return runtimeError(err)
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, result)
			}

			verb := "Deleted"
			if result.DryRun {
				verb = "Would delete"
			}
			_, writeErr := fmt.Fprintf(
				cmd.OutOrStdout(),
				"%s logs (project %s): %d log(s) across %d partition(s)\n",
				verb, result.ProjectID, result.LogsDeleted, result.PartitionsAffected,
			)
			return runtimeError(writeErr)
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Project ID or slug (required)")
	cmd.Flags().StringVar(&env, "env", "", "Filter by environment")
	cmd.Flags().StringVar(&environment, "environment", "", "Filter by environment (alias for --env)")
	cmd.Flags().StringVar(&release, "release", "", "Filter by release")
	cmd.Flags().StringVar(&service, "service", "", "Filter by service")
	cmd.Flags().StringVar(&sinceRaw, "since", "", "Relative lookback window (e.g. 1h, 24h, 7d)")
	cmd.Flags().StringVar(&fromRaw, "from", "", "Inclusive start timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&toRaw, "to", "", "Inclusive end timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview what would be deleted without modifying storage")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip interactive confirmation prompt")
	return cmd
}

func (app *cliApp) newEventsDeleteCommand() *cobra.Command {
	var (
		project     string
		env         string
		environment string
		release     string
		service     string
		sinceRaw    string
		fromRaw     string
		toRaw       string
		dryRun      bool
		yes         bool
	)

	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete ingested error events and reconcile affected issue groups",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			projectVal := strings.TrimSpace(project)
			if projectVal == "" {
				return usageError("--project is required")
			}
			envVal, err := resolveDeleteEnvFlag(env, environment)
			if err != nil {
				return err
			}
			releaseVal := strings.TrimSpace(release)
			serviceVal := strings.TrimSpace(service)
			if envVal == "" && releaseVal == "" && serviceVal == "" {
				return usageError("at least one of --env/--environment, --release, or --service is required")
			}
			from, to, err := app.resolveOptionalDeleteTimeRange(cmd, sinceRaw, fromRaw, toRaw)
			if err != nil {
				return err
			}

			deleteClient, err := app.newTelemetryDeleteClient()
			if err != nil {
				return err
			}

			filter := cliEventDeleteFilter{
				Project:     projectVal,
				Environment: envVal,
				Release:     releaseVal,
				Service:     serviceVal,
				From:        from,
				To:          to,
				DryRun:      dryRun,
			}

			if !dryRun && !yes {
				previewFilter := filter
				previewFilter.DryRun = true
				preview, previewErr := deleteClient.deleteEvents(cmd.Context(), previewFilter)
				if previewErr != nil {
					return runtimeError(previewErr)
				}
				prompt := fmt.Sprintf(
					"Delete %d event(s), %d attachment(s) across %d partition(s) (%d issue group(s) deleted, %d updated) for project %s? [y/N]: ",
					preview.EventsDeleted, preview.AttachmentsDeleted, preview.PartitionsAffected,
					preview.IssueGroupsDeleted, preview.IssueGroupsUpdated, preview.ProjectID,
				)
				if confirmErr := confirmDeletion(cmd, prompt); confirmErr != nil {
					return confirmErr
				}
			}

			result, err := deleteClient.deleteEvents(cmd.Context(), filter)
			if err != nil {
				return runtimeError(err)
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, result)
			}

			verb := "Deleted"
			if result.DryRun {
				verb = "Would delete"
			}
			_, writeErr := fmt.Fprintf(
				cmd.OutOrStdout(),
				"%s events (project %s): %d event(s), %d attachment(s) across %d partition(s); %d issue group(s) deleted, %d updated\n",
				verb, result.ProjectID, result.EventsDeleted, result.AttachmentsDeleted,
				result.PartitionsAffected, result.IssueGroupsDeleted, result.IssueGroupsUpdated,
			)
			return runtimeError(writeErr)
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Project ID or slug (required)")
	cmd.Flags().StringVar(&env, "env", "", "Filter by environment")
	cmd.Flags().StringVar(&environment, "environment", "", "Filter by environment (alias for --env)")
	cmd.Flags().StringVar(&release, "release", "", "Filter by release")
	cmd.Flags().StringVar(&service, "service", "", "Filter by service")
	cmd.Flags().StringVar(&sinceRaw, "since", "", "Relative lookback window (e.g. 1h, 24h, 7d)")
	cmd.Flags().StringVar(&fromRaw, "from", "", "Inclusive start timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&toRaw, "to", "", "Inclusive end timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview what would be deleted without modifying storage")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip interactive confirmation prompt")
	return cmd
}

func (app *cliApp) newTracesDeleteCommand() *cobra.Command {
	var (
		project     string
		env         string
		environment string
		release     string
		service     string
		sinceRaw    string
		fromRaw     string
		toRaw       string
		dryRun      bool
		yes         bool
	)

	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete ingested performance transactions matching a project and selector",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			projectVal := strings.TrimSpace(project)
			if projectVal == "" {
				return usageError("--project is required")
			}
			envVal, err := resolveDeleteEnvFlag(env, environment)
			if err != nil {
				return err
			}
			releaseVal := strings.TrimSpace(release)
			serviceVal := strings.TrimSpace(service)
			if envVal == "" && releaseVal == "" && serviceVal == "" {
				return usageError("at least one of --env/--environment, --release, or --service is required")
			}
			from, to, err := app.resolveOptionalDeleteTimeRange(cmd, sinceRaw, fromRaw, toRaw)
			if err != nil {
				return err
			}

			deleteClient, err := app.newTelemetryDeleteClient()
			if err != nil {
				return err
			}

			filter := cliTraceDeleteFilter{
				Project:     projectVal,
				Environment: envVal,
				Release:     releaseVal,
				Service:     serviceVal,
				From:        from,
				To:          to,
				DryRun:      dryRun,
			}

			if !dryRun && !yes {
				previewFilter := filter
				previewFilter.DryRun = true
				preview, previewErr := deleteClient.deleteTraces(cmd.Context(), previewFilter)
				if previewErr != nil {
					return runtimeError(previewErr)
				}
				prompt := fmt.Sprintf(
					"Delete %d transaction(s) across %d partition(s) for project %s? [y/N]: ",
					preview.TransactionsDeleted, preview.PartitionsAffected, preview.ProjectID,
				)
				if confirmErr := confirmDeletion(cmd, prompt); confirmErr != nil {
					return confirmErr
				}
			}

			result, err := deleteClient.deleteTraces(cmd.Context(), filter)
			if err != nil {
				return runtimeError(err)
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, result)
			}

			verb := "Deleted"
			if result.DryRun {
				verb = "Would delete"
			}
			_, writeErr := fmt.Fprintf(
				cmd.OutOrStdout(),
				"%s traces (project %s): %d transaction(s) across %d partition(s)\n",
				verb, result.ProjectID, result.TransactionsDeleted, result.PartitionsAffected,
			)
			return runtimeError(writeErr)
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Project ID or slug (required)")
	cmd.Flags().StringVar(&env, "env", "", "Filter by environment")
	cmd.Flags().StringVar(&environment, "environment", "", "Filter by environment (alias for --env)")
	cmd.Flags().StringVar(&release, "release", "", "Filter by release")
	cmd.Flags().StringVar(&service, "service", "", "Filter by service")
	cmd.Flags().StringVar(&sinceRaw, "since", "", "Relative lookback window (e.g. 1h, 24h, 7d)")
	cmd.Flags().StringVar(&fromRaw, "from", "", "Inclusive start timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&toRaw, "to", "", "Inclusive end timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview what would be deleted without modifying storage")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip interactive confirmation prompt")
	return cmd
}

func formatCLICoarseMetricDeleteSummary(result *cliMetricDeleteResult) string {
	if result == nil || (result.RollupPeriodsAffected == 0 &&
		len(result.CoarseBucketsDeleted) == 0 &&
		len(result.CoarseBucketsRebuilt) == 0 &&
		len(result.CoarseBucketsDestroyedUnrebuildable) == 0) {
		return ""
	}
	var parts []string
	if formatted := formatCLICoarseCounts("deleted", result.CoarseBucketsDeleted); formatted != "" {
		parts = append(parts, formatted)
	}
	if formatted := formatCLICoarseCounts("rebuilt", result.CoarseBucketsRebuilt); formatted != "" {
		parts = append(parts, formatted)
	}
	if formatted := formatCLICoarseCounts("destroyed unrebuildable", result.CoarseBucketsDestroyedUnrebuildable); formatted != "" {
		parts = append(parts, formatted)
	}
	if len(parts) == 0 {
		return fmt.Sprintf(" across %d rollup period(s)", result.RollupPeriodsAffected)
	}
	return fmt.Sprintf(" (%s across %d rollup period(s))", strings.Join(parts, ", "), result.RollupPeriodsAffected)
}

func formatCLICoarseCounts(label string, counts map[string]int64) string {
	if len(counts) == 0 {
		return ""
	}
	keys := make([]string, 0, len(counts))
	for k, v := range counts {
		if v > 0 {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	slices.Sort(keys)
	items := make([]string, 0, len(keys))
	for _, k := range keys {
		items = append(items, fmt.Sprintf("%s=%d", k, counts[k]))
	}
	return fmt.Sprintf("coarse %s: %s", label, strings.Join(items, " "))
}

func resolveDeleteEnvFlag(rawEnv, rawEnvironment string) (string, error) {
	envVal := strings.TrimSpace(rawEnv)
	environmentVal := strings.TrimSpace(rawEnvironment)
	if envVal != "" && environmentVal != "" && envVal != environmentVal {
		return "", usageError("conflicting --env %q and --environment %q", envVal, environmentVal)
	}
	if environmentVal != "" {
		return environmentVal, nil
	}
	return envVal, nil
}

func (app *cliApp) resolveOptionalDeleteTimeRange(cmd *cobra.Command, sinceRaw, fromRaw, toRaw string) (time.Time, time.Time, error) {
	sinceChanged := cmd.Flags().Changed("since")
	fromTrim := strings.TrimSpace(fromRaw)
	toTrim := strings.TrimSpace(toRaw)
	if !sinceChanged && fromTrim == "" && toTrim == "" {
		return time.Time{}, time.Time{}, nil
	}
	return resolveTimeRange(app.currentTime().UTC(), timeRangeOptions{
		sinceRaw:     sinceRaw,
		sinceChanged: sinceChanged,
		fromRaw:      fromRaw,
		toRaw:        toRaw,
	})
}

func confirmDeletion(cmd *cobra.Command, prompt string) error {
	promptOut := cmd.ErrOrStderr()
	if _, writeErr := fmt.Fprint(promptOut, prompt); writeErr != nil {
		return runtimeError(writeErr)
	}
	confirmed, confirmErr := readConfirmation(cmd.InOrStdin())
	if confirmErr != nil {
		return runtimeError(confirmErr)
	}
	if !confirmed {
		_, _ = fmt.Fprintln(promptOut)
		return runtimeError(errors.New("deletion aborted"))
	}
	return nil
}
