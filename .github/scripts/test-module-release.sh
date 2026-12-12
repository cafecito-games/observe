#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Fixture test suite for the release pipeline scripts using disposable local
# Git remotes, stubbed gh release API responses, and an isolated Go consumer.
# Never touches real remotes or pushes real release tags.

set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
scripts_dir="${repo_root}/.github/scripts"

# shellcheck disable=SC1091
source "${scripts_dir}/release-modules.sh"

tmp_root="$(mktemp -d)"
trap 'chmod -R u+w "${tmp_root}" 2>/dev/null || true; rm -rf "${tmp_root}"' EXIT

stub_bin="${tmp_root}/bin"
mkdir -p "${stub_bin}"

cat >"${stub_bin}/gh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ "${1:-}" == "api" && "${2:-}" == *"/releases/latest" ]]; then
    if [[ "${STUB_LATEST_RELEASE:-404}" == "404" ]]; then
        echo "gh: Not Found (HTTP 404)" >&2
        exit 1
    fi
    printf '%s\n' "${STUB_LATEST_RELEASE}"
    exit 0
fi
echo "unexpected gh invocation: $*" >&2
exit 1
EOF
chmod +x "${stub_bin}/gh"
export PATH="${stub_bin}:${PATH}"
export GITHUB_REPOSITORY="cafecito-games/observe"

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
    local actual="$1"
    local expected="$2"
    local label="$3"
    if [[ "${actual}" != "${expected}" ]]; then
        fail "${label}: expected '${expected}', got '${actual}'"
    fi
}

assert_fails() {
    local label="$1"
    shift
    if "$@" >/dev/null 2>&1; then
        fail "${label}: expected command to fail, but it succeeded"
    fi
}

# Create a fresh bare origin and cloned workdir with two commits (c1, c2).
setup_fixture() {
    local name="$1"
    local dir="${tmp_root}/${name}"
    local bare="${dir}/origin.git"
    local work="${dir}/work"
    mkdir -p "${dir}"

    git init --bare --quiet "${bare}"
    git init --quiet "${work}"
    git -C "${work}" config user.name "test"
    git -C "${work}" config user.email "test@example.com"
    git -C "${work}" remote add origin "${bare}"

    echo "v1" >"${work}/file.txt"
    git -C "${work}" add file.txt
    git -C "${work}" commit --quiet -m "commit 1"
    git -C "${work}" push --quiet origin HEAD:refs/heads/main

    echo "v2" >"${work}/file.txt"
    git -C "${work}" add file.txt
    git -C "${work}" commit --quiet -m "commit 2"
    git -C "${work}" push --quiet origin HEAD:refs/heads/main

    printf '%s' "${work}"
}

# 1. Fresh workflow_dispatch: create-release-tag -> resolve-release-metadata -> publish-sdk-tag
test_fresh_dispatch() {
    local work head_sha out_file summary_file
    work="$(setup_fixture fresh_dispatch)"
    head_sha="$(git -C "${work}" rev-parse HEAD)"
    out_file="${work}/github_output"
    summary_file="${work}/github_summary"

    (
        cd "${work}"
        STUB_LATEST_RELEASE="v0.14.0" GITHUB_OUTPUT="${out_file}" \
            "${scripts_dir}/create-release-tag.sh" minor >/dev/null
        tag="$(awk -F= '$1 == "tag" { print $2 }' "${out_file}")"
        assert_eq "${tag}" "v0.15.0" "dispatch tag"

        meta_out="${work}/meta_output"
        GITHUB_OUTPUT="${meta_out}" "${scripts_dir}/resolve-release-metadata.sh" "${tag}" >/dev/null
        assert_eq "$(awk -F= '$1 == "tag" { print $2 }' "${meta_out}")" "v0.15.0" "meta tag"
        assert_eq "$(awk -F= '$1 == "commit" { print $2 }' "${meta_out}")" "${head_sha}" "meta commit"

        GITHUB_STEP_SUMMARY="${summary_file}" "${scripts_dir}/publish-sdk-tag.sh" "${tag}" "${head_sha}" >/dev/null
        for module_path in "${RELEASE_MODULES[@]}"; do
            mod_tag="$(module_tag_name "${module_path}" "${tag}")"
            assert_eq "$(remote_tag_commit origin "${mod_tag}")" "${head_sha}" "published ${mod_tag}"
            grep -q "go get ${RELEASE_MODULE_REPO}/${module_path}@${tag}" "${summary_file}" ||
                fail "summary missing install command for ${module_path}"
        done
    )
    pass "fresh workflow_dispatch publishes both nested tags and summary"
}

