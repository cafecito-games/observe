// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package logpredicate

import (
	"errors"
	"fmt"
)

// ErrInvalidPredicate is the sentinel error wrapped by all predicate parsing,
// validation, normalization, and compilation failures.
var ErrInvalidPredicate = errors.New("invalid log predicate")

// ValidationError describes a fail-closed log predicate validation failure.
type ValidationError struct {
	Field   string
	Message string
}

// Error implements the error interface.
func (e *ValidationError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("%s (%s): %s", ErrInvalidPredicate.Error(), e.Field, e.Message)
	}
	return fmt.Sprintf("%s: %s", ErrInvalidPredicate.Error(), e.Message)
}

// Unwrap allows callers to match ValidationError with errors.Is(..., ErrInvalidPredicate).
func (e *ValidationError) Unwrap() error {
	return ErrInvalidPredicate
}

func newValidationError(field, format string, args ...any) error {
	return &ValidationError{
		Field:   field,
		Message: fmt.Sprintf(format, args...),
	}
}
