#!/usr/bin/env python3
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

"""Generate the 1024x1024 opaque AppIcon PNG for Observe GuardTower.

Renders an SVG emblem aligned with Observe's dark-first visual palette
(deep obsidian background, telemetry blue/teal rings and pulse, amber tower
beacon) via ``rsvg-convert`` and flattens it to an opaque 8-bit sRGB PNG
(no alpha channel) as required by App Store Connect.
"""

from __future__ import annotations

import argparse
import pathlib
import subprocess
import sys
import tempfile

from PIL import Image

ICON_SIZE = 1024

ICON_SVG = """<svg xmlns="http://www.w3.org/2000/svg" width="1024" height="1024" viewBox="0 0 1024 1024">
  <defs>
    <!-- Deep obsidian dark-first backdrop matching ObserveColorPalette.dark -->
    <radialGradient id="bgGlow" cx="50%" cy="42%" r="62%">
      <stop offset="0%" stop-color="#192133" />
      <stop offset="48%" stop-color="#0E121A" />
      <stop offset="100%" stop-color="#0A0B0D" />
    </radialGradient>

    <!-- Subtle radar sweep highlight -->
    <linearGradient id="radarSweep" x1="50%" y1="42%" x2="88%" y2="14%">
      <stop offset="0%" stop-color="#9AECE0" stop-opacity="0.22" />
      <stop offset="65%" stop-color="#5B8CFF" stop-opacity="0.08" />
      <stop offset="100%" stop-color="#5B8CFF" stop-opacity="0.0" />
    </linearGradient>

    <!-- Beacon ambient halo -->
    <radialGradient id="beaconHalo" cx="50%" cy="50%" r="50%">
      <stop offset="0%" stop-color="#FFE4A3" stop-opacity="0.85" />
      <stop offset="35%" stop-color="#EBB049" stop-opacity="0.45" />
      <stop offset="72%" stop-color="#EBB049" stop-opacity="0.12" />
      <stop offset="100%" stop-color="#EBB049" stop-opacity="0.0" />
    </radialGradient>

    <!-- Beacon core gradient -->
    <radialGradient id="beaconCore" cx="46%" cy="42%" r="56%">
      <stop offset="0%" stop-color="#FFF4D1" />
      <stop offset="55%" stop-color="#EBB049" />
      <stop offset="100%" stop-color="#C8841E" />
    </radialGradient>

    <!-- Tower body metallic slate gradient -->
    <linearGradient id="towerBody" x1="0%" y1="0%" x2="100%" y2="100%">
      <stop offset="0%" stop-color="#EEF2F8" />
      <stop offset="55%" stop-color="#C5CEDB" />
      <stop offset="100%" stop-color="#8A96A8" />
    </linearGradient>

    <!-- Tower recessed shadow -->
    <linearGradient id="towerInner" x1="0%" y1="0%" x2="0%" y2="100%">
      <stop offset="0%" stop-color="#181D27" />
      <stop offset="100%" stop-color="#0D1016" />
    </linearGradient>

    <!-- Telemetry waveform gradient -->
    <linearGradient id="pulseStroke" x1="0%" y1="0%" x2="100%" y2="0%">
      <stop offset="0%" stop-color="#5B8CFF" stop-opacity="0.15" />
      <stop offset="22%" stop-color="#5B8CFF" stop-opacity="0.95" />
      <stop offset="50%" stop-color="#9AECE0" stop-opacity="1.0" />
      <stop offset="78%" stop-color="#5B8CFF" stop-opacity="0.95" />
      <stop offset="100%" stop-color="#5B8CFF" stop-opacity="0.15" />
    </linearGradient>

    <!-- Signal arc gradient -->
    <linearGradient id="signalTeal" x1="0%" y1="0%" x2="0%" y2="100%">
      <stop offset="0%" stop-color="#9AECE0" />
      <stop offset="100%" stop-color="#4CC9BA" />
    </linearGradient>
  </defs>

  <!-- Opaque full-bleed background -->
  <rect x="0" y="0" width="1024" height="1024" fill="#0A0B0D" />
  <rect x="0" y="0" width="1024" height="1024" fill="url(#bgGlow)" />

  <!-- Subtle radial crosshair lines -->
  <g stroke="#1E2430" stroke-width="2" opacity="0.65">
    <line x1="512" y1="64" x2="512" y2="960" />
    <line x1="64" y1="388" x2="960" y2="388" />
  </g>

  <!-- Concentric radar rings centered on the beacon (cy=388, clean top margin) -->
  <g fill="none" stroke-linecap="round">
    <circle cx="512" cy="388" r="336" stroke="#222A3B" stroke-width="4" />
    <circle cx="512" cy="388" r="256" stroke="#28344B" stroke-width="4.5" stroke-dasharray="14 14" opacity="0.85" />
    <circle cx="512" cy="388" r="176" stroke="#2E3F5E" stroke-width="5" />
  </g>

  <!-- Subtle radar sweep wedge aligned exactly to outer ring r=336 -->
  <path d="M 512 388 L 512 52 A 336 336 0 0 1 813 239 Z" fill="url(#radarSweep)" />

  <!-- Left & right broadcast signal arcs emitted from the beacon -->
  <g fill="none" stroke="url(#signalTeal)" stroke-linecap="round">
    <!-- Inner arcs (r = 128) -->
    <path d="M 412 308 A 128 128 0 0 0 412 468" stroke-width="18" opacity="0.96" />
    <path d="M 612 308 A 128 128 0 0 1 612 468" stroke-width="18" opacity="0.96" />
    <!-- Outer arcs (r = 212) -->
    <path d="M 346 256 A 212 212 0 0 0 346 520" stroke-width="16" opacity="0.72" />
    <path d="M 678 256 A 212 212 0 0 1 678 520" stroke-width="16" opacity="0.72" />
    <!-- Far arcs (r = 296) -->
    <path d="M 280 206 A 296 296 0 0 0 280 570" stroke-width="12" opacity="0.38" />
    <path d="M 744 206 A 296 296 0 0 1 744 570" stroke-width="12" opacity="0.38" />
  </g>

  <!-- Beacon ambient glow -->
  <circle cx="512" cy="388" r="154" fill="url(#beaconHalo)" />

  <!-- GuardTower architectural silhouette -->
  <g>
    <!-- Upper beacon roof cap -->
    <polygon points="512,272 594,324 430,324" fill="url(#towerBody)" />
    <rect x="418" y="320" width="188" height="22" rx="11" fill="url(#towerBody)" />

    <!-- Observation lantern pillars -->
    <rect x="434" y="338" width="20" height="106" rx="6" fill="#C9D3E0" />
    <rect x="570" y="338" width="20" height="106" rx="6" fill="#9AA7BA" />

    <!-- Observation deck platform -->
    <rect x="396" y="440" width="232" height="32" rx="14" fill="url(#towerBody)" />
    <rect x="420" y="472" width="184" height="18" rx="6" fill="#7D8A9E" />

    <!-- Tapered tower shaft -->
    <polygon points="434,490 590,490 634,740 390,740" fill="url(#towerBody)" />

    <!-- Recessed architectural slits / structural ribs -->
    <polygon points="468,516 556,516 582,740 442,740" fill="url(#towerInner)" />
    <!-- Central vertical spine -->
    <rect x="502" y="516" width="20" height="224" fill="#2A3342" />
    <!-- Horizontal structural cross-braces -->
    <rect x="458" y="586" width="108" height="15" rx="4" fill="#323D50" />
    <rect x="448" y="656" width="128" height="15" rx="4" fill="#323D50" />

    <!-- Subtle luminous teal status indicator window -->
    <rect x="488" y="534" width="48" height="15" rx="7.5" fill="#9AECE0" opacity="0.92" />

    <!-- Grounding base pedestal -->
    <rect x="348" y="736" width="328" height="30" rx="14" fill="url(#towerBody)" />
  </g>

  <!-- Amber guard beacon core inside the observation lantern -->
  <circle cx="512" cy="388" r="46" fill="url(#beaconCore)" />
  <circle cx="512" cy="388" r="18" fill="#FFF9E6" opacity="0.92" />

  <!-- Telemetry pulse waveform along the lower horizon with clean breathing room -->
  <path
    d="M 148 866 L 352 866 L 388 866 L 416 830 L 446 898 L 480 812 L 512 888 L 546 838 L 574 866 L 672 866 L 876 866"
    fill="none"
    stroke="url(#pulseStroke)"
    stroke-width="14"
    stroke-linecap="round"
    stroke-linejoin="round"
  />
  <!-- Small amber accent node on the waveform peak -->
  <circle cx="480" cy="812" r="11" fill="#EBB049" />
</svg>
"""


