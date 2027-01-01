"""Fit the Road Book to relief, then use the hub's metre sampling, junction planes and pads."""

import json

import numpy as np
import road_mesh
import road_network
from scipy import ndimage as nd
from shapely.geometry import LineString
from v2_1 import atlas as a

RIDES = {
    "All coast": "HW WA AB BS SN NE ED DK CK CR RH",
    "Lakefront": "HW WH",
    "Steam": "SN NS",
    "Jade": "RJ JF FV VT TR",
    "Big Sur": "WA AB BV VT WT",
    "Cay + Oasis": "DK KD",
    "Crown pass": "RJ JF FM MK CK CR",
    "Tram tempo": "HW WT TR RH",
    "Two bridges": "RJ JC CR",
    "Market morning": "CR RH WH WT TR RJ JC",
    "Olive steps": "MK KD ED ME",
    "Rift traverse": "PS PN NS",
    "Inner Sound": "CK MK FM JF JC",
    "Two passes": "VP PN NE ME FM FV",
    "Lantern Cut": "RJ FJ FV VT TR",
    "High shelf": "WA BA BV VT WT",
    "Falls market": "JF FV VT TR CR JC",
    "Arch circuit": "AB BA",
    "Sound shores": "SN NE ME MK CK JC JF FV BV BS",
}
SUMMITS = {"MU": "Crown Summit", "NQ": "Caldera Rim"}
HALF = 2.25
EASE = 12.0  # m of road over which it tilts into a junction's plane


def metres(p):
    return (np.asarray(p) - 300) * a.UNIT


def along(p):
    return np.r_[0, np.cumsum(np.linalg.norm(np.diff(p[:, :2], axis=0), axis=1))]


def region_stretches(key, total_m, roads_by_key=None):
    """Return [[region_name, length_m], ...] for a route, merging consecutive same-region links.

    Length sums match `total_m` so route_regions.snap_stretches_to_nodes and menu map labels
    scale cleanly onto the exported centreline.
    """
    links = RIDES.get(key, key).split()
    raw_lengths = []
    if roads_by_key:
        for link in links:
            road = roads_by_key.get(link)
            if road and len(road["xyz"]) >= 2:
                raw_lengths.append(float(along(np.asarray(road["xyz"]))[-1]))
            else:
                raw_lengths.append(1.0)
    else:
        raw_lengths = [1.0] * len(links)
    span_sum = sum(raw_lengths) or 1.0
    scale = float(total_m) / span_sum
    merged = []
    for link, raw in zip(links, raw_lengths, strict=True):
        region = a.LINK_REGIONS[link]
        dist = raw * scale
        if merged and merged[-1][0] == region:
            merged[-1][1] += dist
        else:
            merged.append([region, dist])
    return [[name, round(dist, 2)] for name, dist in merged]


def ride_info(key, path, roads_by_key=None):
    """Measure the exported centreline in plan metres, including the implicit lap seam."""
    closed = key in RIDES
    p = np.asarray(path)
    if closed:
        p = np.vstack((p, p[0]))
    s = along(p)
    length = s[-1]
    z = p[:, 2]
    gain = np.maximum(np.diff(z), 0).sum()
    # On a linear segment the extrema occur when either window end hits a vertex.
    # Wrap both directions at the lap seam, never at a summit turnaround.
    starts = np.r_[s, s - 50]
    if closed:
        starts %= length
        rise = np.interp((starts + 50) % length, s, z) - np.interp(starts, s, z)
    else:
        starts = starts[(starts >= 0) & (starts <= length - 50)]
        rise = np.interp(starts + 50, s, z) - np.interp(starts, s, z)
    up = max(0.0, rise.max() * 2)
    down = max(0.0, -rise.min() * 2)
    links = RIDES.get(key, key).split()
    cave = "FJ" in links
    sky = "Tunnel (Jade for open sky)" if cave else "Open sky"
    if "AB" in links:
        sky = "Sea arch, no tunnel"
    if "JF" in links:
        sky = "Open falls shelf (no tunnel)"
    return dict(
        key=key,
        title=key if closed else SUMMITS[key],
        closed=closed,
        stretches=region_stretches(key, length, roads_by_key=roads_by_key),
        km=length / 1000,
        ascent_m=gain,
        max_up_50m_pct=up,
        max_down_50m_pct=down,
        cave=cave,
        blurb=f"{sky}. Max 50 m: {up:.1f}% up, {down:.1f}% down.",
        reverse_blurb=f"{sky}. Max 50 m: {down:.1f}% up, {up:.1f}% down.",
    )


