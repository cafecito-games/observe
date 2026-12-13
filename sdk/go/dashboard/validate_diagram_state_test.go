// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func stateDiagramBaseBoard(widget Widget) Dashboard {
	return Dashboard{
		Version:   LatestVersion,
		Dashboard: "matchmaking-state",
		Title:     "Matchmaking state",
		Project:   "game-matchmaker",
		Variables: []Variable{
			{Name: "region", Values: []string{"us-east", "eu-west"}, Default: "us-east"},
		},
		Queries: map[string]NamedQuery{
			"matchmaking_players": {
				Metric: "matchmaker.queue.players",
				Agg:    "last",
				Where:  map[string]string{"region": "$region"},
			},
			"matchmaking_matched_rate": {
				Metric: "matchmaker.matches.started",
				Agg:    "rate",
				Where:  map[string]string{"region": "$region"},
			},
			"matchmaking_queue_rate": {
				Metric: "matchmaker.queue.enqueued",
				Agg:    "rate",
				Where:  map[string]string{"region": "$region"},
			},
			"matchmaking_retry_rate": {
				Metric: "matchmaker.queue.retried",
				Agg:    "rate",
				Where:  map[string]string{"region": "$region"},
			},
			"matchmaking_return_rate": {
				Metric: "matchmaker.lobby.returned",
				Agg:    "rate",
				Where:  map[string]string{"region": "$region"},
			},
			"playing_players": {
				Metric: "matchmaker.playing.players",
				Agg:    "last",
				Where:  map[string]string{"region": "$region"},
			},
			"in_game_players": {
				Metric: "matchmaker.in_game.players",
				Agg:    "last",
				Where:  map[string]string{"region": "$region"},
			},
			"lobby_entry_rate": {
				Metric: "matchmaker.lobby.entered",
				Agg:    "rate",
			},
		},
		Formulas: map[string]string{
			"retry_ratio": "matchmaking_retry_rate / matchmaking_queue_rate * 100",
		},
		Sections: []Section{
			{
				ID:    "lifecycle",
				Title: "Lifecycle",
				Rows: []Row{
					{
						Height:  RowHeightTall,
						Widgets: []Widget{widget},
					},
				},
			},
		},
	}
}

