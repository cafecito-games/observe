#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Verifies a built ObserveMacApp.app bundle or .zip archive:
#   1. Unpacks .zip archives cleanly via ditto into an isolated temporary dir.
#   2. Validates bundle identifiers and embedded ObserveWidgets.appex layout.
#   3. Runs strict deep codesign verification on both ObserveWidgets.appex and
#      ObserveMacApp.app.
#   4. Confirms Hardened Runtime and required App Sandbox / App Group /
#      Keychain entitlements on both targets (plus Developer ID Application
#      authority and secure timestamp when required).
#   5. Runs xcrun stapler validate and spctl --assess --type execute -vv when
#      --require-notarized is enabled (default).
#   6. Optionally executes a bounded clean-machine launch smoke test
#      (--smoke-launch) in an isolated HOME environment.
#
# Usage:
#   app/scripts/verify-mac-artifact.sh \
#       [--artifact <path-to-.app-or-.zip>] \
#       [--require-notarized | --allow-unnotarized] \
#       [--require-developer-id] \
#       [--smoke-launch] \
#       [--smoke-timeout <seconds>]

set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
app_root="$(cd "${script_dir}/.." && pwd)"

artifact_path=""
require_notarized=1
require_developer_id=0
smoke_launch=0
smoke_timeout=5

expected_app_bundle_id="games.cafecito.platform.observe.mac"
expected_widgets_bundle_id="games.cafecito.platform.observe.mac.widgets"
expected_app_group="group.games.cafecito.platform.observe"

usage() {
    cat >&2 <<'EOF'
Usage: verify-mac-artifact.sh [--artifact <path-to-.app-or-.zip>] [--require-notarized | --allow-unnotarized] [--require-developer-id] [--smoke-launch] [--smoke-timeout <seconds>]
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --artifact)
            artifact_path="${2:-}"
            shift 2
            ;;
        --require-notarized)
            require_notarized=1
            shift
            ;;
        --allow-unnotarized)
            require_notarized=0
            shift
            ;;
        --require-developer-id)
            require_developer_id=1
            shift
            ;;
        --smoke-launch)
            smoke_launch=1
            shift
            ;;
        --smoke-timeout)
            smoke_timeout="${2:-}"
            shift 2
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            printf 'ERROR: verify-mac-artifact.sh: unknown option: %s\n' "$1" >&2
            usage
            exit 2
            ;;
    esac
done

if [[ ! "${smoke_timeout}" =~ ^[1-9][0-9]*$ ]]; then
    printf 'ERROR: invalid --smoke-timeout %q (expected positive integer seconds)\n' "${smoke_timeout}" >&2
    exit 2
fi

if [[ -z "${artifact_path}" ]]; then
    if [[ -f "${app_root}/.build/fastlane/ObserveMacApp.zip" ]]; then
        artifact_path="${app_root}/.build/fastlane/ObserveMacApp.zip"
    elif [[ -d "${app_root}/.build/fastlane/ObserveMacApp.app" ]]; then
        artifact_path="${app_root}/.build/fastlane/ObserveMacApp.app"
    else
        printf 'ERROR: no --artifact provided and neither %s nor %s exists\n' \
            "${app_root}/.build/fastlane/ObserveMacApp.zip" \
            "${app_root}/.build/fastlane/ObserveMacApp.app" >&2
        exit 1
    fi
fi

if [[ ! -e "${artifact_path}" ]]; then
    printf 'ERROR: artifact not found: %s\n' "${artifact_path}" >&2
    exit 1
fi

work_dir="$(mktemp -d "${TMPDIR:-/tmp}/observe-mac-verify.XXXXXX")"
smoke_pid=""

# shellcheck disable=SC2329
cleanup() {
    if [[ -n "${smoke_pid}" ]] && kill -0 "${smoke_pid}" 2>/dev/null; then
        kill -TERM "${smoke_pid}" 2>/dev/null || true
        sleep 1
        kill -KILL "${smoke_pid}" 2>/dev/null || true
    fi
    rm -rf "${work_dir}"
}
trap cleanup EXIT

app_path=""
if [[ -d "${artifact_path}" ]]; then
    app_path="${artifact_path}"
