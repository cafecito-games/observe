#!/usr/bin/env python3
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

"""Package a built Observe.app bundle into a drag-to-Applications macOS .dmg.

Builds an HFS+ disk image headlessly (without launching Finder or AppleScript,
which frequently hangs on headless CI runners):
  1. Stages Observe.app, an Applications symlink to /Applications, a hidden
     .background/background.png Retina backdrop, and an optional custom volume
     icon (.VolumeIcon.icns generated via iconutil from the app's Mac icon PNGs).
  2. Writes a deterministic binary Bud1 .DS_Store configuring icon view, window
     bounds (600x400 pt), 128 pt icons, hidden toolbars/sidebars, icon
     positions for Observe.app and Applications, and a classic HFS+ Alias v2
     record pointing to .background/background.png.
  3. Converts the writable image into a compressed read-only UDZO .dmg and
     optionally signs it with codesign (Developer ID Application + --timestamp).
"""

from __future__ import annotations

import argparse
import math
import os
import pathlib
import plistlib
import shutil
import struct
import subprocess
import sys
import tempfile
from typing import Sequence

HFS_EPOCH_DELTA = 2082844800

DEFAULT_VOLUME_NAME = "Observe"
DEFAULT_WINDOW_X = 200
DEFAULT_WINDOW_Y = 120
DEFAULT_WINDOW_WIDTH = 600
DEFAULT_WINDOW_HEIGHT = 400
DEFAULT_ICON_SIZE = 128.0
DEFAULT_APP_ICON_POSITION = (175, 168)
DEFAULT_APPLICATIONS_ICON_POSITION = (425, 168)
BACKGROUND_DIR_NAME = ".background"
BACKGROUND_FILE_NAME = "background.png"

ICONSET_ENTRIES = (
    ("AppIcon-mac-16.png", "icon_16x16.png"),
    ("AppIcon-mac-32.png", "icon_16x16@2x.png"),
    ("AppIcon-mac-32.png", "icon_32x32.png"),
    ("AppIcon-mac-64.png", "icon_32x32@2x.png"),
    ("AppIcon-mac-128.png", "icon_128x128.png"),
    ("AppIcon-mac-256.png", "icon_128x128@2x.png"),
    ("AppIcon-mac-256.png", "icon_256x256.png"),
    ("AppIcon-mac-512.png", "icon_256x256@2x.png"),
    ("AppIcon-mac-512.png", "icon_512x512.png"),
    ("AppIcon.png", "icon_512x512@2x.png"),
)


def encode_dsdb_record(
    filename: str,
    code: bytes,
    data_type: bytes,
    payload: bytes,
) -> bytes:
    """Encode a single Finder DSDB B-tree record."""
    if len(code) != 4:
        raise ValueError(f"DS_Store field code must be 4 bytes, got {code!r}")
    if len(data_type) != 4:
        raise ValueError(f"DS_Store data type must be 4 bytes, got {data_type!r}")

    name_utf16 = filename.encode("utf-16-be")
    header = struct.pack(">I", len(filename)) + name_utf16 + code + data_type
    if data_type == b"blob":
        return header + struct.pack(">I", len(payload)) + payload
    if data_type in (b"type", b"long", b"shor"):
        if len(payload) != 4:
            raise ValueError(f"DS_Store {data_type!r} payload must be 4 bytes, got {len(payload)}")
        return header + payload
    if data_type == b"bool":
        if len(payload) != 1:
            raise ValueError(f"DS_Store bool payload must be 1 byte, got {len(payload)}")
        return header + payload
    raise ValueError(f"Unsupported DS_Store record type: {data_type!r}")


