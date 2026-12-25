#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

# Verifies that the active Xcode toolchain satisfies the repository's minimum
# Xcode and macOS SDK floors (27.0+, matching app/App/project.yml,
# ObserveFastlane::MIN_MACOS_SDK_VERSION, and the hosted xcode-27 runner image).
#
# Override detection for testing with:
#   OBSERVE_MIN_XCODE_VERSION
#   OBSERVE_MIN_MACOS_SDK_VERSION
#   OBSERVE_XCODE_VERSION_OVERRIDE
#   OBSERVE_DEVELOPER_DIR_OVERRIDE
#   OBSERVE_MACOS_SDK_VERSION_OVERRIDE
#   OBSERVE_IOS_SDK_VERSION_OVERRIDE
#   OBSERVE_XCODE_APPLICATIONS_DIR
#   OBSERVE_XCRUN_BIN
#   OBSERVE_XCODEBUILD_BIN

set -euo pipefail

min_xcode_version="${OBSERVE_MIN_XCODE_VERSION:-27.0}"
min_macos_sdk_version="${OBSERVE_MIN_MACOS_SDK_VERSION:-27.0}"
applications_dir="${OBSERVE_XCODE_APPLICATIONS_DIR:-/Applications}"
xcrun_bin="${OBSERVE_XCRUN_BIN:-xcrun}"
xcodebuild_bin="${OBSERVE_XCODEBUILD_BIN:-xcodebuild}"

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

print_available_sdks() {
    local app_path dev_dir bundle_xcode bundle_mac bundle_ios first_line raw_ver
    local found_any=0

    printf '  Installed Xcode bundles and available SDKs under %s:\n' "${applications_dir}" >&2
    if [[ -d "${applications_dir}" ]]; then
        while IFS= read -r app_path; do
            [[ -n "${app_path}" ]] || continue
            found_any=1
            dev_dir="${app_path}/Contents/Developer"
            if [[ ! -d "${dev_dir}" ]]; then
                printf '    - %s (missing Contents/Developer)\n' "${app_path}" >&2
                continue
            fi
            raw_ver="$(DEVELOPER_DIR="${dev_dir}" "${xcodebuild_bin}" -version 2>/dev/null || true)"
            first_line="${raw_ver%%$'\n'*}"
            if [[ "${first_line}" =~ ^Xcode[[:space:]]+([0-9]+\.[0-9]+(\.[0-9]+)?)$ ]]; then
                bundle_xcode="${BASH_REMATCH[1]}"
            else
                bundle_xcode="unknown"
            fi
            bundle_mac="$(DEVELOPER_DIR="${dev_dir}" "${xcrun_bin}" --sdk macosx --show-sdk-version 2>/dev/null | tr -d '[:space:]' || true)"
            bundle_ios="$(DEVELOPER_DIR="${dev_dir}" "${xcrun_bin}" --sdk iphoneos --show-sdk-version 2>/dev/null | tr -d '[:space:]' || true)"
            printf '    - %s (Xcode %s; macosx=%s, iphoneos=%s)\n' \
                "${dev_dir}" "${bundle_xcode}" "${bundle_mac:-unavailable}" "${bundle_ios:-unavailable}" >&2
        done < <(find "${applications_dir}" -maxdepth 1 -name 'Xcode*.app' -print 2>/dev/null | LC_ALL=C sort || true)
    fi

    if (( found_any == 0 )); then
        printf '    (none found)\n' >&2
    fi
}

if ! parse_version_parts "${min_xcode_version}" >/dev/null; then
    printf 'error: invalid minimum Xcode version %q (expected MAJOR.MINOR or MAJOR.MINOR.PATCH)\n' \
        "${min_xcode_version}" >&2
    exit 1
fi

if ! parse_version_parts "${min_macos_sdk_version}" >/dev/null; then
    printf 'error: invalid minimum macOS SDK version %q (expected MAJOR.MINOR or MAJOR.MINOR.PATCH)\n' \
        "${min_macos_sdk_version}" >&2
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
    if ! command -v "${xcodebuild_bin}" >/dev/null 2>&1; then
        cat >&2 <<EOF
