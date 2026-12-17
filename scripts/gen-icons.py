#!/usr/bin/env python3
"""Generate YuNote icon assets from the single brand master (brand/YuNote.png).

Outputs:
  web/src/assets/logo.png         transparent logo, 256x256
  web/public/favicon.ico          multi-size favicon (16/32/48)
  web/public/favicon-32.png
  web/public/apple-touch-icon.png 180x180, navy background
  web/public/icon-192.png         192x192, navy background
  web/public/icon-512.png         512x512, navy background
"""
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parent.parent
SRC = ROOT / "brand" / "YuNote.png"
PUBLIC = ROOT / "web" / "public"
ASSETS = ROOT / "web" / "src" / "assets"

# Bounding box of the rounded-square mark inside the 1254x1254 master.
BOX = (276, 250, 975, 975)  # left, top, right, bottom (exclusive right/bottom)
RADIUS_RATIO = 0.215
SUPERSAMPLE = 4


def rounded_mask(size: int, radius_ratio: float) -> Image.Image:
    s = size * SUPERSAMPLE
    r = int(round(s * radius_ratio))
    mask = Image.new("L", (s, s), 0)
    ImageDraw.Draw(mask).rounded_rectangle((0, 0, s - 1, s - 1), radius=r, fill=255)
    return mask.resize((size, size), Image.LANCZOS)


def main() -> None:
    src = Image.open(SRC).convert("RGB")
    icon = src.crop(BOX).resize((512, 512), Image.LANCZOS)

    # Transparent mark: keep the mint folded-note body, drop the navy plate.
    transparent = icon.convert("RGBA")
    transparent.putalpha(rounded_mask(512, RADIUS_RATIO))
    web_logo = transparent.resize((256, 256), Image.LANCZOS)
    ASSETS.mkdir(parents=True, exist_ok=True)
    PUBLIC.mkdir(parents=True, exist_ok=True)
    web_logo.save(ASSETS / "logo.png", optimize=True)

    # Favicons use the transparent mark so it sits on any browser chrome.
    transparent.resize((32, 32), Image.LANCZOS).save(PUBLIC / "favicon-32.png", optimize=True)
    ico_sizes = [(16, 16), (32, 32), (48, 48)]
    transparent.resize((48, 48), Image.LANCZOS).save(
        PUBLIC / "favicon.ico", format="ICO", sizes=ico_sizes
    )

    # App icons keep the deep navy plate from the master.
    navy = tuple(int(v) for v in np.array(src)[6, 6][:3])
    for name, size, pad_ratio in (
        ("apple-touch-icon.png", 180, 0.09),
        ("icon-192.png", 192, 0.08),
        ("icon-512.png", 512, 0.08),
    ):
        canvas = Image.new("RGB", (size, size), navy)
        inner = int(round(size * (1 - 2 * pad_ratio)))
        mark = transparent.resize((inner, inner), Image.LANCZOS)
        canvas.paste(mark, ((size - inner) // 2, (size - inner) // 2), mark)
        canvas.save(PUBLIC / name, optimize=True)

    print("icons generated:", sorted(p.name for p in PUBLIC.iterdir()), "logo.png")


if __name__ == "__main__":
    main()
