// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package charts

import (
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var eighthBlocks = []rune{' ', '▏', '▎', '▍', '▌', '▋', '▊', '▉', '█'}

// BarItem represents one labeled bar in a horizontal bar chart.
type BarItem struct {
	Label string
	Value float64
	Unit  string
	Color string
}

// BarChartOptions configures HorizontalBarsWithOptions rendering.
type BarChartOptions struct {
	Width       int
	MaxValue    float64 // optional explicit scale ceiling; 0 derives from items
	DefaultUnit string
	NoColor     bool
}

// HorizontalBars renders a horizontal bar chart sized to fit within width terminal columns.
func HorizontalBars(items []BarItem, width int) string {
	return HorizontalBarsWithOptions(items, BarChartOptions{Width: width})
}

// HorizontalBarsWithOptions renders a horizontal bar chart with configurable scaling and styling.
func HorizontalBarsWithOptions(items []BarItem, opts BarChartOptions) string {
	if len(items) == 0 {
		return ""
	}
	width := opts.Width
	if width <= 0 {
		width = 60
	}

	maxVal := opts.MaxValue
	valStrings := make([]string, len(items))
	maxLabelLen := 0
	maxValLen := 0

	for i, item := range items {
		v := item.Value
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			v = 0
		}
		if v > maxVal {
			maxVal = v
		}
		unit := item.Unit
		if unit == "" {
			unit = opts.DefaultUnit
		}
		valStrings[i] = FormatValue(v, unit)
		if l := len([]rune(item.Label)); l > maxLabelLen {
			maxLabelLen = l
		}
		if l := len(valStrings[i]); l > maxValLen {
			maxValLen = l
		}
	}

	// Keep label width bounded so bars always have space.
	maxAllowedLabel := max((width*2)/5, 6)
	labelWidth := max(min(maxLabelLen, maxAllowedLabel), 1)

	// Layout: <label> <bar> <value>
	barWidth := width - labelWidth - maxValLen - 2
	if barWidth < 2 {
		barWidth = 2
		labelWidth = max(width-maxValLen-barWidth-2, 1)
	}

	labelStyle := lipgloss.NewStyle()
	valStyle := lipgloss.NewStyle()
	if !opts.NoColor {
		labelStyle = labelStyle.Foreground(lipgloss.Color("#E2E8F0"))
		valStyle = valStyle.Foreground(lipgloss.Color("#94A3B8"))
	}

	lines := make([]string, 0, len(items))
	for i, item := range items {
		label := truncateRunes(item.Label, labelWidth)
		labelPad := strings.Repeat(" ", max(labelWidth-len([]rune(label)), 0))

		v := item.Value
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			v = 0
		}
		bar := renderFractionalBar(v, maxVal, barWidth)
		barPad := strings.Repeat(" ", max(barWidth-len([]rune(bar)), 0))

		styledBar := bar
		if !opts.NoColor {
			color := item.Color
			if color == "" {
				color = DefaultSeriesPalette[i%len(DefaultSeriesPalette)]
			}
			styledBar = lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Render(bar)
		}

		valPad := strings.Repeat(" ", max(maxValLen-len(valStrings[i]), 0))
		line := labelStyle.Render(label+labelPad) + " " + styledBar + barPad + " " + valStyle.Render(valPad+valStrings[i])
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func renderFractionalBar(value, maxValue float64, barWidth int) string {
	if barWidth <= 0 || maxValue <= 0 || value <= 0 {
		return ""
	}
	ratio := min(value/maxValue, 1.0)
	eighths := int(math.Round(ratio * float64(barWidth*8)))
	if eighths == 0 && value > 0 {
		eighths = 1
	}

	full := eighths / 8
	rem := eighths % 8

	var b strings.Builder
	b.Grow((full + 1) * 3)
	for range full {
		b.WriteRune('█')
	}
	if rem > 0 && full < barWidth {
		b.WriteRune(eighthBlocks[rem])
	}
	return b.String()
}
