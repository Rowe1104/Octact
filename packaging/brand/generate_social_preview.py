"""Generate the 1280x640 GitHub social preview PNG from the flat brand master."""
from pathlib import Path
import os
import shutil
import subprocess
import tempfile

from PIL import Image

ROOT = Path(__file__).resolve().parents[2]
TARGET = ROOT / "assets/brand/octact-social-preview.png"
WIDTH = 1280
HEIGHT = 640
SCALE = 2

HTML = """<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<style>
  * { box-sizing: border-box; margin: 0; padding: 0; }
  html, body {
    width: 1280px;
    height: 640px;
    overflow: hidden;
    background: #10141B;
    color: #F4F7FA;
    font-family: "Segoe UI", "Inter", -apple-system, BlinkMacSystemFont, "Liberation Sans", sans-serif;
    -webkit-font-smoothing: antialiased;
    text-rendering: geometricPrecision;
  }
  .canvas {
    position: relative;
    width: 1280px;
    height: 640px;
    padding: 68px 84px 62px;
    display: flex;
    flex-direction: column;
    justify-content: space-between;
    background: #10141B;
  }
  .grid-bg {
    position: absolute;
    inset: 0;
    pointer-events: none;
  }
  .main {
    position: relative;
    z-index: 1;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 52px;
    flex: 1;
  }
  .identity {
    flex: 0 0 604px;
    display: flex;
    flex-direction: column;
    gap: 32px;
  }
  .lockup {
    display: flex;
    align-items: center;
    gap: 20px;
  }
  .wordmark {
    font-size: 80px;
    font-weight: 700;
    letter-spacing: -0.03em;
    line-height: 1;
    color: #F4F7FA;
  }
  .tagline {
    font-size: 36px;
    font-weight: 600;
    line-height: 1.32;
    letter-spacing: -0.02em;
    color: #DCE5F2;
    max-width: 590px;
  }
  .tagline .accent {
    color: #F4F7FA;
  }
  .topology {
    flex: 1;
    min-width: 0;
    background: #151B24;
    border: 1px solid #2A3444;
    border-radius: 16px;
    padding: 22px 24px 24px;
    display: flex;
    flex-direction: column;
    gap: 18px;
  }
  .topo-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding-bottom: 14px;
    border-bottom: 1px solid #222C3B;
  }
  .topo-title {
    display: flex;
    align-items: center;
    gap: 10px;
    font-family: "Cascadia Mono", "Consolas", "DejaVu Sans Mono", monospace;
    font-size: 13px;
    font-weight: 600;
    color: #C8D4E3;
    letter-spacing: 0.01em;
  }
  .dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    display: inline-block;
    flex: none;
  }
  .dot-cyan { background: #22D3EE; }
  .dot-green { background: #34D399; }
  .dot-blue { background: #79B4FF; }
  .dot-slate { background: #7C8B9E; }
  .topo-badge {
    font-family: "Cascadia Mono", "Consolas", "DejaVu Sans Mono", monospace;
    font-size: 12px;
    font-weight: 600;
    color: #22D3EE;
    background: #132A33;
    border: 1px solid #1E4D5C;
    border-radius: 999px;
    padding: 3px 10px;
  }
  .diagram {
    width: 100%;
    height: 224px;
    display: block;
  }
  .footer {
    position: relative;
    z-index: 1;
    padding-top: 24px;
    border-top: 1px solid #222C3B;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 14px;
  }
  .pills {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: nowrap;
  }
  .pill {
    display: inline-flex;
    align-items: center;
    gap: 9px;
    padding: 9px 17px;
    border-radius: 999px;
    background: #161C26;
    border: 1px solid #2A3444;
    font-size: 16px;
    font-weight: 500;
    color: #DCE5F2;
    white-space: nowrap;
  }
  .zero-cloud {
    font-family: "Cascadia Mono", "Consolas", "DejaVu Sans Mono", monospace;
    font-size: 14px;
    font-weight: 500;
    color: #99A9BE;
    white-space: nowrap;
  }
</style>
</head>
<body>
  <div class="canvas">
    <svg class="grid-bg" width="1280" height="640" viewBox="0 0 1280 640" fill="none" xmlns="http://www.w3.org/2000/svg">
      <defs>
        <pattern id="dots" width="32" height="32" patternUnits="userSpaceOnUse">
          <circle cx="16" cy="16" r="1" fill="#1E2736" />
        </pattern>
      </defs>
      <rect width="1280" height="640" fill="url(#dots)" />
      <g opacity="0.22" stroke-linecap="round">
        <path d="M 1228 196 A 188 188 0 1 1 1040 8" stroke="#2A3444" stroke-width="1.5" />
        <path d="M 1148 196 A 108 108 0 1 1 1040 88" stroke="#222C3B" stroke-width="1.5" />
      </g>
    </svg>

    <div class="main">
      <div class="identity">
        <div class="lockup">
          <svg width="108" height="108" viewBox="16 16 96 96" fill="none" xmlns="http://www.w3.org/2000/svg">
            <title>Octact Open Horizon</title>
            <g stroke-linecap="round">
              <path d="M 102 64 A 38 38 0 1 1 64 26" stroke="#F4F7FA" stroke-width="11" />
              <path d="M 84 64 A 20 20 0 1 1 64 44" stroke="#7C8B9E" stroke-width="9" />
              <circle cx="64" cy="64" r="6.5" fill="#22D3EE" />
              <circle cx="92" cy="36" r="10.5" fill="#22D3EE" />
            </g>
          </svg>
          <span class="wordmark">Octact</span>
        </div>

        <p class="tagline">
          Every machine, within your<br />
          <span class="accent">AI agent&#39;s reach.</span>
        </p>
      </div>

      <div class="topology">
        <div class="topo-head">
          <div class="topo-title">
            <span class="dot dot-cyan"></span>
            <span>octact mcp &middot; multi-host mesh</span>
          </div>
          <span class="topo-badge">TLS 1.3</span>
        </div>

        <svg class="diagram" viewBox="0 0 412 224" fill="none" xmlns="http://www.w3.org/2000/svg">
          <!-- Connector rails -->
          <path d="M 134 112 H 168 V 36 H 194" stroke="#2F3E54" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
          <path d="M 134 112 H 194" stroke="#22D3EE" stroke-width="2" stroke-linecap="round" />
          <path d="M 168 112 V 188 H 194" stroke="#2F3E54" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
          <circle cx="168" cy="112" r="4" fill="#22D3EE" />
          <circle cx="194" cy="36" r="3" fill="#34D399" />
          <circle cx="194" cy="112" r="3" fill="#22D3EE" />
          <circle cx="194" cy="188" r="3" fill="#79B4FF" />

          <!-- Controller / AI Agent node -->
          <rect x="4" y="70" width="130" height="84" rx="12" fill="#10141B" stroke="#22D3EE" stroke-width="1.5" />
          <circle cx="23" cy="95" r="4.5" fill="#22D3EE" />
          <text x="35" y="100" fill="#F4F7FA" font-size="14" font-weight="700" font-family="Segoe UI, Inter, sans-serif">AI Agent</text>
          <text x="19" y="122" fill="#9AA9BC" font-size="11.5" font-family="Cascadia Mono, Consolas, monospace">MCP / Skills</text>
          <text x="19" y="140" fill="#67D8E5" font-size="11" font-family="Cascadia Mono, Consolas, monospace">local + remote</text>

          <!-- Host 1 -->
          <rect x="200" y="6" width="208" height="60" rx="11" fill="#10141B" stroke="#2A3444" stroke-width="1.2" />
          <circle cx="220" cy="28" r="4" fill="#34D399" />
          <text x="232" y="33" fill="#F4F7FA" font-size="14" font-weight="600" font-family="Segoe UI, Inter, sans-serif">win-workstation</text>
          <text x="220" y="53" fill="#9AA9BC" font-size="11.5" font-family="Cascadia Mono, Consolas, monospace">Windows &middot; LAN &middot; 2 ms</text>

          <!-- Host 2 -->
          <rect x="200" y="82" width="208" height="60" rx="11" fill="#10141B" stroke="#2A3444" stroke-width="1.2" />
          <circle cx="220" cy="104" r="4" fill="#34D399" />
          <text x="232" y="109" fill="#F4F7FA" font-size="14" font-weight="600" font-family="Segoe UI, Inter, sans-serif">build-linux</text>
          <text x="220" y="129" fill="#9AA9BC" font-size="11.5" font-family="Cascadia Mono, Consolas, monospace">Linux &middot; EasyTier &middot; 18 ms</text>

          <!-- Host 3 -->
          <rect x="200" y="158" width="208" height="60" rx="11" fill="#10141B" stroke="#2A3444" stroke-width="1.2" />
          <circle cx="220" cy="180" r="4" fill="#79B4FF" />
          <text x="232" y="185" fill="#F4F7FA" font-size="14" font-weight="600" font-family="Segoe UI, Inter, sans-serif">edge-arm64</text>
          <text x="220" y="205" fill="#9AA9BC" font-size="11.5" font-family="Cascadia Mono, Consolas, monospace">Linux arm64 &middot; Headless</text>
        </svg>
      </div>
    </div>

    <div class="footer">
      <div class="pills">
        <span class="pill"><span class="dot dot-cyan"></span>Windows &amp; Linux</span>
        <span class="pill"><span class="dot dot-green"></span>LAN + EasyTier Mesh</span>
        <span class="pill"><span class="dot dot-blue"></span>MCP &amp; Skills</span>
        <span class="pill"><span class="dot dot-slate"></span>Apache-2.0</span>
      </div>
      <span class="zero-cloud">Zero Cloud Account</span>
    </div>
  </div>
</body>
</html>
"""


