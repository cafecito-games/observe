// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package elfdwarf_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/observe/symbolic/debugid"
	"github.com/cafecito-games/observe/symbolic/dwarfbuild"
	"github.com/cafecito-games/observe/symbolic/elfdwarf"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

const (
	wantSampleDebugID = "04030201-0605-0807-090a-0b0c0d0e0f10"
	wantSampleCodeID  = "0102030405060708090a0b0c0d0e0f1011121314"
)

func TestOpenELFAndBuildSymcache(t *testing.T) {
	fixturePath := filepath.Join("..", "testdata", "elf", "libsample.so")
	obj, err := elfdwarf.Open(fixturePath)
	if err != nil {
		t.Fatalf("Open(%s) failed: %v", fixturePath, err)
	}
	t.Cleanup(func() {
		if closeErr := obj.Close(); closeErr != nil {
			t.Errorf("Close() failed: %v", closeErr)
		}
	})

	if obj.DebugID != wantSampleDebugID {
		t.Fatalf("DebugID = %q, want %q", obj.DebugID, wantSampleDebugID)
	}
	if obj.CodeID != wantSampleCodeID {
		t.Fatalf("CodeID = %q, want %q", obj.CodeID, wantSampleCodeID)
	}
	if obj.Arch != symcache.ArchAMD64 {
		t.Fatalf("Arch = %v, want amd64", obj.Arch)
	}
	if obj.ObjectKind != symcache.ObjectKindELF {
		t.Fatalf("ObjectKind = %v, want elf", obj.ObjectKind)
	}
	if obj.ObjectName != "libsample.so" {
		t.Fatalf("ObjectName = %q, want libsample.so", obj.ObjectName)
	}
	if obj.OriginalPath != fixturePath {
		t.Fatalf("OriginalPath = %q, want %q", obj.OriginalPath, fixturePath)
	}
	if obj.DWARF == nil {
		t.Fatal("DWARF is nil")
	}

	rawSymcache, buildResult, err := dwarfbuild.Build(obj.DWARF, obj.BuildOptions())
	if err != nil {
		t.Fatalf("dwarfbuild.Build failed: %v", err)
	}
	if buildResult.UnitsProcessed != 1 {
		t.Fatalf("UnitsProcessed = %d, want 1", buildResult.UnitsProcessed)
	}

	reader, err := symcache.OpenBytes(rawSymcache)
	if err != nil {
		t.Fatalf("symcache.OpenBytes failed: %v", err)
	}
	if reader.DebugID() != obj.DebugIDBytes {
		t.Fatalf("symcache DebugID = %x, want %x", reader.DebugID(), obj.DebugIDBytes)
	}
	if reader.Arch() != symcache.ArchAMD64 {
		t.Fatalf("symcache Arch = %v, want amd64", reader.Arch())
	}
	if reader.ObjectKind() != symcache.ObjectKindELF {
		t.Fatalf("symcache ObjectKind = %v, want elf", reader.ObjectKind())
	}
}

func TestOpenInlineFixtureEndToEndLookup(t *testing.T) {
	fixturePath := filepath.Join("..", "dwarfbuild", "testdata", "inline_fixture", "inline_fixture.elf")
	obj, err := elfdwarf.Open(fixturePath)
	if err != nil {
		t.Fatalf("Open(%s) failed: %v", fixturePath, err)
	}
	t.Cleanup(func() {
		_ = obj.Close()
	})

	const wantInlineDebugID = "9c3e95d7-03e1-7e34-c456-083f36c07b71"
	const wantInlineCodeID = "d7953e9ce103347ec456083f36c07b719a491608"
	if obj.DebugID != wantInlineDebugID {
		t.Fatalf("DebugID = %q, want %q", obj.DebugID, wantInlineDebugID)
	}
	if obj.CodeID != wantInlineCodeID {
		t.Fatalf("CodeID = %q, want %q", obj.CodeID, wantInlineCodeID)
	}

	rawSymcache, _, err := dwarfbuild.Build(obj.DWARF, obj.BuildOptions())
	if err != nil {
		t.Fatalf("dwarfbuild.Build failed: %v", err)
	}
	reader, err := symcache.OpenBytes(rawSymcache)
	if err != nil {
		t.Fatalf("symcache.OpenBytes failed: %v", err)
	}

	frames, found, err := reader.Lookup(0x100e)
	if err != nil {
		t.Fatalf("Lookup(0x100e) error: %v", err)
	}
	if !found || len(frames) == 0 {
		t.Fatalf("Lookup(0x100e) = (%+v, %v), want resolved frame", frames, found)
	}
	if frames[0].Function != "game::plain_non_inlined(int)" {
		t.Fatalf("Function = %q, want game::plain_non_inlined(int)", frames[0].Function)
	}
}

