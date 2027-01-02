"""Render a listen-through of Inner Sound: one WAV per region, the falls and a region change.

Rides real v2_1 roads through scripts/inner_sound_render.cpp (the game's own mixing headers) and
writes listen.html beside the WAVs. Nothing is installed. Run from veloverse/:

    nix develop -c python3 scripts/render_inner_sound.py --recordings <cuts> \
        --beds <Content/Audio> \
        --field <inner_sound_field.bin>
"""

import argparse
import html
import json
import math
import pathlib
import re
import struct
import subprocess
import wave

import numpy as np
import scratch
from cache_dir import ue_dir
from v2_1 import atlas

ROOT = pathlib.Path(__file__).resolve().parents[1]
HZ = 30
SPEED = 7.0  # m/s
EYE = 1.6  # camera above the road
REGIONS = [
    "Lakefront",
    "Turquoise Cay",
    "Dune Well",
    "Olive Steps",
    "Jade Gorge",
    "West Shelf",
    "Basalt & Steam",
    "The Crown",
]
AUTO, DUSK, NIGHT = (0, 35.0), (3, 6.0), (4, -20.0)


class Road:
    def __init__(self, key, points):
        self.key = key
        self.p = np.array(points)
        self.s = np.concatenate([[0], np.cumsum(np.linalg.norm(np.diff(self.p, axis=0), axis=1))])

    def at(self, s):
        return np.array([np.interp(s, self.s, self.p[:, k]) for k in range(3)])

    def nearest(self, xy):
        dense = np.arange(0, self.s[-1], 2.0)
        d = [math.dist(self.at(s)[:2], xy[:2]) for s in dense]
        return float(dense[int(np.argmin(d))]), float(min(d))


def ride(road, centre, seconds, region=None, time=AUTO, cave=None):
    """Rows riding `road` for `seconds`, passing arc length `centre` half way."""
    length = SPEED * seconds
    start = min(max(centre - length / 2, 0), max(road.s[-1] - length, 0))
    region = REGIONS.index(region or atlas.LINK_REGIONS[road.key])
    rows = []
    for i in range(int(seconds * HZ)):
        s = min(start + SPEED * i / HZ, road.s[-1])
        here, ahead = road.at(s), road.at(min(s + 4, road.s[-1]))
        f = ahead[:2] - here[:2]
        f = f / (np.linalg.norm(f) or 1)
        inside = int(cave is not None and cave[0] <= s <= cave[1])
        rows.append([*(here + np.array([0, 0, EYE])), *f, region, *time, inside, 0])
    return rows


def near(roads, point, region=None):
    """The road (of `region`, if given) passing closest to `point`, and where."""
    picked = [r for r in roads if region is None or atlas.LINK_REGIONS[r.key] == region]
    found = [(r.nearest(point), r) for r in picked]
    (s, dist), road = min(found, key=lambda f: f[0][1])
    return road, s, dist


def shore(roads, region, field):
    """The (road, arc length) in `region` closest to the sea, by the sound field."""
    head, data = field
    _, width, height, ox, oy, extent = head
    best = None
    for road in (r for r in roads if atlas.LINK_REGIONS[r.key] == region):
        s = np.arange(0, road.s[-1], 10.0)
        p = np.array([road.at(v) for v in s])
        col = np.rint((p[:, 0] * 100 - ox) / extent * (width - 1)).astype(int)
        row = np.rint((p[:, 1] * 100 - oy) / extent * (height - 1)).astype(int)
        sea = data[row, col, 0].astype(float)
        # The best quarter kilometre, not the single best point.
        window = np.convolve(sea, np.ones(25) / 25, mode="same")[12:-12]
        i = int(np.argmin(window))
        if best is None or window[i] < best[0]:
            best = (window[i], road, float(s[i + 12]))
    return best[1], best[2]


