// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package grafana

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
)

type handler struct {
	backend            model.QueryBackend
	subscribeLogs      func() (<-chan model.LogRecord, func())
	tailOriginPatterns []string
}

// NewHandler returns an http.Handler serving Grafana-compatible Prometheus and
// Loki APIs.
//
// tailOriginPatterns lists the browser origins permitted to open the Loki live
// tail WebSocket. Empty means same-host origins only, which is what a
// server-side Grafana data source needs: it sends no Origin header at all.
func NewHandler(
	backend model.QueryBackend,
	subscribeLogs func() (<-chan model.LogRecord, func()),
	tailOriginPatterns []string,
) http.Handler {
	h := &handler{
		backend:            backend,
		subscribeLogs:      subscribeLogs,
		tailOriginPatterns: tailOriginPatterns,
	}

	mux := http.NewServeMux()

	// Prometheus Data Source API (/prom/api/v1/*)
	mux.HandleFunc("GET /prom/api/v1/query_range", h.handlePromQueryRange)
	mux.HandleFunc("POST /prom/api/v1/query_range", h.handlePromQueryRange)
	mux.HandleFunc("GET /prom/api/v1/query", h.handlePromQuery)
	mux.HandleFunc("POST /prom/api/v1/query", h.handlePromQuery)
	mux.HandleFunc("GET /prom/api/v1/labels", h.handlePromLabels)
	mux.HandleFunc("POST /prom/api/v1/labels", h.handlePromLabels)
	mux.HandleFunc("GET /prom/api/v1/label/{name}/values", h.handlePromLabelValues)
	mux.HandleFunc("POST /prom/api/v1/label/{name}/values", h.handlePromLabelValues)
	mux.HandleFunc("GET /prom/api/v1/series", h.handlePromSeries)
	mux.HandleFunc("POST /prom/api/v1/series", h.handlePromSeries)

	// Loki Data Source API (/loki/api/v1/*)
	mux.HandleFunc("GET /loki/api/v1/query_range", h.handleLokiQueryRange)
	mux.HandleFunc("GET /loki/api/v1/labels", h.handleLokiLabels)
	mux.HandleFunc("GET /loki/api/v1/label/{name}/values", h.handleLokiLabelValues)
	mux.HandleFunc("GET /loki/api/v1/series", h.handleLokiSeries)
	mux.HandleFunc("GET /loki/api/v1/index/volume_range", h.handleLokiVolumeRange)
	mux.HandleFunc("GET /loki/api/v1/tail", h.handleLokiTail)

	return mux
}

type matchOp string

const (
	matchEq    matchOp = "="
	matchNeq   matchOp = "!="
	matchRe    matchOp = "=~"
	matchNotRe matchOp = "!~"
)

type labelMatcher struct {
	name  string
	op    matchOp
	value string
	re    *regexp.Regexp
}

func newLabelMatcher(name string, op matchOp, value string) (labelMatcher, error) {
	matcher := labelMatcher{
		name:  name,
		op:    op,
		value: value,
	}
	if op == matchRe || op == matchNotRe {
		compiled, err := regexp.Compile("^(?:" + value + ")$")
		if err != nil {
			return labelMatcher{}, fmt.Errorf("invalid regex %q for label %q: %w", value, name, err)
		}
		matcher.re = compiled
	}
	return matcher, nil
}

func (m labelMatcher) matches(actual string) bool {
	switch m.op {
	case matchEq:
		return actual == m.value
	case matchNeq:
		return actual != m.value
	case matchRe:
		return m.re != nil && m.re.MatchString(actual)
	case matchNotRe:
		return m.re != nil && !m.re.MatchString(actual)
	default:
		return false
	}
}

func matchesAllLabels(labels map[string]string, matchers []labelMatcher) bool {
	for _, matcher := range matchers {
		if !matcher.matches(labels[matcher.name]) {
			return false
		}
	}
	return true
}

func matchesNonNameLabels(labels map[string]string, matchers []labelMatcher) bool {
	for _, matcher := range matchers {
		if matcher.name == "__name__" {
			continue
		}
		if !matcher.matches(labels[matcher.name]) {
			return false
		}
	}
	return true
}

