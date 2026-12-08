// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegressionScrapeRequiresMandatoryAllowWithoutWildcards(t *testing.T) {
	env := stubEnv(map[string]string{
		"OBSERVE_SCOUT_PROJECT_KEY": testProjectKey,
	})

	cases := []struct {
		name     string
		yaml     string
		wantText []string
	}{
		{
			name: "missing allow fails naming target",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  scrape:
    - name: postgres
      url: http://127.0.0.1:9187/metrics
`,
			wantText: []string{"allow", "postgres"},
		},
		{
			name: "empty allow list fails naming target",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  scrape:
    - name: redis
      url: http://127.0.0.1:9121/metrics
      allow: []
`,
			wantText: []string{"allow", "redis"},
		},
		{
			name: "wildcard in allow fails naming target",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  scrape:
    - name: postgres
      url: http://127.0.0.1:9187/metrics
      allow: ["pg_*"]
`,
			wantText: []string{"wildcard", "postgres"},
		},
		{
			name: "wildcard in keep_labels fails naming target",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  scrape:
    - name: postgres
      url: http://127.0.0.1:9187/metrics
      allow: [pg_up]
      keep_labels: ["*"]
`,
			wantText: []string{"keep_labels", "wildcard", "postgres"},
		},
		{
			name: "reserved semantic attribute in keep_labels fails naming target",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  scrape:
    - name: postgres
      url: http://127.0.0.1:9187/metrics
      allow: [pg_up]
      keep_labels: [datname, service]
`,
			wantText: []string{"keep_labels", "service", "postgres"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml), env, stubHostname("box-01"))
			require.Error(t, err)
			for _, snippet := range tc.wantText {
				assert.Contains(t, err.Error(), snippet)
			}
		})
	}
}

func TestDefaultPackagedConfigHasNoScrapeEntry(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "valid.yaml"))
	require.NoError(t, err)

	cfg, err := Parse(raw, stubEnv(map[string]string{
		"OBSERVE_SCOUT_PROJECT_KEY": testProjectKey,
	}), stubHostname("box-01"))
	require.NoError(t, err)
	assert.Empty(t, cfg.Metrics.Scrape, "default packaged config must not ship any scrape target")
}
