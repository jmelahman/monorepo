"""Review the exported data, not the pre-junction control polygons."""

import json
import subprocess
from pathlib import Path

import numpy as np
import road_cover
import road_ground
from PIL import Image, ImageDraw, ImageFont
from scipy import ndimage
from scratch import scratch_path
from v2_1.atlas import LAKE_LEVEL
from v2_1.roads import along
from v2_1.terrain import SIZE, STEP, sample

INK = "#102932"
PAPER = "#f4f1e5"
GOLD = "#f4ba5c"
BLUE = "#54cce3"
PINK = "#fd7763"


def label(draw, x, y, s, size, color=PAPER, anchor="la"):
    draw.text((x, y), s, fill=color, anchor=anchor, font=ImageFont.truetype(FONT, size))


def stats(p):
    s = along(p)
    z = p[:, 2]
    d = np.arange(0, s[-1] - 50, 1.0)
    grade = (np.interp(d + 50, s, z) - np.interp(d, s, z)) * 2
    gain = np.maximum(0, np.diff(z)).sum()
    return dict(
        m=s[-1],
        start=z[0],
        finish=z[-1],
        gain_m=gain,
        gain_ft=gain / 0.3048,
        mean_gain_pct=gain / s[-1] * 100,
        max_abs_50m_pct=abs(grade).max(),
    )


def palette(out, h, stride):
    # North up. Hillshade and colour both derive from the exported height and masks.
    colors = np.array(
        [
            [117, 111, 99],
            [235, 240, 239],
            [229, 205, 154],
            [196, 151, 93],
            [143, 139, 96],
            [56, 106, 84],
            [124, 155, 91],
        ]
    )
    layers = json.loads((out / "info.json").read_text())["layers"]
    by_name = dict(
        zip(["Rock", "Snow", "Sand", "Desert", "Heath", "Forest", "Grass"], colors, strict=True)
    )
    by_name["Verge"] = by_name["Sand"]
    return sum(
        np.fromfile(out / f"{k}.r8", "u1").reshape(h.shape)[::stride, ::stride, None]
        * (by_name[k].astype("f") / 255)
        for k in layers
    )


def views(out, qa, h, lines):
    """Project depth slices front to back; the running skyline hides the far slope."""
    rgb = palette(out, h, 1)
    dy, dx = np.gradient(h, STEP)
    light = (0.72 + dx * 0.77 + dy * 0.45) / np.sqrt(1 + dx**2 + dy**2)
    rgb *= np.clip(0.41 + 0.71 * light, 0.32, 1.13)[:, :, None]
    lake = np.fromfile(out / "crater_lake.r8", "u1").reshape(h.shape) > 127
    rgb[lake] = [41, 126, 148]
    surface = np.where(lake, LAKE_LEVEL, h)
    width, height, focal = 960, 540, 580
    depth = np.geomspace(1.8, 6500, 2900)[:, None]
    col = np.arange(width)
    for name, key, fraction, bearing in [
        ("lakefront", "HW", 0.025, 325),
        ("cay", "CK", 0.18, 31),
        ("big_sur", "WA", 0.453, 199),
        ("jade", "JF", 0.83, 285),
        ("caldera", "NQ", 1, 154),
        ("crown", "MU", 1, 119),
        ("interior", "VT", 0.47, 8),
        ("terraced_coast", "ED", 0.32, 127),
        ("river_gate", "RJ", 0.36, 244),
    ]:
        x, y, z = lines[key][round(fraction * (len(lines[key]) - 1))]
        angle = np.radians(bearing)
        right = (col - width / 2) / focal
        ix = (x + depth * (np.cos(angle) - right * np.sin(angle))) / STEP + SIZE // 2
        iy = (y + depth * (np.sin(angle) + right * np.cos(angle))) / STEP + SIZE // 2
        elev = ndimage.map_coordinates(surface, [iy, ix], order=1)
        elev = np.maximum(elev, 0)
        skyline = np.maximum.accumulate((elev - z - 1.6) * focal / depth, axis=0)
        rows = height * 0.43 - np.arange(height)
        idx = np.stack([np.searchsorted(ray, rows) for ray in skyline.T], axis=1)
        d = depth[np.minimum(idx, len(depth) - 1), 0]
        coords = [grid[np.minimum(idx, len(depth) - 1), col] for grid in (iy, ix)]
        color = np.stack(
            [ndimage.map_coordinates(c, coords, order=1, cval=70) for c in rgb.transpose(2, 0, 1)],
            axis=2,
        )
        # Intersect sea level after sampling: interpolating pre-coloured
        # water cells would give even a straight beach saw teeth.
        ground = ndimage.map_coordinates(h, coords, order=1, cval=-100)
        sea = ground <= 0
        color[sea] = [18, 67, 90] + np.exp(ground[sea, None] / 6) * [53, 131, 102]
        sky = np.array([186, 210, 225]) - np.maximum(rows, 0)[:, None, None] * [0.34, 0.18, 0.07]
        fog = np.where(idx == len(depth), 1, 1 - np.exp(-d / 4200))[:, :, None]
        frame = color * (1 - fog) + sky * fog
        Image.fromarray(frame.clip(0, 255).astype("u1")).save(qa / f"{name}.png")


