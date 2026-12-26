"""The hub's roads as one network: a road per graph edge, a paved pad where edges meet, and each
ride's line along them. Used by make_world_level.py.

Until 27 Nov each route was smoothed on its own (50 m rounded corners, then 31 m of smoothing)
and meshed whole, or where it left the routes meshed before it, so each route cut a junction its
own way. The result was three strips in a triangle, two parallel roads 5 m apart (GW_W), a long
tangential merge (MOOR_E), and branch strips that began and ended on top of the main road with
their lines crossing it. Now:

- each edge is smoothed once with its ends pinned to its nodes, and re-aimed so no two roads
  leave a node less than MIN_GAP apart;
- two edges that leave a node side by side share one road until they part, at a new junction;
- each edge is meshed once, from mouth to mouth. A mouth is how far out the edge clears its
  neighbours and the curb return between them: estimated as if the roads ran straight, then
  moved out on the real ones until the curb has rejoined the road's edge (_settle);
- a junction is one pad, the edges' stubs joined with curb returns of CURB_R. It lies on one
  plane, which the edges ease onto, so nothing twists or steps;
- a ride crosses a pad on a Hermite curve from the mouth it comes in by to the one it leaves by,
  so every ride on an edge rides the same road.

Coordinates are metres, x and y as the plan has them, z up.
"""

import itertools
import math

import gltf_writer
import numpy as np
import shapely
from scipy import ndimage
from scipy.spatial import Delaunay, cKDTree
from shapely.geometry import LineString, MultiPoint, Point, Polygon
from shapely.geometry.polygon import orient
from shapely.ops import unary_union

SMOOTH = 31  # m: an edge's xy and z eased over this (as each route's were)
PIN = 30.0  # m from each end over which a smoothed edge is pulled back onto its node
SHIFT_EASE = 401  # m: the ground detail's height shift along an edge, smoothed
SHIFT_PIN = 300.0  # m from a node over which an edge's shift eases to the node's own
SHARED_AT, SHARED_GAP, SHARED_RUN = 40, 10.0, 40  # closer than GAP m at AT m out: one road
MIN_GAP = math.radians(55.0)  # the narrowest angle between two roads leaving a junction
MAX_TURN = math.radians(35.0)  # the most an edge's end is turned to get it
AIM = 95.0  # m over which an edge's end is re-aimed (longer run removes roundabout entry kinks)
CURB_R = 7.5  # m: the curb return's radius between two roads at a junction
ROUND_CURB_R = 4.0  # m: a roundabout's, smooth entry without bulging the ring into a lobe
MOUTH_CLEAR = 0.6  # m between two roads' edges at the nearer one's mouth, at least
MOUTH_PAD = 1.5  # m of straight stub past the curb return
MOUTH_MIN, MOUTH_MAX = 9, 44  # m, by the straight roads' estimate
SETTLE_MAX = 90  # m: the furthest a mouth is moved out for its kerb to rejoin its road
MOUTH_REACH = 40  # m of road past a mouth searched for a kerb that hasn't rejoined it
MOUTH_LAID = 12  # m of road past a mouth a pad is laid with, then cut off
KERB_OFF = 0.002  # m a kerb may stand off the road's edge at a mouth
PLANE_OUT = 30.0  # m past a mouth: where an edge's height sets its junction's plane
PLANE_EASE = 35.0  # m past a mouth over which an edge leaves the plane for its own grade
MAX_TILT = 0.08  # a junction plane's steepest grade
ROUND_DEFLECT = 0.42  # radians round a ring from where a leg points to where it joins it
SWEPT_CLEAR = 0.3  # m of tarmac kept beyond a ride's path across a junction, past half a road
ROUND_MOUTH = 28.0  # m from a roundabout's middle to its mouths, at least
MAX_MOVE = math.radians(150.0)  # a sharper turn between two roads is a U-turn: not paved for
PAD_TAPER = 4.0  # m from a mouth over which a pad widens from the road's width by SWEPT_CLEAR
LINE_BAND = 0.6  # m in from a pad's curb: its own row of vertices, so the edge line is drawn true
STUB = 3  # m of each road's own width kept inside its mouth on a pad


def smoothstep(e0, e1, x):
    t = np.clip((np.asarray(x, float) - e0) / (e1 - e0), 0.0, 1.0)
    return t * t * (3 - 2 * t)


def resample(p):
    """`p` ((n, k), x and y first) a metre apart along x, y, ends kept."""
    seg = np.hypot(*np.diff(p[:, :2], axis=0).T)
    s = np.r_[0.0, np.cumsum(seg)]
    t = np.linspace(0.0, s[-1], max(round(s[-1]), 1) + 1)
    return np.column_stack([np.interp(t, s, p[:, k]) for k in range(p.shape[1])])


def hermite(p0, t0, p1, t1, count):
    """`count` points from p0 to p1 (both included) on a cubic leaving p0 along t0 and arriving
    at p1 along t1 (unit tangents, scaled to the chord)."""
    u = np.linspace(0, 1, count)[:, None]
    chord = float(np.hypot(*(p1 - p0)))
    h00, h10 = 2 * u**3 - 3 * u**2 + 1, u**3 - 2 * u**2 + u
    h01, h11 = -2 * u**3 + 3 * u**2, u**3 - u**2
    return h00 * p0 + h10 * t0 * chord + h01 * p1 + h11 * t1 * chord


def unit(v):
    return v / max(float(np.hypot(*v)), 1e-9)


def side_at(p, k):
    """road_mesh's side vector at point k of a run `p` that starts or ends there: the one-sided
    difference into the run, (dy, -dx) of travel. Its sign doesn't matter to a mouth."""
    a, b = (p[k], p[k + 1]) if k + 1 < len(p) else (p[k - 1], p[k])
    d = unit(b[:2] - a[:2])
    return np.array([d[1], -d[0]])


