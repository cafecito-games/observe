// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symbolic_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/observe/symbolic"
	"github.com/cafecito-games/observe/symbolic/debugid"
	"github.com/cafecito-games/observe/symbolic/dwarfbuild"
	"github.com/cafecito-games/observe/symbolic/pedwarf"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

func TestDiscoverPE(t *testing.T) {
	const (
		dllID   = "93c1a16f-14e7-c915-0fe1-a57c06313b3d"
		dllBase = 0x2a9af0000
	)
	root := filepath.Join("testdata", "pe")
	dll := filepath.Join(root, "sample.dll")
	exe := filepath.Join(root, "sample.exe")
	dir := filepath.Join(root, "split")
	stripped := filepath.Join(dir, "sample.dll")
	debug := stripped + ".debug"
	var dllCache []byte
	for _, tc := range []struct {
		name                   string
		paths                  []string
		primary, companion, id string
		base                   uint64
	}{
		{"full DLL", []string{dll}, dll, "", dllID, dllBase},
		{"full EXE", []string{exe}, exe, "", "01234567-89ab-cdef-0123-456789abcdef", 0x140000000},
		{"explicit pair", []string{debug, stripped}, debug, stripped, dllID, dllBase},
		{"directory", []string{dir}, debug, stripped, dllID, dllBase},
		{"overlap", []string{stripped, dir, stripped, debug, dir}, debug, stripped, dllID, dllBase},
		{"overlap primary", []string{debug, dir}, debug, stripped, dllID, dllBase},
		{"overlap stripped", []string{dir, stripped}, debug, stripped, dllID, dllBase},
		{"debug archive", []string{debug}, debug, "", dllID, dllBase},
	} {
		t.Run(tc.name, func(t *testing.T) {
			targets, err := symbolic.DiscoverTargets(tc.paths, symbolic.DiscoverOptions{})
			if err != nil || len(targets) != 1 || targets[0].Path != tc.primary || targets[0].CompanionPath != tc.companion || targets[0].ObjectKind.String() != "pe" {
				t.Fatalf("DiscoverTargets(%v) = %+v, %v", tc.paths, targets, err)
			}
			objects, err := symbolic.DiscoverPaths(tc.paths, symbolic.DiscoverOptions{})
			if err != nil || len(objects) != 1 {
				t.Fatalf("DiscoverPaths(%v) = %+v, %v", tc.paths, objects, err)
			}
			obj := objects[0]
			defer func() { _ = obj.Close() }()
			if obj.DebugID != tc.id || obj.Arch != symcache.ArchAMD64 || obj.ImageBase != tc.base ||
				obj.ObjectName != strings.TrimSuffix(filepath.Base(tc.primary), ".debug") ||
				obj.OriginalPath != tc.primary || obj.CompanionPath != tc.companion {
				t.Fatalf("unexpected PE object %+v", obj)
			}
			raw, _, err := dwarfbuild.Build(obj.DWARF, obj.BuildOptions())
			if err != nil {
				t.Fatal(err)
			}
			if tc.id == dllID {
				if dllCache != nil && !bytes.Equal(dllCache, raw) {
					t.Fatal("different caches for the same DLL")
				}
				dllCache = raw
			}
			reader, err := symcache.OpenBytes(raw)
			if err != nil {
				t.Fatal(err)
			}
			if reader.ObjectKind() != 3 || reader.Arch() != symcache.ArchAMD64 || debugid.Format(reader.DebugID()) != tc.id {
				t.Fatalf("unexpected header %+v", reader.Header())
			}
			frames, found, err := reader.Lookup(0x1000)
			if err != nil || !found || len(frames) != 2 || frames[0].Function != "twice" || frames[0].Line != 5 ||
				frames[1].Function != "sample" || frames[1].Line != 9 || filepath.Base(frames[0].File) != "sample.c" || filepath.Base(frames[1].File) != "sample.c" {
				t.Fatalf("lookup at RVA 0x1000 = %+v, %v, %v", frames, found, err)
			}
		})
	}
}

func TestDiscoverPEFailClosed(t *testing.T) {
	peDir := filepath.Join("testdata", "pe")
	split := filepath.Join(peDir, "split")
	stripped := filepath.Join(split, "sample.dll")
	debug := stripped + ".debug"
	targets, err := symbolic.DiscoverTargets([]string{stripped}, symbolic.DiscoverOptions{})
	if err != nil || len(targets) != 1 || targets[0].Kind != symbolic.TargetKindPE {
		t.Fatalf("stripped target: %+v, %v", targets, err)
	}
	if objects, err := symbolic.OpenTarget(targets[0], symbolic.DiscoverOptions{}); objects != nil || !errors.Is(err, pedwarf.ErrNoDWARF) || !strings.Contains(err.Error(), stripped) {
		t.Fatalf("stripped without explicit companion = %+v, %v", objects, err)
	}
	for _, tc := range []struct {
		name, primary, companion string
		want                     error
	}{
		{"wrong GUID", stripped, filepath.Join(peDir, "sample.exe"), pedwarf.ErrPairMismatch},
		{"wrong format", stripped, filepath.Join("testdata", "elf", "libsample.so"), pedwarf.ErrPairMismatch},
		{"two DWARF sources", filepath.Join(peDir, "sample.dll"), debug, pedwarf.ErrAmbiguousPair},
		{"broken image", filepath.Join("testdata", "elf", "not_an_object.so"), debug, symbolic.ErrUnrecognizedObject},
		{"broken debug", stripped, filepath.Join("testdata", "elf", "not_an_object.so"), symbolic.ErrUnrecognizedObject},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			image := filepath.Join(dir, "sample.dll")
			for dst, src := range map[string]string{image: tc.primary, image + ".debug": tc.companion} {
				data, err := os.ReadFile(src)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dst, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, paths := range [][]string{{dir}, {image, image + ".debug"}} {
				objects, err := symbolic.DiscoverPaths(paths, symbolic.DiscoverOptions{})
				if objects != nil || !errors.Is(err, tc.want) || !strings.Contains(err.Error(), image) {
					t.Fatalf("DiscoverPaths(%v) = %+v, %v, want %v", paths, objects, err, tc.want)
				}
			}
		})
	}
}
