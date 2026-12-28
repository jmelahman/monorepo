"""Prepare the engine-free chart benchmark index from a separate make_demo_rides.py HOME."""

import argparse
import datetime as dt
import json
from pathlib import Path

from make_demo_rides import CURVE_S, MARK, folder_of

EPOCH = dt.datetime(1970, 1, 1)


def write_index(out, rides, today):
    with out.open("w") as index:
        print((today - EPOCH.date()).days, file=index)
        for i, (source, ride, started) in enumerate(rides):
            s = ride["summary"]
            values = [
                i,
                int((started - EPOCH).total_seconds()),
                s["seconds"],
                source.stat().st_size,
                s["average_w"],
                s["tss"],
                s["ef"],
                s.get("decoupling_pct", 0),
                *s["zone_seconds"],
                *ride.get("curve_w", [0] * len(CURVE_S)),
                source.name,
            ]
            print(*values, file=index)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("demo_home", type=Path)
    parser.add_argument("out", type=Path)
    args = parser.parse_args()
    folder = folder_of(args.demo_home)
    if not (folder / MARK).is_file():
        parser.error("expected a HOME made by make_demo_rides.py")
    files = sorted((folder / "Rides").glob("*.json"))
    originals = [(p, json.loads(p.read_text())) for p in files]
    today = dt.datetime.fromisoformat(originals[-1][1]["started"]).date()
    args.out.mkdir(parents=True, exist_ok=True)
    rides = []
    for i in range(1000):
        # Cycle through 48 real demo templates; 2 rides/day across 500 civil days.
        source, ride = originals[(i + 8) % len(originals)]
        started = dt.datetime.combine(today - dt.timedelta(days=(999 - i) // 2), dt.time(8 + i % 2))
        rides.append((source, ride, started))
    write_index(args.out / "demo.index", rides, today)

    # Eight 5h rides over 14 days, 20h/week. A 250 W baseline crosses both energy thresholds.
    long_ride = {
        "summary": {
            "seconds": 18000,
            "average_w": 250,
            "tss": 435,
            "ef": 1.8,
            "zone_seconds": [0, 0, 0, 18000, 0, 0, 0],
        },
        "samples": {
            "m": [8 * i for i in range(18000)],
            "w": [250 + i % 21 - 10 for i in range(18000)],
            "rpm": [90] * 18000,
            "bpm": [140] * 18000,
            "ms": [8] * 18000,
            "ele_m": [10] * 18000,
            "east_m": [8 * i for i in range(18000)],
            "south_m": [0] * 18000,
        },
    }
    long_file = args.out / "endurance.json"
    long_file.write_text(json.dumps(long_ride, separators=(",", ":")))
    week_days = (13, 11, 9, 7, 6, 4, 2, 0)
    write_index(
        args.out / "endurance.index",
        [
            (long_file, long_ride, dt.datetime.combine(today - dt.timedelta(days=d), dt.time(8)))
            for d in week_days
        ],
        today,
    )


if __name__ == "__main__":
    main()
