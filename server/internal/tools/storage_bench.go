// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

const (
	schemaVersion       = "1"
	defaultBenchPattern = "^Benchmark(Storage|QueryMetrics)"
	storagePackage      = "./internal/storage"
	fixturesLinePrefix  = "OBSERVE_BENCH_FIXTURES="
)

type storageBenchOptions struct {
	profile      string
	count        int
	benchtime    string
	warmup       int
	benchPattern string
	timeout      string
	outPath      string
	rawOutPath   string
	serverDir    string
}

type benchmarkReport struct {
	SchemaVersion   string            `json:"schema_version"`
	GeneratedAt     string            `json:"generated_at"`
	Profile         string            `json:"profile"`
	Git             gitMetadata       `json:"git"`
	Environment     envMetadata       `json:"environment"`
	RunConfig       runConfigMetadata `json:"run_config"`
	Fixtures        json.RawMessage   `json:"fixtures,omitempty"`
	DurationSeconds float64           `json:"duration_seconds"`
	Benchmarks      []benchmarkEntry  `json:"benchmarks"`
}

type gitMetadata struct {
	Commit string `json:"commit,omitempty"`
	Dirty  bool   `json:"dirty"`
}

type envMetadata struct {
	GoVersion   string `json:"go_version"`
	GOOS        string `json:"goos"`
	GOARCH      string `json:"goarch"`
	GOMAXPROCS  int    `json:"gomaxprocs"`
	NumCPU      int    `json:"num_cpu"`
	CPUModel    string `json:"cpu_model,omitempty"`
	MemoryBytes uint64 `json:"memory_bytes,omitempty"`
	Kernel      string `json:"kernel,omitempty"`
	RunnerImage string `json:"runner_image,omitempty"`
}

type runConfigMetadata struct {
	Package          string `json:"package"`
	BenchPattern     string `json:"bench_pattern"`
	Count            int    `json:"count"`
	Benchtime        string `json:"benchtime"`
	WarmupIterations int    `json:"warmup_iterations"`
	Timeout          string `json:"timeout"`
	Command          string `json:"command"`
}

type benchmarkEntry struct {
	Name    string           `json:"name"`
	Procs   int              `json:"procs"`
	Runs    []benchmarkRun   `json:"runs"`
	Summary benchmarkSummary `json:"summary"`
}

type benchmarkRun struct {
	Iterations  int64              `json:"iterations"`
	NsPerOp     float64            `json:"ns_per_op"`
	BytesPerOp  *float64           `json:"bytes_per_op,omitempty"`
	AllocsPerOp *float64           `json:"allocs_per_op,omitempty"`
	MBPerSec    *float64           `json:"mb_per_sec,omitempty"`
	Metrics     map[string]float64 `json:"metrics,omitempty"`
}

type benchmarkSummary struct {
	NsPerOp     metricStats            `json:"ns_per_op"`
	BytesPerOp  *metricStats           `json:"bytes_per_op,omitempty"`
	AllocsPerOp *metricStats           `json:"allocs_per_op,omitempty"`
	MBPerSec    *metricStats           `json:"mb_per_sec,omitempty"`
	Metrics     map[string]metricStats `json:"metrics,omitempty"`
}

type metricStats struct {
	Count     int     `json:"count"`
	Median    float64 `json:"median"`
	Mean      float64 `json:"mean"`
	Min       float64 `json:"min"`
	Max       float64 `json:"max"`
	StdDev    float64 `json:"stddev"`
	CVPercent float64 `json:"cv_percent"`
}

type parsedBenchLine struct {
	name  string
	procs int
	run   benchmarkRun
}

