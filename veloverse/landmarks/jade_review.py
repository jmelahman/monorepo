"""Daylight stills of the Jade falls kit on its real ground. See landmarks/jade_falls.md.

blender -b --factory-startup -P landmarks/jade_review.py -- KIT WORLD_GEN STILLS [SHOT ...]
"""

import json
import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]

KIT, GEN, STILLS = map(Path, sys.argv[sys.argv.index("--") + 1 :][:3])
WANTED = sys.argv[sys.argv.index("--") + 4 :]
FAB = Path.home() / ".cache/veloverse/fab_prep"
GRANITE, BOULDER = "coast/granite_cliff_rivav", "mountain/tundra_boulder"
# Eye and target in plan metres from the pool: x east, y south, z above the pool; then lens (mm
# on a 36 mm sensor). Road eyes get their height from the road.
SHOTS = {
    "near": ((-24, 14, None), (-3, -11, 36), 15),
    "junction": ((-31, 4, None), (-4, -12, 30), 15),
    "near_up": ((-24, 14, None), (-6, -12, 75), 18),
    "base": ((-20.5, 8, None), (2, -2, 2), 20),
    "south": ((-25, 53, None), (-4, -10, 42), 17),
    "approach": ((-36, 148, None), (-8, -10, 42), 28),
    "far_approach": ((-34, 300, None), (-4, -10, 45), 40),
    "north": ((-65, -75, None), (-30, -35, 22), 17),
    "wide": ((180, 330, 70), (0, -20, 45), 32),
    "km": ((260, 960, 75), (0, -10, 50), 60),
    "lip": ((20, 60, 112), (-5, -12, 88), 50),
    "top": ((60, 90, 150), (-5, -25, 70), 24),
}


def material(name):
    m = bpy.data.materials.new(name)
    m.use_nodes = True
    return m, m.node_tree.nodes, m.node_tree.links.new


class Net:
    """Shorthand for shader maths."""

    def __init__(self, name):
        self.m, self.nodes, self.link = material(name)
        self.p = self.nodes.get("Principled BSDF")

    def put(self, socket, value):
        if hasattr(value, "node"):
            self.link(value, socket)
        else:
            socket.default_value = value

    def math(self, op, a, b=0.0, clamp=False):
        n = self.nodes.new("ShaderNodeMath")
        n.operation, n.use_clamp = op, clamp
        self.put(n.inputs[0], a)
        self.put(n.inputs[1], b)
        return n.outputs[0]

    def mix(self, a, b, t, mode="MIX"):
        n = self.nodes.new("ShaderNodeMix")
        n.data_type, n.blend_type = "RGBA", mode
        self.put(n.inputs[0], t)
        self.put(n.inputs[6], a)
        self.put(n.inputs[7], b)
        return n.outputs[2]

    def image(self, path, uv=None, data=True):
        n = self.nodes.new("ShaderNodeTexImage")
        n.image = bpy.data.images.load(str(path), check_existing=True)
        if data:
            n.image.colorspace_settings.name = "Non-Color"
        if uv is not None:
            self.link(uv, n.inputs[0])
        return n.outputs

    def uv(self, sx=1.0, sy=1.0, ox=0.0, oy=0.0):
        coord = self.nodes.new("ShaderNodeTexCoord")
        n = self.nodes.new("ShaderNodeMapping")
        n.inputs["Scale"].default_value = (sx, sy, 1)
        n.inputs["Location"].default_value = (ox, oy, 0)
        self.link(coord.outputs["UV"], n.inputs[0])
        return n.outputs[0]

    def split(self, colour):
        n = self.nodes.new("ShaderNodeSeparateColor")
        self.link(colour, n.inputs[0])
        return n.outputs

    def painted(self):
        n = self.nodes.new("ShaderNodeVertexColor")
        n.layer_name = "Color"
        return (*self.split(n.outputs[0])[:3], n.outputs[1])

    def bump(self, path, uv=None, strength=1.0):
        n = self.nodes.new("ShaderNodeNormalMap")
        n.inputs[0].default_value = strength
        self.link(self.image(path, uv)[0], n.inputs["Color"])
        self.link(n.outputs[0], self.p.inputs["Normal"])
        return n.outputs[0]

    def grain_uv(self, repeat):
        """A mirrored walk over the clean middle of the granite atlas, as import_jade_falls."""
        n = self.nodes.new("ShaderNodeSeparateXYZ")
        self.link(self.uv(repeat, repeat), n.inputs[0])
        out = self.nodes.new("ShaderNodeCombineXYZ")
        for i, (low, wide) in enumerate(((0.12, 0.72), (0.28, 0.6))):
            fold = self.math("PINGPONG", n.outputs[i], 1.0)
            self.link(self.math("ADD", self.math("MULTIPLY", fold, wide), low), out.inputs[i])
        return out.outputs[0]