def build_ds_store(records: Sequence[tuple[str, bytes, bytes, bytes]]) -> bytes:
    """Serialize Finder DSDB records into a valid single-leaf Bud1 .DS_Store."""
    sorted_records = sorted(records, key=lambda record: (record[0].lower(), record[1]))
    encoded_records = [encode_dsdb_record(*record) for record in sorted_records]

    leaf_payload = struct.pack(">II", 0, len(encoded_records)) + b"".join(encoded_records)
    leaf_exponent = 12
    while (1 << leaf_exponent) < len(leaf_payload):
        leaf_exponent += 1
    leaf_size = 1 << leaf_exponent
    leaf_block = leaf_payload.ljust(leaf_size, b"\x00")

    dsdb_payload = struct.pack(">IIIII", 2, 0, len(encoded_records), 1, 0x1000)
    dsdb_exponent = 6
    dsdb_size = 1 << dsdb_exponent
    dsdb_block = dsdb_payload.ljust(dsdb_size, b"\x00")

    allocator_exponent = 11
    allocator_size = 1 << allocator_exponent
    dsdb_offset = 0x0040
    allocator_offset = 0x0800
    leaf_offset = max(0x1000, leaf_size)

    block_addresses = [
        allocator_offset | allocator_exponent,
        dsdb_offset | dsdb_exponent,
        leaf_offset | leaf_exponent,
    ] + [0] * 253

    allocator_payload = (
        struct.pack(">II", 3, 0)
        + struct.pack(">256I", *block_addresses)
        + struct.pack(">IB4sI", 1, 4, b"DSDB", 1)
        + struct.pack(">32I", *([0] * 32))
    )
    if len(allocator_payload) > allocator_size:
        raise ValueError("Bud1 allocator block exceeded allocated size")
    allocator_block = allocator_payload.ljust(allocator_size, b"\x00")

    body = bytearray(leaf_offset + leaf_size)
    body[0:32] = struct.pack(
        ">4sIII16s",
        b"Bud1",
        allocator_offset,
        allocator_size,
        allocator_offset,
        b"\x00" * 16,
    )
    body[dsdb_offset : dsdb_offset + dsdb_size] = dsdb_block
    body[allocator_offset : allocator_offset + allocator_size] = allocator_block
    body[leaf_offset : leaf_offset + leaf_size] = leaf_block

    return struct.pack(">I", 1) + bytes(body)


def build_dmg_ds_store(
    *,
    app_bundle_name: str,
    window_bounds: tuple[int, int, int, int] = (
        DEFAULT_WINDOW_X,
        DEFAULT_WINDOW_Y,
        DEFAULT_WINDOW_WIDTH,
        DEFAULT_WINDOW_HEIGHT,
    ),
    icon_size: float = DEFAULT_ICON_SIZE,
    app_position: tuple[int, int] = DEFAULT_APP_ICON_POSITION,
    applications_position: tuple[int, int] = DEFAULT_APPLICATIONS_ICON_POSITION,
    background_alias: bytes | None = None,
) -> bytes:
    """Build the .DS_Store bytes configuring a Finder drag-to-Applications DMG window."""
    origin_x, origin_y, width, height = window_bounds
    bwsp = plistlib.dumps(
        {
            "ContainerShowSidebar": False,
            "ShowPathbar": False,
            "ShowSidebar": False,
            "ShowStatusBar": False,
            "ShowTabView": False,
            "ShowToolbar": False,
            "SidebarWidth": 0,
            "WindowBounds": f"{{{{{origin_x}, {origin_y}}}, {{{width}, {height}}}}}",
        },
        fmt=plistlib.FMT_BINARY,
    )

    icvp_dict: dict[str, object] = {
        "arrangeBy": "none",
        "backgroundColorBlue": 0.969,
        "backgroundColorGreen": 0.949,
        "backgroundColorRed": 0.937,
        "backgroundType": 2 if background_alias else 1,
        "gridOffsetX": 0.0,
        "gridOffsetY": 0.0,
        "gridSpacing": 100.0,
        "iconSize": float(icon_size),
        "labelOnBottom": True,
        "showIconPreview": True,
        "showItemInfo": False,
        "textSize": 13.0,
        "viewOptionsVersion": 1,
    }
    if background_alias:
        icvp_dict["backgroundImageAlias"] = background_alias
    icvp = plistlib.dumps(icvp_dict, fmt=plistlib.FMT_BINARY)

    records: list[tuple[str, bytes, bytes, bytes]] = [
        (".", b"bwsp", b"blob", bwsp),
        (".", b"icvp", b"blob", icvp),
        (".", b"vstl", b"type", b"icnv"),
        (
            app_bundle_name,
            b"Iloc",
            b"blob",
            struct.pack(">II8s", app_position[0], app_position[1], b"\x00" * 8),
        ),
        (
            "Applications",
            b"Iloc",
            b"blob",
            struct.pack(
                ">II8s",
                applications_position[0],
                applications_position[1],
                b"\x00" * 8,
            ),
        ),
    ]
    return build_ds_store(records)


