"""Do the tyres touch the drawn road? Compares, along every ride, the road the bike is set on with
the road that is drawn. Plain Python and numpy, no Unreal.

The bike stands where a trace hits a road mesh (RidePawn's TyreLift). A trace hits a Nanite mesh's
fallback, a cut-down copy, while the full mesh is drawn: where the copy is coarse the bike floats
or sinks. The drawn road is the source (road_*.gltf); the traced one comes from road_probe.py's
dump of the built level (OC_PROBE_ONLY=/Road/ keeps that dump small).

  road_touch.py SRC PROBE_DIR [ROUTE]    list the worst places (exit 1 past LIMIT)
"""

import json
import math
import re
import sys
from pathlib import Path

import numpy as np

LIMIT = 2.0  # cm the nearer tyre may stand off the drawn road
LANE = 0.7  # m the rider keeps right of the centre (make_world_level's RIDE_LANE)
AXLES = 0.988  # m between the tyres
PIECE = re.compile(r"road_(?:asphalt|bridge|path|trail)_\d+$")
CELL = 4.0  # m
NEAR = 1.0  # m over or under the ride's line: a road crossing on another level is not under it


class Roof:
    """The highest triangle of a set near a height, at points in plan. Triangles (m): n x 3 x 3."""

    def __init__(self, triangles):
        self.t = np.asarray(triangles, float)
        self.cells = {}
        low = np.floor(self.t[:, :, :2].min(1) / CELL).astype(int)
        high = np.floor(self.t[:, :, :2].max(1) / CELL).astype(int)
        for n, ((x0, y0), (x1, y1)) in enumerate(zip(low.tolist(), high.tolist(), strict=True)):
            for x in range(x0, x1 + 1):
                for y in range(y0, y1 + 1):
                    self.cells.setdefault((x, y), []).append(n)

    def height(self, x, y, z):
        """The highest surface within NEAR of z at (x, y), or nan."""
        ids = self.cells.get((math.floor(x / CELL), math.floor(y / CELL)))
        if not ids:
            return math.nan
        a, b, c = self.t[ids].transpose(1, 0, 2)
        d = (b[:, 0] - a[:, 0]) * (c[:, 1] - a[:, 1]) - (c[:, 0] - a[:, 0]) * (b[:, 1] - a[:, 1])
        with np.errstate(divide="ignore", invalid="ignore"):
            u = ((x - a[:, 0]) * (c[:, 1] - a[:, 1]) - (c[:, 0] - a[:, 0]) * (y - a[:, 1])) / d
            v = ((b[:, 0] - a[:, 0]) * (y - a[:, 1]) - (x - a[:, 0]) * (b[:, 1] - a[:, 1])) / d
            h = a[:, 2] + u * (b[:, 2] - a[:, 2]) + v * (c[:, 2] - a[:, 2])
            ok = (u >= -1e-6) & (v >= -1e-6) & (u + v <= 1 + 1e-6) & (np.abs(h - z) < NEAR)
        return float(h[ok].max()) if ok.any() else math.nan


def drawn(src):
    """{piece: triangles (m)} from the source's road_*.gltf."""
    from road_clear import gltf_parts

    return {
        p.stem: np.concatenate([v[t.reshape(-1, 3)] for _, v, _, t in gltf_parts(p)])
        for p in sorted(Path(src).glob("road_*.gltf"))
        if PIECE.match(p.stem)
    }


def traced(probe):
    """{piece: triangles (m)} from road_probe.py's dump: what a trace hits."""
    out = {}
    for path, m in json.loads(Path(probe, "index.json").read_text())["meshes"].items():
        stem = path.rsplit(".", 1)[-1].removeprefix("SM_")
        if not PIECE.match(stem):
            continue
        raw, at, parts = Path(probe, m["file"]).read_bytes(), 0, []
        for s in m["sections"]:
            v = np.frombuffer(raw, "<f4", s["nv"] * 5, at).reshape(-1, 5)[:, :3] / 100
            at += s["nv"] * 20
            t = np.frombuffer(raw, "<i4", s["nt"], at).reshape(-1, 3)
            at += s["nt"] * 4
            parts.append(v[t])
        out[stem] = np.concatenate(parts)
    return out


def ride_gaps(line, seen, hit, lane=LANE):
    """How far the nearer tyre stands off the drawn road (cm; below 0, in it) at each point of a
    ride's line (m, n x 3): nan where either road is missing under a wheel."""
    p = np.asarray(line, float)
    ahead = np.roll(p, -1, 0) - np.roll(p, 1, 0)
    ahead[0], ahead[-1] = p[1] - p[0], p[-1] - p[-2]
    ahead = ahead / np.maximum(np.hypot(ahead[:, 0], ahead[:, 1]), 1e-6)[:, None]
    rear = p + lane * np.column_stack([-ahead[:, 1], ahead[:, 0], np.zeros(len(p))])
    front = rear + AXLES * ahead
    see = np.array([[seen.height(*q) for q in w] for w in (rear, front)])
    on = np.array([[hit.height(*q) for q in w] for w in (rear, front)])
    base = np.array([rear[:, 2], front[:, 2]])
    lift = (on - base).max(0)
    return (base + lift - see).min(0) * 100


def worst(gaps, limit=LIMIT, join=25):
    """[(start, end, worst metre, gap there)] of the stretches past `limit`, worst first."""
    bad = np.flatnonzero(np.abs(np.nan_to_num(gaps)) > limit)
    runs = np.split(bad, np.flatnonzero(np.diff(bad) > join) + 1) if len(bad) else []
    rows = []
    for r in runs:
        at = int(r[np.argmax(np.abs(gaps[r]))])
        rows.append((int(r[0]), int(r[-1]), at, float(gaps[at])))
    return sorted(rows, key=lambda row: -abs(row[3]))


def main(argv):
    src, probe = argv[:2]
    routes = json.loads(Path(src, "routes.json").read_text())["routes"]
    see, hit = drawn(src), traced(probe)
    for where, pieces in ((src, see), (probe, hit)):
        if not pieces:
            sys.exit(f"no road pieces in {where}")
    missing = sorted(see.keys() - hit.keys())
    if missing:
        print(f"{len(missing)} road pieces are not in the dump: {' '.join(missing[:8])}")
    cut = [k for k in see.keys() & hit.keys() if len(hit[k]) < len(see[k])]
    print(f"{len(cut)} of {len(see)} road pieces are traced on fewer triangles than they have")
    see, hit = (Roof(np.concatenate(list(m.values()))) for m in (see, hit))
    bad = bool(missing)
    for key in argv[2:] or routes:
        gaps = ride_gaps(routes[key], see, hit)
        have = gaps[~np.isnan(gaps)]
        rows = worst(gaps)
        off = int((np.abs(have) > LIMIT).sum())
        bad |= bool(rows)
        print(
            f"{key}: {len(have)} of {len(gaps)} m on road meshes; {off} m over {LIMIT:.0f} cm off; "
            f"highest {have.max():.1f}, lowest {have.min():.1f}, "
            f"99th percentile {np.percentile(np.abs(have), 99):.1f} cm"
        )
        for a, b, at, gap in rows[:12]:
            print(f"  {a}-{b} m: {gap:+.1f} cm at {at}")
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
