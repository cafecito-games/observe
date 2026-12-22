#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

set -euo pipefail
cd "$(dirname "$0")"

export SOURCE_DATE_EPOCH=0
cross=x86_64-w64-mingw32
flags=(-nostdlib -O2 -g "-ffile-prefix-map=$PWD=." "-Wl,--no-insert-timestamp,-e,sample")
"$cross-gcc-posix" "${flags[@]}" -shared -Wl,--image-base,0x2a9af0000 \
    -Wl,--build-id=0x93c1a16f14e7c9150fe1a57c06313b3d -o sample.dll sample.c
"$cross-gcc-posix" "${flags[@]}" -Wl,--image-base,0x140000000 \
    -Wl,--build-id=0x0123456789abcdef0123456789abcdef -o sample.exe sample.c

mkdir -p split
"$cross-objcopy" --only-keep-debug sample.dll split/sample.dll.debug
"$cross-strip" --strip-all -o split/sample.dll sample.dll
"$cross-objcopy" --add-gnu-debuglink=split/sample.dll.debug split/sample.dll
chmod 644 sample.dll sample.exe split/sample.dll split/sample.dll.debug
