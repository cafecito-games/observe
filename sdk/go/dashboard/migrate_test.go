// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGoldenV1FixtureRoundTrip(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "v1_golden.json"))
	require.NoError(t, err)

	board, err := DecodeMigrateAndValidate(raw)
	require.NoError(t, err)

	assert.Equal(t, LatestVersion, board.Version)
	assert.Equal(t, "checkout-health", board.Dashboard)
	assert.Equal(t, "Checkout health", board.Title)
	assert.Equal(t, "checkout-api", board.Project)
	assert.Len(t, board.Variables, 2)
	assert.Len(t, board.Queries, 4)
	assert.Equal(t, map[string]string{"error_rate": "errors / total * 100"}, board.Formulas)
	assert.Len(t, board.Sections, 2)

	errorRateWidget := board.Sections[0].Rows[0].Widgets[1]
	assert.Equal(t, "error_rate", errorRateWidget.Formula)
	assert.Equal(t, AggOrderBefore, errorRateWidget.EffectiveAggOrder())
	assert.Equal(t, AggOrderAfter, board.Sections[0].Rows[0].Widgets[2].AggOrder)
	assert.Equal(t, []string{"overview"}, board.Glance.Sections)

	// Verify row spans resolve cleanly on the golden fixture.
	row0Spans, err := board.Sections[0].Rows[0].ResolveSpans()
	require.NoError(t, err)
	assert.Equal(t, []int{3, 3, 3, 3}, row0Spans)

	row1Spans, err := board.Sections[0].Rows[1].ResolveSpans()
	require.NoError(t, err)
	assert.Equal(t, []int{8, 4}, row1Spans)

	// Round-trip back through JSON and the full migration + validation pipeline.
	reencoded, err := json.Marshal(board)
	require.NoError(t, err)

	roundTripped, err := DecodeMigrateAndValidate(reencoded)
	require.NoError(t, err)
	assert.Equal(t, board, roundTripped)
}

func TestGoldenV1FixtureThroughMultiStepMigrationChain(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "v1_golden.json"))
	require.NoError(t, err)

	var trace []string
	registry, err := NewMigrationRegistry(3, map[int]MigrationFunc{
		1: func(previous Document) (Document, error) {
			trace = append(trace, "v1->v2")
			previous["title"] = previous["title"].(string) + " (v2)"
			previous["version"] = 2
			return previous, nil
		},
		2: func(previous Document) (Document, error) {
			trace = append(trace, "v2->v3")
			previous["title"] = previous["title"].(string) + " (v3)"
			// Deliberately leave version unchanged to verify the registry advances it.
			return previous, nil
		},
	})
	require.NoError(t, err)

	board, err := registry.DecodeMigrateAndValidate(raw)
	require.NoError(t, err)

	assert.Equal(t, []string{"v1->v2", "v2->v3"}, trace)
	assert.Equal(t, 3, board.Version)
	assert.Equal(t, "Checkout health (v2) (v3)", board.Title)
}

