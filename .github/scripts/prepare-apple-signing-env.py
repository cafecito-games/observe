#!/usr/bin/env python3
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

"""Materializes Apple signing and notarization credentials for GitHub Actions.

Reads scoped secrets written by cafecito-games/boveda/action (BOVEDA_WRITTEN_FILES)
when configured, falling back to direct GitHub environment secrets (DIRECT_*).
Decodes private keys to mode-0600 files under RUNNER_TEMP, masks every secret
line, populates ~/.ssh/known_hosts for github.com, and appends Fastlane env vars
to GITHUB_ENV.

With --require-sparkle-key (macOS releases only) the Sparkle EdDSA private key
is also required, validated, written to a mode-0600 file, and exported as
SPARKLE_EDDSA_PRIVATE_KEY_PATH. Without the flag the key is never read.
"""

from __future__ import annotations

import argparse
import base64
import binascii
import json
import os
import pathlib
import secrets as python_secrets
import shlex
import subprocess
import sys


def mask_value(value: str) -> None:
    for line in value.splitlines():
        if line:
            print(f"::add-mask::{line}", flush=True)


def write_github_env(file_handle, variable_name: str, value: str) -> None:
    if "\n" in value or "\r" in value:
        raise SystemExit(f"Environment variable {variable_name} must be a single line")
    file_handle.write(f"{variable_name}={value}\n")


def decode_maybe_base64(value: str) -> str:
    stripped = value.strip()
    if stripped.startswith("-----BEGIN "):
        return stripped + "\n"
    decoded = base64.b64decode(stripped).decode("utf-8")
    return decoded if decoded.endswith("\n") else decoded + "\n"


def read_boveda_written_files(raw_json: str) -> dict[str, str]:
    stripped = raw_json.strip()
    if not stripped:
        return {}

    try:
        mapping = json.loads(stripped)
    except json.JSONDecodeError as error:
        raise SystemExit(f"Invalid BOVEDA_WRITTEN_FILES JSON: {error}") from error

    if not isinstance(mapping, dict):
        raise SystemExit("BOVEDA_WRITTEN_FILES must decode to a JSON object")

    loaded: dict[str, str] = {}
    for secret_name, file_path in mapping.items():
        if not isinstance(secret_name, str) or not isinstance(file_path, str):
            continue
        path = pathlib.Path(file_path)
        if not path.is_file():
            raise SystemExit(f"Boveda output file for {secret_name} does not exist: {file_path}")
        content = path.read_text(encoding="utf-8").strip()
        if content:
            mask_value(content)
            loaded[secret_name] = content
    return loaded


def resolve_secret(boveda_secrets: dict[str, str], boveda_key: str, direct_env_name: str) -> str:
    from_boveda = boveda_secrets.get(boveda_key, "").strip()
    if from_boveda:
        return from_boveda
    return os.environ.get(direct_env_name, "").strip()


def validate_sparkle_private_key(value: str) -> str:
    """Returns the single-line base64 key, or exits when it cannot be an Ed25519 key."""
    stripped = value.strip()
    try:
        decoded = base64.b64decode(stripped, validate=True)
    except (binascii.Error, ValueError):
        raise SystemExit("SPARKLE_EDDSA_PRIVATE_KEY is not valid base64") from None
    # Sparkle exports a 32-byte seed; older exports hold the 64-byte expanded
    # private key followed by the 32-byte public key.
    if len(decoded) not in (32, 96):
        raise SystemExit(
            f"SPARKLE_EDDSA_PRIVATE_KEY decodes to {len(decoded)} bytes, expected a Sparkle EdDSA private key"
        )
    return stripped


