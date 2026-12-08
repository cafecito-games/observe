// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package grafana

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/cafecito-games/observe/server/internal/model"
)

type lineFilterOp string

const (
	lineContains    lineFilterOp = "|="
	lineNotContains lineFilterOp = "!="
	lineRegex       lineFilterOp = "|~"
	lineNotRegex    lineFilterOp = "!~"
)

type lineFilter struct {
	op    lineFilterOp
	value string
	re    *regexp.Regexp
}

func newLineFilter(op lineFilterOp, value string) (lineFilter, error) {
	f := lineFilter{op: op, value: value}
	if op == lineRegex || op == lineNotRegex {
		re, err := regexp.Compile(value)
		if err != nil {
			return lineFilter{}, fmt.Errorf("invalid line filter regex %q: %w", value, err)
		}
		f.re = re
	}
	return f, nil
}

func (f lineFilter) matches(line string) bool {
	switch f.op {
	case lineContains:
		return strings.Contains(line, f.value)
	case lineNotContains:
		return !strings.Contains(line, f.value)
	case lineRegex:
		return f.re != nil && f.re.MatchString(line)
	case lineNotRegex:
		return f.re != nil && !f.re.MatchString(line)
	default:
		return false
	}
}

type logPipeline struct {
	matchers []labelMatcher
	filters  []lineFilter
}

type logQLQuery struct {
	isMetric bool
	metricOp string // "count_over_time" | "rate"
	window   time.Duration
	aggOp    string // optional outer aggregation: sum, avg, min, max, count
	grouping []string
	without  bool
	pipeline logPipeline
}

func parseLogQL(input string) (*logQLQuery, error) {
	p := &logQLParser{input: strings.TrimSpace(input)}
	if p.input == "" {
		return nil, fmt.Errorf("empty LogQL query")
	}

	q, err := p.parseRoot()
	if err != nil {
		return nil, err
	}
	p.skipSpaces()
	if !p.eof() {
		return nil, fmt.Errorf("unexpected trailing input %q at position %d", p.input[p.pos:], p.pos)
	}
	return q, nil
}

type logQLParser struct {
	input string
	pos   int
}

func (p *logQLParser) eof() bool {
	return p.pos >= len(p.input)
}

func (p *logQLParser) skipSpaces() {
	for p.pos < len(p.input) && unicode.IsSpace(rune(p.input[p.pos])) {
		p.pos++
	}
}

func (p *logQLParser) peek() byte {
	if p.pos >= len(p.input) {
		return 0
	}
	return p.input[p.pos]
}

func (p *logQLParser) parseRoot() (*logQLQuery, error) {
	p.skipSpaces()
	if p.peek() == '{' {
		pipe, err := p.parsePipeline()
		if err != nil {
			return nil, err
		}
		return &logQLQuery{pipeline: pipe}, nil
	}

	ident := p.readIdent()
	lower := strings.ToLower(ident)
	switch lower {
	case "count_over_time", "rate":
		return p.parseRangeMetric(lower)
	case "sum", "avg", "min", "max", "count":
		return p.parseOuterAgg(lower)
	default:
		return nil, fmt.Errorf("unexpected LogQL expression starting with %q", ident)
	}
}

