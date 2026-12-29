"""Regenerate brand assets locally with resvg-py==0.2.6 and Pillow==11.0.0."""
from io import BytesIO
from pathlib import Path
import sys

from PIL import Image
from resvg_py import svg_to_bytes

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "release"))
from icons import BRAND, TRAY, ico, icon_groups, png, resize


def render(source, target, size, color=None):
    svg = (BRAND / source).read_text(encoding="utf-8")
    if color:
        svg = svg.replace("currentColor", color)
    data = svg_to_bytes(svg_string=svg, width=4 * size, height=4 * size, skip_system_fonts=True)
    with Image.open(BytesIO(data)) as image:
        if image.size != (size * 4, size * 4):
            raise ValueError("wrong supersampling size")
        (BRAND / target).write_bytes(png(resize(image.convert("RGBA"), size)))


def generate():
    render("octact-icon.svg", "octact-app-icon-1024.png", 1024)
    render("octact-icon-small.svg", "octact-app-icon-small-128.png", 128)
    for resource, name in TRAY.items():
        source = "octact-tray-controlled.svg" if resource in (3, 5) else "octact-tray-template.svg"
        render(source, name + ".png", 128, "#F4F7FA" if resource in (2, 3) else "#111827")
    for resource, frames in icon_groups(desktop=True).items():
        (BRAND / (TRAY.get(resource, "octact") + ".ico")).write_bytes(ico(frames))


if __name__ == "__main__":
    generate()
