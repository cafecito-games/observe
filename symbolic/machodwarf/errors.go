// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package machodwarf

import (
	"errors"
	"fmt"
	"strings"

	"github.com/cafecito-games/observe/symbolic/symcache"
)

var (
	// ErrNotMachO indicates that a file or directory is not a valid Mach-O object or dSYM bundle.
	ErrNotMachO = errors.New("machodwarf: not a Mach-O object")

	// ErrMissingArch indicates that a Mach-O object does not contain the requested architecture.
	ErrMissingArch = errors.New("machodwarf: requested architecture not found")

	// ErrMissingUUID indicates that a Mach-O object has no LC_UUID load command.
	ErrMissingUUID = errors.New("machodwarf: missing LC_UUID load command")

	// ErrNoDWARF indicates that a Mach-O object contains no DWARF debug sections.
	ErrNoDWARF = errors.New("machodwarf: object contains no DWARF sections")

	// ErrEmptyBundle indicates that a dSYM bundle contains no Mach-O files under Contents/Resources/DWARF.
	ErrEmptyBundle = errors.New("machodwarf: dSYM bundle contains no DWARF objects")
)

// NotMachOError reports that a path is not a recognized Mach-O binary or dSYM bundle.
type NotMachOError struct {
	Path  string
	Cause error
}

// Error implements error.
func (e *NotMachOError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("machodwarf: %s: not a Mach-O object: %v", e.Path, e.Cause)
	}
	return fmt.Sprintf("machodwarf: %s: not a Mach-O object", e.Path)
}

// Unwrap returns ErrNotMachO so callers can match with errors.Is.
func (e *NotMachOError) Unwrap() error {
	return ErrNotMachO
}

// MissingArchError reports that a Mach-O binary does not contain the requested architecture,
// listing every architecture present in the binary.
type MissingArchError struct {
	Path      string
	Requested symcache.Arch
	Present   []symcache.Arch
}

// Error implements error.
func (e *MissingArchError) Error() string {
	names := make([]string, len(e.Present))
	for idx, arch := range e.Present {
		names[idx] = arch.String()
	}
	return fmt.Sprintf(
		"machodwarf: %s: architecture %s not found (present: %s)",
		e.Path,
		e.Requested.String(),
		strings.Join(names, ", "),
	)
}

// Unwrap returns ErrMissingArch so callers can match with errors.Is.
func (e *MissingArchError) Unwrap() error {
	return ErrMissingArch
}

// MissingUUIDError reports that a Mach-O object lacks an LC_UUID load command.
type MissingUUIDError struct {
	Path string
	Arch symcache.Arch
}

// Error implements error.
func (e *MissingUUIDError) Error() string {
	if e.Arch != symcache.ArchUnknown {
		return fmt.Sprintf("machodwarf: %s (%s): missing LC_UUID load command", e.Path, e.Arch.String())
	}
	return fmt.Sprintf("machodwarf: %s: missing LC_UUID load command", e.Path)
}

// Unwrap returns ErrMissingUUID so callers can match with errors.Is.
func (e *MissingUUIDError) Unwrap() error {
	return ErrMissingUUID
}

// NoDWARFError reports that a Mach-O object carries no DWARF sections.
// When a .debug companion exists alongside the object, CompanionPath names it.
type NoDWARFError struct {
	Path          string
	Arch          symcache.Arch
	CompanionPath string
	Cause         error
}

// Error implements error.
func (e *NoDWARFError) Error() string {
	prefix := fmt.Sprintf("machodwarf: %s", e.Path)
	if e.Arch != symcache.ArchUnknown {
		prefix = fmt.Sprintf("machodwarf: %s (%s)", e.Path, e.Arch.String())
	}
	if e.CompanionPath != "" {
		return fmt.Sprintf("%s: object contains no DWARF sections (found companion %s)", prefix, e.CompanionPath)
	}
	if e.Cause != nil {
		return fmt.Sprintf("%s: object contains no DWARF sections: %v", prefix, e.Cause)
	}
	return fmt.Sprintf("%s: object contains no DWARF sections", prefix)
}

// Unwrap returns ErrNoDWARF so callers can match with errors.Is.
func (e *NoDWARFError) Unwrap() error {
	return ErrNoDWARF
}

// EmptyBundleError reports that a dSYM bundle's Contents/Resources/DWARF directory is empty.
type EmptyBundleError struct {
	Path string
}

// Error implements error.
func (e *EmptyBundleError) Error() string {
	return fmt.Sprintf("machodwarf: %s: dSYM bundle contains no DWARF objects", e.Path)
}

// Unwrap returns ErrEmptyBundle so callers can match with errors.Is.
func (e *EmptyBundleError) Unwrap() error {
	return ErrEmptyBundle
}
