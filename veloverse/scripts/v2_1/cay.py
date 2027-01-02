"""Roadside schedule in Lakefront's frame. All chainages start at the trimmed road mouths."""

import json
import math

import numpy as np
import rock_seat
import shapely
from make_features import _lay_slabs
from v2_1 import city, shore
from v2_1.city import axes, footprint, foundation
from v2_1.terrain import SIZE, STEP

# Include projecting porches, outside stairs and the offset shed on the D cottage.
HOUSES = {
    "harbour_house_a": ("b550dc86f3", 10.9, 8.8),
    "harbour_house_b": ("e83273a2a3", 16, 9),
    "harbour_house_c": ("ff18172ed4", 14.1, 11.4),
    "harbour_house_d": ("762fdebc57", 14.2, 7.2),
}
KIT = city.KIT | HOUSES | {"stone_milestone": ("847e3d0089", 0.72, 0.56)}
PALM = "/Game/Megascans/coast/tropical_palm/SM_tropical_palm_Var"
FAN = "/Game/Megascans/coast/alexandra_palm/SM_alexandra_palm_Var"
REED = "/Game/Megascans/shared/giant_reed/SM_giant_reed_Var"
MARRAM = "/Game/Megascans/coast/marram_grass/SM_marram_grass_Var"
RUSH = "/Game/Megascans/shared/toad_rush/SM_toad_rush_Var"


