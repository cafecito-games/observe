// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package grafana

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	defaultLokiRange      = time.Hour
	defaultLokiMetaRange  = 6 * time.Hour
	defaultLokiLimit      = 100
	maxLokiLimit          = 5000
	defaultLokiStep       = time.Minute
	lokiScanPageSize      = 1000
	maxLokiScanPages      = 50
	lokiTailWriteDeadline = 10 * time.Second

	// lokiTailReadLimit bounds inbound WebSocket messages on a live tail. The
	// Loki tail protocol is server-to-client: a client sends only close and
	// ping control frames, which are far below this bound.
	lokiTailReadLimit = 4 << 10
)

var lokiCoreLabels = []string{
	"environment",
	"level",
	"project",
	"release",
	"server_id",
	"service",
}

type lokiStream struct {
	Stream map[string]string `json:"stream"`
	Values [][2]string       `json:"values"`
}

func (h *handler) handleLokiQueryRange(w http.ResponseWriter, r *http.Request) {
	qValues := r.URL.Query()
	rawQuery := strings.TrimSpace(qValues.Get("query"))
	if rawQuery == "" {
		writePromError(w, http.StatusBadRequest, "bad_data", "missing required parameter 'query'")
		return
	}

	parsed, err := parseLogQL(rawQuery)
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("parse LogQL: %v", err))
		return
	}

	now := time.Now().UTC()
	end, err := parseLokiTime(qValues.Get("end"), now)
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'end': %v", err))
		return
	}
	start, err := parseLokiTime(qValues.Get("start"), end.Add(-defaultLokiRange))
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'start': %v", err))
		return
	}
	if end.Before(start) {
		writePromError(w, http.StatusBadRequest, "bad_data", "'end' timestamp must not be before 'start'")
		return
	}

	limit := defaultLokiLimit
	if rawLimit := strings.TrimSpace(qValues.Get("limit")); rawLimit != "" {
		v, convErr := strconv.Atoi(rawLimit)
		if convErr != nil || v <= 0 {
			writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'limit': %q", rawLimit))
			return
		}
		limit = min(v, maxLokiLimit)
	}

	direction := strings.ToLower(strings.TrimSpace(qValues.Get("direction")))
	if direction == "" {
		direction = "backward"
	}
	if direction != "backward" && direction != "forward" {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'direction': %q", direction))
		return
	}

	if parsed.isMetric {
		step := defaultLokiStep
		if rawStep := strings.TrimSpace(qValues.Get("step")); rawStep != "" {
			step, err = parsePromDuration(rawStep)
			if err != nil {
				writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'step': %v", err))
				return
			}
		}
		h.serveLokiMetricQuery(w, r, parsed, start, end, step)
		return
	}

	logs, err := h.fetchMatchingLogs(r.Context(), parsed.pipeline, start, end, limit, direction)
	if err != nil {
		writePromBackendError(w, err)
		return
	}

	streams := groupLogsIntoStreams(logs, direction)
	writePromSuccess(w, map[string]any{
		"resultType": "streams",
		"result":     streams,
	})
}