class Edge:
    """A road between two nodes: `xyz` (n, 3) a metre apart from `a` to `b`, `bridge` a mask
    per point, and `mouth` the metres from each end ("a", "b") where its own mesh starts."""

    def __init__(self, eid, a, b, xyz, bridge):
        self.id, self.a, self.b = eid, a, b
        self.xyz, self.bridge = xyz, bridge
        self.mouth = {"a": 0, "b": 0}
        self.lead = {"a": 0, "b": 0}  # how far in a path across a junction keeps to it

    def from_node(self, end):
        return self.xyz if end == "a" else self.xyz[::-1]

    def bridge_from(self, end):
        return self.bridge if end == "a" else self.bridge[::-1]

    def set_from_node(self, end, pts):
        self.xyz = pts if end == "a" else pts[::-1]

    def span(self):
        """The (first, last) indices of its own mesh."""
        return self.mouth["a"], len(self.xyz) - 1 - self.mouth["b"]


class Route:
    """A ride's closed line a metre apart: `line` (n, 3), `bridge` a mask, and per point the
    edge it's on (`edge`, -1 on a junction) and that edge's point index (`at`)."""

    def __init__(self, line, bridge, edge, at):
        self.line, self.bridge, self.edge, self.at = line, bridge, edge, at


def fork_id(node, taken):
    """The junction where two of `node`'s roads part. Saved and shared routes keep these ids, so
    they mustn't follow the roads' order in make_chain (the game's RouteGraph.h knows the old
    numbered names). A second fork off one node is numbered in the order found."""
    name, n = f"{node}_FORK", 2
    while name in taken:
        name, n = f"{node}_FORK{n}", n + 1
    return name


