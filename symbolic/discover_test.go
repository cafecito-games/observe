// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symbolic_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/observe/symbolic"
	"github.com/cafecito-games/observe/symbolic/dwarfbuild"
	"github.com/cafecito-games/observe/symbolic/elfdwarf"
	"github.com/cafecito-games/observe/symbolic/machodwarf"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

func TestDiscoverMixedDirectory(t *testing.T) {
	mixedDir := filepath.Join("testdata", "mixed")
	objects, err := symbolic.Discover(mixedDir, symbolic.DiscoverOptions{})
	if err != nil {
		t.Fatalf("Discover(%s) failed: %v", mixedDir, err)
	}
	t.Cleanup(func() {
		for _, obj := range objects {
			if closeErr := obj.Close(); closeErr != nil {
				t.Errorf("Close() failed: %v", closeErr)
			}
		}
	})

	if len(objects) != 2 {
		t.Fatalf("len(objects) = %d, want 2 (1 dSYM + 1 .so/.so.debug pair)", len(objects))
	}

	// Deterministic order: Mach-O (ObjectKind=1) before ELF (ObjectKind=2).
	machoObj := objects[0]
	elfObj := objects[1]

	if machoObj.ObjectKind != symcache.ObjectKindMachO || machoObj.Arch != symcache.ArchARM64 {
		t.Fatalf("objects[0] = (%v, %v), want (macho, arm64)", machoObj.ObjectKind, machoObj.Arch)
	}
	if machoObj.DebugID != "11223344-5566-7788-99aa-bbccddeeff01" {
		t.Fatalf("objects[0].DebugID = %q, want 11223344-5566-7788-99aa-bbccddeeff01", machoObj.DebugID)
	}

	if elfObj.ObjectKind != symcache.ObjectKindELF || elfObj.Arch != symcache.ArchAMD64 {
		t.Fatalf("objects[1] = (%v, %v), want (elf, amd64)", elfObj.ObjectKind, elfObj.Arch)
	}
	if elfObj.DebugID != "04030201-0605-0807-090a-0b0c0d0e0f10" {
		t.Fatalf("objects[1].DebugID = %q, want 04030201-0605-0807-090a-0b0c0d0e0f10", elfObj.DebugID)
	}

	// Verify both discovered objects integrate cleanly with dwarfbuild.Build.
	for _, obj := range objects {
		raw, _, buildErr := dwarfbuild.Build(obj.DWARF, obj.BuildOptions())
		if buildErr != nil {
			t.Fatalf("dwarfbuild.Build(%s) failed: %v", obj.ObjectName, buildErr)
		}
		if _, openErr := symcache.OpenBytes(raw); openErr != nil {
			t.Fatalf("symcache.OpenBytes(%s) failed: %v", obj.ObjectName, openErr)
		}
	}
}

func TestDiscoverExplicitPairAndMismatchedPair(t *testing.T) {
	t.Run("explicit matched pair", func(t *testing.T) {
		soPath := filepath.Join("testdata", "elf", "matched", "libsample.so")
		debugPath := filepath.Join("testdata", "elf", "matched", "libsample.so.debug")

		objects, err := symbolic.DiscoverPaths([]string{soPath, debugPath}, symbolic.DiscoverOptions{})
		if err != nil {
			t.Fatalf("DiscoverPaths(matched pair) failed: %v", err)
		}
		t.Cleanup(func() {
			for _, obj := range objects {
				_ = obj.Close()
			}
		})

		if len(objects) != 1 {
			t.Fatalf("len(objects) = %d, want 1", len(objects))
		}
		if objects[0].OriginalPath != filepath.Clean(debugPath) {
			t.Fatalf("OriginalPath = %q, want %q", objects[0].OriginalPath, filepath.Clean(debugPath))
		}
		if objects[0].CompanionPath != filepath.Clean(soPath) {
			t.Fatalf("CompanionPath = %q, want %q", objects[0].CompanionPath, filepath.Clean(soPath))
		}
	})

	t.Run("explicit mismatched pair rejected", func(t *testing.T) {
		soPath := filepath.Join("testdata", "elf", "mismatched", "libsample.so")
		debugPath := filepath.Join("testdata", "elf", "mismatched", "libsample.so.debug")

		_, err := symbolic.DiscoverPaths([]string{soPath, debugPath}, symbolic.DiscoverOptions{})
		if !errors.Is(err, elfdwarf.ErrBuildIDMismatch) {
			t.Fatalf("DiscoverPaths(mismatched pair) error = %v, want ErrBuildIDMismatch", err)
		}
	})

	t.Run("directory with mismatched pair rejected", func(t *testing.T) {
		mismatchedDir := filepath.Join("testdata", "elf", "mismatched")
		_, err := symbolic.Discover(mismatchedDir, symbolic.DiscoverOptions{})
		if !errors.Is(err, elfdwarf.ErrBuildIDMismatch) {
			t.Fatalf("Discover(mismatched dir) error = %v, want ErrBuildIDMismatch", err)
		}
	})
}

