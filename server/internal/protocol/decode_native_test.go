// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
)

func buildEventEnvelope(eventID string, eventPayload []byte) []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, `{"event_id":%q,"sent_at":"2026-12-08T18:00:00Z"}`+"\n", eventID)
	writeLengthItem(&buf, map[string]any{"type": "event", "length": len(eventPayload)}, eventPayload)
	return buf.Bytes()
}

func TestDecodeNativeCrashEnvelopes(t *testing.T) {
	t.Parallel()

	// Fixtures follow the wire schemas emitted by sentry-cocoa 8.x (SentryCrash on iOS arm64)
	// and sentry-native 0.7.x (Android arm64-v8a).
	testCases := []struct {
		name               string
		eventID            string
		payload            []byte
		expectedExcType    string
		expectedExceptions []ExceptionInfo
		expectedThreads    []ThreadInfo
		expectedImages     []DebugImage
	}{
		{
			name:    "sentry-cocoa iOS arm64 crash",
			eventID: "11112222333344445555666677778888",
			payload: []byte(`{
				"event_id": "11112222333344445555666677778888",
				"timestamp": 1765216800.125,
				"level": "fatal",
				"platform": "cocoa",
				"release": "com.cafecito.uzir@1.4.0+42",
				"environment": "production",
				"exception": {
					"values": [{
						"type": "EXC_BAD_ACCESS",
						"value": "Attempted to dereference garbage pointer 0x10.",
						"stacktrace": {
							"frames": [
								{
									"package": "/usr/lib/system/libdyld.dylib",
									"instruction_addr": "0x180042100",
									"symbol_addr": "0x1800420c0",
									"in_app": false
								},
								{
									"package": "/var/containers/Bundle/Application/8B9E1F2A/UzirClient.app/UzirClient",
									"instruction_addr": "0x1042ab410",
									"symbol_addr": "0x1042ab300",
									"function": "CombatSystem::ResolveHit",
									"filename": "combat.cpp",
									"lineno": 148,
									"colno": 12,
									"in_app": true
								}
							]
						}
					}]
				},
				"threads": {
					"values": [{
						"id": 0,
						"name": "com.apple.main-thread",
						"crashed": true,
						"current": true,
						"stacktrace": {
							"frames": [{
								"package": "/var/containers/Bundle/Application/8B9E1F2A/UzirClient.app/UzirClient",
								"instruction_addr": "0x1042ab410",
								"in_app": true
							}]
						}
					}]
				},
				"debug_meta": {
					"images": [
						{
							"type": "macho",
							"debug_id": "E29B41D4-A716-4466-5544-0000550E8400",
							"code_id": "e29b41d4a716446655440000550e8400",
							"image_addr": "0x104200000",
							"image_size": 4194304
						},
						{
							"type": "macho",
							"debug_id": "A1B2C3D4-E5F6-4789-ABCD-EF0123456789",
							"image_addr": "0x180040000",
							"image_size": "262144"
						}
					]
				}
			}`),
			expectedExcType: "EXC_BAD_ACCESS",
			expectedExceptions: []ExceptionInfo{{
				Type:  "EXC_BAD_ACCESS",
				Value: "Attempted to dereference garbage pointer 0x10.",
				Frames: []StackFrame{
					{
						Package:         "/usr/lib/system/libdyld.dylib",
						InstructionAddr: 0x180042100,
						SymbolAddr:      0x1800420c0,
						InApp:           false,
					},
					{
						Package:         "/var/containers/Bundle/Application/8B9E1F2A/UzirClient.app/UzirClient",
						InstructionAddr: 0x1042ab410,
						SymbolAddr:      0x1042ab300,
						Function:        "CombatSystem::ResolveHit",
						Filename:        "combat.cpp",
						LineNumber:      148,
						ColumnNumber:    12,
						InApp:           true,
					},
				},
			}},
			expectedThreads: []ThreadInfo{{
				ID:      "0",
				Name:    "com.apple.main-thread",
				Crashed: true,
				Current: true,
				Frames: []StackFrame{{
					Package:         "/var/containers/Bundle/Application/8B9E1F2A/UzirClient.app/UzirClient",
					InstructionAddr: 0x1042ab410,
					InApp:           true,
				}},
			}},
			expectedImages: []DebugImage{
				{
					Type:      "macho",
					DebugID:   "E29B41D4-A716-4466-5544-0000550E8400",
					CodeID:    "e29b41d4a716446655440000550e8400",
					ImageAddr: 0x104200000,
					ImageSize: 4194304,
				},
				{
					Type:      "macho",
					DebugID:   "A1B2C3D4-E5F6-4789-ABCD-EF0123456789",
					ImageAddr: 0x180040000,
					ImageSize: 262144,
				},
			},
		},
		{
			name:    "sentry-native Android arm64-v8a crash",
			eventID: "9999aaaabbbbccccddddeeeeffff0000",
			payload: []byte(`{
				"event_id": "9999aaaabbbbccccddddeeeeffff0000",
				"timestamp": 1765216900,
				"level": "fatal",
				"platform": "native",
				"release": "com.cafecito.uzir@1.4.0",
				"environment": "staging",
				"exception": {
					"values": [{
						"type": "SIGSEGV",
						"value": "Segfault",
						"stacktrace": {
							"frames": [
								{
									"package": "/system/lib64/libc.so",
									"instruction_addr": "0x7f88123400",
									"in_app": false
								},
								{
									"package": "/data/app/com.cafecito.uzir/lib/arm64/libuzir.so",
									"instruction_addr": "0x12a40",
									"addr_mode": "rel:0",
									"symbol_addr": "0x12a00",
									"in_app": true
								}
							]
						}
					}]
				},
				"threads": {
					"values": [{
						"id": 1402,
						"name": "RenderThread",
						"crashed": false,
						"current": false,
						"stacktrace": {
							"frames": [{
								"package": "/data/app/com.cafecito.uzir/lib/arm64/libuzir.so",
								"instruction_addr": "0x20080",
								"addr_mode": "rel:0",
								"in_app": true
							}]
						}
					}]
				},
				"debug_meta": {
					"images": [
						{
							"type": "elf",
							"debug_id": "550e8400-e29b-41d4-a716-446655440000",
							"code_id": "00840e559be2d441a716446655440000",
							"image_addr": "0x7f80000000",
							"image_size": 8388608
						},
						{
							"type": "elf",
							"debug_id": "123e4567-e89b-12d3-a456-426614174000",
							"image_addr": "0x7f88100000",
							"image_size": "0x100000"
						}
					]
				}
			}`),
			expectedExcType: "SIGSEGV",
			expectedExceptions: []ExceptionInfo{{
				Type:  "SIGSEGV",
				Value: "Segfault",
				Frames: []StackFrame{
					{
						Package:         "/system/lib64/libc.so",
						InstructionAddr: 0x7f88123400,
						InApp:           false,
					},
					{
						Package:         "/data/app/com.cafecito.uzir/lib/arm64/libuzir.so",
						InstructionAddr: 0x12a40,
						AddrMode:        "rel:0",
						SymbolAddr:      0x12a00,
						InApp:           true,
					},
				},
			}},
			expectedThreads: []ThreadInfo{{
				ID:      "1402",
				Name:    "RenderThread",
				Crashed: false,
				Current: false,
				Frames: []StackFrame{{
					Package:         "/data/app/com.cafecito.uzir/lib/arm64/libuzir.so",
					InstructionAddr: 0x20080,
					AddrMode:        "rel:0",
					InApp:           true,
				}},
			}},
			expectedImages: []DebugImage{
				{
					Type:      "elf",
					DebugID:   "550e8400-e29b-41d4-a716-446655440000",
					CodeID:    "00840e559be2d441a716446655440000",
					ImageAddr: 0x7f80000000,
					ImageSize: 8388608,
				},
				{
					Type:      "elf",
					DebugID:   "123e4567-e89b-12d3-a456-426614174000",
					ImageAddr: 0x7f88100000,
					ImageSize: 0x100000,
				},
			},
		},
	}

	project := testProject(nil)
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rawEnvelope := buildEventEnvelope(tc.eventID, tc.payload)
			decoded, err := DecodeEnvelope(
				project,
				rawEnvelope,
				"",
				config.DefaultMaxEnvelopeBytes,
				config.DefaultMaxAttachmentBytes,
				DefaultEnvelopeLimits(),
			)
			require.NoError(t, err)
			require.Len(t, decoded.Events, 1)

			event := decoded.Events[0]
			assert.Equal(t, tc.eventID, event.EventID)
			assert.Equal(t, tc.expectedExcType, event.ExceptionType)
			assert.Equal(t, tc.expectedExceptions, event.Exceptions)
			assert.Equal(t, tc.expectedThreads, event.Threads)
			assert.Equal(t, tc.expectedImages, event.DebugImages)
			assert.False(t, event.DebugImagesTruncated)
			assert.Contains(t, string(event.RawPayload), `"debug_meta"`)
			assert.Contains(t, string(event.RawPayload), `"instruction_addr"`)
		})
	}
}

