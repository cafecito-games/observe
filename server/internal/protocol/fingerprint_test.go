// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeFramePath(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		rawPath string
		compDir string
		want    string
	}{
		{
			name:    "strips matching comp_dir without trailing slash",
			rawPath: "/Users/runner/work/godot-ext/scene/main/node.cpp",
			compDir: "/Users/runner/work/godot-ext",
			want:    "scene/main/node.cpp",
		},
		{
			name:    "strips matching comp_dir with trailing slash",
			rawPath: "/home/ci/builds/godot-ext/scene/main/node.cpp",
			compDir: "/home/ci/builds/godot-ext/",
			want:    "scene/main/node.cpp",
		},
		{
			name:    "cleans dotdot segments before matching comp_dir",
			rawPath: "/Users/runner/work/godot-ext/scene/../scene/main/node.cpp",
			compDir: "/Users/runner/work/godot-ext/",
			want:    "scene/main/node.cpp",
		},
		{
			name:    "strips Windows comp_dir with backslashes",
			rawPath: `C:\Users\runner\work\godot-ext\scene\main\node.cpp`,
			compDir: `C:\Users\runner\work\godot-ext\`,
			want:    "scene/main/node.cpp",
		},
		{
			name:    "does not strip partial directory name prefix",
			rawPath: "/Users/runner/work/godot-ext2/scene/main/node.cpp",
			compDir: "/Users/runner/work/godot-ext",
			want:    "node.cpp",
		},
		{
			name:    "falls back to basename when comp_dir does not match",
			rawPath: "/other/machine/scene/main/node.cpp",
			compDir: "/Users/runner/work/godot-ext",
			want:    "node.cpp",
		},
		{
			name:    "falls back to basename when comp_dir is absent on posix absolute path",
			rawPath: "/Users/runner/work/godot-ext/scene/main/node.cpp",
			compDir: "",
			want:    "node.cpp",
		},
		{
			name:    "falls back to basename when comp_dir is absent on Windows path",
			rawPath: `C:\Users\runner\work\godot-ext\scene\main\node.cpp`,
			compDir: "",
			want:    "node.cpp",
		},
		{
			name:    "falls back to basename when comp_dir is absent on relative path",
			rawPath: "scene/main/node.cpp",
			compDir: "",
			want:    "node.cpp",
		},
		{
			name:    "root comp_dir falls back to basename instead of leaking host path",
			rawPath: "/Users/runner/work/godot-ext/scene/main/node.cpp",
			compDir: "/",
			want:    "node.cpp",
		},
		{
			name:    "empty path returns empty",
			rawPath: "",
			compDir: "/Users/runner/work/godot-ext",
			want:    "",
		},
		{
			name:    "whitespace path returns empty",
			rawPath: "   ",
			compDir: "/Users/runner/work/godot-ext",
			want:    "",
		},
		{
			name:    "bare root returns empty",
			rawPath: "/",
			compDir: "",
			want:    "",
		},
		{
			name:    "bare Windows drive returns empty",
			rawPath: `C:\`,
			compDir: "",
			want:    "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := NormalizeFramePath(tc.rawPath, tc.compDir)
			assert.Equal(t, tc.want, got)
			assert.False(t, strings.HasPrefix(got, "/"), "normalized path must never be absolute: %q", got)
			assert.False(t, isAbsoluteSlashPath(got), "normalized path must never be absolute: %q", got)
		})
	}
}

func TestResolvedFrameFingerprinting(t *testing.T) {
	t.Parallel()

	t.Run("cross-build same bug shares group_id", func(t *testing.T) {
		t.Parallel()
		buildA := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type:  "EXC_BAD_ACCESS",
				Value: "Invalid read at 0x00000018",
				Frames: []StackFrame{
					{
						Package:         "/private/var/containers/Bundle/Application/AAA/uzir.app/uzir",
						InstructionAddr: 0x104001010,
						RawFunction:     "_stripped_a",
						Function:        "Node::update()",
						Filename:        "/Users/runner/work/uzir/scene/main/node.cpp",
						AbsPath:         "/Users/runner/work/uzir/scene/main/node.cpp",
						CompDir:         "/Users/runner/work/uzir",
						LineNumber:      88,
						InApp:           true,
						Resolved:        true,
					},
					{
						Package:         "/private/var/containers/Bundle/Application/AAA/uzir.app/uzir",
						InstructionAddr: 0x104001010,
						RawFunction:     "_stripped_a",
						Function:        "Vec::scale()",
						Filename:        "/Users/runner/work/uzir/core/vec.h",
						AbsPath:         "/Users/runner/work/uzir/core/vec.h",
						CompDir:         "/Users/runner/work/uzir",
						LineNumber:      14,
						InApp:           true,
						Resolved:        true,
					},
				},
			}},
		})

		buildB := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type:  "EXC_BAD_ACCESS",
				Value: "Invalid read at 0x00000040",
				Frames: []StackFrame{
					{
						Package:         "/private/var/containers/Bundle/Application/BBB/uzir.app/uzir",
						InstructionAddr: 0x108005420,
						RawFunction:     "_stripped_b",
						Function:        "Node::update()",
						Filename:        "/home/dev/src/uzir/scene/main/node.cpp",
						AbsPath:         "/home/dev/src/uzir/scene/main/node.cpp",
						CompDir:         "/home/dev/src/uzir/",
						LineNumber:      102,
						InApp:           true,
						Resolved:        true,
					},
					{
						Package:         "/private/var/containers/Bundle/Application/BBB/uzir.app/uzir",
						InstructionAddr: 0x108005420,
						RawFunction:     "_stripped_b",
						Function:        "Vec::scale()",
						Filename:        "/home/dev/src/uzir/core/vec.h",
						AbsPath:         "/home/dev/src/uzir/core/vec.h",
						CompDir:         "/home/dev/src/uzir/",
						LineNumber:      29,
						InApp:           true,
						Resolved:        true,
					},
				},
			}},
		})

		assert.Len(t, buildA, 16)
		assert.Equal(t, buildA, buildB)
	})

	t.Run("distinct bugs inlined into same enclosing function have distinct group_ids", func(t *testing.T) {
		t.Parallel()
		bugA := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type:  "SIGSEGV",
				Value: "Invalid read at 0x0",
				Frames: []StackFrame{
					{
						Function:   "Node::update()",
						Filename:   "/build/uzir/scene/main/node.cpp",
						CompDir:    "/build/uzir",
						LineNumber: 88,
						InApp:      true,
						Resolved:   true,
					},
					{
						Function:   "Vec::scale()",
						Filename:   "/build/uzir/core/vec.h",
						CompDir:    "/build/uzir",
						LineNumber: 14,
						InApp:      true,
						Resolved:   true,
					},
				},
			}},
		})

		bugB := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type:  "SIGSEGV",
				Value: "Invalid read at 0x0",
				Frames: []StackFrame{
					{
						Function:   "Node::update()",
						Filename:   "/build/uzir/scene/main/node.cpp",
						CompDir:    "/build/uzir",
						LineNumber: 92,
						InApp:      true,
						Resolved:   true,
					},
					{
						Function:   "Color::clamp()",
						Filename:   "/build/uzir/core/color.h",
						CompDir:    "/build/uzir",
						LineNumber: 27,
						InApp:      true,
						Resolved:   true,
					},
				},
			}},
		})

		assert.NotEqual(t, bugA, bugB)
	})

	t.Run("dladdr-named abort system frame does not group unrelated crashes", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name             string
			appInApp         bool
			systemAbortInApp bool
		}{
			{name: "tier 1 resolved in-app over unresolved non-in-app abort", appInApp: true, systemAbortInApp: false},
			{name: "tier 1 resolved in-app over mislabeled in-app abort", appInApp: true, systemAbortInApp: true},
			{name: "tier 2 resolved non-in-app over mislabeled in-app abort", appInApp: false, systemAbortInApp: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				crashA := ComputeFingerprint(FingerprintInput{
					ProjectID: "2",
					Exceptions: []ExceptionInfo{{
						Type:  "SIGABRT",
						Value: "Abort trap: 6",
						Frames: []StackFrame{
							{
								Package:  "uzir",
								Function: "Combat::apply_damage()",
								Filename: "/Users/ci/uzir/game/combat.cpp",
								CompDir:  "/Users/ci/uzir",
								InApp:    tc.appInApp,
								Resolved: true,
							},
							{
								Package:  "/usr/lib/system/libsystem_c.dylib",
								Function: "abort",
								InApp:    tc.systemAbortInApp,
								Resolved: false,
							},
							{
								Package:  "/usr/lib/system/libsystem_kernel.dylib",
								Function: "__pthread_kill",
								InApp:    false,
								Resolved: false,
							},
						},
					}},
				})

				crashB := ComputeFingerprint(FingerprintInput{
					ProjectID: "2",
					Exceptions: []ExceptionInfo{{
						Type:  "SIGABRT",
						Value: "Abort trap: 6",
						Frames: []StackFrame{
							{
								Package:  "uzir",
								Function: "Inventory::drop_item()",
								Filename: "/Users/ci/uzir/game/inventory.cpp",
								CompDir:  "/Users/ci/uzir",
								InApp:    tc.appInApp,
								Resolved: true,
							},
							{
								Package:  "/usr/lib/system/libsystem_c.dylib",
								Function: "abort",
								InApp:    tc.systemAbortInApp,
								Resolved: false,
							},
							{
								Package:  "/usr/lib/system/libsystem_kernel.dylib",
								Function: "__pthread_kill",
								InApp:    false,
								Resolved: false,
							},
						},
					}},
				})

				assert.NotEqual(t, crashA, crashB)
			})
		}
	})

	t.Run("comp_dir divergence yields identical group_id", func(t *testing.T) {
		t.Parallel()
		ciRunner := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []StackFrame{{
					Function: "SceneTree::process()",
					Filename: "/Users/runner/work/godot-ext/scene/main/scene_tree.cpp",
					CompDir:  "/Users/runner/work/godot-ext",
					InApp:    true,
					Resolved: true,
				}},
			}},
		})

		workstation := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []StackFrame{{
					Function: "SceneTree::process()",
					Filename: "/home/dev/code/godot-ext/scene/main/scene_tree.cpp",
					CompDir:  "/home/dev/code/godot-ext/",
					InApp:    true,
					Resolved: true,
				}},
			}},
		})

		assert.Equal(t, ciRunner, workstation)

		// When comp_dir is absent or mismatched, basename fallback still matches across machines.
		absentA := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []StackFrame{{
					Function: "SceneTree::process()",
					Filename: "/Users/runner/work/godot-ext/scene/main/scene_tree.cpp",
					InApp:    true,
					Resolved: true,
				}},
			}},
		})
		absentB := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []StackFrame{{
					Function: "SceneTree::process()",
					Filename: "/home/dev/other/path/scene_tree.cpp",
					CompDir:  "/unrelated/prefix",
					InApp:    true,
					Resolved: true,
				}},
			}},
		})
		assert.Equal(t, absentA, absentB)
	})

	t.Run("line-number-only source change does not change group_id", func(t *testing.T) {
		t.Parallel()
		line10 := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []StackFrame{{
					Function:     "Physics::step()",
					Filename:     "/build/uzir/physics/world.cpp",
					CompDir:      "/build/uzir",
					LineNumber:   10,
					ColumnNumber: 4,
					InApp:        true,
					Resolved:     true,
				}},
			}},
		})

		line250 := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []StackFrame{{
					Function:     "Physics::step()",
					Filename:     "/build/uzir/physics/world.cpp",
					CompDir:      "/build/uzir",
					LineNumber:   250,
					ColumnNumber: 19,
					InApp:        true,
					Resolved:     true,
				}},
			}},
		})

		assert.Equal(t, line10, line250)
	})

	t.Run("explicit client fingerprint precedence is unchanged", func(t *testing.T) {
		t.Parallel()
		resolvedStack := []ExceptionInfo{{
			Type: "SIGSEGV",
			Frames: []StackFrame{{
				Function: "Physics::step()",
				Filename: "/build/uzir/physics/world.cpp",
				CompDir:  "/build/uzir",
				InApp:    true,
				Resolved: true,
			}},
		}}

		explicitWithoutDefault := ComputeFingerprint(FingerprintInput{
			ProjectID:   "2",
			Fingerprint: []string{"custom-native-group"},
			Exceptions:  resolvedStack,
		})
		explicitWithoutFrames := ComputeFingerprint(FingerprintInput{
			ProjectID:   "2",
			Fingerprint: []string{"custom-native-group"},
		})
		assert.Equal(t, explicitWithoutFrames, explicitWithoutDefault)

		defaultOnly := ComputeFingerprint(FingerprintInput{
			ProjectID:  "2",
			Exceptions: resolvedStack,
		})
		withDefaultPlaceholder := ComputeFingerprint(FingerprintInput{
			ProjectID:   "2",
			Fingerprint: []string{"{{ default }}"},
			Exceptions:  resolvedStack,
		})
		withDefaultAndExtra := ComputeFingerprint(FingerprintInput{
			ProjectID:   "2",
			Fingerprint: []string{"{{ default }}", "arm64"},
			Exceptions:  resolvedStack,
		})
		assert.Equal(t, defaultOnly, withDefaultPlaceholder)
		assert.NotEqual(t, defaultOnly, withDefaultAndExtra)
	})

	t.Run("resolved frame with function but no file groups on function alone without image name", func(t *testing.T) {
		t.Parallel()
		imageA := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []StackFrame{{
					Module:   "libuzir-v1.so",
					Package:  "/var/containers/AppA/libuzir.dylib",
					Function: "Audio::mix()",
					InApp:    true,
					Resolved: true,
				}},
			}},
		})
		imageB := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []StackFrame{{
					Module:   "libuzir-v2.so",
					Package:  "/data/app/com.cafecito.uzir-2/lib/arm64/libuzir.so",
					Function: "Audio::mix()",
					InApp:    true,
					Resolved: true,
				}},
			}},
		})
		expected := hashComponents([]string{"exception-frame", "2", "SIGSEGV", "", "", "Audio::mix()"})
		assert.Equal(t, expected, imageA)
		assert.Equal(t, imageA, imageB)
	})

	t.Run("empty resolved function is ineligible and continues outward", func(t *testing.T) {
		t.Parallel()
		withEmptyTop := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []StackFrame{
					{
						Function: "Outer::run()",
						Filename: "/build/uzir/outer.cpp",
						CompDir:  "/build/uzir",
						InApp:    true,
						Resolved: true,
					},
					{
						Function: "   ",
						Filename: "/build/uzir/unknown.cpp",
						CompDir:  "/build/uzir",
						InApp:    true,
						Resolved: true,
					},
				},
			}},
		})

		outerOnly := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []StackFrame{{
					Function: "Outer::run()",
					Filename: "/build/uzir/outer.cpp",
					CompDir:  "/build/uzir",
					InApp:    true,
					Resolved: true,
				}},
			}},
		})
		assert.Equal(t, outerOnly, withEmptyTop)

		// When the only frame is a resolved frame with an empty function, it is
		// skipped in all tiers (including tier 3) and falls through to exception-value.
		onlyEmptyResolved := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type:  "SIGSEGV",
				Value: "Invalid read at 0x18",
				Frames: []StackFrame{{
					Function: "",
					Filename: "/build/uzir/unknown.cpp",
					InApp:    true,
					Resolved: true,
				}},
			}},
		})
		exceptionValueFallback := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type:  "SIGSEGV",
				Value: "Invalid read at 0xdeadbeef",
			}},
		})
		assert.Equal(t, exceptionValueFallback, onlyEmptyResolved)
	})

	t.Run("tier 1 resolved in-app preferred over tier 2 resolved non-in-app", func(t *testing.T) {
		t.Parallel()
		mixed := ComputeFingerprint(FingerprintInput{
			ProjectID: "2",
			Exceptions: []ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []StackFrame{
					{
						Function: "Player::tick()",
						Filename: "/build/uzir/game/player.cpp",
						CompDir:  "/build/uzir",
						InApp:    true,
						Resolved: true,
					},
					{
						Function: "godot::Object::call()",
						Filename: "/build/godot/core/object.cpp",
						CompDir:  "/build/godot",
						InApp:    false,
						Resolved: true,
					},
				},
			}},
		})

		expected := hashComponents([]string{"exception-frame", "2", "SIGSEGV", "", "game/player.cpp", "Player::tick()"})
		assert.Equal(t, expected, mixed)
	})
}

func TestNonNativeFingerprintByteIdenticalRegression(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		input    FingerprintInput
		expected string
	}{
		{
			name: "go exception with in-app and runtime frames",
			input: FingerprintInput{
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
			expected: hashComponents([]string{"exception-frame", "1", "*errors.errorString", "game/combat", "hit.go", "ResolveHit"}),
		},
		{
			name: "go exception with absolute abs_path preserved verbatim",
			input: FingerprintInput{
				ProjectID: "1",
				Exceptions: []ExceptionInfo{{
					Type:  "runtime.boundsError",
					Value: "index out of range [5] with length 3",
					Frames: []StackFrame{
						{Module: "main", AbsPath: "/srv/app/cmd/server/main.go", Function: "handleTick", InApp: true},
					},
				}},
			},
			expected: hashComponents([]string{"exception-frame", "1", "runtime.boundsError", "main", "/srv/app/cmd/server/main.go", "handleTick"}),
		},
		{
			name: "browser react exception with url filename preserved verbatim",
			input: FingerprintInput{
				ProjectID: "3",
				Exceptions: []ExceptionInfo{{
					Type:  "TypeError",
					Value: "Cannot read properties of undefined (reading 'id')",
					Frames: []StackFrame{
						{Module: "app/App", Filename: "https://example.com/assets/index-abc123.js", Function: "renderHUD", InApp: true},
					},
				}},
			},
			expected: hashComponents([]string{"exception-frame", "3", "TypeError", "app/App", "https://example.com/assets/index-abc123.js", "renderHUD"}),
		},
		{
			name: "exception without frames normalizes value",
			input: FingerprintInput{
				ProjectID: "1",
				Exceptions: []ExceptionInfo{{
					Type:  "TimeoutError",
					Value: "request 550e8400-e29b-41d4-a716-446655440000 addr 0xdeadbeef failed after 30.5s",
				}},
			},
			expected: hashComponents([]string{"exception-value", "1", "TimeoutError", "request <uuid> addr <hex> failed after <num>s"}),
		},
		{
			name: "message-only event",
			input: FingerprintInput{
				ProjectID: "1",
				Logger:    "gameserver",
				Message:   "tick 42 took 52.3ms",
			},
			expected: hashComponents([]string{"message", "1", "gameserver", "tick <num> took <num>ms"}),
		},
		{
			name: "explicit fingerprint without default",
			input: FingerprintInput{
				ProjectID:   "1",
				Fingerprint: []string{"db-timeout", "players"},
				Message:     "error one",
			},
			expected: hashComponents([]string{"explicit", "1", "db-timeout", "players"}),
		},
		{
			name: "explicit fingerprint with default placeholder",
			input: FingerprintInput{
				ProjectID:   "1",
				Fingerprint: []string{"{{ default }}", "region-eu"},
				Logger:      "tick",
				Message:     "slow tick 55ms",
			},
			expected: hashComponents([]string{"message", "1", "tick", "slow tick <num>ms", "region-eu"}),
		},
		{
			name: "unsymbolicated native crash falls back to tier 3 exception-value",
			input: FingerprintInput{
				ProjectID: "2",
				Exceptions: []ExceptionInfo{{
					Type:  "EXC_BAD_ACCESS",
					Value: "Invalid read at 0x00000018",
					Frames: []StackFrame{
						{Package: "uzir", InstructionAddr: 0x104001010, InApp: true},
					},
				}},
			},
			expected: hashComponents([]string{"exception-value", "2", "EXC_BAD_ACCESS", "Invalid read at <hex>"}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ComputeFingerprint(tc.input)
			require.Len(t, got, 16)
			assert.Equal(t, tc.expected, got)
		})
	}
}
