// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package elfdwarf

import (
	"errors"
	"fmt"

	"github.com/cafecito-games/observe/symbolic/debugid"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

var (
	// ErrNotELF indicates that a file is not a valid ELF object.
	ErrNotELF = errors.New("elfdwarf: not an ELF object")

	// ErrMissingBuildID indicates that an ELF object contains no .note.gnu.build-id note.
	ErrMissingBuildID = errors.New("elfdwarf: missing .note.gnu.build-id")

	// ErrShortBuildID indicates that an ELF GNU build ID has fewer than 16 bytes.
	ErrShortBuildID = errors.New("elfdwarf: build ID shorter than 16 bytes")

	// ErrNoDWARF indicates that an ELF object contains no DWARF debug sections.
	ErrNoDWARF = errors.New("elfdwarf: object contains no DWARF sections")

	// ErrBuildIDMismatch indicates that a stripped .so and its .so.debug companion carry different build IDs.
	ErrBuildIDMismatch = errors.New("elfdwarf: build ID mismatch between object and debug companion")

	// ErrArchMismatch indicates that a stripped .so and its .so.debug companion have different architectures.
	ErrArchMismatch = errors.New("elfdwarf: architecture mismatch between object and debug companion")
)

// NotELFError reports that a file is not a recognized ELF object.
type NotELFError struct {
	Path  string
	Cause error
}

// Error implements error.
func (e *NotELFError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("elfdwarf: %s: not an ELF object: %v", e.Path, e.Cause)
	}
	return fmt.Sprintf("elfdwarf: %s: not an ELF object", e.Path)
}

// Unwrap returns ErrNotELF so callers can match with errors.Is.
func (e *NotELFError) Unwrap() error {
	return ErrNotELF
}

// MissingBuildIDError reports that an ELF object lacks a GNU build-id note and
// names the linker flag required to emit one.
type MissingBuildIDError struct {
	Path string
}

// Error implements error.
func (e *MissingBuildIDError) Error() string {
	return fmt.Sprintf(
		"elfdwarf: %s: missing .note.gnu.build-id section (link with --build-id or -Wl,--build-id)",
		e.Path,
	)
}

// Unwrap returns ErrMissingBuildID so callers can match with errors.Is.
func (e *MissingBuildIDError) Unwrap() error {
	return ErrMissingBuildID
}

// ShortBuildIDError reports that an ELF GNU build ID has fewer than 16 bytes.
type ShortBuildIDError struct {
	Path   string
	Length int
}

// Error implements error.
func (e *ShortBuildIDError) Error() string {
	return fmt.Sprintf(
		"elfdwarf: %s: GNU build ID is %d bytes (need at least %d bytes; refusing to zero-pad)",
		e.Path,
		e.Length,
		debugid.ByteLen,
	)
}

// Unwrap returns ErrShortBuildID and debugid.ErrBuildIDTooShort so callers can
// match with errors.Is against either sentinel.
func (e *ShortBuildIDError) Unwrap() []error {
	return []error{ErrShortBuildID, debugid.ErrBuildIDTooShort}
}

// NoDWARFError reports that an ELF object carries no DWARF debug sections.
// When a .debug companion exists alongside the object, CompanionPath names it.
type NoDWARFError struct {
	Path          string
	CompanionPath string
	Cause         error
}

// Error implements error.
func (e *NoDWARFError) Error() string {
	if e.CompanionPath != "" {
		return fmt.Sprintf(
			"elfdwarf: %s: object contains no DWARF sections (found companion %s)",
			e.Path,
			e.CompanionPath,
		)
	}
	if e.Cause != nil {
		return fmt.Sprintf("elfdwarf: %s: object contains no DWARF sections: %v", e.Path, e.Cause)
	}
	return fmt.Sprintf("elfdwarf: %s: object contains no DWARF sections", e.Path)
}

// Unwrap returns ErrNoDWARF so callers can match with errors.Is.
func (e *NoDWARFError) Unwrap() error {
	return ErrNoDWARF
}

// BuildIDMismatchError reports that a stripped ELF object and its .debug
// companion carry conflicting GNU build IDs.
type BuildIDMismatchError struct {
	ObjectPath       string
	DebugPath        string
	ObjectDebugID    string
	DebugFileDebugID string
	ObjectCodeID     string
	DebugFileCodeID  string
}

// Error implements error.
func (e *BuildIDMismatchError) Error() string {
	return fmt.Sprintf(
		"elfdwarf: build ID mismatch between %s (%s) and %s (%s)",
		e.ObjectPath,
		e.ObjectCodeID,
		e.DebugPath,
		e.DebugFileCodeID,
	)
}

// Unwrap returns ErrBuildIDMismatch so callers can match with errors.Is.
func (e *BuildIDMismatchError) Unwrap() error {
	return ErrBuildIDMismatch
}

// ArchMismatchError reports that a stripped ELF object and its .debug companion
// declare different CPU architectures.
type ArchMismatchError struct {
	ObjectPath string
	DebugPath  string
	ObjectArch symcache.Arch
	DebugArch  symcache.Arch
}

// Error implements error.
func (e *ArchMismatchError) Error() string {
	return fmt.Sprintf(
		"elfdwarf: architecture mismatch between %s (%s) and %s (%s)",
		e.ObjectPath,
		e.ObjectArch.String(),
		e.DebugPath,
		e.DebugArch.String(),
	)
}

// Unwrap returns ErrArchMismatch so callers can match with errors.Is.
func (e *ArchMismatchError) Unwrap() error {
	return ErrArchMismatch
}
