// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package charts

import (
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var sparkBlocks = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// Sparkline renders values into a compact single-line Unicode block sparkline (▁▂▃▄▅▆▇█).
// If len(values) exceeds width, adjacent values are bucket-averaged to fit exactly width columns.
func Sparkline(values []float64, width int) string {
	if width <= 0 || len(values) == 0 {
		return ""
	}

	clean := make([]float64, 0, len(values))
	for _, v := range values {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		clean = append(clean, v)
	}
	if len(clean) == 0 {
		return ""
	}

	sampled := downsampleAverage(clean, width)

	minVal := sampled[0]
	maxVal := sampled[0]
	for _, v := range sampled[1:] {
		if v < minVal {
			minVal = v
		}
		if v > maxVal {
			maxVal = v
		}
	}

	var b strings.Builder
	b.Grow(len(sampled) * 3)

	span := maxVal - minVal
	for _, v := range sampled {
		var idx int
		if span == 0 {
			if maxVal == 0 {
				idx = 0
			} else {
				idx = len(sparkBlocks) / 2
			}
		} else {
			ratio := (v - minVal) / span
			idx = clampInt(int(math.Round(ratio*float64(len(sparkBlocks)-1))), 0, len(sparkBlocks)-1)
		}
		b.WriteRune(sparkBlocks[idx])
	}
	return b.String()
}

// StyledSparkline renders a Sparkline tinted with a Lip Gloss foreground color.
func StyledSparkline(values []float64, width int, color string) string {
	spark := Sparkline(values, width)
	if spark == "" || color == "" {
		return spark
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Render(spark)
}

func downsampleAverage(values []float64, width int) []float64 {
	if len(values) <= width {
		return values
	}
	out := make([]float64, width)
	n := float64(len(values))
	w := float64(width)
	for i := range width {
		start := int(math.Floor(float64(i) * n / w))
		end := int(math.Floor(float64(i+1) * n / w))
		if end <= start {
			end = min(start+1, len(values))
		}
		sum := 0.0
		for j := start; j < end; j++ {
			sum += values[j]
		}
		out[i] = sum / float64(end-start)
	}
	return out
}
