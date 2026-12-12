// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

const (
	comparisonSchemaVersion = "1"

	defaultWarnThresholdPct  = 20.0
	defaultNoiseMultiplier   = 2.0
	defaultMinNoiseFloorPct  = 10.0
	defaultHighVarianceCVPct = 15.0
)

const (
	statusOK                 = "ok"
	statusImproved           = "improved"
	statusNoisy              = "noisy"
	statusRegressionWarn     = "regression_warn"
	statusMissingInCandidate = "missing_in_candidate"
	statusNewInCandidate     = "new_in_candidate"
)

type compareOptions struct {
	baselinePath      string
	candidatePath     string
	outPath           string
	summaryOutPath    string
	warnThresholdPct  float64
	noiseMultiplier   float64
	minNoiseFloorPct  float64
	highVarianceCVPct float64
	enforce           bool
}

type comparisonReport struct {
	SchemaVersion string                `json:"schema_version"`
	GeneratedAt   string                `json:"generated_at"`
	Mode          string                `json:"mode"`
	Thresholds    comparisonThresholds  `json:"thresholds"`
	Baseline      reportSourceMetadata  `json:"baseline"`
	Candidate     reportSourceMetadata  `json:"candidate"`
	Comparability comparabilitySummary  `json:"comparability"`
	Summary       comparisonTotals      `json:"summary"`
	Variance      varianceOverview      `json:"variance"`
	Benchmarks    []benchmarkComparison `json:"benchmarks"`
}

type comparisonThresholds struct {
	WarnThresholdPct  float64 `json:"warn_threshold_pct"`
	NoiseMultiplier   float64 `json:"noise_multiplier"`
	MinNoiseFloorPct  float64 `json:"min_noise_floor_pct"`
	HighVarianceCVPct float64 `json:"high_variance_cv_pct"`
}

type reportSourceMetadata struct {
	Path        string      `json:"path"`
	Profile     string      `json:"profile"`
	GeneratedAt string      `json:"generated_at,omitempty"`
	Git         gitMetadata `json:"git"`
	Environment envMetadata `json:"environment"`
	Count       int         `json:"count"`
	Benchtime   string      `json:"benchtime"`
}

type comparabilitySummary struct {
	Comparable            bool     `json:"comparable"`
	ProfileMatch          bool     `json:"profile_match"`
	FixturesMatch         bool     `json:"fixtures_match"`
	EnvironmentMatch      bool     `json:"environment_match"`
	EnvironmentDiffs      []string `json:"environment_diffs,omitempty"`
	ComparabilityWarnings []string `json:"warnings,omitempty"`
}

type comparisonTotals struct {
	Total              int `json:"total"`
	OK                 int `json:"ok"`
	Improved           int `json:"improved"`
	Noisy              int `json:"noisy"`
	RegressionWarn     int `json:"regression_warn"`
	MissingInCandidate int `json:"missing_in_candidate"`
	NewInCandidate     int `json:"new_in_candidate"`
}

type varianceOverview struct {
	BaselineMedianCVPct  float64 `json:"baseline_median_cv_pct"`
	BaselineMaxCVPct     float64 `json:"baseline_max_cv_pct"`
	CandidateMedianCVPct float64 `json:"candidate_median_cv_pct"`
	CandidateMaxCVPct    float64 `json:"candidate_max_cv_pct"`
	HighVarianceCount    int     `json:"high_variance_count"`
}

type benchmarkComparison struct {
	Name        string            `json:"name"`
	Status      string            `json:"status"`
	Reasons     []string          `json:"reasons,omitempty"`
	NsPerOp     *metricComparison `json:"ns_per_op,omitempty"`
	BytesPerOp  *metricComparison `json:"bytes_per_op,omitempty"`
	AllocsPerOp *metricComparison `json:"allocs_per_op,omitempty"`
	P99Ms       *metricComparison `json:"p99_ms,omitempty"`
	PeakHeapMB  *metricComparison `json:"peak_heap_mb,omitempty"`
	DiskAmp     *metricComparison `json:"disk_amp,omitempty"`
}

