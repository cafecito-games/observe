// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

func TestValidFixturesGoldenJSON(t *testing.T) {
	fixtures := []struct {
		name         string
		yamlFixture  string
		goldenJSON   string
		wantName     string
		wantWidgets  int
		wantSections int
	}{
		{
			name:         "checkout health board",
			yamlFixture:  filepath.Join("testdata", "valid_checkout.yaml"),
			goldenJSON:   filepath.Join("testdata", "valid_checkout.golden.json"),
			wantName:     "checkout-health",
			wantWidgets:  7,
			wantSections: 2,
		},
		{
			name:         "all 16 widget types",
			yamlFixture:  filepath.Join("testdata", "valid_all_widgets.yaml"),
			goldenJSON:   filepath.Join("testdata", "valid_all_widgets.golden.json"),
			wantName:     "all-widgets-board",
			wantWidgets:  17,
			wantSections: 2,
		},
	}

	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			board, err := ParseFile(tc.yamlFixture)
			require.NoError(t, err)
			assert.Equal(t, tc.wantName, board.Dashboard)
			assert.Equal(t, tc.wantWidgets, board.WidgetCount())
			assert.Len(t, board.Sections, tc.wantSections)

			gotJSON, err := CompileJSONIndent(board)
			require.NoError(t, err)

			wantJSON, err := os.ReadFile(tc.goldenJSON)
			require.NoError(t, err)
			assert.JSONEq(t, string(wantJSON), string(gotJSON))
			if !bytes.Equal(wantJSON, gotJSON) {
				t.Fatalf("compiled golden JSON mismatch:\nwant:\n%s\ngot:\n%s", wantJSON, gotJSON)
			}

			// Verify compact JSON also does not HTML-escape threshold operators.
			compactJSON, err := CompileJSON(board)
			require.NoError(t, err)
			assert.NotContains(t, string(compactJSON), `\u003e`)
			assert.NotContains(t, string(compactJSON), `\u003c`)
		})
	}
}

