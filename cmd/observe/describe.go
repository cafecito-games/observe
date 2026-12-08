// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type flagSchema struct {
	Name      string `json:"name"`
	Shorthand string `json:"shorthand,omitempty"`
	Type      string `json:"type"`
	Default   string `json:"default,omitempty"`
	Usage     string `json:"usage"`
}

type commandSchema struct {
	Path        string          `json:"path"`
	Use         string          `json:"use"`
	Short       string          `json:"short"`
	Flags       []flagSchema    `json:"flags,omitempty"`
	Subcommands []commandSchema `json:"subcommands,omitempty"`
}

type timeRangeFormats struct {
	DurationExamples  []string `json:"duration_examples"`
	DurationUnits     []string `json:"duration_units"`
	TimestampLayouts  []string `json:"timestamp_layouts"`
	OfflineArchiveTip string   `json:"offline_archive_behavior"`
}

type describeSchema struct {
	Name               string           `json:"name"`
	Version            string           `json:"version"`
	Commit             string           `json:"commit"`
	Date               string           `json:"date"`
	ExitCodes          map[string]int   `json:"exit_codes"`
	EnvironmentVars    []string         `json:"environment_vars"`
	GlobalFlags        []flagSchema     `json:"global_flags"`
	MetricAggregations []string         `json:"metric_aggregations"`
	TimeRangeFormats   timeRangeFormats `json:"time_range_formats"`
	Commands           []commandSchema  `json:"commands"`
}

func (app *cliApp) newDescribeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "describe",
		Short: "Describe CLI commands, flags, metric aggregations, time formats, and exit codes",
		Long:  "Outputs a machine-readable description of all Observe CLI commands, flags, supported metric aggregations, time-range formats, and exit codes.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := cmd.Root()
			schema := buildDescribeSchema(root)
			if app.jsonOutput {
				return app.writeJSON(cmd, schema)
			}

			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "observe %s — %d top-level commands\n", schema.Version, len(schema.Commands))
			_, _ = fmt.Fprintln(out, "Run `observe describe --json` for the complete machine-readable schema.")
			_, _ = fmt.Fprintln(out)
			_, _ = fmt.Fprintf(out, "Metric aggregations: %s\n", strings.Join(schema.MetricAggregations, ", "))
			_, _ = fmt.Fprintf(out, "Duration examples:   %s\n", strings.Join(schema.TimeRangeFormats.DurationExamples, ", "))
			_, _ = fmt.Fprintf(out, "Exit codes:          ok=%d, failure=%d, usage=%d\n\n", exitCodeOK, exitCodeFailure, exitCodeUsage)
			_, _ = fmt.Fprintln(out, "Commands:")
			for _, entry := range schema.Commands {
				_, _ = fmt.Fprintf(out, "  %-14s %s\n", entry.Path, entry.Short)
			}
			return nil
		},
	}
}

func buildDescribeSchema(root *cobra.Command) describeSchema {
	globalFlags := extractFlagSchemas(root.PersistentFlags())
	commands := make([]commandSchema, 0, len(root.Commands()))
	for _, sub := range root.Commands() {
		if sub.Hidden || sub.Name() == "help" || sub.Name() == "completion" {
			continue
		}
		commands = append(commands, buildCommandSchema(sub))
	}
	slices.SortFunc(commands, func(a, b commandSchema) int {
		return strings.Compare(a.Path, b.Path)
	})

	return describeSchema{
		Name:    "observe",
		Version: version,
		Commit:  commit,
		Date:    date,
		ExitCodes: map[string]int{
			"ok":          exitCodeOK,
			"failure":     exitCodeFailure,
			"usage_error": exitCodeUsage,
		},
		EnvironmentVars: []string{
			envObserveConfigFile,
			envObserveProfile,
			envObserveURL,
			envObserveToken,
			envObserveAdminToken,
			envObserveDSN,
			envSentryDSN,
		},
		GlobalFlags: globalFlags,
		MetricAggregations: []string{
			"avg", "sum", "min", "max", "last", "count", "rate",
			"p50", "p90", "p95", "p99",
		},
		TimeRangeFormats: timeRangeFormats{
			DurationExamples:  []string{"30s", "15m", "1h", "6h", "24h", "7d", "14d", "2w"},
			DurationUnits:     []string{"ns", "us", "ms", "s", "m", "h", "d", "w"},
			TimestampLayouts:  []string{"RFC3339", "RFC3339Nano", "YYYY-MM-DD"},
			OfflineArchiveTip: "When --db is set without explicit --since/--from/--to, log/feedback/trace/session queries scan the entire archive and metrics queries infer the archive day window.",
		},
		Commands: commands,
	}
}

func buildCommandSchema(cmd *cobra.Command) commandSchema {
	path := strings.TrimSpace(strings.TrimPrefix(cmd.CommandPath(), "observe"))
	if path == "" {
		path = cmd.Name()
	}
	schema := commandSchema{
		Path:  path,
		Use:   cmd.Use,
		Short: cmd.Short,
		Flags: extractFlagSchemas(cmd.NonInheritedFlags()),
	}
	for _, sub := range cmd.Commands() {
		if sub.Hidden || sub.Name() == "help" {
			continue
		}
		schema.Subcommands = append(schema.Subcommands, buildCommandSchema(sub))
	}
	slices.SortFunc(schema.Subcommands, func(a, b commandSchema) int {
		return strings.Compare(a.Path, b.Path)
	})
	return schema
}

func extractFlagSchemas(flagSet *pflag.FlagSet) []flagSchema {
	var out []flagSchema
	flagSet.VisitAll(func(flag *pflag.Flag) {
		if flag.Hidden {
			return
		}
		out = append(out, flagSchema{
			Name:      flag.Name,
			Shorthand: flag.Shorthand,
			Type:      flag.Value.Type(),
			Default:   flag.DefValue,
			Usage:     flag.Usage,
		})
	})
	return out
}
