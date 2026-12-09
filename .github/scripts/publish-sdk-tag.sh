#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Tag the nested sdk/go module for a release.
#
# The sdk/go module (github.com/cafecito-games/observe/sdk/go) must be tagged as
# sdk/go/vX.Y.Z so `go get .../sdk/go@vX.Y.Z` resolves it. Pushing sdk/go/v* does
# not re-trigger the release workflow because its on.push.tags only matches v*.
#
# Usage: publish-sdk-tag.sh <vX.Y.Z> <expected-commit> [--dry-run]
#
# Requires: a checkout of the release commit. Honours GITHUB_STEP_SUMMARY when
# present, so it is safe to run locally. With --dry-run it only reports what it
# would push.

set -euo pipefail

tag="${1:-}"
expected_commit="${2:-}"
dry_run="false"
if [[ "${3:-}" == "--dry-run" ]]; then
    dry_run="true"
fi

if [[ -z "${tag}" || -z "${expected_commit}" ]]; then
    echo "::error::Usage: $(basename "$0") <vX.Y.Z> <expected-commit> [--dry-run]" >&2
    exit 2
fi

sdk_tag="sdk/go/${tag}"
target_sha="$(git rev-parse HEAD)"

if [[ "${target_sha}" != "${expected_commit}" ]]; then
    echo "::error::Checked out ${target_sha}, expected ${expected_commit}" >&2
    exit 1
fi

if [[ "${dry_run}" == "true" ]]; then
    echo "Would publish ${sdk_tag} at ${target_sha}"
    exit 0
fi

# Module tags are immutable once proxy.golang.org has cached the version, so an
# existing tag is only ever reused, never moved.
if git ls-remote --exit-code --tags origin "refs/tags/${sdk_tag}" >/dev/null 2>&1; then
    git fetch --force --depth=1 origin "refs/tags/${sdk_tag}:refs/tags/${sdk_tag}"
    existing_sha="$(git rev-list -n 1 "${sdk_tag}")"
    if [[ "${existing_sha}" != "${target_sha}" ]]; then
        echo "::error::${sdk_tag} already points to ${existing_sha}, expected ${target_sha}" >&2
        exit 1
    fi
    echo "Reusing ${sdk_tag} at ${target_sha}"
else
    git config user.name "github-actions[bot]"
    git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
    git tag --annotate "${sdk_tag}" --message "observe sdk/go ${tag}"
    git push origin "refs/tags/${sdk_tag}"
    echo "Created and pushed ${sdk_tag} at ${target_sha}"
fi

if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    {
        echo "### Go SDK published"
        echo "- Tag: \`${sdk_tag}\`"
        echo "- Commit: \`${target_sha}\`"
        echo ""
        echo '```sh'
        echo "go get github.com/cafecito-games/observe/sdk/go@${tag}"
        echo '```'
    } >>"${GITHUB_STEP_SUMMARY}"
fi
