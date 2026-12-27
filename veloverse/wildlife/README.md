# Wildlife

Original geometry, rigs, motion and seeded colour atlases; no downloaded inputs.
Run from veloverse in the repository development shell. Use an empty writable
directory for OUT (absolute path). The scripts delete the default scene in
their own Blender process; don't run them in an open project.

```sh
export VV_BLENDER_JOB_DIR="$OUT/logs"
nix develop -c scripts/blender_job.sh fauna -- timeout 240 blender -b --factory-startup \
    --python-exit-code 1 -P wildlife/build.py -- "$OUT" --stills
scripts/blender_job.sh wait fauna 250
timeout 120 nix develop -c blender -b --factory-startup --python-exit-code 1 \
    -P wildlife/check.py -- "$OUT"
nix develop -c python3 scripts/import_wildlife.py --check "$OUT"
```

Omit `--stills` for export only. To rebuild just one family, put `sheep`,
`birds`, `cattle` or `deer` immediately after OUT. The optional Cycles shots
are LOD0 group portraits from 1.55 m at 5, 15 and 50 m to the group centre;
the test rail and ground are not exported. The readback checks each exported
LOD's geometry, weights and size and samples the full-detail takes at 24 Hz.

| Stems (case sensitive) | Takes |
| --- | --- |
| EweChalk, EwePeat, LambChalk, LambPeat | Graze, Look, Step |
| Gull, Crow | Glide, Bank, Flap, Stand |
| Cow, Calf | Graze, Look, Chew (recumbent) |
| Stag, Hind | Graze, Alert, Walk |

Each stem N needs **N.fbx** (rig, LOD0 and all takes), **N_LOD1.fbx**,
**N_LOD2.fbx**, **T_N.png** (sRGB) and **N.json** (rest dimensions in metres,
bone and triangle counts and clip intervals). No .blend or stills are needed.
All face +X, Z up, origin on the standing surface. Wings are spread in bind
pose; use Stand on a perch. Bird skeletons use the same hierarchy but crow
rest lengths are smaller. Do not reuse gull translations on the crow.

Play at a seeded phase in [0,1), skipping the repeated end sample at wrap.
Look and Alert ease up out of grazing. Clips are in place: advance the actor
along +X by `stride_m` per Step or Walk cycle, including the partial distance
for a nonzero initial phase. This cancels the constant backward motion during
each foot's 62.5% stance. Keep the actor still for the other ground loops.
Flight trajectories, terrain alignment and transitions are runtime work.

## Later editor import

Expose OUT to the editor as OC_WILDLIFE (default /workspace/ue/fab_prep/wildlife).
Run scripts/ue_run.sh with import_wildlife.py in **two separate editor jobs**:
OC_STAGE=import first, then OC_STAGE=assign after Interchange has finished.
Keep the same source directory for both. The first pass checks the whole input
before replacing only the ten generated /Game/Wildlife/N subfolders. The second
creates M_Wildlife, assigns the atlas through MI_N, imports both reduced meshes
and names SK_N and A_N_<take> in each subfolder. This is not a placement script.
