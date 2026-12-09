// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dwarfbuild_test

import (
	"bytes"
	"debug/dwarf"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"testing"

	"github.com/cafecito-games/observe/symbolic/dwarfbuild"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

func testBuildOpts() dwarfbuild.Options {
	return dwarfbuild.Options{
		DebugID:    [16]byte{0xaa, 0xbb, 0xcc, 0xdd, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12},
		Arch:       symcache.ArchARM64,
		ObjectKind: symcache.ObjectKindMachO,
	}
}

func TestDiscontiguousRanges(t *testing.T) {
	abbrev := encodeAbbrevTable([]abbrevDecl{
		{
			code:        1,
			tag:         dwarf.TagCompileUnit,
			hasChildren: dwChildrenYes,
			attrs: []abbrevAttr{
				{attr: dwarf.AttrCompDir, form: dwFormString},
				{attr: dwarf.AttrStmtList, form: dwFormSecOff},
				{attr: dwarf.AttrLowpc, form: dwFormAddr},
			},
		},
		{
			code:        2,
			tag:         dwarf.TagSubprogram,
			hasChildren: dwChildrenNo,
			attrs: []abbrevAttr{
				{attr: dwarf.AttrLinkageName, form: dwFormString},
				{attr: dwarf.AttrRanges, form: dwFormSecOff},
			},
		},
	})

	rangesSec := buildRangesSection([][2]uint64{
		{0x100, 0x140},
		{0x200, 0x240},
	})

	lineSec := buildLineProgram(
		nil,
		[]struct {
			name   string
			dirIdx uint64
		}{{name: "split.cpp", dirIdx: 0}},
		[]synthLineRow{
			{addr: 0x100, file: 1, line: 10},
			{addr: 0x140, endSequence: true},
			{addr: 0x200, file: 1, line: 25},
			{addr: 0x240, endSequence: true},
		},
	)

	var body []byte
	body = appendULEB128(body, 1) // CU
	body = append(body, "/src/split\x00"...)
	body = binary.LittleEndian.AppendUint32(body, 0) // stmt_list = 0
	body = binary.LittleEndian.AppendUint64(body, 0) // low_pc base = 0

	body = appendULEB128(body, 2) // Subprogram with DW_AT_ranges
	body = append(body, "_ZN5Split4workEv\x00"...)
	body = binary.LittleEndian.AppendUint32(body, 0) // ranges offset = 0
	body = append(body, 0)                           // end CU children

	data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), lineSec, rangesSec)
	raw, res, err := dwarfbuild.Build(data, testBuildOpts())
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if res.UnitsProcessed != 1 {
		t.Fatalf("UnitsProcessed = %d, want 1", res.UnitsProcessed)
	}

	reader, err := symcache.OpenBytes(raw)
	if err != nil {
		t.Fatalf("OpenBytes failed: %v", err)
	}

	// First range resolves.
	frames, found, err := reader.Lookup(0x120)
	if err != nil || !found || len(frames) != 1 {
		t.Fatalf("Lookup(0x120) = (%+v, %v, %v), want 1 frame", frames, found, err)
	}
	if frames[0] != (symcache.Frame{Function: "Split::work()", File: "/src/split/split.cpp", Line: 10}) {
		t.Fatalf("Lookup(0x120) frame = %+v", frames[0])
	}

	// Gap between discontiguous ranges must NOT resolve.
	if frames, found, err := reader.Lookup(0x160); err != nil || found {
		t.Fatalf("Lookup(0x160) = (%+v, %v, %v), want not found", frames, found, err)
	}

	// Second range resolves.
	frames, found, err = reader.Lookup(0x210)
	if err != nil || !found || len(frames) != 1 {
		t.Fatalf("Lookup(0x210) = (%+v, %v, %v), want 1 frame", frames, found, err)
	}
	if frames[0] != (symcache.Frame{Function: "Split::work()", File: "/src/split/split.cpp", Line: 25}) {
		t.Fatalf("Lookup(0x210) frame = %+v", frames[0])
	}

	// Past end of second range must NOT resolve.
	if frames, found, err := reader.Lookup(0x240); err != nil || found {
		t.Fatalf("Lookup(0x240) = (%+v, %v, %v), want not found", frames, found, err)
	}
}

func TestImageBaseSubtraction(t *testing.T) {
	abbrev := encodeAbbrevTable([]abbrevDecl{
		{
			code:        1,
			tag:         dwarf.TagCompileUnit,
			hasChildren: dwChildrenYes,
			attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
		},
		{
			code:        2,
			tag:         dwarf.TagSubprogram,
			hasChildren: dwChildrenNo,
			attrs: []abbrevAttr{
				{attr: dwarf.AttrName, form: dwFormString},
				{attr: dwarf.AttrLowpc, form: dwFormAddr},
				{attr: dwarf.AttrHighpc, form: dwFormData4},
			},
		},
	})

	const imageBase uint64 = 0x100000000

	var body []byte
	body = appendULEB128(body, 1)
	body = append(body, "/ios/build\x00"...)

	// Valid function above imageBase.
	body = appendULEB128(body, 2)
	body = append(body, "valid_func\x00"...)
	body = binary.LittleEndian.AppendUint64(body, imageBase+0x4000)
	body = binary.LittleEndian.AppendUint32(body, 0x40)

	// Out-of-bounds function below imageBase (should be dropped).
	body = appendULEB128(body, 2)
	body = append(body, "below_base\x00"...)
	body = binary.LittleEndian.AppendUint64(body, 0x100)
	body = binary.LittleEndian.AppendUint32(body, 0x20)

	body = append(body, 0)

	data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), nil, nil)
	opts := testBuildOpts()
	opts.ImageBase = imageBase

	raw, res, err := dwarfbuild.Build(data, opts)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if res.DroppedRecords < 1 {
		t.Fatalf("DroppedRecords = %d, want >= 1", res.DroppedRecords)
	}

	reader, err := symcache.OpenBytes(raw)
	if err != nil {
		t.Fatalf("OpenBytes failed: %v", err)
	}
	frames, found, err := reader.Lookup(0x4010)
	if err != nil || !found || len(frames) != 1 || frames[0].Function != "valid_func" {
		t.Fatalf("Lookup(0x4010) = (%+v, %v, %v), want valid_func", frames, found, err)
	}
}