class Network:
    """The roads from make_chain's graph.json. `sequences` is {route key: [node id, ...]}
    (closed: first equals last), `shift(xy)` the ground detail's height (m) at points, which
    the edges take on smoothed, and `rounds` {node id: ring radius m} the roundabouts."""

    def __init__(self, graph, sequences, shift, rounds=None, half=1.75):
        self.half = half
        self.rounds = dict(rounds or {})
        self.nodes = {n["id"]: np.array(n["xyz"], float) for n in graph["nodes"]}
        self.edges, self.chain = {}, {}
        for i, e in enumerate(graph["edges"]):
            p = np.asarray(e["xyz"], float)
            on = np.zeros(len(p))
            for a, b in e["bridges"]:
                on[a : b + 1] = 1.0
            fine = resample(np.column_stack([p, on]))
            self.edges[i] = Edge(i, e["a"], e["b"], fine[:, :3], fine[:, 3] > 0.5)
            self.chain[i] = [(i, True)]
        self.pairs = {(e["a"], e["b"]): i for i, e in enumerate(graph["edges"])}
        self.split = []
        self.swept = {}  # node: [(n, 2) connector xy], the rides' paths across it
        self._share()
        self._smooth(shift)
        self._aim()
        self._mouths(sequences.values())
        self._planes()
        self.routes = {key: self._route(seq) for key, seq in sequences.items()}
        self.pads = {}

    # The graph.

    def incident(self, node):
        out = []
        for e in self.edges.values():
            if e.a == node:
                out.append((e.id, "a"))
            if e.b == node:
                out.append((e.id, "b"))
        return out

    def degree(self, node):
        return len(self.incident(node))

    def other(self, eid, end):
        e = self.edges[eid]
        return e.b if end == "a" else e.a

    def _replace(self, old, parts):
        """Every chain's (old, forward) becomes `parts`, given a to b of old."""
        back = [(eid, not fwd) for eid, fwd in reversed(parts)]
        for key, chain in self.chain.items():
            out = []
            for eid, fwd in chain:
                out += (parts if fwd else back) if eid == old else [(eid, fwd)]
            self.chain[key] = out

    def _share(self):
        """Two edges leaving a node side by side (under SHARED_GAP apart SHARED_AT m out) are one
        road until they part for good: the longer keeps it, split there at a new node, and the
        other starts from that node."""
        for _ in range(6):
            found = None
            for node in self.nodes:
                inc = self.incident(node)
                for x in range(len(inc)):
                    for y in range(x + 1, len(inc)):
                        found = found or self._shared_pair(node, inc[x], inc[y])
            if not found:
                return
            node, (i, ei), (j, ej), k, kq = found
            P, Q = self.edges[i].from_node(ei), self.edges[j].from_node(ej)
            PB, QB = self.edges[i].bridge_from(ei), self.edges[j].bridge_from(ej)
            new = fork_id(node, self.nodes)
            self.nodes[new] = P[k].copy()
            nid = max(self.edges) + 1
            ia, ib, jn = nid, nid + 1, nid + 2
            self.edges[ia] = Edge(ia, node, new, P[: k + 1].copy(), PB[: k + 1].copy())
            self.edges[ib] = Edge(ib, new, self.other(i, ei), P[k:].copy(), PB[k:].copy())
            q = np.vstack([P[k : k + 1], Q[kq:]])
            # Ease Q[kq:]'s height smoothly from P[k, 2] so a vertical gap where two edges split
            # never turns into a 40-50% wall at the junction mouth (e.g. VAEL_W_21, MOOR_S_13).
            dz_split = float(P[k, 2] - Q[kq, 2])
            if abs(dz_split) > 0.5 and len(q) > 2:
                ds_q = np.r_[0.0, np.cumsum(np.hypot(np.diff(q[:, 0]), np.diff(q[:, 1])))]
                ease_q = max(80.0, min(float(ds_q[-1]) * 0.45, abs(dz_split) / 0.04))
                q[1:, 2] += dz_split * smoothstep(ease_q, 0.0, ds_q[1:])
            qb = np.r_[False, QB[kq:]]
            fine = resample(np.column_stack([q, qb]))
            self.edges[jn] = Edge(jn, new, self.other(j, ej), fine[:, :3], fine[:, 3] > 0.5)
            # In each old edge's own a-to-b direction.
            pi = [(ia, True), (ib, True)] if ei == "a" else [(ib, False), (ia, False)]
            pj = [(ia, True), (jn, True)] if ej == "a" else [(jn, False), (ia, False)]
            self._replace(i, pi)
            self._replace(j, pj)
            del self.edges[i], self.edges[j]
            self.split.append((node, new, round(k)))
            print(f"road_network: {node} edges {i} and {j} share {k} m, split at {new}", flush=True)

    def _shared_pair(self, node, end_i, end_j):
        (i, ei), (j, ej) = end_i, end_j
        if len(self.edges[i].xyz) < len(self.edges[j].xyz):
            (i, ei), (j, ej) = (j, ej), (i, ei)
        P, Q = self.edges[i].from_node(ei), self.edges[j].from_node(ej)
        if min(len(P), len(Q)) < SHARED_AT + SHARED_RUN + 20:
            return None
        d, near = cKDTree(Q[:, :2]).query(P[:, :2])
        if d[SHARED_AT] >= SHARED_GAP:
            return None
        apart = d > SHARED_GAP
        for k in range(SHARED_AT, len(P) - SHARED_RUN - 10):
            if apart[k : k + SHARED_RUN].all():
                kq = int(near[k]) + 10
                if kq >= len(Q) - 20:
                    return None
                return node, (i, ei), (j, ej), k, kq
        return None

    # The edges' lines.

    def _smooth(self, shift):
        """Each edge's xy and z eased over SMOOTH m with its ends kept on its nodes; its heights
        moved by the ground's detail (smoothed over SHIFT_EASE m), the same at a node for all."""
        ends = {}
        for e in self.edges.values():
            xy = e.xyz[:, :2]
            n = len(xy)
            sm = ndimage.uniform_filter1d(xy, min(SMOOTH, n), axis=0, mode="nearest")
            s = np.arange(n, dtype=float)
            wa = np.clip(1 - s / PIN, 0, 1)[:, None]
            sm += (xy[0] - sm[0]) * wa + (xy[-1] - sm[-1]) * wa[::-1]
            e.xyz[:, :2] = sm
            sh = ndimage.uniform_filter1d(shift(sm), min(SHIFT_EASE, n), mode="nearest")
            e.shift = sh
            ends.setdefault(e.a, []).append(sh[0])
            ends.setdefault(e.b, []).append(sh[-1])
        node_shift = {k: float(np.mean(v)) for k, v in ends.items()}
        for k, v in self.nodes.items():
            v[2] = max(v[2] + node_shift.get(k, 0.0), 3.0)
        for e in self.edges.values():
            n = len(e.xyz)
            s = np.arange(n, dtype=float)
            span = min(SHIFT_PIN, (n - 1) / 2)
            wa = np.clip(1 - s / span, 0, 1)
            sh = e.shift + (node_shift[e.a] - e.shift[0]) * wa
            sh += (node_shift[e.b] - e.shift[-1]) * wa[::-1]
            z = np.maximum(e.xyz[:, 2] + sh, 3.0)
            z = ndimage.uniform_filter1d(z, min(SMOOTH, n), mode="nearest")
            pin = np.clip(1 - s / PIN, 0, 1)
            z += (self.nodes[e.a][2] - z[0]) * pin + (self.nodes[e.b][2] - z[-1]) * pin[::-1]
            e.xyz[:, 2] = z
            del e.shift

    def _aim(self):
        """Each edge's end turned (by MAX_TURN at most, over AIM m) so that no two leave a
        junction under MIN_GAP apart; at a plain bend (two edges) the two ends line up."""
        for node in self.nodes:
            inc = self.incident(node)
            if len(inc) < 2:
                continue
            pts = [self.edges[i].from_node(end) for i, end in inc]
            th = np.array([math.atan2(*(p[min(25, len(p) - 1), :2] - p[0, :2])[::-1]) for p in pts])
            want = th.copy()
            if len(inc) == 2:
                mean = math.atan2(
                    math.sin(th[0]) - math.sin(th[1]), math.cos(th[0]) - math.cos(th[1])
                )
                want = np.array([mean, mean + math.pi])
            else:
                for _ in range(400):
                    order = np.argsort(want % (2 * math.pi))
                    moved = False
                    for a, b in zip(order, np.roll(order, -1), strict=True):
                        gap = (want[b] - want[a]) % (2 * math.pi)
                        if gap < MIN_GAP - 1e-3:
                            push = (MIN_GAP - gap) / 4
                            want[a] -= push
                            want[b] += push
                            moved = True
                    want = th + np.clip(want - th, -MAX_TURN, MAX_TURN)
                    if not moved:
                        break
            for (i, end), p, t, w in zip(inc, pts, th, want, strict=True):
                if abs(w - t) < math.radians(1.0):
                    continue
                p = p.copy()
                k = int(min(AIM, (len(p) - 1) / 3))
                t1 = unit(p[min(k + 3, len(p) - 1), :2] - p[max(k - 3, 0), :2])
                d0 = np.array([math.cos(w), math.sin(w)])
                p[: k + 1, :2] = hermite(p[0, :2], d0, p[k, :2], t1, k + 1)
                self.edges[i].set_from_node(end, p)
        for e in self.edges.values():
            fine = resample(np.column_stack([e.xyz, e.bridge]))
            e.xyz, e.bridge = fine[:, :3], fine[:, 3] > 0.5

    def _mouths(self, sequences=()):
        """Each edge's mouth at a junction: past the curb returns to its neighbours either side
        ((half + CURB_R) / tan(gap / 2) out, plus MOUTH_PAD) and past where any other road comes
        within two halves and MOUTH_CLEAR of it. A plain bend has none."""
        need = 2 * self.half + MOUTH_CLEAR
        ridden = self._ridden(sequences)
        for node in self.nodes:
            inc = self.incident(node)
            if len(inc) < 3:
                continue
            pts = [self.edges[i].from_node(end) for i, end in inc]
            th = np.array([math.atan2(*(p[min(15, len(p) - 1), :2] - p[0, :2])[::-1]) for p in pts])
            order = list(np.argsort(th))
            for x, ((i, end), p) in enumerate(zip(inc, pts, strict=True)):
                at = order.index(x)
                gaps = [
                    (th[order[(at + 1) % len(order)]] - th[x]) % (2 * math.pi),
                    (th[x] - th[order[at - 1]]) % (2 * math.pi),
                ]
                fillet = max(
                    (self.half + CURB_R) / math.tan(min(g, math.radians(179)) / 2) for g in gaps
                )
                others = np.vstack([q[:150, :2] for y, q in enumerate(pts) if y != x])
                d, _ = cKDTree(others).query(p[: MOUTH_MAX + 60, :2])
                close = np.flatnonzero(d < need)
                clear = (close.max() + 1) if len(close) else 0
                r = max(fillet, clear) + MOUTH_PAD
                if node in self.rounds:
                    r = max(r, ROUND_MOUTH)
                r = min(max(r, MOUTH_MIN), MOUTH_MAX, (len(p) - 1) * 0.4)
                self.edges[i].mouth[end] = self.edges[i].lead[end] = math.ceil(r)
            self._settle(node, inc, ridden.get(node, ()))

    def _ridden(self, sequences):
        """{node: {((edge id, end) in, (edge id, end) out)}}: the ways the rides cross it."""
        out = {}
        for seq in sequences:
            steps = self.steps(seq)
            for (i, fi), (j, fj) in zip(steps, steps[1:] + steps[:1], strict=True):
                node = self.edges[i].b if fi else self.edges[i].a
                out.setdefault(node, set()).add(((i, "b" if fi else "a"), (j, "a" if fj else "b")))
        return out

    def _settle(self, node, inc, ridden):
        """The estimate above runs the roads straight from their first 15 m; on a road that bends,
        its mouth cut the curb return short and left a corner in the kerb. So the pad is laid
        with each road carried on past its mouth, and a mouth is moved out until no curb return
        reaches past it: the kerb has then rejoined the road's edge, along it."""
        h = self.half
        halves = {(i, end): h for i, end in inc}
        for _ in range(12):
            swept = [self._path(node, *way) for way in sorted(ridden)]
            pad = self._pad_shape(node, halves, PAD_TAPER, swept, MOUTH_REACH)[0]
            moved = False
            for i, end in inc:
                p, r = self.edges[i].from_node(end), self.edges[i].mouth[end]
                limit = int(min(SETTLE_MAX, (len(p) - 1) * 0.4))
                k = np.arange(r, min(r + MOUTH_REACH - 2, len(p) - 2))
                if r >= limit or not len(k):
                    continue
                sd = np.array([_across(p, j) for j in k])
                out = np.zeros(len(k), bool)
                for sign in (-1, 1):
                    q = p[k, :2] + sign * (h + KERB_OFF) * sd
                    out |= shapely.contains_xy(pad, q[:, 0], q[:, 1])
                # The run of filled edge from the mouth on: a road met again further out isn't it.
                run = len(k) if out.all() else int(np.argmin(out))
                if run:
                    self.edges[i].mouth[end] = min(r + run + 1, limit)
                    moved = True
            if not moved:
                return

    def _planes(self):
        """Each junction's plane, (z0, gx, gy) about its node: the least-squares fit to its
        edges' heights PLANE_OUT m past their mouths, tilted MAX_TILT at most (a roundabout's is
        level). Each edge lies on it to its mouth and eases off it over PLANE_EASE m."""
        self.planes = {}
        for node, c in self.nodes.items():
            inc = self.incident(node)
            if len(inc) < 3:
                continue
            rows = []
            for i, end in inc:
                p = self.edges[i].from_node(end)
                k = min(self.edges[i].mouth[end] + int(PLANE_OUT), len(p) - 1)
                rows.append(p[k])
            rows = np.array(rows)
            dx, dy = rows[:, 0] - c[0], rows[:, 1] - c[1]
            if node in self.rounds:
                g = np.zeros(2)
            else:
                a = np.column_stack([np.ones(len(rows)), dx, dy])
                g = np.linalg.lstsq(a, rows[:, 2], rcond=None)[0][1:]
                steep = float(np.hypot(*g))
                if steep > MAX_TILT:
                    g *= MAX_TILT / steep
            z0 = float(np.mean(rows[:, 2] - g[0] * dx - g[1] * dy))
            self.planes[node] = (z0, float(g[0]), float(g[1]))
            c[2] = z0
            for i, end in inc:
                e = self.edges[i]
                p = e.from_node(end).copy()
                s = np.arange(len(p), dtype=float)
                m = e.mouth[end]
                pz = self.plane_z(node, p[:, 0], p[:, 1])
                dz_m = abs(float(pz[min(m, len(p) - 1)] - p[min(m, len(p) - 1), 2]))
                ease = max(PLANE_EASE, min(float(len(p) - 1 - m) * 0.45, dz_m / 0.045))
                w = smoothstep(m + ease, m, s)
                p[:, 2] = w * pz + (1 - w) * p[:, 2]
                e.set_from_node(end, p)

    def plane_z(self, node, x, y):
        z0, gx, gy = self.planes[node]
        c = self.nodes[node]
        return z0 + gx * (np.asarray(x) - c[0]) + gy * (np.asarray(y) - c[1])

    # The rides.

    def steps(self, seq):
        """A closed node sequence as [(edge id, forward)]."""
        out = []
        for a, b in itertools.pairwise(seq):
            if (a, b) in self.pairs:
                out += self.chain[self.pairs[(a, b)]]
            else:
                out += [(eid, not fwd) for eid, fwd in reversed(self.chain[self.pairs[(b, a)]])]
        # Where _share() split two roads' common approach off as a stub to their old node, a ride
        # through that node would go up the stub and straight back: a U-turn on the spot (the
        # user, 1 Dec: "a 180 at the top of the coast climb near Greenwood", at GW_W). Skip it.
        # Only such stubs: a ride may mean to go out and back along a whole road (Twin Peaks
        # leaves and comes home over VAEL_S-VAEL_W).
        ends = {frozenset((node, new)) for node, new, _k in self.split}
        stubs = {eid for eid, e in self.edges.items() if frozenset((e.a, e.b)) in ends}
        done = False
        while not done and len(out) > 2:
            done = True
            for n in range(len(out)):
                (e0, f0), (e1, f1) = out[n], out[(n + 1) % len(out)]
                if e0 == e1 and f0 != f1 and e0 in stubs:
                    drop = {n, (n + 1) % len(out)}
                    out = [step for k, step in enumerate(out) if k not in drop]
                    done = False
                    break
        return out

    def _route(self, seq):
        """A ride along `seq`: each edge's own road between its mouths, joined across each
        junction by connector()."""
        steps = self.steps(seq)
        pieces = []  # (xyz, bridge, edge, at)
        for eid, fwd in steps:
            e = self.edges[eid]
            k0, k1 = e.span()
            idx = np.arange(k0, k1 + 1) if fwd else np.arange(k1, k0 - 1, -1)
            pieces.append((e.xyz[idx], e.bridge[idx], np.full(len(idx), eid), idx.astype(float)))
        out = []
        for n, (eid, fwd) in enumerate(steps):
            here = pieces[n]
            out.append(here)
            nxt = pieces[(n + 1) % len(pieces)]
            node = self.edges[eid].b if fwd else self.edges[eid].a
            conn = self.connector(node, here[0], nxt[0])
            if len(conn):
                m = len(conn)
                out.append((conn, np.zeros(m, bool), np.full(m, -1), np.zeros(m)))
        xyz = np.vstack([p[0] for p in out])
        br = np.concatenate([p[1] for p in out])
        edge = np.concatenate([p[2] for p in out])
        at = np.concatenate([p[3] for p in out])
        # A metre apart, closed; each point keeps its nearest source point's edge and index.
        loop = np.vstack([xyz, xyz[:1]])
        seg = np.hypot(*np.diff(loop[:, :2], axis=0).T)
        s = np.r_[0.0, np.cumsum(seg)]
        t = np.arange(0, s[-1] - 0.5, 1.0)
        line = np.column_stack([np.interp(t, s, loop[:, k]) for k in range(3)])
        src = np.clip(np.searchsorted(s, t, side="right") - 1, 0, len(xyz) - 1)
        nearer = (src + 1 < len(xyz)) & (np.interp(t, s, np.arange(len(s))) - src > 0.5)
        src = np.where(nearer, src + 1, src) % len(xyz)
        bridge = np.interp(t, s, np.r_[br, br[:1]].astype(float)) > 0.5
        return Route(line, bridge, edge[src].astype(int), at[src])

    def connector(self, node, before, after):
        """The ride across `node` from the end of `before` ((n, 3), arriving) to the start of
        `after` (leaving), ends excluded; none at a plain bend. Round a roundabout's ring the
        way right-hand traffic does (the island on the rider's left), else a Hermite."""
        m0, m1 = before[-1], after[0]
        if np.hypot(*(m1[:2] - m0[:2])) < 0.5:
            return np.zeros((0, 3))
        xy = self._path(node, self._mouth_at(node, m0[:2]), self._mouth_at(node, m1[:2]))
        self.swept.setdefault(node, []).append(xy)
        xy = xy[1:-1]
        return np.column_stack([xy, self.plane_z(node, xy[:, 0], xy[:, 1])])

    def _mouth_at(self, node, q):
        """The (edge id, end) whose mouth at `node` is nearest `q`."""

        def off(way):
            e = self.edges[way[0]]
            return float(np.hypot(*(e.from_node(way[1])[e.mouth[way[1]], :2] - q)))

        return min(self.incident(node), key=off)

    def _cross(self, node, way_in, way_out):
        """Where a path across `node` leaves the road `way_in` ((edge id, end)) and joins
        `way_out`: each road's point `lead` m out and the heading there."""
        out = []
        for (i, end), sign in ((way_in, 1.0), (way_out, -1.0)):
            p, k = self.edges[i].from_node(end), self.edges[i].lead[end]
            out += [p[k, :2], sign * _into(p, k)]
        return out

    def _path(self, node, way_in, way_out):
        """A path across `node` in xy, from one road's mouth to another's: along its road in to
        its `lead`, over (round a roundabout's ring, else a Hermite), and out along the other.
        A mouth moved out on a bend so leaves the crossing as it was, and on its road."""
        p0, t0, p1, t1 = self._cross(node, way_in, way_out)
        if node in self.rounds:
            over = self._ring_connector(node, p0, t0, p1, t1)
        else:
            chord = float(np.hypot(*(p1 - p0)))
            over = hermite(p0, t0, p1, t1, max(int(chord * 1.5), 3))
        legs = []
        for i, end in (way_in, way_out):
            e = self.edges[i]
            legs.append(e.from_node(end)[e.lead[end] : e.mouth[end] + 1, :2])
        return np.vstack([legs[0][:0:-1], over, legs[1][1:]])

    def _ring_connector(self, node, p0, t0, p1, t1):
        c, r = self.nodes[node][:2], self.rounds[node]
        a0 = math.atan2(p0[1] - c[1], p0[0] - c[0])
        a1 = math.atan2(p1[1] - c[1], p1[0] - c[0])
        sweep = (a0 - a1) % (2 * np.pi)  # round the falling way
        deflect = min(ROUND_DEFLECT, max(sweep - 0.3, 0.0) / 2)
        e0, e1 = a0 - deflect, a0 - sweep + deflect

        def on(a):
            return c + r * np.array([math.cos(a), math.sin(a)])

        def tangent(a):
            return np.array([math.sin(a), -math.cos(a)])

        leg0 = float(np.hypot(*(on(e0) - p0)))
        leg1 = float(np.hypot(*(on(e1) - p1)))
        into = hermite(p0, t0, on(e0), tangent(e0), max(int(leg0 * 1.5), 3))
        angles = np.linspace(e0, e1, max(int((e0 - e1) * r * 1.5), 2))
        arc = c + r * np.column_stack([np.cos(angles), np.sin(angles)])
        out = hermite(on(e1), tangent(e1), p1, t1, max(int(leg1 * 1.5), 3))
        return np.vstack([into, arc[1:-1], out])

    # The junction pads.

    def build_pads(self, halves, taper=PAD_TAPER):
        """Each junction's pad, a Polygon, laid out as a real junction's are from the paths
        through it: for every turn from one road to another (U-turns past MAX_MOVE aside) and
        every ride's path across it, a Hermite from mouth to mouth, half a road and SWEPT_CLEAR
        either side, so wheels on a sharp turn stay on the tarmac; plus STUB m of each road
        inside its mouth. These are joined by curb returns of CURB_R (a morphological closing)
        and a roundabout's island is cut out. A road with no turn to make (or a roundabout)
        keeps its whole stub to the node and the node's disc, so the pad never parts.
        `halves`[(edge id, end)] is each road's half width. Also each mouth's (edge id, end,
        left corner, right corner). `taper` is _ribbon's; the ground is laid for a taper of 0."""
        self.pads, self.mouths = {}, {}
        for node in self.nodes:
            if self.degree(node) < 3:
                continue
            swept = self.swept.get(node, [])
            # Each road a little past its mouth too, so the curb returns are laid against it.
            pad, mouths = self._pad_shape(node, halves, taper, swept, MOUTH_LAID)
            # Then nothing past a mouth's line within the road's width: the road's mesh is there.
            for i, end, _, _ in mouths:
                h, p, r = halves[(i, end)], self.edges[i].from_node(end), self.edges[i].mouth[end]
                k = np.arange(r, min(r + MOUTH_LAID + 2, len(p)))
                sd = np.array([_across(p, j) for j in k]) * (h + 0.35)
                sd[0] = side_at(p, r) * (h + 0.35)
                beyond = np.vstack([p[k, :2] - sd, (p[k, :2] + sd)[::-1]])
                pad = pad.difference(Polygon(beyond).buffer(0))
            if pad.geom_type != "Polygon":
                pad = max(pad.geoms, key=lambda g: g.area)
            self.pads[node] = _snap(orient(pad, 1.0), mouths)
            self.mouths[node] = mouths
        return self.pads

    def _pad_shape(self, node, halves, taper, swept, reach=0):
        """build_pads' pad at `node` before it's cut at its mouths, and the mouths. `reach` m of
        each road past its mouth are laid too, for _settle."""
        inc = self.incident(node)
        c = self.nodes[node]
        hs = [halves[(i, end)] for i, end in inc]
        pts = [self.edges[i].from_node(end) for i, end in inc]
        rs = [self.edges[i].mouth[end] for i, end in inc]
        parts, turns = [], [0] * len(inc)
        for x in range(len(inc)):
            for y in range(x + 1, len(inc)):
                _, t0, _, t1 = self._cross(node, inc[x], inc[y])
                if math.acos(float(np.clip(np.dot(t0, t1), -1, 1))) > MAX_MOVE:
                    continue
                xy = self._path(node, inc[x], inc[y])
                parts.append(_ribbon(xy, (hs[x], hs[y]), taper))
                turns[x] += 1
                turns[y] += 1
        whole = node in self.rounds or min(turns) == 0
        if whole:
            parts.append(Point(c[:2]).buffer(min(hs), quad_segs=16))
        mouths = []
        for x, ((i, end), h, p, r) in enumerate(zip(inc, hs, pts, rs, strict=True)):
            k0 = 0 if (whole and (turns[x] == 0 or node in self.rounds)) else max(r - STUB, 0)
            left, right = [], []
            for k in range(k0, min(r + reach, len(p) - 1) + 1):
                sd = side_at(p, k) if k in (k0, r) or k + 1 >= len(p) else _across(p, k)
                left.append(p[k, :2] - sd * h)
                right.append(p[k, :2] + sd * h)
            parts.append(Polygon(np.vstack([left, right[::-1]])).buffer(0))
            mouths.append((i, end, left[r - k0], right[r - k0]))
        if node in self.rounds:
            parts.append(Point(c[:2]).buffer(self.rounds[node] + max(hs), quad_segs=64))
        for xy in swept:
            # As wide at each end as the road it comes from there (a path is narrower).
            ends = [hs[inc.index(self._mouth_at(node, xy[k]))] for k in (0, -1)]
            parts.append(_ribbon(xy, ends, taper))
        pad = unary_union(parts)
        cr = ROUND_CURB_R if node in self.rounds else CURB_R
        pad = pad.buffer(cr, quad_segs=32).buffer(-cr, quad_segs=32)
        if node in self.rounds:
            island = self.rounds[node] - max(hs) - 0.4
            pad = pad.difference(Point(c[:2]).buffer(island, quad_segs=64))
        return pad, mouths

    def pad_mesh(self, node, half, wear, sink=0.0, bank=80.0, spread=2.4, lines=False):
        """The pad at `node` as a glTF mesh in cm, like road_mesh's: UV u across (half at the
        curb, falling to 0 half a road in) and v the y in m; vertex colour (wear, 0, no lines).
        `wear` is each mouth's, in self.mouths' order, eased from one to the next. With `lines`
        the road material draws the pad's edge lines as it does the roads': by u, the same way in
        from every curb, so they meet the roads' own at each mouth, wear alike, and end where a
        road without them joins. u then stops short of 0, where the material has its centre line
        (that is junction_markings' to draw). A skirt and earth bank run round its curbs, as
        road_mesh.section's do; `sink` cm lowers it all (a path's)."""
        pad, mouths = self.pads[node], self.mouths[node]
        segs = [(np.asarray(a), np.asarray(b)) for _, _, a, b in mouths]
        rings = [np.asarray(pad.exterior.coords)[:-1]]
        rings += [np.asarray(r.coords)[:-1] for r in pad.interiors]
        bound, curb_pts, curb_rings = [], [], []
        for ring in rings:
            pts, is_curb = _densify(ring, segs)
            bound.append(pts)
            curb_rings.append((pts, is_curb))
            for k in range(len(pts)):
                if is_curb[k]:
                    a, b = pts[k], pts[(k + 1) % len(pts)]
                    m = max(math.ceil(np.hypot(*(b - a)) / 0.1), 1)
                    # Both ends: a mouth's corner is the last of a curb, and without it the edge
                    # line stepped 0.1 m out there.
                    curb_pts.append(a + (b - a) * np.linspace(0, 1, m + 1)[:, None])
        bound_xy = np.vstack(bound)
        inner = pad.buffer(-LINE_BAND - 0.2 if lines else -0.35)
        x0, y0, x1, y1 = pad.bounds
        gx, gy = np.meshgrid(np.arange(x0, x1, 1.0), np.arange(y0, y1, 1.0))
        grid = np.column_stack([gx.ravel(), gy.ravel()])
        grid = grid[shapely.contains_xy(inner, grid[:, 0], grid[:, 1])]
        band = _band(pad, mouths, LINE_BAND) if lines else np.zeros((0, 2))
        xy = np.vstack([bound_xy, band, grid])
        tri = Delaunay(xy).simplices
        cen = xy[tri].mean(axis=1)
        tri = tri[shapely.contains_xy(pad, cen[:, 0], cen[:, 1])]
        d, _ = cKDTree(np.vstack(curb_pts)).query(xy)
        z = self.plane_z(node, xy[:, 0], xy[:, 1]) * 100 - sink
        mesh = gltf_writer.Mesh()
        part = mesh.part("Road")
        # Each mouth's own wear at its line (the edge lines fade by it), a mean of them between.
        lines_at = shapely.linestrings([np.stack(q) for q in segs])
        gap = shapely.distance(lines_at[:, None], shapely.points(xy)[None])
        near = 1.0 / np.maximum(gap, 0.01) ** 2
        worn = (near * np.reshape(wear, (-1, 1))).sum(0) / near.sum(0)
        no_line = 0.0 if lines else 1.0
        least = 0.1 if lines else 0.0
        ids = [
            part.vertex(
                (float(px * 100), float(py * 100), float(pz)),
                (0, 0, 1),
                (float(max(half - dd, least)), float(py)),
                (float(w), 0.0, no_line, 1.0),
            )
            for (px, py), pz, dd, w in zip(xy, z, d, worn, strict=True)
        ]
        for a, b, c in tri:
            _triangle(part, xy, ids, a, b, c)
        # The skirt and bank, per curb vertex out along its averaged outward normal.
        rows = ((0.20, 10.0), (0.20 + bank * spread / 100, 10.0 + bank))
        base = 0
        for pts, is_curb in curb_rings:
            n = len(pts)
            seg_n = np.zeros((n, 2))
            for k in range(n):
                d2 = pts[(k + 1) % n] - pts[k]
                seg_n[k] = unit(np.array([d2[1], -d2[0]]))  # outward: right of a CCW exterior
            out_ids = {}
            for k in range(n):
                if not (is_curb[k] or is_curb[k - 1]):
                    continue
                nrm = (seg_n[k] if is_curb[k] else 0) + (seg_n[k - 1] if is_curb[k - 1] else 0)
                nrm = unit(nrm)
                zk = z[base + k]
                out_ids[k] = []
                for off, drop in rows:
                    q = pts[k] + nrm * off
                    out_ids[k].append(
                        (
                            part.vertex(
                                (float(q[0] * 100), float(q[1] * 100), float(zk - drop)),
                                (0, 0, 1),
                                (half + off, float(q[1])),
                                (float(worn[base + k]), 0.0, no_line, 1.0),
                            ),
                            q,
                        )
                    )
            for k in range(n):
                if not is_curb[k]:
                    continue
                k1 = (k + 1) % n
                ring_ids = [(ids[base + k], pts[k])] + out_ids[k]
                ring_ids1 = [(ids[base + k1], pts[k1])] + out_ids[k1]
                for j in range(len(rows)):
                    (a, pa), (b, pb) = ring_ids[j], ring_ids[j + 1]
                    (c, pc), (e, pe) = ring_ids1[j + 1], ring_ids1[j]
                    _quad(part, (a, pa), (b, pb), (c, pc), (e, pe))
            base += n
        return mesh

    def report(self):
        """One line per junction: its degree, mouths and plane."""
        for node in sorted(self.planes):
            inc = self.incident(node)
            ms = [self.edges[i].mouth[end] for i, end in inc]
            _z0, gx, gy = self.planes[node]
            print(
                f"junction {node}: {len(inc)} roads, mouths {ms} m, grade "
                f"{math.hypot(gx, gy) * 100:.1f}%",
                flush=True,
            )


