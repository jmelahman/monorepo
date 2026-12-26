"""make_depot.py on a made-up package of each platform."""

import errno
import stat
import struct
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


def _fake_elf64(needed: list[str]) -> bytes:
    """Minimal ELF64 LE executable with PT_LOAD + PT_DYNAMIC listing DT_NEEDED entries."""
    strtab = b"\x00"
    offsets: list[int] = []
    for name in needed:
        offsets.append(len(strtab))
        strtab += name.encode("utf-8") + b"\x00"
    dyn_entries = [(1, off) for off in offsets] + [
        (5, 0x1000),  # DT_STRTAB
        (10, len(strtab)),  # DT_STRSZ
        (0, 0),  # DT_NULL
    ]
    dyn_bytes = b"".join(struct.pack("<QQ", tag, val) for tag, val in dyn_entries)
    ph_off = 64
    ph_size = 56
    strtab_off = ph_off + 2 * ph_size
    dyn_off = strtab_off + len(strtab)
    total = dyn_off + len(dyn_bytes)
    ehdr = bytearray(64)
    ehdr[:4] = b"\x7fELF"
    ehdr[4] = 2  # ELFCLASS64
    ehdr[5] = 1  # ELFDATA2LSB
    struct.pack_into("<Q", ehdr, 32, ph_off)
    struct.pack_into("<HH", ehdr, 54, ph_size, 2)
    ph_load = struct.pack(
        "<IIQQQQQQ", 1, 4, strtab_off, 0x1000, 0x1000, len(strtab), len(strtab), 0x1000
    )
    ph_dyn = struct.pack(
        "<IIQQQQQQ", 2, 4, dyn_off, 0x2000, 0x2000, len(dyn_bytes), len(dyn_bytes), 8
    )
    blob = bytes(ehdr) + ph_load + ph_dyn + strtab + dyn_bytes
    assert len(blob) == total
    return blob


def _fake_pe64(imports: list[str], *, delay: bool = False) -> bytes:
    """Minimal PE32+ executable with imports in either the regular or delay-load directory."""
    pe_off = 0x40
    num_dirs = 16
    opt_size = 112 + num_dirs * 8
    sec_off = pe_off + 24 + opt_size
    raw_ptr = 0x200
    vaddr = 0x1000
    entry_size = 32 if delay else 20
    name_field_off = 4 if delay else 12
    table_len = (len(imports) + 1) * entry_size
    names_blob = bytearray()
    table = bytearray(table_len)
    for idx, dll in enumerate(imports):
        name_rva = vaddr + table_len + len(names_blob)
        names_blob += dll.encode("ascii") + b"\x00"
        struct.pack_into("<I", table, idx * entry_size + name_field_off, name_rva)
    sec_data = bytes(table) + bytes(names_blob)
    buf = bytearray(raw_ptr + len(sec_data))
    buf[:2] = b"MZ"
    struct.pack_into("<I", buf, 0x3C, pe_off)
    buf[pe_off : pe_off + 4] = b"PE\x00\x00"
    struct.pack_into("<H", buf, pe_off + 6, 1)  # NumberOfSections
    struct.pack_into("<H", buf, pe_off + 20, opt_size)
    opt_off = pe_off + 24
    struct.pack_into("<H", buf, opt_off, 0x20B)  # PE32+
    struct.pack_into("<I", buf, opt_off + 108, num_dirs)
    dir_index = 13 if delay else 1
    struct.pack_into("<II", buf, opt_off + 112 + dir_index * 8, vaddr, table_len)
    struct.pack_into("<IIII", buf, sec_off + 8, len(sec_data), vaddr, len(sec_data), raw_ptr)
    buf[raw_ptr : raw_ptr + len(sec_data)] = sec_data
    return bytes(buf)


@pytest.mark.parametrize("platform", CASES)
@pytest.mark.parametrize(
    "appid_path",
    [
        "steam_appid.txt",
        "Veloverse/Binaries/Linux/steam_appid.txt",
        "Veloverse/Binaries/Win64/STEAM_APPID.TXT",
        "Veloverse/Saved/steam_appid.txt",
    ],
)
def test_refuses_steam_appid_txt(tmp_path, platform, appid_path):
    root, _, _ = write_package(tmp_path, platform)
    bad = root / appid_path
    bad.parent.mkdir(parents=True, exist_ok=True)
    bad.write_text("5971810")

    with pytest.raises(SystemExit, match=r"steam_appid\.txt"):
        make_depot.make_depot(tmp_path / "package", tmp_path / "depot")
    assert not (tmp_path / "depot").exists()


def test_linux_requires_libsteam_api_when_linked(tmp_path):
    root, _, _ = write_package(tmp_path, "linux")
    (root / make_depot.GAMES["linux"]).write_bytes(_fake_elf64(["libc.so.6", "libsteam_api.so"]))

    with pytest.raises(SystemExit, match=r"libsteam_api\.so"):
        make_depot.make_depot(tmp_path / "package", tmp_path / "depot")
    assert not (tmp_path / "depot").exists()

    lib = (
        root
        / "Engine/Binaries/ThirdParty/Steamworks/Steamv164"
        / "x86_64-unknown-linux-gnu/libsteam_api.so"
    )
    lib.parent.mkdir(parents=True, exist_ok=True)
    lib.write_bytes(b"so")

    out, found = make_depot.make_depot(tmp_path / "package", tmp_path / "depot")
    assert found == "linux"
    assert (out / lib.relative_to(root)).is_file()


def test_linux_without_steam_link_does_not_require_so(tmp_path):
    root, _, _ = write_package(tmp_path, "linux")
    (root / make_depot.GAMES["linux"]).write_bytes(_fake_elf64(["libc.so.6"]))

    out, found = make_depot.make_depot(tmp_path / "package", tmp_path / "depot")
    assert found == "linux"
    assert out.is_dir()


@pytest.mark.parametrize("delay", [False, True])
def test_windows_requires_steam_dll_when_linked(tmp_path, delay):
    root, _, _ = write_package(tmp_path, "windows")
    (root / make_depot.GAMES["windows"]).write_bytes(
        _fake_pe64(["KERNEL32.dll", "steam_api64.dll"], delay=delay)
    )

    with pytest.raises(SystemExit, match=r"steam_api64\.dll"):
        make_depot.make_depot(tmp_path / "package", tmp_path / "depot")
    assert not (tmp_path / "depot").exists()

    dll = root / "Engine/Binaries/ThirdParty/Steamworks/Steamv164/Win64/steam_api64.dll"
    dll.parent.mkdir(parents=True, exist_ok=True)
    dll.write_bytes(b"dll")

    out, found = make_depot.make_depot(tmp_path / "package", tmp_path / "depot")
    assert found == "windows"
    assert (out / dll.relative_to(root)).is_file()


def test_windows_without_steam_link_does_not_require_dll(tmp_path):
    root, _, _ = write_package(tmp_path, "windows")
    (root / make_depot.GAMES["windows"]).write_bytes(_fake_pe64(["KERNEL32.dll"], delay=True))

    out, found = make_depot.make_depot(tmp_path / "package", tmp_path / "depot")
    assert found == "windows"
    assert out.is_dir()
