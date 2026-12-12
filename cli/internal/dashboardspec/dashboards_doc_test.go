// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/cli/internal/dashboardspec"
	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

func extractMarkedYAML(t *testing.T, doc, startMarker, endMarker string) string {
	t.Helper()

	startIdx := strings.Index(doc, startMarker)
	require.NotEqual(t, -1, startIdx, "missing start marker %s", startMarker)
	afterStart := doc[startIdx+len(startMarker):]
	endIdx := strings.Index(afterStart, endMarker)
	require.NotEqual(t, -1, endIdx, "missing end marker %s", endMarker)

	snippet := strings.TrimSpace(afterStart[:endIdx])
	snippet = strings.TrimPrefix(snippet, "```yaml")
	snippet = strings.TrimSuffix(strings.TrimSpace(snippet), "```")
	return strings.TrimSpace(snippet)
}

func TestExampleDashboardsYAMLParsesAndMatchesDoc(t *testing.T) {
	examplePath := filepath.Join("..", "..", "..", "server", "configs", "dashboards.example.yaml")
	exampleBytes, err := os.ReadFile(examplePath)
	require.NoError(t, err)

	board, err := dashboardspec.ParseFile(examplePath)
	require.NoError(t, err, "server/configs/dashboards.example.yaml must parse and validate cleanly")

	compiled, err := dashboardspec.CompileJSON(board)
	require.NoError(t, err)

	projected, err := dashboardspec.ProjectJSONToYAML(compiled)
	require.NoError(t, err)
	reparsed, err := dashboardspec.ParseYAML("projected.yaml", projected)
	require.NoError(t, err, "canonical YAML projection of dashboards.example.yaml must re-validate cleanly")
	assert.Equal(t, board, reparsed)

	assert.Equal(t, dashboard.LatestVersion, board.Version)
	assert.Equal(t, "checkout-health", board.Dashboard)
	assert.Equal(t, "Checkout health", board.Title)
	assert.Equal(t, "checkout-api", board.Project)
	assert.Equal(t, 7, board.WidgetCount())
	require.NotNil(t, board.Glance, "dashboards.example.yaml must include a glance block")
	assert.Equal(t, []string{"overview"}, board.Glance.Sections)
	assert.Equal(t, "22:00", board.Glance.DimAfter)
	assert.Equal(t, dashboard.AlertTakeoverCritical, board.Glance.AlertTakeover)

	hasDimensionVar := false
	hasValuesVar := false
	for _, variable := range board.Variables {
		if variable.From == dashboard.VariableSourceDimension {
			hasDimensionVar = true
		}
		if len(variable.Values) > 0 {
			hasValuesVar = true
		}
	}
	assert.True(t, hasDimensionVar, "dashboards.example.yaml must exercise a from: dimension variable")
	assert.True(t, hasValuesVar, "dashboards.example.yaml must exercise an explicit values variable")

	hasCollapsedSection := false
	hasFormula := false
	hasSpan := false
	hasThreshold := false
	hasColourBy := false
	hasNote := false
	hasNamedFormulaReference := false
	hasAggOrder := false
	for _, section := range board.Sections {
		if section.Collapsed {
			hasCollapsedSection = true
		}
		for _, row := range section.Rows {
			for _, widget := range row.Widgets {
				if widget.Formula != "" {
					hasFormula = true
					if _, named := board.Formulas[widget.Formula]; named {
						hasNamedFormulaReference = true
					}
				}
				if widget.AggOrder != "" {
					hasAggOrder = true
				}
				if widget.Span != nil {
					hasSpan = true
				}
				if widget.Threshold != nil {
					hasThreshold = true
				}
				if widget.ColourBy != nil {
					hasColourBy = true
				}
				if widget.Type == dashboard.WidgetTypeNote {
					hasNote = true
				}
			}
		}
	}
	assert.Len(t, board.Sections, 2)
	assert.True(t, hasCollapsedSection, "dashboards.example.yaml must exercise a collapsed section")
	assert.True(t, hasFormula, "dashboards.example.yaml must exercise a formula widget")
	assert.True(t, hasSpan, "dashboards.example.yaml must exercise an explicit span")
	assert.True(t, hasThreshold, "dashboards.example.yaml must exercise a chart threshold")
	assert.True(t, hasColourBy, "dashboards.example.yaml must exercise colour_by")
	assert.True(t, hasNote, "dashboards.example.yaml must exercise a note widget")
	assert.NotEmpty(t, board.Formulas, "dashboards.example.yaml must exercise a named formula")
	assert.True(t, hasNamedFormulaReference, "dashboards.example.yaml must reference a formula by name")
	assert.True(t, hasAggOrder, "dashboards.example.yaml must exercise agg_order")

	docBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "dashboards.md"))
	require.NoError(t, err)
	docText := string(docBytes)

	for _, field := range []string{"`formulas`", "`agg_order`", "Named formulas", "Aggregation order"} {
		assert.Contains(t, docText, field, "docs/dashboards.md must document %s", field)
	}

	docSnippet := extractMarkedYAML(t, docText, "<!-- example-dashboards-yaml:start -->", "<!-- example-dashboards-yaml:end -->")
	assert.Equal(t, strings.TrimSpace(string(exampleBytes)), docSnippet, "docs/dashboards.md example YAML must stay in sync with server/configs/dashboards.example.yaml")

	for _, widgetType := range dashboard.AllWidgetTypes() {
		assert.Contains(t, docText, fmt.Sprintf("`%s`", widgetType), "docs/dashboards.md must document widget type %q", widgetType)
	}
}

func TestPostgreSQLExampleDashboardParsesAndProjects(t *testing.T) {
	examplePath := filepath.Join("..", "..", "..", "server", "configs", "dashboards.postgresql.example.yaml")

	board, err := dashboardspec.ParseFile(examplePath)
	require.NoError(t, err, "server/configs/dashboards.postgresql.example.yaml must parse and validate cleanly")

	compiled, err := dashboardspec.CompileJSON(board)
	require.NoError(t, err)

	projected, err := dashboardspec.ProjectJSONToYAML(compiled)
	require.NoError(t, err)

	reparsed, err := dashboardspec.ParseYAML("projected.yaml", projected)
	require.NoError(t, err, "canonical YAML projection of dashboards.postgresql.example.yaml must re-validate cleanly")
	assert.Equal(t, board, reparsed)
	assert.Equal(t, "postgresql-pool", board.Dashboard)
	assert.Empty(t, board.Lint())
}
