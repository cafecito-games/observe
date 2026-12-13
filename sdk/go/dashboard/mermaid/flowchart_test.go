// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFlowchartCheckoutExampleAndTargetStability(t *testing.T) {
	source := "flowchart LR\n  api[Checkout API] orders@--> db[(Orders)]\n"
	doc, err := Parse(source)
	require.NoError(t, err)
	require.NotNil(t, doc.Flowchart)

	assert.Equal(t, SyntaxFlowchart, doc.Syntax)
	assert.Equal(t, "flowchart", doc.HeaderKeyword)
	assert.Equal(t, "LR", doc.Flowchart.Direction)
	require.Len(t, doc.Flowchart.Nodes, 2)
	require.Len(t, doc.Flowchart.Edges, 1)

	assert.Equal(t, "api", doc.Flowchart.Nodes[0].ID)
	assert.Equal(t, "Checkout API", doc.Flowchart.Nodes[0].Label.Text)
	assert.Equal(t, "square", doc.Flowchart.Nodes[0].Shape)
	assert.Equal(t, "db", doc.Flowchart.Nodes[1].ID)
	assert.Equal(t, "Orders", doc.Flowchart.Nodes[1].Label.Text)
	assert.Equal(t, "cylinder", doc.Flowchart.Nodes[1].Shape)

	edge := doc.Flowchart.Edges[0]
	assert.Equal(t, "orders", edge.ID)
	assert.True(t, edge.UserDefinedID)
	assert.Equal(t, "api", edge.From)
	assert.Equal(t, "db", edge.To)
	assert.Equal(t, "normal", edge.Stroke)
	assert.Equal(t, "arrow_point", edge.ArrowType)

	require.Len(t, doc.Targets.Bindable, 3)
	assert.Equal(t, "api", doc.Targets.Bindable[0].ID)
	assert.Equal(t, TargetFlowchartNode, doc.Targets.Bindable[0].Kind)
	assert.Equal(t, "orders", doc.Targets.Bindable[1].ID)
	assert.Equal(t, TargetFlowchartEdge, doc.Targets.Bindable[1].Kind)
	assert.Equal(t, "db", doc.Targets.Bindable[2].ID)
	assert.Equal(t, TargetFlowchartNode, doc.Targets.Bindable[2].Kind)
	assert.Empty(t, doc.Targets.Ambiguous)

	// Renaming display labels and adding an unnamed edge preserves target IDs.
	renamed := "flowchart LR\n  api[Checkout Gateway v2] orders@--> db[(Primary Orders)]\n  api --> cache((Redis))\n"
	renamedDoc, err := Parse(renamed)
	require.NoError(t, err)
	targetAPI, ok := renamedDoc.Targets.Lookup("api")
	require.True(t, ok)
	assert.Equal(t, TargetFlowchartNode, targetAPI.Kind)
	targetOrders, ok := renamedDoc.Targets.Lookup("orders")
	require.True(t, ok)
	assert.Equal(t, TargetFlowchartEdge, targetOrders.Kind)
	targetDB, ok := renamedDoc.Targets.Lookup("db")
	require.True(t, ok)
	assert.Equal(t, TargetFlowchartNode, targetDB.Kind)
	// Unnamed edge L_api_cache_0 is structural, not bindable.
	_, ok = renamedDoc.Targets.Lookup("L_api_cache_0")
	assert.False(t, ok)
}

