// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/cli/internal/charts"
	"github.com/cafecito-games/observe/sdk/go/client"
)

// cliMetricQueryResult mirrors client.MetricQueryResult including additive
// tier-routing disclosure fields so the CLI remains buildable with GOWORK=off
// before sdk/go cuts a new module tag containing them.
type cliMetricQueryResult struct {
	Name        string                      `json:"name"`
	From        time.Time                   `json:"from"`
	To          time.Time                   `json:"to"`
	Step        time.Duration               `json:"step"`
	Resolution  time.Duration               `json:"resolution"`
	CoveredFrom time.Time                   `json:"covered_from,omitzero"`
	Partial     bool                        `json:"partial,omitempty"`
	Series      []client.MetricSeriesResult `json:"series"`
}

func (r *cliMetricQueryResult) toClientResult() *client.MetricQueryResult {
	if r == nil {
		return nil
	}
	return &client.MetricQueryResult{
		Name:   r.Name,
		From:   r.From,
		To:     r.To,
		Step:   r.Step,
		Series: r.Series,
	}
}

type detailedMetricsBackend interface {
	QueryMetricsDetailed(ctx context.Context, query client.MetricQuery) (*cliMetricQueryResult, error)
}

func (app *cliApp) fetchMetricQuery(
	ctx context.Context,
	backend cliBackend,
	query client.MetricQuery,
) (*cliMetricQueryResult, error) {
	if detailed, ok := backend.(detailedMetricsBackend); ok {
		return detailed.QueryMetricsDetailed(ctx, query)
	}
	if app.backendFactory != nil {
		res, err := backend.QueryMetrics(ctx, query)
		if err != nil {
			return nil, err
		}
		if res == nil {
			return &cliMetricQueryResult{}, nil
		}
		return &cliMetricQueryResult{
			Name:   res.Name,
			From:   res.From,
			To:     res.To,
			Step:   res.Step,
			Series: res.Series,
		}, nil
	}

	cb, ok := backend.(*clientBackend)
	if !ok {
		res, err := backend.QueryMetrics(ctx, query)
		if err != nil {
			return nil, err
		}
		if res == nil {
			return &cliMetricQueryResult{}, nil
		}
		return &cliMetricQueryResult{
			Name:   res.Name,
			From:   res.From,
			To:     res.To,
			Step:   res.Step,
			Series: res.Series,
		}, nil
	}

	params := url.Values{}
	if query.Project != "" {
		params.Set("project", query.Project)
	}
	if query.Name != "" {
		params.Set("name", query.Name)
	}
	if !query.From.IsZero() {
		params.Set("from", query.From.UTC().Format(time.RFC3339Nano))
	}
	if !query.To.IsZero() {
		params.Set("to", query.To.UTC().Format(time.RFC3339Nano))
	}
	if query.Step > 0 {
		params.Set("step", query.Step.String())
	}
	if len(query.Aggregations) > 0 {
		params.Set("agg", strings.Join(query.Aggregations, ","))
	}
	if len(query.Where) > 0 {
		keys := make([]string, 0, len(query.Where))
		for key := range query.Where {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			params.Add("where", key+"="+query.Where[key])
		}
	}
	if len(query.GroupBy) > 0 {
		params.Set("group_by", strings.Join(query.GroupBy, ","))
	}
	if query.Top > 0 {
		params.Set("top", strconv.Itoa(query.Top))
	}

	endpoint := cb.baseURL + "/v1/metrics/query"
	if encoded := params.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build metrics query request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if token := strings.TrimSpace(cb.token); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	httpClient := cb.httpClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request GET /v1/metrics/query: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, client.DefaultMaxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read GET /v1/metrics/query response: %w", err)
	}
	if int64(len(body)) > client.DefaultMaxResponseBytes {
		return nil, fmt.Errorf("GET /v1/metrics/query response exceeds %d bytes", client.DefaultMaxResponseBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, decodeCLIAPIError(resp.StatusCode, body)
	}

	var result cliMetricQueryResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode GET /v1/metrics/query response: %w", err)
	}
	if result.Series == nil {
		result.Series = []client.MetricSeriesResult{}
	}
	return &result, nil
}

