"""Build the Veloverse player's rider procedurally in Blender, fitted to the player's bike.

Run headless:

    blender -b -P build_rider.py -- [--variant male|female] [--kit navy|berry|pine]
        [--out DIR] [--bike-blend PATH] [--no-render] [--quick]

The body comes from MPFB (the MakeHuman add-on for Blender) with its CC0 base mesh, targets
and "game_engine" skeleton; the kit, helmet, glasses and shoes are built here. The bike
(../bike/bike.blend, from build_bike.py) is loaded as reference geometry only and is never
exported. Outputs: rider.fbx, rider.blend, T_*.png, render_*.png and stats.json.

Frame: Blender metres, +X forward, +Z up, the drive side at -Y. The armature's origin and its
Root bone sit on the ground under the bottom bracket, like the bike's "Bike" empty.
"""

import copy
import importlib
import itertools
import math
import os
import shutil
import subprocess
import sys
import time
from typing import Any, NamedTuple

# Blender's bundled modules (and its numpy) aren't in the monorepo's venv.
import bmesh  # ty: ignore[unresolved-import]
import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from mathutils import Matrix, Vector  # ty: ignore[unresolved-import]
from mathutils.bvhtree import BVHTree  # ty: ignore[unresolved-import]

HERE = os.path.dirname(os.path.abspath(__file__))

# =============================================================================================
# The rider (MPFB macros; heights in metres)
# =============================================================================================
RIDER_HEIGHT = 1.780  # crown of the head, standing, barefoot
MACROS = {
    "gender": 1.0,  # male
    "age": 0.5,  # 25 years
    "muscle": 0.55,
    "weight": 0.12,  # lean, a climber's build
    "proportions": 1.0,  # MakeHuman's "ideal" proportions
    "cupsize": 0.5,
    "firmness": 0.5,
}
RACE = {"asian": 0.2, "caucasian": 0.6, "african": 0.2}
# Extra MPFB targets for a cyclist's build: (path under mpfb/data/targets, weight)
BODY_TARGETS = [
    # a slim silhouette that sits inside the bike's width, with the shoulders left wide enough
    # to slope into the arms: narrowed further, the deltoids stand off the torso like pads
    ("torso/torso-vshape-decr.target.gz", 0.30),
    ("torso/measure-shoulder-dist-decr.target.gz", 0.40),
    ("torso/torso-scale-horiz-decr.target.gz", 0.30),
    ("torso/torso-scale-depth-decr.target.gz", 0.20),
    ("torso/measure-hips-circ-decr.target.gz", 0.70),
    ("buttocks/buttocks-volume-decr.target.gz", 1.00),
    ("arms/l-upperarm-shoulder-muscle-decr.target.gz", 0.60),
    ("arms/r-upperarm-shoulder-muscle-decr.target.gz", 0.60),
    # some biceps and triceps, lean enough to show them
    ("arms/l-upperarm-muscle-incr.target.gz", 0.80),
    ("arms/r-upperarm-muscle-incr.target.gz", 0.80),
    ("arms/l-upperarm-fat-decr.target.gz", 0.50),
    ("arms/r-upperarm-fat-decr.target.gz", 0.50),
    # a rider's legs: little fat, full quads and calves
    ("legs/l-upperleg-fat-decr.target.gz", 0.50),
    ("legs/r-upperleg-fat-decr.target.gz", 0.50),
    ("legs/l-lowerleg-fat-decr.target.gz", 0.50),
    ("legs/r-lowerleg-fat-decr.target.gz", 0.50),
    ("legs/l-upperleg-muscle-incr.target.gz", 0.70),
    ("legs/r-upperleg-muscle-incr.target.gz", 0.70),
    ("legs/l-lowerleg-muscle-incr.target.gz", 0.55),
    ("legs/r-lowerleg-muscle-incr.target.gz", 0.55),
    ("legs/measure-thigh-circ-incr.target.gz", 0.25),
    ("legs/measure-calf-circ-incr.target.gz", 0.22),
    ("stomach/stomach-tone-incr.target.gz", 0.5),
    # flatter lats, so the back tapers to the waist under the jersey instead of flaring
    ("torso/torso-muscle-dorsi-decr.target.gz", 0.80),
    # a shorter neck: craned forward in the crouch, the default one reads as long
    ("neck/neck-scale-vert-decr.target.gz", 1.00),
]
# Proportion targets: a positive weight loads the "-incr" target, a negative one the "-decr".
PROPORTION_TARGETS = {
    "leg": ("legs/upperlegs-height", "legs/lowerlegs-height"),
    "arm": ("arms/measure-upperarm-length", "arms/measure-lowerarm-length"),
}

# =============================================================================================
# The bike (mm unless noted). These mirror ../bike/build_bike.py; the meshes are measured too.
# =============================================================================================
BB_Z = 0.269  # m, bottom bracket centre above the ground
CRANK_LENGTH = 0.1725  # m
PEDAL_Y = 0.073 + 0.052  # m, pedal body centre from the bike's centre plane
PEDAL_STACK = 0.012  # m, pedal axle centre to the pedal's top face (the bike's pedal mesh)
CLEAT_THICKNESS = 0.008  # m
SOLE_THICKNESS = 0.007  # m, under the foot
CLEAT_BEHIND_BALL = 0.010  # m, cleat centre behind the ball joint

# =============================================================================================
# The pose
# =============================================================================================
FPS = 30
FRAMES = 60  # one crank revolution, frames 0..59; frame 60 would be frame 0 again
# Efforts: one looping action each, with the same crank timing, hands and feet, so a game can
# blend them by power. Per action: the back (deg from horizontal, hip joints to the base of the
# neck), the hip rock (x HIP_ROCK_*) and where the head's forward axis meets the road (m
# ahead). The hands stay on the hoods, so a lower back brings the shoulders nearer them and
# bends the elbows. "Pedal", the default, is the aero one: a low back on the hoods.
EFFORTS = {
    "Pedal_Easy": (35.0, 0.6, 12.0),
    "Pedal": (25.0, 1.0, 10.0),
    "Pedal_Hard": (15.0, 1.8, 8.0),
}
DEFAULT_EFFORT = "Pedal"
# The first-person action: Pedal's crank timing, hands and finger curls, with the upper body
# sunk down and back so that from the game's cockpit camera the forearms reach in from the
# frame's bottom corners to the hoods. The game hides the head and legs; the head folds down
# out of view anyway. Hip joints (x, z), torso pitch, clavicles, elbow pole, neck and gaze, as
# in Rider.pose. Found by a search that kept the back, shoulders, upper arms and head out of
# the camera's view.
COCKPIT_ACTION = "Cockpit"
COCKPIT = {
    "hip": (-0.34, 0.76),
    "torso": 88.0,
    "clav": 0.0,
    "arm_pole": (-0.25, 0.40, -0.10),
    "neck_extra": 70.0,
    "gaze": 90.0,
    "head_down": 0.0,
}
# The game's cameras (16:9, GAME_HFOV wide): the cockpit camera, pitched down to put the bars
# in the frame's bottom third, and the chase camera, CHASE_DISTANCE back from its target.
GAME_HFOV = 61.0
COCKPIT_CAMERA = (-0.27, 0.0, 1.12)
COCKPIT_PITCH = 8.0  # deg down: the game's CockpitTilt (RidePawn.cpp)
CLOSEUP_HFOV = 30.0  # deg, render_cockpit_closeup: the cockpit camera zoomed on the right hand
CHASE_TARGET = (0.18, 0.0, 1.62)
CHASE_DISTANCE = 5.1
CHASE_PITCH = 2.0  # deg down
# deg short of straight: the shoulders protract until the elbows bend this much, or, once they
# are fully drawn back (a low back), the elbows bend more to take up the reach
ELBOW_BEND = 24.0
SADDLE_COMPRESSION = 0.003  # m of shorts and saddle-padding compression under the sit bones
KNEE_AT_BDC = 145.0  # deg interior knee angle at the bottom of the stroke
HIP_ROCK_ROLL = 1.5  # deg each way
HIP_ROCK_DROP = 0.003  # m, over each downstroke
# deg of upper-torso counter-roll: just enough to hold the shoulders still over the rocking
# pelvis, so the arms stay quiet between the fixed hands and the torso
SHOULDER_COUNTER = 0.25

# Ankling: sole pitch, toe-down positive, against phi (deg past top dead centre, in the
# direction of travel): about +4 at the top, the heel ~10 deg lower through the downstroke,
# toe slightly down at the bottom and through the back of the stroke.
ANKLING = (5.0, -2.0, -10.0, 1.0)  # a0 + a1 cos phi + b1 sin phi + a2 cos 2 phi

# =============================================================================================
# Kit colours (linear)
# =============================================================================================
KITS = {
    "navy": ((0.010, 0.024, 0.075), (0.80, 0.22, 0.05)),
    "berry": ((0.235, 0.012, 0.072), (1.0, 0.36, 0.19)),
    "pine": ((0.007, 0.090, 0.080), (0.61, 0.87, 0.32)),
}
JERSEY, ACCENT = KITS["navy"]
FEMALE = False


class Cut(NamedTuple):
    sleeve_above_elbow: float  # metres
    hem_above_hip: float  # metres above the hip joints, standing
    panel_half: float  # side stripe radius in metres
    shorts_end: float  # fraction of thigh length from hip to knee


CUTS = {"male": Cut(0.04, 0.05, 0.028, 0.90), "female": Cut(0.075, 0.075, 0.019, 0.82)}
CUT = CUTS["male"]
BLACK = (0.012, 0.012, 0.013)
WHITE = (0.80, 0.80, 0.78)
SKIN = (0.48, 0.30, 0.22)
HAIR = (0.030, 0.019, 0.012)
CLEAT = (0.03, 0.03, 0.032)


# =============================================================================================
# Helpers
# =============================================================================================
def log(*a):
    print("[rider]", *a, flush=True)


def parse_args():
    argv = sys.argv[sys.argv.index("--") + 1 :] if "--" in sys.argv else []
    opts = {
        "out": None,
        "variant": "male",
        "kit": None,
        "bike_blend": os.path.join(HERE, "..", "bike", "bike.blend"),
        "render": True,
        "quick": False,
        "stage": "all",
    }
    i = 0
    while i < len(argv):
        a = argv[i]
        if a in ("--variant", "--kit"):
            choices = CUTS if a == "--variant" else KITS
            if i + 1 >= len(argv) or argv[i + 1] not in choices:
                raise ValueError(f"{a} requires one of: {', '.join(choices)}")
            i += 1
            opts[a[2:]] = argv[i]
        elif a == "--out":
            opts["out"] = argv[i + 1]
            i += 1
        elif a == "--bike-blend":
            opts["bike_blend"] = argv[i + 1]
            i += 1
        elif a == "--no-render":
            opts["render"] = False
        elif a == "--quick":
            opts["quick"] = True
        elif a == "--stage":
            opts["stage"] = argv[i + 1]
            i += 1
        i += 1
    female = opts["variant"] == "female"
    opts["kit"] = opts["kit"] or ("berry" if female else "navy")
    opts["out"] = os.path.abspath(
        opts["out"] or os.path.join(HERE, "out", "female" if female else "")
    )
    opts["bike_blend"] = os.path.abspath(opts["bike_blend"])
    return opts


def mesh_co(ob, evaluated=False, world=True):
    if evaluated:
        dg = bpy.context.evaluated_depsgraph_get()
        ev = ob.evaluated_get(dg)
        me = ev.to_mesh()
        co = np.empty(len(me.vertices) * 3)
        me.vertices.foreach_get("co", co)
        ev.to_mesh_clear()
    else:
        me = ob.data
        co = np.empty(len(me.vertices) * 3)
        me.vertices.foreach_get("co", co)
    co = co.reshape(-1, 3)
    if world:
        m = np.array(ob.matrix_world)
        co = co @ m[:3, :3].T + m[:3, 3]
    return co


def group_mask(ob, name, threshold=0.5):
    vg = ob.vertex_groups.get(name)
    mask = np.zeros(len(ob.data.vertices), bool)
    if vg is None:
        return mask
    gi = vg.index
    for v in ob.data.vertices:
        for g in v.groups:
            if g.group == gi and g.weight >= threshold:
                mask[v.index] = True
    return mask


def rot_y(deg):
    return Matrix.Rotation(math.radians(deg), 4, "Y")


def rot_z(deg):
    return Matrix.Rotation(math.radians(deg), 4, "Z")


def rot_x(deg):
    return Matrix.Rotation(math.radians(deg), 4, "X")


def rot_about(m4, pivot):
    """The 4x4 that applies rotation m4 about the world point pivot."""
    p = Vector(pivot)
    return Matrix.Translation(p) @ m4 @ Matrix.Translation(-p)


# =============================================================================================
# The bike, as reference geometry
# =============================================================================================
def load_bike(path, out):
    if not os.path.isfile(path):
        ref = os.path.join(out, "bike_ref")
        log(f"no bike at {path}; rebuilding it into {ref}")
        os.makedirs(ref, exist_ok=True)
        script = os.path.join(HERE, "..", "bike", "build_bike.py")
        # Prefer the PATH launcher: Nix's wrapped Blender supplies Python libraries and
        # --python-use-system-env, while bpy.app.binary_path may be the unwrapped binary.
        binary = shutil.which("blender")
        if not binary:
            sibling = os.path.join(os.path.dirname(bpy.app.binary_path), "blender")
            binary = sibling if os.access(sibling, os.X_OK) else bpy.app.binary_path
        cmd = [
            binary,
            "-b",
            "--python-exit-code",
            "1",
            "-P",
            script,
            "--",
            "--out",
            ref,
            "--no-render",
        ]
        subprocess.run(cmd, check=True, timeout=300)
        path = os.path.join(ref, "bike.blend")
    names = ["Bike", "Frame", "Fork", "WheelFront", "WheelRear", "Cranks", "PedalL", "PedalR"]
    names.extend(("Chain", "Computer"))
    with bpy.data.libraries.load(path, link=False) as (src, dst):
        dst.objects = [n for n in src.objects if n in names]
    coll = bpy.data.collections.new("BikeRef")
    bpy.context.scene.collection.children.link(coll)
    bike = {}
    for ob in dst.objects:
        coll.objects.link(ob)
        bike[ob.name] = ob
    bpy.context.view_layer.update()
    for ob in bike.values():
        if ob.type == "MESH":
            log(f"bike {ob.name}: {[m.name for m in ob.data.materials]}, parent {ob.parent}")
    return bike, coll


class BikeRef:
    """Contact points and collision trees measured from the bike's meshes."""

    def __init__(self, bike):
        self.objs = bike
        self.bb = np.array([0.0, 0.0, BB_Z])
        frame = bike["Frame"]
        fork = bike["Fork"]
        # saddle: the Frame's plastic above the top tube
        sad = self.material_verts(frame, "M_BlackPlastic")
        sad = sad[sad[:, 2] > 0.85]
        self.saddle_verts = sad
        self.saddle_xmin, self.saddle_xmax = sad[:, 0].min(), sad[:, 0].max()
        # hoods: the Fork's plastic at cockpit height, per side (the disc caliper on the
        # non-drive side of the fork is the same plastic, low down)
        hood = self.material_verts(fork, "M_BlackPlastic")
        hood = hood[hood[:, 2] > 0.7]
        self.hood_verts = {s: hood[np.sign(hood[:, 1]) == s] for s in (-1, 1)}
        tape = self.material_verts(fork, "M_BarTape")
        self.tape_verts = {s: tape[np.sign(tape[:, 1]) == s] for s in (-1, 1)}
        self.trees = {}

    @staticmethod
    def material_verts(ob, mat_name):
        me = ob.data
        idx = [i for i, m in enumerate(me.materials) if m.name == mat_name]
        mi = np.empty(len(me.polygons), int)
        me.polygons.foreach_get("material_index", mi)
        loops = np.empty(len(me.polygons), int)
        me.polygons.foreach_get("loop_total", loops)
        starts = np.empty(len(me.polygons), int)
        me.polygons.foreach_get("loop_start", starts)
        lv = np.empty(len(me.loops), int)
        me.loops.foreach_get("vertex_index", lv)
        sel = np.isin(mi, idx)
        keep = np.zeros(len(me.vertices), bool)
        for s, n in zip(starts[sel], loops[sel], strict=True):
            keep[lv[s : s + n]] = True
        return mesh_co(ob)[keep]

    def saddle_top(self, x, y=0.0, r=0.006):
        s = self.saddle_verts
        near = s[(np.abs(s[:, 0] - x) < r) & (np.abs(s[:, 1] - y) < r)]
        return near[:, 2].max()

    def hood_top(self, side, x, r=0.004):
        h = self.hood_verts[side]
        near = h[np.abs(h[:, 0] - x) < r]
        return near[:, 2].max(), 0.5 * (near[:, 1].max() + near[:, 1].min())

    def palm_x(self, side):
        """The palm point along the hood: a hand's width behind the hood's front (the horn and
        lever tip), on its body. Measured, so bars that sit elsewhere still fit."""
        return float(self.hood_verts[side][:, 0].max()) - HOOD_BACK_FROM_FRONT

    def drop_z(self, side):
        """The Cockpit grip's height in the drop's hook: a hand's depth below the tape's top
        end (where it leaves the bar for the drop). Measured, as the palm point is."""
        return float(self.tape_verts[side][:, 2].max()) - HOOK_BELOW_TAPE_TOP

    def is_aero(self):
        """True when the bars are aerobars: the grip tape runs on to the very tip of the
        extensions, where a drop bar's tape stops behind its hoods."""
        t, h = self.tape_verts[1], self.hood_verts[1]
        return bool(len(t) and len(h) and t[:, 0].max() > h[:, 0].max() - 0.01)

    def aero_grip(self, side):
        """The extension's last run, where the fist closes: the taped tube's middle, its unit
        direction toward the tip and its radius."""
        t = self.tape_verts[side]
        tip = t[t[:, 0].argmax()]
        t = t[(t[:, 0] > tip[0] - AERO_GRIP_SPAN) & (np.abs(t[:, 1] - tip[1]) < 0.04)]
        c = 0.5 * (t.max(0) + t.min(0))
        _u, _s, vt = np.linalg.svd(t - t.mean(0), full_matrices=False)
        d = vt[0] * np.sign(vt[0][2])
        off = t - c
        return c, d, float(np.linalg.norm(off - np.outer(off @ d, d), axis=1).max())

    def aero_pad(self, side):
        """The arm rest's hollow: the middle of its padded top (x, y, z). It is the rearmost of
        the bars' tape."""
        t = self.tape_verts[side]
        t = t[t[:, 0] < t[:, 0].min() + AERO_PAD_SPAN]
        x, y = 0.5 * (t.max(0) + t.min(0))[:2]
        near = t[(np.abs(t[:, 0] - x) < 0.006) & (np.abs(t[:, 1] - y) < 0.006)]
        return np.array((x, y, near[:, 2].max()))

    def hook(self, side, z, r=0.004):
        """The taped bar where the drop's hook passes height z: its centre (x, y, z) and its
        radius. Between the bar's top and the drop's lower run only the hook is at z."""
        t = self.tape_verts[side]
        near = t[np.abs(t[:, 2] - z) < r]
        lo, hi = near.min(0), near.max(0)
        c = 0.5 * (lo + hi)
        return np.array((c[0], c[1], z)), 0.25 * float(hi[0] - lo[0] + hi[1] - lo[1])

    def tree(self, name):
        """A BVH of the object's mesh in its own space (query with local points)."""
        if name not in self.trees:
            dg = bpy.context.evaluated_depsgraph_get()
            self.trees[name] = BVHTree.FromObject(self.objs[name], dg)
        return self.trees[name]

    def saddle_tree(self):
        """A world-space BVH of the saddle's top (the Frame's plastic above the top tube)."""
        if "_saddle" not in self.trees:
            ob = self.objs["Frame"]
            me = ob.data
            idx = {i for i, m in enumerate(me.materials) if m.name == "M_BlackPlastic"}
            co = mesh_co(ob)
            polys = []
            for p in me.polygons:
                if p.material_index in idx and co[p.vertices[0], 2] > 0.85:
                    polys.append(tuple(p.vertices))
            used = sorted({v for p in polys for v in p})
            remap = {v: i for i, v in enumerate(used)}
            verts = [tuple(co[v]) for v in used]
            self.trees["_saddle"] = BVHTree.FromPolygons(
                verts, [tuple(remap[v] for v in p) for p in polys]
            )
        return self.trees["_saddle"]


def crank_alpha(frame):
    """The drive-side crank's angle from +X towards +Z (rad). The cranks turn so a pedal at the
    top moves forward, which is clockwise seen from the drive side: alpha falls."""
    return -2.0 * math.pi * frame / FRAMES


def pedal_axle(frame, side):
    """Pedal axle centre under the cleat, side -1 = drive (-Y), +1 = non-drive."""
    a = crank_alpha(frame) + (0.0 if side < 0 else math.pi)
    return np.array([CRANK_LENGTH * math.cos(a), side * PEDAL_Y, BB_Z + CRANK_LENGTH * math.sin(a)])


def phi_deg(frame, side):
    """Degrees past top dead centre in the direction of travel (90 = forward, 180 = bottom)."""
    return (90.0 + 360.0 * frame / FRAMES + (0.0 if side < 0 else 180.0)) % 360.0


def sole_pitch(frame, side):
    a0, a1, b1, a2 = ANKLING
    p = math.radians(phi_deg(frame, side))
    return a0 + a1 * math.cos(p) + b1 * math.sin(p) + a2 * math.cos(2 * p)


def pose_bike(bike, frame):
    """Turn the reference bike's cranks and pedals to the frame (pedals stay level)."""
    a = crank_alpha(frame)
    bike["Cranks"].matrix_world = Matrix.Translation((0.0, 0.0, BB_Z)) @ rot_y(-math.degrees(a))
    for name, s in (("PedalR", -1), ("PedalL", 1)):
        aa = a + (0.0 if s < 0 else math.pi)
        loc = (CRANK_LENGTH * math.cos(aa), s * 0.073, BB_Z + CRANK_LENGTH * math.sin(aa))
        bike[name].matrix_world = Matrix.Translation(loc)
    bpy.context.view_layer.update()


# =============================================================================================
# The body (MPFB)
# =============================================================================================
MPFB_MISSING = (
    "MPFB 2.0.18 is required for the rider build but is not installed in Blender's "
    "user_default repository. Install mpfb-2.0.18.zip (sha256 "
    "c075b3e9b94b8e5556a5f03f4653602d02ea306de08126e8f55ed6dee28a2dad) with: "
    "blender --command extension install-file -r user_default mpfb-2.0.18.zip "
    "(see rider/README.md, 'Prerequisite: MPFB 2')."
)


def mpfb():
    import addon_utils  # ty: ignore[unresolved-import]

    mod = "bl_ext.user_default.mpfb"
    if not addon_utils.check(mod)[1]:
        addon_utils.enable(mod, default_set=True)
    if not addon_utils.check(mod)[1]:
        raise RuntimeError(MPFB_MISSING)
    try:
        from bl_ext.user_default.mpfb.services.humanservice import (  # ty: ignore[unresolved-import]
            HumanService,
        )
        from bl_ext.user_default.mpfb.services.locationservice import (  # ty: ignore[unresolved-import]
            LocationService,
        )
        from bl_ext.user_default.mpfb.services.targetservice import (  # ty: ignore[unresolved-import]
            TargetService,
        )
    except ImportError as exc:
        raise RuntimeError(MPFB_MISSING) from exc

    return HumanService, TargetService, LocationService


def create_body(height_macro, props, female=False):
    """An MPFB human, standing at the origin facing MPFB's -Y, with the game_engine rig."""
    human_service, target_service, location_service = mpfb()
    for ob in [o for o in bpy.data.objects if o.get("mpfb_tmp")]:
        bpy.data.objects.remove(ob, do_unlink=True)
    macro = target_service.get_default_macro_info_dict()
    macro.update(MACROS)
    if female:
        macro.update(gender=0.0, muscle=0.48, weight=0.24, cupsize=0.38, firmness=0.7)
    macro["height"] = height_macro
    macro["race"] = dict(RACE)
    basemesh = human_service.create_human(macro_detail_dict=macro, scale=0.1)
    tdir = location_service.get_mpfb_data("targets")
    for rel, w in BODY_TARGETS:
        # Keep the female base's hip breadth and shoulder slope, not the men's taper.
        if female and rel.startswith(("torso/", "buttocks/", "arms/")):
            continue
        target_service.load_target(basemesh, os.path.join(tdir, rel), weight=w)
    for key, rels in PROPORTION_TARGETS.items():
        w = props.get(key, 0.0)
        if abs(w) < 1e-6:
            continue
        for rel in rels:
            path = os.path.join(tdir, f"{rel}-{'incr' if w > 0 else 'decr'}.target.gz")
            target_service.load_target(basemesh, path, weight=abs(w))
    bpy.context.view_layer.update()
    rig = human_service.add_builtin_rig(basemesh, "game_engine")
    basemesh["mpfb_tmp"] = 1
    rig["mpfb_tmp"] = 1
    return basemesh, rig


def body_height(basemesh):
    co = mesh_co_shape_mix(basemesh)[group_mask(basemesh, "body")]
    return co[:, 2].max() - co[:, 2].min()


def mesh_co_shape_mix(ob):
    """Vertex positions with the shape keys mixed in, without modifiers."""
    sk = ob.data.shape_keys
    co = mesh_co(ob, world=False)
    if sk is None:
        return co
    basis = np.empty(len(sk.key_blocks[0].data) * 3)
    sk.key_blocks[0].data.foreach_get("co", basis)
    basis = basis.reshape(-1, 3)
    out = basis.copy()
    for kb in sk.key_blocks[1:]:
        if kb.value == 0.0 or kb.mute:
            continue
        k = np.empty(len(kb.data) * 3)
        kb.data.foreach_get("co", k)
        out += kb.value * (k.reshape(-1, 3) - basis)
    return out


def base_body(props, female=False):
    """The MPFB human at RIDER_HEIGHT, rigged with the game_engine skeleton, turned into the bike
    frame (facing +X, its left at +Y) and with the helper geometry removed. Returns
    (mesh, rig, eyes) with eyes = the two eyeball centres, left (+Y) first."""
    human_service, target_service, _ = mpfb()
    t0 = time.time()
    basemesh, _ = create_body(MACRO_HEIGHT, props, female)
    # exact height by a uniform scale about the floor (the macro gets within a centimetre)
    h = body_height(basemesh)
    target_service.bake_targets(basemesh)
    s = RIDER_HEIGHT / h
    basemesh.data.transform(Matrix.Scale(s, 4))
    # the proportion targets move the feet: stand the soles back on the floor
    floor = mesh_co_shape_mix(basemesh)[group_mask(basemesh, "body")][:, 2].min()
    basemesh.data.transform(Matrix.Translation((0.0, 0.0, -floor)))
    rig = human_service.add_builtin_rig(basemesh, "game_engine")
    rig["mpfb_tmp"] = 1
    rig.name = "Armature"
    rig.data.name = "Armature"
    basemesh.name = "Body"
    basemesh.data.name = "Body"
    # MPFB's human faces -Y with its left at +X; the bike's rider faces +X with the left at +Y
    R = rot_z(90.0)
    for ob in (rig, basemesh):
        ob.matrix_parent_inverse = Matrix.Identity(4)
    rig.data.transform(R @ rig.matrix_world)
    rig.matrix_world = Matrix.Identity(4)
    basemesh.data.transform(R @ basemesh.matrix_world)
    basemesh.matrix_basis = Matrix.Identity(4)
    # MPFB's Root sits 3 mm up; put it on the ground (it deforms nothing)
    bpy.context.view_layer.objects.active = rig
    bpy.ops.object.mode_set(mode="EDIT")
    eb = rig.data.edit_bones["Root"]
    eb.head.z = 0.0
    eb.tail.z = 0.0
    bpy.ops.object.mode_set(mode="OBJECT")
    bpy.context.view_layer.update()
    # eyeball centres from the helper eyes, then drop the helpers except the eyeballs
    co = mesh_co(basemesh, world=False)
    eyes = [co[group_mask(basemesh, f"helper-{s}-eye")].mean(0) for s in ("l", "r")]
    keep = group_mask(basemesh, "body")
    for lr in ("l", "r"):
        for g in ("eye", "eyelashes-1", "eyelashes-2"):
            keep |= group_mask(basemesh, f"helper-{lr}-{g}")
    bm = bmesh.new()
    bm.from_mesh(basemesh.data)
    bm.verts.ensure_lookup_table()
    bmesh.ops.delete(bm, geom=[v for v in bm.verts if not keep[v.index]], context="VERTS")
    bm.to_mesh(basemesh.data)
    bm.free()
    for m in list(basemesh.modifiers):
        if m.type != "ARMATURE":
            basemesh.modifiers.remove(m)
    log(f"body {props}: standing height {h * s:.3f} m (scale {s:.4f}), {time.time() - t0:.1f}s")
    return basemesh, rig, eyes