def overview(out, qa, h, lines, river):
    z = h[::3, ::3]
    side = len(z)
    rgb = palette(out, h, 3)
    dy, dx = np.gradient(z, STEP * 3)
    light = (0.8 + dx * 0.6 + dy * 0.55) / np.sqrt(1 + dx**2 + dy**2)
    rgb *= np.clip(0.52 + 0.63 * light, 0.43, 1.36)[:, :, None]
    sea = np.array([20, 63, 79]) + np.exp(np.minimum(0, z) / 23)[:, :, None] * [43, 90, 85]
    lake = np.fromfile(out / "crater_lake.r8", "u1").reshape(h.shape)[::3, ::3]
    rgb = np.where((z < 0)[:, :, None], sea, rgb)
    rgb[lake > 127] = [39, 113, 137]
    image = Image.new("RGB", (side + 370, side), INK)
    image.paste(Image.fromarray(np.clip(rgb, 0, 255).astype("u1")))
    draw = ImageDraw.Draw(image)

    def project(p):
        return list(map(tuple, p[:, :2] / (STEP * 3) + side / 2))

    draw.line(project(river), BLUE, 5)
    for key, p in lines.items():
        draw.line(project(p), INK, 6)
        draw.line(
            project(p),
            PINK if key in ("MU", "NQ") else GOLD if key in ("RJ", "JF", "FM") else PAPER,
            3,
        )
    nodes = {k: p[i] for key, p in lines.items() for k, i in zip(key, [0, -1], strict=True)}
    for k, q in nodes.items():
        x, y = project(q[None])[0]
        draw.ellipse((x - 14, y - 14, x + 14, y + 14), INK, outline=PAPER, width=2)
        label(draw, x, y, k, 17, anchor="mm")
    x = side + 28
    label(draw, x, 44, "VELOVERSE   /   2.1", 18, GOLD)
    label(draw, x, 88, "Inner Sound", 42)
    label(draw, x, 150, "PHASE 01    •    NORTH UP", 16)
    for i, row in enumerate(
        [
            "H   Lakefront",
            "W   Breakwater",
            "T   Tram Yard",
            "A   Sea Arch",
            "B   Basalt Fork",
            "S   Strand",
            "N   North Notch",
            "Q   Caldera Rim",
            "P   Pumice Saddle",
            "V   Valley View",
            "R   River Gate",
            "J   Jade Gate",
            "F   Vael Falls",
            "M   Moor Tors",
            "U   Crown Summit",
            "E   East Steps",
            "D   Dune Well",
            "K   Kilns",
            "C   Channel Market",
        ]
    ):
        label(draw, x, 215 + i * 42, row, 21)
    for i, (s, c) in enumerate(
        [
            ("Coast & local roads", PAPER),
            ("Grinder & pass", GOLD),
            ("Summit spurs", PINK),
            ("Jade River", BLUE),
        ]
    ):
        y = 1060 + i * 43
        draw.line((x, y, x + 38, y), c, 5)
        label(draw, x + 53, y, s, 19, c, "lm")
    draw.line((x, 1270, x + 1000 / (STEP * 3), 1270), PAPER, 4)
    label(draw, x, 1283, "1 km", 16)
    image.save(qa / "v2_1_overview.png")


