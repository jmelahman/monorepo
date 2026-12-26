"""Make a demo rider's folder: rides, profile and climb history for pictures of the stats pages.

    python3 scripts/make_demo_rides.py HOME [--date 2026-12-26] [--roads roads.json]

writes HOME/.config/Veloverse as the game would (RideRecord.cpp, RideSegments.cpp): 48 rides on
the current routes up to --date, each simulated second by second along the route's real heights.
Every number the pages show (bests, power curve, load, climb times, XP) is worked out from those
samples with the game's own rules, so they agree with each other. The newest ride is the one for
the ride summary: a 12 s sprint, 470 W for 1 min, 325 W for 5 min and 280 W for 20 min.

Then start the game with HOME=HOME XDG_CONFIG_HOME=HOME/.config. It refuses the user's real home
and any folder with rides it did not make. Standard library only, so it also runs inside vv.
"""

import argparse
import bisect
import datetime as dt
import itertools
import json
import math
import os
import pwd
import random
import shutil
import sys
from pathlib import Path

FTP, WEIGHT_KG, BIKE_KG, MAX_BPM = 268, 74, 9, 188
MARK = ".demo-rides"
CURVE_S = (1, 5, 15, 30, 60, 120, 300, 600, 1200, 1800, 3600, 7200)  # RideReview.h
BEST_S = (5, 60, 300, 1200, 3600)  # RideStats.h
ZONE_TOPS = (0.55, 0.75, 0.90, 1.05, 1.20, 1.50)

# Each route's length in the game and its timed climbs (start m, length m, name), from the
# "RIDE segment" lines the game logs as it opens a route. A climb can cross the start line.
ROUTES = {
    "The Grand Tour": (
        73400,
        [
            (27790, 6750, "Greenwood climb"),
            (42700, 3880, "Frostholm climb"),
            (48480, 840, "Frostholm climb 2"),
            (54640, 3290, "Frostholm climb 3"),
        ],
    ),
    "Mainland Classic": (
        51500,
        [(24720, 1440, "The Coast climb"), (31170, 2710, "The Coast climb 2")],
    ),
    "Vael & Frostholm Pass": (
        40400,
        [
            (6400, 930, "Greenwood climb"),
            (11110, 3430, "Greenwood climb 2"),
            (15630, 3470, "Frostholm climb"),
            (22100, 840, "Frostholm climb 2"),
            (28270, 2370, "Frostholm climb 3"),
        ],
    ),
    "Greenwood Forest Loop": (
        25400,
        [(2500, 780, "The Coast climb"), (21440, 3110, "Greenwood climb")],
    ),
    "Moor & Sea Cliffs": (
        19500,
        [(2980, 1150, "The Moor climb"), (19720, 2292, "The Moor climb 2")],
    ),
    "Vael Alpine Loop": (
        18900,
        [
            (8490, 1480, "Vael climb"),
            (13450, 2580, "Frostholm climb"),
            (18870, 5952, "Vael climb 2"),
        ],
    ),
    "Frostholm Snow Loop": (
        16100,
        [
            (1450, 1770, "Frostholm climb"),
            (6640, 3880, "Frostholm climb 2"),
            (12420, 840, "Frostholm climb 3"),
            (15280, 975, "Frostholm climb 4"),
        ],
    ),
    "Harbor & Viaduct Loop": (8900, []),
}