type metricComparison struct {
	BaselineMedian  float64 `json:"baseline_median"`
	CandidateMedian float64 `json:"candidate_median"`
	DeltaPct        float64 `json:"delta_pct"`
	BaselineCVPct   float64 `json:"baseline_cv_percent"`
	CandidateCVPct  float64 `json:"candidate_cv_percent"`
	CombinedCVPct   float64 `json:"combined_cv_percent"`
	NoiseFloorPct   float64 `json:"noise_floor_pct"`
	WithinNoise     bool    `json:"within_noise"`
	HighVariance    bool    `json:"high_variance"`
}

func newStorageBenchCompareCommand(stdout io.Writer) *cobra.Command {
	var opts compareOptions

	cmd := &cobra.Command{
		Use:   "compare",
		Short: "Compare a storage benchmark JSON report against a documented baseline with variance reporting",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := validateCompareOptions(opts); err != nil {
				return err
			}
			return executeCompare(opts, stdout)
		},
	}

	cmd.Flags().StringVar(&opts.baselinePath, "baseline", "", "Path to baseline JSON report")
	cmd.Flags().StringVar(&opts.candidatePath, "candidate", "", "Path to candidate JSON report")
	cmd.Flags().StringVar(&opts.outPath, "out", "", "Optional path to write machine-readable comparison JSON")
	cmd.Flags().StringVar(&opts.summaryOutPath, "summary-out", "", "Optional path to write Markdown summary report")
	cmd.Flags().Float64Var(&opts.warnThresholdPct, "warn-threshold-pct", defaultWarnThresholdPct, "Minimum regression percentage to warn on")
	cmd.Flags().Float64Var(&opts.noiseMultiplier, "noise-multiplier", defaultNoiseMultiplier, "Multiplier applied to combined CV% to establish the timing noise floor")
	cmd.Flags().Float64Var(&opts.minNoiseFloorPct, "min-noise-floor-pct", defaultMinNoiseFloorPct, "Minimum timing noise floor percentage")
	cmd.Flags().Float64Var(&opts.highVarianceCVPct, "high-variance-cv-pct", defaultHighVarianceCVPct, "CV% threshold above which timing measurements are classified as noisy")
	cmd.Flags().BoolVar(&opts.enforce, "enforce", false, "Exit non-zero if comparable non-noisy regressions or deterministic resource regressions exceed thresholds (default: warn-only)")

	return cmd
}

func validateCompareOptions(opts compareOptions) error {
	if strings.TrimSpace(opts.baselinePath) == "" {
		return errors.New("--baseline is required")
	}
	if strings.TrimSpace(opts.candidatePath) == "" {
		return errors.New("--candidate is required")
	}
	if opts.warnThresholdPct <= 0 {
		return errors.New("--warn-threshold-pct must be positive")
	}
	if opts.noiseMultiplier < 0 {
		return errors.New("--noise-multiplier must be non-negative")
	}
	if opts.minNoiseFloorPct < 0 {
		return errors.New("--min-noise-floor-pct must be non-negative")
	}
	if opts.highVarianceCVPct <= 0 {
		return errors.New("--high-variance-cv-pct must be positive")
	}
	return nil
}

func executeCompare(opts compareOptions, stdout io.Writer) error {
	baseline, err := readBenchmarkReport(opts.baselinePath)
	if err != nil {
		return fmt.Errorf("read baseline report %q: %w", opts.baselinePath, err)
	}
	candidate, err := readBenchmarkReport(opts.candidatePath)
	if err != nil {
		return fmt.Errorf("read candidate report %q: %w", opts.candidatePath, err)
	}

	report := compareReports(baseline, candidate, opts)

	if opts.outPath != "" {
		encoded, marshalErr := json.MarshalIndent(report, "", "  ")
		if marshalErr != nil {
			return fmt.Errorf("encode comparison JSON: %w", marshalErr)
		}
		encoded = append(encoded, '\n')
		if writeErr := writeFileCreatingParent(opts.outPath, encoded); writeErr != nil {
			return fmt.Errorf("write comparison JSON: %w", writeErr)
		}
	}

	if opts.summaryOutPath != "" {
		var markdown bytes.Buffer
		writeComparisonMarkdown(&markdown, report)
		if writeErr := writeFileCreatingParent(opts.summaryOutPath, markdown.Bytes()); writeErr != nil {
			return fmt.Errorf("write comparison Markdown summary: %w", writeErr)
		}
	}

	writeComparisonTable(stdout, report)

	if opts.enforce {
		if !report.Comparability.ProfileMatch || !report.Comparability.FixturesMatch {
			return fmt.Errorf("cannot enforce thresholds across mismatched workloads: %s",
				strings.Join(report.Comparability.ComparabilityWarnings, "; "))
		}
		if report.Summary.RegressionWarn > 0 {
			return fmt.Errorf("detected %d benchmark regression(s) exceeding thresholds", report.Summary.RegressionWarn)
		}
	}
	return nil
}