func newStorageBenchCommand(stdout, stderr io.Writer) *cobra.Command {
	var opts storageBenchOptions

	cmd := &cobra.Command{
		Use:   "storage-bench",
		Short: "Run deterministic storage and ingestion benchmarks with repeatability summaries",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return executeStorageBench(cmd.Context(), opts, stdout, stderr)
		},
	}

	cmd.Flags().StringVar(&opts.profile, "profile", "smoke", "Benchmark profile: smoke or full")
	cmd.Flags().IntVar(&opts.count, "count", 0, "Repeat count for repeatability statistics (default: 5 for smoke, 3 for full)")
	cmd.Flags().StringVar(&opts.benchtime, "benchtime", "", "Go -benchtime duration or iteration count (default: 300ms for smoke, 1s for full)")
	cmd.Flags().IntVar(&opts.warmup, "warmup", -1, "Warmup iterations before timing (-1 uses profile default)")
	cmd.Flags().StringVar(&opts.benchPattern, "bench", defaultBenchPattern, "Regular expression passed to go test -bench")
	cmd.Flags().StringVar(&opts.timeout, "timeout", "", "Go test timeout (default: 15m for smoke, 45m for full)")
	cmd.Flags().StringVar(&opts.outPath, "out", "", "Path to write machine-readable JSON benchmark report")
	cmd.Flags().StringVar(&opts.rawOutPath, "raw-out", "", "Optional path to save raw go test benchmark output (benchstat compatible)")
	cmd.Flags().StringVar(&opts.serverDir, "server-dir", ".", "Path to the server Go module directory")

	cmd.AddCommand(newStorageBenchCompareCommand(stdout))

	return cmd
}

func resolveDefaults(opts storageBenchOptions) (storageBenchOptions, error) {
	opts.profile = strings.TrimSpace(strings.ToLower(opts.profile))
	switch opts.profile {
	case "smoke":
		if opts.count <= 0 {
			opts.count = 5
		}
		if opts.benchtime == "" {
			opts.benchtime = "300ms"
		}
		if opts.warmup < 0 {
			opts.warmup = 2
		}
		if opts.timeout == "" {
			opts.timeout = "15m"
		}
	case "full":
		if opts.count <= 0 {
			opts.count = 3
		}
		if opts.benchtime == "" {
			opts.benchtime = "1s"
		}
		if opts.warmup < 0 {
			opts.warmup = 3
		}
		if opts.timeout == "" {
			opts.timeout = "45m"
		}
	default:
		return opts, fmt.Errorf("invalid --profile %q: expected smoke or full", opts.profile)
	}

	if opts.benchPattern == "" {
		opts.benchPattern = defaultBenchPattern
	}

	serverDir, err := resolveServerDir(opts.serverDir)
	if err != nil {
		return opts, err
	}
	opts.serverDir = serverDir
	return opts, nil
}

func resolveServerDir(requested string) (string, error) {
	candidates := []string{requested}
	if requested == "." {
		candidates = append(candidates, "server")
	}
	for _, candidate := range candidates {
		absPath, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(absPath, "internal", "storage")); err == nil {
			return absPath, nil
		}
	}
	return "", fmt.Errorf("could not locate server module directory from %q", requested)
}

func executeStorageBench(baseCtx context.Context, rawOpts storageBenchOptions, stdout, stderr io.Writer) error {
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	opts, err := resolveDefaults(rawOpts)
	if err != nil {
		return err
	}

	timeoutDur, err := time.ParseDuration(opts.timeout)
	if err != nil {
		return fmt.Errorf("parse --timeout %q: %w", opts.timeout, err)
	}
	ctx, cancel := context.WithTimeout(baseCtx, timeoutDur+time.Minute)
	defer cancel()

	fixturesJSON, err := collectFixturesSpec(ctx, opts)
	if err != nil {
		return fmt.Errorf("collect fixture metadata: %w", err)
	}

	goTestArgs := []string{
		"test",
		"-run", "^$",
		"-bench", opts.benchPattern,
		"-benchmem",
		"-count", strconv.Itoa(opts.count),
		"-benchtime", opts.benchtime,
		"-timeout", opts.timeout,
		storagePackage,
	}

	start := time.Now()
	cmd := exec.CommandContext(ctx, "go", goTestArgs...)
	cmd.Dir = opts.serverDir
	cmd.Env = append(
		os.Environ(),
		"OBSERVE_BENCH_PROFILE="+opts.profile,
		"OBSERVE_BENCH_WARMUP="+strconv.Itoa(opts.warmup),
	)

	var rawOutput bytes.Buffer
	cmd.Stdout = io.MultiWriter(&rawOutput, stderr)
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go %s failed: %w", strings.Join(goTestArgs, " "), err)
	}
	duration := time.Since(start)

	if opts.rawOutPath != "" {
		if err := writeFileCreatingParent(opts.rawOutPath, rawOutput.Bytes()); err != nil {
			return fmt.Errorf("write raw benchmark output: %w", err)
		}
	}

	benchmarks, err := parseBenchmarkOutput(&rawOutput)
	if err != nil {
		return fmt.Errorf("parse benchmark output: %w", err)
	}
	if len(benchmarks) == 0 {
		return fmt.Errorf("no benchmark results matched pattern %q", opts.benchPattern)
	}

	report := benchmarkReport{
		SchemaVersion: schemaVersion,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		Profile:       opts.profile,
		Git:           collectGitMetadata(opts.serverDir),
		Environment:   collectEnvMetadata(),
		RunConfig: runConfigMetadata{
			Package:          storagePackage,
			BenchPattern:     opts.benchPattern,
			Count:            opts.count,
			Benchtime:        opts.benchtime,
			WarmupIterations: opts.warmup,
			Timeout:          opts.timeout,
			Command:          "go " + strings.Join(goTestArgs, " "),
		},
		Fixtures:        fixturesJSON,
		DurationSeconds: roundFloat(duration.Seconds(), 3),
		Benchmarks:      benchmarks,
	}

	if opts.outPath != "" {
		encoded, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return fmt.Errorf("encode JSON report: %w", err)
		}
		encoded = append(encoded, '\n')
		if err := writeFileCreatingParent(opts.outPath, encoded); err != nil {
			return fmt.Errorf("write JSON report: %w", err)
		}
	}

	writeSummaryTable(stdout, report)
	return nil
}

