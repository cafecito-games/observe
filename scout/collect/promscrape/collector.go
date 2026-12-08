// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package promscrape

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/collect/delta"
)

// Default scrape bounds.
const (
	DefaultTimeout      = 10 * time.Second
	DefaultMaxBodyBytes = 4 * 1024 * 1024 // 4 MiB
	DefaultMaxSamples   = 1000

	acceptHeader = "text/plain; version=0.0.4; charset=utf-8;q=1,text/plain;q=0.5"
)

// Config configures a Prometheus scrape Collector for a single target.
type Config struct {
	// Name uniquely identifies this scrape target. Required.
	Name string

	// URL is the absolute http or https /metrics endpoint to scrape. Required.
	URL string

	// Allow is the mandatory metric name allowlist. No wildcard form is
	// permitted; an empty Allow list is rejected fail-closed.
	Allow []string

	// KeepLabels is the explicit label allowlist. An empty or nil KeepLabels
	// drops all labels.
	KeepLabels []string

	// Timeout bounds each HTTP scrape request. Defaults to DefaultTimeout.
	Timeout time.Duration

	// MaxBodyBytes caps the response body size. Responses larger than this cap
	// abort the scrape and publish nothing. Defaults to DefaultMaxBodyBytes.
	MaxBodyBytes int64

	// MaxSamples caps the number of filtered samples accepted in a single
	// scrape. Exceeding this cap aborts the scrape and publishes nothing.
	// Defaults to DefaultMaxSamples.
	MaxSamples int

	// Tracker converts monotonic counters into deltas and detects resets.
	// Collector calls Tracker.Tick once per successful scrape (never on failed
	// scrapes) to evict vanished series. If nil, a dedicated target-local
	// delta.Tracker is created.
	Tracker *delta.Tracker

	// HTTPClient performs scrape requests. If nil, a default http.Client is
	// used.
	HTTPClient *http.Client
}

// Stats is a point-in-time snapshot of Collector accounting counters.
type Stats struct {
	ScrapeErrors    int64
	MalformedLines  int64
	InfSamples      int64
	NaNSamples      int64
	SkippedOverlaps int64
}

// Collector implements collect.Collector by scraping a single Prometheus text
// exposition endpoint, filtering against mandatory allowlists, and publishing
// gauges and delta counters to a collect.Sink.
type Collector struct {
	name         string
	url          string
	allow        map[string]struct{}
	keepLabels   map[string]struct{}
	timeout      time.Duration
	maxBodyBytes int64
	maxSamples   int
	tracker      *delta.Tracker
	httpClient   *http.Client

	inFlight        atomic.Bool
	scrapeErrors    atomic.Int64
	malformedLines  atomic.Int64
	infSamples      atomic.Int64
	nanSamples      atomic.Int64
	skippedOverlaps atomic.Int64
}

var _ collect.Collector = (*Collector)(nil)