# 2. Pushed umbrella tag (both annotated and lightweight)
test_pushed_umbrella_tags() {
    local work head_sha
    work="$(setup_fixture pushed_annotated)"
    head_sha="$(git -C "${work}" rev-parse HEAD)"

    (
        cd "${work}"
        git tag --annotate "v1.0.0" --message "annotated umbrella"
        git push --quiet origin "refs/tags/v1.0.0"

        "${scripts_dir}/resolve-release-metadata.sh" "v1.0.0" >/dev/null
        "${scripts_dir}/publish-sdk-tag.sh" "v1.0.0" "${head_sha}" >/dev/null
        for module_path in "${RELEASE_MODULES[@]}"; do
            mod_tag="$(module_tag_name "${module_path}" "v1.0.0")"
            assert_eq "$(remote_tag_commit origin "${mod_tag}")" "${head_sha}" "annotated ${mod_tag}"
        done
    )

    work="$(setup_fixture pushed_lightweight)"
    head_sha="$(git -C "${work}" rev-parse HEAD)"
    (
        cd "${work}"
        git tag "v1.0.1"
        git push --quiet origin "refs/tags/v1.0.1"

        "${scripts_dir}/resolve-release-metadata.sh" "v1.0.1" >/dev/null
        "${scripts_dir}/publish-sdk-tag.sh" "v1.0.1" "${head_sha}" >/dev/null
        for module_path in "${RELEASE_MODULES[@]}"; do
            mod_tag="$(module_tag_name "${module_path}" "v1.0.1")"
            assert_eq "$(remote_tag_commit origin "${mod_tag}")" "${head_sha}" "lightweight ${mod_tag}"
        done
    )
    pass "pushed annotated and lightweight umbrella tags validate and publish"
}

# 3. Higher version claimed only by integrations/zapobserve raises floor
test_higher_version_claimed_by_adapter() {
    local work prev_sha out_file
    work="$(setup_fixture adapter_floor)"
    prev_sha="$(git -C "${work}" rev-parse HEAD~1)"
    out_file="${work}/github_output"

    (
        cd "${work}"
        git tag --annotate "integrations/zapobserve/v0.20.0" "${prev_sha}" --message "claimed"
        git push --quiet origin "refs/tags/integrations/zapobserve/v0.20.0"

        STUB_LATEST_RELEASE="v0.14.0" GITHUB_OUTPUT="${out_file}" \
            "${scripts_dir}/create-release-tag.sh" patch >/dev/null
        tag="$(awk -F= '$1 == "tag" { print $2 }' "${out_file}")"
        assert_eq "${tag}" "v0.20.1" "floor raised above adapter-only tag"
    )
    pass "higher version claimed only by integrations/zapobserve raises version floor"
}

# 4. Same-commit replay and partial publication
test_replay_and_partial_publication() {
    local work head_sha
    work="$(setup_fixture partial_and_replay)"
    head_sha="$(git -C "${work}" rev-parse HEAD)"

    (
        cd "${work}"
        git tag --annotate "v0.30.0" --message "umbrella"
        git push --quiet origin "refs/tags/v0.30.0"
        # Pre-publish only sdk/go/v0.30.0 (lightweight) at HEAD.
        git tag "sdk/go/v0.30.0" "${head_sha}"
        git push --quiet origin "refs/tags/sdk/go/v0.30.0"

        # Partial publication: must reuse sdk/go and create adapter tags.
        "${scripts_dir}/resolve-release-metadata.sh" "v0.30.0" >/dev/null
        "${scripts_dir}/publish-sdk-tag.sh" "v0.30.0" "${head_sha}" >/dev/null
        assert_eq "$(remote_tag_commit origin "sdk/go/v0.30.0")" "${head_sha}" "reused sdk/go"
        assert_eq "$(remote_tag_commit origin "integrations/zapobserve/v0.30.0")" "${head_sha}" "created zapobserve"
        assert_eq "$(remote_tag_commit origin "integrations/pgxobserve/v0.30.0")" "${head_sha}" "created pgxobserve"

        # Same-commit replay: both exist at HEAD, must succeed idempotently.
        "${scripts_dir}/resolve-release-metadata.sh" "v0.30.0" >/dev/null
        "${scripts_dir}/publish-sdk-tag.sh" "v0.30.0" "${head_sha}" >/dev/null
    )
    pass "partial publication and same-commit replay are idempotent"
}

