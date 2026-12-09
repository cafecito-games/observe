// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package machodwarf_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/observe/symbolic/dwarfbuild"
	"github.com/cafecito-games/observe/symbolic/machodwarf"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

const (
	wantARM64DebugID = "11223344-5566-7788-99aa-bbccddeeff01"
	wantARM64CodeID  = "112233445566778899aabbccddeeff01"
	wantAMD64DebugID = "aabbccdd-1122-3344-5566-77889900ffee"
	wantAMD64CodeID  = "aabbccdd11223344556677889900ffee"
)

func TestOpenThinMachOAndBuildSymcache(t *testing.T) {
	fixturePath := filepath.Join("..", "testdata", "macho", "thin_arm64.macho")
	objects, err := machodwarf.Open(fixturePath, machodwarf.OpenOptions{})
	if err != nil {
		t.Fatalf("Open(%s) failed: %v", fixturePath, err)
	}
	if len(objects) != 1 {
		t.Fatalf("len(objects) = %d, want 1", len(objects))
	}
	obj := objects[0]
	t.Cleanup(func() {
		if closeErr := obj.Close(); closeErr != nil {
			t.Errorf("Close() failed: %v", closeErr)
		}
	})

	if obj.DebugID != wantARM64DebugID {
		t.Fatalf("DebugID = %q, want %q", obj.DebugID, wantARM64DebugID)
	}
	if obj.CodeID != wantARM64CodeID {
		t.Fatalf("CodeID = %q, want %q", obj.CodeID, wantARM64CodeID)
	}
	if obj.Arch != symcache.ArchARM64 {
		t.Fatalf("Arch = %v, want arm64", obj.Arch)
	}
	if obj.ObjectKind != symcache.ObjectKindMachO {
		t.Fatalf("ObjectKind = %v, want macho", obj.ObjectKind)
	}
	if obj.ObjectName != "thin_arm64.macho" {
		t.Fatalf("ObjectName = %q, want thin_arm64.macho", obj.ObjectName)
	}
	if obj.ImageBase != 0x100000000 {
		t.Fatalf("ImageBase = 0x%x, want 0x100000000", obj.ImageBase)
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
	if reader.Arch() != symcache.ArchARM64 {
		t.Fatalf("symcache Arch = %v, want arm64", reader.Arch())
	}
	if reader.ObjectKind() != symcache.ObjectKindMachO {
		t.Fatalf("symcache ObjectKind = %v, want macho", reader.ObjectKind())
	}

	frames, found, err := reader.Lookup(0x1010)
	if err != nil {
		t.Fatalf("Lookup(0x1010) error: %v", err)
	}
	if !found || len(frames) != 1 {
		t.Fatalf("Lookup(0x1010) = (%+v, %v), want 1 frame", frames, found)
	}
	if frames[0].Function != "game::sample_macho_fn()" {
		t.Fatalf("Function = %q, want game::sample_macho_fn()", frames[0].Function)
	}
	if frames[0].File != "/build/sample_macho/main.cpp" || frames[0].Line != 42 {
		t.Fatalf("File:Line = %s:%d, want /build/sample_macho/main.cpp:42", frames[0].File, frames[0].Line)
	}
}

func TestOpenFatMachODeterministicOrderAndFilter(t *testing.T) {
	fixturePath := filepath.Join("..", "testdata", "macho", "fat_universal.macho")

	// Opening without arch filter emits every slice in deterministic order
	// (arm64 before amd64, even though the fat header places amd64 first).
	objects, err := machodwarf.Open(fixturePath, machodwarf.OpenOptions{})
	if err != nil {
		t.Fatalf("Open(%s) failed: %v", fixturePath, err)
	}
	if len(objects) != 2 {
		t.Fatalf("len(objects) = %d, want 2", len(objects))
	}
	t.Cleanup(func() {
		for _, obj := range objects {
			if closeErr := obj.Close(); closeErr != nil {
				t.Errorf("Close() failed: %v", closeErr)
			}
		}
	})

	if objects[0].Arch != symcache.ArchARM64 || objects[0].DebugID != wantARM64DebugID {
		t.Fatalf("slice[0] = (%v, %s), want (arm64, %s)", objects[0].Arch, objects[0].DebugID, wantARM64DebugID)
	}
	if objects[1].Arch != symcache.ArchAMD64 || objects[1].DebugID != wantAMD64DebugID {
		t.Fatalf("slice[1] = (%v, %s), want (amd64, %s)", objects[1].Arch, objects[1].DebugID, wantAMD64DebugID)
	}

	// Closing the first slice must not break DWARF access on the second slice.
	if err := objects[0].Close(); err != nil {
		t.Fatalf("close slice[0]: %v", err)
	}
	if _, _, err := dwarfbuild.Build(objects[1].DWARF, objects[1].BuildOptions()); err != nil {
		t.Fatalf("dwarfbuild.Build on slice[1] after closing slice[0]: %v", err)
	}

	// Filtering for arm64 returns only the arm64 slice.
	armOnly, err := machodwarf.Open(fixturePath, machodwarf.OpenOptions{Arch: symcache.ArchARM64})
	if err != nil {
		t.Fatalf("Open(arm64) failed: %v", err)
	}
	t.Cleanup(func() {
		for _, obj := range armOnly {
			_ = obj.Close()
		}
	})
	if len(armOnly) != 1 || armOnly[0].Arch != symcache.ArchARM64 {
		t.Fatalf("arm64 filter returned %d objects, want 1 arm64", len(armOnly))
	}

	// Filtering for an absent architecture fails with MissingArchError listing present arches.
	_, err = machodwarf.Open(fixturePath, machodwarf.OpenOptions{Arch: symcache.ArchX86})
	var missingArchErr *machodwarf.MissingArchError
	if !errors.As(err, &missingArchErr) || !errors.Is(err, machodwarf.ErrMissingArch) {
		t.Fatalf("Open(x86) error = %v, want MissingArchError", err)
	}
	if missingArchErr.Requested != symcache.ArchX86 {
		t.Fatalf("Requested = %v, want x86", missingArchErr.Requested)
	}
	if len(missingArchErr.Present) != 2 || missingArchErr.Present[0] != symcache.ArchARM64 || missingArchErr.Present[1] != symcache.ArchAMD64 {
		t.Fatalf("Present = %v, want [arm64 amd64]", missingArchErr.Present)
	}
	if !strings.Contains(missingArchErr.Error(), "arm64") || !strings.Contains(missingArchErr.Error(), "amd64") {
		t.Fatalf("error message %q should list present architectures", missingArchErr.Error())
	}
}

func TestOpenDSYMBundle(t *testing.T) {
	bundlePath := filepath.Join("..", "testdata", "mixed", "SampleApp.dSYM")
	if !machodwarf.IsBundle(bundlePath) {
		t.Fatalf("IsBundle(%s) = false, want true", bundlePath)
	}

	objects, err := machodwarf.Open(bundlePath, machodwarf.OpenOptions{})
	if err != nil {
		t.Fatalf("Open(%s) failed: %v", bundlePath, err)
	}
	t.Cleanup(func() {
		for _, obj := range objects {
			_ = obj.Close()
		}
	})

	if len(objects) != 1 {
		t.Fatalf("len(objects) = %d, want 1", len(objects))
	}
	obj := objects[0]
	if obj.BundlePath != bundlePath {
		t.Fatalf("BundlePath = %q, want %q", obj.BundlePath, bundlePath)
	}
	if obj.ObjectName != "SampleApp" {
		t.Fatalf("ObjectName = %q, want SampleApp", obj.ObjectName)
	}
	if obj.DebugID != wantARM64DebugID {
		t.Fatalf("DebugID = %q, want %q", obj.DebugID, wantARM64DebugID)
	}
	if _, _, err := dwarfbuild.Build(obj.DWARF, obj.BuildOptions()); err != nil {
		t.Fatalf("dwarfbuild.Build on dSYM bundle failed: %v", err)
	}
}

func TestMachOFailClosedCases(t *testing.T) {
	t.Run("missing LC_UUID", func(t *testing.T) {
		path := filepath.Join("..", "testdata", "macho", "no_uuid.macho")
		_, err := machodwarf.Open(path, machodwarf.OpenOptions{})
		var missingUUIDErr *machodwarf.MissingUUIDError
		if !errors.As(err, &missingUUIDErr) || !errors.Is(err, machodwarf.ErrMissingUUID) {
			t.Fatalf("Open(no_uuid) error = %v, want MissingUUIDError", err)
		}
	})

	t.Run("no DWARF sections", func(t *testing.T) {
		path := filepath.Join("..", "testdata", "macho", "no_dwarf.macho")
		_, err := machodwarf.Open(path, machodwarf.OpenOptions{})
		var noDWARFErr *machodwarf.NoDWARFError
		if !errors.As(err, &noDWARFErr) || !errors.Is(err, machodwarf.ErrNoDWARF) {
			t.Fatalf("Open(no_dwarf) error = %v, want NoDWARFError", err)
		}
		if noDWARFErr.CompanionPath != "" {
			t.Fatalf("CompanionPath = %q, want empty", noDWARFErr.CompanionPath)
		}
	})

	t.Run("no DWARF names adjacent .debug companion", func(t *testing.T) {
		tmpDir := t.TempDir()
		rawBytes, err := os.ReadFile(filepath.Join("..", "testdata", "macho", "no_dwarf.macho"))
		if err != nil {
			t.Fatalf("read no_dwarf fixture: %v", err)
		}
		binPath := filepath.Join(tmpDir, "app.dylib")
		companionPath := binPath + ".debug"
		if err := os.WriteFile(binPath, rawBytes, 0o600); err != nil {
			t.Fatalf("write bin: %v", err)
		}
		if err := os.WriteFile(companionPath, []byte("placeholder"), 0o600); err != nil {
			t.Fatalf("write companion: %v", err)
		}

		_, err = machodwarf.Open(binPath, machodwarf.OpenOptions{})
		var noDWARFErr *machodwarf.NoDWARFError
		if !errors.As(err, &noDWARFErr) {
			t.Fatalf("Open error = %v, want NoDWARFError", err)
		}
		if noDWARFErr.CompanionPath != companionPath {
			t.Fatalf("CompanionPath = %q, want %q", noDWARFErr.CompanionPath, companionPath)
		}
		if !strings.Contains(noDWARFErr.Error(), companionPath) {
			t.Fatalf("error message %q should name companion %q", noDWARFErr.Error(), companionPath)
		}
	})

	t.Run("non-Mach-O and fake Java class magic", func(t *testing.T) {
		for _, path := range []string{
			filepath.Join("..", "testdata", "elf", "not_an_object.so"),
			filepath.Join("..", "testdata", "macho", "fake_java.class"),
		} {
			_, err := machodwarf.Open(path, machodwarf.OpenOptions{})
			var notMachOErr *machodwarf.NotMachOError
			if !errors.As(err, &notMachOErr) || !errors.Is(err, machodwarf.ErrNotMachO) {
				t.Fatalf("Open(%s) error = %v, want NotMachOError", path, err)
			}
			if !strings.Contains(notMachOErr.Error(), path) {
				t.Fatalf("error %q should name path %q", notMachOErr.Error(), path)
			}
		}
	})

	t.Run("empty dSYM bundle", func(t *testing.T) {
		bundleDir := filepath.Join(t.TempDir(), "Empty.dSYM")
		if err := os.MkdirAll(filepath.Join(bundleDir, "Contents", "Resources", "DWARF"), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		_, err := machodwarf.Open(bundleDir, machodwarf.OpenOptions{})
		var emptyErr *machodwarf.EmptyBundleError
		if !errors.As(err, &emptyErr) || !errors.Is(err, machodwarf.ErrEmptyBundle) {
			t.Fatalf("Open(empty dSYM) error = %v, want EmptyBundleError", err)
		}
	})

	t.Run("thin Mach-O missing requested arch", func(t *testing.T) {
		path := filepath.Join("..", "testdata", "macho", "thin_arm64.macho")
		_, err := machodwarf.Open(path, machodwarf.OpenOptions{Arch: symcache.ArchAMD64})
		var missingArchErr *machodwarf.MissingArchError
		if !errors.As(err, &missingArchErr) || !errors.Is(err, machodwarf.ErrMissingArch) {
			t.Fatalf("Open(thin, amd64) error = %v, want MissingArchError", err)
		}
		if len(missingArchErr.Present) != 1 || missingArchErr.Present[0] != symcache.ArchARM64 {
			t.Fatalf("Present = %v, want [arm64]", missingArchErr.Present)
		}
	})
}
