"""The Unreal Engine notice matches in scripts/unreal_notice.txt, Credits, and packaging."""

import re
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parent
NOTICE_FILE = HERE / "unreal_notice.txt"
SOUND_CREDITS = REPO / "Veloverse" / "Source" / "Veloverse" / "Private" / "SoundCredits.h"


def _unescape_u(text: str) -> str:
    return re.sub(r"\\u([0-9a-fA-F]{4})", lambda m: chr(int(m.group(1), 16)), text)


def test_unreal_notice_lines():
    lines = NOTICE_FILE.read_text(encoding="utf-8").splitlines()
    assert len(lines) == 2
    assert lines[0] == (
        "Veloverse uses Unreal\u00ae Engine. Unreal\u00ae is a trademark or registered trademark "
        "of Epic Games, Inc. in the United States of America and elsewhere."
    )
    assert re.fullmatch(
        r"Unreal\u00ae Engine, Copyright 1998 \u2013 20\d\d,"
        r" Epic Games, Inc\. All rights reserved\.",
        lines[1],
    )


def test_sound_credits_matches_unreal_notice():
    lines = NOTICE_FILE.read_text(encoding="utf-8").splitlines()
    header = SOUND_CREDITS.read_text(encoding="utf-8")
    for name, expected in zip(("RideEngineNotice", "RideEngineCopyright"), lines, strict=True):
        m = re.search(rf'{name}\s*=\s*TEXT\("([^"]+)"\);', header)
        assert m, f"{name} not found in SoundCredits.h"
        assert _unescape_u(m.group(1)) == expected


def test_packaging_scripts_reference_unreal_notice():
    for rel in ("scripts/package.sh", "scripts/windows/build.ps1"):
        text = (REPO / rel).read_text(encoding="utf-8")
        assert "unreal_notice.txt" in text, rel
        assert "NOTICES.txt" in text, rel
