"""make_depot.py on a made-up package of each platform."""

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


@pytest.mark.parametrize("platform", CASES)
def test_depot_holds_the_game_alone(tmp_path, platform):
    kept, left = CASES[platform]
    root = tmp_path / "package" / platform.title()
    for name in GAME + kept + left:
        (root / name).parent.mkdir(parents=True, exist_ok=True)
        (root / name).write_text(name)

    out, found = make_depot.make_depot(tmp_path / "package", tmp_path / "depot")

    assert found == platform
    assert files(out) == {*GAME, *kept, make_depot.MARKER}
    assert files(root) == {*GAME, *kept, *left}
    with pytest.raises(SystemExit, match="not empty"):
        make_depot.make_depot(root, out)


def test_no_package(tmp_path):
    with pytest.raises(SystemExit, match="found 0"):
        make_depot.make_depot(tmp_path, tmp_path / "depot")