func readBenchmarkReport(path string) (benchmarkReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return benchmarkReport{}, err
	}
	var report benchmarkReport
	if err := json.Unmarshal(data, &report); err != nil {
		return benchmarkReport{}, err
	}
	if report.SchemaVersion == "" {
		return benchmarkReport{}, errors.New("missing schema_version in benchmark report")
	}
	return report, nil
}

func compareReports(baseline, candidate benchmarkReport, opts compareOptions) comparisonReport {
	thresholds := comparisonThresholds{
		WarnThresholdPct:  opts.warnThresholdPct,
		NoiseMultiplier:   opts.noiseMultiplier,
		MinNoiseFloorPct:  opts.minNoiseFloorPct,
		HighVarianceCVPct: opts.highVarianceCVPct,
	}

	comparability := evaluateComparability(baseline, candidate)

	baselineByName := make(map[string]benchmarkEntry, len(baseline.Benchmarks))
	order := make([]string, 0, len(baseline.Benchmarks)+len(candidate.Benchmarks))
	for _, entry := range baseline.Benchmarks {
		baselineByName[entry.Name] = entry
		order = append(order, entry.Name)
	}

	candidateByName := make(map[string]benchmarkEntry, len(candidate.Benchmarks))
	for _, entry := range candidate.Benchmarks {
		candidateByName[entry.Name] = entry
		if _, seen := baselineByName[entry.Name]; !seen {
			order = append(order, entry.Name)
		}
	}

	comparisons := make([]benchmarkComparison, 0, len(order))
	var (
		totals      comparisonTotals
		baselineCVs []float64
		candCVs     []float64
		highVarCnt  int
	)

	for _, name := range order {
		baseEntry, hasBase := baselineByName[name]
		candEntry, hasCand := candidateByName[name]

		switch {
		case hasBase && !hasCand:
			comparisons = append(comparisons, benchmarkComparison{
				Name:    name,
				Status:  statusMissingInCandidate,
				Reasons: []string{"benchmark present in baseline but missing from candidate"},
			})
			totals.MissingInCandidate++
			totals.Total++
			continue
		case !hasBase && hasCand:
			comparisons = append(comparisons, benchmarkComparison{
				Name:    name,
				Status:  statusNewInCandidate,
				Reasons: []string{"benchmark present in candidate but absent from baseline"},
			})
			totals.NewInCandidate++
			totals.Total++
			continue
		}

		comp := compareBenchmarkEntry(baseEntry, candEntry, thresholds, comparability.EnvironmentMatch)
		comparisons = append(comparisons, comp)
		totals.Total++

		baselineCVs = append(baselineCVs, baseEntry.Summary.NsPerOp.CVPercent)
		candCVs = append(candCVs, candEntry.Summary.NsPerOp.CVPercent)
		if comp.NsPerOp != nil && comp.NsPerOp.HighVariance {
			highVarCnt++
		}

		switch comp.Status {
		case statusOK:
			totals.OK++
		case statusImproved:
			totals.Improved++
		case statusNoisy:
			totals.Noisy++
		case statusRegressionWarn:
			totals.RegressionWarn++
		}
	}

	mode := "warn-only"
	if opts.enforce {
		mode = "enforce"
	}

	return comparisonReport{
		SchemaVersion: comparisonSchemaVersion,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		Mode:          mode,
		Thresholds:    thresholds,
		Baseline: reportSourceMetadata{
			Path:        opts.baselinePath,
			Profile:     baseline.Profile,
			GeneratedAt: baseline.GeneratedAt,
			Git:         baseline.Git,
			Environment: baseline.Environment,
			Count:       baseline.RunConfig.Count,
			Benchtime:   baseline.RunConfig.Benchtime,
		},
		Candidate: reportSourceMetadata{
			Path:        opts.candidatePath,
			Profile:     candidate.Profile,
			GeneratedAt: candidate.GeneratedAt,
			Git:         candidate.Git,
			Environment: candidate.Environment,
			Count:       candidate.RunConfig.Count,
			Benchtime:   candidate.RunConfig.Benchtime,
		},
		Comparability: comparability,
		Summary:       totals,
		Variance:      summarizeVariance(baselineCVs, candCVs, highVarCnt),
		Benchmarks:    comparisons,
	}
}

