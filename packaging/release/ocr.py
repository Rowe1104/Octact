"""Pinned build inputs and offline verification for the desktop OCR runtime."""
import hashlib
import os
from pathlib import Path
import platform
import re
import struct
import subprocess
import tarfile
import urllib.request
import zipfile

from version import require


LIMIT = 96 << 20
ORT = "1.23.2"
SDK = {
    ("windows", "amd64"): ("win-x64", 78127794, "0b38df9af21834e41e73d602d90db5cb06dbd1ca618948b8f1d66d607ac9f3cd"),
    ("windows", "arm64"): ("win-arm64", 78932411, "1cfe88b6435df3b5fb0e9f6bd7d6f5df1e887b6174de7f6e2a47bab956f3f168"),
    ("linux", "amd64"): ("linux-x64", 8309231, "1fa4dcaef22f6f7d5cd81b28c2800414350c10116f5fdd46a2160082551c5f9b"),
    ("linux", "arm64"): ("linux-aarch64", 7254068, "7c63c73560ed76b1fac6cff8204ffe34fe180e70d6582b5332ec094810241e5c"),
}
DET = "28fe5895c24fd108c19eb3e8479f4ab385fbfc62"
REC = "b8f84f0b80c529de40b4fbb3544b84fa7233a513"
MODELS = {
    "det.onnx": (DET, 9880512, "d73e0058b7a8086bbd57f3d10b8bcd4ff95363f67e06e2762b5e814fe9c9410e"),
    "rec.onnx": (REC, 21159378, "5435fd747c9e0efe15a96d0b378d5bd157e9492ed8fd80edf08f30d02fa24634"),
    "rec.yml": (REC, 150579, "ab078671bb49f06228eadccd34f1bb501e157f7a047095ffb943ba81512c77d1"),
}
KEYS = "b5f2bfe2bdd9448429e3e82b51c789775d9b42f2403d082b00662eb77e401c5d"


def digest(data):
    return {"size": len(data), "sha256": hashlib.sha256(data).hexdigest()}


def dependency(cache, offline, name, url, size, sha):
    path = cache / name
    if path.exists():
        require(not path.is_symlink() and path.stat().st_size == size, f"wrong size: {name}")
        data = path.read_bytes()
    else:
        require(not offline, f"missing offline dependency: {name}")
        with urllib.request.urlopen(url, timeout=120) as response:
            require(response.geturl().startswith("https://"), "insecure dependency redirect")
            data = response.read(size + 1)
    require(digest(data) == {"sha256": sha, "size": size}, f"wrong digest: {name}")
    if not path.exists():
        cache.mkdir(parents=True, exist_ok=True)
        with path.open("xb") as f:
            f.write(data)
    return path


def dictionary(data):
    # This exact pinned YAML ends in a flat sequence of single code points.
    # Decode its single-quote escaping only, then check the derived file too.
    require(digest(data)["sha256"] == MODELS["rec.yml"][2], "recognition metadata")
    lines = data.decode("utf-8").split("  character_dict:\n")[1].removesuffix("\n").split("\n")
    chars = []
    for line in lines:
        require(line.startswith("  - "), "dictionary entry")
        char = line[4:]
        if char.startswith("'") and char.endswith("'"):
            char = char[1:-1].replace("''", "'")
        require(len(char) == 1 and char not in " \r\n", "invalid character")
        chars.append(char)
    keys = ("\n".join(chars) + "\n").encode()
    require(len(set(chars)) == len(chars) == 18708 and digest(keys)["sha256"] == KEYS, "dictionary order")
    return keys


# Keep Microsoft's SDK for the matching public headers, MIT license and
# ThirdPartyNotices. The Windows CPU DLL must use a static C/C++ runtime.
BUILDER = "8dc92191a90fab8bbb87f539e44f0f5e9a0a82df"
WINDOWS_MT = {
    "amd64": ("x64", 3543780, "922157418b378164f5446c55f3f52af8197ba9bdd2421ca481a5ef4af371654f"),
    "arm64": ("arm64", 3007682, "2759d017611c4a490e25e584c6fbc402face5a5e586dd08df9731b2e06f7e376"),
}


