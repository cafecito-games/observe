#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Selects the highest-matching installed Xcode toolchain satisfying the
# declared macOS or iOS SDK floor, failing closed with a full inventory of
# discovered Xcode bundles and their available SDKs when none meets the floor.
#
# Compatible with both Linux bash and macOS bash 3.2+.
#
# Usage:
#   .github/scripts/select-xcode.sh \
#       --sdk <macosx|iphoneos> \
#       [--min-sdk <version>] \
#       [--applications-dir <dir>] \
#       [--apply] \
#       [--github-env <path>]
#
# Test/override hooks:
#   OBSERVE_XCODE_APPLICATIONS_DIR  Override /Applications search directory
#   OBSERVE_XCRUN_BIN               Override xcrun executable
#   OBSERVE_XCODEBUILD_BIN          Override xcodebuild executable
#   OBSERVE_XCODE_SELECT_BIN        Override xcode-select executable
#   OBSERVE_NO_SUDO                 Set to 1 to skip sudo with --apply

set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
helpers_path="${repo_root}/app/fastlane/release_helpers.rb"

sdk=""
min_sdk=""
applications_dir="${OBSERVE_XCODE_APPLICATIONS_DIR:-/Applications}"
apply_selection=0
github_env_file=""

xcrun_bin="${OBSERVE_XCRUN_BIN:-xcrun}"
xcodebuild_bin="${OBSERVE_XCODEBUILD_BIN:-xcodebuild}"
xcode_select_bin="${OBSERVE_XCODE_SELECT_BIN:-xcode-select}"

usage() {
    cat >&2 <<'EOF'
Usage: select-xcode.sh --sdk <macosx|iphoneos> [--min-sdk <version>] [--applications-dir <dir>] [--apply] [--github-env <path>]
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --sdk)
            sdk="${2:-}"
            shift 2
            ;;
        --min-sdk)
            min_sdk="${2:-}"
            shift 2
            ;;
        --applications-dir)
            applications_dir="${2:-}"
            shift 2
            ;;
        --apply)
            apply_selection=1
            shift
            ;;
        --github-env)
            github_env_file="${2:-}"
            shift 2
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            printf 'ERROR: select-xcode.sh: unknown option: %s\n' "$1" >&2
            usage
            exit 2
            ;;
    esac
done

case "${sdk}" in
    macosx|iphoneos)
        ;;
    "")
        echo "ERROR: select-xcode.sh: --sdk is required (expected macosx or iphoneos)" >&2
        usage
        exit 2
        ;;
    *)
        printf 'ERROR: select-xcode.sh: unsupported --sdk %q (expected macosx or iphoneos)\n' "${sdk}" >&2
        usage
        exit 2
        ;;
esac

parse_version_parts() {
    local raw="$1"
    if [[ ! "${raw}" =~ ^([0-9]+)\.([0-9]+)(\.([0-9]+))?$ ]]; then
        return 1
    fi
    printf '%s %s %s\n' "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[4]:-0}"
}

