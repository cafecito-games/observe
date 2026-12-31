// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package grafana

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/cafecito-games/observe/server/internal/model"
)

type promTokenKind int

const (
	tokEOF promTokenKind = iota
	tokIdent
	tokNumber
	tokString
	tokDuration
	tokLBrace
	tokRBrace
	tokLParen
	tokRParen
	tokLBracket
	tokRBracket
	tokComma
	tokEq
	tokNeq
	tokRe
	tokNotRe
	tokPlus
	tokMinus
	tokMul
	tokDiv
)

type promToken struct {
	kind promTokenKind
	text string
	pos  int
}

func tokenizePromQL(input string) ([]promToken, error) {
	var tokens []promToken
	index := 0
	for index < len(input) {
		ch := input[index]
		if unicode.IsSpace(rune(ch)) {
			index++
			continue
		}
		start := index
		switch ch {
		case '{':
			tokens = append(tokens, promToken{kind: tokLBrace, text: "{", pos: start})
			index++
		case '}':
			tokens = append(tokens, promToken{kind: tokRBrace, text: "}", pos: start})
			index++
		case '(':
			tokens = append(tokens, promToken{kind: tokLParen, text: "(", pos: start})
			index++
		case ')':
			tokens = append(tokens, promToken{kind: tokRParen, text: ")", pos: start})
			index++
		case '[':
			tokens = append(tokens, promToken{kind: tokLBracket, text: "[", pos: start})
			index++
			durStart := index
			for index < len(input) && input[index] != ']' {
				index++
			}
			if index >= len(input) {
				return nil, fmt.Errorf("unterminated range selector at position %d", start)
			}
			tokens = append(tokens, promToken{kind: tokDuration, text: strings.TrimSpace(input[durStart:index]), pos: durStart})
			tokens = append(tokens, promToken{kind: tokRBracket, text: "]", pos: index})
			index++
		case ']':
			tokens = append(tokens, promToken{kind: tokRBracket, text: "]", pos: start})
			index++
		case ',':
			tokens = append(tokens, promToken{kind: tokComma, text: ",", pos: start})
			index++
		case '+':
			tokens = append(tokens, promToken{kind: tokPlus, text: "+", pos: start})
			index++
		case '-':
			tokens = append(tokens, promToken{kind: tokMinus, text: "-", pos: start})
			index++
		case '*':
			tokens = append(tokens, promToken{kind: tokMul, text: "*", pos: start})
			index++
		case '/':
			tokens = append(tokens, promToken{kind: tokDiv, text: "/", pos: start})
			index++
		case '=':
			if index+1 < len(input) && input[index+1] == '~' {
				tokens = append(tokens, promToken{kind: tokRe, text: "=~", pos: start})
				index += 2
			} else {
				tokens = append(tokens, promToken{kind: tokEq, text: "=", pos: start})
				index++
			}
		case '!':
			if index+1 < len(input) && input[index+1] == '=' {
				tokens = append(tokens, promToken{kind: tokNeq, text: "!=", pos: start})
				index += 2
			} else if index+1 < len(input) && input[index+1] == '~' {
				tokens = append(tokens, promToken{kind: tokNotRe, text: "!~", pos: start})
				index += 2
			} else {
				return nil, fmt.Errorf("unexpected '!' at position %d", start)
			}
		case '"', '\'', '`':
			quote := ch
			index++
			var sb strings.Builder
			closed := false
			for index < len(input) {
				c := input[index]
				if quote != '`' && c == '\\' && index+1 < len(input) {
					index++
					switch input[index] {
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
					case '\'':
						sb.WriteByte('\'')
					default:
						sb.WriteByte('\\')
						sb.WriteByte(input[index])
					}
					index++
					continue
				}
				if c == quote {
					index++
					closed = true
					break
				}
				sb.WriteByte(c)
				index++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string literal at position %d", start)
			}
			tokens = append(tokens, promToken{kind: tokString, text: sb.String(), pos: start})
		default:
			if (ch >= '0' && ch <= '9') || (ch == '.' && index+1 < len(input) && input[index+1] >= '0' && input[index+1] <= '9') {
				for index < len(input) && ((input[index] >= '0' && input[index] <= '9') || input[index] == '.') {
					index++
				}
				if index < len(input) && (input[index] == 'e' || input[index] == 'E') {
					index++
					if index < len(input) && (input[index] == '+' || input[index] == '-') {
						index++
					}
					for index < len(input) && input[index] >= '0' && input[index] <= '9' {
						index++
					}
				}
				tokens = append(tokens, promToken{kind: tokNumber, text: input[start:index], pos: start})
			} else if isPromIdentStart(ch) {
				for index < len(input) && isPromIdentPart(input[index]) {
					index++
				}
				tokens = append(tokens, promToken{kind: tokIdent, text: input[start:index], pos: start})
			} else {
				return nil, fmt.Errorf("unexpected character %q at position %d", ch, start)
			}
		}
	}
	tokens = append(tokens, promToken{kind: tokEOF, pos: len(input)})
	return tokens, nil
}

