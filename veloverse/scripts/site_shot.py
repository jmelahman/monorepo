#!/usr/bin/env python3
"""Take a headless Chromium screenshot of a local HTML page.

Serves the page's directory on an ephemeral 127.0.0.1 port and blocks every
request to other origins, so it only ever opens local files.
"""

from __future__ import annotations

import argparse
import functools
import http.server
import re
import sys
import threading
from pathlib import Path
from urllib.parse import urlsplit

SIZE_RE = re.compile(r"^(\d+)[xX](\d+)$")
URL_SCHEME_RE = re.compile(r"^[a-zA-Z][a-zA-Z0-9+.-]*://")


def parse_size(raw: str) -> tuple[int, int]:
    """Parse a WxH window size string into positive (width, height) ints."""
    m = SIZE_RE.match(raw.strip())
    if not m:
        raise ValueError(f"invalid window size {raw!r}; expected WIDTHxHEIGHT (e.g. 1440x900)")
    width, height = int(m.group(1)), int(m.group(2))
    if width <= 0 or height <= 0:
        raise ValueError(f"window size must be positive, got {width}x{height}")
    return width, height


def resolve_local_page(raw: str) -> Path:
    """Resolve a local HTML file path, rejecting URLs and missing files."""
    if URL_SCHEME_RE.match(raw.strip()):
        raise ValueError(f"local file path required, not a URL: {raw!r}")
    path = Path(raw).expanduser().resolve()
    if not path.is_file():
        raise ValueError(f"page file not found: {path}")
    return path


def is_allowed_url(url: str, port: int) -> bool:
    """Allow only our ephemeral local server and inline schemes."""
    parts = urlsplit(url)
    if parts.scheme in {"data", "blob", "about"}:
        return True
    return parts.scheme == "http" and parts.hostname == "127.0.0.1" and parts.port == port


class _QuietHandler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, format: str, *args: object) -> None:
        pass


def _scroll_for_lazy_media(page) -> None:
    """Scroll down the page in viewport steps, wait for images, and return to top."""
    page.evaluate(
        """async () => {
            const step = Math.max(window.innerHeight, 200);
            const maxY = () => Math.max(
                document.body.scrollHeight,
                document.documentElement.scrollHeight,
            );
            for (let y = 0; y < maxY(); y += step) {
                window.scrollTo({ top: y, behavior: "instant" });
                await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
            }
            window.scrollTo({ top: maxY(), behavior: "instant" });
            await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));

            const pending = [...document.images].filter((img) => !img.complete);
            if (pending.length) {
                await Promise.race([
                    Promise.all(
                        pending.map(
                            (img) =>
                                new Promise((resolve) => {
                                    img.addEventListener("load", resolve, { once: true });
                                    img.addEventListener("error", resolve, { once: true });
                                })
                        )
                    ),
                    new Promise((resolve) => setTimeout(resolve, 5000)),
                ]);
            }

            window.scrollTo({ top: 0, behavior: "instant" });
            await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
        }"""
    )


def take_screenshot(
    page_path: Path,
    out_path: Path,
    size: tuple[int, int],
    *,
    full_page: bool = False,
    wait_ms: int = 250,
) -> None:
    """Render page_path in headless Chromium and save a PNG to out_path."""
    from playwright.sync_api import sync_playwright

    width, height = size
    page_dir = page_path.parent
    handler = functools.partial(_QuietHandler, directory=str(page_dir))
    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
    port = server.server_address[1]
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()

    target_url = f"http://127.0.0.1:{port}/{page_path.name}"
    out_path.parent.mkdir(parents=True, exist_ok=True)

    try:
        with sync_playwright() as p:
            browser = p.chromium.launch(headless=True)
            try:
                page = browser.new_page(
                    viewport={"width": width, "height": height},
                    reduced_motion="reduce",
                )

                def _route_filter(route) -> None:
                    if is_allowed_url(route.request.url, port):
                        route.continue_()
                    else:
                        route.abort()

                page.route("**/*", _route_filter)
                page.goto(target_url, wait_until="load")
                page.evaluate("() => document.fonts ? document.fonts.ready : null")
                if full_page:
                    _scroll_for_lazy_media(page)
                if wait_ms > 0:
                    page.wait_for_timeout(wait_ms)
                page.screenshot(path=str(out_path), full_page=full_page)
            finally:
                browser.close()
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=2)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Screenshot a local HTML file with headless Chromium.",
    )
    parser.add_argument("page", help="Local HTML file path (no URLs).")
    parser.add_argument("out", help="Output PNG path.")
    parser.add_argument("size", help="Window size as WIDTHxHEIGHT (e.g. 1440x900).")
    parser.add_argument("--full-page", action="store_true", help="Capture the full page height.")
    parser.add_argument(
        "--wait-ms",
        type=int,
        default=250,
        help="Milliseconds to wait after load (default: 250).",
    )
    args = parser.parse_args(argv)

    try:
        page_path = resolve_local_page(args.page)
        size = parse_size(args.size)
        if args.wait_ms < 0:
            raise ValueError(f"--wait-ms must be >= 0, got {args.wait_ms}")
    except ValueError as exc:
        print(f"site_shot: {exc}", file=sys.stderr)
        return 2

    take_screenshot(
        page_path,
        Path(args.out).expanduser().resolve(),
        size,
        full_page=args.full_page,
        wait_ms=args.wait_ms,
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
