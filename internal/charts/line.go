// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package charts

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// DefaultSeriesPalette defines high-contrast dark-mode colors for multi-series charts.
var DefaultSeriesPalette = []string{
	"#38BDF8", // sky blue (p50)
	"#F59E0B", // amber (p95)
	"#F43F5E", // rose red (p99)
	"#34D399", // emerald
	"#A78BFA", // violet
	"#FB923C", // orange
}

// Point represents one timestamped sample on a line chart.
type Point struct {
	Time  time.Time
	Value float64
}

// Series is a named time-series to plot on a line chart.
type Series struct {
	Name   string
	Color  string
	Points []Point
}

// Threshold draws a horizontal reference line across the chart.
type Threshold struct {
	Value float64
	Label string
	Color string
}

// LineChartOptions configures LineChart rendering.
type LineChartOptions struct {
	Title      string
	Width      int
	Height     int
	Unit       string
	Threshold  *Threshold
	ShowLegend bool
	MinY       *float64
	MaxY       *float64
	NoColor    bool
}

type cleanSeries struct {
	name   string
	color  string
	points []Point
}

// LineChart renders a multi-series Unicode Braille time-series line chart.
func LineChart(series []Series, opts LineChartOptions) string {
	width := opts.Width
	if width <= 0 {
		width = 60
	}
	height := opts.Height
	if height <= 0 {
		height = 10
	}

	cleaned := sanitizeSeries(series)

	axisStyle := lipgloss.NewStyle()
	titleStyle := lipgloss.NewStyle()
	mutedStyle := lipgloss.NewStyle()
	if !opts.NoColor {
		axisStyle = axisStyle.Foreground(lipgloss.Color("#64748B"))
		titleStyle = titleStyle.Foreground(lipgloss.Color("#F8FAFC")).Bold(true)
		mutedStyle = mutedStyle.Foreground(lipgloss.Color("#94A3B8"))
	}

	var out []string
	if opts.Title != "" {
		out = append(out, titleStyle.Render(truncateRunes(opts.Title, width)))
	}

	if len(cleaned) == 0 {
		return renderEmptyChart(out, width, height, axisStyle, mutedStyle)
	}

	minY, maxY, minT, maxT := computeBounds(cleaned, opts)

	topLabel := FormatValue(maxY, opts.Unit)
	midLabel := FormatValue((minY+maxY)/2, opts.Unit)
	botLabel := FormatValue(minY, opts.Unit)

	yLabelWidth := max(len(topLabel), len(midLabel), len(botLabel), 4)

	// Reserve yLabelWidth + 1 space + 1 axis char ('│')
	plotWidth := width - yLabelWidth - 2
	if plotWidth < 4 {
		// Narrow fallback: omit Y-axis labels so we never panic or clip.
		yLabelWidth = 0
		plotWidth = max(width-1, 2)
	}
	plotHeight := max(height, 2)

	canvas := NewCanvas(plotWidth, plotHeight)
	palette := make([]lipgloss.Style, 0, len(cleaned)+1)

	// Draw threshold first so series lines draw on top (keeping data dots visible).
	thresholdColorIdx := 0
	if opts.Threshold != nil && !math.IsNaN(opts.Threshold.Value) && !math.IsInf(opts.Threshold.Value, 0) {
		thresholdColor := opts.Threshold.Color
		if thresholdColor == "" {
			thresholdColor = "#EF4444"
		}
		if !opts.NoColor {
			palette = append(palette, lipgloss.NewStyle().Foreground(lipgloss.Color(thresholdColor)))
			thresholdColorIdx = len(palette)
		}
		ty := mapYToPixel(opts.Threshold.Value, minY, maxY, canvas.PixelHeight())
		canvas.DrawDashedHLine(ty, thresholdColorIdx)
	}

	seriesColorIndices := make([]int, len(cleaned))
	for i, s := range cleaned {
		if !opts.NoColor {
			palette = append(palette, lipgloss.NewStyle().Foreground(lipgloss.Color(s.color)))
			seriesColorIndices[i] = len(palette)
		}
		plotSeriesOnCanvas(canvas, s.points, minT, maxT, minY, maxY, seriesColorIndices[i])
	}

	var renderPalette []lipgloss.Style
	if !opts.NoColor {
		renderPalette = palette
	}
	canvasLines := canvas.RenderLines(renderPalette)

	midRow := plotHeight / 2
	for row := range plotHeight {
		var label string
		switch row {
		case 0:
			label = topLabel
		case midRow:
			if plotHeight >= 3 {
				label = midLabel
			}
		case plotHeight - 1:
			label = botLabel
		}
		if yLabelWidth > 0 {
			padded := strings.Repeat(" ", max(yLabelWidth-len(label), 0)) + label
			out = append(out, axisStyle.Render(padded+" ┤")+canvasLines[row])
		} else {
			out = append(out, axisStyle.Render("│")+canvasLines[row])
		}
	}

	// X-axis rule
	if yLabelWidth > 0 {
		out = append(out, axisStyle.Render(strings.Repeat(" ", yLabelWidth)+" └"+strings.Repeat("─", plotWidth)))
	} else {
		out = append(out, axisStyle.Render("└"+strings.Repeat("─", plotWidth)))
	}

	// X-axis time labels
	if !minT.IsZero() && !maxT.IsZero() && plotWidth >= 10 {
		timeLine := buildTimeAxisLine(minT, maxT, plotWidth)
		prefix := ""
		if yLabelWidth > 0 {
			prefix = strings.Repeat(" ", yLabelWidth+2)
		} else {
			prefix = " "
		}
		out = append(out, mutedStyle.Render(prefix+timeLine))
	}

	// Optional legend + threshold label
	if opts.ShowLegend || (opts.Threshold != nil && opts.Threshold.Label != "") {
		legend := buildLegendLine(cleaned, opts, mutedStyle)
		if legend != "" {
			out = append(out, legend)
		}
	}

	return strings.Join(out, "\n")
}

