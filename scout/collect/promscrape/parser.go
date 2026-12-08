// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package promscrape fetches Prometheus text exposition format 0.0.4 endpoints,
// filters them against a mandatory allowlist, and publishes the surviving
// series to a collect.Sink.
package promscrape

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Sentinel errors returned by Parse and Collector.
var (
	ErrEmptyBody         = errors.New("promscrape: empty response body")
	ErrTruncatedBody     = errors.New("promscrape: truncated response body")
	ErrUnparseableBody   = errors.New("promscrape: response body is unparseable")
	ErrOversizedBody     = errors.New("promscrape: response body exceeds size cap")
	ErrContentType       = errors.New("promscrape: unsupported content type")
	ErrHTTPStatus        = errors.New("promscrape: unexpected HTTP status")
	ErrSampleCapExceeded = errors.New("promscrape: filtered sample count exceeds per-target cap")
)

// MetricType represents the Prometheus exposition type declared by # TYPE.
type MetricType string

const (
	// TypeUntyped is the default type when # TYPE is untyped or absent.
	TypeUntyped MetricType = "untyped"
	// TypeGauge represents a Prometheus gauge metric.
	TypeGauge MetricType = "gauge"
	// TypeCounter represents a Prometheus monotonic counter metric.
	TypeCounter MetricType = "counter"
	// TypeHistogram represents a Prometheus histogram family.
	TypeHistogram MetricType = "histogram"
	// TypeSummary represents a Prometheus summary family.
	TypeSummary MetricType = "summary"
)

// Label is a single parsed Prometheus label key/value pair.
type Label struct {
	Name  string
	Value string
}

// RawSample is a single parsed sample line from a Prometheus text body.
type RawSample struct {
	Name         string
	Labels       []Label
	Value        float64
	HasTimestamp bool
	TimestampMs  int64
}

// ParseResult holds all parsed metric types, samples, and malformed line counts
// from a single Prometheus text exposition body.
type ParseResult struct {
	Types          map[string]MetricType
	Samples        []RawSample
	MalformedLines int
}

// Parse parses a Prometheus text exposition format 0.0.4 payload using only the
// Go standard library.
//
// Individual malformed lines terminated by a newline are skipped and counted in
// ParseResult.MalformedLines while valid lines in the same body are preserved.
// An unterminated final line that fails to parse is rejected with
// ErrTruncatedBody, an empty body returns ErrEmptyBody, and a body with zero
// valid samples and at least one malformed line returns ErrUnparseableBody.
func Parse(body []byte) (ParseResult, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return ParseResult{}, ErrEmptyBody
	}

	result := ParseResult{
		Types: make(map[string]MetricType),
	}

	hasTrailingNewline := body[len(body)-1] == '\n'
	rawLines := bytes.Split(body, []byte{'\n'})
	if hasTrailingNewline {
		// Drop the trailing empty slice produced after the final '\n'.
		rawLines = rawLines[:len(rawLines)-1]
	}

	lastIdx := len(rawLines) - 1
	for i, rawLine := range rawLines {
		line := string(rawLine)
		line = strings.TrimSuffix(line, "\r")
		trimmed := trimSpaceASCII(line)
		if trimmed == "" {
			continue
		}

		isUnterminatedLast := i == lastIdx && !hasTrailingNewline

		if trimmed[0] == '#' {
			if err := parseCommentLine(trimmed, result.Types); err != nil {
				if isUnterminatedLast {
					return ParseResult{}, fmt.Errorf("%w: line %d: %v", ErrTruncatedBody, i+1, err)
				}
				result.MalformedLines++
			}
			continue
		}

		sample, err := parseSampleLine(trimmed)
		if err != nil {
			if isUnterminatedLast {
				return ParseResult{}, fmt.Errorf("%w: line %d: %v", ErrTruncatedBody, i+1, err)
			}
			result.MalformedLines++
			continue
		}
		result.Samples = append(result.Samples, sample)
	}

	if len(result.Samples) == 0 && result.MalformedLines > 0 {
		return ParseResult{}, fmt.Errorf("%w: %d malformed line(s) and 0 valid samples", ErrUnparseableBody, result.MalformedLines)
	}

	return result, nil
}