def arm_bones(rig):
    """Each arm bone's rest head, matrix and length, by name."""
    return {
        f"{b}_{s}": (
            np.array(rig.data.bones[f"{b}_{s}"].head_local),
            np.array(rig.data.bones[f"{b}_{s}"].matrix_local.to_3x3()),
            rig.data.bones[f"{b}_{s}"].length,
        )
        for b in ("upperarm", "lowerarm", "hand")
        for s, _side in SIDES
    }


def carry_arms(mesh, surface, own, rig):
    """The female surface with its arms moved from her own bones (own, from arm_bones) onto the
    shared rig's, which are longer and lie elsewhere. Averaged in place with the men's arms, as the
    rest of the body is, the two sheared across the elbow into a wide bulge. The shoulder stays;
    the arm is all the way over by CARRY_BY of the upper arm. Returns (surface, how far down the
    arm each vertex is: 0 at the shoulder, 1 at the elbow, 2 at the wrist, NaN off the arms)."""
    shared = arm_bones(rig)
    names = list(own)
    W = vertex_weights(mesh, [b.name for b in rig.data.bones])
    arm = vertex_weights(mesh, names)
    on_arm = arm.sum(1) > 0.5 * W.sum(1)
    out, down = surface.copy(), np.full(len(surface), np.nan)
    for s, side in SIDES:
        mine = arm[:, [n.endswith(s) for n in names]].sum(1)
        rows = np.where((np.sign(surface[:, 1]) == side) & (mine > 0))[0]
        moved, total = np.zeros((len(rows), 3)), np.zeros((len(rows), 1))
        along = {}
        for j, n in enumerate(names):
            if not n.endswith(s):
                continue
            (h0, m0, l0), (h1, m1, l1) = own[n], shared[n]
            local = (surface[rows] - h0) @ m0  # a bone's Y runs along it
            along[n] = local[:, 1] / l0
            local[:, 1] *= l1 / l0
            moved += arm[rows, j : j + 1] * (h1 + local @ m1.T)
            total += arm[rows, j : j + 1]
        t = np.where(
            along[f"lowerarm_{s}"] > 0,
            1 + along[f"lowerarm_{s}"],
            np.minimum(along[f"upperarm_{s}"], 1),
        )
        share = smoothstep(0.0, CARRY_BY, t)[:, None] * total / W[rows].sum(1)[:, None]
        out[rows] += share * (moved / total - surface[rows])
        near = on_arm[rows]
        down[rows[near]] = t[near]
    return out, down


def build_body(props, female=False):
    """Transfer the female surface before subdivision, never the MPFB refitted bones."""
    if female:
        source, source_rig, female_eyes = base_body(props, female=True)
        surface, own = mesh_co(source, world=False), arm_bones(source_rig)
    # create_body discards the temporary source and its rig. Both have identical topology.
    basemesh, rig, eyes = base_body(props)
    if female:
        rest = mesh_co(basemesh, world=False)
        _, y, z = rest.T
        hip = rig.data.bones["thigh_l"].head_local.z
        # Fade back to the common hands, shoes and load-bearing pad. The outer hips
        # and quads retain the new silhouette without changing the saddle contact.
        pad = (1 - smoothstep(0.065, 0.135, abs(y))) * (
            1 - smoothstep(0.06, 0.20, abs(z - hip + 0.10))
        )
        surface, down = carry_arms(basemesh, surface, own, rig)
        reach = np.where(
            np.isnan(down), smoothstep(0.26, 0.43, abs(y)), smoothstep(*HAND_FADE, down)
        )
        blend = (1 - pad) * smoothstep(0.20, 0.43, z) * (1 - reach)
        rest += blend[:, None] * (surface - rest)
        basemesh.data.vertices.foreach_set("co", rest.ravel())
        basemesh.data.update()
        eyes = female_eyes
    seat_weights(basemesh, rig)
    fill_cleft(basemesh, rig)
    shape_arms(basemesh, rig)
    if female:
        soften_elbows(basemesh, rig)
    return basemesh, rig, eyes


def smoothstep(e0, e1, x):
    t = np.clip((x - e0) / (e1 - e0), 0.0, 1.0)
    return t * t * (3 - 2 * t)


def vertex_weights(ob, names):
    """Dense (verts x names) weight matrix of the named vertex groups."""
    idx = {ob.vertex_groups[n].index: i for i, n in enumerate(names) if n in ob.vertex_groups}
    W = np.zeros((len(ob.data.vertices), len(names)))
    for v in ob.data.vertices:
        for g in v.groups:
            j = idx.get(g.group)
            if j is not None:
                W[v.index, j] = g.weight
    return W


def set_vertex_weights(ob, names, W, rows):
    for j, n in enumerate(names):
        vg = ob.vertex_groups.get(n) or ob.vertex_groups.new(name=n)
        for i in rows:
            if W[i, j] > 1e-4:
                vg.add([int(i)], float(W[i, j]), "REPLACE")
            else:
                vg.remove([int(i)])


def seat_weights(mesh, rig):
    """Seated weights for the buttocks: MPFB weights them partly to the thighs, so a flexed
    thigh swings them down through the saddle. Behind and below the hip joints, move that
    share of the weight onto the pelvis, fading out down the back of the thigh."""
    names = ["pelvis", "thigh_l", "thigh_r"]
    W = vertex_weights(mesh, names)
    co = mesh_co(mesh, world=False)
    bones = rig.data.bones
    rows = []
    for j, s in ((1, "l"), (2, "r")):
        hip = np.array(bones[f"thigh_{s}"].head_local)
        knee = np.array(bones[f"thigh_{s}"].tail_local)
        axis = (knee - hip) / np.linalg.norm(knee - hip)
        rel = co - hip
        t = rel @ axis / np.linalg.norm(knee - hip)
        behind = smoothstep(0.01, -0.05, rel[:, 0])
        down = 1.0 - smoothstep(0.12, 0.42, t)
        f = behind * down * (W[:, j] > 0)
        moved = W[:, j] * f
        W[:, j] -= moved
        W[:, 0] += moved
        rows.extend(np.where(f > 0)[0].tolist())
    set_vertex_weights(mesh, names, W, sorted(set(rows)))


# The shorts span the cleft between the buttocks: painted on the skin, they would follow it
# in. Within CLEFT_HALF of the centre plane the skin moves out to the surface at that width,
# around the arc of CLEFT_ARC (deg about the hip joints' line in the rest pose: 0 straight
# back, 90 up, -90 down; faded in and out over the first and last pair).
CLEFT_HALF = 0.05  # m
CLEFT_ARC = (-125.0, -100.0, 40.0, 65.0)
CLEFT_MAX = 0.04  # m, the most any point moves


def fill_cleft(mesh, rig):
    bones = rig.data.bones
    hip = 0.5 * (np.array(bones["thigh_l"].head_local) + np.array(bones["thigh_r"].head_local))
    co = mesh_co(mesh, world=False)
    seat = vertex_weights(mesh, ["pelvis", "spine_01"]).sum(1) > 0.3
    seat &= group_mask(mesh, "body")
    dx, dz = co[:, 0] - hip[0], co[:, 2] - hip[2]
    r = np.hypot(dx, dz)
    th = np.degrees(np.arctan2(dz, -dx))
    ay = np.abs(co[:, 1])
    a0, a1, a2, a3 = CLEFT_ARC
    step = 5.0
    bins = np.arange(a0, a3 + step, step)
    edge = seat & (np.abs(ay - CLEFT_HALF) < 0.012) & (r < 0.2)
    r_edge = np.full(len(bins), np.nan)
    for i, b in enumerate(bins):
        m = edge & (np.abs(th - b) < step)
        if m.any():
            r_edge[i] = r[m].max()
    ok = ~np.isnan(r_edge)
    r_edge = np.interp(bins, bins[ok], r_edge[ok])
    r_edge = np.convolve(np.pad(r_edge, 1, mode="edge"), np.ones(3) / 3, mode="valid")
    f = 1.0 - smoothstep(0.55 * CLEFT_HALF, CLEFT_HALF, ay)
    f *= smoothstep(a0, a1, th) * (1.0 - smoothstep(a2, a3, th))
    rows = np.where(seat & (ay < CLEFT_HALF) & (f > 0) & (r > 0.02))[0]
    gain = np.clip(np.interp(th[rows], bins, r_edge) - r[rows], 0.0, CLEFT_MAX) * f[rows]
    scale = (r[rows] + gain) / r[rows]
    co[rows, 0] = hip[0] + dx[rows] * scale
    co[rows, 2] = hip[2] + dz[rows] * scale
    mesh.data.vertices.foreach_set("co", co.ravel())
    mesh.data.update()
    log(f"cleft: {int((gain > 1e-4).sum())} points moved out, the most {1000 * gain.max():.0f} mm")


# The kit is cloth, not skin: it spans creases rather than following them in. The body is
# only ever posed for riding, so the cloth is draped in that pose: the kit's skin is smoothed
# there (DRAPE_ITERS passes), with moves into the body scaled by DRAPE_IN so that folds fill and
# the forms keep their size, and carried back to the rest pose through each vertex's skinning.
DRAPE_ITERS = 48
DRAPE_STEP = 0.5
DRAPE_IN = 0.35
DRAPE_EDGE = 0.03  # m, from the kit's edges over which the drape fades in
KIT_CO = "kit_co"  # mesh attribute: the rest positions before the drape


def drape_kit(rider, P):
    mesh, rig = rider.mesh, rider.rig
    rider.pose(0, dict(P, rock=0.0))
    names = [b.name for b in rig.data.bones]
    W = vertex_weights(mesh, names)
    W /= np.maximum(W.sum(1, keepdims=True), 1e-9)
    M = np.array([np.array(rider.pose_mat(n)) for n in names])  # (bones, 4, 4)
    A = np.einsum("vb,bij->vij", W, M)
    rest = mesh_co(mesh, world=False)
    posed = np.einsum("vij,vj->vi", A[:, :3, :3], rest) + A[:, :3, 3]
    bmap = BodyMap(rider)
    lab = bmap.vertex_labels()
    kit = np.isin(lab, (JERSEY_L, ACCENT_L, SHORTS_L)) & group_mask(mesh, "body")
    me = mesh.data
    ed = np.empty(len(me.edges) * 2, np.int64)
    me.edges.foreach_get("vertices", ed)
    ed = ed.reshape(-1, 2)
    n = len(rest)
    deg = np.bincount(ed.ravel(), minlength=n).astype(float)

    def mean_of_neighbours(x):
        acc = np.zeros_like(x)
        np.add.at(acc, ed[:, 0], x[ed[:, 1]])
        np.add.at(acc, ed[:, 1], x[ed[:, 0]])
        return acc / np.maximum(deg, 1.0)[(...,) + (None,) * (x.ndim - 1)]

    # strength: 0 at the kit's edges (hems, collar) and outside, 1 DRAPE_EDGE inside them
    dist = np.where(kit, 1.0, 0.0)
    edge_len = np.linalg.norm(rest[ed[:, 0]] - rest[ed[:, 1]], axis=1).mean()
    for _ in range(int(DRAPE_EDGE / edge_len) + 1):
        dist = np.minimum(dist, mean_of_neighbours(dist))
    g = smoothstep(0.0, 1.0, np.clip(dist * 2.0, 0.0, 1.0)) * kit
    # the legs turn through the stroke, so their skin has no one pose to drape in
    g = (g * (1.0 - smoothstep(0.05, 0.40, bmap.leg)))[:, None]
    me.calc_loop_triangles()
    q = posed.copy()
    nrm = np.zeros_like(q)
    tri = np.empty(len(me.loop_triangles) * 3, np.int64)
    me.loop_triangles.foreach_get("vertices", tri)
    tri = tri.reshape(-1, 3)
    for _ in range(DRAPE_ITERS):
        fn = np.cross(q[tri[:, 1]] - q[tri[:, 0]], q[tri[:, 2]] - q[tri[:, 0]])
        nrm[:] = 0.0
        for k in range(3):
            np.add.at(nrm, tri[:, k], fn)
        nrm /= np.maximum(np.linalg.norm(nrm, axis=1, keepdims=True), 1e-12)
        d = DRAPE_STEP * g * (mean_of_neighbours(q) - q)
        along = (d * nrm).sum(1, keepdims=True)
        d -= (1.0 - DRAPE_IN) * np.minimum(along, 0.0) * nrm
        q += d
    if FEMALE:
        # Compression fabric spans the front of the chest. Unlike the pockets,
        # let it smooth inward too, feathering out before the collar and sleeves.
        front = rest[:, 0] - np.polyval(bmap.panel_line, rest[:, 2])
        chest = smoothstep(0.025, 0.085, front) * (1 - smoothstep(0.10, 0.16, abs(rest[:, 1])))
        chest *= smoothstep(0.19, 0.30, rest[:, 2] - bmap.hip_z)
        for _ in range(16):
            q += 0.55 * g * chest[:, None] * (mean_of_neighbours(q) - q)
    # A little capacity in each jersey pocket. Inflate along the posed cloth normal,
    # tapering to nothing at the stitching, hem and opening; no extra skin weights.
    height = rest[:, 2] - bmap.hip_z - CUT.hem_above_hip
    lateral = rest[:, 1]
    back = np.polyval(bmap.panel_line, rest[:, 2]) - rest[:, 0]
    bag = smoothstep(0.025, 0.065, back) * smoothstep(0.015, 0.05, height)
    bag *= 1 - smoothstep(0.135, 0.165, height)
    centres = np.round(lateral / 0.085) * 0.085
    bag *= np.maximum(0, 1 - ((lateral - centres) / 0.043) ** 2) * (np.abs(lateral) < 0.128)
    q += 0.008 * bag[:, None] * g * nrm
    Ai = np.linalg.inv(A)
    new = np.einsum("vij,vj->vi", Ai[:, :3, :3], q) + Ai[:, :3, 3]
    if FEMALE:
        # Dense rings in the MPFB chest retain a point even after neighbour smoothing.
        # Soft-limit the cloth to a broad curved panel in the standing frame, so
        # compression follows the torso through all efforts without a hard crease.
        x, y, z = new.T
        h = z - (bmap.bones["upperarm_l"][0][2] - 0.144)
        panel = 0.150 - 1.65 * y**2 - 2.6 * h**2 - 0.085 * h
        fade = (1 - smoothstep(0.042, 0.110, abs(h))) * (1 - smoothstep(0.117, 0.168, abs(y)))
        x -= fade * 0.005 * np.logaddexp(0, (x - panel) / 0.005)
    # the kit is painted by where the skin was before the drape: draped in the riding pose,
    # the rest shape is no longer smooth, and hems drawn on it come out ragged
    attr = me.attributes.new(KIT_CO, "FLOAT_VECTOR", "POINT")
    attr.data.foreach_set("vector", rest.ravel())
    moved = np.linalg.norm(q - posed, axis=1)
    me.vertices.foreach_set("co", new.ravel())
    me.update()
    bpy.context.view_layer.update()
    log(
        f"drape: {int((moved > 1e-3).sum())} points moved over 1 mm,"
        f" the most {1000 * moved.max():.0f} mm"
    )


def fit_chamois(rider, fits):
    """Compress the pad against the measured saddle envelope, not the thigh or hip joints."""
    mesh = rider.mesh
    rest = mesh_co(mesh, world=False)
    # Only the narrow central pad can bear on the saddle. The thighs travel past its sides.
    sel = np.where(
        (np.abs(rest[:, 1]) < 0.065)
        & (np.abs(rest[:, 0]) < 0.10)
        & (np.abs(rest[:, 2] - rider.hip_rest.z + 0.13) < 0.065)
    )[0]
    names = [b.name for b in rider.rig.data.bones]
    weights = vertex_weights(mesh, names)[sel]
    weights /= np.maximum(weights.sum(1, keepdims=True), 1e-9)
    top = rider.bike.saddle_tree()
    lift = np.zeros((len(sel), 3))
    depth = np.zeros(len(sel))
    for effort in EFFORTS:
        for frame in range(0, FRAMES, 5):
            rider.pose(frame, dict(fits[effort], rock=EFFORTS[effort][1]))
            mats = np.array([np.array(rider.pose_mat(n)) for n in names])
            skin = np.einsum("vb,bij->vij", weights, mats)
            posed = np.einsum("vij,vj->vi", skin[:, :3, :3], rest[sel]) + skin[:, :3, 3]
            for i, (x, y, z) in enumerate(posed):
                hit = top.ray_cast(Vector((x, y, 1.5)), Vector((0, 0, -1)))[0]
                if hit is None:
                    continue
                excess = hit.z - z - SADDLE_COMPRESSION
                if depth[i] < excess < 0.042:
                    depth[i] = excess
                    lift[i] = np.linalg.solve(skin[i, :3, :3], [0, 0, excess])
    # Share compression across adjacent fabric. This avoids a sharp ridge where
    # the saddle nose sweeps sideways past the pad on alternate downstrokes.
    dist = np.linalg.norm(rest[sel, None, :] - rest[None, sel, :], axis=2)
    kernel = ridge(dist, 0.020)
    lift = 0.3 * lift + 0.7 * (kernel @ lift) / kernel.sum(1, keepdims=True)
    # Fade out before the pad edge; never move the free-swinging inner thigh.
    lift *= (1 - smoothstep(0.040, 0.065, np.abs(rest[sel, 1])))[:, None]
    rest[sel] += lift
    mesh.data.vertices.foreach_set("co", rest.ravel())
    mesh.data.update()
    rider.pose(0, fits[DEFAULT_EFFORT])
    log(
        f"chamois: {np.count_nonzero(depth)} samples lifted, "
        f"maximum {np.linalg.norm(lift, axis=1).max() * 1000:.1f} mm"
    )


def sibling(name):
    """A module from this folder, which Blender does not put on the path."""
    if HERE not in sys.path:
        sys.path.insert(0, HERE)
    return importlib.import_module(name)


def tailoring():
    return sibling("polish_rider_textures")


SHORTS_EDGE = 0.012  # m: longer edges in the shorts are split, or the thighs show facets


def refine_shorts(rider):
    """Split the long edges of the shorts and the jersey's hem: MPFB's are about 23 mm."""
    mesh = rider.mesh
    bmap = BodyMap(rider)
    sel = np.isin(bmap.vertex_labels(), (JERSEY_L, ACCENT_L, SHORTS_L)) & (bmap.arm < 0.01)
    sel &= group_mask(mesh, "body") & (bmap.co[:, 2] < bmap.hip_z + 0.16)
    bm = bmesh.new()
    bm.from_mesh(mesh.data)
    edges = [
        e
        for e in bm.edges
        if sel[e.verts[0].index] and sel[e.verts[1].index] and e.calc_length() > SHORTS_EDGE
    ]
    bmesh.ops.subdivide_edges(bm, edges=edges, cuts=1, use_grid_fill=True)
    bm.to_mesh(mesh.data)
    bm.free()
    mesh.data.update()
    log(f"shorts: {len(edges)} long edges split")


def bend_hips(rider, fits):
    """Shape and weight the shorts for the whole stroke (shape_hips.py), from the skin as it
    was before the drape. Runs after the fit, which it leaves alone."""
    mesh, rig = rider.mesh, rider.rig
    names = [b.name for b in rig.data.bones]
    mats = []
    for effort, step in HIP_FRAMES.items():
        for k in range(0, FRAMES, step):
            rider.pose(k, dict(fits[effort], rock=EFFORTS[effort][1]))
            mats.append([np.array(rider.pose_mat(n)) for n in names])
    bmap = BodyMap(rider)
    cloth = np.isin(bmap.vertex_labels(), (JERSEY_L, ACCENT_L, SHORTS_L))
    cloth &= group_mask(mesh, "body") & (bmap.arm < 0.01)
    W = vertex_weights(mesh, names)
    W /= np.maximum(W.sum(1, keepdims=True), 1e-9)
    mesh.data.calc_loop_triangles()
    tri = np.array([t.vertices[:] for t in mesh.data.loop_triangles])
    co, W2, error = sibling("shape_hips").shape_hips(
        bmap.co,
        W,
        tri,
        names,
        np.array([b.head_local for b in rig.data.bones]),
        np.array([b.tail_local for b in rig.data.bones]),
        np.array(mats),
        cloth.astype(float),
        base=mesh_co(mesh, world=False),
    )
    set_vertex_weights(mesh, names, W2, np.where(np.abs(W2 - W).max(1) > 1e-5)[0])
    mesh.data.vertices.foreach_set("co", co.ravel())
    mesh.data.update()
    bpy.context.view_layer.update()
    log(f"hips: within {1000 * error:.0f} mm of the draped shape at every pedalling frame")


# the frames whose shape the hips are solved for: every Nth of each effort
HIP_FRAMES = {"Pedal": 6, "Pedal_Easy": 15, "Pedal_Hard": 15}


def bend_knees(rider):
    """Keep the inside of the bend from folding back through itself under linear skinning."""
    mesh = rider.mesh
    co = mesh_co(mesh, world=False)
    # The deeper male calf needs a longer transition. At full flexion the old weights
    # reversed adjacent rows behind both knees. Keep the original kneecap and side contours.
    half = 0.120 if FEMALE else 0.160
    for s, _ in SIDES:
        names = [f"thigh_{s}", f"calf_{s}"]
        x, _, z = (co - np.array(rider.rig.data.bones[names[1]].head_local)).T
        weights = vertex_weights(mesh, names)
        total = weights.sum(1)
        back = smoothstep(0.005, -0.030, x)
        blend = back * smoothstep(half + 0.045, half, np.abs(z))
        rows = np.flatnonzero((total > 0.99) & (blend > 0))
        calf = total * smoothstep(half, -half, z)
        weights[:, 1] += blend * (calf - weights[:, 1])
        weights[:, 0] = total - weights[:, 1]
        set_vertex_weights(mesh, names, weights, rows)


def finish_body(rider, fits):
    """The body's last shaping, once the fit is solved (it needs the riding pose)."""
    tailoring().smooth_calves(rider.mesh, rider.rig)
    drape_kit(rider, fits[DEFAULT_EFFORT])
    refine_shorts(rider)  # after the drape, which smooths by a number of edges
    bend_hips(rider, fits)
    fit_chamois(rider, fits)


# The forearms, modelled for the hoods grip (palm in, thumb up). Each section is a flattened
# oval, wider across (radius to ulna, the thumb side up on the hoods) than deep (palm to back),
# tapering from the muscle mass below the elbow to the wrist. Widths in m at t (0 elbow, 1
# wrist) along the lower arm bone; the taper runs between FOREARM_TAPER.
FOREARM_WIDTH = (0.099, 0.055)
FOREARM_DEPTH = (0.064, 0.040)
FOREARM_TAPER = (0.15, 0.95)
FOREARM_SECTIONS = {"elbow": 0.12, "mid": 0.5, "wrist": 0.95}  # where stats.json measures
# muscle bellies on the oval: (angle from the thumb side toward the palm side in deg, angular
# width in deg, peak t, t span, outward share of the radius). The brachioradialis runs along
# the thumb side (the top edge on the hoods); the flexors fill the palm-and-little-finger side.
FOREARM_BELLIES = ((-10.0, 40.0, 0.25, 0.30, 0.13), (140.0, 45.0, 0.22, 0.30, 0.08))
WRIST_BLEND = 0.012  # m each side of the wrist joint over which the skin passes to the hand
CARRY_BY = 0.45  # of the female upper arm: from here down her arm sits on the shared bones
HAND_FADE = (1.5, 1.95)  # down her arm (1 elbow, 2 wrist), where it passes to the shared hand
ELBOW_SPAN = (0.09, 0.06)  # m above and below the female elbow over which it's relaxed
ELBOW_EDGE = 0.009  # m: longer edges there are split first
ELBOW_ITERS = 20  # fewer leave a corner outside the joint, many more a wavy forearm
KNUCKLE_RISE = 0.0015  # m, the knuckles' ridge raised on the back of the hand
KNUCKLE_RADIUS = 0.007  # m


def forearm_frame(rig, s):
    """The lower arm's rest frame: elbow, wrist, length and the unit axis, the thumb side
    (radial, across the palm) and the palm side, both perpendicular to the axis."""
    bones = rig.data.bones
    e = np.array(bones[f"lowerarm_{s}"].head_local)
    w = np.array(bones[f"lowerarm_{s}"].tail_local)
    length = float(np.linalg.norm(w - e))
    a = (w - e) / length
    R = np.array(bones[f"hand_{s}"].matrix_local.to_3x3())
    u = R[:, 0] - (R[:, 0] @ a) * a
    u /= np.linalg.norm(u)
    if u @ (np.array(bones[f"thumb_01_{s}"].head_local) - w) < 0:
        u = -u
    v = R[:, 2] - (R[:, 2] @ a) * a - (R[:, 2] @ u) * u  # bone +Z: the palm side
    v /= np.linalg.norm(v)
    return e, w, length, a, u, v


def forearm_target(t, phi):
    """The section's radius (m) at t along the forearm and angle phi (rad, from the thumb side
    toward the palm side)."""
    k = 1.0 - smoothstep(*FOREARM_TAPER, t)
    half_w = 0.5 * (FOREARM_WIDTH[1] + k * (FOREARM_WIDTH[0] - FOREARM_WIDTH[1]))
    half_d = 0.5 * (FOREARM_DEPTH[1] + k * (FOREARM_DEPTH[0] - FOREARM_DEPTH[1]))
    bulge = np.zeros_like(t)
    for ang, width, peak, span, amp in FOREARM_BELLIES:
        dphi = np.angle(np.exp(1j * (phi - math.radians(ang))))
        along = np.clip(1.0 - ((t - peak) / span) ** 2, 0.0, 1.0) ** 2
        bulge += amp * along * np.exp(-((dphi / math.radians(width)) ** 2))
    # the bellies add to the oval; shrink it so the overall width stays FOREARM_WIDTH
    across = sum(
        amp * np.clip(1.0 - ((t - peak) / span) ** 2, 0.0, 1.0) ** 2
        for _ang, _w, peak, span, amp in FOREARM_BELLIES
    )
    half_w = half_w / (1.0 + 0.5 * across)
    r = half_w * half_d / np.hypot(half_d * np.cos(phi), half_w * np.sin(phi))
    if FEMALE:
        r *= 1 - 0.04 - 0.14 * k  # slimmer, most at the elbow, and tapering more to the wrist
    return r * (1.0 + bulge)


def arm_rows(W, names, s, co, rig, t_range, max_r=0.075):
    """Vertices of the arm (upper arm, lower arm and hand weights over half) within max_r of
    the lower arm's axis and inside t_range along it."""
    e, _w, length, a, u, v = forearm_frame(rig, s)
    cols = [names.index(f"{b}_{s}") for b in ("upperarm", "lowerarm", "hand")]
    d = co - e
    t = d @ a / length
    x, y = d @ u, d @ v
    m = (W[:, cols].sum(1) > 0.5) & (t > t_range[0]) & (t < t_range[1]) & (np.hypot(x, y) < max_r)
    return m, t, x, y


