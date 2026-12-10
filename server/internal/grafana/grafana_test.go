// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package grafana

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
)

type fakeQueryBackend struct {
	mu          sync.Mutex
	metricNames []model.MetricNameInfo
	seriesData  map[string][]model.MetricSeriesResult
	logs        []model.LogRecord

	// queryErr, when set, is returned by QueryMetrics and QueryLogs so error
	// mapping can be exercised.
	queryErr error
}

func (f *fakeQueryBackend) Stats(context.Context) (*model.ServerStats, error) { return nil, nil }
func (f *fakeQueryBackend) ListMetricNames(_ context.Context, project string) ([]model.MetricNameInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]model.MetricNameInfo, 0, len(f.metricNames))
	for _, info := range f.metricNames {
		if project != "" && info.ProjectID != project {
			continue
		}
		out = append(out, info)
	}
	return out, nil
}
func (f *fakeQueryBackend) QueryMetrics(_ context.Context, query model.MetricQuery) (*model.MetricQueryResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.queryErr != nil {
		return nil, f.queryErr
	}

	rawSeries := f.seriesData[query.Name]
	filtered := make([]model.MetricSeriesResult, 0, len(rawSeries))
	for _, s := range rawSeries {
		match := true
		for k, v := range query.Where {
			if s.Labels[k] != v {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		points := make([]model.MetricPoint, 0, len(s.Points))
		for _, pt := range s.Points {
			if !query.From.IsZero() && pt.Timestamp.Before(query.From) {
				continue
			}
			if !query.To.IsZero() && pt.Timestamp.After(query.To) {
				continue
			}
			points = append(points, pt)
		}
		if len(points) == 0 {
			continue
		}
		copySeries := s
		copySeries.Points = points
		filtered = append(filtered, copySeries)
	}

	return &model.MetricQueryResult{
		Name:   query.Name,
		From:   query.From,
		To:     query.To,
		Step:   query.Step,
		Series: filtered,
	}, nil
}
func (f *fakeQueryBackend) QueryLogs(_ context.Context, query model.LogQuery) (*model.LogPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.queryErr != nil {
		return nil, f.queryErr
	}

	var matched []model.LogRecord
	for _, rec := range f.logs {
		if query.Project != "" && rec.ProjectID != query.Project {
			continue
		}
		if query.Service != "" && rec.Service != query.Service {
			continue
		}
		if query.ServerID != "" && rec.ServerID != query.ServerID {
			continue
		}
		if query.Environment != "" && rec.Environment != query.Environment {
			continue
		}
		if len(query.Levels) > 0 && !slices.Contains(query.Levels, rec.Level) {
			continue
		}
		if !query.From.IsZero() && rec.Timestamp.Before(query.From) {
			continue
		}
		if !query.To.IsZero() && rec.Timestamp.After(query.To) {
			continue
		}
		matched = append(matched, rec)
	}
	return &model.LogPage{Logs: matched, HasMore: false}, nil
}
func (f *fakeQueryBackend) ListIssues(context.Context, model.IssueQuery) ([]model.IssueGroup, error) {
	return nil, nil
}
func (f *fakeQueryBackend) GetIssue(context.Context, string, int) (*model.IssueDetail, error) {
	return nil, nil
}
func (f *fakeQueryBackend) UpdateIssueStatus(context.Context, string, model.IssueStatus) (*model.IssueGroup, error) {
	return nil, nil
}
func (f *fakeQueryBackend) GetEvent(context.Context, string) (*model.EventRecord, error) {
	return nil, nil
}
func (f *fakeQueryBackend) GetAttachment(context.Context, string, string) (*model.AttachmentMeta, []byte, error) {
	return nil, nil, nil
}
func (f *fakeQueryBackend) QueryFeedback(context.Context, model.FeedbackQuery) ([]model.FeedbackRecord, error) {
	return nil, nil
}
func (f *fakeQueryBackend) QueryTransactions(context.Context, model.TransactionQuery) ([]model.TransactionRecord, error) {
	return nil, nil
}
func (f *fakeQueryBackend) QueryTraceSummaries(context.Context, model.TraceSummaryQuery) (*model.TracePage, error) {
	return nil, nil
}
func (f *fakeQueryBackend) QueryTraceFacets(context.Context, model.TraceFacetQuery) (*model.TraceFacetsResponse, error) {
	return nil, nil
}
func (f *fakeQueryBackend) GetTrace(context.Context, string) (*model.TraceBundle, error) {
	return nil, nil
}
func (f *fakeQueryBackend) QuerySessions(context.Context, model.SessionQuery) ([]model.SessionRollup, error) {
	return nil, nil
}
func (f *fakeQueryBackend) GetAlerts(context.Context, int) (*model.AlertsSnapshot, error) {
	return nil, nil
}

func newTestFixture() (*fakeQueryBackend, time.Time) {
	t0 := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Minute)

	backend := &fakeQueryBackend{
		metricNames: []model.MetricNameInfo{
			{
				ProjectID: "game-server",
				Name:      "game.tick.duration_ms",
				Type:      model.MetricTypeDistribution,
				Unit:      "millisecond",
				Attributes: map[string][]string{
					"service":   {"gameserver"},
					"server_id": {"node-1", "node-2", "node-3"},
				},
			},
			{
				ProjectID: "game-server",
				Name:      "game.chat.messages",
				Type:      model.MetricTypeCounter,
				Attributes: map[string][]string{
					"service":   {"gameserver"},
					"server_id": {"node-1", "node-2"},
				},
			},
			{
				ProjectID: "game-server",
				Name:      "game.players",
				Type:      model.MetricTypeGauge,
				Attributes: map[string][]string{
					"service":   {"gameserver"},
					"server_id": {"node-1", "node-2"},
				},
			},
		},
		seriesData: map[string][]model.MetricSeriesResult{
			"game.tick.duration_ms": {
				{
					Name:   "game.tick.duration_ms",
					Type:   model.MetricTypeDistribution,
					Labels: map[string]string{"service": "gameserver", "server_id": "node-1"},
					Points: []model.MetricPoint{
						{Timestamp: t0, Count: 20, Values: map[string]float64{"avg": 15, "p50": 14, "p90": 25, "p95": 30, "p99": 48}},
						{Timestamp: t1, Count: 20, Values: map[string]float64{"avg": 20, "p50": 18, "p90": 32, "p95": 40, "p99": 55}},
					},
				},
				{
					Name:   "game.tick.duration_ms",
					Type:   model.MetricTypeDistribution,
					Labels: map[string]string{"service": "gameserver", "server_id": "node-2"},
					Points: []model.MetricPoint{
						{Timestamp: t0, Count: 20, Values: map[string]float64{"avg": 10, "p50": 9, "p90": 15, "p95": 18, "p99": 22}},
						{Timestamp: t1, Count: 20, Values: map[string]float64{"avg": 12, "p50": 11, "p90": 17, "p95": 20, "p99": 25}},
					},
				},
				{
					Name:   "game.tick.duration_ms",
					Type:   model.MetricTypeDistribution,
					Labels: map[string]string{"service": "gameserver", "server_id": "node-3"},
					Points: []model.MetricPoint{
						{Timestamp: t0, Count: 20, Values: map[string]float64{"avg": 5, "p50": 4, "p90": 7, "p95": 8, "p99": 10}},
						{Timestamp: t1, Count: 20, Values: map[string]float64{"avg": 6, "p50": 5, "p90": 8, "p95": 9, "p99": 11}},
					},
				},
			},
			"game.chat.messages": {
				{
					Name:   "game.chat.messages",
					Type:   model.MetricTypeCounter,
					Labels: map[string]string{"service": "gameserver", "server_id": "node-1"},
					Points: []model.MetricPoint{
						{Timestamp: t0, Count: 60, Values: map[string]float64{"sum": 120, "rate": 2.0}},
						{Timestamp: t1, Count: 60, Values: map[string]float64{"sum": 180, "rate": 3.0}},
					},
				},
				{
					Name:   "game.chat.messages",
					Type:   model.MetricTypeCounter,
					Labels: map[string]string{"service": "gameserver", "server_id": "node-2"},
					Points: []model.MetricPoint{
						{Timestamp: t0, Count: 60, Values: map[string]float64{"sum": 60, "rate": 1.0}},
						{Timestamp: t1, Count: 60, Values: map[string]float64{"sum": 60, "rate": 1.0}},
					},
				},
			},
			"game.players": {
				{
					Name:   "game.players",
					Type:   model.MetricTypeGauge,
					Labels: map[string]string{"service": "gameserver", "server_id": "node-1"},
					Points: []model.MetricPoint{
						{Timestamp: t0, Count: 1, Values: map[string]float64{"last": 100}},
						{Timestamp: t1, Count: 1, Values: map[string]float64{"last": 120}},
					},
				},
				{
					Name:   "game.players",
					Type:   model.MetricTypeGauge,
					Labels: map[string]string{"service": "gameserver", "server_id": "node-2"},
					Points: []model.MetricPoint{
						{Timestamp: t0, Count: 1, Values: map[string]float64{"last": 50}},
						{Timestamp: t1, Count: 1, Values: map[string]float64{"last": 60}},
					},
				},
			},
		},
		logs: []model.LogRecord{
			{
				ID:        1,
				Timestamp: t0.Add(10 * time.Second),
				ProjectID: "game-server",
				Level:     "warn",
				Service:   "gameserver",
				ServerID:  "node-1",
				Body:      "slow tick 52ms in physics",
			},
			{
				ID:        2,
				Timestamp: t0.Add(20 * time.Second),
				ProjectID: "game-server",
				Level:     "error",
				Service:   "gameserver",
				ServerID:  "node-1",
				Body:      "slow tick 68ms in ai timeout",
			},
			{
				ID:        3,
				Timestamp: t0.Add(30 * time.Second),
				ProjectID: "game-server",
				Level:     "info",
				Service:   "gameserver",
				ServerID:  "node-2",
				Body:      "player joined town",
			},
			{
				ID:        4,
				Timestamp: t0.Add(75 * time.Second),
				ProjectID: "game-server",
				Level:     "error",
				Service:   "api",
				ServerID:  "api-1",
				Body:      "auth token expired for user=42",
			},
		},
	}
	return backend, t0
}

func doRequestJSON(t *testing.T, h http.Handler, method, target string, form url.Values) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var req *http.Request
	if method == http.MethodPost {
		req = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		if len(form) > 0 {
			target += "?" + form.Encode()
		}
		req = httptest.NewRequest(method, target, nil)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return rec, body
}

func TestPrometheusMetadataEndpoints(t *testing.T) {
	backend, _ := newTestFixture()
	h := NewHandler(backend, nil, nil)

	// /prom/api/v1/labels (GET & POST)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec, body := doRequestJSON(t, h, method, "/prom/api/v1/labels", nil)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "success", body["status"])
		assert.Equal(t, []any{"__name__", "project", "server_id", "service"}, body["data"])
	}

	// /prom/api/v1/label/__name__/values
	rec, body := doRequestJSON(t, h, http.MethodGet, "/prom/api/v1/label/__name__/values", nil)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []any{"game_chat_messages", "game_players", "game_tick_duration_ms"}, body["data"])

	// /prom/api/v1/label/server_id/values with match[]
	rec, body = doRequestJSON(t, h, http.MethodGet, "/prom/api/v1/label/server_id/values", url.Values{
		"match[]": {`game_players{service="gameserver"}`},
	})
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []any{"node-1", "node-2"}, body["data"])

	// /prom/api/v1/series
	rec, body = doRequestJSON(t, h, http.MethodPost, "/prom/api/v1/series", url.Values{
		"match[]": {`game_tick_duration_ms{server_id=~"node-1|node-2"}`},
	})
	assert.Equal(t, http.StatusOK, rec.Code)
	series := body["data"].([]any)
	assert.Len(t, series, 2)
}