class Plan(city.Plan):
    def exclusions(self):
        """Managed planting beds and hardscape in world metres for plants.scatter."""
        # Keep the entire frontage clear, including passages between the houses.
        # The smaller strip follows the piled walk over both tidal passes.
        zones = [lot.buffer(12) for lot in self.lots]
        for key, start, end, width in (
            ("CR", 0, 415, 45),
            ("CK", 0, 250, 45),
            ("CK", 238, 3361, 18),
            ("CK", 850, 1453, 36),
            ("KD", 250, 340, 47),
            ("DK", -340, -250, 47),
        ):
            path = self.lines[key][start:end, :2] + self.origin
            zones.append(shapely.LineString(path).buffer(width))
        zones.append(shapely.Point(shore.WELL).buffer(96))
        return zones

    def ground(self, xy):
        # Use the triangulated surface for shallow roots, seats and pool lip.
        return float(rock_seat.surface(self.h, STEP, *(xy + self.origin)))

    def kilns(self):
        # First the wind-shaped pine belt, then low stone terrace returns
        # and pollarded orchard rows. No olive mesh in the local inventory:
        # use the small broad crown of the licensed oak, not more conifers.
        for key, start, sign in [
            ("CK", len(self.lines["CK"]) - 1, -1),
            ("KD", 0, 1),
            ("DK", len(self.lines["DK"]) - 1, -1),
        ]:
            for side in (-1, 1):
                for group in (44, 103, 168, 219):
                    for offset in (0, 10, 23):
                        i = start + sign * (group + offset)
                        p, _, yaw = self.station(key, i, side * self.rng.uniform(17, 37))
                        kind = self.rng.choice([1, 3, 5])
                        scale = self.rng.uniform(0.48, 0.78)
                        self.add(
                            f"/Game/DZ_Assets/DZ_Trees/Meshes/Torrey_Pine/SM_Torrey_Pine_{kind}",
                            p,
                            self.ground(p) - 0.44,
                            yaw + side * 36,
                            (scale, scale, scale * 0.76),
                            (20, 20),
                        )
        for key, start, sign in (("KD", 0, 1), ("DK", len(self.lines["DK"]) - 1, -1)):
            for side in (-1, 1):
                for i in range(255, 329, 3):
                    if 282 <= i <= 288:
                        continue
                    p, _, yaw = self.station(key, start + sign * i, side * 11.5)
                    self.add(
                        "/Game/Megascans/coast/mossy_stone_wall/SM_mossy_stone_wall",
                        p,
                        self.ground(p) - 0.21,
                        yaw,
                        (1.04, 1.18, 1.34),
                        (3.2, 0.6),
                    )
                for depth in (18, 27, 36):
                    for i in range(258, 325, 9):
                        p, _, yaw = self.station(key, start + sign * i, side * depth)
                        self.add(
                            "/Game/DZ_Assets/DZ_Trees/Meshes/Oak/SM_Oak_4",
                            p,
                            self.ground(p) - 0.13,
                            yaw + i * 137,
                            (0.28, 0.28, 0.21),
                            (24, 24),
                        )

    def well(self):
        # The same rippled spring material as the baths. Sink the perimeter
        # into the rising bank, not an opaque disc laid across dry land.
        centre = shore.WELL - self.origin
        pool = self.paving.part("spring")
        count = 96
        pool.vertex(
            np.r_[shore.WELL, shore.LEVEL] * 100, uv=shore.WELL / 5, color=(0.024, 0.19, 0.22, 1)
        )
        for j in range(1, 9):
            r = 1.23 * j / 8
            for k in range(count):
                u, v = axes(k * 360 / count)[0] * r
                xy = shore.WELL + np.array([13 * (u - 0.24 * math.sin(3 * v)), 19 * v])
                if j == 8 and self.ground(xy - self.origin) <= shore.LEVEL:
                    raise ValueError("Exposed Dune Well water edge")
                colour = np.array([0.024, 0.19, 0.22]) + min(r, 1) ** 3 * np.array(
                    [0.19, 0.23, 0.1]
                )
                idx = pool.vertex(np.r_[xy, shore.LEVEL] * 100, uv=xy / 5, color=(*colour, 1))
                nxt = 1 + (j - 1) * count + (k + 1) % count
                if j == 1:
                    pool.triangle(0, idx, nxt)
                else:
                    pool.quad(idx - count, idx, nxt, nxt - count)
        # Keep the eastern lip low and open to the three incoming roads.
        for x, y, height in [
            (-22, -15, 8),
            (-19, -18, 4),
            (-26, -12, 6),
            (-25, 3, 6),
            (-16, 8, 5),
            (-24, 10, 7),
            (7, 22, 4),
            (12, -18, 5),
            (-15, -24, 9),
            (-11, -21, 6),
            (-21, 7, 10),
            (-18, 14, 6),
            (-16, 23, 8),
            (3, 25, 8),
            (10, -24, 7),
        ]:
            self.palm(centre + np.array([x, y]), height, self.rng.uniform(0, 360))
        marker = centre + np.array([15, 15])
        self.add(
            "stone_milestone",
            marker,
            self.ground(marker) - 0.08,
            65,
            span=KIT["stone_milestone"][1:],
        )
        # Short layered fans in the shade, not a ring of equally tall palms.
        for _ in range(58):
            delta = self.rng.uniform([-27, -23], [-8, 24])
            p = centre + delta
            if np.linalg.norm(delta) < 32 and self.ground(p) > shore.LEVEL + 0.24:
                self.fan(p)
        for _ in range(1450):
            delta = self.rng.uniform([-17, -23], [17, 23])
            p = centre + delta
            z = self.ground(p)
            if -0.10 < z - shore.LEVEL < 0.36 and (delta[0] < 0 or abs(delta[1]) > 8):
                mesh = (
                    RUSH + self.rng.choice(["G", "H"])
                    if delta[0] > 0
                    else REED + self.rng.choice(["B", "C"])
                )
                self.add(
                    mesh,
                    p,
                    z - 0.08,
                    self.rng.uniform(0, 360),
                    self.rng.uniform(0.78, 1.15),
                    (1.7, 1.7),
                )
        for _ in range(2600):
            dist = self.rng.uniform(35, 95)
            if self.rng.random() > (95 - dist) / 60:
                continue
            p = centre + dist * axes(self.rng.uniform(0, 360))[0]
            if not any(
                tree.query(
                    footprint(p + self.origin, 0, 3, 3), predicate="dwithin", distance=6
                ).size
                for tree in self.clear
            ):
                self.tuft(p)

    def dunes(self):
        # Discontinuous marram hummocks, not an even field of grass.
        for key in ("KD", "DK"):
            for i in range(
                410 if key == "KD" else 130,
                len(self.lines[key]) - (140 if key == "KD" else 420),
                23,
            ):
                side = self.rng.choice([-1, 1])
                depth = self.rng.uniform(7, 30)
                for _ in range(self.rng.integers(3, 10)):
                    p, _, _ = self.station(
                        key, i + self.rng.integers(-4, 5), side * (depth + self.rng.uniform(-2, 2))
                    )
                    self.tuft(p)

    def station(self, key, i, offset):
        line = self.lines[key]
        tangent = line[i + 1, :2] - line[i - 1, :2]
        yaw = math.degrees(math.atan2(*tangent[::-1]))
        return line[i, :2] + offset * axes(yaw)[1], line[i, 2], yaw

    def walk(self, key, start, end, side, width=3):
        path = (self.lines[key][start : end + 1 : 2] + np.r_[self.origin, 0]) * 100
        a, b = 2.6, 2.6 + width
        strips = [
            (((a, -0.55), (a, 0.04)), (0, 0.59), (0, 1)),
            (((a, 0.04), (b, 0.04)), (0, width), (0, 0)),
            (((b, 0.04), (b, -0.72)), (0, 0.76), (0, 1)),
        ]
        _lay_slabs(self.paving.part("promenade"), path, side, strips, self.rng)

    def house(self, key, i, side, depth, kind):
        xy, _, yaw = self.station(key, i, side * depth)
        yaw += 180 if side < 0 else 0
        name = "harbour_house_" + kind
        span = HOUSES[name][1:]
        scale = (0.93, 0.94, self.rng.uniform(0.78, 0.96))
        lot = footprint(xy + self.origin, yaw, *(np.array(span) * scale[:2]))
        if any(lot.intersects(other) for other in self.lots):
            raise ValueError(f"Overlapping lot: {key} {i}")
        self.lots.append(lot)
        z = foundation(self.h, lot)
        self.add(name, xy, z, yaw, scale, span)

    def fan(self, xy):
        self.add(
            FAN + self.rng.choice(["A", "C", "D"]),
            xy,
            self.ground(xy) - 0.09,
            self.rng.uniform(0, 360),
            self.rng.uniform(0.72, 1.42),
            (1.9, 1.9),
        )

    def palm(self, xy, height, yaw):
        # The scanned palms are 1-1.6 m high juveniles, not street trees.
        # Use their fronds on a tapered stem with the licensed palm bark.
        z = self.ground(xy) - 0.24
        axis = axes(yaw)[0]
        lean = self.rng.uniform(0.28, 1.18)
        part = self.paving.part("bark")
        segments = 12
        for j in range(13):
            u = j / 12
            centre = xy + axis * lean * (2 * u - u * u)
            radius = 0.16 + 0.12 * (1 - u) ** 6 + 0.035 * math.cos(u * math.pi)
            for k in range(segments + 1):
                normal = axes(k * 360 / segments)[0]
                pos = np.r_[self.origin + centre + radius * normal, z + height * u]
                idx = part.vertex(pos * 100, (*normal, 0), (k / segments, u * height / 1.5))
                if j and k:
                    part.quad(idx - segments - 2, idx - segments - 1, idx, idx - 1)
        head = centre
        self.add(PALM + self.rng.choice(["A", "C"]), head, z + height - 0.52, yaw, 1.95, (3.6, 3.6))
        self.add(PALM + "B", head, z + height - 0.68, yaw + 151, 2.02, (2.6, 2.6))
        self.add(FAN + "B", head, z + height - 0.44, yaw + 105, 1.65, (1.8, 1.8))

    def market(self):
        # Navy stripes distinguish the market light from Lakefront's red beacon.
        xy = np.array([876, 3124]) - self.origin
        z = self.ground(xy) + 0.26
        self.slab(xy, z, 20, 15, 2, 12, "stone")
        self.add("lighthouse", xy, z, 12, 0.84, (21, 11))
        for key, side, end in [("CR", 1, 404), ("CK", -1, 238)]:
            self.walk(key, 4, end, side, 7.2)
            self.walk(key, 4, end, -side, 5)
            for i in range(12, end - 4, 22):
                p, z, yaw = self.station(key, i, side * 8.8)
                self.lamp(p, z + 0.04, yaw)
            for j, i in enumerate(range(25, end - 9, 6)):
                p, z, yaw = self.station(key, i, side * 5.9)
                yaw += 180 if side < 0 else 0
                if j % 12 in (0, 1, 2, 3, 6, 7, 8):
                    self.add("harbour_market_stall", p, z + 0.04, yaw)
                elif j % 12 == 5:
                    self.add("harbour_cargo", p, z + 0.04, yaw, 0.78)
                elif j % 12 == 10:
                    self.cafe(p, z + 0.04, yaw)
            for j, i in enumerate(range(79, end - 9, 18)):
                if j % 6 != 3:
                    self.house(key, i, side, 19 + (j % 3), "cabd"[j % 4])
            # Broad sitting steps terrace the upper bank. Reeds mark the
            # last half metre, below the line of moored fishing dinghies.
            for i in range(85, end - 15, 6):
                p, z, yaw = self.station(key, i, -side * 8.93)
                self.slab(p, z + 0.04, 6.10, 2.75, 1.4, yaw, "stone")
                for j in range(10):
                    q = p - axes(yaw)[1] * side * (2.15 + 1.6 * j)
                    self.slab(q, z - 0.35 - j * (z - 1.35) / 9, 6.14, 1.64, 1.35, yaw, "stone")
                if i % 24 == 13:
                    self.add(city.PROPS + "Bench", p, z + 0.04, yaw, span=(3.2, 1.1))
                if i % 42 == 1:
                    q, _, _ = self.station(key, i, -side * 56)
                    if self.ground(q) < -0.48:
                        self.add("boat_dinghy", q, 0.04, yaw + 17)
                for _ in range(6):
                    q, _, _ = self.station(key, i, -side * self.rng.uniform(32, 40))
                    q += axes(yaw)[0] * self.rng.uniform(-3, 3)
                    level = self.ground(q)
                    if -0.14 < level < 0.55:
                        self.add(
                            REED + self.rng.choice(["B", "C", "D"]),
                            q,
                            level - 0.1,
                            self.rng.uniform(0, 360),
                            self.rng.uniform(0.6, 1),
                            (1.7, 1.7),
                        )

    def crossing(self, start, end):
        # The retaining edge continues as a piled walk over each tidal pass.
        # Low, open rails keep the horizon visible from a 1.6 m eye.
        for i in range(start, end, 3):
            p, z, yaw = self.station("CK", i, 5.32)
            self.slab(p, z + 1.09, 0.13, 0.13, 1.49, yaw, "white")
            for dz in (0.43, 1.06):
                self.slab(p + axes(yaw)[0] * 1.5, z + dz, 3.09, 0.09, 0.085, yaw, "wood")
            if (i - start) % 12 == 0:
                q = p - axes(yaw)[1] * 1.16
                self.slab(q, z - 0.28, 0.68, 0.68, z + 6, yaw, "concrete")
                self.slab(q, z - 0.26, 0.74, 2.8, 0.53, yaw, "concrete")

    def court(self, i, kind):
        # One bay per frontage. Recess the tables from the through walk,
        # leaving the door and passage to the sand lane free.
        p, z, yaw = self.station("CK", i, -9.4)
        along, normal = axes(yaw)
        self.slab(p, z - 0.045, 12.6, 7.8, 0.55, yaw, "promenade")
        self.slab(p + along * 6, z + 0.49, 0.34, 7, 0.92, yaw, "plaster")
        self.slab(p + along * 6, z + 0.56, 0.42, 7.1, 0.08, yaw, "clay")
        if kind in "bc":
            self.cafe(p - along * 3.5, z - 0.045, yaw)
            self.cafe(p + along * 0.7, z - 0.045, yaw)
        elif kind == "d":
            self.add("harbour_market_stall", p - along * 2, z - 0.045, yaw + 180)
            self.add("harbour_cargo", p + along * 2.4, z - 0.045, yaw, 0.64)
        else:
            self.add(city.PROPS + "Bench", p + along * 1.3, z - 0.045, yaw, span=(3.2, 1.1))
            self.lamp(p - along * 4.2, z - 0.045, yaw)
        # Low palms grow in sand gaps between the plaster returns.
        for delta in (7.5, 9):
            q = p + along * delta + normal * self.rng.uniform(-0.7, 2.5)
            self.fan(q)

    def boardwalk(self):
        # Two headlands and the middle strand; the existing paved tempo
        # line carries riders over the water, never a sand lane.
        self.walk("CK", 238, 3360, 1)
        self.crossing(244, 727)
        self.crossing(3088, 3358)
        self.walk("CK", 852, 1452, -1)
        for i in range(890, 1421, 90):
            for j, (delta, depth) in enumerate([(0, 18), (17, 20), (36, 18), (54, 20)]):
                kind = "bdca"[(i // 90 + j) % 4]
                self.house("CK", i + delta, -1, depth, kind)
                self.court(i + delta, kind)
            # A sand lane bounded by paired low plaster walls opens each
            # courtyard to the water. The road stays paved throughout.
            for offset in (66, 72):
                p, z, yaw = self.station("CK", i + offset, -16)
                self.slab(p, z + 0.46, 0.36, 20, 1.2, yaw, "plaster")
                self.slab(p, z + 0.53, 0.45, 20.1, 0.1, yaw, "clay")
        # Irregular groves alternate with uncluttered sea windows. Seat
        # benches on the promenade, with low fans and marram behind.
        i = 775
        while i < 3025:
            p, z, yaw = self.station("CK", i, 8.25)
            self.palm(p, self.rng.uniform(6.4, 9.6), yaw + 90 + self.rng.uniform(-48, 48))
            for offset in self.rng.choice([(-5, 6), (-4, 10), (5, 9)]):
                q, _, _ = self.station("CK", i + offset, self.rng.uniform(8, 11))
                self.palm(q, self.rng.uniform(3.3, 6.4), yaw + self.rng.uniform(15, 160))
            for _ in range(5):
                q, _, _ = self.station("CK", i + self.rng.integers(-6, 7), self.rng.uniform(7, 11))
                self.fan(q)
            q, _, _ = self.station("CK", i, 4.66)
            self.add(city.PROPS + "Bench", q, z + 0.04, yaw, span=(3.2, 1.1))
            if i > 1470:
                q, _, _ = self.station("CK", i + 16, -8.7)
                self.palm(q, self.rng.uniform(5, 8), yaw - 90)
            i += self.rng.integers(27, 52)
        for i in range(890, 1421, 90):
            for offset in (9, 46, 79):
                q, _, yaw = self.station("CK", i + offset, -8.3)
                self.palm(q, self.rng.uniform(5.2, 8.5), yaw - 90)
        for i in (45, 64):
            p, _, yaw = self.station("CK", i, 10.7)
            self.palm(p, 7, yaw + 90)
        for i in range(800, 3040, 14):
            side = self.rng.choice([-1, 1]) if i > 1470 else 1
            for _ in range(12):
                p, _, _ = self.station(
                    "CK", i + self.rng.integers(-6, 7), side * self.rng.uniform(6.7, 14)
                )
                self.tuft(p)

    def tuft(self, p):
        self.add(
            MARRAM + self.rng.choice(["A", "B", "G"]),
            p,
            self.ground(p) - 0.09,
            self.rng.uniform(0, 360),
            self.rng.uniform(0.65, 1.22),
            (1.3, 1.3),
        )


def write(out, spec):
    h = (np.fromfile(out / "height.r16", "<u2").reshape(SIZE, SIZE).astype(float) - 32768) * 0.04
    plan = Plan(h, spec)
    plan.market()
    plan.boardwalk()
    plan.kilns()
    plan.well()
    plan.dunes()
    plan.paving.write(out / "Cay.gltf")
    paths = {
        k: f"/Game/World/Features/v{v}/feat_{k}/StaticMeshes/SM_feat_{k}"
        for k, (v, *_) in KIT.items()
        if any(r["mesh"] == k for r in plan.items)
    }
    (out / "cay.json").write_text(
        json.dumps(dict(paths=paths, items=plan.items), separators=(",", ":"))
    )
    return plan
