// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

func TestDiagramPublication(t *testing.T) {
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("diagram") {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()

	const path = "/v1/dashboards/checkout-diagram"
	const validDocument = `{
		"version": 1,
		"dashboard": "checkout-diagram",
		"title": "Checkout topology",
		"project": "checkout-api",
		"queries": {
			"checkout_p99": {"metric": "checkout.latency", "agg": "p99"},
			"orders_rate": {"metric": "orders.requests", "agg": "rate"}
		},
		"sections": [{
			"id": "topology",
			"title": "Checkout flow",
			"rows": [{
				"height": "tall",
				"widgets": [{
					"type": "diagram",
					"title": "Checkout path",
					"mermaid": "flowchart LR\n  api[Checkout API] orders@--> db[(Orders)]\n",
					"bindings": [
						{"target": "api", "query": "checkout_p99", "unit": "ms", "warn_above": 300},
						{"target": "orders", "query": "orders_rate", "unit": "req/s"}
					]
				}]
			}]
		}]
	}`

	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		rec := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, cfg.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return rec.Code, rec.Body.String()
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, validDocument)
		require.Equal(t, http.StatusOK, code, body)
	}

	// Failed validation (422) must preserve prior revision 1.
	const danglingTargetDocument = `{
		"version": 1,
		"dashboard": "checkout-diagram",
		"title": "Checkout topology",
		"project": "checkout-api",
		"queries": {
			"checkout_p99": {"metric": "checkout.latency", "agg": "p99"}
		},
		"sections": [{
			"id": "topology",
			"title": "Checkout flow",
			"rows": [{
				"height": "tall",
				"widgets": [{
					"type": "diagram",
					"title": "Checkout path",
					"mermaid": "flowchart LR\n  api[Checkout API] --> db[(Orders)]\n",
					"bindings": [{"target": "nonexistent", "query": "checkout_p99"}]
				}]
			}]
		}]
	}`
	code, body := put("", new(int64(1)), danglingTargetDocument)
	require.Equal(t, http.StatusUnprocessableEntity, code, body)
	assert.Contains(t, body, "bindings[0].target")

	rec := doDashboardHTTP(t, handler, http.MethodGet, path, cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var record dashboardRecord
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &record))
	assert.Equal(t, int64(1), record.Revision)
	assert.Equal(t, dashboard.WidgetType("diagram"), record.Document.Sections[0].Rows[0].Widgets[0].Type)
}

func TestStateDiagramPublication(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()

	const path = "/v1/dashboards/matchmaking-state"
	const validDocument = `{
		"version": 1,
		"dashboard": "matchmaking-state",
		"title": "Player matchmaking flow",
		"project": "game-matchmaker",
		"queries": {
			"matchmaking_players": {"metric": "matchmaker.queue.players", "agg": "last"},
			"matchmaking_matched_rate": {"metric": "matchmaker.matches.started", "agg": "rate"}
		},
		"sections": [{
			"id": "lifecycle",
			"title": "Lifecycle",
			"rows": [{
				"height": "tall",
				"widgets": [{
					"type": "diagram",
					"title": "Player matchmaking flow",
					"mermaid": "stateDiagram-v2\n  [*] --> Lobby\n  Lobby --> Matchmaking: queue\n  Matchmaking --> Playing: matched\n  Playing --> Lobby: return\n  Lobby --> [*]\n",
					"bindings": [
						{"target": "Matchmaking", "query": "matchmaking_players", "unit": "players", "warn_above": 100},
						{"target": "Matchmaking->Playing:matched", "query": "matchmaking_matched_rate", "unit": "matches/s"}
					]
				}]
			}]
		}]
	}`

	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		rec := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, cfg.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return rec.Code, rec.Body.String()
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, validDocument)
		require.Equal(t, http.StatusOK, code, body)
	}

	// Failed validation (422) on ambiguous transition must preserve prior revision 1.
	const ambiguousTransitionDocument = `{
		"version": 1,
		"dashboard": "matchmaking-state",
		"title": "Player matchmaking flow",
		"project": "game-matchmaker",
		"queries": {
			"matchmaking_players": {"metric": "matchmaker.queue.players", "agg": "last"}
		},
		"sections": [{
			"id": "lifecycle",
			"title": "Lifecycle",
			"rows": [{
				"height": "tall",
				"widgets": [{
					"type": "diagram",
					"mermaid": "stateDiagram-v2\n  Lobby --> Matchmaking: queue\n  Lobby --> Matchmaking: queue\n",
					"bindings": [{"target": "Lobby->Matchmaking:queue", "query": "matchmaking_players"}]
				}]
			}]
		}]
	}`
	code, body := put("", new(int64(1)), ambiguousTransitionDocument)
	require.Equal(t, http.StatusUnprocessableEntity, code, body)
	assert.Contains(t, body, "bindings[0].target")
	assert.Contains(t, body, "ambiguous transitions")

	rec := doDashboardHTTP(t, handler, http.MethodGet, path, cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var record dashboardRecord
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &record))
	assert.Equal(t, int64(1), record.Revision)
	assert.Equal(t, dashboard.WidgetType("diagram"), record.Document.Sections[0].Rows[0].Widgets[0].Type)
}

