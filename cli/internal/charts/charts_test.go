// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package charts_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/cli/internal/charts"
)

func TestCanvasBrailleBitMappingAndBounds(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		x, y     int
		expected rune
	}{
		{name: "dot1 top-left", x: 0, y: 0, expected: 0x2800 | 0x01},
		{name: "dot2 mid-upper-left", x: 0, y: 1, expected: 0x2800 | 0x02},
		{name: "dot3 mid-lower-left", x: 0, y: 2, expected: 0x2800 | 0x04},
		{name: "dot7 bottom-left", x: 0, y: 3, expected: 0x2800 | 0x40},
		{name: "dot4 top-right", x: 1, y: 0, expected: 0x2800 | 0x08},
		{name: "dot5 mid-upper-right", x: 1, y: 1, expected: 0x2800 | 0x10},
		{name: "dot6 mid-lower-right", x: 1, y: 2, expected: 0x2800 | 0x20},
		{name: "dot8 bottom-right", x: 1, y: 3, expected: 0x2800 | 0x80},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := charts.NewCanvas(1, 1)
			assert.Equal(t, 2, c.PixelWidth())
			assert.Equal(t, 4, c.PixelHeight())

			c.Set(tc.x, tc.y, 1)
			assert.Equal(t, tc.expected, c.RuneAt(0, 0))
			assert.Equal(t, 1, c.ColorAt(0, 0))
		})
	}

	// Setting all 8 dots produces full Braille block ⣿ (U+28FF).
	full := charts.NewCanvas(2, 2)
	for y := range 4 {
		for x := range 2 {
			full.Set(x, y, 2)
		}
	}
	assert.Equal(t, rune(0x28FF), full.RuneAt(0, 0))
	assert.Equal(t, rune(0x2800), full.RuneAt(1, 1))

	// Out-of-bounds Set and RuneAt do not panic.
	full.Set(-1, 0, 1)
	full.Set(0, -1, 1)
	full.Set(99, 99, 1)
	assert.Equal(t, rune(0x2800), full.RuneAt(-1, 0))
	assert.Equal(t, rune(0x2800), full.RuneAt(5, 5))
	assert.Equal(t, 0, full.ColorAt(5, 5))

	// Invalid dimensions clamp to 1x1 safely.
	tiny := charts.NewCanvas(0, -5)
	assert.Equal(t, 1, tiny.CellWidth())
	assert.Equal(t, 1, tiny.CellHeight())
}

func TestCanvasDrawLineAndDashedHLine(t *testing.T) {
	t.Parallel()

	c := charts.NewCanvas(10, 4)
	c.DrawLine(0, 0, 19, 15, 1)
	assert.NotEqual(t, rune(0x2800), c.RuneAt(0, 0))
	assert.NotEqual(t, rune(0x2800), c.RuneAt(9, 3))

	c.DrawDashedHLine(8, 2)
	assert.NotEqual(t, rune(0x2800), c.RuneAt(0, 2))
	// Out-of-bounds dashed line is a safe no-op.
	c.DrawDashedHLine(-1, 2)
	c.DrawDashedHLine(999, 2)

	linesPlain := c.RenderLines(nil)
	require.Len(t, linesPlain, 4)
	linesStyled := c.RenderLines([]lipgloss.Style{
		lipgloss.NewStyle().Foreground(lipgloss.Color("#38BDF8")),
		lipgloss.NewStyle().Foreground(lipgloss.Color("#EF4444")),
	})
	require.Len(t, linesStyled, 4)
}

func TestFormatValue(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "0ms", charts.FormatValue(0, "ms"))
	assert.Equal(t, "4.25ms", charts.FormatValue(4.25, "ms"))
	assert.Equal(t, "42.3ms", charts.FormatValue(42.3, "millisecond"))
	assert.Equal(t, "1.50s", charts.FormatValue(1500, "ms"))
	assert.Equal(t, "512B", charts.FormatValue(512, "bytes"))
	assert.Equal(t, "2.0KiB", charts.FormatValue(2048, "bytes"))
	assert.Equal(t, "128.0MiB", charts.FormatValue(128*1024*1024, "bytes"))
	assert.Equal(t, "1.5GiB", charts.FormatValue(1.5*1024*1024*1024, "bytes"))
	assert.Equal(t, "42/s", charts.FormatValue(42, "rate"))
	assert.Equal(t, "1.2k/s", charts.FormatValue(1200, "rate"))
	assert.Equal(t, "99.5%", charts.FormatValue(99.5, "%"))
	assert.Equal(t, "1.5k", charts.FormatValue(1500, "count"))
	assert.Equal(t, "-", charts.FormatValue(math.NaN(), "ms"))
	assert.Equal(t, "-", charts.FormatValue(math.Inf(1), "ms"))
}

