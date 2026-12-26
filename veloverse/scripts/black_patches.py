#!/usr/bin/env python3
"""Finds flat black patches in the ground in ride stills: places the lighting left at nothing.

usage: black_patches.py DIR|PNG... [--log RIDE_LOG] [--json OUT]

On Medium, Lumen lights the ground from a coarse grid of probes, and where the foot of a bank
hid all of them the ground got no light at all (#1302; ProbeOcclusionBias in DefaultEngine.ini).
Such a patch is pure black and ringed by smooth, lit ground, which tells it from the gaps in a tree
or a rock's shaded side; in grass, whose blades are as rough as twigs, it is not seen. With --log,
the ride's log gives each still's metre, and patches within PLACE metres on one side count as one
place. A ride at 14000 W with a still every 0.8 s sees ~10 km of road in 7 minutes.
"""

import argparse
import json
import re
import sys
from concurrent.futures import ProcessPoolExecutor
from pathlib import Path

import numpy as np
from PIL import Image
from scipy import ndimage

BLACK = 6  # of 255, the brightest channel: what an unlit pixel comes out as after the film grain
LEAST = 60  # pixels of a 1920x1080 still: about a hand's width at 30 m
LIT = 60  # of 255: the mean of the ring round a patch, where the ground is lit
RING_DARK = 0.1  # of the ring's pixels may be dark: more is the shaded side of a tree or rock
ROUGH = 0.09  # the ring's mean step from its 5 x 5 median, of its mean: twigs and needles are over
SOLID = 0.35  # of its box a patch fills: twigs and needles don't
TOP = 0.4  # of the still's height: the ground is below this in chase view
RIDER = (0.42, 0.58)  # of its width: the rider and the bike's shadow
PLACE = 30.0  # m of road


def patches(rgb):
    """[(x, y, pixels)] of every black patch in a still (h x w x 3 uint8), its HUD off."""
    h, w = rgb.shape[:2]
    size = (h / 1080) ** 2
    peak = rgb.max(2)
    labels, n = ndimage.label(peak <= BLACK)
    found = []
    for i, box in enumerate(ndimage.find_objects(labels, n), 1):
        rows, cols = box
        mask = labels[box] == i
        area = int(mask.sum())
        y, x = (rows.start + rows.stop) / 2, (cols.start + cols.stop) / 2
        if area < LEAST * size or area < SOLID * mask.size or y < TOP * h:
            continue
        if RIDER[0] * w < x < RIDER[1] * w:
            continue
        pad = max(4, round(14 * h / 1080))
        around = (
            slice(max(0, rows.start - pad), rows.stop + pad),
            slice(max(0, cols.start - pad), cols.stop + pad),
        )
        here = labels[around] == i
        ring = ndimage.binary_dilation(here, iterations=pad)
        ring &= ~ndimage.binary_dilation(here, iterations=max(1, pad * 2 // 7))
        ground = peak[around].astype(np.float32)
        near = ground[ring]
        if not near.size or near.mean() < LIT or (near < LIT / 2).mean() > RING_DARK:
            continue
        step = np.abs(ground - ndimage.median_filter(ground, 5))[ring]
        if step.mean() <= ROUGH * near.mean():
            found.append((round(x), round(y), area))
    return found


def metres(log):
    """{still's file name: tour metre} from the ride's log."""
    shot = re.compile(r"RIDE shot (\S+) at t=\S+ km=(\d+\.\d+)")
    return {Path(m[1]).name: round(float(m[2]) * 1000, 1) for m in shot.finditer(log)}


def places(rows):
    """The number of places in [(metre, left)]: sightings within PLACE m on one side are one."""
    count = 0
    for side in (True, False):
        last = None
        for at in sorted(m for m, left in rows if left == side):
            if last is None or at - last > PLACE:
                count += 1
            last = at
    return count


def look(file):
    """(the still's width, its patches)."""
    with Image.open(file) as im:
        rgb = np.asarray(im.convert("RGB"))
    return rgb.shape[1], patches(rgb)


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("paths", nargs="+", type=Path)
    parser.add_argument("--log", type=Path)
    parser.add_argument("--json", type=Path)
    args = parser.parse_args(argv)
    files = [f for p in args.paths for f in (sorted(p.glob("*.png")) if p.is_dir() else [p])]
    if not files:
        sys.exit("black_patches: no stills")
    at = metres(args.log.read_text(errors="replace")) if args.log else {}
    out, rows = {}, []
    with ProcessPoolExecutor(8) as pool:
        looked = list(pool.map(look, files, chunksize=8))
    for f, (width, found) in zip(files, looked, strict=True):
        if found:
            out[f.name] = {"metre": at.get(f.name), "patches": found}
            print(f.name, at.get(f.name, ""), found)
        if f.name in at:
            rows += [(at[f.name], x < width / 2) for x, _, _ in found]
    print(f"black_patches: {len(out)} of {len(files)} stills show one", end="")
    print(f", {places(rows)} places" if args.log else "")
    if args.json:
        args.json.write_text(json.dumps({"stills": len(files), "at": out, "rows": rows}))
    return 0


if __name__ == "__main__":
    sys.exit(main())