func formatMetricResolutionNote(requestedStep time.Duration, result *cliMetricQueryResult, alwaysShowResolution bool) string {
	if result == nil {
		return ""
	}
	coarserThanRequested := requestedStep > 0 && result.Resolution > requestedStep
	clipped := !result.CoveredFrom.IsZero()
	partial := result.Partial
	if !alwaysShowResolution && !coarserThanRequested && !clipped && !partial {
		return ""
	}

	var parts []string
	if result.Resolution > 0 {
		if coarserThanRequested {
			parts = append(parts, fmt.Sprintf("served at %s resolution (requested step %s)", result.Resolution, requestedStep))
		} else {
			parts = append(parts, fmt.Sprintf("served at %s resolution", result.Resolution))
		}
	}
	if clipped {
		parts = append(parts, fmt.Sprintf("covered from %s", result.CoveredFrom.UTC().Format(time.RFC3339)))
	}
	if partial {
		parts = append(parts, "partial coverage (one or more rollup periods missing)")
	}
	if len(parts) == 0 {
		return ""
	}
	return "Note: " + strings.Join(parts, "; ")
}

const envObserveServerBin = "OBSERVE_SERVER_BIN"

func resolveObserveServerBinary() (string, error) {
	if override := strings.TrimSpace(os.Getenv(envObserveServerBin)); override != "" {
		info, err := os.Stat(override)
		if err != nil {
			return "", fmt.Errorf("%s=%q: %w", envObserveServerBin, override, err)
		}
		if info.IsDir() {
			return "", fmt.Errorf("%s=%q is a directory", envObserveServerBin, override)
		}
		return override, nil
	}

	binaryName := "observe-server"
	if runtime.GOOS == "windows" {
		binaryName += ".exe"
	}
	if exePath, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(exePath), binaryName)
		if info, statErr := os.Stat(sibling); statErr == nil && !info.IsDir() {
			return sibling, nil
		}
	}
	if found, err := exec.LookPath(binaryName); err == nil {
		return found, nil
	}
	return "", fmt.Errorf(
		"offline --db metric queries require the %s binary (install it alongside observe, add it to PATH, or set %s)",
		binaryName, envObserveServerBin,
	)
}

func (app *cliApp) fetchArchiveMetricQuery(
	ctx context.Context,
	dbPath string,
	metricName string,
	project string,
	fromRaw string,
	toRaw string,
	sinceRaw string,
	sinceChanged bool,
	stepRaw string,
	aggs []string,
	whereFlags []string,
	groupBy []string,
	topN int,
) (*cliMetricQueryResult, error) {
	serverBin, err := resolveObserveServerBinary()
	if err != nil {
		return nil, err
	}

	args := []string{
		"--json",
		"archive",
		"query-metrics",
		"--db", dbPath,
		"--metric", metricName,
	}
	if strings.TrimSpace(project) != "" {
		args = append(args, "--project", project)
	}
	if strings.TrimSpace(fromRaw) != "" {
		args = append(args, "--from", fromRaw)
	}
	if strings.TrimSpace(toRaw) != "" {
		args = append(args, "--to", toRaw)
	}
	if sinceChanged && strings.TrimSpace(sinceRaw) != "" {
		args = append(args, "--since", sinceRaw)
	}
	if strings.TrimSpace(stepRaw) != "" {
		args = append(args, "--step", stepRaw)
	}
	if len(aggs) > 0 {
		args = append(args, "--agg", strings.Join(aggs, ","))
	}
	for _, w := range whereFlags {
		args = append(args, "--where", w)
	}
	for _, g := range groupBy {
		args = append(args, "--group-by", g)
	}
	if topN > 0 {
		args = append(args, "--top", strconv.Itoa(topN))
	}

	var stdout, stderr bytes.Buffer
	proc := exec.CommandContext(ctx, serverBin, args...)
	proc.Stdout = &stdout
	proc.Stderr = &stderr
	if err := proc.Run(); err != nil {
		errText := strings.TrimSpace(stderr.String())
		if errText != "" {
			return nil, fmt.Errorf("%s", errText)
		}
		return nil, fmt.Errorf("run %s archive query-metrics: %w", serverBin, err)
	}

	var result cliMetricQueryResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		return nil, fmt.Errorf("decode archive query-metrics JSON: %w", err)
	}
	if result.Series == nil {
		result.Series = []client.MetricSeriesResult{}
	}
	return &result, nil
}

// cliMetricNameInfo mirrors model.MetricNameInfo including the additive origin
// field so the CLI remains buildable with GOWORK=off before sdk/go cuts a new
// module tag containing client.MetricNameInfo.Origin.
type cliMetricNameInfo struct {
	ProjectID  string              `json:"project_id"`
	Name       string              `json:"name"`
	Type       client.MetricType   `json:"type"`
	Unit       string              `json:"unit,omitempty"`
	Origin     string              `json:"origin,omitempty"`
	Series     int                 `json:"series"`
	Attributes map[string][]string `json:"attributes,omitempty"`
}

