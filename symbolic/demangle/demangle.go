// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package demangle

import (
	"strings"
	"unicode/utf8"

	itanium "github.com/ianlancetaylor/demangle"
)

const maxDemangledLengthPower = 16

// Demangle decodes an Itanium C++ ABI mangled symbol name into a human-readable
// C++ signature. Non-Itanium names (including C, Rust, and Swift symbols) and
// malformed symbols that cannot be demangled are returned verbatim.
func Demangle(name string) string {
	result, _ := TryDemangle(name)
	return result
}

// TryDemangle decodes an Itanium C++ ABI mangled symbol name.
// It returns the demangled name and true on success, or the original name
// verbatim and false if the input is not a valid Itanium C++ mangled symbol.
func TryDemangle(name string) (string, bool) {
	candidate, ok := itaniumCandidate(name)
	if !ok {
		return name, false
	}

	decoded, err := itanium.ToString(candidate, itanium.NoRust, itanium.MaxLength(maxDemangledLengthPower))
	if err != nil || decoded == "" || !utf8.ValidString(decoded) {
		return name, false
	}
	return decoded, true
}

func itaniumCandidate(name string) (string, bool) {
	if strings.HasPrefix(name, "_Z") {
		return name, true
	}
	// Mach-O objects prefix C/C++ symbol names with an extra leading underscore.
	if strings.HasPrefix(name, "__Z") {
		return name[1:], true
	}
	return "", false
}
