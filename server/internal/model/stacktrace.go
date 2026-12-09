// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

// SymbolicationStatus records the outcome of native frame symbolication for an event.
type SymbolicationStatus string

const (
	// SymbolicationStatusNotApplicable indicates the event has no native frames to resolve.
	SymbolicationStatusNotApplicable SymbolicationStatus = "not_applicable"
	// SymbolicationStatusSymbolicated indicates every image referenced by in-app frames resolved.
	SymbolicationStatusSymbolicated SymbolicationStatus = "symbolicated"
	// SymbolicationStatusPartial indicates some images resolved while others lacked debug files.
	SymbolicationStatusPartial SymbolicationStatus = "partial"
	// SymbolicationStatusMissingSymbols indicates no matching debug file existed for any image.
	SymbolicationStatusMissingSymbols SymbolicationStatus = "missing_symbols"
	// SymbolicationStatusFailed indicates a symcache failed to open/read, the budget was exceeded, or a panic was recovered.
	SymbolicationStatusFailed SymbolicationStatus = "failed"
)

// Valid reports whether s is one of the defined symbolication statuses.
func (s SymbolicationStatus) Valid() bool {
	switch s {
	case SymbolicationStatusNotApplicable,
		SymbolicationStatusSymbolicated,
		SymbolicationStatusPartial,
		SymbolicationStatusMissingSymbols,
		SymbolicationStatusFailed:
		return true
	default:
		return false
	}
}

// StackFrame holds the stack frame attributes extracted from a Sentry event.
type StackFrame struct {
	Module          string `json:"module,omitempty"`
	Filename        string `json:"filename,omitempty"`
	AbsPath         string `json:"abs_path,omitempty"`
	Function        string `json:"function,omitempty"`
	RawFunction     string `json:"raw_function,omitempty"`
	Package         string `json:"package,omitempty"`
	InstructionAddr uint64 `json:"instruction_addr,omitempty"`
	AddrMode        string `json:"addr_mode,omitempty"`
	SymbolAddr      uint64 `json:"symbol_addr,omitempty"`
	LineNumber      int    `json:"lineno,omitempty"`
	ColumnNumber    int    `json:"colno,omitempty"`
	InApp           bool   `json:"in_app,omitempty"`
	Resolved        bool   `json:"resolved,omitempty"`
	CompDir         string `json:"comp_dir,omitempty"`
}

// ExceptionInfo holds a single exception and its stacktrace frames.
type ExceptionInfo struct {
	Type   string       `json:"type,omitempty"`
	Value  string       `json:"value,omitempty"`
	Frames []StackFrame `json:"frames,omitempty"`
}

// ThreadInfo holds a single thread and its stacktrace frames.
type ThreadInfo struct {
	ID      string       `json:"id,omitempty"`
	Name    string       `json:"name,omitempty"`
	Crashed bool         `json:"crashed,omitempty"`
	Current bool         `json:"current,omitempty"`
	Frames  []StackFrame `json:"frames,omitempty"`
}

// DebugImage describes a loaded binary image reported in a Sentry event's debug_meta.images list.
type DebugImage struct {
	Type      string
	DebugID   string
	CodeID    string
	ImageAddr uint64
	ImageSize uint64
}