func (app *cliApp) fetchMetricNames(ctx context.Context, project string) ([]cliMetricNameInfo, error) {
	if app.backendFactory != nil {
		backend, err := app.backendFactory(false)
		if err != nil {
			return nil, err
		}
		defer func() { _ = backend.Close() }()

		rawNames, err := backend.ListMetricNames(ctx, project)
		if err != nil {
			return nil, runtimeError(err)
		}
		names := make([]cliMetricNameInfo, 0, len(rawNames))
		for _, item := range rawNames {
			names = append(names, cliMetricNameInfo{
				ProjectID:  item.ProjectID,
				Name:       item.Name,
				Type:       item.Type,
				Unit:       item.Unit,
				Series:     item.Series,
				Attributes: item.Attributes,
			})
		}
		return names, nil
	}

	if err := app.applyConnectionProfile(); err != nil {
		return nil, err
	}

	targetURL := strings.TrimRight(strings.TrimSpace(app.url), "/")
	if targetURL == "" {
		return nil, usageError("--url (or %s) is required", envObserveURL)
	}
	if app.logger != nil {
		app.logger.Debug("connecting to observe query api", "url", targetURL)
	}

	endpoint := targetURL + "/v1/metrics/names"
	if project != "" {
		params := url.Values{}
		params.Set("project", project)
		endpoint += "?" + params.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, runtimeError(fmt.Errorf("build metrics names request: %w", err))
	}
	req.Header.Set("Accept", "application/json")
	if token := strings.TrimSpace(app.token); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	httpClient := app.httpClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, runtimeError(fmt.Errorf("request GET /v1/metrics/names: %w", err))
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, client.DefaultMaxResponseBytes+1))
	if err != nil {
		return nil, runtimeError(fmt.Errorf("read GET /v1/metrics/names response: %w", err))
	}
	if int64(len(body)) > client.DefaultMaxResponseBytes {
		return nil, runtimeError(fmt.Errorf("GET /v1/metrics/names response exceeds %d bytes", client.DefaultMaxResponseBytes))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, runtimeError(decodeCLIAPIError(resp.StatusCode, body))
	}

	names, err := decodeCLIMetricNameSlice(body)
	if err != nil {
		return nil, runtimeError(fmt.Errorf("decode GET /v1/metrics/names response: %w", err))
	}
	return names, nil
}

func decodeCLIMetricNameSlice(body []byte) ([]cliMetricNameInfo, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []cliMetricNameInfo{}, nil
	}
	if trimmed[0] == '[' {
		var direct []cliMetricNameInfo
		if err := json.Unmarshal(trimmed, &direct); err != nil {
			return nil, err
		}
		if direct == nil {
			return []cliMetricNameInfo{}, nil
		}
		return direct, nil
	}

	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &envelope); err != nil {
		return nil, err
	}
	for _, key := range []string{"metrics", "names", "items"} {
		raw, ok := envelope[key]
		if !ok {
			continue
		}
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			return []cliMetricNameInfo{}, nil
		}
		var out []cliMetricNameInfo
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		if out == nil {
			return []cliMetricNameInfo{}, nil
		}
		return out, nil
	}
	return []cliMetricNameInfo{}, nil
}

func (app *cliApp) newMetricsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "metrics",
		Short: "Inspect and query time-series metrics",
	}
	cmd.AddCommand(
		app.newMetricsNamesCommand(),
		app.newMetricsQueryCommand(),
		app.newMetricsDeleteCommand(),
	)
	return cmd
}

func (app *cliApp) newMetricsNamesCommand() *cobra.Command {
	var project string

	cmd := &cobra.Command{
		Use:   "names",
		Short: "List catalogued metric names, types, units, provenance, and known attributes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			names, err := app.fetchMetricNames(cmd.Context(), project)
			if err != nil {
				return err
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, names)
			}

			out := cmd.OutOrStdout()
			if len(names) == 0 {
				_, _ = fmt.Fprintln(out, "No metrics found.")
				return nil
			}

			rows := make([][]string, 0, len(names))
			for _, item := range names {
				attrKeys := make([]string, 0, len(item.Attributes))
				for key := range item.Attributes {
					attrKeys = append(attrKeys, key)
				}
				slices.Sort(attrKeys)
				attrsText := "-"
				if len(attrKeys) > 0 {
					attrsText = strings.Join(attrKeys, ",")
				}
				unit := item.Unit
				if unit == "" {
					unit = "-"
				}
				origin := item.Origin
				if origin == "" {
					origin = "-"
				}
				rows = append(rows, []string{
					item.ProjectID,
					item.Name,
					string(item.Type),
					unit,
					origin,
					strconv.Itoa(item.Series),
					attrsText,
				})
			}
			return runtimeError(writeTable(out, []string{"PROJECT", "NAME", "TYPE", "UNIT", "ORIGIN", "SERIES", "ATTRIBUTES"}, rows))
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Filter by project ID or slug")
	return cmd
}

