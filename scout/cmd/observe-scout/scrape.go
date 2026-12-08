// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/scout/collect/promscrape"
)

func (app *cliApp) newScrapeCommand() *cobra.Command {
	var (
		targetURL    string
		dryRun       bool
		allow        []string
		keepLabels   []string
		timeout      time.Duration
		maxBodyBytes int64
		maxSamples   int
	)

	cmd := &cobra.Command{
		Use:   "scrape",
		Short: "Inspect a Prometheus /metrics endpoint in dry-run mode",
		Long: "Fetch a Prometheus text exposition /metrics endpoint and display the series " +
			"that would be published plus the count filtered out, without publishing any telemetry.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(targetURL) == "" {
				return usageError("--url is required")
			}
			if !dryRun {
				return usageError("--dry-run is required; configure metrics.scrape in observe-scout.yaml for continuous publishing")
			}

			result, err := promscrape.DryRun(cmd.Context(), promscrape.DryRunOptions{
				URL:          targetURL,
				Allow:        allow,
				KeepLabels:   keepLabels,
				Timeout:      timeout,
				MaxBodyBytes: maxBodyBytes,
				MaxSamples:   maxSamples,
			})
			if err != nil {
				return runtimeError(err)
			}

			if app.jsonOutput {
				return app.writeJSON(cmd, result)
			}

			out := cmd.OutOrStdout()
			for _, sample := range result.Series {
				_, _ = fmt.Fprintf(out, "%s %s%s %s\n",
					sample.Kind,
					sample.Name,
					formatAttributes(sample.Attributes),
					strconv.FormatFloat(sample.Value, 'g', -1, 64),
				)
			}
			_, _ = fmt.Fprintf(out, "prospective: %d, filtered_out: %d, total_parsed: %d, malformed: %d\n",
				len(result.Series),
				result.FilteredOut,
				result.TotalParsed,
				result.MalformedLines,
			)
			return nil
		},
	}

	cmd.Flags().StringVar(&targetURL, "url", "", "Prometheus /metrics endpoint URL to scrape")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Fetch and print prospective series without publishing or advancing counter state")
	cmd.Flags().StringSliceVar(&allow, "allow", nil, "Optional metric name allowlist to preview filtering")
	cmd.Flags().StringSliceVar(&keepLabels, "keep-labels", nil, "Optional label name allowlist to preview label filtering")
	cmd.Flags().DurationVar(&timeout, "timeout", promscrape.DefaultTimeout, "Maximum HTTP request timeout for the scrape")
	cmd.Flags().Int64Var(&maxBodyBytes, "max-body-bytes", promscrape.DefaultMaxBodyBytes, "Maximum response body size in bytes")
	cmd.Flags().IntVar(&maxSamples, "max-samples", promscrape.DefaultMaxSamples, "Maximum number of filtered samples accepted")
	return cmd
}

func formatAttributes(attrs map[string]string) string {
	if len(attrs) == 0 {
		return ""
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(strconv.Quote(attrs[k]))
	}
	b.WriteByte('}')
	return b.String()
}
