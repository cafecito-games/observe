// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProjectsCommand_DisplaysSystemProjectFlag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/projects", r.URL.Path)
		assert.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"projects":[{"id":"1","slug":"game-server","strip_ip":true,"github_configured":false},{"id":"0","slug":"observe","system":true,"strip_ip":true,"github_configured":false}]}`))
	}))
	t.Cleanup(srv.Close)

	code, stdout, stderr := execCLI(t, "projects", "--url", srv.URL, "--token", "test-token")
	require.Equal(t, exitCodeOK, code, "stderr: %s", stderr)
	assert.Contains(t, stdout, "SYSTEM")
	assert.Contains(t, stdout, "observe")
	assert.Contains(t, stdout, "true")

	code, stdout, stderr = execCLI(t, "projects", "--url", srv.URL, "--token", "test-token", "--json")
	require.Equal(t, exitCodeOK, code, "stderr: %s", stderr)
	var decoded []cliProjectSummary
	require.NoError(t, json.Unmarshal([]byte(stdout), &decoded))
	require.Len(t, decoded, 2)
	assert.False(t, decoded[0].System)
	assert.True(t, decoded[1].System)
	assert.Equal(t, "observe", decoded[1].Slug)
}
