// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package charts

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

const brailleBase rune = 0x2800

// brailleBitMap maps [dy][dx] within a 2x4 terminal Braille cell to its Unicode dot bit.
// Dot layout:
//
//	(0,0)=0x01  (1,0)=0x08
//	(0,1)=0x02  (1,1)=0x10
//	(0,2)=0x04  (1,2)=0x20
//	(0,3)=0x40  (1,3)=0x80
var brailleBitMap = [4][2]uint8{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

// Canvas is a 2x4 sub-pixel Unicode Braille drawing surface.
type Canvas struct {
	cellWidth  int
	cellHeight int
	cells      []uint8
	colors     []int
}

// NewCanvas allocates a Braille canvas with cellWidth columns and cellHeight rows.
// Sub-pixel resolution is (cellWidth*2) x (cellHeight*4).
func NewCanvas(cellWidth, cellHeight int) *Canvas {
	if cellWidth < 1 {
		cellWidth = 1
	}
	if cellHeight < 1 {
		cellHeight = 1
	}
	total := cellWidth * cellHeight
	return &Canvas{
		cellWidth:  cellWidth,
		cellHeight: cellHeight,
		cells:      make([]uint8, total),
		colors:     make([]int, total),
	}
}

// CellWidth returns the number of terminal columns in the canvas.
func (c *Canvas) CellWidth() int {
	return c.cellWidth
}

// CellHeight returns the number of terminal rows in the canvas.
func (c *Canvas) CellHeight() int {
	return c.cellHeight
}

// PixelWidth returns the horizontal sub-pixel resolution (2 dots per cell).
func (c *Canvas) PixelWidth() int {
	return c.cellWidth * 2
}

// PixelHeight returns the vertical sub-pixel resolution (4 dots per cell).
func (c *Canvas) PixelHeight() int {
	return c.cellHeight * 4
}

// Set turns on the sub-pixel dot at (x, y) and records a 1-based color index (0 leaves color unchanged).
// Out-of-bounds coordinates are ignored safely.
func (c *Canvas) Set(x, y, colorIndex int) {
	if x < 0 || y < 0 || x >= c.PixelWidth() || y >= c.PixelHeight() {
		return
	}
	cellX := x / 2
	cellY := y / 4
	dx := x % 2
	dy := y % 4
	idx := cellY*c.cellWidth + cellX
	c.cells[idx] |= brailleBitMap[dy][dx]
	if colorIndex > 0 {
		c.colors[idx] = colorIndex
	}
}

// DrawLine draws an integer Bresenham line between (x0, y0) and (x1, y1).
func (c *Canvas) DrawLine(x0, y0, x1, y1, colorIndex int) {
	dx := x1 - x0
	if dx < 0 {
		dx = -dx
	}
	dy := y1 - y0
	if dy < 0 {
		dy = -dy
	}

	stepX := 1
	if x0 > x1 {
		stepX = -1
	}
	stepY := 1
	if y0 > y1 {
		stepY = -1
	}

	err := dx - dy
	x, y := x0, y0
	for {
		c.Set(x, y, colorIndex)
		if x == x1 && y == y1 {
			break
		}
		err2 := err * 2
		if err2 > -dy {
			err -= dy
			x += stepX
		}
		if err2 < dx {
			err += dx
			y += stepY
		}
	}
}

// DrawDashedHLine draws a horizontal dashed reference line at sub-pixel row y.
func (c *Canvas) DrawDashedHLine(y, colorIndex int) {
	if y < 0 || y >= c.PixelHeight() {
		return
	}
	for x := 0; x < c.PixelWidth(); x += 3 {
		c.Set(x, y, colorIndex)
		if x+1 < c.PixelWidth() {
			c.Set(x+1, y, colorIndex)
		}
	}
}

// RuneAt returns the Braille Unicode character at terminal cell (cellX, cellY).
func (c *Canvas) RuneAt(cellX, cellY int) rune {
	if cellX < 0 || cellY < 0 || cellX >= c.cellWidth || cellY >= c.cellHeight {
		return brailleBase
	}
	return brailleBase + rune(c.cells[cellY*c.cellWidth+cellX])
}

// ColorAt returns the 1-based color index stored at terminal cell (cellX, cellY).
func (c *Canvas) ColorAt(cellX, cellY int) int {
	if cellX < 0 || cellY < 0 || cellX >= c.cellWidth || cellY >= c.cellHeight {
		return 0
	}
	return c.colors[cellY*c.cellWidth+cellX]
}

// RenderLines converts the Braille grid into cellHeight terminal lines, applying
// Lip Gloss styles from palette (1-based color index maps to palette[index-1]).
// When palette is empty, plain unstyled Braille strings are returned.
func (c *Canvas) RenderLines(palette []lipgloss.Style) []string {
	lines := make([]string, c.cellHeight)
	for row := range c.cellHeight {
		var rowBuilder strings.Builder
		rowBuilder.Grow(c.cellWidth * 3)

		if len(palette) == 0 {
			for col := range c.cellWidth {
				rowBuilder.WriteRune(c.RuneAt(col, row))
			}
			lines[row] = rowBuilder.String()
			continue
		}

		// Batch adjacent cells sharing the same style to keep ANSI output compact.
		var runBuilder strings.Builder
		currentColor := -1
		flushRun := func() {
			if runBuilder.Len() == 0 {
				return
			}
			chunk := runBuilder.String()
			runBuilder.Reset()
			if currentColor > 0 && currentColor <= len(palette) {
				rowBuilder.WriteString(palette[currentColor-1].Render(chunk))
			} else {
				rowBuilder.WriteString(chunk)
			}
		}

		for col := range c.cellWidth {
			colorIdx := c.ColorAt(col, row)
			if colorIdx != currentColor {
				flushRun()
				currentColor = colorIdx
			}
			runBuilder.WriteRune(c.RuneAt(col, row))
		}
		flushRun()
		lines[row] = rowBuilder.String()
	}
	return lines
}