func evaluateComparability(baseline, candidate benchmarkReport) comparabilitySummary {
	profileMatch := baseline.Profile == candidate.Profile
	fixturesMatch := normalizedJSONEqual(baseline.Fixtures, candidate.Fixtures)

	var envDiffs []string
	if baseline.Environment.GOOS != candidate.Environment.GOOS || baseline.Environment.GOARCH != candidate.Environment.GOARCH {
		envDiffs = append(envDiffs, fmt.Sprintf("platform: %s/%s -> %s/%s",
			baseline.Environment.GOOS, baseline.Environment.GOARCH,
			candidate.Environment.GOOS, candidate.Environment.GOARCH))
	}
	if baseline.Environment.NumCPU != candidate.Environment.NumCPU {
		envDiffs = append(envDiffs, fmt.Sprintf("num_cpu: %d -> %d",
			baseline.Environment.NumCPU, candidate.Environment.NumCPU))
	}
	if baseline.Environment.CPUModel != "" && candidate.Environment.CPUModel != "" &&
		baseline.Environment.CPUModel != candidate.Environment.CPUModel {
		envDiffs = append(envDiffs, fmt.Sprintf("cpu_model: %q -> %q",
			baseline.Environment.CPUModel, candidate.Environment.CPUModel))
	}
	if baseline.Environment.GoVersion != candidate.Environment.GoVersion {
		envDiffs = append(envDiffs, fmt.Sprintf("go_version: %s -> %s",
			baseline.Environment.GoVersion, candidate.Environment.GoVersion))
	}
	envMatch := len(envDiffs) == 0

	var warnings []string
	if !profileMatch {
		warnings = append(warnings, fmt.Sprintf("profile mismatch (%q vs %q)", baseline.Profile, candidate.Profile))
	}
	if !fixturesMatch {
		warnings = append(warnings, "fixture parameters differ between baseline and candidate")
	}
	if !envMatch {
		warnings = append(warnings, "runner environment differs ("+strings.Join(envDiffs, ", ")+"); timing deltas are informational while allocation and disk-amp metrics remain comparable")
	}

	return comparabilitySummary{
		Comparable:            profileMatch && fixturesMatch && envMatch,
		ProfileMatch:          profileMatch,
		FixturesMatch:         fixturesMatch,
		EnvironmentMatch:      envMatch,
		EnvironmentDiffs:      envDiffs,
		ComparabilityWarnings: warnings,
	}
}

func normalizedJSONEqual(left, right json.RawMessage) bool {
	leftTrim := bytes.TrimSpace(left)
	rightTrim := bytes.TrimSpace(right)
	if len(leftTrim) == 0 && len(rightTrim) == 0 {
		return true
	}
	if len(leftTrim) == 0 || len(rightTrim) == 0 {
		return false
	}
	var leftVal, rightVal any
	if err := json.Unmarshal(leftTrim, &leftVal); err != nil {
		return bytes.Equal(leftTrim, rightTrim)
	}
	if err := json.Unmarshal(rightTrim, &rightVal); err != nil {
		return bytes.Equal(leftTrim, rightTrim)
	}
	leftCanon, err := json.Marshal(leftVal)
	if err != nil {
		return false
	}
	rightCanon, err := json.Marshal(rightVal)
	if err != nil {
		return false
	}
	return bytes.Equal(leftCanon, rightCanon)
}

