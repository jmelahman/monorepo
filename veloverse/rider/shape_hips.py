"""Shape the shorts over the hips for the whole pedal stroke (numpy only; build_rider.py calls it).

The body rests standing, and riding bends the hips 60 to 120 degrees from there. Linear skinning
draws the skin between the pelvis and the thigh along a chord of that bend, so it pinches into a
notch round the joint and the thigh reads as a separate part. Here the bend is spread over a wide
band, the skin is carried round the joint on an arc in each of a set of poses and draped there as
cloth, and one rest shape is solved that linear skinning brings closest to all of them.
"""

import numpy as np  # ty: ignore[unresolved-import]

SPREAD = 0.045  # m, how far the pelvis-to-thigh weight change is diffused
DRAPE = 0.022  # m, the length over which the cloth bridges folds
CLEFT_DRAPE = 0.05  # m, the same between the buttocks, which the shorts span
DRAPE_IN = 0.25  # of the drape's moves into the body that are kept, so the forms keep their size
CROTCH_PASSES = 6  # of smoothing between the legs
STRAIGHTER = (25.0, 50.0)  # deg off each frame's bend: a standing rider's hips
STRAIGHTER_SHARE = 0.25  # of a pedalling frame's say in the solve


def smoothstep(e0, e1, x):
    t = np.clip((x - e0) / (e1 - e0), 0.0, 1.0)
    return t * t * (3 - 2 * t)


def laplacian(co, tri):
    """Cotangent stiffness (dense) and vertex areas."""
    n = len(co)
    stiff, area = np.zeros((n, n)), np.zeros(n)
    for a, b, c in ((0, 1, 2), (1, 2, 0), (2, 0, 1)):
        i, j, k = tri[:, a], tri[:, b], tri[:, c]
        u, v = co[i] - co[k], co[j] - co[k]
        cross = np.linalg.norm(np.cross(u, v), axis=1)
        cot = np.clip((u * v).sum(1) / np.maximum(cross, 1e-12), 0.02, 10.0) / 2
        for p, q in ((i, j), (j, i)):
            np.add.at(stiff, (p, q), -cot)
            np.add.at(stiff, (p, p), cot)
        np.add.at(area, k, cross / 6)
    return stiff, np.maximum(area, 1e-9)


def smoother(stiff, area, length):
    """The matrix that diffuses vertex values over `length` metres."""
    return np.linalg.solve(np.diag(area) + 0.5 * length**2 * stiff, np.diag(area))


def rotation_vector(R):
    angle = np.arccos(np.clip((np.trace(R) - 1) / 2, -1, 1))
    axis = np.array([R[2, 1] - R[1, 2], R[0, 2] - R[2, 0], R[1, 0] - R[0, 1]])
    return angle * axis / max(np.linalg.norm(axis), 1e-12)


def rotate(p, vec, share):
    """Rotate each point about the origin by its share of a rotation vector."""
    angle = np.linalg.norm(vec)
    if angle < 1e-9:
        return p
    k = vec / angle
    a = (angle * share)[:, None]
    return p * np.cos(a) + np.cross(k, p) * np.sin(a) + np.outer(p @ k, k) * (1 - np.cos(a))


def about(R, pivot):
    M = np.eye(4)
    M[:3, :3] = R
    M[:3, 3] = pivot - R @ pivot
    return M


def straighter(mats, ids, hips, deg):
    """The same poses with both thighs swung `deg` back toward standing, about the hips."""
    out = mats.copy()
    for M in out:
        for t, hip in zip(ids["thighs"], hips, strict=True):
            P = M[ids["pelvis"]]
            rel = rotation_vector(P[:3, :3].T @ M[t][:3, :3])
            angle = np.linalg.norm(rel)
            keep = max(angle - np.radians(deg), 0.0) / angle
            R = rotate(np.eye(3), rel, np.full(3, keep)).T
            M[t] = P @ about(R, hip)
    return out


def normals(co, tri):
    out = np.zeros_like(co)
    fn = np.cross(co[tri[:, 1]] - co[tri[:, 0]], co[tri[:, 2]] - co[tri[:, 0]])
    for k in range(3):
        np.add.at(out, tri[:, k], fn)
    return out / np.maximum(np.linalg.norm(out, axis=1, keepdims=True), 1e-12)


def skin(co, W, M):
    A = np.einsum("vb,bij->vij", W, M)
    return np.einsum("vij,vj->vi", A[:, :3, :3], co) + A[:, :3, 3]