func TestInvalidFixturesFullErrorList(t *testing.T) {
	tests := []struct {
		name       string
		fixture    string
		wantErrors []string
	}{
		{
			name:    "multiple top-level variable query section widget and glance errors",
			fixture: filepath.Join("testdata", "invalid_multi_errors.yaml"),
			wantErrors: []string{
				`testdata/invalid_multi_errors.yaml: version: dashboard version 99 exceeds the highest supported version 1`,
				`testdata/invalid_multi_errors.yaml: dashboard: invalid dashboard name "Bad_Name!" (must match ^[a-z0-9][a-z0-9_-]{0,63}$)`,
				`testdata/invalid_multi_errors.yaml: title: title is required`,
				`testdata/invalid_multi_errors.yaml: range: duration "-5m" must be positive`,
				`testdata/invalid_multi_errors.yaml: refresh: invalid duration "notaduration": time: invalid duration "notaduration"`,
				`testdata/invalid_multi_errors.yaml: variables[0]: variable cannot specify both from and values`,
				`testdata/invalid_multi_errors.yaml: variables[1].name: duplicate variable name "env"`,
				`testdata/invalid_multi_errors.yaml: variables[1].default: default value "qa" is not in values`,
				`testdata/invalid_multi_errors.yaml: queries.bad-query: invalid query name "bad-query" (must match ^[A-Za-z_][A-Za-z0-9_]{0,63}$)`,
				`testdata/invalid_multi_errors.yaml: queries.bad-query.where.region: references undeclared variable "undeclared_var"`,
				`testdata/invalid_multi_errors.yaml: section "overview" row 0 widget 0 (where.env): references undeclared variable "missing_widget_var"`,
				`testdata/invalid_multi_errors.yaml: section "overview" row 0 widget 0 (query): references undeclared query "nonexistent"`,
				`testdata/invalid_multi_errors.yaml: section "overview" (id): duplicate section id "overview"`,
				`testdata/invalid_multi_errors.yaml: section "overview" (title): section title is required`,
				`testdata/invalid_multi_errors.yaml: section "overview" (rows): section must contain at least one row`,
				`testdata/invalid_multi_errors.yaml: glance.sections[0]: references unknown section id "missing-section"`,
				`testdata/invalid_multi_errors.yaml: glance.dim_after: invalid dim_after "25:99" (must be 24-hour HH:MM)`,
				`testdata/invalid_multi_errors.yaml: glance.alert_takeover: invalid alert_takeover "nuclear" (must be none, info, warning, or critical)`,
			},
		},
		{
			name:    "formula parse, operand ref, step/window mismatch, and stacked_area percentile",
			fixture: filepath.Join("testdata", "invalid_formula_mismatch.yaml"),
			wantErrors: []string{
				`testdata/invalid_formula_mismatch.yaml: section "formulas" row 0 widget 0 (formula): invalid formula "q_fast + (": unexpected end of formula at position 10`,
				`testdata/invalid_formula_mismatch.yaml: section "formulas" row 0 widget 1 (formula): formula must reference at least one declared query`,
				`testdata/invalid_formula_mismatch.yaml: section "formulas" row 0 widget 2 (formula): references undeclared query or formula "unknown_q"`,
				`testdata/invalid_formula_mismatch.yaml: section "formulas" row 0 widget 3 (formula): queries feeding formula resolve to different steps (q_fast=1m0s, q_slow=5m0s)`,
				`testdata/invalid_formula_mismatch.yaml: section "formulas" row 0 widget 3 (formula): queries feeding formula resolve to different windows (q_fast=1h0m0s, q_slow=2h0m0s)`,
				`testdata/invalid_formula_mismatch.yaml: section "formulas" row 0 widget 4 (formula): stacked_area formula references query "q_p99" with percentile aggregation "p99"; only sum, count, and rate are additive`,
			},
		},
		{
			name:    "layout heights, spans, and log_stream cap",
			fixture: filepath.Join("testdata", "invalid_layout_and_caps.yaml"),
			wantErrors: []string{
				`testdata/invalid_layout_and_caps.yaml: section "layout" row 0 (height): invalid row height "gigantic" (must be compact, medium, or tall)`,
				`testdata/invalid_layout_and_caps.yaml: section "layout" row 0 (widgets): row must contain at least one widget`,
				`testdata/invalid_layout_and_caps.yaml: section "layout" row 1 widget 0 (span): span 0 must be between 1 and 12`,
				`testdata/invalid_layout_and_caps.yaml: section "layout" row 1 widget 1 (span): span 13 must be between 1 and 12`,
				`testdata/invalid_layout_and_caps.yaml: section "layout" row 2 (span): declared spans sum to 13, exceeding 12 columns`,
				`testdata/invalid_layout_and_caps.yaml: section "layout" row 3 (span): remaining 1 columns cannot give at least 1 column to each of 2 widgets without a declared span`,
				`testdata/invalid_layout_and_caps.yaml: section "streams" row 0 widget 2 (type): exceeds maximum of 2 log_stream widgets per dashboard`,
			},
		},
		{
			name:    "widget type-specific and option validation rules",
			fixture: filepath.Join("testdata", "invalid_widgets.yaml"),
			wantErrors: []string{
				`testdata/invalid_widgets.yaml: section "widgets" row 0 widget 0 (type): unsupported widget type "unknown_widget"`,
				`testdata/invalid_widgets.yaml: section "widgets" row 0 widget 1 (type): widget type is required`,
				`testdata/invalid_widgets.yaml: section "widgets" row 0 widget 2 (of): meter widget requires a positive denominator in of`,
				`testdata/invalid_widgets.yaml: section "widgets" row 0 widget 3 (agg): stacked_area does not allow percentile aggregation "p99"; only sum, count, and rate are additive`,
				`testdata/invalid_widgets.yaml: section "widgets" row 1 widget 0 (agg): quantile_band widget uses aggs (a list of quantiles) rather than a single agg`,
				`testdata/invalid_widgets.yaml: section "widgets" row 1 widget 0 (aggs[0]): quantile_band aggregation "avg" must be a percentile (p50, p90, p95, or p99)`,
				`testdata/invalid_widgets.yaml: section "widgets" row 1 widget 0 (aggs): quantile_band aggs must include at least two distinct percentiles`,
				`testdata/invalid_widgets.yaml: section "widgets" row 1 widget 1 (query): histogram widget requires a metric query, but "logs_q" has source logs`,
				`testdata/invalid_widgets.yaml: section "widgets" row 1 widget 2 (query): log_volume widget requires a log query, but "lat" is a metric query`,
				`testdata/invalid_widgets.yaml: section "widgets" row 1 widget 3 (query): note widget does not accept query`,
				`testdata/invalid_widgets.yaml: section "widgets" row 1 widget 3 (markdown): note widget requires non-empty markdown`,
				`testdata/invalid_widgets.yaml: section "widgets" row 2 widget 0 (colour_by): critical_above must be greater than or equal to warn_above`,
				`testdata/invalid_widgets.yaml: section "widgets" row 2 widget 0 (threshold.op): invalid threshold operator "!=" (must be >, >=, <, <=, or ==)`,
				`testdata/invalid_widgets.yaml: section "widgets" row 2 widget 1 (states[0]): invalid alert state "broken" (must be firing, pending, or ok)`,
				`testdata/invalid_widgets.yaml: section "widgets" row 2 widget 2 (status): invalid issue status "archived" (must be unresolved, resolved, or ignored)`,
				`testdata/invalid_widgets.yaml: section "widgets" row 2 widget 2 (order_by): invalid order_by "random" (must be events, last_seen, or first_seen)`,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseFile(tc.fixture)
			require.Error(t, err)

			var validationErrs dashboard.ValidationErrors
			require.ErrorAs(t, err, &validationErrs)

			got := make([]string, len(validationErrs))
			for index, item := range validationErrs {
				got[index] = item.Error()
			}
			assert.Equal(t, tc.wantErrors, got)

			if tc.fixture == filepath.Join("testdata", "invalid_multi_errors.yaml") {
				var versionErr *dashboard.UnsupportedVersionError
				require.ErrorAs(t, err, &versionErr)
				assert.Equal(t, 99, versionErr.Version)
				assert.Equal(t, dashboard.LatestVersion, versionErr.MaxVersion)
			}
		})
	}
}