// New validates cfg and constructs a ready Collector.
func New(cfg Config) (*Collector, error) {
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		return nil, errors.New("promscrape: target name must not be empty")
	}

	rawURL := strings.TrimSpace(cfg.URL)
	parsedURL, err := url.Parse(rawURL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return nil, fmt.Errorf("promscrape: target %q url must be an absolute http or https URL", name)
	}

	if len(cfg.Allow) == 0 {
		return nil, fmt.Errorf("promscrape: target %q allow list must not be empty", name)
	}
	allow := make(map[string]struct{}, len(cfg.Allow))
	for _, metricName := range cfg.Allow {
		trimmed := strings.TrimSpace(metricName)
		if trimmed == "" || strings.ContainsRune(trimmed, '*') {
			return nil, fmt.Errorf("promscrape: target %q allow entry %q is invalid (wildcards and empty names are not permitted)", name, metricName)
		}
		allow[trimmed] = struct{}{}
	}

	keepLabels := make(map[string]struct{}, len(cfg.KeepLabels))
	for _, labelName := range cfg.KeepLabels {
		trimmed := strings.TrimSpace(labelName)
		if trimmed == "" || strings.ContainsRune(trimmed, '*') {
			return nil, fmt.Errorf("promscrape: target %q keep_labels entry %q is invalid (wildcards and empty names are not permitted)", name, labelName)
		}
		if collect.IsReservedSemanticAttribute(trimmed) {
			return nil, fmt.Errorf("promscrape: target %q keep_labels must not include reserved semantic attribute %q", name, trimmed)
		}
		keepLabels[trimmed] = struct{}{}
	}

	timeout := cfg.Timeout
	if timeout < 0 {
		return nil, fmt.Errorf("promscrape: target %q timeout must not be negative", name)
	}
	if timeout == 0 {
		timeout = DefaultTimeout
	}

	maxBodyBytes := cfg.MaxBodyBytes
	if maxBodyBytes < 0 {
		return nil, fmt.Errorf("promscrape: target %q max body bytes must not be negative", name)
	}
	if maxBodyBytes == 0 {
		maxBodyBytes = DefaultMaxBodyBytes
	}

	maxSamples := cfg.MaxSamples
	if maxSamples < 0 {
		return nil, fmt.Errorf("promscrape: target %q max samples must not be negative", name)
	}
	if maxSamples == 0 {
		maxSamples = DefaultMaxSamples
	}

	tracker := cfg.Tracker
	if tracker == nil {
		tracker = delta.New()
	}

	httpClient := newNoRedirectClient(cfg.HTTPClient)

	return &Collector{
		name:         name,
		url:          rawURL,
		allow:        allow,
		keepLabels:   keepLabels,
		timeout:      timeout,
		maxBodyBytes: maxBodyBytes,
		maxSamples:   maxSamples,
		tracker:      tracker,
		httpClient:   httpClient,
	}, nil
}

// Name returns the collector's unique identifier for runner error reporting.
func (c *Collector) Name() string {
	return "promscrape:" + c.name
}

// TargetName returns the configured scrape target name.
func (c *Collector) TargetName() string {
	return c.name
}

// Tracker returns the delta.Tracker used by this collector for counter deltas
// and reset tracking.
func (c *Collector) Tracker() *delta.Tracker {
	return c.tracker
}

// Stats returns a point-in-time snapshot of the collector's error and skip
// counters.
func (c *Collector) Stats() Stats {
	return Stats{
		ScrapeErrors:    c.scrapeErrors.Load(),
		MalformedLines:  c.malformedLines.Load(),
		InfSamples:      c.infSamples.Load(),
		NaNSamples:      c.nanSamples.Load(),
		SkippedOverlaps: c.skippedOverlaps.Load(),
	}
}

// Collect scrapes the configured target once and publishes surviving samples to
// sink. If a previous scrape for this target is still in flight, Collect skips
// immediately without starting an overlapping fetch.
func (c *Collector) Collect(ctx context.Context, sink collect.Sink) error {
	if !c.inFlight.CompareAndSwap(false, true) {
		c.skippedOverlaps.Add(1)
		return nil
	}
	defer c.inFlight.Store(false)

	parsed, err := fetchAndParse(ctx, c.httpClient, c.url, c.timeout, c.maxBodyBytes)
	if err != nil {
		c.scrapeErrors.Add(1)
		return fmt.Errorf("promscrape %q: %w", c.name, err)
	}

	filtered := filterSamples(parsed, filterOptions{
		allow:       c.allow,
		keepLabels:  c.keepLabels,
		allowAll:    false,
		keepAllSafe: false,
	})

	if len(filtered.samples) > c.maxSamples {
		c.scrapeErrors.Add(1)
		return fmt.Errorf("promscrape %q: %w (%d > %d)", c.name, ErrSampleCapExceeded, len(filtered.samples), c.maxSamples)
	}

	// Only after the entire response has been validated and bounded do we
	// update accounting counters, mutate delta.Tracker, and publish to sink.
	if malformed := int64(parsed.MalformedLines + filtered.duplicateSamples); malformed > 0 {
		c.malformedLines.Add(malformed)
	}
	if filtered.infSamples > 0 {
		c.infSamples.Add(int64(filtered.infSamples))
	}
	if filtered.nanSamples > 0 {
		c.nanSamples.Add(int64(filtered.nanSamples))
	}

	for _, sample := range filtered.samples {
		switch sample.kind {
		case collect.SampleKindGauge:
			sink.Gauge(sample.name, sample.value, "", sample.attributes)
		case collect.SampleKindCounter:
			key := buildTrackerKey(c.name, sample.name, sample.attributes)
			deltaValue, ok := c.tracker.Delta(key, sample.value)
			if !ok {
				continue
			}
			sink.Counter(sample.name, roundCounterDelta(deltaValue), sample.attributes)
		}
	}

	// Advance the eviction clock once per successful scrape so vanished label
	// values are evicted after the tracker's window while failed scrapes leave
	// the clock and stored state untouched.
	c.tracker.Tick()

	return nil
}