func compareBenchmarkEntry(base, cand benchmarkEntry, thresholds comparisonThresholds, envMatch bool) benchmarkComparison {
	nsComp := compareMetricStats(base.Summary.NsPerOp, cand.Summary.NsPerOp, thresholds, true)

	comp := benchmarkComparison{
		Name:    base.Name,
		Status:  statusOK,
		NsPerOp: &nsComp,
	}

	if base.Summary.BytesPerOp != nil && cand.Summary.BytesPerOp != nil {
		c := compareMetricStats(*base.Summary.BytesPerOp, *cand.Summary.BytesPerOp, thresholds, false)
		comp.BytesPerOp = &c
	}
	if base.Summary.AllocsPerOp != nil && cand.Summary.AllocsPerOp != nil {
		c := compareMetricStats(*base.Summary.AllocsPerOp, *cand.Summary.AllocsPerOp, thresholds, false)
		comp.AllocsPerOp = &c
	}
	if baseStat, okBase := base.Summary.Metrics["p99-ms/op"]; okBase {
		if candStat, okCand := cand.Summary.Metrics["p99-ms/op"]; okCand {
			c := compareMetricStats(baseStat, candStat, thresholds, true)
			comp.P99Ms = &c
		}
	}
	if baseStat, okBase := base.Summary.Metrics["peak-heap-MB"]; okBase {
		if candStat, okCand := cand.Summary.Metrics["peak-heap-MB"]; okCand {
			c := compareMetricStats(baseStat, candStat, thresholds, false)
			comp.PeakHeapMB = &c
		}
	}
	if baseStat, okBase := base.Summary.Metrics["disk-amp"]; okBase {
		if candStat, okCand := cand.Summary.Metrics["disk-amp"]; okCand {
			c := compareMetricStats(baseStat, candStat, thresholds, false)
			comp.DiskAmp = &c
		}
	}

	var reasons []string
	hasRegression := false

	// Deterministic resource regressions (B/op, allocs/op, disk-amp) are
	// meaningful even across heterogeneous hardware because the workload is seeded.
	if comp.BytesPerOp != nil {
		limit := max(thresholds.WarnThresholdPct, comp.BytesPerOp.NoiseFloorPct)
		if comp.BytesPerOp.DeltaPct > limit {
			hasRegression = true
			reasons = append(reasons, fmt.Sprintf("B/op +%0.1f%% exceeds +%0.1f%% threshold", comp.BytesPerOp.DeltaPct, limit))
		}
	}
	if comp.AllocsPerOp != nil {
		limit := max(thresholds.WarnThresholdPct, comp.AllocsPerOp.NoiseFloorPct)
		if comp.AllocsPerOp.DeltaPct > limit {
			hasRegression = true
			reasons = append(reasons, fmt.Sprintf("allocs/op +%0.1f%% exceeds +%0.1f%% threshold", comp.AllocsPerOp.DeltaPct, limit))
		}
	}
	if comp.DiskAmp != nil {
		limit := max(thresholds.WarnThresholdPct, comp.DiskAmp.NoiseFloorPct)
		if comp.DiskAmp.DeltaPct > limit {
			hasRegression = true
			reasons = append(reasons, fmt.Sprintf("disk-amp +%0.1f%% exceeds +%0.1f%% threshold", comp.DiskAmp.DeltaPct, limit))
		}
	}

	// Timing regressions are evaluated against max(warnThreshold, noiseFloor)
	// when the runner environments match. High-variance runs are called out
	// explicitly rather than treated as deterministic regressions.
	timingLimit := max(thresholds.WarnThresholdPct, nsComp.NoiseFloorPct)
	if envMatch {
		if nsComp.DeltaPct > timingLimit && !nsComp.HighVariance {
			hasRegression = true
			reasons = append(reasons, fmt.Sprintf("ns/op +%0.1f%% exceeds +%0.1f%% threshold (noise floor %0.1f%%)",
				nsComp.DeltaPct, timingLimit, nsComp.NoiseFloorPct))
		}
	}

	switch {
	case hasRegression:
		comp.Status = statusRegressionWarn
	case nsComp.HighVariance:
		comp.Status = statusNoisy
		reasons = append(reasons, fmt.Sprintf("timing CV%% high (base %0.1f%%, cand %0.1f%% >= %0.1f%%)",
			nsComp.BaselineCVPct, nsComp.CandidateCVPct, thresholds.HighVarianceCVPct))
	case envMatch && nsComp.DeltaPct < -timingLimit:
		comp.Status = statusImproved
		reasons = append(reasons, fmt.Sprintf("ns/op %0.1f%% faster beyond -%0.1f%% noise band",
			nsComp.DeltaPct, timingLimit))
	}

	comp.Reasons = reasons
	return comp
}

