"""Add saved workout/plan data to a generated Stats QA profile; never a real profile."""

import argparse
import datetime as dt
import json

from make_demo_rides import MARK, folder_of


def write(path, data):
    path.write_text(json.dumps(data, separators=(",", ":")), encoding="utf-8")


def prepare(home, mode):
    root = folder_of(home)
    if not (root / MARK).is_file():
        raise SystemExit("Generate the demo profile with make_demo_rides.py first")
    if home.resolve() == home.home().resolve():
        raise SystemExit("Use a separate demo home")
    rides = root / "Rides"
    files = sorted(rides.glob("*.json"))
    if not files:
        raise SystemExit("Demo profile has no template rides")
    profile_path = root / "profile.json"
    profile = json.loads(profile_path.read_bytes())
    if mode == "single":
        for file in files[:-1]:
            file.unlink()
        files = files[-1:]
        profile["xp"] = json.loads(files[0].read_bytes())["xp"]
        write(root / "segments.json", {})
    elif mode == "empty":
        for file in files:
            file.unlink()
        profile["xp"] = 0
        write(profile_path, profile)
        write(root / "segments.json", {})
        return

    enrollment = "fedcba98765432100123456789abcdef"
    profile.update(
        active_plan="ftp_builder",
        active_plan_enrollment=enrollment,
        active_plan_mask=1 if mode == "single" else 63,
    )
    write(profile_path, profile)
    for i, path in enumerate(files):
        ride = json.loads(path.read_bytes())
        samples = ride["samples"]
        halfway = len(samples["w"]) // 2
        watts = samples["w"]
        bpm = samples["bpm"]
        # The saved workout name determines the builder's filter, independently
        # of the detailed interval runs used by the shipped chart fixtures.
        if i % 3 != 0:
            ride["workout"] = "Endurance hour"
        # Workouts are explicit synthetic saved runs. No inference from workout names.
        ride["workouts"] = [
            {
                "name": "Endurance hour",
                "revision": "v1:0123456789abcdef",
                "intervals": [
                    {
                        "step": 1,
                        "label": "Warm up",
                        "seconds": 120,
                        "planned_w": 140,
                        "actual_w": sum(watts[:120]) / 120,
                    },
                    {
                        "step": 2,
                        "label": "Steady",
                        "seconds": 300,
                        "planned_w": 220,
                        "actual_w": sum(watts[120:420]) / 300,
                    },
                ],
            }
        ]
        if i >= len(files) - 6:
            ride["plan_session"] = {
                "plan": "ftp_builder",
                "enrollment": enrollment,
                "session": 1 if mode == "single" else i - len(files) + 7,
            }
        if sum(bpm[:halfway]) > 0 and sum(bpm[halfway:]) > 0 and sum(watts[:halfway]) > 0:
            first = sum(watts[:halfway]) / sum(bpm[:halfway])
            second = sum(watts[halfway:]) / sum(bpm[halfway:])
            ride["summary"]["decoupling_pct"] = 100 * (first - second) / first
        write(path, ride)

    if mode == "demo":
        # The durability window is only 14 days. Move a long template into it, keeping
        # the sample stream and summary together so both work bands are exercised.
        long_path = max(files, key=lambda f: json.loads(f.read_bytes())["summary"]["kj"])
        long_ride = json.loads(long_path.read_bytes())
        when = dt.datetime.now().replace(hour=7, minute=0, second=0, microsecond=0) - dt.timedelta(
            days=9
        )
        long_ride["started"] = when.isoformat(timespec="seconds")
        moved = rides / f"{when:%Y%m%d-%H%M%S}.json"
        write(moved, long_ride)
        if moved != long_path:
            long_path.unlink()

    if mode == "thousand":
        templates = [json.loads(path.read_bytes()) for path in files]
        for path in files:
            path.unlink()
        today = dt.datetime.now().replace(hour=8, minute=0, second=0, microsecond=0)
        for i in range(1000):
            ride = templates[i % len(templates)]
            when = today - dt.timedelta(hours=24 * (999 - i) / 3)
            ride["started"] = when.isoformat(timespec="seconds")
            write(rides / f"{when:%Y%m%d-%H%M%S}.json", ride)


def main():
    from pathlib import Path

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("home", type=Path)
    parser.add_argument("mode", choices=["demo", "single", "empty", "thousand"])
    args = parser.parse_args()
    prepare(args.home, args.mode)


if __name__ == "__main__":
    main()
