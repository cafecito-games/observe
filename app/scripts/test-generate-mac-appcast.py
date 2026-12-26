#!/usr/bin/env python3
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

"""Cross-platform unit tests for generate-mac-appcast.py and verify-mac-appcast.py."""

from __future__ import annotations

import base64
import datetime
import hashlib
import importlib.util
import os
import pathlib
import plistlib
import subprocess
import sys
import tempfile
import unittest
import xml.etree.ElementTree as ElementTree
import zipfile

SCRIPTS_DIRECTORY = pathlib.Path(__file__).resolve().parent
APP_DIRECTORY = SCRIPTS_DIRECTORY.parent
SIGN_UPDATE_PATH = (
    APP_DIRECTORY / ".build" / "DerivedData" / "SourcePackages" / "artifacts" / "sparkle" / "Sparkle" / "bin" / "sign_update"
)


def load_module(name: str, filename: str):
    spec = importlib.util.spec_from_file_location(name, SCRIPTS_DIRECTORY / filename)
    if spec is None or spec.loader is None:
        raise RuntimeError(f"Could not load {filename}")
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


verifier = load_module("verify_mac_appcast", "verify-mac-appcast.py")
generator = verifier.generator

# RFC 8032 section 7.1, TEST 1 and TEST 2.
RFC_SEED_1 = bytes.fromhex("9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60")
RFC_PUBLIC_1 = bytes.fromhex("d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a")
RFC_SIGNATURE_1 = bytes.fromhex(
    "e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e06522490155"
    "5fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b"
)
RFC_SEED_2 = bytes.fromhex("4ccd089b28ff96da9db6c346ec114e0f5b8a319f35aba624da8cf6ed4fb8a6fb")
RFC_PUBLIC_2 = bytes.fromhex("3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c")
RFC_MESSAGE_2 = bytes.fromhex("72")
RFC_SIGNATURE_2 = bytes.fromhex(
    "92a009a9f0d4cab8720e820b5f642540a2b27b5416503f8fb3762223ebdb69da"
    "085ac1e43e15996e458f3613d0f11d8c387b2eaeb4302aeeb00d291612bb0c00"
)

PUBLISHED_AT = datetime.datetime(2026, 12, 25, 12, 0, 0, tzinfo=datetime.timezone.utc)


def compress_point(point) -> bytes:
    inverse_z = pow(point[2], verifier.FIELD_PRIME - 2, verifier.FIELD_PRIME)
    x = point[0] * inverse_z % verifier.FIELD_PRIME
    y = point[1] * inverse_z % verifier.FIELD_PRIME
    return (y | ((x & 1) << 255)).to_bytes(32, "little")


def expand_seed(seed: bytes) -> tuple[int, bytes]:
    digest = hashlib.sha512(seed).digest()
    scalar = int.from_bytes(digest[:32], "little")
    scalar &= (1 << 254) - 8
    scalar |= 1 << 254
    return scalar, digest[32:]


def public_key_for(seed: bytes) -> bytes:
    scalar, _ = expand_seed(seed)
    return compress_point(verifier._point_multiply(scalar, verifier.BASE_POINT))


def sign(seed: bytes, message: bytes) -> bytes:
    """Reference Ed25519 signer used only to produce test fixtures."""
    scalar, prefix = expand_seed(seed)
    public_key = public_key_for(seed)
    nonce = int.from_bytes(hashlib.sha512(prefix + message).digest(), "little") % verifier.GROUP_ORDER
    commitment = compress_point(verifier._point_multiply(nonce, verifier.BASE_POINT))
    challenge = (
        int.from_bytes(hashlib.sha512(commitment + public_key + message).digest(), "little") % verifier.GROUP_ORDER
    )
    response = (nonce + challenge * scalar) % verifier.GROUP_ORDER
    return commitment + response.to_bytes(32, "little")


def write_archive(
    directory: pathlib.Path,
    *,
    version: str = "0.20.0",
    build_version: str | None = None,
    public_key: bytes = RFC_PUBLIC_1,
    minimum_system_version: str | None = "26.0",
    name: str | None = None,
    include_info_plist: bool = True,
) -> pathlib.Path:
    archive_path = directory / (name or f"Observe-{version}.zip")
    info = {
        "CFBundleShortVersionString": version,
        "CFBundleVersion": build_version if build_version is not None else version,
        "SUPublicEDKey": base64.b64encode(public_key).decode("ascii"),
    }
    if minimum_system_version is not None:
        info["LSMinimumSystemVersion"] = minimum_system_version
    with zipfile.ZipFile(archive_path, "w") as archive:
        archive.writestr("Observe.app/Contents/MacOS/Observe", b"\xcf\xfa\xed\xfe observe")
        if include_info_plist:
            archive.writestr("Observe.app/Contents/Info.plist", plistlib.dumps(info))
    return archive_path


