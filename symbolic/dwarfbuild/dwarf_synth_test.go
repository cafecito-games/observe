// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dwarfbuild_test

import (
	"debug/dwarf"
	"encoding/binary"
	"testing"
)

// Minimal DWARF v4 constants for constructing synthetic debug sections in tests.
const (
	dwChildrenNo  = 0
	dwChildrenYes = 1

	dwFormAddr    = 0x01
	dwFormData2   = 0x05
	dwFormData4   = 0x06
	dwFormString  = 0x08
	dwFormData1   = 0x0b
	dwFormFlag    = 0x0c
	dwFormRef4    = 0x13
	dwFormSecOff  = 0x17
	dwFormFlagPrs = 0x19
)

type abbrevAttr struct {
	attr dwarf.Attr
	form uint64
}

type abbrevDecl struct {
	code        uint64
	tag         dwarf.Tag
	hasChildren uint8
	attrs       []abbrevAttr
}

func appendULEB128(buf []byte, value uint64) []byte {
	for {
		b := byte(value & 0x7f)
		value >>= 7
		if value != 0 {
			b |= 0x80
		}
		buf = append(buf, b)
		if value == 0 {
			return buf
		}
	}
}

func appendSLEB128(buf []byte, value int64) []byte {
	for {
		b := byte(value & 0x7f)
		value >>= 7
		done := (value == 0 && (b&0x40) == 0) || (value == -1 && (b&0x40) != 0)
		if !done {
			b |= 0x80
		}
		buf = append(buf, b)
		if done {
			return buf
		}
	}
}

func encodeAbbrevTable(decls []abbrevDecl) []byte {
	var out []byte
	for _, decl := range decls {
		out = appendULEB128(out, decl.code)
		out = appendULEB128(out, uint64(decl.tag))
		out = append(out, decl.hasChildren)
		for _, attr := range decl.attrs {
			out = appendULEB128(out, uint64(attr.attr))
			out = appendULEB128(out, attr.form)
		}
		out = append(out, 0, 0)
	}
	out = append(out, 0)
	return out
}

// buildCompileUnit wraps a DIE body in a 32-bit DWARF v4 compile unit header (address_size = 8).
func buildCompileUnit(abbrevOffset uint32, body []byte) []byte {
	unitLength := uint32(2 + 4 + 1 + len(body))
	buf := make([]byte, 0, 4+unitLength)
	buf = binary.LittleEndian.AppendUint32(buf, unitLength)
	buf = binary.LittleEndian.AppendUint16(buf, 4) // DWARF version 4
	buf = binary.LittleEndian.AppendUint32(buf, abbrevOffset)
	buf = append(buf, 8) // address size = 8
	buf = append(buf, body...)
	return buf
}

type synthLineRow struct {
	addr        uint64
	file        uint64 // 1-based in DWARF v4
	line        int64
	endSequence bool
	defineFile  string // if non-empty, emits DW_LNE_define_file before the row
}

// buildLineProgram encodes a minimal DWARF v4 line table for a single compile unit.
func buildLineProgram(dirs []string, files []struct {
	name   string
	dirIdx uint64
}, rows []synthLineRow) []byte {
	var header []byte
	header = append(header, 1) // minimum_instruction_length
	header = append(header, 1) // maximum_operations_per_instruction
	header = append(header, 1) // default_is_stmt
	header = append(header, 1) // line_base (signed int8 = 1)
	header = append(header, 1) // line_range
	header = append(header, 1) // opcode_base (no standard opcodes needed; we use extended/standard explicitly? Wait: opcode_base=13)
	// Replace opcode_base with 13 and standard_opcode_lengths for DWARF v4.
	header[len(header)-1] = 13
	header = append(header, 0, 1, 1, 1, 1, 0, 0, 0, 1, 0, 0, 1)

	for _, dir := range dirs {
		header = append(header, dir...)
		header = append(header, 0)
	}
	header = append(header, 0) // end of include_directories

	for _, file := range files {
		header = append(header, file.name...)
		header = append(header, 0)
		header = appendULEB128(header, file.dirIdx)
		header = appendULEB128(header, 0) // mtime
		header = appendULEB128(header, 0) // size
	}
	header = append(header, 0) // end of file_names

	var prog []byte
	curFile := uint64(1)
	curLine := int64(1)
	for _, row := range rows {
		if row.defineFile != "" {
			// DW_LNE_define_file (extended opcode 3): filename\0, dir_idx(0), mtime(0), size(0)
			payload := make([]byte, 0, len(row.defineFile)+4)
			payload = append(payload, 3)
			payload = append(payload, row.defineFile...)
			payload = append(payload, 0, 0, 0, 0)
			prog = append(prog, 0) // extended opcode escape
			prog = appendULEB128(prog, uint64(len(payload)))
			prog = append(prog, payload...)
		}

		// DW_LNE_set_address (extended opcode 2)
		prog = append(prog, 0) // extended opcode escape
		prog = appendULEB128(prog, 1+8)
		prog = append(prog, 2) // DW_LNE_set_address
		prog = binary.LittleEndian.AppendUint64(prog, row.addr)

		if row.endSequence {
			// DW_LNE_end_sequence (extended opcode 1)
			prog = append(prog, 0)
			prog = appendULEB128(prog, 1)
			prog = append(prog, 1)
			curFile = 1
			curLine = 1
			continue
		}

		if row.file != curFile {
			prog = append(prog, 4) // DW_LNS_set_file
			prog = appendULEB128(prog, row.file)
			curFile = row.file
		}
		if row.line != curLine {
			prog = append(prog, 3) // DW_LNS_advance_line
			prog = appendSLEB128(prog, row.line-curLine)
			curLine = row.line
		}
		prog = append(prog, 1) // DW_LNS_copy
	}

	var unit []byte
	unitLength := uint32(2 + 4 + len(header) + len(prog))
	unit = binary.LittleEndian.AppendUint32(unit, unitLength)
	unit = binary.LittleEndian.AppendUint16(unit, 4) // DWARF v4
	unit = binary.LittleEndian.AppendUint32(unit, uint32(len(header)))
	unit = append(unit, header...)
	unit = append(unit, prog...)
	return unit
}

// buildRangesSection encodes a DWARF v4 .debug_ranges list of [low, high) pairs terminated by (0, 0).
func buildRangesSection(pairs [][2]uint64) []byte {
	buf := make([]byte, 0, (len(pairs)+1)*16)
	for _, pair := range pairs {
		buf = binary.LittleEndian.AppendUint64(buf, pair[0])
		buf = binary.LittleEndian.AppendUint64(buf, pair[1])
	}
	buf = binary.LittleEndian.AppendUint64(buf, 0)
	buf = binary.LittleEndian.AppendUint64(buf, 0)
	return buf
}

func mustNewDWARF(t *testing.T, abbrev []byte, info []byte, line []byte, ranges []byte) *dwarf.Data {
	t.Helper()
	data, err := dwarf.New(abbrev, nil, nil, info, line, nil, ranges, nil)
	if err != nil {
		t.Fatalf("dwarf.New failed: %v", err)
	}
	return data
}