func TestParseYAMLReportsFileLineAndColumn(t *testing.T) {
	tests := []struct {
		name       string
		yaml       string
		wantLine   int
		wantCol    int
		wantSubstr string
	}{
		{
			name:       "empty document",
			yaml:       "   \n\n",
			wantLine:   1,
			wantCol:    1,
			wantSubstr: "empty",
		},
		{
			name:       "non-mapping root",
			yaml:       "- item1\n- item2\n",
			wantLine:   1,
			wantCol:    1,
			wantSubstr: "must be a mapping",
		},
		{
			name: "yaml syntax error with tab indentation",
			yaml: "version: 1\n\tdashboard: bad\n",
			// Tab at column 1 on line 2.
			wantLine:   2,
			wantCol:    1,
			wantSubstr: "found a tab character",
		},
		{
			name: "unknown field reports exact key line and column",
			yaml: strings.Join([]string{
				"version: 1",
				"dashboard: board-a",
				"title: Board A",
				"sections:",
				"  - id: main",
				"    title: Main",
				"    rows:",
				"      - height: compact",
				"        widgets:",
				"          - type: alert_status",
				"            bogus_field: true",
			}, "\n"),
			wantLine:   11,
			wantCol:    13,
			wantSubstr: "field bogus_field not found",
		},
		{
			name: "type mismatch reports line and column",
			yaml: strings.Join([]string{
				"version: not-a-number",
				"dashboard: board-a",
				"title: Board A",
			}, "\n"),
			wantLine:   1,
			wantCol:    10,
			wantSubstr: "cannot unmarshal",
		},
		{
			name: "duplicate mapping key reports line and column",
			yaml: strings.Join([]string{
				"version: 1",
				"dashboard: board-a",
				"title: First",
				"title: Second",
			}, "\n"),
			wantLine:   4,
			wantCol:    1,
			wantSubstr: `duplicate key "title"`,
		},
		{
			name: "multiple yaml documents rejected with location",
			yaml: strings.Join([]string{
				"version: 1",
				"dashboard: board-a",
				"title: Board A",
				"---",
				"version: 1",
			}, "\n"),
			wantLine:   4,
			wantCol:    1,
			wantSubstr: "multiple YAML documents are not supported",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			const fileName = "dashboards/broken.yaml"
			_, err := ParseYAML(fileName, []byte(tc.yaml))
			require.Error(t, err)

			var parseErrs ParseErrors
			require.ErrorAs(t, err, &parseErrs)
			require.NotEmpty(t, parseErrs)

			first := parseErrs[0]
			assert.Equal(t, fileName, first.File)
			assert.Equal(t, tc.wantLine, first.Line)
			assert.Equal(t, tc.wantCol, first.Column)
			assert.Contains(t, first.Message, tc.wantSubstr)
			assert.Contains(t, first.Error(), fileName)
			assert.Contains(t, first.Error(), "line ")
			assert.Contains(t, first.Error(), "column ")
		})
	}
}