T, M, P, G, S, V, F, H = ROUTES
# The rides, oldest first: days before --date, route, kilometres, watts as a share of FTP, whether
# it was a finished workout, and its hard efforts as (share of the ride, seconds, watts).
RIDES = [
    (101, H, 26.8, 0.62, 0, ()),
    (99, G, 25.6, 0.66, 0, ()),
    (97, S, 39.4, 0.66, 0, ((0.5, 300, 306),)),
    (94, M, 51.8, 0.64, 0, ()),
    (92, H, 35.6, 0.68, 1, ((0.3, 60, 420), (0.5, 60, 425), (0.7, 60, 418))),
    (90, V, 38.4, 0.66, 0, ()),
    (87, G, 50.9, 0.64, 0, ()),
    (85, F, 32.4, 0.67, 0, ()),
    (83, H, 26.8, 0.62, 0, ((0.8, 12, 860),)),
    (80, P, 40.6, 0.68, 0, ()),
    (78, S, 39.4, 0.68, 1, ((0.3, 480, 288), (0.6, 480, 290))),
    (76, G, 25.6, 0.64, 0, ()),
    (73, T, 73.7, 0.66, 0, ()),
    (71, H, 26.8, 0.60, 0, ()),
    (69, V, 38.4, 0.69, 0, ()),
    (66, M, 51.8, 0.67, 0, ()),
    (64, S, 39.4, 0.70, 1, ((0.25, 240, 318), (0.45, 240, 320), (0.65, 240, 316))),
    (62, F, 32.4, 0.68, 0, ()),
    (59, P, 40.6, 0.70, 0, ()),
    (57, H, 35.6, 0.64, 0, ((0.6, 14, 905),)),
    (55, G, 50.9, 0.67, 0, ()),
    (52, M, 51.8, 0.70, 0, ()),
    (50, V, 38.4, 0.70, 0, ()),
    (48, H, 35.6, 0.72, 1, ((0.3, 1200, 266),)),
    (45, T, 73.7, 0.69, 0, ()),
    (43, H, 26.8, 0.60, 0, ()),
    (41, S, 39.4, 0.70, 0, ()),
    (38, G, 50.9, 0.69, 0, ()),
    (36, F, 32.4, 0.72, 0, ()),
    (34, H, 35.6, 0.70, 1, ((0.3, 60, 448), (0.5, 60, 455), (0.7, 60, 446))),
    (31, P, 40.6, 0.72, 0, ()),
    (29, V, 38.4, 0.72, 0, ()),
    (27, M, 51.8, 0.70, 0, ()),
    (24, S, 39.4, 0.72, 0, ((0.4, 12, 940),)),
    (22, G, 25.6, 0.74, 1, ((0.2, 480, 292), (0.6, 480, 296))),
    (20, H, 26.8, 0.62, 0, ()),
    (17, T, 73.7, 0.72, 0, ()),
    (15, H, 26.8, 0.60, 0, ()),
    (14, V, 38.4, 0.72, 0, ()),
    (12, F, 32.4, 0.72, 0, ()),
    (10, M, 51.8, 0.72, 0, ()),
    (8, S, 39.4, 0.74, 1, ((0.25, 240, 326), (0.45, 240, 328), (0.65, 240, 322))),
    (7, H, 35.6, 0.64, 0, ()),
    (6, P, 40.6, 0.74, 0, ()),
    (4, V, 38.4, 0.75, 0, ()),
    (3, G, 50.9, 0.70, 0, ()),
    (2, H, 26.8, 0.62, 0, ()),
    (1, S, 39.4, 0.72, 0, "summary"),
]


class Road:
    """A route's heights and places at the game's length, closed into a loop."""

    def __init__(self, xyz, length):
        run = [0.0]
        for a, b in itertools.pairwise(xyz):
            run.append(run[-1] + math.dist(a[:2], b[:2]))
        scale = length / run[-1]
        self.length = length
        self.step = 10.0
        self.points = []
        for i in range(int(length / self.step) + 1):
            at = min(i * self.step / scale, run[-1])
            j = min(max(bisect.bisect_right(run, at), 1), len(run) - 1)
            f = (at - run[j - 1]) / max(run[j] - run[j - 1], 1e-9)
            self.points.append(
                tuple(p + (q - p) * f for p, q in zip(xyz[j - 1], xyz[j], strict=False))
            )

    def at(self, metres):
        f = (metres % self.length) / self.step
        i = int(f)
        a = self.points[i % len(self.points)]
        b = self.points[(i + 1) % len(self.points)]
        return tuple(p + (q - p) * (f - i) for p, q in zip(a, b, strict=False))

    def grade(self, metres):
        return (self.at(metres + 25)[2] - self.at(metres - 25)[2]) / 50


def best_average(watts, window):
    if len(watts) < window:
        return 0.0
    total = best = sum(watts[:window])
    for i in range(window, len(watts)):
        total += watts[i] - watts[i - window]
        best = max(best, total)
    return best / window