def scenarios(roads, places, field):
    middle = {r.key: r.s[-1] / 2 for r in roads}
    by_key = {r.key: r for r in roads}

    def spot(point, region, seconds=40, time=AUTO, as_region=None):
        road, s, dist = near(roads, point, region)
        rows = ride(road, s, seconds, region=as_region, time=time)
        return rows, f"{road.key} road, passing within {dist:.0f} m"

    def longest(region):
        road = max((r for r in roads if atlas.LINK_REGIONS[r.key] == region), key=lambda r: r.s[-1])
        return road, middle[road.key]

    def middle_of(region, time=AUTO, seconds=40):
        road, s = longest(region)
        return ride(road, s, seconds, time=time), f"middle of the {road.key} road"

    out = []

    def add(name, title, what, made, **extra):
        rows, where = made
        out.append(
            {"name": name, "title": title, "what": what, "where": where, "rows": rows} | extra
        )

    def coast(region, time=AUTO):
        road, s = shore(roads, region, field)
        return ride(road, s, 40, time=time), f"the {road.key} road where it is closest to the sea"

    square, boats = places["square"], places["boat"]
    add(
        "lakefront",
        "Lakefront",
        "quiet waterfront, city hum, street and square voices, rigging and rope near boats",
        spot(square, "Lakefront", 45),
    )
    add(
        "lakefront_moorings",
        "Lakefront, at the moorings",
        "the same, passing the boats",
        spot(boats, None, 30),
    )
    add("cay", "Turquoise Cay", "surf on sand, palm wind", coast("Turquoise Cay"))
    add(
        "dune",
        "Dune Well",
        "the existing desert breeze only: nothing new here",
        middle_of("Dune Well"),
    )
    add("olive", "Olive Steps, day", "both insect takes", middle_of("Olive Steps"))
    add(
        "olive_night",
        "Olive Steps, night",
        "crickets take over from the insects",
        middle_of("Olive Steps", NIGHT),
    )
    add(
        "jade",
        "Jade Gorge, day",
        "birds by the stream, frogs, river",
        spot(places["gorge"], "Jade Gorge"),
    )
    add(
        "jade_night",
        "Jade Gorge, night",
        "frogs, crickets, owl",
        spot(places["gorge"], "Jade Gorge", 60, NIGHT),
    )
    add("west", "West Shelf, dusk", "surf and evening insects", coast("West Shelf", DUSK))
    add(
        "basalt",
        "Basalt and Steam",
        "bubbling and hiss as you pass the baths",
        spot(places["vents"], None, 40, as_region="Basalt & Steam"),
    )
    add(
        "crown",
        "The Crown",
        "high wind; a glacier crack is rare (one should come in this minute)",
        spot(places["glacier"], "The Crown", 60),
    )
    add("river", "The river crossing", "the wide river under the road", spot(places["river"], None))
    add(
        "stream",
        "Gorge stream",
        "the stream below the falls, by the road",
        spot(places["stream"], None),
    )
    portal_a, portal_b = places["portals"]
    road, a, _ = near(roads, portal_a)
    b = road.nearest(portal_b)[0]
    add(
        "cave",
        "Lantern Cut",
        "drips and echo once inside the tunnel",
        (
            ride(road, (a + b) / 2, 40, cave=sorted((a, b))),
            f"{road.key} road through the portals",
        ),
    )

    # The falls: up to the junction on the JF road, then away on the FJ road.
    past = ride(by_key["JF"], by_key["JF"].s[-1], 35) + ride(by_key["FJ"], 0, 35)
    for name, title, flags in (
        ("falls_ride_past", "Jade Falls ride-past (recordings)", []),
        ("falls_ride_past_generated", "Jade Falls ride-past (today's roar)", ["--generated"]),
    ):
        add(
            name,
            title,
            "compare these two: the same ride, closest to the pool at 35 s. The one with today's "
            "roar has none of the new recordings at all",
            (past, "JF road into FJ road"),
            flags=flags,
        )

    add(
        "storm",
        "Worst case: falls, rain and music",
        "the falls ride-past in heavy rain with the menu music on: nothing should crackle",
        (past, "JF road into FJ road"),
        flags=["--rain", "--music"],
    )

    # A ride across a region boundary.
    crown = by_key["FM"]
    jade = by_key["JF"]
    first = ride(jade, jade.s[-1], 25)
    second = ride(crown, 0, 40)
    add(
        "region_change",
        "Region change: Jade Gorge to The Crown",
        "the label changes at 25 s; beds should cross over in about 5 s with no click",
        (first + second, "JF road onto FM road"),
    )
    cay = coast("Turquoise Cay")[0][: 12 * HZ]
    jump = spot(square, "Lakefront", 12)[0]
    jump[0][-1] = 1
    add(
        "teleport",
        "Teleport: Cay to Lakefront",
        "a jump at 12 s: the old place goes at once, the new one comes in within a second",
        (cay + jump, "two places"),
    )
    return out


def portals():
    text = (ROOT / "Veloverse/Config/DefaultGame.ini").read_text()
    section = text[text.index("[Veloverse.InnerSound]") :]
    return [
        tuple(float(v) for v in re.search(rf"{key}=\(X=(.+?),Y=(.+?),Z=(.+?)\)", section).groups())
        for key in ("PortalA", "PortalB")
    ]


