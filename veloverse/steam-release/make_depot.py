#!/usr/bin/env python3
"""Turns a packaged build into the folder Steam uploads as one platform's depot.

Usage: make_depot.py PACKAGE [--out DIR]

PACKAGE is the packaged game's folder (the one holding Engine/ and Veloverse/), or the folder
above it holding Linux/ or Windows/. DIR defaults to steam-release/depots/<platform>, where the
SteamPipe scripts in steampipe/ read it; it must be missing or empty. Files are hard-linked so the
depot takes no extra disk space, falling back to copying when the package is on another filesystem.
If the game's executable isn't already executable, that one file is copied and made executable
instead of linked, so the package is never modified.

The depot holds the game alone. Left out: the start script and the bootstrap exe (Steam starts the
game's executable directly), the prerequisites installer, engine tools, Vulkan debug layers, debug
symbols, build manifests, the release README and anything a test run saved.
"""

import argparse
import errno
import os
import shutil
import struct
import sys
from pathlib import Path

GAMES = {
    "linux": "Veloverse/Binaries/Linux/Veloverse",
    "windows": "Veloverse/Binaries/Win64/Veloverse.exe",
}
STEAM_LIBS = {
    "linux": "libsteam_api.so",
    "windows": "steam_api64.dll",
}


def find_game(package: Path) -> tuple[Path, str]:
    """The folder holding the game, and its platform."""
    found = [
        (root, platform)
        for root in (package, package / "Linux", package / "Windows")
        for platform, game in GAMES.items()
        if (root / game).is_file()
    ]
    if len(found) != 1:
        sys.exit(f"make_depot: want one packaged game under {package}, found {len(found)}")
    return found[0]


def shipped(path: Path) -> bool:
    """Whether the depot gets this file, a path relative to the game's folder."""
    parts, name = path.parts, path.name
    # The start script, Windows' bootstrap exe, the release README and UAT's manifests.
    launchers = ("Veloverse.sh", "Veloverse.exe", "README.md")
    if len(parts) == 1 and (name in launchers or name.startswith("Manifest_")):
        return False
    if "Saved" in parts or parts[:2] == ("Engine", "Extras"):
        return False
    if path.suffix.lower() in (".debug", ".sym", ".pdb"):
        return False
    return not ("Vulkan" in parts and name.startswith(("VkLayer_", "libVkLayer_")))


def _read_cstr(data: bytes, offset: int) -> str | None:
    if offset < 0 or offset >= len(data):
        return None
    end = data.find(b"\x00", offset)
    if end == -1:
        return None
    return data[offset:end].decode("utf-8", errors="ignore")


def _elf_needed(path: Path) -> set[str]:
    """Shared libraries listed in an ELF binary's DT_NEEDED entries."""
    try:
        data = path.read_bytes()
    except OSError:
        return set()
    if len(data) < 64 or data[:4] != b"\x7fELF":
        return set()
    elf_class, endian_byte = data[4], data[5]
    if elf_class not in (1, 2) or endian_byte not in (1, 2):
        return set()
    endian = "<" if endian_byte == 1 else ">"
    is64 = elf_class == 2
    if is64:
        e_phoff = struct.unpack_from(f"{endian}Q", data, 32)[0]
        e_phentsize, e_phnum = struct.unpack_from(f"{endian}HH", data, 54)
        if e_phentsize < 56:
            return set()
    else:
        e_phoff = struct.unpack_from(f"{endian}I", data, 28)[0]
        e_phentsize, e_phnum = struct.unpack_from(f"{endian}HH", data, 42)
        if e_phentsize < 32:
            return set()
    loads: list[tuple[int, int, int]] = []
    dyn_off = dyn_size = 0
    for i in range(e_phnum):
        ph = e_phoff + i * e_phentsize
        if ph + e_phentsize > len(data):
            return set()
        if is64:
            p_type, _p_flags, p_offset, p_vaddr, _p_paddr, p_filesz = struct.unpack_from(
                f"{endian}IIQQQQ", data, ph
            )
        else:
            p_type, p_offset, p_vaddr, _p_paddr, p_filesz = struct.unpack_from(
                f"{endian}IIIII", data, ph
            )
        if p_type == 1:  # PT_LOAD
            loads.append((p_vaddr, p_filesz, p_offset))
        elif p_type == 2:  # PT_DYNAMIC
            dyn_off, dyn_size = p_offset, p_filesz
    if not dyn_off or not dyn_size or dyn_off + dyn_size > len(data):
        return set()

    def vaddr_to_offset(addr: int) -> int | None:
        for vaddr, filesz, offset in loads:
            if vaddr <= addr < vaddr + filesz:
                return offset + (addr - vaddr)
        return None

    ent_fmt = f"{endian}QQ" if is64 else f"{endian}II"
    ent_size = struct.calcsize(ent_fmt)
    needed_offs: list[int] = []
    strtab_vaddr = strtab_size = 0
    for pos in range(dyn_off, dyn_off + dyn_size - ent_size + 1, ent_size):
        tag, val = struct.unpack_from(ent_fmt, data, pos)
        if tag == 0:  # DT_NULL
            break
        if tag == 1:  # DT_NEEDED
            needed_offs.append(val)
        elif tag == 5:  # DT_STRTAB
            strtab_vaddr = val
        elif tag == 10:  # DT_STRSZ
            strtab_size = val
    strtab_off = vaddr_to_offset(strtab_vaddr)
    if strtab_off is None or strtab_off >= len(data):
        return set()
    strtab_end = min(len(data), strtab_off + strtab_size) if strtab_size else len(data)
    strtab = data[strtab_off:strtab_end]
    out: set[str] = set()
    for off in needed_offs:
        name = _read_cstr(strtab, off)
        if name:
            out.add(name)
    return out


