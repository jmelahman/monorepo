"""Inner Sound atlas. Plan units are 1/90 of a kilometre before the locked 1.6x enlargement."""

import numpy as np
from PIL import Image, ImageDraw
from scipy import ndimage as nd
from scipy.interpolate import CubicSpline

UNIT = 1600 / 90


def pts(s):
    return np.fromstring(s, sep=" ").reshape(-1, 2)


def spline(p, n=500):
    if isinstance(p, str):
        p = pts(p)
    t = np.r_[0, np.cumsum(np.linalg.norm(np.diff(p, axis=0), axis=1))]
    return CubicSpline(t, p, axis=0, bc_type="periodic" if np.all(p[0] == p[-1]) else "natural")(
        np.linspace(0, t[-1], n)
    )


# Long Pacific scarp, drowned north coast, then the broad lee embayments.
shore = spline(
    "298 505 232 541 179 576 116 562 50 540 88 512 84 493 30 477 20 450 60 455 68 425 32 389 "
    "43 324 39 286 22 226 69 237 78 201 57 159 110 169 158 167 193 141 264 131 340 102 379 59"
    " 405 60 408 100 505 64 568 112 576 146 529 184 580 229 550 274 581 332 545 374 585 440 "
    "556 521 508 510 465 455 460 396 438 349 420 309 394 293 370 292 343 297 361 324 349 359 "
    "374 390 359 412 385 450 364 489 333 491 298 505",
    4000,
)
# Jointed lava shelves follow fault strands rather than scalloped bays.
rift = pts(
    "99 112 51 115 21 72 25 55 70 64 69 32 108 35 133 13 158 21 181 45 217 14 256 5 283 22 "
    "325 13 337 22 308 78 261 87 222 119 194 117 148 144 99 112"
)
cay = spline("344 516 410 506 463 477 451 507 386 543 299 553 226 604 251 560 344 516", 1400)
river = spline(
    "289 185 287 209 302 233 305 251 298 269 300 280 315 303 309 326 321 344 317 363 299 390 "
    "307 412 323 432 315 455 295 478 298 506 275 527"
)
nodes = dict(
    H=(270, 477, 5),
    W=(119, 506, 10),
    A=(78, 392, 42),
    B=(79, 285, 55),
    S=(106, 87, 24),
    N=(299, 57, 25),
    E=(493, 185, 56),
    D=(510, 403, 44),
    C=(350, 477, 7),
    R=(299, 451, 8),
    J=(280, 357, 34),
    F=(299, 280, 59),
    V=(211, 242, 98),
    T=(125, 454, 22),
    P=(221, 205, 125),
    K=(487, 458, 14),
    M=(405, 296, 65),
    U=(345, 167, 980),
    Q=(194, 70, 180),
)
# Place names matching docs/world-v2-masterplan.md Road Book and summit climbs.
NODE_NAMES = dict(
    H="Lakefront",
    W="Breakwater",
    A="Arch South",
    B="Basalt Fork",
    S="Strand",
    N="North Notch",
    E="East Steps",
    D="Dune Well",
    C="Channel Market",
    R="River Gate",
    J="Jade Gate",
    F="Falls Balcony",
    V="Valley View",
    T="Tram Yard",
    P="Pumice Saddle",
    K="Kilns",
    M="Moor Tors",
    U="Crown Summit",
    Q="Caldera Rim",
)
# Every link's region, matching InnerSoundRegions in Veloverse/Source/Veloverse/Public/MapDef.h.
LINK_REGIONS = dict(
    HW="Lakefront",
    WH="Lakefront",
    WT="Lakefront",
    TR="Lakefront",
    RH="Lakefront",
    CR="Lakefront",
    CK="Turquoise Cay",
    DK="Dune Well",
    KD="Dune Well",
    NE="Olive Steps",
    ED="Olive Steps",
    ME="Olive Steps",
    MK="Olive Steps",
    RJ="Jade Gorge",
    JC="Jade Gorge",
    JF="Jade Gorge",
    FJ="Jade Gorge",
    FV="Jade Gorge",
    VT="Jade Gorge",
    WA="West Shelf",
    AB="West Shelf",
    BA="West Shelf",
    BS="West Shelf",
    BV="West Shelf",
    SN="Basalt & Steam",
    NS="Basalt & Steam",
    PS="Basalt & Steam",
    PN="Basalt & Steam",
    NQ="Basalt & Steam",
    VP="The Crown",
    FM="The Crown",
    MU="The Crown",
)
edges = {}


