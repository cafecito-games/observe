// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package mermaid parses Mermaid diagram source into typed models and stable
// bindable target inventories for Observe dashboards.
//
// The package supports four Mermaid diagram families with grammar and semantic
// parity against official mermaid-js/mermaid:
//
//   - Flowcharts (flowchart and graph)
//   - Architecture diagrams (architecture-beta and architecture)
//   - Sequence diagrams (sequenceDiagram)
//   - State diagrams (stateDiagram and stateDiagram-v2)
//
// All input is treated as untrusted. Parsing is pure, stateless, linear-time,
// and fail-closed: directives, YAML frontmatter, raw HTML, interactive links
// or callbacks, external URLs, unsupported syntaxes, and inputs exceeding hard
// resource bounds are rejected with structured source-span diagnostics.
//
// The package is organised as:
//
//   - limits.go: Limits, DefaultLimits, and Options with hard-cap clamping.
//   - span.go: Span, NoPosition, and original-rune line/column indexing.
//   - error.go: DiagnosticKind and Error.
//   - security.go: UTF-8, control-character, HTML, URI, and external-resource checks.
//   - preprocess.go: BOM handling, frontmatter/directive checks, and line limits.
//   - detect.go: Detect, identifying the diagram syntax from its header.
//   - model.go: Document and typed models for all four diagram syntaxes.
//   - targets.go: TargetInventory, stable bindable target extraction, and ambiguity tracking.
//   - parse.go: Parse and ParseWithOptions entry points.
//   - flowchart_*.go, architecture_*.go, sequence_*.go, state_*.go: per-syntax lexers and parsers.
package mermaid