def _pack_alias_tag(tag_id: int, payload: bytes) -> bytes:
    padding = b"\x00" if len(payload) % 2 == 1 else b""
    return struct.pack(">hH", tag_id, len(payload)) + payload + padding


def build_hfs_alias_v2(
    *,
    volume_name: str,
    relative_parts: Sequence[str],
    volume_created_unix: int,
    parent_inode: int,
    file_inode: int,
    file_created_unix: int,
) -> bytes:
    """Build a classic macOS HFS+ Alias v2 record for Finder icvp.backgroundImageAlias."""
    if len(relative_parts) < 2:
        raise ValueError("relative_parts must include at least a parent folder and filename")

    volume_macroman = volume_name.encode("mac_roman")[:27]
    filename = relative_parts[-1]
    parent_name = relative_parts[-2]
    file_macroman = filename.encode("mac_roman")[:63]
    volume_created_hfs = (int(volume_created_unix) + HFS_EPOCH_DELTA) & 0xFFFFFFFF
    file_created_hfs = (int(file_created_unix) + HFS_EPOCH_DELTA) & 0xFFFFFFFF

    tags = bytearray()
    tags += _pack_alias_tag(0, parent_name.encode("mac_roman"))
    tags += _pack_alias_tag(1, struct.pack(">I", parent_inode & 0xFFFFFFFF))
    tags += _pack_alias_tag(2, ":".join([volume_name, *relative_parts]).encode("mac_roman"))
    tags += _pack_alias_tag(14, struct.pack(">H", len(filename)) + filename.encode("utf-16-be"))
    tags += _pack_alias_tag(15, struct.pack(">H", len(volume_name)) + volume_name.encode("utf-16-be"))
    tags += _pack_alias_tag(18, "/".join(relative_parts).encode("utf-8"))
    tags += _pack_alias_tag(19, f"/Volumes/{volume_name}".encode("utf-8"))
    tags += struct.pack(">hH", -1, 0)

    total_length = 150 + len(tags)
    header = struct.pack(
        ">4sHHHB27sI2sHIB63sII4s4sHHIH10s",
        b"\x00\x00\x00\x00",
        total_length,
        2,
        0,
        len(volume_macroman),
        volume_macroman.ljust(27, b"\x00"),
        volume_created_hfs,
        b"H+",
        5,
        parent_inode & 0xFFFFFFFF,
        len(file_macroman),
        file_macroman.ljust(63, b"\x00"),
        file_inode & 0xFFFFFFFF,
        file_created_hfs,
        b"\x00\x00\x00\x00",
        b"\x00\x00\x00\x00",
        0xFFFF,
        0xFFFF,
        0x00000D02,
        0,
        b"\x00" * 10,
    )
    return header + bytes(tags)


def create_hfs_alias_for_mounted_file(
    *,
    volume_name: str,
    mount_point: pathlib.Path,
    relative_parts: Sequence[str],
) -> bytes:
    """Stat a file inside a mounted HFS+ volume and return its Alias v2 record."""
    volume_stat = mount_point.stat()
    parent_stat = mount_point.joinpath(*relative_parts[:-1]).stat()
    file_stat = mount_point.joinpath(*relative_parts).stat()
    return build_hfs_alias_v2(
        volume_name=volume_name,
        relative_parts=relative_parts,
        volume_created_unix=int(getattr(volume_stat, "st_birthtime", volume_stat.st_mtime)),
        parent_inode=parent_stat.st_ino,
        file_inode=file_stat.st_ino,
        file_created_unix=int(getattr(file_stat, "st_birthtime", file_stat.st_mtime)),
    )


def compute_rw_image_size_mb(app_path: pathlib.Path, extra_paths: Sequence[pathlib.Path]) -> int:
    """Calculate a safe writable HFS+ staging image size in MiB."""
    total_bytes = 0
    for root_path in (app_path, *extra_paths):
        if not root_path.exists():
            continue
        if root_path.is_file():
            total_bytes += root_path.stat().st_size
            continue
        for current_root, _, filenames in os.walk(root_path):
            for filename in filenames:
                file_path = pathlib.Path(current_root) / filename
                try:
                    total_bytes += file_path.lstat().st_size
                except OSError:
                    continue
    # Leave generous headroom for HFS+ catalog, journal, resource forks, and .DS_Store.
    payload_mb = math.ceil(total_bytes / (1024 * 1024))
    return max(32, int(payload_mb * 1.45) + 24)


