#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Shared release module registry and fail-closed tag helpers sourced by the
# release pipeline scripts and workflow steps.

# shellcheck disable=SC2034
RELEASE_MODULE_REPO="github.com/cafecito-games/observe"

# Single source of truth for nested Go modules published at every vX.Y.Z
# umbrella release commit.
# shellcheck disable=SC2034
RELEASE_MODULES=(
    "sdk/go"
    "integrations/zapobserve"
    "integrations/pgxobserve"
)

RELEASE_SEMVER_REGEX='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
RELEASE_COMMIT_REGEX='^[0-9a-f]{40}$'

validate_release_tag() {
    local tag="$1"
    if [[ "${tag}" != v* || ! "${tag#v}" =~ ${RELEASE_SEMVER_REGEX} ]]; then
        echo "::error::Expected stable semantic release tag vX.Y.Z, got '${tag}'" >&2
        return 1
    fi
}

validate_commit_sha() {
    local sha="$1"
    if [[ ! "${sha}" =~ ${RELEASE_COMMIT_REGEX} ]]; then
        echo "::error::Expected 40-character hexadecimal commit SHA, got '${sha}'" >&2
        return 1
    fi
}

module_tag_name() {
    local module_path="$1"
    local tag="$2"
    printf '%s/%s' "${module_path}" "${tag}"
}

# Resolve the peeled commit SHA for a tag on a remote.
# Outputs the 40-char commit SHA when present, outputs empty string when
# confirmed absent, and returns non-zero on remote lookup failure or ambiguous
# state.
remote_tag_commit() {
    local remote="$1"
    local tag="$2"
    local ls_output ls_err
    ls_err="$(mktemp)"

    if ! ls_output="$(git ls-remote --tags "${remote}" "refs/tags/${tag}" "refs/tags/${tag}^{}" 2>"${ls_err}")"; then
        echo "::error::Failed to query remote '${remote}' for refs/tags/${tag}: $(cat "${ls_err}")" >&2
        rm -f "${ls_err}"
        return 1
    fi
    rm -f "${ls_err}"

    if [[ -z "${ls_output}" ]]; then
        return 0
    fi

    local peeled plain peeled_count plain_count
    peeled="$(awk -v want="refs/tags/${tag}^{}" '$2 == want { print $1 }' <<<"${ls_output}" | sort -u)"
    plain="$(awk -v want="refs/tags/${tag}" '$2 == want { print $1 }' <<<"${ls_output}" | sort -u)"

    local resolved=""
    if [[ -n "${peeled}" ]]; then
        peeled_count="$(printf '%s\n' "${peeled}" | wc -l | tr -d ' ')"
        if [[ "${peeled_count}" -ne 1 ]]; then
            echo "::error::Ambiguous remote peeled refs for refs/tags/${tag} on '${remote}'" >&2
            return 1
        fi
        resolved="${peeled}"
    elif [[ -n "${plain}" ]]; then
        plain_count="$(printf '%s\n' "${plain}" | wc -l | tr -d ' ')"
        if [[ "${plain_count}" -ne 1 ]]; then
            echo "::error::Ambiguous remote refs for refs/tags/${tag} on '${remote}'" >&2
            return 1
        fi
        resolved="${plain}"
    else
        echo "::error::Unexpected git ls-remote output for refs/tags/${tag} on '${remote}'" >&2
        return 1
    fi

    if [[ ! "${resolved}" =~ ${RELEASE_COMMIT_REGEX} ]]; then
        echo "::error::Invalid commit SHA '${resolved}' resolved for refs/tags/${tag} on '${remote}'" >&2
        return 1
    fi

    printf '%s' "${resolved}"
}