func collectFixturesSpec(ctx context.Context, opts storageBenchOptions) (json.RawMessage, error) {
	cmd := exec.CommandContext(
		ctx,
		"go", "test",
		"-count=1",
		"-v",
		"-run", "^TestStorageBenchDescribeFixtures$",
		storagePackage,
	)
	cmd.Dir = opts.serverDir
	cmd.Env = append(
		os.Environ(),
		"OBSERVE_BENCH_PROFILE="+opts.profile,
		"OBSERVE_BENCH_WARMUP="+strconv.Itoa(opts.warmup),
		"OBSERVE_BENCH_DESCRIBE_FIXTURES=1",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("describe fixtures command failed: %w\n%s", err, string(output))
	}
	return extractFixturesJSON(bytes.NewReader(output))
}

func extractFixturesJSON(reader io.Reader) (json.RawMessage, error) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if after, found := strings.CutPrefix(line, fixturesLinePrefix); found {
			raw := json.RawMessage(strings.TrimSpace(after))
			if !json.Valid(raw) {
				return nil, fmt.Errorf("invalid fixture JSON: %s", string(raw))
			}
			return raw, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("fixture metadata line not found in test output")
}

func parseBenchmarkOutput(reader io.Reader) ([]benchmarkEntry, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	order := make([]string, 0, 32)
	byName := make(map[string]*benchmarkEntry)

	for scanner.Scan() {
		parsed, ok, err := parseBenchmarkLine(scanner.Text())
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		entry, exists := byName[parsed.name]
		if !exists {
			entry = &benchmarkEntry{
				Name:  parsed.name,
				Procs: parsed.procs,
			}
			byName[parsed.name] = entry
			order = append(order, parsed.name)
		}
		entry.Runs = append(entry.Runs, parsed.run)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	results := make([]benchmarkEntry, 0, len(order))
	for _, name := range order {
		entry := byName[name]
		entry.Summary = summarizeRuns(entry.Runs)
		results = append(results, *entry)
	}
	return results, nil
}

func parseBenchmarkLine(line string) (parsedBenchLine, bool, error) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "Benchmark") {
		return parsedBenchLine{}, false, nil
	}

	fields := strings.Fields(trimmed)
	if len(fields) < 4 || len(fields)%2 != 0 {
		return parsedBenchLine{}, false, nil
	}

	iterations, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return parsedBenchLine{}, false, nil
	}

	name, procs := splitBenchmarkProcs(fields[0])
	run := benchmarkRun{
		Iterations: iterations,
	}

	hasNsPerOp := false
	for index := 2; index+1 < len(fields); index += 2 {
		val, parseErr := strconv.ParseFloat(fields[index], 64)
		if parseErr != nil {
			return parsedBenchLine{}, false, fmt.Errorf("parse metric value %q in line %q: %w", fields[index], trimmed, parseErr)
		}
		unit := fields[index+1]
		switch unit {
		case "ns/op":
			run.NsPerOp = val
			hasNsPerOp = true
		case "B/op":
			v := val
			run.BytesPerOp = &v
		case "allocs/op":
			v := val
			run.AllocsPerOp = &v
		case "MB/s":
			v := val
			run.MBPerSec = &v
		default:
			if run.Metrics == nil {
				run.Metrics = make(map[string]float64)
			}
			run.Metrics[unit] = val
		}
	}

	if !hasNsPerOp {
		return parsedBenchLine{}, false, nil
	}

	return parsedBenchLine{
		name:  name,
		procs: procs,
		run:   run,
	}, true, nil
}