func isPromIdentStart(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch == ':'
}

func isPromIdentPart(ch byte) bool {
	return isPromIdentStart(ch) || (ch >= '0' && ch <= '9') || ch == '.'
}

type promExpr interface {
	promExprNode()
}

type promNumberExpr struct {
	value float64
}

func (promNumberExpr) promExprNode() {}

type promSelectorExpr struct {
	metric   string
	matchers []labelMatcher
	window   time.Duration
}

func (promSelectorExpr) promExprNode() {}

type promUnaryExpr struct {
	op   string
	expr promExpr
}

func (promUnaryExpr) promExprNode() {}

type promBinaryExpr struct {
	op    string
	left  promExpr
	right promExpr
}

func (promBinaryExpr) promExprNode() {}

type promAggExpr struct {
	op       string // sum, avg, min, max, count, topk
	param    promExpr
	expr     promExpr
	grouping []string
	without  bool
}

func (promAggExpr) promExprNode() {}

type promCallExpr struct {
	name string
	args []promExpr
}

func (promCallExpr) promExprNode() {}

type promParser struct {
	tokens []promToken
	pos    int
}

func parsePromQL(input string) (promExpr, error) {
	tokens, err := tokenizePromQL(input)
	if err != nil {
		return nil, err
	}
	p := &promParser{tokens: tokens}
	expr, err := p.parseAdd()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokEOF {
		return nil, fmt.Errorf("unexpected token %q at position %d", p.peek().text, p.peek().pos)
	}
	return expr, nil
}

func parsePromSelector(input string) (*promSelectorExpr, error) {
	expr, err := parsePromQL(input)
	if err != nil {
		return nil, err
	}
	sel, ok := expr.(*promSelectorExpr)
	if !ok {
		return nil, fmt.Errorf("expected series selector, got %q", input)
	}
	return sel, nil
}

func (p *promParser) peek() promToken {
	if p.pos >= len(p.tokens) {
		return promToken{kind: tokEOF}
	}
	return p.tokens[p.pos]
}

func (p *promParser) next() promToken {
	tok := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return tok
}

