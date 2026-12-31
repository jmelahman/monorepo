"""Grade the atlas, then cut the final 4 cm landscape and independent bridge decks."""

import numpy as np
from scipy import ndimage as nd
from scipy.spatial import cKDTree
from shapely.geometry import LineString
from v2_1 import atlas as a
from v2_1.roads import along, metres, runs

SIZE = 4065
STEP = 660 * a.UNIT / (SIZE - 1)
HALF = (SIZE - 1) // 2


def smooth(x):
    x = a.sat(x)
    return x * x * (3 - 2 * x)


def sample(grid, xy):
    return nd.map_coordinates(grid, (xy[:, ::-1] / STEP + HALF).T, order=1)


def full(grid):
    return nd.affine_transform(
        grid.astype("f"),
        np.eye(2) * a.n / (SIZE - 1),
        output_shape=(SIZE, SIZE),
        order=1,
        mode="nearest",
    )


def jade():
    # A shared station on the lip and plunge pool gives a vertical curtain.
    y = np.r_[np.linspace(185, 280, 1901), np.linspace(280, 502, 4441)]
    x = np.interp(y, a.river[:, 1], a.river[:, 0])
    z = np.r_[
        np.interp(y[:1901], [185, 235, 280], [234, 168, 139]),
        np.interp(y[1901:], [280, 350, 450, 502], [47, 23, 4, 0]),
    ]
    width = np.interp(
        y, [185, 275, 280, 285, 350, 369, 400, 459, 469, 502], [4, 8, 17, 9, 11, 7, 12, 7, 35, 235]
    )
    return np.column_stack([metres(np.c_[x, y]), z, width])


def site(line, i):
    dx, dy = line[min(len(line) - 1, i + 1), :2] - line[max(0, i - 1), :2]
    return dict(xyz=line[i, :3].tolist(), yaw_deg=float(np.degrees(np.arctan2(dy, dx))))


