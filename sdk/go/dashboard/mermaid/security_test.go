// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFailClosedSecurityAndResourceLimits(t *testing.T) {
	cases := []struct {
		name         string
		input        string
		expectedKind DiagnosticKind
	}{
		{name: "empty", input: "   \n%% comment only\n", expectedKind: DiagnosticEmpty},
		{name: "invalid_utf8", input: "flowchart LR\n  A[\xff] --> B\n", expectedKind: DiagnosticInvalidUTF8},
		{name: "nul_control_char", input: "flowchart LR\n  A\x00 --> B\n", expectedKind: DiagnosticForbiddenControlChar},
		{name: "c1_control_char", input: "flowchart LR\n  A\u0085 --> B\n", expectedKind: DiagnosticForbiddenControlChar},
		{name: "init_directive", input: "%%{init: {'theme': 'dark'}}%%\nflowchart LR\n  A --> B\n", expectedKind: DiagnosticForbiddenDirective},
		{name: "unclosed_directive", input: "%%{init: {'theme': 'dark'}\nflowchart LR\n  A --> B\n", expectedKind: DiagnosticForbiddenDirective},
		{name: "leading_frontmatter", input: "---\ntitle: Evil\n---\nflowchart LR\n  A --> B\n", expectedKind: DiagnosticForbiddenFrontmatter},
		{name: "in_body_frontmatter", input: "architecture-beta\n  ---\n  config: true\n  ---\n", expectedKind: DiagnosticForbiddenFrontmatter},
		{name: "raw_script_tag", input: "flowchart LR\n  A[<script>alert(1)</script>] --> B\n", expectedKind: DiagnosticForbiddenHTML},
		{name: "html_img_onerror", input: "flowchart LR\n  A[<img src=x onerror=alert(1)>] --> B\n", expectedKind: DiagnosticForbiddenHTML},
		{name: "event_handler_attr", input: "flowchart LR\n  A[Click onclick=alert(1)] --> B\n", expectedKind: DiagnosticForbiddenHTML},
		{name: "javascript_uri", input: "flowchart LR\n  A[javascript:alert(1)] --> B\n", expectedKind: DiagnosticForbiddenHTML},
		{name: "data_uri", input: "flowchart LR\n  A[data:text/html,hi] --> B\n", expectedKind: DiagnosticForbiddenHTML},
		{name: "flowchart_click", input: "flowchart LR\n  A --> B\n  click A \"https://example.com\"\n", expectedKind: DiagnosticForbiddenInteraction},
		{name: "state_click", input: "stateDiagram-v2\n  A --> B\n  click A \"https://example.com\"\n", expectedKind: DiagnosticForbiddenInteraction},
		{name: "sequence_link_menu", input: "sequenceDiagram\n  participant A\n  link A: Dashboard @ https://example.com\n", expectedKind: DiagnosticForbiddenInteraction},
		{name: "sequence_links_menu", input: "sequenceDiagram\n  participant A\n  links A: {\"Dashboard\": \"https://example.com\"}\n", expectedKind: DiagnosticForbiddenInteraction},
		{name: "sequence_properties_menu", input: "sequenceDiagram\n  participant A\n  properties A: {\"key\": \"val\"}\n", expectedKind: DiagnosticForbiddenInteraction},
		{name: "sequence_details_menu", input: "sequenceDiagram\n  participant A\n  details A: {\"key\": \"val\"}\n", expectedKind: DiagnosticForbiddenInteraction},
		{name: "flowchart_img_metadata", input: "flowchart LR\n  A@{ img: \"https://evil.example/x.png\" }\n", expectedKind: DiagnosticForbiddenExternalResource},
		{name: "css_url_in_style", input: "flowchart LR\n  A --> B\n  style A background:url(https://evil.example/bg.png)\n", expectedKind: DiagnosticForbiddenExternalResource},
		{name: "arch_url_icon", input: "architecture-beta\n  service api(https://evil.example/icon.svg)[API]\n", expectedKind: DiagnosticForbiddenExternalResource},
		{name: "arch_path_icon", input: "architecture-beta\n  service api(../secret/icon)[API]\n", expectedKind: DiagnosticForbiddenExternalResource},
		{name: "unsupported_flowchart_elk", input: "flowchart-elk LR\n  A --> B\n", expectedKind: DiagnosticUnsupportedSyntax},
		{name: "unsupported_swimlane", input: "swimlane-beta\n  A --> B\n", expectedKind: DiagnosticUnsupportedSyntax},
		{name: "unsupported_pie", input: "pie\n  \"A\" : 50\n", expectedKind: DiagnosticUnsupportedSyntax},
		{name: "adr15_embed_flowchart", input: "flowchart LR\n  mermaid sub[\"Title\"] {\n    A --> B\n  }\n", expectedKind: DiagnosticUnsupportedFeature},
		{name: "adr15_embed_state", input: "stateDiagram-v2\n  mermaid sub[\"Title\"] {\n    A --> B\n  }\n", expectedKind: DiagnosticUnsupportedFeature},
		{name: "unknown_shape", input: "flowchart LR\n  A@{ shape: not-a-real-shape }\n", expectedKind: DiagnosticUnknownShape},
		{name: "invalid_flowchart_direction", input: "flowchart XX\n  A --> B\n", expectedKind: DiagnosticInvalidDirection},
		{name: "invalid_state_direction", input: "stateDiagram-v2\n  direction XX\n", expectedKind: DiagnosticInvalidDirection},
		{name: "invalid_arch_port", input: "architecture-beta\n  service a(server)[A]\n  service b(server)[B]\n  a:X -- L:b\n", expectedKind: DiagnosticInvalidPort},
		{name: "arch_unknown_group", input: "architecture-beta\n  service a(server)[A] in missing\n", expectedKind: DiagnosticUnknownReference},
		{name: "arch_unknown_endpoint", input: "architecture-beta\n  service a(server)[A]\n  a:R -- L:missing\n", expectedKind: DiagnosticUnknownReference},
		{name: "arch_group_on_ungrouped", input: "architecture-beta\n  service a(server)[A]\n  service b(server)[B]\n  a{group}:R -- L:b\n", expectedKind: DiagnosticSyntaxError},
		{name: "duplicate_flowchart_edge_id", input: "flowchart LR\n  A e1@--> B\n  B e1@--> C\n", expectedKind: DiagnosticDuplicateTargetID},
		{name: "flowchart_edge_node_collision", input: "flowchart LR\n  A[A] A@--> B[B]\n", expectedKind: DiagnosticDuplicateTargetID},
		{name: "duplicate_arch_id", input: "architecture-beta\n  service api(server)[API]\n  group api(cloud)[API]\n", expectedKind: DiagnosticDuplicateTargetID},
		{name: "duplicate_sequence_observe_id", input: "sequenceDiagram\n  %% observe-id: req\n  A->>B: one\n  %% observe-id: req\n  A->>B: two\n", expectedKind: DiagnosticDuplicateTargetID},
		{name: "sequence_observe_id_participant_collision", input: "sequenceDiagram\n  participant API\n  %% observe-id: API\n  API->>DB: call\n", expectedKind: DiagnosticDuplicateTargetID},
		{name: "invalid_observe_id", input: "sequenceDiagram\n  %% observe-id: 123 bad!\n  A->>B: call\n", expectedKind: DiagnosticInvalidObserveID},
		{name: "dangling_observe_id", input: "sequenceDiagram\n  A->>B: call\n  %% observe-id: trailing\n", expectedKind: DiagnosticDanglingObserveID},
		{name: "misplaced_observe_id_before_note", input: "sequenceDiagram\n  %% observe-id: bad\n  Note over A: hello\n", expectedKind: DiagnosticMisplacedObserveID},
		{name: "misplaced_observe_id_double", input: "sequenceDiagram\n  %% observe-id: first\n  %% observe-id: second\n  A->>B: call\n", expectedKind: DiagnosticMisplacedObserveID},
		{name: "misplaced_observe_id_in_flowchart", input: "flowchart LR\n  %% observe-id: bad\n  A --> B\n", expectedKind: DiagnosticMisplacedObserveID},
		{name: "unclosed_subgraph", input: "flowchart LR\n  subgraph s1\n    A --> B\n", expectedKind: DiagnosticUnclosedBlock},
		{name: "unclosed_sequence_loop", input: "sequenceDiagram\n  loop forever\n    A->>B: ping\n", expectedKind: DiagnosticUnclosedBlock},
		{name: "unclosed_state_composite", input: "stateDiagram-v2\n  state Active {\n    [*] --> On\n", expectedKind: DiagnosticUnclosedBlock},
		{name: "unclosed_state_note", input: "stateDiagram-v2\n  note right of A\n    hello\n", expectedKind: DiagnosticUnclosedBlock},
		{name: "unclosed_quoted_string", input: "flowchart LR\n  A[\"unclosed] --> B\n", expectedKind: DiagnosticUnclosedString},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			doc, err := Parse(testCase.input)
			require.Error(t, err)
			assert.Nil(t, doc)
			var mermaidErr *Error
			require.ErrorAs(t, err, &mermaidErr)
			assert.Equal(t, testCase.expectedKind, mermaidErr.Kind)
		})
	}
}

