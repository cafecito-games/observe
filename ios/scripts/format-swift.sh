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
        swift format lint --strict --recursive --parallel --configuration .swift-format \
            Package.swift Sources Tests App/Sources
        ;;
    *)
        printf 'usage: %s [format|check]\n' "$0" >&2
        exit 2
        ;;
esac
