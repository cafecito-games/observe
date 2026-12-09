// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dwarfbuild

import "errors"

var (
	// ErrNilData indicates that a nil *dwarf.Data was passed to the builder.
	ErrNilData = errors.New("dwarfbuild: nil DWARF data")

	// ErrNilOutput indicates that a nil io.Writer was passed to BuildTo.
	ErrNilOutput = errors.New("dwarfbuild: nil output writer")

	// ErrNoUsableUnits indicates that the DWARF data yielded zero usable compile units.
	ErrNoUsableUnits = errors.New("dwarfbuild: no usable compile units")
)