def shape_arms(mesh, rig):
    """Model the forearms and the backs of the hands in the rest pose: one level of
    subdivision on the forearms, each section remapped to the tapered oval of forearm_target,
    the skin passed from the lower arm to the hand within WRIST_BLEND of the wrist (so the
    forearm stays straight and the bend is at the wrist), and the knuckles' ridge raised."""
    names = [b.name for b in rig.data.bones]
    # subdivide: MPFB has about ten rings along each forearm, too few for the taper
    W = vertex_weights(mesh, names)
    co = mesh_co(mesh, world=False)
    sel = np.zeros(len(co), bool)
    for s, _side in SIDES:
        sel |= arm_rows(W, names, s, co, rig, (-0.04, 1.04))[0]
    bm = bmesh.new()
    bm.from_mesh(mesh.data)
    edges = [e for e in bm.edges if sel[e.verts[0].index] and sel[e.verts[1].index]]
    bmesh.ops.subdivide_edges(bm, edges=edges, cuts=1, use_grid_fill=True)
    bm.to_mesh(mesh.data)
    bm.free()
    mesh.data.update()
    W = vertex_weights(mesh, names)
    co = mesh_co(mesh, world=False)
    new = co.copy()
    for s, _side in SIDES:
        e, _w, length, a, u, v = forearm_frame(rig, s)
        m, t, x, y = arm_rows(W, names, s, co, rig, (-0.06, 1.10))
        # the section's middle and half-extents along the thumb and palm axes, per 2 cm of
        # length, smoothed along the arm
        edges_t = np.arange(-0.06, 1.12, 0.06)
        mids = 0.5 * (edges_t[:-1] + edges_t[1:])
        cx, cy, hx, hy = (np.zeros(len(mids)) for _ in range(4))
        for i, (t0, t1) in enumerate(itertools.pairwise(edges_t)):
            b = m & (t >= t0) & (t < t1)
            cx[i] = 0.5 * (x[b].max() + x[b].min())
            cy[i] = 0.5 * (y[b].max() + y[b].min())
            hx[i] = 0.5 * (x[b].max() - x[b].min())
            hy[i] = 0.5 * (y[b].max() - y[b].min())
        rows = np.where(m)[0]
        tr = t[rows]
        ox = np.interp(tr, mids, cx)
        oy = np.interp(tr, mids, cy)
        px, py = x[rows] - ox, y[rows] - oy
        phi = np.arctan2(py, px)
        rho = np.hypot(px, py)
        hx0, hy0 = np.interp(tr, mids, hx), np.interp(tr, mids, hy)
        r0 = hx0 * hy0 / np.hypot(hy0 * np.cos(phi), hx0 * np.sin(phi))
        # keep the mesh's own relief (rho / r0) on the new oval; blend in past the elbow and
        # out over the heel of the hand
        g = smoothstep(0.0, 0.12, tr) * (1.0 - smoothstep(0.97, 1.08, tr))
        rho_new = rho + g * (rho * forearm_target(tr, phi) / r0 - rho)
        new[rows] = (
            e
            + np.outer(tr * length, a)
            + np.outer(ox + rho_new * np.cos(phi), u)
            + np.outer(oy + rho_new * np.sin(phi), v)
        )
        # the wrist: lower arm to hand within WRIST_BLEND of the joint
        jl, jh = names.index(f"lowerarm_{s}"), names.index(f"hand_{s}")
        pair = W[:, jl] + W[:, jh]
        wr = np.where(m & (t > 0.6) & (pair > 0.98 * W.sum(1)))[0]
        share = smoothstep(-WRIST_BLEND, WRIST_BLEND, (t[wr] - 1.0) * length)
        W2 = np.zeros((len(co), 2))
        W2[wr, 0] = pair[wr] * (1.0 - share)
        W2[wr, 1] = pair[wr] * share
        set_vertex_weights(mesh, [f"lowerarm_{s}", f"hand_{s}"], W2, wr)
        # the knuckles: a ridge on the back of the hand over each finger's first joint
        palm = np.array(rig.data.bones[f"hand_{s}"].matrix_local.to_3x3().col[2])
        for f in FINGERS:
            k = np.array(rig.data.bones[f"{f}_01_{s}"].head_local)
            d = co - k
            back = -(d @ palm)
            lateral = np.linalg.norm(d + np.outer(back, palm), axis=1)
            near = (back > 0) & (lateral < 3 * KNUCKLE_RADIUS) & (W[:, jh] + W[:, jl] < 0.99)
            lift = KNUCKLE_RISE * np.exp(-((lateral[near] / KNUCKLE_RADIUS) ** 2))
            new[near] -= np.outer(lift, palm)
    mesh.data.vertices.foreach_set("co", new.ravel())
    mesh.data.update()


def soften_elbows(mesh, rig):
    """Round the female elbows, which shape_arms leaves as they came: a level of subdivision from
    the sleeve down to the forearm's own, then the skin and its upper to lower arm weights relaxed
    together, most at the joint. The slimmer forearm runs into the upper arm, and the skin takes a
    straighter arm than the one it was made in without a crease or corners in the outline."""
    names = [b.name for b in rig.data.bones]

    def elbow_share(co, W):
        """How much each vertex is the elbow's: 1 at the joint, 0 by ELBOW_SPAN either way."""
        share = np.zeros(len(co))
        for s, side in SIDES:
            e, _w, _length, a, _u, _v = forearm_frame(rig, s)
            up = e - np.array(rig.data.bones[f"upperarm_{s}"].head_local)
            mid = a + up / np.linalg.norm(up)
            down = (co - e) @ (mid / np.linalg.norm(mid))
            cols = [names.index(f"{b}_{s}") for b in ("upperarm", "lowerarm")]
            on = (W[:, cols].sum(1) > 0.9) & (np.sign(co[:, 1]) == side)
            above, below = ELBOW_SPAN
            near = np.where(down < 0, smoothstep(-above, 0, down), 1 - smoothstep(0, below, down))
            share = np.maximum(share, np.where(on, near, 0.0))
        return share

    share = elbow_share(mesh_co(mesh, world=False), vertex_weights(mesh, names))
    bm = bmesh.new()
    bm.from_mesh(mesh.data)
    edges = [
        e
        for e in bm.edges
        if min(share[v.index] for v in e.verts) > 0 and e.calc_length() > ELBOW_EDGE
    ]
    bmesh.ops.subdivide_edges(bm, edges=edges, cuts=1, use_grid_fill=True)
    # faces left with five or more sides buckle in the crook when the elbow bends
    split = {f for e in edges if e.is_valid for f in e.link_faces if len(f.verts) > 4}
    bmesh.ops.triangulate(bm, faces=list(split), quad_method="BEAUTY", ngon_method="BEAUTY")
    bm.to_mesh(mesh.data)
    bm.free()
    mesh.data.update()
    W = vertex_weights(mesh, names)
    co = mesh_co(mesh, world=False)
    share = elbow_share(co, W)
    ed = np.empty(len(mesh.data.edges) * 2, np.int64)
    mesh.data.edges.foreach_get("vertices", ed)
    ed = ed.reshape(-1, 2)
    count = np.maximum(np.bincount(ed.ravel(), minlength=len(co)), 1)[:, None]
    cols = [names.index(f"{b}_{s}") for s, _side in SIDES for b in ("upperarm", "lowerarm")]
    both = np.hstack([co, W[:, cols]])
    for _ in range(ELBOW_ITERS):
        near = np.zeros_like(both)
        np.add.at(near, ed[:, 0], both[ed[:, 1]])
        np.add.at(near, ed[:, 1], both[ed[:, 0]])
        both += 0.5 * share[:, None] * (near / count - both)
    mesh.data.vertices.foreach_set("co", both[:, :3].astype(np.float32).ravel())
    mesh.data.update()
    set_vertex_weights(mesh, [names[c] for c in cols], both[:, 3:], np.flatnonzero(share > 0))


def forearm_sections(mesh, rig):
    """Each forearm's width (across, thumb side to little finger side) and depth (palm to back)
    in m at FOREARM_SECTIONS, from where the rest mesh's arm edges cross each section's plane.
    The lower arm is one rigid bone, so the posed forearm keeps these between the joints."""
    names = [b.name for b in rig.data.bones]
    W = vertex_weights(mesh, names)
    co = mesh_co(mesh, world=False)
    ed = np.empty(len(mesh.data.edges) * 2, np.int64)
    mesh.data.edges.foreach_get("vertices", ed)
    ed = ed.reshape(-1, 2)
    res = {}
    for s, _side in SIDES:
        m, t, x, y = arm_rows(W, names, s, co, rig, (-0.2, 1.2))
        e2 = ed[m[ed].all(1)]
        sec = {}
        for name, t0 in FOREARM_SECTIONS.items():
            ta, tb = t[e2[:, 0]], t[e2[:, 1]]
            cross = (ta - t0) * (tb - t0) < 0
            f = ((t0 - ta) / (tb - ta))[cross]
            i, j = e2[cross, 0], e2[cross, 1]
            px = x[i] + f * (x[j] - x[i])
            py = y[i] + f * (y[j] - y[i])
            sec[name] = {
                "t": t0,
                "width": round(float(px.max() - px.min()), 4),
                "depth": round(float(py.max() - py.min()), 4),
            }
        res[s] = sec
    return res


MACRO_HEIGHT = 0.517  # MPFB height macro that gives about RIDER_HEIGHT; scaled exactly after


# =============================================================================================
# Pose
# =============================================================================================
SIDES = (("l", 1), ("r", -1))  # MPFB's left is the bike's non-drive side, +Y
TORSO = ("pelvis", "spine_01", "spine_02", "spine_03", "neck_01", "head")
# of the torso's forward pitch taken by the pelvis; the spine takes the rest, most of it low
# down, so the back is one even curve from the saddle to the shoulders
PELVIS_SHARE = 0.62
SPINE_SHARE = (0.42, 0.35, 0.23)
# The grip (place_hands, then solve_grip). The palm point sits over the hood's body and lifts
# until the palm and knuckles rest on it. Then each joint, knuckle first, closes from its
# relaxed curl about its bone's X until the skin comes GRIP_GAP off the hood, lever or bar,
# within its (open, closed) range in degrees.
# The fit's contact points are measured from the bike's own bars (BikeRef.palm_x/drop_z), so a
# taller head tube or a shorter stem (the endurance build: its bars sit 26 mm back and 19 mm up)
# needs no new constants. The two offsets below are calibrated on the road bike to keep the
# palm and the hook exactly where the old absolute constants had them (0.542 m, 0.802 m): the
# palm behind the hood's front (the horn and lever tip), the Cockpit grip below the tape's top.
HOOD_BACK_FROM_FRONT = 0.0742  # m, palm behind the hood's front (road: 0.6162 - 0.542)
HOOK_BELOW_TAPE_TOP = 0.0924  # m, drop hook below the tape's top (road: 0.8944 - 0.802)
# The aerobar bikes' grip (the TT): no hoods, no drops. A fist closes round each extension's
# rising last run, thumb up, so the wrist is straight and the forearm needs no twist, and the
# forearms lie on the arm rests near the elbows (rest_forearms). The bars were built round this
# arm (bike/build_bike.py), and it is measured from them like every other contact
# (BikeRef.is_aero / aero_grip / aero_pad).
HOOD_OUT = 0.0  # m, the palm point outboard of the hood's middle
AERO_GRIP_SPAN = 0.09  # m, the extension's taped run, along the road, behind its tip
AERO_PAD_SPAN = 0.12  # m, more than an arm rest's length, less than its gap to the bar's tape
AERO_HAND = (2.0, -10.0, 103.0)  # a fist with the thumb up, in line with the forearm
AERO_SEAT = 0.025  # m, the palm point behind the tube: it lies along the finger creases
AERO_UP = 0.020  # m, the palm point above the middle of the taped run
ARM_POLE_AERO = (-0.10, 0.0, -0.35)  # the elbows hang below the shoulders, onto the rests
# deg, each effort's back on aerobars: the forearms never leave the rests, so the back moves less
AERO_BACK = {"Pedal_Easy": 21.0, "Pedal": 18.0, "Pedal_Hard": 15.0}
AERO_CLAV_MAX = 40.0  # deg, how far the shoulders come forward and in to set the elbows down
# The first-person action on aerobars: COCKPIT's hidden body, moved so that the shoulder joints
# are this high (m), just under the camera's view, and the elbows still lie on the rests.
AERO_COCKPIT = {"torso": 95.0, "clav": 0.0, "arm_pole": ARM_POLE_AERO, "shoulder_z": 0.91}

HOOD_LIFT = 0.009  # m, palm point above the hood's top: the thenar pad bulges below it
HOOD_LIFT_RANGE = (-0.015, 0.045)  # m, the lift searched on top of HOOD_LIFT
GRIP_RANGE = {"01": (-10.0, 85.0), "02": (0.0, 100.0), "03": (0.0, 70.0)}
THUMB_RANGE = {"01": (-10.0, 30.0), "02": (0.0, 45.0), "03": (0.0, 50.0)}
GRIP_OPEN = 15.0  # deg, the most a joint opens from its relaxed curl to clear the hood
THUMB_CURL = {"01": 8.0, "02": 18.0, "03": 20.0}  # before the grip is solved
GRIP_REST = {"01": 8.0, "02": 12.0, "03": 8.0}  # before the grip is solved
GRIP_GAP = 0.0008  # m, skin to the hood or lever
GRIP_MISS = 0.010  # m, a finger that closes no nearer than this has nothing to hold
THUMB_SPREAD = 20.0  # deg, the most the thumb's first joint swings out of the bar's way
GRIP_STEP = 1.0  # deg
FINGERS = ("index", "middle", "ring", "pinky")
# The hand on the hood (deg): the wrist-to-knuckle line turned out from straight ahead and
# pitched down, and the palm rolled from facing down toward the bike's centre. A handshake
# grip: the hood's top in the web of the thumb, the palm round its outside, the fingers over
# the lever and the thumb round the inside. Found by a search that every finger touch the hood
# or lever with its tip below its knuckle, and the thumb's tip inside the hood.
HAND_YAW = 0.0
HAND_PITCH = 2.0
HAND_ROLL = 88.0
# The Cockpit action's hands, in the hooks of the drops: a fist round a tube reads at a glance
# from the cockpit camera, where the hoods' handshake grip showed only the thumb's edge of a
# hand hovering over a small hood. The palm meets the hook's outside at BikeRef.drop_z (a
# measured height now, not this file's old 0.802), DROP_BACK behind the tube's middle: far
# enough back that the thumb's base clears the tape and the thumb closes round the inside of
# the bar (further forward it lay through the tape); (yaw, pitch, roll).
DROP_BACK = 0.010
DROP_BACK = 0.010
DROP_ANGLES = (0.0, -10.0, 105.0)
# the elbows' direction from the shoulder-wrist midpoint (x, out, z): back and down, in the
# plane of the arm, so from behind each arm runs straight from the shoulder to the hood
ARM_POLE = (-0.25, 0.0, -0.15)
CLAV_MIN = -5.0  # deg, the least the shoulders protract (drawn back to keep the arms long)
CLAV_MAX = 30.0  # deg, the most the shoulders protract
HIP_X = -0.24  # m, the hip joints behind the BB
HEAD_DOWN = 10.0  # deg, the head tipped down from the gaze line (the eyes look up the road)
NECK_EXTRA = 15.0  # deg, the neck pitched past halfway between the back and the head
CLAV_DROP = 8.0  # deg, the shoulders' drop about the clavicles' line


def joint_basis(grip, bone, default=0.0):
    """A finger joint's pose: its curl about X, after any spread about Y and Z (the thumb's
    first joint, keyed bone + ".y" and ".z")."""
    spread = rot_y(grip.get(bone + ".y", 0.0)) @ rot_z(grip.get(bone + ".z", 0.0))
    return spread @ rot_x(grip.get(bone, default))


def angle_at(a, b, c):
    """Interior angle at b (deg)."""
    u = np.asarray(a) - np.asarray(b)
    v = np.asarray(c) - np.asarray(b)
    cosv = np.dot(u, v) / (np.linalg.norm(u) * np.linalg.norm(v))
    return math.degrees(math.acos(max(-1.0, min(1.0, cosv))))


def frame_from(axis, normal):
    """An orthonormal 3x3 with columns (axis, normal x axis, normal), normal made orthogonal."""
    a = Vector(axis).normalized()
    n = Vector(normal)
    n = (n - n.dot(a) * a).normalized()
    m = Matrix.Identity(3)
    m.col[0] = a
    m.col[1] = n.cross(a)
    m.col[2] = n
    return m


def hand_frame(side, angles=None):
    """The hand's world frame on the bars (columns: wrist to knuckles, across, palm normal),
    from (yaw, pitch, roll) in degrees: the hoods' by default."""
    y, p, r = (math.radians(a) for a in angles or (HAND_YAW, HAND_PITCH, HAND_ROLL))
    axis = (math.cos(p) * math.cos(y), side * math.cos(p) * math.sin(y), -math.sin(p))
    return frame_from(axis, (0.0, -side * math.sin(r), -math.cos(r)))


class Rider:
    """The MPFB body and rig posed on the bike. Torso, clavicles, neck, head and fingers are
    set directly; the arms and legs are solved with Blender IK (constraints, baked later)."""

    def __init__(self, mesh, rig, eyes, bike):
        self.mesh, self.rig, self.bike = mesh, rig, bike
        self.eyes_rest = [Vector(e) for e in eyes]
        self.rest = {b.name: b.matrix_local.copy() for b in rig.data.bones}
        self.parent = {b.name: (b.parent.name if b.parent else None) for b in rig.data.bones}
        pb = rig.pose.bones
        for b in pb:
            b.rotation_mode = "QUATERNION"
        self.head_rest = {b.name: Vector(b.bone.head_local) for b in pb}
        self.tail_rest = {b.name: Vector(b.bone.tail_local) for b in pb}
        self.hip_rest = (self.head_rest["thigh_l"] + self.head_rest["thigh_r"]) / 2
        self.X = {}
        self.hood = {}
        self.palm = {}
        self.cleat_rest = {}
        self.empties = []
        self.setup_hands()
        self.setup_feet()
        self.setup_constraints()

    # ----- rest-pose measurements -----
    def setup_hands(self):
        co = mesh_co(self.mesh, world=False)
        for s, _side in SIDES:
            wrist = self.head_rest[f"hand_{s}"]
            knuckle = self.head_rest[f"middle_01_{s}"]
            axis = (knuckle - wrist).normalized()
            normal = Vector(self.rest[f"hand_{s}"].to_3x3().col[2])  # bone +Z: the palm side
            m = group_mask(self.mesh, f"hand_{s}", 0.6)
            p = co[m]
            t = (p - np.array(wrist)) @ np.array(axis) / (knuckle - wrist).length
            sel = p[(t > 0.35) & (t < 0.75)]
            d = (sel - np.array(wrist)) @ np.array(normal)
            top = sel[np.argsort(d)[-12:]].mean(0)
            self.palm[s] = {"axis": axis, "normal": normal, "point": Vector(top), "wrist": wrist}

    def setup_feet(self):
        for s, _side in SIDES:
            ball = self.head_rest[f"ball_{s}"]
            # the sole is the floor (MPFB stands the feet on z = 0); the cleat sits on the
            # foot's centre line just behind the ball joint. The point that rides the pedal
            # axle is PEDAL_STACK under the cleat's face, so the cleat rests on the pedal's top.
            self.cleat_rest[s] = Vector(
                (
                    ball.x - CLEAT_BEHIND_BALL,
                    ball.y,
                    -(SOLE_THICKNESS + CLEAT_THICKNESS + PEDAL_STACK),
                )
            )

    def empty(self, name):
        ob = bpy.data.objects.new(name, None)
        ob.empty_display_size = 0.05
        bpy.context.scene.collection.objects.link(ob)
        self.empties.append(ob)
        return ob

    def setup_constraints(self):
        pb = self.rig.pose.bones
        self.targets = {}
        for s, _side in SIDES:
            for chain, tip, rotb in (
                ("arm", f"lowerarm_{s}", f"hand_{s}"),
                ("leg", f"calf_{s}", f"foot_{s}"),
            ):
                tgt = self.empty(f"_ik_{chain}_{s}")
                pole = self.empty(f"_pole_{chain}_{s}")
                # elbows and knees are hinges about their bone's X
                pb[tip].lock_ik_y = True
                pb[tip].lock_ik_z = True
                c = pb[tip].constraints.new("IK")
                c.target = tgt
                c.pole_target = pole
                c.chain_count = 2
                c.use_tail = True
                c.use_stretch = False
                c.iterations = 500
                r = pb[rotb].constraints.new("COPY_ROTATION")
                r.target = tgt
                r.target_space = "WORLD"
                r.owner_space = "WORLD"
                self.targets[(chain, s)] = (tgt, pole, c)

    def dispose(self):
        for ob in self.empties:
            bpy.data.objects.remove(ob, do_unlink=True)
        self.empties = []

    # ----- the transforms -----
    def chain_X(self, name, D, parent_X, pivot_rest=None, translate=None):
        """Rigid world transform of a bone: rotate by D about its rest head, which has been
        carried by the parent's transform (or move pivot_rest to translate)."""
        h = self.head_rest[name] if pivot_rest is None else pivot_rest
        to = parent_X @ h if translate is None else translate
        X = Matrix.Translation(to) @ D.to_4x4() @ Matrix.Translation(-h)
        self.X[name] = X
        return X

    def set_basis(self, name):
        par = self.parent[name]
        Xp = self.X.get(par, Matrix.Identity(4)) if par else Matrix.Identity(4)
        rest = self.rest[name]
        basis = (Xp @ rest).inverted() @ self.X[name] @ rest
        self.rig.pose.bones[name].matrix_basis = basis

    def pose(self, frame, P):
        """Pose for a frame. P holds the solved fit: hip (x, z), torso pitch, clavicle
        protraction and the pole angles."""
        phi = math.radians(phi_deg(frame, -1))  # drive side
        rock = math.sin(phi)
        roll = HIP_ROCK_ROLL * rock * P.get("rock", 1.0)
        drop = HIP_ROCK_DROP * math.sin(phi) ** 2 * P.get("rock", 1.0)
        upper = -SHOULDER_COUNTER * rock * P.get("rock", 1.0)
        T = P["torso"]
        pp = T * PELVIS_SHARE
        hip = Vector((P["hip"][0], 0.0, P["hip"][1]))
        # pelvis: pitch about the hip joints, then rock on the saddle about the sit-bone centre
        D_p = rot_y(pp).to_3x3()
        Xp = Matrix.Translation(hip) @ D_p.to_4x4() @ Matrix.Translation(-self.hip_rest)
        c = Vector((P["sit_x"], 0.0, P["saddle_z"]))
        Xp = Matrix.Translation((0.0, 0.0, -drop)) @ rot_about(rot_x(roll), c) @ Xp
        self.X["pelvis"] = Xp
        self.set_basis("pelvis")
        acc = pp
        rolls = (0.3 * roll + 0.7 * upper, upper, upper)
        for i, name in enumerate(("spine_01", "spine_02", "spine_03")):
            acc += (T - pp) * SPINE_SHARE[i]
            D = (rot_x(rolls[i]) @ rot_y(acc)).to_3x3()
            self.chain_X(name, D, self.X[self.parent[name]])
            self.set_basis(name)
        D3 = (rot_x(upper) @ rot_y(acc)).to_3x3()
        for s, side in SIDES:
            D = (
                D3
                @ rot_z(-side * P["clav"]).to_3x3()
                @ rot_x(-side * P.get("clav_drop", CLAV_DROP)).to_3x3()
            )
            self.chain_X(f"clavicle_{s}", D, self.X["spine_03"])
            self.set_basis(f"clavicle_{s}")
        # neck: between the back and the head; head: fixed in the world, looking down the road
        gaze = P["gaze"]
        head_pitch = gaze + P.get("head_down", HEAD_DOWN)
        neck_pitch = 0.5 * (acc + head_pitch) + P.get("neck_extra", NECK_EXTRA)
        self.chain_X("neck_01", rot_y(neck_pitch).to_3x3(), self.X["spine_03"])
        self.set_basis("neck_01")
        self.chain_X(
            "head", rot_y(gaze + P.get("head_down", HEAD_DOWN)).to_3x3(), self.X["neck_01"]
        )
        self.set_basis("head")
        # fingers
        pb = self.rig.pose.bones
        grip = P.get("grip", {})
        for s, _side in SIDES:
            for f in FINGERS:
                for k, a in GRIP_REST.items():
                    pb[f"{f}_{k}_{s}"].matrix_basis = joint_basis(grip, f"{f}_{k}_{s}", a)
            for k, a in THUMB_CURL.items():
                pb[f"thumb_{k}_{s}"].matrix_basis = joint_basis(grip, f"thumb_{k}_{s}", a)
        # arms: palm on the hood, hand fixed in the world
        for s, side in SIDES:
            tgt, pole, con = self.targets[("arm", s)]
            hp = self.palm[s]
            Fr = frame_from(hp["axis"], hp["normal"])
            Fd = hand_frame(side, P.get("hand_angles"))
            Dh = Fd @ Fr.transposed()
            contact = Vector(P["hood"][s] if "hood" in P else self.hood[s])
            wrist = contact - Dh @ (hp["point"] - hp["wrist"])
            rest_rot = self.rest[f"hand_{s}"].to_3x3()
            tgt.matrix_world = Matrix.Translation(wrist) @ (Dh @ rest_rot).to_4x4()
            sh = self.X[f"clavicle_{s}"] @ self.head_rest[f"upperarm_{s}"]
            mid = (sh + wrist) / 2
            ax, ay, az = P.get("arm_pole", ARM_POLE)
            pole.location = mid + Vector((ax, side * ay, az))
            con.pole_angle = P["pole"][("arm", s)]
        # legs: cleat on the pedal axle, sole pitched by the ankling curve
        for s, side in SIDES:
            tgt, pole, con = self.targets[("leg", s)]
            pitch = sole_pitch(frame, side)
            R = rot_y(pitch).to_3x3()
            cleat = Vector(pedal_axle(frame, side))
            ankle = cleat + R @ (self.head_rest[f"foot_{s}"] - self.cleat_rest[s])
            rest_rot = self.rest[f"foot_{s}"].to_3x3()
            tgt.matrix_world = Matrix.Translation(ankle) @ (R @ rest_rot).to_4x4()
            hipj = self.X["pelvis"] @ self.head_rest[f"thigh_{s}"]
            pole.location = Vector(
                ((hipj.x + ankle.x) / 2 + 0.8, side * (PEDAL_Y + 0.023), (hipj.z + ankle.z) / 2)
            )
            con.pole_angle = P["pole"][("leg", s)]
        bpy.context.view_layer.update()

    # ----- measurements of the current pose -----
    def bone_pts(self, name):
        pb = self.rig.pose.bones[name]
        return Vector(pb.head), Vector(pb.tail)

    def knee_angle(self, s):
        hip, knee = self.bone_pts(f"thigh_{s}")
        return angle_at(hip, knee, self.rig.pose.bones[f"calf_{s}"].tail)

    def elbow_bend(self, s):
        sh, el = self.bone_pts(f"upperarm_{s}")
        return 180.0 - angle_at(sh, el, self.rig.pose.bones[f"lowerarm_{s}"].tail)

    def back_angle(self):
        """Hip joints to the base of the neck, from horizontal (the clavicles' protraction
        moves the shoulder joints, so they don't measure the back)."""
        pb = self.rig.pose.bones
        hip = (Vector(pb["thigh_l"].head) + Vector(pb["thigh_r"].head)) / 2
        d = Vector(pb["neck_01"].head) - hip
        return math.degrees(math.atan2(d.z, d.x))

    def pose_mat(self, name):
        return self.rig.pose.bones[name].matrix @ self.rest[name].inverted()

    def cleat_world(self, s):
        return self.pose_mat(f"foot_{s}") @ self.cleat_rest[s]

    def palm_world(self, s):
        return self.pose_mat(f"hand_{s}") @ self.palm[s]["point"]

    def hand_skin(self, s, bones):
        """Rest positions and normalised weights of the hand vertices that follow `bones`
        (with hand_s as their root), for skinning in numpy."""
        names = [f"hand_{s}", *bones]
        W = vertex_weights(self.mesh, names)
        rows = np.where(W[:, 1:].sum(1) > 0.05)[0]
        W = W[rows] / np.maximum(W[rows].sum(1, keepdims=True), 1e-6)
        co = mesh_co(self.mesh, world=False)[rows]
        return rows, W, np.c_[co, np.ones(len(rows))]

    def skin_chain(self, s, bones, curl, W, V):
        """Linear-blend skin V by hand_s (as posed) and the chain `bones` curled about X."""
        hand = f"hand_{s}"
        M = {hand: self.rig.pose.bones[hand].matrix.copy()}
        Ms = [np.array(M[hand] @ self.rest[hand].inverted())]
        for b in bones:
            par = self.parent[b]
            M[b] = M[par] @ self.rest[par].inverted() @ self.rest[b] @ joint_basis(curl, b)
            Ms.append(np.array(M[b] @ self.rest[b].inverted()))
        out = sum(W[:, j : j + 1] * (V @ Ms[j].T) for j in range(len(Ms)))
        return out[:, :3]

    def cockpit_clearance(self, pts):
        """Signed distance (m) of each point to the cockpit (the Fork object: bar, hoods,
        levers); negative inside."""
        fork = self.bike.objs["Fork"]
        tree = self.bike.tree("Fork")
        inv = fork.matrix_world.inverted()
        d = np.full(len(pts), 1.0)
        for i, q in enumerate(pts):
            loc = inv @ Vector(q)
            hit = tree.find_nearest(loc, 0.05)
            if hit[0] is not None:
                # past an edge the nearest face can look away in open air: ask inside() as well
                deep = (loc - hit[0]).dot(hit[1]) < 0 and inside(tree, loc)
                d[i] = -hit[3] if deep else hit[3]
        return d

    def solve_grip(self):
        """Close the fingers and thumbs on the hoods, with the hands where the current pose
        put them. Each joint, knuckle first, starts at its relaxed curl. If its skin (skinned
        here in numpy) is in the cockpit there, it opens by up to GRIP_OPEN to where it's
        clearest. Then it closes until its skin would come nearer than GRIP_GAP (or deeper in
        than it started). The hands are fixed in the world, so one solve holds for every frame.
        Returns {bone: deg}."""
        bpy.context.view_layer.update()
        grip = {}
        for s, _side in SIDES:
            for f in (*FINGERS, "thumb"):
                rng = THUMB_RANGE if f == "thumb" else GRIP_RANGE
                bones = [f"{f}_{k}_{s}" for k in rng]
                _rows, W, V = self.hand_skin(s, bones)
                relax = THUMB_CURL if f == "thumb" else GRIP_REST
                curl = {b: relax[b.split("_")[1]] for b in bones}
                if f == "thumb":
                    self.spread_thumb(s, bones, curl, W, V)
                for j, b in enumerate(bones):
                    moving = W[:, 1 + j :].sum(1) > 0.25
                    lo, hi = rng[b.split("_")[1]]
                    angles = np.arange(lo, hi + 1e-6, GRIP_STEP)
                    clear = []
                    for a in angles:
                        curl[b] = float(a)
                        pts = self.skin_chain(s, bones, curl, W, V)[moving]
                        clear.append(self.cockpit_clearance(pts).min())
                    clear = np.array(clear)
                    rest = relax[b.split("_")[1]]
                    i = int(np.argmin(np.abs(angles - rest)))
                    if clear[i] < GRIP_GAP:  # in the hood relaxed: open a little if that helps
                        near = np.where(angles >= rest - GRIP_OPEN)[0]
                        near = near[angles[near] <= rest]
                        i = int(near[np.argmax(clear[near] - 1e-6 * (rest - angles[near]))])
                    floor = min(GRIP_GAP, clear[i])  # never deeper in than it started
                    while i + 1 < len(angles) and clear[i + 1] >= floor:
                        i += 1  # close until the next step would touch
                    curl[b] = float(angles[i])
                c = self.cockpit_clearance(self.skin_chain(s, bones, curl, W, V)).min()
                if c > GRIP_MISS and f != FINGERS[0] and f != "thumb":
                    # nothing to close on (the hook curves away): curl like the finger beside it
                    beside = FINGERS[FINGERS.index(f) - 1]
                    like = {b: grip[b.replace(f, beside, 1)] for b in bones}
                    c2 = self.cockpit_clearance(self.skin_chain(s, bones, like, W, V)).min()
                    if c2 >= GRIP_GAP:
                        curl, c = like, c2
                grip.update(curl)
                log(
                    f"grip {f}_{s}: "
                    + ", ".join(f"{curl[b]:.0f}" for b in bones)
                    + (
                        f", spread {curl[bones[0] + '.y']:.0f} {curl[bones[0] + '.z']:.0f}"
                        if f == "thumb"
                        else ""
                    )
                    + f" deg, closest {1000 * c:+.1f} mm"
                )
        return grip

    def spread_thumb(self, s, bones, curl, W, V):
        """Swing the thumb's first joint out of the cockpit if its relaxed curl leaves the
        thumb's base inside: the least spread about Y and Z, up to THUMB_SPREAD each way, that
        clears it, or failing that the clearest. Sets curl[bone + ".y"] and ".z"."""
        b = bones[0]
        best, trials = None, []
        steps = np.arange(-THUMB_SPREAD, THUMB_SPREAD + 1e-6, 10.0)
        for y in steps:
            for z in steps:
                trial = dict(curl, **{b + ".y": float(y), b + ".z": float(z)})
                c = self.cockpit_clearance(self.skin_chain(s, bones, trial, W, V)).min()
                trials.append((c, abs(y) + abs(z), y, z))
        clear = [t for t in trials if t[0] >= GRIP_GAP]
        best = min(clear, key=lambda t: t[1]) if clear else max(trials)
        curl[b + ".y"], curl[b + ".z"] = float(best[2]), float(best[3])

    def eye_point(self):
        X = self.pose_mat("head")
        return (X @ self.eyes_rest[0] + X @ self.eyes_rest[1]) / 2

    def calibrate_poles(self, P, frame=0):
        """Find each IK chain's pole angle: the one that puts its middle joint in the plane
        through its root, its target and its pole."""
        for (chain, s), (tgt, pole, _con) in self.targets.items():
            mid = f"{'lowerarm' if chain == 'arm' else 'calf'}_{s}"
            root = f"{'upperarm' if chain == 'arm' else 'thigh'}_{s}"

            def err(a, chain=chain, s=s, mid=mid, root=root, tgt=tgt, pole=pole):
                P["pole"][(chain, s)] = a
                self.pose(frame, P)
                r = Vector(self.rig.pose.bones[root].head)
                m = Vector(self.rig.pose.bones[mid].head)
                t = tgt.matrix_world.translation
                pl = pole.matrix_world.translation
                n = (t - r).cross(pl - r).normalized()
                # the middle joint must bend toward the pole: compare the parts of both that
                # are perpendicular to the root-target line
                u = (t - r).normalized()
                em = (m - r) - (m - r).dot(u) * u
                ep = (pl - r) - (pl - r).dot(u) * u
                side_ok = em.dot(ep) > 0
                return abs((m - r).dot(n)) + (0.0 if side_ok else 1.0)

            grid = np.radians(np.arange(-180, 180, 15))
            best = min(grid, key=err)
            lo, hi = best - math.radians(15), best + math.radians(15)
            for _ in range(30):
                a1 = lo + (hi - lo) * 0.382
                a2 = lo + (hi - lo) * 0.618
                if err(a1) < err(a2):
                    hi = a2
                else:
                    lo = a1
            P["pole"][(chain, s)] = (lo + hi) / 2
            err(P["pole"][(chain, s)])
            log(f"pole {chain}_{s}: {math.degrees(P['pole'][(chain, s)]):.1f} deg")

    def saddle_penetration(self):
        """Deepest body point below the saddle's top (m, positive = into the saddle) and the
        mean position of the points within 2 mm of it."""
        tree = self.bike.saddle_tree()
        co = mesh_co(self.mesh, evaluated=True)
        if not hasattr(self, "seat_mask"):
            # the sitting surface: skin that moves with the pelvis (the thighs pass beside
            # the saddle's nose and are checked with the rest of the body later)
            self.seat_mask = vertex_weights(self.mesh, ["pelvis"])[:, 0] >= 0.5
        sel = np.where(
            self.seat_mask
            & (co[:, 0] > self.bike.saddle_xmin - 0.01)
            & (co[:, 0] < self.bike.saddle_xmax + 0.01)
            & (np.abs(co[:, 1]) < 0.09)
            & (co[:, 2] < 1.1)
        )[0]
        pens = []
        for i in sel:
            p = co[i]
            hit = tree.ray_cast(Vector((p[0], p[1], 1.5)), Vector((0, 0, -1)))
            if hit[0] is None:
                continue
            pen = hit[0].z - p[2]
            if pen > -0.03 and pen < 0.25:
                pens.append((pen, p))
        if not pens:
            return -1.0, None
        depth = max(q for q, _ in pens)
        if os.environ.get("RIDER_DEBUG"):
            pb = self.rig.pose.bones
            worst = max(pens, key=lambda t: t[0])[1]
            log(
                "  worst",
                np.round(worst, 3).tolist(),
                "hip",
                np.round(pb["thigh_l"].head, 3).tolist(),
                "pelvis",
                np.round(pb["pelvis"].head, 3).tolist(),
            )
        near = np.array([p for q, p in pens if q > depth - 0.002])
        return depth, near.mean(0)


