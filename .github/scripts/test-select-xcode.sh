#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Fixture test suite for .github/scripts/select-xcode.sh and
# app/scripts/check-xcode-version.sh. Runs on both Linux and macOS without
# requiring Xcode, xcrun, or sudo.

set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
select_script="${repo_root}/.github/scripts/select-xcode.sh"
check_script="${repo_root}/app/scripts/check-xcode-version.sh"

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

assert_eq() {
    local label="$1"
    local expected="$2"
    local actual="$3"
    if [[ "${expected}" != "${actual}" ]]; then
        fail "${label}: expected '${expected}', got '${actual}'"
    fi
    pass "${label}"
}

assert_contains() {
    local label="$1"
    local haystack="$2"
    local needle="$3"
    if [[ "${haystack}" != *"${needle}"* ]]; then
        fail "${label}: expected output to contain '${needle}', got:\n${haystack}"
    fi
    pass "${label}"
}

# Create stub binaries that read per-bundle metadata files from DEVELOPER_DIR.
stub_bin="${tmp_root}/bin"
mkdir -p "${stub_bin}"

cat >"${stub_bin}/xcrun" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
sdk=""
show_version=0
while [[ $# -gt 0 ]]; do
    case "$1" in
        --sdk)
            sdk="${2:-}"
            shift 2
            ;;
        --show-sdk-version)
            show_version=1
            shift
            ;;
        *)
            shift
            ;;
    esac
done
if (( show_version == 1 )) && [[ -n "${DEVELOPER_DIR:-}" && -f "${DEVELOPER_DIR}/sdk_${sdk}.txt" ]]; then
    cat "${DEVELOPER_DIR}/sdk_${sdk}.txt"
    exit 0
fi
exit 1
EOF

cat >"${stub_bin}/xcodebuild" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "-version" ]] && [[ -n "${DEVELOPER_DIR:-}" && -f "${DEVELOPER_DIR}/xcode_version.txt" ]]; then
    ver="$(cat "${DEVELOPER_DIR}/xcode_version.txt")"
    printf 'Xcode %s\nBuild version 27TEST\n' "${ver}"
    exit 0
fi
exit 1
EOF

cat >"${stub_bin}/xcode-select" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "-s" ]]; then
    printf '%s\n' "${2:-}" > "${OBSERVE_TEST_XCODE_SELECT_LOG}"
    exit 0
fi
if [[ "${1:-}" == "-p" ]]; then
    printf '%s\n' "${DEVELOPER_DIR:-/Applications/Xcode.app/Contents/Developer}"
    exit 0
fi
exit 1
EOF

chmod +x "${stub_bin}/xcrun" "${stub_bin}/xcodebuild" "${stub_bin}/xcode-select"

create_fake_xcode() {
    local apps_dir="$1"
    local bundle_name="$2"
    local xcode_ver="$3"
    local mac_sdk="$4"
    local ios_sdk="$5"
    local dev_dir="${apps_dir}/${bundle_name}/Contents/Developer"
    mkdir -p "${dev_dir}"
    if [[ -n "${xcode_ver}" ]]; then
        printf '%s\n' "${xcode_ver}" > "${dev_dir}/xcode_version.txt"
    fi
    if [[ -n "${mac_sdk}" ]]; then
        printf '%s\n' "${mac_sdk}" > "${dev_dir}/sdk_macosx.txt"
    fi
    if [[ -n "${ios_sdk}" ]]; then
        printf '%s\n' "${ios_sdk}" > "${dev_dir}/sdk_iphoneos.txt"
    fi
}

export OBSERVE_XCRUN_BIN="${stub_bin}/xcrun"
export OBSERVE_XCODEBUILD_BIN="${stub_bin}/xcodebuild"
export OBSERVE_XCODE_SELECT_BIN="${stub_bin}/xcode-select"
export OBSERVE_NO_SUDO="1"

# 1. Highest-matching selection across multiple bundles (mirroring hosted xcode-27).
apps_multi="${tmp_root}/apps_multi"
mkdir -p "${apps_multi}"
create_fake_xcode "${apps_multi}" "Xcode_26.2.app" "26.2" "26.2" "26.2"
create_fake_xcode "${apps_multi}" "Xcode_27.0.app" "27.0" "27.0" "27.0"
create_fake_xcode "${apps_multi}" "Xcode_27.1.app" "27.1" "27.0" "27.0"
create_fake_xcode "${apps_multi}" "Xcode_27.2.app" "27.2" "27.2" "27.2"
ln -s "${apps_multi}/Xcode_27.1.app" "${apps_multi}/Xcode.app"