def write_private_file(path: pathlib.Path, content: str) -> None:
    file_descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(file_descriptor, "w", encoding="utf-8") as file_handle:
        file_handle.write(content)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--skip-ssh-keyscan",
        action="store_true",
        help="Skip populating ~/.ssh/known_hosts via ssh-keyscan (for offline unit tests).",
    )
    parser.add_argument(
        "--require-sparkle-key",
        action="store_true",
        help="Require the Sparkle EdDSA private key and export SPARKLE_EDDSA_PRIVATE_KEY_PATH.",
    )
    arguments = parser.parse_args(argv)

    boveda_secrets = read_boveda_written_files(os.environ.get("BOVEDA_WRITTEN_FILES", ""))

    asc_key_id = resolve_secret(boveda_secrets, "appstore_connect_key_id", "DIRECT_ASC_KEY_ID")
    asc_issuer_id = resolve_secret(boveda_secrets, "appstore_connect_issuer_id", "DIRECT_ASC_ISSUER_ID")
    asc_key_raw = resolve_secret(
        boveda_secrets,
        "appstore_connect_private_key_base64",
        "DIRECT_ASC_KEY_P8",
    )
    match_password = resolve_secret(boveda_secrets, "match_password", "DIRECT_MATCH_PASSWORD")
    match_ssh_raw = resolve_secret(
        boveda_secrets,
        "match_ssh_private_key_base64",
        "DIRECT_MATCH_SSH_PRIVATE_KEY",
    )
    apple_team_id = resolve_secret(boveda_secrets, "apple_team_id", "DIRECT_APPLE_TEAM_ID")
    sparkle_key_raw = ""
    if arguments.require_sparkle_key:
        sparkle_key_raw = resolve_secret(
            boveda_secrets,
            "sparkle_eddsa_private_key",
            "DIRECT_SPARKLE_EDDSA_PRIVATE_KEY",
        )

    missing = [
        name
        for name, value in [
            ("APPSTORE_CONNECT_KEY_ID", asc_key_id),
            ("APPSTORE_CONNECT_ISSUER_ID", asc_issuer_id),
            ("APPSTORE_CONNECT_PRIVATE_KEY_BASE64", asc_key_raw),
            ("MATCH_PASSWORD", match_password),
            ("MATCH_SSH_PRIVATE_KEY", match_ssh_raw),
            *([("SPARKLE_EDDSA_PRIVATE_KEY", sparkle_key_raw)] if arguments.require_sparkle_key else []),
        ]
        if not value
    ]
    if missing:
        raise SystemExit(
            "Missing required Apple signing credentials: "
            + ", ".join(missing)
            + ". Configure Boveda OIDC variables (BOVEDA_URL, BOVEDA_IDENTITY_ID) "
            "or direct secrets on the ios-release environment; this repository is "
            "public, so organization secrets scoped to private repositories are "
            "never exposed to it."
        )

    asc_key_pem = decode_maybe_base64(asc_key_raw)
    match_ssh_pem = decode_maybe_base64(match_ssh_raw)
    sparkle_key = validate_sparkle_private_key(sparkle_key_raw) if arguments.require_sparkle_key else ""
    keychain_password = (
        os.environ.get("DIRECT_MATCH_KEYCHAIN_PASSWORD", "").strip()
        or python_secrets.token_urlsafe(32)
    )

    for secret_value in (
        asc_key_id,
        asc_issuer_id,
        asc_key_pem,
        match_password,
        match_ssh_pem,
        keychain_password,
        sparkle_key,
    ):
        mask_value(secret_value)

    runner_temp = pathlib.Path(os.environ["RUNNER_TEMP"])
    p8_path = runner_temp / "asc_api_key.p8"
    ssh_key_path = runner_temp / "match_deploy_key"

    write_private_file(p8_path, asc_key_pem)
    write_private_file(ssh_key_path, match_ssh_pem)
    sparkle_key_path = runner_temp / "sparkle_eddsa_private_key"
    if arguments.require_sparkle_key:
        write_private_file(sparkle_key_path, sparkle_key)

    if not arguments.skip_ssh_keyscan:
        ssh_directory = pathlib.Path.home() / ".ssh"
        ssh_directory.mkdir(mode=0o700, exist_ok=True)
        known_hosts_path = ssh_directory / "known_hosts"
        scan = subprocess.run(
            ["ssh-keyscan", "-t", "ed25519,rsa", "github.com"],
            check=True,
            capture_output=True,
            text=True,
        )
        with open(known_hosts_path, "a", encoding="utf-8") as file_handle:
            file_handle.write(scan.stdout)

    github_env_path = pathlib.Path(os.environ["GITHUB_ENV"])
    with open(github_env_path, "a", encoding="utf-8") as file_handle:
        write_github_env(file_handle, "APP_STORE_CONNECT_API_KEY_ID", asc_key_id)
        write_github_env(file_handle, "APP_STORE_CONNECT_API_KEY_ISSUER_ID", asc_issuer_id)
        write_github_env(file_handle, "APP_STORE_CONNECT_API_KEY_PATH", str(p8_path))
        write_github_env(file_handle, "MATCH_PASSWORD", match_password)
        write_github_env(file_handle, "MATCH_KEYCHAIN_PASSWORD", keychain_password)
        write_github_env(
            file_handle,
            "GIT_SSH_COMMAND",
            f"ssh -i {shlex.quote(str(ssh_key_path))} -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes",
        )
        if apple_team_id:
            write_github_env(file_handle, "APPLE_TEAM_ID", apple_team_id)
        if arguments.require_sparkle_key:
            write_github_env(file_handle, "SPARKLE_EDDSA_PRIVATE_KEY_PATH", str(sparkle_key_path))

    return 0


if __name__ == "__main__":
    sys.exit(main())
