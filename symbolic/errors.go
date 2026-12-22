// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symbolic

import (
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrUnrecognizedObject indicates that an explicit input file is not a
	// recognized Mach-O, ELF or PE object.
	ErrUnrecognizedObject = errors.New("symbolic: unrecognized object format")

	// ErrNoObjectsFound indicates that discovery found no usable debug objects.
	ErrNoObjectsFound = errors.New("symbolic: no usable debug objects found")
)

// UnrecognizedObjectError reports that a file is not a recognized Mach-O, ELF or PE
// object, naming the offending path.
type UnrecognizedObjectError struct {
	Path  string
	Cause error
}

// Error implements error.
func (e *UnrecognizedObjectError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("symbolic: %s: not a recognized Mach-O, ELF or PE object: %v", e.Path, e.Cause)
	}
	return fmt.Sprintf("symbolic: %s: not a recognized Mach-O, ELF or PE object", e.Path)
}

// Unwrap returns ErrUnrecognizedObject so callers can match with errors.Is.
func (e *UnrecognizedObjectError) Unwrap() error {
	return ErrUnrecognizedObject
}

// NoObjectsFoundError reports that discovery found no usable debug objects under
// the provided path(s).
type NoObjectsFoundError struct {
	Paths []string
}

// Error implements error.
func (e *NoObjectsFoundError) Error() string {
	if len(e.Paths) == 0 {
		return "symbolic: no usable debug objects found"
	}
	return fmt.Sprintf("symbolic: no usable debug objects found in %s", strings.Join(e.Paths, ", "))
}

// Unwrap returns ErrNoObjectsFound so callers can match with errors.Is.
func (e *NoObjectsFoundError) Unwrap() error {
	return ErrNoObjectsFound
}