func TestSpecificationFallbackAndOverlaps(t *testing.T) {
	abbrev := encodeAbbrevTable([]abbrevDecl{
		{
			code:        1,
			tag:         dwarf.TagCompileUnit,
			hasChildren: dwChildrenYes,
			attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
		},
		{
			// Specification declaration with linkage name.
			code:        2,
			tag:         dwarf.TagSubprogram,
			hasChildren: dwChildrenNo,
			attrs: []abbrevAttr{
				{attr: dwarf.AttrLinkageName, form: dwFormString},
				{attr: dwarf.AttrDeclaration, form: dwFormFlagPrs},
			},
		},
		{
			// Abstract origin with no name, pointing to DW_AT_specification.
			code:        3,
			tag:         dwarf.TagSubprogram,
			hasChildren: dwChildrenNo,
			attrs: []abbrevAttr{
				{attr: dwarf.AttrSpecification, form: dwFormRef4},
				{attr: dwarf.AttrInline, form: dwFormData1},
			},
		},
		{
			// Concrete subprogram with children.
			code:        4,
			tag:         dwarf.TagSubprogram,
			hasChildren: dwChildrenYes,
			attrs: []abbrevAttr{
				{attr: dwarf.AttrName, form: dwFormString},
				{attr: dwarf.AttrLowpc, form: dwFormAddr},
				{attr: dwarf.AttrHighpc, form: dwFormData4},
			},
		},
		{
			// Inlined subroutine pointing to abstract origin.
			code:        5,
			tag:         dwarf.TagInlinedSubroutine,
			hasChildren: dwChildrenNo,
			attrs: []abbrevAttr{
				{attr: dwarf.AttrAbstractOrigin, form: dwFormRef4},
				{attr: dwarf.AttrLowpc, form: dwFormAddr},
				{attr: dwarf.AttrHighpc, form: dwFormData4},
				{attr: dwarf.AttrCallLine, form: dwFormData2},
			},
		},
		{
			// Concrete subprogram without children (for narrowest-wins overlap test).
			code:        6,
			tag:         dwarf.TagSubprogram,
			hasChildren: dwChildrenNo,
			attrs: []abbrevAttr{
				{attr: dwarf.AttrName, form: dwFormString},
				{attr: dwarf.AttrLowpc, form: dwFormAddr},
				{attr: dwarf.AttrHighpc, form: dwFormData4},
			},
		},
	})

	// CU header size is 11 bytes (4 len + 2 ver + 4 abbrev + 1 addr_size).
	const headerSize = 11

	var body []byte
	body = appendULEB128(body, 1) // CU
	body = append(body, "/spec/test\x00"...)

	specOffset := uint32(headerSize + len(body))
	body = appendULEB128(body, 2)
	body = append(body, "_ZN4Spec6helperEi\x00"...)

	originOffset := uint32(headerSize + len(body))
	body = appendULEB128(body, 3)
	body = binary.LittleEndian.AppendUint32(body, specOffset)
	body = append(body, 1) // DW_INL_inlined

	// Outer function [0x100, 0x200) containing inlined [0x100, 0x200) (exact same range -> inline must win).
	body = appendULEB128(body, 4)
	body = append(body, "outer_caller\x00"...)
	body = binary.LittleEndian.AppendUint64(body, 0x100)
	body = binary.LittleEndian.AppendUint32(body, 0x100)

	body = appendULEB128(body, 5)
	body = binary.LittleEndian.AppendUint32(body, originOffset)
	body = binary.LittleEndian.AppendUint64(body, 0x100)
	body = binary.LittleEndian.AppendUint32(body, 0x100)
	body = binary.LittleEndian.AppendUint16(body, 77)

	body = append(body, 0) // end outer_caller children

	// Two overlapping sibling subprograms: wide [0x300, 0x400) and narrow [0x320, 0x340).
	body = appendULEB128(body, 6)
	body = append(body, "wide_func\x00"...)
	body = binary.LittleEndian.AppendUint64(body, 0x300)
	body = binary.LittleEndian.AppendUint32(body, 0x100)

	body = appendULEB128(body, 6)
	body = append(body, "narrow_func\x00"...)
	body = binary.LittleEndian.AppendUint64(body, 0x320)
	body = binary.LittleEndian.AppendUint32(body, 0x20)

	body = append(body, 0) // end CU children

	data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), nil, nil)
	raw, _, err := dwarfbuild.Build(data, testBuildOpts())
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	reader, err := symcache.OpenBytes(raw)
	if err != nil {
		t.Fatalf("OpenBytes failed: %v", err)
	}

	// Inline beats outer even when ranges are identical, and resolves name via origin -> specification.
	frames, found, err := reader.Lookup(0x150)
	if err != nil || !found || len(frames) != 2 {
		t.Fatalf("Lookup(0x150) = (%+v, %v, %v), want 2 frames", frames, found, err)
	}
	if frames[0].Function != "Spec::helper(int)" || frames[1].Function != "outer_caller" || frames[1].Line != 77 {
		t.Fatalf("Lookup(0x150) frames = %+v", frames)
	}

	// Narrow sibling wins over wide sibling inside [0x320, 0x340), wide wins outside.
	frames, found, err = reader.Lookup(0x310)
	if err != nil || !found || len(frames) != 1 || frames[0].Function != "wide_func" {
		t.Fatalf("Lookup(0x310) = (%+v, %v, %v), want wide_func", frames, found, err)
	}
	frames, found, err = reader.Lookup(0x330)
	if err != nil || !found || len(frames) != 1 || frames[0].Function != "narrow_func" {
		t.Fatalf("Lookup(0x330) = (%+v, %v, %v), want narrow_func", frames, found, err)
	}
	frames, found, err = reader.Lookup(0x350)
	if err != nil || !found || len(frames) != 1 || frames[0].Function != "wide_func" {
		t.Fatalf("Lookup(0x350) = (%+v, %v, %v), want wide_func", frames, found, err)
	}
}