func (h *handler) serveLokiMetricQuery(
	w http.ResponseWriter,
	r *http.Request,
	parsed *logQLQuery,
	start, end time.Time,
	step time.Duration,
) {
	scanFrom := start.Add(-parsed.window)
	logs, err := h.fetchMatchingLogs(r.Context(), parsed.pipeline, scanFrom, end, maxLokiLimit*10, "forward")
	if err != nil {
		writePromBackendError(w, err)
		return
	}

	// Group raw log timestamps by stream labels.
	type streamTimestamps struct {
		labels map[string]string
		tsList []time.Time
	}
	byStream := make(map[string]*streamTimestamps)
	for _, rec := range logs {
		labels := logRecordLabels(rec)
		key := canonicalLabelKey(labels)
		entry, ok := byStream[key]
		if !ok {
			entry = &streamTimestamps{labels: labels}
			byStream[key] = entry
		}
		entry.tsList = append(entry.tsList, rec.Timestamp.UTC())
	}

	// Build step timestamps.
	var steps []time.Time
	for ts := start; !ts.After(end) && len(steps) < maxSyntheticStepCount; ts = ts.Add(step) {
		steps = append(steps, ts)
	}
	if len(steps) == 0 {
		steps = []time.Time{end}
	}

	windowSec := parsed.window.Seconds()
	if windowSec <= 0 {
		windowSec = 1
	}

	rawSeries := make([]promSeries, 0, len(byStream))
	for _, entry := range byStream {
		samples := make([]promSample, 0, len(steps))
		for _, stepTS := range steps {
			winStart := stepTS.Add(-parsed.window)
			var count int64
			for _, logTS := range entry.tsList {
				if logTS.After(winStart) && !logTS.After(stepTS) {
					count++
				}
			}
			val := float64(count)
			if parsed.metricOp == "rate" {
				val /= windowSec
			}
			samples = append(samples, promSample{
				ts:  stepTS.UnixMilli(),
				val: val,
			})
		}
		rawSeries = append(rawSeries, promSeries{
			labels:  entry.labels,
			samples: samples,
		})
	}

	var finalSeries []promSeries
	if parsed.aggOp != "" {
		type aggBucket struct {
			labels map[string]string
			byTS   map[int64][]float64
		}
		groups := make(map[string]*aggBucket)
		for _, s := range rawSeries {
			gLabels := projectLokiMetricLabels(s.labels, parsed.grouping, parsed.without)
			key := canonicalLabelKey(gLabels)
			bucket, ok := groups[key]
			if !ok {
				bucket = &aggBucket{
					labels: gLabels,
					byTS:   make(map[int64][]float64),
				}
				groups[key] = bucket
			}
			for _, pt := range s.samples {
				bucket.byTS[pt.ts] = append(bucket.byTS[pt.ts], pt.val)
			}
		}
		for _, bucket := range groups {
			timestamps := slices.Sorted(maps.Keys(bucket.byTS))
			samples := make([]promSample, 0, len(timestamps))
			for _, ts := range timestamps {
				samples = append(samples, promSample{
					ts:  ts,
					val: reduceValues(parsed.aggOp, bucket.byTS[ts]),
				})
			}
			finalSeries = append(finalSeries, promSeries{
				labels:  bucket.labels,
				samples: samples,
			})
		}
	} else {
		finalSeries = rawSeries
	}

	matrix := make([]promMatrixSeries, 0, len(finalSeries))
	for _, s := range finalSeries {
		values := make([][2]any, 0, len(s.samples))
		for _, pt := range s.samples {
			values = append(values, [2]any{float64(pt.ts) / 1000.0, formatPromSampleValue(pt.val)})
		}
		matrix = append(matrix, promMatrixSeries{
			Metric: s.labels,
			Values: values,
		})
	}
	sortLokiMetricSeries(matrix)

	writePromSuccess(w, map[string]any{
		"resultType": "matrix",
		"result":     matrix,
	})
}

func (h *handler) handleLokiLabels(w http.ResponseWriter, r *http.Request) {
	labelSet := make(map[string]struct{}, len(lokiCoreLabels))
	for _, label := range lokiCoreLabels {
		labelSet[label] = struct{}{}
	}
	writePromSuccess(w, slices.Sorted(maps.Keys(labelSet)))
}

func (h *handler) handleLokiLabelValues(w http.ResponseWriter, r *http.Request) {
	labelName := r.PathValue("name")
	if labelName == "" {
		writePromError(w, http.StatusBadRequest, "bad_data", "missing label name")
		return
	}

	qValues := r.URL.Query()
	now := time.Now().UTC()
	end, err := parseLokiTime(qValues.Get("end"), now)
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'end': %v", err))
		return
	}
	start, err := parseLokiTime(qValues.Get("start"), end.Add(-defaultLokiMetaRange))
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'start': %v", err))
		return
	}

	logs, err := h.fetchMatchingLogs(r.Context(), logPipeline{}, start, end, maxLokiLimit, "backward")
	if err != nil {
		writePromBackendError(w, err)
		return
	}

	valueSet := make(map[string]struct{})
	for _, rec := range logs {
		if val := logLabelValue(rec, labelName); val != "" {
			valueSet[val] = struct{}{}
		}
	}

	values := slices.Sorted(maps.Keys(valueSet))
	if values == nil {
		values = []string{}
	}
	writePromSuccess(w, values)
}

