#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Fixture test suite for .github/scripts/check-observekit-imports.sh.
# Verifies every prohibited UI-framework import form fails with the offending
# file path and line, while comments, strings, and lookalike module names pass.

set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
guard_script="${repo_root}/.github/scripts/check-observekit-imports.sh"

tmp_root="$(mktemp -d)"
trap 'rm -rf "${tmp_root}"' EXIT

pass_count=0

pass() {
    local name="$1"
    pass_count=$((pass_count + 1))
    echo "PASS: ${name}"
}

fail() {
    local message="$1"
    echo "FAIL: ${message}" >&2
    exit 1
}

assert_passes() {
    local label="$1"
    local dir="$2"
    local stderr_file="${tmp_root}/stderr.txt"
    if ! "${guard_script}" "${dir}" 2>"${stderr_file}"; then
        fail "${label}: expected guard to pass, got stderr: $(cat "${stderr_file}")"
    fi
    pass "${label}"
}

assert_fails_with() {
    local label="$1"
    local dir="$2"
    local expected_substring="$3"
    local stderr_file="${tmp_root}/stderr.txt"
    if "${guard_script}" "${dir}" 2>"${stderr_file}"; then
        fail "${label}: expected guard to fail, but it succeeded"
    fi
    if ! grep -Fq "${expected_substring}" "${stderr_file}"; then
        fail "${label}: expected stderr to contain '${expected_substring}', got: $(cat "${stderr_file}")"
    fi
    pass "${label}"
}

# 1. Clean tree with comments, doc comments, nested block comments, strings,
#    multiline strings, and lookalike module names must pass.
clean_dir="${tmp_root}/clean"
mkdir -p "${clean_dir}/Nested"
cat >"${clean_dir}/Clean.swift" <<'EOF'
// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import UIKitHelpers
import SwiftUIBridge
import AppKitSupport

// import SwiftUI
/// import UIKit
/* import AppKit */
/*
 outer comment
 /* nested comment */
 import SwiftUI
 import UIKit
 import AppKit
*/

public enum SampleFixtures {
    public static let lineLiteral = "import SwiftUI"
    public static let escapedQuoteLiteral = "prefix \"import UIKit\" suffix"
    public static let blockMarkerInString = "/* not a comment"
    public static let multilineLiteral = """
        import SwiftUI
        import UIKit
        import AppKit
        """
}
EOF
cat >"${clean_dir}/Nested/AlsoClean.swift" <<'EOF'
import Foundation
import UserNotifications
EOF
assert_passes "clean fixture with comments, strings, and lookalike modules" "${clean_dir}"

# 2. Prohibited import variants must all fail and name the offending file path.
prohibited_cases=(
    "plain_swiftui|import SwiftUI"
    "plain_uikit|import UIKit"
    "plain_appkit|import AppKit"
    "indented_whitespace|    import    SwiftUI   // trailing comment"
    "exported_import|@_exported import UIKit"
    "public_import|public import SwiftUI"
    "internal_import|internal import AppKit"
    "private_import|private import UIKit"
    "fileprivate_import|fileprivate import SwiftUI"
    "package_import|package import AppKit"
    "preconcurrency_import|@preconcurrency import UIKit"
    "testable_import|@testable import SwiftUI"
    "combined_attrs_and_access|@preconcurrency @_exported public import AppKit"
    "spi_attr_import|@_spi(Private) internal import UIKit"
    "kind_qualified_import|import struct SwiftUI.Color"
    "submodule_import|import UIKit.UIApplication"
    "semicolon_second_stmt|import Foundation; import AppKit"
    "after_inline_block_comment|/* note */ import SwiftUI"
    "after_escaped_backslash_string|let slash = \"\\\\\"; import UIKit"
)

for test_case in "${prohibited_cases[@]}"; do
    case_name="${test_case%%|*}"
    import_line="${test_case#*|}"
    case_dir="${tmp_root}/case_${case_name}"
    mkdir -p "${case_dir}/Sub"
    bad_file="${case_dir}/Sub/Bad_${case_name}.swift"
    cat >"${bad_file}" <<EOF
import Foundation
${import_line}
EOF
    assert_fails_with "rejects ${case_name}" "${case_dir}" "${bad_file}:2:"
done

# 3. Missing directory and empty directory must fail closed.
assert_fails_with "fails closed on missing directory" "${tmp_root}/does-not-exist" "not found"

empty_dir="${tmp_root}/empty"
mkdir -p "${empty_dir}"
assert_fails_with "fails closed on directory with zero Swift files" "${empty_dir}" "no Swift files found"

# 4. Real ObserveKit source directory passes.
assert_passes "real app/Sources/ObserveKit passes guard" "${repo_root}/app/Sources/ObserveKit"

echo "All ${pass_count} ObserveKit import guard tests passed."
