// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import "fmt"

// Error describes a formula that could not be parsed or folded. Position and
// Length locate the offending span as rune offsets into the source expression
// so an editor can underline exactly the text at fault. Position is NoPosition
// when the failure concerns the expression as a whole rather than one span.
type Error struct {
	Message  string
	Position int
	Length   int
}

// NoPosition marks a Error that does not refer to a span of the input.
const NoPosition = -1

// Error returns the message suffixed with the rune offset of the offending
// span, or the bare message for a non-positional failure.
func (e *Error) Error() string {
	if e.Position == NoPosition {
		return e.Message
	}
	return fmt.Sprintf("%s at position %d", e.Message, e.Position)
}

func positionalError(position, length int, format string, args ...any) *Error {
	return &Error{
		Message:  fmt.Sprintf(format, args...),
		Position: position,
		Length:   length,
	}
}

func generalError(format string, args ...any) *Error {
	return &Error{
		Message:  fmt.Sprintf(format, args...),
		Position: NoPosition,
	}
}
