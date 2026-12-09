// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"fmt"
	"strings"
)

// UnsupportedVersionError is returned when a submitted document carries a
// schema version newer than the server supports.
type UnsupportedVersionError struct {
	Version    int
	MaxVersion int
}

// Error formats the unsupported version error naming the highest supported version.
func (e *UnsupportedVersionError) Error() string {
	return fmt.Sprintf("dashboard version %d exceeds the highest supported version %d", e.Version, e.MaxVersion)
}

// ValidationError describes a single validation failure at a specific location
// in a dashboard document.
type ValidationError struct {
	SectionID   string `json:"section_id,omitempty"`
	RowIndex    *int   `json:"row_index,omitempty"`
	WidgetIndex *int   `json:"widget_index,omitempty"`
	Field       string `json:"field,omitempty"`
	Message     string `json:"message"`
	Cause       error  `json:"-"`
}

// Error formats the validation error with section id, row index, widget index,
// and field when present.
func (e ValidationError) Error() string {
	return formatFinding(e.SectionID, e.RowIndex, e.WidgetIndex, e.Field, e.Message)
}

// formatFinding renders the location of a validation error or warning followed
// by its message.
func formatFinding(sectionID string, rowIndex, widgetIndex *int, field, message string) string {
	var location []string
	if sectionID != "" {
		location = append(location, fmt.Sprintf("section %q", sectionID))
	}
	if rowIndex != nil {
		location = append(location, fmt.Sprintf("row %d", *rowIndex))
	}
	if widgetIndex != nil {
		location = append(location, fmt.Sprintf("widget %d", *widgetIndex))
	}

	prefix := strings.Join(location, " ")
	switch {
	case prefix != "" && field != "":
		return fmt.Sprintf("%s (%s): %s", prefix, field, message)
	case prefix != "":
		return fmt.Sprintf("%s: %s", prefix, message)
	case field != "":
		return fmt.Sprintf("%s: %s", field, message)
	default:
		return message
	}
}

// Unwrap returns the underlying sentinel or typed cause when present.
func (e ValidationError) Unwrap() error {
	return e.Cause
}

// ValidationErrors collects every validation failure found in a dashboard document.
type ValidationErrors []ValidationError

// Error joins all validation error messages separated by newlines.
func (e ValidationErrors) Error() string {
	lines := make([]string, len(e))
	for index, item := range e {
		lines[index] = item.Error()
	}
	return strings.Join(lines, "\n")
}

// Unwrap exposes each individual ValidationError to errors.Is and errors.As.
func (e ValidationErrors) Unwrap() []error {
	errs := make([]error, len(e))
	for index, item := range e {
		errs[index] = item
	}
	return errs
}

// ValidationWarning describes an advisory finding that does not make a
// dashboard invalid. Warnings never block a save: Validate stays fail-closed
// and reports only genuine errors, while Lint reports conventions a board is
// free to ignore.
type ValidationWarning struct {
	SectionID   string `json:"section_id,omitempty"`
	RowIndex    *int   `json:"row_index,omitempty"`
	WidgetIndex *int   `json:"widget_index,omitempty"`
	Field       string `json:"field,omitempty"`
	Message     string `json:"message"`
}

// String formats the warning with section id, row index, widget index, and
// field when present. A warning is deliberately not an error: nothing should
// be able to return one where a validation failure is expected.
func (w ValidationWarning) String() string {
	return formatFinding(w.SectionID, w.RowIndex, w.WidgetIndex, w.Field, w.Message)
}

// ValidationWarnings collects every advisory finding in a dashboard document.
type ValidationWarnings []ValidationWarning

// String joins all warning messages separated by newlines.
func (w ValidationWarnings) String() string {
	lines := make([]string, len(w))
	for index, item := range w {
		lines[index] = item.String()
	}
	return strings.Join(lines, "\n")
}
