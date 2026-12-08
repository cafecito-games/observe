// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

const (
	dayDuration  = 24 * time.Hour
	weekDuration = 7 * dayDuration
)

// parseDuration parses standard Go durations (e.g. 30s, 15m, 1h30m) plus day (d)
// and week (w) suffixes (e.g. 7d, 14d, 2w, 1w2d3h).
func parseDuration(raw string) (time.Duration, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, usageError("duration cannot be empty")
	}
	if strings.HasPrefix(trimmed, "-") {
		return 0, usageError("duration %q must be positive", raw)
	}
	if d, err := time.ParseDuration(trimmed); err == nil {
		if d <= 0 {
			return 0, usageError("duration %q must be positive", raw)
		}
		return d, nil
	}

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
			return 0, usageError("invalid duration %q", raw)
		}
		value, err := strconv.ParseFloat(remaining[:numEnd], 64)
		if err != nil {
			return 0, usageError("invalid duration %q: %v", raw, err)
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
			return 0, usageError("missing unit in duration %q", raw)
		}
		unit := remaining[:unitEnd]
		remaining = remaining[unitEnd:]

		var unitDur time.Duration
		switch unit {
		case "w":
			unitDur = weekDuration
		case "d":
			unitDur = dayDuration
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
			return 0, usageError("unknown duration unit %q in %q", unit, raw)
		}
		total += time.Duration(value * float64(unitDur))
	}

	if total <= 0 {
		return 0, usageError("duration %q must be positive", raw)
	}
	return total, nil
}

// parseTimestamp parses RFC3339Nano, RFC3339, or YYYY-MM-DD (UTC midnight).
func parseTimestamp(raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if ts, err := time.Parse(layout, trimmed); err == nil {
			return ts.UTC(), nil
		}
	}
	return time.Time{}, usageError("invalid timestamp %q: expected RFC3339 or YYYY-MM-DD", raw)
}

type timeRangeOptions struct {
	sinceRaw      string
	sinceChanged  bool
	fromRaw       string
	toRaw         string
	defaultSince  time.Duration
	offline       bool
	archiveDay    string
	requireBounds bool // true for metrics queries where store defaults zero bounds to last 1h
}

func resolveTimeRange(now time.Time, opts timeRangeOptions) (time.Time, time.Time, error) {
	from, err := parseTimestamp(opts.fromRaw)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	to, err := parseTimestamp(opts.toRaw)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}

	explicitTime := opts.sinceChanged || !from.IsZero() || !to.IsZero()

	if opts.offline && !explicitTime {
		if opts.requireBounds && opts.archiveDay != "" {
			if dayStart, parseErr := time.Parse("2006-01-02", opts.archiveDay); parseErr == nil {
				dayStart = dayStart.UTC()
				return dayStart, dayStart.Add(dayDuration), nil
			}
		}
		if !opts.requireBounds {
			return time.Time{}, time.Time{}, nil
		}
	}

	if to.IsZero() {
		to = now.UTC()
	}

	if from.IsZero() {
		sinceDur := opts.defaultSince
		if strings.TrimSpace(opts.sinceRaw) != "" {
			parsed, parseErr := parseDuration(opts.sinceRaw)
			if parseErr != nil {
				return time.Time{}, time.Time{}, parseErr
			}
			sinceDur = parsed
		}
		if sinceDur > 0 {
			from = to.Add(-sinceDur)
		}
	}

	if !from.IsZero() && !to.IsZero() && to.Before(from) {
		return time.Time{}, time.Time{}, usageError("--to (%s) must not be before --from (%s)", to.Format(time.RFC3339), from.Format(time.RFC3339))
	}

	return from, to, nil
}

func parseKeyValueFlags(entries []string, flagName string) (map[string]string, error) {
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

func parseCSVFlags(entries []string) []string {
	var out []string
	for _, entry := range entries {
		for part := range strings.SplitSeq(entry, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed != "" {
				out = append(out, trimmed)
			}
		}
	}
	return out
}

func formatBytesHuman(bytes int64) string {
	switch {
	case bytes >= 1<<30:
		return fmt.Sprintf("%.2f GiB", float64(bytes)/float64(1<<30))
	case bytes >= 1<<20:
		return fmt.Sprintf("%.2f MiB", float64(bytes)/float64(1<<20))
	case bytes >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(bytes)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

func formatLabels(labels map[string]string) string {
	if len(labels) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", key, labels[key]))
	}
	return strings.Join(parts, ",")
}

func formatTimeShort(ts time.Time) string {
	if ts.IsZero() {
		return "-"
	}
	return ts.UTC().Format(time.RFC3339)
}

func truncateString(value string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

func writeTable(out io.Writer, headers []string, rows [][]string) error {
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	if len(headers) > 0 {
		if _, err := fmt.Fprintln(tw, strings.Join(headers, "\t")); err != nil {
			return err
		}
	}
	for _, row := range rows {
		if _, err := fmt.Fprintln(tw, strings.Join(row, "\t")); err != nil {
			return err
		}
	}
	return tw.Flush()
}
