"""Lakefront, in metres east/south of H. All levels are absolute metres above sea."""

import itertools
import json
import math

import gltf_writer
import numpy as np
import shapely as sh
from make_features import HARBOUR_CARS, _lay_slabs, parked_car_parts
from rail_plan import RAIL_PANEL_LEN
from v2_1 import basin
from v2_1.basin import quay
from v2_1.roads import HALF
from v2_1.terrain import SIZE, sample

# Pin the live imports, never search for the newest (possibly partial) version.
# gltf_writer POSITION bounds: plan span X/Y and top above pivot, excluding foundations.
KIT = {
    "skyline_midrise": ("3f86cfd51a", 29.4, 17.4, 45.27),
    "skyline_artdeco": ("77f6d8cb4e", 25.4, 25.4, 88.00),
    "skyline_glass_tower": ("dfa4eb1b6a", 27.4, 23.4, 96.45),
    "skyline_supertall_stepped": ("7e14eac8fe", 34.5, 34.5, 172.33),
    "skyline_tapered_braced": ("cb110bff32", 31.7, 23.7, 148.32),
    "landmark_spire_tower": ("aa682ba6c9", 42.0, 42.0, 280.46),
    "606_planter_box": ("edd47ba5f8", 3.3, 1.6, 0.81),
    "606_retaining_wall_brick": ("c30196abef", 6.1, 1.9, 5.20),
    "lakefront_pavilion": ("b755e83a91", 7.8, 4.5, 3.40),
    "modern_boathouse": ("7207fcce86", 16.7, 10.5, 7.55),
    "harbour_market_stall": ("910dafadb1", 4.4, 3.0, 2.83),
    "harbour_cargo": ("ea2f9f22d1", 3.0, 2.1, 1.93),
    "harbour_crane": ("edbbd30902", 7.1, 3.3, 6.28),
    "lighthouse": ("7778272963", 14.9, 10.4, 28.00),
    "pier_60": ("338756612c", 60.0, 4.8, 4.35),
    "pier_90": ("913d1a1d39", 90.0, 4.8, 4.35),
    "boat_launch": ("514ca77ddf", 8.3, 2.9, 3.23),
    "boat_dinghy": ("730492b628", 4.7, 1.9, 1.00),
    "boat_trawler": ("157f29a50a", 16.6, 5.4, 10.65),
    "boat_sloop": ("3de588ad23", 11.0, 3.6, 15.63),
    "chicago_walkup_15m_4f": ("7f87cbaa6b", 15.6, 15.1, 16.18),
    "chicago_walkup_15m_4f_buff": ("5f1e6bad06", 15.6, 15.1, 16.18),
    "chicago_walkup_15m_4f_grey": ("a1e0372bc7", 15.6, 15.1, 16.18),
    "chicago_walkup_15m_4f_dark": ("07f35d718e", 15.6, 15.1, 16.18),
    "chicago_walkup_15m_5f": ("df7cbd3389", 15.6, 15.6, 19.43),
    "chicago_walkup_15m_5f_buff": ("12aa0bc484", 15.6, 15.6, 19.43),
    "chicago_walkup_15m_5f_grey": ("9132851267", 15.6, 15.6, 19.43),
    "chicago_walkup_15m_5f_dark": ("55b96a0d10", 15.6, 15.6, 19.43),
}
PROPS = "/Game/European_Col_Traffic_Props_vol2/Meshes/SM_TP2_"
LAMP = "/Game/ModernCityEnvironment01/Meshes/SM_Lamp_001"
RAIL = "/Game/Megascans/coast/modular_metal_guardrail_kit/xb1icckdw_LOD0_TIER1_000"


def axes(yaw):
    c, s = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
    return np.array([[c, s], [-s, c]])


def footprint(xy, yaw, w, d):
    return sh.Polygon(xy + np.array([[-w, -d], [w, -d], [w, d], [-w, d]]) @ axes(yaw) / 2)


def reserves(spec):
    net = spec["network"]
    lines = [sh.LineString(np.array(row["xyz"])[:, :2]) for row in net["roads"] + net["turns"]]
    pads = [sh.Polygon(j["curb"]) for j in spec["junctions"].values()]
    return sh.STRtree(lines), sh.STRtree(pads)