func TestLoadPath(t *testing.T) {
	validBytes, err := os.ReadFile(filepath.Join("testdata", "valid_checkout.yaml"))
	require.NoError(t, err)

	t.Run("single file", func(t *testing.T) {
		path := filepath.Join("testdata", "valid_checkout.yaml")
		loaded, loadErr := LoadPath(path)
		require.NoError(t, loadErr)
		require.Len(t, loaded, 1)
		assert.Equal(t, path, loaded[0].File)
		assert.Equal(t, "checkout-health", loaded[0].Dashboard.Dashboard)
		assert.NotEmpty(t, loaded[0].JSON)
	})

	t.Run("directory loads sorted *.yaml files and ignores non-yaml", func(t *testing.T) {
		dir := t.TempDir()
		boardB := strings.Replace(string(validBytes), "dashboard: checkout-health", "dashboard: payments-health", 1)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "b.yaml"), []byte(boardB), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "a.yaml"), validBytes, 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("ignored"), 0o600))
		require.NoError(t, os.Mkdir(filepath.Join(dir, "nested.yaml"), 0o700))

		loaded, loadErr := LoadPath(dir)
		require.NoError(t, loadErr)
		require.Len(t, loaded, 2)
		assert.Equal(t, filepath.Join(dir, "a.yaml"), loaded[0].File)
		assert.Equal(t, "checkout-health", loaded[0].Dashboard.Dashboard)
		assert.Equal(t, filepath.Join(dir, "b.yaml"), loaded[1].File)
		assert.Equal(t, "payments-health", loaded[1].Dashboard.Dashboard)
	})

	t.Run("missing path fails closed", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist.yaml")
		_, loadErr := LoadPath(missing)
		require.Error(t, loadErr)
		assert.Contains(t, loadErr.Error(), missing)
	})

	t.Run("directory with no *.yaml files fails closed", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hello"), 0o600))
		_, loadErr := LoadPath(dir)
		require.Error(t, loadErr)
		assert.ErrorIs(t, loadErr, ErrNoDashboardFiles)
	})

	t.Run("duplicate dashboard name across two files fails closed before submission", func(t *testing.T) {
		dir := t.TempDir()
		fileA := filepath.Join(dir, "first.yaml")
		fileB := filepath.Join(dir, "second.yaml")
		require.NoError(t, os.WriteFile(fileA, validBytes, 0o600))
		require.NoError(t, os.WriteFile(fileB, validBytes, 0o600))

		_, loadErr := LoadPath(dir)
		require.Error(t, loadErr)
		assert.Contains(t, loadErr.Error(), "duplicate dashboard name")
		assert.Contains(t, loadErr.Error(), "checkout-health")
		assert.Contains(t, loadErr.Error(), fileA)
		assert.Contains(t, loadErr.Error(), fileB)
	})
}

