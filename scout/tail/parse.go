// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tail

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	formatPlain  = "plain"
	formatJSON   = "json"
	formatLogfmt = "logfmt"
)

// isValidFormat reports whether format is one of the supported log formats.
func isValidFormat(format string) bool {
	switch format {
	case formatPlain, formatJSON, formatLogfmt:
		return true
	default:
		return false
	}
}

// isCanonicalSeverity reports whether severity is one of Observe's canonical
// lowercase severity levels matching sdk/go/log.go.
func isCanonicalSeverity(severity string) bool {
	switch severity {
	case "trace", "debug", "info", "warn", "error", "fatal":
		return true
	default:
		return false
	}
}

// normalizeSeverity maps common structured log level spellings onto Observe's
// canonical severity vocabulary ("trace", "debug", "info", "warn", "error",
// "fatal"). Unknown values return ("", false).
func normalizeSeverity(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "trace", "trc":
		return "trace", true
	case "debug", "dbg":
		return "debug", true
	case "info", "inf", "information", "notice":
		return "info", true
	case "warn", "warning", "wrn":
		return "warn", true
	case "error", "err":
		return "error", true
	case "fatal", "ftl", "crit", "critical", "panic", "dpanic", "emerg", "emergency", "alert":
		return "fatal", true
	default:
		return "", false
	}
}

type parsedFields struct {
	severity    string
	timestamp   time.Time
	parseFailed bool
}

// parseRecord extracts severity and timestamp from body according to format,
// falling back to defaultSeverity on missing or unparseable fields. It never
// drops a record or panics on malformed input or invalid UTF-8.
func parseRecord(format, defaultSeverity, body string) parsedFields {
	switch format {
	case formatPlain, "":
		return parsedFields{severity: defaultSeverity}
	case formatJSON:
		return parseJSONRecord(defaultSeverity, body)
	case formatLogfmt:
		return parseLogfmtRecord(defaultSeverity, body)
	default:
		return parsedFields{severity: defaultSeverity, parseFailed: true}
	}
}

var (
	severityKeys  = []string{"level", "severity", "lvl"}
	timestampKeys = []string{"ts", "timestamp", "time", "@timestamp", "t"}
)

func parseJSONRecord(defaultSeverity, body string) parsedFields {
	// If body is multiline, try the full body first and fall back to the first
	// line so a structured opening line followed by continuation lines still
	// extracts severity and timestamp cleanly.
	candidate := body
	var obj map[string]any
	if err := decodeJSONObject(candidate, &obj); err != nil {
		if firstLine, _, hasNewline := strings.Cut(body, "\n"); hasNewline {
			if firstErr := decodeJSONObject(firstLine, &obj); firstErr != nil {
				return parsedFields{severity: defaultSeverity, parseFailed: true}
			}
		} else {
			return parsedFields{severity: defaultSeverity, parseFailed: true}
		}
	}

	result := parsedFields{severity: defaultSeverity}

	if rawLevel, found := lookupFieldCaseInsensitive(obj, severityKeys); found {
		levelStr, ok := rawLevel.(string)
		if !ok {
			result.parseFailed = true
		} else if normalized, valid := normalizeSeverity(levelStr); valid {
			result.severity = normalized
		} else {
			result.parseFailed = true
		}
	}

	if rawTimestamp, found := lookupFieldCaseInsensitive(obj, timestampKeys); found {
		if ts, ok := parseTimestampValue(rawTimestamp); ok {
			result.timestamp = ts
		}
	}

	return result
}

func decodeJSONObject(raw string, dst *map[string]any) error {
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.UseNumber()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if *dst == nil {
		return errNotJSONObject
	}
	// Reject any trailing JSON value or malformed trailing data after the first object.
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errNotJSONObject
	}
	return nil
}

type parseError string

func (e parseError) Error() string { return string(e) }

const errNotJSONObject = parseError("not a JSON object")

func lookupFieldCaseInsensitive(obj map[string]any, keys []string) (any, bool) {
	for _, key := range keys {
		if val, ok := obj[key]; ok {
			return val, true
		}
	}
	for _, key := range keys {
		for k, val := range obj {
			if strings.EqualFold(k, key) {
				return val, true
			}
		}
	}
	return nil, false
}