func compareMetricStats(base, cand metricStats, thresholds comparisonThresholds, isTiming bool) metricComparison {
	var deltaPct float64
	if base.Median != 0 {
		deltaPct = ((cand.Median - base.Median) / math.Abs(base.Median)) * 100.0
	}
	combinedCV := math.Hypot(base.CVPercent, cand.CVPercent)
	noiseFloor := combinedCV * thresholds.NoiseMultiplier
	if isTiming {
		noiseFloor = max(thresholds.MinNoiseFloorPct, noiseFloor)
	}
	highVariance := base.CVPercent >= thresholds.HighVarianceCVPct || cand.CVPercent >= thresholds.HighVarianceCVPct

	return metricComparison{
		BaselineMedian:  roundFloat(base.Median, 4),
		CandidateMedian: roundFloat(cand.Median, 4),
		DeltaPct:        roundFloat(deltaPct, 2),
		BaselineCVPct:   roundFloat(base.CVPercent, 2),
		CandidateCVPct:  roundFloat(cand.CVPercent, 2),
		CombinedCVPct:   roundFloat(combinedCV, 2),
		NoiseFloorPct:   roundFloat(noiseFloor, 2),
		WithinNoise:     math.Abs(deltaPct) <= noiseFloor,
		HighVariance:    highVariance,
	}
}

func summarizeVariance(baselineCVs, candidateCVs []float64, highVarianceCount int) varianceOverview {
	return varianceOverview{
		BaselineMedianCVPct:  roundFloat(medianSlice(baselineCVs), 2),
		BaselineMaxCVPct:     roundFloat(maxSlice(baselineCVs), 2),
		CandidateMedianCVPct: roundFloat(medianSlice(candidateCVs), 2),
		CandidateMaxCVPct:    roundFloat(maxSlice(candidateCVs), 2),
		HighVarianceCount:    highVarianceCount,
	}
}

func medianSlice(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2.0
}

func maxSlice(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	maximum := values[0]
	for _, value := range values[1:] {
		if value > maximum {
			maximum = value
		}
	}
	return maximum
}

func shortCommit(commit string) string {
	trimmed := strings.TrimSpace(commit)
	if len(trimmed) > 12 {
		return trimmed[:12]
	}
	if trimmed == "" {
		return "unknown"
	}
	return trimmed
}

func formatSignedDelta(deltaPct float64) string {
	if math.Abs(deltaPct) < 0.05 {
		return "+0.0%"
	}
	return fmt.Sprintf("%+.1f%%", deltaPct)
}

