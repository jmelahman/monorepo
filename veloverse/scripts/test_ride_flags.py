"""scripts/ride_test.sh refuses the flag pairs the game warns about: the two lists must match."""

import pathlib
import re

ROOT = pathlib.Path(__file__).resolve().parent.parent


def test_ride_test_and_the_game_list_the_same_flag_pairs():
    script = (ROOT / "scripts/ride_test.sh").read_text()
    listed = re.search(r"^needs=\(\n(.*?)^\)", script, re.M | re.S).group(1)
    in_script = [tuple(line.split(":")) for line in listed.split()]

    game = (ROOT / "Veloverse/Source/Veloverse/Private/RidePawn.cpp").read_text()
    table = re.search(r"Needs\[\]\[2\] = \{\n(.*?)\n\t\};", game, re.S).group(1)
    in_game = re.findall(r'\{TEXT\("([^"]+)"\), TEXT\("([^"]+)"\)\}', table)

    assert in_script
    assert in_script == in_game