selected_mac="$("${select_script}" --sdk macosx --min-sdk 27.0 --applications-dir "${apps_multi}" 2>"${tmp_root}/stderr.txt")"
assert_eq "selects highest macosx SDK bundle (27.2 over 27.0/26.2)" \
    "${apps_multi}/Xcode_27.2.app/Contents/Developer" "${selected_mac}"

selected_default_mac="$("${select_script}" --sdk macosx --applications-dir "${apps_multi}" 2>"${tmp_root}/stderr.txt")"
assert_eq "resolves default macosx floor from release_helpers.rb" \
    "${apps_multi}/Xcode_27.2.app/Contents/Developer" "${selected_default_mac}"

selected_default_ios="$("${select_script}" --sdk iphoneos --applications-dir "${apps_multi}" 2>"${tmp_root}/stderr.txt")"
assert_eq "resolves default iphoneos floor from release_helpers.rb" \
    "${apps_multi}/Xcode_27.2.app/Contents/Developer" "${selected_default_ios}"

# 2. Tie-breaking on equal SDK version picks higher Xcode version and prefers
#    concrete bundle over symlink.
apps_tie="${tmp_root}/apps_tie"
mkdir -p "${apps_tie}"
create_fake_xcode "${apps_tie}" "Xcode_27.0.app" "27.0" "27.0" "27.0"
create_fake_xcode "${apps_tie}" "Xcode_27.1.app" "27.1" "27.0" "27.0"
ln -s "${apps_tie}/Xcode_27.1.app" "${apps_tie}/Xcode.app"

selected_tie="$("${select_script}" --sdk macosx --min-sdk 27.0 --applications-dir "${apps_tie}" 2>"${tmp_root}/stderr.txt")"
assert_eq "breaks equal-SDK ties by higher Xcode version and concrete bundle" \
    "${apps_tie}/Xcode_27.1.app/Contents/Developer" "${selected_tie}"

# 3. --apply and --github-env invoke xcode-select and write DEVELOPER_DIR.
select_log="${tmp_root}/xcode-select.log"
gh_env="${tmp_root}/github.env"
: > "${gh_env}"
selected_apply="$(OBSERVE_TEST_XCODE_SELECT_LOG="${select_log}" "${select_script}" \
    --sdk macosx --min-sdk 27.0 --applications-dir "${apps_multi}" \
    --apply --github-env "${gh_env}" 2>"${tmp_root}/stderr.txt")"
assert_eq "--apply outputs selected DEVELOPER_DIR" \
    "${apps_multi}/Xcode_27.2.app/Contents/Developer" "${selected_apply}"
assert_eq "--apply invokes xcode-select -s with selected DEVELOPER_DIR" \
    "${apps_multi}/Xcode_27.2.app/Contents/Developer" "$(cat "${select_log}")"
assert_eq "--github-env writes DEVELOPER_DIR entry" \
    "DEVELOPER_DIR=${apps_multi}/Xcode_27.2.app/Contents/Developer" "$(cat "${gh_env}")"

# 4. Fail-closed when no installed Xcode meets the declared floor, listing
#    EVERY discovered Xcode bundle with its detected SDKs and required floor.
apps_old="${tmp_root}/apps_old"
mkdir -p "${apps_old}"
create_fake_xcode "${apps_old}" "Xcode_26.0.app" "26.0" "26.0" "26.0"
create_fake_xcode "${apps_old}" "Xcode_26.2.app" "26.2" "26.2" "26.1"
mkdir -p "${apps_old}/Xcode_Broken.app"

if GITHUB_ACTIONS="true" "${select_script}" --sdk macosx --min-sdk 27.0 --applications-dir "${apps_old}" \
    >"${tmp_root}/stdout.txt" 2>"${tmp_root}/stderr.txt"; then
    fail "fail-closed on insufficient SDK: expected non-zero exit"
fi
fail_stderr="$(cat "${tmp_root}/stderr.txt")"
assert_contains "failure reports required floor" "${fail_stderr}" "Required floor: macosx SDK >= 27.0"
assert_contains "failure lists Xcode_26.0 with detected SDKs" "${fail_stderr}" "Xcode_26.0.app/Contents/Developer (Xcode 26.0; macosx=26.0, iphoneos=26.0)"
assert_contains "failure lists Xcode_26.2 with detected SDKs" "${fail_stderr}" "Xcode_26.2.app/Contents/Developer (Xcode 26.2; macosx=26.2, iphoneos=26.1)"
assert_contains "failure lists incomplete bundle" "${fail_stderr}" "Xcode_Broken.app (missing Contents/Developer"
assert_contains "failure emits GitHub Actions annotation when GITHUB_ACTIONS=true" "${fail_stderr}" "::error title=Xcode SDK floor not met::"

# 5. Fail-closed when default floor (27.0) is not satisfied by 26.x bundles.
if "${select_script}" --sdk iphoneos --applications-dir "${apps_old}" \
    >"${tmp_root}/stdout.txt" 2>"${tmp_root}/stderr.txt"; then
    fail "default iphoneos floor should reject 26.x bundles"