def windows_mt(cache, offline, arch):
    cpu, size, sha = WINDOWS_MT[arch]
    base = f"onnxruntime-v{ORT}-windows-vs2022-{cpu}-shared-mt"
    name = base + ".7z"
    url = f"https://github.com/RapidAI/OnnxruntimeBuilder/releases/download/{ORT}/{name}"
    archive = dependency(cache, offline, name, url, size, sha)
    # Windows' own libarchive supports 7z. Read just one fixed member to
    # stdout. Do not extract paths or invoke anything from the archive.
    tar = Path(os.environ["SystemRoot"]) / "System32" / "tar.exe"
    data = subprocess.check_output([tar, "-xOf", archive.resolve(), base + "/bin/onnxruntime.dll"],
                                   timeout=60)
    require(digest(data)["sha256"] == LIB_HASH["windows", arch], "wrong static-CRT ORT DLL")
    return data


def runtime(cache, offline, target, include=None):
    system, _ = target
    label, size, sha = SDK[target]
    base = f"onnxruntime-{label}-{ORT}"
    name = base + (".zip" if system == "windows" else ".tgz")
    url = f"https://github.com/microsoft/onnxruntime/releases/download/v{ORT}/{name}"
    sdk = dependency(cache, offline, name, url, size, sha)
    library = "onnxruntime.dll" if system == "windows" else "libonnxruntime.so.1"
    selected = {"LICENSE": "licenses/ORT.txt", "ThirdPartyNotices.txt": "licenses/ThirdPartyNotices.txt"}
    if system == "linux":
        selected["lib/libonnxruntime.so." + ORT] = library
    result = {}

    def consume(member, read):
        key = member.removeprefix(base + "/")
        if key in selected:
            result[selected[key]] = read()
        elif include and re.fullmatch(r"include/(?:[\w-]+/)*[\w.-]+\.h", key):
            dest = include / key[8:]
            dest.parent.mkdir(parents=True, exist_ok=True)
            dest.write_bytes(read())

    if system == "windows":
        with zipfile.ZipFile(sdk) as z:
            for m in z.infolist():
                consume(m.filename, lambda: z.read(m))
    else:
        with tarfile.open(sdk) as tar:
            for m in tar:
                if m.isfile():
                    consume(m.name, lambda: tar.extractfile(m).read())
    require(set(result) == set(selected.values()), "missing SDK payload")
    if system == "windows":
        result[library] = windows_mt(cache, offline, target[1])
    check_binary(target, result[library], True)
    return result


def check_windows_imports(data, pe):
    """Check both import tables of an already identified PE32+ image."""
    def u32(offset):
        require(0 <= offset <= len(data) - 4, "truncated PE import table")
        return struct.unpack_from("<I", data, offset)[0]

    optional = pe + 24
    size = int.from_bytes(data[pe + 20:pe + 22], "little")
    count = int.from_bytes(data[pe + 6:pe + 8], "little")
    sections = optional + size
    require(size >= 224 and u32(optional + 108) >= 14 and 0 < count <= 96
            and sections + count * 40 <= len(data), "bad PE headers")

    def locate(rva, length):
        for section in range(sections, sections + count * 40, 40):
            delta = rva - u32(section + 12)
            if 0 <= delta and delta + length <= u32(section + 16):
                start = u32(section + 20) + delta
                require(start + length <= len(data), "truncated PE import data")
                return start
        raise ValueError("unmapped PE import")

    # Windows system libraries and API sets only. Do not admit vcruntime,
    # msvcp140, libgcc, or a second provider via delay loading.
    system = {"kernel32.dll", "advapi32.dll", "dbghelp.dll", "setupapi.dll", "dxgi.dll",
              "msvcrt.dll", "ucrtbase.dll", "ntdll.dll", "user32.dll", "bcrypt.dll"}
    for index, stride, name_offset in ((1, 20, 12), (13, 32, 4)):
        directory = optional + 112 + index * 8
        rva, length = u32(directory), u32(directory + 4)
        if not rva and not length:
            continue
        require(0 < length <= 65536, "invalid PE imports")
        start = locate(rva, length)
        for desc in range(start, start + length - stride + 1, stride):
            if not any(data[desc:desc + stride]):
                break
            if index == 13:
                require(u32(desc) == 1, "unsupported PE delay descriptor")
            pos = locate(u32(desc + name_offset), 1)
            end = data.find(b"\0", pos, pos + 256)
            require(end > pos, "invalid PE import name")
            name = data[pos:end].decode("ascii").lower()
            require(name in system or re.fullmatch(r"api-ms-win-(core|crt)-[a-z0-9-]+\.dll", name),
                    "unexpected Windows OCR dependency " + name)
        else:
            raise ValueError("unterminated PE import table")