func splitBenchmarkProcs(rawName string) (string, int) {
	lastDash := strings.LastIndexByte(rawName, '-')
	if lastDash <= 0 || lastDash >= len(rawName)-1 {
		return rawName, 1
	}
	procs, err := strconv.Atoi(rawName[lastDash+1:])
	if err != nil || procs <= 0 {
		return rawName, 1
	}
	return rawName[:lastDash], procs
}

func summarizeRuns(runs []benchmarkRun) benchmarkSummary {
	nsVals := make([]float64, 0, len(runs))
	bytesVals := make([]float64, 0, len(runs))
	allocsVals := make([]float64, 0, len(runs))
	mbVals := make([]float64, 0, len(runs))
	customVals := make(map[string][]float64)

	for _, run := range runs {
		nsVals = append(nsVals, run.NsPerOp)
		if run.BytesPerOp != nil {
			bytesVals = append(bytesVals, *run.BytesPerOp)
		}
		if run.AllocsPerOp != nil {
			allocsVals = append(allocsVals, *run.AllocsPerOp)
		}
		if run.MBPerSec != nil {
			mbVals = append(mbVals, *run.MBPerSec)
		}
		for unit, val := range run.Metrics {
			customVals[unit] = append(customVals[unit], val)
		}
	}

	summary := benchmarkSummary{
		NsPerOp: computeMetricStats(nsVals),
	}
	if len(bytesVals) > 0 {
		stats := computeMetricStats(bytesVals)
		summary.BytesPerOp = &stats
	}
	if len(allocsVals) > 0 {
		stats := computeMetricStats(allocsVals)
		summary.AllocsPerOp = &stats
	}
	if len(mbVals) > 0 {
		stats := computeMetricStats(mbVals)
		summary.MBPerSec = &stats
	}
	if len(customVals) > 0 {
		summary.Metrics = make(map[string]metricStats, len(customVals))
		for unit, vals := range customVals {
			summary.Metrics[unit] = computeMetricStats(vals)
		}
	}
	return summary
}

func computeMetricStats(values []float64) metricStats {
	if len(values) == 0 {
		return metricStats{}
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)

	var sum float64
	for _, val := range sorted {
		sum += val
	}
	mean := sum / float64(len(sorted))

	var median float64
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		median = sorted[mid]
	} else {
		median = (sorted[mid-1] + sorted[mid]) / 2.0
	}

	var stddev float64
	if len(sorted) > 1 {
		var sqDiff float64
		for _, val := range sorted {
			diff := val - mean
			sqDiff += diff * diff
		}
		stddev = math.Sqrt(sqDiff / float64(len(sorted)-1))
	}

	var cvPct float64
	if mean != 0 {
		cvPct = (stddev / math.Abs(mean)) * 100.0
	}

	return metricStats{
		Count:     len(sorted),
		Median:    roundFloat(median, 4),
		Mean:      roundFloat(mean, 4),
		Min:       roundFloat(sorted[0], 4),
		Max:       roundFloat(sorted[len(sorted)-1], 4),
		StdDev:    roundFloat(stddev, 4),
		CVPercent: roundFloat(cvPct, 2),
	}
}

func roundFloat(value float64, decimals int) float64 {
	scale := math.Pow(10, float64(decimals))
	return math.Round(value*scale) / scale
}

