"""Inner Sound's barrier coast and lee sand sheet. World metres, east/south."""

import numpy as np
from scipy.spatial import cKDTree
from v2_1.roads import metres

WELL = np.array([3710, 1832])
LEVEL = 43.18
K = metres([487, 458])


def fade(x):
    t = np.clip(x, 0, 1)
    return t * t * (3 - 2 * t)


def radius(x, y):
    # A bean-shaped waterline; radius one is the nominal edge.
    u, v = (x - WELL[0]) / 13, (y - WELL[1]) / 19
    return np.hypot(u + 0.24 * np.sin(3 * v), v)


def ridges(x, y):
    """Long sinuous crests, wind from the west. 1:6 stoss, 32 degree lee."""
    wave = x + 0.31 * y + 17 * np.sin(y / 68) + 9 * np.sin(x / 112 + y / 45)
    phase = wave % 105
    height = np.minimum(phase / 6, (105 - phase) * 0.61)
    return height * (0.79 + 0.21 * np.sin(y / 87 - x / 130))


def cut(h, lines, step, half):
    """Return a sparse paint reservation for the same survey used to grade the land."""
    axis = (np.arange(len(h)) - half) * step
    x, y = np.meshgrid(
        np.flatnonzero((axis > -100) & (axis < 4850)),
        np.flatnonzero((axis > 1500) & (axis < 4650)),
    )
    i, j = x.ravel(), y.ravel()
    xy = np.c_[axis[i], axis[j]]
    x, y = xy.T
    ground = h[j, i].copy()

    def distance(points, limit):
        return cKDTree(points[:, :2]).query(xy, distance_upper_bound=limit, workers=5)[0]

    road = distance(np.vstack(list(lines.values())), 15)
    # Leave every interpolating vertex of the road and junction fans untouched.
    safe = fade((road - 7) / 5)
    for key in ("CK", "KD"):
        safe *= fade((np.linalg.norm(xy - lines[key][0, :2], axis=1) - 25) / 6)
    # D opens east. West of the western curb (x=3735) keep the last
    # 7 m intact, not the entire 25 m circle around the node.
    fan = np.linalg.norm(xy - lines["DK"][0, :2], axis=1)
    safe *= np.maximum(fade((fan - 25) / 6), fade((3728 - x) / 1.5))

    def survey(key):
        line = lines[key]
        d, k = cKDTree(line[:, :2]).query(xy, distance_upper_bound=460, workers=5)
        k = np.minimum(k, len(line) - 1)
        normal = np.gradient(line[:, :2], axis=0)[k, ::-1] * [-1, 1]
        side = ((xy - line[k, :2]) * normal).sum(axis=1)
        return d, k, side, line[k, 2]

    def blend(target, weight):
        ground[:] += safe * weight * (target - ground)

    # CR: a sheltered backwater on the inside of the elbow, opening south
    # into the tidal pass. Keep a shop bench on the opposite bank.
    d, k, t, z = survey("CR")
    reach = fade((520 - k) / 110) * fade(k / 45)
    blend(z - 0.18, reach * fade((47 - d) / 14) * (t > 0))
    blend(bank_target(d, z), reach * fade((142 - d) / 40) * (t < 0))
    bare = reach * fade((95 - d) / 20)
    bare = np.maximum(bare, fade((12 - d) / 3))

    d, k, t, z = survey("CK")
    bare = np.maximum(bare, fade((12 - d) / 3))
    # Through channel on the market's west side; preserve the bridge sill.
    port = fade((k - 38) / 31) * fade((325 - k) / 60)
    blend(bank_target(d, z), port * fade((205 - d) / 55) * (t > 0))
    blend(z - 0.18, port * fade((46 - d) / 14) * (t < 0))
    bare = np.maximum(bare, fade((338 - k) / 45) * fade((128 - d) / 32))

    # Pull the sea in to both sides. A wider lagoon terrace holds the
    # beach village. Keep the tidal passes and their approaches as surveyed.
    strand = fade((k - 719) / 72) * fade((3130 - k) / 85)
    width = 7 * np.sin(k / 71) + 4 * np.sin(k / 37 + np.sign(t))
    village = fade((k - 820) / 45) * fade((1490 - k) / 55) * (t < 0)
    toe = 11 + village * 20
    run = np.maximum(d - toe, 0)
    lip = z - 0.18
    # Upper bank, then a shallow foreshore, then submerged carbonate shelf.
    lower = np.maximum(1.75 - (run - 15) * 0.069, -1.5)
    profile = lip + (lower - lip) * fade(run / 18)
    profile += 0.055 * width * fade(run / 20)
    blend(np.minimum(ground, profile), strand * fade((435 - d) / 95) * fade((x - 585) / 225))
    blend(lip, village * fade((34 - d) / 4))
    bare = np.maximum(bare, fade((k - 620) / 65) * fade((3340 - k) / 45) * fade((440 - d) / 50))

    # Sand only on the lee side of the ridge. No new relief on the
    # windward grass apron, active channels or exposed steep bedrock.
    dry = distance(np.vstack([lines["DK"], lines["KD"]]), 210)
    kiln = np.hypot(x - K[0], y - K[1])
    pocket = fade((205 - dry) / 65) * fade((kiln - 300) / 115)
    spring = np.hypot(x - WELL[0], y - WELL[1])
    sand = np.maximum(pocket, fade((165 - spring) / 55))
    # Only drape the sand sheet on soil. Use the grade before adding
    # relief: a 32 degree slip face is not itself exposed rock.
    gy, gx = np.gradient(h, step)
    soil = fade((0.48 - np.hypot(gx[j, i], gy[j, i])) / 0.14)
    relief = soil * sand * fade((dry - 9) / 46) * fade((spring - 46) / 65)
    blend(ground + ridges(x, y), relief)
    # A high crescent behind the water frames the reveal from DK. The
    # steep inside face dies out before either of the crossing approaches.
    crest = 55 - 0.0028 * (y - WELL[1]) ** 2
    lee = WELL[0] - x - crest
    rim = np.maximum(0, np.minimum(10 + lee * 0.58, 10 - lee * 0.18))
    blend(ground + rim, fade((91 - abs(y - WELL[1])) / 48))
    r = radius(x, y)
    bank = np.where(r < 1, 1.95, np.where(x > WELL[0], 0.69, 1.55))
    blend(LEVEL + np.clip((r - 1) * bank, -1.3, 2.5), fade((2.95 - r) / 1.38))
    bare = np.maximum(
        bare, sand * np.maximum.reduce([soil, fade((22 - road) / 8), fade((110 - spring) / 15)])
    )
    # The shared world's road-fold texture is not this network. Reserve a
    # bare shoulder even through the pine apron (including the K fan).
    apron = fade((500 - kiln) / 80)
    bare = np.maximum(bare, fade((12 - road) / 3) * apron)
    bare = np.maximum(bare, fade((33 - kiln) / 5))
    # Clear the JC approach to the market fan too.
    bare = np.maximum(bare, fade((12 - road) / 3) * fade((200 - np.hypot(x - 889, y - 3147)) / 50))
    h[j, i] = ground
    return j, i, bare, apron


def bank_target(d, z):
    upper = z - 0.3 - np.clip((d - 8) / 19, 0, 1) * (z - 0.91)
    return np.where(d < 27, upper, np.interp(d, [27, 29, 45, 69, 110], [0.61, 0.55, -0.4, -1.1, 1]))