func TestLineChartMultiSeriesAndThreshold(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	makePoints := func(vals []float64) []charts.Point {
		pts := make([]charts.Point, len(vals))
		for i, v := range vals {
			pts[i] = charts.Point{Time: base.Add(time.Duration(i) * time.Minute), Value: v}
		}
		return pts
	}

	series := []charts.Series{
		{Name: "p50", Color: "#38BDF8", Points: makePoints([]float64{10, 12, 11, 13, 12, 14})},
		{Name: "p95", Color: "#F59E0B", Points: makePoints([]float64{22, 25, 24, 29, 27, 30})},
		{Name: "p99", Color: "#F43F5E", Points: makePoints([]float64{35, 42, 39, 48, 44, 53})},
	}

	opts := charts.LineChartOptions{
		Title:      "game.tick.duration_ms",
		Width:      64,
		Height:     8,
		Unit:       "ms",
		ShowLegend: true,
		NoColor:    true,
		Threshold: &charts.Threshold{
			Value: 50,
			Label: "50ms budget",
			Color: "#EF4444",
		},
	}

	first := charts.LineChart(series, opts)
	second := charts.LineChart(series, opts)
	assert.Equal(t, first, second, "LineChart must be deterministic")

	assert.Contains(t, first, "game.tick.duration_ms")
	assert.Contains(t, first, "p50")
	assert.Contains(t, first, "p95")
	assert.Contains(t, first, "p99")
	assert.Contains(t, first, "50ms budget")
	assert.Contains(t, first, "12:00")
	assert.Contains(t, first, "12:05")

	// Verify Braille characters were actually plotted.
	hasBraille := false
	for _, r := range first {
		if r > 0x2800 && r <= 0x28FF {
			hasBraille = true
			break
		}
	}
	assert.True(t, hasBraille, "rendered chart should contain non-empty Braille glyphs")
}

func TestLineChartEdgeCases(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	t.Run("empty series", func(t *testing.T) {
		t.Parallel()
		out := charts.LineChart(nil, charts.LineChartOptions{Width: 40, Height: 6, NoColor: true})
		assert.Contains(t, out, "No data")
	})

	t.Run("all NaN points", func(t *testing.T) {
		t.Parallel()
		out := charts.LineChart([]charts.Series{
			{Name: "bad", Points: []charts.Point{{Time: base, Value: math.NaN()}, {Time: base, Value: math.Inf(1)}}},
		}, charts.LineChartOptions{Width: 40, Height: 6, NoColor: true})
		assert.Contains(t, out, "No data")
	})

	t.Run("single point", func(t *testing.T) {
		t.Parallel()
		out := charts.LineChart([]charts.Series{
			{Name: "single", Points: []charts.Point{{Time: base, Value: 18.5}}},
		}, charts.LineChartOptions{Width: 40, Height: 6, Unit: "ms", ShowLegend: true, NoColor: true})
		assert.Contains(t, out, "single")
		assert.Contains(t, out, "18.5ms")
	})

	t.Run("flat line all zero", func(t *testing.T) {
		t.Parallel()
		out := charts.LineChart([]charts.Series{
			{Name: "flat", Points: []charts.Point{
				{Time: base, Value: 0},
				{Time: base.Add(time.Minute), Value: 0},
				{Time: base.Add(2 * time.Minute), Value: 0},
			}},
		}, charts.LineChartOptions{Width: 40, Height: 5, Unit: "count", NoColor: true})
		assert.NotEmpty(t, out)
		assert.NotContains(t, out, "No data")
	})

	t.Run("narrow terminal width", func(t *testing.T) {
		t.Parallel()
		out := charts.LineChart([]charts.Series{
			{Name: "narrow", Points: []charts.Point{
				{Time: base, Value: 1},
				{Time: base.Add(time.Minute), Value: 5},
			}},
		}, charts.LineChartOptions{Width: 8, Height: 2, NoColor: true})
		assert.NotEmpty(t, out)
	})
}

func TestSparkline(t *testing.T) {
	t.Parallel()

	assert.Empty(t, charts.Sparkline(nil, 10))
	assert.Empty(t, charts.Sparkline([]float64{1, 2, 3}, 0))
	assert.Empty(t, charts.Sparkline([]float64{math.NaN(), math.Inf(-1)}, 10))

	ramp := charts.Sparkline([]float64{0, 1, 2, 3, 4, 5, 6, 7}, 8)
	assert.Equal(t, "▁▂▃▄▅▆▇█", ramp)

	// Flat non-zero -> middle block; flat zero -> lowest block.
	assert.Equal(t, "▅▅▅▅", charts.Sparkline([]float64{10, 10, 10, 10}, 4))
	assert.Equal(t, "▁▁▁", charts.Sparkline([]float64{0, 0, 0}, 3))

	// Downsampling when len(values) > width produces exact width runes.
	vals := make([]float64, 100)
	for i := range vals {
		vals[i] = float64(i)
	}
	downsampled := charts.Sparkline(vals, 16)
	assert.Len(t, []rune(downsampled), 16)
	assert.True(t, strings.HasPrefix(downsampled, "▁"))
	assert.True(t, strings.HasSuffix(downsampled, "█"))
}

func TestHorizontalBars(t *testing.T) {
	t.Parallel()

	assert.Empty(t, charts.HorizontalBars(nil, 50))

	items := []charts.BarItem{
		{Label: "combat_resolution", Value: 12.4, Unit: "ms"},
		{Label: "ai_perception_spatial_hash_very_long_name", Value: 6.2, Unit: "ms"},
		{Label: "movement_sync", Value: 0, Unit: "ms"},
	}

	rendered := charts.HorizontalBarsWithOptions(items, charts.BarChartOptions{
		Width:   50,
		NoColor: true,
	})
	lines := strings.Split(rendered, "\n")
	require.Len(t, lines, 3)

	assert.Contains(t, lines[0], "12.4ms")
	assert.Contains(t, lines[0], "█")
	assert.Contains(t, lines[1], "…")
	assert.Contains(t, lines[1], "6.20ms")
	assert.Contains(t, lines[2], "0ms")

	for _, line := range lines {
		assert.LessOrEqual(t, len([]rune(line)), 50)
	}

	// Styled output renders without panic on narrow widths.
	narrow := charts.HorizontalBars(items, 18)
	assert.NotEmpty(t, narrow)
}