func TestOpenPairMatchedAndMismatched(t *testing.T) {
	t.Run("matched pair resolves to one object with DWARF", func(t *testing.T) {
		soPath := filepath.Join("..", "testdata", "elf", "matched", "libsample.so")
		debugPath := filepath.Join("..", "testdata", "elf", "matched", "libsample.so.debug")

		obj, err := elfdwarf.OpenPair(soPath, debugPath)
		if err != nil {
			t.Fatalf("OpenPair failed: %v", err)
		}
		t.Cleanup(func() {
			_ = obj.Close()
		})

		if obj.DebugID != wantSampleDebugID {
			t.Fatalf("DebugID = %q, want %q", obj.DebugID, wantSampleDebugID)
		}
		if obj.CodeID != wantSampleCodeID {
			t.Fatalf("CodeID = %q, want %q", obj.CodeID, wantSampleCodeID)
		}
		if obj.OriginalPath != debugPath {
			t.Fatalf("OriginalPath = %q, want %q", obj.OriginalPath, debugPath)
		}
		if obj.CompanionPath != soPath {
			t.Fatalf("CompanionPath = %q, want %q", obj.CompanionPath, soPath)
		}
		if obj.ObjectName != "libsample.so" {
			t.Fatalf("ObjectName = %q, want libsample.so", obj.ObjectName)
		}
		if _, _, err := dwarfbuild.Build(obj.DWARF, obj.BuildOptions()); err != nil {
			t.Fatalf("dwarfbuild.Build on pair failed: %v", err)
		}
	})

	t.Run("mismatched pair is rejected", func(t *testing.T) {
		soPath := filepath.Join("..", "testdata", "elf", "mismatched", "libsample.so")
		debugPath := filepath.Join("..", "testdata", "elf", "mismatched", "libsample.so.debug")

		_, err := elfdwarf.OpenPair(soPath, debugPath)
		var mismatchErr *elfdwarf.BuildIDMismatchError
		if !errors.As(err, &mismatchErr) || !errors.Is(err, elfdwarf.ErrBuildIDMismatch) {
			t.Fatalf("OpenPair(mismatched) error = %v, want BuildIDMismatchError", err)
		}
		if mismatchErr.ObjectCodeID != wantSampleCodeID {
			t.Fatalf("ObjectCodeID = %q, want %q", mismatchErr.ObjectCodeID, wantSampleCodeID)
		}
		if mismatchErr.DebugFileCodeID != "a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4" {
			t.Fatalf("DebugFileCodeID = %q, want a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4", mismatchErr.DebugFileCodeID)
		}
	})
}

func TestELFFailClosedCases(t *testing.T) {
	t.Run("missing .note.gnu.build-id names linker flag", func(t *testing.T) {
		path := filepath.Join("..", "testdata", "elf", "no_build_id.so")
		_, err := elfdwarf.Open(path)
		var missingErr *elfdwarf.MissingBuildIDError
		if !errors.As(err, &missingErr) || !errors.Is(err, elfdwarf.ErrMissingBuildID) {
			t.Fatalf("Open(no_build_id) error = %v, want MissingBuildIDError", err)
		}
		if !strings.Contains(missingErr.Error(), "--build-id") {
			t.Fatalf("error message %q should name --build-id linker flag", missingErr.Error())
		}
	})

	t.Run("short build ID (<16 bytes) rejected without zero-padding", func(t *testing.T) {
		path := filepath.Join("..", "testdata", "elf", "short_build_id.so")
		_, err := elfdwarf.Open(path)
		var shortErr *elfdwarf.ShortBuildIDError
		if !errors.As(err, &shortErr) || !errors.Is(err, elfdwarf.ErrShortBuildID) || !errors.Is(err, debugid.ErrBuildIDTooShort) {
			t.Fatalf("Open(short_build_id) error = %v, want ShortBuildIDError", err)
		}
		if shortErr.Length != 8 {
			t.Fatalf("Length = %d, want 8", shortErr.Length)
		}
	})

	t.Run("stripped .so with adjacent .so.debug names companion in error", func(t *testing.T) {
		soPath := filepath.Join("..", "testdata", "elf", "matched", "libsample.so")
		wantCompanion := soPath + ".debug"
		_, err := elfdwarf.Open(soPath)
		var noDWARFErr *elfdwarf.NoDWARFError
		if !errors.As(err, &noDWARFErr) || !errors.Is(err, elfdwarf.ErrNoDWARF) {
			t.Fatalf("Open(stripped with companion) error = %v, want NoDWARFError", err)
		}
		if noDWARFErr.CompanionPath != wantCompanion {
			t.Fatalf("CompanionPath = %q, want %q", noDWARFErr.CompanionPath, wantCompanion)
		}
		if !strings.Contains(noDWARFErr.Error(), wantCompanion) {
			t.Fatalf("error message %q should name companion %q", noDWARFErr.Error(), wantCompanion)
		}
	})

	t.Run("stripped .so without companion returns NoDWARFError", func(t *testing.T) {
		soPath := filepath.Join("..", "testdata", "elf", "stripped_alone.so")
		_, err := elfdwarf.Open(soPath)
		var noDWARFErr *elfdwarf.NoDWARFError
		if !errors.As(err, &noDWARFErr) || !errors.Is(err, elfdwarf.ErrNoDWARF) {
			t.Fatalf("Open(stripped_alone) error = %v, want NoDWARFError", err)
		}
		if noDWARFErr.CompanionPath != "" {
			t.Fatalf("CompanionPath = %q, want empty", noDWARFErr.CompanionPath)
		}
	})

	t.Run("non-ELF files rejected regardless of .so extension", func(t *testing.T) {
		for _, path := range []string{
			filepath.Join("..", "testdata", "elf", "not_an_object.so"),
			filepath.Join("..", "testdata", "macho", "thin_arm64.macho"),
		} {
			_, err := elfdwarf.Open(path)
			var notELFErr *elfdwarf.NotELFError
			if !errors.As(err, &notELFErr) || !errors.Is(err, elfdwarf.ErrNotELF) {
				t.Fatalf("Open(%s) error = %v, want NotELFError", path, err)
			}
			if !strings.Contains(notELFErr.Error(), path) {
				t.Fatalf("error %q should name path %q", notELFErr.Error(), path)
			}
		}
	})
}
