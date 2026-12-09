// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symcache

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidMagic indicates that the symcache magic header is absent or does not match Magic.
	ErrInvalidMagic = errors.New("symcache: invalid magic header")

	// ErrVersionTooNew indicates that the symcache format version is newer than FormatVersion.
	ErrVersionTooNew = errors.New("symcache: format version newer than supported")

	// ErrVersionTooOld indicates that the symcache format version is older than FormatVersion and requires a rebuild.
	ErrVersionTooOld = errors.New("symcache: format version older than supported; rebuild required")

	// ErrSectionOutOfBounds indicates that the header is truncated, a section offset or count exceeds the file bounds, or sections overlap.
	ErrSectionOutOfBounds = errors.New("symcache: section out of bounds")

	// ErrRangesUnsorted indicates that range entries are not sorted in strictly ascending order by relative address.
	ErrRangesUnsorted = errors.New("symcache: ranges not sorted ascending")

	// ErrStringOutOfBounds indicates that a string offset and length exceed the strings blob.
	ErrStringOutOfBounds = errors.New("symcache: string reference out of bounds")

	// ErrInvalidUTF8 indicates that a referenced string is not valid UTF-8.
	ErrInvalidUTF8 = errors.New("symcache: invalid UTF-8 string data")

	// ErrInvalidParent indicates that a function's parent index is out of bounds.
	ErrInvalidParent = errors.New("symcache: function parent index out of range")

	// ErrInlineCycle indicates that a function's inline parent chain contains a cycle.
	ErrInlineCycle = errors.New("symcache: inline parent chain contains a cycle")

	// ErrInvalidFuncIndex indicates that a range entry references a function index out of bounds.
	ErrInvalidFuncIndex = errors.New("symcache: function index out of range")

	// ErrInvalidFileIndex indicates that a range or function references a file index out of bounds.
	ErrInvalidFileIndex = errors.New("symcache: file index out of range")

	// ErrMissingTerminator indicates that a non-empty ranges section does not end with a terminator entry.
	ErrMissingTerminator = errors.New("symcache: missing terminator range entry")

	// ErrInvalidInput indicates that invalid records were supplied to a Writer.
	ErrInvalidInput = errors.New("symcache: invalid writer input")
)

// UnsupportedVersionError is returned when a symcache carries a format version
// other than FormatVersion. It unwraps to ErrVersionTooNew or ErrVersionTooOld.
type UnsupportedVersionError struct {
	Found     uint32
	Supported uint32
}

// Error implements the error interface, naming both the found and supported format versions.
func (e *UnsupportedVersionError) Error() string {
	if e.Found > e.Supported {
		return fmt.Sprintf("symcache: unsupported format version %d (supported version is %d)", e.Found, e.Supported)
	}
	return fmt.Sprintf("symcache: obsolete format version %d (supported version is %d; rebuild required)", e.Found, e.Supported)
}

// Unwrap returns ErrVersionTooNew when Found > Supported, or ErrVersionTooOld when Found < Supported.
func (e *UnsupportedVersionError) Unwrap() error {
	if e.Found > e.Supported {
		return ErrVersionTooNew
	}
	return ErrVersionTooOld
}
