// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLintIsSilentForFormulaWithoutDivision(t *testing.T) {
	board := validBaseDashboard()
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Formula: "errors + total",
		Agg:     "sum",
	})
	require.NoError(t, board.Validate())
	assert.Empty(t, board.Lint())
}

func TestLintIsSilentWhenDivisionFormulaCarriesAUnit(t *testing.T) {
	board := validBaseDashboard()
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Formula: "errors / total * 100",
		Agg:     "sum",
		Unit:    "%",
	})
	require.NoError(t, board.Validate())
	assert.Empty(t, board.Lint())
}

func TestLintOnValidBaseBoardIsSilent(t *testing.T) {
	assert.Empty(t, validBaseDashboard().Lint())
}

func TestLintWarningsRenderEveryFinding(t *testing.T) {
	warnings := ValidationWarnings{
		{SectionID: "overview", Field: "unit", Message: "first"},
		{Field: "unit", Message: "second"},
	}
	assert.Equal(t, "section \"overview\" (unit): first\nunit: second", warnings.String())
}

func TestLintWarnsThroughNamedFormula(t *testing.T) {
	board := validBaseDashboard()
	board.Formulas = map[string]string{"error_rate": "errors / total * 100"}
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Formula: "error_rate",
		Agg:     "sum",
	})
	require.NoError(t, board.Validate())

	warnings := board.Lint()
	require.Len(t, warnings, 1)
	assert.Equal(t, "unit", warnings[0].Field)
}

func TestLintWarnsWhenFormulaDividesWithoutUnit(t *testing.T) {
	board := validBaseDashboard()
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Title:   "Error rate",
		Formula: "errors / total * 100",
		Agg:     "sum",
	})
	require.NoError(t, board.Validate())

	warnings := board.Lint()
	require.Len(t, warnings, 1)
	assert.Equal(t, "overview", warnings[0].SectionID)
	assert.Equal(t, 0, *warnings[0].RowIndex)
	assert.Equal(t, 1, *warnings[0].WidgetIndex)
	assert.Equal(t, "unit", warnings[0].Field)
	assert.Contains(t, warnings[0].Message, "formula divides but no unit is set")
	assert.Contains(t, warnings[0].String(), "overview")
}

func TestLintMetricTierRetentionWarnings(t *testing.T) {
	t.Run("range 8760h with step 5m warns assuming default retentions", func(t *testing.T) {
		board := validBaseDashboard()
		board.Range = "8760h"
		board.Sections[0].Rows[0].Widgets = []Widget{{
			Type:   WidgetTypeTimeseries,
			Title:  "Yearly errors",
			Metric: "api.errors",
			Agg:    "sum",
			Step:   "5m",
		}}
		require.NoError(t, board.Validate())

		warnings := board.Lint()
		require.Len(t, warnings, 1)
		assert.Equal(t, "step", warnings[0].Field)
		assert.Contains(t, warnings[0].Message, "default")
		assert.Contains(t, warnings[0].Message, "1h")
	})

	t.Run("range 8760h with step 24h or 1h produces no warning", func(t *testing.T) {
		for _, step := range []string{"24h", "1h"} {
			board := validBaseDashboard()
			board.Range = "8760h"
			board.Sections[0].Rows[0].Widgets = []Widget{{
				Type:   WidgetTypeTimeseries,
				Title:  "Yearly errors",
				Metric: "api.errors",
				Agg:    "sum",
				Step:   step,
			}}
			require.NoError(t, board.Validate())
			assert.Empty(t, board.Lint(), "step=%s should not warn for 8760h range", step)
		}
	})

	t.Run("range 12000h with step 1h warns requiring 24h while step 24h is silent", func(t *testing.T) {
		board := validBaseDashboard()
		board.Range = "12000h"
		board.Sections[0].Rows[0].Widgets = []Widget{{
			Type:   WidgetTypeTimeseries,
			Metric: "api.errors",
			Agg:    "sum",
			Step:   "1h",
		}}
		require.NoError(t, board.Validate())

		warnings := board.Lint()
		require.Len(t, warnings, 1)
		assert.Contains(t, warnings[0].Message, "24h")
		assert.Contains(t, warnings[0].Message, "default")

		board.Sections[0].Rows[0].Widgets[0].Step = "24h"
		assert.Empty(t, board.Lint())
	})

	t.Run("range exceeding default 1095d warns about covered_from clipping", func(t *testing.T) {
		board := validBaseDashboard()
		board.Range = "43800h" // 5 years
		board.Sections[0].Rows[0].Widgets = []Widget{{
			Type:   WidgetTypeTimeseries,
			Metric: "api.errors",
			Agg:    "sum",
			Step:   "24h",
		}}
		require.NoError(t, board.Validate())

		warnings := board.Lint()
		require.Len(t, warnings, 1)
		assert.Contains(t, warnings[0].Message, "1095d")
		assert.Contains(t, warnings[0].Message, "covered_from")
	})

	t.Run("logs widget with long range and 5m step does not emit metric tier warning", func(t *testing.T) {
		board := validBaseDashboard()
		board.Range = "8760h"
		board.Sections[0].Rows[0].Widgets = []Widget{{
			Type: WidgetTypeLogVolume,
			Step: "5m",
		}}
		require.NoError(t, board.Validate())
		assert.Empty(t, board.Lint())
	})

	t.Run("named query step and range inheritance triggers warning", func(t *testing.T) {
		board := validBaseDashboard()
		board.Queries["yearly"] = NamedQuery{
			Metric: "api.latency",
			Range:  "8760h",
			Step:   "5m",
		}
		board.Sections[0].Rows[0].Widgets = []Widget{{
			Type:  WidgetTypeTimeseries,
			Query: "yearly",
			Agg:   "avg",
		}}
		require.NoError(t, board.Validate())

		warnings := board.Lint()
		require.Len(t, warnings, 1)
		assert.Equal(t, "step", warnings[0].Field)
	})
}