def stone(name, scan, tint, repeat):
    net = Net(name)
    folder = FAB / scan
    wet, moss, light, tone = net.painted()
    base = net.image(folder / "D.png", data=False)[0]
    base = net.mix(base, tint, 1.0, "MULTIPLY")
    fine = net.grain_uv(repeat)
    speck = net.split(net.image(FAB / GRANITE / "D.png", fine, data=False)[0])[1]
    speck = net.math("ADD", net.math("MULTIPLY", speck, 0.75 / 0.142), 0.25)
    shade = net.math("ADD", net.math("MULTIPLY", tone, 0.5), 0.72)
    shade = net.math("MULTIPLY", net.math("MULTIPLY", shade, light), speck)
    base = net.mix((0, 0, 0, 1), base, shade)
    grain = net.split(net.image(folder / "D.png", data=False)[0])[1]  # one image, one space
    cover = net.math("MULTIPLY", moss, net.math("ADD", grain, 0.55), True)
    base = net.mix(base, (0.045, 0.062, 0.014, 1), net.math("MULTIPLY", cover, 0.8))
    base = net.mix(base, net.mix(base, (0.3, 0.33, 0.36, 1), 1.0, "MULTIPLY"), wet)
    net.link(base, net.p.inputs["Base Color"])
    rough = net.math("SUBTRACT", 0.86, net.math("MULTIPLY", wet, 0.55))
    net.link(rough, net.p.inputs["Roughness"])
    broad = net.bump(folder / "N.png")
    close = net.bump(FAB / GRANITE / "N.png", fine, 0.8)
    both = net.nodes.new("ShaderNodeVectorMath")
    net.link(broad, both.inputs[0])
    net.link(close, both.inputs[1])
    net.link(both.outputs[0], net.p.inputs["Normal"])
    # The game culls back faces, so a sheet laid inside out must show as a hole here too.
    side = net.nodes.new("ShaderNodeNewGeometry").outputs["Backfacing"]
    net.link(net.math("SUBTRACT", 1.0, side), net.p.inputs["Alpha"])
    return net.m


def cascade():
    net = Net("Cascade")
    thick, hit, _, _ = net.painted()
    a = net.split(net.image(KIT / "JadeStreaks.png", net.uv(1, 0.62))[0])
    b = net.split(net.image(KIT / "JadeStreaks.png", net.uv(1.7, 0.43, 0.3, 0.2))[0])
    body = net.math("ADD", net.math("MULTIPLY", a[0], 0.62), net.math("MULTIPLY", b[1], 0.38))
    cut = net.math("SUBTRACT", 1.02, thick)
    alpha = net.math("MULTIPLY", net.math("SUBTRACT", body, cut), 3.2, True)
    net.link(net.math("MULTIPLY", alpha, 0.96), net.p.inputs["Alpha"])
    white = net.math("ADD", net.math("MULTIPLY", body, 1.1), net.math("MULTIPLY", hit, 0.3), True)
    net.link(
        net.mix((0.66, 0.74, 0.77, 1), (0.95, 0.97, 0.97, 1), white), net.p.inputs["Base Color"]
    )
    net.p.inputs["Roughness"].default_value = 0.35
    net.p.inputs["Subsurface Weight"].default_value = 0.0
    net.bump(KIT / "JadeStreaks_N.png", net.uv(1, 0.62), 0.6)
    return net.m