func TestCanonicalYAMLProjectionRoundTrip(t *testing.T) {
	fixtures := []string{
		filepath.Join("testdata", "valid_checkout.yaml"),
		filepath.Join("testdata", "valid_all_widgets.yaml"),
	}

	for _, fixture := range fixtures {
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			original, err := ParseFile(fixture)
			require.NoError(t, err)

			originalJSON, err := CompileJSON(original)
			require.NoError(t, err)

			projectedYAML, err := ProjectJSONToYAML(originalJSON)
			require.NoError(t, err)

			// Re-parse and re-validate projected YAML.
			reparsed, err := ParseYAML("projected.yaml", projectedYAML)
			require.NoError(t, err)

			reparsedJSON, err := CompileJSON(reparsed)
			require.NoError(t, err)
			assert.JSONEq(t, string(originalJSON), string(reparsedJSON))
			if !bytes.Equal(originalJSON, reparsedJSON) {
				t.Fatalf("round-trip JSON mismatch:\nwant:\n%s\ngot:\n%s", originalJSON, reparsedJSON)
			}

			// Projection itself is deterministic across repeated projections.
			projectedAgain, err := ProjectJSONToYAML(reparsedJSON)
			require.NoError(t, err)
			assert.YAMLEq(t, string(projectedYAML), string(projectedAgain))
			if !bytes.Equal(projectedYAML, projectedAgain) {
				t.Fatalf("canonical YAML projection is not deterministic:\nfirst:\n%s\nsecond:\n%s", projectedYAML, projectedAgain)
			}
		})
	}
}

func TestSharedUnknownFieldsYAMLJSONSemanticEquivalence(t *testing.T) {
	yamlBytes, err := os.ReadFile(filepath.Join("testdata", "valid_unknown_fields.yaml"))
	require.NoError(t, err)
	wantJSONBytes, err := os.ReadFile(filepath.Join("testdata", "valid_unknown_fields.golden.json"))
	require.NoError(t, err)

	// Strictly-known CLI parser still rejects unknown fields.
	_, err = ParseYAML("valid_unknown_fields.yaml", yamlBytes)
	require.Error(t, err)

	// Generic YAML -> JSON -> YAML -> JSON semantic round-trip preserves unknown additive fields.
	var decoded map[string]any
	require.NoError(t, yaml.Unmarshal(yamlBytes, &decoded))

	compiledJSON, err := json.Marshal(decoded)
	require.NoError(t, err)
	assert.JSONEq(t, string(wantJSONBytes), string(compiledJSON))

	var projectedBuf bytes.Buffer
	encoder := yaml.NewEncoder(&projectedBuf)
	encoder.SetIndent(2)
	require.NoError(t, encoder.Encode(decoded))
	require.NoError(t, encoder.Close())

	var reparsed map[string]any
	require.NoError(t, yaml.Unmarshal(projectedBuf.Bytes(), &reparsed))
	reparsedJSON, err := json.Marshal(reparsed)
	require.NoError(t, err)
	assert.JSONEq(t, string(wantJSONBytes), string(reparsedJSON))
}

