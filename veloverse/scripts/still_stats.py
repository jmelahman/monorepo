"""Prints crushed % (luma under 8), clipped % (any channel 250 or more) and mean luma for stills
and named crops of them. Run in nix develop:

  python3 scripts/still_stats.py STILL_OR_DIR... [--crop NAME=LEFT,TOP,RIGHT,BOTTOM]...

A directory means every PNG in it. Crop edges are fractions of the size (0 to 1), e.g.
--crop road=0.1,0.45,0.9,1. Each still has a "whole" row and one per crop."""

import argparse
from pathlib import Path

from PIL import Image
from step_stack import stats


def parse_crop(text):
    name, _, edges = text.partition("=")
    try:
        left, top, right, bottom = (float(v) for v in edges.split(","))
    except ValueError:
        raise argparse.ArgumentTypeError(f"not NAME=LEFT,TOP,RIGHT,BOTTOM: {text}") from None
    if not (name and 0 <= left < right <= 1 and 0 <= top < bottom <= 1):
        raise argparse.ArgumentTypeError(f"edges must be fractions, left < right: {text}")
    return name, (left, top, right, bottom)


def rows(path, crops):
    with Image.open(path) as image:
        w, h = image.size
        yield "whole", stats(image)
        for name, (left, top, right, bottom) in crops:
            box = (round(w * left), round(h * top), round(w * right), round(h * bottom))
            yield name, stats(image.crop(box))


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("paths", nargs="+", type=Path)
    ap.add_argument("--crop", action="append", default=[], type=parse_crop)
    args = ap.parse_args(argv)
    stills = []
    for path in args.paths:
        found = sorted(path.glob("*.png")) if path.is_dir() else [path]
        if not found:
            ap.error(f"no PNGs in {path}")
        stills += found
    print(f"{'crushed%':>8} {'clipped%':>8} {'mean':>6}  crop  still")
    for still in stills:
        for name, s in rows(still, args.crop):
            print(f"{s['crushed']:8.2f} {s['clipped']:8.2f} {s['mean']:6.1f}  {name}  {still}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