func parseCommentLine(line string, types map[string]MetricType) error {
	rest := trimLeftSpaceASCII(line[1:])
	if rest == "" {
		return nil
	}

	keyword, afterKeyword, hasSpace := splitFirstToken(rest)
	switch keyword {
	case "HELP":
		if !hasSpace {
			return errors.New("HELP missing metric name")
		}
		metricName, _, _ := splitFirstToken(afterKeyword)
		if !isValidMetricName(metricName) {
			return fmt.Errorf("HELP invalid metric name %q", metricName)
		}
		return nil
	case "TYPE":
		if !hasSpace {
			return errors.New("TYPE missing metric name and type")
		}
		metricName, afterName, hasType := splitFirstToken(afterKeyword)
		if !isValidMetricName(metricName) {
			return fmt.Errorf("TYPE invalid metric name %q", metricName)
		}
		if !hasType {
			return fmt.Errorf("TYPE %q missing metric type", metricName)
		}
		typeToken, trailing, _ := splitFirstToken(afterName)
		if trailing != "" {
			return fmt.Errorf("TYPE %q has unexpected trailing tokens", metricName)
		}
		metricType, ok := parseMetricType(typeToken)
		if !ok {
			return fmt.Errorf("TYPE %q has unknown metric type %q", metricName, typeToken)
		}
		types[metricName] = metricType
		return nil
	default:
		// Ordinary comment line.
		return nil
	}
}

func parseMetricType(raw string) (MetricType, bool) {
	switch MetricType(raw) {
	case TypeCounter, TypeGauge, TypeHistogram, TypeSummary, TypeUntyped:
		return MetricType(raw), true
	default:
		return "", false
	}
}

func parseSampleLine(line string) (RawSample, error) {
	idx := 0
	n := len(line)

	// Parse metric name: [a-zA-Z_:][a-zA-Z0-9_:]*
	if idx >= n || !isMetricNameStart(line[idx]) {
		return RawSample{}, errors.New("invalid metric name start")
	}
	nameStart := idx
	idx++
	for idx < n && isMetricNameChar(line[idx]) {
		idx++
	}
	metricName := line[nameStart:idx]

	var labels []Label
	// Skip optional spaces/tabs before '{'.
	wsBeforeBrace := skipSpaceASCII(line, idx)
	if wsBeforeBrace < n && line[wsBeforeBrace] == '{' {
		var err error
		labels, idx, err = parseLabels(line, wsBeforeBrace)
		if err != nil {
			return RawSample{}, err
		}
	}

	// Prometheus 0.0.4 requires whitespace between metric/labels and value.
	nextIdx := skipSpaceASCII(line, idx)
	if nextIdx == idx || nextIdx >= n {
		return RawSample{}, errors.New("missing sample value")
	}
	idx = nextIdx

	// Parse value token.
	valStart := idx
	for idx < n && !isSpaceASCII(line[idx]) {
		idx++
	}
	valToken := line[valStart:idx]
	value, err := parseSampleValue(valToken)
	if err != nil {
		return RawSample{}, err
	}

	sample := RawSample{
		Name:   metricName,
		Labels: labels,
		Value:  value,
	}

	// Optional trailing timestamp.
	idx = skipSpaceASCII(line, idx)
	if idx < n {
		tsStart := idx
		for idx < n && !isSpaceASCII(line[idx]) {
			idx++
		}
		tsToken := line[tsStart:idx]
		ts, err := strconv.ParseInt(tsToken, 10, 64)
		if err != nil {
			return RawSample{}, fmt.Errorf("invalid timestamp %q: %w", tsToken, err)
		}
		idx = skipSpaceASCII(line, idx)
		if idx < n {
			return RawSample{}, errors.New("unexpected trailing tokens after timestamp")
		}
		sample.HasTimestamp = true
		sample.TimestampMs = ts
	}

	return sample, nil
}