func (p *logQLParser) parseOuterAgg(aggOp string) (*logQLQuery, error) {
	p.skipSpaces()
	var grouping []string
	var without bool
	var hasClause bool

	if p.peekKeyword("by") || p.peekKeyword("without") {
		var err error
		grouping, without, err = p.parseGroupingClause()
		if err != nil {
			return nil, err
		}
		hasClause = true
		p.skipSpaces()
	}

	if p.peek() != '(' {
		return nil, fmt.Errorf("expected '(' after %s at position %d", aggOp, p.pos)
	}
	p.pos++
	p.skipSpaces()

	innerIdent := strings.ToLower(p.readIdent())
	if innerIdent != "count_over_time" && innerIdent != "rate" {
		return nil, fmt.Errorf("expected count_over_time or rate inside %s(), got %q", aggOp, innerIdent)
	}
	q, err := p.parseRangeMetric(innerIdent)
	if err != nil {
		return nil, err
	}

	p.skipSpaces()
	if p.peek() != ')' {
		return nil, fmt.Errorf("expected ')' closing %s() at position %d", aggOp, p.pos)
	}
	p.pos++
	p.skipSpaces()

	if !hasClause && (p.peekKeyword("by") || p.peekKeyword("without")) {
		grouping, without, err = p.parseGroupingClause()
		if err != nil {
			return nil, err
		}
	}

	q.aggOp = aggOp
	q.grouping = grouping
	q.without = without
	return q, nil
}

func (p *logQLParser) parseRangeMetric(metricOp string) (*logQLQuery, error) {
	p.skipSpaces()
	if p.peek() != '(' {
		return nil, fmt.Errorf("expected '(' after %s at position %d", metricOp, p.pos)
	}
	p.pos++
	p.skipSpaces()

	pipe, err := p.parsePipeline()
	if err != nil {
		return nil, err
	}

	p.skipSpaces()
	if p.peek() != '[' {
		return nil, fmt.Errorf("expected range duration '[...]' in %s() at position %d", metricOp, p.pos)
	}
	p.pos++
	durStart := p.pos
	for !p.eof() && p.input[p.pos] != ']' {
		p.pos++
	}
	if p.eof() {
		return nil, fmt.Errorf("unterminated range duration in %s()", metricOp)
	}
	durStr := strings.TrimSpace(p.input[durStart:p.pos])
	p.pos++ // consume ']'

	window, err := parsePromDuration(durStr)
	if err != nil {
		return nil, fmt.Errorf("invalid %s window %q: %w", metricOp, durStr, err)
	}

	p.skipSpaces()
	if p.peek() != ')' {
		return nil, fmt.Errorf("expected ')' closing %s() at position %d", metricOp, p.pos)
	}
	p.pos++

	return &logQLQuery{
		isMetric: true,
		metricOp: metricOp,
		window:   window,
		pipeline: pipe,
	}, nil
}

func (p *logQLParser) parsePipeline() (logPipeline, error) {
	p.skipSpaces()
	if p.peek() != '{' {
		return logPipeline{}, fmt.Errorf("expected '{' starting stream selector at position %d", p.pos)
	}
	p.pos++

	var matchers []labelMatcher
	for {
		p.skipSpaces()
		if p.eof() {
			return logPipeline{}, fmt.Errorf("unterminated stream selector")
		}
		if p.peek() == '}' {
			p.pos++
			break
		}
		label := p.readIdent()
		if label == "" {
			return logPipeline{}, fmt.Errorf("expected label name in stream selector at position %d", p.pos)
		}
		p.skipSpaces()
		op, err := p.readMatchOp()
		if err != nil {
			return logPipeline{}, err
		}
		p.skipSpaces()
		val, err := p.readString()
		if err != nil {
			return logPipeline{}, err
		}
		m, err := newLabelMatcher(label, op, val)
		if err != nil {
			return logPipeline{}, err
		}
		matchers = append(matchers, m)

		p.skipSpaces()
		if p.peek() == ',' {
			p.pos++
			continue
		}
		if p.peek() == '}' {
			p.pos++
			break
		}
		return logPipeline{}, fmt.Errorf("expected ',' or '}' in stream selector at position %d", p.pos)
	}

	var filters []lineFilter
	for {
		p.skipSpaces()
		if p.pos+2 > len(p.input) {
			break
		}
		two := p.input[p.pos : p.pos+2]
		var op lineFilterOp
		switch two {
		case "|=":
			op = lineContains
		case "!=":
			op = lineNotContains
		case "|~":
			op = lineRegex
		case "!~":
			op = lineNotRegex
		default:
			return logPipeline{matchers: matchers, filters: filters}, nil
		}
		p.pos += 2
		p.skipSpaces()
		val, err := p.readString()
		if err != nil {
			return logPipeline{}, err
		}
		lf, err := newLineFilter(op, val)
		if err != nil {
			return logPipeline{}, err
		}
		filters = append(filters, lf)
	}
	return logPipeline{matchers: matchers, filters: filters}, nil
}