def check_clear(trees, poly):
    for index, limit in zip(trees, (HALF + 0.25, 0.25), strict=True):
        if index.query(poly, predicate="dwithin", distance=limit).size:
            raise ValueError(f"Lakefront road encroachment: {poly.bounds}")


def foundation(h, poly):
    # Sample the entire lot, not just its centre. Also catch a steep bank within a lot.
    x, y, u, v = poly.bounds
    grid = np.mgrid[x - 1 : u + 2, y - 1 : v + 2].reshape(2, -1).T
    grid = grid[sh.intersects_xy(poly.buffer(1), *grid.T)]
    heights = sample(h, grid)
    grade = max(abs(sample(h, grid + delta) - heights).max() for delta in np.eye(2))
    if heights.min() < 1 or grade > 0.06 or np.ptp(heights) > 0.8:
        raise ValueError(
            f"Unsuitable Lakefront foundation: {poly.bounds}, {heights.min()}, {grade}"
        )
    return heights.max()


class Plan:
    def __init__(self, h, spec):
        self.h = h
        self.origin = np.array(spec["junctions"]["H"]["xyz"][:2])
        self.lines = {
            r["key"]: np.array(r["xyz"]) - [*self.origin, 0] for r in spec["network"]["roads"]
        }
        self.clear = reserves(spec)
        self.items = []
        self.lots = []
        self.paving = gltf_writer.Mesh()
        self.rng = np.random.default_rng(606)

    def ground(self, xy):
        return sample(self.h, (self.origin + xy)[None, :])[0]

    def add(self, key, xy, z, yaw=0, scale=1, span=None):
        if np.isscalar(scale):
            scale = (scale,) * 3
        if span is None:
            span = KIT[key][1:3]
        pos = self.origin + xy
        centre = pos + axes(yaw)[0] * span[0] / 2 if key.startswith("pier_") else pos
        poly = footprint(centre, yaw, *(np.array(span) * scale[:2]))
        check_clear(self.clear, poly)
        if key.startswith(
            ("skyline", "landmark", "chicago", "lakefront_pavilion", "modern_boathouse")
        ):
            if foundation(self.h, poly) > z + 0.04 or any(poly.intersects(p) for p in self.lots):
                raise ValueError(f"Bad lot: {key} {xy}")
            self.lots.append(poly)
        self.items.append(dict(mesh=key, xyz=[*pos, z], yaw=yaw, scale=scale))
        if key in ("606_retaining_wall_brick", "606_planter_box"):
            # The 606 wall's soil is offset onto the deck, 4.62 m above
            # the stem pivot. Standalone planters have a centred soil bed.
            wall = key == "606_retaining_wall_brick"
            bed = xy + axes(yaw)[1] * (0.78 if wall else 0)
            self.add(
                "/Game/Megascans/urban/boxwood/SM_boxwood_VarC",
                bed,
                z + (4.54 if wall else 0.60),
                yaw,
                (2.9, 0.92, 0.68 if wall else 0.85),
                (0.9, 0.9),
            )

    def slab(self, xy, z, w, d, depth=0.85, yaw=0, paint="concrete"):
        pos = self.origin + xy
        check_clear(self.clear, footprint(pos, yaw, w, d))
        self.paving.box(
            paint, np.array([*pos, z - depth / 2]) * 100, np.array([w, d, depth]) * 100, yaw
        )

    def tree(self, xy, i):
        kind, n = [("Oak", 4), ("Maple", 1), ("Oak", 12), ("Maple", 9)][i % 4]
        self.add(
            f"/Game/DZ_Assets/DZ_Trees/Meshes/{kind}/SM_{kind}_{n}",
            xy,
            self.ground(xy) - 0.22,
            i * 137 % 360,
            self.rng.uniform(0.48, 0.74),
            (24, 24),
        )

    def lamp(self, xy, z, yaw=0):
        self.add(LAMP, xy, z, yaw, span=(1.6, 1.6))

    def blocks(self):
        # The avenue's paired kerbs are also the live traffic sim's lane survey.
        self.slab((-350, 80), 4.96, 380, 22.6, paint="asphalt")
        for x in range(-535, -165, 9):
            self.slab((x, 80), 4.97, 4, 0.15, 0.025, paint="line_old")
        for i, x in enumerate(
            [-524, -496, -486, -425, -403, -385, -367, -315, -305, -275, -224, -208, -178]
        ):
            for side in (-1, 1):
                car = HARBOUR_CARS[(i + side) % len(HARBOUR_CARS)]
                for key, u, v, z, yaw, _, _ in parked_car_parts(
                    car, x + side * 4, 80 + side * 9.8, 4.96, side * 90
                ):
                    self.add(key, (u, v), z, yaw, span=(2, 5) if "Wheel" not in key else (0.3, 0.7))
        for x, end in [(-448, 272), (-340, 199), (-242, 134)]:
            for a, b in [(6, 68.7), (91.3, end)]:
                self.slab((x, (a + b) / 2), 4.96, 12, b - a, paint="asphalt")
            for y in (65, 95):
                for j in range(-4, 5, 2):
                    self.slab((x + j, y), 4.97, 0.85, 3, 0.025, paint="line")
        # Terraced street walls shorten toward the diagonal trail. The tall crowns
        # stagger in BOTH axes so they don't merge when viewed end-on from CK.
        for left, right, end in [
            (-540, -454, 318),
            (-442, -346, 260),
            (-334, -248, 188),
            (-236, -160, 115),
        ]:
            for a, b in [(4, 68.7), (91.3, end)]:
                self.slab(((left + right) / 2, (a + b) / 2), 5.13, right - left, b - a, 1.25)
            for x in range(left + 6, right - 3, 25):
                for y in (66, 94):
                    if (x, y) == (-180, 94):  # Inside the first diagonal shopfront.
                        continue
                    self.lamp((x, y), 5.13, 180 if y == 66 else 0)
        for x, y, name, height in [
            (-509, 36, "midrise", 36),
            (-472, 33, "glass_tower", 79),
            (-413, 34, "supertall_stepped", 189),
            (-372, 32, "artdeco", 104),
            (-307, 27, "midrise", 42),
            (-269, 35, "glass_tower", 116),
            (-211, 32, "artdeco", 73),
            (-181, 27, "midrise", 34),
            (-512, 118, "artdeco", 94),
            (-477, 121, "midrise", 51),
            (-408, 127, "spire", 286),
            (-365, 116, "glass_tower", 139),
            (-309, 117, "tapered_braced", 147),
            (-270, 121, "midrise", 39),
            (-510, 170, "glass_tower", 117),
            (-473, 165, "midrise", 47),
            (-408, 188, "midrise", 43),
            (-371, 179, "artdeco", 81),
            (-507, 214, "tapered_braced", 138),
            (-477, 242, "midrise", 40),
            (-520, 261, "midrise", 30),
            (-414, 216, "midrise", 31),
        ]:
            key = "landmark_spire_tower" if name == "spire" else "skyline_" + name
            self.add(key, (x, y), 5.13, 180 if y < 80 else 0, (1, 1, height / KIT[key][3]))
        # Road-facing promenade, with the shop floor on the same continuous
        # grade as the pavement. Small gaps between rows are tree courts.
        self.shopfronts()
        for i, y in enumerate([0, 17, 34, 51]):
            self.add(
                "chicago_walkup_15m_4f" + ["", "_dark", "_grey", "_buff"][i], (-148, y), 5.13, 90
            )
        self.slab((-146, 26), 5.13, 28, 75, 1.1)
        self.add("skyline_midrise", (-221, -20), 5.14, 0, (1, 1, 0.73))
        self.slab((-221, -20), 5.14, 42, 28)
        self.infill()

    def infill(self):
        # Close the avenue right up to the foot of the towers. The spire and
        # braced towers already meet the south kerb, so leave their doors clear.
        for y, yaw, runs in [
            (56, 180, [(-530, 5), (-384, 2), (-324, 5), (-226, 4)]),
            (104, 0, [(-482, 2), (-276, 2), (-226, 1)]),
        ]:
            for first, count in runs:
                for i in range(count):
                    self.walkup((first + 16 * i, y), 5.13, yaw, i + first, 4 + i % 2)
        for x, yaw, start, count in [
            (-464, 180, 139, 1),
            (-433, 90, 158, 3),
            (-357, -90, 207, 1),
            (-324, 90, 144, 3),
            (-226, 90, 10, 1),
            (-530, 90, 281, 2),
            (-465, -90, 276, 2),
        ]:
            for i in range(count):
                self.walkup((x, start + 16 * i), 5.13, yaw, i + start)
        for x, y in [(-491, 284), (-387, 237), (-290, 154)]:
            self.add("skyline_midrise", (x, y), 5.13, 0, (1, 1, 0.65))

        # Pocket squares in the tower setbacks rather than a second street.
        for x, y in [(-408, 61), (-494, 195), (-384, 151), (-293, 176)]:
            for i in (-1, 1):
                self.street_tree((x + i * 6, y), 5.13, x + i)
                self.add("606_planter_box", (x + i * 6, y), 5.13)
            self.cafe(np.array([x, y]), 5.13, 0)

        # End the grid on a lower, staggered western edge.
        for x, start, count in [(-557, 40, 8), (-557, 196, 10), (-583, 92, 8), (-611, 143, 4)]:
            for i in range(count):
                xy = (x, start + i * 16)
                z = foundation(self.h, footprint(self.origin + xy, 90, 15.6, 15.6)) + 0.08
                self.slab(xy, z, 22, 16, 1.4)
                self.walkup(xy, z, 90, i + x)
        for x, y in [(-581, 270), (-581, 47), (-608, 237)]:
            z = foundation(self.h, footprint(self.origin + np.array([x, y]), 90, 29.4, 17.4)) + 0.08
            self.slab((x, y), z, 22, 34, 1.4)
            self.add("skyline_midrise", (x, y), z, 90, (1, 1, 0.6))

        # Turn the corner toward River Gate with gaps that lengthen into park.
        line = self.lines["RH"][::-1]
        for i, station in enumerate([70, 86, 102, 120, 138]):
            yaw = math.degrees(math.atan2(*(line[station + 1] - line[station - 1])[1::-1]))
            xy = line[station, :2] + axes(yaw)[1] * 33
            self.slab(xy, 4.96, 17, 24, 1.2, yaw)
            self.walkup(xy, 4.96, yaw, i)

    def walkup(self, xy, z, yaw, index, floors=4):
        colour = ["", "_buff", "_grey", "_dark"][index % 4]
        self.add(f"chicago_walkup_15m_{floors}f{colour}", xy, z, yaw)

    def street_tree(self, xy, z, index, scale=0.4):
        self.add(
            "/Game/DZ_Assets/DZ_Trees/Meshes/Maple/SM_Maple_1",
            xy,
            z - 0.15,
            index * 137 % 360,
            scale,
            (24, 24),
        )

    def cafe(self, xy, z, yaw):
        self.add("/Game/ModernCityEnvironment01/Meshes/SM_CafeTable01", xy, z, yaw, span=(2, 1.2))
        for sign in (-1, 1):
            self.add(
                PROPS + "Bench",
                xy + axes(yaw)[1] * sign * 1.26,
                z,
                yaw + (180 if sign < 0 else 0),
                span=(3.2, 1.1),
            )

    def shopfronts(self):
        line = self.lines["HW"]
        path = (line[42:613:3] + np.r_[self.origin, 0]) * 100
        strips = [(((2.56, -0.42), (2.56, 0.025)), (0, 0.45), (0, 1))]
        for j in range(10):
            strips.append((((2.56 + j * 3, 0.025), (5.56 + j * 3, 0.025)), (0, 3), (0, 0)))
        strips.append((((32.56, 0.025), (32.56, -1.7)), (0, 1.7), (0, 1)))
        _lay_slabs(self.paving.part("promenade"), path, 1, strips, self.rng)
        for start, count in [(65, 5), (164, 6), (278, 6), (392, 6), (505, 6)]:
            mid = start + 8 * (count - 1)
            yaw = math.degrees(math.atan2(*(line[mid + 1] - line[mid - 1])[1::-1]))
            along, inland = axes(yaw)
            centre = line[mid, :2] + inland * 21.6
            for i in range(count):
                station = start + i * 16
                z = line[station, 2] + 0.025
                xy = centre + along * 16 * (i - (count - 1) / 2)
                self.walkup(xy, z, yaw, i + start, 4 if (i + start) % 3 else 5)
                self.street_tree(xy - inland * 11.3, z, station)
                if i % 2:
                    self.cafe(xy - inland * 10.8 + along * 5, z, yaw)
                else:
                    self.lamp(xy - inland * 16.7 + along * 5, z, yaw)
                    self.add("606_planter_box", xy - inland * 11 + along * 5, z, yaw)
            for sign in (-1, 1):
                station = mid + sign * (count * 8 + 5)
                z = line[station, 2] + 0.025
                # Tall pairs screen the blind firewalls from both approaches;
                # keep smaller maples between the shop windows.
                for depth, scale in [(17, 0.74), (25, 0.87)]:
                    self.street_tree(line[station, :2] + inland * depth, z, station + depth, scale)

    def rail_trail(self, line):
        # The fitted asphalt stays at grade. Carry the shoulders over the
        # excavated slopes to the iron coping and expose the brickwork below.
        path = (line[51:538:3] + np.r_[self.origin, 0]) * 100
        for sign in (-1, 1):
            strips = [
                (((a, 0.025), (b, 0.025)), (0, b - a), (0, 0))
                for a, b in [(2.56, 5.26), (5.26, 8.1)]
            ]
            strips.append((((2.56, -0.32), (2.56, 0.025)), (0, 0.345), (0, 1)))
            _lay_slabs(self.paving.part("promenade"), path, sign, strips, self.rng)
            for i in (51, 537):
                yaw = math.degrees(math.atan2(*(line[i + 1] - line[i - 1])[1::-1]))
                xy = line[i, :2] + axes(yaw)[1] * sign * 5.33
                self.slab(xy, line[i, 2] + 0.024, 0.2, 5.54, 0.65, yaw)
        for station in [84, 102, 138, 156, 174, *range(228, 490, 18)]:
            yaw = math.degrees(math.atan2(*(line[station - 1] - line[station + 1])[1::-1]))
            xy = line[station, :2] + axes(yaw)[1] * 33
            self.slab(xy, 4.94, 18.5, 25, 1.6, yaw)
            self.walkup(xy, 4.94, yaw, station // 18, 4 + int(station % 54 == 12))
            self.lamp(xy - axes(yaw)[1] * 10.5, 4.94, yaw)
        for station in range(70, 529, 17):
            xy = line[station, :2] + [0, -25]
            self.street_tree(xy, self.ground(xy), station)
        # Frame both entrances to the shop terrace, including the cross street at the bend.
        for xy in [(-96, -7), (-93, 3), (-101, 11), (-231, -40), (-224, -45), (-212, -42)]:
            self.street_tree(xy, self.ground(xy), sum(xy), 0.72)

    def trails(self):
        hw = self.lines["HW"]
        # Walkers use this same 600 m corridor and 4 cm slab lift (LakefrontLife.h).
        strips = [
            (((2.55 + i * 1.9, 0.04), (4.45 + i * 1.9, 0.04)), (0, 1.9), (0, 0)) for i in range(3)
        ]
        strips.append((((2.55, -0.38), (2.55, 0.04)), (0, 0.42), (0, 1)))
        strips.append((((8.25, 0.04), (8.25, -0.38)), (0, 0.42), (0, 1)))
        path = (hw[3:604:3] + np.r_[self.origin, 0]) * 100
        check_clear(self.clear, sh.LineString(path[:, :2] / 100).offset_curve(-2.55))
        _lay_slabs(self.paving.part("promenade"), path, -1, strips, self.rng)
        for i in (3, 603):
            tangent = hw[i + 1, :2] - hw[i - 1, :2]
            yaw = math.degrees(math.atan2(*tangent[::-1]))
            xy = hw[i, :2] - axes(yaw)[1] * 5.4
            self.slab(xy, hw[i, 2] + 0.039, 0.16, 5.7, 0.45, yaw)
        for key, count, side in [("HW", 600, -1), ("WH", 600, 1), ("RH", 405, 1)]:
            line = self.lines[key] if key == "HW" else self.lines[key][::-1]
            for i in range(15, count, 24):
                x, y, z = line[i]
                u, v = line[i + 1, :2] - line[i - 1, :2]
                yaw = math.degrees(math.atan2(v, u))
                normal = axes(yaw)[1] * side
                base = np.array([x, y])
                if key == "HW":
                    self.lamp(base + normal * 7.6, z + 0.04, yaw)
                    if i % 48 == 39:
                        self.add(
                            PROPS + "Bench", base + normal * 3.95, z + 0.04, yaw, span=(3.2, 1.1)
                        )
                        self.add(
                            PROPS + "Trashcan",
                            base + normal * 3.95 + axes(yaw)[0] * 2.3,
                            z + 0.04,
                            yaw,
                            span=(0.9, 0.9),
                        )
                    if i > 555:
                        self.tree(base + normal * (19 + i % 7), i // 24)
                else:
                    self.lamp(
                        base + normal * 5.4,
                        z + 0.025 if key == "WH" and 51 <= i <= 537 else z - 0.16,
                        yaw,
                    )
                    if i > 40 and key == "RH":
                        self.tree(base + normal * 15, i // 24)
            if key == "WH":
                self.rail_trail(line)
                for i in range(54, 540, 6):
                    p, q = line[i - 3], line[i + 3]
                    yaw = math.degrees(math.atan2(*(q - p)[1::-1]))
                    for sign in (1, -1):
                        centre = (p[:2] + q[:2]) / 2 + axes(yaw)[1] * sign * 8.1
                        self.add(
                            "606_retaining_wall_brick",
                            centre,
                            line[i, 2] - 4,
                            yaw + (180 if sign > 0 else 0),
                        )
        self.plaza()
        # Arrival court in the inside wedge of the fork; the open side faces the inlet.
        self.slab((-48, 7), 5.06, 39, 19)
        self.add("lakefront_pavilion", (-59, 2), 5.06, 90)
        for i in range(3):
            self.add("606_planter_box", (-49 + i * 7, 14), 5.06, 180)
        for i in range(2):
            self.add("harbour_market_stall", (-47 + i * 7, 1), 5.06, 180)
        for y in (0, 14):
            self.lamp((-31, y), 5.06)
        for i in (0, 1, 2, 5, 6):
            self.add(PROPS + "Bollard_1", (-29.5, 1 + i * 2), 5.06, span=(0.5, 0.5))

    def plaza(self):
        # Clip one plaza against the actual three mouths, turn arcs and curb.
        # Leave only the required 25 cm shoulder; no rectangular lawn islands.
        border = sh.Polygon(
            [
                (-84, -41),
                (41, -26),
                (61, 8),
                quay(-9, 46),
                quay(-9, 21),
                quay(27, 21),
                quay(27, 8),
                quay(66, 8),
                quay(66, -33),
                (-84, 16),
            ]
        )
        border = sh.transform(border, lambda pts: pts + self.origin)
        cuts = []
        for tree, radius in zip(self.clear, (HALF + 0.27, 0.27), strict=True):
            cuts.extend(sh.buffer(tree.geometries[tree.query(border)], radius, quad_segs=16))
        court = sh.difference(border, sh.union_all(cuts))
        check_clear(self.clear, court)
        part = self.paving.part("concrete")
        for tri in sh.get_parts(sh.constrained_delaunay_triangles(court)):
            pts = np.array(sh.orient_polygons(tri).exterior.coords)[:3]
            part.triangle(*(part.vertex([x * 100, y * 100, 502], uv=(x, y)) for x, y in pts))
        for poly in sh.get_parts(court):
            for ring in [poly.exterior, *poly.interiors]:
                pts = np.array(ring.coords)
                for a, b in itertools.pairwise(pts):
                    normal = (b - a)[::-1] * [1, -1] / np.linalg.norm(b - a)
                    part.quad(
                        *(
                            part.vertex([*pt, z], [*normal, 0], (u, z / 100))
                            for pt, z, u in [
                                (a * 100, 502, 0),
                                (a * 100, 425, 0),
                                (b * 100, 425, 1),
                                (b * 100, 502, 1),
                            ]
                        )
                    )
        clock = quay(4, 16)
        self.slab(clock, 5.18, 3, 3, 0.45, basin.YAW)
        self.add(
            "/Game/Deko_MatrixDemo/City/Meshes/SM_BLDG_Prop_Clock_Standing_A01_N1",
            clock,
            5.18,
            basin.YAW,
            1.16,
            span=(1.8, 0.8),
        )
        # Keep the sightline from the fork to the first slips open.
        self.add("606_planter_box", quay(9, 17), 5.05, basin.YAW)
        for x, y in [(-35, -24), (-50, -29), (-65, -34), (22, -17)]:
            self.street_tree((x, y), 5.02, x)

    def park(self):
        # A double allée on the seaward bank, open at the harbour entrance.
        for start, end in [(8, 235), (387, 544)]:
            for j, s in enumerate(range(start, end, 14)):
                for t in (191, 213 + 8 * math.sin(s)):
                    if abs(s - 116) < 17 and t == 191:
                        continue
                    self.tree(quay(s, t), j)
                self.lamp(quay(s, 173), 4.96, basin.YAW)
                if j % 2:
                    self.add(PROPS + "Bench", quay(s, 169), 4.96, basin.YAW, span=(3.2, 1.1))
        self.add("modern_boathouse", quay(116, 190), 4.99, basin.YAW)
        self.slab(quay(116, 190), 4.99, 25, 29, 2, basin.YAW)
        # Pedestrian crossing at the quiet end, clear of both the slips and channel.
        self.slab(quay(494, 94), 5.59, 5, 154, 0.55, basin.YAW, "promenade")
        # The outer landing is 63 cm below the city end of the footbridge.
        self.slab(quay(494, 168.5), 5.03, 5, 5, 0.6, basin.YAW)
        for step in range(3):
            self.slab(quay(494, 171.25 + step * 0.5), 5.43 - step * 0.16, 5, 0.5, 0.7, basin.YAW)
        for s in (491.7, 496.3):
            for i in range(43):
                self.add(RAIL, quay(s, 22 + i * RAIL_PANEL_LEN), 5.59, 51, span=(7, 0.6))
        for t in range(38, 165, 26):
            self.slab(quay(494, t), 5.08, 3, 1.6, 12, basin.YAW)

    def marina(self):
        for i, (a, b, lo, hi) in enumerate(basin.WALLS):
            z = [4.78, 5.04, 5.73, 4.96, 4.96, 4.94, 4.94][i]
            self.slab(quay((a + b) / 2, (lo + hi) / 2), z, b - a, hi - lo, 22, basin.YAW)
        # Cap the wall at the actual promenade grade, with a low landing
        # and steps down to each finger. The wall hides the whole raster cut.
        hw = self.lines["HW"]
        station = hw[:, :2] @ basin.FRAME[0]
        for s in range(basin.HEAD, basin.END, 2):
            z = np.interp(s + 1, station[:560], hw[:560, 2]) + 0.025
            lo = min(10.8, np.interp(s, station[:560], hw[:560, :2] @ basin.FRAME[1]) + 7.8)
            self.slab(quay(s + 1, (lo + basin.QUAY) / 2), z, 2, basin.QUAY - lo, 1.2, basin.YAW)
        # Mark the stair openings on the upper promenade. Keep the middle
        # and the channel unrailed so a seated rider sees the water.
        for i, s in enumerate([54, 118, 186, 344, 420, 466]):
            self.slab(quay(s, 26), 1.58, 35, 10, 8, basin.YAW)
            top = np.interp(s, station[:560], hw[:560, 2]) + 0.025
            for offset in (-13, -7, 14):
                self.add(PROPS + "Bollard_1", quay(s + offset, 20), top, span=(0.5, 0.5))
            for j in range(23):
                self.slab(
                    quay(s - 10, 21.2 + j * 0.4),
                    top - (top - 1.58) * (j + 1) / 24,
                    4,
                    0.4,
                    5,
                    basin.YAW,
                )
            self.add("pier_90" if i % 2 else "pier_60", quay(s, 30), 1.53, 51)
            for j, t in enumerate([52, 72, 98] if i % 2 else [50, 74]):
                for sign in (-1, 1):
                    kind = ["sloop", "launch", "trawler", "dinghy", "sloop"][(i + j + sign) % 5]
                    self.add(
                        "boat_" + kind, quay(s + sign * 6, t), 0, 51 + 180 * (j % 2) + sign * 3
                    )
            if i in (0, 4):
                self.add("harbour_crane", quay(s + 13, 26), 1.58, 51)
                for n in range(4):
                    self.add(
                        "harbour_cargo",
                        quay(s + 5 + 3.2 * (n % 2), 24 + 3 * (n // 2)),
                        1.58,
                        basin.YAW,
                    )
        # The light marks the tip of the eastern arm, opposite the first slips.
        self.slab(quay(234, 134), 2, 12, 64, 10, basin.YAW)
        self.slab(quay(234, 102), 2.02, 23, 19, 10, basin.YAW)
        self.add("lighthouse", quay(234, 102), 2.02, 141)


GRASS_CELL = 2  # metres


def paved(paving):
    """Rectangles (x, y, width, depth) in GRASS_CELL cells of world metres, covering the ground
    under the paving. The landscape's grass types also grow flowers and boulders, and know nothing
    of a mesh laid on top: the game keeps them out of these (InnerCityPaving.h)."""
    faces = []
    for part in paving.parts.values():
        index = np.array(part.indices).reshape(-1, 3)
        up = np.array(part.normals)[index].mean(1)[:, 2] > 0.7
        faces.append(np.array(part.positions)[index[up], :2] / 100)
    faces = sh.polygons(np.concatenate(faces))
    ground = sh.union_all(sh.set_precision(faces[sh.area(faces) > 1e-3], 0.01))
    x0, y0, x1, y1 = np.floor(np.array(ground.bounds) / GRASS_CELL).astype(int)
    x, y = np.meshgrid(np.arange(x0, x1 + 1), np.arange(y0, y1 + 1))
    cells = sh.box(*(v * GRASS_CELL for v in (x, y, x + 1, y + 1)))
    sh.prepare(ground)
    left = sh.area(sh.intersection(cells, ground)) > GRASS_CELL**2 / 2
    rects = []
    for j, i in np.argwhere(left):
        if not left[j, i]:
            continue
        w = d = 1
        while i + w < left.shape[1] and left[j, i + w]:
            w += 1
        while j + d < left.shape[0] and left[j + d, i : i + w].all():
            d += 1
        left[j : j + d, i : i + w] = False
        rects.append((int(x0 + i), int(y0 + j), w, d))
    return rects


def paving_header(rects):
    rows = "\n".join(f"\t{{{x}, {y}, {w}, {d}}}," for x, y, w, d in rects)
    return f"""#pragma once

// Made by scripts/make_city_paving.py from the Lakefront's paving (v2_1/city.py). Do not edit.
// Rectangles the landscape's grass, flowers and boulders keep out of, in cells of CellCm.
namespace Veloverse::InnerCityPaving
{{
inline constexpr float CellCm = {GRASS_CELL * 100}.f;
struct FRect
{{
	short X, Y, W, D;
}};
inline constexpr FRect Rects[] = {{
{rows}
}};
}}
"""


def write(out, spec):
    h = (np.fromfile(out / "height.r16", "<u2").reshape(SIZE, SIZE).astype(float) - 32768) * 0.04
    plan = Plan(h, spec)
    plan.blocks()
    plan.trails()
    plan.park()
    plan.marina()
    plan.paving.write(out / "Lakefront.gltf")
    paths = {
        k: f"/Game/World/Features/v{v}/feat_{k}/StaticMeshes/SM_feat_{k}"
        for k, (v, *_) in KIT.items()
        if any(r["mesh"] == k for r in plan.items)
    }
    (out / "lakefront.json").write_text(
        json.dumps(dict(paths=paths, items=plan.items), separators=(",", ":"))
    )
    return plan