def road(k, c, s, *profile):
    a, b = [nodes[i] for i in k[:2]]
    edges[k] = (
        c,
        spline(np.vstack((a[:2], pts(s) - ([55, 28] if k in ("SN", "NS") else [0, 0]), b[:2]))),
        [a[2], *profile, b[2]],
    )


road("HW", 0, "240 501 207 529 180 558 164 539 126 544 94 534", 7, 5)
road("WH", 0, "147 489 174 485 200 493 226 484 245 473", 13, 7)
road("WA", 1, "97 481 39 474 39 462 79 458 89 438 73 413", 32, 20)
road("AB", 1, "70 365 79 337 65 307", 35)
road("BA", 1, "102 311 98 336 112 360 96 380", 77)
road("BS", 1, "65 266 92 243 94 209 105 218 135 212 154 185 148 161 124 142 99 115", 80, 45, 22)
road("SN", 2, "184 102 185 68 211 84 240 83 264 69 291 51 308 61 328 63", 17, 30, 12)
road("NS", 2, "324 105 303 126 265 134 238 133 220 147 204 149 180 134 171 126", 48, 30)
road(
    "NE",
    2,
    "325 69 354 83 378 81 395 113 439 119 475 99 484 137 533 136 543 144 506 160",
    22,
    32,
    64,
)
road(
    "ED",
    3,
    "503 210 530 236 513 260 525 296 562 318 557 332 521 320 503 337 520 375",
    85,
    54,
    94,
    72,
)
road("DK", 3, "551 419 523 434 531 455 550 496 510 483", 67, 38, 52)
road("CR", 0, "336 474 326 471 317 463", 6)
road("RH", 0, "285 459 279 474")
road("WT", 0, "120 482")
road("TR", 0, "150 466 191 457 215 465 244 451 269 445", 15)
road("RJ", 4, "285 425 273 396 278 375")
road("JF", 4, "291 337 303 307 298 292")
road("FJ", 5, "279 298 268 316 270 340")
road("FV", 4, "271 272 246 284 223 269")
road("VT", 4, "193 269 202 307 170 330 176 364 144 394 155 419", 83, 60, 48)
road("BV", 1, "107 270 132 241 165 229 192 235", 80)
road("VP", 6, "227 223")
road("PS", 2, "197 195 177 165 148 151 113 122 105 104", 69, 26)
road(
    "PN",
    6,
    "204 184 186 177 188 167 218 164 256 154 280 149 311 155 343 123 332 99 309 81",
    157,
    188,
    136,
    75,
    24,
)
road(
    "FM",
    6,
    "271 251 240 232 257 220 275 226 280 219 259 201 278 171 314 179 336 205 321 222 344 243 "
    "379 232 389 241 351 255 340 266 351 276 388 254 393 262 365 280 376 282 399 277",
    125,
    193,
    261,
    329,
    397,
    465,
    385,
    305,
    225,
    145,
)
road("ME", 3, "425 277 418 254 447 223 473 237 479 230 458 211 468 191", 72, 65)
road("MK", 3, "440 308 456 338 484 357 475 381 498 406 485 433", 58, 47, 29)
road("CK", 0, "350 504 361 530 402 522 439 502 459 479", 5, 5)
road("KD", 0, "503 444 516 429", 25)
road("JC", 4, "316 371 339 394 341 425 357 453")
road(
    "MU",
    7,
    "413 270 403 246 413 217 444 189 455 176 428 181 389 216 361 224 354 215 391 197 423 164 "
    "448 153 440 142 399 154 362 192 348 187 370 160 396 143 388 136 365 142 348 154",
    248,
    431,
    614,
    797,
)
road("NQ", 7, "266 58 240 80 211 88 216 74 230 58 225 52 201 60", 64, 103, 142)
L = 3
n = 660 * L
Y, X = np.mgrid[:n, :n].astype("f") / L - 30


