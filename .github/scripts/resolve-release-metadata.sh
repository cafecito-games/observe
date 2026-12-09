#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Validate a release tag against HEAD and emit the release metadata GoReleaser
# and the downstream jobs consume.
#
# Usage: resolve-release-metadata.sh <vX.Y.Z>
#
# Requires: a full-depth checkout of the release commit. Honours GITHUB_OUTPUT
# when present, so it is safe to run locally.

set -euo pipefail

tag="${1:-}"

if [[ -z "${tag}" ]]; then
    echo "::error::Usage: $(basename "$0") <vX.Y.Z>" >&2
    exit 2
fi

if [[ "${tag}" != v* ]]; then
    echo "::error::Expected release tag starting with v, got '${tag}'" >&2
    exit 1
fi

head_sha="$(git rev-parse HEAD)"
tag_sha="$(git rev-list -n 1 "refs/tags/${tag}")"
if [[ "${tag_sha}" != "${head_sha}" ]]; then
    echo "::error::Tag ${tag} points to ${tag_sha}, expected HEAD ${head_sha}" >&2
    exit 1
fi

# sdk/go is the only nested module tagged per release, and such tags are
# immutable once proxy.golang.org has cached them, so a collision must fail here
# rather than after GoReleaser has already published binaries, images and a
# GitHub release.
sdk_tag="sdk/go/${tag}"
if git ls-remote --exit-code --tags origin "refs/tags/${sdk_tag}" >/dev/null 2>&1; then
    git fetch --force origin "refs/tags/${sdk_tag}:refs/tags/${sdk_tag}"
    sdk_tag_sha="$(git rev-list -n 1 "refs/tags/${sdk_tag}")"
    if [[ "${sdk_tag_sha}" != "${head_sha}" ]]; then
        echo "::error::${sdk_tag} already points to ${sdk_tag_sha}, expected HEAD ${head_sha}" >&2
        exit 1
    fi
fi

echo "Releasing ${tag} at ${head_sha}"

if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
    {
        echo "tag=${tag}"
        echo "commit=${head_sha}"
    } >>"${GITHUB_OUTPUT}"
fi
