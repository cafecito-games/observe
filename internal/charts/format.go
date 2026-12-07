// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package charts

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// FormatValue formats a numeric measurement for display according to its unit.
func FormatValue(value float64, unit string) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "-"
	}

	normalized := strings.ToLower(strings.TrimSpace(unit))
	switch normalized {
	case "ms", "millisecond", "milliseconds":
		return formatMilliseconds(value)
	case "s", "sec", "second", "seconds":
		return formatSeconds(value)
	case "b", "byte", "bytes":
		return formatBytes(value)
	case "rate", "/s", "ops/s", "req/s", "per_second":
		return formatCompact(value) + "/s"
	case "%", "percent", "ratio":
		return fmt.Sprintf("%.1f%%", value)
	default:
		return formatCompact(value)
	}
}

func formatMilliseconds(value float64) string {
	abs := math.Abs(value)
	switch {
	case abs == 0:
		return "0ms"
	case abs >= 1000:
		return fmt.Sprintf("%.2fs", value/1000)
	case abs >= 100:
		return fmt.Sprintf("%.0fms", value)
	case abs >= 10:
		return fmt.Sprintf("%.1fms", value)
	default:
		return fmt.Sprintf("%.2fms", value)
	}
}

func formatSeconds(value float64) string {
	abs := math.Abs(value)
	switch {
	case abs == 0:
		return "0s"
	case abs < 1:
		return formatMilliseconds(value * 1000)
	case abs >= 60:
		return fmt.Sprintf("%.1fm", value/60)
	default:
		return fmt.Sprintf("%.2fs", value)
	}
}

func formatBytes(value float64) string {
	abs := math.Abs(value)
	switch {
	case abs >= 1<<30:
		return fmt.Sprintf("%.1fGiB", value/(1<<30))
	case abs >= 1<<20:
		return fmt.Sprintf("%.1fMiB", value/(1<<20))
	case abs >= 1<<10:
		return fmt.Sprintf("%.1fKiB", value/(1<<10))
	default:
		return fmt.Sprintf("%.0fB", value)
	}
}

func formatCompact(value float64) string {
	abs := math.Abs(value)
	switch {
	case abs == 0:
		return "0"
	case abs >= 1e9:
		return fmt.Sprintf("%.1fG", value/1e9)
	case abs >= 1e6:
		return fmt.Sprintf("%.1fM", value/1e6)
	case abs >= 1e3:
		return fmt.Sprintf("%.1fk", value/1e3)
	case abs >= 100 || value == math.Trunc(value):
		return fmt.Sprintf("%.0f", value)
	case abs >= 10:
		return fmt.Sprintf("%.1f", value)
	default:
		return fmt.Sprintf("%.2f", value)
	}
}

func formatAxisTime(ts time.Time, span time.Duration) string {
	if ts.IsZero() {
		return ""
	}
	local := ts.UTC()
	switch {
	case span <= 15*time.Minute:
		return local.Format("15:04:05")
	case span <= 48*time.Hour:
		return local.Format("15:04")
	default:
		return local.Format("Jan 02")
	}
}

func truncateRunes(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen == 1 {
		return "…"
	}
	return string(runes[:maxLen-1]) + "…"
}