func TestStateDiagramWidgetValidCases(t *testing.T) {
	t.Run("static stateDiagram-v2 without bindings", func(t *testing.T) {
		board := stateDiagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Player matchmaking flow",
			Mermaid: "stateDiagram-v2\n" +
				"  [*] --> Lobby\n" +
				"  Lobby --> Matchmaking: queue\n" +
				"  Matchmaking --> Playing: matched\n" +
				"  Playing --> Lobby: return\n" +
				"  Lobby --> [*]\n",
		})
		require.NoError(t, board.Validate())
		assert.Empty(t, board.Lint())
	})

	t.Run("static stateDiagram v1 header without bindings", func(t *testing.T) {
		board := stateDiagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Legacy header",
			Mermaid: "stateDiagram\n" +
				"  [*] --> Idle\n" +
				"  Idle --> Running: start\n" +
				"  Running --> [*]\n",
		})
		require.NoError(t, board.Validate())
		assert.Empty(t, board.Lint())
	})

	t.Run("bound matchmaking example with occupancy rate cycle and unlabeled start transition", func(t *testing.T) {
		warnAbove := 100.0
		criticalAbove := 250.0
		board := stateDiagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Player matchmaking flow",
			Mermaid: "stateDiagram-v2\n" +
				"  [*] --> Lobby\n" +
				"  Lobby --> Matchmaking: queue\n" +
				"  Matchmaking --> Playing: matched\n" +
				"  Playing --> Lobby: return\n" +
				"  Lobby --> [*]\n",
			Bindings: []DiagramBinding{
				{
					Target:        "Matchmaking",
					Query:         "matchmaking_players",
					Unit:          "players",
					WarnAbove:     &warnAbove,
					CriticalAbove: &criticalAbove,
				},
				{
					Target: "Matchmaking->Playing:matched",
					Query:  "matchmaking_matched_rate",
					Unit:   "matches/s",
				},
				{
					Target: "Playing->Lobby:return",
					Query:  "matchmaking_return_rate",
					Unit:   "players/s",
				},
				{
					Target: "[*]->Lobby",
					Query:  "lobby_entry_rate",
					Unit:   "players/s",
				},
			},
		})
		require.NoError(t, board.Validate())
		assert.Empty(t, board.Lint())

		encoded, err := json.Marshal(board)
		require.NoError(t, err)
		var decoded Dashboard
		require.NoError(t, json.Unmarshal(encoded, &decoded))
		assert.Equal(t, board, decoded)
	})

	t.Run("distinct parallel transitions composite and nested child states and formula bindings", func(t *testing.T) {
		warnAbove := 10.0
		criticalAbove := 25.0
		board := stateDiagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Matchmaking with composite and parallel transitions",
			Mermaid: "stateDiagram-v2\n" +
				"  [*] --> Lobby\n" +
				"  Lobby --> Matchmaking: queue\n" +
				"  Lobby --> Matchmaking: retry\n" +
				"  Matchmaking --> Playing: matched\n" +
				"  state \"Active Match\" as Playing {\n" +
				"    [*] --> Loading\n" +
				"    Loading --> InGame: ready\n" +
				"  }\n" +
				"  Playing --> Lobby: return\n",
			Bindings: []DiagramBinding{
				{
					Target: "Lobby->Matchmaking:queue",
					Query:  "matchmaking_queue_rate",
					Unit:   "players/s",
				},
				{
					Target:        "Lobby->Matchmaking:retry",
					Label:         "retry %",
					Formula:       "retry_ratio",
					AggOrder:      AggOrderBefore,
					Unit:          "%",
					WarnAbove:     &warnAbove,
					CriticalAbove: &criticalAbove,
				},
				{
					Target: "Playing",
					Query:  "playing_players",
					Unit:   "players",
				},
				{
					Target: "InGame",
					Query:  "in_game_players",
					Unit:   "players",
				},
			},
		})
		require.NoError(t, board.Validate())
		assert.Empty(t, board.Lint())
	})

	t.Run("static or unbound-ambiguous diagram containing duplicate parallel transitions validates cleanly", func(t *testing.T) {
		staticBoard := stateDiagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Static with duplicates",
			Mermaid: "stateDiagram-v2\n" +
				"  Lobby --> Matchmaking: queue\n" +
				"  Lobby --> Matchmaking: queue\n",
		})
		require.NoError(t, staticBoard.Validate())

		boundToStateBoard := stateDiagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Bound only to state despite duplicate transitions",
			Mermaid: "stateDiagram-v2\n" +
				"  Lobby --> Matchmaking: queue\n" +
				"  Lobby --> Matchmaking: queue\n",
			Bindings: []DiagramBinding{
				{
					Target: "Matchmaking",
					Query:  "matchmaking_players",
					Unit:   "players",
				},
			},
		})
		require.NoError(t, boundToStateBoard.Validate())
	})

	t.Run("golden JSON fixtures validate and round-trip cleanly", func(t *testing.T) {
		for _, fixture := range []string{"valid_diagram_state_static.golden.json", "valid_diagram_state_bound.golden.json"} {
			t.Run(fixture, func(t *testing.T) {
				raw, err := os.ReadFile(filepath.Join("testdata", fixture))
				require.NoError(t, err)
				var decoded Dashboard
				require.NoError(t, json.Unmarshal(raw, &decoded))
				require.NoError(t, decoded.Validate())
				assert.Empty(t, decoded.Lint())
			})
		}
	})
}

