#!/bin/sh
set -eu

SCOUT_USER="observe-scout"
SCOUT_GROUP="observe-scout"
SCOUT_STATE_DIR="/var/lib/observe-scout"
SCOUT_ENV_FILE="/etc/observe-scout/observe-scout.env"

# Ensure the state directory exists with correct ownership while preserving
# any existing checkpoint files (e.g. offsets.json).
mkdir -p "${SCOUT_STATE_DIR}"
chown -R "${SCOUT_USER}:${SCOUT_GROUP}" "${SCOUT_STATE_DIR}"
chmod 0750 "${SCOUT_STATE_DIR}"

# Enforce strict permissions on the secrets env file without modifying its contents.
if [ -f "${SCOUT_ENV_FILE}" ]; then
    chown "${SCOUT_USER}:${SCOUT_GROUP}" "${SCOUT_ENV_FILE}"
    chmod 0600 "${SCOUT_ENV_FILE}"
fi

# Reload systemd unit definitions and restart the service only if already running.
if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    systemctl daemon-reload >/dev/null 2>&1 || true
    systemctl try-restart observe-scout.service >/dev/null 2>&1 || true
fi
