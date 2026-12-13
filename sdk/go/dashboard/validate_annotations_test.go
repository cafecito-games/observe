// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func annotatedTimeseriesBoard(annotations []WidgetAnnotation) Dashboard {
	return Dashboard{
		Version:   LatestVersion,
		Dashboard: "latency-annotated",
		Title:     "Latency Annotated",
		Project:   "prod",
		Queries: map[string]NamedQuery{
			"latency_p99": {
				Source: QuerySourceMetrics,
				Metric: "http.server.duration",
				Agg:    "p99",
			},
			"deploys": {
				Source: QuerySourceLogs,
				Where:  map[string]string{"event_type": "deployment"},
			},
			"incidents": {
				Source: QuerySourceLogs,
				Levels: []string{"error"},
				Where:  map[string]string{"event_type": "incident"},
			},
			"rollbacks": {
				Source: QuerySourceLogs,
				Where:  map[string]string{"event_type": "rollback"},
			},
			"failovers": {
				Source: QuerySourceLogs,
				Where:  map[string]string{"event_type": "failover"},
			},
			"extra_events": {
				Source: QuerySourceLogs,
				Where:  map[string]string{"event_type": "extra"},
			},
		},
		Formulas: map[string]string{
			"latency_double": "latency_p99 * 2",
		},
		Sections: []Section{
			{
				ID:    "overview",
				Title: "Overview",
				Rows: []Row{
					{
						Height: RowHeightMedium,
						Widgets: []Widget{
							{
								Type:        WidgetTypeTimeseries,
								Title:       "API Latency",
								Query:       "latency_p99",
								Annotations: annotations,
							},
						},
					},
				},
			},
		},
	}
}

func TestValidateWidgetAnnotationsValid(t *testing.T) {
	t.Parallel()

	t.Run("one to four sources with omitted and explicit optional fields", func(t *testing.T) {
		t.Parallel()

		board := annotatedTimeseriesBoard([]WidgetAnnotation{
			{
				Query: "deploys",
				Kind:  AnnotationKindDeployment,
			},
			{
				Query:      "incidents",
				Kind:       AnnotationKindIncident,
				Label:      "SEV-1 Incidents",
				LabelField: "attr.title",
				Limit:      120,
			},
			{
				Query:      "rollbacks",
				Kind:       AnnotationKindDeployment,
				LabelField: "release",
				Limit:      MaxAnnotationLimit,
			},
			{
				Query:      "failovers",
				Kind:       AnnotationKindIncident,
				Label:      "Region Failovers",
				LabelField: "server_id",
				Limit:      0,
			},
		})
		require.NoError(t, board.Validate())
	})

	t.Run("all promoted label_field values and nested attr key", func(t *testing.T) {
		t.Parallel()

		for _, field := range []string{"body", "release", "service", "environment", "server_id", "attr.version", "attr.deploy.sha"} {
			board := annotatedTimeseriesBoard([]WidgetAnnotation{
				{
					Query:      "deploys",
					Kind:       AnnotationKindDeployment,
					LabelField: field,
				},
			})
			require.NoError(t, board.Validate(), "expected label_field %q to validate", field)
		}
	})

	t.Run("annotations allowed alongside compare baseline overlay on timeseries", func(t *testing.T) {
		t.Parallel()

		for _, compareMode := range []CompareMode{ComparePreviousWindow, CompareMode("24h")} {
			board := annotatedTimeseriesBoard([]WidgetAnnotation{
				{Query: "deploys", Kind: AnnotationKindDeployment},
			})
			board.Sections[0].Rows[0].Widgets[0].Compare = compareMode
			require.NoError(t, board.Validate(), "expected annotations + compare %q to validate", compareMode)
		}
	})

	t.Run("effective limit defaults to 50 and preserves positive limits", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, DefaultAnnotationLimit, (WidgetAnnotation{}).EffectiveLimit())
		assert.Equal(t, DefaultAnnotationLimit, (WidgetAnnotation{Limit: -5}).EffectiveLimit())
		assert.Equal(t, 25, (WidgetAnnotation{Limit: 25}).EffectiveLimit())
		assert.Equal(t, MaxAnnotationLimit, (WidgetAnnotation{Limit: MaxAnnotationLimit}).EffectiveLimit())
	})
}

