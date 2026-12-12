#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT
#
# Run a contract, drift, or cross-module integration check and surface exact
# failing test names plus copy-pasteable local reproduction commands on failure.
# Works on both Linux and macOS (bash 3.2+ compatible).
#
# Usage:
#   run-contract-check.sh \
#       --name <check-name> \
#       --repro <local-repro-command> \
#       [--fix <local-fix-command>] \
#       [--kind <go-test|swift-test|command>] \
#       [--go-dir <dir>] \
#       [--go-env <KEY=VAL>] \
#       [--go-flags <flags>] \
#       [--go-pkg <pkg>] \
#       [--summary-file <path>] \
#       -- <command> [args...]

set -euo pipefail

check_name=""
repro_cmd=""
fix_cmd=""
check_kind="command"
go_dir=""
go_env=""
go_flags=""
go_pkg=""
summary_file="${GITHUB_STEP_SUMMARY:-}"

usage() {
    cat >&2 <<'EOF'
Usage: run-contract-check.sh --name <name> --repro <cmd> [--fix <cmd>] [--kind go-test|swift-test|command] [--go-dir <dir>] [--go-env <KEY=VAL>] [--go-flags <flags>] [--go-pkg <pkg>] [--summary-file <path>] -- <command> [args...]
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --name)
            check_name="${2:-}"
            shift 2
            ;;
        --repro)
            repro_cmd="${2:-}"
            shift 2
            ;;
        --fix)
            fix_cmd="${2:-}"
            shift 2
            ;;
        --kind)
            check_kind="${2:-}"
            shift 2
            ;;
        --go-dir)
            go_dir="${2:-}"
            shift 2
            ;;
        --go-env)
            if [[ -n "${go_env}" ]]; then
                go_env="${go_env} ${2:-}"
            else
                go_env="${2:-}"
            fi
            shift 2
            ;;
        --go-flags)
            if [[ -n "${go_flags}" ]]; then
                go_flags="${go_flags} ${2:-}"
            else
                go_flags="${2:-}"
            fi
            shift 2
            ;;
        --go-pkg)
            go_pkg="${2:-}"
            shift 2
            ;;
        --summary-file)
            summary_file="${2:-}"
            shift 2
            ;;
        --)
            shift
            break
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            echo "run-contract-check.sh: unknown option: $1" >&2
            usage
            exit 2
            ;;
    esac
done

if [[ -z "${check_name}" || -z "${repro_cmd}" || $# -eq 0 ]]; then
    echo "run-contract-check.sh: --name, --repro, and a command after -- are required" >&2
    usage
    exit 2
fi

case "${check_kind}" in
    go-test|swift-test|command)
        ;;
    *)
        echo "run-contract-check.sh: unsupported --kind '${check_kind}' (expected go-test, swift-test, or command)" >&2
        exit 2
        ;;
esac

if [[ "${check_kind}" == "go-test" && -z "${go_flags}" ]]; then
    for arg in "$@"; do
        if [[ "${arg}" == "-race" ]]; then
            go_flags="-race"
            break
        fi
    done
fi

tmp_log="$(mktemp "${TMPDIR:-/tmp}/observe-contract-check.XXXXXX")"
# shellcheck disable=SC2329
cleanup() {
    rm -f "${tmp_log}"
}
trap cleanup EXIT

start_sec="$(date +%s)"
set +e
"$@" 2>&1 | tee "${tmp_log}"
exit_code="${PIPESTATUS[0]}"
set -e
end_sec="$(date +%s)"
duration_sec="$((end_sec - start_sec))"

escape_go_test_regex() {
    printf '%s' "$1" | sed -e 's/[.[\*^$)(+?{|\\]/\\&/g'
}

build_go_run_pattern() {
    local test_name="$1"
    # Anchor on the top-level Go test function so stateful sibling subtests
    # (e.g. PUT -> GET contract sequences) and subtest names containing '/'
    # (e.g. HTTP path subtests) always reproduce faithfully.
    local top_test="${test_name%%/*}"
    local escaped=""
    escaped="$(escape_go_test_regex "${top_test}")"
    printf '^%s$' "${escaped}"
}

