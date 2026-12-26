"""The Steam art in steam-release/art: every file's size, format and transparency."""

import os
import sys

import pytest

np = pytest.importorskip("numpy")
Image = pytest.importorskip("PIL.Image")
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import steam_art  # noqa: E402

# Steam's own list, written out again so a slip in LAYOUTS fails here.
WANTED = {
    "header_capsule.png": (920, 430),
    "small_capsule.png": (462, 174),
    "main_capsule.png": (1232, 706),
    "vertical_capsule.png": (748, 896),
    "library_capsule.png": (600, 900),
    "library_header.png": (920, 430),
    "library_hero.png": (3840, 1240),
    "page_background.png": (1438, 810),
    "library_logo.png": (1280, 720),
    "shortcut_icon.png": (256, 256),
    "app_icon.jpg": (184, 184),
}
BY_FILE = {layout.file: layout for layout in steam_art.LAYOUTS}


def test_layouts_are_the_files_steam_asks_for():
    assert {layout.file: layout.size for layout in steam_art.LAYOUTS} == WANTED


@pytest.mark.parametrize("name", WANTED)
def test_built_file(name):
    assert steam_art.problems(BY_FILE[name]) == []


def test_hero_has_no_title():
    assert BY_FILE["library_hero.png"].lockup is None


@pytest.mark.parametrize("name", [n for n, layout in BY_FILE.items() if layout.lockup])
def test_logo_fills_a_third_of_the_image(name):
    """Steam's Graphical Asset Rules, which are confirmed by hand on every upload."""
    layout = BY_FILE[name]
    lockup, (width, height) = layout.lockup, layout.size
    art = steam_art.draw_lockup(lockup.width * width, lockup.mark, lockup.weight, lockup.sign)
    assert art.width * art.height >= width * height / 3


def test_problems_are_found(tmp_path):
    logo, hero = BY_FILE["library_logo.png"], BY_FILE["library_hero.png"]
    assert steam_art.problems(logo, tmp_path) == ["library_logo.png: missing"]
    Image.new("RGB", (1280, 719)).save(tmp_path / logo.file, "JPEG")
    assert len(steam_art.problems(logo, tmp_path)) == 3  # format, size, no clear pixels
    Image.new("RGBA", hero.size, (0, 0, 0, 200)).save(tmp_path / hero.file)
    assert steam_art.problems(hero, tmp_path) == ["library_hero.png: has see-through pixels"]


def test_frame_must_stay_inside_its_capture(tmp_path, monkeypatch):
    monkeypatch.setattr(steam_art, "CAPTURES", str(tmp_path))
    Image.new("RGB", (400, 200), (90, 120, 150)).save(tmp_path / "a.png")
    inside = steam_art.Layout("a.png", (100, 40), "A", capture="a.png", span=0.9)
    assert steam_art.frame(inside).size == (100, 40)
    outside = steam_art.Layout("a.png", (100, 40), "A", capture="a.png", span=0.9, at=(0.2, 0.5))
    with pytest.raises(ValueError, match="leaves its capture"):
        steam_art.frame(outside)


def test_grade_haze_shadows_and_warm(tmp_path, monkeypatch):
    monkeypatch.setattr(steam_art, "CAPTURES", str(tmp_path))
    Image.new("RGB", (64, 64), (30, 35, 45)).save(tmp_path / "d.png")
    plain = np.asarray(steam_art.frame(steam_art.Layout("d.png", (32, 32), "D", capture="d.png")))
    lifted = np.asarray(
        steam_art.frame(steam_art.Layout("d.png", (32, 32), "D", capture="d.png", shadows=0.7))
    )
    assert lifted.mean() > plain.mean()
    warmed = np.asarray(
        steam_art.frame(steam_art.Layout("d.png", (32, 32), "D", capture="d.png", warm=0.1))
    )
    assert warmed[..., 0].mean() > plain[..., 0].mean()
    assert warmed[..., 2].mean() < plain[..., 2].mean()
    dehazed = np.asarray(
        steam_art.frame(steam_art.Layout("d.png", (32, 32), "D", capture="d.png", haze=0.07))
    )
    assert dehazed.mean() < plain.mean()
