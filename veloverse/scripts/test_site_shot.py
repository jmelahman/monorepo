"""Tests for scripts/site_shot.py's input validation and local-only URL filter."""

from __future__ import annotations

import pytest
import site_shot


def test_parse_size_valid() -> None:
    assert site_shot.parse_size("1440x900") == (1440, 900)
    assert site_shot.parse_size("390X844") == (390, 844)
    assert site_shot.parse_size("1280x720") == (1280, 720)


@pytest.mark.parametrize("raw", ["", "1440", "0x900", "1440x0", "-1x10", "abcxdef"])
def test_parse_size_invalid(raw: str) -> None:
    with pytest.raises(ValueError):
        site_shot.parse_size(raw)


def test_resolve_local_page_rejects_urls_and_missing(tmp_path) -> None:
    with pytest.raises(ValueError):
        site_shot.resolve_local_page("http://127.0.0.1:7474/")
    with pytest.raises(ValueError):
        site_shot.resolve_local_page("https://example.com/")
    with pytest.raises(ValueError):
        site_shot.resolve_local_page("file:///etc/passwd")
    with pytest.raises(ValueError):
        site_shot.resolve_local_page(str(tmp_path / "missing.html"))

    page = tmp_path / "index.html"
    page.write_text("<html></html>", encoding="utf-8")
    assert site_shot.resolve_local_page(str(page)) == page.resolve()


def test_is_allowed_url() -> None:
    port = 43210
    assert site_shot.is_allowed_url(f"http://127.0.0.1:{port}/index.html", port)
    assert site_shot.is_allowed_url(f"http://127.0.0.1:{port}/img/a.jpg", port)
    assert site_shot.is_allowed_url("data:image/svg+xml,<svg></svg>", port)
    assert site_shot.is_allowed_url("blob:http://127.0.0.1:43210/abc", port)
    assert site_shot.is_allowed_url("about:blank", port)

    assert not site_shot.is_allowed_url("http://127.0.0.1:7474/", port)
    assert not site_shot.is_allowed_url(f"http://localhost:{port}/index.html", port)
    assert not site_shot.is_allowed_url("https://fonts.googleapis.com/css2", port)
    assert not site_shot.is_allowed_url("file:///etc/passwd", port)