def render_icon(output_path: pathlib.Path) -> None:
    output_path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = pathlib.Path(tmpdir)
        svg_path = tmp / "AppIcon.svg"
        rgba_path = tmp / "AppIcon-rgba.png"
        svg_path.write_text(ICON_SVG, encoding="utf-8")

        subprocess.run(
            [
                "rsvg-convert",
                "-w",
                str(ICON_SIZE),
                "-h",
                str(ICON_SIZE),
                "-o",
                str(rgba_path),
                str(svg_path),
            ],
            check=True,
        )

        # Composite onto opaque #0A0B0D obsidian background so the output PNG
        # has RGB mode (no alpha channel), as required by App Store Connect.
        with Image.open(rgba_path) as img:
            rgba = img.convert("RGBA")
            background = Image.new("RGBA", (ICON_SIZE, ICON_SIZE), (10, 11, 13, 255))
            composited = Image.alpha_composite(background, rgba).convert("RGB")
            composited.save(output_path, format="PNG", optimize=True)

    with Image.open(output_path) as verified:
        if verified.size != (ICON_SIZE, ICON_SIZE):
            raise RuntimeError(f"Expected {ICON_SIZE}x{ICON_SIZE}, got {verified.size}")
        if verified.mode != "RGB":
            raise RuntimeError(f"Expected opaque RGB PNG, got mode {verified.mode}")


def main() -> int:
    repo_root = pathlib.Path(__file__).resolve().parents[2]
    default_out = (
        repo_root
        / "ios"
        / "App"
        / "Resources"
        / "Assets.xcassets"
        / "AppIcon.appiconset"
        / "AppIcon.png"
    )
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--output",
        type=pathlib.Path,
        default=default_out,
        help=f"Output PNG path (default: {default_out})",
    )
    args = parser.parse_args()
    render_icon(args.output)
    print(f"Generated opaque {ICON_SIZE}x{ICON_SIZE} AppIcon at {args.output}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