def shape_hips(co, W, tri, names, heads, tails, mats, soft, base=None):
    """Return (rest positions, weights, worst error in m) for the whole mesh. `mats` are
    rest-to-posed bone matrices (frames, bones, 4, 4); `soft` marks the cloth that may move;
    `base` is the shape kept outside the hips, `co` by default."""
    base = co if base is None else base
    ids = {"pelvis": names.index("pelvis"), "thighs": [names.index(f"thigh_{s}") for s in "lr"]}
    hips = [heads[t] for t in ids["thighs"]]
    z = co[:, 2] - hips[0][2]
    length = hips[0][2] - tails[ids["thighs"][0]][2]
    # the shaped region: from the waist to above the knees
    region = soft * (1 - smoothstep(0.08, 0.20, z)) * smoothstep(-0.86 * length, -0.60 * length, z)
    use = np.where((z < 0.30) & (z > -length) & (soft > 0))[0]
    index = np.full(len(co), -1)
    index[use] = np.arange(len(use))
    t = index[tri]
    t = t[(t >= 0).all(1)]
    p, w, m = co[use], W[use].copy(), region[use]
    stiff, area = laplacian(p, t)
    # 1. spread the weight change; the saddle strip stays with the pelvis
    spread = smoother(stiff, area, SPREAD)
    h = z[use]
    pad = (1 - smoothstep(0.02, 0.055, np.abs(p[:, 1]))) * smoothstep(-0.165, -0.125, h) * (h < 0)
    ws = spread @ w
    for s, j in zip((1, -1), ids["thighs"], strict=True):
        moved = ws[:, j] * pad
        ws[:, j] -= moved
        ws[:, ids["pelvis"]] += moved
        # neither thigh pulls on the other's side
        cross = ws[:, j] * (1 - smoothstep(-0.012, 0.012, p[:, 1] * s))
        ws[:, j] -= cross
        ws[:, ids["pelvis"]] += cross
    once = smoother(stiff, area, DRAPE)
    ws = once @ ws  # the two cuts above must not leave steps
    w += m[:, None] * (ws - w)
    w = np.maximum(w, 0)
    drop = np.argsort(w, axis=1)[:, :-4]
    np.put_along_axis(w, drop, 0, axis=1)
    w /= w.sum(1, keepdims=True)
    # 2. each pose: round the joints on an arc, then draped
    poses, say = [mats], [np.ones(len(mats))]
    for deg in STRAIGHTER:
        poses.append(straighter(mats, ids, hips, deg))
        say.append(np.full(len(mats), STRAIGHTER_SHARE))
    poses, say = np.concatenate(poses), np.concatenate(say)
    keep = 2 * once - once @ once  # smooths folds without shrinking the broad form
    wide = smoother(stiff, area, CLEFT_DRAPE)
    wide = 2 * wide - wide @ wide
    # the cleft and the seat, round to the front of the saddle strip
    cleft = m * (1 - smoothstep(0.040, 0.075, np.abs(p[:, 1])))
    cleft *= 1 - smoothstep(0.02, 0.07, p[:, 0] - hips[0][0])
    upper = w.copy()
    upper[:, ids["pelvis"]] += upper[:, ids["thighs"]].sum(1)
    upper[:, ids["thighs"]] = 0
    lhs, rhs = np.zeros((len(p), 3, 3)), np.zeros((len(p), 3))
    error = np.zeros(len(p))
    targets = []
    # The waist is already draped well: start there. At the centre of the back, don't slide the
    # cloth along the body either, which would bend the jersey's hem.
    back = (1 - smoothstep(0.05, 0.09, np.abs(p[:, 1]))) * (p[:, 0] < hips[0][0])
    waist = np.maximum(smoothstep(-0.02, 0.06, h), back * smoothstep(-0.06, 0.02, h))
    start = p + waist[:, None] * (base[use] - p)
    slide = 1 - (back * smoothstep(-0.05, 0.01, h))[:, None]
    for M in poses:
        q = start.copy()
        for j, hip in zip(ids["thighs"], hips, strict=True):
            rel = M[ids["pelvis"]][:3, :3].T @ M[j][:3, :3]
            q = hip + rotate(q - hip, rotation_vector(rel), w[:, j])
        q = skin(q, upper, M)
        for _ in range(3):
            nrm = normals(q, t)
            d = keep @ q - q
            along = (d * nrm).sum(1, keepdims=True)
            d -= (1 - slide) * (d - along * nrm) + (1 - DRAPE_IN) * np.minimum(along, 0) * nrm
            q += m[:, None] * d
            d = wide @ q - q
            d -= (1 - slide) * (d - (d * nrm).sum(1, keepdims=True) * nrm)
            q += cleft[:, None] * d
        targets.append(q)
    for M, q, k in zip(poses, targets, say, strict=True):
        A = np.einsum("vb,bij->vij", w, M)
        lhs += k * np.einsum("vji,vjk->vik", A[:, :3, :3], A[:, :3, :3])
        rhs += k * np.einsum("vji,vj->vi", A[:, :3, :3], q - A[:, :3, 3])
    new = np.linalg.solve(lhs, rhs[..., None])[..., 0]
    # Between the legs the poses disagree most, and the saddle hides it: keep that part plain, so
    # nothing hangs there when the rider stands.
    crotch = (1 - smoothstep(0.05, 0.09, np.abs(p[:, 1]))) * (h < 0)
    crotch *= smoothstep(-0.26, -0.18, h) * (1 - smoothstep(-0.09, -0.03, h))
    for _ in range(CROTCH_PASSES):
        new += (m * crotch)[:, None] * (once @ new - new)
    new = base[use] + m[:, None] * (new - base[use])
    for M, q in zip(poses[: len(mats)], targets, strict=False):
        error = np.maximum(error, m * np.linalg.norm(skin(new, w, M) - q, axis=1))
    out, W2 = base.copy(), W.copy()
    out[use], W2[use] = new, w
    return out, W2, error.max()
