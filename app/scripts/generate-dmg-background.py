#!/usr/bin/env python3
# Copyright (c) 2026 Cafecito Games LLC
# SPDX-License-Identifier: MIT

"""Generate the 2x Retina DMG installer background PNG for Observe for macOS.

Renders a crisp frosted-platinum backdrop aligned with macOS Finder's dark icon
labels (which Finder uses for picture-backed DMG windows across macOS
appearances), accented with Observe's concentric radar geometry and signature
blue-to-teal directional arrow guiding the user to drag ``Observe.app`` into
``Applications``.

Output dimensions are 1200x800 pixels (600x400 pt at 144 DPI) so macOS Finder
displays the image at native 2x Retina sharpness inside the 600x400 DMG window.
"""

from __future__ import annotations

import argparse
import pathlib
import subprocess
import sys
import tempfile

from PIL import Image

WINDOW_WIDTH_PT = 600
WINDOW_HEIGHT_PT = 400
SCALE = 2
IMAGE_WIDTH_PX = WINDOW_WIDTH_PT * SCALE
IMAGE_HEIGHT_PX = WINDOW_HEIGHT_PT * SCALE
IMAGE_DPI = 72 * SCALE

# Icon centers in Finder points (scaled by SCALE in the SVG below):
#   Observe.app   -> (175, 168) pt -> (350, 336) px
#   Applications  -> (425, 168) pt -> (850, 336) px
BACKGROUND_SVG = f"""<svg xmlns="http://www.w3.org/2000/svg" width="{IMAGE_WIDTH_PX}" height="{IMAGE_HEIGHT_PX}" viewBox="0 0 {IMAGE_WIDTH_PX} {IMAGE_HEIGHT_PX}">
  <defs>
    <!-- Refined cool-platinum backdrop so Finder's dark icon labels stay high-contrast -->
    <radialGradient id="bgGlow" cx="50%" cy="40%" r="72%">
      <stop offset="0%" stop-color="#FAFBFD" />
      <stop offset="58%" stop-color="#F1F4F9" />
      <stop offset="100%" stop-color="#E6EBF3" />
    </radialGradient>

    <!-- Subtle ambient pool behind Observe.app -->
    <radialGradient id="leftGlow" cx="50%" cy="50%" r="50%">
      <stop offset="0%" stop-color="#4A77F5" stop-opacity="0.10" />
      <stop offset="70%" stop-color="#4A77F5" stop-opacity="0.02" />
      <stop offset="100%" stop-color="#4A77F5" stop-opacity="0.0" />
    </radialGradient>

    <!-- Subtle ambient pool behind Applications -->
    <radialGradient id="rightGlow" cx="50%" cy="50%" r="50%">
      <stop offset="0%" stop-color="#2BB5A6" stop-opacity="0.10" />
      <stop offset="70%" stop-color="#2BB5A6" stop-opacity="0.02" />
      <stop offset="100%" stop-color="#2BB5A6" stop-opacity="0.0" />
    </radialGradient>

    <!-- Telemetry blue-to-teal arrow gradient (userSpaceOnUse so horizontal lines render cleanly) -->
    <linearGradient id="arrowGradient" gradientUnits="userSpaceOnUse" x1="530" y1="336" x2="670" y2="336">
      <stop offset="0%" stop-color="#4A77F5" stop-opacity="0.88" />
      <stop offset="55%" stop-color="#3798D6" stop-opacity="0.96" />
      <stop offset="100%" stop-color="#25B0A0" stop-opacity="1.0" />
    </linearGradient>
  </defs>

  <!-- Opaque full-bleed backdrop -->
  <rect x="0" y="0" width="{IMAGE_WIDTH_PX}" height="{IMAGE_HEIGHT_PX}" fill="#EFF2F7" />
  <rect x="0" y="0" width="{IMAGE_WIDTH_PX}" height="{IMAGE_HEIGHT_PX}" fill="url(#bgGlow)" />

  <!-- Subtle concentric radar rings echoing the GuardTower emblem -->
  <g fill="none" stroke-linecap="round">
    <circle cx="600" cy="336" r="186" stroke="#D3DCEB" stroke-width="2" opacity="0.65" />
    <circle cx="600" cy="336" r="316" stroke="#CBD6E8" stroke-width="2" stroke-dasharray="10 12" opacity="0.55" />
    <circle cx="600" cy="336" r="452" stroke="#D7DFEC" stroke-width="2" opacity="0.45" />
  </g>

  <!-- Soft ambient pools behind icon positions -->
  <circle cx="350" cy="336" r="158" fill="url(#leftGlow)" />
  <circle cx="850" cy="336" r="158" fill="url(#rightGlow)" />

  <!-- Clean dashed drop-target frame generously enclosing Applications icon and label -->
  <rect
    x="708"
    y="204"
    width="284"
    height="336"
    rx="38"
    fill="#FFFFFF"
    fill-opacity="0.58"
    stroke="#BAC7DC"
    stroke-width="2.5"
    stroke-dasharray="10 9"
  />

  <!-- Center directional arrow (Observe -> Applications) -->
  <g fill="none" stroke="url(#arrowGradient)" stroke-linecap="round" stroke-linejoin="round">
    <line x1="534" y1="336" x2="662" y2="336" stroke-width="7" />
    <path d="M 632 306 L 664 336 L 632 366" stroke-width="7" />
  </g>

  <!-- Header title and concise install instruction (stays visible even with Path/Status bars on) -->
  <g text-anchor="middle" font-family="-apple-system, BlinkMacSystemFont, 'SF Pro Display', 'Helvetica Neue', sans-serif">
    <text
      x="600"
      y="84"
      font-size="34"
      font-weight="600"
      letter-spacing="0.2"
      fill="#111827"
    >Install Observe</text>
    <text
      x="600"
      y="124"
      font-size="22"
      font-weight="400"
      letter-spacing="0.1"
      fill="#5B677B"
    >Drag Observe into Applications</text>
  </g>
</svg>
"""


def render_background(output_path: pathlib.Path) -> None:
    """Render the SVG backdrop via rsvg-convert and write an opaque 144-DPI PNG."""
    output_path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="observe-dmg-bg-") as temp_dir:
        temp_root = pathlib.Path(temp_dir)
        svg_path = temp_root / "background.svg"
        raw_png = temp_root / "raw.png"
        svg_path.write_text(BACKGROUND_SVG, encoding="utf-8")

        subprocess.run(
            [
                "rsvg-convert",
                "-w",
                str(IMAGE_WIDTH_PX),
                "-h",
                str(IMAGE_HEIGHT_PX),
                "-o",
                str(raw_png),
                str(svg_path),
            ],
            check=True,
        )

        with Image.open(raw_png) as image:
            rgba = image.convert("RGBA")
            flattened = Image.new("RGB", (IMAGE_WIDTH_PX, IMAGE_HEIGHT_PX), (239, 242, 247))
            flattened.paste(rgba, mask=rgba.split()[3])
            flattened.save(
                output_path,
                format="PNG",
                optimize=True,
                dpi=(IMAGE_DPI, IMAGE_DPI),
            )


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    default_output = (
        pathlib.Path(__file__).resolve().parent.parent
        / "App"
        / "Resources"
        / "DMGBackground.png"
    )
    parser.add_argument(
        "--output",
        type=pathlib.Path,
        default=default_output,
        help=f"Destination PNG path (default: {default_output})",
    )
    arguments = parser.parse_args(argv)
    render_background(arguments.output)
    print(f"Generated {arguments.output} ({IMAGE_WIDTH_PX}x{IMAGE_HEIGHT_PX} @ {IMAGE_DPI} DPI)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
