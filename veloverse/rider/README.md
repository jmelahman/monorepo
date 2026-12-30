# Player rider: skinned cyclist on the hoods

`build_rider.py` builds the rider, the gear, three looping pedal actions (one per effort) and a
`Cockpit` action for the first-person camera, headless. It works in
Blender from the MPFB 2 base human. The tunable values are constants at the top of the script.
The bike is loaded only as reference geometry: `../bike/bike.blend` if it exists. Otherwise
`../bike/build_bike.py` builds it into `out/bike_ref/`. The bike is never exported or modified.

```sh
blender -b -P build_rider.py                        # full build + renders (CPU Cycles)
blender -b -P build_rider.py -- --variant female    # berry kit, outputs in ./out/female
blender -b -P build_rider.py -- --variant female --kit pine --out /tmp/rider-pine
blender -b -P build_rider.py -- --no-render         # mesh, FBX, textures and stats only
blender -b -P build_rider.py -- --quick             # 1K textures, low-sample half-size renders
blender -b -P build_rider.py -- --out /some/dir     # write outputs elsewhere (default: ./out)
blender -b -P build_rider.py -- --bike-blend PATH   # use another bike .blend as the reference
```

Run these inside the Veloverse dev shell (`nix develop` from `veloverse/`), which provides the
wrapped Blender (numpy, cattrs). MPFB is not in the Nix store; the script fails immediately with
the install command below if it is missing. For a long render, detach it so a background-shell
timeout cannot kill it:

```sh
../scripts/blender_job.sh rider-female -- blender -b -P build_rider.py -- --variant female
../scripts/blender_job.sh status rider-female    # or wait / tail
```

The log, PID and exit status are in `veloverse/out/jobs/rider-female.{log,pid,exit}`.

`--stage probe` and `--stage fit` stop early and save `probe.blend` or `fit.blend`, for
debugging. The script exits non-zero on any error.

Outputs go to `out/`. Meshes and textures are regenerated, not committed. The reference
full-build stats are in `rider/stats.json`, and the matched stills are under
`../out/asset-pass/{before,after}/rider/`:

- `rider.fbx`: the armature, the one mesh and the `Pedal_Easy`, `Pedal`, `Pedal_Hard` and
  `Cockpit` actions. No bike.
- `rider.blend`: the rider plus the bike for reference. The IK constraints are already removed.
- `T_*.png`: textures, 2048² body (1024² with `--quick`) and 1024² gear, including the tint masks (see Materials).
- `render_*.png`: renders with the bike: 1600 px wide, or 1280×720 for the game's views.
- `stats.json`: the checks listed below.

## Replacing the shared Unreal rider and bike

The import stages **delete** their destination folders. Inside a queued `unreal` job in
`vv`, with the editor closed, set `OC_RIDER_FBX` and `OC_BIKE_FBX` to the two export
directories and `S` to a fresh ticket scratch directory. Archive the entire pair first.
`cp -a` into scratch is fine: pruning judges a file's age by when it arrived there (the newer
of mtime and ctime), not just its original mtime.

```sh
set -e
content=/workspace/ue/Veloverse/Content
test ! -e "$S/Rider.tar"
tar -C "$content" -cf "$S/Rider.tar" Rider
tar -C "$content" -df "$S/Rider.tar"
for asset in rider bike_parts; do
    for stage in import assign; do
        OC_STAGE=$stage timeout 600 bash scripts/ue_run.sh "import_$asset.py" "$S/${asset}_$stage.log"
    done
done
```

`OC_STAGE=patch` (with `OC_RIDER_DEST`) applies only the material and texture settings to an
imported rider, in place: the mesh and takes are left alone, and it needs no export.