func TestPrometheusQueriesQuantilesAggregationsAndArithmetic(t *testing.T) {
	backend, t0 := newTestFixture()
	h := NewHandler(backend, nil, nil)
	start := strconv.FormatInt(t0.Unix(), 10)
	end := strconv.FormatInt(t0.Add(time.Minute).Unix(), 10)

	// 1. Metric name translation + synthetic :p99 suffix + label matchers (!=, =~)
	rec, body := doRequestJSON(t, h, http.MethodGet, "/prom/api/v1/query_range", url.Values{
		"query": {`game_tick_duration_ms:p99{service="gameserver", server_id!="node-3", server_id=~"node-1|node-2"}`},
		"start": {start},
		"end":   {end},
		"step":  {"60s"},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	data := body["data"].(map[string]any)
	assert.Equal(t, "matrix", data["resultType"])
	results := data["result"].([]any)
	require.Len(t, results, 2)
	nodeOne := results[0].(map[string]any)
	assert.Equal(t, "node-1", nodeOne["metric"].(map[string]any)["server_id"])
	assert.Equal(t, "48", nodeOne["values"].([]any)[0].([]any)[1])
	assert.Equal(t, "55", nodeOne["values"].([]any)[1].([]any)[1])

	// 2. quantile_over_time(0.95, ...) via POST
	rec, body = doRequestJSON(t, h, http.MethodPost, "/prom/api/v1/query_range", url.Values{
		"query": {`quantile_over_time(0.95, game_tick_duration_ms{server_id="node-1"}[1m])`},
		"start": {start},
		"end":   {end},
		"step":  {"1m"},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	results = body["data"].(map[string]any)["result"].([]any)
	require.Len(t, results, 1)
	assert.Equal(t, "30", results[0].(map[string]any)["values"].([]any)[0].([]any)[1])

	// 3. rate() and increase() + sum by (...)
	rec, body = doRequestJSON(t, h, http.MethodGet, "/prom/api/v1/query_range", url.Values{
		"query": {`sum by (service) (rate(game_chat_messages[1m]))`},
		"start": {start},
		"end":   {end},
		"step":  {"60"},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	results = body["data"].(map[string]any)["result"].([]any)
	require.Len(t, results, 1)
	vals := results[0].(map[string]any)["values"].([]any)
	assert.Equal(t, "3", vals[0].([]any)[1]) // 2.0 + 1.0
	assert.Equal(t, "4", vals[1].([]any)[1]) // 3.0 + 1.0

	rec, body = doRequestJSON(t, h, http.MethodGet, "/prom/api/v1/query_range", url.Values{
		"query": {`increase(game_chat_messages{server_id="node-1"}[1m])`},
		"start": {start},
		"end":   {end},
		"step":  {"60"},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	results = body["data"].(map[string]any)["result"].([]any)
	require.Len(t, results, 1)
	assert.Equal(t, "120", results[0].(map[string]any)["values"].([]any)[0].([]any)[1])

	// 4. topk(2, ...) instant query
	rec, body = doRequestJSON(t, h, http.MethodGet, "/prom/api/v1/query", url.Values{
		"query": {`topk(2, game_tick_duration_ms:p99)`},
		"time":  {end},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	data = body["data"].(map[string]any)
	assert.Equal(t, "vector", data["resultType"])
	results = data["result"].([]any)
	require.Len(t, results, 2)
	assert.Equal(t, "node-1", results[0].(map[string]any)["metric"].(map[string]any)["server_id"])
	assert.Equal(t, "node-2", results[1].(map[string]any)["metric"].(map[string]any)["server_id"])

	// 5. Binary arithmetic: vector / scalar, vector / vector (and broadcast with sum())
	rec, body = doRequestJSON(t, h, http.MethodGet, "/prom/api/v1/query", url.Values{
		"query": {`(game_players / sum(game_players)) * 100`},
		"time":  {end},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	results = body["data"].(map[string]any)["result"].([]any)
	require.Len(t, results, 2)
	// At t1: node-1=120, node-2=60, total=180 -> node-1=66.666..., node-2=33.333...
	nodeOnePct, err := strconv.ParseFloat(results[0].(map[string]any)["value"].([]any)[1].(string), 64)
	require.NoError(t, err)
	assert.InDelta(t, 66.6667, nodeOnePct, 0.01)

	// 6. Scalar instant query
	rec, body = doRequestJSON(t, h, http.MethodGet, "/prom/api/v1/query", url.Values{
		"query": {"(10 + 5) * 2 - 4 / 2"},
		"time":  {end},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	data = body["data"].(map[string]any)
	assert.Equal(t, "scalar", data["resultType"])
	assert.Equal(t, "28", data["result"].([]any)[1])

	// 7. Bad query returns 400 bad_data
	rec, body = doRequestJSON(t, h, http.MethodGet, "/prom/api/v1/query", url.Values{
		"query": {"sum("},
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "bad_data", body["errorType"])
}

func TestLokiEndpointsAndLogQL(t *testing.T) {
	backend, t0 := newTestFixture()
	h := NewHandler(backend, nil, nil)
	startNs := strconv.FormatInt(t0.UnixNano(), 10)
	endNs := strconv.FormatInt(t0.Add(2*time.Minute).UnixNano(), 10)

	// 1. Stream selector + line filters (|=, !=, |~)
	rec, body := doRequestJSON(t, h, http.MethodGet, "/loki/api/v1/query_range", url.Values{
		"query":     {`{service="gameserver", level=~"warn|error"} |= "slow tick" != "timeout" |~ "5[0-9]ms"`},
		"start":     {startNs},
		"end":       {endNs},
		"direction": {"forward"},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	data := body["data"].(map[string]any)
	assert.Equal(t, "streams", data["resultType"])
	streams := data["result"].([]any)
	require.Len(t, streams, 1)
	vals := streams[0].(map[string]any)["values"].([]any)
	require.Len(t, vals, 1)
	assert.Equal(t, "slow tick 52ms in physics", vals[0].([]any)[1])

	// 2. LogQL metric queries: count_over_time & rate with sum by (level)
	rec, body = doRequestJSON(t, h, http.MethodGet, "/loki/api/v1/query_range", url.Values{
		"query": {`sum by (level) (count_over_time({service="gameserver"}[1m]))`},
		"start": {strconv.FormatInt(t0.Add(time.Minute).UnixNano(), 10)},
		"end":   {strconv.FormatInt(t0.Add(time.Minute).UnixNano(), 10)},
		"step":  {"60s"},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	data = body["data"].(map[string]any)
	assert.Equal(t, "matrix", data["resultType"])
	matrix := data["result"].([]any)
	require.Len(t, matrix, 3) // error, info, warn each count=1

	rec, body = doRequestJSON(t, h, http.MethodGet, "/loki/api/v1/query_range", url.Values{
		"query": {`rate({service="gameserver", server_id="node-1"}[1m])`},
		"start": {strconv.FormatInt(t0.Add(time.Minute).UnixNano(), 10)},
		"end":   {strconv.FormatInt(t0.Add(time.Minute).UnixNano(), 10)},
		"step":  {"60s"},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	matrix = body["data"].(map[string]any)["result"].([]any)
	require.Len(t, matrix, 2) // warn stream + error stream

	// 3. Labels, label values, series
	rec, body = doRequestJSON(t, h, http.MethodGet, "/loki/api/v1/labels", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, body["data"].([]any), "service")
	assert.Contains(t, body["data"].([]any), "level")

	rec, body = doRequestJSON(t, h, http.MethodGet, "/loki/api/v1/label/service/values", url.Values{
		"start": {startNs},
		"end":   {endNs},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []any{"api", "gameserver"}, body["data"])

	rec, body = doRequestJSON(t, h, http.MethodGet, "/loki/api/v1/series", url.Values{
		"start":   {startNs},
		"end":     {endNs},
		"match[]": {`{service="gameserver", level!="info"}`},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Len(t, body["data"].([]any), 2)

	// 4. index/volume_range bucketed by level and service
	rec, body = doRequestJSON(t, h, http.MethodGet, "/loki/api/v1/index/volume_range", url.Values{
		"start": {startNs},
		"end":   {endNs},
		"step":  {"60s"},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	data = body["data"].(map[string]any)
	assert.Equal(t, "matrix", data["resultType"])
	volSeries := data["result"].([]any)
	require.Len(t, volSeries, 4) // (error,api), (error,gameserver), (info,gameserver), (warn,gameserver)
}

func TestLokiWebSocketTail(t *testing.T) {
	backend, t0 := newTestFixture()

	logCh := make(chan model.LogRecord, 8)
	unsubscribed := make(chan struct{})
	var unsubOnce sync.Once
	subscribe := func() (<-chan model.LogRecord, func()) {
		return logCh, func() {
			unsubOnce.Do(func() { close(unsubscribed) })
		}
	}

	h := NewHandler(backend, subscribe, nil)
	srv := httptest.NewServer(h)
	defer srv.Close()

	// Invalid LogQL returns HTTP 400 before WebSocket upgrade.
	resp, err := http.Get(srv.URL + "/loki/api/v1/tail?query=invalid")
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	_ = resp.Body.Close()

	// Dial valid WebSocket tail with selector + line filter.
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/loki/api/v1/tail?query=" +
		url.QueryEscape(`{service="gameserver", level=~"warn|error"} |= "tick"`)

	dialCtx, dialCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer dialCancel()
	conn, _, err := websocket.Dial(dialCtx, wsURL, nil)
	require.NoError(t, err)

	// Send one non-matching log (info) and one matching log (error + "tick").
	logCh <- model.LogRecord{
		Timestamp: t0.Add(2 * time.Minute),
		ProjectID: "game-server",
		Level:     "info",
		Service:   "gameserver",
		ServerID:  "node-1",
		Body:      "tick info ignored",
	}
	logCh <- model.LogRecord{
		Timestamp: t0.Add(3 * time.Minute),
		ProjectID: "game-server",
		Level:     "error",
		Service:   "gameserver",
		ServerID:  "node-1",
		Body:      "critical tick overrun 95ms",
	}

	// coder/websocket expresses deadlines as contexts rather than SetReadDeadline.
	readCtx, readCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer readCancel()
	var frame lokiTailFrame
	require.NoError(t, wsjson.Read(readCtx, conn, &frame))
	require.Len(t, frame.Streams, 1)
	assert.Equal(t, "error", frame.Streams[0].Stream["level"])
	assert.Equal(t, "node-1", frame.Streams[0].Stream["server_id"])
	require.Len(t, frame.Streams[0].Values, 1)
	assert.Equal(t, "critical tick overrun 95ms", frame.Streams[0].Values[0][1])

	// Close WebSocket and verify server unsubscribes cleanly.
	require.NoError(t, conn.Close(websocket.StatusNormalClosure, "bye"))

	select {
	case <-unsubscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("tail handler did not unsubscribe after client close")
	}
}

func TestLokiWebSocketTailBoundsInboundMessages(t *testing.T) {
	backend, _ := newTestFixture()

	logCh := make(chan model.LogRecord, 1)
	unsubscribed := make(chan struct{})
	var unsubOnce sync.Once
	subscribe := func() (<-chan model.LogRecord, func()) {
		return logCh, func() { unsubOnce.Do(func() { close(unsubscribed) }) }
	}

	srv := httptest.NewServer(NewHandler(backend, subscribe, nil))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/loki/api/v1/tail?query=" +
		url.QueryEscape(`{service="gameserver"}`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	require.NoError(t, err)
	defer func() { _ = conn.CloseNow() }()

	// A frame far above lokiTailReadLimit. A read buffers a whole message
	// before returning it, so an unbounded reader would allocate all of this.
	// The server may reset the connection before the whole frame is written, so
	// the write itself is allowed to fail.
	oversized := bytes.Repeat([]byte("x"), 8*lokiTailReadLimit)
	_ = conn.Write(ctx, websocket.MessageText, oversized)

	// Either way the connection ends rather than buffering the frame.
	_, _, readErr := conn.Read(ctx)
	require.Error(t, readErr, "an oversized inbound frame must close the tail connection")
	assert.Equal(t, websocket.StatusMessageTooBig, websocket.CloseStatus(readErr), "got %v", readErr)

	select {
	case <-unsubscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("tail handler did not unsubscribe after the oversized frame closed the connection")
	}
}

func TestLokiWebSocketTailRejectsClientApplicationData(t *testing.T) {
	backend, _ := newTestFixture()

	logCh := make(chan model.LogRecord, 1)
	unsubscribed := make(chan struct{})
	var unsubOnce sync.Once
	subscribe := func() (<-chan model.LogRecord, func()) {
		return logCh, func() { unsubOnce.Do(func() { close(unsubscribed) }) }
	}

	srv := httptest.NewServer(NewHandler(backend, subscribe, nil))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/loki/api/v1/tail?query=" +
		url.QueryEscape(`{service="gameserver"}`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	require.NoError(t, err)
	defer func() { _ = conn.CloseNow() }()

	// The tail protocol is server-to-client only, so even a small application
	// data message ends the connection instead of being buffered.
	require.NoError(t, conn.Write(ctx, websocket.MessageText, []byte(`{"unexpected":true}`)))

	_, _, readErr := conn.Read(ctx)
	require.Error(t, readErr)
	assert.Equal(t, websocket.StatusPolicyViolation, websocket.CloseStatus(readErr), "got %v", readErr)

	select {
	case <-unsubscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("tail handler did not unsubscribe")
	}
}

func TestPromAndLokiMapQueryBudgetErrorToBadRequest(t *testing.T) {
	backend, _ := newTestFixture()
	backend.queryErr = fmt.Errorf("query metric %q: %w", "game.tick.duration_ms", model.ErrQueryBudgetExceeded)

	srv := httptest.NewServer(NewHandler(backend, nil, nil))
	defer srv.Close()

	// A query refused for exceeding its work budget can never succeed on retry,
	// so the compatibility handlers must report a client error rather than the
	// 5xx that tells Grafana to retry.
	for _, path := range []string{
		"/prom/api/v1/query?query=game_tick_duration_ms",
		"/prom/api/v1/query_range?query=game_tick_duration_ms&start=0&end=600&step=60",
		"/loki/api/v1/query_range?query=" + url.QueryEscape(`sum(count_over_time({service="gameserver"}[1m]))`),
	} {
		resp, err := http.Get(srv.URL + path)
		require.NoError(t, err, path)
		body, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		require.NoError(t, readErr)

		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "path=%s body=%s", path, body)
		assert.Contains(t, string(body), "bad_data", "path=%s", path)
		assert.Contains(t, string(body), "work budget", "path=%s", path)
	}
}

func TestPromMapsGenuineBackendFailureToExecutionError(t *testing.T) {
	backend, _ := newTestFixture()
	backend.queryErr = errors.New("disk on fire")

	srv := httptest.NewServer(NewHandler(backend, nil, nil))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/prom/api/v1/query?query=game_tick_duration_ms")
	require.NoError(t, err)
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, readErr)

	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Contains(t, string(body), "execution")
}

// TestLokiTailRejectsForeignOrigin covers the only cross-origin control that
// applies to the live tail. A WebSocket handshake is not subject to CORS, so a
// page on any site can complete one and read live log frames; bearer
// authentication cannot be relied on to stop it because query_auth: none is a
// supported configuration. A server-side Grafana data source sends no Origin
// header and must still connect.
func TestLokiTailRejectsForeignOrigin(t *testing.T) {
	t.Parallel()

	backend, _ := newTestFixture()
	subscribe := func() (<-chan model.LogRecord, func()) {
		return make(chan model.LogRecord), func() {}
	}

	for _, testCase := range []struct {
		name           string
		originPatterns []string
		origin         string
		wantConnected  bool
	}{
		{name: "no origin header is a backend client", wantConnected: true},
		{name: "same host origin is allowed", origin: "SELF", wantConnected: true},
		{name: "foreign origin is refused", origin: "http://evil.example", wantConnected: false},
		{
			name:           "configured origin is allowed",
			originPatterns: []string{"grafana.internal"},
			origin:         "http://grafana.internal",
			wantConnected:  true,
		},
		{
			name:           "unconfigured origin is still refused",
			originPatterns: []string{"grafana.internal"},
			origin:         "http://evil.example",
			wantConnected:  false,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(NewHandler(backend, subscribe, testCase.originPatterns))
			defer srv.Close()

			header := http.Header{}
			switch testCase.origin {
			case "":
			case "SELF":
				header.Set("Origin", srv.URL)
			default:
				header.Set("Origin", testCase.origin)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			url := "ws" + strings.TrimPrefix(srv.URL, "http") +
				"/loki/api/v1/tail?query=" + url.QueryEscape(`{service="gameserver"}`)
			conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: header})
			if conn != nil {
				defer func() { _ = conn.CloseNow() }()
			}

			if testCase.wantConnected {
				require.NoError(t, err, "origin %q should have been accepted", testCase.origin)
				return
			}
			require.Error(t, err, "origin %q should have been refused", testCase.origin)
		})
	}
}