def _ribbon(xy, half, taper=PAD_TAPER):
    """The tarmac along a way across a pad, `half` m either side and SWEPT_CLEAR more past
    `taper` m from its ends: at full width from the mouth on, the pad's curb stood 0.3 m
    outside the road's and the edge lines missed each other by as much. Flat ends: a round cap
    laid a half disc of pad over the road's own tarmac (27 Nov, mesh plots). `half` may be a
    pair, the half width at each end."""
    h0, h1 = half if np.ndim(half) else (half, half)
    if not taper:
        return LineString(xy).buffer(max(h0, h1) + SWEPT_CLEAR, quad_segs=8, cap_style="flat")
    s = np.r_[0.0, np.cumsum(np.hypot(*np.diff(xy, axis=0).T))]
    # Fine rows where it widens: a metre's chord of the taper stood 3 degrees off the road.
    near = np.arange(0.0, min(taper, s[-1]), 0.25)
    at = np.unique(np.r_[s, near, s[-1] - near])
    xy = np.column_stack([np.interp(at, s, xy[:, k]) for k in (0, 1)])
    s = at
    seg = np.diff(xy, axis=0)
    t = np.clip(np.minimum(s, s[-1] - s) / taper, 0.0, 1.0)
    u = s / max(s[-1], 1e-9)
    w = h0 + (h1 - h0) * u * u * (3 - 2 * u) + SWEPT_CLEAR * t * t * (3 - 2 * t)
    d = np.gradient(xy, axis=0)
    side = np.column_stack([d[:, 1], -d[:, 0]]) / np.maximum(np.hypot(*d.T), 1e-9)[:, None]
    a, b = xy - side * w[:, None], xy + side * w[:, None]
    quads = [MultiPoint([a[k], b[k], b[k + 1], a[k + 1]]).convex_hull for k in range(len(seg))]
    inside = np.minimum(s, s[-1] - s) > w
    discs = shapely.buffer(shapely.points(xy[inside]), w[inside], quad_segs=16)
    return unary_union([*quads, *discs])


