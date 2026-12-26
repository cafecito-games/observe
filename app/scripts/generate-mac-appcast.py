#!/usr/bin/env python3
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

"""Generates the single-item Sparkle appcast published with a macOS release.

The version, build number, and minimum system version are read from the
Observe.app Info.plist inside the update archive, so the feed can never
describe a different build than the bytes it points at. The EdDSA signature is
produced separately by Sparkle's sign_update and passed in.

Usage:
    app/scripts/generate-mac-appcast.py \
        --archive app/.build/fastlane/Observe-0.20.0.zip \
        --signature <base64-ed25519-signature> \
        --expected-version 0.20.0 \
        --output app/.build/fastlane/appcast.xml
"""

from __future__ import annotations

import argparse
import base64
import binascii
import dataclasses
import datetime
import email.utils
import pathlib
import plistlib
import re
import sys
import zipfile
from xml.sax.saxutils import escape, quoteattr

DEFAULT_REPOSITORY = "cafecito-games/observe"
APP_BUNDLE_NAME = "Observe.app"
APP_NAME = "Observe"
INFO_PLIST_MEMBER = f"{APP_BUNDLE_NAME}/Contents/Info.plist"
SPARKLE_NAMESPACE = "http://www.andymatuschak.org/xml-namespaces/sparkle"
ENCLOSURE_TYPE = "application/octet-stream"

VERSION_PATTERN = re.compile(r"\A\d+(?:\.\d+){1,2}\Z")
REPOSITORY_PATTERN = re.compile(r"\A[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+\Z")
ED25519_SIGNATURE_LENGTH = 64


class AppcastError(Exception):
    """Raised when the appcast cannot be generated from the given inputs."""


@dataclasses.dataclass(frozen=True)
class ArchiveMetadata:
    short_version: str
    build_version: str
    minimum_system_version: str
    public_key: str
    length: int


def read_archive_metadata(archive_path: pathlib.Path) -> ArchiveMetadata:
    if not archive_path.is_file():
        raise AppcastError(f"update archive not found: {archive_path}")

    try:
        with zipfile.ZipFile(archive_path) as archive:
            try:
                raw_plist = archive.read(INFO_PLIST_MEMBER)
            except KeyError as error:
                raise AppcastError(f"{archive_path} does not contain {INFO_PLIST_MEMBER}") from error
    except zipfile.BadZipFile as error:
        raise AppcastError(f"{archive_path} is not a readable zip archive: {error}") from error

    try:
        info = plistlib.loads(raw_plist)
    except Exception as error:
        raise AppcastError(f"{INFO_PLIST_MEMBER} in {archive_path} is not a valid property list: {error}") from error

    def required(key: str) -> str:
        value = info.get(key)
        if not isinstance(value, str) or not value.strip():
            raise AppcastError(f"{INFO_PLIST_MEMBER} is missing {key}")
        return value.strip()

    return ArchiveMetadata(
        short_version=required("CFBundleShortVersionString"),
        build_version=required("CFBundleVersion"),
        minimum_system_version=required("LSMinimumSystemVersion"),
        public_key=required("SUPublicEDKey"),
        length=archive_path.stat().st_size,
    )


def validate_version(version: str, label: str) -> str:
    if not VERSION_PATTERN.match(version):
        raise AppcastError(f"invalid {label} {version!r}: expected numeric X.Y or X.Y.Z")
    return version


def validate_signature(signature: str) -> str:
    stripped = signature.strip()
    if not stripped:
        raise AppcastError("EdDSA signature is empty")
    try:
        decoded = base64.b64decode(stripped, validate=True)
    except (binascii.Error, ValueError) as error:
        raise AppcastError(f"EdDSA signature is not valid base64: {error}") from error
    if len(decoded) != ED25519_SIGNATURE_LENGTH:
        raise AppcastError(
            f"EdDSA signature decodes to {len(decoded)} bytes, expected {ED25519_SIGNATURE_LENGTH}"
        )
    return stripped


def validate_repository(repository: str) -> str:
    if not REPOSITORY_PATTERN.match(repository):
        raise AppcastError(f"invalid repository {repository!r}: expected owner/name")
    return repository


def release_page_url(repository: str, version: str) -> str:
    return f"https://github.com/{repository}/releases/tag/v{version}"