func renderEmptyChart(prefix []string, width, height int, axisStyle, mutedStyle lipgloss.Style) string {
	plotHeight := max(height, 2)
	innerWidth := max(width-2, 4)
	msg := "No data"
	midRow := plotHeight / 2

	lines := append([]string(nil), prefix...)
	for row := range plotHeight {
		if row == midRow && innerWidth >= len(msg) {
			leftPad := (innerWidth - len(msg)) / 2
			lines = append(lines, axisStyle.Render("│")+strings.Repeat(" ", leftPad)+mutedStyle.Render(msg))
		} else {
			lines = append(lines, axisStyle.Render("│"))
		}
	}
	lines = append(lines, axisStyle.Render("└"+strings.Repeat("─", innerWidth)))
	return strings.Join(lines, "\n")
}

func sanitizeSeries(input []Series) []cleanSeries {
	result := make([]cleanSeries, 0, len(input))
	for i, s := range input {
		pts := make([]Point, 0, len(s.Points))
		for _, p := range s.Points {
			if math.IsNaN(p.Value) || math.IsInf(p.Value, 0) {
				continue
			}
			pts = append(pts, p)
		}
		if len(pts) == 0 {
			continue
		}
		slices.SortStableFunc(pts, func(a, b Point) int {
			return a.Time.Compare(b.Time)
		})
		color := s.Color
		if color == "" {
			color = DefaultSeriesPalette[i%len(DefaultSeriesPalette)]
		}
		name := s.Name
		if name == "" {
			name = "series"
		}
		result = append(result, cleanSeries{
			name:   name,
			color:  color,
			points: pts,
		})
	}
	return result
}

func computeBounds(series []cleanSeries, opts LineChartOptions) (float64, float64, time.Time, time.Time) {
	minY := math.Inf(1)
	maxY := math.Inf(-1)
	var minT, maxT time.Time

	for _, s := range series {
		for _, p := range s.points {
			if p.Value < minY {
				minY = p.Value
			}
			if p.Value > maxY {
				maxY = p.Value
			}
			if !p.Time.IsZero() {
				if minT.IsZero() || p.Time.Before(minT) {
					minT = p.Time
				}
				if maxT.IsZero() || p.Time.After(maxT) {
					maxT = p.Time
				}
			}
		}
	}

	if opts.Threshold != nil && !math.IsNaN(opts.Threshold.Value) && !math.IsInf(opts.Threshold.Value, 0) {
		if opts.Threshold.Value < minY {
			minY = opts.Threshold.Value
		}
		if opts.Threshold.Value > maxY {
			maxY = opts.Threshold.Value
		}
	}

	if opts.MinY != nil {
		minY = *opts.MinY
	} else if minY > 0 {
		// Anchor positive latency/count charts at 0 when min is close to 0, else add 10% headroom.
		if minY <= maxY*0.35 {
			minY = 0
		} else {
			pad := (maxY - minY) * 0.1
			minY = max(0, minY-pad)
		}
	}

	if opts.MaxY != nil {
		maxY = *opts.MaxY
	} else if maxY > minY {
		maxY += (maxY - minY) * 0.08
	}

	if maxY <= minY {
		switch {
		case minY > 0:
			maxY = minY * 1.25
			minY = 0
		case minY < 0:
			maxY = 0
			minY *= 1.25
		default:
			minY = 0
			maxY = 1
		}
	}

	return minY, maxY, minT, maxT
}