compare_versions() {
    local lhs_major lhs_minor lhs_patch
    local rhs_major rhs_minor rhs_patch
    read -r lhs_major lhs_minor lhs_patch < <(parse_version_parts "$1")
    read -r rhs_major rhs_minor rhs_patch < <(parse_version_parts "$2")

    if (( 10#${lhs_major} > 10#${rhs_major} )); then
        echo 1
        return
    elif (( 10#${lhs_major} < 10#${rhs_major} )); then
        echo -1
        return
    fi
    if (( 10#${lhs_minor} > 10#${rhs_minor} )); then
        echo 1
        return
    elif (( 10#${lhs_minor} < 10#${rhs_minor} )); then
        echo -1
        return
    fi
    if (( 10#${lhs_patch} > 10#${rhs_patch} )); then
        echo 1
        return
    elif (( 10#${lhs_patch} < 10#${rhs_patch} )); then
        echo -1
        return
    fi
    echo 0
}

version_gte() {
    local cmp
    cmp="$(compare_versions "$1" "$2")"
    (( cmp >= 0 ))
}

resolve_default_floor() {
    local target_sdk="$1"
    if [[ ! -f "${helpers_path}" ]]; then
        printf 'ERROR: cannot resolve default SDK floor: %s not found\n' "${helpers_path}" >&2
        exit 1
    fi

    if command -v ruby >/dev/null 2>&1; then
        ruby -r "${helpers_path}" -e 'print ObserveFastlane.min_sdk_version(ARGV[0])' "${target_sdk}"
        return
    fi

    local constant_name="MIN_MACOS_SDK_VERSION"
    if [[ "${target_sdk}" == "iphoneos" ]]; then
        constant_name="MIN_IOS_SDK_VERSION"
    fi

    local parsed
    parsed="$(awk -v const_name="${constant_name}" '
        $0 ~ const_name"[[:space:]]*=[[:space:]]*Gem::Version\\.new\\(\"[^\"]+\"\\)" {
            line = $0
            sub(/^.*Gem::Version\.new\("/, "", line)
            sub(/".*$/, "", line)
            print line
            exit
        }
    ' "${helpers_path}")"

    if [[ -z "${parsed}" ]]; then
        printf 'ERROR: failed to parse %s from %s\n' "${constant_name}" "${helpers_path}" >&2
        exit 1
    fi
    printf '%s' "${parsed}"
}

if [[ -z "${min_sdk}" ]]; then
    min_sdk="$(resolve_default_floor "${sdk}")"
fi

if ! parse_version_parts "${min_sdk}" >/dev/null; then
    printf 'ERROR: invalid --min-sdk version %q (expected MAJOR.MINOR or MAJOR.MINOR.PATCH)\n' "${min_sdk}" >&2
    exit 2
fi

query_xcode_version() {
    local developer_dir="$1"
    local output first_line
    output="$(DEVELOPER_DIR="${developer_dir}" "${xcodebuild_bin}" -version 2>/dev/null || true)"
    first_line="${output%%$'\n'*}"
    if [[ "${first_line}" =~ ^Xcode[[:space:]]+([0-9]+\.[0-9]+(\.[0-9]+)?)$ ]]; then
        printf '%s' "${BASH_REMATCH[1]}"
    else
        printf 'unknown'
    fi
}

query_sdk_version() {
    local developer_dir="$1"
    local query_sdk="$2"
    local raw
    raw="$(DEVELOPER_DIR="${developer_dir}" "${xcrun_bin}" --sdk "${query_sdk}" --show-sdk-version 2>/dev/null | tr -d '[:space:]' || true)"
    if [[ -n "${raw}" ]]; then
        printf '%s' "${raw}"
    else
        printf 'unavailable'
    fi
}

candidate_is_better() {
    local cand_sdk="$1"
    local cand_xcode="$2"
    local cand_is_symlink="$3"
    local cand_path="$4"

    if [[ -z "${best_developer_dir}" ]]; then
        return 0
    fi

    local sdk_cmp
    sdk_cmp="$(compare_versions "${cand_sdk}" "${best_sdk_version}")"
    if (( sdk_cmp > 0 )); then
        return 0
    elif (( sdk_cmp < 0 )); then
        return 1
    fi

    local cand_xcode_norm="${cand_xcode}"
    local best_xcode_norm="${best_xcode_version}"
    if ! parse_version_parts "${cand_xcode_norm}" >/dev/null 2>&1; then
        cand_xcode_norm="0.0.0"
    fi
    if ! parse_version_parts "${best_xcode_norm}" >/dev/null 2>&1; then
        best_xcode_norm="0.0.0"
    fi

    local xcode_cmp
    xcode_cmp="$(compare_versions "${cand_xcode_norm}" "${best_xcode_norm}")"
    if (( xcode_cmp > 0 )); then
        return 0
    elif (( xcode_cmp < 0 )); then
        return 1
    fi

    # Prefer a concrete versioned bundle over an unversioned symlink when SDK
    # and Xcode versions are identical.
    if (( cand_is_symlink == 0 && best_is_symlink == 1 )); then
        return 0
    elif (( cand_is_symlink == 1 && best_is_symlink == 0 )); then
        return 1
    fi

    [[ "${cand_path}" > "${best_developer_dir}" ]]
}

app_bundles=()
if [[ -d "${applications_dir}" ]]; then
    while IFS= read -r app_path; do
        [[ -n "${app_path}" ]] || continue
        app_bundles+=("${app_path}")
    done < <(find "${applications_dir}" -maxdepth 1 -name 'Xcode*.app' 2>/dev/null | LC_ALL=C sort)
fi

inventory_lines=()
best_developer_dir=""
best_sdk_version=""
best_xcode_version=""
best_is_symlink=1

if (( ${#app_bundles[@]} > 0 )); then
    for app_path in "${app_bundles[@]}"; do
        developer_dir="${app_path}/Contents/Developer"
        is_symlink=0
        if [[ -L "${app_path}" ]]; then
            is_symlink=1
        fi

        if [[ ! -d "${developer_dir}" ]]; then
            inventory_lines+=("${app_path} (missing Contents/Developer; macosx=unavailable, iphoneos=unavailable)")
            continue
        fi

        detected_xcode="$(query_xcode_version "${developer_dir}")"
        detected_macosx="$(query_sdk_version "${developer_dir}" "macosx")"
        detected_iphoneos="$(query_sdk_version "${developer_dir}" "iphoneos")"

        inventory_lines+=("${developer_dir} (Xcode ${detected_xcode}; macosx=${detected_macosx}, iphoneos=${detected_iphoneos})")

        target_sdk_version="${detected_macosx}"
        if [[ "${sdk}" == "iphoneos" ]]; then
            target_sdk_version="${detected_iphoneos}"
        fi

        if parse_version_parts "${target_sdk_version}" >/dev/null 2>&1; then
            if version_gte "${target_sdk_version}" "${min_sdk}"; then
                if candidate_is_better "${target_sdk_version}" "${detected_xcode}" "${is_symlink}" "${developer_dir}"; then
                    best_developer_dir="${developer_dir}"
                    best_sdk_version="${target_sdk_version}"
                    best_xcode_version="${detected_xcode}"
                    best_is_symlink="${is_symlink}"
                fi
            fi
        fi
    done
fi

if [[ -z "${best_developer_dir}" ]]; then
    {
        printf 'ERROR: No installed Xcode under %s satisfies %s SDK >= %s.\n' \
            "${applications_dir}" "${sdk}" "${min_sdk}"
        printf 'Required floor: %s SDK >= %s\n' "${sdk}" "${min_sdk}"
        printf 'Discovered Xcode bundles and available SDKs:\n'
        if (( ${#inventory_lines[@]} == 0 )); then
            printf '  (none found)\n'
        else
            for line in "${inventory_lines[@]}"; do
                printf '  - %s\n' "${line}"
            done
        fi
    } >&2

    if [[ "${GITHUB_ACTIONS:-}" == "true" ]]; then
        summary="(none found)"
        if (( ${#inventory_lines[@]} > 0 )); then
            summary="$(printf '%s; ' "${inventory_lines[@]}")"
            summary="${summary%; }"
        fi
        printf '::error title=Xcode SDK floor not met::No installed Xcode under %s satisfies %s SDK >= %s. Available: %s\n' \
            "${applications_dir}" "${sdk}" "${min_sdk}" "${summary}" >&2
    fi
    exit 1
fi

printf 'Selected %s (Xcode %s; %s SDK %s, required >= %s)\n' \
    "${best_developer_dir}" "${best_xcode_version}" "${sdk}" "${best_sdk_version}" "${min_sdk}" >&2

if (( apply_selection == 1 )); then
    if [[ "${OBSERVE_NO_SUDO:-0}" == "1" || "${EUID}" -eq 0 ]]; then
        "${xcode_select_bin}" -s "${best_developer_dir}"
    else
        sudo "${xcode_select_bin}" -s "${best_developer_dir}"
    fi
    DEVELOPER_DIR="${best_developer_dir}" "${xcodebuild_bin}" -version >&2
fi

if [[ -n "${github_env_file}" ]]; then
    printf 'DEVELOPER_DIR=%s\n' "${best_developer_dir}" >> "${github_env_file}"
fi

printf '%s\n' "${best_developer_dir}"