def _across(p, k):
    """The unit vector across a run `p` at point `k`, neither end."""
    a, b = p[k - 1], p[min(k + 1, len(p) - 1)]
    return unit(np.array([b[1] - a[1], a[0] - b[0]]))


def _into(p, r):
    """The way in (towards the node) along a run `p` at its mouth, point `r`."""
    return unit(p[r - 1, :2] - p[min(r + 1, len(p) - 1), :2])


def _band(pad, mouths, inset, step=0.4):
    """Points `step` m apart along the line `inset` m in from the pad's curbs, up to the mouths'
    own lines (a mouth is no curb: the pad is carried on past it first)."""
    past = [pad]
    for _, _, a, b in mouths:
        a, b = np.asarray(a), np.asarray(b)
        out = unit(np.array([b[1] - a[1], a[0] - b[0]]))
        if pad.contains(Point((a + b) / 2 + out * 0.2)):
            out = -out
        # A little back into the pad too, so no sliver parts the two.
        past.append(Polygon([a - out * 0.01, b - out * 0.01, b + out * 2, a + out * 2]))
    line = unary_union(past).buffer(-inset, quad_segs=16).boundary.intersection(pad)
    pts = [
        shapely.get_coordinates(g.interpolate(np.linspace(0, g.length, int(g.length / step) + 2)))
        for g in getattr(shapely.line_merge(line), "geoms", [shapely.line_merge(line)])
        if g.length > 0.05
    ]
    return np.unique(np.round(np.vstack(pts), 4), axis=0) if pts else np.zeros((0, 2))