# 5. Mismatched commit fails preflight without creating either tag
test_mismatched_commit_fails() {
    local work head_sha prev_sha
    work="$(setup_fixture mismatched)"
    head_sha="$(git -C "${work}" rev-parse HEAD)"
    prev_sha="$(git -C "${work}" rev-parse HEAD~1)"

    (
        cd "${work}"
        git tag --annotate "v0.40.0" --message "umbrella"
        git push --quiet origin "refs/tags/v0.40.0"
        git tag --annotate "integrations/zapobserve/v0.40.0" "${prev_sha}" --message "old"
        git push --quiet origin "refs/tags/integrations/zapobserve/v0.40.0"

        assert_fails "resolve-release-metadata mismatch" "${scripts_dir}/resolve-release-metadata.sh" "v0.40.0"
        assert_fails "publish-sdk-tag mismatch" "${scripts_dir}/publish-sdk-tag.sh" "v0.40.0" "${head_sha}"

        # Preflight must have prevented creating sdk/go/v0.40.0.
        assert_eq "$(remote_tag_commit origin "sdk/go/v0.40.0")" "" "sdk/go must not be created on mismatch"
        assert_eq "$(remote_tag_commit origin "integrations/zapobserve/v0.40.0")" "${prev_sha}" "existing tag untouched"

        # Also test wrong checkout / bad version / missing umbrella ref.
        assert_fails "malformed version" "${scripts_dir}/resolve-release-metadata.sh" "not-a-version"
        assert_fails "wrong commit" "${scripts_dir}/publish-sdk-tag.sh" "v0.40.0" "${prev_sha}"
        assert_fails "missing umbrella" "${scripts_dir}/publish-sdk-tag.sh" "v0.41.0" "${head_sha}"
    )
    pass "mismatched commit and malformed inputs fail closed before publication"
}

# 6. Remote lookup failure fails visibly (never treated as absence)
test_remote_lookup_failure() {
    local work head_sha
    work="$(setup_fixture remote_fail)"
    head_sha="$(git -C "${work}" rev-parse HEAD)"

    (
        cd "${work}"
        git tag --annotate "v0.50.0" --message "umbrella"
        git remote set-url origin "${tmp_root}/does-not-exist.git"

        assert_fails "resolve remote failure" "${scripts_dir}/resolve-release-metadata.sh" "v0.50.0"
        assert_fails "publish remote failure" "${scripts_dir}/publish-sdk-tag.sh" "v0.50.0" "${head_sha}"
    )
    pass "inaccessible remote fails visibly instead of assuming absence"
}

# 7. Denied push fails visibly and leaves already-published ref intact
test_denied_push() {
    local work head_sha bare hook
    work="$(setup_fixture denied_push)"
    head_sha="$(git -C "${work}" rev-parse HEAD)"
    bare="${tmp_root}/denied_push/origin.git"
    hook="${bare}/hooks/pre-receive"

    (
        cd "${work}"
        git tag --annotate "v0.60.0" --message "umbrella"
        git push --quiet origin "refs/tags/v0.60.0"

        cat >"${hook}" <<'EOF'
#!/usr/bin/env bash
while read -r _old _new ref; do
    if [[ "${ref}" == "refs/tags/integrations/zapobserve/"* ]]; then
        echo "denied by hook" >&2
        exit 1
    fi
done
EOF
        chmod +x "${hook}"

        assert_fails "denied second module push" "${scripts_dir}/publish-sdk-tag.sh" "v0.60.0" "${head_sha}"
        # First module tag stays intact; second was denied.
        assert_eq "$(remote_tag_commit origin "sdk/go/v0.60.0")" "${head_sha}" "first ref stays intact"
        assert_eq "$(remote_tag_commit origin "integrations/zapobserve/v0.60.0")" "" "second ref absent"

        # Removing the hook and retrying publishes only the missing ref.
        rm -f "${hook}"
        "${scripts_dir}/publish-sdk-tag.sh" "v0.60.0" "${head_sha}" >/dev/null
        assert_eq "$(remote_tag_commit origin "integrations/zapobserve/v0.60.0")" "${head_sha}" "retry publishes missing ref"
    )
    pass "denied push fails visibly, preserves published ref, and succeeds on retry"
}