# =============================================================================================
# The fit
# =============================================================================================
def solve_fit(rider, bike, effort=DEFAULT_EFFORT, P0=None, iters=8):
    """Fit the torso, the shoulders and the seat to an effort's back angle. From
    scratch, the palms start at their first point on the hoods; from P0 (a solved fit) they stay
    where it put them, with its grip, so every effort holds the bars the same way."""
    if P0 is not None:
        return _fit_loop(rider, copy.deepcopy(P0), effort, iters)
    hood = {}
    for s, side in SIDES:
        if bike.is_aero():
            hood[s] = tuple(float(c) for c in bike.aero_grip(side)[0])
        else:
            hood[s] = hood_point(bike, bike.palm_x(side), side)
    rider.hood = hood
    P: dict[str, Any] = {
        "hip": [HIP_X, 1.13],
        "torso": 48.0,
        "clav": 8.0,
        "gaze": 8.5,
        "sit_x": -0.25,
        "saddle_z": float(bike.saddle_top(-0.25)),
        "rock": 0.0,
        "pole": {k: 0.0 for k in rider.targets},
    }
    return _fit_loop(rider, P, effort, iters)


def _fit_loop(rider, P, effort, iters):
    back_target, _rock, gaze_m = EFFORTS[effort]
    if rider.bike.is_aero():
        back_target = AERO_BACK[effort]
    rider.calibrate_poles(P)

    def bisect(key, lo, hi, f, n=14):
        """Solve f() = 0 for P[key] in [lo, hi], f rising with P[key]."""
        for _ in range(n):
            mid = 0.5 * (lo + hi)
            if isinstance(key, tuple):
                P[key[0]][key[1]] = mid
            else:
                P[key] = mid
            rider.pose(0, P)
            if f() > 0:
                hi = mid
            else:
                lo = mid
        return 0.5 * (lo + hi)

    for it in range(iters):
        # sit: the deepest point sinks SADDLE_COMPRESSION into the saddle
        P["hip"][1] = bisect(
            ("hip", 1), 0.95, 1.30, lambda: SADDLE_COMPRESSION - rider.saddle_penetration()[0]
        )
        # arms: protract the shoulders until the elbows bend ELBOW_BEND, or on aerobars until
        # the forearms lie on their rests
        if P.get("aero"):
            rest_forearms(rider, P, "clav", CLAV_MIN, AERO_CLAV_MAX)
        else:
            P["clav"] = bisect(
                "clav",
                CLAV_MIN,
                CLAV_MAX,
                lambda: 0.5 * (rider.elbow_bend("l") + rider.elbow_bend("r")) - ELBOW_BEND,
            )
        rider.pose(0, P)
        back = rider.back_angle()
        bend = 0.5 * (rider.elbow_bend("l") + rider.elbow_bend("r"))
        depth, c = rider.saddle_penetration()
        eye = rider.eye_point()
        log(
            f"fit {it}: hip {P['hip'][1]:.3f}, torso {P['torso']:.1f}, clav {P['clav']:.1f},"
            f" back {back:.1f}, elbow {bend:.1f}, saddle {depth * 1000:.1f} mm"
            f" at x {c[0] if c is not None else float('nan'):.3f}, eye {np.round(eye, 3).tolist()}"
        )
        if c is not None:
            P["sit_x"] = float(c[0])
        P["gaze"] = math.degrees(math.atan2(eye.z, gaze_m))
        if abs(back - back_target) < 0.2 and it > 0:
            break
        P["torso"] += back - back_target
    if not P.get("aero"):
        rider.calibrate_poles(P)
    P["effort"] = effort
    return P


def hood_point(bike, x, side, dz=0.0):
    """The palm point over the hood at x: HOOD_OUT outboard of the hood's middle and
    HOOD_LIFT + dz above its top."""
    z, y = bike.hood_top(side, x)
    return (x, y + side * HOOD_OUT, z + HOOD_LIFT + dz)


def palm_rows(rider, first_segments):
    """Per side, the vertices that rest on the bars before the fingers close: the palm and
    knuckles, and with first_segments the fingers' first segments."""
    names = [b.name for b in rider.rig.data.bones]
    W = vertex_weights(rider.mesh, names)
    dom = np.array(names)[W.argmax(1)]
    rigid = {}
    for s, _side in SIDES:
        hand = W[:, names.index(f"hand_{s}")]
        fing = np.array(
            [d.endswith(f"_{s}") and d.split("_")[0] in (*FINGERS, "thumb") for d in dom]
        )
        first = np.isin(dom, [f"{f}_01_{s}" for f in FINGERS]) & first_segments
        rigid[s] = np.where((dom == f"hand_{s}") | (fing & (hand > 0.3)) | first)[0]
    return rigid


def seat_palms(rider, P, point, span, rigid, label):
    """Back each palm point off the bars (point(side, d), d in span) until the vertices in
    `rigid` rest GRIP_GAP off the cockpit, bisected to a tenth of a millimetre. The arms follow
    by IK. Then the fingers and thumbs close (solve_grip). Sets P's "hood" and "grip"."""

    def clearance(d):
        P["hood"] = {s: [float(c) for c in point(side, d)] for s, side in SIDES}
        rider.pose(0, P)
        co = mesh_co(rider.mesh, evaluated=True, world=False)
        return min(rider.cockpit_clearance(co[rigid[s]]).min() for s, _ in SIDES)

    lo, hi = span
    for _ in range(10):
        mid = 0.5 * (lo + hi)
        if clearance(mid) > GRIP_GAP:
            hi = mid
        else:
            lo = mid
    worst = clearance(hi)
    log(f"{label}: palm backed off {1000 * hi:+.1f} mm; palm and knuckles {1000 * worst:+.1f} mm")
    rider.calibrate_poles(P)
    rider.pose(0, P)
    P["grip"] = rider.solve_grip()
    rider.pose(0, P)


def place_hands(rider, P):
    """The hoods grip: each palm point lifts off its hood until the palm, knuckles and the
    fingers' first segments rest on it, then the fingers close."""
    seat_palms(
        rider,
        P,
        lambda side, dz: hood_point(rider.bike, rider.bike.palm_x(side), side, dz),
        HOOD_LIFT_RANGE,
        palm_rows(rider, True),
        "hoods",
    )
    rider.hood = {s: tuple(P["hood"][s]) for s, _ in SIDES}


def rest_forearms(rider, P, key, lo, hi):
    """Lay the forearms on the aerobars' rests: P[key] (or P[key[0]][key[1]]) moves the shoulders
    forward from lo to hi, which lowers the elbows, until the skin lies GRIP_GAP off the bars, and
    the arm pole swings the elbows until the forearms cross the middle of the rests."""
    pads = {s: rider.bike.aero_pad(side) for s, side in SIDES}

    def put(value):
        if isinstance(key, tuple):
            P[key[0]][key[1]] = value
        else:
            P[key] = value

    def outboard():
        """How far outside the rests' middle the forearms cross them (m, the two sides' mean)."""
        off = []
        for s, side in SIDES:
            e, w = (np.array(p) for p in rider.bone_pts(f"lowerarm_{s}"))
            t = (pads[s][0] - e[0]) / (w[0] - e[0])
            off.append(side * (e[1] + t * (w[1] - e[1]) - pads[s][1]))
        return sum(off) / len(off)

    def bisect(put, a, b, over):
        for _ in range(11):
            mid = 0.5 * (a + b)
            put(mid)
            rider.pose(0, P)
            a, b = (a, mid) if over() else (mid, b)
        put(0.5 * (a + b))

    ax, _ay, az = P["arm_pole"]

    def swing():
        """Swing the elbows over the rests, wherever the shoulders are."""
        rider.calibrate_poles(P)
        bisect(lambda y: P.update(arm_pole=(ax, y, az)), -1.5, 0.5, lambda: outboard() > 0)
        rider.calibrate_poles(P)
        rider.pose(0, P)

    def low():
        swing()
        return min(d for d, _p in forearm_contact(rider).values()) < GRIP_GAP

    bisect(put, lo, hi, low)
    swing()
    rider.pose(0, P)
    log(
        f"aero: {key} {P[key[0]][key[1]] if isinstance(key, tuple) else P[key]:.3f},"
        f" pole y {P['arm_pole'][1]:+.3f}, forearms {1000 * outboard():+.1f} mm outside the rests,"
        f" elbows {rider.elbow_bend('r'):.1f}; nearest "
        + ", ".join(
            f"{s} {1000 * d:+.1f} mm at ({p[0]:.3f}, {p[1]:.3f}, {p[2]:.3f})"
            for s, (d, p) in forearm_contact(rider).items()
        )
    )


def place_aero(rider, P):
    """The aerobar grip: a fist round each extension's rising last run, thumb up, the wrist in
    line with the forearm. The palm backs off along its own normal until it rests on the tape,
    then the fingers and thumb close round the tube."""
    P["hand_angles"] = AERO_HAND
    P["arm_pole"] = ARM_POLE_AERO
    P["aero"] = True

    def point(side, d):
        c, along, r = rider.bike.aero_grip(side)
        F = hand_frame(side, AERO_HAND)
        return (
            Vector(c + AERO_UP * along) - Vector(F.col[2]) * (r + d) - Vector(F.col[0]) * AERO_SEAT
        )

    seat_palms(rider, P, point, (-0.015, 0.040), palm_rows(rider, False), "aero")
    rider.hood = {s: tuple(P["hood"][s]) for s, _ in SIDES}


def place_grip(rider, P):
    """The bars' grip: the hoods', or the aerobars' where the bike has them."""
    (place_aero if rider.bike.is_aero() else place_hands)(rider, P)


def place_drops(rider, P):
    """The Cockpit action's grip, in the hooks of the drops: the palm against the outside of
    the hook at the measured drop_z, backed off along its own normal until it rests on the
    tape, then the fingers close round the front of the bar and the thumb round the back."""
    P["hand_angles"] = DROP_ANGLES

    def point(side, d):
        c, r = rider.bike.hook(side, rider.bike.drop_z(side))
        F = hand_frame(side, DROP_ANGLES)
        return Vector(c) - Vector(F.col[2]) * (r + d) - Vector(F.col[0]) * DROP_BACK

    seat_palms(rider, P, point, (-0.015, 0.040), palm_rows(rider, False), "drops")


def max_knee(rider, P, step=2):
    """The most open knee over the stroke, both legs (deg)."""
    out = 0.0
    for k in range(0, FRAMES, step):
        rider.pose(k, P)
        out = max(out, rider.knee_angle("l"), rider.knee_angle("r"))
    return out


def solve_proportions(bike, iters=8):
    """Solve the leg length (MPFB's leg-height targets, then the body rescaled to RIDER_HEIGHT)
    so the knee opens to KNEE_AT_BDC at the bottom of the stroke, by the secant method."""
    hist = []
    w = 0.0
    rider = None
    for _ in range(iters):
        if rider is not None:
            rider.dispose()
        mesh, rig, eyes = build_body({"leg": w})
        rider = Rider(mesh, rig, eyes, bike)
        P = solve_fit(rider, bike)
        knee = max_knee(rider, P)
        log(f"proportions: leg {w:+.3f} -> knee at BDC {knee:.2f}")
        hist.append((w, knee))
        if abs(knee - KNEE_AT_BDC) < 0.3:
            break
        if len(hist) < 2:
            w_next = w - (knee - KNEE_AT_BDC) / 35.0  # about 35 deg per unit of leg weight
        else:
            (w0, k0), (w1, k1) = hist[-2], hist[-1]
            w_next = w1 - (k1 - KNEE_AT_BDC) * (w1 - w0) / (k1 - k0)
        w = float(np.clip(w_next, -1.0, 1.0))
    assert rider is not None, "The proportion solver needs at least one iteration"
    # Solve bone lengths once on the shared frame, then fit the new surface to it.
    props = {"leg": hist[-1][0]}
    if FEMALE:
        rider.dispose()
        rider = Rider(*build_body(props, female=True), bike)
        P = solve_fit(rider, bike)
    P["props"] = props
    place_grip(rider, P)
    # the hands moved: fit the shoulders again so the elbows keep ELBOW_BEND
    P = solve_fit(rider, bike, P0=P)
    return rider, P


def solve_efforts(rider, bike, P):
    """Fit every effort from the default one's fit: the same body, palms and grip."""
    fits = {DEFAULT_EFFORT: P}
    for name in EFFORTS:
        if name != DEFAULT_EFFORT:
            fits[name] = solve_fit(rider, bike, name, P0=P)
    for name, Q in fits.items():
        rider.pose(0, Q)
        log(
            f"effort {name}: back {rider.back_angle():.1f}, elbows"
            f" {0.5 * (rider.elbow_bend('l') + rider.elbow_bend('r')):.1f},"
            f" shoulders {Q['clav']:.1f}, knee at BDC {max_knee(rider, Q):.1f}"
        )
    fits[COCKPIT_ACTION] = fit_cockpit(rider, P)
    rider.pose(0, P)
    return fits


def fit_cockpit(rider, P):
    """The Cockpit action's fit: Pedal's, with COCKPIT's upper body. The hands keep Pedal's
    palm points and grip, and the crank keeps its timing and hip rock."""
    Q = copy.deepcopy(P)
    Q.update({k: (list(v) if isinstance(v, tuple) else v) for k, v in COCKPIT.items()})
    Q["action"] = COCKPIT_ACTION
    if rider.bike.is_aero():
        # no drops: the first-person view holds the extensions too, in the same fist
        Q.update(AERO_COCKPIT)
        rider.pose(0, Q)
        Q["hip"][1] += Q.pop("shoulder_z") - rider.bone_pts("upperarm_r")[0].z
        rest_forearms(rider, Q, ("hip", 0), Q["hip"][0] - 0.1, Q["hip"][0] + 0.25)
    else:
        rider.calibrate_poles(Q)
        place_drops(rider, Q)
    views, miss = [], 0.0
    for k in range(0, FRAMES, 4):
        rider.pose(k, Q)
        views.append(cockpit_view(rider))
        for s, _side in SIDES:
            miss = max(miss, (rider.palm_world(s) - Vector(Q["hood"][s])).length)
    log(f"cockpit: the palms miss their grip points by up to {1000 * miss:.1f} mm")
    worst = max(views, key=lambda v: v["seen_upper_body_verts"])
    worst = dict(
        worst,
        camera_to_arms_m=min(v["camera_to_arms_m"] for v in views),
        forearm_entry_t=max(v["forearm_entry_t"] for v in views if v["forearm_entry_t"]),
    )
    log(f"cockpit, the worst of every 4th frame: {worst}")
    Q["view"] = worst
    return Q


def game_camera(cam, loc, pitch_down):
    """The game's camera: at loc, looking down the road (+X), pitched down, GAME_HFOV wide."""
    cam.location = loc
    cam.rotation_euler = (math.radians(90.0 - pitch_down), 0.0, math.radians(-90.0))
    cam.data.type = "PERSP"
    cam.data.sensor_fit = "HORIZONTAL"
    cam.data.angle = math.radians(GAME_HFOV)


def chase_camera_location():
    p = math.radians(CHASE_PITCH)
    return Vector(CHASE_TARGET) - CHASE_DISTANCE * Vector((math.cos(p), 0.0, -math.sin(p)))


def cockpit_view(rider):
    """What the cockpit camera sees of the rider as posed: the vertices of the back, shoulders,
    upper arms and head inside its frustum (16:9), the forearm vertices it sees, where they
    enter the frame (the lowest and most outboard, in -1..1 of the half-frame), and the camera's
    distance to the nearest clavicle or arm vertex."""
    names = [b.name for b in rider.rig.data.bones]
    if not hasattr(rider, "cockpit_groups"):
        W = vertex_weights(rider.mesh, names)
        dom = np.array(names)[W.argmax(1)].astype(str)
        upper = np.isin(dom, ["pelvis", "spine_01", "spine_02", "spine_03", "neck_01", "head"])
        upper |= np.char.startswith(dom, "clavicle") | np.char.startswith(dom, "upperarm")
        fore = np.char.startswith(dom, "lowerarm")
        arms = np.char.startswith(dom, "clavicle") | np.char.startswith(dom, "upperarm") | fore
        # each arm vertex's rest place along its lower arm (0 elbow, 1 wrist)
        rest = mesh_co(rider.mesh, world=False)
        t_fore = np.full(len(rest), np.nan)
        for s, side in SIDES:
            e, _w, length, a, _u, _v = forearm_frame(rider.rig, s)
            m = arms & (np.sign(rest[:, 1]) == side)
            t_fore[m] = (rest[m] - e) @ a / length
        rider.cockpit_groups = (upper, fore, arms, t_fore, dom)
    upper, fore, arms, t_fore, dom = rider.cockpit_groups
    co = mesh_co(rider.mesh, evaluated=True)
    c = np.array(COCKPIT_CAMERA)
    th = math.radians(COCKPIT_PITCH)
    fwd = np.array([math.cos(th), 0.0, -math.sin(th)])
    up = np.array([math.sin(th), 0.0, math.cos(th)])
    tx = math.tan(math.radians(GAME_HFOV / 2))
    ty = tx * 9 / 16
    d = co - c
    z = d @ fwd
    zs = np.maximum(z, 1e-6)
    x = -d[:, 1] / zs / tx  # +Y is the frame's left
    y = (d @ up) / zs / ty
    seen = (z > 0.02) & (np.abs(x) < 1) & (np.abs(y) < 1)
    f = seen & fore
    return {
        "seen_upper_body_verts": int((seen & upper).sum()),
        "seen_upper_body_bones": sorted(set(dom[seen & upper].tolist())),
        "seen_forearm_verts": int(f.sum()),
        "forearm_entry": [round(float(np.abs(x[f]).max()), 2), round(float(y[f].min()), 2)]
        if f.any()
        else None,
        "camera_to_arms_m": round(float(np.linalg.norm(d[arms], axis=1).min()), 3),
        # the forearm's first point in frame, along it from the elbow (0) to the wrist (1)
        "forearm_entry_t": round(float(np.nanmin(t_fore[seen & arms])), 3)
        if (seen & arms).any()
        else None,
    }


def forearm_contact(rider):
    """The forearms' skin against the cockpit (m): per side, the signed distance of the
    nearest forearm vertex to the bars (negative inside) and that vertex's world position.
    On aerobars the forearm rests along its arm cup, so the nearest vertex should sit a
    millimetre or two above it; on drop bars nothing touches."""
    if not hasattr(rider, "_forearm_rows"):
        names = [b.name for b in rider.rig.data.bones]
        rider._forearm_rows = (names, vertex_weights(rider.mesh, names))
    names, W = rider._forearm_rows
    co = mesh_co(rider.mesh, evaluated=True)
    out = {}
    for s, _side in SIDES:
        arm = co[W[:, names.index(f"lowerarm_{s}")] > 0.2]
        d = rider.cockpit_clearance(arm)
        i = int(np.argmin(d))
        out[s] = (float(d[i]), tuple(float(c) for c in arm[i]))
    return out


def fit_report(rider, P):
    out = {}
    for k in (0, 15, 30, 45):
        rider.pose(k, P)
        out[k] = {
            "knee_l": rider.knee_angle("l"),
            "knee_r": rider.knee_angle("r"),
            "cleat_err": max(
                (rider.cleat_world(s) - Vector(pedal_axle(k, side))).length for s, side in SIDES
            ),
            "palm_err": max((rider.palm_world(s) - Vector(rider.hood[s])).length for s, _ in SIDES),
        }
        log(f"frame {k}: " + ", ".join(f"{a} {b:.4f}" for a, b in out[k].items()))
    fc = forearm_contact(rider)
    log(
        "forearm contact: "
        + ", ".join(
            f"{s} {1000 * d:+.1f} mm at ({p[0]:.3f}, {p[1]:.3f}, {p[2]:.3f})"
            for s, (d, p) in fc.items()
        )
    )
    return out