func (p *logQLParser) peekKeyword(kw string) bool {
	p.skipSpaces()
	if len(p.input)-p.pos < len(kw) {
		return false
	}
	if !strings.EqualFold(p.input[p.pos:p.pos+len(kw)], kw) {
		return false
	}
	end := p.pos + len(kw)
	if end < len(p.input) && isPromIdentPart(p.input[end]) {
		return false
	}
	return true
}

func (p *logQLParser) parseGroupingClause() ([]string, bool, error) {
	clause := strings.ToLower(p.readIdent())
	without := clause == "without"
	p.skipSpaces()
	if p.peek() != '(' {
		return nil, false, fmt.Errorf("expected '(' after %s at position %d", clause, p.pos)
	}
	p.pos++
	var labels []string
	for {
		p.skipSpaces()
		if p.eof() {
			return nil, false, fmt.Errorf("unterminated %s() clause", clause)
		}
		if p.peek() == ')' {
			p.pos++
			break
		}
		label := p.readIdent()
		if label == "" {
			return nil, false, fmt.Errorf("expected label name in %s() at position %d", clause, p.pos)
		}
		labels = append(labels, label)
		p.skipSpaces()
		if p.peek() == ',' {
			p.pos++
			continue
		}
		if p.peek() == ')' {
			p.pos++
			break
		}
		return nil, false, fmt.Errorf("expected ',' or ')' in %s() at position %d", clause, p.pos)
	}
	return labels, without, nil
}

func (p *logQLParser) readIdent() string {
	start := p.pos
	for p.pos < len(p.input) {
		ch := p.input[p.pos]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
			p.pos++
		} else {
			break
		}
	}
	return p.input[start:p.pos]
}

func (p *logQLParser) readMatchOp() (matchOp, error) {
	if p.pos+2 <= len(p.input) {
		switch p.input[p.pos : p.pos+2] {
		case "=~":
			p.pos += 2
			return matchRe, nil
		case "!=":
			p.pos += 2
			return matchNeq, nil
		case "!~":
			p.pos += 2
			return matchNotRe, nil
		}
	}
	if !p.eof() && p.input[p.pos] == '=' {
		p.pos++
		return matchEq, nil
	}
	return "", fmt.Errorf("expected label matcher operator at position %d", p.pos)
}

func (p *logQLParser) readString() (string, error) {
	if p.eof() {
		return "", fmt.Errorf("expected string literal at position %d", p.pos)
	}
	quote := p.input[p.pos]
	if quote != '"' && quote != '`' {
		return "", fmt.Errorf("expected string literal starting with '\"' or '`' at position %d", p.pos)
	}
	start := p.pos
	p.pos++
	var sb strings.Builder
	for !p.eof() {
		ch := p.input[p.pos]
		if quote == '"' && ch == '\\' && p.pos+1 < len(p.input) {
			p.pos++
			switch p.input[p.pos] {
			case 'n':
				sb.WriteByte('\n')
			case 't':
				sb.WriteByte('\t')
			case 'r':
				sb.WriteByte('\r')
			case '\\':
				sb.WriteByte('\\')
			case '"':
				sb.WriteByte('"')
			default:
				sb.WriteByte('\\')
				sb.WriteByte(p.input[p.pos])
			}
			p.pos++
			continue
		}
		if ch == quote {
			p.pos++
			return sb.String(), nil
		}
		sb.WriteByte(ch)
		p.pos++
	}
	return "", fmt.Errorf("unterminated string literal at position %d", start)
}

