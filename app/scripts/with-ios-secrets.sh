#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

# Injects Apple signing, notarization, and App Store Connect credentials from
# Infisical into a Fastlane command (iOS or macOS) using Cafecito's shared
# /client/ios secret layout.
#
# Credential resolution order:
#   1. If the required Fastlane env vars are already exported (App Store
#      Connect API key vars, plus MATCH_PASSWORD unless running a standalone
#      notarize command), runs the command directly.
#   2. Otherwise loads Infisical credentials from the current environment or
#      the Cafecito credential bridge (~/.uzir/infisical-env.sh uzirctl) and
#      runs `infisical run` against env=prod, path=/client/ios.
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
is_dry_run=0
for arg in "$@"; do
    case "${arg}" in
        notarize)
            needs_match_password=0
            ;;
        dry_run:true|dry_run:1|dry_run:yes)
            is_dry_run=1
            ;;
    esac
done

if (( is_dry_run == 1 )); then
    exec "$@"
fi

if (( has_asc_key == 1 )) && [[ "${needs_match_password}" -eq 0 || -n "${MATCH_PASSWORD:-}" ]]; then
    exec "$@"
fi

if ! command -v infisical >/dev/null 2>&1; then
    echo "ERROR: infisical CLI not found on PATH. Install it (brew install infisical/get-cli/infisical) or export the Fastlane env vars directly." >&2
    exit 1
fi

bridge_script="${OBSERVE_INFISICAL_BRIDGE:-${HOME}/.uzir/infisical-env.sh}"
bridge_profile="${OBSERVE_INFISICAL_PROFILE:-uzirctl}"

if [[ -z "${INFISICAL_TOKEN:-}" \
   && -z "${INFISICAL_ACCESS_TOKEN_FILE:-}" \
   && ( -z "${INFISICAL_CLIENT_ID:-}" || -z "${INFISICAL_CLIENT_SECRET:-}" ) ]]; then
    if [[ -r "${bridge_script}" ]]; then
        # shellcheck disable=SC1090
        source "${bridge_script}" "${bridge_profile}" >/dev/null
    fi
fi

if [[ -z "${INFISICAL_TOKEN:-}" ]]; then
    if [[ -n "${INFISICAL_ACCESS_TOKEN_FILE:-}" && -r "${INFISICAL_ACCESS_TOKEN_FILE}" ]]; then
        INFISICAL_TOKEN="$(cat "${INFISICAL_ACCESS_TOKEN_FILE}")"
        export INFISICAL_TOKEN
    elif [[ -n "${INFISICAL_CLIENT_ID:-}" && -n "${INFISICAL_CLIENT_SECRET:-}" ]]; then
        INFISICAL_TOKEN="$(
            infisical login \
                --method=universal-auth \
                --client-id="${INFISICAL_CLIENT_ID}" \
                --client-secret="${INFISICAL_CLIENT_SECRET}" \
                --silent \
                --plain
        )"
        export INFISICAL_TOKEN
    fi
fi

project_id="${OBSERVE_INFISICAL_PROJECT_ID:-${INFISICAL_PROJECT_ID:-}}"
env_name="${OBSERVE_INFISICAL_ENV:-prod}"
secret_path="${OBSERVE_INFISICAL_PATH:-/client/ios}"

if [[ -z "${project_id}" ]]; then
    echo "ERROR: INFISICAL_PROJECT_ID is not set. Export INFISICAL_PROJECT_ID (or OBSERVE_INFISICAL_PROJECT_ID) or configure ${bridge_script}." >&2
    exit 1
fi

# The inner /bin/bash -c body is deliberately single quoted: `infisical run`
# injects the secrets as environment variables, so the expansions below must
# happen in that inner shell, not here.
# shellcheck disable=SC2016
exec infisical run \
    --projectId="${project_id}" \
    --env="${env_name}" \
    --path="${secret_path}" \
    --silent \
    -- /bin/bash -c '
        set -euo pipefail
        export APP_STORE_CONNECT_API_KEY_ID="${APP_STORE_CONNECT_API_KEY_ID:-${appstore_connect_key_id:-}}"
        export APP_STORE_CONNECT_API_KEY_ISSUER_ID="${APP_STORE_CONNECT_API_KEY_ISSUER_ID:-${appstore_connect_issuer_id:-}}"
        if [[ -z "${APP_STORE_CONNECT_API_KEY_PATH:-}" && -z "${APP_STORE_CONNECT_API_KEY_CONTENT:-}" ]]; then
            export APP_STORE_CONNECT_API_KEY_CONTENT="${appstore_connect_private_key_base64:-}"
        fi
        export MATCH_PASSWORD="${MATCH_PASSWORD:-${match_password:-}}"
        if [[ -z "${APPLE_TEAM_ID:-}" && -n "${apple_team_id:-}" ]]; then
            export APPLE_TEAM_ID="${apple_team_id}"
        fi

        # Scrub unrelated /client/ios secrets and Infisical auth tokens before
        # handing control to Fastlane and xcodebuild.
        unset appstore_connect_key_id appstore_connect_issuer_id appstore_connect_private_key_base64 \
              match_password match_ssh_private_key_base64 apple_team_id \
              apple_distribution_p12_base64 apple_distribution_p12_password \
              reviewer_email reviewer_password \
              INFISICAL_TOKEN INFISICAL_CLIENT_ID INFISICAL_CLIENT_SECRET \
              INFISICAL_ACCESS_TOKEN_FILE INFISICAL_CONTROL_PROJECT_ID

        exec "$@"
    ' _ "$@"