def debug_render(path, cam_loc, target, ortho=None, res=(1200, 900)):
    sc = bpy.context.scene
    sc.render.engine = "BLENDER_WORKBENCH"
    sc.display.shading.light = "STUDIO"
    sc.display.shading.color_type = "MATERIAL"
    sc.render.resolution_x, sc.render.resolution_y = res
    cam = bpy.data.objects.get("_dbgcam")
    if cam is None:
        cam = bpy.data.objects.new("_dbgcam", bpy.data.cameras.new("_dbgcam"))
        sc.collection.objects.link(cam)
    sc.camera = cam
    cam.location = cam_loc
    cam.rotation_euler = (Vector(target) - Vector(cam_loc)).to_track_quat("-Z", "Y").to_euler()
    if ortho:
        cam.data.type = "ORTHO"
        cam.data.ortho_scale = ortho
    else:
        cam.data.type = "PERSP"
        cam.data.lens = 50
    sc.render.filepath = path
    bpy.ops.render.render(write_still=True)


# =============================================================================================
# Gear: helmet, straps, glasses, brows and shoes (built in the rest pose)
# =============================================================================================
ARM_PARTS = ("upperarm", "lowerarm", "hand", "thumb", "index", "middle", "ring", "pinky")
LEG_PARTS = ("thigh", "calf", "foot", "ball")
HELMET_PAD = 0.010  # m, scalp to the helmet's inner shell (pads and hair)
HELMET_SHELL = 0.022  # m, shell thickness at the crown
HELMET_AZ, HELMET_ROWS = 168, 40
# The rim's elevation from the helmet's centre, in degrees, as (a, b, c) of a + b cos(phi) +
# c cos(phi)^2, phi the azimuth from straight ahead: above the brow in front, level over the
# ears, and well down the back of the head, so the shell wraps the skull instead of sitting on
# it like a cap.
HELMET_RIM = (1.0, 18.0, -13.0)
HELMET_TAIL = 0.030  # m, the shell's extra reach at the upper rear: a short aero tail
HELMET_NOSE = 0.006  # m, and over the brow
HELMET_SLIM = 0.006  # m, off the shell's sides
# vent slots, sunk into the shell and painted dark: (centre of d.y, d.x from, d.x to, half
# width in d.y), d the unit direction from the helmet's centre; mirrored for the +Y lanes
HELMET_VENTS = [
    (0.0, 0.32, 0.80, 0.045),
    (0.0, -0.82, -0.30, 0.045),
    (0.22, 0.26, 0.82, 0.048),
    (0.22, -0.86, -0.24, 0.048),
    (0.46, 0.16, 0.62, 0.042),
    (0.46, -0.70, -0.20, 0.042),
]
HELMET_VENT_DEPTH = 0.006  # m


def vent_field(D, edge, scale=1.0):
    """0..1 over unit directions D from the helmet's centre: 1 inside a vent slot, falling to 0
    across its edge, `edge` the share of the slot's half width the fall takes. `scale` shrinks
    the slots about their centre lines."""
    D = np.asarray(D)
    vent = np.zeros(D.shape[:-1], np.float32)
    for yc, x0, x1, w in HELMET_VENTS:
        for sgn in (1, -1) if yc else (1,):
            xm, hl = 0.5 * (x0 + x1), 0.5 * (x1 - x0)
            q = ((D[..., 1] - sgn * yc) / w) ** 2 + ((D[..., 0] - xm) / hl) ** 8
            vent = np.maximum(vent, 1.0 - smoothstep(1.0 - edge, 1.0, q / scale**2))
    vent *= D[..., 2] > 0.3
    # Scoops above the temples and exhausts behind the ears. Use the same signed
    # field for shell displacement, vent liner colour, normal relief and roughness.
    for centre, length, rise in ((0.35, 0.34, 0.33), (-0.49, 0.28, 0.22)):
        dx = D[..., 0] - centre
        dz = D[..., 2] - rise - dx * 0.18
        q = (dz / 0.061) ** 2 + (dx / length) ** 6
        slot = 1 - smoothstep(1.0 - edge, 1.0, q / scale**2)
        vent = np.maximum(vent, slot * (np.abs(D[..., 1]) > 0.54))
    return vent


LENS_R = 0.090  # m, radius of the wraparound lens's cylinder
LENS_GAP = 0.017  # m, front of the eyeball to the lens
SHOE_GAP = 0.004  # m, foot skin to the shoe's outer surface
STRAP_WIDTH, STRAP_THICK = 0.013, 0.0015


def unit(v):
    v = np.asarray(v, float)
    return v / np.linalg.norm(v)


def new_object(name, verts, faces, uvs=None, mats=(), mat_idx=None, groups=None, rig=None):
    """A mesh object from numpy verts and face tuples, with per-corner UVs (list per face),
    material slots, vertex groups {name: weights per vertex} and an armature modifier."""
    me = bpy.data.meshes.new(name)
    me.from_pydata([tuple(v) for v in verts], [], [tuple(f) for f in faces])
    uv = me.uv_layers.new(name="UVMap")
    if uvs is not None:
        flat = [c for f in uvs for c in f]
        uv.data.foreach_set("uv", np.asarray(flat, np.float32).ravel())
    for m in mats:
        me.materials.append(m)
    if mat_idx is not None:
        me.polygons.foreach_set("material_index", np.asarray(mat_idx, np.int32))
    me.validate()
    me.update()
    ob = bpy.data.objects.new(name, me)
    bpy.context.scene.collection.objects.link(ob)
    for g, w in (groups or {}).items():
        vg = ob.vertex_groups.new(name=g)
        w = np.broadcast_to(np.asarray(w, float), (len(verts),))
        for i in np.where(w > 0)[0]:
            vg.add([int(i)], float(w[i]), "REPLACE")
    if rig is not None:
        ob.parent = rig
        mod = ob.modifiers.new("Armature", "ARMATURE")
        mod.object = rig
    return ob


def apply_modifiers(ob):
    """Bake the object's non-armature modifiers into its mesh."""
    arm = [(m.name, m.object) for m in ob.modifiers if m.type == "ARMATURE"]
    for m in list(ob.modifiers):
        if m.type == "ARMATURE":
            ob.modifiers.remove(m)
    dg = bpy.context.evaluated_depsgraph_get()
    me = bpy.data.meshes.new_from_object(
        ob.evaluated_get(dg), preserve_all_data_layers=True, depsgraph=dg
    )
    old = ob.data
    ob.modifiers.clear()
    ob.data = me
    bpy.data.meshes.remove(old)
    for name, rig in arm:
        mod = ob.modifiers.new(name, "ARMATURE")
        mod.object = rig


def shape_toe_box(bm, ankle, side, group):
    """Replace separate toes with one continuous, asymmetric cycling last (mm)."""
    start = ankle.x + 0.109
    # The rest pose is symmetric. Only cut this foot, retaining the instep and collar.
    geom = [v for v in bm.verts if side * v.co.y > 0]
    geom += [e for e in bm.edges if side * e.verts[0].co.y > 0]
    geom += [f for f in bm.faces if side * f.verts[0].co.y > 0]
    bmesh.ops.bisect_plane(
        bm, geom=geom, plane_co=(start, 0, 0), plane_no=(1, 0, 0), clear_outer=True, dist=1e-6
    )
    edges = {
        e
        for e in bm.edges
        if e.is_boundary and all(side * v.co.y > 0 and abs(v.co.x - start) < 1e-5 for v in e.verts)
    }
    # Follow the boundary in reverse winding, keeping one quad per edge.
    edge = edges.pop()
    loop = edge.link_loops[0]
    ring = [loop.link_loop_next.vert, loop.vert]
    while edges:
        edge = next(e for e in ring[-1].link_edges if e in edges)
        edges.remove(edge)
        ring.append(edge.other_vert(ring[-1]))
    if ring.pop() != ring[0]:
        raise ValueError("Shoe forefoot cut did not form a closed loop")
    deform = bm.verts.layers.deform.active
    # Distribute the section evenly, phase aligned to the cut so quads don't twist.
    angles = np.unwrap(
        [
            math.atan2((v.co.z - 0.023) / 0.030, (v.co.y - ankle.y - side * 0.008) / 0.05)
            for v in ring
        ]
    )
    t = np.arange(len(ring)) * math.copysign(math.tau / len(ring), angles[-1] - angles[0])
    t += np.mean(angles - t)

    def round_square(a):
        return np.sign(a) * abs(a) ** 0.71

    for x, centre, width, top, bottom in (
        (119, 7, 53, 51, -7),
        (137, 6, 54, 46, -7),
        (156, 4, 52, 41, -7),
        (174, 1, 48, 38, -6),
        (188, -3, 41, 35, -4),
        (199, -7, 32, 31, -1),
        (206, -10, 21, 27, 3),
        (210, -11, 11, 22, 7),
        (211, -11, 5, 18, 11),
    ):
        new = []
        for angle in t:
            y = centre * side + width * round_square(math.cos(angle))
            z = bottom + (top - bottom) * (0.5 + 0.5 * round_square(math.sin(angle)))
            v = bm.verts.new((ankle.x + 0.001 * x, ankle.y + 0.001 * y, 0.001 * z))
            v[deform][group] = 1.0
            new.append(v)
        for j in range(len(ring)):
            bm.faces.new([ring[j - 1], ring[j], new[j], new[j - 1]]).smooth = True
        ring = new
    bm.faces.new(ring).smooth = True


def solidify(ob, thickness, offset=-1.0, mat_offset=0, group=None, group_factor=1.0, even=True):
    mod = ob.modifiers.new("Solidify", "SOLIDIFY")
    mod.thickness = thickness
    mod.offset = offset
    mod.use_rim = True
    mod.use_even_offset = even  # off where faces are degenerate: even offset explodes there
    mod.use_quality_normals = True
    mod.material_offset = mat_offset
    mod.material_offset_rim = mat_offset
    if group:
        mod.vertex_group = group
        mod.thickness_vertex_group = group_factor
    apply_modifiers(ob)


def tube_mesh(points, normals, width, thick):
    """A flat strap along points: a width x thick rectangle, its thickness along normals."""
    P = np.asarray(points, float)
    N = np.asarray(normals, float)
    T = np.gradient(P, axis=0)
    verts, faces = [], []
    n = len(P)
    for i in range(n):
        t = unit(T[i])
        nn = unit(N[i] - N[i].dot(t) * t)
        b = np.cross(t, nn)
        w = width[i] if np.ndim(width) else width
        for sb, sn in ((-1, -1), (1, -1), (1, 1), (-1, 1)):
            verts.append(P[i] + sb * b * w / 2 + sn * nn * thick / 2)
    for i in range(n - 1):
        for k in range(4):
            a, c = 4 * i + k, 4 * i + (k + 1) % 4
            faces.append((a + 4, c + 4, c, a))
    faces.append((0, 1, 2, 3))
    m = 4 * (n - 1)
    faces.append((m + 3, m + 2, m + 1, m))
    return np.array(verts), faces


def catmull_rom(ctrl, per_seg=10):
    C = [np.asarray(c, float) for c in ctrl]
    C = [2 * C[0] - C[1], *C, 2 * C[-1] - C[-2]]
    out = []
    for i in range(1, len(C) - 2):
        p0, p1, p2, p3 = C[i - 1], C[i], C[i + 1], C[i + 2]
        for k in range(per_seg):
            t = k / per_seg
            out.append(
                0.5
                * (
                    2 * p1
                    + (-p0 + p2) * t
                    + (2 * p0 - 5 * p1 + 4 * p2 - p3) * t * t
                    + (-p0 + 3 * p1 - 3 * p2 + p3) * t**3
                )
            )
    out.append(C[-2])
    return np.array(out)


class Gear:
    """Head landmarks and BVHs of the rest-pose body, and the gear builders."""

    def __init__(self, rider, mats):
        self.rider = rider
        self.mesh, self.rig, self.mats = rider.mesh, rider.rig, mats
        self.E = np.array((rider.eyes_rest[0] + rider.eyes_rest[1]) / 2)
        co = mesh_co(self.mesh, world=False)
        body = group_mask(self.mesh, "body")
        polys = [
            tuple(p.vertices)
            for p in self.mesh.data.polygons
            if all(body[v] for v in p.vertices) and co[p.vertices[0], 2] > self.E[2] - 0.30
        ]
        self.head = BVHTree.FromPolygons([tuple(v) for v in co], polys)
        self.C = self.E + np.array((-0.075, 0.0, 0.020))  # the helmet's centre

    def snap(self, p, off):
        loc, nrm, _, _ = self.head.find_nearest(Vector(p))
        n = np.array(nrm)
        if np.dot(np.asarray(p) - np.array(loc), n) < -0.02:
            n = -n
        return np.array(loc) + n * off, n

    def skull(self, d):
        hit = self.head.ray_cast(Vector(self.C), Vector(d))
        return hit[3] if hit[0] is not None else 0.10

    # ----- helmet -----
    @staticmethod
    def rim_el(phi):
        c = math.cos(phi)
        a, b, q = HELMET_RIM
        return math.radians(a + b * c + q * c * c)

    def helmet_dir(self, phi, i):
        e0 = self.rim_el(phi)
        el = e0 + (math.radians(86.0) - e0) * (i / (HELMET_ROWS - 1)) ** 0.9
        return np.array((math.cos(el) * math.cos(phi), math.cos(el) * math.sin(phi), math.sin(el)))

    def build_helmet(self):
        A, R = HELMET_AZ, HELMET_ROWS
        D = np.array(
            [[self.helmet_dir(2 * math.pi * j / A, i) for j in range(A)] for i in range(R)]
        )
        r = np.array([[self.skull(D[i, j]) for j in range(A)] for i in range(R)])
        for _ in range(24):  # smooth out the hair and the ears' edges
            up = np.vstack([r[1:], r[-1:]])
            dn = np.vstack([r[:1], r[:-1]])
            r = 0.5 * r + 0.125 * (np.roll(r, 1, 1) + np.roll(r, -1, 1) + up + dn)
        level = np.clip(1 - np.abs(D[..., 2] - 0.25), 0, 1)
        tail = HELMET_TAIL * np.clip(-D[..., 0], 0, 1) ** 1.5 * level
        nose = HELMET_NOSE * np.clip(D[..., 0], 0, 1) ** 2 * level
        rout = r + HELMET_PAD + HELMET_SHELL + tail + nose - HELMET_SLIM * D[..., 1] ** 2
        # the dip stays inside the painted slot: the mesh is too coarse for a clean lit edge
        rout = rout - HELMET_VENT_DEPTH * vent_field(D, 0.9, 0.8)
        self.helmet_r = r
        V = (self.C + D * rout[..., None]).reshape(-1, 3)
        top = np.array([self.C + np.array((0.0, 0.0, 1.0)) * (self.skull((0, 0, 1)) + 0.032)])
        V = np.vstack([V, top])
        pole = len(V) - 1
        F, UV = [], []
        for i in range(R - 1):
            for j in range(A):
                jn = (j + 1) % A
                F.append((i * A + j, i * A + jn, (i + 1) * A + jn, (i + 1) * A + j))
                v0, v1 = i / (R - 1) * 0.98, (i + 1) / (R - 1) * 0.98
                UV.append(((j / A, v0), ((j + 1) / A, v0), ((j + 1) / A, v1), (j / A, v1)))
        for j in range(A):
            F.append(((R - 1) * A + j, (R - 1) * A + (j + 1) % A, pole))
            UV.append(((j / A, 0.98), ((j + 1) / A, 0.98), ((j + 0.5) / A, 1.0)))
        rows = np.repeat(np.arange(R), A)
        thick = np.append(np.clip(rows / 6.0, 0, 1), 1.0)
        ob = new_object(
            "Helmet",
            V,
            F,
            UV,
            [self.mats["M_Helmet"], self.mats["M_Strap"]],
            [0] * len(F),
            {"thick": thick, "head": 1.0},
        )
        # shell inward; the inner foam and the vents' walls get M_Strap's black
        solidify(ob, HELMET_SHELL, -1.0, 1, "thick", 0.45)
        ob.vertex_groups.remove(ob.vertex_groups["thick"])
        # a smooth shell with a crisp rim: flat faces showed as ridges
        ob.data.polygons.foreach_set("use_smooth", [True] * len(ob.data.polygons))
        ob.data.set_sharp_from_angle(angle=math.radians(50.0))
        return ob

    def helmet_inner(self, phi, el):
        d = np.array((math.cos(el) * math.cos(phi), math.cos(el) * math.sin(phi), math.sin(el)))
        return self.C + d * (self.skull(d) + HELMET_PAD + 0.002)

    # ----- straps -----
    def build_straps(self):
        E = self.E
        V, F = [], []
        for side in (1, -1):
            front = self.helmet_inner(side * math.radians(70), self.rim_el(math.radians(70)) + 0.06)
            rear = self.helmet_inner(
                side * math.radians(120), self.rim_el(math.radians(120)) + 0.06
            )
            junction = E + np.array((-0.085, side * 0.064, -0.078))
            paths = [
                [front, E + np.array((-0.055, side * 0.074, -0.030)), junction],
                [rear, E + np.array((-0.128, side * 0.064, -0.035)), junction],
                [
                    junction,
                    E + np.array((-0.055, side * 0.050, -0.108)),
                    E + np.array((-0.026, side * 0.010, -0.126)),
                ],
            ]
            for ctrl in paths:
                P = catmull_rom(ctrl, 12)
                S = [self.snap(p, 0.0035) for p in P]
                verts, faces = tube_mesh(
                    [s[0] for s in S], [s[1] for s in S], STRAP_WIDTH, STRAP_THICK
                )
                F += [tuple(len(V) + k for k in f) for f in faces]
                V += list(verts)
        # the buckle under the chin
        c, _n = self.snap(E + np.array((-0.026, 0.0, -0.126)), 0.006)
        bv, bf = box_mesh(c, (0.022, 0.030, 0.008))
        F += [tuple(len(V) + k for k in f) for f in bf]
        V += list(bv)
        return new_object(
            "Straps", np.array(V), F, None, [self.mats["M_Strap"]], None, {"head": 1.0}
        )

    # ----- glasses -----
    def build_glasses(self):
        E = self.E
        cx = E[0] + 0.012 + LENS_GAP - LENS_R
        na, nz = 44, 9
        amax = math.radians(82.0)
        A = np.linspace(-amax, amax, na)
        V, notch = [], []
        for k in range(nz):
            for a in A:
                f = (abs(a) / amax) ** 2
                zb, zt = E[2] - 0.030 + 0.016 * f, E[2] + 0.021 - 0.002 * f
                z = zb + (zt - zb) * k / (nz - 1)
                d = np.array((math.cos(a), math.sin(a), 0.0))
                o = np.array((cx, 0.0, z))
                hit = self.head.ray_cast(Vector(o), Vector(d))
                rr, bad = LENS_R, False
                if hit[0] is not None and hit[3] > LENS_R - 0.005:
                    if abs(LENS_R * math.sin(a)) < 0.026 and z < E[2] + 0.006:
                        bad = True
                    else:
                        rr = hit[3] + 0.006
                V.append(o + d * rr)
                notch.append(bad)
        F = []
        for k in range(nz - 1):
            for j in range(na - 1):
                q = (k * na + j, k * na + j + 1, (k + 1) * na + j + 1, (k + 1) * na + j)
                # wound so the normal faces out, away from the face
                if not any(notch[v] for v in q):
                    F.append(q)
        lens = new_object("Lens", np.array(V), F, None, [self.mats["M_Lens"]], None, {"head": 1.0})
        solidify(lens, 0.0015, 1.0)
        lens.data.polygons.foreach_set("use_smooth", [True] * len(lens.data.polygons))
        lens.data.set_sharp_from_angle(angle=math.radians(40))
        # frame: a bar along the lens's top edge and the temple arms over the ears
        top = np.array(V[(nz - 1) * na : nz * na]) + np.array((0, 0, 0.002))
        out = top - np.array((cx, 0.0, 0.0))
        out[:, 2] = 0
        out /= np.linalg.norm(out, axis=1, keepdims=True)
        FV, FF = [], []
        verts, faces = tube_mesh(top, out, 0.005, 0.004)
        FF += faces
        FV += list(verts)
        for side in (1, -1):
            end = np.array(V[(nz - 1) * na + (na - 1 if side > 0 else 0)])
            ctrl = [
                end + np.array((0, 0, -0.006)),
                E + np.array((-0.075, side * 0.077, 0.012)),
                E + np.array((-0.108, side * 0.076, 0.002)),
            ]
            P = catmull_rom(ctrl, 10)
            S = [(P[0], np.array((0, side, 0.0)))] + [self.snap(p, 0.003) for p in P[1:]]
            verts, faces = tube_mesh([s[0] for s in S], [s[1] for s in S], 0.005, 0.0022)
            FF += [tuple(len(FV) + k for k in f) for f in faces]
            FV += list(verts)
        frame = new_object(
            "GlassesFrame", np.array(FV), FF, None, [self.mats["M_Strap"]], None, {"head": 1.0}
        )
        return [lens, frame]

    # ----- hair and brows -----
    def build_ponytail(self):
        """Short gathered locks below the rear rim, rigid to the head like the helmet."""
        # Sweep a fluted section along the nape. A short tail clears the collar
        # even when the head is tipped back in the lowest riding position.
        path = catmull_rom(
            [
                (-0.156, 0, -0.014, 0.020),
                (-0.207, 0, -0.026, 0.012),
                (-0.232, 0, -0.016, 0.021),
                (-0.268, 0.006, -0.016, 0.022),
                (-0.309, 0.020, -0.035, 0.014),
                (-0.346, 0.024, -0.054, 0.001),
            ],
            per_seg=5,
        )
        verts, faces, slots = [], [], []
        sides = 40
        for i, (point, tangent) in enumerate(
            zip(path, np.gradient(path[:, :3], axis=0), strict=True)
        ):
            up = unit(np.cross((0, 1, 0), tangent))
            across = unit(np.cross(tangent, up))
            for j in range(sides):
                a = j * math.tau / sides
                r = point[3] * (1 + 0.075 * math.cos(9 * a + i * 0.24))
                verts.append(self.E + point[:3] + r * (math.cos(a) * up + math.sin(a) * across))
                if i:
                    k = i * sides + j
                    n = i * sides + (j + 1) % sides
                    faces.append((k - sides, n - sides, n, k))
                    slots.append(int(4 <= i <= 6))
        # Triangulate the tip explicitly: FBX skips tangent export on n-gons.
        end = len(verts) - sides
        for j in range(1, sides - 1):
            faces.append((end, end + j, end + j + 1))
            slots.append(0)
        ob = new_object(
            "Ponytail",
            verts,
            faces,
            mats=[self.mats["M_Hair"], self.mats["M_Strap"]],
            mat_idx=slots,
            groups={"head": 1.0},
        )
        for face in ob.data.polygons:
            face.use_smooth = True
        return ob

    def build_brows(self):
        E = self.E
        V, F = [], []
        n = 9
        for side in (1, -1):
            P, N = [], []
            for k in range(n):
                t = k / (n - 1)
                y = side * (0.013 + 0.040 * t)
                z = E[2] + 0.027 + 0.006 * math.sin(math.pi * t) - 0.004 * t
                hit = self.head.ray_cast(Vector((E[0] + 0.2, y, z)), Vector((-1.0, 0.0, 0.0)))
                p = np.array(hit[0]) + np.array(hit[1]) * 0.0012
                P.append(p)
                N.append(np.array(hit[1]))
            base = len(V)
            for k in range(n):
                w = 0.0075 * (1 - 0.5 * k / (n - 1))
                up = np.array((0.0, 0.0, 1.0))
                up = unit(up - up.dot(N[k]) * N[k])
                V += [P[k] - up * w / 2, P[k] + up * w / 2]
            for k in range(n - 1):
                a = base + 2 * k
                q = (a, a + 2, a + 3, a + 1)
                F.append(q if side > 0 else q[::-1])
        return new_object("Brows", np.array(V), F, None, [self.mats["M_Hair"]], None, {"head": 1.0})

    # ----- shoes -----
    def shoe_masks(self):
        """Per body vertex: the foot share (foot + ball weights), the shoe region and the part
        hidden inside the shoe."""
        co = mesh_co(self.mesh, world=False)
        W = vertex_weights(self.mesh, [f"{b}_{s}" for s in ("l", "r") for b in ("foot", "ball")])
        foot = np.maximum(W[:, 0] + W[:, 1], W[:, 2] + W[:, 3])
        collar = np.zeros(len(co))
        for s, side in SIDES:
            ank = np.array(self.rider.head_rest[f"foot_{s}"])
            m = np.sign(co[:, 1]) == side
            collar[m] = np.interp(
                co[m, 0] - ank[0], [-0.09, -0.03, 0.02, 0.07], [0.078, 0.060, 0.066, 0.098]
            )
        shoe = (foot > 0.4) & (co[:, 2] < collar)
        hidden = shoe & (co[:, 2] < collar - 0.012)
        return shoe, hidden

    def build_shoes(self):
        shoe_v, _ = self.shoe_masks()
        ob = self.mesh.copy()
        ob.data = self.mesh.data.copy()
        ob.name = ob.data.name = "Shoes"
        bpy.context.scene.collection.objects.link(ob)
        ob.modifiers.clear()
        me = ob.data
        bm = bmesh.new()
        bm.from_mesh(me)
        bm.normal_update()
        orig_z = {v: v.co.z for v in bm.verts}
        bm.faces.ensure_lookup_table()
        kill = [f for f in bm.faces if not all(shoe_v[v.index] for v in f.verts)]
        bmesh.ops.delete(bm, geom=kill, context="FACES")
        loose = [v for v in bm.verts if not v.link_faces]
        bmesh.ops.delete(bm, geom=loose, context="VERTS")
        foot = BVHTree.FromBMesh(bm)
        # a shoe is a smooth last, not a sock: round off the toes' clefts, keeping the collar
        inner = [v for v in bm.verts if not v.is_boundary]
        for _ in range(30):
            bmesh.ops.smooth_vert(
                bm, verts=inner, factor=0.5, use_axis_x=True, use_axis_y=True, use_axis_z=True
            )
        bm.normal_update()
        for v in bm.verts:
            v.co += v.normal * SHOE_GAP
            # never inside the foot: at least the gap off its nearest surface
            p, n, _i, _d = foot.find_nearest(v.co)
            if p is not None and (v.co - p).dot(n) < SHOE_GAP:
                v.co = p + n * SHOE_GAP
            if orig_z[v] < 0.008:
                v.co.z = -SOLE_THICKNESS
            v.co.z = max(v.co.z, -SOLE_THICKNESS)
        for s, side in SIDES:
            shape_toe_box(
                bm, self.rider.head_rest[f"foot_{s}"], side, ob.vertex_groups[f"foot_{s}"].index
            )
        bm.to_mesh(me)
        bm.free()
        me.materials.clear()
        me.materials.append(self.mats["M_Shoe"])
        me.polygons.foreach_set("material_index", np.zeros(len(me.polygons), np.int32))
        ob.parent = self.rig
        mod = ob.modifiers.new("Armature", "ARMATURE")
        mod.object = self.rig
        solidify(ob, 0.002, -1.0, even=False)  # the flattened sole has degenerate faces
        # the cleats, rigid to the foot (the solver's cleat point rides with the foot bone)
        for s, side in SIDES:
            c = self.rider.cleat_rest[s]
            z0, z1 = -(SOLE_THICKNESS + CLEAT_THICKNESS), -SOLE_THICKNESS + 0.001
            bv, bf = box_mesh((c.x, c.y, 0.5 * (z0 + z1)), (0.064, 0.054, z1 - z0))
            # Narrow the front tongue where it catches the pedal; keep the solver's
            # contact plane and spindle reference unchanged.
            bv[bv[:, 0] > c.x, 1] = c.y + 0.54 * (bv[bv[:, 0] > c.x, 1] - c.y)
            n0 = len(ob.data.vertices)
            bm = bmesh.new()
            bm.from_mesh(ob.data)
            # Cast from outboard onto the strap. The flared base sinks into the upper;
            # the winding dial and cleat share the foot's rigid rotation.
            ankle = self.rider.head_rest[f"foot_{s}"]
            origin = Vector((ankle.x + 0.062, ankle.y + side * 0.13, 0.047))
            axis = Vector((0, side, 0))
            hit = BVHTree.FromBMesh(bm).ray_cast(origin, -axis, 0.13)[0]
            if hit is not None:
                orient = axis.to_track_quat("Z", "X").to_matrix().to_4x4()
                for depth, offset, lower, upper, steps in (
                    (0.007, 0.000, 0.011, 0.009, 24),
                    (0.004, 0.005, 0.008, 0.007, 16),
                ):
                    bmesh.ops.create_cone(
                        bm,
                        cap_ends=True,
                        segments=steps,
                        radius1=lower,
                        radius2=upper,
                        depth=depth,
                        matrix=Matrix.Translation(hit + axis * offset) @ orient,
                    )
            vs = [bm.verts.new(tuple(p)) for p in bv]
            for f in bf:
                bm.faces.new([vs[k] for k in f])
            # FBX skips tangent space on the entire rider if even one cap is an n-gon.
            bmesh.ops.triangulate(bm, faces=[f for f in bm.faces if len(f.verts) > 4])
            bm.to_mesh(ob.data)
            bm.free()
            idx = list(range(n0, len(ob.data.vertices)))
            for g in ob.vertex_groups:
                g.remove(idx)
            ob.vertex_groups[f"foot_{s}"].add(idx, 1.0, "REPLACE")
        smart_uv(ob)
        return ob

    def remove_hidden_feet(self):
        _, hidden = self.shoe_masks()
        bm = bmesh.new()
        bm.from_mesh(self.mesh.data)
        bm.faces.ensure_lookup_table()
        kill = [f for f in bm.faces if all(hidden[v.index] for v in f.verts)]
        bmesh.ops.delete(bm, geom=kill, context="FACES")
        loose = [v for v in bm.verts if not v.link_faces]
        bmesh.ops.delete(bm, geom=loose, context="VERTS")
        bm.to_mesh(self.mesh.data)
        bm.free()
        log(f"removed {len(kill)} foot faces hidden by the shoes")


