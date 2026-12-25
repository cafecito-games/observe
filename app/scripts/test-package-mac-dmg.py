#!/usr/bin/env python3
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

"""Cross-platform unit tests for app/scripts/package-mac-dmg.py."""

from __future__ import annotations

import importlib.util
import pathlib
import plistlib
import struct
import sys
import tempfile
import unittest

SCRIPT_PATH = pathlib.Path(__file__).resolve().parent / "package-mac-dmg.py"


def load_module():
    spec = importlib.util.spec_from_file_location("package_mac_dmg", SCRIPT_PATH)
    if spec is None or spec.loader is None:
        raise RuntimeError(f"Could not load {SCRIPT_PATH}")
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


def parse_bud1_records(data: bytes) -> dict[tuple[str, bytes], tuple[bytes, bytes]]:
    """Minimal independent Bud1 .DS_Store parser to verify binary invariants."""
    assert struct.unpack(">I", data[0:4])[0] == 1
    body = data[4:]
    magic, alloc_offset, alloc_size, alloc_offset_copy = struct.unpack(">4sIII", body[0:16])
    assert magic == b"Bud1"
    assert alloc_offset == alloc_offset_copy
    assert alloc_size > 0

    alloc = body[alloc_offset : alloc_offset + alloc_size]
    block_count, _ = struct.unpack(">II", alloc[0:8])
    assert block_count == 3
    addresses = struct.unpack(">256I", alloc[8 : 8 + 1024])
    toc_offset = 8 + 1024
    toc_count = struct.unpack(">I", alloc[toc_offset : toc_offset + 4])[0]
    assert toc_count == 1
    name_len = alloc[toc_offset + 4]
    toc_name = alloc[toc_offset + 5 : toc_offset + 5 + name_len]
    assert toc_name == b"DSDB"
    dsdb_block_id = struct.unpack(">I", alloc[toc_offset + 5 + name_len : toc_offset + 9 + name_len])[0]

    def slice_block(block_id: int) -> bytes:
        address = addresses[block_id]
        exponent = address & 0x1F
        offset = address & ~0x1F
        size = 1 << exponent
        assert offset % size == 0, f"block {block_id} offset {offset:#x} not aligned to {size:#x}"
        return body[offset : offset + size]

    dsdb = slice_block(dsdb_block_id)
    root_node_id, levels, record_count, node_count, page_size = struct.unpack(">IIIII", dsdb[0:20])
    assert levels == 0
    assert node_count == 1
    assert page_size == 0x1000

    leaf = slice_block(root_node_id)
    next_id, leaf_count = struct.unpack(">II", leaf[0:8])
    assert next_id == 0
    assert leaf_count == record_count

    cursor = 8
    parsed: dict[tuple[str, bytes], tuple[bytes, bytes]] = {}
    previous_key: tuple[str, bytes] | None = None
    for _ in range(leaf_count):
        char_count = struct.unpack(">I", leaf[cursor : cursor + 4])[0]
        cursor += 4
        name = leaf[cursor : cursor + char_count * 2].decode("utf-16-be")
        cursor += char_count * 2
        code = leaf[cursor : cursor + 4]
        cursor += 4
        data_type = leaf[cursor : cursor + 4]
        cursor += 4
        if data_type == b"blob":
            blob_len = struct.unpack(">I", leaf[cursor : cursor + 4])[0]
            cursor += 4
            payload = leaf[cursor : cursor + blob_len]
            cursor += blob_len
        elif data_type in (b"type", b"long", b"shor"):
            payload = leaf[cursor : cursor + 4]
            cursor += 4
        elif data_type == b"bool":
            payload = leaf[cursor : cursor + 1]
            cursor += 1
        else:
            raise AssertionError(f"unexpected type {data_type!r}")

        sort_key = (name.lower(), code)
        if previous_key is not None:
            assert sort_key >= previous_key, f"records out of Bud1 sort order: {sort_key} < {previous_key}"
        previous_key = sort_key
        parsed[(name, code)] = (data_type, payload)

    return parsed


class PackageMacDMGTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.module = load_module()

    def test_ds_store_encodes_layout_icons_and_background_alias(self) -> None:
        fake_alias = b"alias-test-bytes"
        raw = self.module.build_dmg_ds_store(
            app_bundle_name="Observe.app",
            window_bounds=(200, 120, 600, 400),
            icon_size=128.0,
            app_position=(175, 168),
            applications_position=(425, 168),
            background_alias=fake_alias,
        )

        records = parse_bud1_records(raw)
        self.assertEqual(records[(".", b"vstl")], (b"type", b"icnv"))

        bwsp_type, bwsp_blob = records[(".", b"bwsp")]
        self.assertEqual(bwsp_type, b"blob")
        bwsp = plistlib.loads(bwsp_blob)
        self.assertEqual(bwsp["WindowBounds"], "{{200, 120}, {600, 400}}")
        self.assertFalse(bwsp["ShowSidebar"])
        self.assertFalse(bwsp["ShowToolbar"])
        self.assertFalse(bwsp["ShowStatusBar"])
        self.assertFalse(bwsp["ShowPathbar"])

        icvp_type, icvp_blob = records[(".", b"icvp")]
        self.assertEqual(icvp_type, b"blob")
        icvp = plistlib.loads(icvp_blob)
        self.assertEqual(icvp["backgroundType"], 2)
        self.assertEqual(icvp["backgroundImageAlias"], fake_alias)
        self.assertEqual(icvp["iconSize"], 128.0)
        self.assertTrue(icvp["labelOnBottom"])

        app_type, app_loc = records[("Observe.app", b"Iloc")]
        self.assertEqual(app_type, b"blob")
        self.assertEqual(struct.unpack(">II", app_loc[:8]), (175, 168))

        apps_type, apps_loc = records[("Applications", b"Iloc")]
        self.assertEqual(apps_type, b"blob")
        self.assertEqual(struct.unpack(">II", apps_loc[:8]), (425, 168))

    def test_hfs_alias_v2_encodes_header_and_paths(self) -> None:
        alias = self.module.build_hfs_alias_v2(
            volume_name="Observe",
            relative_parts=(".background", "background.png"),
            volume_created_unix=1700000000,
            parent_inode=42,
            file_inode=99,
            file_created_unix=1700000001,
        )
        record_size, version, kind = struct.unpack(">HHH", alias[4:10])
        self.assertEqual(record_size, len(alias))
        self.assertEqual(version, 2)
        self.assertEqual(kind, 0)
        self.assertIn(b"Observe:.background:background.png", alias)
        self.assertIn(b".background/background.png", alias)
        self.assertIn(b"/Volumes/Observe", alias)
        self.assertTrue(alias.endswith(struct.pack(">hH", -1, 0)))

    def test_ds_store_without_background_falls_back_to_solid_color(self) -> None:
        raw = self.module.build_dmg_ds_store(
            app_bundle_name="Observe.app",
            background_alias=None,
        )
        records = parse_bud1_records(raw)
        icvp = plistlib.loads(records[(".", b"icvp")][1])
        self.assertEqual(icvp["backgroundType"], 1)
        self.assertNotIn("backgroundImageAlias", icvp)

    def test_ds_store_scales_leaf_block_for_large_bookmark_payloads(self) -> None:
        large_alias = b"B" * 6000
        raw = self.module.build_dmg_ds_store(
            app_bundle_name="Observe.app",
            background_alias=large_alias,
        )
        records = parse_bud1_records(raw)
        icvp = plistlib.loads(records[(".", b"icvp")][1])
        self.assertEqual(icvp["backgroundImageAlias"], large_alias)

    def test_compute_rw_image_size_has_safe_floor_and_headroom(self) -> None:
        with tempfile.TemporaryDirectory() as temp_dir:
            root = pathlib.Path(temp_dir)
            app_dir = root / "Observe.app"
            (app_dir / "Contents").mkdir(parents=True)
            (app_dir / "Contents" / "blob").write_bytes(b"\x00" * (1024 * 1024))
            size_mb = self.module.compute_rw_image_size_mb(app_dir, [])
            self.assertGreaterEqual(size_mb, 32)

    def test_committed_dmg_background_exists_and_is_png(self) -> None:
        bg_path = SCRIPT_PATH.parent.parent / "App" / "Resources" / "DMGBackground.png"
        self.assertTrue(bg_path.is_file(), f"Missing committed DMG background at {bg_path}")
        header = bg_path.read_bytes()[:8]
        self.assertEqual(header, b"\x89PNG\r\n\x1a\n")


if __name__ == "__main__":
    unittest.main()