func TestFailClosedCorpus(t *testing.T) {
	t.Run("truncated_unit_skipped_valid_unit_preserved", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
			},
			{
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
		})

		// Unit 1: valid CU header, but truncated child DIE (abbrev 2 missing high_pc bytes).
		var badBody []byte
		badBody = appendULEB128(badBody, 1)
		badBody = append(badBody, "/bad/unit\x00"...)
		badBody = appendULEB128(badBody, 2)
		badBody = append(badBody, "broken_fn\x00"...)
		badBody = append(badBody, 0x01, 0x02) // truncated addr!
		badUnit := buildCompileUnit(0, badBody)

		// Unit 2: valid CU with one function.
		var goodBody []byte
		goodBody = appendULEB128(goodBody, 1)
		goodBody = append(goodBody, "/good/unit\x00"...)
		goodBody = appendULEB128(goodBody, 2)
		goodBody = append(goodBody, "surviving_fn\x00"...)
		goodBody = binary.LittleEndian.AppendUint64(goodBody, 0x500)
		goodBody = binary.LittleEndian.AppendUint32(goodBody, 0x30)
		goodBody = append(goodBody, 0)
		goodUnit := buildCompileUnit(0, goodBody)

		info := append(badUnit, goodUnit...)
		data := mustNewDWARF(t, abbrev, info, nil, nil)

		raw, res, err := dwarfbuild.Build(data, testBuildOpts())
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		if res.UnitsSkipped != 1 || res.UnitsProcessed != 1 {
			t.Fatalf("stats = %+v, want UnitsSkipped=1 UnitsProcessed=1", res)
		}
		if len(res.CompDirs) != 1 || res.CompDirs[0] != "/good/unit" {
			t.Fatalf("CompDirs = %v, want [/good/unit]", res.CompDirs)
		}

		reader, err := symcache.OpenBytes(raw)
		if err != nil {
			t.Fatalf("OpenBytes failed: %v", err)
		}
		frames, found, err := reader.Lookup(0x510)
		if err != nil || !found || len(frames) != 1 || frames[0].Function != "surviving_fn" {
			t.Fatalf("Lookup(0x510) = (%+v, %v, %v), want surviving_fn", frames, found, err)
		}
	})

	t.Run("unit_without_line_program", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
			},
			{
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
		})

		var body []byte
		body = appendULEB128(body, 1)
		body = append(body, "/no/lines\x00"...)
		body = appendULEB128(body, 2)
		body = append(body, "no_line_func\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x100)
		body = binary.LittleEndian.AppendUint32(body, 0x20)
		body = append(body, 0)

		data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), nil, nil)
		raw, res, err := dwarfbuild.Build(data, testBuildOpts())
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		if res.UnitsProcessed != 1 {
			t.Fatalf("UnitsProcessed = %d, want 1", res.UnitsProcessed)
		}
		reader, err := symcache.OpenBytes(raw)
		if err != nil {
			t.Fatalf("OpenBytes failed: %v", err)
		}
		frames, found, err := reader.Lookup(0x108)
		if err != nil || !found || len(frames) != 1 {
			t.Fatalf("Lookup(0x108) = (%+v, %v, %v), want 1 frame", frames, found, err)
		}
		if frames[0] != (symcache.Frame{Function: "no_line_func", File: "", Line: 0}) {
			t.Fatalf("frame = %+v, want empty file and line 0", frames[0])
		}
	})

	t.Run("unresolvable_abstract_origin_records_empty_name", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
			},
			{
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenYes,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
			{
				code:        3,
				tag:         dwarf.TagInlinedSubroutine,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrAbstractOrigin, form: dwFormRef4},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
					{attr: dwarf.AttrCallLine, form: dwFormData2},
				},
			},
		})

		var body []byte
		body = appendULEB128(body, 1)
		body = append(body, "/bad/origin\x00"...)

		body = appendULEB128(body, 2)
		body = append(body, "parent_fn\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x100)
		body = binary.LittleEndian.AppendUint32(body, 0x50)

		// Inlined subroutine pointing to bogus offset 0xFFFF.
		body = appendULEB128(body, 3)
		body = binary.LittleEndian.AppendUint32(body, 0xFFFF)
		body = binary.LittleEndian.AppendUint64(body, 0x110)
		body = binary.LittleEndian.AppendUint32(body, 0x20)
		body = binary.LittleEndian.AppendUint16(body, 33)

		body = append(body, 0) // end parent_fn
		body = append(body, 0) // end CU

		data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), nil, nil)
		raw, _, err := dwarfbuild.Build(data, testBuildOpts())
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		reader, err := symcache.OpenBytes(raw)
		if err != nil {
			t.Fatalf("OpenBytes failed: %v", err)
		}
		frames, found, err := reader.Lookup(0x118)
		if err != nil || !found || len(frames) != 2 {
			t.Fatalf("Lookup(0x118) = (%+v, %v, %v), want 2 frames", frames, found, err)
		}
		if frames[0].Function != "" {
			t.Fatalf("inner frame function = %q, want empty string", frames[0].Function)
		}
		if frames[1].Function != "parent_fn" || frames[1].Line != 33 {
			t.Fatalf("outer frame = %+v, want parent_fn:33", frames[1])
		}
	})

	t.Run("truncated_last_unit_not_double_counted", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
			},
			{
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
		})

		var goodBody []byte
		goodBody = appendULEB128(goodBody, 1)
		goodBody = append(goodBody, "/first/good\x00"...)
		goodBody = appendULEB128(goodBody, 2)
		goodBody = append(goodBody, "first_fn\x00"...)
		goodBody = binary.LittleEndian.AppendUint64(goodBody, 0x100)
		goodBody = binary.LittleEndian.AppendUint32(goodBody, 0x20)
		goodBody = append(goodBody, 0)
		goodUnit := buildCompileUnit(0, goodBody)

		var badBody []byte
		badBody = appendULEB128(badBody, 1)
		badBody = append(badBody, "/last/bad\x00"...)
		badBody = appendULEB128(badBody, 2)
		badBody = append(badBody, "trunc_fn\x00"...)
		badBody = append(badBody, 0x01, 0x02) // truncated addr
		badUnit := buildCompileUnit(0, badBody)

		info := append(goodUnit, badUnit...)
		data := mustNewDWARF(t, abbrev, info, nil, nil)

		_, res, err := dwarfbuild.Build(data, testBuildOpts())
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		if res.UnitsProcessed != 1 || res.UnitsSkipped != 1 {
			t.Fatalf("stats = %+v, want UnitsProcessed=1 UnitsSkipped=1", res)
		}
	})

	t.Run("cyclic_abstract_origin_records_empty_name", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
			},
			{
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrAbstractOrigin, form: dwFormRef4},
					{attr: dwarf.AttrInline, form: dwFormData1},
				},
			},
			{
				code:        3,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenYes,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
			{
				code:        4,
				tag:         dwarf.TagInlinedSubroutine,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrAbstractOrigin, form: dwFormRef4},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
					{attr: dwarf.AttrCallLine, form: dwFormData2},
				},
			},
		})

		const headerSize = 11
		var body []byte
		body = appendULEB128(body, 1)
		body = append(body, "/cycle\x00"...)

		// Self-cyclic abstract subprogram (points to its own offset).
		cycleOffset := uint32(headerSize + len(body))
		body = appendULEB128(body, 2)
		body = binary.LittleEndian.AppendUint32(body, cycleOffset)
		body = append(body, 1)

		body = appendULEB128(body, 3)
		body = append(body, "outer_cycle\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x100)
		body = binary.LittleEndian.AppendUint32(body, 0x40)

		body = appendULEB128(body, 4)
		body = binary.LittleEndian.AppendUint32(body, cycleOffset)
		body = binary.LittleEndian.AppendUint64(body, 0x110)
		body = binary.LittleEndian.AppendUint32(body, 0x10)
		body = binary.LittleEndian.AppendUint16(body, 55)

		body = append(body, 0)
		body = append(body, 0)

		data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), nil, nil)
		raw, _, err := dwarfbuild.Build(data, testBuildOpts())
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		reader, err := symcache.OpenBytes(raw)
		if err != nil {
			t.Fatalf("OpenBytes failed: %v", err)
		}
		frames, found, err := reader.Lookup(0x114)
		if err != nil || !found || len(frames) != 2 {
			t.Fatalf("Lookup(0x114) = (%+v, %v, %v), want 2 frames", frames, found, err)
		}
		if frames[0].Function != "" || frames[1].Function != "outer_cycle" || frames[1].Line != 55 {
			t.Fatalf("Lookup(0x114) frames = %+v", frames)
		}
	})

	t.Run("inline_with_name_and_unresolvable_abstract_origin_records_empty_name", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
			},
			{
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenYes,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
			{
				code:        3,
				tag:         dwarf.TagInlinedSubroutine,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrAbstractOrigin, form: dwFormRef4},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
					{attr: dwarf.AttrCallLine, form: dwFormData2},
				},
			},
		})

		var body []byte
		body = appendULEB128(body, 1)
		body = append(body, "/named/bad/origin\x00"...)

		body = appendULEB128(body, 2)
		body = append(body, "parent_fn\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x100)
		body = binary.LittleEndian.AppendUint32(body, 0x50)

		// Inline DIE has both DW_AT_name and an unresolvable DW_AT_abstract_origin.
		body = appendULEB128(body, 3)
		body = append(body, "stale_local_name\x00"...)
		body = binary.LittleEndian.AppendUint32(body, 0xFFFF)
		body = binary.LittleEndian.AppendUint64(body, 0x110)
		body = binary.LittleEndian.AppendUint32(body, 0x20)
		body = binary.LittleEndian.AppendUint16(body, 66)

		body = append(body, 0)
		body = append(body, 0)

		data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), nil, nil)
		raw, _, err := dwarfbuild.Build(data, testBuildOpts())
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		reader, err := symcache.OpenBytes(raw)
		if err != nil {
			t.Fatalf("OpenBytes failed: %v", err)
		}
		frames, found, err := reader.Lookup(0x118)
		if err != nil || !found || len(frames) != 2 {
			t.Fatalf("Lookup(0x118) = (%+v, %v, %v), want 2 frames", frames, found, err)
		}
		if frames[0].Function != "" {
			t.Fatalf("inner frame function = %q, want empty string on unresolvable abstract_origin", frames[0].Function)
		}
		if frames[1].Function != "parent_fn" || frames[1].Line != 66 {
			t.Fatalf("outer frame = %+v, want parent_fn:66", frames[1])
		}
	})

	t.Run("valid_named_abstract_origin_with_dangling_specification_preserves_name", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
			},
			{
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrSpecification, form: dwFormRef4},
					{attr: dwarf.AttrInline, form: dwFormData1},
				},
			},
			{
				code:        3,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenYes,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
			{
				code:        4,
				tag:         dwarf.TagInlinedSubroutine,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrAbstractOrigin, form: dwFormRef4},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
					{attr: dwarf.AttrCallLine, form: dwFormData2},
				},
			},
		})

		const headerSize = 11
		var body []byte
		body = appendULEB128(body, 1)
		body = append(body, "/origin/dangling/spec\x00"...)

		// Valid abstract origin with DW_AT_name and a dangling DW_AT_specification.
		originOffset := uint32(headerSize + len(body))
		body = appendULEB128(body, 2)
		body = append(body, "origin_preserved_name\x00"...)
		body = binary.LittleEndian.AppendUint32(body, 0xFFFF)
		body = append(body, 1)

		body = appendULEB128(body, 3)
		body = append(body, "outer_fn\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x100)
		body = binary.LittleEndian.AppendUint32(body, 0x40)

		body = appendULEB128(body, 4)
		body = binary.LittleEndian.AppendUint32(body, originOffset)
		body = binary.LittleEndian.AppendUint64(body, 0x110)
		body = binary.LittleEndian.AppendUint32(body, 0x10)
		body = binary.LittleEndian.AppendUint16(body, 91)

		body = append(body, 0)
		body = append(body, 0)

		data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), nil, nil)
		raw, _, err := dwarfbuild.Build(data, testBuildOpts())
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		reader, err := symcache.OpenBytes(raw)
		if err != nil {
			t.Fatalf("OpenBytes failed: %v", err)
		}
		frames, found, err := reader.Lookup(0x114)
		if err != nil || !found || len(frames) != 2 {
			t.Fatalf("Lookup(0x114) = (%+v, %v, %v), want 2 frames", frames, found, err)
		}
		if frames[0].Function != "origin_preserved_name" || frames[1].Function != "outer_fn" || frames[1].Line != 91 {
			t.Fatalf("Lookup(0x114) frames = %+v, want [origin_preserved_name, outer_fn:91]", frames)
		}
	})

	t.Run("rangeless_parent_not_materialized_for_ranged_inlined_child", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
			},
			{
				// Rangeless subprogram with children.
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenYes,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
				},
			},
			{
				// Ranged inlined subroutine without children.
				code:        3,
				tag:         dwarf.TagInlinedSubroutine,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
					{attr: dwarf.AttrCallLine, form: dwFormData2},
				},
			},
			{
				// Ranged subprogram with children.
				code:        4,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenYes,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
			{
				// Rangeless inlined subroutine with children.
				code:        5,
				tag:         dwarf.TagInlinedSubroutine,
				hasChildren: dwChildrenYes,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrCallLine, form: dwFormData2},
				},
			},
		})

		var body []byte
		body = appendULEB128(body, 1)
		body = append(body, "/rangeless/parent\x00"...)

		// Case 1: rangeless subprogram containing a ranged inlined child.
		body = appendULEB128(body, 2)
		body = append(body, "rangeless_outer\x00"...)
		body = appendULEB128(body, 3)
		body = append(body, "ranged_orphan_inline\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x100)
		body = binary.LittleEndian.AppendUint32(body, 0x20)
		body = binary.LittleEndian.AppendUint16(body, 11)
		body = append(body, 0) // end rangeless_outer

		// Case 2: ranged outer -> rangeless middle inline -> ranged inner inline.
		body = appendULEB128(body, 4)
		body = append(body, "ranged_outer\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x200)
		body = binary.LittleEndian.AppendUint32(body, 0x40)
		body = appendULEB128(body, 5)
		body = append(body, "rangeless_mid\x00"...)
		body = binary.LittleEndian.AppendUint16(body, 22)
		body = appendULEB128(body, 3)
		body = append(body, "ranged_inner\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x210)
		body = binary.LittleEndian.AppendUint32(body, 0x10)
		body = binary.LittleEndian.AppendUint16(body, 33)
		body = append(body, 0) // end rangeless_mid
		body = append(body, 0) // end ranged_outer

		body = append(body, 0) // end CU

		data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), nil, nil)
		raw, res, err := dwarfbuild.Build(data, testBuildOpts())
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		if res.DroppedRecords != 2 {
			t.Fatalf("DroppedRecords = %d, want 2 (rangeless_outer + rangeless_mid)", res.DroppedRecords)
		}

		reader, err := symcache.OpenBytes(raw)
		if err != nil {
			t.Fatalf("OpenBytes failed: %v", err)
		}
		if reader.Header().FuncsCount != 3 {
			t.Fatalf("FuncsCount = %d, want 3 (no rangeless functions emitted)", reader.Header().FuncsCount)
		}

		frames, found, err := reader.Lookup(0x108)
		if err != nil || !found || len(frames) != 1 || frames[0].Function != "ranged_orphan_inline" {
			t.Fatalf("Lookup(0x108) = (%+v, %v, %v), want [ranged_orphan_inline]", frames, found, err)
		}

		frames, found, err = reader.Lookup(0x214)
		if err != nil || !found || len(frames) != 2 {
			t.Fatalf("Lookup(0x214) = (%+v, %v, %v), want 2 frames", frames, found, err)
		}
		if frames[0].Function != "ranged_inner" || frames[1].Function != "ranged_outer" || frames[1].Line != 33 {
			t.Fatalf("Lookup(0x214) frames = %+v, want [ranged_inner, ranged_outer:33]", frames)
		}
	})

	t.Run("dynamic_define_file_resolved_for_call_file", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrCompDir, form: dwFormString},
					{attr: dwarf.AttrStmtList, form: dwFormSecOff},
				},
			},
			{
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenYes,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
			{
				code:        3,
				tag:         dwarf.TagInlinedSubroutine,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
					{attr: dwarf.AttrCallFile, form: dwFormData2},
					{attr: dwarf.AttrCallLine, form: dwFormData2},
				},
			},
		})

		// File 1 is in the line table header; File 2 is added dynamically via DW_LNE_define_file.
		lineSec := buildLineProgram(
			nil,
			[]struct {
				name   string
				dirIdx uint64
			}{{name: "header_file.cpp", dirIdx: 0}},
			[]synthLineRow{
				{addr: 0x100, file: 1, line: 5, defineFile: "dynamic_callsite.h"},
				{addr: 0x110, file: 2, line: 19},
				{addr: 0x130, endSequence: true},
			},
		)

		var body []byte
		body = appendULEB128(body, 1)
		body = append(body, "/dyn\x00"...)
		body = binary.LittleEndian.AppendUint32(body, 0)

		body = appendULEB128(body, 2)
		body = append(body, "outer_dyn\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x100)
		body = binary.LittleEndian.AppendUint32(body, 0x30)

		body = appendULEB128(body, 3)
		body = append(body, "inner_dyn\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x110)
		body = binary.LittleEndian.AppendUint32(body, 0x10)
		body = binary.LittleEndian.AppendUint16(body, 2) // dynamically defined file #2!
		body = binary.LittleEndian.AppendUint16(body, 44)

		body = append(body, 0)
		body = append(body, 0)

		data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), lineSec, nil)
		raw, _, err := dwarfbuild.Build(data, testBuildOpts())
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		reader, err := symcache.OpenBytes(raw)
		if err != nil {
			t.Fatalf("OpenBytes failed: %v", err)
		}
		frames, found, err := reader.Lookup(0x114)
		if err != nil || !found || len(frames) != 2 {
			t.Fatalf("Lookup(0x114) = (%+v, %v, %v), want 2 frames", frames, found, err)
		}
		if frames[1].Function != "outer_dyn" || frames[1].File != "/dyn/dynamic_callsite.h" || frames[1].Line != 44 {
			t.Fatalf("outer frame = %+v, want outer_dyn at /dyn/dynamic_callsite.h:44", frames[1])
		}
	})

	t.Run("inline_range_outside_parent_not_clamped_and_no_addr_parent_inference", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
			},
			{
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenYes,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
			{
				code:        3,
				tag:         dwarf.TagInlinedSubroutine,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
					{attr: dwarf.AttrCallLine, form: dwFormData2},
				},
			},
			{
				code:        4,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
		})

		var body []byte
		body = appendULEB128(body, 1)
		body = append(body, "/outside/parent\x00"...)

		// Parent covers [0x100, 0x150), child inline covers [0x120, 0x180).
		body = appendULEB128(body, 2)
		body = append(body, "real_parent\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x100)
		body = binary.LittleEndian.AppendUint32(body, 0x50)

		body = appendULEB128(body, 3)
		body = append(body, "extending_inline\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x120)
		body = binary.LittleEndian.AppendUint32(body, 0x60)
		body = binary.LittleEndian.AppendUint16(body, 88)
		body = append(body, 0) // end real_parent

		// Unrelated sibling subprogram covering [0x150, 0x190) — must NOT become the inline's parent!
		body = appendULEB128(body, 4)
		body = append(body, "unrelated_neighbor\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x150)
		body = binary.LittleEndian.AppendUint32(body, 0x40)

		body = append(body, 0) // end CU

		data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), nil, nil)
		raw, _, err := dwarfbuild.Build(data, testBuildOpts())
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		reader, err := symcache.OpenBytes(raw)
		if err != nil {
			t.Fatalf("OpenBytes failed: %v", err)
		}

		// At 0x160 (outside real_parent, inside unrelated_neighbor's address range),
		// extending_inline wins (depth 1 > depth 0) and its parent MUST be real_parent.
		frames, found, err := reader.Lookup(0x160)
		if err != nil || !found || len(frames) != 2 {
			t.Fatalf("Lookup(0x160) = (%+v, %v, %v), want 2 frames", frames, found, err)
		}
		if frames[0].Function != "extending_inline" || frames[1].Function != "real_parent" || frames[1].Line != 88 {
			t.Fatalf("Lookup(0x160) frames = %+v, want [extending_inline, real_parent:88]", frames)
		}
	})

	t.Run("call_file_out_of_range_keeps_line_with_empty_file", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrCompDir, form: dwFormString},
					{attr: dwarf.AttrStmtList, form: dwFormSecOff},
				},
			},
			{
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenYes,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
			{
				code:        3,
				tag:         dwarf.TagInlinedSubroutine,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
					{attr: dwarf.AttrCallFile, form: dwFormData2},
					{attr: dwarf.AttrCallLine, form: dwFormData2},
				},
			},
		})

		lineSec := buildLineProgram(
			nil,
			[]struct {
				name   string
				dirIdx uint64
			}{{name: "only.cpp", dirIdx: 0}},
			[]synthLineRow{
				{addr: 0x100, file: 1, line: 12},
				{addr: 0x140, endSequence: true},
			},
		)

		var body []byte
		body = appendULEB128(body, 1)
		body = append(body, "/callfile\x00"...)
		body = binary.LittleEndian.AppendUint32(body, 0)

		body = appendULEB128(body, 2)
		body = append(body, "outer\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x100)
		body = binary.LittleEndian.AppendUint32(body, 0x40)

		body = appendULEB128(body, 3)
		body = append(body, "inner\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x110)
		body = binary.LittleEndian.AppendUint32(body, 0x20)
		body = binary.LittleEndian.AppendUint16(body, 99) // out of bounds!
		body = binary.LittleEndian.AppendUint16(body, 42)
		body = append(body, 0) // end outer
		body = append(body, 0) // end CU

		data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), lineSec, nil)
		raw, _, err := dwarfbuild.Build(data, testBuildOpts())
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		reader, err := symcache.OpenBytes(raw)
		if err != nil {
			t.Fatalf("OpenBytes failed: %v", err)
		}
		frames, found, err := reader.Lookup(0x118)
		if err != nil || !found || len(frames) != 2 {
			t.Fatalf("Lookup(0x118) = (%+v, %v, %v), want 2 frames", frames, found, err)
		}
		if frames[1].Function != "outer" || frames[1].File != "" || frames[1].Line != 42 {
			t.Fatalf("outer frame = %+v, want outer with empty file and line 42", frames[1])
		}
	})

	t.Run("rangeless_function_omitted_and_undemanglable_verbatim", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
			},
			{
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrName, form: dwFormString},
				},
			},
			{
				code:        3,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenNo,
				attrs: []abbrevAttr{
					{attr: dwarf.AttrLinkageName, form: dwFormString},
					{attr: dwarf.AttrLowpc, form: dwFormAddr},
					{attr: dwarf.AttrHighpc, form: dwFormData4},
				},
			},
		})

		var body []byte
		body = appendULEB128(body, 1)
		body = append(body, "/misc\x00"...)

		// Rangeless concrete subprogram -> omitted, DroppedRecords++.
		body = appendULEB128(body, 2)
		body = append(body, "rangeless_fn\x00"...)

		// Undemanglable C++ symbol -> kept verbatim.
		body = appendULEB128(body, 3)
		body = append(body, "_Z999broken_symbol\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x200)
		body = binary.LittleEndian.AppendUint32(body, 0x20)

		// Swift symbol -> kept verbatim.
		body = appendULEB128(body, 3)
		body = append(body, "$s10ObserveKit3FooC3baryyF\x00"...)
		body = binary.LittleEndian.AppendUint64(body, 0x300)
		body = binary.LittleEndian.AppendUint32(body, 0x20)

		body = append(body, 0)

		data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), nil, nil)
		raw, res, err := dwarfbuild.Build(data, testBuildOpts())
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		if res.DroppedRecords != 1 {
			t.Fatalf("DroppedRecords = %d, want 1", res.DroppedRecords)
		}
		reader, err := symcache.OpenBytes(raw)
		if err != nil {
			t.Fatalf("OpenBytes failed: %v", err)
		}
		if reader.Header().FuncsCount != 2 {
			t.Fatalf("FuncsCount = %d, want 2 (rangeless function omitted)", reader.Header().FuncsCount)
		}
		frames, found, err := reader.Lookup(0x208)
		if err != nil || !found || len(frames) != 1 || frames[0].Function != "_Z999broken_symbol" {
			t.Fatalf("Lookup(0x208) = (%+v, %v, %v), want verbatim _Z999broken_symbol", frames, found, err)
		}
		frames, found, err = reader.Lookup(0x308)
		if err != nil || !found || len(frames) != 1 || frames[0].Function != "$s10ObserveKit3FooC3baryyF" {
			t.Fatalf("Lookup(0x308) = (%+v, %v, %v), want verbatim Swift symbol", frames, found, err)
		}
	})

	t.Run("zero_usable_units_fails_and_writes_nothing", func(t *testing.T) {
		abbrev := encodeAbbrevTable([]abbrevDecl{
			{
				code:        1,
				tag:         dwarf.TagCompileUnit,
				hasChildren: dwChildrenYes,
				attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
			},
			{
				code:        2,
				tag:         dwarf.TagSubprogram,
				hasChildren: dwChildrenNo,
				attrs:       []abbrevAttr{{attr: dwarf.AttrName, form: dwFormString}},
			},
		})

		// CU with only a rangeless function -> 0 usable units.
		var body []byte
		body = appendULEB128(body, 1)
		body = append(body, "/empty/cu\x00"...)
		body = appendULEB128(body, 2)
		body = append(body, "only_rangeless\x00"...)
		body = append(body, 0)

		data := mustNewDWARF(t, abbrev, buildCompileUnit(0, body), nil, nil)
		var out bytes.Buffer
		res, err := dwarfbuild.BuildTo(&out, data, testBuildOpts())
		if !errors.Is(err, dwarfbuild.ErrNoUsableUnits) {
			t.Fatalf("BuildTo error = %v, want ErrNoUsableUnits", err)
		}
		if out.Len() != 0 || res.BytesWritten != 0 {
			t.Fatalf("failed BuildTo wrote %d bytes (BytesWritten=%d), want 0", out.Len(), res.BytesWritten)
		}
	})

	t.Run("nil_inputs_rejected", func(t *testing.T) {
		var out bytes.Buffer
		if _, err := dwarfbuild.BuildTo(&out, nil, testBuildOpts()); !errors.Is(err, dwarfbuild.ErrNilData) {
			t.Fatalf("nil data error = %v, want ErrNilData", err)
		}
		if _, err := dwarfbuild.BuildTo(nil, &dwarf.Data{}, testBuildOpts()); !errors.Is(err, dwarfbuild.ErrNilOutput) {
			t.Fatalf("nil output error = %v, want ErrNilOutput", err)
		}
	})
}

