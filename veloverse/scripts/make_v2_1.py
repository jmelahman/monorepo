"""Build Phase 1 from veloverse: nix develop -c python3 scripts/make_v2_1.py"""

import json
import os
import shutil
from pathlib import Path

import numpy as np
from v2_1 import atlas, baths, falls, review, roads, shore, terrain

OUT = Path(os.environ.get("OC_V2_OUT", Path.home() / ".cache/veloverse/world_gen/v2_1"))


def write(name, data):
    (OUT / f"{name}.json").write_text(json.dumps(data, separators=(",", ":")))


def main():
    if OUT.is_symlink() or shutil.disk_usage("/").free < 16 * 1024**3:
        raise RuntimeError("Need isolated output and at least 16 GiB free")
    OUT.mkdir(parents=True, exist_ok=True)
    h, coast, dr, lake, rough, _, lava = atlas.field()
    net, lines = roads.fit(h, lake)
    river = falls.channel(terrain.jade())
    placements, decks = terrain.placements(lines, terrain.full(coast), river)
    write("placements", placements)
    write(
        "jade",
        dict(
            columns=["x_m", "y_m", "surface_m", "width_m"],
            samples=river.tolist(),
            estuary_start=int(np.searchsorted(river[:, 1], roads.metres(460))),
        ),
    )
    h = terrain.grade(h, coast, rough, dr, lines, placements["bridges"])
    sa = next(m for m in placements["landmarks"] if m["asset"] == "SeaArch")
    h = terrain.carve(h, river, placements["bridges"], arch_xyz=sa["xyz"])
    falls.headland(h, river, list(lines.values()), terrain.STEP)
    baths.cut(h, lines["NS"])
    coast_paint = shore.cut(h, lines, terrain.STEP, terrain.HALF)
    q = np.rint(h / 0.04) + 32768
    assert q.min() >= 0 and q.max() <= 65535
    q.astype("<u2").tofile(OUT / "height.r16")
    h = (q - 32768) * 0.04
    baths.write(OUT, h)
    layers = terrain.masks(
        h,
        terrain.full(rough),
        terrain.full(lava),
        terrain.full(dr) * atlas.UNIT,
        terrain.full(lake),
        OUT,
        coast_paint,
    )
    write(
        "info",
        dict(
            size=terrain.SIZE,
            spacing=terrain.STEP * 100,
            z_scale=512,
            sea_cm=0,
            layers=layers,
            road_half=roads.HALF,
            biome="world",
            asset_root="/Game/World_v2",
            keep_left=0,
            rides=[
                roads.ride_info(
                    k,
                    r.line.round(5),
                    roads_by_key={key: dict(xyz=p) for key, p in lines.items()},
                )
                for k, r in net.routes.items()
            ],
            routes=list(net.routes),
        ),
    )
    for path in OUT.glob("road_*.gltf"):
        path.unlink()
    write("routes", roads.write(net, lines, OUT, decks))
    review.check(OUT)
    print(OUT)


if __name__ == "__main__":
    main()