func TestByteLimitEnforcedBeforeRuneCountAndResourceCaps(t *testing.T) {
	// 10923 copies of 3-byte en-dash = 32769 UTF-8 bytes (> 32768) while rune count is 10923 (< 32768).
	multibyteOver := strings.Repeat("\u2013", 10923)
	require.Greater(t, len(multibyteOver), DefaultLimits.MaxSourceBytes)
	require.Less(t, utf8.RuneCountInString(multibyteOver), DefaultLimits.MaxSourceBytes)

	_, err := Parse(multibyteOver)
	var mermaidErr *Error
	require.ErrorAs(t, err, &mermaidErr)
	assert.Equal(t, DiagnosticSourceTooLarge, mermaidErr.Kind)
	assert.Equal(t, NoPosition, mermaidErr.Span.StartOffset)

	// Caller cannot bypass hard caps via Options.Limits.
	_, err = ParseWithOptions(multibyteOver, Options{Limits: Limits{MaxSourceBytes: 1 << 20}})
	require.ErrorAs(t, err, &mermaidErr)
	assert.Equal(t, DiagnosticSourceTooLarge, mermaidErr.Kind)

	// MaxLines = 500: 500 lines allowed, 501 lines rejected.
	var lines501 strings.Builder
	lines501.WriteString("flowchart LR\n")
	for range 500 {
		lines501.WriteString("  %% comment\n")
	}
	_, err = Parse(lines501.String())
	require.ErrorAs(t, err, &mermaidErr)
	assert.Equal(t, DiagnosticTooManyLines, mermaidErr.Kind)
	assert.Equal(t, 501, mermaidErr.Span.StartLine)

	// MaxEdges via `&` fan-out multiplication (17 x 16 = 272 > 256).
	var leftNodes, rightNodes []string
	for i := range 17 {
		leftNodes = append(leftNodes, fmt.Sprintf("a%d", i))
	}
	for i := range 16 {
		rightNodes = append(rightNodes, fmt.Sprintf("b%d", i))
	}
	fanoutSrc := "flowchart LR\n  " + strings.Join(leftNodes, " & ") + " --> " + strings.Join(rightNodes, " & ") + "\n"
	_, err = Parse(fanoutSrc)
	require.ErrorAs(t, err, &mermaidErr)
	assert.Equal(t, DiagnosticTooManyEdges, mermaidErr.Kind)

	// MaxNodes = 128 -> 129 fails.
	var manyNodes strings.Builder
	manyNodes.WriteString("flowchart LR\n")
	for i := range 129 {
		fmt.Fprintf(&manyNodes, "  n%d\n", i)
	}
	_, err = Parse(manyNodes.String())
	require.ErrorAs(t, err, &mermaidErr)
	assert.Equal(t, DiagnosticTooManyNodes, mermaidErr.Kind)

	// MaxNestingDepth = 8 -> 9 fails.
	var deepSubgraphs strings.Builder
	deepSubgraphs.WriteString("flowchart LR\n")
	for i := range 9 {
		fmt.Fprintf(&deepSubgraphs, "  subgraph s%d\n", i)
	}
	deepSubgraphs.WriteString("  A\n")
	for range 9 {
		deepSubgraphs.WriteString("  end\n")
	}
	_, err = Parse(deepSubgraphs.String())
	require.ErrorAs(t, err, &mermaidErr)
	assert.Equal(t, DiagnosticMaxDepthExceeded, mermaidErr.Kind)

	// MaxLabelBytes = 512 -> 513 fails.
	longLabel := "flowchart LR\n  A[" + strings.Repeat("x", 513) + "]\n"
	_, err = Parse(longLabel)
	require.ErrorAs(t, err, &mermaidErr)
	assert.Equal(t, DiagnosticLabelTooLong, mermaidErr.Kind)

	// MaxIdentifierBytes = 128 -> 129 fails.
	longID := "flowchart LR\n  " + strings.Repeat("a", 129) + "\n"
	_, err = Parse(longID)
	require.ErrorAs(t, err, &mermaidErr)
	assert.Equal(t, DiagnosticIdentifierTooLong, mermaidErr.Kind)
}