def signature_for(archive_path: pathlib.Path, seed: bytes = RFC_SEED_1) -> str:
    return base64.b64encode(sign(seed, archive_path.read_bytes())).decode("ascii")


class Ed25519VerificationTest(unittest.TestCase):
    def assert_verifies(self, public_key: bytes, message: bytes, signature: bytes) -> bool:
        digest = hashlib.sha512(signature[:32] + public_key + message)
        return verifier.ed25519_verify(public_key, digest, signature)

    def test_accepts_rfc_8032_vectors(self) -> None:
        self.assertTrue(self.assert_verifies(RFC_PUBLIC_1, b"", RFC_SIGNATURE_1))
        self.assertTrue(self.assert_verifies(RFC_PUBLIC_2, RFC_MESSAGE_2, RFC_SIGNATURE_2))

    def test_reference_signer_matches_rfc_8032_vectors(self) -> None:
        self.assertEqual(RFC_PUBLIC_1, public_key_for(RFC_SEED_1))
        self.assertEqual(RFC_SIGNATURE_1, sign(RFC_SEED_1, b""))
        self.assertEqual(RFC_SIGNATURE_2, sign(RFC_SEED_2, RFC_MESSAGE_2))

    def test_rejects_wrong_message_key_and_mutated_signature(self) -> None:
        self.assertFalse(self.assert_verifies(RFC_PUBLIC_1, b"tampered", RFC_SIGNATURE_1))
        self.assertFalse(self.assert_verifies(RFC_PUBLIC_2, b"", RFC_SIGNATURE_1))

        flipped = bytearray(RFC_SIGNATURE_1)
        flipped[40] ^= 0x01
        self.assertFalse(self.assert_verifies(RFC_PUBLIC_1, b"", bytes(flipped)))

    def test_rejects_malformed_lengths_and_non_canonical_response(self) -> None:
        self.assertFalse(self.assert_verifies(RFC_PUBLIC_1[:31], b"", RFC_SIGNATURE_1))
        self.assertFalse(self.assert_verifies(RFC_PUBLIC_1, b"", RFC_SIGNATURE_1[:63]))

        response = int.from_bytes(RFC_SIGNATURE_1[32:], "little") + verifier.GROUP_ORDER
        malleable = RFC_SIGNATURE_1[:32] + response.to_bytes(32, "little")
        self.assertFalse(self.assert_verifies(RFC_PUBLIC_1, b"", malleable))


