#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Asserts that no Swift source file under app/Sources/ObserveKit/ imports
# SwiftUI, UIKit, or AppKit. Runs on both Linux and macOS with POSIX awk so it
# executes inside task ci without requiring an Apple toolchain.
#
# Usage:
#   .github/scripts/check-observekit-imports.sh [target-dir]

set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
default_target_dir="${repo_root}/app/Sources/ObserveKit"

if (( $# > 1 )); then
    echo "usage: $0 [target-dir]" >&2
    exit 2
fi

target_dir="${1:-${default_target_dir}}"

if [[ ! -d "${target_dir}" ]]; then
    echo "ERROR: ObserveKit source directory not found: ${target_dir}" >&2
    exit 1
fi

swift_files=()
while IFS= read -r swift_file; do
    [[ -n "${swift_file}" ]] || continue
    swift_files+=("${swift_file}")
done < <(find "${target_dir}" -type f -name '*.swift' | LC_ALL=C sort)

if (( ${#swift_files[@]} == 0 )); then
    echo "ERROR: no Swift files found under ${target_dir}" >&2
    exit 1
fi

format_display_path() {
    local path="$1"
    if [[ "${path}" == "${repo_root}/"* ]]; then
        printf '%s' "${path#"${repo_root}"/}"
    else
        printf '%s' "${path}"
    fi
}

scan_file() {
    local file_path="$1"
    local display_path="$2"

    awk -v display_path="${display_path}" '
        BEGIN {
            block_depth = 0
            in_multiline_string = 0
        }
        {
            raw = $0
            line_len = length(raw)
            code = ""
            in_string = 0
            idx = 1

            while (idx <= line_len) {
                ch = substr(raw, idx, 1)
                ch2 = (idx < line_len) ? substr(raw, idx, 2) : ""
                ch3 = (idx + 2 <= line_len) ? substr(raw, idx, 3) : ""

                if (block_depth > 0) {
                    if (ch2 == "/*") {
                        block_depth++
                        idx += 2
                    } else if (ch2 == "*/") {
                        block_depth--
                        code = code " "
                        idx += 2
                    } else {
                        idx++
                    }
                    continue
                }

                if (in_multiline_string) {
                    if (ch == "\\") {
                        idx += 2
                    } else if (ch3 == "\"\"\"") {
                        in_multiline_string = 0
                        code = code " "
                        idx += 3
                    } else {
                        idx++
                    }
                    continue
                }

                if (in_string) {
                    if (ch == "\\") {
                        idx += 2
                    } else if (ch == "\"") {
                        in_string = 0
                        code = code " "
                        idx++
                    } else {
                        idx++
                    }
                    continue
                }

                if (ch2 == "//") {
                    break
                }
                if (ch2 == "/*") {
                    block_depth++
                    idx += 2
                    continue
                }
                if (ch3 == "\"\"\"") {
                    in_multiline_string = 1
                    code = code " "
                    idx += 3
                    continue
                }
                if (ch == "\"") {
                    in_string = 1
                    code = code " "
                    idx++
                    continue
                }

                code = code ch
                idx++
            }

            stmt_count = split(code, stmts, ";")
            for (stmt_idx = 1; stmt_idx <= stmt_count; stmt_idx++) {
                if (stmts[stmt_idx] ~ /^[[:space:]]*((@[A-Za-z_][A-Za-z0-9_]*(\([^)]*\))?|(public|package|internal|fileprivate|private|open))[[:space:]]+)*import[[:space:]]+((typealias|struct|class|enum|protocol|let|var|func)[[:space:]]+)?(SwiftUI|UIKit|AppKit)([^A-Za-z0-9_]|$)/) {
                    printf "%s:%d:%s\n", display_path, FNR, raw
                    break
                }
            }
        }
    ' "${file_path}"
}

violations=()
for swift_file in "${swift_files[@]}"; do
    display_path="$(format_display_path "${swift_file}")"
    file_hits="$(scan_file "${swift_file}" "${display_path}")"
    if [[ -n "${file_hits}" ]]; then
        while IFS= read -r hit; do
            [[ -n "${hit}" ]] || continue
            violations+=("${hit}")
        done <<< "${file_hits}"
    fi
done

if (( ${#violations[@]} > 0 )); then
    {
        echo "ERROR: ObserveKit must not import SwiftUI, UIKit, or AppKit."
        echo "Move platform-specific implementations behind a protocol seam in ObserveUI or ObserveFeatures."
        echo "Offending import(s):"
        for violation in "${violations[@]}"; do
            printf '  %s\n' "${violation}"
        done
    } >&2
    exit 1
fi
