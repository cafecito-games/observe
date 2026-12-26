#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

# Injects Apple signing, notarization, and App Store Connect credentials from
# Boveda into a Fastlane command (iOS or macOS) using Cafecito's shared
# cafecito/prod/signing/apple secret layout.
#
# Credential resolution order:
#   1. If dry_run:true/1/yes is passed, runs the command directly without
#      loading any credentials.
#   2. If the required Fastlane env vars are already exported (App Store
#      Connect API key vars, plus MATCH_PASSWORD unless running a standalone
#      notarize command), runs the command directly.
#   3. For the standalone appcast command, only the Sparkle EdDSA private key
#      is needed: it is fetched to a mode-0600 file exported as
#      SPARKLE_EDDSA_PRIVATE_KEY_PATH unless that variable is already set, and
#      no App Store Connect or match credential is loaded.
#   4. Otherwise fetches only the required secrets from Boveda into a private
#      mode-0700 temporary directory using `boveda secret get --out-file
#      --mode 0600` (default project=cafecito, env=prod, path=/signing/apple;
#      override via OBSERVE_BOVEDA_PROJECT, OBSERVE_BOVEDA_ENV,
#      OBSERVE_BOVEDA_PATH, and optional OBSERVE_BOVEDA_PROFILE) and removes
#      all temporary files on exit.
#
# Never prints any secret value to stdout or stderr.

set -euo pipefail

if [[ "$#" -lt 1 ]]; then
    echo "Usage: $0 <command> [args...]" >&2
    exit 64
fi

has_asc_key=0
if [[ -n "${APP_STORE_CONNECT_API_KEY_ID:-}" \
   && -n "${APP_STORE_CONNECT_API_KEY_ISSUER_ID:-}" \
   && ( -n "${APP_STORE_CONNECT_API_KEY_PATH:-}" || -n "${APP_STORE_CONNECT_API_KEY_CONTENT:-}" ) ]]; then
    has_asc_key=1
fi

needs_match_password=1
needs_asc_key=1
needs_sparkle_key=0
is_dry_run=0
for arg in "$@"; do
    case "${arg}" in
        notarize)
            needs_match_password=0
            ;;
        appcast)
            needs_match_password=0
            needs_asc_key=0
            needs_sparkle_key=1
            ;;
        dry_run:true|dry_run:1|dry_run:yes)
            is_dry_run=1
            ;;
    esac
done

if (( is_dry_run == 1 )); then
    exec "$@"
fi

if (( needs_sparkle_key == 1 )) && [[ -n "${SPARKLE_EDDSA_PRIVATE_KEY_PATH:-}" ]]; then
    exec "$@"
fi

if (( needs_asc_key == 1 && has_asc_key == 1 )) && [[ "${needs_match_password}" -eq 0 || -n "${MATCH_PASSWORD:-}" ]]; then
    exec "$@"
fi

if ! command -v boveda >/dev/null 2>&1; then
    echo "ERROR: boveda CLI not found on PATH. Install and enroll boveda or export the Fastlane env vars directly." >&2
    exit 1
fi

project_slug="${OBSERVE_BOVEDA_PROJECT:-${BOVEDA_PROJECT:-cafecito}}"
environment_slug="${OBSERVE_BOVEDA_ENV:-${BOVEDA_ENV:-prod}}"
secret_path="${OBSERVE_BOVEDA_PATH:-/signing/apple}"
profile_name="${OBSERVE_BOVEDA_PROFILE:-}"

boveda_base_args=()
if [[ -n "${profile_name}" ]]; then
    boveda_base_args+=(--profile "${profile_name}")
fi

temp_directory="$(mktemp -d "${TMPDIR:-/tmp}/observe-apple-secrets.XXXXXX")"
chmod 0700 "${temp_directory}"
cleanup() {
    rm -rf "${temp_directory}"
}
trap cleanup EXIT

fetch_secret_file() {
    local secret_name="$1"
    local output_path="$2"
    boveda "${boveda_base_args[@]+"${boveda_base_args[@]}"}" secret get "${secret_name}" \
        --project "${project_slug}" \
        --env "${environment_slug}" \
        --path "${secret_path}" \
        --out-file "${output_path}" \
        --mode 0600 >/dev/null
}

if (( needs_sparkle_key == 1 )); then
    fetch_secret_file "sparkle_eddsa_private_key" "${temp_directory}/sparkle_eddsa_private_key"
    export SPARKLE_EDDSA_PRIVATE_KEY_PATH="${temp_directory}/sparkle_eddsa_private_key"
fi

if (( needs_asc_key == 1 )) && [[ -z "${APP_STORE_CONNECT_API_KEY_ID:-}" ]]; then
    fetch_secret_file "appstore_connect_key_id" "${temp_directory}/asc_key_id"
    APP_STORE_CONNECT_API_KEY_ID="$(tr -d '\r\n' < "${temp_directory}/asc_key_id")"
    export APP_STORE_CONNECT_API_KEY_ID
fi

if (( needs_asc_key == 1 )) && [[ -z "${APP_STORE_CONNECT_API_KEY_ISSUER_ID:-}" ]]; then
    fetch_secret_file "appstore_connect_issuer_id" "${temp_directory}/asc_issuer_id"
    APP_STORE_CONNECT_API_KEY_ISSUER_ID="$(tr -d '\r\n' < "${temp_directory}/asc_issuer_id")"
    export APP_STORE_CONNECT_API_KEY_ISSUER_ID
fi

if (( needs_asc_key == 1 )) && [[ -z "${APP_STORE_CONNECT_API_KEY_PATH:-}" && -z "${APP_STORE_CONNECT_API_KEY_CONTENT:-}" ]]; then
    fetch_secret_file "appstore_connect_private_key_base64" "${temp_directory}/asc_key.raw"
    python3 - "${temp_directory}/asc_key.raw" "${temp_directory}/asc_api_key.p8" <<'PY'
import base64
import os
import pathlib
import sys

source_path = pathlib.Path(sys.argv[1])
destination_path = pathlib.Path(sys.argv[2])
raw_value = source_path.read_text(encoding="utf-8").strip()
if raw_value.startswith("-----BEGIN "):
    decoded_pem = raw_value + "\n"
else:
    decoded_pem = base64.b64decode(raw_value).decode("utf-8")
    if not decoded_pem.endswith("\n"):
        decoded_pem += "\n"

file_descriptor = os.open(destination_path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
with os.fdopen(file_descriptor, "w", encoding="utf-8") as file_handle:
    file_handle.write(decoded_pem)
PY
    export APP_STORE_CONNECT_API_KEY_PATH="${temp_directory}/asc_api_key.p8"
fi

if (( needs_match_password == 1 )) && [[ -z "${MATCH_PASSWORD:-}" ]]; then
    fetch_secret_file "match_password" "${temp_directory}/match_password"
    MATCH_PASSWORD="$(tr -d '\r\n' < "${temp_directory}/match_password")"
    export MATCH_PASSWORD
fi

# Run as a child process (not exec) so the EXIT trap always removes the
# temporary directory and decoded .p8 file when Fastlane exits.
"$@"
