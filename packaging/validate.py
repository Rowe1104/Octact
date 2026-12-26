"""Read-only checks on offline templates. Requires Python 3.9+."""
import json
import plistlib
import re
from pathlib import Path
from xml.etree import ElementTree

root = Path(__file__).resolve().parent

def read(name):
    return (root / name).read_text(encoding="utf-8")

def require(value, label):
    if not value:
        raise SystemExit("Invalid " + label)

wix = ElementTree.fromstring(read("windows/octact.wxs"))
require(wix.find(".//{*}MajorUpgrade") is not None, "WiX upgrade")
require(wix.find(".//{*}File").get("Name") == "octact.exe", "MSI core")
require(not any("Service" in elem.tag or "CustomAction" in elem.tag for elem in wix.iter()), "MSI side effects")
wv = json.loads(read("windows/webview2.json"))
require({a["arch"] for a in wv["artifacts"]} == {"x64","arm64"} and not wv["requiredByCore"], "offline WebView2")
print("Windows templates OK. Desktop release blocked until WebView2 pins are verified.")
info, agent = [plistlib.loads(read("darwin/" + n + ".plist").encode()) for n in ("Info", "org.octact.node")]
require(agent["Label"] == info["CFBundleIdentifier"] and not agent["RunAtLoad"] and not agent["KeepAlive"], "LaunchAgent")
require(agent["ProgramArguments"][0].endswith("/" + info["CFBundleExecutable"]), "bundle executable")
require("lipo -verify_arch x86_64 arm64" in read("darwin/build-dmg.sh"), "Universal DMG")
print("Darwin templates OK. Key path must be provisioned.")
control = read("linux/debian/control")
spec = read("linux/octact.spec")
require(control.count("Package: ") == 2 and "%package desktop" in spec, "package split")
deb = control.split("Package: octact-core\n")[1].split("\n\n")[0]
rpm = spec.split("%package core\n")[1].split("%package desktop")[0]
for section in (deb, rpm, read("linux/debian/octact-core.install"), spec.split("%files core")[1].split("%files desktop")[0]):
    require(not re.search(r"gtk|webkit|x11|wayland|desktop|qt[56]", section, re.I), "headless dependencies")
require("ExecStart=/usr/bin/octact daemon\n" in read("linux/octact.service"), "user daemon")
require("octact-core" in control.split("Package: octact-desktop")[1] and "octact-core" in spec.split("%package desktop")[1], "desktop dependency")
print("Linux core/desktop split and user unit OK.")
