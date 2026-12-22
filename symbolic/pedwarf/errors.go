// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pedwarf

import (
	"errors"
	"fmt"
)

var (
	// ErrNotPE indicates an invalid PE image or section layout.
	ErrNotPE = errors.New("invalid PE image")
	// ErrUnsupportedMachine indicates an image other than AMD64 PE32+.
	ErrUnsupportedMachine = errors.New("expected AMD64 PE32+")
	// ErrMissingRSDS indicates that no CodeView identifier was found.
	ErrMissingRSDS = errors.New("missing CodeView RSDS identifier")
	// ErrInvalidRSDS indicates a corrupt or conflicting CodeView identifier.
	ErrInvalidRSDS = errors.New("invalid CodeView RSDS identifier")
	// ErrNoDWARF indicates missing or unreadable DWARF.
	ErrNoDWARF = errors.New("missing or unreadable DWARF")
	// ErrPairMismatch indicates that the image and companion do not match.
	ErrPairMismatch = errors.New("PE companion mismatch")
	// ErrAmbiguousPair indicates multiple possible sources of DWARF.
	ErrAmbiguousPair = errors.New("ambiguous PE debug pair")
)

// FileError identifies the offending file, including which half of a pair failed.
type FileError struct {
	Path  string
	Cause error
}

func (e *FileError) Error() string {
	return fmt.Sprintf("pedwarf: %s: %v", e.Path, e.Cause)
}

// Unwrap exposes the underlying error to errors.Is and errors.As.
func (e *FileError) Unwrap() error { return e.Cause }
