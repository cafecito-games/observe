// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import "fmt"

// DiagnosticKind is the stable machine-readable category of a Mermaid parser failure.
type DiagnosticKind string

// Supported Mermaid parser diagnostic kinds.
const (
	DiagnosticEmpty                     DiagnosticKind = "empty"
	DiagnosticInvalidUTF8               DiagnosticKind = "invalid_utf8"
	DiagnosticForbiddenControlChar      DiagnosticKind = "forbidden_control_char"
	DiagnosticSourceTooLarge            DiagnosticKind = "source_too_large"
	DiagnosticTooManyLines              DiagnosticKind = "too_many_lines"
	DiagnosticTooManyNodes              DiagnosticKind = "too_many_nodes"
	DiagnosticTooManyEdges              DiagnosticKind = "too_many_edges"
	DiagnosticMaxDepthExceeded          DiagnosticKind = "max_depth_exceeded"
	DiagnosticLabelTooLong              DiagnosticKind = "label_too_long"
	DiagnosticIdentifierTooLong         DiagnosticKind = "identifier_too_long"
	DiagnosticForbiddenDirective        DiagnosticKind = "forbidden_directive"
	DiagnosticForbiddenFrontmatter      DiagnosticKind = "forbidden_frontmatter"
	DiagnosticForbiddenHTML             DiagnosticKind = "forbidden_html"
	DiagnosticForbiddenInteraction      DiagnosticKind = "forbidden_interaction"
	DiagnosticForbiddenExternalResource DiagnosticKind = "forbidden_external_resource"
	DiagnosticUnsupportedSyntax         DiagnosticKind = "unsupported_syntax"
	DiagnosticUnsupportedFeature        DiagnosticKind = "unsupported_feature"
	DiagnosticSyntaxError               DiagnosticKind = "syntax_error"
	DiagnosticUnclosedBlock             DiagnosticKind = "unclosed_block"
	DiagnosticUnclosedString            DiagnosticKind = "unclosed_string"
	DiagnosticUnknownShape              DiagnosticKind = "unknown_shape"
	DiagnosticInvalidDirection          DiagnosticKind = "invalid_direction"
	DiagnosticInvalidPort               DiagnosticKind = "invalid_port"
	DiagnosticUnknownReference          DiagnosticKind = "unknown_reference"
	DiagnosticDuplicateTargetID         DiagnosticKind = "duplicate_target_id"
	DiagnosticInvalidObserveID          DiagnosticKind = "invalid_observe_id"
	DiagnosticDanglingObserveID         DiagnosticKind = "dangling_observe_id"
	DiagnosticMisplacedObserveID        DiagnosticKind = "misplaced_observe_id"
)

// Error reports a deterministic, fail-closed parse or security diagnostic with its source span.
type Error struct {
	Kind    DiagnosticKind
	Message string
	Span    Span
	Token   string
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Span.StartOffset == NoPosition {
		return fmt.Sprintf("%s: %s", e.Kind, e.Message)
	}
	return fmt.Sprintf("%s at line %d, column %d: %s", e.Kind, e.Span.StartLine, e.Span.StartColumn, e.Message)
}

func newError(kind DiagnosticKind, span Span, token, message string) *Error {
	return &Error{
		Kind:    kind,
		Message: message,
		Span:    span,
		Token:   token,
	}
}
