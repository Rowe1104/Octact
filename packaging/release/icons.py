"""Build native icon resources from checked-in RGBA masters. SVG rendering stays offline."""
from contextlib import contextmanager
from io import BytesIO
from pathlib import Path
import shutil
import struct
import subprocess
import tempfile

from version import require

BRAND = Path(__file__).resolve().parents[2] / "assets/brand"
APP_SIZES = (16, 20, 24, 32, 40, 48, 64, 96, 128, 256)
TRAY_SIZES = (16, 20, 24, 32)
HICOLOR_SIZES = (16, 24, 32, 48, 64, 128, 256, 512)
# RT_GROUP_ICON 1 is the app. Dark/light refers to the taskbar background.
TRAY = {2: "octact-tray-dark", 3: "octact-tray-dark-active",
        4: "octact-tray-light", 5: "octact-tray-light-active"}
HICOLOR = {f"hicolor/{s}x{s}/apps/octact.png": s for s in HICOLOR_SIZES}
SCALABLE = "hicolor/scalable/apps/octact.svg"
LINUX_ICONS = HICOLOR.keys() | {SCALABLE} | {name + ".png" for name in TRAY.values()}


def master(name, size):
    from PIL import Image
    with Image.open(BRAND / name) as image:
        require(image.mode == "RGBA" and image.size == (size, size), "invalid master " + name)
        return image.copy()


def resize(image, size):
    from PIL import Image
    image = image.resize((size, size), Image.Resampling.LANCZOS)
    # Lanczos ringing can leave alpha 2 in the transparent corners at 16 px.
    for x in (0, size - 1):
        for y in (0, size - 1):
            image.putpixel((x, y), (0, 0, 0, 0))
    return image


def app_images(sizes):
    small = master("octact-app-icon-small-128.png", 128)
    normal = master("octact-app-icon-1024.png", 1024)
    return {s: resize(small if s <= 40 else normal, s) for s in sizes}


def png(image):
    buf = BytesIO()
    image.save(buf, "PNG")
    return buf.getvalue()


def linux_icons():
    images = app_images(HICOLOR_SIZES)
    return {**{path: png(images[s]) for path, s in HICOLOR.items()},
            SCALABLE: (BRAND / "octact-icon.svg").read_bytes(),
            **{name + ".png": (BRAND / (name + ".png")).read_bytes() for name in TRAY.values()}}