func (h *handler) handleLokiSeries(w http.ResponseWriter, r *http.Request) {
	qValues := r.URL.Query()
	now := time.Now().UTC()
	end, err := parseLokiTime(qValues.Get("end"), now)
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'end': %v", err))
		return
	}
	start, err := parseLokiTime(qValues.Get("start"), end.Add(-defaultLokiMetaRange))
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'start': %v", err))
		return
	}

	var pipelines []logPipeline
	for _, rawMatch := range qValues["match[]"] {
		rawMatch = strings.TrimSpace(rawMatch)
		if rawMatch == "" {
			continue
		}
		parsed, parseErr := parseLogQL(rawMatch)
		if parseErr != nil {
			writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid match[] %q: %v", rawMatch, parseErr))
			return
		}
		pipelines = append(pipelines, parsed.pipeline)
	}

	logs, err := h.fetchMatchingLogs(r.Context(), logPipeline{}, start, end, maxLokiLimit, "backward")
	if err != nil {
		writePromBackendError(w, err)
		return
	}

	seen := make(map[string]struct{})
	series := make([]map[string]string, 0)
	for _, rec := range logs {
		if len(pipelines) > 0 {
			matched := false
			for _, pipe := range pipelines {
				if pipe.matches(rec) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		labels := logRecordLabels(rec)
		key := canonicalLabelKey(labels)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		series = append(series, labels)
	}

	slices.SortFunc(series, func(a, b map[string]string) int {
		return strings.Compare(canonicalLabelKey(a), canonicalLabelKey(b))
	})
	writePromSuccess(w, series)
}

func (h *handler) handleLokiVolumeRange(w http.ResponseWriter, r *http.Request) {
	qValues := r.URL.Query()
	now := time.Now().UTC()
	end, err := parseLokiTime(qValues.Get("end"), now)
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'end': %v", err))
		return
	}
	start, err := parseLokiTime(qValues.Get("start"), end.Add(-defaultLokiRange))
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'start': %v", err))
		return
	}
	if end.Before(start) {
		writePromError(w, http.StatusBadRequest, "bad_data", "'end' timestamp must not be before 'start'")
		return
	}

	step := defaultLokiStep
	if rawStep := strings.TrimSpace(qValues.Get("step")); rawStep != "" {
		step, err = parsePromDuration(rawStep)
		if err != nil {
			writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'step': %v", err))
			return
		}
	}

	var pipe logPipeline
	if rawQuery := strings.TrimSpace(qValues.Get("query")); rawQuery != "" {
		parsed, parseErr := parseLogQL(rawQuery)
		if parseErr != nil {
			writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("parse query: %v", parseErr))
			return
		}
		pipe = parsed.pipeline
	}

	targetLabels := []string{"level", "service"}
	if rawTargets := strings.TrimSpace(qValues.Get("targetLabels")); rawTargets != "" {
		var parsedTargets []string
		for part := range strings.SplitSeq(rawTargets, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				parsedTargets = append(parsedTargets, trimmed)
			}
		}
		if len(parsedTargets) > 0 {
			targetLabels = parsedTargets
		}
	}

	logs, err := h.fetchMatchingLogs(r.Context(), pipe, start, end, maxLokiLimit*10, "forward")
	if err != nil {
		writePromBackendError(w, err)
		return
	}

	type volumeBucket struct {
		labels map[string]string
		counts map[int64]int64
	}
	groups := make(map[string]*volumeBucket)
	stepSec := int64(step.Seconds())
	if stepSec <= 0 {
		stepSec = 1
	}

	for _, rec := range logs {
		labels := make(map[string]string, len(targetLabels))
		for _, name := range targetLabels {
			if val := logLabelValue(rec, name); val != "" {
				labels[name] = val
			}
		}
		key := canonicalLabelKey(labels)
		bucket, ok := groups[key]
		if !ok {
			bucket = &volumeBucket{
				labels: labels,
				counts: make(map[int64]int64),
			}
			groups[key] = bucket
		}
		alignedSec := (rec.Timestamp.UTC().Unix() / stepSec) * stepSec
		bucket.counts[alignedSec]++
	}

	matrix := make([]promMatrixSeries, 0, len(groups))
	for _, bucket := range groups {
		timestamps := slices.Sorted(maps.Keys(bucket.counts))
		values := make([][2]any, 0, len(timestamps))
		for _, tsSec := range timestamps {
			values = append(values, [2]any{float64(tsSec), strconv.FormatInt(bucket.counts[tsSec], 10)})
		}
		matrix = append(matrix, promMatrixSeries{
			Metric: bucket.labels,
			Values: values,
		})
	}
	sortLokiMetricSeries(matrix)

	writePromSuccess(w, map[string]any{
		"resultType": "matrix",
		"result":     matrix,
	})
}