def _snap(pad, mouths, tol=0.05):
    """The pad with boundary vertices within `tol` of a mouth's line put on it, and those
    near its corners on the corners, so the edge's first row meets it exactly."""

    corners = [c for _, _, a, b in mouths for c in (np.asarray(a), np.asarray(b))]

    def insert(coords):
        # A mouth corner on a boundary segment but not a vertex of it (the cut past a mouth
        # runs wider than the road) becomes one, so the mouth reads as a mouth, not a curb.
        c = np.asarray(coords)[:-1]
        out = []
        for k in range(len(c)):
            a, b = c[k], c[(k + 1) % len(c)]
            out.append(a)
            ab = b - a
            ll = float(np.dot(ab, ab))
            if ll < 1e-12:
                continue
            on = []
            for q in corners:
                t = float(np.dot(q - a, ab) / ll)
                if 1e-4 < t < 1 - 1e-4 and np.hypot(*(a + ab * t - q)) < tol:
                    on.append((t, q))
            out.extend(q for _, q in sorted(on, key=lambda x: x[0]))
        return np.vstack([out, out[:1]])

    def fix(coords):
        out = []
        for p in insert(coords)[:-1]:
            q = p
            for _, _, a, b in mouths:
                for corner in (a, b):
                    if np.hypot(*(p - corner)) < tol * 4:
                        q = corner
                        break
                else:
                    ab = b - a
                    t = float(np.clip(np.dot(p - a, ab) / np.dot(ab, ab), 0, 1))
                    foot = a + ab * t
                    if np.hypot(*(p - foot)) < tol:
                        q = foot
                    continue
                break
            if not out or np.hypot(*(q - out[-1])) > 1e-4:
                out.append(np.asarray(q, float))
        return out

    return orient(Polygon(fix(pad.exterior.coords), [fix(r.coords) for r in pad.interiors]), 1.0)


