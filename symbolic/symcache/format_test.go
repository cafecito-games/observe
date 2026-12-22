// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symcache_test

import (
	"strings"
	"testing"

	"github.com/cafecito-games/observe/symbolic/symcache"
)

func TestParseArch(t *testing.T) {
	cases := []struct {
		input string
		want  symcache.Arch
		ok    bool
	}{
		{"arm64", symcache.ArchARM64, true},
		{"ARM64", symcache.ArchARM64, true},
		{"aarch64", symcache.ArchARM64, true},
		{"arm64e", symcache.ArchARM64, true},
		{"amd64", symcache.ArchAMD64, true},
		{"x86_64", symcache.ArchAMD64, true},
		{"x86-64", symcache.ArchAMD64, true},
		{"arm", symcache.ArchARM, true},
		{"armv7", symcache.ArchARM, true},
		{"armeabi-v7a", symcache.ArchARM, true},
		{"x86", symcache.ArchX86, true},
		{"i386", symcache.ArchX86, true},
		{"i686", symcache.ArchX86, true},
		{"mips64", symcache.ArchUnknown, false},
		{"", symcache.ArchUnknown, false},
	}

	for _, tc := range cases {
		got, ok := symcache.ParseArch(tc.input)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("ParseArch(%q) = (%v, %v), want (%v, %v)", tc.input, got, ok, tc.want, tc.ok)
		}
	}
}

func TestParseObjectKind(t *testing.T) {
	cases := []struct {
		input string
		want  symcache.ObjectKind
		ok    bool
	}{
		{"macho", symcache.ObjectKindMachO, true},
		{"MACHO", symcache.ObjectKindMachO, true},
		{"elf", symcache.ObjectKindELF, true},
		{"ELF", symcache.ObjectKindELF, true},
		{"pe", 3, true},
		{" PE ", 3, true},
		{"unknown", symcache.ObjectKindUnknown, false},
		{"object_kind(255)", symcache.ObjectKindUnknown, false},
		{"pdb", symcache.ObjectKindUnknown, false},
		{"", symcache.ObjectKindUnknown, false},
	}

	for _, tc := range cases {
		got, ok := symcache.ParseObjectKind(tc.input)
		if ok && got.String() != strings.ToLower(strings.TrimSpace(tc.input)) {
			t.Fatalf("kind %d = %q, want %q", got, got.String(), tc.input)
		}
		if ok != tc.ok || got != tc.want {
			t.Fatalf("ParseObjectKind(%q) = (%v, %v), want (%v, %v)", tc.input, got, ok, tc.want, tc.ok)
		}
	}
}