func (app *cliApp) newMetricsQueryCommand() *cobra.Command {
	var (
		dbPath     string
		project    string
		whereFlags []string
		aggFlags   []string
		sinceRaw   string
		fromRaw    string
		toRaw      string
		stepRaw    string
		groupFlags []string
		topN       int
		showChart  bool
		threshold  float64
		width      int
		height     int
	)

	cmd := &cobra.Command{
		Use:   "query <name>",
		Short: "Query metric time series as JSON, aligned tables, or Unicode Braille charts",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			metricName := strings.TrimSpace(args[0])
			if metricName == "" {
				return usageError("metric name is required")
			}

			dbPath = strings.TrimSpace(dbPath)
			if dbPath != "" && cmd.Root().PersistentFlags().Changed("url") {
				return usageError("--db and --url are mutually exclusive")
			}

			whereMap, err := parseKeyValueFlags(whereFlags, "--where")
			if err != nil {
				return err
			}
			aggs := parseCSVFlags(aggFlags)
			if len(aggs) == 0 {
				aggs = []string{"avg"}
			}
			groupBy := parseCSVFlags(groupFlags)

			var stepDur time.Duration
			if strings.TrimSpace(stepRaw) != "" {
				parsedStep, stepErr := parseDuration(stepRaw)
				if stepErr != nil {
					return usageError("invalid --step %q: %v", stepRaw, stepErr)
				}
				stepDur = parsedStep
			}

			if topN < 0 {
				return usageError("--top must be non-negative")
			}
			if width < 0 {
				return usageError("--width must be non-negative")
			}
			if height < 0 {
				return usageError("--height must be non-negative")
			}

			renderResult := func(result *cliMetricQueryResult, alwaysShowResolution bool) error {
				if app.jsonOutput {
					return app.writeJSON(cmd, result)
				}

				out := cmd.OutOrStdout()
				clientResult := result.toClientResult()
				note := formatMetricResolutionNote(stepDur, result, alwaysShowResolution)
				if showChart {
					chartOpts := metricChartOptions{
						aggs:         aggs,
						groupBy:      groupBy,
						topN:         topN,
						hasThreshold: cmd.Flags().Changed("threshold"),
						threshold:    threshold,
						width:        width,
						height:       height,
					}
					rendered := renderMetricChart(clientResult, chartOpts)
					if _, writeErr := fmt.Fprintln(out, rendered); writeErr != nil {
						return runtimeError(writeErr)
					}
					if note != "" {
						_, writeErr := fmt.Fprintln(out, note)
						return runtimeError(writeErr)
					}
					return nil
				}

				if err := renderMetricTable(out, clientResult, aggs); err != nil {
					return runtimeError(err)
				}
				if note != "" {
					_, writeErr := fmt.Fprintln(out, note)
					return runtimeError(writeErr)
				}
				return nil
			}

			if dbPath != "" {
				// Validate explicit time flags locally before spawning observe-server.
				if strings.TrimSpace(fromRaw) != "" {
					if _, parseErr := parseTimestamp(fromRaw); parseErr != nil {
						return parseErr
					}
				}
				if strings.TrimSpace(toRaw) != "" {
					if _, parseErr := parseTimestamp(toRaw); parseErr != nil {
						return parseErr
					}
				}
				if cmd.Flags().Changed("since") {
					if _, parseErr := parseDuration(sinceRaw); parseErr != nil {
						return parseErr
					}
				}
				result, queryErr := app.fetchArchiveMetricQuery(
					cmd.Context(),
					dbPath,
					metricName,
					project,
					fromRaw,
					toRaw,
					sinceRaw,
					cmd.Flags().Changed("since"),
					stepRaw,
					aggs,
					whereFlags,
					groupBy,
					topN,
				)
				if queryErr != nil {
					return runtimeError(queryErr)
				}
				return renderResult(result, true)
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				from, to, rangeErr := resolveTimeRange(time.Now().UTC(), timeRangeOptions{
					sinceRaw:      sinceRaw,
					sinceChanged:  cmd.Flags().Changed("since"),
					fromRaw:       fromRaw,
					toRaw:         toRaw,
					defaultSince:  time.Hour,
					offline:       backend.Offline(),
					archiveDay:    backend.ArchiveDay(),
					requireBounds: true,
				})
				if rangeErr != nil {
					return rangeErr
				}

				query := client.MetricQuery{
					Project:      project,
					Name:         metricName,
					From:         from,
					To:           to,
					Step:         stepDur,
					Aggregations: aggs,
					Where:        whereMap,
					GroupBy:      groupBy,
					Top:          topN,
				}
				result, queryErr := app.fetchMetricQuery(cmd.Context(), backend, query)
				if queryErr != nil {
					return runtimeError(queryErr)
				}
				return renderResult(result, false)
			})
		},
	}

	cmd.Flags().StringVar(&dbPath, "db", "", "Path to a local .db or .db.zst archive file for offline query (mutually exclusive with --url)")
	cmd.Flags().StringVar(&project, "project", "", "Filter by project ID or slug")
	cmd.Flags().StringArrayVar(&whereFlags, "where", nil, "Attribute filter in key=value form (repeatable)")
	cmd.Flags().StringSliceVar(&aggFlags, "agg", []string{"avg"}, "Aggregations (avg,sum,min,max,last,count,rate,p50,p90,p95,p99)")
	cmd.Flags().StringVar(&sinceRaw, "since", "1h", "Relative lookback window (e.g. 15m, 1h, 7d, 2w)")
	cmd.Flags().StringVar(&fromRaw, "from", "", "Window start timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&toRaw, "to", "", "Window end timestamp (RFC3339 or YYYY-MM-DD)")
	cmd.Flags().StringVar(&stepRaw, "step", "", "Bucket resolution (e.g. 10s, 1m, 5m, 1h)")
	cmd.Flags().StringArrayVar(&groupFlags, "group-by", nil, "Group series by attribute key (repeatable)")
	cmd.Flags().IntVar(&topN, "top", 0, "Limit grouped results to top N series")
	cmd.Flags().BoolVar(&showChart, "chart", false, "Render Unicode Braille line chart or horizontal bar chart")
	cmd.Flags().Float64Var(&threshold, "threshold", 0, "Optional horizontal reference threshold line for --chart")
	cmd.Flags().IntVar(&width, "width", 80, "Chart width in terminal columns")
	cmd.Flags().IntVar(&height, "height", 14, "Chart height in terminal rows")
	return cmd
}