def normalized(watts):
    rolling, fourth, count = 0.0, 0.0, 0
    for i, w in enumerate(watts):
        rolling += w - (watts[i - 30] if i >= 30 else 0.0)
        if i >= 29:
            fourth += (rolling / 30) ** 4
            count += 1
    return (fourth / count) ** 0.25


def climbed(heights):
    return sum(max(0.0, b - a) for a, b in itertools.pairwise(heights))


def plan(base, efforts, seconds, rng):
    """The watts asked for each second, before the road's own ups and downs."""
    if efforts == "summary":
        # A steady 20 minutes with the 5 minutes inside it, then later a minute that opens with the
        # sprint.
        blocks = [(0.30, 1200, None), (0.80, 60, None)]
    else:
        blocks = [(at, length, watts) for at, length, watts in efforts]
    held = {}
    for at, length, watts in blocks:
        start = int(seconds * at)
        if watts is not None:
            shape = [watts + rng.gauss(0, 9) for _ in range(length)]
        elif length == 1200:
            shape = [265.0] * 1200
            shape[500:800] = [325.0] * 300
            shape = [w + rng.gauss(0, 8) for w in shape]
        else:
            # 12 s of sprint that fades, then hanging on: 470 W over the minute.
            shape = [780, 860, 900, 890, 870, 840, 810, 780, 740, 700, 650, 590]
            rest = (470 * 60 - sum(shape)) / 48
            shape += [rest + 55 - 110 * i / 47 + rng.gauss(0, 5) for i in range(48)]
        # Easy before and after, as a rider would.
        for i in range(max(0, start - 60), start + length + 150):
            held[i] = base * 0.68
        for i, w in enumerate(shape):
            held[start + i] = w
    return held


def simulate(road, metres, share, efforts, rng):
    """One ride's samples, one a second, as columns."""
    mass = WEIGHT_KG + BIKE_KG + 1
    base = FTP * share
    held = plan(base, efforts, metres / 8.6, rng)
    out = {k: [] for k in ("m", "w", "rpm", "bpm", "ms", "ele_m", "east_m", "south_m")}
    at, speed, wander, bpm, second = 0.0, 4.0, 0.0, 96.0, 0
    drift = 0.0
    while at < metres:
        grade = max(-0.14, min(0.14, road.grade(at)))
        wander = 0.97 * wander + rng.gauss(0, 5)
        # Harder uphill, easier down.
        w = held.get(second)
        if w is None:
            w = base * (1.0 + max(-0.75, min(0.32, grade * 6.0))) + wander
            w *= min(1.0, 0.6 + second / 600)
            if grade < -0.05 and speed > 13:
                w = 0.0
        w = max(0.0, w)
        force = w * 0.97 / max(speed, 1.5)
        force -= mass * 9.81 * (grade + 0.0045) + 0.5 * 1.2 * 0.33 * speed * speed
        speed = max(1.6, min(speed + force / mass, 17.5))
        at += speed
        drift = min(second / 3600 * 2.5, 6)
        want = 88 + 0.31 * w + drift
        bpm += (min(want, MAX_BPM - 3) - bpm) / 28
        rpm = 0 if w < 25 else 82 + (w - base) * 0.03 - max(grade, 0) * 160 + rng.gauss(0, 1.6)
        east, south, height = road.at(at)
        for key, value, places in (
            ("m", at, 1),
            ("w", w, 0),
            ("rpm", min(max(rpm, 0), 118), 0),
            ("bpm", bpm, 0),
            ("ms", speed, 2),
            ("ele_m", height, 1),
            ("east_m", east, 1),
            ("south_m", south, 1),
        ):
            out[key].append(round(value, places) if places else round(value))
        second += 1
    return out


def summary(s):
    watts, n = s["w"], len(s["w"])
    zones = [0] * 7
    for w in watts:
        zones[sum(w >= top * FTP for top in ZONE_TOPS)] += 1
    np_w = normalized(watts)
    pedalled = [r for r in s["rpm"] if r > 0]
    bpm = sum(s["bpm"]) / n
    return {
        "seconds": n,
        "metres": s["m"][-1],
        "climbed_m": round(climbed(s["ele_m"]), 1),
        "average_w": sum(watts) / n,
        "normalized_w": np_w,
        "max_w": max(watts),
        "kj": sum(watts) / 1000,
        "average_rpm": sum(pedalled) / len(pedalled),
        "average_bpm": bpm,
        "max_bpm": max(s["bpm"]),
        "average_ms": s["m"][-1] / n,
        "intensity": np_w / FTP,
        "tss": n / 36 * (np_w / FTP) ** 2,
        "vi": np_w / (sum(watts) / n),
        "ef": np_w / bpm,
        "zone_seconds": zones,
        "best_w": [best_average(watts, d) for d in BEST_S],
    }