func TestDiscoverExplicitBundleAndFatBinary(t *testing.T) {
	bundlePath := filepath.Join("testdata", "mixed", "SampleApp.dSYM")
	bundleObjs, err := symbolic.Discover(bundlePath, symbolic.DiscoverOptions{})
	if err != nil {
		t.Fatalf("Discover(bundle) failed: %v", err)
	}
	t.Cleanup(func() {
		for _, obj := range bundleObjs {
			_ = obj.Close()
		}
	})
	if len(bundleObjs) != 1 || bundleObjs[0].BundlePath != filepath.Clean(bundlePath) {
		t.Fatalf("unexpected bundle result: %+v", bundleObjs)
	}

	fatPath := filepath.Join("testdata", "macho", "fat_universal.macho")
	fatObjs, err := symbolic.Discover(fatPath, symbolic.DiscoverOptions{})
	if err != nil {
		t.Fatalf("Discover(fat) failed: %v", err)
	}
	t.Cleanup(func() {
		for _, obj := range fatObjs {
			_ = obj.Close()
		}
	})
	if len(fatObjs) != 2 || fatObjs[0].Arch != symcache.ArchARM64 || fatObjs[1].Arch != symcache.ArchAMD64 {
		t.Fatalf("unexpected fat slices: %+v", fatObjs)
	}

	_, err = symbolic.Discover(fatPath, symbolic.DiscoverOptions{Arch: symcache.ArchARM})
	if !errors.Is(err, machodwarf.ErrMissingArch) {
		t.Fatalf("Discover(fat, arm) error = %v, want ErrMissingArch", err)
	}
}

func TestDiscoverFailClosed(t *testing.T) {
	t.Run("non-object file rejected with path", func(t *testing.T) {
		for _, path := range []string{
			filepath.Join("testdata", "elf", "not_an_object.so"),
			filepath.Join("testdata", "macho", "fake_java.class"),
		} {
			_, err := symbolic.Discover(path, symbolic.DiscoverOptions{})
			var unrecErr *symbolic.UnrecognizedObjectError
			if !errors.As(err, &unrecErr) || !errors.Is(err, symbolic.ErrUnrecognizedObject) {
				t.Fatalf("Discover(%s) error = %v, want UnrecognizedObjectError", path, err)
			}
			if !strings.Contains(unrecErr.Error(), filepath.Clean(path)) {
				t.Fatalf("error %q should name path %q", unrecErr.Error(), path)
			}
		}
	})

	t.Run("empty directory returns NoObjectsFoundError", func(t *testing.T) {
		emptyDir := t.TempDir()
		_, err := symbolic.Discover(emptyDir, symbolic.DiscoverOptions{})
		var noObjErr *symbolic.NoObjectsFoundError
		if !errors.As(err, &noObjErr) || !errors.Is(err, symbolic.ErrNoObjectsFound) {
			t.Fatalf("Discover(emptyDir) error = %v, want NoObjectsFoundError", err)
		}
	})

	t.Run("directory with only unrelated files returns NoObjectsFoundError", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hello"), 0o600); err != nil {
			t.Fatalf("write notes.txt: %v", err)
		}
		fakeClass, err := os.ReadFile(filepath.Join("testdata", "macho", "fake_java.class"))
		if err != nil {
			t.Fatalf("read fake_java.class: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Main.class"), fakeClass, 0o600); err != nil {
			t.Fatalf("write Main.class: %v", err)
		}

		_, err = symbolic.Discover(dir, symbolic.DiscoverOptions{})
		var noObjErr *symbolic.NoObjectsFoundError
		if !errors.As(err, &noObjErr) || !errors.Is(err, symbolic.ErrNoObjectsFound) {
			t.Fatalf("Discover(unrelated dir) error = %v, want NoObjectsFoundError", err)
		}
	})
}