def build_volume_icns(iconset_source_dir: pathlib.Path, destination_icns: pathlib.Path) -> bool:
    """Generate a .icns file from AppIcon.appiconset PNGs using iconutil."""
    if not iconset_source_dir.is_dir():
        return False

    required_files = [iconset_source_dir / source_name for source_name, _ in ICONSET_ENTRIES]
    if not all(path.is_file() for path in required_files):
        return False

    with tempfile.TemporaryDirectory(prefix="observe-iconset-") as temp_dir:
        iconset_dir = pathlib.Path(temp_dir) / "VolumeIcon.iconset"
        iconset_dir.mkdir(parents=True, exist_ok=True)
        for source_name, target_name in ICONSET_ENTRIES:
            shutil.copyfile(iconset_source_dir / source_name, iconset_dir / target_name)

        subprocess.run(
            ["iconutil", "-c", "icns", str(iconset_dir), "-o", str(destination_icns)],
            check=True,
        )
    return destination_icns.is_file()


def detach_volume(mount_point: pathlib.Path) -> None:
    """Detach a mounted disk image volume cleanly, falling back to forced eject."""
    result = subprocess.run(
        ["hdiutil", "detach", str(mount_point)],
        capture_output=True,
        text=True,
        check=False,
    )
    if result.returncode == 0:
        return
    subprocess.run(
        ["diskutil", "eject", "force", str(mount_point)],
        capture_output=True,
        text=True,
        check=False,
    )


def package_dmg(
    *,
    app_path: pathlib.Path,
    output_dmg: pathlib.Path,
    volume_name: str = DEFAULT_VOLUME_NAME,
    background_png: pathlib.Path | None = None,
    iconset_dir: pathlib.Path | None = None,
    sign_identity: str | None = None,
) -> pathlib.Path:
    """Create a compressed read-only drag-to-Applications .dmg from an .app bundle."""
    if not app_path.is_dir() or app_path.suffix != ".app":
        raise SystemExit(f"macOS app bundle not found or invalid: {app_path}")
    if background_png is not None and not background_png.is_file():
        raise SystemExit(f"DMG background image not found: {background_png}")

    if output_dmg.is_dir():
        raise SystemExit(f"Output DMG path is an existing directory: {output_dmg}")
    output_dmg.parent.mkdir(parents=True, exist_ok=True)
    if output_dmg.exists():
        output_dmg.unlink()

    app_bundle_name = app_path.name
    extra_paths = [path for path in (background_png,) if path is not None]
    image_size_mb = compute_rw_image_size_mb(app_path, extra_paths)

    with tempfile.TemporaryDirectory(prefix="observe-dmg-build-") as temp_dir:
        temp_root = pathlib.Path(temp_dir)
        rw_dmg = temp_root / "staging.dmg"
        mount_point = temp_root / "mount"
        mount_point.mkdir(mode=0o700)

        subprocess.run(
            [
                "hdiutil",
                "create",
                "-size",
                f"{image_size_mb}m",
                "-fs",
                "HFS+",
                "-volname",
                volume_name,
                str(rw_dmg),
            ],
            check=True,
        )

        mounted = False
        try:
            subprocess.run(
                [
                    "hdiutil",
                    "attach",
                    "-nobrowse",
                    "-readwrite",
                    "-noverify",
                    "-noautoopen",
                    "-mountpoint",
                    str(mount_point),
                    str(rw_dmg),
                ],
                check=True,
            )
            mounted = True

            # Preserve all code signatures, symlinks, xattrs, and stapled tickets via ditto.
            subprocess.run(
                ["ditto", str(app_path), str(mount_point / app_bundle_name)],
                check=True,
            )
            os.symlink("/Applications", mount_point / "Applications")

            background_alias: bytes | None = None
            if background_png is not None:
                background_dir = mount_point / BACKGROUND_DIR_NAME
                background_dir.mkdir(parents=True, exist_ok=True)
                mounted_background = background_dir / BACKGROUND_FILE_NAME
                shutil.copyfile(background_png, mounted_background)
                subprocess.run(
                    ["xcrun", "SetFile", "-a", "V", str(background_dir)],
                    check=True,
                )
                background_alias = create_hfs_alias_for_mounted_file(
                    volume_name=volume_name,
                    mount_point=mount_point,
                    relative_parts=(BACKGROUND_DIR_NAME, BACKGROUND_FILE_NAME),
                )

            if iconset_dir is not None:
                volume_icns = mount_point / ".VolumeIcon.icns"
                if build_volume_icns(iconset_dir, volume_icns):
                    subprocess.run(
                        ["xcrun", "SetFile", "-a", "C", str(mount_point)],
                        check=True,
                    )

            ds_store_bytes = build_dmg_ds_store(
                app_bundle_name=app_bundle_name,
                background_alias=background_alias,
            )
            (mount_point / ".DS_Store").write_bytes(ds_store_bytes)

            # Remove Spotlight/fsevents clutter if macOS created any on the writable volume.
            for clutter in (".fseventsd", ".Trashes", ".Spotlight-V100"):
                clutter_path = mount_point / clutter
                if clutter_path.exists():
                    shutil.rmtree(clutter_path, ignore_errors=True)

            subprocess.run(["sync"], check=True)
        finally:
            if mounted:
                detach_volume(mount_point)

        subprocess.run(
            [
                "hdiutil",
                "convert",
                str(rw_dmg),
                "-format",
                "UDZO",
                "-imagekey",
                "zlib-level=9",
                "-o",
                str(output_dmg),
            ],
            check=True,
        )

    if sign_identity:
        subprocess.run(
            [
                "codesign",
                "--force",
                "--sign",
                sign_identity,
                "--timestamp",
                str(output_dmg),
            ],
            check=True,
        )
        subprocess.run(
            ["codesign", "--verify", "--verbose=2", str(output_dmg)],
            check=True,
        )

    return output_dmg


