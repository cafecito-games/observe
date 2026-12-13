// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func TestServiceGraphHTTP(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Storage.MaxQueryWindow = time.Hour
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	srv, err := New(cfg, store)
	require.NoError(t, err)
	handler := srv.queryHandler()
	get := func(token, query string, code int) string {
		rec := getTracesEndpoint(t, handler, "/v1/traces/service-graph", token, query)
		require.Equal(t, code, rec.Code, rec.Body.String())
		return rec.Body.String()
	}
	const valid = "project=game-server&from=1796774400&to=1796774410"
	get("", valid, http.StatusUnauthorized)
	device := enrollDeviceWithGrants(t, store, "push", []string{model.DeviceGrantAlertPush})
	get(device.Token, valid, http.StatusForbidden)
	query := enrollDeviceWithGrants(t, store, "read", []string{model.DeviceGrantQuery})
	empty := get(query.Token, valid, http.StatusOK)
	require.Contains(t, empty, `"edges":[]`)
	require.Contains(t, empty, `"project_id":"1"`)
	for _, bad := range []string{"", "project=absent", "project=1&from=0&to=3601", "project=1&from=bad", "project=1&from=10&to=10", "project=1&from=11&to=10", valid + "&limit=201", valid + "&project=other", valid + "&limit=-1", valid + "&limit=1&limit=2"} {
		get(cfg.Server.QueryToken, bad, http.StatusBadRequest)
	}
}

func TestServiceGraphFixturesMatchOpenAPI(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	validator := loadOpenAPIContract(t, filepath.Join(root, "api", "openapi.yaml"))
	for name, status := range map[string]int{"success": http.StatusOK, "empty": http.StatusOK, "error": http.StatusBadRequest} {
		body, err := os.ReadFile(filepath.Join(root, "sdk", "go", "client", "testdata", "service_graph", name+".json"))
		require.NoError(t, err)
		var headers http.Header
		if status == http.StatusBadRequest {
			headers = http.Header{"Content-Type": {"application/problem+json"}}
		}
		require.NoError(t, validator.validateJSONResponse(http.MethodGet, "/v1/traces/service-graph", status, headers, body))
	}
}
