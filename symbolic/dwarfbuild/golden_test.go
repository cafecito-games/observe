// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dwarfbuild_test

import (
	"bytes"
	"debug/elf"
	"path/filepath"
	"testing"

	"github.com/cafecito-games/observe/symbolic/dwarfbuild"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

func loadInlineFixtureDWARF(t *testing.T) (*elf.File, uint64) {
	t.Helper()
	fixturePath := filepath.Join("testdata", "inline_fixture", "inline_fixture.elf")
	elfFile, err := elf.Open(fixturePath)
	if err != nil {
		t.Fatalf("open fixture %s: %v", fixturePath, err)
	}
	t.Cleanup(func() {
		_ = elfFile.Close()
	})

	var imageBase uint64
	foundLoad := false
	for _, prog := range elfFile.Progs {
		if prog.Type == elf.PT_LOAD {
			if !foundLoad || prog.Vaddr < imageBase {
				imageBase = prog.Vaddr
				foundLoad = true
			}
		}
	}
	return elfFile, imageBase
}

func TestGoldenInlineFixture(t *testing.T) {
	elfFile, imageBase := loadInlineFixtureDWARF(t)
	dwarfData, err := elfFile.DWARF()
	if err != nil {
		t.Fatalf("read DWARF from fixture: %v", err)
	}

	debugID := [16]byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff, 0x01}
	opts := dwarfbuild.Options{
		DebugID:    debugID,
		Arch:       symcache.ArchAMD64,
		ObjectKind: symcache.ObjectKindELF,
		ImageBase:  imageBase,
	}

	raw, result, err := dwarfbuild.Build(dwarfData, opts)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if result.UnitsProcessed != 1 {
		t.Fatalf("UnitsProcessed = %d, want 1", result.UnitsProcessed)
	}
	if result.UnitsSkipped != 0 {
		t.Fatalf("UnitsSkipped = %d, want 0", result.UnitsSkipped)
	}
	if len(result.CompDirs) != 1 || result.CompDirs[0] != "/build/inline_fixture" {
		t.Fatalf("CompDirs = %v, want [/build/inline_fixture]", result.CompDirs)
	}
	if result.BytesWritten != int64(len(raw)) {
		t.Fatalf("BytesWritten = %d, want %d", result.BytesWritten, len(raw))
	}

	reader, err := symcache.OpenBytes(raw)
	if err != nil {
		t.Fatalf("symcache.OpenBytes failed: %v", err)
	}
	if reader.DebugID() != debugID {
		t.Fatalf("DebugID = %x, want %x", reader.DebugID(), debugID)
	}
	if reader.Arch() != symcache.ArchAMD64 {
		t.Fatalf("Arch = %v, want amd64", reader.Arch())
	}
	if reader.ObjectKind() != symcache.ObjectKindELF {
		t.Fatalf("ObjectKind = %v, want elf", reader.ObjectKind())
	}

	const (
		cppFile = "/build/inline_fixture/inline_fixture.cpp"
		hdrFile = "/build/inline_fixture/inline_helpers.h"
	)

	goldenCases := []struct {
		name   string
		addr   uint32
		found  bool
		frames []symcache.Frame
	}{
		{
			name:  "non-inlined function plain_non_inlined",
			addr:  0x100e,
			found: true,
			frames: []symcache.Frame{
				{Function: "game::plain_non_inlined(int)", File: cppFile, Line: 9},
			},
		},
		{
			name:  "caller_a outside inlined call",
			addr:  0x102f,
			found: true,
			frames: []symcache.Frame{
				{Function: "game::caller_a(int)", File: cppFile, Line: 14},
			},
		},
		{
			name:  "leaf_compute force-inlined into caller_a",
			addr:  0x1031,
			found: true,
			frames: []symcache.Frame{
				{Function: "game::leaf_compute(int)", File: hdrFile, Line: 10},
				{Function: "game::caller_a(int)", File: cppFile, Line: 15},
			},
		},
		{
			name:  "leaf_compute force-inlined into caller_b",
			addr:  0x1054,
			found: true,
			frames: []symcache.Frame{
				{Function: "game::leaf_compute(int)", File: hdrFile, Line: 10},
				{Function: "game::caller_b(int)", File: cppFile, Line: 20},
			},
		},
		{
			name:  "middle_step inlined into caller_nested",
			addr:  0x1077,
			found: true,
			frames: []symcache.Frame{
				{Function: "game::middle_step(int)", File: hdrFile, Line: 16},
				{Function: "game::caller_nested(int)", File: cppFile, Line: 25},
			},
		},
		{
			name:  "3-level inline nest leaf_compute -> middle_step -> caller_nested",
			addr:  0x1079,
			found: true,
			frames: []symcache.Frame{
				{Function: "game::leaf_compute(int)", File: hdrFile, Line: 10},
				{Function: "game::middle_step(int)", File: hdrFile, Line: 17},
				{Function: "game::caller_nested(int)", File: cppFile, Line: 25},
			},
		},
		{
			name:  "gap between plain_non_inlined and caller_a",
			addr:  0x1015,
			found: false,
		},
		{
			name:  "address after last function",
			addr:  0x107e,
			found: false,
		},
	}

	for _, testCase := range goldenCases {
		t.Run(testCase.name, func(t *testing.T) {
			frames, found, lookupErr := reader.Lookup(testCase.addr)
			if lookupErr != nil {
				t.Fatalf("Lookup(%#x) error: %v", testCase.addr, lookupErr)
			}
			if found != testCase.found {
				t.Fatalf("Lookup(%#x) found=%v (frames=%+v), want found=%v", testCase.addr, found, frames, testCase.found)
			}
			if !testCase.found {
				return
			}
			if len(frames) != len(testCase.frames) {
				t.Fatalf("Lookup(%#x) returned %d frames (%+v), want %d (%+v)", testCase.addr, len(frames), frames, len(testCase.frames), testCase.frames)
			}
			for index, want := range testCase.frames {
				got := frames[index]
				if got != want {
					t.Errorf("Lookup(%#x) frame[%d] = %+v, want %+v", testCase.addr, index, got, want)
				}
			}
		})
	}
}

func TestDeterminismByteIdentical(t *testing.T) {
	elfFile, imageBase := loadInlineFixtureDWARF(t)
	dwarfData, err := elfFile.DWARF()
	if err != nil {
		t.Fatalf("read DWARF: %v", err)
	}

	opts := dwarfbuild.Options{
		DebugID:    [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
		Arch:       symcache.ArchAMD64,
		ObjectKind: symcache.ObjectKindELF,
		ImageBase:  imageBase,
	}

	first, firstRes, err := dwarfbuild.Build(dwarfData, opts)
	if err != nil {
		t.Fatalf("first Build failed: %v", err)
	}
	second, secondRes, err := dwarfbuild.Build(dwarfData, opts)
	if err != nil {
		t.Fatalf("second Build failed: %v", err)
	}

	if !bytes.Equal(first, second) {
		t.Fatalf("two builds over identical DWARF produced differing bytes (len %d vs %d)", len(first), len(second))
	}
	if firstRes.UnitsProcessed != secondRes.UnitsProcessed || firstRes.UnitsSkipped != secondRes.UnitsSkipped {
		t.Fatalf("build stats differed: %+v vs %+v", firstRes, secondRes)
	}
}