func writeComparisonTable(out io.Writer, report comparisonReport) {
	_, _ = fmt.Fprintf(out, "\nStorage Benchmark Comparison (profile=%s, mode=%s, comparable=%t)\n",
		report.Candidate.Profile, report.Mode, report.Comparability.Comparable)
	_, _ = fmt.Fprintf(out, "Baseline:  %s (commit=%s, %s/%s, %d CPUs, %s)\n",
		report.Baseline.Path, shortCommit(report.Baseline.Git.Commit),
		report.Baseline.Environment.GOOS, report.Baseline.Environment.GOARCH,
		report.Baseline.Environment.NumCPU, report.Baseline.Environment.GoVersion)
	_, _ = fmt.Fprintf(out, "Candidate: %s (commit=%s, %s/%s, %d CPUs, %s)\n",
		report.Candidate.Path, shortCommit(report.Candidate.Git.Commit),
		report.Candidate.Environment.GOOS, report.Candidate.Environment.GOARCH,
		report.Candidate.Environment.NumCPU, report.Candidate.Environment.GoVersion)
	for _, warning := range report.Comparability.ComparabilityWarnings {
		_, _ = fmt.Fprintf(out, "Note: %s\n", warning)
	}
	_, _ = fmt.Fprintf(out, "Variance:  baseline median CV %.1f%% (max %.1f%%), candidate median CV %.1f%% (max %.1f%%), high-variance benchmarks: %d\n",
		report.Variance.BaselineMedianCVPct, report.Variance.BaselineMaxCVPct,
		report.Variance.CandidateMedianCVPct, report.Variance.CandidateMaxCVPct,
		report.Variance.HighVarianceCount)
	_, _ = fmt.Fprintf(out, "Summary:   total=%d ok=%d improved=%d noisy=%d regression_warn=%d missing=%d new=%d\n\n",
		report.Summary.Total, report.Summary.OK, report.Summary.Improved,
		report.Summary.Noisy, report.Summary.RegressionWarn,
		report.Summary.MissingInCandidate, report.Summary.NewInCandidate)

	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "BENCHMARK\tSTATUS\tBASE ms/op (CV%)\tCAND ms/op (CV%)\tTIME Δ%\tNOISE FLOOR\tALLOCS Δ%\tB/OP Δ%\tDISK AMP")
	for _, comp := range report.Benchmarks {
		baseStr := "-"
		candStr := "-"
		timeDelta := "-"
		noiseStr := "-"
		if comp.NsPerOp != nil {
			baseStr = fmt.Sprintf("%.2f (%.1f%%)", comp.NsPerOp.BaselineMedian/1e6, comp.NsPerOp.BaselineCVPct)
			candStr = fmt.Sprintf("%.2f (%.1f%%)", comp.NsPerOp.CandidateMedian/1e6, comp.NsPerOp.CandidateCVPct)
			timeDelta = formatSignedDelta(comp.NsPerOp.DeltaPct)
			noiseStr = fmt.Sprintf("±%.1f%%", comp.NsPerOp.NoiseFloorPct)
		}
		allocDelta := "-"
		if comp.AllocsPerOp != nil {
			allocDelta = formatSignedDelta(comp.AllocsPerOp.DeltaPct)
		}
		bytesDelta := "-"
		if comp.BytesPerOp != nil {
			bytesDelta = formatSignedDelta(comp.BytesPerOp.DeltaPct)
		}
		diskAmpStr := "-"
		if comp.DiskAmp != nil {
			diskAmpStr = fmt.Sprintf("%.2fx -> %.2fx", comp.DiskAmp.BaselineMedian, comp.DiskAmp.CandidateMedian)
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			comp.Name, comp.Status, baseStr, candStr, timeDelta, noiseStr, allocDelta, bytesDelta, diskAmpStr)
	}
	_ = tw.Flush()
}