def enclosure_url(repository: str, version: str) -> str:
    return f"https://github.com/{repository}/releases/download/v{version}/{APP_NAME}-{version}.zip"


def render_appcast(
    *,
    metadata: ArchiveMetadata,
    signature: str,
    repository: str,
    published_at: datetime.datetime,
) -> str:
    version = metadata.short_version
    lines = [
        '<?xml version="1.0" encoding="utf-8"?>',
        f'<rss version="2.0" xmlns:sparkle="{SPARKLE_NAMESPACE}">',
        "  <channel>",
        f"    <title>{escape(APP_NAME)}</title>",
        f"    <link>https://github.com/{escape(repository)}/releases</link>",
        f"    <description>{escape(APP_NAME)} for macOS updates</description>",
        "    <language>en</language>",
        "    <item>",
        f"      <title>{escape(APP_NAME)} {escape(version)}</title>",
        f"      <link>{escape(release_page_url(repository, version))}</link>",
        f"      <sparkle:version>{escape(metadata.build_version)}</sparkle:version>",
        f"      <sparkle:shortVersionString>{escape(version)}</sparkle:shortVersionString>",
        f"      <sparkle:minimumSystemVersion>{escape(metadata.minimum_system_version)}</sparkle:minimumSystemVersion>",
        f"      <pubDate>{escape(email.utils.format_datetime(published_at))}</pubDate>",
        "      <enclosure"
        f" url={quoteattr(enclosure_url(repository, version))}"
        f" sparkle:edSignature={quoteattr(signature)}"
        f' length="{metadata.length}"'
        f' type="{ENCLOSURE_TYPE}"/>',
        "    </item>",
        "  </channel>",
        "</rss>",
    ]
    return "\n".join(lines) + "\n"


def generate_appcast(
    *,
    archive_path: pathlib.Path,
    signature: str,
    expected_version: str,
    repository: str = DEFAULT_REPOSITORY,
    published_at: datetime.datetime | None = None,
) -> str:
    validate_version(expected_version, "expected version")
    validate_repository(repository)
    validated_signature = validate_signature(signature)
    metadata = read_archive_metadata(archive_path)

    validate_version(metadata.short_version, "CFBundleShortVersionString")
    if metadata.short_version != expected_version:
        raise AppcastError(
            f"archive CFBundleShortVersionString {metadata.short_version!r} does not match "
            f"expected version {expected_version!r}"
        )
    if metadata.build_version != metadata.short_version:
        raise AppcastError(
            f"archive CFBundleVersion {metadata.build_version!r} does not match "
            f"CFBundleShortVersionString {metadata.short_version!r}"
        )
    expected_archive_name = f"{APP_NAME}-{expected_version}.zip"
    if archive_path.name != expected_archive_name:
        raise AppcastError(
            f"archive is named {archive_path.name!r} but the release asset must be {expected_archive_name!r}"
        )
    if metadata.length <= 0:
        raise AppcastError(f"update archive is empty: {archive_path}")

    return render_appcast(
        metadata=metadata,
        signature=validated_signature,
        repository=repository,
        published_at=published_at or datetime.datetime.now(datetime.timezone.utc),
    )


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--archive", required=True, type=pathlib.Path, help="Stapled Observe-<version>.zip update archive.")
    parser.add_argument("--signature", required=True, help="Base64 EdDSA signature printed by sign_update -p.")
    parser.add_argument("--expected-version", required=True, help="Marketing version the archive must contain.")
    parser.add_argument("--repository", default=DEFAULT_REPOSITORY, help="GitHub owner/name hosting the release assets.")
    parser.add_argument("--output", required=True, type=pathlib.Path, help="Destination appcast.xml path.")
    arguments = parser.parse_args(argv)

    try:
        document = generate_appcast(
            archive_path=arguments.archive,
            signature=arguments.signature,
            expected_version=arguments.expected_version.removeprefix("v"),
            repository=arguments.repository,
        )
    except AppcastError as error:
        print(f"ERROR: {error}", file=sys.stderr)
        return 1

    arguments.output.parent.mkdir(parents=True, exist_ok=True)
    arguments.output.write_text(document, encoding="utf-8")
    print(f"Wrote {arguments.output}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
