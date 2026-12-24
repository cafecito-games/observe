#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

# Verifies that the active Xcode toolchain satisfies the repository's minimum
# Xcode floor (27.0+, matching app/App/project.yml and the hosted xcode-27
# runner image). Override detection for testing with:
#   OBSERVE_MIN_XCODE_VERSION
#   OBSERVE_XCODE_VERSION_OVERRIDE
#   OBSERVE_DEVELOPER_DIR_OVERRIDE
#   OBSERVE_MACOS_SDK_VERSION_OVERRIDE
#   OBSERVE_IOS_SDK_VERSION_OVERRIDE

set -euo pipefail

min_xcode_version="${OBSERVE_MIN_XCODE_VERSION:-27.0}"

parse_version_parts() {
    local raw="$1"
    if [[ ! "${raw}" =~ ^([0-9]+)\.([0-9]+)(\.([0-9]+))?$ ]]; then
        return 1
    fi
    printf '%s %s %s\n' "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[4]:-0}"
}

version_gte() {
    local lhs_major lhs_minor lhs_patch
    local rhs_major rhs_minor rhs_patch
    read -r lhs_major lhs_minor lhs_patch < <(parse_version_parts "$1")
    read -r rhs_major rhs_minor rhs_patch < <(parse_version_parts "$2")

    if (( 10#${lhs_major} != 10#${rhs_major} )); then
        (( 10#${lhs_major} > 10#${rhs_major} ))
        return
    fi
    if (( 10#${lhs_minor} != 10#${rhs_minor} )); then
        (( 10#${lhs_minor} > 10#${rhs_minor} ))
        return
    fi
    (( 10#${lhs_patch} >= 10#${rhs_patch} ))
}

if ! parse_version_parts "${min_xcode_version}" >/dev/null; then
    printf 'error: invalid minimum Xcode version %q (expected MAJOR.MINOR or MAJOR.MINOR.PATCH)\n' \
        "${min_xcode_version}" >&2
    exit 1
fi

detected_xcode_version=""
developer_dir=""
macos_sdk_version=""
ios_sdk_version=""

if [[ -n "${OBSERVE_XCODE_VERSION_OVERRIDE:-}" ]]; then
    detected_xcode_version="${OBSERVE_XCODE_VERSION_OVERRIDE}"
    developer_dir="${OBSERVE_DEVELOPER_DIR_OVERRIDE:-<override>}"
    macos_sdk_version="${OBSERVE_MACOS_SDK_VERSION_OVERRIDE:-unknown}"
    ios_sdk_version="${OBSERVE_IOS_SDK_VERSION_OVERRIDE:-unknown}"
else
    if ! command -v xcodebuild >/dev/null 2>&1; then
        cat >&2 <<EOF
error: xcodebuild was not found on PATH; Observe requires Xcode ${min_xcode_version} or later.
  Install Xcode ${min_xcode_version}+ and select it with:
    sudo xcode-select -s /Applications/Xcode.app/Contents/Developer
EOF
        exit 1
    fi

    if ! xcodebuild_output="$(xcodebuild -version 2>&1)"; then
        cat >&2 <<EOF
error: unable to query active Xcode via 'xcodebuild -version'; Observe requires Xcode ${min_xcode_version} or later.
  xcodebuild output: ${xcodebuild_output}
  Select an Xcode ${min_xcode_version}+ installation with:
    sudo xcode-select -s /Applications/Xcode.app/Contents/Developer
EOF
        exit 1
    fi

    first_line="${xcodebuild_output%%$'\n'*}"
    if [[ "${first_line}" =~ ^Xcode[[:space:]]+([0-9]+\.[0-9]+(\.[0-9]+)?)$ ]]; then
        detected_xcode_version="${BASH_REMATCH[1]}"
    else
        printf 'error: could not parse Xcode version from %q (expected "Xcode MAJOR.MINOR[.PATCH]")\n' \
            "${first_line}" >&2
        exit 1
    fi

    developer_dir="${OBSERVE_DEVELOPER_DIR_OVERRIDE:-$(xcode-select -p 2>/dev/null || printf 'unknown')}"
    macos_sdk_version="${OBSERVE_MACOS_SDK_VERSION_OVERRIDE:-$(xcrun --sdk macosx --show-sdk-version 2>/dev/null || printf 'unknown')}"
    ios_sdk_version="${OBSERVE_IOS_SDK_VERSION_OVERRIDE:-$(xcrun --sdk iphoneos --show-sdk-version 2>/dev/null || printf 'unknown')}"
fi

if ! parse_version_parts "${detected_xcode_version}" >/dev/null; then
    printf 'error: could not parse detected Xcode version %q (expected MAJOR.MINOR or MAJOR.MINOR.PATCH)\n' \
        "${detected_xcode_version}" >&2
    exit 1
fi

if ! version_gte "${detected_xcode_version}" "${min_xcode_version}"; then
    installed_xcodes=""
    if [[ -d /Applications ]]; then
        installed_xcodes="$(find /Applications -maxdepth 1 -name 'Xcode*.app' -print 2>/dev/null | sort -V || true)"
    fi

    cat >&2 <<EOF
error: selected Xcode ${detected_xcode_version} is older than the required minimum Xcode ${min_xcode_version}.
  Active DEVELOPER_DIR: ${developer_dir}
  Detected SDKs: macOS ${macos_sdk_version}, iOS ${ios_sdk_version}
  Required floor: Xcode ${min_xcode_version}+ (matching app/App/project.yml and hosted xcode-27)
EOF
    if [[ -n "${installed_xcodes}" ]]; then
        printf '  Installed Xcode bundles under /Applications:\n' >&2
        while IFS= read -r app_path; do
            [[ -n "${app_path}" ]] || continue
            printf '    - %s\n' "${app_path}" >&2
        done <<< "${installed_xcodes}"
    fi
    cat >&2 <<EOF
  Switch to Xcode ${min_xcode_version}+ before building:
    sudo xcode-select -s /Applications/Xcode.app/Contents/Developer
  Or override for a single command with:
    DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer task app:build
EOF
    exit 1
fi