type metricChartOptions struct {
	aggs         []string
	groupBy      []string
	topN         int
	hasThreshold bool
	threshold    float64
	width        int
	height       int
}

func renderMetricChart(result *client.MetricQueryResult, opts metricChartOptions) string {
	width := opts.width
	if width <= 0 {
		width = 80
	}
	height := opts.height
	if height <= 0 {
		height = 14
	}

	unit := ""
	if result != nil && len(result.Series) > 0 {
		unit = result.Series[0].Unit
	}

	// Horizontal bar ranking when --top + --group-by is requested.
	if opts.topN > 0 && len(opts.groupBy) > 0 {
		if result == nil || len(result.Series) == 0 {
			return fmt.Sprintf("%s: no data", metricResultName(result))
		}
		primaryAgg := opts.aggs[0]
		items := make([]charts.BarItem, 0, len(result.Series))
		for _, series := range result.Series {
			val, ok := seriesMetricSummaryValue(series, primaryAgg)
			if !ok {
				continue
			}
			label := formatLabels(series.Labels)
			if label == "-" {
				label = series.Name
			}
			items = append(items, charts.BarItem{
				Label: label,
				Value: val,
				Unit:  series.Unit,
			})
		}
		if len(items) == 0 {
			return fmt.Sprintf("%s (%s): no data", result.Name, primaryAgg)
		}
		slices.SortFunc(items, func(a, b charts.BarItem) int {
			switch {
			case a.Value > b.Value:
				return -1
			case a.Value < b.Value:
				return 1
			default:
				return strings.Compare(a.Label, b.Label)
			}
		})
		if len(items) > opts.topN {
			items = items[:opts.topN]
		}

		header := fmt.Sprintf("%s (%s, top %d by %s)", result.Name, primaryAgg, len(items), strings.Join(opts.groupBy, ","))
		bars := charts.HorizontalBarsWithOptions(items, charts.BarChartOptions{
			Width:       width,
			DefaultUnit: unit,
		})
		return header + "\n" + bars
	}

	// Multi-series Braille line chart.
	var chartSeries []charts.Series
	if result != nil {
		multiSeries := len(result.Series) > 1
		for _, series := range result.Series {
			labelPrefix := ""
			if multiSeries {
				labelPrefix = formatLabels(series.Labels)
				if labelPrefix == "-" {
					labelPrefix = series.Name
				}
			}
			for _, agg := range opts.aggs {
				points := make([]charts.Point, 0, len(series.Points))
				for _, pt := range series.Points {
					if val, ok := pt.Values[agg]; ok && !math.IsNaN(val) && !math.IsInf(val, 0) {
						points = append(points, charts.Point{
							Time:  pt.Timestamp,
							Value: val,
						})
					}
				}
				if len(points) == 0 {
					continue
				}
				name := agg
				if labelPrefix != "" {
					if len(opts.aggs) == 1 {
						name = labelPrefix
					} else {
						name = labelPrefix + " " + agg
					}
				}
				chartSeries = append(chartSeries, charts.Series{
					Name:   name,
					Points: points,
				})
			}
		}
	}

	lineOpts := charts.LineChartOptions{
		Title:      metricResultName(result),
		Width:      width,
		Height:     height,
		Unit:       unit,
		ShowLegend: true,
	}
	if opts.hasThreshold {
		lineOpts.Threshold = &charts.Threshold{
			Value: opts.threshold,
			Label: "threshold " + charts.FormatValue(opts.threshold, unit),
		}
	}

	return charts.LineChart(chartSeries, lineOpts)
}