def box_mesh(centre, size):
    c = np.asarray(centre, float)
    h = np.asarray(size, float) / 2
    V = np.array([c + h * np.array((x, y, z)) for z in (-1, 1) for y in (-1, 1) for x in (-1, 1)])
    F = [(0, 2, 3, 1), (4, 5, 7, 6), (0, 1, 5, 4), (2, 6, 7, 3), (0, 4, 6, 2), (1, 3, 7, 5)]
    return V, F


def smart_uv(ob):
    bpy.ops.object.select_all(action="DESELECT")
    ob.select_set(True)
    bpy.context.view_layer.objects.active = ob
    bpy.ops.object.mode_set(mode="EDIT")
    bpy.ops.mesh.select_all(action="SELECT")
    bpy.ops.uv.smart_project(angle_limit=math.radians(60), island_margin=0.004)
    bpy.ops.object.mode_set(mode="OBJECT")


# =============================================================================================
# Textures: rasterised in UV space from rest-pose fields
# =============================================================================================
SKIN_L, JERSEY_L, ACCENT_L, SHORTS_L, SOCK_L, HAIR_L = range(6)
KIT_LABELS = (JERSEY_L, ACCENT_L, SHORTS_L, SOCK_L)
CUFF = 0.08  # of the upper arm: the orange band at the sleeve's end
HEM = 0.004  # m, the sleeve's folded hem: a ridge in the normals, a little darker
# The sleeve stays out of the cockpit view, so a tan line marks it there instead: the skin
# under the sleeve is paler, and the pale skin reaches TAN_LINE into the frame along the forearm.
TAN_LINE = 0.01  # m
TAN_PALE = 0.15  # of the tanned skin's colour, mixed toward PALE_SKIN
PALE_SKIN = (0.62, 0.46, 0.37)
SOCK_TOP = 0.62  # of the calf, knee to ankle
# a crew neck: the collar's line above the neck joint at the nape (m), and its fall to the
# front (m per m forward), so the throat is bare
COLLAR = 0.005
COLLAR_FALL = 0.8
# m either side of the sleeve's end over which the drape's slip along the arm is taken out
HEM_STRAIGHT = (0.08, 0.02)
HEM_SNAP = 0.0004  # m, a vertex this near the sleeve's end counts as on it
LABEL_SS = 4  # the kit's regions are sampled this many times per texel each way: clean edges
# The mask textures' channels (R, G, B), for tinting the kit, skin and hair in the engine. Each
# colour here is the one painted into the base colour texture.
GLOVE = (0.018, 0.020, 0.024)
BODY_MASKS = {
    "T_Body_Mask": ("jersey", "accent", "shorts"),
    "T_Body_Mask2": ("socks", "hair", "skin", "gloves"),
}
HELMET_MASK = ("shell", "rim", "vents")
SHOE_MASK = ("upper", "trim", "cleat")
SHADE_NEUTRAL = 0.5  # T_*_Shade's value where the painted colour is the flat one


def tri_arrays(me):
    me.calc_loop_triangles()
    lt = me.loop_triangles
    n = len(lt)
    vi = np.empty(n * 3, np.int64)
    lt.foreach_get("vertices", vi)
    li = np.empty(n * 3, np.int64)
    lt.foreach_get("loops", li)
    pi = np.empty(n, np.int64)
    lt.foreach_get("polygon_index", pi)
    uv = np.empty(len(me.loops) * 2)
    me.uv_layers["UVMap"].data.foreach_get("uv", uv)
    uv = uv.reshape(-1, 2)[li].reshape(n, 3, 2)
    return vi.reshape(n, 3), uv, pi


def rasterize(uv, attrs, size):
    """Interpolate per-corner attributes (T, 3, C) over UV triangles (T, 3, 2) into a
    (size, size, C) image, row 0 at v = 1. Returns the image and its coverage."""
    C = attrs.shape[2]
    out = np.zeros((size, size, C), np.float32)
    cov = np.zeros((size, size), bool)
    px = uv[..., 0] * size - 0.5
    py = (1.0 - uv[..., 1]) * size - 0.5
    for t in range(len(uv)):
        x0, x1, x2 = px[t]
        y0, y1, y2 = py[t]
        d = (y1 - y2) * (x0 - x2) + (x2 - x1) * (y0 - y2)
        if abs(d) < 1e-9:
            continue
        xa = max(math.floor(min(x0, x1, x2)), 0)
        xb = min(math.ceil(max(x0, x1, x2)), size - 1)
        ya = max(math.floor(min(y0, y1, y2)), 0)
        yb = min(math.ceil(max(y0, y1, y2)), size - 1)
        if xb < xa or yb < ya:
            continue
        gy, gx = np.mgrid[ya : yb + 1, xa : xb + 1]
        l0 = ((y1 - y2) * (gx - x2) + (x2 - x1) * (gy - y2)) / d
        l1 = ((y2 - y0) * (gx - x2) + (x0 - x2) * (gy - y2)) / d
        l2 = 1.0 - l0 - l1
        e = -1e-4
        ins = (l0 >= e) & (l1 >= e) & (l2 >= e)
        if not ins.any():
            continue
        a = attrs[t]
        val = l0[ins, None] * a[0] + l1[ins, None] * a[1] + l2[ins, None] * a[2]
        out[gy[ins], gx[ins]] = val
        cov[gy[ins], gx[ins]] = True
    return out, cov


def dilate(img, cov, iters=6):
    """Spread the edge texels into the empty space so mips and seams don't bleed black."""
    img = img.copy()
    m = cov.copy()
    for _ in range(iters):
        acc = np.zeros_like(img)
        cnt = np.zeros(m.shape, np.float32)
        for dy, dx in ((0, 1), (0, -1), (1, 0), (-1, 0)):
            acc += np.roll(np.roll(img * m[..., None], dy, 0), dx, 1)
            cnt += np.roll(np.roll(m, dy, 0), dx, 1)
        new = (~m) & (cnt > 0)
        img[new] = acc[new] / cnt[new][:, None]
        m |= new
    return img


def to_srgb(lin):
    lin = np.clip(lin, 0.0, 1.0)
    return np.where(lin <= 0.0031308, 12.92 * lin, 1.055 * np.power(lin, 1 / 2.4) - 0.055)


def blur(h, n=1):
    for _ in range(n):
        h = (h + np.roll(h, 1, 0) + np.roll(h, -1, 0) + np.roll(h, 1, 1) + np.roll(h, -1, 1)) / 5
    return h


class BodyMap:
    """Where the kit, skin and hair are on the body, from rest-pose position and weights."""

    def __init__(self, rider):
        mesh, rig = rider.mesh, rider.rig
        self.bones = {
            b.name: (np.array(b.head_local), np.array(b.tail_local)) for b in rig.data.bones
        }
        names = [b.name for b in rig.data.bones]
        W = vertex_weights(mesh, names)
        col = {n: i for i, n in enumerate(names)}

        def share(parts):
            idx = [col[n] for n in names if n.rsplit("_", 2)[0] in parts]
            return W[:, idx].sum(1)

        self.arm = share(ARM_PARTS)
        self.leg = share(LEG_PARTS)
        self.head = W[:, [col["neck_01"], col["head"]]].sum(1)
        self.co = mesh_co(mesh, world=False)
        undraped = mesh.data.attributes.get(KIT_CO)
        if undraped is not None:
            flat = np.empty(3 * len(self.co), np.float32)
            undraped.data.foreach_get("vector", flat)
            self.co = flat.reshape(-1, 3).astype(float)
        self.E = np.array((rider.eyes_rest[0] + rider.eyes_rest[1]) / 2)
        self.hip_z = self.bones["thigh_l"][0][2]
        h, t = self.bones["upperarm_l"]
        self.upperarm_len = float(np.linalg.norm(t - h))
        self.sleeve_end = 1.0 - CUT.sleeve_above_elbow / self.upperarm_len
        self.armpit_z = self.bones["upperarm_l"][0][2] - 0.07
        # torso centre line per height
        tor = (self.arm < 0.5) & (self.leg < 0.5) & (self.head < 0.5) & group_mask(mesh, "body")
        z = self.co[tor, 2]
        bins = np.arange(z.min(), z.max() + 0.01, 0.01)
        xs = [self.co[tor][(z >= b) & (z < b + 0.01), 0] for b in bins]
        ok = np.array([len(x) > 0 for x in xs])
        # the middle of the front and back, smoothed: a vertex mean is pulled about by density
        cx = np.array([(x.min() + x.max()) / 2 for x, k in zip(xs, ok, strict=True) if k])
        cx = np.convolve(np.pad(cx, 3, mode="edge"), np.ones(7) / 7, mode="valid")
        self.cz, self.cx = bins[ok] + 0.005, cx
        # the side panel's line: straight through the flanks, hem to armpit
        flank = (self.cz > self.hip_z + CUT.hem_above_hip) & (self.cz < self.armpit_z)
        self.panel_line = np.polyfit(self.cz[flank], self.cx[flank], 1)

    def t_along(self, p, bone):
        """Parameter along the bone (0 head, 1 tail), the side picked by the sign of y."""
        out = np.zeros(len(p))
        for s, side in SIDES:
            h, t = self.bones[f"{bone}_{s}"]
            m = np.sign(p[:, 1]) == side
            ax = t - h
            out[m] = (p[m] - h) @ ax / ax.dot(ax)
        return out

    def labels(self, p, arm, leg, head):
        lab = np.full(len(p), SKIN_L)
        x, z = p[:, 0], p[:, 2]
        neck = self.bones["neck_01"][0]
        below_collar = z < neck[2] + COLLAR - COLLAR_FALL * (x - neck[0])
        is_arm, is_leg = arm > 0.5, leg > 0.5
        torso = ~is_arm & ~is_leg
        hem = self.hip_z + CUT.hem_above_hip
        tua = self.t_along(p, "upperarm")
        tth = self.t_along(p, "thigh")
        tca = self.t_along(p, "calf")
        sleeve = self.sleeve_end
        jersey = (torso & (z > hem) & below_collar) | (is_arm & (tua < sleeve))
        lab[jersey] = JERSEY_L
        cuff = is_arm & (tua > sleeve - CUFF) & (tua < sleeve)
        # the side panel: a straight slab through the flanks, round-ended
        z0, z1 = hem + 0.02 + CUT.panel_half, self.armpit_z - CUT.panel_half
        off = x - np.polyval(self.panel_line, z)
        panel = jersey & torso & (np.hypot(off, z - np.clip(z, z0, z1)) < CUT.panel_half)
        # Split the sleeve binding and carry a narrow safety stripe across the pocket mouths.
        twin = is_arm & (np.abs(tua - sleeve + CUFF + 0.026) < 0.007)
        piping = (
            torso & (off < -0.025) & (np.abs(p[:, 1]) < 0.128) & (np.abs(z - hem - 0.161) < 0.003)
        )
        lab[cuff | panel | twin | piping] = ACCENT_L
        shorts = (torso & (z <= hem)) | (is_leg & (tth < CUT.shorts_end) & (z > 0.2))
        lab[shorts] = SHORTS_L
        lab[is_leg & (tca > SOCK_TOP)] = SOCK_L
        # short hair under the helmet
        r = p - self.E
        zline = np.interp(
            r[:, 0],
            [-0.20, -0.15, -0.11, -0.07, -0.04, 0.0],
            [-0.030, -0.025, 0.005, 0.02, 0.05, 0.055],
        )
        ear = (np.abs(r[:, 1]) > 0.074) & (r[:, 2] < 0.03)
        lab[(head > 0.5) & (r[:, 2] > zline) & ~ear & ~below_collar] = HAIR_L
        return lab

    def vertex_labels(self):
        return self.labels(self.co, self.arm, self.leg, self.head)


def ridge(d, width):
    return np.exp(-((d / width) ** 2))


def arm_relief(p, rig):
    """Height (texel units for normal_from_height) and a gloss share (0..1, lowers roughness)
    for skin at rest positions p: the wrist's flexor tendons, two forearm veins, the extensor
    tendons fanning over the back of the hand, the knuckles' bumps and the creases over the
    finger joints."""
    h = np.zeros(len(p), np.float32)
    gloss = np.zeros(len(p), np.float32)
    bones = rig.data.bones
    for s, side in SIDES:
        m = np.sign(p[:, 1]) == side
        e, _w, length, a, u, v = forearm_frame(rig, s)
        d = p - e
        t = d @ a / length
        x, y = d @ u, d @ v
        r = np.hypot(x, y)
        phi = np.arctan2(y, x)  # 0 the thumb side, +90 deg the palm side, -90 the back
        fore = m & (t > 0.0) & (t < 1.04) & (r < 0.06)
        # flexor tendons over the palm side of the wrist, raised and slightly glossy
        k = smoothstep(0.68, 0.86, t) * (1.0 - smoothstep(0.98, 1.03, t))
        for ang, amp in ((62.0, 0.8), (88.0, 1.0), (112.0, 0.7)):
            dphi = np.angle(np.exp(1j * (phi - math.radians(ang))))
            h += np.where(fore, amp * k * ridge(dphi * r, 0.0025), 0.0)
        # veins: the cephalic up the thumb side's back edge, and a branch across the back
        for c0, c1, wob, t0, t1, amp in (
            (-0.30, -0.45, 0.10, 0.18, 0.92, 1.0),
            (-1.25, -0.55, 0.08, 0.35, 0.80, 0.7),
        ):
            span = (t - t0) / (t1 - t0)
            cphi = c0 + (c1 - c0) * span + wob * np.sin(9.0 * t + 1.3 * c0)
            dphi = np.angle(np.exp(1j * (phi - cphi)))
            k = smoothstep(0.0, 0.15, span) * (1.0 - smoothstep(0.85, 1.0, span))
            vein = np.where(fore, amp * k * ridge(dphi * r, 0.0018), 0.0)
            h += vein
            gloss += 0.5 * vein
        # the back of the hand, in the hand bone's frame (X across, Y along, Z to the palm)
        hb = bones[f"hand_{s}"]
        R = np.array(hb.matrix_local.to_3x3())
        q = (p - np.array(hb.head_local)) @ R
        hand = m & (np.linalg.norm(q, axis=1) < 0.13)
        for f in FINGERS:
            kb = bones[f"{f}_01_{s}"]
            kq = (np.array(kb.head_local) - np.array(hb.head_local)) @ R
            # the extensor tendon: wrist to knuckle on the back, fading in from the wrist
            seg = kq[:2] - np.array([0.0, 0.01])
            rel = q[:, :2] - np.array([0.0, 0.01])
            along = np.clip(rel @ seg / (seg @ seg), 0.0, 1.0)
            dist = np.linalg.norm(rel - np.outer(along, seg), axis=1)
            back = hand & (q[:, 2] < kq[2] + 0.004)
            k = smoothstep(0.15, 0.45, along) * (1.0 - smoothstep(0.85, 1.0, along))
            h += np.where(back, 0.7 * k * ridge(dist, 0.0018), 0.0)
            # the knuckle's bump, and creases across each joint's back
            for j in ("01", "02", "03"):
                jb = bones[f"{f}_{j}_{s}"]
                Rj = np.array(jb.matrix_local.to_3x3())
                dj = (p - np.array(jb.head_local)) @ Rj
                near = m & (np.abs(dj[:, 0]) < 0.010) & (dj[:, 2] < 0) & (np.abs(dj[:, 1]) < 0.012)
                lat = 1.0 - smoothstep(0.004, 0.009, np.abs(dj[:, 0]))
                if j == "01":
                    bump = 1.5 * ridge(np.hypot(dj[:, 0], dj[:, 1]), 0.006)
                    h += np.where(near, bump, 0.0)
                    gloss += np.where(near, 0.3 * bump, 0.0)
                    off, amp = (-0.0045, 0.0045), 0.5
                else:
                    off, amp = (-0.0016, 0.0, 0.0016), 0.6
                crease = sum(ridge(dj[:, 1] - o, 0.0007) for o in off)
                h -= np.where(near, amp * lat * crease, 0.0)
    return h, np.clip(gloss, 0.0, 1.0)


def cut_sleeve_hem(rider):
    """Cut a loop of edges along each sleeve's end, so that every face is wholly sleeve or wholly
    skin. The hem used to cross the faces: the game's skin and kit slots then met in a saw-tooth,
    and the skin slot, which colours bare wrists, took bites out of the hem. The UVs, weights and
    undraped positions stay as they were; the surface only slides along the arm (straighten_hem)."""
    me = rider.mesh.data
    bmap = BodyMap(rider)
    above = (bmap.t_along(bmap.co, "upperarm") - bmap.sleeve_end) * bmap.upperarm_len
    above[np.abs(above) < HEM_SNAP] = 0.0  # near enough: don't leave slivers
    above = np.where((bmap.arm > 0.5) & group_mask(rider.mesh, "body"), above, np.nan)
    bm = bmesh.new()
    bm.from_mesh(me)
    bm.verts.ensure_lookup_table()
    on = {bm.verts[i] for i in np.flatnonzero(above == 0.0)}
    crossing = [
        (e, above[e.verts[0].index], above[e.verts[1].index])
        for e in bm.edges
        if above[e.verts[0].index] * above[e.verts[1].index] < 0.0
    ]
    for e, a, b in crossing:
        on.add(bmesh.utils.edge_split(e, e.verts[0], float(a / (a - b)))[1])
    bmesh.ops.connect_verts(bm, verts=list(on))
    bmesh.ops.triangulate(bm, faces=bm.faces[:])
    bm.to_mesh(me)
    bm.free()
    log(f"sleeve hem: {len(crossing)} edges cut, slid {1e3 * straighten_hem(rider):.1f} mm at most")


def straighten_hem(rider):
    """Take the drape's slip along the arm out of the cloth by each sleeve's end. The hem is cut and
    painted where the arm was before the drape, which slid it to and fro by millimetres: a wavy
    edge. Returns the furthest a vertex moved, m."""
    bmap = BodyMap(rider)  # its positions are the undraped ones
    co = mesh_co(rider.mesh, world=False)
    above = (bmap.sleeve_end - bmap.t_along(bmap.co, "upperarm")) * bmap.upperarm_len
    on_arm = (bmap.arm > 0.5) & group_mask(rider.mesh, "body")
    up, down = HEM_STRAIGHT
    weight = 1 - np.where(above > 0, smoothstep(0.4 * up, up, above), smoothstep(0, down, -above))
    most = 0.0
    for s, side in SIDES:
        h, t = bmap.bones[f"upperarm_{s}"]
        axis = (t - h) / np.linalg.norm(t - h)
        near = on_arm & (np.sign(bmap.co[:, 1]) == side) & (weight > 0)
        slip = (co[near] - bmap.co[near]) @ axis
        # a hem may sit askew, so its best plane stays
        flat = np.column_stack([bmap.co[near] - h, np.ones(near.sum())])
        w = weight[near]
        plane = flat @ np.linalg.lstsq(flat * w[:, None], slip * w, rcond=None)[0]
        move = w * (plane - slip)
        co[near] += move[:, None] * axis
        most = max(most, float(np.abs(move).max()))
    rider.mesh.data.vertices.foreach_set("co", co.astype(np.float32).ravel())
    rider.mesh.data.update()
    return most


def shape_upper_arms(mesh, rig):
    """Shape the sleeve and bare arm together, without moving the elbow or shoulder."""
    # The original rings are up to 30 mm apart, leaving a corner at the peak
    # in stereo. Interpolate the existing UVs and weights before shaping.
    upper = vertex_weights(mesh, ["upperarm_l", "upperarm_r"]).max(axis=1)
    bm = bmesh.new()
    bm.from_mesh(mesh.data)
    edges = [
        e
        for e in bm.edges
        if e.calc_length() > 0.012 and all(upper[v.index] > 0.8 for v in e.verts)
    ]
    split = bmesh.ops.subdivide_edges(bm, edges=edges, cuts=2, use_grid_fill=True)
    new = [v for v in split["geom_split"] if isinstance(v, bmesh.types.BMVert)]
    faces = {f for v in new for f in v.link_faces if len(f.verts) > 3}
    bmesh.ops.triangulate(bm, faces=list(faces))
    bm.to_mesh(mesh.data)
    bm.free()
    mesh.data.update()

    co = mesh_co(mesh, world=False)
    for s, side in SIDES:
        name = f"upperarm_{s}"
        bone = rig.data.bones[name]
        elbow = np.array(bone.tail_local)
        axis = np.array(bone.head_local) - elbow
        axis /= np.linalg.norm(axis)
        # The standing rider faces +X. Project that direction into the arm's
        # cross section rather than relying on the mirrored bones' local roll.
        front = np.array([1.0, 0.0, 0.0]) - axis[0] * axis
        front /= np.linalg.norm(front)
        weight = vertex_weights(mesh, [name])[:, 0]
        arm = weight > 0
        delta = co[arm] - elbow
        along = delta @ axis
        radial = delta - along[:, None] * axis
        radial /= np.maximum(np.linalg.norm(radial, axis=1, keepdims=True), 1e-6)
        outer = side * np.cross(axis, front)

        def lobe(degrees, width, front=front, outer=outer, radial=radial):
            angle = math.radians(degrees)
            direction = math.cos(angle) * front + math.sin(angle) * outer
            return np.exp((radial @ direction - 1) / (1 - math.cos(math.radians(width))))

        # After cockpit grip roll, front is nearly tangent to the inner outline
        # on the drops. Wrap the peak onto the visible face, then hollow the
        # boundary with the triceps. The tucked TT elbows expose the medial
        # face instead, so carry the belly round that side more softly.
        peak = ridge(along - 0.132, np.where(along < 0.132, 0.046, 0.064))
        belly = 0.0125 * lobe(12, 51) + 0.005 * lobe(-109, 46)
        groove = 0.003 * lobe(69, 28) + 0.002 * lobe(-59, 24)
        tendon = ridge(along - 0.059, 0.031) * lobe(5, 55)
        rear = ridge(along - 0.160, 0.082) * lobe(165, 67)
        fade = smoothstep(0.015, 0.050, along) * (1 - smoothstep(0.18, 0.235, along))
        scale = 0.80 if FEMALE else 1.0
        hollow = ridge(along - 0.125, 0.070) * groove
        move = scale * weight[arm] * fade * (peak * belly - hollow - 0.0035 * tendon - 0.012 * rear)
        co[arm] += move[:, None] * radial
    mesh.data.vertices.foreach_set("co", co.astype(np.float32).ravel())
    mesh.data.update()


def glove_finish(p, rig, grain):
    """A knit back inset into a suede palm and knuckle guard. Hand-local metres keep
    the seam continuous across UV islands. Return tint multiplier, height and roughness."""
    shade, height, rough = np.empty((3, len(p)), np.float32)
    for s, side in SIDES:
        pick = p[:, 1] * side > 0
        bone = rig.data.bones[f"hand_{s}"]
        x, y, z = ((p[pick] - np.array(bone.head_local)) @ np.array(bone.matrix_local.to_3x3())).T
        # Signed distance inside a curved panel, tapering into the wrist.
        edge = np.minimum(0.065 - y - 12 * x**2, 0.022 + 0.20 * y - np.abs(x))
        edge = np.minimum(edge, -z)
        knit = smoothstep(-0.001, 0.001, edge)
        seam = ridge(edge, 0.0014)
        thread = ridge(edge + 0.0028, 0.0009) * (0.65 + 0.35 * np.cos(1200 * (y + np.abs(x))))
        weave = np.sin(1550 * (x + y)) * np.sin(1550 * (x - y))
        nap = np.clip(grain[pick], -2, 2)
        detail = knit * weave + 0.42 * nap
        shade[pick] = 0.87 + 0.19 * knit + 0.14 * detail - 0.34 * seam + 0.26 * thread
        height[pick] = 0.42 + 0.19 * detail - 0.48 * seam + 0.24 * thread
        rough[pick] = 0.78 + 0.10 * knit + 0.03 * detail
    return shade, height, rough