# 8. Dry-run makes no local or remote ref mutations and lists both targets
test_dry_run_ref_equality() {
    local work head_sha before_local before_remote after_local after_remote output
    work="$(setup_fixture dry_run)"
    head_sha="$(git -C "${work}" rev-parse HEAD)"

    (
        cd "${work}"
        git tag --annotate "v0.70.0" --message "umbrella"
        git push --quiet origin "refs/tags/v0.70.0"

        before_local="$(git show-ref)"
        before_remote="$(git ls-remote origin)"

        output="$("${scripts_dir}/publish-sdk-tag.sh" "v0.70.0" "${head_sha}" --dry-run)"
        grep -q "sdk/go/v0.70.0" <<<"${output}" || fail "dry-run missing sdk/go target"
        grep -q "integrations/zapobserve/v0.70.0" <<<"${output}" || fail "dry-run missing integrations/zapobserve target"
        grep -q "integrations/pgxobserve/v0.70.0" <<<"${output}" || fail "dry-run missing integrations/pgxobserve target"

        after_local="$(git show-ref)"
        after_remote="$(git ls-remote origin)"
        assert_eq "${after_local}" "${before_local}" "dry-run mutated local refs"
        assert_eq "${after_remote}" "${before_remote}" "dry-run mutated remote refs"
    )
    pass "dry-run preserves local and remote refs and lists both module targets"
}