// tailAcceptOptions builds the upgrade policy for the live tail.
//
// The origin check is the only cross-origin control that applies here: a
// WebSocket handshake is not subject to CORS, so a browser on any site can
// complete one and read whatever it returns. Accepting every origin would
// therefore expose live logs to any page the operator visits whenever the query
// listener is browser-reachable, and bearer authentication cannot be relied on
// to prevent it because query_auth: none is a supported configuration that
// removes the token requirement entirely.
//
// Nil options select the library's default, which rejects a mismatched Origin
// and allows a request that sends none. That is what a server-side Grafana data
// source needs, since it connects from its own backend without an Origin
// header. Operators with a genuine browser client name its origins explicitly.
func tailAcceptOptions(originPatterns []string) *websocket.AcceptOptions {
	if len(originPatterns) == 0 {
		return nil
	}
	return &websocket.AcceptOptions{OriginPatterns: slices.Clone(originPatterns)}
}

type lokiTailFrame struct {
	Streams []lokiStream `json:"streams"`
}

// writeLokiTailFrame writes one frame under a bounded write deadline. The
// deadline is expressed as a context because coder/websocket has no
// SetWriteDeadline: every operation takes a context instead.
func writeLokiTailFrame(ctx context.Context, conn *websocket.Conn, frame lokiTailFrame) error {
	writeCtx, cancel := context.WithTimeout(ctx, lokiTailWriteDeadline)
	defer cancel()

	payload, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	return conn.Write(writeCtx, websocket.MessageText, payload)
}

func (h *handler) handleLokiTail(w http.ResponseWriter, r *http.Request) {
	qValues := r.URL.Query()
	rawQuery := strings.TrimSpace(qValues.Get("query"))
	if rawQuery == "" {
		writePromError(w, http.StatusBadRequest, "bad_data", "missing required parameter 'query'")
		return
	}

	parsed, err := parseLogQL(rawQuery)
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("parse LogQL: %v", err))
		return
	}
	if parsed.isMetric {
		writePromError(w, http.StatusBadRequest, "bad_data", "tail only supports log stream selectors")
		return
	}
	if h.subscribeLogs == nil {
		writePromError(w, http.StatusServiceUnavailable, "execution", "live log subscription is unavailable")
		return
	}

	var backfillStart time.Time
	if rawStart := strings.TrimSpace(qValues.Get("start")); rawStart != "" {
		backfillStart, err = parseLokiTime(rawStart, time.Time{})
		if err != nil {
			writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'start': %v", err))
			return
		}
	}
	limit := defaultLokiLimit
	if rawLimit := strings.TrimSpace(qValues.Get("limit")); rawLimit != "" {
		if v, convErr := strconv.Atoi(rawLimit); convErr == nil && v > 0 {
			limit = min(v, maxLokiLimit)
		}
	}

	conn, err := websocket.Accept(w, r, tailAcceptOptions(h.tailOriginPatterns))
	if err != nil {
		return
	}
	// CloseNow closes the underlying connection without waiting for a close
	// handshake, so an unresponsive peer cannot hold the handler open.
	defer func() { _ = conn.CloseNow() }()

	// Read messages are buffered whole before being returned, so without a read
	// limit a client could make the server allocate an arbitrarily large frame.
	// Past the limit the library closes the connection itself.
	conn.SetReadLimit(lokiTailReadLimit)

	ch, unsubscribe := h.subscribeLogs()
	if unsubscribe != nil {
		defer unsubscribe()
	}

	tailCtx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Drain client frames so a close message cancels tailCtx promptly. The tail
	// protocol carries no client-to-server application data, so an inbound data
	// message is a protocol error: close the connection rather than keep
	// buffering whatever the peer chooses to send.
	go func() {
		defer cancel()
		if _, _, readErr := conn.Read(tailCtx); readErr != nil {
			return
		}
		_ = conn.Close(websocket.StatusPolicyViolation, "live tail does not accept client messages")
	}()

	if !backfillStart.IsZero() && h.backend != nil {
		initial, fetchErr := h.fetchMatchingLogs(tailCtx, parsed.pipeline, backfillStart, time.Now().UTC(), limit, "forward")
		if fetchErr == nil && len(initial) > 0 {
			frame := lokiTailFrame{Streams: groupLogsIntoStreams(initial, "forward")}
			if writeErr := writeLokiTailFrame(tailCtx, conn, frame); writeErr != nil {
				return
			}
		}
	}

	for {
		select {
		case <-tailCtx.Done():
			return
		case rec, ok := <-ch:
			if !ok {
				return
			}
			if !parsed.pipeline.matches(rec) {
				continue
			}
			frame := lokiTailFrame{
				Streams: []lokiStream{
					{
						Stream: logRecordLabels(rec),
						Values: [][2]string{
							{strconv.FormatInt(rec.Timestamp.UTC().UnixNano(), 10), rec.Body},
						},
					},
				},
			}
			if writeErr := writeLokiTailFrame(tailCtx, conn, frame); writeErr != nil {
				return
			}
		}
	}
}

