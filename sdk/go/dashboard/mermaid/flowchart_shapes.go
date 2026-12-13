// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

// flowchartShapeGroups mirrors official mermaid-js SHAPE_GROUPS from
// packages/shared/src/parser/flow-shapes.ts (44 canonical shape groups).
// The first name in each row is the canonical short name.
var flowchartShapeGroups = [][]string{
	{"rect", "proc", "process", "rectangle", "squareRect", "note"},
	{"rounded", "event", "roundedRect", "state"},
	{"stadium", "terminal", "pill"},
	{"fr-rect", "subprocess", "subproc", "framed-rectangle", "subroutine"},
	{"cyl", "db", "database", "cylinder"},
	{"circle", "circ"},
	{"diam", "decision", "diamond", "question"},
	{"hex", "hexagon", "prepare"},
	{"lean-r", "lean-right", "in-out", "lean_right"},
	{"lean-l", "lean-left", "out-in", "lean_left"},
	{"trap-b", "priority", "trapezoid-bottom", "trapezoid"},
	{"trap-t", "manual", "trapezoid-top", "inv-trapezoid", "inv_trapezoid"},
	{"dbl-circ", "double-circle", "doublecircle"},
	{"notch-rect", "card", "notched-rectangle"},
	{"lin-rect", "lined-rectangle", "lined-process", "lin-proc", "shaded-process"},
	{"sm-circ", "start", "small-circle", "stateStart"},
	{"fr-circ", "stop", "framed-circle", "stateEnd"},
	{"fork", "join", "forkJoin"},
	{"hourglass", "collate"},
	{"brace", "comment", "brace-l"},
	{"bolt", "com-link", "lightning-bolt"},
	{"doc", "document"},
	{"delay", "half-rounded-rectangle"},
	{"h-cyl", "das", "horizontal-cylinder"},
	{"lin-cyl", "disk", "lined-cylinder"},
	{"curv-trap", "curved-trapezoid", "display"},
	{"div-rect", "div-proc", "divided-rectangle", "divided-process"},
	{"tri", "extract", "triangle"},
	{"win-pane", "internal-storage", "window-pane"},
	{"f-circ", "junction", "filled-circle"},
	{"notch-pent", "loop-limit", "notched-pentagon"},
	{"flip-tri", "manual-file", "flipped-triangle"},
	{"sl-rect", "manual-input", "sloped-rectangle"},
	{"docs", "documents", "st-doc", "stacked-document"},
	{"st-rect", "procs", "processes", "stacked-rectangle"},
	{"bow-rect", "stored-data", "bow-tie-rectangle"},
	{"cross-circ", "summary", "crossed-circle"},
	{"tag-doc", "tagged-document"},
	{"tag-rect", "tagged-rectangle", "tag-proc", "tagged-process"},
	{"flag", "paper-tape"},
	{"odd", "rect_left_inv_arrow"},
	{"lin-doc", "lined-document"},
	{"datastore", "data-store"},
	{"folder", "directory"},
}

// flowchartUndocumentedShapes mirrors official mermaid-js UNDOCUMENTED shape names.
var flowchartUndocumentedShapes = []string{
	"bucket", "console", "browser", "person", "bang", "cloud", "text", "brace-r",
	"braces", "choice", "composite", "rectWithTitle", "labelRect", "block_arrow",
	"collapsedGroup", "iconSquare", "iconCircle", "icon", "iconRounded", "imageSquare",
	"anchor", "kanbanItem", "mindmapCircle", "defaultMindmapNode", "classBox", "erBox",
	"requirementBox", "usecaseActor", "usecaseActorHollow", "usecaseActorAwesome",
	"usecaseActorIcon", "usecaseBusiness", "usecaseEllipse", "usecaseJsonTable",
	"bpmn-start", "bpmn-intermediate", "bpmn-boundary", "bpmn-end", "bpmn-gateway",
	"bpmn-activity", "bpmn-data", "bpmn-data-store", "bpmn-annotation",
}

var flowchartShapeCanonicalMap = buildFlowchartShapeCanonicalMap()

func buildFlowchartShapeCanonicalMap() map[string]string {
	lookup := make(map[string]string, 192)
	for _, group := range flowchartShapeGroups {
		canonical := group[0]
		for _, alias := range group {
			lookup[alias] = canonical
		}
	}
	for _, name := range flowchartUndocumentedShapes {
		lookup[name] = name
	}
	return lookup
}

// resolveFlowchartShape resolves a `@{ shape: ... }` name to its canonical shape name.
func resolveFlowchartShape(name string) (string, bool) {
	canonical, ok := flowchartShapeCanonicalMap[name]
	return canonical, ok
}
