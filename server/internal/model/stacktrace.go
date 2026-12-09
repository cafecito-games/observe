// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

// StackFrame holds the stack frame attributes extracted from a Sentry event.
type StackFrame struct {
	Module          string
	Filename        string
	AbsPath         string
	Function        string
	Package         string
	InstructionAddr uint64
	AddrMode        string
	SymbolAddr      uint64
	LineNumber      int
	ColumnNumber    int
	InApp           bool
}

// ExceptionInfo holds a single exception and its stacktrace frames.
type ExceptionInfo struct {
	Type   string
	Value  string
	Frames []StackFrame
}

// ThreadInfo holds a single thread and its stacktrace frames.
type ThreadInfo struct {
	ID      string
	Name    string
	Crashed bool
	Current bool
	Frames  []StackFrame
}

// DebugImage describes a loaded binary image reported in a Sentry event's debug_meta.images list.
type DebugImage struct {
	Type      string
	DebugID   string
	CodeID    string
	ImageAddr uint64
	ImageSize uint64
}
