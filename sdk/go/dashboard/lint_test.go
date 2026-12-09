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
