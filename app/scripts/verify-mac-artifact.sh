#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Verifies a built Observe.app bundle, .zip archive, or .dmg disk image:
#   1. For .dmg images: validates codesign, stapled ticket, and Gatekeeper
#      open assessment (when required), mounts read-only, verifies the
#      Applications -> /Applications symlink, and copies Observe.app cleanly
#      into an isolated staging directory.
#   2. For .zip archives: unpacks cleanly via ditto into an isolated temp dir.
#   3. Validates bundle name (Observe.app), executable (Observe), bundle
#      identifiers, and embedded ObserveWidgets.appex layout.
#   4. Runs strict deep codesign verification on both ObserveWidgets.appex and
#      Observe.app.
#   5. Confirms Hardened Runtime and required App Sandbox / App Group /
#      Keychain entitlements on both targets (plus Developer ID Application
#      authority and secure timestamp when required).
#   6. Validates the embedded Sparkle updater: framework and helper layout,
#      per-component signatures (never --deep signed, so each is checked on
#      its own), the SUFeedURL / SUPublicEDKey / installer-launcher Info.plist
#      keys, the sandbox mach-lookup entitlement, and that CFBundleVersion
#      equals CFBundleShortVersionString in both the app and the widgets.
#   7. Runs xcrun stapler validate and spctl --assess --type execute -vv when
#      --require-notarized is enabled (default).
#   8. Optionally executes a bounded clean-machine launch smoke test
#      (--smoke-launch) in an isolated HOME environment.
#
# Usage:
#   app/scripts/verify-mac-artifact.sh \
#       [--artifact <path-to-.dmg-.zip-or-.app>] \
#       [--require-notarized | --allow-unnotarized] \
#       [--require-developer-id] \
#       [--expected-feed-url <https-url>] \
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

expected_app_name="Observe"
expected_app_bundle_name="${expected_app_name}.app"
expected_app_bundle_id="games.cafecito.platform.observe.mac"
expected_widgets_bundle_id="games.cafecito.platform.observe.mac.widgets"
expected_app_group="group.games.cafecito.platform.observe"
expected_feed_url="https://github.com/cafecito-games/observe/releases/latest/download/appcast.xml"

usage() {
    cat >&2 <<'EOF'
Usage: verify-mac-artifact.sh [--artifact <path-to-.dmg-.zip-or-.app>] [--require-notarized | --allow-unnotarized] [--require-developer-id] [--expected-feed-url <https-url>] [--smoke-launch] [--smoke-timeout <seconds>]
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
        --expected-feed-url)
            expected_feed_url="${2:-}"
            shift 2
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