def check_binary(target, data, library):
    system, arch = target
    if system == "windows":
        offset = int.from_bytes(data[60:64], "little")
        pe = data[offset:offset + 26]
        machine = {"amd64": b"\x64\x86", "arm64": b"\x64\xaa"}[arch]
        require(data[:2] == b"MZ" and len(pe) == 26 and pe[:6] == b"PE\0\0" + machine
                and pe[24:] == b"\x0b\x02" and bool(pe[23] & 32) == library, "wrong PE target or type")
        check_windows_imports(data, offset)
    else:
        machine = {"amd64": 62, "arm64": 183}[arch]
        require(data[:6] == b"\x7fELF\x02\x01" and int.from_bytes(data[18:20], "little") == machine
                and int.from_bytes(data[16:18], "little") in ((3,) if library else (2, 3)), "wrong ELF target")


def dependencies(cache, offline, target, version, source, include=None):
    files = runtime(cache, offline, target, include)
    for name, (revision, size, sha) in MODELS.items():
        kind, ext = name.split(".")
        url = f"https://huggingface.co/PaddlePaddle/PP-OCRv6_small_{kind}_onnx/resolve/{revision}/inference.{ext}"
        data = dependency(cache, offline, name, url, size, sha).read_bytes()
        if ext == "yml":
            files["models/keys.txt"] = dictionary(data)
        else:
            files["models/" + name] = data
    files["licenses/Apache-2.0.txt"] = Path("LICENSE").read_bytes()
    windows_notice = ""
    if target[0] == "windows":
        windows_notice = (
            f"Windows CPU DLL built with static CRT (/MT) by RapidAI/OnnxruntimeBuilder "
            f"(build scripts Apache-2.0): https://github.com/RapidAI/OnnxruntimeBuilder/tree/{BUILDER}\n"
            f"Source archive: https://github.com/RapidAI/OnnxruntimeBuilder/releases/tag/{ORT}\n"
            f"Archive SHA-256: {WINDOWS_MT[target[1]][2]}\n"
        )
    files["licenses/NOTICE.txt"] = (
        f"Octact OCR {version} {target[0]}-{target[1]}\n"
        f"Octact helper (Apache-2.0): https://github.com/Rowe1104/Octact/tree/{source}/platform/ocr\n"
        f"Microsoft ONNX Runtime CPU {ORT} (MIT): https://github.com/microsoft/onnxruntime/releases/tag/v{ORT}\n"
        f"{windows_notice}See ORT.txt and ThirdPartyNotices.txt.\n"
        "PaddlePaddle PP-OCRv6 Small ONNX weights (Apache-2.0), unchanged:\n"
        f"https://huggingface.co/PaddlePaddle/PP-OCRv6_small_det_onnx/tree/{DET}\n"
        f"https://huggingface.co/PaddlePaddle/PP-OCRv6_small_rec_onnx/tree/{REC}\n"
        "keys.txt converts the recognition inference.yml character_dict to UTF-8 lines in original order.\n"
    ).encode()
    return files


def helper_name(target):
    return "octact-ocr-helper" + (".exe" if target[0] == "windows" else "")


LIB_HASH = {
    ("windows", "amd64"): "3531360e503b8e9591e6560e4a77d5bf5a6c23347ce8566877223e98ea221507",
    ("windows", "arm64"): "bccaf0aeecd1b9378c89ce0524476f65a10d2d7eb248833d66b82b4afcaee94b",
    ("linux", "amd64"): "13ab8084954fa4a47c777880180b90810d6020f021441395712b48a75b74c68b",
    ("linux", "arm64"): "648ffa64fbe027ae27139109410900cf776a030dec2dbbac51053318cc44c286",
}


def library(target):
    return "onnxruntime.dll" if target[0] == "windows" else "libonnxruntime.so.1"


def names(target):
    return {helper_name(target), library(target), "models/det.onnx", "models/rec.onnx",
            "models/keys.txt", "licenses/Apache-2.0.txt", "licenses/ORT.txt",
            "licenses/ThirdPartyNotices.txt", "licenses/NOTICE.txt"}