func TestValidateWidgetAnnotationsRejected(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		board     Dashboard
		wantField string
		wantMsg   string
	}{
		{
			name: "rejected on stat widget",
			board: func() Dashboard {
				board := annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}})
				board.Sections[0].Rows[0].Widgets[0].Type = WidgetTypeStat
				return board
			}(),
			wantField: "annotations",
			wantMsg:   "annotations is only supported on timeseries widgets",
		},
		{
			name: "rejected on stacked_area widget",
			board: func() Dashboard {
				board := annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}})
				board.Sections[0].Rows[0].Widgets[0].Type = WidgetTypeStackedArea
				board.Sections[0].Rows[0].Widgets[0].Agg = "sum"
				return board
			}(),
			wantField: "annotations",
			wantMsg:   "annotations is only supported on timeseries widgets",
		},
		{
			name: "rejected on note widget",
			board: func() Dashboard {
				board := annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}})
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:        WidgetTypeNote,
					Markdown:    "Runbook",
					Annotations: []WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}},
				}
				return board
			}(),
			wantField: "annotations",
			wantMsg:   "annotations is only supported on timeseries widgets",
		},
		{
			name: "rejected on service_graph widget",
			board: func() Dashboard {
				board := annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}})
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:        WidgetTypeServiceGraph,
					Annotations: []WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}},
				}
				return board
			}(),
			wantField: "annotations",
			wantMsg:   "annotations is only supported on timeseries widgets",
		},
		{
			name: "rejected on table widget",
			board: func() Dashboard {
				board := annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}})
				board.Queries["grouped_latency"] = NamedQuery{
					Source:  QuerySourceMetrics,
					Metric:  "http.server.duration",
					Agg:     "p99",
					GroupBy: []string{"service"},
				}
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:        WidgetTypeTable,
					Columns:     []TableColumn{{ID: "p99", Query: "grouped_latency"}},
					Annotations: []WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}},
				}
				return board
			}(),
			wantField: "annotations",
			wantMsg:   "annotations is only supported on timeseries widgets",
		},
		{
			name: "rejected on state_timeline widget",
			board: func() Dashboard {
				board := annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}})
				val := 1.0
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:        WidgetTypeStateTimeline,
					Query:       "latency_p99",
					StateMap:    []StateMapping{{Label: "OK", Tone: StateToneHealthy, Value: &val}},
					Annotations: []WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}},
				}
				return board
			}(),
			wantField: "annotations",
			wantMsg:   "annotations is only supported on timeseries widgets",
		},
		{
			name: "rejected on status_grid widget",
			board: func() Dashboard {
				board := annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}})
				warn := 0.5
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:        WidgetTypeStatusGrid,
					Query:       "latency_p99",
					GroupBy:     []string{"service"},
					ColourBy:    &ColourThresholds{WarnAbove: &warn},
					Annotations: []WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}},
				}
				return board
			}(),
			wantField: "annotations",
			wantMsg:   "annotations is only supported on timeseries widgets",
		},
		{
			name: "rejected on diagram widget",
			board: func() Dashboard {
				board := annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}})
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:        WidgetTypeDiagram,
					Mermaid:     "flowchart LR\n  A --> B",
					Annotations: []WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}},
				}
				return board
			}(),
			wantField: "annotations",
			wantMsg:   "annotations is only supported on timeseries widgets",
		},
		{
			name: "more than 4 annotation sources",
			board: annotatedTimeseriesBoard([]WidgetAnnotation{
				{Query: "deploys", Kind: AnnotationKindDeployment},
				{Query: "incidents", Kind: AnnotationKindIncident},
				{Query: "rollbacks", Kind: AnnotationKindDeployment},
				{Query: "failovers", Kind: AnnotationKindIncident},
				{Query: "extra_events", Kind: AnnotationKindIncident},
			}),
			wantField: "annotations",
			wantMsg:   "annotations cannot exceed 4 sources per widget",
		},
		{
			name:      "empty query",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "   ", Kind: AnnotationKindDeployment}}),
			wantField: "annotations[0].query",
			wantMsg:   "annotation query is required",
		},
		{
			name:      "undeclared query",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "missing_logs", Kind: AnnotationKindDeployment}}),
			wantField: "annotations[0].query",
			wantMsg:   `references undeclared query "missing_logs"`,
		},
		{
			name:      "formula reference rejected",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "latency_double", Kind: AnnotationKindDeployment}}),
			wantField: "annotations[0].query",
			wantMsg:   `"latency_double" is a formula, not a log query`,
		},
		{
			name:      "metric query reference rejected",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "latency_p99", Kind: AnnotationKindDeployment}}),
			wantField: "annotations[0].query",
			wantMsg:   `annotation query "latency_p99" must have source logs`,
		},
		{
			name: "duplicate query rejected",
			board: annotatedTimeseriesBoard([]WidgetAnnotation{
				{Query: "deploys", Kind: AnnotationKindDeployment},
				{Query: "deploys", Kind: AnnotationKindIncident},
			}),
			wantField: "annotations[1].query",
			wantMsg:   `duplicate annotation query "deploys"`,
		},
		{
			name:      "missing kind",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys"}}),
			wantField: "annotations[0].kind",
			wantMsg:   "annotation kind is required (must be deployment or incident)",
		},
		{
			name:      "unknown kind",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKind("release")}}),
			wantField: "annotations[0].kind",
			wantMsg:   `unsupported annotation kind "release" (must be deployment or incident)`,
		},
		{
			name:      "blank label",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment, Label: "   "}}),
			wantField: "annotations[0].label",
			wantMsg:   "annotation label must not be blank or contain control characters",
		},
		{
			name:      "control char label",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment, Label: "Prod\nDeploys"}}),
			wantField: "annotations[0].label",
			wantMsg:   "annotation label must not be blank or contain control characters",
		},
		{
			name:      "bidi control label",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment, Label: "Deploys\u202E"}}),
			wantField: "annotations[0].label",
			wantMsg:   "annotation label must not be blank or contain control characters",
		},
		{
			name:      "invalid label_field unknown",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment, LabelField: "foo"}}),
			wantField: "annotations[0].label_field",
			wantMsg:   `invalid label_field "foo" (must be body, release, service, environment, server_id, or attr.<key>)`,
		},
		{
			name:      "invalid label_field empty attr key",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment, LabelField: "attr."}}),
			wantField: "annotations[0].label_field",
			wantMsg:   `invalid label_field "attr." (must be body, release, service, environment, server_id, or attr.<key>)`,
		},
		{
			name:      "invalid label_field padded attr key",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment, LabelField: "attr. bad"}}),
			wantField: "annotations[0].label_field",
			wantMsg:   `invalid label_field "attr. bad" (must be body, release, service, environment, server_id, or attr.<key>)`,
		},
		{
			name:      "invalid label_field control char attr key",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment, LabelField: "attr.bad\tkey"}}),
			wantField: "annotations[0].label_field",
			wantMsg:   `invalid label_field "attr.bad\tkey" (must be body, release, service, environment, server_id, or attr.<key>)`,
		},
		{
			name:      "negative limit",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment, Limit: -1}}),
			wantField: "annotations[0].limit",
			wantMsg:   "limit must be non-negative",
		},
		{
			name:      "limit exceeds maximum",
			board:     annotatedTimeseriesBoard([]WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment, Limit: 201}}),
			wantField: "annotations[0].limit",
			wantMsg:   "limit 201 exceeds maximum of 200",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			err := testCase.board.Validate()
			require.Error(t, err)
			var validationErrs ValidationErrors
			require.True(t, errors.As(err, &validationErrs), "expected ValidationErrors, got %T: %v", err, err)

			matched := false
			for _, item := range validationErrs {
				if item.SectionID == "overview" && item.RowIndex != nil && *item.RowIndex == 0 && item.WidgetIndex != nil && *item.WidgetIndex == 0 && item.Field == testCase.wantField && item.Message == testCase.wantMsg {
					matched = true
					break
				}
			}
			assert.True(t, matched, "expected error (%s: %s), got: %v", testCase.wantField, testCase.wantMsg, validationErrs)
		})
	}
}