func plotSeriesOnCanvas(canvas *Canvas, points []Point, minT, maxT time.Time, minY, maxY float64, colorIdx int) {
	pw := canvas.PixelWidth()
	ph := canvas.PixelHeight()
	if pw <= 0 || ph <= 0 || len(points) == 0 {
		return
	}

	hasTimeSpan := !minT.IsZero() && !maxT.IsZero() && maxT.After(minT)
	totalSpan := maxT.Sub(minT).Seconds()

	mapX := func(idx int, ts time.Time) int {
		if hasTimeSpan && !ts.IsZero() {
			ratio := ts.Sub(minT).Seconds() / totalSpan
			return clampInt(int(math.Round(ratio*float64(pw-1))), 0, pw-1)
		}
		if len(points) == 1 {
			return pw / 2
		}
		ratio := float64(idx) / float64(len(points)-1)
		return clampInt(int(math.Round(ratio*float64(pw-1))), 0, pw-1)
	}

	if len(points) == 1 {
		x := mapX(0, points[0].Time)
		y := mapYToPixel(points[0].Value, minY, maxY, ph)
		canvas.Set(x, y, colorIdx)
		if x+1 < pw {
			canvas.Set(x+1, y, colorIdx)
		}
		return
	}

	prevX := mapX(0, points[0].Time)
	prevY := mapYToPixel(points[0].Value, minY, maxY, ph)
	for i := 1; i < len(points); i++ {
		x := mapX(i, points[i].Time)
		y := mapYToPixel(points[i].Value, minY, maxY, ph)
		canvas.DrawLine(prevX, prevY, x, y, colorIdx)
		prevX, prevY = x, y
	}
}

func mapYToPixel(value, minY, maxY float64, pixelHeight int) int {
	if pixelHeight <= 1 || maxY <= minY {
		return pixelHeight / 2
	}
	ratio := (value - minY) / (maxY - minY)
	y := int(math.Round((1 - ratio) * float64(pixelHeight-1)))
	return clampInt(y, 0, pixelHeight-1)
}

func buildTimeAxisLine(minT, maxT time.Time, plotWidth int) string {
	span := maxT.Sub(minT)
	left := formatAxisTime(minT, span)
	right := formatAxisTime(maxT, span)
	mid := formatAxisTime(minT.Add(span/2), span)

	buf := make([]byte, plotWidth)
	for i := range buf {
		buf[i] = ' '
	}

	copyInto(buf, 0, left)
	if plotWidth >= len(left)+len(mid)+len(right)+4 && span > 0 {
		midStart := (plotWidth - len(mid)) / 2
		copyInto(buf, midStart, mid)
	}
	if plotWidth >= len(left)+len(right)+2 {
		copyInto(buf, plotWidth-len(right), right)
	}
	return strings.TrimRight(string(buf), " ")
}

func copyInto(buf []byte, offset int, text string) {
	if offset < 0 || offset >= len(buf) {
		return
	}
	for i := 0; i < len(text) && offset+i < len(buf); i++ {
		buf[offset+i] = text[i]
	}
}

func buildLegendLine(series []cleanSeries, opts LineChartOptions, mutedStyle lipgloss.Style) string {
	var parts []string
	if opts.ShowLegend {
		for _, s := range series {
			lastVal := s.points[len(s.points)-1].Value
			swatch := "━"
			if !opts.NoColor {
				swatch = lipgloss.NewStyle().Foreground(lipgloss.Color(s.color)).Render("━")
			}
			parts = append(parts, swatch+" "+s.name+" "+mutedStyle.Render("("+FormatValue(lastVal, opts.Unit)+")"))
		}
	}
	if opts.Threshold != nil && opts.Threshold.Label != "" {
		swatch := "┄"
		if !opts.NoColor {
			color := opts.Threshold.Color
			if color == "" {
				color = "#EF4444"
			}
			swatch = lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Render("┄")
		}
		parts = append(parts, swatch+" "+mutedStyle.Render(opts.Threshold.Label))
	}
	return strings.Join(parts, "  ")
}

func clampInt(value, lo, hi int) int {
	if value < lo {
		return lo
	}
	if value > hi {
		return hi
	}
	return value
}