class AtlasNetwork(road_network.Network):
    # AB and BA are distinct bidirectional roads. Resolve by link ID, not node pair.
    def steps(self, seq):
        start = node = seq[0]
        steps = []
        for key in seq[1].split():
            i = list(a.edges).index(key)
            assert node in key, (seq, node, key)
            forward = node == key[0]
            node = key[1] if forward else key[0]
            steps.extend(
                self.chain[i] if forward else [(j, not d) for j, d in reversed(self.chain[i])]
            )
        assert node == start
        return steps


# Relative effort at successive shelves, traverses and spurs. Integrate positive
# pitches and normalize the rise, not the grade, so the surveyed endpoints hold.
PITCHES = {
    "NQ": (
        [0, 0.12, 0.24, 0.32, 0.46, 0.54, 0.63, 0.72, 0.81, 0.9, 1],
        [3, 4, 6, 3, 4, 7, 3, 4, 8.7, 4, 3],
    ),
    "FM": (
        [0, 0.08, 0.17, 0.27, 0.32, 0.44, 0.54, 0.65, 0.78, 0.86, 0.94, 1],
        [4, 7, 8, 4, 5, 8, 7, 3, 6, 8, 5, 3],
    ),
    "MU": (
        [
            0,
            0.07,
            0.13,
            0.2,
            0.25,
            0.33,
            0.39,
            0.45,
            0.53,
            0.57,
            0.66,
            0.72,
            0.77,
            0.83,
            0.89,
            0.95,
            1,
        ],
        [6, 8, 10, 7, 5, 10, 9, 6, 9, 10.8, 6, 8, 10, 5, 8, 10.6, 5],
    ),
}


def climb(key, station, start, end):
    knots, weights = PITCHES[key]
    pitch = np.interp(station / station[-1], knots, weights)
    rise = np.r_[0, np.cumsum(np.diff(station) * (pitch[:-1] + pitch[1:]) / 2)]
    return start + (end - start) * rise / rise[-1]


