#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Compute the next release version and create its annotated vX.Y.Z tag on HEAD.
#
# Usage: create-release-tag.sh <patch|minor|major> [--dry-run]
#
# Requires: a full-depth checkout of the release commit, git, and an
# authenticated gh with GITHUB_REPOSITORY set. Honours GITHUB_OUTPUT and
# GITHUB_STEP_SUMMARY when present, so it is safe to run locally. With
# --dry-run it only reports the version it would release.

set -euo pipefail

increment="${1:-}"
dry_run="false"
if [[ "${2:-}" == "--dry-run" ]]; then
    dry_run="true"
fi

case "${increment}" in
    patch | minor | major) ;;
    *)
        echo "::error::Usage: $(basename "$0") <patch|minor|major> [--dry-run]" >&2
        exit 2
        ;;
esac

stable_semver='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
max_attempts=10

work_dir="$(mktemp -d)"
trap 'rm -rf "${work_dir}"' EXIT

# A repository with no published release releases its first version from v0.0.0.
release_error="${work_dir}/latest-release-error"
if latest_tag="$(gh api "repos/${GITHUB_REPOSITORY}/releases/latest" --jq '.tag_name' 2>"${release_error}")"; then
    :
elif grep -q 'HTTP 404' "${release_error}"; then
    latest_tag="v0.0.0"
else
    cat "${release_error}" >&2
    exit 1
fi

if [[ ! "${latest_tag#v}" =~ ${stable_semver} ]]; then
    echo "::error::Latest published release ${latest_tag} is not a stable semantic version" >&2
    exit 1
fi

head_sha="$(git rev-parse HEAD)"

remote_tags="${work_dir}/remote-tags"
remote_tag_refs="${work_dir}/remote-tag-refs"
git ls-remote --tags origin >"${remote_tags}"
awk '$2 ~ /^refs\/tags\// && $2 !~ /\^\{\}$/ { print substr($2, 11) }' "${remote_tags}" |
    sort -u >"${remote_tag_refs}"

# Commit a remote tag resolves to, empty when the tag does not exist. Annotated
# tags are reported twice by ls-remote; the peeled entry carries the commit, the
# plain entry the tag object.
tag_commit() {
    local ref="$1" sha
    sha="$(awk -v want="refs/tags/${ref}^{}" '$2 == want { print $1 }' "${remote_tags}")"
    if [[ -z "${sha}" ]]; then
        sha="$(awk -v want="refs/tags/${ref}" '$2 == want { print $1 }' "${remote_tags}")"
    fi
    printf '%s' "${sha}"
}

# Release-shaped tags pointing anywhere other than HEAD raise the floor, so a
# version already claimed by a nested module tag such as sdk/go/vX.Y.Z is never
# reissued: once proxy.golang.org has cached a module version its tag can never
# be moved. Tags already on HEAD belong to an in-flight release being retried
# and leave the floor alone, keeping retries on their original version.
floor="${latest_tag#v}"
while IFS= read -r ref; do
    claimed="${ref##*/}"
    claimed="${claimed#v}"
    [[ "${claimed}" =~ ${stable_semver} ]] || continue
    [[ "$(tag_commit "${ref}")" != "${head_sha}" ]] || continue
    if [[ "$(printf '%s\n%s\n' "${floor}" "${claimed}" | sort -V | tail -n 1)" == "${claimed}" ]]; then
        floor="${claimed}"
    fi
done <"${remote_tag_refs}"

IFS='.' read -r major minor patch <<<"${floor}"
tag=""
for _ in $(seq 1 "${max_attempts}"); do
    case "${increment}" in
        major)
            major=$((major + 1))
            minor=0
            patch=0
            ;;
        minor)
            minor=$((minor + 1))
            patch=0
            ;;
        patch)
            patch=$((patch + 1))
            ;;
    esac

    candidate="v${major}.${minor}.${patch}"
    conflicts=""
    while IFS= read -r ref; do
        if [[ "${ref}" == "${candidate}" || "${ref}" == */"${candidate}" ]]; then
            if [[ "$(tag_commit "${ref}")" != "${head_sha}" ]]; then
                conflicts="${conflicts}${conflicts:+ }${ref}"
            fi
        fi
    done <"${remote_tag_refs}"

    if [[ -z "${conflicts}" ]]; then
        tag="${candidate}"
        break
    fi

    echo "::warning::Skipping ${candidate}: ${conflicts} already point to another commit"
done

if [[ -z "${tag}" ]]; then
    echo "::error::No free ${increment} version above v${floor} within ${max_attempts} attempts" >&2
    exit 1
fi

if [[ "${dry_run}" == "true" ]]; then
    echo "Would release ${tag} at ${head_sha} (previous release ${latest_tag}, highest claimed version v${floor})"
    exit 0
fi

if git ls-remote --exit-code --tags origin "refs/tags/${tag}" >/dev/null 2>&1; then
    git fetch --force origin "refs/tags/${tag}:refs/tags/${tag}"
    tag_sha="$(git rev-list -n 1 "${tag}")"
    if [[ "${tag_sha}" != "${head_sha}" ]]; then
        echo "::error::${tag} already points to ${tag_sha}, not current main ${head_sha}" >&2
        exit 1
    fi
    echo "Reusing ${tag} at ${head_sha} for a release retry"
else
    git config user.name "github-actions[bot]"
    git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
    git tag --annotate "${tag}" --message "observe ${tag}"
    git push origin "refs/tags/${tag}"
    echo "Created ${tag} at ${head_sha}"
fi

if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
    echo "tag=${tag}" >>"${GITHUB_OUTPUT}"
fi

if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    {
        echo "### Releasing ${tag}"
        echo "Previous release: \`${latest_tag}\`"
        echo "Highest claimed version: \`v${floor}\`"
        echo "Increment: \`${increment}\`"
        echo "Commit: \`${head_sha}\`"
    } >>"${GITHUB_STEP_SUMMARY}"
fi