else
    unpacked_dir="${work_dir}/unpacked"
    mkdir -p "${unpacked_dir}"
    echo "Unpacking ${artifact_path} into ${unpacked_dir}..."
    ditto -x -k "${artifact_path}" "${unpacked_dir}"
    if [[ -d "${unpacked_dir}/ObserveMacApp.app" ]]; then
        app_path="${unpacked_dir}/ObserveMacApp.app"
    else
        app_path="$(find "${unpacked_dir}" -maxdepth 2 -type d -name '*.app' | LC_ALL=C sort | head -n 1 || true)"
    fi
    if [[ -z "${app_path}" || ! -d "${app_path}" ]]; then
        printf 'ERROR: unpacked archive %s did not contain a .app bundle\n' "${artifact_path}" >&2
        exit 1
    fi
fi

app_executable="${app_path}/Contents/MacOS/ObserveMacApp"
widgets_appex="${app_path}/Contents/PlugIns/ObserveWidgets.appex"

if [[ ! -x "${app_executable}" ]]; then
    printf 'ERROR: expected executable not found or not executable: %s\n' "${app_executable}" >&2
    exit 1
fi

if [[ ! -d "${widgets_appex}" ]]; then
    printf 'ERROR: embedded ObserveWidgets.appex not found at: %s\n' "${widgets_appex}" >&2
    exit 1
fi

app_bundle_id="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "${app_path}/Contents/Info.plist" 2>/dev/null || true)"
widgets_bundle_id="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "${widgets_appex}/Contents/Info.plist" 2>/dev/null || true)"

if [[ "${app_bundle_id}" != "${expected_app_bundle_id}" ]]; then
    printf 'ERROR: unexpected ObserveMacApp CFBundleIdentifier: got %q, expected %q\n' \
        "${app_bundle_id}" "${expected_app_bundle_id}" >&2
    exit 1
fi

if [[ "${widgets_bundle_id}" != "${expected_widgets_bundle_id}" ]]; then
    printf 'ERROR: unexpected ObserveWidgets CFBundleIdentifier: got %q, expected %q\n' \
        "${widgets_bundle_id}" "${expected_widgets_bundle_id}" >&2
    exit 1
fi

echo "PASS: Bundle layout and identifiers (${app_bundle_id}, ${widgets_bundle_id})"

echo "Verifying strict deep code signatures..."
codesign --verify --deep --strict --verbose=2 "${widgets_appex}"
codesign --verify --deep --strict --verbose=2 "${app_path}"
echo "PASS: Strict deep codesign verification succeeded for ObserveWidgets.appex and ObserveMacApp.app"

inspect_signature_and_entitlements() {
    local target_path="$1"
    local label="$2"
    local is_main_app="$3"

    local sign_info
    sign_info="$(codesign --display --verbose=4 "${target_path}" 2>&1)"

    if ! printf '%s\n' "${sign_info}" | grep -Eq 'flags=[^[:space:]]*\([^)]*runtime[^)]*\)'; then
        printf 'ERROR: %s is missing Hardened Runtime (flags=...runtime):\n%s\n' "${label}" "${sign_info}" >&2
        exit 1
    fi

    if (( require_notarized == 1 || require_developer_id == 1 )); then
        if ! printf '%s\n' "${sign_info}" | grep -Fq 'Authority=Developer ID Application:'; then
            printf 'ERROR: %s is not signed with a Developer ID Application authority:\n%s\n' "${label}" "${sign_info}" >&2
            exit 1
        fi
        if ! printf '%s\n' "${sign_info}" | grep -Eq '^(Signed Time|Timestamp)='; then
            printf 'ERROR: %s is missing a secure signing timestamp:\n%s\n' "${label}" "${sign_info}" >&2
            exit 1
        fi
    fi

    local entitlements
    entitlements="$(codesign --display --entitlements - --xml "${target_path}" 2>/dev/null || true)"
    if [[ -z "${entitlements}" ]]; then
        printf 'ERROR: %s has no embedded entitlements\n' "${label}" >&2
        exit 1
    fi

    if ! printf '%s\n' "${entitlements}" | grep -Fq '<key>com.apple.security.app-sandbox</key>'; then
        printf 'ERROR: %s entitlements missing com.apple.security.app-sandbox\n' "${label}" >&2
        exit 1
    fi

    if ! printf '%s\n' "${entitlements}" | grep -Fq "${expected_app_group}"; then
        printf 'ERROR: %s entitlements missing App Group %s\n' "${label}" "${expected_app_group}" >&2
        exit 1
    fi

    if (( is_main_app == 1 )); then
        if ! printf '%s\n' "${entitlements}" | grep -Fq '<key>com.apple.security.network.client</key>'; then
            printf 'ERROR: %s entitlements missing com.apple.security.network.client\n' "${label}" >&2
            exit 1
        fi
        if ! printf '%s\n' "${entitlements}" | grep -Fq "${expected_app_bundle_id}"; then
            printf 'ERROR: %s entitlements missing Keychain access group for %s\n' "${label}" "${expected_app_bundle_id}" >&2
            exit 1
        fi
    fi

    echo "PASS: Hardened Runtime and entitlements verified for ${label}"
}