func (p *promParser) parseAdd() (promExpr, error) {
	left, err := p.parseMul()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokPlus || p.peek().kind == tokMinus {
		op := p.next().text
		right, err := p.parseMul()
		if err != nil {
			return nil, err
		}
		left = &promBinaryExpr{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *promParser) parseMul() (promExpr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokMul || p.peek().kind == tokDiv {
		op := p.next().text
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = &promBinaryExpr{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *promParser) parseUnary() (promExpr, error) {
	if p.peek().kind == tokPlus || p.peek().kind == tokMinus {
		op := p.next().text
		expr, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &promUnaryExpr{op: op, expr: expr}, nil
	}
	return p.parsePrimary()
}

func (p *promParser) parsePrimary() (promExpr, error) {
	tok := p.peek()
	switch tok.kind {
	case tokNumber:
		p.next()
		val, err := strconv.ParseFloat(tok.text, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid number %q: %w", tok.text, err)
		}
		return &promNumberExpr{value: val}, nil

	case tokLParen:
		p.next()
		inner, err := p.parseAdd()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokRParen {
			return nil, fmt.Errorf("expected ')' at position %d", p.peek().pos)
		}
		p.next()
		return inner, nil

	case tokLBrace:
		return p.parseSelector("")

	case tokIdent:
		lower := strings.ToLower(tok.text)
		if isAggOp(lower) && p.looksLikeAggOrCall() {
			return p.parseAgg()
		}
		p.next()
		if p.peek().kind == tokLParen {
			return p.parseFuncCall(lower)
		}
		return p.parseSelector(tok.text)

	default:
		return nil, fmt.Errorf("unexpected token %q at position %d", tok.text, tok.pos)
	}
}

func isAggOp(op string) bool {
	switch op {
	case "sum", "avg", "min", "max", "count", "topk":
		return true
	default:
		return false
	}
}

func (p *promParser) looksLikeAggOrCall() bool {
	if p.pos+1 >= len(p.tokens) {
		return false
	}
	next := p.tokens[p.pos+1]
	if next.kind == tokLParen {
		return true
	}
	if next.kind == tokIdent {
		lower := strings.ToLower(next.text)
		return lower == "by" || lower == "without"
	}
	return false
}

func (p *promParser) parseAgg() (promExpr, error) {
	op := strings.ToLower(p.next().text)
	var grouping []string
	var without bool
	var hasClause bool

	if p.peek().kind == tokIdent && (strings.EqualFold(p.peek().text, "by") || strings.EqualFold(p.peek().text, "without")) {
		var err error
		grouping, without, err = p.parseGroupingClause()
		if err != nil {
			return nil, err
		}
		hasClause = true
	}

	if p.peek().kind != tokLParen {
		return nil, fmt.Errorf("expected '(' after %s at position %d", op, p.peek().pos)
	}
	p.next()

	var param promExpr
	if op == "topk" {
		var err error
		param, err = p.parseAdd()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokComma {
			return nil, fmt.Errorf("topk requires two arguments (k, expr) at position %d", p.peek().pos)
		}
		p.next()
	}

	expr, err := p.parseAdd()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokRParen {
		return nil, fmt.Errorf("expected ')' closing %s at position %d", op, p.peek().pos)
	}
	p.next()

	if !hasClause && p.peek().kind == tokIdent && (strings.EqualFold(p.peek().text, "by") || strings.EqualFold(p.peek().text, "without")) {
		grouping, without, err = p.parseGroupingClause()
		if err != nil {
			return nil, err
		}
	}

	return &promAggExpr{
		op:       op,
		param:    param,
		expr:     expr,
		grouping: grouping,
		without:  without,
	}, nil
}

func (p *promParser) parseGroupingClause() ([]string, bool, error) {
	clause := strings.ToLower(p.next().text)
	without := clause == "without"
	if p.peek().kind != tokLParen {
		return nil, false, fmt.Errorf("expected '(' after %s at position %d", clause, p.peek().pos)
	}
	p.next()
	var labels []string
	for p.peek().kind != tokRParen && p.peek().kind != tokEOF {
		tok := p.next()
		if tok.kind != tokIdent {
			return nil, false, fmt.Errorf("expected label name in %s(), got %q", clause, tok.text)
		}
		labels = append(labels, tok.text)
		if p.peek().kind == tokComma {
			p.next()
		}
	}
	if p.peek().kind != tokRParen {
		return nil, false, fmt.Errorf("expected ')' closing %s() at position %d", clause, p.peek().pos)
	}
	p.next()
	return labels, without, nil
}

func (p *promParser) parseFuncCall(name string) (promExpr, error) {
	p.next() // consume '('
	var args []promExpr
	for p.peek().kind != tokRParen && p.peek().kind != tokEOF {
		arg, err := p.parseAdd()
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
		if p.peek().kind == tokComma {
			p.next()
		} else {
			break
		}
	}
	if p.peek().kind != tokRParen {
		return nil, fmt.Errorf("expected ')' closing %s() at position %d", name, p.peek().pos)
	}
	p.next()
	return &promCallExpr{name: name, args: args}, nil
}

func (p *promParser) parseSelector(metricName string) (*promSelectorExpr, error) {
	sel := &promSelectorExpr{metric: metricName}
	if p.peek().kind == tokLBrace {
		p.next()
		for p.peek().kind != tokRBrace && p.peek().kind != tokEOF {
			nameTok := p.next()
			if nameTok.kind != tokIdent {
				return nil, fmt.Errorf("expected label name, got %q", nameTok.text)
			}
			opTok := p.next()
			var op matchOp
			switch opTok.kind {
			case tokEq:
				op = matchEq
			case tokNeq:
				op = matchNeq
			case tokRe:
				op = matchRe
			case tokNotRe:
				op = matchNotRe
			default:
				return nil, fmt.Errorf("expected matcher operator for %q, got %q", nameTok.text, opTok.text)
			}
			valTok := p.next()
			if valTok.kind != tokString {
				return nil, fmt.Errorf("expected string value for label %q, got %q", nameTok.text, valTok.text)
			}
			matcher, err := newLabelMatcher(nameTok.text, op, valTok.text)
			if err != nil {
				return nil, err
			}
			sel.matchers = append(sel.matchers, matcher)
			if p.peek().kind == tokComma {
				p.next()
			}
		}
		if p.peek().kind != tokRBrace {
			return nil, fmt.Errorf("expected '}' closing selector at position %d", p.peek().pos)
		}
		p.next()
	}
	if p.peek().kind == tokLBracket {
		p.next()
		durTok := p.next()
		if durTok.kind != tokDuration {
			return nil, fmt.Errorf("expected range duration at position %d", durTok.pos)
		}
		dur, err := parsePromDuration(durTok.text)
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokRBracket {
			return nil, fmt.Errorf("expected ']' after range duration at position %d", p.peek().pos)
		}
		p.next()
		sel.window = dur
	}
	return sel, nil
}

type promSample struct {
	ts  int64 // Unix milliseconds for exact timestamp alignment
	val float64
}

type promSeries struct {
	labels  map[string]string
	samples []promSample
}

type promEvalResult struct {
	isScalar bool
	scalar   float64
	series   []promSeries
}

type promEvalContext struct {
	backend    model.QueryBackend
	start      time.Time
	end        time.Time
	step       time.Duration
	isInstant  bool
	catalog    []model.MetricNameInfo
	catalogOK  bool
	warnings   []string
	warningSet map[string]struct{}
}

func (c *promEvalContext) addWarning(msg string) {
	if msg == "" {
		return
	}
	if c.warningSet == nil {
		c.warningSet = make(map[string]struct{})
	}
	if _, seen := c.warningSet[msg]; seen {
		return
	}
	c.warningSet[msg] = struct{}{}
	c.warnings = append(c.warnings, msg)
}

func (c *promEvalContext) loadCatalog(ctx context.Context) ([]model.MetricNameInfo, error) {
	if c.catalogOK {
		return c.catalog, nil
	}
	infos, err := c.backend.ListMetricNames(ctx, "")
	if err != nil {
		return nil, err
	}
	c.catalog = infos
	c.catalogOK = true
	return c.catalog, nil
}

func (c *promEvalContext) eval(ctx context.Context, expr promExpr, neededGroupBy []string) (promEvalResult, error) {
	switch node := expr.(type) {
	case *promNumberExpr:
		return promEvalResult{isScalar: true, scalar: node.value}, nil

	case *promUnaryExpr:
		inner, err := c.eval(ctx, node.expr, neededGroupBy)
		if err != nil {
			return promEvalResult{}, err
		}
		if node.op == "+" {
			return inner, nil
		}
		if inner.isScalar {
			return promEvalResult{isScalar: true, scalar: -inner.scalar}, nil
		}
		out := make([]promSeries, len(inner.series))
		for i, s := range inner.series {
			labels := maps.Clone(s.labels)
			delete(labels, "__name__")
			samples := make([]promSample, len(s.samples))
			for j, pt := range s.samples {
				samples[j] = promSample{ts: pt.ts, val: -pt.val}
			}
			out[i] = promSeries{labels: labels, samples: samples}
		}
		return promEvalResult{series: out}, nil

	case *promBinaryExpr:
		left, err := c.eval(ctx, node.left, neededGroupBy)
		if err != nil {
			return promEvalResult{}, err
		}
		right, err := c.eval(ctx, node.right, neededGroupBy)
		if err != nil {
			return promEvalResult{}, err
		}
		return evalPromBinary(node.op, left, right)

	case *promSelectorExpr:
		return c.evalSelector(ctx, node, "", 0, neededGroupBy)

	case *promCallExpr:
		return c.evalCall(ctx, node, neededGroupBy)

	case *promAggExpr:
		return c.evalAgg(ctx, node)

	default:
		return promEvalResult{}, fmt.Errorf("unsupported PromQL expression %T", expr)
	}
}

func (c *promEvalContext) evalCall(ctx context.Context, call *promCallExpr, neededGroupBy []string) (promEvalResult, error) {
	switch call.name {
	case "rate":
		if len(call.args) != 1 {
			return promEvalResult{}, fmt.Errorf("rate() expects 1 argument, got %d", len(call.args))
		}
		sel, ok := call.args[0].(*promSelectorExpr)
		if !ok {
			return promEvalResult{}, fmt.Errorf("rate() argument must be a range vector selector")
		}
		return c.evalSelector(ctx, sel, "rate", sel.window, neededGroupBy)

	case "increase":
		if len(call.args) != 1 {
			return promEvalResult{}, fmt.Errorf("increase() expects 1 argument, got %d", len(call.args))
		}
		sel, ok := call.args[0].(*promSelectorExpr)
		if !ok {
			return promEvalResult{}, fmt.Errorf("increase() argument must be a range vector selector")
		}
		return c.evalSelector(ctx, sel, "increase", sel.window, neededGroupBy)

	case "quantile_over_time":
		if len(call.args) != 2 {
			return promEvalResult{}, fmt.Errorf("quantile_over_time() expects 2 arguments, got %d", len(call.args))
		}
		qRes, err := c.eval(ctx, call.args[0], nil)
		if err != nil {
			return promEvalResult{}, err
		}
		if !qRes.isScalar {
			return promEvalResult{}, fmt.Errorf("quantile_over_time() first argument must be a scalar")
		}
		sel, ok := call.args[1].(*promSelectorExpr)
		if !ok {
			return promEvalResult{}, fmt.Errorf("quantile_over_time() second argument must be a range vector selector")
		}
		agg := quantileToAgg(qRes.scalar)
		return c.evalSelector(ctx, sel, agg, sel.window, neededGroupBy)

	case "avg_over_time", "sum_over_time", "min_over_time", "max_over_time", "count_over_time":
		if len(call.args) != 1 {
			return promEvalResult{}, fmt.Errorf("%s() expects 1 argument, got %d", call.name, len(call.args))
		}
		sel, ok := call.args[0].(*promSelectorExpr)
		if !ok {
			return promEvalResult{}, fmt.Errorf("%s() argument must be a range vector selector", call.name)
		}
		agg := strings.TrimSuffix(call.name, "_over_time")
		return c.evalSelector(ctx, sel, agg, sel.window, neededGroupBy)

	default:
		return promEvalResult{}, fmt.Errorf("unsupported PromQL function %q", call.name)
	}
}

func quantileToAgg(q float64) string {
	switch {
	case q <= 0.55:
		return "p50"
	case q <= 0.92:
		return "p90"
	case q <= 0.97:
		return "p95"
	default:
		return "p99"
	}
}

func splitSyntheticQuantile(metricName string) (baseName, agg string) {
	for _, suffix := range []string{":p50", ":p90", ":p95", ":p99"} {
		if trimmed, ok := strings.CutSuffix(metricName, suffix); ok {
			return trimmed, suffix[1:]
		}
	}
	return metricName, ""
}

func (c *promEvalContext) evalSelector(
	ctx context.Context,
	sel *promSelectorExpr,
	explicitAgg string,
	rangeWindow time.Duration,
	neededGroupBy []string,
) (promEvalResult, error) {
	rawMetric := sel.metric
	var project string
	where := make(map[string]string)
	var nameMatcher *labelMatcher
	matcherKeys := make(map[string]struct{})

	for _, m := range sel.matchers {
		switch m.name {
		case "__name__":
			if m.op == matchEq && rawMetric == "" {
				rawMetric = m.value
			} else {
				matcherCopy := m
				nameMatcher = &matcherCopy
			}
		case "project":
			if m.op == matchEq {
				project = m.value
			}
		default:
			matcherKeys[m.name] = struct{}{}
			if m.op == matchEq {
				where[m.name] = m.value
			}
		}
	}

	baseMetric, suffixAgg := splitSyntheticQuantile(rawMetric)
	if explicitAgg == "" && suffixAgg != "" {
		explicitAgg = suffixAgg
	}

	catalog, err := c.loadCatalog(ctx)
	if err != nil {
		return promEvalResult{}, fmt.Errorf("list metric names: %w", err)
	}

	targets := resolveMetricTargets(catalog, project, baseMetric, nameMatcher)
	if len(targets) == 0 && baseMetric != "" {
		targets = []metricTarget{{observeName: baseMetric, project: project}}
	}

	from := c.start
	to := c.end
	step := c.step
	if c.isInstant {
		lookback := rangeWindow
		if lookback <= 0 {
			lookback = 5 * time.Minute
		}
		from = c.end.Add(-lookback)
		to = c.end
		step = lookback
	} else if step <= 0 {
		step = time.Minute
	}

	requestedAggs := metricQueryAggs(explicitAgg)
	var outSeries []promSeries

	for _, target := range targets {
		groupBySet := make(map[string]struct{})
		for _, k := range target.attrKeys {
			groupBySet[k] = struct{}{}
		}
		for k := range matcherKeys {
			groupBySet[k] = struct{}{}
		}
		for _, k := range neededGroupBy {
			if k != "__name__" && k != "project" {
				groupBySet[k] = struct{}{}
			}
		}
		groupBy := slices.Sorted(maps.Keys(groupBySet))

		queryProject := project
		if queryProject == "" {
			queryProject = target.project
		}

		queryStep := step
		res, err := c.backend.QueryMetrics(ctx, model.MetricQuery{
			Project:      queryProject,
			Name:         target.observeName,
			From:         from,
			To:           to,
			Step:         queryStep,
			Aggregations: requestedAggs,
			Where:        maps.Clone(where),
			GroupBy:      groupBy,
		})
		if err != nil && !c.isInstant {
			var resErr *model.ResolutionUnavailableError
			if errors.As(err, &resErr) && resErr.MinStep > 0 {
				promotedStep := promotePromStep(queryStep, resErr.MinStep)
				res, err = c.backend.QueryMetrics(ctx, model.MetricQuery{
					Project:      queryProject,
					Name:         target.observeName,
					From:         from,
					To:           to,
					Step:         promotedStep,
					Aggregations: requestedAggs,
					Where:        maps.Clone(where),
					GroupBy:      groupBy,
				})
				if err == nil {
					c.addWarning(formatPromStepPromotionWarning(queryStep, promotedStep, from, resErr))
					queryStep = promotedStep
				}
			}
		}
		if err != nil {
			return promEvalResult{}, fmt.Errorf("query metric %q: %w", target.observeName, err)
		}
		if res == nil {
			continue
		}

		promName := toPromMetricName(target.observeName)
		if suffixAgg != "" {
			promName += ":" + suffixAgg
		}

		for _, s := range res.Series {
			labels := make(map[string]string, len(s.Labels)+2)
			maps.Copy(labels, s.Labels)
			if queryProject != "" {
				if _, has := labels["project"]; !has {
					labels["project"] = queryProject
				}
			}
			labels["__name__"] = promName

			if !matchesNonNameLabels(labels, sel.matchers) {
				continue
			}

			samples := extractPromSamples(s, explicitAgg, rangeWindow, queryStep, c.isInstant)
			if len(samples) == 0 {
				continue
			}

			if explicitAgg == "rate" || explicitAgg == "increase" || explicitAgg != "" && suffixAgg == "" {
				delete(labels, "__name__")
			}

			outSeries = append(outSeries, promSeries{
				labels:  labels,
				samples: samples,
			})
		}
	}

	sortPromSeries(outSeries)
	return promEvalResult{series: outSeries}, nil
}

type metricTarget struct {
	observeName string
	project     string
	attrKeys    []string
}

func resolveMetricTargets(catalog []model.MetricNameInfo, project, baseMetric string, nameMatcher *labelMatcher) []metricTarget {
	var targets []metricTarget
	seen := make(map[string]struct{})
	for _, info := range catalog {
		if project != "" && info.ProjectID != project {
			continue
		}
		promName := toPromMetricName(info.Name)
		if baseMetric != "" {
			if info.Name != baseMetric && promName != baseMetric {
				continue
			}
		} else if nameMatcher != nil {
			if !nameMatcher.matches(promName) && !nameMatcher.matches(info.Name) {
				continue
			}
		} else {
			continue
		}
		key := info.ProjectID + "\x00" + info.Name
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		attrKeys := slices.Sorted(maps.Keys(info.Attributes))
		targets = append(targets, metricTarget{
			observeName: info.Name,
			project:     info.ProjectID,
			attrKeys:    attrKeys,
		})
	}
	return targets
}

func metricQueryAggs(explicitAgg string) []string {
	switch explicitAgg {
	case "rate":
		return []string{"rate", "sum"}
	case "increase":
		return []string{"sum", "rate"}
	case "":
		return []string{"avg", "last", "sum"}
	default:
		return []string{explicitAgg}
	}
}

func extractPromSamples(
	series model.MetricSeriesResult,
	explicitAgg string,
	rangeWindow time.Duration,
	step time.Duration,
	isInstant bool,
) []promSample {
	stepSec := step.Seconds()
	if stepSec <= 0 {
		stepSec = 60
	}
	windowSec := rangeWindow.Seconds()
	if windowSec <= 0 {
		windowSec = stepSec
	}

	samples := make([]promSample, 0, len(series.Points))
	for _, pt := range series.Points {
		val, ok := pickPointValue(pt.Values, series.Type, explicitAgg, stepSec, windowSec)
		if !ok {
			continue
		}
		samples = append(samples, promSample{
			ts:  pt.Timestamp.UTC().UnixMilli(),
			val: val,
		})
	}
	slices.SortFunc(samples, func(a, b promSample) int {
		if a.ts < b.ts {
			return -1
		}
		if a.ts > b.ts {
			return 1
		}
		return 0
	})
	if isInstant && len(samples) > 1 {
		samples = samples[len(samples)-1:]
	}
	return samples
}

func pickPointValue(values map[string]float64, metricType model.MetricType, explicitAgg string, stepSec, windowSec float64) (float64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	switch explicitAgg {
	case "rate":
		if v, ok := values["rate"]; ok {
			return v, true
		}
		if v, ok := values["sum"]; ok {
			return v / stepSec, true
		}
		return 0, false
	case "increase":
		if v, ok := values["sum"]; ok {
			return v, true
		}
		if v, ok := values["rate"]; ok {
			return v * windowSec, true
		}
		return 0, false
	case "":
		var order []string
		switch metricType {
		case model.MetricTypeCounter:
			order = []string{"sum", "avg", "last", "count"}
		case model.MetricTypeGauge:
			order = []string{"last", "avg", "sum", "count"}
		default:
			order = []string{"avg", "last", "sum", "count"}
		}
		for _, key := range order {
			if v, ok := values[key]; ok {
				return v, true
			}
		}
		for _, key := range slices.Sorted(maps.Keys(values)) {
			return values[key], true
		}
		return 0, false
	default:
		v, ok := values[explicitAgg]
		return v, ok
	}
}

func (c *promEvalContext) evalAgg(ctx context.Context, agg *promAggExpr) (promEvalResult, error) {
	needed := agg.grouping
	inner, err := c.eval(ctx, agg.expr, needed)
	if err != nil {
		return promEvalResult{}, err
	}
	if inner.isScalar {
		return promEvalResult{}, fmt.Errorf("%s() requires a vector expression", agg.op)
	}

	if agg.op == "topk" {
		kRes, err := c.eval(ctx, agg.param, nil)
		if err != nil {
			return promEvalResult{}, err
		}
		if !kRes.isScalar {
			return promEvalResult{}, fmt.Errorf("topk() k must be a scalar")
		}
		k := int(math.Floor(kRes.scalar))
		return evalTopK(k, inner.series), nil
	}

	type groupBucket struct {
		labels map[string]string
		byTS   map[int64][]float64
	}
	groups := make(map[string]*groupBucket)

	for _, s := range inner.series {
		groupLabels := projectGroupLabels(s.labels, agg.grouping, agg.without)
		key := canonicalLabelKey(groupLabels)
		bucket, ok := groups[key]
		if !ok {
			bucket = &groupBucket{
				labels: groupLabels,
				byTS:   make(map[int64][]float64),
			}
			groups[key] = bucket
		}
		for _, pt := range s.samples {
			bucket.byTS[pt.ts] = append(bucket.byTS[pt.ts], pt.val)
		}
	}

	out := make([]promSeries, 0, len(groups))
	for _, bucket := range groups {
		timestamps := slices.Sorted(maps.Keys(bucket.byTS))
		samples := make([]promSample, 0, len(timestamps))
		for _, ts := range timestamps {
			vals := bucket.byTS[ts]
			samples = append(samples, promSample{
				ts:  ts,
				val: reduceValues(agg.op, vals),
			})
		}
		out = append(out, promSeries{
			labels:  bucket.labels,
			samples: samples,
		})
	}

	sortPromSeries(out)
	return promEvalResult{series: out}, nil
}

func projectGroupLabels(labels map[string]string, grouping []string, without bool) map[string]string {
	out := make(map[string]string)
	if without {
		for k, v := range labels {
			if k == "__name__" || slices.Contains(grouping, k) {
				continue
			}
			out[k] = v
		}
		return out
	}
	for _, k := range grouping {
		if v, ok := labels[k]; ok {
			out[k] = v
		}
	}
	return out
}

func reduceValues(op string, vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	switch op {
	case "sum":
		var sum float64
		for _, v := range vals {
			sum += v
		}
		return sum
	case "avg":
		var sum float64
		for _, v := range vals {
			sum += v
		}
		return sum / float64(len(vals))
	case "min":
		return slices.Min(vals)
	case "max":
		return slices.Max(vals)
	case "count":
		return float64(len(vals))
	default:
		return 0
	}
}

func evalTopK(k int, series []promSeries) promEvalResult {
	if k <= 0 || len(series) == 0 {
		return promEvalResult{}
	}

	type entry struct {
		seriesIdx int
		val       float64
	}
	byTS := make(map[int64][]entry)
	for i, s := range series {
		for _, pt := range s.samples {
			byTS[pt.ts] = append(byTS[pt.ts], entry{seriesIdx: i, val: pt.val})
		}
	}

	selected := make(map[int][]promSample)
	for _, ts := range slices.Sorted(maps.Keys(byTS)) {
		entries := byTS[ts]
		slices.SortFunc(entries, func(a, b entry) int {
			if a.val > b.val {
				return -1
			}
			if a.val < b.val {
				return 1
			}
			return a.seriesIdx - b.seriesIdx
		})
		limit := min(k, len(entries))
		for i := range limit {
			e := entries[i]
			selected[e.seriesIdx] = append(selected[e.seriesIdx], promSample{ts: ts, val: e.val})
		}
	}

	out := make([]promSeries, 0, len(selected))
	for idx, samples := range selected {
		out = append(out, promSeries{
			labels:  maps.Clone(series[idx].labels),
			samples: samples,
		})
	}
	slices.SortFunc(out, func(a, b promSeries) int {
		av := a.samples[len(a.samples)-1].val
		bv := b.samples[len(b.samples)-1].val
		if av > bv {
			return -1
		}
		if av < bv {
			return 1
		}
		return strings.Compare(canonicalLabelKey(a.labels), canonicalLabelKey(b.labels))
	})
	return promEvalResult{series: out}
}

func evalPromBinary(op string, left, right promEvalResult) (promEvalResult, error) {
	if left.isScalar && right.isScalar {
		return promEvalResult{
			isScalar: true,
			scalar:   applyArith(op, left.scalar, right.scalar),
		}, nil
	}
	if !left.isScalar && right.isScalar {
		out := make([]promSeries, len(left.series))
		for i, s := range left.series {
			labels := maps.Clone(s.labels)
			delete(labels, "__name__")
			samples := make([]promSample, len(s.samples))
			for j, pt := range s.samples {
				samples[j] = promSample{ts: pt.ts, val: applyArith(op, pt.val, right.scalar)}
			}
			out[i] = promSeries{labels: labels, samples: samples}
		}
		return promEvalResult{series: out}, nil
	}
	if left.isScalar && !right.isScalar {
		out := make([]promSeries, len(right.series))
		for i, s := range right.series {
			labels := maps.Clone(s.labels)
			delete(labels, "__name__")
			samples := make([]promSample, len(s.samples))
			for j, pt := range s.samples {
				samples[j] = promSample{ts: pt.ts, val: applyArith(op, left.scalar, pt.val)}
			}
			out[i] = promSeries{labels: labels, samples: samples}
		}
		return promEvalResult{series: out}, nil
	}

	// Vector op Vector: match by identical label sets excluding __name__,
	// with broadcast fallback when one side is a single unlabeled series (e.g. a / sum(b)).
	rightByKey := make(map[string]promSeries, len(right.series))
	for _, rs := range right.series {
		rightByKey[canonicalLabelsWithoutName(rs.labels)] = rs
	}
	broadcastRight := len(right.series) == 1 && canonicalLabelsWithoutName(right.series[0].labels) == ""
	broadcastLeft := len(left.series) == 1 && canonicalLabelsWithoutName(left.series[0].labels) == ""

	var out []promSeries
	if broadcastLeft && !broadcastRight {
		ls := left.series[0]
		for _, rs := range right.series {
			samples := alignAndApply(op, ls.samples, rs.samples)
			if len(samples) == 0 {
				continue
			}
			labels := maps.Clone(rs.labels)
			delete(labels, "__name__")
			out = append(out, promSeries{labels: labels, samples: samples})
		}
		sortPromSeries(out)
		return promEvalResult{series: out}, nil
	}

	for _, ls := range left.series {
		key := canonicalLabelsWithoutName(ls.labels)
		rs, ok := rightByKey[key]
		if !ok && broadcastRight {
			rs = right.series[0]
			ok = true
		}
		if !ok {
			continue
		}
		samples := alignAndApply(op, ls.samples, rs.samples)
		if len(samples) == 0 {
			continue
		}
		labels := maps.Clone(ls.labels)
		delete(labels, "__name__")
		out = append(out, promSeries{labels: labels, samples: samples})
	}
	sortPromSeries(out)
	return promEvalResult{series: out}, nil
}

func alignAndApply(op string, left, right []promSample) []promSample {
	rightMap := make(map[int64]float64, len(right))
	for _, pt := range right {
		rightMap[pt.ts] = pt.val
	}
	var out []promSample
	for _, pt := range left {
		if rv, ok := rightMap[pt.ts]; ok {
			out = append(out, promSample{ts: pt.ts, val: applyArith(op, pt.val, rv)})
		}
	}
	// If instant query with single sample per side whose timestamps differ slightly, pair them.
	if len(out) == 0 && len(left) == 1 && len(right) == 1 {
		ts := max(left[0].ts, right[0].ts)
		out = append(out, promSample{ts: ts, val: applyArith(op, left[0].val, right[0].val)})
	}
	return out
}

func applyArith(op string, a, b float64) float64 {
	switch op {
	case "+":
		return a + b
	case "-":
		return a - b
	case "*":
		return a * b
	case "/":
		if b == 0 {
			return math.NaN()
		}
		return a / b
	default:
		return math.NaN()
	}
}

func canonicalLabelsWithoutName(labels map[string]string) string {
	filtered := make(map[string]string, len(labels))
	for k, v := range labels {
		if k == "__name__" {
			continue
		}
		filtered[k] = v
	}
	return canonicalLabelKey(filtered)
}

func sortPromSeries(series []promSeries) {
	slices.SortFunc(series, func(a, b promSeries) int {
		return strings.Compare(canonicalLabelKey(a.labels), canonicalLabelKey(b.labels))
	})
}

func promotePromStep(requested, minStep time.Duration) time.Duration {
	if minStep <= 0 {
		return requested
	}
	if requested <= minStep {
		return minStep
	}
	rem := requested % minStep
	if rem == 0 {
		return requested
	}
	return requested + (minStep - rem)
}

func formatPromStepPromotionWarning(
	origStep, promotedStep time.Duration,
	fallbackFrom time.Time,
	resErr *model.ResolutionUnavailableError,
) string {
	resName := ""
	retainedBefore := fallbackFrom
	if resErr != nil {
		resName = resErr.ServingResolution
		if !resErr.RetainedBefore.IsZero() {
			retainedBefore = resErr.RetainedBefore
		}
	}
	if resName == "" {
		resName = formatCompactPromDuration(promotedStep)
	}
	return fmt.Sprintf(
		"step promoted from %s to %s: only %s resolution is retained before %s",
		formatCompactPromDuration(origStep),
		formatCompactPromDuration(promotedStep),
		resName,
		retainedBefore.UTC().Format(time.RFC3339),
	)
}

func formatCompactPromDuration(d time.Duration) string {
	if d <= 0 {
		return d.String()
	}
	switch {
	case d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d%time.Second == 0:
		return fmt.Sprintf("%ds", d/time.Second)
	default:
		return d.String()
	}
}