func TestCompDirsDeduplicatedAndSorted(t *testing.T) {
	abbrev := encodeAbbrevTable([]abbrevDecl{
		{
			code:        1,
			tag:         dwarf.TagCompileUnit,
			hasChildren: dwChildrenYes,
			attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
		},
		{
			code:        2,
			tag:         dwarf.TagSubprogram,
			hasChildren: dwChildrenNo,
			attrs: []abbrevAttr{
				{attr: dwarf.AttrName, form: dwFormString},
				{attr: dwarf.AttrLowpc, form: dwFormAddr},
				{attr: dwarf.AttrHighpc, form: dwFormData4},
			},
		},
	})

	makeCU := func(dir string, name string, low uint64) []byte {
		var body []byte
		body = appendULEB128(body, 1)
		body = append(body, dir...)
		body = append(body, 0)
		body = appendULEB128(body, 2)
		body = append(body, name...)
		body = append(body, 0)
		body = binary.LittleEndian.AppendUint64(body, low)
		body = binary.LittleEndian.AppendUint32(body, 0x20)
		body = append(body, 0)
		return buildCompileUnit(0, body)
	}

	var info []byte
	info = append(info, makeCU("/workspace/z_mod", "fn_z", 0x100)...)
	info = append(info, makeCU("/workspace/a_mod", "fn_a", 0x200)...)
	info = append(info, makeCU("/workspace/z_mod", "fn_z2", 0x300)...)

	data := mustNewDWARF(t, abbrev, info, nil, nil)
	_, res, err := dwarfbuild.Build(data, testBuildOpts())
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	wantDirs := []string{"/workspace/a_mod", "/workspace/z_mod"}
	if len(res.CompDirs) != len(wantDirs) || res.CompDirs[0] != wantDirs[0] || res.CompDirs[1] != wantDirs[1] {
		t.Fatalf("CompDirs = %v, want %v", res.CompDirs, wantDirs)
	}
}

