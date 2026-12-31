"""Pacific notch: paired, variable-depth parabolic ribs and open spandrels."""

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
from viaduct import box, build, drum, mid, prism

tiles = ["Concrete", "Zinc", "Macadam"]
CAST, ZINC, ROAD, IRON, LIGHT = range(5)


def crown(x):
    return -0.63 - 17 * (x / 46) ** 2


def structure(lod):
    # Rib depth grows towards the skewbacks. Cast each ribbon as one closed shell.
    divisions = (144, 72, 36)[lod]
    stations = [46 * i / divisions for i in range(-divisions, divisions + 1)]
    edge = [(x, crown(x)) for x in stations]
    soffit = [(x, z - 1.14 - 1.35 * (x / 46) ** 2) for x, z in reversed(edge)]
    for s in (-1, 1):
        y = 1.96 * s
        prism(edge + soffit, y, 0.88, CAST)
        box(0, y, -1.04, 96, 0.64, 0.69, CAST)
        # Cliff seats run down to 6 m below datum; only the thrust blocks
        # project into the notch. Pilasters stop at parapet height.
        box(46.5 * s, 0, -28, 3, 6.8, 26.97, CAST)
        box(45.6 * s, 0, -28, 4.8, 7.4, 8.6, CAST)
        box(46.1 * s, 0, -19.45, 3.8, 7, 0.62, CAST)
        for side in (-1, 1):
            box(46 * s, side * 3, -19, 1.95, 0.94, 19.89, CAST)
            box(46 * s, side * 3, 0.89, 2.12, 1, 0.19, CAST)
            if lod < 2:
                box(46 * s, side * 3.46, -18.85, 0.96, 0.24, 17.58, CAST)
    for x in range(-42, 43, 6):
        z = crown(x)
        box(x, 0, -1.06, 0.52, 4.82, 0.68, CAST)
        if abs(x) < 12:
            continue
        box(x, 0, z - 0.83, 0.64, 4, 0.73, CAST)
        for s in (-1, 1):
            y = s * 1.96
            box(x, y, z - 0.32, 0.53, 0.6, -z - 0.65, CAST)
            if lod < 2:
                box(x, y, z - 0.23, 0.82, 0.78, 0.45, CAST)
                prism(
                    [(x - 0.32, -1.67), (x + 0.32, -1.67), (x + 1, -0.96), (x - 1, -0.96)],
                    y,
                    0.62,
                    CAST,
                )


def railing(s, lod):
    y = s * 2.68
    box(0, y, -0.39, 96, 0.36, 0.61, CAST)
    for z, w, h in [(1.27, 0.16, 0.105), (0.37, 0.085, 0.07), (0.99, 0.085, 0.065)]:
        box(0, y, z, 96, w, h, ZINC)
    for x in range(-48, 49, 2):
        if abs(x) == 48:
            box(x - (0.07 if x > 0 else -0.07), y, 0.22, 0.14, 0.15, 1.08, ZINC)
        elif x % 6:
            box(x, y, 0.22, 0.097, 0.105, 1.08, ZINC)
        if lod < 2:
            if abs(x) < 48:
                box(x, y, 0.22, 0.21, 0.23, 0.06, IRON)
            for i in range(1, 12 if not lod else 5):
                if x < 48:
                    box(x + 2 * i / (12 if not lod else 5), y, 0.42, 0.029, 0.036, 0.59, ZINC)
        if not lod and abs(x) < 48:
            for dx in (-0.071, 0.071):
                drum(x + dx, y - s * 0.077, 0.28, 0.018, 0.017, 0.017, ZINC, 6)
    for x in range(-42, 43, 6):
        # Hooded amber scuppers set into the inboard face of the handrail.
        box(x, y, 0.22, 0.18, 0.14, 1.06, ZINC)
        box(x, y - s * 0.07, 1.09, 0.49, 0.19, 0.18, IRON)
        box(x, y - s * 0.165, 1.105, 0.4, 0.031, 0.084, LIGHT)
        box(x, y - s * 0.094, 1.2, 0.52, 0.24, 0.044, ZINC)


def generate(lod):
    assert mid == 48
    box(0, 0, -0.39, 96, 5.72, 0.29, CAST)
    box(0, 0, -0.1, 96, 3.5, 0.1, ROAD)
    for s in (-1, 1):
        box(0, 2.125 * s, -0.1, 96, 0.75, 0.1, CAST)
        railing(s, lod)
    structure(lod)


build("CliffArch", [*tiles, "Iron", "Lantern"], tiles, generate)