normalize_go_pkg() {
    local pkg="$1"
    local dir="$2"
    if [[ -n "${pkg}" ]]; then
        case "${pkg}" in
            github.com/cafecito-games/observe/server/*)
                printf './%s' "${pkg#github.com/cafecito-games/observe/server/}"
                return
                ;;
            github.com/cafecito-games/observe/sdk/go/*)
                printf './%s' "${pkg#github.com/cafecito-games/observe/sdk/go/}"
                return
                ;;
            github.com/cafecito-games/observe/cli/*)
                printf './%s' "${pkg#github.com/cafecito-games/observe/cli/}"
                return
                ;;
            github.com/cafecito-games/observe/scout/*)
                printf './%s' "${pkg#github.com/cafecito-games/observe/scout/}"
                return
                ;;
            github.com/cafecito-games/observe/symbolic/*)
                printf './%s' "${pkg#github.com/cafecito-games/observe/symbolic/}"
                return
                ;;
            github.com/cafecito-games/observe/server|github.com/cafecito-games/observe/sdk/go|github.com/cafecito-games/observe/cli|github.com/cafecito-games/observe/scout|github.com/cafecito-games/observe/symbolic)
                printf '.'
                return
                ;;
            *)
                printf '%s' "${pkg}"
                return
                ;;
        esac
    fi
    if [[ -n "${go_pkg}" ]]; then
        printf '%s' "${go_pkg}"
        return
    fi
    if [[ -n "${dir}" ]]; then
        printf './...'
        return
    fi
    printf './...'
}

# Extract failing Go tests paired with their package as "<test>\t<pkg>", filtering
# out parent tests when one of their child subtests is also listed.
extract_go_failures() {
    awk '
        /^[[:space:]]*--- FAIL: / {
            line = $0
            sub(/^[[:space:]]*--- FAIL: /, "", line)
            split(line, parts, /[[:space:]]+/)
            if (parts[1] != "") {
                pending[++pending_count] = parts[1]
            }
            next
        }
        /^FAIL[[:space:]]+/ {
            pkg = $2
            if (pending_count == 0) {
                if (pkg != "") {
                    rows[++row_count] = "(package failure)\t" pkg
                }
            } else {
                for (i = 1; i <= pending_count; i++) {
                    rows[++row_count] = pending[i] "\t" pkg
                }
                pending_count = 0
            }
            next
        }
        END {
            for (i = 1; i <= pending_count; i++) {
                rows[++row_count] = pending[i] "\t"
            }
            for (i = 1; i <= row_count; i++) {
                split(rows[i], a, "\t")
                test_name = a[1]
                pkg = a[2]
                is_parent = 0
                if (test_name != "(package failure)") {
                    prefix = test_name "/"
                    prefix_len = length(prefix)
                    for (j = 1; j <= row_count; j++) {
                        split(rows[j], b, "\t")
                        if (b[2] == pkg && substr(b[1], 1, prefix_len) == prefix) {
                            is_parent = 1
                            break
                        }
                    }
                }
                if (!is_parent) {
                    key = test_name "\t" pkg
                    if (!(key in seen)) {
                        seen[key] = 1
                        print key
                    }
                }
            }
        }
    ' "${tmp_log}"
}

# Extract failing Swift Testing or XCTest names from xcodebuild output.
extract_swift_failures() {
    awk '
        /Test "[^"]+" (failed|recorded an issue)/ {
            line = $0
            sub(/^.*Test "/, "", line)
            sub(/".*$/, "", line)
            if (line != "" && !(line in seen)) {
                seen[line] = 1
                print line
            }
            next
        }
        /Test Case '\''[^'\'']+'\'' failed/ {
            line = $0
            sub(/^.*Test Case '\''/, "", line)
            sub(/'\'' failed.*$/, "", line)
            if (line != "" && !(line in seen)) {
                seen[line] = 1
                print line
            }
            next
        }
    ' "${tmp_log}"
}

append_summary() {
    local content="$1"
    if [[ -n "${summary_file}" ]]; then
        printf '%s\n' "${content}" >>"${summary_file}"
    fi
}

if [[ "${exit_code}" -eq 0 ]]; then
    append_summary "- **${check_name}**: PASSED (${duration_sec}s) — reproduce: \`${repro_cmd}\`"
    exit 0
fi

affected_tests=()
targeted_repros=()

append_unique_repro() {
    local candidate="$1"
    local existing=""
    if [[ "${#targeted_repros[@]}" -gt 0 ]]; then
        for existing in "${targeted_repros[@]}"; do
            if [[ "${existing}" == "${candidate}" ]]; then
                return
            fi
        done
    fi
    targeted_repros+=("${candidate}")
}

if [[ "${check_kind}" == "go-test" ]]; then
    go_test_cmd="go test"
    if [[ -n "${go_flags}" ]]; then
        go_test_cmd="${go_test_cmd} ${go_flags}"
    fi
    while IFS=$'\t' read -r failed_test failed_pkg; do
        [[ -z "${failed_test}" ]] && continue
        norm_pkg="$(normalize_go_pkg "${failed_pkg}" "${go_dir}")"
        if [[ "${failed_test}" == "(package failure)" ]]; then
            affected_tests+=("${norm_pkg} (package build or setup failure)")
            cmd_prefix=""
            if [[ -n "${go_dir}" ]]; then
                cmd_prefix="cd ${go_dir} && "
            fi
            if [[ -n "${go_env}" ]]; then
                cmd_prefix="${cmd_prefix}${go_env} "
            fi
            append_unique_repro "${cmd_prefix}${go_test_cmd} -v -count=1 ${norm_pkg}"
        else
            affected_tests+=("${failed_test} (${norm_pkg})")
            run_pattern="$(build_go_run_pattern "${failed_test}")"
            cmd_prefix=""
            if [[ -n "${go_dir}" ]]; then
                cmd_prefix="cd ${go_dir} && "
            fi
            if [[ -n "${go_env}" ]]; then
                cmd_prefix="${cmd_prefix}${go_env} "
            fi
            append_unique_repro "${cmd_prefix}${go_test_cmd} -v -count=1 -run '${run_pattern}' ${norm_pkg}"
        fi
    done < <(extract_go_failures)
elif [[ "${check_kind}" == "swift-test" ]]; then
    while IFS= read -r swift_test; do
        [[ -z "${swift_test}" ]] && continue
        affected_tests+=("${swift_test}")
    done < <(extract_swift_failures)
fi

{
    echo ""
    echo "======================================================================"
    echo "CONTRACT CHECK FAILED: ${check_name} (exit ${exit_code}, ${duration_sec}s)"
    if [[ "${#affected_tests[@]}" -gt 0 ]]; then
        echo "Affected test(s):"
        for item in "${affected_tests[@]}"; do
            echo "  - ${item}"
        done
    else
        echo "Affected check: ${check_name}"
    fi
    if [[ "${#targeted_repros[@]}" -gt 0 ]]; then
        echo "Targeted local reproduction:"
        for item in "${targeted_repros[@]}"; do
            echo "  ${item}"
        done
    fi
    echo "Full local reproduction:"
    echo "  ${repro_cmd}"
    if [[ -n "${fix_cmd}" ]]; then
        echo "Refresh / remediation command:"
        echo "  ${fix_cmd}"
    fi
    echo "======================================================================"
} >&2

if [[ "${GITHUB_ACTIONS:-}" == "true" ]]; then
    annotation_tests="${check_name}"
    if [[ "${#affected_tests[@]}" -gt 0 ]]; then
        annotation_tests="$(printf '%s; ' "${affected_tests[@]}")"
        annotation_tests="${annotation_tests%; }"
    fi
    annotation_repro="${repro_cmd}"
    if [[ "${#targeted_repros[@]}" -gt 0 ]]; then
        annotation_repro="${targeted_repros[0]}"
    fi
    echo "::error title=Contract check failed: ${check_name}::Affected: ${annotation_tests} | Reproduce locally: ${annotation_repro}"
fi

if [[ -n "${summary_file}" ]]; then
    {
        echo ""
        echo "### Contract Check Failed: ${check_name}"
        echo ""
        echo "- **Status**: FAILED (exit \`${exit_code}\`, \`${duration_sec}s\`)"
        if [[ "${#affected_tests[@]}" -gt 0 ]]; then
            echo "- **Affected test(s)**:"
            for item in "${affected_tests[@]}"; do
                echo "  - \`${item}\`"
            done
        fi
        echo "- **Reproduce locally**:"
        echo '```sh'
        if [[ "${#targeted_repros[@]}" -gt 0 ]]; then
            for item in "${targeted_repros[@]}"; do
                echo "${item}"
            done
        fi
        echo "${repro_cmd}"
        echo '```'
        if [[ -n "${fix_cmd}" ]]; then
            echo "- **Remediation**: \`${fix_cmd}\`"
        fi
    } >>"${summary_file}"
fi

exit "${exit_code}"