Check the assign logs for four takes, seven rider slots, nine bike parts and no unpainted
slots. The archive is temporary (scratch age and size limits apply;
`touch` a `.keep` file in the ticket's scratch folder to hold it). To roll back with
Unreal closed, verify `tar -tf "$S/Rider.tar"`, move the current `$content/Rider` aside
to a new location, then run `tar -C "$content" -xf "$S/Rider.tar"`. Don't extract over
the new import: it can contain additional assets, such as the helmet roughness map.

## Rider variants

Omit `--variant` or use `--variant male` for the original rider. Either rider accepts
`--kit navy` (navy/orange), `--kit berry` (berry/apricot) or `--kit pine` (pine/lime).
The helmet follows the jersey. The defaults are navy for male and berry for female.
Use a separate `--out` for colour trials: it names the exact export folder, not its parent.
Point `OC_RIDER_FBX` at that folder for the existing importer. Both exports use the same
asset names; this is a replacement, not an in-game selector.

The female build takes the MPFB female face and body surface **before subdivision**,
without the men's shoulder and hip reductions. It blends back to the common grip, shoe
and saddle contact surfaces. Only the surface transfers: the standing height (1.780 m),
53 rest transforms, hierarchy and bike pivots stay fixed. The fit runs again on the new
mesh, including gaze from the new eye position. Neither saddle height nor reach needs
adjustment. The same four takes and all 60 frames per take go through the contact checks.

The women's jersey ends 75 mm above the hip joints, with 38 mm side panels and sleeves
ending 75 mm above the elbow. The bibs end at 82% of thigh length. The front drapes
over the chest, and the face omits stubble.

Her arms are carried from her own bones onto the shared ones by their skin weights
(`carry_arms`) before the blend. The shared arm bones are longer and lie elsewhere, so averaging
the two surfaces in place, as the rest of the body does, sheared her arm across the elbow into a
wide bulge with a crease. The forearm is 18% slimmer than the default at the elbow and 4% at the
wrist, and `soften_elbows` splits and relaxes the skin and weights around the joint, so the
outline runs smoothly from the sleeve to the wrist.

A short gathered ponytail uses the existing hair and strap materials, rigid to `head`.
The detailed build notes and measurements below describe the default rider unless noted.

The female full-build [stats and matched views](../out/asset-pass/female/) include a
standing rest view (`render_standing.png`). The current mesh has 70,416 triangles, seven slots
and at most four influences. Across Easy / Pedal / Hard, maximum kit penetration at
the saddle is 7.9 / 8.0 / 8.0 mm. Palm error rounds to 0.00 mm and cleat error peaks
at 0.10 mm (0.11 mm including the folded-away Cockpit pose). As for the default rider,
the saddle check measures penetration, not a guarantee of continuous 3 mm compression.

## Walkers: people on foot in ordinary clothes

`build_walkers.py` dresses four people for the harbour promenade. They share the rider's
`game_engine` rig, so `RideWorldLife.cpp` can pose them, and nothing else of the rider's.

| Name | Who | Wears | Triangles |
|---|---|---|---|
| `jacket` | man, 1.78 m | olive jacket, blue jeans, brown shoes | 28,702 |
| `jumper` | man, 1.84 m | cream fisherman's jumper, charcoal wool trousers, dark boots | 28,294 |
| `skirt` | woman, 1.62 m | mustard jumper, long plum skirt, dark tights, ankle boots | 38,968 |
| `coat` | woman, 1.66 m | camel double-breasted coat, navy trousers, black shoes | 33,680 |

Each has two materials: an opaque 2K atlas for body and clothes and a masked 1K one for hair, brows
and lashes. All four together come to about 130,000 triangles and 8 slots, against 134,000 and 14
for the two tinted riders they replaced.

The clothes come from the MakeHuman community's CC0 packs. Unpack them side by side in one folder,
the system pack as `system` and each other under its own name:

- `https://files.makehumancommunity.org/asset_packs/makehuman_system_assets/makehuman_system_assets_cc0.zip`
- `https://files.makehumancommunity.org/asset_packs/<pack>/<pack>_cc0.zip` for `skirts01`,
  `pants01`, `shirts01`, `shoes01` and `suits01`

```sh
blender -b --python-exit-code 1 --python rider/build_walkers.py -- PACKS OUT [--preview] [--only NAME]
# then in a queued `unreal` job, inside vv, with OUT at /workspace/ue/fab_prep/walkers:
for stage in import assign; do
    OC_STAGE=$stage bash scripts/ue_run.sh import_walkers.py "$S/walkers_$stage.log"
done
```

The import empties and refills only `/Game/Rider/Walkers`. A pack can hold an item under another
licence, so the builder reads each item's own file and stops unless it says CC0.

## Prerequisite: MPFB 2

The script needs MPFB 2.0.18, installed as a Blender extension in the `user_default`
repository. Install it from Blender's *Get Extensions* (search "MPFB"), or from the file:

```sh
blender --command extension install-file -r user_default mpfb-2.0.18.zip
```

The file is `mpfb-2.0.18.zip`, with sha256
`c075b3e9b94b8e5556a5f03f4653602d02ea306de08126e8f55ed6dee28a2dad`. The script enables the
extension itself, and nothing else needs downloading. Tested in Blender 5.2.3 LTS (the
version in the Veloverse dev shell). Run the bike first, or keep the wrapped Blender launcher
on PATH for the rider's fallback build. Pass `--python-exit-code 1` before `-P` so Python
errors fail the shell command. For a long render, use `../scripts/blender_job.sh` (see above)
so the build survives the calling shell exiting.

The normal build now uses `polish_rider_textures.py` for calf shaping and glove coverage.
Keep it next to the builder. Its standalone entry point is for older, unpolished blends
only; it rejects new builds to avoid applying the adjustments twice.

## Frame and units

The frame is the same as the bike's:

- **Axes:** metres, +X forward, +Z up. The drive side is −Y, and the rider's left is +Y.
- **Origin:** the armature object and the `Root` bone sit at (0, 0, 0), on the ground directly
  under the bottom bracket. Place the rider with the same transform as the bike's `Bike` empty.
- **No root motion:** `Root` is not animated.
- **FBX settings:** the same as the bike's, giving UnitScaleFactor 100 (1 BU is 100 UE cm).
  - Z up and forward Y, with tangent space and face smoothing.
  - Deform bones only, no leaf bones, and the armature node type is Null.
  - It contains the armature and the mesh only.
- **Importing in UE:** turn **Convert Scene** on and use uniform scale 1.
  - Blender +X stays UE +X (forward), and the drive side lands on UE +Y.
- **Transforms:** all are applied, with scale 1 and no negative scales.

The pedal geometry follows the bike:

- The BB centre is at z = 0.269 and the cranks are 172.5 mm.
- The pedal axles sit at y = ±0.125: that's the pedal body centre of `PedalL` and `PedalR`.

## Body

The body is MPFB 2's base human, built with these settings:

- **Macros:** male, 25 years, muscle 0.55, weight 0.12, "ideal" proportions.
- **Build targets:** a lean road rider who sits inside the bike's width:
  - narrower shoulders, torso and hips, a smaller seat and less V-taper, with the lats
    flattened so the upper back doesn't bulge from behind;
  - a shorter neck;
  - flatter deltoids, so the shoulders run into the arms instead of standing off them like
    pads. After cutting and painting the sleeve, `shape_upper_arms` trims the rear
    of the arm and wraps a shorter biceps contour from the inner edge onto the visible
    face of the sleeve. It splits the long upper-arm edges before shaping so the
    peak stays round in stereo. The contour runs through the cuff, fades before
    either joint and uses 80% strength on the smaller female arm. The original
    skin weights and grip roll stay fixed;
  - a rider's legs: more thigh and calf muscle and girth, with little fat on them;
  - a toned stomach.
- **The kit is cloth, not skin** (it's painted on the body, so the body is shaped for it):
  - `fill_cleft` fills the cleft of the seat out to the cheeks either side, so the shorts
    span it;
  - `drape_kit` smooths the jersey and shorts in the riding pose, mostly outward, so they
    bridge the spine's furrow, the shoulder blades and the armpits. The legs are left alone.
    The kit is painted from where the skin was before the drape, so its hems stay straight.
    Three rear pockets bow up to 8 mm off the back, tapering to the sewn edges.
  - `refine_shorts` splits the shorts' long edges (MPFB's are about 23 mm) to 12 mm, which adds
    about 5,000 triangles, so the hips curve instead of showing facets.
  - `bend_hips` (`shape_hips.py`) shapes the hips for the whole stroke. The body rests standing,
    and pedalling bends the hips 60 to 120° from there, where linear skinning alone pinches a
    notch round the joint and breaks the thigh from the hip. It spreads the pelvis-to-thigh
    weights over a wide band, carries the shorts round the joint on an arc in 18 frames of the
    three efforts and drapes them there as cloth, then solves the one rest shape that linear
    skinning brings closest to all of them. The same frames with the hips 25° and 50° straighter
    count for a quarter each, so a standing rider's shorts stay clean too. The bones, the fit
    and the takes don't change, and nothing runs in the game for it.
  - `fit_chamois` samples the real saddle every five frames in all three efforts. It maps
    vertical pressure back into the rest mesh, blending across the pad and fading out
    before the thighs. The 3 mm compression is a fit target, not a per-frame guarantee.
- **Height:** scaled uniformly to exactly 1.780 m standing.
- **Fit:** the rider's proportions change to fit the bike. The saddle and bars never move.
  - Leg length uses MPFB's `upperlegs-height` and `lowerlegs-height` targets at +0.166, solved
    in the default pose. That puts the knee at the bottom of the stroke at 144.2° (target 145°).
  - The hip joint starts the fit at x −0.24 (sat back on the saddle, which opens the elbows a
    little) and ends at z 1.076. The thigh is 0.454 m and the calf 0.470 m.
- **Lower legs:** radial calf taper and smoothing perpendicular to the shin leave the knee,
  ankle and sock height intact. The knee pole is 23 mm outboard of the pedal centreline;
  the pedal and foot targets stay fixed. After painting, `bend_knees` spreads the thigh-to-calf
  weights behind each knee. At deep flexion the original weights folded adjacent triangles
  almost flat against one another on both bodies, producing dark and light patches. Check
  neighbouring face normals through the stroke, not just the silhouette at rest.
- **Helpers:** MPFB's helper geometry is removed. Only the eyeballs and eyelashes are kept, as
  cheap meshes.
- **Forearms:** remodelled for the cockpit view (`shape_arms`), in the hoods grip with the palm
  in and the thumb up. Each forearm gets one level of subdivision, and each section is remapped
  to a flattened oval, wider across than deep. It tapers from 9.2 × 6.5 cm just below the elbow
  to 5.4 × 4.0 cm at the wrist. The brachioradialis bulges along the thumb side, which is the
  top edge from the cockpit, and the flexors fill the palm side. The forearm is straight from
  elbow to wrist: the skin passes from the lower arm to the hand within 12 mm each side of the
  wrist joint, so the bend sits at the wrist. The knuckles' ridge is raised 1.5 mm on the back
  of each hand. Each hand, fingers included, is about 3.4k triangles.
- **Hair and brows:** the hair is short and painted on the scalp in the body texture, under the
  helmet. In the riding crouch the helmet's rim covers the hairline from behind. The brows are thin strips. There's no particle hair.

**Pose on the hoods**, the default `Pedal` effort, measured at frame 0. It's a compact aero
position, built to read well from the game's chase camera straight behind:

| Measure | Value |
|---|---|
| Back, hip joint to the base of the neck | 25.0° from horizontal |
| Torso pitch | 69.7° |
| Shoulders | dropped 8°, drawn back 5° |
| Elbows | 48° bent, with the forearms running to the outside of the hoods |
| Sit bones | on the saddle top, 3 mm target compression |
| Palms | on top of the hood bodies, 0.542 m forward of the BB |
| Fingers | solved against the hoods (below) |
| Head | lifted to look up the road to 10 m ahead, tipped 10° down from that line of sight; the neck sits 15° past halfway between the back and the head |

The back is rounded: the pelvis takes 62% of the torso's pitch and the spine curls the rest,
mostly low down, so the lower back doesn't hollow and the seat doesn't stick out. From
straight behind, the arms hang close to the torso from the shoulders to the outside of the
hoods: the elbow pole sits back and down in the plane of the arm, so the elbows neither bow
in under the chest nor flare out.

The hands are fixed on the hoods, so a lower back can only come from bending the elbows. The
fit sets the back angle. The shoulders move between 5° drawn back and 30° protracted to keep
the elbows 24° bent, and the arms take up the rest. The fit runs again after the grip lifts
the palms (below). `Pedal_Easy` holds that bend with the shoulders 9° forward. In `Pedal`
and `Pedal_Hard` the shoulders are drawn back to their limit and the elbows bend further, to
48° and 77°.

**The grip** is fitted to the bike's hoods in two steps, once the proportions are settled.
The hands are fixed in the world, so one solve holds for every frame, and Unreal only plays it.

1. **Place the palm.** The hand is set in a handshake grip: rolled 88° outward, not yawed and
   pitched 2° down. The palm point is on the hood's centreline, 0.542 m forward of the BB
   (on the hood body, behind the horn). It rises until the palm, the knuckles and the fingers'
   first segments clear the hood by 0.8 mm (23.1 mm lift in this fit). The arms
   follow by IK. A search over yaw, pitch and roll found that only a near-handshake roll lets
   every finger touch the hood with its tip below its knuckle; at 45–60° the ring and little
   fingers hang in the air.
2. **Close the fingers and thumbs.** Each joint, knuckle first, starts at a relaxed curl. If
   it's in the hood there, it opens to where it's clearest. Then it closes until its skin
   would come within 0.8 mm of the hood, lever or bar. The skin is checked by skinning the
   hand in numpy against the cockpit mesh.

The result, checked from above, behind, outside, inside and in front: the palm sits on top of
the hood body, and the index and middle fingers wrap the hood's body. The ring finger rests on
the hood's lower edge and the little finger curls round the bar below it, and the thumb wraps
under the hood's inside. The grip log gives the minimum clearance for each digit. `Cockpit` has its own grip, in the drops (below).

## The bars the fit measures

The palm and the drops' hook are not at fixed heights: they are measured from the bike's own
bars (`BikeRef.palm_x` / `drop_z`), so a frame with a taller head tube or a shorter stem fits
without new constants. The palm sits a hand's width behind the hood's front (`HOOD_BACK_FROM_FRONT`)
and the Cockpit grip a hand's depth below the tape's top end (`HOOK_BELOW_TAPE_TOP`), both
calibrated on the road bike to the old absolute targets (0.542 m, 0.802 m). `--stage contacts`
prints any bike blend's landmarks before a fit build.

Aerobars have no hoods and no drops (`BikeRef.is_aero`: the grip tape runs to the tips). The
aero grip (`place_aero`) closes a fist round each extension's upright taped run, palms facing in,
thumb over the top and wrist nearly straight, and holds each effort's back `AERO_FLATTER` degrees
flatter for the tuck. The forearms lie in the padded rests just ahead of the elbows
(`settle_forearms`), nearly parallel, with the elbows bent 65-75 degrees from straight. The
extensions and rests were moved to suit that arm (`bike/build_bike.py`), not the arm to suit them.
As the hips rock, the flesh presses at most 3.5 mm into the padding.
`Cockpit` keeps the same grip: the close-up rides the extensions too.

## Skeleton

MPFB's `game_engine` rig has **53 bones, all deforming**. The bone axes are MPFB's.

```
Root
└─ pelvis
   ├─ spine_01 ─ spine_02 ─ spine_03
   │                         ├─ neck_01 ─ head
   │                         ├─ clavicle_l ─ upperarm_l ─ lowerarm_l ─ hand_l
   │                         │     └─ {thumb,index,middle,ring,pinky}_{01,02,03}_l
   │                         └─ clavicle_r ─ upperarm_r ─ lowerarm_r ─ hand_r
   │                               └─ {thumb,index,middle,ring,pinky}_{01,02,03}_r
   ├─ thigh_l ─ calf_l ─ foot_l ─ ball_l
   └─ thigh_r ─ calf_r ─ foot_r ─ ball_r
```

In full:

- `Root`, `pelvis`, `spine_01`, `spine_02`, `spine_03`, `neck_01`, `head`
- per side (`_l`, `_r`):
  - `clavicle`, `upperarm`, `lowerarm`, `hand`;
  - `thumb_01`–`03`, `index_01`–`03`, `middle_01`–`03`, `ring_01`–`03`, `pinky_01`–`03`;
  - `thigh`, `calf`, `foot`, `ball`.

Skinning:

- There are at most **4 influences per vertex**, renormalised.
- The helmet, straps, glasses and brows are rigid to `head`.
- The heel and instep take their weights from the foot underneath them.
- The toe boxes, cleats and closure dials are rigid to `foot_*`.

## Animation: three efforts and the cockpit

There are three pedal actions, one per effort, and `Cockpit`. All four share the crank
timing, so the efforts blend frame for frame:

| Action | Back | Elbows | Pelvis roll | Head aims | Use for |
|---|---|---|---|---|---|
| `Pedal_Easy` | 35° | 25° | ±0.9° | 12 m ahead | recovery, low power |
| `Pedal` (default) | 25° | 48° | ±1.5° | 10 m ahead | steady riding |
| `Pedal_Hard` | 15° | 77° | ±2.7° | 8 m ahead | efforts, sprints, steep climbs |
| `Cockpit` | (8°) | 72° | ±1.5° | hidden | the first-person camera only |

Each effort is a full fit: the same hands on the hoods (`Cockpit`: in the drops), the same
cleats on the pedals, and the
back, shoulders and elbows solved again. `rider.blend` keeps `Pedal` on the armature, and the
others as fake-user actions. The FBX exports all four as takes named `Armature|<action>`.

**`Cockpit`** is for the first-person view, and only the arms are meant to be seen:

- **Camera:** at (−0.27, 0, 1.12), looking forward, pitched 8° down (the game's `CockpitTilt`), 61° horizontal FOV at
  16:9. The bars sit in the bottom third.
- **Hands:** in the hooks of the drops (`place_drops`), not on the hoods. From this camera
  the hoods grip showed only the thumb's edge of a hand over a small hood; a fist round the
  bar reads at a glance. The palm rests against the outside of the hook, thumb up. The
  middle and ring fingers wrap the front of the bar and the index finger lies up the bar
  toward the lever. The hook curves away from the little finger, so it curls like the ring
  finger rather than closing on air. The palm sits 10 mm behind the tube's middle
  (`DROP_BACK`), which leaves room for the thumb: its first joint swings 20° and it closes
  round the inside of the bar, about 1 mm clear of the tape. Further forward the thumb's base sat
  in the tape and the thumb lay through the bar in this view. The palm points are
  (0.551, ±0.227, 0.795).
- **Arms:** the shoulders are drawn down and back (the pelvis dropped to z 0.76 behind the
  saddle, the torso pitched 88°, the shoulders square and the elbows out), so the forearms
  reach in from the bottom corners of the frame to the drops.
- **Checked every 4th frame:** the camera sees no vertex of the torso, the upper arms or the
  head, the arm and shoulder skin stays 0.46 m from the camera, and the forearms enter at
  the bottom edge, 74% of the way out to the sides.
- **The rest is folded away and must be hidden:** the head is pulled down to the top tube
  (the helmet sits 20 mm into the frame), the pelvis is behind and below the saddle, and the
  knees bend 34–84°. Hide the head and legs in the game (`render_game_cockpit.png` shrinks
  the `head` bone to a point for the same reason). Don't blend `Cockpit` with the efforts.

**Looking down in Unreal:** the folded take is visible well outside that fixed camera crop in
free look and VR. Both use the same runtime correction in `RiderAnim.cpp`, even with motion off.
Before IK, `SettleShoulders` shares the shoulder twist with the clavicles. On TT it first pivots
the chest 40° around the shoulder line to clear the tucked sleeves without moving the arms.
After IK, `RollForearms` shares grip roll across the upper arm, forearm and wrist, with or
without gloves. The grip and finger pose stay fixed. To inspect the right cuff and sleeve,
use `-RideView=1 -RideLookPitch=-26 -RideLookYaw=32` in a daylight ride.

**Driving it from power in Unreal:** import the takes as three animation sequences and put
them in a 1D blend space on W/kg, for example Easy at 1.5, Pedal at 3.0 and Hard at 5.0.
Scale the play rate by cadence / 30, since one loop is one revolution over two seconds at 30 fps. Keep every
sample's crank phase in sync (a sync group, or one shared time), as the blend assumes it.
Blending halfway between two efforts moves the hands and feet off the bike by at most 3.8 mm
(Easy to Pedal) and 5.6 mm (Pedal to Hard). The game's movement layer (below) puts them back.

**The game's movement layer** (`RiderMotion.h`, run by `RiderAnim.cpp` after the takes are mixed)
adds what a loop can't: the rider leans into a bend about 0.4 s before the bike, drops the inside
elbow, looks to the exit with the head nearer level, pedals through the shoulders, breathes with the
effort and drifts on noise that never repeats. It moves the pelvis, back, shoulder blades and head,
then two-bone IK puts the hands on the steered bars and the feet on the pedals. The takes say where
those are, so a new body or bike needs only its own takes. The Motion setting scales it; Off, the
pacers, the PR ghost and the Kit preview play the takes alone. TT fits move less (`AeroTune`), and
their elbows stay on the arm rests while the back moves above them (`FTune::Pads`).

Speed adds its own part to the effort's. From 35 km/h, growing with the speed squared to 70, gusts
nudge the head and shoulders and the rider makes small corrections. Fast with little power, the torso
settles lower over more bent elbows, and coasting holds the pedals level. Pedalling hard, slowing or a
bend brings the rider up again.

**Standing** is part of the same layer, not a take: the seated takes with the hips 17 cm further
forward and 4 cm up, over the bottom bracket, the arms straighter (elbows bent about 38 degrees on the
hoods, 52 on a TT base bar), the heels 8 degrees higher and the bike rocking 6 to 8 degrees each way,
away from the pushing leg. The same solver keeps the hands and feet on the bike. On a TT bike one hand,
then the other, goes to the base bar before the hips rise, and back after they are down. On the
extensions and on the base bar's horns the palms face in; in the cockpit view the standing fist rolls
partly palm down (`OverTip`, `OverRoll`), with the elbows out (`FTune::Swing` and `Hinge`). The fist turns
about its own palm (`PalmOf`). Between the bars the hand lifts and the elbow swings (`Hop`) so the
forearm goes over the arm rest's raised edge. Up takes
about 1.5 turns of the pedals and down 1.75, both starting as a pedal comes over the top.

The rider stands (`FStand`; powers are shares of FTP):

| Reason | Starts | Sits again |
|---|---|---|
| Sprint | 1.5 at 15 km/h or more and 60 rpm or more, for 0.6 s | under 1.15, or after 14–22 s |
| Steep climb | 7% or more at 35–72 rpm and 0.75 or more, for 1.5 s | under 5%, 82 rpm or more, under 0.55, or after 12–28 s |
| Long climb | after 75–150 s seated at 3.5% or more, with 0.55 or more | after 8–14 s |

Up for at least 4 s (3 in a sprint) and seated for at least 8, and 20–45 between climbs. Coasting, going
downhill or a hard bend sits the rider down at once. In an ERG step the step's own target counts, not
the readings. Motion Off never stands. In the cockpit the view rises 5 cm, moves 3 cm ahead and tips
2.5 degrees down at Medium, and scales with the Motion setting; it doesn't follow the bike's rock.
`-RideStand=FROM,TO` holds the rider up between two ride seconds, for captures.
Body motion is off in unattended rides, so `-RideStand` and `-RideMoments` need `-RideSway`.

**One-off movements** (`RiderMoments.h`) come now and then: one that suits the ride, picked at
random from the ride's seed, 90 to 240 s after the last at Medium and never the same twice running.
Low spaces them out, High brings them closer and Off has none.

| Movement | When | What happens |
|---|---|---|
| Drink | easy and near flat, at most every 5 minutes | right hand to the cage, bottle to the mouth, back |
| Shake | not hard, up to 6% | either hand beside the bars, then back |
| Glance | no fast descent | over either shoulder; the cockpit view turns a third of the way |
| Drops | steady and near flat | the other view's grip: hoods to drops, or drops to hoods in the cockpit; on a TT bike, extensions to base bar |
| Tops | easy, not a TT bike | both hands beside the stem, back higher |
| Sit up | eased off after about 25 s over FTP | hands on the tops, or on a TT base bar, back up |
| Stretch | coasting down 2% or more | hips off the saddle, back arched, pedals level |

One hand always holds the bars, and none leaves them in a bend. Each hand is a distance along a path
(`FAct::U`) that it goes back down the way it came, so a sprint, bend, stop or steep descent can break a
movement off anywhere, and the bottle goes back into its cage. A pause holds it. The fingers mix the take's
own grip with the other view's (`URiderAnim::Other`), a fist closed on the bottle (`BottleFist`) or the
open hand. The bottle is `bike/build_bottle.py`'s; until it's imported the rider doesn't drink.
`-RideMoments=drink@12,shake-left@25,stop@40` starts movements (`FMoments::Names`, with `-left` for the
left side) or breaks one off at those ride seconds, for captures. It needs `-RideSway`: without it
Motion is off in an unattended ride and nothing starts. A cue is dropped while the last movement is
still ending (4 s on a TT bike, 7 s from the drops). `-RideCine` only works with `-RideClip`.

`tests/rider_moments_test.cpp` checks the choosing, the breaking off and every pose on the way.
`tests/rider_motion_test.cpp` (seated) and `tests/rider_stand_test.cpp` (standing) check it on the real skeletons in `tests/data/rider_takes.inc`. After
a fit changes, dump them again (`male_road`, `female_road`, `*_endurance` and `*_tt`):

    blender -b --factory-startup -P rider/dump_takes.py -- tests/data/rider_takes.inc NAME=rider.blend ...

Every action:

- **Frames:** 0–59 at 30 fps, one crank revolution, so 30 rpm at 30 fps. Frame 60 would equal
  frame 0, so it isn't included; loop 0–59. The crank angle is linear in time: 6° per frame.
- **Frame 0:** the drive-side (right) crank points forward (+X), and the crank turns so that a
  pedal at the top moves forward. To match the bike, rotate `Cranks` by −6° × frame about Y.
- **Keys:** location and quaternion on every deform bone, on every frame, linear. It was solved
  with Blender IK, baked, and then the constraints were removed.
  - Leg chains: thigh → calf → foot, with the cleat target on the pedal axle.
  - Arm chains: upperarm → lowerarm → hand, with the palm target on the hood.
- **The cleat point** is the cleat's centre projected onto the pedal axle: 12 mm under the cleat
  face (the pedal's stack) and 10 mm behind the ball of the foot. It stays on the axle within
  0.11 mm on every frame, with the pedals level.
- **Ankling:** pitch = 5° − 2° cos φ − 10° sin φ + 1° cos 2φ, with φ the crank angle from
  forward. The heel drops about 10° on the downstroke and the toe dips through the bottom.
- **Knees:** from about 70–72° at the top to 141–147° at the bottom of the stroke, the same on both
  legs, by effort. They never lock.
- **Upper body:**
  - The hands are fixed in the world.
  - The pelvis rolls (±0.9° to ±2.7°, by effort) and drops with each downstroke.
  - The upper torso counter-rolls only 0.25°, just enough to hold the shoulders still.
  - The head stays aimed at the road, 8–12 m ahead by effort.
- **Loop seam:** every bone's step from frame 59 back to frame 0 is checked against the largest
  step between consecutive frames. In every action it is 18.6 mm and 2.3° at most, against
  19.1–20.0 mm and 2.6° (28.4 mm and 3.6° in `Cockpit`), so the loop has no pop.

## Materials

Seven slots share one mesh. Normal maps are OpenGL (green up). The skin and kit share
a roughness texture; a second roughness map keeps the helmet vents matte under the
glossy shell. The Blender studio materials also use subsurface scattering, cloth sheen
and clear coat, which FBX does not transfer to the engine.

| Slot | Textures | Roughness | Other | Used on |
|---|---|---|---|---|
| `M_Skin` | `T_Body_BaseColor`, `T_Body_Normal`, `T_Body_Roughness` | 0.50 (texture) | subsurface 0.12 | skin, the short hair on the scalp |
| `M_Kit` | `T_Body_BaseColor`, `T_Body_Normal`, `T_Body_Roughness` (same as skin) | 0.62 (texture) | sheen 0.16 | jersey, bib shorts, socks (painted on the body) |
| `M_Helmet` | `T_Helmet_BaseColor`, `T_Helmet_Normal`, `T_Helmet_Roughness` | 0.27–0.73 | coat 0.55 | helmet shell |
| `M_Lens` | none: base (0.025, 0.090, 0.145) | 0.09 | metallic 0.65 | glasses lens, eyeballs |
| `M_Shoe` | `T_Shoe_BaseColor`, `T_Shoe_Normal` | 0.38 | | shoe uppers, soles, cleats |
| `M_Strap` | none: base (0.012, 0.012, 0.013) | 0.80 | | helmet straps and buckle, the helmet's inner liner, glasses frame |
| `M_Hair` | none: base (0.030, 0.019, 0.012) | 0.80 | | brows, eyelashes |

The kit is a texture on the body, not cloth. Colours are given in linear RGB:

- **Jersey:** navy (0.010, 0.024, 0.075), with a crew neck that leaves the throat bare and
  short sleeves that end 4 cm above the elbow with a hem: a fold in the normal map, slightly
  darker.
- **Accents:** orange (0.80, 0.22, 0.05) on split sleeve bands, glove cuffs, pocket lips and side panels. Each side panel is a
  straight round-ended stripe 56 mm wide from the hem to the armpit.
- **Tailoring:** side folds, shoulder seams, pocket dividers, a waist gripper and bib seams
  use the same rest-space fields for shaded colour and normal relief.
- **Gloves:** fingerless charcoal knit, wrist-relative cuff and knuckle binding. The fingers end on a
  plane across the knuckles; the thumb ends square to its own first joint. A repaint that moves no
  vertex or UV goes in with `OC_STAGE=textures` (body maps only).
- **Skin:** warmer cheek, ear and lip tones, fine stubble and 1.6 mm subsurface scale.
- **Bib shorts:** black, ending just above the knee (90% of the way down the thigh).
- **Socks:** white, mid-calf.
- **No marks:** there are no brands, logos or text anywhere.
- **Normal map:** a faint knit on the kit and barely any pore detail on the skin. On the arms
  and hands it adds faint flexor tendons on the inside of the wrist, two veins on the forearm
  (the cephalic along the thumb side and a branch across the back), extensor tendons fanning
  over the back of the hand, and bumps and creases over the knuckles. The skin is slightly
  glossier over those (the roughness drops by up to 0.1).
- **Tan line:** faint (`TAN_PALE` 0.15; at 0.80 it read as a bandage under the sleeve and as
  pale patches at the cockpit frame's edge). The skin under the sleeve is slightly paler,
  and the pale skin runs 1 cm into the cockpit frame along the forearm. `stats.json` gives the cut as
  `forearm_m.tan_line_t`, from 0 at the elbow to 1 at the wrist.

The gear:

- **Helmet:** a smooth aero road shell in navy with a twin pinstripe and rear flashes that wraps the skull: the rim sits above
  the brow, level over the ears and well down the back of the head, with a short tail and
  slimmer sides. It is smooth shaded. The vents are shallow dips (6 mm) in the shell, painted
  black and normal-mapped; the paint is wider than the dip, so the slot's edge stays clean.
  Side scoops and rear exhausts use the same field as the normal map. Black rim and straps.
- **Shoes:** a continuous asymmetric last replaces the individual toes from 109 mm
  ahead of the ankle. The toe box has staggered perforations and a welded guard. Black sole and heel cup,
  a strap with a stepped winding dial and a tapered cleat tongue. The new shells save
  3,376 triangles over the old shoes, even with the dials.

### Tint masks: skin tone, kit colours and swaps

The base colour textures bake one look. To change colours in Unreal without new textures, the
build also writes masks (linear, not sRGB), one region per channel:

| Texture | R | G | B |
|---|---|---|---|
| `T_Body_Mask` | jersey | accent (side panels, cuffs) | shorts |
| `T_Body_Mask2` | socks | hair | skin |
| `T_Helmet_Mask` | shell | rim | vents |
| `T_Shoe_Mask` | upper | trim (sole, heel cup, strap) | cleat |

`T_Body_Mask2.A` is C7, gloves. Import this map as linear RGBA (TC_DEFAULT with
sRGB off), not an RGB mask. Its alpha is independent data, not opacity. The cuff uses
the accent channel. The importer reads the glove colour from stats and falls back
to charcoal for older exports.

`glove_finish` paints a knit back, a matte suede surround and stitching in the hand bone's
frame. It changes the gloved shade, normal, roughness and preview colour, not coverage:
the separate thumb cut and cuff still come from `glove_fields`.

- **Channels sum to 1** on the body, and edges are antialiased, so a region's colour is a
  plain weighted sum: `colour = Σ channel × its colour parameter`.
- **`T_Body_Shade`** is the baked colour's brightness over its region's flat colour, with 0.5
  meaning no change. It carries the skin's mottling, the darker hems and the tan line. Multiply
  the tinted colour by `T_Body_Shade / 0.5`.
- **Bare hands:** in `T_Body_Shade` and `T_Body_Roughness`, red is painted with the gloves and
  green without them; `T_Body_NormalBare` is `T_Body_Normal` without them. `M_RiderTint`'s `Bare`
  parameter picks the second set, and RidePawn sets it when the kit's gloves are off.
- **Sleeve hem:** `cut_sleeve_hem` cuts a loop of edges round each sleeve's end, so no face is
  part sleeve and part skin, and the slots and masks meet on that loop. It also takes out the
  drape's slip there, which would bend the edge.
- **Defaults:** `stats.json` lists each channel's linear colour under `masks`. With those as
  the parameters, the tinted material closely matches `T_*_BaseColor`.
- **In Unreal:** import the other masks with sRGB off (compression "Masks"). Make one material per
  slot with a vector parameter per channel, and set them on a dynamic material instance:
  skin tone and hair on `M_Skin`, the kit colours on `M_Kit`. Both slots use the same body
  textures, so both can share one parent material.
- **Settings the importer owns:** the rider's textures are never streamed, so the borders stay
  at full resolution, and the shorts are matte (`SHORTS_ROUGH`, `SHORTS_SPECULAR` in
  `import_rider.py`, by the shorts mask), whatever the roughness map says there.
- **Other uniforms:** a design that keeps these regions is only a new set of colours. A new
  cut (longer sleeves, a different panel) is a change to `BodyMap.labels` in
  `build_rider.py` and a rebuild; the UVs and skeleton don't change, so a new set of body
  textures drops onto the same mesh.
- **Accessories:** the helmet, glasses, straps and shoes are separate material slots joined
  into the one mesh. To swap them in game they would export as their own skinned meshes on
  the same skeleton; that split isn't built yet.

## Stats (full build)

| | |
|---|---|
| Triangles | **67,382**: Skin 19,896, Kit 11,538, Helmet 13,272, Strap 15,472, Shoe 5,000, Lens 1,804, Hair 400 |
| Bones | 53 |
| Most influences per vertex | 4 |
| Largest cleat-to-axle distance | 0.10 mm in the efforts; 0.11 mm in `Cockpit` |
| Knee angle, min / max | 70.8° / 144.2° in `Pedal`; 71.8° / 147.4° in `Pedal_Easy`; 69.8° / 141.3° in `Pedal_Hard` |
| Largest hand-to-grip distance | 0.0 mm (to the palm point: the hoods, or the drops in `Cockpit`), every action |
| Interpenetration deeper than 5 mm | kit into `Frame` (includes the saddle): 7.9 mm Easy, 7.8 mm Pedal, 8.0 mm Hard; folded-away body and helmet in `Cockpit`: up to 20.2 mm, and kit into `WheelRear` 14 mm (hidden in game) |
| Hand and foot drift at a halfway blend | 3.8 mm Easy/Pedal, 5.6 mm Pedal/Hard |
| Forearm, width × depth (`forearm_m`) | 9.2 × 6.5 cm below the elbow (t 0.12), 8.1 × 5.5 cm mid (t 0.5), 5.4 × 4.0 cm at the wrist (t 0.95), both sides |

**Frame 0, per action.** Unreal can check itself against these; `stats.json` has them under
`frame0`, and the game cameras under `cameras`. The palms and hood contacts are the same in
every effort: palm L (0.542, 0.198, 0.924), R (0.542, −0.198, 0.924); hood contact (the top of
the hood under the palm) L (0.542, 0.198, 0.892), R (0.542, −0.198, 0.892). `Cockpit`'s palms
are in the drops, at (0.551, ±0.227, 0.795).

| Action | Back | Eye point | `head` bone |
|---|---|---|---|
| `Pedal_Easy` | 34.9° | (0.382, −0.003, 1.427) | (0.291, −0.003, 1.411) |
| `Pedal` | 25.0° | (0.427, −0.004, 1.325) | (0.336, −0.004, 1.311) |
| `Pedal_Hard` | 15.1° | (0.456, −0.008, 1.216) | (0.364, −0.008, 1.203) |
| `Cockpit` | 8.4° | (0.220, 0.004, 0.663) | (0.179, 0.004, 0.745) |

The penetration check confirms each candidate vertex with ray-parity counts. The nearest face's
normal alone misread a fingertip in the hollow between the hood and the lever as 27.6 mm inside.

The game's assumed eye point is (0.18, ·, 1.50). On this bike, at a 25° back, the real one is
0.25 m further forward and 0.17 m lower. The game's camera should take the eye point from
`stats.json` (or from the `head` bone) rather than the constant.

## Assets and licences

| Asset | Source | Licence |
|---|---|---|
| Base human mesh, macro and proportion targets, `game_engine` rig and weights, eyeballs, eyelashes | MPFB 2.0.18 (MakeHuman), installed as above | data **CC0 1.0** |
| Walkers' clothes, shoes, hair, skins, eyes and brows | MakeHuman system assets and community packs `skirts01`, `pants01`, `shirts01`, `shoes01`, `suits01` ([makehumancommunity.org](https://static.makehumancommunity.org/assets/assetpacks.html)), recoloured | **CC0 1.0** |
| MPFB add-on code (used to build only, not shipped) | same package | GPL-3.0-or-later |
| Helmet, straps, glasses, brows, shoes, cleats | built in `build_rider.py` | this repository |
| All textures | generated in `build_rider.py` (numpy) | this repository |
| Bike (reference only, not exported) | `../bike/build_bike.py` | this repository |

No paid assets are used, and nothing comes from Fab, Sketchfab or MetaHuman. There's no cloth or
physics simulation.

## Renders

- `render_hero.png` and `render_mounted.png`: three-quarter rider and rider on the bike.
- `render_kit.png` and `render_profile.png`: rear tailoring and headgear without the bike.
- `render_game_chase.png`: the game's chase camera, 5.1 m behind (0.18, 0, 1.62) along a view
  pitched 2° down, 61° HFOV, 16:9.
- `render_game_cockpit.png`: `Cockpit` from the game's cockpit camera, with the head hidden.
- `render_hands_top.png`: both hands on the hoods from above and in front, clear of the helmet.
- `render_cockpit_closeup.png`: `Cockpit` from the cockpit camera at 30° HFOV, centred on the
  right hand in the drops.
- `render_chase.png`: about 3 m behind and 1.4 m up.
- `render_side_drive.png` and `render_side_non_drive.png`.
- `render_front.png`.
- `render_efforts.png`: the drive side at frame 0 in each effort, side by side.
- `render_contact.png`: the drive side at frames 0, 8, 15, 23, 30, 38, 45 and 53, each labelled
  with its crank angle.