func TestMigrationRunsBeforeValidation(t *testing.T) {
	// This v1 document uses a legacy field ("legacy_title") instead of "title"
	// and carries an obsolete key ("deprecated_flag") that strict decoding and
	// validation would reject if migration did not execute first.
	legacyV1 := []byte(`{
		"version": 1,
		"dashboard": "legacy-board",
		"legacy_title": "Migrated Board",
		"deprecated_flag": true,
		"sections": [
			{
				"id": "main",
				"title": "Main",
				"rows": [
					{
						"height": "compact",
						"widgets": [
							{"type": "note", "markdown": "hello"}
						]
					}
				]
			}
		]
	}`)

	registry, err := NewMigrationRegistry(2, map[int]MigrationFunc{
		1: func(previous Document) (Document, error) {
			if legacyTitle, ok := previous["legacy_title"]; ok {
				previous["title"] = legacyTitle
				delete(previous, "legacy_title")
			}
			delete(previous, "deprecated_flag")
			previous["version"] = 2
			return previous, nil
		},
	})
	require.NoError(t, err)

	board, err := registry.DecodeMigrateAndValidate(legacyV1)
	require.NoError(t, err)
	assert.Equal(t, 2, board.Version)
	assert.Equal(t, "Migrated Board", board.Title)

	// If a migrated document is still invalid in its final shape, validation runs
	// on the migrated result and returns every error.
	stillInvalidV1 := []byte(`{
		"version": 1,
		"dashboard": "Bad Name",
		"legacy_title": "",
		"deprecated_flag": true,
		"sections": [
			{
				"id": "main",
				"title": "Main",
				"rows": [
					{
						"height": "compact",
						"widgets": [
							{"type": "note"}
						]
					}
				]
			}
		]
	}`)

	_, err = registry.DecodeMigrateAndValidate(stillInvalidV1)
	assertValidationErrors(t, err, []expectedValidationError{
		{field: "dashboard", contains: "invalid dashboard name"},
		{field: "title", contains: "title is required"},
		{sectionID: "main", rowIndex: new(0), widgetIndex: new(0), field: "markdown", contains: "note widget requires non-empty markdown"},
	})
}

func TestVersionAboveMaximumRejectedNamingMaximum(t *testing.T) {
	futureRaw := []byte(`{
		"version": 2,
		"dashboard": "future-board",
		"title": "Future",
		"sections": []
	}`)

	_, err := DecodeMigrateAndValidate(futureRaw)
	require.Error(t, err)

	var unsupported *UnsupportedVersionError
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, 2, unsupported.Version)
	assert.Equal(t, LatestVersion, unsupported.MaxVersion)
	assert.Contains(t, err.Error(), "highest supported version 1")

	_, err = Migrate(Document{"version": 99})
	require.Error(t, err)
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, 99, unsupported.Version)
	assert.Equal(t, LatestVersion, unsupported.MaxVersion)
	assert.Contains(t, err.Error(), "1")
}

func TestMigrateDoesNotMutateInputDocument(t *testing.T) {
	registry, err := NewMigrationRegistry(2, map[int]MigrationFunc{
		1: func(previous Document) (Document, error) {
			previous["title"] = "changed"
			nested := previous["glance"].(map[string]any)
			nested["dim_after"] = "23:00"
			previous["version"] = 2
			return previous, nil
		},
	})
	require.NoError(t, err)

	input := Document{
		"version": 1,
		"title":   "original",
		"glance": map[string]any{
			"dim_after": "22:00",
		},
	}

	migrated, err := registry.Migrate(input)
	require.NoError(t, err)

	assert.Equal(t, 1, input["version"])
	assert.Equal(t, "original", input["title"])
	assert.Equal(t, "22:00", input["glance"].(map[string]any)["dim_after"])

	assert.Equal(t, 2, migrated["version"])
	assert.Equal(t, "changed", migrated["title"])
	assert.Equal(t, "23:00", migrated["glance"].(map[string]any)["dim_after"])
}

func TestMigrateInvalidInputsAndVersions(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		errSubstr string
	}{
		{name: "empty body", raw: "", errSubstr: "empty"},
		{name: "array root", raw: "[]", errSubstr: "must be an object"},
		{name: "null root", raw: "null", errSubstr: "must be an object"},
		{name: "malformed json", raw: "{not json", errSubstr: "decode dashboard JSON"},
		{name: "trailing json token", raw: `{"version":1}{"version":1}`, errSubstr: "unexpected trailing data"},
		{name: "missing version", raw: `{"dashboard":"ok","title":"Ok","sections":[]}`, errSubstr: "version is required"},
		{name: "zero version", raw: `{"version":0}`, errSubstr: "positive integer"},
		{name: "negative version", raw: `{"version":-1}`, errSubstr: "positive integer"},
		{name: "fractional version", raw: `{"version":1.5}`, errSubstr: "positive integer"},
		{name: "string version", raw: `{"version":"1"}`, errSubstr: "positive integer"},
		{name: "unknown top-level field rejected fail-closed", raw: `{"version":1,"dashboard":"ok","title":"Ok","mystery":true,"sections":[]}`, errSubstr: "unknown field"},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := DecodeMigrateAndValidate([]byte(testCase.raw))
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.errSubstr)
		})
	}
}

