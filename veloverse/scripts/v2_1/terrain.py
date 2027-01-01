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


def sculpt(h, coast, rough, dr):
    """Relief in metres, after the broad road fit but before cutting the verge."""
    x, y = a.X, a.Y
    rng = np.random.default_rng(2101)
    # Warped cross-valley spurs taper into Jade; narrow erosion grooves run
    # down their flanks to the floodplain, not across the stream.
    rolls = a.noise(rng, 55)
    ribs = a.noise(rng, 132)
    crags = a.noise(rng, 360)
    detail = a.noise(rng, 720)
    drainage = np.sin(y * 0.26 + dr * 0.10 + rough * 1.6 + rolls * 0.42)
    fans = np.exp(-((dr / 35) ** 2)) * smooth(dr / 8)
    relief = rolls * 5 + ribs * 2.3 + crags * 0.86 + detail * 0.31
    relief += fans * (9 * drainage - 7 * np.exp(-(((drainage + 0.72) / 0.21) ** 2)))
    # Gently dipping beds, exposed on the drier eastern flank.
    relief += (
        smooth((x + rough * 8 - 390) / 60)
        * smooth((165 - h) / 85)
        * 1.55
        * np.sin(h * 0.28 + rough + rolls * 0.65 + ribs * 0.32)
    )
    h = np.maximum(h, 5 + 2 * rough + 1.6 * rolls)
    h += relief * (0.35 + smooth(h / 55) + smooth(h / 320))
    h = np.logaddexp(h, 1.5 + rough * 0.36)
    h = 986 - np.logaddexp(0, (986 - h) / 15) * 15

    # Raised marine bench, not a horizontal slice through an inland hill.
    d = coast * a.UNIT
    shore = d + (crags * 5 + detail * 2) * smooth(d / 15)
    west = (
        smooth((140 - x + rough * 12) / 60)
        * smooth((495 - y + rough * 8) / 40)
        * smooth((y - 145) / 60)
    )
    basalt = smooth((165 - y + rough * 10) / 50)
    sheltered = smooth((y + 0.33 * x + rough * 4 - 594) / 26) * smooth((490 - x) / 34)
    cove = smooth((y + rough * 6 - 499) / 42) * smooth((x + rough * 9 - 91) / 56)
    sand = np.maximum(sheltered, cove)
    # An alluvial apron along HW with a sheltered inlet off the estuary.
    city = smooth((1.4 - np.hypot((x - 252) / 32, (y - 490) / 16)) / 0.55)
    h = a.mix(h, 4.1 + 0.038 * (495 - y) + 0.15 * rolls, city)
    # Widen gradually into the sound; carry the channel past the old
    # atlas mouth so neither the estuary nor the harbour ends in a sill.
    inlet = (
        np.hypot((x - 273 + 0.4 * (y - 508)) * 0.81, np.maximum(504 - y, 0))
        - 10
        - 11 * smooth((y - 501) / 14)
        + 35 * smooth((y - 520) / 15)
        + rolls * 0.8
    ) * a.UNIT
    d = np.minimum(d, inlet)
    d = np.minimum(d, (np.hypot(x - 292, y - 507) - 7) * a.UNIT)
    bank = np.maximum(d, 0)
    beach = 3.6 * (1 - np.exp(-bank / 75)) + (0.6 * rolls + 0.32 * ribs + 0.12 * crags) * smooth(
        bank / 42
    )
    # Barrier stays low even where the mainland would already have risen.
    h = a.mix(h, beach, sand * smooth((385 - bank) / 185))
    scarp = smooth((shore - 16 - rough * 8) / 44)
    cliff = 1.4 * smooth(bank / 21) + scarp * (29 + 6 * rough + 4 * ribs + 2 * crags)
    strand = bank * 0.055 + smooth((shore - 38) / 96) * (12 + 4 * rolls + 3 * crags)
    coast_h = a.mix(bank * 0.052, strand, basalt)
    coast_h = a.mix(coast_h, cliff, west)
    coast_h = a.mix(coast_h, beach, sand)
    h = a.mix(coast_h, h, smooth((bank - 28 - 40 * west) / 135))
    depth = np.maximum(-d, 0)
    shelf = (
        depth * (0.047 - 0.033 * sand) + np.maximum(depth - 42 - sand * 165 - 12 * ribs, 0) * 0.19
    )
    h = np.where(d > 0, np.maximum(0.12, h), -shelf)

    # Slumped caldera: a submerged bowl, shallow littoral and broken rock rim.
    edge = a.crater_distance(x, y)
    rim = (24 + 13 * rolls + 7 * ribs + 4 * crags) * smooth((edge - 30) / 90)
    bed = a.LAKE_LEVEL + edge * 0.082 + rim
    h = a.mix(h, bed, smooth((215 - edge) / 115))
    # Open the breached east rim to the Q overlook. Leave both headwalls.
    qx, qy, qz = a.nodes["Q"]
    sight = np.hypot(x - qx, y - qy) * a.UNIT
    notch = smooth((11 - abs(y - qy + 0.45 * (x - qx) + 0.6 * rolls)) / 7) * smooth((x - 173) / 8)
    descent = qz - 0.18 * sight + 2 * ribs
    h = a.mix(h, np.minimum(h, np.maximum(bed, descent)), notch * smooth(edge / 65))
    return h