func renderMetricTable(out interface{ Write([]byte) (int, error) }, result *client.MetricQueryResult, aggs []string) error {
	if result == nil || len(result.Series) == 0 {
		_, err := fmt.Fprintln(out, "No metric data found.")
		return err
	}

	summaryHeaders := append([]string{"SERIES", "UNIT"}, upperStrings(aggs)...)
	summaryRows := make([][]string, 0, len(result.Series))
	for _, series := range result.Series {
		label := formatLabels(series.Labels)
		if label == "-" {
			label = series.Name
		}
		unit := series.Unit
		if unit == "" {
			unit = "-"
		}
		row := make([]string, 0, 2+len(aggs))
		row = append(row, label, unit)
		for _, agg := range aggs {
			if val, ok := seriesMetricSummaryValue(series, agg); ok {
				row = append(row, charts.FormatValue(val, series.Unit))
			} else {
				row = append(row, "-")
			}
		}
		summaryRows = append(summaryRows, row)
	}
	if err := writeTable(out, summaryHeaders, summaryRows); err != nil {
		return err
	}

	// Also print per-bucket time-series rows when a single series has points.
	if len(result.Series) == 1 && len(result.Series[0].Points) > 0 {
		series := result.Series[0]
		if _, err := fmt.Fprintln(out); err != nil {
			return err
		}
		pointHeaders := append([]string{"TIMESTAMP", "COUNT"}, upperStrings(aggs)...)
		pointRows := make([][]string, 0, len(series.Points))
		for _, pt := range series.Points {
			row := make([]string, 0, 2+len(aggs))
			row = append(row, formatTimeShort(pt.Timestamp), strconv.FormatInt(pt.Count, 10))
			for _, agg := range aggs {
				if val, ok := pt.Values[agg]; ok {
					row = append(row, charts.FormatValue(val, series.Unit))
				} else {
					row = append(row, "-")
				}
			}
			pointRows = append(pointRows, row)
		}
		return writeTable(out, pointHeaders, pointRows)
	}

	return nil
}

func seriesMetricSummaryValue(series client.MetricSeriesResult, agg string) (float64, bool) {
	if val, ok := series.Summary[agg]; ok && !math.IsNaN(val) && !math.IsInf(val, 0) {
		return val, true
	}
	for i := len(series.Points) - 1; i >= 0; i-- {
		if val, ok := series.Points[i].Values[agg]; ok && !math.IsNaN(val) && !math.IsInf(val, 0) {
			return val, true
		}
	}
	return 0, false
}

func metricResultName(result *client.MetricQueryResult) string {
	if result == nil || result.Name == "" {
		return "metrics"
	}
	return result.Name
}

func upperStrings(values []string) []string {
	out := make([]string, len(values))
	for i, val := range values {
		out[i] = strings.ToUpper(val)
	}
	return out
}
