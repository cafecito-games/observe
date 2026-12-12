#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Validate a release tag against HEAD and preflight all published nested Go
# module tags before GoReleaser and downstream jobs run.
#
# Usage: resolve-release-metadata.sh <vX.Y.Z>
#
# Requires: a checkout of the release commit and an accessible origin remote.
# Honours GITHUB_OUTPUT when present, so it is safe to run locally.

set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC1091
source "${script_dir}/release-modules.sh"

tag="${1:-}"

if [[ -z "${tag}" ]]; then
    echo "::error::Usage: $(basename "$0") <vX.Y.Z>" >&2
    exit 2
fi

validate_release_tag "${tag}"

head_sha="$(git rev-parse HEAD)"
validate_commit_sha "${head_sha}"

if ! git show-ref --verify --quiet "refs/tags/${tag}"; then
    echo "::error::Local umbrella tag refs/tags/${tag} does not exist" >&2
    exit 1
fi

local_tag_sha="$(git rev-list -n 1 "refs/tags/${tag}")"
if [[ "${local_tag_sha}" != "${head_sha}" ]]; then
    echo "::error::Tag ${tag} points to ${local_tag_sha}, expected HEAD ${head_sha}" >&2
    exit 1
fi

remote_umbrella_sha="$(remote_tag_commit origin "${tag}")"
if [[ -z "${remote_umbrella_sha}" ]]; then
    echo "::error::Remote umbrella tag refs/tags/${tag} is missing on origin" >&2
    exit 1
fi
if [[ "${remote_umbrella_sha}" != "${head_sha}" ]]; then
    echo "::error::Remote umbrella tag ${tag} points to ${remote_umbrella_sha}, expected HEAD ${head_sha}" >&2
    exit 1
fi

# Nested module tags are immutable once proxy.golang.org has cached them, so
# preflight every published module tag here before GoReleaser publishes
# binaries, images, and the GitHub release.
for module_path in "${RELEASE_MODULES[@]}"; do
    mod_tag="$(module_tag_name "${module_path}" "${tag}")"
    remote_mod_sha="$(remote_tag_commit origin "${mod_tag}")"
    if [[ -n "${remote_mod_sha}" && "${remote_mod_sha}" != "${head_sha}" ]]; then
        echo "::error::${mod_tag} already points to ${remote_mod_sha}, expected HEAD ${head_sha}" >&2
        exit 1
    fi
done

echo "Releasing ${tag} at ${head_sha}"

if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
    {
        echo "tag=${tag}"
        echo "commit=${head_sha}"
    } >>"${GITHUB_OUTPUT}"
fi
