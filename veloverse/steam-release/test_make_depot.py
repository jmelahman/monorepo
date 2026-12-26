"""make_depot.py on a made-up package of each platform."""

import errno
import stat
from pathlib import Path

import make_depot
import pytest

VULKAN = "Engine/Binaries/ThirdParty/Vulkan/Linux"
GAME = ["Veloverse/Content/Paks/a.pak", "Veloverse/Content/Audio/CREDITS.txt", "NOTICES.txt"]
CASES = {
    "linux": (
        ["Veloverse/Binaries/Linux/Veloverse", f"{VULKAN}/libvulkan.so"],
        [
            "Veloverse.sh",
            "Manifest_UFSFiles_Linux.txt",
            "README.md",
            "Veloverse/Binaries/Linux/Veloverse.debug",
            "Veloverse/Binaries/Linux/Veloverse.sym",
            "Veloverse/Saved/Logs/Veloverse.log",
            "Engine/Extras/GPUDumpViewer/GPUDumpViewer.html",
            f"{VULKAN}/libVkLayer_api_dump.so",
        ],
    ),
    "windows": (
        ["Veloverse/Binaries/Win64/Veloverse.exe"],
        [
            "Veloverse.exe",
            "Manifest_NonUFSFiles_Win64.txt",
            "Veloverse/Binaries/Win64/Veloverse.pdb",
            "Engine/Extras/Redist/en-us/UEPrereqSetup_x64.exe",
        ],
    ),
}


def files(root: Path) -> set[str]:
    return {path.relative_to(root).as_posix() for path in root.rglob("*") if path.is_file()}


def write_package(
    tmp_path: Path, platform: str, game_mode: int = 0o755
) -> tuple[Path, list[str], list[str]]:
    kept, left = CASES[platform]
    root = tmp_path / "package" / platform.title()
    for name in GAME + kept + left:
        (root / name).parent.mkdir(parents=True, exist_ok=True)
        (root / name).write_text(name)
    (root / make_depot.GAMES[platform]).chmod(game_mode)
    return root, kept, left


@pytest.mark.parametrize("platform", CASES)
def test_depot_holds_the_game_alone(tmp_path, platform):
    root, kept, left = write_package(tmp_path, platform)

    out, found = make_depot.make_depot(tmp_path / "package", tmp_path / "depot")

    assert found == platform
    assert files(out) == {*GAME, *kept}
    assert files(root) == {*GAME, *kept, *left}
    for name in {*GAME, *kept}:
        assert (out / name).stat().st_ino == (root / name).stat().st_ino
    with pytest.raises(SystemExit, match="not empty"):
        make_depot.make_depot(root, out)


def test_cross_filesystem_falls_back_to_copy(tmp_path, monkeypatch):
    root, kept, _ = write_package(tmp_path, "linux")

    def fail_exdev(_src, _dst):
        raise OSError(errno.EXDEV, "Invalid cross-device link")

    monkeypatch.setattr(make_depot.os, "link", fail_exdev)
    out, _ = make_depot.make_depot(tmp_path / "package", tmp_path / "depot")

    assert files(out) == {*GAME, *kept}
    for name in {*GAME, *kept}:
        assert (out / name).read_text() == name
        assert (out / name).stat().st_ino != (root / name).stat().st_ino


def test_non_exdev_link_error_propagates(tmp_path, monkeypatch):
    write_package(tmp_path, "linux")

    def fail_eperm(_src, _dst):
        raise OSError(errno.EPERM, "Operation not permitted")

    monkeypatch.setattr(make_depot.os, "link", fail_eperm)
    with pytest.raises(OSError) as exc:
        make_depot.make_depot(tmp_path / "package", tmp_path / "depot")
    assert exc.value.errno == errno.EPERM


@pytest.mark.parametrize("platform", CASES)
def test_non_executable_game_copied_without_changing_package(tmp_path, platform):
    root, kept, _ = write_package(tmp_path, platform, game_mode=0o644)
    game = make_depot.GAMES[platform]

    out, _ = make_depot.make_depot(tmp_path / "package", tmp_path / "depot")

    assert (out / game).stat().st_ino != (root / game).stat().st_ino
    assert stat.S_IMODE((out / game).stat().st_mode) == 0o755
    assert stat.S_IMODE((root / game).stat().st_mode) == 0o644
    for name in {*GAME, *kept} - {game}:
        assert (out / name).stat().st_ino == (root / name).stat().st_ino


def test_no_package(tmp_path):
    with pytest.raises(SystemExit, match="found 0"):
        make_depot.make_depot(tmp_path, tmp_path / "depot")
