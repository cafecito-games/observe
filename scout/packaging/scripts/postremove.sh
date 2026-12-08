#!/bin/sh
set -eu

SCOUT_USER="observe-scout"
SCOUT_GROUP="observe-scout"
SCOUT_CONFIG_DIR="/etc/observe-scout"
SCOUT_STATE_DIR="/var/lib/observe-scout"

action="${1:-}"

if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    systemctl daemon-reload >/dev/null 2>&1 || true
fi

# Preserve config, state, user, and group on removal/upgrade.
# Remove them only on explicit Debian purge.
case "${action}" in
    purge)
        rm -rf "${SCOUT_CONFIG_DIR}" "${SCOUT_STATE_DIR}"
        if getent passwd "${SCOUT_USER}" >/dev/null 2>&1; then
            if command -v userdel >/dev/null 2>&1; then
                userdel "${SCOUT_USER}" >/dev/null 2>&1 || true
            elif command -v deluser >/dev/null 2>&1; then
                deluser "${SCOUT_USER}" >/dev/null 2>&1 || true
            fi
        fi
        if getent group "${SCOUT_GROUP}" >/dev/null 2>&1; then
            if command -v groupdel >/dev/null 2>&1; then
                groupdel "${SCOUT_GROUP}" >/dev/null 2>&1 || true
            elif command -v delgroup >/dev/null 2>&1; then
                delgroup "${SCOUT_GROUP}" >/dev/null 2>&1 || true
            fi
        fi
        ;;
esac
