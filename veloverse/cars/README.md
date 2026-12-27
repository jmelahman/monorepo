# Harbour fleet

From veloverse, set OUT to a writable absolute directory outside git. Each
Blender invocation starts with an empty scene. No downloads or Unreal needed.

```sh
for car in Saloon Taxi Hatch Estate Van; do
    timeout 180 nix develop -c blender -b --factory-startup --python-exit-code 1 \
        -P cars/saloon.py -- "$OUT/$car" --car "$car" front side rear tail_on mid
    timeout 60 nix develop -c blender -b --factory-startup --python-exit-code 1 \
        -P cars/check.py -- "$OUT/$car"
done
timeout 120 nix develop -c blender -b --factory-startup --python-exit-code 1 \
    -P cars/saloon.py -- "$OUT" lineup
nix develop -c python3 scripts/import_cars.py --check "$OUT"
```

Omit the view names for export only. Front, side, rear, head_on and tail_on
are at 5 m horizontal distance from the car origin; mid and distance use LOD1
at 15 and 30 m, far uses LOD2 at 50 m. Eye height is 1.55 m except for detail.
The line-up reloads the exported base FBXs. All views are Cycles previews.
For the original saloon comparison only, a final local sedan_car FBX argument
with adjacent sedan_car_diffuse.png renders modern_ views from the same cameras.

Each subfolder contains six FBXs (body and wheel at three levels), the common
Registrations.png and stats.json. Blender check.py reads the actual FBXs back:
bounds relative to the origin, tyre contact, colour alpha, plate UVs, material
sections, decreasing triangle counts and budgets including four wheels.
The importer checks headers, hashes, metadata, hubs, variants, atlas and
budgets offline before either editor stage; it doesn't parse geometry.

## Editor handoff (not placement)

Set OC_CARS to the export root visible inside vv (default
/workspace/ue/fab_prep/cars). Use scripts/ue_run.sh with import_cars.py
in separate OC_STAGE=import then OC_STAGE=assign sessions: Interchange can
rewrite sections after import returns. The first imports one shared atlas,
five bodies and four wheels under /Game/World/CityProps/HarbourCars. The
second imports authored LODs and assigns materials by slot name. Check
axis conversion, vertex colours, glass sorting and transitions in motion
before enabling placement. Screen-size switches depend on camera FOV.

- Trim and Wheel use linear Finish RGB and roughness in A. Trim PlateIndex
  (integer 0–7) offsets UV0 vertically; only plate faces have nonzero U.
  Paint has vector Tint. Head and Tail have scalar Strength; the taxi sign
  shares Head. Glass uses BLEND_TRANSLUCENT, two-sided unlit at 32% opacity:
  a see-through sheet without refraction or per-pixel lighting, still subject
  to overdraw and sorting. Five body slots plus four wheel sections per car.
- RideWorldLife.cpp LoadArchetype: use HarbourCars/<name> at scale 1,
  with <name>Wheel (Taxi uses SaloonWheel). Keep Taxi yellow. Source +Y
  forward, +Z up, road origin. Transform the four stats.json hub_m offsets
  into engine axes and cm. Do not infer hubs from wheel bounds or apply
  the old negative hub offset: the wheel origin is already the axle centre.
  Face the +X wheel outwards, yaw the opposite child 180° under its spin
  pivot. No extra ride-height correction. Update SlotOrder and HarbourTraffic.h's
  three-way selection together. Vary PlateIndex on Trim independently of Tint.
- make_features.py: replace parked car_assemblies and the common-origin
  part loop. Rotate each hub offset by car_yaw and add it to the parking
  point, including hub height and opposite-side yaw. Register the wheel
  mesh once per design. Keep scale 1 instead of the Fab scale factors.