def paint_body(rider, out, size, tan_t):
    """The body's colour, normal and roughness textures. tan_t: where along the forearm (0
    elbow, 1 wrist) the cockpit view's frame first cuts it, for the tan line."""
    me = rider.mesh.data
    # fix the quads' diagonals first: a renderer picks them on the posed mesh, and where its
    # pick differs from the one painted through, the hems come out saw-toothed
    bm = bmesh.new()
    bm.from_mesh(me)
    bmesh.ops.triangulate(bm, faces=bm.faces[:])
    bm.to_mesh(me)
    bm.free()
    cut_sleeve_hem(rider)
    bmap = BodyMap(rider)
    vi, uv, _ = tri_arrays(me)
    body = group_mask(rider.mesh, "body")
    keep = body[vi].all(1)  # the helper eyes and lashes overlap the body's UVs
    vi, uv = vi[keep], uv[keep]
    attrs = np.concatenate(
        [bmap.co[vi], bmap.arm[vi][..., None], bmap.leg[vi][..., None], bmap.head[vi][..., None]],
        -1,
    )
    img, cov = rasterize(uv, attrs.astype(np.float32), size)
    p = img[cov][:, :3]
    lab = bmap.labels(p, img[cov][:, 3], img[cov][:, 4], img[cov][:, 5])
    rng = np.random.default_rng(3)
    lo = blur(rng.normal(0, 1, (size, size)), 6) * 6  # low-frequency mottling
    fine = rng.normal(0, 1, (size, size))
    colours = {
        SKIN_L: SKIN,
        JERSEY_L: JERSEY,
        ACCENT_L: ACCENT,
        SHORTS_L: BLACK,
        SOCK_L: WHITE,
        HAIR_L: HAIR,
    }
    lab_img = np.full((size, size), -1)
    lab_img[cov] = lab
    # each region's share of every texel, from a finer raster: hard labels stair-step the hems
    fine_img, fine_cov = rasterize(uv, attrs.astype(np.float32), size * LABEL_SS)
    q = fine_img[fine_cov]
    del fine_img
    fine_lab = np.full(fine_cov.shape, -1)
    fine_lab[fine_cov] = bmap.labels(q[:, :3], q[:, 3], q[:, 4], q[:, 5])
    del q
    share = np.stack(
        [
            (fine_lab == k).reshape(size, LABEL_SS, size, LABEL_SS).mean((1, 3), dtype=np.float32)
            for k in colours
        ],
        -1,
    )
    del fine_lab
    total = share.sum(-1, keepdims=True)
    hard = np.stack([lab_img == k for k in colours], -1)
    share = np.where(total > 0, share / np.maximum(total, 1e-6), hard) * cov[..., None]
    base = share @ np.array(list(colours.values()), np.float32)
    flat = base.copy()
    skin = lab_img == SKIN_L
    base[skin] *= (1 + 0.015 * lo[skin] + 0.004 * fine[skin])[:, None]
    # Warmer ears, cheek planes and lips; cooler stubble just below the jaw.
    # Use head landmarks rather than UV coordinates so skin transitions span islands.
    face = p - bmap.E
    fx, fy, fz = face[:, 0], np.abs(face[:, 1]), face[:, 2]
    cheeks = ridge(fy - 0.044, 0.025) * ridge(fz + 0.032, 0.023)
    lip = ridge(fz + 0.065, 0.006) * ridge(fy, 0.019)
    front = smoothstep(-0.032, -0.002, fx)
    flush = front * (0.31 * cheeks + 0.55 * lip) + 0.22 * smoothstep(0.064, 0.08, fy) * ridge(
        fz, 0.04
    )
    beard = front * ridge(fz + 0.088, 0.029) * (0.16 + 0.035 * fine[cov])
    if FEMALE:
        beard.fill(0)
    tint = (
        1
        + flush[:, None] * np.array([0.24, -0.42, -0.34])
        - beard[:, None] * np.array([1, 0.84, 0.7])
    )
    base[cov] *= np.where(((img[cov][:, 5] > 0.5) & skin[cov])[:, None], tint, 1)
    # the tan line: paler skin from the sleeve down to TAN_LINE past the frame's edge
    pimg = np.zeros((size, size, 3), np.float32)
    pimg[cov] = p
    arm_img = np.zeros((size, size), np.float32)
    arm_img[cov] = img[cov][:, 3]
    t_fore = bmap.t_along(pimg[cov], "lowerarm")
    fore_len = float(np.linalg.norm(np.subtract(*bmap.bones["lowerarm_l"])))
    pale = np.zeros((size, size), np.float32)
    pale[cov] = 1.0 - smoothstep(-0.002, 0.002, (t_fore - tan_t) * fore_len - TAN_LINE)
    pale *= (arm_img > 0.5) & skin
    base = base * (1 - TAN_PALE * pale[..., None]) + TAN_PALE * pale[..., None] * np.array(
        PALE_SKIN, np.float32
    )
    # the sleeve's hem: a little darker over its last few mm
    t_up = np.zeros((size, size), np.float32)
    t_up[cov] = bmap.t_along(pimg[cov], "upperarm")
    from_end = (bmap.sleeve_end - t_up) * bmap.upperarm_len  # m above the sleeve's end
    hem = (arm_img > 0.5) & (from_end > 0) & (from_end < HEM) & np.isin(lab_img, KIT_LABELS)
    base[hem] *= 0.85

    # Road-cycling kit tailoring (captured in both T_Body_Shade and T_Body_Normal so custom
    # kit colours on the Kit page inherit crisp seams, rear pockets, grippers and sock ribs).
    leg_img = np.zeros((size, size), np.float32)
    leg_img[cov] = img[cov][:, 4]
    is_jersey_px = np.isin(lab_img, (JERSEY_L, ACCENT_L))
    is_shorts_px = lab_img == SHORTS_L
    is_sock_px = lab_img == SOCK_L
    z_img = pimg[..., 2]
    x_img = pimg[..., 0]
    y_img = pimg[..., 1]
    hem_z = bmap.hip_z + CUT.hem_above_hip
    # Three rear jersey pockets across the lower back (signature chase-cam detail)
    back_x = np.polyval(bmap.panel_line, z_img)
    is_back = is_jersey_px & (arm_img < 0.5) & (x_img < back_x - 0.025)
    pk_bot, pk_top, pk_w = hem_z + 0.015, hem_z + 0.165, 0.128
    in_pocket = is_back & (z_img > pk_bot) & (z_img < pk_top) & (np.abs(y_img) < pk_w)
    # Pocket top elastic lip + dark recessed opening line right above the lip
    pk_lip = is_back & (np.abs(z_img - pk_top) < 0.008) & (np.abs(y_img) < pk_w + 0.004)
    pk_shadow = (
        is_back & (z_img >= pk_top + 0.004) & (z_img < pk_top + 0.014) & (np.abs(y_img) < pk_w)
    )
    # Vertical stitched dividers splitting the 3 pockets + outer edges
    pk_seams = in_pocket & (
        (np.abs(np.abs(y_img) - 0.043) < 0.003)
        | (np.abs(np.abs(y_img) - (pk_w - 0.003)) < 0.003)
        | (np.abs(z_img - (pk_bot + 0.004)) < 0.004)
    )
    # Subtle jersey waist hem elastic + shoulder/raglan seam
    waist_hem = is_jersey_px & (arm_img < 0.5) & (z_img > hem_z) & (z_img < hem_z + 0.014)
    # Bib-short thigh gripper band (last 3.5 cm of shorts)
    t_th = np.zeros((size, size), np.float32)
    t_th[cov] = bmap.t_along(pimg[cov], "thigh")
    thigh_len = float(np.linalg.norm(np.subtract(*bmap.bones["thigh_l"])))
    shorts_from_end = (CUT.shorts_end - t_th) * thigh_len
    bib_gripper = (
        is_shorts_px & (leg_img > 0.5) & (shorts_from_end > 0.0) & (shorts_from_end < 0.036)
    )
    bib_seam = is_shorts_px & (leg_img > 0.5) & (np.abs(shorts_from_end - 0.036) < 0.003)
    # Cycling sock top cuff rib (top 3.5 cm of sock)
    t_ca = np.zeros((size, size), np.float32)
    t_ca[cov] = bmap.t_along(pimg[cov], "calf")
    calf_len = float(np.linalg.norm(np.subtract(*bmap.bones["calf_l"])))
    sock_from_top = (t_ca - SOCK_TOP) * calf_len
    sock_cuff = is_sock_px & (leg_img > 0.5) & (sock_from_top > 0.0) & (sock_from_top < 0.038)

    # Tension ridges fan out from the side panels; quieter folds below the rear pockets.
    # Work in metres on the undraped body so ridges cross UV islands without a phase jump.
    ay = np.abs(y_img)
    dz = z_img - hem_z
    pull = dz + 0.33 * ay + 0.07 * x_img + 0.007 * np.sin(38 * y_img)
    folds = np.zeros_like(z_img)
    for at, width in ((0.064, 0.004), (0.085, 0.007), (0.134, 0.005), (0.224, 0.007)):
        folds += ridge(pull - at, width) - 0.65 * ridge(pull - at - 1.5 * width, width)
    folds *= is_jersey_px * (arm_img < 0.5) * smoothstep(0.026, 0.14, ay)
    raglan = is_back * ridge(ay - 0.082 - 0.68 * (bmap.armpit_z + 0.07 - z_img), 0.0028)
    binding = is_shorts_px * (leg_img > 0.5) * ridge(ay - 0.128 + 0.035 * t_th, 0.0025)
    base *= (1 + 0.11 * folds - 0.23 * (raglan + binding))[..., None]
    base[pk_shadow] *= 0.60
    base[pk_seams] *= 0.84
    base[pk_lip] *= 0.92
    base[waist_hem] *= 0.86
    base[bib_gripper] *= 0.88
    base[bib_seam] *= 0.82
    base[sock_cuff] *= 0.95

    hair = lab_img == HAIR_L
    base[hair] = (
        base[hair] * 0.8 + 0.2 * np.array(SKIN) * (0.5 + 0.5 * np.clip(fine[hair], 0, 1))[:, None]
    )
    kit = np.isin(lab_img, KIT_LABELS)
    base[kit] *= (1 + 0.01 * lo[kit] + 0.004 * fine[kit])[:, None]
    glove, cuff, piping = tailoring().glove_fields(pimg, skin, rider.rig)
    mitt = glove > 0
    dye, pile, matte = glove_finish(pimg[mitt], rider.rig, fine[mitt])
    glove_colour = (glove - cuff)[..., None] * np.array(GLOVE) + cuff[..., None] * np.array(ACCENT)
    bare = shade_of(base, flat, cov)
    flat = flat * (1 - glove[..., None]) + glove_colour
    glove_colour[mitt] *= dye[:, None]
    base = base * (1 - glove[..., None]) + glove_colour * (1 - 0.26 * piping)[..., None]
    # Red is the shade as painted. Green is the same body without its gloves: bare hands took on
    # the mitts' mesh, seams and cuff as a step at the wrist.
    shades = np.stack([shade_of(base, flat, cov), bare, bare], -1)
    save_png(os.path.join(out, "T_Body_Shade.png"), dilate(shades, cov, 8), "Non-Color")
    base = dilate(base, cov, 8)
    channel = {
        "jersey": JERSEY_L,
        "accent": ACCENT_L,
        "shorts": SHORTS_L,
        "socks": SOCK_L,
        "hair": HAIR_L,
        "skin": SKIN_L,
    }
    order = list(colours)
    for name, chans in BODY_MASKS.items():
        picks = [share[..., order.index(channel[c])] * (1 - glove) for c in chans if c != "gloves"]
        if "accent" in chans:
            picks[chans.index("accent")] += cuff
        if "gloves" in chans:
            picks.append(glove - cuff)
        save_mask(os.path.join(out, f"{name}.png"), picks, cov)
    # normals: a fine knit on the kit, pores on the skin, streaks in the hair
    Y, X = np.mgrid[0:size, 0:size].astype(np.float32)
    knit = 0.5 * np.abs(np.sin(np.pi * X / 3.0 + 0.6 * np.sin(np.pi * Y / 3.0))) + 0.15 * fine
    pores = blur(fine, 1)
    streak = blur(np.roll(fine, 1, 0) + fine + np.roll(fine, -1, 0), 1)
    h = np.where(kit, 0.15 * knit, np.where(hair, 0.4 * streak, 0.05 * pores))
    # the hem's fold, rear pockets, bib grippers, sock cuff rib, and arm tendons/veins
    h = h + 0.8 * ((arm_img > 0.5) & (np.abs(from_end - 0.5 * HEM) < 0.5 * HEM))
    h = h + 1.1 * blur(in_pocket.astype(np.float32), 3)
    h = h + 0.7 * pk_lip.astype(np.float32) - 0.9 * pk_seams.astype(np.float32)
    h = (
        h
        + 0.7 * waist_hem.astype(np.float32)
        + 0.45 * bib_gripper.astype(np.float32)
        - 0.5 * bib_seam.astype(np.float32)
    )
    sock_rib = 0.5 * np.sin(y_img * 420.0 + x_img * 420.0)
    h = h + np.where(sock_cuff, 0.45 + 0.25 * sock_rib, 0.0)
    relief, gloss = np.zeros((size, size), np.float32), np.zeros((size, size), np.float32)
    relief[cov], gloss[cov] = arm_relief(p, rider.rig)
    relief *= skin
    gloss *= skin
    h += 0.82 * folds - 0.48 * (raglan + binding)
    h = h + 0.6 * blur(relief, 1)  # light: the geometry and lighting carry the forms
    gloved = h - 0.42 * piping
    gloved[mitt] += glove[mitt] * pile
    for name, height in (("Normal", gloved), ("NormalBare", h)):
        nrm = normal_from_height(height, 1.0)
        nrm[~cov] = (0.5, 0.5, 1.0)
        save_png(os.path.join(out, f"T_Body_{name}.png"), dilate(nrm, cov, 8), "Non-Color")
    # roughness: the kit's knit, and skin a little oilier over the knuckles, veins and tendons
    rough = np.full((size, size), MATERIALS["M_Kit"][1], np.float32)
    rough[skin] = MATERIALS["M_Skin"][1] + 0.04 * lo[skin] / 6 - 0.10 * blur(gloss, 2)[skin]
    rough -= 0.05 * folds
    rough[kit] += 0.03 * knit[kit] - 0.015
    # as the shade: red with the gloves, green without
    gloved = rough.copy()
    gloved[mitt] += glove[mitt] * (matte - rough[mitt])
    rough = np.clip(np.stack([gloved, rough, rough], -1), 0.3, 1.0)
    rough = dilate(rough, cov, 8)
    save_png(os.path.join(out, "T_Body_BaseColor.png"), to_srgb(base), "sRGB")
    save_png(os.path.join(out, "T_Body_Roughness.png"), rough, "Non-Color")
    return bmap


def save_mask(path, channels, cov):
    """A tint mask: one region per channel, 1 inside it, spread past the UV islands' edges."""
    img = np.stack([np.asarray(c, np.float32) for c in channels], -1)
    data = dilate(img, cov, 8)
    if len(channels) == 4:
        # Alpha is an independent region, not opacity. Preserve RGB even at alpha zero.
        tailoring().save_rgba(path, data[::-1], "Non-Color", alpha=True)
    else:
        save_png(path, data, "Non-Color")


def shade_of(base, flat, cov):
    """The painted colour's brightness over its region's flat colour, SHADE_NEUTRAL where they
    match: the mottling, hems and tan line, to lay over a colour tinted through the masks."""
    lum = np.array((0.2126, 0.7152, 0.0722), np.float32)
    shade = np.full(cov.shape, SHADE_NEUTRAL, np.float32)
    shade[cov] = SHADE_NEUTRAL * (base[cov] @ lum) / np.maximum(flat[cov] @ lum, 1e-6)
    return np.clip(shade, 0, 1)


def paint_helmet(helmet, C, out, size):
    me = helmet.data
    vi, uv, pi = tri_arrays(me)
    mi = np.empty(len(me.polygons), np.int64)
    me.polygons.foreach_get("material_index", mi)
    keep = mi[pi] == 0
    co = mesh_co(helmet, world=False)
    d = co - np.asarray(C)
    d /= np.linalg.norm(d, axis=1, keepdims=True)
    img, cov = rasterize(uv[keep], d[vi[keep]].astype(np.float32), size)
    D = img[cov]
    base = np.zeros((size, size, 3), np.float32)
    col = np.tile(np.array(JERSEY, np.float32), (len(D), 1))
    # the vents: dark slots, their edges sharpened in the normal map
    vent = vent_field(D, 0.25)
    col = col * (1 - vent[:, None]) + np.array(BLACK, np.float32) * vent[:, None]
    el = np.degrees(np.arcsin(np.clip(D[:, 2], -1, 1)))
    c = np.cos(np.arctan2(D[:, 1], D[:, 0]))
    a, b, q = HELMET_RIM
    rim = el < a + b * c + q * c * c + 3.0  # Gear.rim_el
    # Lacquered centre spine and paired retroreflective flashes at the tail.
    offset = np.abs(D[:, 1])
    stripe = 1 - smoothstep(0.015, 0.026, np.abs(offset - 0.105))
    flash = smoothstep(0.70, 0.82, -D[:, 0]) * (1 - smoothstep(0.028, 0.043, np.abs(offset - 0.36)))
    col *= (1 + (1 - vent) * (1.6 * stripe + 1.9 * flash))[:, None]
    col[rim] = BLACK
    base[cov] = col
    mask = np.zeros((size, size, 3), np.float32)
    mask[cov] = np.stack([(1 - vent) * ~rim, rim, vent * ~rim], -1)
    save_png(os.path.join(out, "T_Helmet_Mask.png"), dilate(mask, cov, 8), "Non-Color")
    base = dilate(base, cov, 8)
    h = np.zeros((size, size), np.float32)
    lip = vent_field(D, 0.45, 1.24) - vent
    h[cov] = -vent + 0.30 * lip
    rough = np.zeros_like(base)
    rough[cov] = (0.27 + 0.46 * vent + 0.12 * rim)[:, None]
    save_png(os.path.join(out, "T_Helmet_Roughness.png"), dilate(rough, cov, 8), "Non-Color")
    nrm = normal_from_height(blur(h, 1), 2.0)
    nrm[~cov] = (0.5, 0.5, 1.0)
    save_png(os.path.join(out, "T_Helmet_BaseColor.png"), to_srgb(base), "sRGB")
    save_png(os.path.join(out, "T_Helmet_Normal.png"), dilate(nrm, cov, 8), "Non-Color")


def mask_stats():
    """The mask textures' channels and the linear colours painted through them."""
    body = {
        "jersey": JERSEY,
        "accent": ACCENT,
        "shorts": BLACK,
        "socks": WHITE,
        "hair": HAIR,
        "skin": SKIN,
        "gloves": GLOVE,
    }
    return {
        **{k: {c: body[c] for c in v} for k, v in BODY_MASKS.items()},
        "T_Helmet_Mask": dict(zip(HELMET_MASK, (JERSEY, BLACK, BLACK), strict=True)),
        "T_Shoe_Mask": dict(zip(SHOE_MASK, (WHITE, BLACK, CLEAT), strict=True)),
        "shade_neutral": SHADE_NEUTRAL,
    }


def paint_shoes(shoes, rider, out, size):
    me = shoes.data
    vi, uv, _ = tri_arrays(me)
    co = mesh_co(shoes, world=False)
    img, cov = rasterize(uv, co[vi].astype(np.float32), size)
    p = img[cov]
    ank = np.zeros((len(p), 3))
    for s, side in SIDES:
        ank[np.sign(p[:, 1]) == side] = np.array(rider.head_rest[f"foot_{s}"])
    rx, z = p[:, 0] - ank[:, 0], p[:, 2]
    col = np.tile(np.array(WHITE, np.float32), (len(p), 1))
    black = (
        (z < 0.009) | ((rx < -0.035) & (z < 0.058)) | ((np.abs(rx - 0.062) < 0.011) & (z > 0.032))
    )
    col[black] = BLACK
    cleat = z < -SOLE_THICKNESS - 0.0005
    col[cleat] = CLEAT
    base = np.zeros((size, size, 3), np.float32)
    base[cov] = col
    mask = np.zeros((size, size, 3), np.float32)
    mask[cov] = np.stack([~black & ~cleat, black & ~cleat, cleat], -1)
    save_png(os.path.join(out, "T_Shoe_Mask.png"), dilate(mask, cov, 8), "Non-Color")
    # perforations on the toe box
    # Stagger laser perforations in shoe space. The welded toe guard follows the last.
    lateral = np.abs(p[:, 1]) - np.abs(ank[:, 1])
    row = np.floor(rx / 0.006)
    u = (rx / 0.006) % 1 - 0.5
    v = (lateral / 0.006 + 0.5 * (row % 2)) % 1 - 0.5
    holes = 1 - smoothstep(0.12, 0.24, np.hypot(u, v))
    seam = ridge(rx - 0.165 + 8 * lateral**2, 0.0016) + ridge(z - 0.012, 0.0013)
    holes *= (rx > 0.098) & (rx < 0.161 - 8 * lateral**2) & (z > 0.02) & ~black
    h = np.zeros(cov.shape, np.float32)
    h[cov] = 0.3 * black - 0.65 * holes - 0.42 * seam
    base[cov] *= (1 - 0.58 * holes - 0.28 * seam)[:, None]
    nrm = normal_from_height(h, 1.5)
    nrm[~cov] = (0.5, 0.5, 1.0)
    save_png(os.path.join(out, "T_Shoe_BaseColor.png"), to_srgb(dilate(base, cov, 8)), "sRGB")
    save_png(os.path.join(out, "T_Shoe_Normal.png"), dilate(nrm, cov, 8), "Non-Color")


# =============================================================================================
# Materials
# =============================================================================================
# name: (base colour or texture prefix, roughness, extra Principled inputs)
MATERIALS = {
    "M_Skin": ("T_Body", 0.50, {"Subsurface Weight": 0.12}),
    "M_Kit": ("T_Body", 0.62, {"Sheen Weight": 0.16}),
    "M_Helmet": ("T_Helmet", 0.30, {"Coat Weight": 0.55, "Coat Roughness": 0.14}),
    "M_Lens": ((0.025, 0.090, 0.145), 0.09, {"Metallic": 0.65, "Coat Weight": 0.8}),
    "M_Shoe": ("T_Shoe", 0.38, {}),
    "M_Strap": (BLACK, 0.80, {}),
    "M_Hair": (HAIR, 0.80, {}),
}


def make_materials(out):
    mats = {}
    for name, (base, rough, extra) in MATERIALS.items():
        m = bpy.data.materials.get(name) or bpy.data.materials.new(name)
        nt = m.node_tree
        bsdf = nt.nodes.get("Principled BSDF")
        bsdf.inputs["Roughness"].default_value = rough
        for k, v in extra.items():
            if k in bsdf.inputs:
                bsdf.inputs[k].default_value = v
        if isinstance(base, str):
            m["textures"] = base
        else:
            bsdf.inputs["Base Color"].default_value = (*base, 1.0)
        mats[name] = m
    return mats


def hook_textures(mats, out):
    """Wire the saved PNGs into the textured materials (after painting)."""
    for name, m in mats.items():
        prefix = m.get("textures")
        if not prefix:
            continue
        nt = m.node_tree
        bsdf = nt.nodes.get("Principled BSDF")
        bc = nt.nodes.new("ShaderNodeTexImage")
        bc.image = bpy.data.images.load(
            os.path.join(out, f"{prefix}_BaseColor.png"), check_existing=True
        )
        nt.links.new(bc.outputs["Color"], bsdf.inputs["Base Color"])
        nm = nt.nodes.new("ShaderNodeTexImage")
        nm.image = bpy.data.images.load(
            os.path.join(out, f"{prefix}_Normal.png"), check_existing=True
        )
        nm.image.colorspace_settings.name = "Non-Color"
        nmap = nt.nodes.new("ShaderNodeNormalMap")
        nt.links.new(nm.outputs["Color"], nmap.inputs["Color"])
        nt.links.new(nmap.outputs["Normal"], bsdf.inputs["Normal"])
        path = os.path.join(out, f"{prefix}_Roughness.png")
        if os.path.exists(path):
            rt = nt.nodes.new("ShaderNodeTexImage")
            rt.image = bpy.data.images.load(path, check_existing=True)
            rt.image.colorspace_settings.name = "Non-Color"
            nt.links.new(rt.outputs["Color"], bsdf.inputs["Roughness"])
        if name == "M_Skin":
            bsdf.inputs["Subsurface Radius"].default_value = (1.0, 0.45, 0.22)
            bsdf.inputs["Subsurface Scale"].default_value = 0.0016


def assign_body_materials(rider, bmap, mats):
    me = rider.mesh.data
    me.materials.clear()
    for n in ("M_Skin", "M_Kit", "M_Lens", "M_Hair"):
        me.materials.append(mats[n])
    lab = bmap.vertex_labels()
    kit = np.isin(lab, KIT_LABELS)
    # a face on an arm is on one side of the sleeve's cut or the other, whatever its corners say
    t_up = bmap.t_along(bmap.co, "upperarm")
    on_arm = bmap.arm > 0.5
    eye = group_mask(rider.mesh, "helper-l-eye") | group_mask(rider.mesh, "helper-r-eye")
    lash = np.zeros(len(me.vertices), bool)
    for s in ("l", "r"):
        for g in ("eyelashes-1", "eyelashes-2"):
            lash |= group_mask(rider.mesh, f"helper-{s}-{g}")
    idx = np.zeros(len(me.polygons), np.int32)
    for p in me.polygons:
        v = list(p.vertices)
        if all(eye[v]):
            idx[p.index] = 2
        elif all(lash[v]):
            idx[p.index] = 3
        elif on_arm[v].all():
            idx[p.index] = int(t_up[v].mean() < bmap.sleeve_end)
        elif kit[v].mean() >= 0.5:
            idx[p.index] = 1
    me.polygons.foreach_set("material_index", idx)


def join_rider(rider, parts):
    body = rider.mesh
    for ob in parts:
        ob.parent = rider.rig
    with bpy.context.temp_override(
        active_object=body, object=body, selected_editable_objects=[body, *parts]
    ):
        bpy.ops.object.join()
    body.name = body.data.name = "Rider"
    if body.data.attributes.get(KIT_CO) is not None:
        body.data.attributes.remove(body.data.attributes[KIT_CO])
    bones = {b.name for b in rider.rig.data.bones}
    for g in list(body.vertex_groups):
        if g.name not in bones:
            body.vertex_groups.remove(g)
    limit_influences(body, 4)
    return body


def limit_influences(ob, limit):
    """Keep each vertex's strongest `limit` bone weights and renormalise them."""
    groups = ob.vertex_groups
    for v in ob.data.vertices:
        ws = sorted(((g.weight, g.group) for g in v.groups), reverse=True)
        for _, gi in ws[limit:]:
            groups[gi].remove([v.index])
        kept = [(w, gi) for w, gi in ws[:limit] if w > 0]
        total = sum(w for w, _ in kept)
        if total > 0:
            for w, gi in kept:
                groups[gi].add([v.index], w / total, "REPLACE")


# =============================================================================================
# Animation
# =============================================================================================
def record_pedal(rider, P):
    """Pose every frame of an effort through the IK and record the bones (armature space)."""
    P = dict(P, rock=EFFORTS[P["effort"]][1])
    rec = []
    for k in range(FRAMES):
        rider.pose(k, P)
        rec.append({pb.name: pb.matrix.copy() for pb in rider.rig.pose.bones})
    return rec


def bake_efforts(rider, fits):
    """Record every effort and the Cockpit action, drop the IK, and key one cyclic action each,
    ending with the default effort's action assigned. Returns {action: recorded frames}."""
    rig = rider.rig
    recs = {name: record_pedal(rider, fits[name]) for name in fits}
    for pb in rig.pose.bones:
        for c in list(pb.constraints):
            pb.constraints.remove(c)
        pb.lock_ik_y = pb.lock_ik_z = False
    rider.dispose()
    bpy.context.preferences.edit.keyframe_new_interpolation_type = "LINEAR"
    rig.animation_data_create()
    for name in (*[n for n in fits if n != DEFAULT_EFFORT], DEFAULT_EFFORT):
        key_action(rig, name, recs[name])
    sc = bpy.context.scene
    sc.frame_start, sc.frame_end = 0, FRAMES - 1
    sc.render.fps = FPS
    sc.frame_set(0)
    return recs


def local_poses(rig, rec):
    """Each frame's bone transforms relative to their parents' (the pose basis)."""
    rest = {b.name: b.matrix_local for b in rig.data.bones}
    par = {b.name: (b.parent.name if b.parent else None) for b in rig.data.bones}
    out = []
    for M in rec:
        f = {}
        for n in M:
            p = par[n]
            if p:
                f[n] = (rest[p].inverted() @ rest[n]).inverted() @ M[p].inverted() @ M[n]
            else:
                f[n] = rest[n].inverted() @ M[n]
        out.append(f)
    return out


def key_action(rig, name, rec):
    action = bpy.data.actions.new(name)
    use_action(rig, action)
    prev = {}
    for k, L in enumerate(local_poses(rig, rec)):
        for pb in rig.pose.bones:
            n = pb.name
            loc, q, _ = L[n].decompose()
            if n in prev and q.dot(prev[n]) < 0:
                q.negate()
            prev[n] = q
            pb.location = loc
            pb.rotation_quaternion = q
            pb.scale = (1.0, 1.0, 1.0)
            pb.keyframe_insert("location", frame=k, group=n)
            pb.keyframe_insert("rotation_quaternion", frame=k, group=n)
    action.use_frame_range = True
    action.frame_start, action.frame_end = 0, FRAMES - 1
    action.use_cyclic = True
    action.use_fake_user = True  # kept in the .blend while another action is assigned
    for fc in action_fcurves(action):
        for kp in fc.keyframe_points:
            kp.interpolation = "LINEAR"
    return action


def use_action(rig, action):
    ad = rig.animation_data or rig.animation_data_create()
    ad.action = action
    if hasattr(ad, "action_slot") and len(getattr(action, "slots", [])):
        ad.action_slot = action.slots[0]
    bpy.context.view_layer.update()


def blend_drift(rig, rec_a, rec_b, t=0.5):
    """How far the hands and feet move off the hoods and pedals when a game blends two efforts'
    local bone transforms (as an animation blend does) at weight t: the largest distance over
    the loop from where the first effort holds them (m)."""
    par = {b.name: (b.parent.name if b.parent else None) for b in rig.data.bones}
    rest = {b.name: b.matrix_local for b in rig.data.bones}
    order = [b.name for b in rig.data.bones]  # parents come first
    ends = [f"{e}_{s}" for e in ("hand", "foot") for s, _ in SIDES]
    worst = 0.0
    for ra, la, lb in zip(rec_a, local_poses(rig, rec_a), local_poses(rig, rec_b), strict=True):
        M = {}
        for n in order:
            la_l, la_q, _ = la[n].decompose()
            lb_l, lb_q, _ = lb[n].decompose()
            if la_q.dot(lb_q) < 0:
                lb_q.negate()
            B = Matrix.Translation(la_l.lerp(lb_l, t)) @ la_q.slerp(lb_q, t).to_matrix().to_4x4()
            p = par[n]
            M[n] = (M[p] @ rest[p].inverted() @ rest[n] @ B) if p else rest[n] @ B
        for e in ends:
            worst = max(worst, (M[e].translation - ra[e].translation).length)
    return worst


