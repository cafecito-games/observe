#!/usr/bin/env python3
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

"""Verifies a Sparkle appcast against the update archive it describes.

Runs without any signing secret: the EdDSA signature in the feed is checked
against the SUPublicEDKey embedded in the archive's own Observe.app, which is
the key an installed build will use. Also checks that the feed holds exactly
one item, that its versions match the archive's Info.plist, that the enclosure
URL is the release asset URL for that version, and that the declared length is
the archive's byte length.

Usage:
    app/scripts/verify-mac-appcast.py \
        --appcast appcast.xml \
        --archive Observe-0.20.0.zip \
        --expected-version 0.20.0
"""

from __future__ import annotations

import argparse
import base64
import binascii
import hashlib
import importlib.util
import pathlib
import sys
import xml.etree.ElementTree as ElementTree

GENERATOR_PATH = pathlib.Path(__file__).resolve().parent / "generate-mac-appcast.py"


def load_generator():
    spec = importlib.util.spec_from_file_location("generate_mac_appcast", GENERATOR_PATH)
    if spec is None or spec.loader is None:
        raise RuntimeError(f"Could not load {GENERATOR_PATH}")
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


generator = load_generator()


class VerificationError(Exception):
    """Raised when the appcast does not faithfully describe the archive."""


# Ed25519 verification per RFC 8032 section 5.1.7. Verification handles only
# public data, so a plain big-integer implementation is sufficient and keeps
# this check free of third-party packages on the clean verification runner.
FIELD_PRIME = 2**255 - 19
GROUP_ORDER = 2**252 + 27742317777372353535851937790883648493
CURVE_D = (-121665 * pow(121666, FIELD_PRIME - 2, FIELD_PRIME)) % FIELD_PRIME
SQRT_MINUS_ONE = pow(2, (FIELD_PRIME - 1) // 4, FIELD_PRIME)

Point = tuple[int, int, int, int]


def _point_add(first: Point, second: Point) -> Point:
    a = (first[1] - first[0]) * (second[1] - second[0]) % FIELD_PRIME
    b = (first[1] + first[0]) * (second[1] + second[0]) % FIELD_PRIME
    c = 2 * first[3] * second[3] * CURVE_D % FIELD_PRIME
    d = 2 * first[2] * second[2] % FIELD_PRIME
    e, f, g, h = b - a, d - c, d + c, b + a
    return (e * f % FIELD_PRIME, g * h % FIELD_PRIME, f * g % FIELD_PRIME, e * h % FIELD_PRIME)


def _point_multiply(scalar: int, point: Point) -> Point:
    result: Point = (0, 1, 1, 0)
    while scalar > 0:
        if scalar & 1:
            result = _point_add(result, point)
        point = _point_add(point, point)
        scalar >>= 1
    return result


def _points_equal(first: Point, second: Point) -> bool:
    if (first[0] * second[2] - second[0] * first[2]) % FIELD_PRIME != 0:
        return False
    return (first[1] * second[2] - second[1] * first[2]) % FIELD_PRIME == 0


def _recover_x(y: int, sign: int) -> int | None:
    if y >= FIELD_PRIME:
        return None
    x_squared = (y * y - 1) * pow(CURVE_D * y * y + 1, FIELD_PRIME - 2, FIELD_PRIME) % FIELD_PRIME
    if x_squared == 0:
        return None if sign else 0
    x = pow(x_squared, (FIELD_PRIME + 3) // 8, FIELD_PRIME)
    if (x * x - x_squared) % FIELD_PRIME != 0:
        x = x * SQRT_MINUS_ONE % FIELD_PRIME
    if (x * x - x_squared) % FIELD_PRIME != 0:
        return None
    if (x & 1) != sign:
        x = FIELD_PRIME - x
    return x


def _decompress_point(encoded: bytes) -> Point | None:
    if len(encoded) != 32:
        return None
    y = int.from_bytes(encoded, "little")
    sign = y >> 255
    y &= (1 << 255) - 1
    x = _recover_x(y, sign)
    if x is None:
        return None
    return (x, y, 1, x * y % FIELD_PRIME)


_BASE_Y = 4 * pow(5, FIELD_PRIME - 2, FIELD_PRIME) % FIELD_PRIME
_BASE_X = _recover_x(_BASE_Y, 0)
assert _BASE_X is not None
BASE_POINT: Point = (_BASE_X, _BASE_Y, 1, _BASE_X * _BASE_Y % FIELD_PRIME)


def ed25519_verify(public_key: bytes, message_digest_input: "hashlib._Hash", signature: bytes) -> bool:
    """Verifies `signature` where `message_digest_input` is SHA-512 primed with R || A || message."""
    if len(public_key) != 32 or len(signature) != 64:
        return False
    public_point = _decompress_point(public_key)
    commitment_point = _decompress_point(signature[:32])
    if public_point is None or commitment_point is None:
        return False
    response = int.from_bytes(signature[32:], "little")
    if response >= GROUP_ORDER:
        return False
    challenge = int.from_bytes(message_digest_input.digest(), "little") % GROUP_ORDER
    left = _point_multiply(response, BASE_POINT)
    right = _point_add(commitment_point, _point_multiply(challenge, public_point))
    return _points_equal(left, right)


def verify_file_signature(public_key: bytes, file_path: pathlib.Path, signature: bytes) -> bool:
    digest = hashlib.sha512()
    digest.update(signature[:32])
    digest.update(public_key)
    with open(file_path, "rb") as file_handle:
        for chunk in iter(lambda: file_handle.read(1 << 20), b""):
            digest.update(chunk)
    return ed25519_verify(public_key, digest, signature)


def decode_base64(value: str, label: str, expected_length: int) -> bytes:
    try:
        decoded = base64.b64decode(value.strip(), validate=True)
    except (binascii.Error, ValueError) as error:
        raise VerificationError(f"{label} is not valid base64: {error}") from error
    if len(decoded) != expected_length:
        raise VerificationError(f"{label} decodes to {len(decoded)} bytes, expected {expected_length}")
    return decoded


def verify_appcast(
    *,
    appcast_path: pathlib.Path,
    archive_path: pathlib.Path,
    expected_version: str,
    repository: str = generator.DEFAULT_REPOSITORY,
) -> None:
    if not appcast_path.is_file():
        raise VerificationError(f"appcast not found: {appcast_path}")

    try:
        metadata = generator.read_archive_metadata(archive_path)
    except generator.AppcastError as error:
        raise VerificationError(str(error)) from error

    try:
        root = ElementTree.parse(appcast_path).getroot()
    except ElementTree.ParseError as error:
        raise VerificationError(f"{appcast_path} is not well-formed XML: {error}") from error

    namespace = f"{{{generator.SPARKLE_NAMESPACE}}}"
    items = root.findall("./channel/item")
    if root.tag != "rss" or len(items) != 1:
        raise VerificationError(f"{appcast_path} must be an rss feed with exactly one item (found {len(items)})")
    item = items[0]

    def item_text(tag: str) -> str:
        element = item.find(tag)
        return (element.text or "").strip() if element is not None else ""

    feed_build_version = item_text(f"{namespace}version")
    feed_short_version = item_text(f"{namespace}shortVersionString")
    feed_minimum_system = item_text(f"{namespace}minimumSystemVersion")

    if metadata.short_version != expected_version:
        raise VerificationError(
            f"archive CFBundleShortVersionString {metadata.short_version!r} does not match "
            f"expected version {expected_version!r}"
        )
    if metadata.build_version != metadata.short_version:
        raise VerificationError(
            f"archive CFBundleVersion {metadata.build_version!r} does not match "
            f"CFBundleShortVersionString {metadata.short_version!r}"
        )
    if feed_build_version != metadata.build_version:
        raise VerificationError(
            f"appcast sparkle:version {feed_build_version!r} does not match archive CFBundleVersion "
            f"{metadata.build_version!r}"
        )
    if feed_short_version != metadata.short_version:
        raise VerificationError(
            f"appcast sparkle:shortVersionString {feed_short_version!r} does not match archive "
            f"CFBundleShortVersionString {metadata.short_version!r}"
        )
    if feed_minimum_system != metadata.minimum_system_version:
        raise VerificationError(
            f"appcast sparkle:minimumSystemVersion {feed_minimum_system!r} does not match archive "
            f"LSMinimumSystemVersion {metadata.minimum_system_version!r}"
        )

    enclosures = item.findall("enclosure")
    if len(enclosures) != 1:
        raise VerificationError(f"appcast item must have exactly one enclosure (found {len(enclosures)})")
    enclosure = enclosures[0]

    expected_url = generator.enclosure_url(repository, expected_version)
    if enclosure.get("url") != expected_url:
        raise VerificationError(f"enclosure url {enclosure.get('url')!r} does not match {expected_url!r}")
    if enclosure.get("length") != str(metadata.length):
        raise VerificationError(
            f"enclosure length {enclosure.get('length')!r} does not match archive size {metadata.length}"
        )

    signature = decode_base64(enclosure.get(f"{namespace}edSignature") or "", "enclosure sparkle:edSignature", 64)
    public_key = decode_base64(metadata.public_key, "archive SUPublicEDKey", 32)
    if not verify_file_signature(public_key, archive_path, signature):
        raise VerificationError(
            "enclosure sparkle:edSignature does not verify against the archive's SUPublicEDKey"
        )


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--appcast", required=True, type=pathlib.Path)
    parser.add_argument("--archive", required=True, type=pathlib.Path)
    parser.add_argument("--expected-version", required=True)
    parser.add_argument("--repository", default=generator.DEFAULT_REPOSITORY)
    arguments = parser.parse_args(argv)

    expected_version = arguments.expected_version.removeprefix("v")
    try:
        verify_appcast(
            appcast_path=arguments.appcast,
            archive_path=arguments.archive,
            expected_version=expected_version,
            repository=arguments.repository,
        )
    except VerificationError as error:
        print(f"ERROR: {error}", file=sys.stderr)
        return 1

    print(f"PASS: {arguments.appcast} describes {arguments.archive.name} ({expected_version}) with a valid EdDSA signature")
    return 0


if __name__ == "__main__":
    sys.exit(main())
