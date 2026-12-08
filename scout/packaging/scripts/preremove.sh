#!/bin/sh
set -eu

action="${1:-}"

# Stop and disable the service on package removal (Debian: "remove", RPM: "0").
# Do not disable on upgrade (Debian: "upgrade", RPM: "1").
case "${action}" in
    remove|0)
        if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
            systemctl stop observe-scout.service >/dev/null 2>&1 || true
            systemctl disable observe-scout.service >/dev/null 2>&1 || true
        elif command -v systemctl >/dev/null 2>&1; then
            systemctl disable observe-scout.service >/dev/null 2>&1 || true
        fi
        ;;
esac