def fit(h, lake):
    smooth = nd.gaussian_filter(h, 12)

    def at(img, p):
        return nd.map_coordinates(img, ((p[:, ::-1] + 30) * a.L).T, order=1)

    graph = {
        "nodes": [dict(id=k, xyz=[*metres([x, y]), z]) for k, (x, y, z) in a.nodes.items()],
        "edges": [],
    }
    for k, (c, p, z) in a.edges.items():
        t = along(p)
        t /= t[-1]
        if c not in (5, 7) and k not in (
            "NS",
            "SN",
            "CR",
            "JC",
            "FM",
            "CK",
            "BS",
            "PS",
            "NE",
            "PN",
            "WA",
            "AB",
        ):
            normal = np.gradient(p, axis=0)[:, ::-1] * [1, -1]
            normal /= np.linalg.norm(normal, axis=1)[:, None]
            delta = normal * np.minimum(np.sin(t * np.pi) * 2, 1)[:, None] * 4
            offsets = np.linspace(-1, 1, 37)[:, None]
            q = (p + offsets[:, :, None] * delta).reshape(-1, 2)
            he = at(smooth, q).reshape(len(offsets), -1)
            cost = (
                abs(he - np.interp(t, np.linspace(0, 1, len(z)), z))
                + offsets**2 * 28
                + np.maximum(9 - he, 0) * 45
                + at(lake, q).reshape(he.shape) * 500
            )
            off = nd.gaussian_filter1d(offsets[cost.argmin(0), 0], 20)
            p = p + delta * off[:, None]
        xy = metres(p)
        xy[[0, -1]] = metres([a.nodes[j][:2] for j in k])
        s = along(xy)
        controls = np.linspace(0, s[-1], len(z))
        if k == "FM":
            controls = np.r_[np.linspace(0, 6960, 7), np.linspace(6960, s[-1], 6)[1:]]
        # Ease vertical breaks over 60 m, with level approaches to every junction.
        d = np.linspace(0, s[-1], round(s[-1]) + 1)
        # Integrate a ramped station speed rather than multiplying the height
        # by a fade (which would double the grade just outside a junction).
        station = np.cumsum(a.sat((np.minimum(d, d[-1] - d) - 35) / 45))
        station *= d[-1] / station[-1]
        profile = np.interp(station, controls, z)
        if k in SUMMITS:
            profile = climb(k, station, z[0], z[-1])
        elif k == "FM":
            up = station <= 6960
            profile[up] = climb(k, station[up], z[0], 465)
        profile = nd.gaussian_filter1d(profile, 15)
        if k == "FM":
            profile += (465 - profile.max()) * np.exp(-(((station - 6960) / 150) ** 2))
        xyz = np.column_stack([*[np.interp(d, s, col) for col in xy.T], profile])
        if k == "PN":
            # Give the low PS road room below Pumice Saddle (formerly a
            # 73 m wall across a 17 m gap). Zero displacement at the strait.
            offset = a.sat(1 - ((d - 825) / 495) ** 2) ** 3
            xyz[:, :2] += offset[:, None] * [65, -32]
        graph["edges"].append(dict(a=k[0], b=k[1], xyz=xyz, bridges=[]))
    seqs = {name: ("S" if name == "Rift traverse" else s[0], s) for name, s in RIDES.items()}
    net = AtlasNetwork(graph, seqs, lambda p: np.zeros(len(p)), half=HALF)
    if net.split:
        raise ValueError(net.split)
    net.build_pads({(i, end): HALF for i in net.edges for end in "ab"})
    lines = {k: e.xyz for k, e in zip(a.edges, net.edges.values(), strict=True)}
    shapes = {}
    for k, line in lines.items():
        shape = LineString(line[:, :2])
        if not shape.is_simple:
            raise ValueError(k)
        for j, other in shapes.items():
            if shape.crosses(other):
                raise ValueError((j, k, shape.intersection(other)))
        shapes[k] = shape
        tangent = np.gradient(line[:, :2], axis=0)
        turn = np.gradient(np.unwrap(np.arctan2(tangent[:, 1], tangent[:, 0])))
        radius = np.linalg.norm(tangent, axis=1) / np.maximum(abs(turn), 1e-8)
        if radius.min() < 10:
            raise ValueError(f"{k}: {radius.min():.2f} m bend radius")
        if at(lake, line[:, :2] / a.UNIT + 300).any():
            raise ValueError(f"{k} enters crater lake")
    return net, lines


def runs(mask):
    return np.flatnonzero(np.diff(np.r_[False, mask, False])).reshape(-1, 2)