def pool(river=False):
    net = Net("River" if river else "Pool")
    foam, _, _, cover = net.painted()
    f = net.split(net.image(KIT / "JadeFoam.png", net.uv())[0])
    g = net.split(net.image(KIT / "JadeFoam.png", net.uv(2.3, 2.3, 0.4, 0.1))[0])
    lace = net.math("ADD", net.math("MULTIPLY", f[0], 0.65), net.math("MULTIPLY", g[0], 0.35))
    white = net.math("MULTIPLY", net.math("SUBTRACT", lace, net.math("SUBTRACT", 1, foam)), 3, True)
    net.link(net.mix((0.018, 0.05, 0.05, 1), (0.8, 0.86, 0.86, 1), white), net.p.inputs[0])
    net.link(net.math("ADD", net.math("MULTIPLY", white, 0.5), 0.07), net.p.inputs["Roughness"])
    net.link(cover, net.p.inputs["Alpha"])
    net.bump(KIT / "JadeFoam_N.png", net.uv(1.6, 1.6), 0.5)
    return net.m


def mist():
    net = Net("Mist")
    strength, _, _, _ = net.painted()
    puff = net.split(net.image(KIT / "JadeMist.png")[0])[0]
    net.link(net.math("MULTIPLY", puff, net.math("MULTIPLY", strength, 0.8)), net.p.inputs["Alpha"])
    net.p.inputs["Base Color"].default_value = (0.86, 0.9, 0.92, 1)
    net.p.inputs["Roughness"].default_value = 1
    return net.m


def flat(name, colour, rough=0.9):
    net = Net(name)
    net.p.inputs["Base Color"].default_value = (*colour, 1)
    net.p.inputs["Roughness"].default_value = rough
    return net


def ground():
    net = flat("Ground", (0.07, 0.1, 0.03))
    geometry = net.nodes.new("ShaderNodeNewGeometry")
    up = net.nodes.new("ShaderNodeSeparateXYZ")
    net.link(geometry.outputs["Normal"], up.inputs[0])
    noise = net.nodes.new("ShaderNodeTexNoise")
    noise.inputs["Scale"].default_value = 0.4
    noise.inputs["Detail"].default_value = 8
    coord = net.nodes.new("ShaderNodeTexCoord")
    net.link(coord.outputs["Object"], noise.inputs["Vector"])
    steep = net.math("SUBTRACT", net.math("MULTIPLY", noise.outputs[0], 0.35), up.outputs[2])
    steep = net.math("MULTIPLY", net.math("ADD", steep, 0.68), 6, True)
    grass = net.mix((0.05, 0.085, 0.022, 1), (0.12, 0.13, 0.05, 1), noise.outputs[0])
    net.link(net.mix(grass, (0.17, 0.16, 0.14, 1), steep), net.p.inputs["Base Color"])
    return net.m


def scene():
    sc = bpy.context.scene
    sc.render.engine = "CYCLES"
    sc.cycles.samples = 24
    sc.cycles.transparent_max_bounces = 24
    sc.cycles.max_bounces = 5
    sc.cycles.use_denoising = True
    sc.render.resolution_x, sc.render.resolution_y = 1600, 900
    sc.world = bpy.data.worlds.new("Day")
    sc.world.use_nodes = True
    nodes = sc.world.node_tree.nodes
    sky = nodes.new("ShaderNodeTexSky")
    sky.sun_elevation, sky.sun_rotation, sky.sun_size = 0.72, 2.75, 0.02
    background = nodes.get("Background")
    sc.world.node_tree.links.new(sky.outputs[0], background.inputs[0])
    background.inputs[1].default_value = 0.12
    sc.view_settings.look = "AgX - Medium High Contrast"
    sc.view_settings.exposure = -1.2
    bpy.ops.object.camera_add()
    sc.camera = bpy.context.object
    sc.camera.data.clip_end = 9000
    return sc