func toPromMetricName(observeName string) string {
	var b strings.Builder
	b.Grow(len(observeName))
	for index := range len(observeName) {
		ch := observeName[index]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == ':' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func canonicalLabelKey(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := slices.Sorted(maps.Keys(labels))
	var b strings.Builder
	for index, key := range keys {
		if index > 0 {
			b.WriteByte('\x00')
		}
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(labels[key])
	}
	return b.String()
}

func parsePromTime(raw string, fallback time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return ts.UTC(), nil
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC(), nil
	}
	secFloat, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(secFloat) || math.IsInf(secFloat, 0) {
		return time.Time{}, fmt.Errorf("invalid timestamp %q", raw)
	}
	sec, frac := math.Modf(secFloat)
	return time.Unix(int64(sec), int64(math.Round(frac*1e9))).UTC(), nil
}

func parseLokiTime(raw string, fallback time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return ts.UTC(), nil
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC(), nil
	}
	if intVal, err := strconv.ParseInt(raw, 10, 64); err == nil {
		abs := intVal
		if abs < 0 {
			abs = -abs
		}
		switch {
		case abs >= 1_000_000_000_000_000_000:
			return time.Unix(0, intVal).UTC(), nil
		case abs >= 1_000_000_000_000_000:
			return time.UnixMicro(intVal).UTC(), nil
		case abs >= 1_000_000_000_000:
			return time.UnixMilli(intVal).UTC(), nil
		default:
			return time.Unix(intVal, 0).UTC(), nil
		}
	}
	return parsePromTime(raw, fallback)
}

func parsePromDuration(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, fmt.Errorf("empty duration")
	}
	if secFloat, err := strconv.ParseFloat(raw, 64); err == nil {
		if secFloat <= 0 || math.IsNaN(secFloat) || math.IsInf(secFloat, 0) {
			return 0, fmt.Errorf("duration must be positive: %q", raw)
		}
		return time.Duration(math.Round(secFloat * float64(time.Second))), nil
	}
	if d, err := time.ParseDuration(raw); err == nil {
		if d <= 0 {
			return 0, fmt.Errorf("duration must be positive: %q", raw)
		}
		return d, nil
	}

	// Support Prometheus day/week/year suffixes (e.g. 1d, 2w, 1y) and compound forms.
	var total time.Duration
	index := 0
	for index < len(raw) {
		numStart := index
		for index < len(raw) && ((raw[index] >= '0' && raw[index] <= '9') || raw[index] == '.') {
			index++
		}
		if index == numStart {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		val, err := strconv.ParseFloat(raw[numStart:index], 64)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", raw, err)
		}
		unitStart := index
		for index < len(raw) && raw[index] >= 'a' && raw[index] <= 'z' {
			index++
		}
		unit := raw[unitStart:index]
		var mult time.Duration
		switch unit {
		case "ms":
			mult = time.Millisecond
		case "s":
			mult = time.Second
		case "m":
			mult = time.Minute
		case "h":
			mult = time.Hour
		case "d":
			mult = 24 * time.Hour
		case "w":
			mult = 7 * 24 * time.Hour
		case "y":
			mult = 365 * 24 * time.Hour
		default:
			return 0, fmt.Errorf("unknown duration unit %q in %q", unit, raw)
		}
		total += time.Duration(math.Round(val * float64(mult)))
	}
	if total <= 0 {
		return 0, fmt.Errorf("duration must be positive: %q", raw)
	}
	return total, nil
}

func formatPromSampleValue(val float64) string {
	switch {
	case math.IsNaN(val):
		return "NaN"
	case math.IsInf(val, 1):
		return "+Inf"
	case math.IsInf(val, -1):
		return "-Inf"
	default:
		return strconv.FormatFloat(val, 'g', -1, 64)
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writePromSuccess(w http.ResponseWriter, data any) {
	writePromSuccessWithWarnings(w, data, nil)
}

func writePromSuccessWithWarnings(w http.ResponseWriter, data any, warnings []string) {
	payload := map[string]any{
		"status": "success",
		"data":   data,
	}
	if len(warnings) > 0 {
		payload["warnings"] = warnings
	}
	writeJSON(w, http.StatusOK, payload)
}

func writePromError(w http.ResponseWriter, status int, errorType, message string) {
	writeJSON(w, status, map[string]any{
		"status":    "error",
		"errorType": errorType,
		"error":     message,
	})
}

// writePromBackendError answers a query backend failure. A query refused for
// exceeding its work budget is a client error, not an internal one: the request
// asked for more than the server will do and the message names the limit to
// change. Reporting it as a 5xx would tell Grafana to retry a request that can
// never succeed.
func writePromBackendError(w http.ResponseWriter, err error) {
	if errors.Is(err, model.ErrQueryBudgetExceeded) || errors.Is(err, model.ErrResolutionUnavailable) {
		writePromError(w, http.StatusBadRequest, "bad_data", err.Error())
		return
	}
	writePromError(w, http.StatusInternalServerError, "execution", err.Error())
}