func parseLogfmtRecord(defaultSeverity, body string) parsedFields {
	firstLine, _, _ := strings.Cut(body, "\n")
	pairs, ok := parseLogfmtLine(firstLine)
	if !ok {
		return parsedFields{severity: defaultSeverity, parseFailed: true}
	}

	result := parsedFields{severity: defaultSeverity}

	if rawLevel, found := lookupStringCaseInsensitive(pairs, severityKeys); found {
		if normalized, valid := normalizeSeverity(rawLevel); valid {
			result.severity = normalized
		} else {
			result.parseFailed = true
		}
	}

	if rawTimestamp, found := lookupStringCaseInsensitive(pairs, timestampKeys); found {
		if ts, valid := parseTimestampString(rawTimestamp); valid {
			result.timestamp = ts
		}
	}

	return result
}

func lookupStringCaseInsensitive(pairs map[string]string, keys []string) (string, bool) {
	for _, key := range keys {
		if val, ok := pairs[key]; ok {
			return val, true
		}
	}
	for _, key := range keys {
		for k, val := range pairs {
			if strings.EqualFold(k, key) {
				return val, true
			}
		}
	}
	return "", false
}

// parseLogfmtLine parses a single logfmt line into key/value pairs. It returns
// ok=false if the line has malformed syntax (unterminated quotes, empty key
// before '=', or no key=value pairs at all).
func parseLogfmtLine(line string) (map[string]string, bool) {
	pairs := make(map[string]string)
	n := len(line)
	i := 0
	foundPair := false

	for i < n {
		for i < n && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}

		// Read key up to '=', space, or tab.
		keyStart := i
		for i < n && line[i] != '=' && line[i] != ' ' && line[i] != '\t' && line[i] != '"' {
			i++
		}
		key := line[keyStart:i]
		if key == "" {
			return nil, false
		}

		// Bare key without '=' (e.g. a flag token or stray prose).
		if i >= n || line[i] == ' ' || line[i] == '\t' {
			continue
		}
		if line[i] != '=' {
			return nil, false
		}
		i++ // consume '='
		foundPair = true

		if i >= n {
			pairs[key] = ""
			break
		}

		if line[i] == '"' {
			i++ // consume opening quote
			var valueBuilder strings.Builder
			closed := false
			for i < n {
				ch := line[i]
				if ch == '\\' {
					if i+1 >= n {
						return nil, false
					}
					i++
					switch line[i] {
					case '"', '\\':
						valueBuilder.WriteByte(line[i])
					case 'n':
						valueBuilder.WriteByte('\n')
					case 'r':
						valueBuilder.WriteByte('\r')
					case 't':
						valueBuilder.WriteByte('\t')
					default:
						valueBuilder.WriteByte(line[i])
					}
					i++
					continue
				}
				if ch == '"' {
					closed = true
					i++
					break
				}
				valueBuilder.WriteByte(ch)
				i++
			}
			if !closed {
				return nil, false
			}
			// Quoted value must end at whitespace or end of line.
			if i < n && line[i] != ' ' && line[i] != '\t' {
				return nil, false
			}
			pairs[key] = valueBuilder.String()
			continue
		}

		valStart := i
		for i < n && line[i] != ' ' && line[i] != '\t' {
			if line[i] == '"' {
				return nil, false
			}
			i++
		}
		pairs[key] = line[valStart:i]
	}

	if !foundPair {
		return nil, false
	}
	return pairs, true
}

func parseTimestampValue(raw any) (time.Time, bool) {
	switch value := raw.(type) {
	case string:
		return parseTimestampString(value)
	case json.Number:
		if f, err := value.Float64(); err == nil {
			return parseUnixTimestamp(f)
		}
	case float64:
		return parseUnixTimestamp(value)
	}
	return time.Time{}, false
}

func parseTimestampString(raw string) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, false
	}
	if ts, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return ts.UTC(), true
	}
	if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
		return parseUnixTimestamp(f)
	}
	return time.Time{}, false
}

func parseUnixTimestamp(value float64) (time.Time, bool) {
	if math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
		return time.Time{}, false
	}
	switch {
	case value >= 1e18:
		// Nanoseconds
		return time.Unix(0, int64(value)).UTC(), true
	case value >= 1e15:
		// Microseconds
		return time.UnixMicro(int64(value)).UTC(), true
	case value >= 1e12:
		// Milliseconds
		return time.UnixMilli(int64(value)).UTC(), true
	default:
		// Seconds (possibly fractional)
		sec, frac := math.Modf(value)
		return time.Unix(int64(sec), int64(frac*1e9)).UTC(), true
	}
}