func logRecordLabels(rec model.LogRecord) map[string]string {
	labels := make(map[string]string, 6)
	if rec.ProjectID != "" {
		labels["project"] = rec.ProjectID
	}
	if rec.Service != "" {
		labels["service"] = rec.Service
	}
	if rec.ServerID != "" {
		labels["server_id"] = rec.ServerID
	}
	if rec.Level != "" {
		labels["level"] = rec.Level
	}
	if rec.Environment != "" {
		labels["environment"] = rec.Environment
	}
	if rec.Release != "" {
		labels["release"] = rec.Release
	}
	return labels
}

func logLabelValue(rec model.LogRecord, name string) string {
	switch name {
	case "project":
		return rec.ProjectID
	case "service":
		return rec.Service
	case "server_id":
		return rec.ServerID
	case "level":
		return rec.Level
	case "environment":
		return rec.Environment
	case "release":
		return rec.Release
	case "trace_id":
		return rec.TraceID
	case "span_id":
		return rec.SpanID
	default:
		if rec.Attributes != nil {
			if val, ok := rec.Attributes[name]; ok && val != nil {
				return fmt.Sprint(val)
			}
		}
		return ""
	}
}

func (pipe logPipeline) matches(rec model.LogRecord) bool {
	for _, m := range pipe.matchers {
		if !m.matches(logLabelValue(rec, m.name)) {
			return false
		}
	}
	for _, f := range pipe.filters {
		if !f.matches(rec.Body) {
			return false
		}
	}
	return true
}

func (pipe logPipeline) toLogQuery(from, to time.Time, limit int) model.LogQuery {
	query := model.LogQuery{
		From:  from,
		To:    to,
		Limit: limit,
	}
	attrs := make(map[string]string)
	for _, m := range pipe.matchers {
		switch m.name {
		case "project":
			if m.op == matchEq {
				query.Project = m.value
			}
		case "service":
			if m.op == matchEq {
				query.Service = m.value
			}
		case "server_id":
			if m.op == matchEq {
				query.ServerID = m.value
			}
		case "environment":
			if m.op == matchEq {
				query.Environment = m.value
			}
		case "release":
			if m.op == matchEq {
				query.Release = m.value
			}
		case "trace_id":
			if m.op == matchEq {
				query.TraceID = m.value
			}
		case "level":
			switch m.op {
			case matchEq:
				query.Levels = []string{m.value}
			case matchRe:
				if literals, ok := extractPipeLiterals(m.value); ok {
					query.Levels = literals
				}
			}
		default:
			if m.op == matchEq {
				attrs[m.name] = m.value
			}
		}
	}
	if len(attrs) > 0 {
		query.Attributes = attrs
	}
	return query
}

func extractPipeLiterals(pattern string) ([]string, bool) {
	if pattern == "" {
		return nil, false
	}
	parts := strings.Split(pattern, "|")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			return nil, false
		}
		for index := range len(part) {
			ch := part[index]
			isLiteralChar := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-'
			if !isLiteralChar {
				return nil, false
			}
		}
		out = append(out, part)
	}
	return out, len(out) > 0
}

func projectLokiMetricLabels(labels map[string]string, grouping []string, without bool) map[string]string {
	if len(grouping) == 0 && !without {
		return map[string]string{}
	}
	if without {
		out := maps.Clone(labels)
		for _, k := range grouping {
			delete(out, k)
		}
		return out
	}
	out := make(map[string]string, len(grouping))
	for _, k := range grouping {
		if v, ok := labels[k]; ok {
			out[k] = v
		}
	}
	return out
}

func sortLokiMetricSeries(series []promMatrixSeries) {
	slices.SortFunc(series, func(a, b promMatrixSeries) int {
		return strings.Compare(canonicalLabelKey(a.Metric), canonicalLabelKey(b.Metric))
	})
}