def main(argv: list[str] | None = None) -> int:
    script_dir = pathlib.Path(__file__).resolve().parent
    app_dir = script_dir.parent / "App"
    default_background = app_dir / "Resources" / "DMGBackground.png"
    default_iconset = app_dir / "Resources" / "Assets.xcassets" / "AppIcon.appiconset"

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--app",
        type=pathlib.Path,
        required=True,
        help="Path to the built .app bundle (e.g. app/.build/fastlane/Observe.app).",
    )
    parser.add_argument(
        "--output",
        type=pathlib.Path,
        required=True,
        help="Destination .dmg path (e.g. app/.build/fastlane/Observe-0.19.0.dmg).",
    )
    parser.add_argument(
        "--volume-name",
        default=DEFAULT_VOLUME_NAME,
        help=f"Mounted DMG volume name (default: {DEFAULT_VOLUME_NAME}).",
    )
    parser.add_argument(
        "--background",
        type=pathlib.Path,
        default=default_background,
        help=f"Retina background PNG path (default: {default_background}).",
    )
    parser.add_argument(
        "--no-background",
        action="store_true",
        help="Omit custom DMG background artwork.",
    )
    parser.add_argument(
        "--iconset-dir",
        type=pathlib.Path,
        default=default_iconset,
        help=f"AppIcon.appiconset directory for custom volume icon (default: {default_iconset}).",
    )
    parser.add_argument(
        "--no-volume-icon",
        action="store_true",
        help="Skip generating .VolumeIcon.icns.",
    )
    parser.add_argument(
        "--sign-identity",
        default="",
        help="Optional codesign identity (e.g. 'Developer ID Application') to sign the resulting .dmg.",
    )
    arguments = parser.parse_args(argv)

    background = None if arguments.no_background else arguments.background
    iconset = None if arguments.no_volume_icon else arguments.iconset_dir
    sign_identity = arguments.sign_identity.strip() or None

    dmg_path = package_dmg(
        app_path=arguments.app.resolve(),
        output_dmg=arguments.output.resolve(),
        volume_name=arguments.volume_name,
        background_png=background.resolve() if background is not None else None,
        iconset_dir=iconset.resolve() if iconset is not None else None,
        sign_identity=sign_identity,
    )
    print(f"Packaged DMG: {dmg_path}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