def grade(h, coast, rough, dr, lines, spans):
    # Spread the vertical residual over the whole hillside before cutting benches.
    land = coast > 0
    for k, width in [("Q", 12), ("U", 32)]:
        x, y, z = a.nodes[k]
        r = np.hypot(a.X - x, a.Y - y)
        # Roll off high ridges continuously rather than clipping at a latitude.
        cap = z + 14 + 14 * rough + 560 * smooth((a.Y + rough * 5 - 105) / 65)
        h = cap - np.logaddexp(0, (cap - h) / 30) * 30
        h = np.where(land, np.maximum(h, z - r * 3 + rough * r * 0.35 - (r / width) ** 3 * 12), h)
    # Correct successively finer wavelengths. This keeps one continuous
    # mountainside between switchbacks rather than isolated cut-and-fill ribbons.
    controls = np.vstack([*lines.values(), jade()[:, :3]])
    p = (controls[:, :2] / a.UNIT + 330) * a.L
    idx = tuple(p[:, ::-1].round().astype(int).T)
    wt = np.zeros_like(h)
    np.add.at(wt, idx, 1)
    # A single mountain between stacked traverses. Relax the high country
    # toward the local mean of surveyed elevations before fitting residuals.
    heights = np.zeros_like(h)
    np.add.at(heights, idx, controls[:, 2])
    weights = nd.gaussian_filter(wt, 62)
    mean = nd.gaussian_filter(heights, 62) / (weights + 1e-7)
    alpine = smooth((a.X - 240) / 75) * smooth((285 - a.Y) / 55) * smooth((a.Y - 78) / 40)
    h = a.mix(h, mean, alpine * smooth(weights * 500) * smooth(coast / 21))
    for sigma in (45, 18, 6):
        residual = np.zeros_like(h)
        np.add.at(residual, idx, controls[:, 2] - nd.map_coordinates(h, p[:, ::-1].T, order=1))
        w = nd.gaussian_filter(wt, sigma)
        change = nd.gaussian_filter(residual, sigma) / (w + 0.0001)
        h = np.where(land, h + change * smooth(w * sigma * 5) * smooth(coast / 5), h)
    # Remove cell-scale discontinuities before adding the rider-scale relief.
    h = nd.gaussian_filter(h, 3)
    h = full(sculpt(h, coast, rough, dr))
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
    # Wide smoothing for big cuts, narrow verge where relief already agrees.
    target = p[i, 2] - 0.16
    radius = np.clip(20 + abs(target - h[y, x]) * 1.1, 28, 145)
    # Fade the correction rather than the absolute road height. Where two
    # switchbacks compete, a hard nearest-road boundary would be a vertical wall.
    correction = (target - h[y, x]) * (1 - smooth((d - 7) / radius))
    delta = np.zeros_like(h)
    delta[y, x] = correction
    h[y, x] += a.mix(correction, nd.gaussian_filter(delta, 4)[y, x], smooth((d - 9) / 24))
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
    # The lip and pool share plan coordinates. Keep the entire landscape
    # interpolation footprint under the pool, including its upstream corners.
    px, py, pool, _ = river[np.argmin(np.diff(river[:, 2])) + 1]
    basin = np.hypot(axis[x] - px, axis[y] - py)
    h[y, x] = np.minimum(h[y, x], pool - 3 + np.maximum(basin - 5, 0) * 4)
    # A wave-cut trench runs out to open water from beneath the 96 m deck.
    span = next(s for s in spans if s["asset"] == "CliffArch")
    cx, cy, _ = span["xyz"]
    offset = axis[None, :] - cx
    channel = cy + np.minimum(offset, 0) * 0.16 + 7 * np.sin(offset / 32)
    channel += smooth(-offset / 100) * (5 * np.sin(offset / 15) + 1.5 * np.sin(offset / 6))
    trench = np.maximum(
        abs(axis[:, None] - channel) - 25 + np.minimum(offset, 0) * 0.09, offset - 50
    )
    np.minimum(h, np.maximum(-9, trench * (1.4 + 0.31 * np.sin(offset / 11))), out=h)
    return h


def coral_zone(east, south):
    return carbonate(east, south, 0) > 0.5


def carbonate(x, y, soil):
    barrier = smooth((y + 0.33 * x + soil * 4 - 592) / 23) * smooth((485 - x + soil * 4) / 30)
    cove = smooth((y + soil * 6 - 505) / 32) * smooth((x + soil * 8 - 95) / 56)
    return np.maximum(barrier, cove)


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
    soil = rough + 0.46 * (wet - 0.5) - slope / 40
    coral = carbonate(east, south, soil) * smooth((dr - 65) / 180)
    # Gravel on dark soil for ground lava; jointed rock above the swash.
    basalt = smooth((163 - south + soil * 12) / 48)
    strand = basalt * smooth((6 + soil - h) / 4) * smooth((12 - slope) / 7)
    cliff = smooth((slope - 24) / 10)
    rock = smooth((lava + soil * 0.08 - 0.42) / 0.46)
    exposed = smooth((143 - east + soil * 13) / 72) * smooth((480 - south + soil * 10) / 60)
    ledge = exposed * smooth((10 + soil * 3 - h) / 8)
    layer("Rock", np.maximum(cliff, np.maximum(rock, ledge) * (1 - strand)))
    layer("Snow", smooth((h + rough * 21 - 328) / 55))
    layer("Sand", coral * smooth((5 - h) / 1.6) * smooth((6 - slope) / 2))
    layer("Heath", np.maximum(strand, smooth((h + soil * 15 - 110) / 80)))
    layer("Desert", smooth((0.32 - wet) / 0.2) * smooth((120 - h) / 55))
    layer("Forest", smooth((wet - 0.42) / 0.36) * smooth((h - 5) / 12))
    layer("Grass", 1)
    biome.tofile(out / "biome.r8")
    return layers
