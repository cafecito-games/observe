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

func TestFunnelPublication(t *testing.T) {
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("funnel") {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()

	const path = "/v1/dashboards/checkout-conversion"
	const validDocument = `{
		"version": 1,
		"dashboard": "checkout-conversion",
		"title": "Checkout conversion",
		"project": "checkout-api",
		"queries": {
			"checkout_cart": {"metric": "checkout.stage.cart", "agg": "sum"},
			"checkout_shipping": {"metric": "checkout.stage.shipping", "agg": "sum"},
			"checkout_paid": {"metric": "checkout.stage.paid", "agg": "sum"}
		},
		"sections": [{
			"id": "conversion",
			"title": "Checkout conversion",
			"rows": [{
				"height": "medium",
				"widgets": [{
					"type": "funnel",
					"title": "Checkout funnel",
					"unit": "users",
					"funnel_layout": "vertical",
					"steps": [
						{"id": "cart", "label": "Cart viewed", "query": "checkout_cart"},
						{"id": "shipping", "label": "Shipping entered", "query": "checkout_shipping"},
						{"id": "paid", "label": "Payment succeeded", "query": "checkout_paid"}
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

	// Semantic validation error (422) must preserve revision 1.
	const duplicateIDDocument = `{
		"version": 1,
		"dashboard": "checkout-conversion",
		"title": "Checkout conversion",
		"project": "checkout-api",
		"queries": {
			"checkout_cart": {"metric": "checkout.stage.cart", "agg": "sum"},
			"checkout_paid": {"metric": "checkout.stage.paid", "agg": "sum"}
		},
		"sections": [{
			"id": "conversion",
			"title": "Checkout conversion",
			"rows": [{
				"height": "medium",
				"widgets": [{
					"type": "funnel",
					"steps": [
						{"id": "cart", "label": "Cart viewed", "query": "checkout_cart"},
						{"id": "cart", "label": "Payment succeeded", "query": "checkout_paid"}
					]
				}]
			}]
		}]
	}`
	code, body := put("", new(int64(1)), duplicateIDDocument)
	require.Equal(t, http.StatusUnprocessableEntity, code, body)
	assert.Contains(t, body, "steps[1].id")

	// Malformed JSON with null steps must fail closed with 400 and leave revision 1 intact.
	const nullStepsDocument = `{
		"version": 1,
		"dashboard": "checkout-conversion",
		"title": "Checkout conversion",
		"sections": [{
			"id": "conversion",
			"title": "Checkout conversion",
			"rows": [{
				"height": "medium",
				"widgets": [{
					"type": "funnel",
					"steps": null
				}]
			}]
		}]
	}`
	code, body = put("?dry_run=true", new(int64(1)), nullStepsDocument)
	require.Equal(t, http.StatusBadRequest, code, body)
	assert.Contains(t, body, "steps")

	// Stored revision 1 must remain intact and round-trip cleanly.
	rec := doDashboardHTTP(t, handler, http.MethodGet, path, cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var record dashboardRecord
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &record))
	assert.Equal(t, int64(1), record.Revision)
	assert.Equal(t, dashboard.WidgetType("funnel"), record.Document.Sections[0].Rows[0].Widgets[0].Type)
}