func parseLabels(line string, start int) ([]Label, int, error) {
	n := len(line)
	idx := start + 1 // skip '{'
	var labels []Label
	var seen map[string]struct{}

	for {
		idx = skipSpaceASCII(line, idx)
		if idx >= n {
			return nil, 0, errors.New("unterminated label set")
		}
		if line[idx] == '}' {
			return labels, idx + 1, nil
		}

		// Parse label name: [a-zA-Z_][a-zA-Z0-9_]*
		if !isLabelNameStart(line[idx]) {
			return nil, 0, errors.New("invalid label name")
		}
		keyStart := idx
		idx++
		for idx < n && isLabelNameChar(line[idx]) {
			idx++
		}
		key := line[keyStart:idx]

		idx = skipSpaceASCII(line, idx)
		if idx >= n || line[idx] != '=' {
			return nil, 0, fmt.Errorf("expected '=' after label %q", key)
		}
		idx++

		idx = skipSpaceASCII(line, idx)
		if idx >= n || line[idx] != '"' {
			return nil, 0, fmt.Errorf("expected quoted value for label %q", key)
		}
		idx++ // skip opening '"'

		var valueBuilder strings.Builder
		closed := false
		for idx < n {
			ch := line[idx]
			if ch == '"' {
				idx++
				closed = true
				break
			}
			if ch == '\\' {
				idx++
				if idx >= n {
					return nil, 0, fmt.Errorf("unterminated escape in label %q", key)
				}
				switch line[idx] {
				case '\\':
					valueBuilder.WriteByte('\\')
				case '"':
					valueBuilder.WriteByte('"')
				case 'n':
					valueBuilder.WriteByte('\n')
				default:
					return nil, 0, fmt.Errorf("invalid escape sequence \\%c in label %q", line[idx], key)
				}
				idx++
				continue
			}
			valueBuilder.WriteByte(ch)
			idx++
		}
		if !closed {
			return nil, 0, fmt.Errorf("unterminated quoted value for label %q", key)
		}

		if seen == nil {
			seen = make(map[string]struct{}, 4)
		}
		if _, dup := seen[key]; dup {
			return nil, 0, fmt.Errorf("duplicate label %q in sample", key)
		}
		seen[key] = struct{}{}

		labels = append(labels, Label{
			Name:  key,
			Value: valueBuilder.String(),
		})

		idx = skipSpaceASCII(line, idx)
		if idx >= n {
			return nil, 0, errors.New("unterminated label set")
		}
		if line[idx] == ',' {
			idx++
			continue
		}
		if line[idx] == '}' {
			return labels, idx + 1, nil
		}
		return nil, 0, fmt.Errorf("expected ',' or '}' after label %q", key)
	}
}

func parseSampleValue(token string) (float64, error) {
	if token == "" {
		return 0, errors.New("empty sample value")
	}
	// Reject Go-specific float literal extensions (underscores, hex floats).
	if strings.ContainsRune(token, '_') || strings.ContainsAny(token, "xXpP") {
		return 0, fmt.Errorf("invalid sample value %q", token)
	}
	val, err := strconv.ParseFloat(token, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid sample value %q: %w", token, err)
	}
	return val, nil
}

func isValidMetricName(name string) bool {
	if name == "" || !isMetricNameStart(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isMetricNameChar(name[i]) {
			return false
		}
	}
	return true
}

func isMetricNameStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == ':'
}

func isMetricNameChar(b byte) bool {
	return isMetricNameStart(b) || (b >= '0' && b <= '9')
}

func isLabelNameStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isLabelNameChar(b byte) bool {
	return isLabelNameStart(b) || (b >= '0' && b <= '9')
}

func isSpaceASCII(b byte) bool {
	return b == ' ' || b == '\t'
}

func skipSpaceASCII(s string, idx int) int {
	for idx < len(s) && isSpaceASCII(s[idx]) {
		idx++
	}
	return idx
}

func trimLeftSpaceASCII(s string) string {
	return s[skipSpaceASCII(s, 0):]
}

func trimSpaceASCII(s string) string {
	start := skipSpaceASCII(s, 0)
	end := len(s)
	for end > start && isSpaceASCII(s[end-1]) {
		end--
	}
	return s[start:end]
}

func splitFirstToken(s string) (token, rest string, hasRest bool) {
	s = trimLeftSpaceASCII(s)
	if s == "" {
		return "", "", false
	}
	idx := 0
	for idx < len(s) && !isSpaceASCII(s[idx]) {
		idx++
	}
	token = s[:idx]
	rest = trimLeftSpaceASCII(s[idx:])
	return token, rest, rest != ""
}
