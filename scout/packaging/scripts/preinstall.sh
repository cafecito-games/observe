#!/bin/sh
set -eu

SCOUT_USER="observe-scout"
SCOUT_GROUP="observe-scout"
SCOUT_STATE_DIR="/var/lib/observe-scout"

# Create the system group if it does not already exist.
if ! getent group "${SCOUT_GROUP}" >/dev/null 2>&1; then
    if command -v groupadd >/dev/null 2>&1; then
        groupadd --system "${SCOUT_GROUP}"
    elif command -v addgroup >/dev/null 2>&1; then
        addgroup --system "${SCOUT_GROUP}"
    else
        echo "observe-scout: neither groupadd nor addgroup is available" >&2
        exit 1
    fi
fi

# Create the unprivileged system user if it does not already exist.
if ! getent passwd "${SCOUT_USER}" >/dev/null 2>&1; then
    nologin_shell="/usr/sbin/nologin"
    if [ ! -x "${nologin_shell}" ] && [ -x "/sbin/nologin" ]; then
        nologin_shell="/sbin/nologin"
    elif [ ! -x "${nologin_shell}" ]; then
        nologin_shell="/bin/false"
    fi

    if command -v useradd >/dev/null 2>&1; then
        useradd \
            --system \
            --gid "${SCOUT_GROUP}" \
            --home-dir "${SCOUT_STATE_DIR}" \
            --no-create-home \
            --shell "${nologin_shell}" \
            --comment "Observe Scout telemetry agent" \
            "${SCOUT_USER}"
    elif command -v adduser >/dev/null 2>&1; then
        adduser \
            --system \
            --ingroup "${SCOUT_GROUP}" \
            --home "${SCOUT_STATE_DIR}" \
            --no-create-home \
            --shell "${nologin_shell}" \
            --gecos "Observe Scout telemetry agent" \
            "${SCOUT_USER}"
    else
        echo "observe-scout: neither useradd nor adduser is available" >&2
        exit 1
    fi
fi

# Add observe-scout to the adm group when present (covers /var/log on Debian/Ubuntu).
# Skip silently on distributions where adm does not exist.
if getent group adm >/dev/null 2>&1; then
    if ! id -nG "${SCOUT_USER}" 2>/dev/null | tr ' ' '\n' | grep -qx "adm"; then
        if command -v usermod >/dev/null 2>&1; then
            usermod -aG adm "${SCOUT_USER}"
        elif command -v adduser >/dev/null 2>&1; then
            adduser "${SCOUT_USER}" adm >/dev/null
        fi
    fi
fi