def binding(files):
    rows = "".join(f"{hashlib.sha256(data).hexdigest()}  {key}\n" for key, data in sorted(files.items()))
    return hashlib.sha256(rows.encode("ascii")).hexdigest()


def components(files, target, source):
    entries = [("octact-ocr-helper", source, helper_name(target), "application"),
               ("onnxruntime", ORT, library(target), "library"),
               ("PP-OCRv6_small_det", DET, "models/det.onnx", "machine-learning-model"),
               ("PP-OCRv6_small_rec", REC, "models/rec.onnx", "machine-learning-model"),
               ("PP-OCRv6_small_keys", REC, "models/keys.txt", "file")]
    result = [{"type": kind, "name": name, "version": version,
               "hashes": [{"alg": "SHA-256", "content": digest(files[key])["sha256"]}]}
              for name, version, key, kind in entries]
    if target[0] == "windows":
        ort = next(c for c in result if c["name"] == "onnxruntime")
        ort["licenses"] = [{"license": {"id": "MIT"}}]
        ort["properties"] = [
            {"name": "octact:crt", "value": "static"},
            {"name": "octact:builder", "value": "RapidAI/OnnxruntimeBuilder@" + BUILDER},
            {"name": "octact:archive-sha256", "value": WINDOWS_MT[target[1]][2]},
        ]
    return result


def verify(files, target):
    require(set(files) == names(target) and all(files.values()) and sum(map(len, files.values())) <= LIMIT,
            "invalid OCR inventory")
    for name, sha in {"models/det.onnx": MODELS["det.onnx"][2], "models/rec.onnx": MODELS["rec.onnx"][2],
                      "models/keys.txt": KEYS, library(target): LIB_HASH[target]}.items():
        require(digest(files[name])["sha256"] == sha, "wrong OCR dependency " + name)
    check_binary(target, files[helper_name(target)], False)
    check_binary(target, files[library(target)], True)
    if target[0] == "windows":
        require(all(ref.encode() in files["licenses/NOTICE.txt"] for ref in
                    (BUILDER, WINDOWS_MT[target[1]][2])), "missing Windows runtime provenance")
    require(files["licenses/Apache-2.0.txt"] == Path("LICENSE").read_bytes()
            and all(ref.encode() in files["licenses/NOTICE.txt"] for ref in (DET, REC, ORT)),
            "OCR license mismatch")


def build(args, root):
    target = (args.system, args.arch)
    machine = platform.machine().lower()
    require(platform.system().lower() == args.system and machine in
            {"amd64": ("x86_64", "amd64"), "arm64": ("arm64", "aarch64")}[args.arch],
            "build desktop OCR on the target platform")
    include = root / "ort"
    cache = args.ocr_cache or root / "deps"
    files = dependencies(cache, args.offline, target, args.tag or "dev", args.sha, include)
    build_dir = root / "ocr-build"
    cmd = ["cmake", "-S", "platform/ocr", "-B", str(build_dir), f"-DORT_INCLUDE_DIR={include}",
           "-DCMAKE_BUILD_TYPE=Release", "-DOCTACT_OCR_TESTS=ON"]
    if args.system == "windows" and not os.environ.get("CMAKE_GENERATOR", "").startswith(("Ninja", "MinGW")):
        cmd.extend(["-A", "x64" if args.arch == "amd64" else "ARM64"])
    subprocess.run(cmd, check=True)
    subprocess.run(["cmake", "--build", build_dir, "--config", "Release"], check=True)
    subprocess.run(["ctest", "-C", "Release", "--output-on-failure"], cwd=build_dir, check=True)
    name = helper_name(target)
    files[name] = (build_dir / "bin" / name).read_bytes()
    verify(files, target)
    return files


def smoke(directory, target):
    # Exercise the packaged helper, CPU runtime and both model sessions.
    # Never run a binary pulled from an external archive in the verifier.
    path = (directory / helper_name(target)).resolve()
    frame = struct.pack("<II", 256, 96) + bytes([255]) * (256 * 96)
    env = {"SystemRoot": os.environ["SystemRoot"]} if target[0] == "windows" else {"LC_ALL": "C"}
    result = subprocess.run([path], cwd=path.parent, env=env, input=frame, stdout=subprocess.PIPE,
                            stderr=subprocess.DEVNULL, timeout=60, check=True)
    require(result.stdout == b"OCR1" + bytes(8), "OCR ready/blank frame smoke failed")