def _on_mouth(p, segs, tol=0.01):
    for a, b in segs:
        ab = b - a
        t = float(np.clip(np.dot(p - a, ab) / np.dot(ab, ab), 0, 1))
        if np.hypot(*(p - (a + ab * t))) < tol:
            return True
    return False


def _densify(ring, segs, step=0.5):
    """A pad ring's vertices with its curb segments cut to `step` m and its mouths left whole
    (a mouth's interior vertices dropped, so the pad meets the edge's row at its corners).
    Returns the points and per point whether the segment from it to the next is curb."""
    on = np.array([_on_mouth(p, segs) for p in ring])
    keep = []
    n = len(ring)
    for k in range(n):
        # A vertex inside a mouth line (both neighbours on it too) is dropped.
        if on[k] and on[k - 1] and on[(k + 1) % n]:
            a, b = ring[k - 1], ring[(k + 1) % n]
            if _on_mouth(ring[k], [(a, b)], 0.01):
                continue
        keep.append(k)
    ring, on = ring[keep], on[keep]
    pts, curb = [], []
    n = len(ring)
    for k in range(n):
        a, b = ring[k], ring[(k + 1) % n]
        mouth = on[k] and on[(k + 1) % n] and _on_mouth((a + b) / 2, segs)
        if mouth:
            pts.append(a)
            curb.append(False)
            continue
        m = max(math.ceil(np.hypot(*(b - a)) / step), 1)
        for t in np.arange(m) / m:
            pts.append(a + (b - a) * t)
            curb.append(True)
    return np.array(pts), np.array(curb)


def _area(pa, pb, pc):
    return (pb[0] - pa[0]) * (pc[1] - pa[1]) - (pb[1] - pa[1]) * (pc[0] - pa[0])


def _triangle(part, xy, ids, a, b, c):
    """A triangle wound as road_mesh's are (positive area in x, y)."""
    if abs(_area(xy[a], xy[b], xy[c])) < 1e-9:
        return
    if _area(xy[a], xy[b], xy[c]) < 0:
        b, c = c, b
    part.triangle(ids[a], ids[b], ids[c])


def _quad(part, *corners):
    (a, pa), (b, pb), (c, pc), (d, pd) = corners
    for (i, pi), (j, pj), (k, pk) in (((a, pa), (b, pb), (c, pc)), ((a, pa), (c, pc), (d, pd))):
        s = _area(pi, pj, pk)
        if abs(s) < 1e-9:
            continue
        part.triangle(*((i, j, k) if s > 0 else (i, k, j)))