def frame(image):
    size = image.width
    if size >= 64:
        return png(image)
    # Bottom-up 32-bit BGRA XOR bitmap followed by DWORD-aligned 1-bit AND rows.
    pixels = image.tobytes("raw", "BGRA", 0, -1)
    stride = ((size + 31) // 32) * 4
    mask = bytearray(size * stride)
    for i, alpha in enumerate(pixels[3::4]):
        if not alpha:
            y, x = divmod(i, size)
            mask[y * stride + x // 8] |= 128 >> (x % 8)
    header = struct.pack("<IiiHHII16x", 40, size, size * 2, 1, 32, 0, len(pixels))
    return header + pixels + mask


def icon_groups(desktop):
    groups = {1: {s: frame(im) for s, im in app_images(APP_SIZES).items()}}
    if desktop:
        for resource, name in TRAY.items():
            image = master(name + ".png", 128)
            groups[resource] = {s: frame(resize(image, s)) for s in TRAY_SIZES}
    return groups


def icon_entry(size, payload):
    return struct.pack("<BBBBHHI", size % 256, size % 256, 0, 0, 1, 32, len(payload))


def ico(frames):
    directory = bytearray(struct.pack("<HHH", 0, 1, len(frames)))
    offset = 6 + 16 * len(frames)
    for size, payload in frames.items():
        directory.extend(icon_entry(size, payload) + struct.pack("<I", offset))
        offset += len(payload)
    return directory + b"".join(frames.values())


def windows_version(tag):
    """RT_VERSION with the same numeric and printable version for both PE images."""
    def align(data):
        return data + bytes(-len(data) % 4)

    def block(key, value=b"", children=b"", text=True):
        data = align(bytes(6) + (key + "\0").encode("utf-16le")) + value
        if children:
            data = align(data) + children
        return struct.pack("<HHH", len(data), len(value) // (2 if text else 1), text) + data[6:]

    major, minor, patch = map(int, tag[1:].split("."))
    require(max(major, minor, patch) <= 65535, "PE version overflow")
    high, low = major << 16 | minor, patch << 16
    fixed = struct.pack("<13I", 0xfeef04bd, 0x10000, high, low, high, low, 63, 0, 0x40004, 1, 0, 0, 0)
    fields = b"".join(align(block(k, (v + "\0").encode("utf-16le"))) for k, v in (
        ("ProductName", "Octact"), ("FileVersion", tag[1:]), ("ProductVersion", tag[1:])))
    strings = block("StringFileInfo", children=block("040904B0", children=fields))
    translation = block("Translation", struct.pack("<HH", 0x409, 1200), text=False)
    return block("VS_VERSION_INFO", fixed, align(strings) + block("VarFileInfo", children=translation), False)


def windows_resource(where, arch, tag=None, *, desktop=False):
    # One deterministic COFF .rsrc section for the Go linker. Each icon
    # and the icon group use a separate IMAGE_RESOURCE_DATA_ENTRY RVA.
    machine, reloc = (0x8664, 3) if arch == "amd64" else (0xaa64, 2)
    icons, groups = {}, {}
    for resource, frames in icon_groups(desktop).items():
        group = bytearray(struct.pack("<HHH", 0, 1, len(frames)))
        for size, payload in frames.items():
            index = len(icons) + 1
            icons[index] = {0x409: payload}
            group.extend(icon_entry(size, payload) + struct.pack("<H", index))
        groups[resource] = {0x409: group}
    data, fixups = bytearray(), bytearray()

    def insert(entries):
        start = len(data)
        data.extend(struct.pack("<14xH", len(entries)) + bytes(len(entries) * 8))
        for i, (number, value) in enumerate(entries.items()):
            offset = len(data)
            if isinstance(value, dict):
                insert(value)
                offset |= 1 << 31
            else:
                fixups.extend(struct.pack("<IIH", offset, 0, reloc))
                data.extend(struct.pack("<II8x", offset + 16, len(value)))
                data.extend(value)
                data.extend(bytes(-len(data) % 4))
            struct.pack_into("<II", data, start + 16 + 8*i, number, offset)

    resources = {3: icons, 14: groups}
    if tag:
        resources[16] = {1: {0x409: windows_version(tag)}}
    insert(resources)
    header = struct.pack("<HHIIIHH", machine, 1, 0, 60 + len(data) + len(fixups), 1, 0, 0)
    section = struct.pack("<8s8xIII4xH2xI", b".rsrc", len(data), 60, 60 + len(data),
                          len(fixups) // 10, 0x40000040)
    symbol = struct.pack("<8sIhHBBI", b".rsrc", 0, 1, 0, 3, 0, 4)
    (where / "icon.syso").write_bytes(header + section + data + fixups + symbol)


@contextmanager
def windows_source(icon, env, *, desktop=True):
    """Give each build its own module, including the linker's physical .syso inputs."""
    # Ask Go for just this target's source closure, including embedded resources.
    # Never copy an entire checkout (which can contain local state and output).
    template = ('{{if and .Module .Module.Main}}'
                '{{range .GoFiles}}{{$.Dir}}/{{.}}{{"\\n"}}{{end}}'
                '{{range .EmbedFiles}}{{$.Dir}}/{{.}}{{"\\n"}}{{end}}{{end}}')
    packages = ["platform/windows"]
    if desktop:
        packages.append("platform/windows/launcher")
    files = subprocess.check_output(
        ["go", "list", "-deps", "-mod=readonly", "-buildvcs=false", "-f", template,
         *("./" + p for p in packages)], env=env, encoding="utf-8")
    with tempfile.TemporaryDirectory(prefix="octact-build-") as folder:
        module = Path(folder)
        checkout = Path.cwd().resolve()
        for name in ["go.mod", "go.sum", *files.splitlines()]:
            if not name:
                continue
            source = Path(name).resolve(strict=True)
            target = module / source.relative_to(checkout)
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(source, target)
        for package in packages:
            shutil.copyfile(icon, module / package / ("desktop_windows_" + env["GOARCH"] + ".syso"))
        yield module