def terrain():
    size = json.loads((GEN / "info.json").read_text())
    n, step = size["size"], size["spacing"] / 100
    height = np.fromfile(GEN / "height.r16", "<u2").reshape(n, n)
    river = np.array(json.loads((GEN / "jade.json").read_text())["samples"])
    pool_at = river[np.argmin(np.diff(river[:, 2])) + 1, :3]
    axis = (np.arange(n) - (n - 1) / 2) * step
    for skip, span, hole in ((1, 420, 0), (4, 2600, 400)):
        i, j = (np.flatnonzero(abs(axis - c) < span)[::skip] for c in pool_at[:2])
        x, y = np.meshgrid(axis[i] - pool_at[0], axis[j] - pool_at[1])
        z = (height[np.ix_(j, i)].astype(float) - 32768) * 0.04 - pool_at[2]
        ids = np.arange(x.size).reshape(x.shape)
        quads = np.stack([ids[:-1, :-1], ids[1:, :-1], ids[1:, 1:], ids[:-1, 1:]], -1).reshape(
            -1, 4
        )
        inner = (abs(x.ravel()[quads]) < hole).all(1) & (abs(y.ravel()[quads]) < hole).all(1)
        mesh = bpy.data.meshes.new("Land")
        mesh.from_pydata(np.column_stack([x.ravel(), -y.ravel(), z.ravel()]), [], quads[~inner])
        mesh.shade_smooth()
        land = bpy.data.objects.new("Land", mesh)
        mesh.materials.append(GROUND)
        bpy.context.collection.objects.link(land)
    return pool_at


def load(path, materials, shift=(0, 0, 0)):
    before = set(bpy.data.objects)
    bpy.ops.import_scene.gltf(filepath=str(path))
    for obj in set(bpy.data.objects) - before:
        obj.location += Vector(shift)
        for slot in obj.material_slots:
            base = slot.material.name.split(".")[0]
            slot.material = materials.get(base, materials.get("*"))


bpy.ops.wm.read_factory_settings(use_empty=True)
SCENE = scene()
GROUND = ground()
POOL = terrain()
kit = dict(
    JadeGranite=stone("Granite", GRANITE, (0.72, 0.71, 0.69, 1), 7),
    JadeBoulder=stone("Boulder", BOULDER, (1.45, 1.38, 1.28, 1), 3),
    JadeCascade=cascade(),
    JadePool=pool(),
    JadeRiver=pool(True),
    JadeMist=mist(),
)
for path in sorted(KIT.glob("Jade*.glb")):
    load(path, kit)
shift = (-POOL[0], POOL[1], -POOL[2])
road = {"*": flat("Road", (0.045, 0.045, 0.047), 0.8).m}
water = {"*": flat("Water", (0.018, 0.05, 0.05), 0.08).m}
for path in sorted(GEN.glob("road_*.gltf")):
    if path.stem.split("_")[1] in ("FM", "FV", "FJ", "JF"):
        load(path, road, shift)
for name in ("Headwater", "Estuary"):
    load(GEN / f"{name}.gltf", water, shift)

routes = json.loads((GEN / "ride_routes.json").read_text())["network"]
ROADS = np.vstack([np.array(r["xyz"])[:, :3] for r in routes["roads"] + routes["turns"]]) - POOL
bpy.ops.import_scene.fbx(filepath=str(FAB / "walkers/walker_jacket.fbx"))
people = bpy.context.selected_objects
coat = flat("Coat", (0.5, 0.06, 0.03)).m
for obj in people:
    for slot in obj.material_slots:
        slot.material = coat


def on_road(x, y):
    k = np.argmin(np.hypot(*(ROADS[:, :2] - (x, y)).T))
    return ROADS[k]


def stand(x, y):
    spot = on_road(x, y)
    for obj in people:
        if obj.parent is None:
            obj.location = (spot[0], -spot[1], spot[2])


for name, (eye, target, lens) in SHOTS.items():
    if WANTED and name not in WANTED:
        continue
    eye = np.array([e if e is not None else 0 for e in eye], float)
    if SHOTS[name][0][2] is None:
        eye = on_road(*eye[:2]) + np.array([0, 0, 1.6])
    look = np.array(target, float)
    ahead = eye[:2] + (look[:2] - eye[:2]) / np.linalg.norm(look[:2] - eye[:2]) * 9
    stand(*ahead)
    cam = SCENE.camera
    cam.location = (eye[0], -eye[1], eye[2])
    cam.data.lens = lens
    aim = Vector((look[0], -look[1], look[2])) - cam.location
    cam.rotation_euler = aim.to_track_quat("-Z", "Y").to_euler()
    SCENE.render.filepath = str(STILLS / f"{name}.png")
    bpy.ops.render.render(write_still=True)
    print("Shot", name, flush=True)