def mouth_slopes(net, e):
    """The cross-slope at each point of edge `e` (rise per metre towards road_mesh's `side`): the
    junction's own plane at a mouth, easing out over EASE, so the road's edges meet the pad's."""
    lo, hi = e.span()
    s = np.arange(len(e.xyz), dtype=float)
    ahead = np.gradient(e.xyz[:, :2], axis=0)
    # One-sided at the mouths, as road_mesh has it where a road ends.
    ahead[lo] = e.xyz[lo + 1, :2] - e.xyz[lo, :2]
    ahead[hi] = e.xyz[hi, :2] - e.xyz[hi - 1, :2]
    ahead /= np.linalg.norm(ahead, axis=1)[:, None]
    slope = np.zeros(len(s))
    for node, at in ((e.a, lo), (e.b, hi)):
        if node in net.planes:
            _, gx, gy = net.planes[node]
            near = road_network.smoothstep(EASE, 0.0, abs(s - at))
            slope += near * (gx * ahead[:, 1] - gy * ahead[:, 0])
    return slope


def lap(centre, ends):
    """`centre` (cm) with the `ends` (0, -1) that meet a pad run 3 cm on under it and 2 mm lower:
    edge to edge they leave a hairline crack that a wheel's trace falls through."""
    centre = centre.copy()
    for end in ends:
        on = centre[end, :2] - centre[1 if end == 0 else -2, :2]
        centre[end, :2] += on * 3 / np.linalg.norm(on)
        centre[end, 2] -= 0.2
    return centre


def write(net, lines, out, decks):
    for key, e in zip(lines, net.edges.values(), strict=True):
        lo, hi = e.span()
        # road_mesh lays the tarmac 2 cm under the line it is given.
        centre = e.xyz[lo : hi + 1] * 100 + (0, 0, 2)
        centre = lap(centre, [end for node, end in ((e.a, 0), (e.b, -1)) if node in net.pads])
        slope = mouth_slopes(net, e)[lo : hi + 1]
        for i, piece in enumerate(
            road_mesh.road_pieces(centre, HALF * 100, piece=1000, cross_slope=slope)
        ):
            piece.write(out / f"road_{key}_{i}.gltf")
    painted = []
    for node in net.pads:
        stem = f"road_pad_{node}"
        # Worn and lined as the roads are (road_pieces' default wear is 1).
        net.pad_mesh(node, HALF, [1.0] * len(net.mouths[node]), bank=0, lines=True).write(
            out / f"{stem}.gltf"
        )
        painted.append(stem)
    # climb_world.roads builds these without Nanite, which breaks their painted lines.
    (out / "pads.json").write_text(json.dumps(painted))
    roads = []
    turns = []
    for i, (key, e) in enumerate(zip(lines, net.edges.values(), strict=True)):
        lo, hi = e.span()
        roads.append(
            dict(
                id=i,
                key=key,
                islands=[],
                a=e.a,
                b=e.b,
                xyz=e.xyz[lo : hi + 1].round(5).tolist(),
                cross_slope=mouth_slopes(net, e)[lo : hi + 1].round(5).tolist(),
            )
        )
    for node in net.nodes:
        for i, ei in net.incident(node):
            for j, ej in net.incident(node):
                if i == j:
                    continue
                before = np.asarray(roads[i]["xyz"])[:: 1 if ei == "b" else -1]
                after = np.asarray(roads[j]["xyz"])[:: 1 if ej == "a" else -1]
                turns.append(
                    {
                        "node": node,
                        "from": i,
                        "from_end": ei,
                        "to": j,
                        "to_end": ej,
                        "xyz": net.connector(node, before, after).round(5).tolist(),
                    }
                )
    return dict(
        island=net.routes["All coast"].line.round(5).tolist(),
        routes={k: r.line.round(5).tolist() for k, r in net.routes.items()},
        extra=[p.round(5).tolist() for p in lines.values()],
        decks=decks,
        junctions={
            n: dict(xyz=net.nodes[n].tolist(), plane=net.planes[n], curb=list(p.exterior.coords))
            for n, p in net.pads.items()
        },
        network=dict(
            nodes=[
                dict(id=k, name=a.NODE_NAMES[k], named=True, xyz=p.tolist())
                for k, p in net.nodes.items()
            ],
            roads=roads,
            turns=turns,
        ),
        itineraries=RIDES,
    )
