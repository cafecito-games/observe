// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestServiceGraphFixtures(t *testing.T) {
	for _, name := range []string{"success", "empty", "error"} {
		t.Run(name, func(t *testing.T) {
			body, err := os.ReadFile("testdata/service_graph/" + name + ".json")
			require.NoError(t, err)
			from := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
			query := ServiceGraphQuery{Project: "game-server", From: from, To: from.Add(10 * time.Second), Limit: 20}
			if name == "error" {
				query.Limit = 201
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/traces/service-graph" || r.URL.Query().Get("project") != "game-server" || r.URL.Query().Get("from") != from.Format(time.RFC3339Nano) || r.URL.Query().Get("to") != query.To.Format(time.RFC3339Nano) || r.Header.Get("Authorization") != "Bearer token" {
					t.Error("unexpected request", r.URL)
				}
				if name == "error" {
					w.WriteHeader(http.StatusBadRequest)
				}
				_, _ = w.Write(body)
			}))
			defer server.Close()
			graph, err := New(server.URL, "token").QueryServiceGraph(t.Context(), query)
			if name == "error" {
				var apiErr *APIError
				require.ErrorAs(t, err, &apiErr)
				require.ErrorContains(t, err, "limit")
				return
			}
			require.NoError(t, err)
			require.True(t, graph.SamplingUnknown)
			if name == "empty" {
				require.Empty(t, graph.Edges)
				return
			}
			require.Len(t, graph.Edges, 2)
			require.InDelta(t, 0.5, *graph.Edges[0].ErrorFraction, 1e-9)
			require.Nil(t, graph.Edges[1].P95Ms)
			require.Equal(t, "1", graph.Edges[0].Examples[0].ProjectID)
		})
	}
}