def time_climbs(title, s, history, when):
    """Every timed climb the ride passed whole, ranked as Segments.h does, and added to history."""
    length, climbs = ROUTES[title]
    passes = []
    for start, run, name in climbs:
        lap = 0
        while (lap * length + start + run) <= s["m"][-1]:
            passes.append((lap * length + start, start, run, name))
            lap += 1
    out = []
    for foot, start, run, name in sorted(passes):
        cross = [reach(s["m"], foot + d) for d in [*range(0, run, 10), run]]
        seconds = round(cross[-1] - cross[0], 1)
        inside = s["w"][int(cross[0]) : int(cross[-1]) + 1]
        w = round(sum(inside) / len(inside))
        h = history.setdefault(f"{title}@{start}", {"name": name, "efforts": [], "best": None})
        past = [e["s"] for e in h["efforts"]]
        pr = bool(past) and seconds < min(past) - 0.05
        rank = 1 + sum(p < seconds - 0.05 for p in past)
        out.append(
            {"name": name, "seconds": seconds, "w": w, "rank": rank, "of": len(past) + 1, "pr": pr}
        )
        h["efforts"].append({"when": when, "s": seconds, "w": w})
        if not h["best"] or seconds < h["best"]["s"]:
            splits = [round(c - cross[0], 2) for c in cross]
            h["best"] = {"s": seconds, "w": w, "step": 10, "splits": splits}
    return out


def reach(metres, at):
    """Ride seconds as the rider passes a distance."""
    i = bisect.bisect_left(metres, at)
    before = metres[i - 1] if i else 0.0
    return i + (at - before) / max(metres[i] - before, 1e-6)


def xp_of(result, climbs, workout):
    """Progress.h's RideXp."""
    return (
        math.floor(result["metres"] / 1000 * 20)
        + math.floor(result["climbed_m"] / 5)
        + 25 * len(climbs)
        + 50 * sum(c["pr"] for c in climbs)
        + 100 * bool(workout)
    )


def level_of(xp):
    level = 1
    while level < 50 and xp >= 400 + 100 * level:
        xp -= 400 + 100 * level
        level += 1
    return level, xp, 400 + 100 * level


def make(day, roads):
    """The rides (name, contents), the profile and the climb history."""
    rng = random.Random(606)
    history, rides, total = {}, [], 0
    # On a Monday the newest ride is that morning's, so "this week" is never empty.
    shift = 1 if day.weekday() == 0 else 0
    for ago, title, km, share, workout, efforts in RIDES:
        date = day - dt.timedelta(days=ago - shift)
        hour = 8 if date.weekday() >= 5 or date == day else 17
        if date == day:
            hour = 0
        started = dt.datetime.combine(date, dt.time(hour, rng.randrange(4, 50), rng.randrange(60)))
        samples = simulate(roads[title], km * 1000, share, efforts, rng)
        result = summary(samples)
        climbs = time_climbs(title, samples, history, started.isoformat())
        xp = xp_of(result, climbs, workout)
        total += xp
        ride = {
            "version": 1,
            "started": started.isoformat(),
            "route": title,
            "start_m": 0,
            "ftp_w": FTP,
            "weight_kg": WEIGHT_KG,
            "max_bpm": MAX_BPM,
            "xp": xp,
            "summary": result,
            "curve_w": [round(best_average(samples["w"], d)) for d in CURVE_S],
            "climbs": climbs,
            "samples": samples,
        }
        rides.append((started.strftime("%Y%m%d-%H%M%S.json"), ride))
    profile = {
        "ftp_w": FTP,
        "weight_kg": WEIGHT_KG,
        "bike_kg": BIKE_KG,
        "max_bpm": MAX_BPM,
        "xp": total,
        "theme": "Ember",
        "imperial": False,
        "set_up": True,
        "tune_graphics": False,
    }
    return rides, profile, history