# 9. Isolated Go consumer resolves both module paths at fixture version with GOWORK=off
test_isolated_go_consumer() {
    local fixture_ver="v0.99.0"
    local dir="${tmp_root}/consumer_test"
    local bare="${dir}/origin.git"
    local repo="${dir}/repo"
    local proxy="${dir}/proxy"
    local consumer="${dir}/consumer"
    local modcache="${dir}/gomodcache"
    mkdir -p "${dir}" "${proxy}" "${consumer}" "${modcache}"

    git init --bare --quiet "${bare}"
    git init --quiet "${repo}"
    git -C "${repo}" config user.name "test"
    git -C "${repo}" config user.email "test@example.com"
    git -C "${repo}" remote add origin "${bare}"

    # Copy current sdk/go and integration modules into the disposable repo,
    # pinning each adapter's sdk/go dependency to the fixture version.
    mkdir -p "${repo}/sdk" "${repo}/integrations"
    cp -R "${repo_root}/sdk/go" "${repo}/sdk/go"
    cp -R "${repo_root}/integrations/zapobserve" "${repo}/integrations/zapobserve"
    cp -R "${repo_root}/integrations/pgxobserve" "${repo}/integrations/pgxobserve"
    sed -i.bak "s|github.com/cafecito-games/observe/sdk/go v[^ ]*|github.com/cafecito-games/observe/sdk/go ${fixture_ver}|" \
        "${repo}/integrations/zapobserve/go.mod" \
        "${repo}/integrations/pgxobserve/go.mod"
    rm -f "${repo}/integrations/zapobserve/go.mod.bak" "${repo}/integrations/pgxobserve/go.mod.bak"

    git -C "${repo}" add sdk/go integrations/zapobserve integrations/pgxobserve
    git -C "${repo}" commit --quiet -m "fixture modules"
    git -C "${repo}" push --quiet origin HEAD:refs/heads/main

    local head_sha
    head_sha="$(git -C "${repo}" rev-parse HEAD)"

    (
        cd "${repo}"
        git tag --annotate "${fixture_ver}" --message "fixture umbrella"
        git push --quiet origin "refs/tags/${fixture_ver}"
        "${scripts_dir}/resolve-release-metadata.sh" "${fixture_ver}" >/dev/null
        "${scripts_dir}/publish-sdk-tag.sh" "${fixture_ver}" "${head_sha}" >/dev/null
    )

    # Build a local file-based GOPROXY directly from the published module tags.
    python3 - "${repo}" "${proxy}" "${fixture_ver}" "${RELEASE_MODULE_REPO}" "${RELEASE_MODULES[@]}" <<'PY'
import json
import os
import subprocess
import sys
import zipfile

repo, proxy, version, module_repo = sys.argv[1:5]
modules = sys.argv[5:]

for mod in modules:
    tag = f"{mod}/{version}"
    mod_path = f"{module_repo}/{mod}"
    vdir = os.path.join(proxy, mod_path, "@v")
    os.makedirs(vdir, exist_ok=True)

    # Verify the tag exists in git and read its commit timestamp.
    ts = subprocess.check_output(
        ["git", "-C", repo, "log", "-1", "--format=%cI", tag], text=True
    ).strip()
    with open(os.path.join(vdir, f"{version}.info"), "w", encoding="utf-8") as f:
        json.dump({"Version": version, "Time": ts}, f)
    with open(os.path.join(vdir, "list"), "w", encoding="utf-8") as f:
        f.write(f"{version}\n")

    mod_content = subprocess.check_output(
        ["git", "-C", repo, "show", f"{tag}:{mod}/go.mod"]
    )
    with open(os.path.join(vdir, f"{version}.mod"), "wb") as f:
        f.write(mod_content)

    # Create module zip containing <mod_path>@<version>/... from git archive.
    raw_zip = subprocess.check_output(
        ["git", "-C", repo, "archive", "--format=zip", f"{tag}:{mod}"]
    )
    tmp_zip = os.path.join(vdir, f"{version}.raw.zip")
    with open(tmp_zip, "wb") as f:
        f.write(raw_zip)

    prefix = f"{mod_path}@{version}/"
    with zipfile.ZipFile(tmp_zip, "r") as zin, zipfile.ZipFile(
        os.path.join(vdir, f"{version}.zip"), "w", compression=zipfile.ZIP_DEFLATED
    ) as zout:
        for item in zin.infolist():
            if item.is_dir():
                continue
            zout.writestr(prefix + item.filename, zin.read(item.filename))
    os.remove(tmp_zip)
PY

    cat >"${consumer}/go.mod" <<EOF
module example.com/consumer

go 1.26.12
EOF

    cat >"${consumer}/main.go" <<EOF
package main

import (
	"context"

	"go.uber.org/zap"

	"github.com/cafecito-games/observe/integrations/pgxobserve"
	"github.com/cafecito-games/observe/integrations/zapobserve"
	observe "github.com/cafecito-games/observe/sdk/go"
)

func main() {
	var client *observe.Client
	logger := zap.New(zapobserve.NewCore(client, nil))
	logger.With(zapobserve.Context(context.Background())).Info("ok")
	_ = pgxobserve.NewTracer(client, nil)
}
EOF

    local go_bin real_download_cache
    go_bin="$(cd "${repo_root}/sdk/go" && go env GOROOT)/bin/go"
    real_download_cache="$(go env GOMODCACHE)/cache/download"
    local goproxy_chain="file://${proxy}"
    if [[ -d "${real_download_cache}" ]]; then
        goproxy_chain="${goproxy_chain},file://${real_download_cache}"
    fi
    goproxy_chain="${goproxy_chain},https://proxy.golang.org,direct"

    (
        cd "${consumer}"
        GOTOOLCHAIN=local GOWORK=off GOPRIVATE="none.invalid" GONOPROXY="none.invalid" GOSUMDB=off GOMODCACHE="${modcache}" GOPROXY="${goproxy_chain}" \
            "${go_bin}" get \
            "${RELEASE_MODULE_REPO}/sdk/go@${fixture_ver}" \
            "${RELEASE_MODULE_REPO}/integrations/zapobserve@${fixture_ver}" \
            "${RELEASE_MODULE_REPO}/integrations/pgxobserve@${fixture_ver}"
        GOTOOLCHAIN=local GOWORK=off GOPRIVATE="none.invalid" GONOPROXY="none.invalid" GOSUMDB=off GOMODCACHE="${modcache}" GOPROXY="${goproxy_chain}" \
            "${go_bin}" mod tidy
        GOTOOLCHAIN=local GOWORK=off GOPRIVATE="none.invalid" GONOPROXY="none.invalid" GOSUMDB=off GOMODCACHE="${modcache}" GOPROXY="${goproxy_chain}" \
            CGO_ENABLED=0 "${go_bin}" build ./...
    )
    pass "isolated Go consumer resolves and builds both module paths at ${fixture_ver} with GOWORK=off"
}

test_fresh_dispatch
test_pushed_umbrella_tags
test_higher_version_claimed_by_adapter
test_replay_and_partial_publication
test_mismatched_commit_fails
test_remote_lookup_failure
test_denied_push
test_dry_run_ref_equality
test_isolated_go_consumer

echo "All ${pass_count} module release fixture tests passed."