func TestMigrationRegistryValidationAndStepErrors(t *testing.T) {
	_, err := NewMigrationRegistry(0, nil)
	require.Error(t, err)

	_, err = NewMigrationRegistry(2, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing migration step from version 1 to 2")

	_, err = NewMigrationRegistry(2, map[int]MigrationFunc{1: nil})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must not be nil")

	_, err = NewMigrationRegistry(1, map[int]MigrationFunc{
		1: func(previous Document) (Document, error) { return previous, nil },
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "out of range")

	failingRegistry, err := NewMigrationRegistry(2, map[int]MigrationFunc{
		1: func(Document) (Document, error) {
			return nil, errors.New("boom")
		},
	})
	require.NoError(t, err)
	_, err = failingRegistry.Migrate(Document{"version": 1})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "boom")

	nilDocRegistry, err := NewMigrationRegistry(2, map[int]MigrationFunc{
		1: func(Document) (Document, error) {
			return nil, nil
		},
	})
	require.NoError(t, err)
	_, err = nilDocRegistry.Migrate(Document{"version": 1})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "returned nil document")

	wrongVersionRegistry, err := NewMigrationRegistry(2, map[int]MigrationFunc{
		1: func(previous Document) (Document, error) {
			previous["version"] = 5
			return previous, nil
		},
	})
	require.NoError(t, err)
	_, err = wrongVersionRegistry.Migrate(Document{"version": 1})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unexpected version 5")
}

func TestDecodeDocumentExposesTheUntypedDocument(t *testing.T) {
	doc, err := DecodeDocument([]byte(`{"version": 2, "dashboard": "probe"}`))
	require.NoError(t, err)
	assert.Equal(t, "probe", doc["dashboard"])

	// Numbers decode as json.Number so a caller can inspect a version without
	// a float round trip.
	number, ok := doc["version"].(json.Number)
	require.True(t, ok, "version should decode as json.Number, got %T", doc["version"])
	assert.Equal(t, "2", number.String())

	for _, invalid := range []string{``, `   `, `[]`, `{`, `{} {}`} {
		_, err := DecodeDocument([]byte(invalid))
		assert.Error(t, err, "input %q must be rejected", invalid)
	}
}

func TestMigrationRegistryValidateUsesItsOwnVersionCeiling(t *testing.T) {
	board := validBaseDashboard()
	board.Version = 2

	registry, err := NewMigrationRegistry(1, nil)
	require.NoError(t, err)
	err = registry.Validate(board)
	require.Error(t, err, "version 2 exceeds a registry whose latest version is 1")
	var unsupported *UnsupportedVersionError
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, 1, unsupported.MaxVersion)

	tolerant, err := NewMigrationRegistry(3, map[int]MigrationFunc{
		1: func(previous Document) (Document, error) { return previous, nil },
		2: func(previous Document) (Document, error) { return previous, nil },
	})
	require.NoError(t, err)
	require.NoError(t, tolerant.Validate(board), "version 2 is within a registry whose latest version is 3")
}

func TestNamePatternIsThePatternIsValidDashboardNameEnforces(t *testing.T) {
	assert.Equal(t, `^[a-z0-9][a-z0-9_-]{0,63}$`, NamePattern)

	compiled, err := regexp.Compile(NamePattern)
	require.NoError(t, err)
	for _, name := range []string{"checkout-health", "a", "a_b-9"} {
		assert.True(t, compiled.MatchString(name))
		assert.True(t, IsValidDashboardName(name))
	}
	for _, name := range []string{"", "-leading", "Upper", "has space"} {
		assert.Equal(t, compiled.MatchString(name), IsValidDashboardName(name), "disagreement on %q", name)
	}
}