func collectGitMetadata(dir string) gitMetadata {
	var meta gitMetadata
	if out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output(); err == nil {
		meta.Commit = strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("git", "-C", dir, "status", "--porcelain").Output(); err == nil {
		meta.Dirty = len(bytes.TrimSpace(out)) > 0
	}
	return meta
}

func collectEnvMetadata() envMetadata {
	meta := envMetadata{
		GoVersion:  runtime.Version(),
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
		GOMAXPROCS: runtime.GOMAXPROCS(0),
		NumCPU:     runtime.NumCPU(),
	}

	if out, err := exec.Command("uname", "-sr").Output(); err == nil {
		meta.Kernel = strings.TrimSpace(string(out))
	}

	switch runtime.GOOS {
	case "linux":
		meta.CPUModel = readLinuxCPUModel()
		meta.MemoryBytes = readLinuxMemoryBytes()
	case "darwin":
		if out, err := exec.Command("sysctl", "-n", "machdep.cpu.brand_string").Output(); err == nil {
			meta.CPUModel = strings.TrimSpace(string(out))
		}
		if out, err := exec.Command("sysctl", "-n", "hw.memsize").Output(); err == nil {
			if parsed, parseErr := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64); parseErr == nil {
				meta.MemoryBytes = parsed
			}
		}
	}
	if imageOS := strings.TrimSpace(os.Getenv("ImageOS")); imageOS != "" {
		if imageVersion := strings.TrimSpace(os.Getenv("ImageVersion")); imageVersion != "" {
			meta.RunnerImage = fmt.Sprintf("%s (%s)", imageOS, imageVersion)
		} else {
			meta.RunnerImage = imageOS
		}
	}
	return meta
}

func readLinuxCPUModel() string {
	data, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()
		if after, found := strings.CutPrefix(line, "model name"); found {
			if _, value, ok := strings.Cut(after, ":"); ok {
				return strings.TrimSpace(value)
			}
		}
	}
	return ""
}

func readLinuxMemoryBytes() uint64 {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()
		if after, found := strings.CutPrefix(line, "MemTotal:"); found {
			fields := strings.Fields(after)
			if len(fields) > 0 {
				if kib, parseErr := strconv.ParseUint(fields[0], 10, 64); parseErr == nil {
					return kib * 1024
				}
			}
		}
	}
	return 0
}

func writeFileCreatingParent(path string, content []byte) error {
	parent := filepath.Dir(path)
	if parent != "" && parent != "." {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, content, 0o644)
}

func writeSummaryTable(out io.Writer, report benchmarkReport) {
	_, _ = fmt.Fprintf(out, "\nStorage Benchmark Summary (profile=%s, count=%d, benchtime=%s, warmup=%d, total=%.2fs)\n",
		report.Profile, report.RunConfig.Count, report.RunConfig.Benchtime, report.RunConfig.WarmupIterations, report.DurationSeconds)

	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "BENCHMARK\tMEDIAN ms/op\tCV%\tP95 ms\tP99 ms\tTHROUGHPUT\tPEAK HEAP MB\tDISK AMP\tALLOCS/OP")
	for _, entry := range report.Benchmarks {
		medianMs := entry.Summary.NsPerOp.Median / 1e6
		p95 := formatOptionalMetric(entry.Summary.Metrics, "p95-ms/op", "%.2f")
		p99 := formatOptionalMetric(entry.Summary.Metrics, "p99-ms/op", "%.2f")
		throughput := formatThroughput(entry.Summary)
		peakHeap := formatOptionalMetric(entry.Summary.Metrics, "peak-heap-MB", "%.1f")
		diskAmp := formatOptionalMetric(entry.Summary.Metrics, "disk-amp", "%.2fx")
		allocs := "-"
		if entry.Summary.AllocsPerOp != nil {
			allocs = fmt.Sprintf("%.0f", entry.Summary.AllocsPerOp.Median)
		}
		_, _ = fmt.Fprintf(tw, "%s\t%.2f\t%.2f%%\t%s\t%s\t%s\t%s\t%s\t%s\n",
			entry.Name,
			medianMs,
			entry.Summary.NsPerOp.CVPercent,
			p95,
			p99,
			throughput,
			peakHeap,
			diskAmp,
			allocs,
		)
	}
	_ = tw.Flush()
}

func formatOptionalMetric(metrics map[string]metricStats, unit, format string) string {
	stat, ok := metrics[unit]
	if !ok {
		return "-"
	}
	return fmt.Sprintf(format, stat.Median)
}

func formatThroughput(summary benchmarkSummary) string {
	for _, unit := range []string{"records/s", "samples/s", "queries/s", "envelopes/s", "ops/s"} {
		if stat, ok := summary.Metrics[unit]; ok {
			return fmt.Sprintf("%.1f %s", stat.Median, unit)
		}
	}
	if summary.MBPerSec != nil {
		return fmt.Sprintf("%.2f MB/s", summary.MBPerSec.Median)
	}
	if summary.NsPerOp.Median > 0 {
		return fmt.Sprintf("%.1f ops/s", 1e9/summary.NsPerOp.Median)
	}
	return "-"
}