func TestDiagramArchitecturePublication(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()

	const path = "/v1/dashboards/prod-architecture"
	const validDocument = `{
		"version": 1,
		"dashboard": "prod-architecture",
		"title": "Production architecture",
		"project": "orders-api",
		"queries": {
			"api_cpu": {"metric": "service.cpu.utilization", "agg": "avg"},
			"db_pool_util": {"metric": "db.pool.utilization", "agg": "avg"},
			"api_db_rps": {"metric": "db.queries.total", "agg": "rate"}
		},
		"sections": [{
			"id": "deployment",
			"title": "Production deployment",
			"rows": [{
				"height": "tall",
				"widgets": [{
					"type": "diagram",
					"title": "Orders deployment",
					"mermaid": "architecture-beta\n  group prod(cloud)[Production]\n  service api(server)[API] in prod\n  service db(database)[Orders] in prod\n  api:R -- L:db\n",
					"bindings": [
						{"target": "api", "label": "CPU", "query": "api_cpu", "unit": "%", "warn_above": 70},
						{"target": "db", "label": "Pool", "query": "db_pool_util", "unit": "%", "warn_above": 75},
						{"target": "api:R--L:db", "label": "QPS", "query": "api_db_rps", "unit": "req/s"},
						{"target": "prod", "label": "CPU", "query": "api_cpu", "unit": "%"}
					]
				}]
			}]
		}]
	}`

	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		rec := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, cfg.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return rec.Code, rec.Body.String()
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, validDocument)
		require.Equal(t, http.StatusOK, code, body)
	}

	const junctionBindingDocument = `{
		"version": 1,
		"dashboard": "prod-architecture",
		"title": "Production architecture",
		"project": "orders-api",
		"queries": {
			"api_cpu": {"metric": "service.cpu.utilization", "agg": "avg"}
		},
		"sections": [{
			"id": "deployment",
			"title": "Production deployment",
			"rows": [{
				"height": "tall",
				"widgets": [{
					"type": "diagram",
					"title": "Orders deployment",
					"mermaid": "architecture-beta\n  service api(server)[API]\n  junction split\n  api:R -- L:split\n",
					"bindings": [{"target": "split", "query": "api_cpu"}]
				}]
			}]
		}]
	}`
	code, body := put("", new(int64(1)), junctionBindingDocument)
	require.Equal(t, http.StatusUnprocessableEntity, code, body)
	assert.Contains(t, body, "bindings[0].target")
	assert.Contains(t, body, "junction")

	rec := doDashboardHTTP(t, handler, http.MethodGet, path, cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var record dashboardRecord
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &record))
	assert.Equal(t, int64(1), record.Revision)
	assert.Equal(t, dashboard.WidgetType("diagram"), record.Document.Sections[0].Rows[0].Widgets[0].Type)
	assert.Contains(t, rec.Body.String(), `"target":"api:R--L:db"`)
}

func TestSequenceDiagramPublication(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()

	const path = "/v1/dashboards/checkout-sequence"
	const validDocument = `{
		"version": 1,
		"dashboard": "checkout-sequence",
		"title": "Checkout request sequence",
		"project": "checkout-api",
		"queries": {
			"checkout_error_rate": {"metric": "checkout.error_rate", "agg": "avg"},
			"orders_lookup_p95": {"metric": "orders.lookup.latency", "agg": "p95"}
		},
		"sections": [{
			"id": "request-flow",
			"title": "Request flow",
			"rows": [{
				"height": "tall",
				"widgets": [{
					"type": "diagram",
					"title": "Checkout request sequence",
					"mermaid": "sequenceDiagram\n  participant API as Checkout\n  participant DB as Orders\n  %% observe-id: lookup\n  API->>DB: Fetch order\n  DB-->>API: Result\n",
					"bindings": [
						{"target": "API", "query": "checkout_error_rate", "unit": "%", "warn_above": 1, "critical_above": 5},
						{"target": "lookup", "query": "orders_lookup_p95", "unit": "ms", "warn_above": 200, "critical_above": 500}
					]
				}]
			}]
		}]
	}`

	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		rec := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, cfg.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return rec.Code, rec.Body.String()
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, validDocument)
		require.Equal(t, http.StatusOK, code, body)
	}

	// Failed validation (422) for dangling observe-id must preserve prior revision 1.
	const danglingAnnotationDoc = `{
		"version": 1,
		"dashboard": "checkout-sequence",
		"title": "Checkout request sequence",
		"project": "checkout-api",
		"queries": {
			"orders_lookup_p95": {"metric": "orders.lookup.latency", "agg": "p95"}
		},
		"sections": [{
			"id": "request-flow",
			"title": "Request flow",
			"rows": [{
				"height": "tall",
				"widgets": [{
					"type": "diagram",
					"title": "Checkout request sequence",
					"mermaid": "sequenceDiagram\n  API->>DB: Fetch order\n  %% observe-id: dangling\n",
					"bindings": [{"target": "dangling", "query": "orders_lookup_p95"}]
				}]
			}]
		}]
	}`
	code, body := put("", new(int64(1)), danglingAnnotationDoc)
	require.Equal(t, http.StatusUnprocessableEntity, code, body)
	assert.Contains(t, body, "mermaid")

	rec := doDashboardHTTP(t, handler, http.MethodGet, path, cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var record dashboardRecord
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &record))
	assert.Equal(t, int64(1), record.Revision)
	assert.Equal(t, dashboard.WidgetType("diagram"), record.Document.Sections[0].Rows[0].Widgets[0].Type)
}
