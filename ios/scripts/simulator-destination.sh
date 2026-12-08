#!/usr/bin/env bash
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

set -euo pipefail

if [[ -n "${IOS_DESTINATION:-}" ]]; then
    printf '%s\n' "${IOS_DESTINATION}"
    exit 0
fi

python3 - <<'PY'
import json
import re
import subprocess
import sys

raw = subprocess.check_output(
    ["xcrun", "simctl", "list", "devices", "available", "-j"],
    text=True,
)
payload = json.loads(raw)

MIN_IOS_VERSION = (18, 0)

def runtime_version(runtime_key: str) -> tuple[int, ...]:
    match = re.search(r"SimRuntime\.iOS-([0-9-]+)$", runtime_key)
    if not match:
        return ()
    parts = [int(part) for part in match.group(1).split("-")]
    if len(parts) == 1:
        parts.append(0)
    return tuple(parts)

candidates = []
for runtime_key, devices in payload.get("devices", {}).items():
    version = runtime_version(runtime_key)
    if not version or version[:2] < MIN_IOS_VERSION:
        continue
    for device in devices:
        if not device.get("isAvailable", False):
            continue
        name = device.get("name", "")
        if "iPhone" not in name:
            continue
        udid = device.get("udid")
        if not udid:
            continue
        is_booted = 1 if device.get("state") == "Booted" else 0
        candidates.append((is_booted, version, name, udid))

if not candidates:
    sys.stderr.write(
        "error: no available iPhone iOS 18.0+ Simulator found (set IOS_DESTINATION to override)\n"
    )
    sys.exit(1)

candidates.sort(key=lambda item: (item[0], item[1], item[2]), reverse=True)
_, _, _, chosen_udid = candidates[0]
print(f"platform=iOS Simulator,id={chosen_udid}")
PY