def profiles(qa, climbs, river, lines):
    image = Image.new("RGB", (1500, 1110), INK)
    draw = ImageDraw.Draw(image)
    label(draw, 54, 38, "INNER SOUND    /    Elevations after junction fitting", 36)
    for j, ((name, p), color) in enumerate(
        zip(
            [*climbs.items(), ("Jade  /  ice to tide", river)],
            [PINK, GOLD, PINK, BLUE],
            strict=True,
        )
    ):
        x = 60 + 730 * (j % 2)
        y = 130 + 320 * (j // 2)
        s = along(p)
        z = p[:, 2]
        label(draw, x, y, name, 24, color)
        m = stats(p)
        caption = (
            f"{s[-1] / 1000:.2f} km    +{m['gain_ft']:,.0f} ft    "
            f"{m['mean_gain_pct']:.2f}% mean    {m['max_abs_50m_pct']:.2f}% peak / 50 m"
            if j < 3
            else "234 m source    139 → 47 m falls    0 m tide"
        )
        label(draw, x, y + 37, caption, 18)
        for f in [0, 0.5, 1]:
            yy = y + 257 - f * 162
            draw.line((x + 65, yy, x + 650, yy), "#395159", 1)
            label(draw, x + 53, yy, f"{z.max() * f:.0f} m", 14, anchor="rm")
        draw.line(
            list(zip(x + 65 + s / s[-1] * 585, y + 257 - z / z.max() * 162, strict=True)), color, 4
        )
    label(draw, 60, 791, "Network    /    absolute grade over 50 m", 24)
    slopes = []
    for p in lines.values():
        s = along(p)
        z = np.interp(np.arange(s[-1]), s, p[:, 2])
        slopes.extend(abs(z[50:] - z[:-50]) * 2)
    hist = np.bincount(np.floor(slopes).astype(int), minlength=12)
    for i, n in enumerate(hist):
        x = 60 + i * 1370 / len(hist)
        height = n / hist.max() * 143
        draw.rectangle((x, 1020 - height, x + 85, 1020), GOLD)
        label(draw, x, 1029, f"{i}-{i + 1}%", 17)
        label(draw, x, 990 - height, f"{n / 1000:.1f} km", 15)
    image.save(qa / "v2_1_profiles.png")


def land_cover(out, h):
    """Area fractions of above-tide ground, excluding the perched lake."""

    def grid(name):
        return np.fromfile(out / f"{name}.r8", "u1").reshape(h.shape)

    land = (h > 0) & (grid("crater_lake") < 128)
    layers = json.loads((out / "info.json").read_text())["layers"]
    dominant = grid("biome")[land]
    return {
        name: dict(
            weight_pct=grid(name)[land].mean() / 2.55, dominant_pct=100 * (dominant == i).mean()
        )
        for i, name in enumerate(layers)
    }


def check(out):
    global FONT
    FONT = subprocess.check_output(["fc-match", "-f", "%{file}", "Inter"]).decode()
    qa = Path(scratch_path("qa"))
    qa.mkdir(parents=True, exist_ok=True)
    spec = json.loads((out / "routes.json").read_text())
    lines = {
        e["key"]: np.array(p) for e, p in zip(spec["network"]["roads"], spec["extra"], strict=True)
    }
    river = np.array(json.loads((out / "jade.json").read_text())["samples"])
    h = (np.fromfile(out / "height.r16", "<u2").reshape(SIZE, SIZE).astype("f") - 32768) * 0.04
    pass_line = np.array(spec["routes"]["Crown pass"])
    peak = pass_line[:, 2].argmax()
    climbs = {
        "Volcano  /  NQ": lines["NQ"],
        "Steady  /  R-J-F-pass": pass_line[: peak + 1],
        "Crown HC  /  MU": lines["MU"],
    }
    report = {k: stats(p) for k, p in climbs.items()}
    for k, p in spec["routes"].items():
        report[k] = stats(np.array([*p, p[0]]))
    (qa / "stats.json").write_text(json.dumps(report, indent=2))
    for k, m in report.items():
        print(k, *(round(v, 3) for v in m.values()))
    cover = land_cover(out, h)
    (qa / "land_cover.json").write_text(json.dumps(cover, indent=2))
    print("Desert", cover["Desert"])
    overview(out, qa, h, lines, river)
    profiles(qa, climbs, river, lines)
    views(out, qa, h, lines)
    print(qa)
    drop = -np.diff(river[:, 2])
    assert np.all(drop > 0) and np.array_equal(drop[drop > 1], [92])
    assert np.all(sample(h, river[:, :2]) < river[:, 2])
    assert ndimage.label(h > 0)[1] == 3, "Check Rift Strait and both tidal passes"
    assert 960 <= h.max() <= 1000
    assert 43000 <= report["All coast"]["m"] <= 45000
    for m, target, lo, hi in zip(
        list(report.values())[:3],
        [155, 457, 915],
        [3200, 10000, 11000],
        [3600, 12000, 12500],
        strict=True,
    ):
        assert lo <= m["m"] <= hi
        assert abs(m["gain_m"] - target) < 2
    for name, limit in [
        ("Lakefront", 1),
        ("Jade", 3),
        ("Steam", 2.5),
        ("Big Sur", 3),
        ("Cay + Oasis", 4),
    ]:
        assert report[name]["max_abs_50m_pct"] < limit

    holes = road_ground.built_holes(out)
    if holes:
        raise ValueError(road_ground.describe(holes))
    # The closed rides do not ride up and back down either summit spur.
    paths = {**spec["routes"], "MU": lines["MU"], "NQ": lines["NQ"]}
    gaps = road_cover.gaps(paths, sorted(out.glob("road_*.gltf")))
    if gaps:
        raise ValueError(road_cover.describe(gaps))