func (h *handler) fetchMatchingLogs(
	ctx context.Context,
	pipe logPipeline,
	start, end time.Time,
	limit int,
	direction string,
) ([]model.LogRecord, error) {
	query := pipe.toLogQuery(start, end, lokiScanPageSize)
	var matched []model.LogRecord

	for range maxLokiScanPages {
		page, err := h.backend.QueryLogs(ctx, query)
		if err != nil {
			return nil, fmt.Errorf("query logs: %w", err)
		}
		if page == nil {
			break
		}
		for _, rec := range page.Logs {
			if !start.IsZero() && rec.Timestamp.Before(start) {
				continue
			}
			if !end.IsZero() && rec.Timestamp.After(end) {
				continue
			}
			if !pipe.matches(rec) {
				continue
			}
			matched = append(matched, rec)
		}
		if !page.HasMore || page.NextCursor == "" || page.NextCursor == query.Cursor {
			break
		}
		query.Cursor = page.NextCursor
	}

	slices.SortFunc(matched, func(a, b model.LogRecord) int {
		if direction == "forward" {
			if a.Timestamp.Before(b.Timestamp) {
				return -1
			}
			if a.Timestamp.After(b.Timestamp) {
				return 1
			}
			return int(a.ID - b.ID)
		}
		if a.Timestamp.After(b.Timestamp) {
			return -1
		}
		if a.Timestamp.Before(b.Timestamp) {
			return 1
		}
		return int(b.ID - a.ID)
	})

	if limit > 0 && len(matched) > limit {
		matched = matched[:limit]
	}
	return matched, nil
}

func groupLogsIntoStreams(logs []model.LogRecord, direction string) []lokiStream {
	byKey := make(map[string]*lokiStream)
	for _, rec := range logs {
		labels := logRecordLabels(rec)
		key := canonicalLabelKey(labels)
		stream, ok := byKey[key]
		if !ok {
			stream = &lokiStream{Stream: labels}
			byKey[key] = stream
		}
		stream.Values = append(stream.Values, [2]string{
			strconv.FormatInt(rec.Timestamp.UTC().UnixNano(), 10),
			rec.Body,
		})
	}

	streams := make([]lokiStream, 0, len(byKey))
	for _, s := range byKey {
		// Values are already appended in sorted direction order, keep deterministic stream ordering.
		_ = direction
		streams = append(streams, *s)
	}
	slices.SortFunc(streams, func(a, b lokiStream) int {
		return strings.Compare(canonicalLabelKey(a.Stream), canonicalLabelKey(b.Stream))
	})
	return streams
}