class GenerateAppcastTest(unittest.TestCase):
    def test_generates_single_item_feed_from_archive_metadata(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            archive_path = write_archive(pathlib.Path(temporary_directory))
            signature = signature_for(archive_path)
            document = generator.generate_appcast(
                archive_path=archive_path,
                signature=signature,
                expected_version="0.20.0",
                published_at=PUBLISHED_AT,
            )

        root = ElementTree.fromstring(document)
        namespace = f"{{{generator.SPARKLE_NAMESPACE}}}"
        items = root.findall("./channel/item")
        self.assertEqual(1, len(items))
        item = items[0]
        self.assertEqual("Observe 0.20.0", item.findtext("title"))
        self.assertEqual("https://github.com/cafecito-games/observe/releases/tag/v0.20.0", item.findtext("link"))
        self.assertEqual("0.20.0", item.findtext(f"{namespace}version"))
        self.assertEqual("0.20.0", item.findtext(f"{namespace}shortVersionString"))
        self.assertEqual("26.0", item.findtext(f"{namespace}minimumSystemVersion"))
        self.assertEqual("Fri, 25 Dec 2026 12:00:00 +0000", item.findtext("pubDate"))

        enclosure = item.find("enclosure")
        self.assertIsNotNone(enclosure)
        self.assertEqual(
            "https://github.com/cafecito-games/observe/releases/download/v0.20.0/Observe-0.20.0.zip",
            enclosure.get("url"),
        )
        self.assertEqual(signature, enclosure.get(f"{namespace}edSignature"))
        self.assertEqual("application/octet-stream", enclosure.get("type"))

    def test_length_equals_archive_size(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            archive_path = write_archive(pathlib.Path(temporary_directory))
            document = generator.generate_appcast(
                archive_path=archive_path,
                signature=signature_for(archive_path),
                expected_version="0.20.0",
                published_at=PUBLISHED_AT,
            )
            expected_length = str(archive_path.stat().st_size)

        enclosure = ElementTree.fromstring(document).find("./channel/item/enclosure")
        self.assertEqual(expected_length, enclosure.get("length"))

    def assert_generation_fails(self, expected_fragment: str, **overrides) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            directory = pathlib.Path(temporary_directory)
            archive_path = overrides.pop("archive_path", None) or write_archive(
                directory, **overrides.pop("archive", {})
            )
            arguments = {
                "archive_path": archive_path,
                "signature": signature_for(archive_path) if archive_path.is_file() else "AAAA",
                "expected_version": "0.20.0",
            }
            arguments.update(overrides)
            with self.assertRaises(generator.AppcastError) as raised:
                generator.generate_appcast(**arguments)
        self.assertIn(expected_fragment, str(raised.exception))

    def test_rejects_empty_and_malformed_signatures(self) -> None:
        self.assert_generation_fails("EdDSA signature is empty", signature="   ")
        self.assert_generation_fails("not valid base64", signature="not base64!")
        self.assert_generation_fails("expected 64", signature=base64.b64encode(b"short").decode("ascii"))

    def test_rejects_missing_and_unreadable_archives(self) -> None:
        self.assert_generation_fails(
            "update archive not found",
            archive_path=pathlib.Path("/nonexistent/Observe-0.20.0.zip"),
            signature=base64.b64encode(bytes(64)).decode("ascii"),
        )
        with tempfile.TemporaryDirectory() as temporary_directory:
            not_a_zip = pathlib.Path(temporary_directory) / "Observe-0.20.0.zip"
            not_a_zip.write_bytes(b"not a zip")
            self.assert_generation_fails("not a readable zip archive", archive_path=not_a_zip)
        self.assert_generation_fails(
            "does not contain Observe.app/Contents/Info.plist",
            archive={"include_info_plist": False},
        )

    def test_rejects_malformed_and_mismatched_versions(self) -> None:
        self.assert_generation_fails("invalid expected version", expected_version="0.20.0-rc1")
        self.assert_generation_fails("invalid expected version", expected_version="latest")
        self.assert_generation_fails("does not match expected version", expected_version="0.21.0")
        self.assert_generation_fails(
            "CFBundleVersion '1' does not match",
            archive={"build_version": "1"},
        )
        self.assert_generation_fails("the release asset must be", archive={"name": "Observe.zip"})

    def test_rejects_archive_without_required_info_keys_and_bad_repository(self) -> None:
        self.assert_generation_fails("missing LSMinimumSystemVersion", archive={"minimum_system_version": None})
        self.assert_generation_fails("invalid repository", repository="not a repository")

    def test_command_line_writes_feed_and_fails_without_writing_on_error(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            directory = pathlib.Path(temporary_directory)
            archive_path = write_archive(directory)
            output_path = directory / "out" / "appcast.xml"

            exit_status = generator.main(
                [
                    "--archive", str(archive_path),
                    "--signature", signature_for(archive_path),
                    "--expected-version", "v0.20.0",
                    "--output", str(output_path),
                ]
            )
            self.assertEqual(0, exit_status)
            self.assertTrue(output_path.is_file())

            rejected_output = directory / "rejected.xml"
            exit_status = generator.main(
                [
                    "--archive", str(archive_path),
                    "--signature", "",
                    "--expected-version", "0.20.0",
                    "--output", str(rejected_output),
                ]
            )
            self.assertEqual(1, exit_status)
            self.assertFalse(rejected_output.exists())


class VerifyAppcastTest(unittest.TestCase):
    def build_release(self, directory: pathlib.Path, **archive_options) -> tuple[pathlib.Path, pathlib.Path]:
        archive_path = write_archive(directory, **archive_options)
        appcast_path = directory / "appcast.xml"
        appcast_path.write_text(
            generator.generate_appcast(
                archive_path=archive_path,
                signature=signature_for(archive_path),
                expected_version="0.20.0",
                published_at=PUBLISHED_AT,
            ),
            encoding="utf-8",
        )
        return archive_path, appcast_path

    def assert_verification_fails(self, expected_fragment: str, appcast_path, archive_path, version="0.20.0") -> None:
        with self.assertRaises(verifier.VerificationError) as raised:
            verifier.verify_appcast(appcast_path=appcast_path, archive_path=archive_path, expected_version=version)
        self.assertIn(expected_fragment, str(raised.exception))

    def test_accepts_generated_feed(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            archive_path, appcast_path = self.build_release(pathlib.Path(temporary_directory))
            verifier.verify_appcast(appcast_path=appcast_path, archive_path=archive_path, expected_version="0.20.0")
            self.assertEqual(
                0,
                verifier.main(
                    ["--appcast", str(appcast_path), "--archive", str(archive_path), "--expected-version", "v0.20.0"]
                ),
            )

    def test_rejects_archive_changed_after_signing(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            archive_path, appcast_path = self.build_release(pathlib.Path(temporary_directory))
            original = archive_path.read_bytes()

            flipped = bytearray(original)
            flipped[10] ^= 0xFF
            archive_path.write_bytes(bytes(flipped))
            with self.assertRaises(verifier.VerificationError):
                verifier.verify_appcast(
                    appcast_path=appcast_path, archive_path=archive_path, expected_version="0.20.0"
                )

            archive_path.write_bytes(original + b"\x00")
            self.assert_verification_fails("does not match archive size", appcast_path, archive_path)

    def test_rejects_signature_from_a_different_key(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            directory = pathlib.Path(temporary_directory)
            archive_path = write_archive(directory)
            appcast_path = directory / "appcast.xml"
            appcast_path.write_text(
                generator.generate_appcast(
                    archive_path=archive_path,
                    signature=signature_for(archive_path, seed=RFC_SEED_2),
                    expected_version="0.20.0",
                    published_at=PUBLISHED_AT,
                ),
                encoding="utf-8",
            )
            self.assert_verification_fails("does not verify against the archive's SUPublicEDKey", appcast_path, archive_path)

    def test_rejects_feed_edits(self) -> None:
        edits = [
            ("<sparkle:version>0.20.0<", "<sparkle:version>0.21.0<", "sparkle:version '0.21.0' does not match"),
            (
                "<sparkle:shortVersionString>0.20.0<",
                "<sparkle:shortVersionString>9.9.9<",
                "sparkle:shortVersionString '9.9.9' does not match",
            ),
            (
                "<sparkle:minimumSystemVersion>26.0<",
                "<sparkle:minimumSystemVersion>10.13<",
                "sparkle:minimumSystemVersion '10.13' does not match",
            ),
            ("releases/download/v0.20.0/", "releases/download/v0.19.0/", "enclosure url"),
            ("https://github.com/cafecito-games/observe/releases/download", "https://example.com/download", "enclosure url"),
        ]
        for original, replacement, expected_fragment in edits:
            with self.subTest(replacement=replacement), tempfile.TemporaryDirectory() as temporary_directory:
                archive_path, appcast_path = self.build_release(pathlib.Path(temporary_directory))
                document = appcast_path.read_text(encoding="utf-8")
                self.assertIn(original, document)
                appcast_path.write_text(document.replace(original, replacement), encoding="utf-8")
                self.assert_verification_fails(expected_fragment, appcast_path, archive_path)

    def test_rejects_multiple_items_malformed_xml_and_missing_feed(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            directory = pathlib.Path(temporary_directory)
            archive_path, appcast_path = self.build_release(directory)
            document = appcast_path.read_text(encoding="utf-8")

            start = document.index("    <item>")
            end = document.index("    </item>\n") + len("    </item>\n")
            appcast_path.write_text(document[:end] + document[start:end] + document[end:], encoding="utf-8")
            self.assert_verification_fails("exactly one item (found 2)", appcast_path, archive_path)

            appcast_path.write_text("<rss><channel>", encoding="utf-8")
            self.assert_verification_fails("not well-formed XML", appcast_path, archive_path)

            self.assert_verification_fails("appcast not found", directory / "absent.xml", archive_path)

    def test_rejects_unexpected_version_and_reports_failure_exit_status(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            archive_path, appcast_path = self.build_release(pathlib.Path(temporary_directory))
            self.assert_verification_fails("does not match expected version", appcast_path, archive_path, "0.21.0")
            self.assertEqual(
                1,
                verifier.main(
                    ["--appcast", str(appcast_path), "--archive", str(archive_path), "--expected-version", "0.21.0"]
                ),
            )


@unittest.skipUnless(
    sys.platform == "darwin" and os.access(SIGN_UPDATE_PATH, os.X_OK),
    "Sparkle sign_update is only available on macOS after the app's packages are resolved",
)
class SparkleInteroperabilityTest(unittest.TestCase):
    def test_verifier_accepts_signature_from_sparkle_sign_update(self) -> None:
        with tempfile.TemporaryDirectory() as temporary_directory:
            directory = pathlib.Path(temporary_directory)
            archive_path = write_archive(directory)
            key_path = directory / "ed25519.key"
            key_path.write_text(base64.b64encode(RFC_SEED_1).decode("ascii"), encoding="utf-8")
            os.chmod(key_path, 0o600)

            signature = subprocess.run(
                [str(SIGN_UPDATE_PATH), "--ed-key-file", str(key_path), "-p", str(archive_path)],
                check=True,
                capture_output=True,
                text=True,
            ).stdout.strip()
            self.assertEqual(signature_for(archive_path), signature)

            appcast_path = directory / "appcast.xml"
            appcast_path.write_text(
                generator.generate_appcast(
                    archive_path=archive_path, signature=signature, expected_version="0.20.0"
                ),
                encoding="utf-8",
            )
            verifier.verify_appcast(appcast_path=appcast_path, archive_path=archive_path, expected_version="0.20.0")


if __name__ == "__main__":
    unittest.main()