func TestParseAddressHexAndNumberEquivalence(t *testing.T) {
	t.Parallel()

	t.Run("unit helper cases", func(t *testing.T) {
		t.Parallel()
		const expected uint64 = 0x1042ab000

		for _, input := range []any{
			"0x1042ab000",
			"0X1042AB000",
			"  0x1042ab000  ",
			"4364873728",
			json.Number("4364873728"),
			uint64(4364873728),
			int64(4364873728),
			float64(4364873728),
		} {
			parsed, ok := ParseAddress(input)
			assert.True(t, ok, "input=%#v", input)
			assert.Equal(t, expected, parsed, "input=%#v", input)
		}

		maxHex, ok := ParseAddress("0xffffffffffffffff")
		assert.True(t, ok)
		assert.Equal(t, ^uint64(0), maxHex)

		maxNum, ok := ParseAddress(json.Number("18446744073709551615"))
		assert.True(t, ok)
		assert.Equal(t, ^uint64(0), maxNum)

		zeroHex, ok := ParseAddress("0x0")
		assert.True(t, ok)
		assert.Equal(t, uint64(0), zeroHex)

		for _, invalid := range []any{
			nil,
			"",
			"   ",
			"0x",
			"-1",
			"-0x10",
			"0x10000000000000000",
			json.Number("18446744073709551616"),
			json.Number("-5"),
			json.Number("12.5"),
			int64(-1),
			float64(-1),
			float64(1.5),
			true,
			[]any{},
			map[string]any{},
		} {
			parsed, ok := ParseAddress(invalid)
			assert.False(t, ok, "expected failure for input=%#v", invalid)
			assert.Equal(t, uint64(0), parsed, "input=%#v", invalid)
		}
	})

	t.Run("end-to-end envelope hex vs JSON number equivalence", func(t *testing.T) {
		t.Parallel()
		project := testProject(nil)

		hexPayload := []byte(`{
			"event_id": "aaaa0000000000000000000000000001",
			"exception": {"values": [{
				"type": "SIGABRT",
				"stacktrace": {"frames": [{
					"instruction_addr": "0x1042ab000",
					"symbol_addr": "0x1042aa000",
					"package": "UzirClient"
				}]}
			}]},
			"debug_meta": {"images": [{
				"type": "macho",
				"debug_id": "550e8400-e29b-41d4-a716-446655440000",
				"image_addr": "0x104200000",
				"image_size": "0x400000"
			}]}
		}`)
		numPayload := []byte(`{
			"event_id": "aaaa0000000000000000000000000001",
			"exception": {"values": [{
				"type": "SIGABRT",
				"stacktrace": {"frames": [{
					"instruction_addr": 4364873728,
					"symbol_addr": 4364869632,
					"package": "UzirClient"
				}]}
			}]},
			"debug_meta": {"images": [{
				"type": "macho",
				"debug_id": "550e8400-e29b-41d4-a716-446655440000",
				"image_addr": 4364173312,
				"image_size": 4194304
			}]}
		}`)

		hexDecoded, err := DecodeEnvelope(project, buildEventEnvelope("aaaa0000000000000000000000000001", hexPayload), "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.NoError(t, err)
		numDecoded, err := DecodeEnvelope(project, buildEventEnvelope("aaaa0000000000000000000000000001", numPayload), "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.NoError(t, err)

		assert.Equal(t, hexDecoded.Events[0].Exceptions, numDecoded.Events[0].Exceptions)
		assert.Equal(t, hexDecoded.Events[0].DebugImages, numDecoded.Events[0].DebugImages)
		assert.Empty(t, hexDecoded.Events[0].GroupID)
		assert.Empty(t, numDecoded.Events[0].GroupID)
	})
}

func TestFingerprintStabilityRegression(t *testing.T) {
	t.Parallel()

	// Pinned fingerprints from before StackFrame widening to guard against any accidental
	// change to ComputeFingerprint output.
	cases := []struct {
		name     string
		baseline FingerprintInput
		widened  FingerprintInput
	}{
		{
			name: "godot crash with in-app frame",
			baseline: FingerprintInput{
				ProjectID: "2",
				Exceptions: []ExceptionInfo{{
					Type:  "SIGSEGV",
					Value: "Invalid read at 0x00000018",
					Frames: []StackFrame{
						{Module: "godot", Filename: "main.cpp", Function: "main_loop", InApp: false},
						{Module: "game", Filename: "combat.gd", Function: "apply_damage", InApp: true},
						{Module: "libc", Filename: "signal.c", Function: "raise", InApp: false},
					},
				}},
			},
			widened: FingerprintInput{
				ProjectID: "2",
				Exceptions: []ExceptionInfo{{
					Type:  "SIGSEGV",
					Value: "Invalid read at 0x00000018",
					Frames: []StackFrame{
						{Module: "godot", Filename: "main.cpp", Function: "main_loop", Package: "/app/godot", InstructionAddr: 0x1000, SymbolAddr: 0xf00, LineNumber: 10, ColumnNumber: 1, InApp: false},
						{Module: "game", Filename: "combat.gd", Function: "apply_damage", Package: "/app/game", InstructionAddr: 0x2040, AddrMode: "rel:0", SymbolAddr: 0x2000, LineNumber: 55, ColumnNumber: 4, InApp: true},
						{Module: "libc", Filename: "signal.c", Function: "raise", Package: "/lib/libc.so", InstructionAddr: 0x3000, InApp: false},
					},
				}},
			},
		},
		{
			name: "go exception with top in-app frame",
			baseline: FingerprintInput{
				ProjectID: "1",
				Exceptions: []ExceptionInfo{{
					Type:  "*errors.errorString",
					Value: "player 101 failed",
					Frames: []StackFrame{
						{Module: "game/ecs", Filename: "world.go", Function: "Step", InApp: true},
						{Module: "game/combat", Filename: "hit.go", Function: "ResolveHit", InApp: true},
						{Module: "runtime", Filename: "panic.go", Function: "gopanic", InApp: false},
					},
				}},
			},
			widened: FingerprintInput{
				ProjectID: "1",
				Exceptions: []ExceptionInfo{{
					Type:  "*errors.errorString",
					Value: "player 101 failed",
					Frames: []StackFrame{
						{Module: "game/ecs", Filename: "world.go", Function: "Step", LineNumber: 12, ColumnNumber: 3, InApp: true},
						{Module: "game/combat", Filename: "hit.go", Function: "ResolveHit", InstructionAddr: 0x4444, LineNumber: 88, ColumnNumber: 9, InApp: true},
						{Module: "runtime", Filename: "panic.go", Function: "gopanic", InstructionAddr: 0x5555, InApp: false},
					},
				}},
			},
		},
		{
			name: "unsymboled native frames still fall back to exception-value",
			baseline: FingerprintInput{
				ProjectID: "2",
				Exceptions: []ExceptionInfo{{
					Type:  "EXC_BAD_ACCESS",
					Value: "Attempted to dereference garbage pointer 0x10.",
				}},
			},
			widened: FingerprintInput{
				ProjectID: "2",
				Exceptions: []ExceptionInfo{{
					Type:  "EXC_BAD_ACCESS",
					Value: "Attempted to dereference garbage pointer 0x10.",
					Frames: []StackFrame{{
						Package:         "/var/containers/Bundle/Application/UzirClient",
						InstructionAddr: 0x1042ab410,
						AddrMode:        "rel:0",
						SymbolAddr:      0x1042ab300,
						LineNumber:      42,
						ColumnNumber:    8,
						InApp:           true,
					}},
				}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			baseHash := ComputeFingerprint(tc.baseline)
			widenedHash := ComputeFingerprint(tc.widened)
			assert.Len(t, baseHash, 16)
			assert.Equal(t, baseHash, widenedHash)
		})
	}
}

func TestDecodeNativeFailClosedContract(t *testing.T) {
	t.Parallel()

	project := testProject(nil)
	decodeOne := func(t *testing.T, payload []byte) *DecodedEnvelopeTestResult {
		t.Helper()
		decoded, err := DecodeEnvelope(
			project,
			buildEventEnvelope("ffff0000000000000000000000000001", payload),
			"",
			config.DefaultMaxEnvelopeBytes,
			config.DefaultMaxAttachmentBytes,
			DefaultEnvelopeLimits(),
		)
		require.NoError(t, err)
		require.Len(t, decoded.Events, 1)
		return &DecodedEnvelopeTestResult{
			exceptions: decoded.Events[0].Exceptions,
			threads:    decoded.Events[0].Threads,
			images:     decoded.Events[0].DebugImages,
			truncated:  decoded.Events[0].DebugImagesTruncated,
		}
	}

	t.Run("instruction_addr absent empty or unparseable leaves zero", func(t *testing.T) {
		t.Parallel()
		res := decodeOne(t, []byte(`{
			"exception": {"values": [{
				"type": "SIGSEGV",
				"stacktrace": {"frames": [
					{"package": "a"},
					{"package": "b", "instruction_addr": ""},
					{"package": "c", "instruction_addr": "0xnothex"},
					{"package": "d", "instruction_addr": -42},
					{"package": "e", "instruction_addr": {"nested": true}}
				]}
			}]}
		}`))
		require.Len(t, res.exceptions, 1)
		require.Len(t, res.exceptions[0].Frames, 5)
		for _, frame := range res.exceptions[0].Frames {
			assert.Equal(t, uint64(0), frame.InstructionAddr)
		}
	})

	t.Run("addr_mode rel:n out of bounds recorded verbatim", func(t *testing.T) {
		t.Parallel()
		res := decodeOne(t, []byte(`{
			"exception": {"values": [{
				"type": "SIGSEGV",
				"stacktrace": {"frames": [{
					"instruction_addr": "0x1000",
					"addr_mode": "rel:999"
				}]}
			}]},
			"debug_meta": {"images": [{
				"type": "elf",
				"debug_id": "550e8400-e29b-41d4-a716-446655440000",
				"image_addr": "0x10000",
				"image_size": 4096
			}]}
		}`))
		require.Len(t, res.exceptions, 1)
		require.Len(t, res.exceptions[0].Frames, 1)
		assert.Equal(t, "rel:999", res.exceptions[0].Frames[0].AddrMode)
	})

	t.Run("addr_mode unrecognised string recorded verbatim", func(t *testing.T) {
		t.Parallel()
		res := decodeOne(t, []byte(`{
			"exception": {"values": [{
				"type": "SIGSEGV",
				"stacktrace": {"frames": [
					{
						"instruction_addr": "0x1000",
						"addr_mode": "mystery:mode"
					},
					{
						"instruction_addr": "0x2000",
						"addr_mode": " rel:0 "
					}
				]}
			}]}
		}`))
		require.Len(t, res.exceptions, 1)
		require.Len(t, res.exceptions[0].Frames, 2)
		assert.Equal(t, "mystery:mode", res.exceptions[0].Frames[0].AddrMode)
		assert.Equal(t, " rel:0 ", res.exceptions[0].Frames[1].AddrMode)
	})

	t.Run("image_addr or image_size absent or unparseable drops partial image", func(t *testing.T) {
		t.Parallel()
		res := decodeOne(t, []byte(`{
			"debug_meta": {"images": [
				{"type": "macho", "debug_id": "550e8400-e29b-41d4-a716-446655440000", "image_size": 4096},
				{"type": "macho", "debug_id": "550e8400-e29b-41d4-a716-446655440000", "image_addr": "0x1000"},
				{"type": "macho", "debug_id": "550e8400-e29b-41d4-a716-446655440000", "image_addr": "not-an-addr", "image_size": 4096},
				{"type": "macho", "debug_id": "550e8400-e29b-41d4-a716-446655440000", "image_addr": "0x1000", "image_size": "bad-size"},
				{"type": "macho", "debug_id": "550e8400-e29b-41d4-a716-446655440000", "image_addr": "0x2000", "image_size": 8192}
			]}
		}`))
		require.Len(t, res.images, 1)
		assert.Equal(t, uint64(0x2000), res.images[0].ImageAddr)
		assert.Equal(t, uint64(8192), res.images[0].ImageSize)
	})

	t.Run("debug_id present but not a UUID drops image", func(t *testing.T) {
		t.Parallel()
		res := decodeOne(t, []byte(`{
			"debug_meta": {"images": [
				{"type": "elf", "debug_id": "not-a-uuid", "image_addr": "0x1000", "image_size": 4096},
				{"type": "elf", "debug_id": "550e8400-e29b-41d4-a716-44665544000g", "image_addr": "0x2000", "image_size": 4096},
				{"type": "elf", "debug_id": "../../../etc/passwd", "image_addr": "0x3000", "image_size": 4096},
				{"type": "elf", "debug_id": 12345, "image_addr": "0x4000", "image_size": 4096},
				{"type": "elf", "debug_id": "", "image_addr": "0x4100", "image_size": 4096},
				{"type": "elf", "debug_id": "   ", "image_addr": "0x4200", "image_size": 4096},
				{"type": "elf", "debug_id": null, "image_addr": "0x4300", "image_size": 4096},
				{"type": "elf", "image_addr": "0x5000", "image_size": 4096},
				{"type": "elf", "debug_id": "550e8400-e29b-41d4-a716-446655440000", "image_addr": "0x6000", "image_size": 4096}
			]}
		}`))
		require.Len(t, res.images, 2)
		assert.Empty(t, res.images[0].DebugID)
		assert.Equal(t, uint64(0x5000), res.images[0].ImageAddr)
		assert.Equal(t, "550e8400-e29b-41d4-a716-446655440000", res.images[1].DebugID)
		assert.Equal(t, uint64(0x6000), res.images[1].ImageAddr)
	})

	t.Run("debug_meta absent or not an object yields empty list without error", func(t *testing.T) {
		t.Parallel()
		for _, payload := range [][]byte{
			[]byte(`{"message": "no debug_meta"}`),
			[]byte(`{"debug_meta": null}`),
			[]byte(`{"debug_meta": "not-an-object"}`),
			[]byte(`{"debug_meta": [1, 2, 3]}`),
			[]byte(`{"debug_meta": {"images": "not-an-array"}}`),
		} {
			res := decodeOne(t, payload)
			assert.Empty(t, res.images)
			assert.False(t, res.truncated)
		}
	})

	t.Run("images exceeding MaxDebugImages are bounded and flagged truncated", func(t *testing.T) {
		t.Parallel()
		const total = MaxDebugImages + 500
		var builder strings.Builder
		builder.WriteString(`{"debug_meta":{"images":[`)
		for index := range total {
			if index > 0 {
				builder.WriteByte(',')
			}
			fmt.Fprintf(&builder, `{"type":"elf","debug_id":"550e8400-e29b-41d4-a716-446655440000","image_addr":%d,"image_size":4096}`, (index+1)*4096)
		}
		builder.WriteString(`]}}`)

		res := decodeOne(t, []byte(builder.String()))
		assert.Len(t, res.images, MaxDebugImages)
		assert.True(t, res.truncated)
	})

	t.Run("uint64 overflow leaves frame unresolvable and drops wrapping image", func(t *testing.T) {
		t.Parallel()
		res := decodeOne(t, []byte(`{
			"exception": {"values": [{
				"type": "SIGSEGV",
				"stacktrace": {"frames": [
					{"instruction_addr": "0x10000000000000000", "symbol_addr": "0x10000000000000000"},
					{"instruction_addr": 18446744073709551616}
				]}
			}]},
			"debug_meta": {"images": [
				{"type": "elf", "debug_id": "550e8400-e29b-41d4-a716-446655440000", "image_addr": "0xfffffffffffffff0", "image_size": 256},
				{"type": "elf", "debug_id": "550e8400-e29b-41d4-a716-446655440000", "image_addr": "0xffffffffffffff00", "image_size": 255}
			]}
		}`))
		require.Len(t, res.exceptions, 1)
		require.Len(t, res.exceptions[0].Frames, 2)
		assert.Equal(t, uint64(0), res.exceptions[0].Frames[0].InstructionAddr)
		assert.Equal(t, uint64(0), res.exceptions[0].Frames[0].SymbolAddr)
		assert.Equal(t, uint64(0), res.exceptions[0].Frames[1].InstructionAddr)

		require.Len(t, res.images, 1)
		assert.Equal(t, uint64(0xffffffffffffff00), res.images[0].ImageAddr)
		assert.Equal(t, uint64(255), res.images[0].ImageSize)
	})

	t.Run("malformed new fields still decode and ingest", func(t *testing.T) {
		t.Parallel()
		res := decodeOne(t, []byte(`{
			"message": "degrades safely",
			"exception": {"values": [{
				"type": "Error",
				"stacktrace": {"frames": [{
					"instruction_addr": [1, 2],
					"addr_mode": 999,
					"package": {"bad": true},
					"symbol_addr": "nope",
					"lineno": -7,
					"colno": "not-a-number"
				}]}
			}]},
			"threads": "not-an-object",
			"debug_meta": 42
		}`))
		require.Len(t, res.exceptions, 1)
		require.Len(t, res.exceptions[0].Frames, 1)
		frame := res.exceptions[0].Frames[0]
		assert.Equal(t, uint64(0), frame.InstructionAddr)
		assert.Empty(t, frame.AddrMode)
		assert.Empty(t, frame.Package)
		assert.Equal(t, uint64(0), frame.SymbolAddr)
		assert.Equal(t, 0, frame.LineNumber)
		assert.Equal(t, 0, frame.ColumnNumber)
		assert.Empty(t, res.threads)
		assert.Empty(t, res.images)
	})
}

type DecodedEnvelopeTestResult struct {
	exceptions []ExceptionInfo
	threads    []ThreadInfo
	images     []DebugImage
	truncated  bool
}