if [[ "${expected_feed_url}" != https://* ]]; then
    printf 'ERROR: invalid --expected-feed-url %q (expected an https URL)\n' "${expected_feed_url}" >&2
    exit 2
fi

if [[ -z "${artifact_path}" ]]; then
    if [[ -f "${app_root}/.build/fastlane/${expected_app_name}.dmg" ]]; then
        artifact_path="${app_root}/.build/fastlane/${expected_app_name}.dmg"
    elif [[ -f "${app_root}/.build/fastlane/${expected_app_name}.zip" ]]; then
        artifact_path="${app_root}/.build/fastlane/${expected_app_name}.zip"
    elif [[ -d "${app_root}/.build/fastlane/${expected_app_bundle_name}" ]]; then
        artifact_path="${app_root}/.build/fastlane/${expected_app_bundle_name}"
    else
        printf 'ERROR: no --artifact provided and none of %s, %s, or %s exist\n' \
            "${app_root}/.build/fastlane/${expected_app_name}.dmg" \
            "${app_root}/.build/fastlane/${expected_app_name}.zip" \
            "${app_root}/.build/fastlane/${expected_app_bundle_name}" >&2
        exit 1
    fi
fi

if [[ ! -e "${artifact_path}" ]]; then
    printf 'ERROR: artifact not found: %s\n' "${artifact_path}" >&2
    exit 1
fi

tmp_root="${TMPDIR:-/tmp}"
tmp_root="${tmp_root%/}"
work_dir="$(cd "$(mktemp -d "${tmp_root}/observe-mac-verify.XXXXXX")" && pwd -P)"
dmg_mount=""
dmg_mounted=0
smoke_pid=""

detach_dmg() {
    if (( dmg_mounted == 1 )) && [[ -n "${dmg_mount}" ]]; then
        hdiutil detach "${dmg_mount}" >/dev/null 2>&1 || diskutil eject force "${dmg_mount}" >/dev/null 2>&1 || true
        dmg_mounted=0
    fi
}

# shellcheck disable=SC2329
cleanup() {
    if [[ -n "${smoke_pid}" ]] && kill -0 "${smoke_pid}" 2>/dev/null; then
        kill -TERM "${smoke_pid}" 2>/dev/null || true
        sleep 1
        kill -KILL "${smoke_pid}" 2>/dev/null || true
    fi
    detach_dmg
    rm -rf "${work_dir}"
}
trap cleanup EXIT

app_path=""
if [[ -d "${artifact_path}" ]]; then
    app_path="${artifact_path}"
elif [[ "${artifact_path}" == *.dmg ]]; then
    if (( require_notarized == 1 || require_developer_id == 1 )); then
        echo "Verifying DMG signature on ${artifact_path}..."
        codesign --verify --verbose=2 "${artifact_path}"
        dmg_sign_info="$(codesign --display --verbose=4 "${artifact_path}" 2>&1)"
        if ! printf '%s\n' "${dmg_sign_info}" | grep -Fq 'Authority=Developer ID Application:'; then
            printf 'ERROR: %s is not signed with a Developer ID Application authority:\n%s\n' \
                "${artifact_path}" "${dmg_sign_info}" >&2
            exit 1
        fi
        if ! printf '%s\n' "${dmg_sign_info}" | grep -Eq '^(Signed Time|Timestamp)='; then
            printf 'ERROR: %s is missing a secure signing timestamp:\n%s\n' \
                "${artifact_path}" "${dmg_sign_info}" >&2
            exit 1
        fi
        echo "PASS: DMG Developer ID signature and timestamp verified"
    fi

    if (( require_notarized == 1 )); then
        echo "Validating stapled notarization ticket on DMG..."
        xcrun stapler validate -v "${artifact_path}"
        echo "PASS: DMG xcrun stapler validate succeeded"

        echo "Assessing Gatekeeper open policy on DMG (spctl)..."
        dmg_spctl_output="$(spctl --assess --type open --context context:primary-signature -vv "${artifact_path}" 2>&1)"
        printf '%s\n' "${dmg_spctl_output}"
        if ! printf '%s\n' "${dmg_spctl_output}" | grep -Fq 'accepted'; then
            printf 'ERROR: Gatekeeper spctl assessment did not report accepted for DMG %s\n' "${artifact_path}" >&2
            exit 1
        fi
        echo "PASS: Gatekeeper spctl --assess accepted DMG ${artifact_path}"
    fi

    dmg_mount="${work_dir}/dmg-mount"
    mkdir -p "${dmg_mount}"
    echo "Mounting ${artifact_path} read-only at ${dmg_mount}..."
    hdiutil attach -nobrowse -readonly -noverify -noautoopen -mountpoint "${dmg_mount}" "${artifact_path}" >/dev/null
    dmg_mounted=1

    applications_link="${dmg_mount}/Applications"
    if [[ ! -L "${applications_link}" ]]; then
        printf 'ERROR: DMG %s is missing the Applications symlink at %s\n' "${artifact_path}" "${applications_link}" >&2
        exit 1
    fi
    applications_target="$(readlink "${applications_link}")"
    if [[ "${applications_target}" != "/Applications" ]]; then
        printf 'ERROR: DMG Applications symlink points to %q, expected %q\n' "${applications_target}" "/Applications" >&2
        exit 1
    fi
    echo "PASS: DMG contains Applications -> /Applications symlink"

    mounted_app="${dmg_mount}/${expected_app_bundle_name}"
    if [[ ! -d "${mounted_app}" ]]; then
        printf 'ERROR: DMG %s did not contain %s at volume root\n' "${artifact_path}" "${expected_app_bundle_name}" >&2
        exit 1
    fi

    # Stage a copy outside the read-only DMG just like dragging to /Applications
    # and detach immediately so subsequent checks and cleanup never race with the volume.
    staged_dir="${work_dir}/staged"
    mkdir -p "${staged_dir}"
    ditto "${mounted_app}" "${staged_dir}/${expected_app_bundle_name}"
    detach_dmg
    app_path="${staged_dir}/${expected_app_bundle_name}"
else
    unpacked_dir="${work_dir}/unpacked"
    mkdir -p "${unpacked_dir}"
    echo "Unpacking ${artifact_path} into ${unpacked_dir}..."
    ditto -x -k "${artifact_path}" "${unpacked_dir}"
    if [[ -d "${unpacked_dir}/${expected_app_bundle_name}" ]]; then
        app_path="${unpacked_dir}/${expected_app_bundle_name}"
    else
        app_path="$(find "${unpacked_dir}" -maxdepth 2 -type d -name '*.app' | LC_ALL=C sort | head -n 1 || true)"
    fi
    if [[ -z "${app_path}" || ! -d "${app_path}" ]]; then
        printf 'ERROR: unpacked archive %s did not contain a .app bundle\n' "${artifact_path}" >&2
        exit 1
    fi
fi

actual_bundle_name="$(basename "${app_path}")"
if [[ "${actual_bundle_name}" != "${expected_app_bundle_name}" ]]; then
    printf 'ERROR: unexpected macOS app bundle name: got %q, expected %q\n' \
        "${actual_bundle_name}" "${expected_app_bundle_name}" >&2
    exit 1
fi

app_executable_name="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleExecutable' "${app_path}/Contents/Info.plist" 2>/dev/null || true)"
app_bundle_name="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleName' "${app_path}/Contents/Info.plist" 2>/dev/null || true)"
app_display_name="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleDisplayName' "${app_path}/Contents/Info.plist" 2>/dev/null || true)"

if [[ "${app_executable_name}" != "${expected_app_name}" ]]; then
    printf 'ERROR: unexpected CFBundleExecutable: got %q, expected %q\n' \
        "${app_executable_name}" "${expected_app_name}" >&2
    exit 1
fi

if [[ "${app_bundle_name}" != "${expected_app_name}" ]]; then
    printf 'ERROR: unexpected CFBundleName: got %q, expected %q\n' \
        "${app_bundle_name}" "${expected_app_name}" >&2
    exit 1
fi

if [[ "${app_display_name}" != "${expected_app_name}" ]]; then
    printf 'ERROR: unexpected CFBundleDisplayName: got %q, expected %q\n' \
        "${app_display_name}" "${expected_app_name}" >&2
    exit 1
fi

app_executable="${app_path}/Contents/MacOS/${expected_app_name}"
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
    printf 'ERROR: unexpected Observe CFBundleIdentifier: got %q, expected %q\n' \
        "${app_bundle_id}" "${expected_app_bundle_id}" >&2
    exit 1
fi

if [[ "${widgets_bundle_id}" != "${expected_widgets_bundle_id}" ]]; then
    printf 'ERROR: unexpected ObserveWidgets CFBundleIdentifier: got %q, expected %q\n' \
        "${widgets_bundle_id}" "${expected_widgets_bundle_id}" >&2
    exit 1
fi

echo "PASS: Bundle layout, display name (${app_display_name}), and identifiers (${app_bundle_id}, ${widgets_bundle_id})"

echo "Verifying strict deep code signatures..."
codesign --verify --deep --strict --verbose=2 "${widgets_appex}"
codesign --verify --deep --strict --verbose=2 "${app_path}"
echo "PASS: Strict deep codesign verification succeeded for ObserveWidgets.appex and ${expected_app_bundle_name}"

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
inspect_signature_and_entitlements "${app_path}" "${expected_app_bundle_name}" 1

read_plist_value() {
    /usr/libexec/PlistBuddy -c "Print :$2" "$1" 2>/dev/null || true
}

app_info_plist="${app_path}/Contents/Info.plist"
widgets_info_plist="${widgets_appex}/Contents/Info.plist"

app_short_version="$(read_plist_value "${app_info_plist}" CFBundleShortVersionString)"
app_build_version="$(read_plist_value "${app_info_plist}" CFBundleVersion)"
widgets_short_version="$(read_plist_value "${widgets_info_plist}" CFBundleShortVersionString)"
widgets_build_version="$(read_plist_value "${widgets_info_plist}" CFBundleVersion)"

if [[ ! "${app_short_version}" =~ ^[0-9]+(\.[0-9]+){1,2}$ ]]; then
    printf 'ERROR: unexpected CFBundleShortVersionString %q (expected numeric X.Y or X.Y.Z)\n' "${app_short_version}" >&2
    exit 1
fi

# Sparkle orders updates by CFBundleVersion, so it must track the release version.
if [[ "${app_build_version}" != "${app_short_version}" ]]; then
    printf 'ERROR: %s CFBundleVersion %q differs from CFBundleShortVersionString %q\n' \
        "${expected_app_bundle_name}" "${app_build_version}" "${app_short_version}" >&2
    exit 1
fi

if [[ "${widgets_short_version}" != "${app_short_version}" || "${widgets_build_version}" != "${app_build_version}" ]]; then
    printf 'ERROR: ObserveWidgets.appex version %q (%q) differs from %s version %q (%q)\n' \
        "${widgets_short_version}" "${widgets_build_version}" \
        "${expected_app_bundle_name}" "${app_short_version}" "${app_build_version}" >&2
    exit 1
fi

echo "PASS: CFBundleVersion matches CFBundleShortVersionString (${app_short_version}) in ${expected_app_bundle_name} and ObserveWidgets.appex"

app_feed_url="$(read_plist_value "${app_info_plist}" SUFeedURL)"
app_public_key="$(read_plist_value "${app_info_plist}" SUPublicEDKey)"
app_installer_launcher="$(read_plist_value "${app_info_plist}" SUEnableInstallerLauncherService)"

if [[ "${app_feed_url}" != "${expected_feed_url}" ]]; then
    printf 'ERROR: unexpected SUFeedURL: got %q, expected %q\n' "${app_feed_url}" "${expected_feed_url}" >&2
    exit 1
fi

# An Ed25519 public key is 32 bytes, which is 44 base64 characters with one pad.
if [[ ! "${app_public_key}" =~ ^[A-Za-z0-9+/]{43}=$ ]]; then
    printf 'ERROR: SUPublicEDKey is missing or not a base64 Ed25519 public key: %q\n' "${app_public_key}" >&2
    exit 1
fi

if [[ "${app_installer_launcher}" != "true" ]]; then
    printf 'ERROR: SUEnableInstallerLauncherService must be true for a sandboxed app (got %q)\n' "${app_installer_launcher}" >&2
    exit 1
fi

echo "PASS: Sparkle Info.plist keys (SUFeedURL, SUPublicEDKey, SUEnableInstallerLauncherService)"

app_entitlements="$(codesign --display --entitlements - --xml "${app_path}" 2>/dev/null || true)"
if ! printf '%s\n' "${app_entitlements}" | grep -Fq '<key>com.apple.security.temporary-exception.mach-lookup.global-name</key>'; then
    printf 'ERROR: %s entitlements missing the Sparkle mach-lookup exception\n' "${expected_app_bundle_name}" >&2
    exit 1
fi
for mach_service_suffix in spks spki; do
    if ! printf '%s\n' "${app_entitlements}" | grep -Fq "<string>${expected_app_bundle_id}-${mach_service_suffix}</string>"; then
        printf 'ERROR: %s entitlements missing Sparkle mach service %s-%s\n' \
            "${expected_app_bundle_name}" "${expected_app_bundle_id}" "${mach_service_suffix}" >&2
        exit 1
    fi
done

echo "PASS: Sparkle sandbox mach-lookup entitlement"

sparkle_framework="${app_path}/Contents/Frameworks/Sparkle.framework"
if [[ ! -d "${sparkle_framework}" ]]; then
    printf 'ERROR: embedded Sparkle.framework not found at: %s\n' "${sparkle_framework}" >&2
    exit 1
fi
sparkle_current="${sparkle_framework}/Versions/Current"

inspect_sparkle_component() {
    local target_path="$1"
    local label="$2"

    if [[ ! -e "${target_path}" ]]; then
        printf 'ERROR: Sparkle component %s not found at: %s\n' "${label}" "${target_path}" >&2
        exit 1
    fi

    codesign --verify --strict --verbose=2 "${target_path}"

    if (( require_notarized == 1 || require_developer_id == 1 )); then
        local sign_info
        sign_info="$(codesign --display --verbose=4 "${target_path}" 2>&1)"
        if ! printf '%s\n' "${sign_info}" | grep -Eq 'flags=[^[:space:]]*\([^)]*runtime[^)]*\)'; then
            printf 'ERROR: Sparkle component %s is missing Hardened Runtime:\n%s\n' "${label}" "${sign_info}" >&2
            exit 1
        fi
        if ! printf '%s\n' "${sign_info}" | grep -Fq 'Authority=Developer ID Application:'; then
            printf 'ERROR: Sparkle component %s is not signed with a Developer ID Application authority:\n%s\n' "${label}" "${sign_info}" >&2
            exit 1
        fi
        if ! printf '%s\n' "${sign_info}" | grep -Eq '^(Signed Time|Timestamp)='; then
            printf 'ERROR: Sparkle component %s is missing a secure signing timestamp:\n%s\n' "${label}" "${sign_info}" >&2
            exit 1
        fi
    fi
}

inspect_sparkle_component "${sparkle_current}/XPCServices/Installer.xpc" "Installer.xpc"
inspect_sparkle_component "${sparkle_current}/XPCServices/Downloader.xpc" "Downloader.xpc"
inspect_sparkle_component "${sparkle_current}/Autoupdate" "Autoupdate"
inspect_sparkle_component "${sparkle_current}/Updater.app" "Updater.app"
inspect_sparkle_component "${sparkle_framework}" "Sparkle.framework"

echo "PASS: Sparkle.framework, Installer.xpc, Downloader.xpc, Autoupdate, and Updater.app signatures"

if (( require_notarized == 1 )); then
    echo "Validating stapled notarization ticket on ${expected_app_bundle_name}..."
    xcrun stapler validate -v "${app_path}"
    echo "PASS: xcrun stapler validate succeeded for ${expected_app_bundle_name}"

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
            printf 'ERROR: %s exited unexpectedly after %ds (exit=%d)\n' "${expected_app_name}" "${elapsed}" "${exit_status}" >&2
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