def find_browser():
    candidates = [
        os.environ.get("CHROME_PATH"),
        r"C:\Program Files\Google\Chrome\Application\chrome.exe",
        r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe",
        r"C:\Program Files\Microsoft\Edge\Application\msedge.exe",
        shutil.which("google-chrome"),
        shutil.which("chromium"),
        shutil.which("chromium-browser"),
        shutil.which("chrome"),
        shutil.which("msedge"),
    ]
    for path in candidates:
        if path and Path(path).is_file():
            return path
    raise RuntimeError(
        "No Chromium browser found. Set CHROME_PATH to chrome or msedge."
    )


def generate():
    browser = find_browser()
    with tempfile.TemporaryDirectory(prefix="octact-social-") as tmpdir:
        tmp = Path(tmpdir)
        html_path = tmp / "social.html"
        raw_png = tmp / "social-2x.png"
        profile = tmp / "profile"
        html_path.write_bytes(HTML.encode("utf-8"))

        cmd = [
            browser,
            "--headless=new",
            "--disable-gpu",
            "--hide-scrollbars",
            "--no-first-run",
            "--disable-sync",
            "--disable-background-networking",
            "--disable-component-update",
            "--disable-crash-reporter",
            f"--user-data-dir={profile}",
            f"--window-size={WIDTH},{HEIGHT}",
            f"--force-device-scale-factor={SCALE}",
            "--default-background-color=ff10141b",
            f"--screenshot={raw_png}",
            html_path.as_uri(),
        ]
        subprocess.run(cmd, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
        if not raw_png.is_file():
            raise RuntimeError("Browser did not emit screenshot")

        with Image.open(raw_png) as img:
            rgb = img.convert("RGB")
            expected = (WIDTH * SCALE, HEIGHT * SCALE)
            if rgb.size != expected:
                rgb = rgb.crop((0, 0, min(rgb.width, expected[0]), min(rgb.height, expected[1])))
            final = rgb.resize((WIDTH, HEIGHT), Image.Resampling.LANCZOS)
            if final.size != (WIDTH, HEIGHT):
                raise ValueError(f"Unexpected output dimensions: {final.size}")
            TARGET.parent.mkdir(parents=True, exist_ok=True)
            final.save(TARGET, format="PNG", optimize=True)
            print(f"Wrote {TARGET} ({final.width}x{final.height}, {TARGET.stat().st_size} bytes)")


if __name__ == "__main__":
    generate()