func TestFlowchartAllBracketShapesAndMetadataShapes(t *testing.T) {
	source := `graph TD
  n1[square]
  n2(round)
  n3([stadium])
  n4[[subroutine]]
  n5[(cylinder)]
  n6((circle))
  n7(((doublecircle)))
  n8>odd]
  n9{diamond}
  n10{{hexagon}}
  n11[/lean right/]
  n12[\lean left\]
  n13[/trapezoid\]
  n14[\inv trapezoid/]
  n15(-ellipse-)
  n16@{ shape: db, label: "Database" }
  n17@{ shape: process, label: "` + "`Bold`" + `" }
  n18["Line 1<br/>Line 2<br />Line 3<br>Line 4"]
`
	doc, err := Parse(source)
	require.NoError(t, err)
	assert.Equal(t, "graph", doc.HeaderKeyword)
	assert.Equal(t, "TB", doc.Flowchart.Direction)

	expectedShapes := map[string]string{
		"n1":  "square",
		"n2":  "round",
		"n3":  "stadium",
		"n4":  "subroutine",
		"n5":  "cylinder",
		"n6":  "circle",
		"n7":  "doublecircle",
		"n8":  "odd",
		"n9":  "diamond",
		"n10": "hexagon",
		"n11": "lean_right",
		"n12": "lean_left",
		"n13": "trapezoid",
		"n14": "inv_trapezoid",
		"n15": "ellipse",
		"n16": "cyl",
		"n17": "rect",
		"n18": "square",
	}
	require.Len(t, doc.Flowchart.Nodes, len(expectedShapes))
	for _, node := range doc.Flowchart.Nodes {
		assert.Equal(t, expectedShapes[node.ID], node.Shape, "node %s", node.ID)
	}
	assert.Equal(t, LabelKindMarkdown, doc.Flowchart.Nodes[16].Label.Kind)
	assert.Equal(t, "Bold", doc.Flowchart.Nodes[16].Label.Text)
	assert.Equal(t, "Line 1\nLine 2\nLine 3\nLine 4", doc.Flowchart.Nodes[17].Label.Text)
}

func TestFlowchartAll44ShapeGroupsAccepted(t *testing.T) {
	for _, group := range flowchartShapeGroups {
		canonical := group[0]
		for _, alias := range group {
			source := "flowchart LR\n  a@{ shape: " + alias + " }\n"
			doc, err := Parse(source)
			require.NoError(t, err, "shape alias %s", alias)
			require.Len(t, doc.Flowchart.Nodes, 1)
			assert.Equal(t, canonical, doc.Flowchart.Nodes[0].Shape, "canonical shape for alias %s", alias)
		}
	}
}

func TestFlowchartEdgesChainingFanOutAndSubgraphs(t *testing.T) {
	source := `flowchart TB
  accTitle: Checkout Flow
  accDescr {
    End-to-end checkout pipeline
  }
  subgraph backend [Backend Services]
    direction LR
    a & b -->|fanout| c & d
    c -. async .-> e ==>|fast| f
    f ~~~ g
    g <--> h
    h o--o i
    i x--x j
  end
  classDef hot fill:#f96,stroke:#333
  class a,b hot
  style c fill:#bbf
  linkStyle 0 stroke:#ff3
  j:::hot -- done --> k
`
	doc, err := Parse(source)
	require.NoError(t, err)
	fc := doc.Flowchart

	assert.Equal(t, "Checkout Flow", fc.AccTitle)
	assert.Equal(t, "End-to-end checkout pipeline", fc.AccDescr)
	require.Len(t, fc.Subgraphs, 1)
	assert.Equal(t, "backend", fc.Subgraphs[0].ID)
	assert.Equal(t, "Backend Services", fc.Subgraphs[0].Title.Text)
	assert.Equal(t, "LR", fc.Subgraphs[0].Direction)

	// 4 fan-out + 2 chained + 4 lines + 1 final = 11 edges.
	require.Len(t, fc.Edges, 11)
	assert.Equal(t, "normal", fc.Edges[0].Stroke)
	assert.Equal(t, "fanout", fc.Edges[0].Label.Text)
	assert.Equal(t, "dotted", fc.Edges[4].Stroke)
	assert.Equal(t, "async", fc.Edges[4].Label.Text)
	assert.Equal(t, "thick", fc.Edges[5].Stroke)
	assert.Equal(t, "fast", fc.Edges[5].Label.Text)
	assert.Equal(t, "invisible", fc.Edges[6].Stroke)
	assert.Equal(t, "double_arrow_point", fc.Edges[7].ArrowType)
	assert.Equal(t, "double_arrow_circle", fc.Edges[8].ArrowType)
	assert.Equal(t, "double_arrow_cross", fc.Edges[9].ArrowType)
	assert.Equal(t, "done", fc.Edges[10].Label.Text)

	// Subgraph ID is not a bindable target.
	_, ok := doc.Targets.Lookup("backend")
	assert.False(t, ok)
	// Class & style applied.
	require.Len(t, fc.Classes, 1)
	assert.Equal(t, []string{"hot"}, fc.Nodes[0].Classes)
	assert.Equal(t, []string{"fill:#bbf"}, fc.Nodes[2].Styles)
	assert.Equal(t, []string{"stroke:#ff3"}, fc.Edges[0].Styles)
}