error: xcodebuild was not found on PATH; Observe requires Xcode ${min_xcode_version}+ and macOS SDK ${min_macos_sdk_version}+.
  Install Xcode ${min_xcode_version}+ and select it with:
    sudo xcode-select -s /Applications/Xcode.app/Contents/Developer
EOF
        print_available_sdks
        exit 1
    fi

    if ! xcodebuild_output="$("${xcodebuild_bin}" -version 2>&1)"; then
        cat >&2 <<EOF
error: unable to query active Xcode via 'xcodebuild -version'; Observe requires Xcode ${min_xcode_version}+ and macOS SDK ${min_macos_sdk_version}+.
  xcodebuild output: ${xcodebuild_output}
  Select an Xcode ${min_xcode_version}+ installation with:
    sudo xcode-select -s /Applications/Xcode.app/Contents/Developer
EOF
        print_available_sdks
        exit 1
    fi

    first_line="${xcodebuild_output%%$'\n'*}"
    if [[ "${first_line}" =~ ^Xcode[[:space:]]+([0-9]+\.[0-9]+(\.[0-9]+)?)$ ]]; then
        detected_xcode_version="${BASH_REMATCH[1]}"
    else
        printf 'error: could not parse Xcode version from %q (expected "Xcode MAJOR.MINOR[.PATCH]")\n' \
            "${first_line}" >&2
        print_available_sdks
        exit 1
    fi

    developer_dir="${OBSERVE_DEVELOPER_DIR_OVERRIDE:-$(xcode-select -p 2>/dev/null || printf 'unknown')}"
    macos_sdk_version="${OBSERVE_MACOS_SDK_VERSION_OVERRIDE:-$("${xcrun_bin}" --sdk macosx --show-sdk-version 2>/dev/null | tr -d '[:space:]' || printf 'unknown')}"
    ios_sdk_version="${OBSERVE_IOS_SDK_VERSION_OVERRIDE:-$("${xcrun_bin}" --sdk iphoneos --show-sdk-version 2>/dev/null | tr -d '[:space:]' || printf 'unknown')}"
fi

if ! parse_version_parts "${detected_xcode_version}" >/dev/null; then
    printf 'error: could not parse detected Xcode version %q (expected MAJOR.MINOR or MAJOR.MINOR.PATCH)\n' \
        "${detected_xcode_version}" >&2
    print_available_sdks
    exit 1
fi

xcode_ok=1
if ! version_gte "${detected_xcode_version}" "${min_xcode_version}"; then
    xcode_ok=0
fi

macos_sdk_ok=1
if ! parse_version_parts "${macos_sdk_version}" >/dev/null 2>&1 || ! version_gte "${macos_sdk_version}" "${min_macos_sdk_version}"; then
    macos_sdk_ok=0
fi

if (( xcode_ok == 0 || macos_sdk_ok == 0 )); then
    if (( xcode_ok == 0 )); then
        printf 'error: selected Xcode %s is older than the required minimum Xcode %s.\n' \
            "${detected_xcode_version}" "${min_xcode_version}" >&2
    fi
    if (( macos_sdk_ok == 0 )); then
        printf 'error: selected macOS SDK %s does not satisfy the required minimum macOS SDK %s.\n' \
            "${macos_sdk_version}" "${min_macos_sdk_version}" >&2
    fi
    cat >&2 <<EOF
  Active DEVELOPER_DIR: ${developer_dir}
  Detected SDKs: macOS ${macos_sdk_version}, iOS ${ios_sdk_version}
  Required floor: Xcode ${min_xcode_version}+, macOS SDK ${min_macos_sdk_version}+ (matching app/App/project.yml and hosted xcode-27)
EOF
    print_available_sdks
    cat >&2 <<EOF
  Switch to an eligible Xcode before building:
    sudo xcode-select -s /Applications/Xcode.app/Contents/Developer
  Or override for a single command with:
    DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer task app:build
EOF
    exit 1
fi