func writeComparisonMarkdown(out io.Writer, report comparisonReport) {
	_, _ = fmt.Fprintf(out, "## Storage Benchmark Comparison (`%s` profile — %s)\n\n", report.Candidate.Profile, report.Mode)

	_, _ = fmt.Fprintf(out, "- **Baseline**: `%s` (`%s`, `%s/%s`, `%d` CPUs, `%s`, `%s`)\n",
		report.Baseline.Path, shortCommit(report.Baseline.Git.Commit),
		report.Baseline.Environment.GOOS, report.Baseline.Environment.GOARCH,
		report.Baseline.Environment.NumCPU, report.Baseline.Environment.GoVersion,
		nonEmptyOr(report.Baseline.Environment.CPUModel, "unknown CPU"))
	_, _ = fmt.Fprintf(out, "- **Candidate**: `%s` (`%s`, `%s/%s`, `%d` CPUs, `%s`, `%s`)\n",
		report.Candidate.Path, shortCommit(report.Candidate.Git.Commit),
		report.Candidate.Environment.GOOS, report.Candidate.Environment.GOARCH,
		report.Candidate.Environment.NumCPU, report.Candidate.Environment.GoVersion,
		nonEmptyOr(report.Candidate.Environment.CPUModel, "unknown CPU"))
	if report.Candidate.Environment.RunnerImage != "" {
		_, _ = fmt.Fprintf(out, "- **Runner Image**: `%s`\n", report.Candidate.Environment.RunnerImage)
	}
	_, _ = fmt.Fprintf(out, "- **Thresholds**: warn `>= +%.1f%%`, timing noise floor `max(%.1f%%, %.1fx combined CV%%)`, high-variance CV `>= %.1f%%`\n",
		report.Thresholds.WarnThresholdPct, report.Thresholds.MinNoiseFloorPct,
		report.Thresholds.NoiseMultiplier, report.Thresholds.HighVarianceCVPct)
	_, _ = fmt.Fprintf(out, "- **Variance Overview**: baseline median CV `%.1f%%` (max `%.1f%%`), candidate median CV `%.1f%%` (max `%.1f%%`), high-variance benchmarks: `%d`\n",
		report.Variance.BaselineMedianCVPct, report.Variance.BaselineMaxCVPct,
		report.Variance.CandidateMedianCVPct, report.Variance.CandidateMaxCVPct,
		report.Variance.HighVarianceCount)
	_, _ = fmt.Fprintf(out, "- **Summary**: `%d` total — `%d` ok, `%d` improved, `%d` noisy, `%d` regression warnings, `%d` missing, `%d` new\n\n",
		report.Summary.Total, report.Summary.OK, report.Summary.Improved,
		report.Summary.Noisy, report.Summary.RegressionWarn,
		report.Summary.MissingInCandidate, report.Summary.NewInCandidate)

	if len(report.Comparability.ComparabilityWarnings) > 0 {
		_, _ = fmt.Fprintln(out, "> [!NOTE]")
		for _, warning := range report.Comparability.ComparabilityWarnings {
			_, _ = fmt.Fprintf(out, "> %s\n", warning)
		}
		_, _ = fmt.Fprintln(out)
	}

	_, _ = fmt.Fprintln(out, "| Benchmark | Status | Base ms/op (CV%) | Cand ms/op (CV%) | Time Δ% | Noise Floor | Allocs Δ% | B/op Δ% | Disk Amp |")
	_, _ = fmt.Fprintln(out, "| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
	for _, comp := range report.Benchmarks {
		baseStr := "-"
		candStr := "-"
		timeDelta := "-"
		noiseStr := "-"
		if comp.NsPerOp != nil {
			baseStr = fmt.Sprintf("%.2f (%.1f%%)", comp.NsPerOp.BaselineMedian/1e6, comp.NsPerOp.BaselineCVPct)
			candStr = fmt.Sprintf("%.2f (%.1f%%)", comp.NsPerOp.CandidateMedian/1e6, comp.NsPerOp.CandidateCVPct)
			timeDelta = formatSignedDelta(comp.NsPerOp.DeltaPct)
			noiseStr = fmt.Sprintf("±%.1f%%", comp.NsPerOp.NoiseFloorPct)
		}
		allocDelta := "-"
		if comp.AllocsPerOp != nil {
			allocDelta = formatSignedDelta(comp.AllocsPerOp.DeltaPct)
		}
		bytesDelta := "-"
		if comp.BytesPerOp != nil {
			bytesDelta = formatSignedDelta(comp.BytesPerOp.DeltaPct)
		}
		diskAmpStr := "-"
		if comp.DiskAmp != nil {
			diskAmpStr = fmt.Sprintf("%.2fx → %.2fx", comp.DiskAmp.BaselineMedian, comp.DiskAmp.CandidateMedian)
		}
		_, _ = fmt.Fprintf(out, "| `%s` | `%s` | %s | %s | %s | %s | %s | %s | %s |\n",
			comp.Name, comp.Status, baseStr, candStr, timeDelta, noiseStr, allocDelta, bytesDelta, diskAmpStr)
	}

	var flagged []benchmarkComparison
	for _, comp := range report.Benchmarks {
		if comp.Status == statusRegressionWarn || comp.Status == statusNoisy || comp.Status == statusMissingInCandidate {
			flagged = append(flagged, comp)
		}
	}
	if len(flagged) > 0 {
		_, _ = fmt.Fprintln(out, "\n### Notes & Flagged Benchmarks")
		for _, comp := range flagged {
			_, _ = fmt.Fprintf(out, "- `%s` (`%s`): %s\n", comp.Name, comp.Status, strings.Join(comp.Reasons, "; "))
		}
	}

	_, _ = fmt.Fprintln(out, "\n### Reproduce Locally")
	_, _ = fmt.Fprintln(out, "```sh")
	_, _ = fmt.Fprintf(out, "task server:bench:storage:%s -- --out /tmp/storage-%s.json\n", report.Candidate.Profile, report.Candidate.Profile)
	_, _ = fmt.Fprintf(out, "task server:bench:storage:compare -- --baseline ../docs/benchmarks/storage-baseline-%s.json --candidate /tmp/storage-%s.json\n",
		report.Candidate.Profile, report.Candidate.Profile)
	_, _ = fmt.Fprintln(out, "```")
}

func nonEmptyOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