def report(rides, profile, day):
    """What the stats page will show, for checking before the game is started."""
    sums = [r["summary"] for _, r in rides]
    level, into, needed = level_of(profile["xp"])
    print(f"rides {len(rides)}, {sum(s['metres'] for s in sums) / 1000:.1f} km,", end=" ")
    print(f"{sum(s['seconds'] for s in sums) / 3600:.1f} h,", end=" ")
    print(
        f"{sum(s['climbed_m'] for s in sums):.0f} m, {sum(s['kj'] for s in sums):.0f} kJ,", end=" "
    )
    print(f"{sum(s['tss'] for s in sums):.0f} TSS")
    print(f"xp {profile['xp']}: level {level}, {into} / {needed}")
    monday = day - dt.timedelta(days=day.weekday())
    weeks, tss = [0.0] * 12, {}
    for _, r in rides:
        date = dt.datetime.fromisoformat(r["started"]).date()
        week = 11 - (monday - date + dt.timedelta(days=6)).days // 7
        if 0 <= week < 12:
            weeks[week] += r["summary"]["metres"] / 1000
        tss[date] = tss.get(date, 0) + r["summary"]["tss"]
    print("weeks", *(round(w) for w in weeks))
    fit = tired = 0.0
    for back in range(269, -1, -1):
        load = tss.get(day - dt.timedelta(days=back), 0)
        fit += (load - fit) / 42
        tired += (load - tired) / 7
    print(f"fitness about {fit:.0f}, fatigue about {tired:.0f}")
    curve = [max(r["curve_w"][i] for _, r in rides) for i in range(12)]
    print("curve", *(f"{d}s:{w}" for d, w in zip(CURVE_S, curve, strict=True)))
    print("newest ride's best_w", *(round(b) for b in sums[-1]["best_w"]))
    best = {}
    for _, r in rides:
        for c in r["climbs"]:
            tries, old = best.get(c["name"], (0, c))
            best[c["name"]] = (tries + 1, min(old, c, key=lambda e: e["seconds"]))
    for name, (tries, c) in sorted(best.items(), key=lambda i: -i[1][1]["seconds"]):
        print(f"  {name}: {c['seconds'] // 60:.0f}:{c['seconds'] % 60:02.0f} {c['w']} W x{tries}")


def folder_of(home):
    """HOME's Veloverse folder, refused when it could be a real rider's."""
    real = Path(pwd.getpwuid(os.getuid()).pw_dir).resolve()
    home = Path(home).resolve()
    folder = home / ".config" / "Veloverse"
    if home in (real, Path.home().resolve()) or folder.resolve() == real / ".config" / "Veloverse":
        sys.exit("make_demo_rides: that is your own home; give a separate demo one")
    if folder.exists() and not (folder / MARK).exists():
        sys.exit(f"make_demo_rides: {folder} exists and this script did not make it")
    return folder


def main():
    parser = argparse.ArgumentParser(description=__doc__.split("\n", 1)[0])
    parser.add_argument("home", help="the demo HOME to write")
    parser.add_argument("--date", type=dt.date.fromisoformat, default=dt.date.today())
    cache = Path(os.environ.get("XDG_CACHE_HOME") or Path.home() / ".cache") / "veloverse"
    parser.add_argument("--roads", default=cache / "world_gen" / "hub" / "roads.json")
    args = parser.parse_args()
    folder = folder_of(args.home)
    with open(args.roads) as f:
        found = {r["title"]: r["xyz"] for r in json.load(f)["routes"]}
    roads = {title: Road(found[title], length) for title, (length, _) in ROUTES.items()}
    rides, profile, history = make(args.date, roads)
    if folder.exists():
        shutil.rmtree(folder)
    (folder / "Rides").mkdir(parents=True)
    (folder / MARK).touch()
    for name, ride in rides:
        (folder / "Rides" / name).write_text(json.dumps(ride, separators=(",", ":")))
    (folder / "profile.json").write_text(json.dumps(profile, indent="\t"))
    (folder / "segments.json").write_text(json.dumps(history))
    report(rides, profile, args.date)


if __name__ == "__main__":
    main()
