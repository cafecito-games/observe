#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Tag and push all published nested Go modules for a release.
#
# Each module listed in release-modules.sh (sdk/go, integrations/zapobserve,
# integrations/pgxobserve) is tagged as <module>/vX.Y.Z at the validated
# umbrella release commit so
# `go get github.com/cafecito-games/observe/<module>@vX.Y.Z` resolves it.
# Pushing nested module tags does not re-trigger the release workflow because
# its on.push.tags only matches v*.
#
# Usage: publish-sdk-tag.sh <vX.Y.Z> <expected-commit> [--dry-run]
#
# Requires: a checkout of the release commit and an accessible origin remote.
# Honours GITHUB_STEP_SUMMARY when present, so it is safe to run locally. With
# --dry-run it validates everything without mutating local or remote refs.

set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC1091
source "${script_dir}/release-modules.sh"

tag="${1:-}"
expected_commit="${2:-}"
dry_run="false"
if [[ "${3:-}" == "--dry-run" ]]; then
    dry_run="true"
elif [[ -n "${3:-}" ]]; then
    echo "::error::Usage: $(basename "$0") <vX.Y.Z> <expected-commit> [--dry-run]" >&2
    exit 2
fi

if [[ -z "${tag}" || -z "${expected_commit}" ]]; then
    echo "::error::Usage: $(basename "$0") <vX.Y.Z> <expected-commit> [--dry-run]" >&2
    exit 2
fi

validate_release_tag "${tag}"
validate_commit_sha "${expected_commit}"

target_sha="$(git rev-parse HEAD)"
if [[ "${target_sha}" != "${expected_commit}" ]]; then
    echo "::error::Checked out ${target_sha}, expected ${expected_commit}" >&2
    exit 1
fi

remote_umbrella_sha="$(remote_tag_commit origin "${tag}")"
if [[ -z "${remote_umbrella_sha}" ]]; then
    echo "::error::Remote umbrella tag refs/tags/${tag} is missing on origin" >&2
    exit 1
fi
if [[ "${remote_umbrella_sha}" != "${target_sha}" ]]; then
    echo "::error::Remote umbrella tag ${tag} points to ${remote_umbrella_sha}, expected ${target_sha}" >&2
    exit 1
fi

# Preflight every published module tag before creating or pushing any ref.
# Module tags are immutable once proxy.golang.org has cached a version, so an
# existing tag is only ever reused when it points to target_sha, never moved.
declare -a actions=()
for index in "${!RELEASE_MODULES[@]}"; do
    module_path="${RELEASE_MODULES[${index}]}"
    mod_tag="$(module_tag_name "${module_path}" "${tag}")"
    remote_mod_sha="$(remote_tag_commit origin "${mod_tag}")"
    if [[ -n "${remote_mod_sha}" ]]; then
        if [[ "${remote_mod_sha}" != "${target_sha}" ]]; then
            echo "::error::${mod_tag} already points to ${remote_mod_sha}, expected ${target_sha}" >&2
            exit 1
        fi
        actions[index]="reuse"
    else
        if git show-ref --verify --quiet "refs/tags/${mod_tag}"; then
            local_mod_sha="$(git rev-list -n 1 "refs/tags/${mod_tag}")"
            if [[ "${local_mod_sha}" != "${target_sha}" ]]; then
                echo "::error::Local tag ${mod_tag} points to ${local_mod_sha}, expected ${target_sha}" >&2
                exit 1
            fi
        fi
        actions[index]="create"
    fi
done

if [[ "${dry_run}" == "true" ]]; then
    for index in "${!RELEASE_MODULES[@]}"; do
        module_path="${RELEASE_MODULES[${index}]}"
        mod_tag="$(module_tag_name "${module_path}" "${tag}")"
        if [[ "${actions[${index}]}" == "reuse" ]]; then
            echo "Would reuse ${mod_tag} at ${target_sha}"
        else
            echo "Would publish ${mod_tag} at ${target_sha}"
        fi
    done
    exit 0
fi

for index in "${!RELEASE_MODULES[@]}"; do
    module_path="${RELEASE_MODULES[${index}]}"
    mod_tag="$(module_tag_name "${module_path}" "${tag}")"
    if [[ "${actions[${index}]}" == "reuse" ]]; then
        echo "Reusing ${mod_tag} at ${target_sha}"
        continue
    fi

    if ! git show-ref --verify --quiet "refs/tags/${mod_tag}"; then
        git config user.name "github-actions[bot]"
        git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
        git tag --annotate "${mod_tag}" --message "observe ${module_path} ${tag}"
    fi
    git push origin "refs/tags/${mod_tag}"
    echo "Created and pushed ${mod_tag} at ${target_sha}"
done

# Post-push verification: confirm every published module tag on origin resolves
# to target_sha before reporting success.
for module_path in "${RELEASE_MODULES[@]}"; do
    mod_tag="$(module_tag_name "${module_path}" "${tag}")"
    verified_sha="$(remote_tag_commit origin "${mod_tag}")"
    if [[ "${verified_sha}" != "${target_sha}" ]]; then
        echo "::error::Post-push verification failed for ${mod_tag}: got '${verified_sha}', expected ${target_sha}" >&2
        exit 1
    fi
done

if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    {
        echo "### Go modules published"
        echo "- Commit: \`${target_sha}\`"
        for module_path in "${RELEASE_MODULES[@]}"; do
            mod_tag="$(module_tag_name "${module_path}" "${tag}")"
            echo "- Tag: \`${mod_tag}\`"
        done
        echo ""
        echo '```sh'
        for module_path in "${RELEASE_MODULES[@]}"; do
            echo "go get ${RELEASE_MODULE_REPO}/${module_path}@${tag}"
        done
        echo '```'
    } >>"${GITHUB_STEP_SUMMARY}"
fi