func TestBoundedMemoryAcrossUnits(t *testing.T) {
	abbrev := encodeAbbrevTable([]abbrevDecl{
		{
			code:        1,
			tag:         dwarf.TagCompileUnit,
			hasChildren: dwChildrenYes,
			attrs:       []abbrevAttr{{attr: dwarf.AttrCompDir, form: dwFormString}},
		},
		{
			// Abstract declaration DIEs that populate per-unit maps but emit no ranges.
			code:        2,
			tag:         dwarf.TagSubprogram,
			hasChildren: dwChildrenNo,
			attrs: []abbrevAttr{
				{attr: dwarf.AttrName, form: dwFormString},
				{attr: dwarf.AttrDeclaration, form: dwFormFlagPrs},
			},
		},
		{
			code:        3,
			tag:         dwarf.TagSubprogram,
			hasChildren: dwChildrenNo,
			attrs: []abbrevAttr{
				{attr: dwarf.AttrName, form: dwFormString},
				{attr: dwarf.AttrLowpc, form: dwFormAddr},
				{attr: dwarf.AttrHighpc, form: dwFormData4},
			},
		},
	})

	buildSyntheticData := func(unitCount int, declsPerUnit int) *dwarf.Data {
		var info []byte
		for unitIdx := range unitCount {
			var body []byte
			body = appendULEB128(body, 1)
			body = append(body, fmt.Sprintf("/mem/unit_%03d", unitIdx)...)
			body = append(body, 0)

			for declIdx := range declsPerUnit {
				body = appendULEB128(body, 2)
				body = append(body, fmt.Sprintf("unused_declaration_symbol_name_padding_%03d_%05d", unitIdx, declIdx)...)
				body = append(body, 0)
			}

			body = appendULEB128(body, 3)
			body = append(body, fmt.Sprintf("real_fn_%03d", unitIdx)...)
			body = append(body, 0)
			body = binary.LittleEndian.AppendUint64(body, uint64(0x1000+unitIdx*0x100))
			body = binary.LittleEndian.AppendUint32(body, 0x40)
			body = append(body, 0)

			info = append(info, buildCompileUnit(0, body)...)
		}
		return mustNewDWARF(t, abbrev, info, nil, nil)
	}

	const declsPerUnit = 1500
	const unitCount = 40

	data := buildSyntheticData(unitCount, declsPerUnit)

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	raw, res, err := dwarfbuild.Build(data, testBuildOpts())
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if res.UnitsProcessed != unitCount {
		t.Fatalf("UnitsProcessed = %d, want %d", res.UnitsProcessed, unitCount)
	}

	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	// Verify the built symcache is compact and does not retain the 60,000 declaration DIEs.
	reader, err := symcache.OpenBytes(raw)
	if err != nil {
		t.Fatalf("OpenBytes failed: %v", err)
	}
	if reader.Header().FuncsCount != unitCount {
		t.Fatalf("FuncsCount = %d, want %d", reader.Header().FuncsCount, unitCount)
	}

	// Retained heap delta after Build + GC should be tiny (well under 4 MiB) since
	// per-unit DIE maps are discarded after each unit rather than held across all 40 units.
	const maxRetainedBytes = 4 * 1024 * 1024
	if after.HeapAlloc > before.HeapAlloc && after.HeapAlloc-before.HeapAlloc > maxRetainedBytes {
		t.Fatalf("retained HeapAlloc grew by %d bytes across %d units (limit %d)", after.HeapAlloc-before.HeapAlloc, unitCount, maxRetainedBytes)
	}
}