def placements(lines, coast, river):
    spans = []
    decks = []
    for key, name in [
        ("BS", "WestSound"),
        ("PS", "WestSound"),
        ("PN", "EastSound"),
        ("NE", "EastSound"),
        ("CK", "CayCauseway"),
        ("WA", "CliffArch"),
        ("JC", "RiverTruss"),
        ("CR", "StoneRiver"),
    ]:
        line = lines[key]
        if key == "WA":
            i = int(np.argmin(line[:, 0]))
            ranges = [(i - 48, i + 48)]
        elif key in ("JC", "CR"):
            road = LineString(line[:, :2])
            i = round(road.project(road.intersection(LineString(river[:, :2]))))
            ranges = [(i - 10, i + 10)]
        else:
            ranges = [(int(i) - 12, int(j) + 12) for i, j in runs(sample(coast, line[:, :2]) < 0)]
            assert len(ranges) == (2 if key == "CK" else 1)
        for lo, hi in ranges:
            deck = line[lo : hi + 1]
            spans.append(
                dict(
                    asset=name,
                    link=key,
                    indices=[lo, hi],
                    span_m=round(along(deck)[-1], 2),
                    **site(line, (lo + hi) // 2),
                )
            )
            decks.append(deck.round(5).tolist())
    marks = []
    for key, f, asset, scale in [
        ("AB", 0.4, "SeaArch", 1.5),
        ("BS", 0.3, "BasaltHeadland", 1),
        ("ME", 0.06, "MoorTors", 1),
    ]:
        marks.append(
            dict(asset=asset, link=key, scale=scale, **site(lines[key], round(len(lines[key]) * f)))
        )
    fj = lines["FJ"]
    for i in [len(fj) // 2 - 130, len(fj) // 2 + 130]:
        marks.append(
            dict(asset="Lantern Cut", link="FJ", audio="CaveAudio.h", index=i, **site(fj, i))
        )
    marks.extend(
        [
            dict(asset="Glacier", **site(river[::-1], len(river) - 1)),
            dict(
                asset="Waterfall",
                name="Vael Falls",
                drop_m=92,
                lip=river[1900, :3].tolist(),
                audio="WaterfallAudio.h",
                **site(river, 1901),
            ),
        ]
    )
    return dict(bridges=spans, landmarks=marks), decks


def grade(h, coast, rough, lake, lines, spans):
    # Spread the vertical residual over the whole hillside before cutting benches.
    land = coast > 0
    for k, width in [("Q", 12), ("U", 32)]:
        x, y, z = a.nodes[k]
        r = np.hypot(a.X - x, a.Y - y)
        region = (a.Y < 129) if k == "Q" else (a.Y >= 129)
        h = np.where(region, np.minimum(h, z * 0.97), h)
        h = np.where(land, np.maximum(h, z - r * 3 + rough * r * 0.35 - (r / width) ** 3 * 12), h)
    # Correct successively finer wavelengths. This keeps one continuous
    # mountainside between switchbacks rather than isolated cut-and-fill ribbons.
    controls = np.vstack([*lines.values(), jade()[:, :3]])
    p = (controls[:, :2] / a.UNIT + 330) * a.L
    idx = tuple(p[:, ::-1].round().astype(int).T)
    wt = np.zeros_like(h)
    np.add.at(wt, idx, 1)
    for sigma in (55, 19, 6):
        residual = np.zeros_like(h)
        np.add.at(residual, idx, controls[:, 2] - nd.map_coordinates(h, p[:, ::-1].T, order=1))
        w = nd.gaussian_filter(wt, sigma)
        change = nd.gaussian_filter(residual, sigma) / (w + 0.0001)
        h = np.where(land, np.maximum(1, h + change * smooth(w * sigma * 5) * smooth(coast / 5)), h)
    h = full(np.where(lake, 103, h))
    # Distance to real metre samples, not rasterized road pixels. Omit water spans.
    points = []
    for key, line in lines.items():
        keep = np.ones(len(line), bool)
        for span in spans:
            if span["link"] == key:
                lo, hi = span["indices"]
                keep[lo + 1 : hi] = False
        points.append(line[keep])
    p = np.vstack(points)
    tree = cKDTree(p[:, :2])
    axis = (np.arange(SIZE) - HALF) * STEP
    # EDT is a cheap broad phase; query exact distances only near a road.
    seed = np.ones(h.shape, bool)
    seed[tuple((p[:, 1::-1] / STEP + HALF).round().astype(int).T)] = False
    distance = nd.distance_transform_edt(seed).astype("f") * STEP
    y, x = np.where(distance < 150)
    d, i = tree.query(np.c_[axis[x], axis[y]], workers=6)
    distance[y, x] = d
    # Wide smoothing for big cuts, narrow verge where relief already agrees.
    target = p[i, 2] - 0.16
    radius = np.clip(20 + abs(target - h[y, x]) * 1.1, 28, 145)
    h[y, x] = a.mix(target, h[y, x], smooth((d - 7) / radius))
    # Clip the approaches beneath elevated decks, without filling the straits.
    for span in spans:
        lo, hi = span["indices"]
        deck = lines[span["link"]][lo : hi + 1]
        for point in deck:
            x, y = np.rint(point[:2] / STEP + HALF).astype(int)
            pad = h[y - 2 : y + 3, x - 2 : x + 3]
            np.minimum(pad, point[2] - 0.16, out=pad)
    return h


def carve(h, river, spans):
    # Incise after grading, including both bridge throats and the flared estuary.
    axis = (np.arange(SIZE) - HALF) * STEP
    centre = np.interp(axis, river[:, 1], river[:, 0])
    y, x = np.where(
        (abs(axis[None, :] - centre[:, None]) < 320)
        & (axis[:, None] >= river[0, 1] - 5)
        & (axis[:, None] <= river[-1, 1] + 10)
    )
    d, i = cKDTree(river[:, :2]).query(np.c_[axis[x], axis[y]], workers=6)
    z, width = river[i, 2:].T
    h[y, x] = np.minimum(h[y, x], z - 2.5 + np.maximum(d - width * 0.5, 0) * 1.6)
    # A wave-cut trench runs out to open water from beneath the 96 m deck.
    span = next(s for s in spans if s["asset"] == "CliffArch")
    cx, cy, _ = span["xyz"]
    trench = np.maximum(abs(axis[:, None] - cy) - 25, axis[None, :] - cx - 50)
    np.minimum(h, np.maximum(-9, trench * 1.4), out=h)
    return h


def coral_zone(east, south):
    # Atlas coordinates: HW's sheltered cove and the southern Cay, not the WA/AB scarp.
    return ((east > 115) & (east < 320) & (south > 470)) | (
        (east >= 320) & (east < 474) & (south > 475)
    )


def masks(h, rough, lava, dr, lake, out):
    slope = np.degrees(np.arctan(np.hypot(*np.gradient(h, STEP))))
    east = np.linspace(-30, 630, SIZE, dtype="f")[None, :]
    wet = a.sat(
        0.77
        - 0.64 * smooth((east + rough * 12 - 320) / 125)
        + rough * 0.09
        + 0.32 * smooth((180 - dr) / 120)
    )
    for key, value in [("moisture", wet), ("slope", slope / 90), ("crater_lake", lake)]:
        np.rint(value * 255).astype("u1").tofile(out / f"{key}.r8")
    remaining = np.full(h.shape, 255, dtype="u1")
    best = np.zeros_like(remaining)
    biome = np.zeros_like(remaining)
    layers = []

    def layer(name, f):
        q = np.rint(remaining * a.sat(f)).astype("u1")
        remaining[:] -= q
        biome[q > best] = len(layers)
        np.maximum(q, best, out=best)
        layers.append(name)
        q.tofile(out / f"{name}.r8")

    south = east.T
    coral = coral_zone(east, south)
    # Reuse the production Rock substrate for the dark basalt strand and kelp shelf.
    rocky = ~coral & ((east < 410) | (south < 300))
    cliff = np.maximum(smooth((slope - 29) / 14), smooth((lava - 0.33) / 0.42))
    layer("Rock", np.maximum(cliff, rocky * smooth((12 - h) / 5)))
    layer("Snow", smooth((h + rough * 21 - 328) / 55))
    layer("Sand", coral * smooth((7 - h) / 3) * smooth((9 - slope) / 4))
    layer("Desert", smooth((0.32 - wet) / 0.2) * smooth((120 - h) / 55))
    layer("Heath", smooth((h - 110) / 80))
    layer("Forest", smooth((wet - 0.42) / 0.36) * smooth((h - 5) / 12))
    layer("Grass", 1)
    biome.tofile(out / "biome.r8")
    return layers