fi
assert_contains "default iphoneos floor failure mentions 27.0" "$(cat "${tmp_root}/stderr.txt")" "iphoneos SDK >= 27.0"

# 6. Fail-closed when no Xcode bundles exist or directory is missing.
apps_empty="${tmp_root}/apps_empty"
mkdir -p "${apps_empty}"
if "${select_script}" --sdk macosx --min-sdk 27.0 --applications-dir "${apps_empty}" \
    >"${tmp_root}/stdout.txt" 2>"${tmp_root}/stderr.txt"; then
    fail "empty applications dir should fail closed"
fi
assert_contains "empty directory failure reports (none found)" "$(cat "${tmp_root}/stderr.txt")" "(none found)"

if "${select_script}" --sdk macosx --min-sdk 27.0 --applications-dir "${tmp_root}/missing" \
    >"${tmp_root}/stdout.txt" 2>"${tmp_root}/stderr.txt"; then
    fail "missing applications dir should fail closed"
fi
pass "missing applications directory fails closed"

# 7. Fail-closed on invalid arguments.
if "${select_script}" --sdk watchos --min-sdk 27.0 --applications-dir "${apps_multi}" \
    >"${tmp_root}/stdout.txt" 2>"${tmp_root}/stderr.txt"; then
    fail "unsupported --sdk should fail"
fi
pass "unsupported --sdk rejected"

if "${select_script}" --sdk macosx --min-sdk not-a-version --applications-dir "${apps_multi}" \
    >"${tmp_root}/stdout.txt" 2>"${tmp_root}/stderr.txt"; then
    fail "invalid --min-sdk should fail"
fi
pass "invalid --min-sdk rejected"

# 8. app/scripts/check-xcode-version.sh validates both Xcode 27.0+ and macOS SDK 27.0+
#    and prints available SDKs when failing.
if ! OBSERVE_XCODE_VERSION_OVERRIDE="27.2" \
    OBSERVE_MACOS_SDK_VERSION_OVERRIDE="27.2" \
    OBSERVE_IOS_SDK_VERSION_OVERRIDE="27.2" \
    OBSERVE_DEVELOPER_DIR_OVERRIDE="${apps_multi}/Xcode_27.2.app/Contents/Developer" \
    "${check_script}" 2>"${tmp_root}/stderr.txt"; then
    fail "check-xcode-version.sh should accept Xcode 27.2 with macOS SDK 27.2, got: $(cat "${tmp_root}/stderr.txt")"
fi
pass "check-xcode-version.sh accepts Xcode 27.2 + macOS SDK 27.2"

if OBSERVE_XCODE_VERSION_OVERRIDE="27.0" \
    OBSERVE_MACOS_SDK_VERSION_OVERRIDE="26.4" \
    OBSERVE_IOS_SDK_VERSION_OVERRIDE="27.0" \
    OBSERVE_DEVELOPER_DIR_OVERRIDE="${apps_old}/Xcode_26.2.app/Contents/Developer" \
    OBSERVE_XCODE_APPLICATIONS_DIR="${apps_old}" \
    "${check_script}" 2>"${tmp_root}/stderr.txt"; then
    fail "check-xcode-version.sh should fail when macOS SDK is below 27.0"
fi
check_stderr="$(cat "${tmp_root}/stderr.txt")"
assert_contains "check-xcode-version.sh reports macOS SDK floor violation" "${check_stderr}" "macOS SDK 26.4"
assert_contains "check-xcode-version.sh prints discovered available SDKs on failure" "${check_stderr}" "macosx=26.2, iphoneos=26.1"

if OBSERVE_XCODE_VERSION_OVERRIDE="26.2" \
    OBSERVE_MACOS_SDK_VERSION_OVERRIDE="26.2" \
    OBSERVE_IOS_SDK_VERSION_OVERRIDE="26.2" \
    OBSERVE_DEVELOPER_DIR_OVERRIDE="${apps_old}/Xcode_26.2.app/Contents/Developer" \
    OBSERVE_XCODE_APPLICATIONS_DIR="${apps_old}" \
    "${check_script}" 2>"${tmp_root}/stderr.txt"; then
    fail "check-xcode-version.sh should fail when Xcode version is below 27.0"
fi
check_old_stderr="$(cat "${tmp_root}/stderr.txt")"
assert_contains "check-xcode-version.sh reports Xcode version violation" "${check_old_stderr}" "selected Xcode 26.2"
assert_contains "check-xcode-version.sh lists available SDKs on Xcode version failure" "${check_old_stderr}" "macosx=26.0, iphoneos=26.0"

echo "All ${pass_count} Xcode selection and floor check tests passed."
