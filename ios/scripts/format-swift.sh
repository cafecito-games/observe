#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

set -euo pipefail

mode="${1:-check}"

case "${mode}" in
    format)
        swift format format --in-place --recursive --parallel --configuration .swift-format \
            Package.swift Sources Tests App/Sources
        ;;
    check)
        failed=0
        while IFS= read -r -d '' file; do
            if ! swift format format --configuration .swift-format "${file}" | diff -u "${file}" -; then
                failed=1
            fi
        done < <(find Package.swift Sources Tests App/Sources -type f -name '*.swift' -print0)
        exit "${failed}"
        ;;
    *)
        printf 'usage: %s [format|check]\n' "$0" >&2
        exit 2
        ;;
esac