def _pe_imports(path: Path) -> set[str]:
    """DLL names from a PE binary's import and delay-load import directories."""
    try:
        data = path.read_bytes()
    except OSError:
        return set()
    if len(data) < 0x40 or data[:2] != b"MZ":
        return set()
    pe_off = struct.unpack_from("<I", data, 0x3C)[0]
    if pe_off + 24 > len(data) or data[pe_off : pe_off + 4] != b"PE\x00\x00":
        return set()
    num_sections = struct.unpack_from("<H", data, pe_off + 6)[0]
    opt_size = struct.unpack_from("<H", data, pe_off + 20)[0]
    opt_off = pe_off + 24
    if opt_off + opt_size > len(data) or opt_size < 96:
        return set()
    magic = struct.unpack_from("<H", data, opt_off)[0]
    if magic == 0x20B and opt_size >= 112:  # PE32+
        num_dirs = struct.unpack_from("<I", data, opt_off + 108)[0]
        dirs_off = opt_off + 112
    elif magic == 0x10B:  # PE32
        num_dirs = struct.unpack_from("<I", data, opt_off + 92)[0]
        dirs_off = opt_off + 96
    else:
        return set()
    sec_off = opt_off + opt_size
    sections: list[tuple[int, int, int]] = []
    for i in range(num_sections):
        sh = sec_off + i * 40
        if sh + 40 > len(data):
            return set()
        vsize, vaddr, raw_size, raw_ptr = struct.unpack_from("<IIII", data, sh + 8)
        sections.append((vaddr, max(vsize, raw_size), raw_ptr))

    def rva_to_offset(rva: int) -> int | None:
        for vaddr, span, raw_ptr in sections:
            if vaddr <= rva < vaddr + span:
                off = raw_ptr + (rva - vaddr)
                return off if 0 <= off < len(data) else None
        return None

    out: set[str] = set()
    for dir_index, entry_size, name_field_off in ((1, 20, 12), (13, 32, 4)):
        if dir_index >= num_dirs or dirs_off + (dir_index + 1) * 8 > opt_off + opt_size:
            continue
        dir_rva, dir_size = struct.unpack_from("<II", data, dirs_off + dir_index * 8)
        if not dir_rva:
            continue
        table_off = rva_to_offset(dir_rva)
        if table_off is None:
            continue
        limit = min(len(data), table_off + dir_size) if dir_size >= entry_size else len(data)
        pos = table_off
        while pos + entry_size <= limit:
            entry = data[pos : pos + entry_size]
            if not any(entry):
                break
            name_rva = struct.unpack_from("<I", entry, name_field_off)[0]
            if name_rva == 0:
                break
            name_off = rva_to_offset(name_rva)
            name = _read_cstr(data, name_off) if name_off is not None else None
            if name:
                out.add(name.lower())
            pos += entry_size
    return out


def links_steam(game_path: Path, platform: str) -> bool:
    """Whether the game executable links or delay-loads the Steamworks runtime library."""
    if platform == "linux":
        return any(
            name == "libsteam_api.so" or name.startswith("libsteam_api.so.")
            for name in _elf_needed(game_path)
        )
    if platform == "windows":
        return any(name in ("steam_api64.dll", "steam_api.dll") for name in _pe_imports(game_path))
    return False


def _place(source: Path, dest: Path, *, copy: bool = False) -> None:
    dest.parent.mkdir(parents=True, exist_ok=True)
    if not copy:
        try:
            os.link(source, dest)
            return
        except OSError as exc:
            if exc.errno != errno.EXDEV:
                raise
    shutil.copy2(source, dest)


def make_depot(package: Path, out: Path | None = None) -> tuple[Path, str]:
    root, platform = find_game(package)
    out = out or Path(__file__).resolve().parent / "depots" / platform
    if out.resolve().is_relative_to(root.resolve()):
        sys.exit(f"make_depot: {out} is inside the package")
    if out.exists() and (not out.is_dir() or any(out.iterdir())):
        sys.exit(f"make_depot: {out} is not empty; remove it first")
    if not any((root / "Veloverse/Content/Paks").glob("*.pak")):
        sys.exit(f"make_depot: {root} has no cooked content")
    game = Path(GAMES[platform])
    sources = [source for source in sorted(root.rglob("*")) if source.is_file()]
    for source in sources:
        relative = source.relative_to(root)
        if relative.name.lower() == "steam_appid.txt":
            sys.exit(f"make_depot: refusing steam_appid.txt in package ({relative})")
    kept = [
        (source, source.relative_to(root))
        for source in sources
        if shipped(source.relative_to(root))
    ]
    if links_steam(root / game, platform):
        want_lib = STEAM_LIBS[platform]
        has_lib = any(relative.name.lower() == want_lib.lower() for _, relative in kept)
        if not has_lib:
            sys.exit(f"make_depot: {game} links {want_lib}, but none was found in the depot")
    for source, relative in kept:
        needs_chmod = relative == game and not (source.stat().st_mode & 0o100)
        _place(source, out / relative, copy=needs_chmod)
        if needs_chmod:
            (out / relative).chmod(0o755)
    return out, platform


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.partition("\n")[0])
    parser.add_argument("package", type=Path)
    parser.add_argument("--out", type=Path)
    args = parser.parse_args()
    out, platform = make_depot(args.package, args.out)
    files = [path for path in out.rglob("*") if path.is_file()]
    print(f"{platform} depot: {out}")
    print(f"{len(files)} files, {sum(path.stat().st_size for path in files)} bytes")


if __name__ == "__main__":
    main()