def action_fcurves(action):
    if hasattr(action, "layers"):
        out = []
        for layer in action.layers:
            for strip in layer.strips:
                for cb in strip.channelbags:
                    out.extend(cb.fcurves)
        return out
    return list(action.fcurves)


# =============================================================================================
# Checks
# =============================================================================================
def seam_check(rec):
    """The pose's step from frame 59 back to 0, against the largest step between frames."""

    def turn(qa, qb):
        ang = qa.rotation_difference(qb).angle
        return math.degrees(min(ang, 2 * math.pi - ang))  # q and -q are the same rotation

    def step(a, b):
        dl = max((a[n].translation - b[n].translation).length for n in a)
        da = max(turn(a[n].to_quaternion(), b[n].to_quaternion()) for n in a)
        return dl, da

    steps = [step(rec[k], rec[k + 1]) for k in range(FRAMES - 1)]
    seam = step(rec[-1], rec[0])
    return {
        "max_step_mm": round(1000 * max(s[0] for s in steps), 2),
        "max_step_deg": round(max(s[1] for s in steps), 2),
        "seam_mm": round(1000 * seam[0], 2),
        "seam_deg": round(seam[1], 2),
    }


def inside(tree, p):
    """Whether a local point is inside a mesh: an odd number of crossings along each of three
    rays. The nearest face's normal alone misreads open air under an overhang, such as a
    fingertip in the hollow between a hood and its lever blade."""
    odd = 0
    for d in (Vector((1, 0, 0)), Vector((0, 1, 0)), Vector((0, 0, -1))):
        o, n = Vector(p), 0
        while n < 64:
            hit = tree.ray_cast(o, d, 2.0)
            if hit[0] is None:
                break
            n += 1
            o = hit[0] + d * 1e-5
        odd += n % 2
    return odd >= 2


def penetration(rider_ob, bike, bike_objs, slot_of_vertex):
    """Rider vertices more than 5 mm inside a bike part, over all frames."""
    names = [
        n
        for n in ("Frame", "Fork", "WheelFront", "WheelRear", "Cranks", "PedalL", "PedalR", "Chain")
        if n in bike_objs
    ]
    worst = {}
    box = {}
    for n in names:
        v = np.array([x.co for x in bike_objs[n].data.vertices])
        box[n] = (v.min(0) - 0.01, v.max(0) + 0.01)
    sc = bpy.context.scene
    for k in range(FRAMES):
        sc.frame_set(k)
        pose_bike(bike_objs, k)
        co = mesh_co(rider_ob, evaluated=True)
        for n in names:
            ob = bike_objs[n]
            inv = np.array(ob.matrix_world.inverted())
            loc = co @ inv[:3, :3].T + inv[:3, 3]
            lo, hi = box[n]
            sel = np.where(np.all((loc > lo) & (loc < hi), 1))[0]
            tree = bike.tree(n)
            for i in sel:
                hit = tree.find_nearest(Vector(loc[i]), 0.06)
                if hit[0] is None:
                    continue
                dvec = Vector(loc[i]) - hit[0]
                if dvec.dot(hit[1]) < 0 and hit[3] > 0.005 and inside(tree, loc[i]):
                    key = (n, slot_of_vertex[i])
                    w = worst.get(key, {"verts": set(), "max_mm": 0.0, "frames": set()})
                    w["verts"].add(int(i))
                    w["frames"].add(k)
                    w["max_mm"] = max(w["max_mm"], 1000 * hit[3])
                    worst[key] = w
    pose_bike(bike_objs, 0)
    sc.frame_set(0)
    return [
        {
            "bike_part": n,
            "rider_slot": s,
            "vertices": len(w["verts"]),
            "frames": len(w["frames"]),
            "max_depth_mm": round(w["max_mm"], 1),
        }
        for (n, s), w in sorted(worst.items())
    ]


def collect_stats(rider, fits, rider_ob, bike, bike_objs, recs):
    me = rider_ob.data
    mi = np.empty(len(me.polygons), np.int64)
    me.polygons.foreach_get("material_index", mi)
    lt = np.empty(len(me.polygons), np.int64)
    me.polygons.foreach_get("loop_total", lt)
    tris = {}
    for i, m in enumerate(me.materials):
        tris[m.name] = tris.get(m.name, 0) + int((lt[mi == i] - 2).sum())
    # vertex -> slot name for the penetration report
    slot = np.full(len(me.vertices), "loose", object)
    for p in me.polygons:
        for v in p.vertices:
            slot[v] = me.materials[p.material_index].name
    efforts, frame0 = {}, {}
    for name in fits:
        use_action(rider.rig, bpy.data.actions[name])
        efforts[name] = effort_stats(rider, fits[name], rider_ob, bike, bike_objs, recs[name], slot)
        frame0[name] = frame0_stats(rider, bike)
    efforts[COCKPIT_ACTION]["cockpit_view"] = fits[COCKPIT_ACTION]["view"]
    use_action(rider.rig, bpy.data.actions[DEFAULT_EFFORT])
    names = list(EFFORTS)
    drift = {
        f"{a}/{b}": round(1000 * blend_drift(rider.rig, recs[a], recs[b]), 1)
        for a, b in itertools.pairwise(names)
    }
    leg = rider.rig.data.bones
    P = fits[DEFAULT_EFFORT]
    return {
        "triangles": {"per_slot": tris, "total": sum(tris.values())},
        "bones": len(rider.rig.data.bones),
        "max_influences": max(len(v.groups) for v in me.vertices),
        "frames": FRAMES,
        "fps": FPS,
        "default_action": DEFAULT_EFFORT,
        "eye_point_game_assumes": [0.18, None, 1.50],
        "body": {
            "leg_target_weight": round(P["props"]["leg"], 3),
            "hip_joint_x": round(P["hip"][0], 4),
            "thigh_m": round((leg["thigh_l"].tail_local - leg["thigh_l"].head_local).length, 4),
            "calf_m": round((leg["calf_l"].tail_local - leg["calf_l"].head_local).length, 4),
            "palm_points": {s: [round(c, 4) for c in rider.hood[s]] for s, _ in SIDES},
        },
        # per action at frame 0, for the game to check its import against (m; "l" is the
        # non-drive side, +Y)
        "frame0": frame0,
        "cameras": {
            "hfov_deg": GAME_HFOV,
            "aspect": "16:9",
            "cockpit": {"location": list(COCKPIT_CAMERA), "pitch_down_deg": COCKPIT_PITCH},
            "chase": {
                "location": [round(c, 4) for c in chase_camera_location()],
                "target": list(CHASE_TARGET),
                "pitch_down_deg": CHASE_PITCH,
            },
        },
        "efforts": efforts,
        # a halfway blend of neighbouring efforts' local transforms: the hands' and feet's
        # largest move off the hoods and pedals, in mm
        "blend_drift_mm": drift,
    }


def effort_stats(rider, P, rider_ob, bike, bike_objs, rec, slot):
    """The checks for the action assigned now."""
    sc = bpy.context.scene
    cleat, hood, knee = 0.0, 0.0, {"l": [], "r": []}
    for k in range(FRAMES):
        sc.frame_set(k)
        for s, side in SIDES:
            cleat = max(cleat, (rider.cleat_world(s) - Vector(pedal_axle(k, side))).length)
            grip = P["hood"][s] if "hood" in P else rider.hood[s]
            hood = max(hood, (rider.palm_world(s) - Vector(grip)).length)
            knee[s].append(rider.knee_angle(s))
    sc.frame_set(0)
    eye = rider.eye_point()
    out = {
        "back_deg_hip_to_neck_base": round(rider.back_angle(), 1),
        "elbow_bend_deg": round(0.5 * (rider.elbow_bend("l") + rider.elbow_bend("r")), 1),
        "torso_pitch_deg": round(P["torso"], 2),
        "clavicle_protraction_deg": round(P["clav"], 2),
        "hip_joint_z": round(P["hip"][1], 4),
        "hip_rock_roll_deg": round(HIP_ROCK_ROLL * EFFORTS[P["effort"]][1], 2),
        "max_cleat_to_pedal_axle_mm": round(1000 * cleat, 2),
        "knee_deg": {
            ("drive_r" if s == "r" else "non_drive_l"): {
                "min": round(min(v), 1),
                "max": round(max(v), 1),
            }
            for s, v in knee.items()
        },
        "max_hand_to_hood_mm": round(1000 * hood, 2),
        "interpenetration_over_5mm": penetration(rider_ob, bike, bike_objs, slot),
        "eye_point_frame0": [round(c, 4) for c in eye],
        "loop_seam": seam_check(rec),
    }
    log(f"{P.get('action', P['effort'])}: " + ", ".join(f"{k} {v}" for k, v in out.items()))
    return out


def frame0_stats(rider, bike):
    """The assigned action at frame 0: the back, the eye point, the palm points, the head
    bone's head, and the bar contact under the palms: the hood's top at the palm's x, or
    the extension grip's measured point on an aerobar (no hoods to ask)."""
    bpy.context.scene.frame_set(0)
    hood = {}
    for s, side in SIDES:
        if bike.is_aero():
            x, y, z = (float(c) for c in bike.aero_grip(side)[0])
        else:
            x = bike.palm_x(side)
            z, y = bike.hood_top(side, x)
        hood[s] = [round(x, 4), round(float(y), 4), round(float(z), 4)]
    return {
        "back_deg_hip_to_neck_base": round(rider.back_angle(), 2),
        "eye_point": [round(c, 4) for c in rider.eye_point()],
        "palm_points": {s: [round(c, 4) for c in rider.palm_world(s)] for s, _ in SIDES},
        "head_bone": [round(c, 4) for c in rider.rig.pose.bones["head"].head],
        "hood_contact": hood,
    }


# =============================================================================================
# Export and renders
# =============================================================================================
def export_fbx(rig, rider_ob, path):
    bpy.ops.object.select_all(action="DESELECT")
    rig.select_set(True)
    rider_ob.select_set(True)
    bpy.context.view_layer.objects.active = rig
    bpy.ops.export_scene.fbx(
        filepath=path,
        use_selection=True,
        object_types={"ARMATURE", "MESH"},
        apply_unit_scale=True,
        apply_scale_options="FBX_SCALE_ALL",
        bake_space_transform=False,
        axis_forward="Y",
        axis_up="Z",
        mesh_smooth_type="FACE",
        use_tspace=True,
        use_mesh_modifiers=False,
        add_leaf_bones=False,
        use_armature_deform_only=True,
        armature_nodetype="NULL",
        bake_anim=True,
        bake_anim_use_all_bones=True,
        bake_anim_use_nla_strips=False,
        bake_anim_use_all_actions=True,  # one take per effort, "<armature>|<action>"
        bake_anim_force_startend_keying=True,
        bake_anim_step=1.0,
        bake_anim_simplify_factor=0.0,
        path_mode="RELATIVE",
        embed_textures=False,
        use_custom_props=False,
    )


def check_fbx(path):
    """Re-import the FBX into an empty scene and report what came back."""
    bpy.ops.wm.read_homefile(use_empty=True)
    bpy.ops.import_scene.fbx(filepath=path, anim_offset=0.0)
    arms = [o for o in bpy.data.objects if o.type == "ARMATURE"]
    meshes = [o for o in bpy.data.objects if o.type == "MESH"]
    out = {
        "objects": sorted(o.name for o in bpy.data.objects),
        "bones": len(arms[0].data.bones) if arms else 0,
        "actions": [a.name for a in bpy.data.actions],
        "frame_range": [list(a.frame_range) for a in bpy.data.actions],  # anim_offset=0 below
        "materials": sorted({m.name for o in meshes for m in o.data.materials}),
        "max_influences": max((len(v.groups) for o in meshes for v in o.data.vertices), default=0),
        "triangles": sum(sum(len(p.vertices) - 2 for p in o.data.polygons) for o in meshes),
        "armature_scale": [round(c, 4) for c in arms[0].scale] if arms else None,
    }
    log("fbx check", out)
    return out


def bike_mod():
    path = os.path.join(HERE, "..", "bike")
    if path not in sys.path:
        sys.path.insert(0, path)
    import build_bike  # ty: ignore[unresolved-import]

    return build_bike


def save_png(path, rgb, colorspace="sRGB"):
    return bike_mod().save_png(path, rgb.astype(np.float32), colorspace)


def normal_from_height(h, strength):
    return bike_mod().normal_from_height(h, strength)


def aim(cam, loc, target, lens):
    cam.location = loc
    cam.rotation_euler = (Vector(target) - Vector(loc)).to_track_quat("-Z", "Y").to_euler()
    cam.data.type = "PERSP"
    cam.data.sensor_fit = "AUTO"
    cam.data.lens = lens


def closeup_camera(cam, rig):
    """From the cockpit camera, CLOSEUP_HFOV wide on the right hand (posed)."""
    pb = rig.pose.bones
    w = rig.matrix_world
    tgt = 0.4 * (w @ pb["hand_r"].head) + 0.6 * (w @ pb["middle_01_r"].head)
    cam.location = COCKPIT_CAMERA
    cam.rotation_euler = (tgt - Vector(COCKPIT_CAMERA)).to_track_quat("-Z", "Y").to_euler()
    cam.data.type = "PERSP"
    cam.data.sensor_fit = "HORIZONTAL"
    cam.data.angle = math.radians(CLOSEUP_HFOV)


def render_all(out, quick, bike_objs, rig):
    sc = bpy.context.scene
    cam, _ = bike_mod().setup_render_scene(quick)
    sc.frame_set(0)
    pose_bike(bike_objs, 0)
    if FEMALE:
        for ob in bike_objs.values():
            ob.hide_render = True
        rig.data.pose_position = "REST"
        aim(cam, (2.65, -3.5, 1.24), (0, 0, 0.90), 42)
        sc.render.filepath = os.path.join(out, "render_standing.png")
        bpy.ops.render.render(write_still=True)
        rig.data.pose_position = "POSE"
    views = {
        "render_hero": ((2.50, -3.32, 1.70), (0.09, 0, 0.86), 57),
        "render_mounted": ((2.50, -3.32, 1.70), (0.09, 0, 0.76), 45),
        "render_kit": ((-1.22, -0.68, 1.99), (0.01, 0, 1.16), 62),
        "render_profile": ((0.98, -1.20, 1.51), (0.29, 0, 1.24), 68),
        "render_chase": ((-3.0, -0.35, 1.40), (0.35, 0.0, 0.85), 40),
        "render_side_drive": ((0.10, -4.4, 0.95), (0.10, 0.0, 0.82), 50),
        "render_side_non_drive": ((0.10, 4.4, 0.95), (0.10, 0.0, 0.82), 50),
        "render_front": ((4.6, -0.25, 1.00), (0.0, 0.0, 0.88), 45),
    }
    for name, (loc, tgt, lens) in views.items():
        for ob in bike_objs.values():
            ob.hide_render = name in {"render_kit", "render_profile", "render_hero"}
        aim(cam, loc, tgt, lens)
        sc.render.filepath = os.path.join(out, name + ".png")
        t0 = time.time()
        bpy.ops.render.render(write_still=True)
        log(f"{name}: {time.time() - t0:.0f}s")
    # The game views and an elevated inspection of the hoods from clear of the head.
    res = sc.render.resolution_x, sc.render.resolution_y
    sc.render.resolution_x, sc.render.resolution_y = 1280, 720
    clip = cam.data.clip_start
    cam.data.clip_start = 0.02
    shots = (
        (
            "render_game_chase",
            DEFAULT_EFFORT,
            lambda: game_camera(cam, chase_camera_location(), CHASE_PITCH),
        ),
        (
            "render_game_cockpit",
            COCKPIT_ACTION,
            lambda: game_camera(cam, COCKPIT_CAMERA, COCKPIT_PITCH),
        ),
        (
            "render_hands_top",
            DEFAULT_EFFORT,
            lambda: aim(cam, (0.86, -0.10, 1.38), (0.54, 0.0, 0.89), 31),
        ),
        ("render_cockpit_closeup", COCKPIT_ACTION, lambda: closeup_camera(cam, rig)),
    )
    for name, action, place in shots:
        use_action(rig, bpy.data.actions[action])
        # the game hides the head in the cockpit view: shrink it to a point (unkeyed channel)
        head = rig.pose.bones["head"]
        head.scale = (1e-3,) * 3 if action == COCKPIT_ACTION else (1.0,) * 3
        sc.frame_set(0)
        place()
        sc.render.filepath = os.path.join(out, name + ".png")
        t0 = time.time()
        bpy.ops.render.render(write_still=True)
        log(f"{name}: {time.time() - t0:.0f}s")
    rig.pose.bones["head"].scale = (1.0, 1.0, 1.0)
    use_action(rig, bpy.data.actions[DEFAULT_EFFORT])
    sc.frame_set(0)
    cam.data.clip_start = clip
    sc.render.resolution_x, sc.render.resolution_y = res
    # contact sheet: drive side, legs and drivetrain, labelled with the crank angle
    sc.render.resolution_x, sc.render.resolution_y = 800, 520
    sc.render.resolution_percentage = 50 if quick else 100
    sc.cycles.samples = 24 if quick else 64
    aim(cam, (0.0, -2.5, 0.62), (0.0, 0.0, 0.58), 50)
    tcu = bpy.data.curves.new("_label", "FONT")
    tob = bpy.data.objects.new("_label", tcu)
    sc.collection.objects.link(tob)
    tcu.size = 0.07
    tob.location = (-0.72, -0.35, 0.98)
    tob.rotation_euler = (math.pi / 2, 0.0, 0.0)
    lm = bpy.data.materials.new("_label")
    lm.node_tree.nodes["Principled BSDF"].inputs["Emission Color"].default_value = (1, 1, 1, 1)
    lm.node_tree.nodes["Principled BSDF"].inputs["Emission Strength"].default_value = 2.0
    tcu.materials.append(lm)
    tiles = []
    for k in (0, 8, 15, 23, 30, 38, 45, 53):
        sc.frame_set(k)
        pose_bike(bike_objs, k)
        tcu.body = f"frame {k}   crank {360.0 * k / FRAMES:.0f} deg"
        path = os.path.join(out, "debug", f"contact_{k:02d}.png")
        sc.render.filepath = path
        bpy.ops.render.render(write_still=True)
        img = bpy.data.images.load(path)
        w, h = img.size
        px = np.array(img.pixels[:], np.float32).reshape(h, w, 4)[::-1, :, :3]
        tiles.append(px)
        bpy.data.images.remove(img)
    rows = [np.concatenate(tiles[i : i + 2], 1) for i in range(0, 8, 2)]
    sheet = np.concatenate(rows, 0)
    if sheet.shape[1] != 1600:  # quick renders are half size
        rep = 1600 // sheet.shape[1]
        sheet = sheet.repeat(rep, 0).repeat(rep, 1)
    save_png(os.path.join(out, "render_contact.png"), sheet, "sRGB")
    # efforts: the drive side at frame 0 in each action, easy to hard
    sc.render.resolution_x, sc.render.resolution_y = 800, 620
    sc.frame_set(0)
    pose_bike(bike_objs, 0)
    aim(cam, (0.05, -3.4, 1.0), (0.05, 0.0, 0.95), 50)
    tob.location = (-1.0, -0.4, 1.72)
    tiles = []
    for name, (back, _rock, _gaze) in EFFORTS.items():
        use_action(rig, bpy.data.actions[name])
        sc.frame_set(0)
        tcu.body = f"{name}   back {back:.0f} deg"
        path = os.path.join(out, "debug", f"effort_{name}.png")
        sc.render.filepath = path
        bpy.ops.render.render(write_still=True)
        img = bpy.data.images.load(path)
        w, h = img.size
        tiles.append(np.array(img.pixels[:], np.float32).reshape(h, w, 4)[::-1, :, :3])
        bpy.data.images.remove(img)
    use_action(rig, bpy.data.actions[DEFAULT_EFFORT])
    sheet = np.concatenate(tiles, 1)
    if quick:
        sheet = sheet.repeat(2, 0).repeat(2, 1)
    save_png(os.path.join(out, "render_efforts.png"), sheet, "sRGB")
    sc.frame_set(0)
    pose_bike(bike_objs, 0)


# =============================================================================================
# Stages
# =============================================================================================
def limb_lengths(rig):
    b = rig.data.bones
    return {
        n: round((b[n].tail_local - b[n].head_local).length, 4)
        for n in ("thigh_l", "calf_l", "upperarm_l", "lowerarm_l")
    } | {
        "hip_z": round(b["thigh_l"].head_local.z, 4),
        "sho_z": round(b["upperarm_l"].head_local.z, 4),
    }


def stage_probe(opts):
    for props in ({}, {"leg": -1.0}, {"arm": 1.0}):
        _, rig, _ = build_body(props, FEMALE)
        log("limbs", props, limb_lengths(rig))
    mesh, rig, eyes = build_body({}, FEMALE)
    log("eyes", [e.round(4).tolist() for e in eyes])
    for b in rig.data.bones:
        log(
            f"{b.name:12s} par={b.parent.name if b.parent else '-':12s}",
            np.round(b.head_local, 3).tolist(),
            np.round(b.tail_local, 3).tolist(),
            "x",
            np.round(b.matrix_local.to_3x3().col[0], 2).tolist(),
            "z",
            np.round(b.matrix_local.to_3x3().col[2], 2).tolist(),
            "conn" if b.use_connect else "",
        )
    co = mesh_co(mesh)
    log("verts", len(co), "bbox", co.min(0).round(3).tolist(), co.max(0).round(3).tolist())
    bpy.ops.wm.save_as_mainfile(filepath=os.path.join(opts["out"], "probe.blend"))


def stage_contacts(opts):
    """Prints the bars' measured landmarks (the fit's contact targets are taken from these,
    not from constants): the hoods' crest and profile, the tape's extent and the hook's run.
    Run per bike blend to calibrate before a fit build:
        blender -b -P build_rider.py -- --stage contacts --bike-blend <bike.blend>"""
    bike_objs, _ = load_bike(opts["bike_blend"], opts["out"])
    bike = BikeRef(bike_objs)
    for _s, side in SIDES:
        h = bike.hood_verts[side]
        t = bike.tape_verts[side]
        crest = h[np.argmax(h[:, 2])] if len(h) else np.zeros(3)
        log(
            f"hoods side {side}: {len(h)} verts, "
            f"bbox {h.min(0).round(4).tolist()} .. {h.max(0).round(4).tolist()}"
        )
        log(f"hoods side {side}: crest at x={crest[0]:.4f} z={crest[2]:.4f}")
        prof = []
        for x in np.arange(0.45, 0.62, 0.005):
            near = h[np.abs(h[:, 0] - x) < 0.004]
            prof.append(f"{x:.3f}:{near[:, 2].max():.3f}" if len(near) else f"{x:.3f}:-")
        log(f"hoods side {side}: top profile " + " ".join(prof))
        log(
            f"tape side {side}: {len(t)} verts, "
            f"bbox {t.min(0).round(4).tolist()} .. {t.max(0).round(4).tolist()}"
        )
        for z in np.arange(0.72, 0.94, 0.01):
            near = t[np.abs(t[:, 2] - z) < 0.004]
            if len(near):
                log(
                    f"hook side {side} z={z:.2f}: "
                    f"x {near[:, 0].min():.4f}..{near[:, 0].max():.4f}, "
                    f"y {near[:, 1].min():.4f}..{near[:, 1].max():.4f}"
                )


def stage_fit(opts):
    bike_objs, _ = load_bike(opts["bike_blend"], opts["out"])
    bike = BikeRef(bike_objs)
    rider, P = solve_proportions(bike)
    fit_report(rider, P)
    dbg = os.path.join(opts["out"], "debug")
    os.makedirs(dbg, exist_ok=True)
    for k in (0, 15):
        rider.pose(k, P)
        pose_bike(bike_objs, k)
        debug_render(os.path.join(dbg, f"side_{k:02d}.png"), (0.15, -4, 0.8), (0.15, 0, 0.8), 2.0)
    debug_render(os.path.join(dbg, "front.png"), (4, 0, 1.0), (0, 0, 0.9), 1.4)
    debug_render(os.path.join(dbg, "hands.png"), (0.75, -0.6, 1.2), (0.52, -0.1, 0.9))
    bpy.ops.wm.save_as_mainfile(filepath=os.path.join(opts["out"], "fit.blend"))


def stage_all(opts):
    import json

    out = opts["out"]
    t0 = time.time()
    bike_objs, _ = load_bike(opts["bike_blend"], out)
    bike = BikeRef(bike_objs)
    rider, P = solve_proportions(bike)
    fit_report(rider, P)
    fits = solve_efforts(rider, bike, P)
    finish_body(rider, fits)
    forearm = forearm_sections(rider.mesh, rider.rig)
    log(f"forearm sections: {forearm}")
    # gear, built on the rest pose and skinned to the rig
    mats = make_materials(out)
    gear = Gear(rider, mats)
    helmet = gear.build_helmet()
    parts = [helmet, gear.build_straps(), *gear.build_glasses(), gear.build_brows()]
    if FEMALE:
        parts.append(gear.build_ponytail())
    shoes = gear.build_shoes()
    parts.append(shoes)
    gear.remove_hidden_feet()
    tex = 1024 if opts["quick"] else 2048
    bmap = paint_body(rider, out, tex, fits[COCKPIT_ACTION]["view"]["forearm_entry_t"])
    paint_helmet(helmet, gear.C, out, min(tex, 1024))
    paint_shoes(shoes, rider, out, min(tex, 1024))
    hook_textures(mats, out)
    assign_body_materials(rider, bmap, mats)
    shape_upper_arms(rider.mesh, rider.rig)
    bend_knees(rider)  # after painting: the leg labels use the original weights
    for ob in parts:
        if not ob.modifiers:
            mod = ob.modifiers.new("Armature", "ARMATURE")
            mod.object = rider.rig
    rider_ob = join_rider(rider, parts)
    rider.mesh = rider_ob
    log(f"gear and textures done, {time.time() - t0:.0f}s")
    recs = bake_efforts(rider, fits)
    stats = collect_stats(rider, fits, rider_ob, bike, bike_objs, recs)
    stats["forearm_m"] = forearm
    stats["forearm_m"]["tan_line_t"] = fits[COCKPIT_ACTION]["view"]["forearm_entry_t"]
    stats["masks"] = mask_stats()
    if FEMALE or opts["kit"] != "navy":
        stats.update(variant=opts["variant"], kit=opts["kit"])
    bpy.context.scene["tailored_kit"] = True
    log(json.dumps(stats, indent=1, default=str))
    fbx = os.path.join(out, "rider.fbx")
    export_fbx(rider.rig, rider_ob, fbx)
    blend = os.path.join(out, "rider.blend")
    bpy.ops.wm.save_as_mainfile(filepath=blend)
    if os.path.exists(blend + "1"):
        os.remove(blend + "1")  # Blender's backup of the previous build
    if opts["render"]:
        os.makedirs(os.path.join(out, "debug"), exist_ok=True)
        render_all(out, opts["quick"], bike_objs, rider.rig)
    stats["fbx_reimport"] = check_fbx(fbx)
    stats["build_seconds"] = round(time.time() - t0)
    with open(os.path.join(out, "stats.json"), "w") as f:
        json.dump(stats, f, indent=2, default=str)
        f.write("\n")
    log(f"done in {time.time() - t0:.0f}s")


def main():
    global FEMALE, JERSEY, ACCENT, CUT
    opts = parse_args()
    FEMALE = opts["variant"] == "female"
    JERSEY, ACCENT = KITS[opts["kit"]]
    CUT = CUTS[opts["variant"]]
    os.makedirs(opts["out"], exist_ok=True)
    bpy.ops.wm.read_homefile(use_empty=True)
    if opts["stage"] == "contacts":
        stage_contacts(opts)  # the bars only: no body, so MPFB isn't needed
        return
    mpfb()  # fail before the bike or a long build if MPFB is missing
    if opts["stage"] == "probe":
        stage_probe(opts)
    elif opts["stage"] == "contacts":
        stage_contacts(opts)
    elif opts["stage"] == "fit":
        stage_fit(opts)
    else:
        stage_all(opts)


if __name__ == "__main__":
    try:
        main()
    except Exception:
        import traceback

        traceback.print_exc()
        sys.exit(1)  # Blender would otherwise exit 0 after a script error