def read_field(path):
    raw = pathlib.Path(path).read_bytes()
    head = struct.unpack("<4sIIfff", raw[:24])
    return head, np.frombuffer(raw[24:], np.uint8).reshape(head[2], head[1], 6)


def level(path):
    with wave.open(str(path)) as w:
        a = np.frombuffer(w.readframes(w.getnframes()), np.int16).astype(float) / 32768
    return (
        20 * math.log10(math.sqrt(float(np.mean(a**2))) + 1e-9),
        20 * math.log10(float(np.abs(a).max()) + 1e-9),
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--recordings", required=True)
    parser.add_argument("--beds", required=True)
    parser.add_argument("--field", required=True)
    parser.add_argument("--src", default=f"{ue_dir()}/world_gen/v2_1")
    parser.add_argument("--out", default=None)
    args = parser.parse_args()
    out = pathlib.Path(args.out or scratch.scratch_path("audio", "listen"))
    out.mkdir(parents=True, exist_ok=True)
    src = pathlib.Path(args.src)
    load = {
        n: json.loads((src / f"{n}.json").read_text())
        for n in ("routes", "jade", "placements", "lakefront")
    }
    roads = [Road(r["key"], r["xyz"]) for r in load["routes"]["network"]["roads"]]
    marks = {m["asset"]: m for m in load["placements"]["landmarks"]}
    boats = [i["xyz"] for i in load["lakefront"]["items"] if i["mesh"] == "boat_dinghy"]
    places = {
        "square": (-582, 3148),
        "boat": boats[0],
        "falls": marks["Waterfall"]["xyz"],
        "gorge": load["jade"]["samples"][2600][:3],
        "vents": (-2609, -3156),
        "glacier": marks["Glacier"]["xyz"],
        "river": (398, 2992),
        "stream": (227, 1232),
        "portals": portals(),
    }
    binary = out / "render"
    subprocess.run(
        [
            "g++", "-std=c++20", "-O2", "-Wall", "-Wextra", "-Werror",
            "-I", str(ROOT / "Veloverse/Source/Veloverse/Public"),
            str(ROOT / "scripts/inner_sound_render.cpp"), "-o", str(binary),
        ],
        check=True,
    )  # fmt: skip
    table, notes = [], set()
    for sc in scenarios(roads, places, read_field(args.field)):
        path = out / f"{sc['name']}.txt"
        path.write_text("".join(" ".join(f"{v:.6g}" for v in row) + "\n" for row in sc["rows"]))
        wav = out / f"{sc['name']}.wav"
        run = subprocess.run(
            [str(binary), str(path), str(wav), args.recordings, args.beds, args.field,
             *sc.get("flags", [])],
            check=True, capture_output=True, text=True,
        )  # fmt: skip
        path.unlink()
        notes.update(run.stderr.splitlines())
        rms, peak = level(wav)
        world, bike, top = (
            float(v) for v in re.search(r"^levels (\S+) (\S+) (\S+)", run.stdout, re.M).groups()
        )
        calls = [line.split()[1:3] for line in run.stdout.splitlines() if line.startswith("call")]
        heard = ", ".join(f"{name} at {float(t):.0f} s" for t, name in calls)
        print(
            f"{sc['name']:28s} world {world:6.1f}  bike {bike:6.1f}  mix {rms:6.1f} dBFS  "
            f"peak {peak:6.1f} (pre-clip {20 * math.log10(top):5.1f})  {sc['where']}  {heard}"
        )
        table.append(
            f"<h2>{html.escape(sc['title'])}</h2><p>{html.escape(sc['what'])}<br>"
            f"<small>{html.escape(sc['where'])}; world {world:.0f} dBFS, your bike {bike:.0f}, "
            f"mix peak {peak:.0f}"
            f"{'; calls: ' + heard if heard else ''}</small></p>"
            f'<audio controls preload="none" src="{sc["name"]}.wav"></audio>'
        )
    binary.unlink()
    print(*sorted(notes), sep="\n")
    (out / "listen.html").write_text(
        '<!DOCTYPE html><meta charset="utf-8"><title>Inner Sound listen-through</title>'
        "<style>body{font:15px sans-serif;max-width:800px;margin:2em auto;padding:0 1em}"
        "audio{width:100%}</style><h1>Inner Sound listen-through</h1>"
        "<p>The game's mixing code, rendered offline at the default volumes (Master 85%, "
        "Bike and Ambience 100%, Music 80%), with your own bike, wind and tyres at 25 km/h. "
        "Left out: birds and traffic. Not yet heard in the game.</p>" + "".join(table)
    )
    print(out / "listen.html")


if __name__ == "__main__":
    main()