def noise(rng, a):
    z = rng.normal(size=(a, a)).astype("f")
    return nd.zoom(z, n / a, order=3)


def sat(a):
    return np.clip(a, 0, 1)


def mix(a, b, f):
    return a + (b - a) * f


def dist(p):
    im = Image.new("1", (n, n))
    ImageDraw.Draw(im).line([tuple(q) for q in (p + 30) * L], 1)
    return nd.distance_transform_edt(~np.asarray(im)).astype("f") / L


LAKE_LEVEL = 103.08


def crater_radius(theta):
    # Slumped lobes and two resistant spurs. Same continuous outline for bed and water.
    return (
        1
        + 0.095 * np.sin(3 * theta + 0.4)
        + 0.068 * np.cos(5 * theta)
        + 0.038 * np.sin(8 * theta - 1)
        + 0.022 * np.sin(13 * theta)
    )


def crater_distance(x, y):
    v = (y - 87) / 15
    u = (x - 156 + 0.35 * (y - 87)) / 22
    return (np.hypot(u, v) - crater_radius(np.arctan2(v, u))) * 310


def field():
    rng = np.random.default_rng(1489)

    def fb(a, b):
        return sum(noise(rng, a * 2**i) * 0.54**i for i in range(b))

    warp = fb(9, 6)
    u = X + warp * 9
    v = Y + fb(8, 6) * 9

    def signed(p):
        im = Image.new("1", (n, n))
        ImageDraw.Draw(im).polygon([tuple(q) for q in (p + 30) * L], 1)
        return dist(p) * np.where(np.asarray(im), 1.0, -1.0).astype("f")

    coast = np.maximum(signed(shore), signed(rift))
    dr = dist(river)
    coast += nd.gaussian_filter(warp, 18) * (1 + 2 * sat((435 - Y) / 80)) + fb(22, 5) * 1.1 * sat(
        (435 - Y) / 90
    )
    coast = np.maximum(coast, signed(cay) + fb(16, 3) * 0.4)
    coast = np.where(
        Y < 507,
        np.minimum(coast, dr - 1.3 - 0.2 * np.maximum(Y - 469, 0) + np.maximum(460 - Y, 0)),
        coast,
    )

    def ridge(s, w):
        return np.exp(
            -(
                (
                    nd.map_coordinates(
                        dist(spline(s)), [(v + 30) * L, (u + 30) * L], mode="nearest"
                    )
                    / w
                )
                ** 2
            )
        )

    alpine = ridge("140 306 208 215 297 156 381 172 422 239", 51)
    lava = ridge("51 153 111 76 170 55 235 30", 49)
    rim = ((((u - 152) + 0.56 * (v - 80)) / 37) ** 2 + ((v - 80) / 24) ** 2) ** 0.5
    rough = fb(15, 7)
    rock = abs(fb(27, 6))
    low = sat((Y - 318) / 145) * sat((X - 95) / 90) * sat((516 - X) / 95)
    h = (
        17
        + np.maximum(coast, 0) * 0.77
        + alpine * 570
        + lava * 94
        + 94 * np.exp(-(((rim - 1) / 0.38) ** 2))
        + ridge("61 400 111 341 116 268", 32) * 96
    )
    h *= np.clip(1 + rough * 0.14 - rock * 0.15, 0.42, 1.6) * (0.16 + 0.84 * sat(coast / 32))
    h *= 1 - low * 0.88
    h = mix(h, 4 + np.maximum(coast, 0) * 0.056, low**3)
    h = mix(h, 88 + rim * 19, sat((0.94 - rim) * 3))
    lake = crater_distance(X, Y) < 0
    r = np.interp(Y, [185, 235, 279, 280, 350, 450, 502], [234, 168, 139, 47, 23, 4, 0])
    h = mix(
        h,
        nd.gaussian_filter(r, 17) + dr * (0.9 + sat((400 - Y) / 85) * 3.1),
        np.exp(-((dr / (14 + sat((Y - 348) / 60) * 16)) ** 2)),
    )
    h = np.where(coast > 0, h, coast * 2)
    h = mix(h, r, sat((6 - dr) / 6) ** 3 * sat((503 - Y) / 14))
    return h, coast, dr, lake, rough, alpine, lava
