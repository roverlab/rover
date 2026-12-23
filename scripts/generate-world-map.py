"""Regenerate the transparent dashboard maps: python scripts/generate-world-map.py (Pillow 12.3)."""

import json
from pathlib import Path

from PIL import Image, ImageChops, ImageDraw

# Normalized Natural Earth projection of world-atlas land-110m, split at ±180°.
# Keep the source geometry outside the embedded UI and TSX bundle.
scripts = Path(__file__).resolve().parent
rings = json.loads((scripts / 'world-map-rings.json').read_text(encoding='utf-8'))
width, height = 459, 236  # 2x the 118-point view, aspect 1.9434 rounded to pixels
scale = 4
size = width * scale, height * scale
land_mask = Image.new('1', size)
edge_mask = Image.new('1', size)
outline = ImageDraw.Draw(edge_mask)
for ring in rings:
    points = [(round(x * size[0]), round(y * size[1])) for x, y in zip(ring[::2], ring[1::2])]
    # Match the original even-odd fill, including inland bodies of water.
    polygon = Image.new('1', size)
    ImageDraw.Draw(polygon).polygon(points, fill=1)
    land_mask = ImageChops.logical_xor(land_mask, polygon)
    outline.line(points + [points[0]], fill=1, width=round(0.6 * 2 * scale), joint='curve')

for theme, land, edge in [('light', '#dfe6ee', '#c4cdd8'), ('dark', '#2d3a4f', '#1e293b')]:
    image = Image.new('RGBA', size)
    image.paste(land, mask=land_mask)
    image.paste(edge, mask=edge_mask)
    image = image.resize((width, height), Image.Resampling.BOX)
    # Only two colors and antialiasing are needed. Indexing keeps embedded PNGs small.
    image = image.quantize(colors=64, method=Image.Quantize.FASTOCTREE)
    image.save(scripts.parent / 'src/ui' / f'world-map-{theme}.png', optimize=True)