func TestStateDiagramWidgetInvalidCases(t *testing.T) {
	t.Run("binding to ambiguous parallel transition fails closed with count and guidance", func(t *testing.T) {
		board := stateDiagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Ambiguous parallel transitions",
			Mermaid: "stateDiagram-v2\n" +
				"  Lobby --> Matchmaking: queue\n" +
				"  Lobby --> Matchmaking: queue\n",
			Bindings: []DiagramBinding{
				{
					Target: "Lobby->Matchmaking:queue",
					Query:  "matchmaking_queue_rate",
				},
			},
		})
		assertValidationHasField(t, board.Validate(), "bindings[0].target", "matches 2 ambiguous transitions")
	})

	t.Run("binding to missing state or stale transition selector after label rename fails closed", func(t *testing.T) {
		board := stateDiagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Missing and stale targets",
			Mermaid: "stateDiagram-v2\n" +
				"  [*] --> Lobby\n" +
				"  Lobby --> Matchmaking: enqueue\n",
			Bindings: []DiagramBinding{
				{
					Target: "GhostState",
					Query:  "matchmaking_players",
				},
				{
					Target: "Lobby->Matchmaking:queue",
					Query:  "matchmaking_queue_rate",
				},
			},
		})
		err := board.Validate()
		assertValidationHasField(t, err, "bindings[0].target", "does not match any bindable state or transition")
		assertValidationHasField(t, err, "bindings[1].target", "does not match any bindable state or transition")
	})

	t.Run("binding to structural elements fails closed explicitly", func(t *testing.T) {
		mermaidSource := "stateDiagram-v2\n" +
			"  state Active {\n" +
			"    [*] --> NumLockOff\n" +
			"    NumLockOff --> NumLockOn: toggle\n" +
			"    --\n" +
			"    [*] --> CapsLockOff\n" +
			"    CapsLockOff --> CapsLockOn: toggle\n" +
			"  }\n" +
			"  state fork_node <<fork>>\n" +
			"  state join_node [[join]]\n" +
			"  state choice_node <<choice>>\n" +
			"  [*] --> fork_node\n" +
			"  fork_node --> Active\n" +
			"  Active --> join_node\n" +
			"  join_node --> choice_node\n" +
			"  choice_node --> Done: ok\n" +
			"  Done --> [*]\n" +
			"  note \"Standalone note\" as N1\n"

		structuralTargets := []struct {
			name   string
			target string
		}{
			{name: "star marker", target: "[*]"},
			{name: "root start node", target: "root_start"},
			{name: "root end node", target: "root_end"},
			{name: "fork pseudostate", target: "fork_node"},
			{name: "join pseudostate", target: "join_node"},
			{name: "choice pseudostate", target: "choice_node"},
			{name: "concurrency region", target: "Active:region1"},
			{name: "floating note", target: "N1"},
		}
		for _, testCase := range structuralTargets {
			t.Run(testCase.name, func(t *testing.T) {
				board := stateDiagramBaseBoard(Widget{
					Type:    WidgetTypeDiagram,
					Mermaid: mermaidSource,
					Bindings: []DiagramBinding{
						{
							Target: testCase.target,
							Query:  "matchmaking_players",
						},
					},
				})
				assertValidationHasField(t, board.Validate(), "bindings[0].target", "structural state diagram element")
			})
		}
	})

	t.Run("unsafe state diagram constructs fail closed", func(t *testing.T) {
		unsafeCases := []struct {
			name   string
			source string
		}{
			{
				name:   "click statement",
				source: "stateDiagram-v2\n  Lobby --> Playing\n  click Lobby \"https://example.com\"\n",
			},
			{
				name:   "url in style",
				source: "stateDiagram-v2\n  Lobby --> Playing\n  style Lobby background:url(https://example.com/bg.png)\n",
			},
			{
				name:   "init directive",
				source: "%%{init: {'theme': 'dark'}}%%\nstateDiagram-v2\n  Lobby --> Playing\n",
			},
			{
				name:   "yaml frontmatter",
				source: "---\ntitle: Evil\n---\nstateDiagram-v2\n  Lobby --> Playing\n",
			},
			{
				name:   "raw html script",
				source: "stateDiagram-v2\n  Lobby : <script>alert(1)</script>\n",
			},
			{
				name:   "adr15 embedded mermaid",
				source: "stateDiagram-v2\n  mermaid sub[\"Title\"] {\n    A --> B\n  }\n",
			},
		}
		for _, testCase := range unsafeCases {
			t.Run(testCase.name, func(t *testing.T) {
				board := stateDiagramBaseBoard(Widget{
					Type:    WidgetTypeDiagram,
					Mermaid: testCase.source,
				})
				assertValidationHasField(t, board.Validate(), "mermaid", "")
			})
		}
	})
}

func TestStateDiagramDiffAndLint(t *testing.T) {
	before := stateDiagramBaseBoard(Widget{
		Type:  WidgetTypeDiagram,
		Title: "Player matchmaking flow",
		Mermaid: "stateDiagram-v2\n" +
			"  [*] --> Lobby\n" +
			"  Lobby --> Matchmaking: queue\n",
		Bindings: []DiagramBinding{
			{Target: "Matchmaking", Query: "matchmaking_players", Unit: "players"},
		},
	})
	after := stateDiagramBaseBoard(Widget{
		Type:  WidgetTypeDiagram,
		Title: "Player matchmaking flow",
		Mermaid: "stateDiagram-v2\n" +
			"  [*] --> Lobby\n" +
			"  Lobby --> Matchmaking: queue\n" +
			"  Matchmaking --> Playing: matched\n",
		Bindings: []DiagramBinding{
			{Target: "Matchmaking", Query: "matchmaking_players", Unit: "players"},
			{Target: "Matchmaking->Playing:matched", Formula: "matchmaking_retry_rate / matchmaking_queue_rate"},
		},
	})

	require.NoError(t, before.Validate())
	require.NoError(t, after.Validate())

	diff := ComputeDiff(&before, after)
	assert.Len(t, diff.WidgetsChanged, 1)
	assert.Equal(t, WidgetTypeDiagram, diff.WidgetsChanged[0].Type)

	// Dimensionless division without unit triggers lint warning.
	lintFindings := after.Lint()
	require.NotEmpty(t, lintFindings)
}