func TestAnnotationKindStrictUnmarshal(t *testing.T) {
	t.Parallel()

	t.Run("json rejects null and empty string", func(t *testing.T) {
		t.Parallel()

		var annotation WidgetAnnotation
		err := json.Unmarshal([]byte(`{"query":"deploys","kind":null}`), &annotation)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not null")

		err = json.Unmarshal([]byte(`{"query":"deploys","kind":""}`), &annotation)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "must not be empty")

		err = json.Unmarshal([]byte(`{"query":"deploys","kind":"deployment","limit":null}`), &annotation)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "annotation limit must be an integer, not null")

		err = json.Unmarshal([]byte(`{"query":null,"kind":"deployment"}`), &annotation)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "annotation query must be a string, not null")

		err = json.Unmarshal([]byte(`{"query":"deploys","kind":"deployment","label":null}`), &annotation)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "annotation label must be a string, not null")

		err = json.Unmarshal([]byte(`{"query":"deploys","kind":"deployment","label_field":null}`), &annotation)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "annotation label_field must be a string, not null")

		err = json.Unmarshal([]byte(`{"query":"deploys","kind":"deployment","unknown_key":1}`), &annotation)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unknown field")

		err = json.Unmarshal([]byte(`{"query":"deploys","kind":"deployment","limit":200.5}`), &annotation)
		require.Error(t, err)

		var widget Widget
		err = json.Unmarshal([]byte(`{"type":"timeseries","metric":"http.server.duration","annotations":null}`), &widget)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "annotations must be an array, not null")

		err = json.Unmarshal([]byte(`{"type":"timeseries","metric":"http.server.duration","annotations":[null]}`), &widget)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "annotation must be an object, not null")

		var validAnnotation WidgetAnnotation
		require.NoError(t, json.Unmarshal([]byte(`{"query":"deploys","kind":"deployment"}`), &validAnnotation))
		assert.Equal(t, 0, validAnnotation.Limit)
		assert.Equal(t, DefaultAnnotationLimit, validAnnotation.EffectiveLimit())
	})

	t.Run("text rejects empty string and accepts non-empty for Validate", func(t *testing.T) {
		t.Parallel()

		var kind AnnotationKind
		require.Error(t, kind.UnmarshalText([]byte("")))
		require.NoError(t, kind.UnmarshalText([]byte("deployment")))
		assert.Equal(t, AnnotationKindDeployment, kind)
		require.NoError(t, kind.UnmarshalText([]byte("invalid")))
		assert.Equal(t, AnnotationKind("invalid"), kind)
	})
}

func TestComputeDiffReportsAnnotationChanges(t *testing.T) {
	t.Parallel()

	without := annotatedTimeseriesBoard(nil)
	withDeploy := annotatedTimeseriesBoard([]WidgetAnnotation{
		{Query: "deploys", Kind: AnnotationKindDeployment},
	})
	withIncident := annotatedTimeseriesBoard([]WidgetAnnotation{
		{Query: "deploys", Kind: AnnotationKindDeployment, Limit: 80},
	})

	diffAdded := ComputeDiff(&without, withDeploy)
	require.Len(t, diffAdded.WidgetsChanged, 1)
	assert.Equal(t, "overview", diffAdded.WidgetsChanged[0].Section)
	assert.Equal(t, 0, diffAdded.WidgetsChanged[0].Row)
	assert.Equal(t, 0, diffAdded.WidgetsChanged[0].Widget)

	diffModified := ComputeDiff(&withDeploy, withIncident)
	require.Len(t, diffModified.WidgetsChanged, 1)

	diffRemoved := ComputeDiff(&withDeploy, without)
	require.Len(t, diffRemoved.WidgetsChanged, 1)
}