func TestHistogramModeYAMLRoundTripAndRejections(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	validCDF := `version: 1
dashboard: latency-cdf
title: Latency CDF
project: checkout-api
sections:
  - id: latency
    title: Latency
    rows:
      - height: medium
        widgets:
          - type: histogram
            title: Request duration CDF
            metric: http.request.duration_ms
            histogram_mode: cdf
            unit: ms
            threshold:
              op: ">"
              value: 50
              label: SLO 50ms
`
	board, err := ParseYAML("latency-cdf.yaml", []byte(validCDF))
	require.NoError(t, err)

	compiledJSON, err := CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(compiledJSON), `"histogram_mode":"cdf"`)

	projectedYAML, err := ProjectJSONToYAML(compiledJSON)
	require.NoError(t, err)
	assert.Contains(t, string(projectedYAML), "histogram_mode: cdf")

	reparsed, err := ParseYAML("projected.yaml", projectedYAML)
	require.NoError(t, err)
	reparsedJSON, err := CompileJSON(reparsed)
	require.NoError(t, err)
	assert.JSONEq(t, string(compiledJSON), string(reparsedJSON))
	assert.True(t, bytes.Equal(compiledJSON, reparsedJSON), "canonical JSON must be byte-identical after YAML round-trip")

	invalidCases := []struct {
		name      string
		yaml      string
		errSubstr string
	}{
		{
			name: "invalid enum value",
			yaml: `version: 1
dashboard: bad-mode
title: Bad Mode
sections:
  - id: s1
    title: S1
    rows:
      - height: medium
        widgets:
          - type: histogram
            metric: http.latency_ms
            histogram_mode: invalid
`,
			errSubstr: "histogram_mode",
		},
		{
			name: "non-string histogram_mode value",
			yaml: `version: 1
dashboard: bad-type
title: Bad Type
sections:
  - id: s1
    title: S1
    rows:
      - height: medium
        widgets:
          - type: histogram
            metric: http.latency_ms
            histogram_mode: 123
`,
			errSubstr: "histogram_mode",
		},
		{
			name: "histogram_mode on stat widget",
			yaml: `version: 1
dashboard: wrong-widget
title: Wrong Widget
sections:
  - id: s1
    title: S1
    rows:
      - height: medium
        widgets:
          - type: stat
            metric: http.requests
            histogram_mode: cdf
`,
			errSubstr: "histogram_mode is only supported on histogram widgets",
		},
		{
			name: "explicit null histogram_mode",
			yaml: `version: 1
dashboard: null-mode
title: Null Mode
sections:
  - id: latency
    title: Latency
    rows:
      - height: medium
        widgets:
          - type: note
            markdown: ok
          - type: histogram
            metric: http.latency_ms
            histogram_mode: null
`,
			errSubstr: `explicit null histogram_mode.yaml: line 14, column 13: section "latency" row 0 widget 1 (histogram_mode): histogram_mode must be a string ("bars" or "cdf"), not null`,
		},
		{
			name: "explicit null histogram_mode via YAML merge key",
			yaml: `version: 1
dashboard: merge-null-mode
title: Merge Null Mode
queries:
  defaults: &hist_defaults
    metric: http.latency_ms
    histogram_mode: null
sections:
  - id: latency
    title: Latency
    rows:
      - height: medium
        widgets:
          - type: histogram
            <<: *hist_defaults
`,
			errSubstr: `section "latency" row 0 widget 0 (histogram_mode): histogram_mode must be a string ("bars" or "cdf"), not null`,
		},
		{
			name: "empty string histogram_mode",
			yaml: `version: 1
dashboard: empty-mode
title: Empty Mode
sections:
  - id: s1
    title: S1
    rows:
      - height: medium
        widgets:
          - type: histogram
            metric: http.latency_ms
            histogram_mode: ""
`,
			errSubstr: "histogram_mode",
		},
	}

	for _, testCase := range invalidCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, parseErr := ParseYAML(testCase.name+".yaml", []byte(testCase.yaml))
			require.Error(t, parseErr)
			assert.Contains(t, parseErr.Error(), testCase.errSubstr)
		})
	}
}
