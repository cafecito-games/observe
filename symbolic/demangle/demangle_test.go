// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package demangle_test

import (
	"testing"

	"github.com/cafecito-games/observe/symbolic/demangle"
)

func TestDemangleItaniumCXX(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "simple free function",
			input:    "_Z3fooi",
			expected: "foo(int)",
		},
		{
			name:     "nested namespace and class method",
			input:    "_ZN4Node9add_childEPS_b",
			expected: "Node::add_child(Node*, bool)",
		},
		{
			name:     "template method with const qualifier",
			input:    "_ZNK6VectorIiE4sizeEv",
			expected: "Vector<int>::size() const",
		},
		{
			name:     "mach-o leading underscore prefix",
			input:    "__ZN4Node9add_childEPS_b",
			expected: "Node::add_child(Node*, bool)",
		},
		{
			name:     "constructor",
			input:    "_ZN4Game6PlayerC1Eii",
			expected: "Game::Player::Player(int, int)",
		},
		{
			name:     "destructor",
			input:    "_ZN4Game6PlayerD1Ev",
			expected: "Game::Player::~Player()",
		},
		{
			name:     "operator overload",
			input:    "_ZNK4Vec3plERKS_",
			expected: "Vec3::operator+(Vec3 const&) const",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, ok := demangle.TryDemangle(testCase.input)
			if !ok {
				t.Fatalf("TryDemangle(%q) returned ok=false, want true", testCase.input)
			}
			if got != testCase.expected {
				t.Fatalf("TryDemangle(%q) = %q, want %q", testCase.input, got, testCase.expected)
			}
			if direct := demangle.Demangle(testCase.input); direct != testCase.expected {
				t.Fatalf("Demangle(%q) = %q, want %q", testCase.input, direct, testCase.expected)
			}
		})
	}
}

func TestDemanglePreservesNonItaniumAndMalformedVerbatim(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{
			name:  "empty string",
			input: "",
		},
		{
			name:  "plain C function",
			input: "main",
		},
		{
			name:  "libc internal symbol",
			input: "__libc_start_main",
		},
		{
			name:  "swift 5 symbol",
			input: "$s10ObserveKit11FrameParserC5parseyAA5FrameVSSKF",
		},
		{
			name:  "swift 5 mach-o prefixed symbol",
			input: "_$s10ObserveKit11FrameParserC5parseyAA5FrameVSSKF",
		},
		{
			name:  "rust v0 mangled symbol",
			input: "_RNvCs6k01362709_4core3fmt5write",
		},
		{
			name:  "truncated itanium symbol",
			input: "_Z999truncated",
		},
		{
			name:  "bare _Z prefix",
			input: "_Z",
		},
		{
			name:  "malformed mach-o __Z symbol",
			input: "__Z999broken",
		},
		{
			name:  "invalid encoding after _Z",
			input: "_Z!@#$%^",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, ok := demangle.TryDemangle(testCase.input)
			if ok {
				t.Fatalf("TryDemangle(%q) returned ok=true (%q), want false", testCase.input, got)
			}
			if got != testCase.input {
				t.Fatalf("TryDemangle(%q) = %q, want verbatim input", testCase.input, got)
			}
			if direct := demangle.Demangle(testCase.input); direct != testCase.input {
				t.Fatalf("Demangle(%q) = %q, want verbatim input", testCase.input, direct)
			}
		})
	}
}
