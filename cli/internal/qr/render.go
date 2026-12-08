// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package qr

import (
	"io"
	"os"
	"strings"
)

const (
	// DefaultQuietZone is the ISO/IEC 18004 minimum 4-module quiet zone around a QR symbol.
	DefaultQuietZone = 4

	ansiBlackOnBrightWhite = "\x1b[30;107m"
	ansiReset              = "\x1b[0m"
)

// RenderOptions configures terminal rendering of a QR Code.
type RenderOptions struct {
	// QuietZone sets the width in modules of the light border around the matrix.
	// Values <= 0 default to DefaultQuietZone (4).
	QuietZone int
	// ASCII selects two-character ASCII blocks ("##" / "  ") instead of Unicode half-blocks.
	ASCII bool
	// NoColor omits all ANSI escape sequences from the rendered output.
	NoColor bool
}

// Render formats code as a terminal-ready string using Unicode half-blocks
// (two QR rows per terminal line) or ASCII fallback modules, surrounded by a quiet zone.
func Render(code *Code, opts RenderOptions) string {
	if code == nil || code.Size <= 0 {
		return ""
	}
	quietZone := opts.QuietZone
	if quietZone <= 0 {
		quietZone = DefaultQuietZone
	}

	total := code.Size + 2*quietZone
	moduleAt := func(row, column int) bool {
		qrRow := row - quietZone
		qrColumn := column - quietZone
		if qrRow < 0 || qrColumn < 0 || qrRow >= code.Size || qrColumn >= code.Size {
			return false
		}
		return code.At(qrRow, qrColumn)
	}

	if opts.ASCII {
		return renderASCII(total, moduleAt, opts.NoColor)
	}
	return renderUnicodeHalfBlocks(total, moduleAt, opts.NoColor)
}

func renderUnicodeHalfBlocks(total int, moduleAt func(row, column int) bool, noColor bool) string {
	var builder strings.Builder
	rowCount := (total + 1) / 2
	builder.Grow(rowCount * (total*3 + 16))

	for row := 0; row < total; row += 2 {
		if !noColor {
			builder.WriteString(ansiBlackOnBrightWhite)
		}
		for column := range total {
			top := moduleAt(row, column)
			bottom := false
			if row+1 < total {
				bottom = moduleAt(row+1, column)
			}
			switch {
			case top && bottom:
				builder.WriteRune('█')
			case top && !bottom:
				builder.WriteRune('▀')
			case !top && bottom:
				builder.WriteRune('▄')
			default:
				builder.WriteByte(' ')
			}
		}
		if !noColor {
			builder.WriteString(ansiReset)
		}
		builder.WriteByte('\n')
	}
	return builder.String()
}

func renderASCII(total int, moduleAt func(row, column int) bool, noColor bool) string {
	var builder strings.Builder
	builder.Grow(total * (total*2 + 16))

	for row := range total {
		if !noColor {
			builder.WriteString(ansiBlackOnBrightWhite)
		}
		for column := range total {
			if moduleAt(row, column) {
				builder.WriteString("##")
			} else {
				builder.WriteString("  ")
			}
		}
		if !noColor {
			builder.WriteString(ansiReset)
		}
		builder.WriteByte('\n')
	}
	return builder.String()
}

// SupportsUnicode reports whether the process environment can display UTF-8 block characters.
func SupportsUnicode() bool {
	return SupportsUnicodeEnv(os.Getenv)
}

// SupportsUnicodeEnv determines UTF-8 block rendering support from environment variables
// using lookup (such as os.Getenv).
func SupportsUnicodeEnv(lookup func(string) string) bool {
	if lookup == nil {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(lookup("TERM")), "dumb") {
		return false
	}
	locale := ""
	for _, key := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if value := strings.TrimSpace(lookup(key)); value != "" {
			locale = value
			break
		}
	}
	if locale != "" {
		upper := strings.ToUpper(locale)
		return strings.Contains(upper, "UTF-8") || strings.Contains(upper, "UTF8")
	}
	return true
}

// ShouldUseColor reports whether ANSI color sequences should be emitted to out.
func ShouldUseColor(out io.Writer) bool {
	return ShouldUseColorEnv(out, os.Getenv)
}

// ShouldUseColorEnv reports whether ANSI color sequences should be emitted to out
// given environment lookup function lookup.
func ShouldUseColorEnv(out io.Writer, lookup func(string) string) bool {
	if lookup != nil {
		if lookup("NO_COLOR") != "" {
			return false
		}
		if strings.EqualFold(strings.TrimSpace(lookup("TERM")), "dumb") {
			return false
		}
	}
	return IsTerminalWriter(out)
}

// IsTerminalWriter reports whether out writes to an interactive character terminal.
func IsTerminalWriter(out io.Writer) bool {
	file, ok := out.(*os.File)
	if !ok || file == nil {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if devNullInfo, err := os.Stat(os.DevNull); err == nil && os.SameFile(info, devNullInfo) {
		return false
	}
	return true
}