inspect_signature_and_entitlements "${widgets_appex}" "ObserveWidgets.appex" 0
inspect_signature_and_entitlements "${app_path}" "ObserveMacApp.app" 1

if (( require_notarized == 1 )); then
    echo "Validating stapled notarization ticket..."
    xcrun stapler validate -v "${app_path}"
    echo "PASS: xcrun stapler validate succeeded"

    echo "Assessing Gatekeeper execution policy (spctl)..."
    spctl_output="$(spctl --assess --type execute -vv "${app_path}" 2>&1)"
    printf '%s\n' "${spctl_output}"
    if ! printf '%s\n' "${spctl_output}" | grep -Fq 'accepted'; then
        printf 'ERROR: Gatekeeper spctl assessment did not report accepted for %s\n' "${app_path}" >&2
        exit 1
    fi
    echo "PASS: Gatekeeper spctl --assess accepted ${app_path}"
else
    echo "SKIPPED: xcrun stapler validate and spctl --assess (--allow-unnotarized)"
fi

if (( smoke_launch == 1 )); then
    clean_home="${work_dir}/clean-home"
    clean_tmp="${work_dir}/clean-tmp"
    launch_log="${work_dir}/smoke-launch.log"
    mkdir -p "${clean_home}/Library/Application Support" "${clean_home}/Library/Preferences" "${clean_home}/.config" "${clean_tmp}"

    echo "Running clean-machine launch smoke test (${smoke_timeout}s) with isolated HOME..."
    HOME="${clean_home}" \
    TMPDIR="${clean_tmp}" \
    XDG_CONFIG_HOME="${clean_home}/.config" \
    "${app_executable}" >"${launch_log}" 2>&1 &
    smoke_pid="$!"

    elapsed=0
    while (( elapsed < smoke_timeout )); do
        sleep 1
        elapsed=$((elapsed + 1))
        if ! kill -0 "${smoke_pid}" 2>/dev/null; then
            set +e
            wait "${smoke_pid}"
            exit_status="$?"
            set -e
            smoke_pid=""
            printf 'ERROR: ObserveMacApp exited unexpectedly after %ds (exit=%d)\n' "${elapsed}" "${exit_status}" >&2
            if [[ -s "${launch_log}" ]]; then
                printf '--- launch output ---\n' >&2
                cat "${launch_log}" >&2
                printf '\n--- end launch output ---\n' >&2
            fi
            exit 1
        fi
    done

    kill -TERM "${smoke_pid}" 2>/dev/null || true
    shutdown_waited=0
    while kill -0 "${smoke_pid}" 2>/dev/null && (( shutdown_waited < 5 )); do
        sleep 1
        shutdown_waited=$((shutdown_waited + 1))
    done
    if kill -0 "${smoke_pid}" 2>/dev/null; then
        kill -KILL "${smoke_pid}" 2>/dev/null || true
    fi
    set +e
    wait "${smoke_pid}" 2>/dev/null
    set -e
    smoke_pid=""

    echo "PASS: Clean-machine launch smoke test ran cleanly for ${smoke_timeout}s and terminated"
fi

echo "SUCCESS: Verified macOS artifact ${artifact_path}"