// DryRunOptions configures a read-only dry-run scrape.
type DryRunOptions struct {
	URL          string
	Allow        []string
	KeepLabels   []string
	Timeout      time.Duration
	MaxBodyBytes int64
	MaxSamples   int
	HTTPClient   *http.Client
}

// DryRunSample describes one prospective metric sample that would be published.
type DryRunSample struct {
	Name       string            `json:"name"`
	Kind       string            `json:"kind"`
	Value      float64           `json:"value"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

// DryRunResult summarizes a read-only dry-run scrape without mutating any
// tracker state or publishing any telemetry.
type DryRunResult struct {
	URL            string         `json:"url"`
	Series         []DryRunSample `json:"series"`
	TotalParsed    int            `json:"total_parsed"`
	FilteredOut    int            `json:"filtered_out"`
	MalformedLines int            `json:"malformed_lines"`
	InfSamples     int            `json:"inf_samples"`
	NaNSamples     int            `json:"nan_samples"`
}

// DryRun fetches and parses a Prometheus endpoint and returns the prospective
// series and filtered count without publishing anything or advancing any
// delta.Tracker.
//
// When opts.Allow is empty, DryRun operates in discovery mode and includes all
// valid non-bucket/non-quantile series so operators can inspect available
// metric names before writing an explicit allowlist.
func DryRun(ctx context.Context, opts DryRunOptions) (*DryRunResult, error) {
	rawURL := strings.TrimSpace(opts.URL)
	parsedURL, err := url.Parse(rawURL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return nil, errors.New("promscrape: url must be an absolute http or https URL")
	}

	allowAll := len(opts.Allow) == 0
	var allow map[string]struct{}
	if !allowAll {
		allow = make(map[string]struct{}, len(opts.Allow))
		for _, metricName := range opts.Allow {
			trimmed := strings.TrimSpace(metricName)
			if trimmed == "" || strings.ContainsRune(trimmed, '*') {
				return nil, fmt.Errorf("promscrape: allow entry %q is invalid (wildcards and empty names are not permitted)", metricName)
			}
			allow[trimmed] = struct{}{}
		}
	}

	var keepLabels map[string]struct{}
	keepAllSafe := len(opts.KeepLabels) == 0 && allowAll
	if len(opts.KeepLabels) > 0 {
		keepLabels = make(map[string]struct{}, len(opts.KeepLabels))
		for _, labelName := range opts.KeepLabels {
			trimmed := strings.TrimSpace(labelName)
			if trimmed == "" || strings.ContainsRune(trimmed, '*') {
				return nil, fmt.Errorf("promscrape: keep_labels entry %q is invalid (wildcards and empty names are not permitted)", labelName)
			}
			if collect.IsReservedSemanticAttribute(trimmed) {
				return nil, fmt.Errorf("promscrape: keep_labels must not include reserved semantic attribute %q", trimmed)
			}
			keepLabels[trimmed] = struct{}{}
		}
	}

	timeout := opts.Timeout
	if timeout < 0 {
		return nil, errors.New("promscrape: timeout must not be negative")
	}
	if timeout == 0 {
		timeout = DefaultTimeout
	}

	maxBodyBytes := opts.MaxBodyBytes
	if maxBodyBytes < 0 {
		return nil, errors.New("promscrape: max body bytes must not be negative")
	}
	if maxBodyBytes == 0 {
		maxBodyBytes = DefaultMaxBodyBytes
	}

	maxSamples := opts.MaxSamples
	if maxSamples < 0 {
		return nil, errors.New("promscrape: max samples must not be negative")
	}
	if maxSamples == 0 {
		maxSamples = DefaultMaxSamples
	}

	httpClient := newNoRedirectClient(opts.HTTPClient)

	parsed, err := fetchAndParse(ctx, httpClient, rawURL, timeout, maxBodyBytes)
	if err != nil {
		return nil, err
	}

	filtered := filterSamples(parsed, filterOptions{
		allow:       allow,
		keepLabels:  keepLabels,
		allowAll:    allowAll,
		keepAllSafe: keepAllSafe,
	})

	if len(filtered.samples) > maxSamples {
		return nil, fmt.Errorf("%w (%d > %d)", ErrSampleCapExceeded, len(filtered.samples), maxSamples)
	}

	series := make([]DryRunSample, 0, len(filtered.samples))
	for _, sample := range filtered.samples {
		series = append(series, DryRunSample{
			Name:       sample.name,
			Kind:       string(sample.kind),
			Value:      sample.value,
			Attributes: sample.attributes,
		})
	}

	return &DryRunResult{
		URL:            rawURL,
		Series:         series,
		TotalParsed:    len(parsed.Samples),
		FilteredOut:    len(parsed.Samples) - len(filtered.samples),
		MalformedLines: parsed.MalformedLines + filtered.duplicateSamples,
		InfSamples:     filtered.infSamples,
		NaNSamples:     filtered.nanSamples,
	}, nil
}

func newNoRedirectClient(base *http.Client) *http.Client {
	if base == nil {
		return &http.Client{
			CheckRedirect: disableRedirects,
		}
	}
	cloned := *base
	cloned.CheckRedirect = disableRedirects
	return &cloned
}

func disableRedirects(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func fetchAndParse(ctx context.Context, client *http.Client, targetURL string, timeout time.Duration, maxBodyBytes int64) (ParseResult, error) {
	scrapeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(scrapeCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return ParseResult{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", acceptHeader)

	resp, err := client.Do(req)
	if err != nil {
		return ParseResult{}, fmt.Errorf("http get: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return ParseResult{}, fmt.Errorf("%w: status %d", ErrHTTPStatus, resp.StatusCode)
	}

	if err := validateContentType(resp.Header.Get("Content-Type")); err != nil {
		return ParseResult{}, err
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return ParseResult{}, fmt.Errorf("%w: %v", ErrTruncatedBody, err)
	}
	if int64(len(body)) > maxBodyBytes {
		return ParseResult{}, fmt.Errorf("%w: exceeded %d bytes", ErrOversizedBody, maxBodyBytes)
	}

	return Parse(body)
}

func validateContentType(header string) error {
	if strings.TrimSpace(header) == "" {
		return fmt.Errorf("%w: missing Content-Type header", ErrContentType)
	}
	mediaType, _, err := mime.ParseMediaType(header)
	if err != nil {
		return fmt.Errorf("%w: invalid Content-Type %q: %v", ErrContentType, header, err)
	}
	if mediaType != "text/plain" {
		return fmt.Errorf("%w: got %q, want text/plain", ErrContentType, mediaType)
	}
	return nil
}

type filterOptions struct {
	allow       map[string]struct{}
	keepLabels  map[string]struct{}
	allowAll    bool
	keepAllSafe bool
}

type filteredSample struct {
	name       string
	kind       collect.SampleKind
	value      float64
	attributes map[string]string
}

type filterResult struct {
	samples          []filteredSample
	duplicateSamples int
	infSamples       int
	nanSamples       int
}

func filterSamples(parsed ParseResult, opts filterOptions) filterResult {
	var out filterResult
	seen := make(map[string]struct{}, len(parsed.Samples))

	for _, raw := range parsed.Samples {
		kind, familyName, publishable := classifySample(raw.Name, parsed.Types)
		if !publishable {
			continue
		}

		if !opts.allowAll && !isMetricAllowed(raw.Name, familyName, opts.allow) {
			continue
		}

		if math.IsNaN(raw.Value) {
			out.nanSamples++
			continue
		}
		if math.IsInf(raw.Value, 0) {
			out.infSamples++
			continue
		}

		attrs := filterLabels(raw.Labels, opts.keepLabels, opts.keepAllSafe)
		dedupKey := buildSeriesIdentity(raw.Name, attrs)
		if _, dup := seen[dedupKey]; dup {
			out.duplicateSamples++
			continue
		}
		seen[dedupKey] = struct{}{}

		out.samples = append(out.samples, filteredSample{
			name:       raw.Name,
			kind:       kind,
			value:      raw.Value,
			attributes: attrs,
		})
	}

	return out
}

func classifySample(metricName string, types map[string]MetricType) (kind collect.SampleKind, familyName string, publishable bool) {
	if metricType, ok := types[metricName]; ok {
		switch metricType {
		case TypeGauge, TypeUntyped:
			return collect.SampleKindGauge, metricName, true
		case TypeCounter:
			return collect.SampleKindCounter, metricName, true
		case TypeHistogram, TypeSummary:
			// Bare summary lines carry quantiles; bare histogram lines have no
			// direct target. Only _sum and _count are published.
			return "", metricName, false
		}
	}

	if base, ok := strings.CutSuffix(metricName, "_bucket"); ok {
		if types[base] == TypeHistogram {
			return "", base, false
		}
	}
	if base, ok := strings.CutSuffix(metricName, "_sum"); ok {
		if types[base] == TypeHistogram || types[base] == TypeSummary {
			return collect.SampleKindCounter, base, true
		}
	}
	if base, ok := strings.CutSuffix(metricName, "_count"); ok {
		if types[base] == TypeHistogram || types[base] == TypeSummary {
			return collect.SampleKindCounter, base, true
		}
	}

	return collect.SampleKindGauge, metricName, true
}

func isMetricAllowed(metricName, familyName string, allow map[string]struct{}) bool {
	if _, ok := allow[metricName]; ok {
		return true
	}
	if familyName != "" && familyName != metricName {
		if _, ok := allow[familyName]; ok {
			return true
		}
	}
	return false
}

func filterLabels(labels []Label, keepLabels map[string]struct{}, keepAllSafe bool) map[string]string {
	if len(labels) == 0 || (!keepAllSafe && len(keepLabels) == 0) {
		return nil
	}
	var attrs map[string]string
	for _, label := range labels {
		if collect.IsReservedSemanticAttribute(label.Name) {
			continue
		}
		if !keepAllSafe {
			if _, ok := keepLabels[label.Name]; !ok {
				continue
			}
		}
		if attrs == nil {
			attrs = make(map[string]string, len(labels))
		}
		attrs[label.Name] = label.Value
	}
	return attrs
}

func buildTrackerKey(targetName, metricName string, attributes map[string]string) string {
	var b strings.Builder
	writeLengthPrefixed(&b, targetName)
	writeLengthPrefixed(&b, metricName)
	appendSortedAttributes(&b, attributes)
	return b.String()
}

func buildSeriesIdentity(metricName string, attributes map[string]string) string {
	var b strings.Builder
	writeLengthPrefixed(&b, metricName)
	appendSortedAttributes(&b, attributes)
	return b.String()
}

func appendSortedAttributes(b *strings.Builder, attributes map[string]string) {
	if len(attributes) == 0 {
		return
	}
	keys := make([]string, 0, len(attributes))
	for k := range attributes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		writeLengthPrefixed(b, k)
		writeLengthPrefixed(b, attributes[k])
	}
}

func writeLengthPrefixed(b *strings.Builder, s string) {
	b.WriteString(strconv.Itoa(len(s)))
	b.WriteByte(':')
	b.WriteString(s)
	b.WriteByte(';')
}

func roundCounterDelta(deltaValue float64) int64 {
	if deltaValue <= 0 {
		return 0
	}
	rounded := math.Round(deltaValue)
	if rounded >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return int64(rounded)
}
