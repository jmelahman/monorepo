# Seated PC VR — Step 3

This is not a January release feature. It runs the PC game in the headset, not a
standalone Quest build. Ordinary launches do not need an OpenXR runtime.

## Try it on this NixOS PC

1. Install **WiVRn 26.11** on the Quest 3S and confirm the version in the app's
   About screen. It must match the PC server configured by
   [vr.nix](../../nixos/modules/vr.nix). If the store version differs, use the
   headset APK from the [matching WiVRn release](https://github.com/WiVRn/WiVRn/releases/tag/v26.11)
   (sideloading requires Quest developer mode).
2. Put the Quest and PC on the same LAN. Open **WiVRn Server** from the desktop
   (or run `wivrn-dashboard`), start its server if not already running, and
   enable pairing. Open WiVRn on the headset, select this PC, and enter the PIN
   shown on the desktop. Wait for the dashboard to show the headset connected.
   Choose 72 Hz if the client offers it. WayVR is not required to start the ride.
3. For the **native Linux Steam build** on this machine, set **Properties →
   General → Launch Options** to:

   ```text
   PRESSURE_VESSEL_FILESYSTEMS_RW=/run/user/1000/wivrn %command% -RideVR
   ```

   Keep Steam Linux Runtime in use (not Proton), with WiVRn selected as the
   host OpenXR runtime. Pressure Vessel needs access to WiVRn's compositor
   socket directory; substitute your UID for `1000` if it differs. The 13:25
   package log found the runtime but failed `xrCreateInstance` with
   `XR_ERROR_RUNTIME_UNAVAILABLE`; with the socket exposed, the 13:27 and
   13:28 runs initialized WiVRn v26.11 and entered stereo. A direct run of
   this Steam binary from the NixOS host shell hits `stub-ld`: the generic
   Linux ELF interpreter/libraries it expects are not available there. Steam
   supplies that environment; exporting the socket path alone won't make a
   direct host launch work. Clear the launch options to go back to flatscreen.

   Alternatively, for **editor game mode**, run from `veloverse/` in this
   checkout with no other Unreal instance running:

   ```bash
   wivrn_root=$(dirname "$(dirname "$(readlink -f "$(command -v wivrn-dashboard)")")")
   xr_manifest="$wivrn_root/share/openxr/1/openxr_wivrn.json"
   test -r "$xr_manifest" &&
     nix run --offline .#vv -- env XR_RUNTIME_JSON="$xr_manifest" bash -c '
       export SDL_VIDEO_DRIVER=wayland
       cd /workspace/ue || exit
       exec bash /workspace/veloverse/scripts/ue_env.sh --isolate -- \
         "$UE_ROOT/Engine/Binaries/Linux/UnrealEditor" \
         /workspace/ue/Veloverse/Veloverse.uproject /Game/World/L_World \
         -game -windowed -resx=1280 -resy=720 -log -RideVR \
         -RideStart=900 -RideTrainer=sim -RideWatts=90
     '
   ```

   This is the foreground, isolated-profile equivalent of `scripts/play.sh`.
   The first launch may build the editor library. `XR_RUNTIME_JSON` applies
   to this launch only. The simulator rides at low power without a trainer.
   For regular riding, launch with just `-RideVR`. Bluetooth is the default;
   select Sim in the VR panel for a keyboard/gamepad ride. Pair trainer devices
   through the existing desktop sensor workflow first; VR has no device picker.
4. Once tracking starts, sit on the trainer, face straight over the physical
   bars and press **F8** with the desktop game window focused. This sets
   seated position and forward heading, leaving pitch and roll to your head.
   There is no automatic recenter. If tracking wasn't ready, press F8 again
   once it is. **Esc**, **Tab**, **M**, or gamepad **Start** opens the
   comfort menu. Choose **Quit ride** and confirm with Enter/A to exit.
   Stop if the frame rate or motion feels uncomfortable.

### What you see

The headset shows the world, bike cockpit, and a compact bike-mounted HUD:
speed, power, heart rate, cadence, grade and ride distance. A missing sensor
shows `--`. The HUD refreshes at about 4 Hz and is not attached to the head.

The quick menu stops the ride while open; head tracking still works. Select a row
with Up/Down or D-pad; Left/Right changes values, and Enter/A activates actions.
Esc/Tab/M, Start, or gamepad B closes the menu. Move through routes with
Left/Right and press Enter/A to switch. Time of day, weather and trainer
changes apply for this ride only. In Sim, hold Up/W or RB to increase watts,
Down/S or LB to reduce them. Left/Right (or D-pad) picks a turn at a junction.

Render scale, eye offsets, damping, horizon mode, turn vignette and HUD visibility
take effect immediately. Select Turn vignette for a preview while paused.
**Save VR settings** writes only `vr_settings.json` beside `profile.json`.
**Reset to defaults** previews factory settings; select Save to keep them.
Launch flags override the loaded values for that launch; nothing is written
until Save is selected. The world-space *start* menu is not implemented:
`-RideVR` still starts directly on the bike. If stereo fails to start, look for
the `RideVR` warning; `-RideVR -nohmd` and ordinary launches do not apply VR
settings. No Quest-controller actions or headset sign-off are included.

### Headset facing left at startup

The user reported looking left rather than over the bars, then confirmed
that relaunching put the bars straight ahead. Both December 29
Steam runs logged an automatic recenter on frame 1. The first tracked pose
is not necessarily the seated pose: if you were looking right at launch,
the old recenter treated that as forward and looking straight afterward
pointed left in the game. Step 2 removes that automatic reset and only
accepts F8 when there is a valid pose. F8 was also available in the old build.

`PlaceRideVR` gives the yaw-only pawn root and the pitched bike the same
`SmoothFrameYaw`. The bike's front hub is on +X; the eye offset is along
-X, with zero lateral offset. The HMD-locked child camera adds the tracked
pose, with pawn/controller rotation explicitly off. OpenXR's
`ResetOrientationAndPosition(0.f)` zeros yaw in **LOCAL tracking space**,
not world space; the parent already applies bike heading. There is no
fixed yaw correction. On Quest, verify by launching while looking aside,
then sitting straight and pressing F8: bars should be ahead, and turning
left/right should still move the view freely. This diagnosis explains how
an intermittent offset can arise without a bike-axis bug; the new behavior
still needs a physical retest.

### Helmet, seat fit and bike motion

The VR cockpit uses a copy of the full rider mesh. Step 2 masks its head
and neck bones and hides helmet, strap, lens and hair material slots at every
LOD, including after a rider-mesh swap. The cockpit torso, arms and existing
leg pose stay; the separate chase body does not render in VR. Flatscreen
and other riders' meshes are unchanged.

The standard bike's neutral eye is 27 cm behind the bottom bracket and
nominally 120 cm above the road before tyre correction. For comparison,
the flat cockpit's reference eye is 27 cm back and 112 cm up, looking 8°
down; VR does not force that down angle or assume an individual fit.
Append `-RideVREyeOffset=10,5` to move the VR eyes 10 cm forward and 5 cm
up. The default is `0,0`; negative values move back/down, and each axis
clamps to ±30 cm. Face over the bars and press F8 after putting on the headset.

The bike and head rig already shared smoothed yaw. The remaining relative
motion came from raw pitch and tyre-grounding correction on the bike
while the rig stayed level on the road. Step 2 damps bike pitch and tyre
height with a 0.22-second default time constant (live range 0.05–0.60 s).
The bike and eyes share the filtered vertical anchor. The rig defaults to gentle road pitch,
easing in a fraction of road pitch with no bank; the optional level mode locks the horizon. Turn vignette defaults off; when raised, it fades in with bike
turn rate, not head movement. Tyre contact can briefly look softer at abrupt
grade changes. This does not filter head tracking, cancel turns or mask
long frames; the old headset frame rate itself can make the bike look jerky.

## Startup and rendering

In UE 5.8, `StereoRendering.cpp` accepts either `-vr` or
`GeneralProjectSettings.bStartInVR` (Veloverse leaves the latter false).
That is a stereo decision, not plugin isolation. OpenXR's HMD module loads at
`PostConfigInit`, and `LaunchEngineLoop.cpp::PreInitHMDDevice` probes modules
before RHI creation even if stereo is not requested. `-nohmd` skips that probe
and `UEngine::InitializeHMDDevice`; it does not stop module loading and is not
a guarantee against the Vulkan RHI querying a registered module.

The `EarliestPossible` Core-only project module runs before that phase. It
uses UE's `-DisablePlugins=OpenXR` switch on ordinary launches, and translates
`-RideVR` to `-vr -RideNoMenu` for the game unless `-nohmd` is also present.

- **Render scale:** append `-RideVRScale=70` (the default). Whole percentages
  clamp to 50–100. Without a valid flag, the ride uses the saved VR scale,
  or 70% by default. The VR menu changes the primary scene `r.ScreenPercentage` with TAA upsampling; it does **not** resize the
  OpenXR swapchain. `RideVR.cpp` leaves HMD pixel density at 1.0 and does not
  use `xr.SecondaryScreenPercentage.HMDRenderTarget`. At 70%, scaled passes
  shade about 49% as many pixels, at the cost of softer fine detail. Try 50
  for less GPU load or 100 for sharper detail. This doesn't reduce the
  streaming resolution or the cost of every pass. The boot log prints the
  chosen scale.
- **Scene budget:** VR defaults to Low instead of Medium for shorter view
  distances and thinner foliage. The boot overrides keep a single 512 px
  raster shadow cascade, further thin landscape grass, and disable
  Lumen/SSR, ambient occlusion, volumetric fog/clouds, DOF and motion blur.
  The project stays deferred and uses low-cost TAA instead of TSR; it does
  not switch to forward/MSAA with Nanite vegetation. Expect simpler
  lighting, sky and vegetation. A one-off
  `-RideQuality=0..4` changes the scalability preset, not the forced VR
  CVars. No flat settings or player preferences are changed or saved.
- **Instanced stereo:** leave `DefaultEngine.ini` unchanged. Linux targets
  `SF_VULKAN_SM6`. UE's Vulkan SM6 metadata advertises instanced stereo but
  marks multi-viewport support runtime-dependent, and
  `FStereoShaderAspects` reads `vr.InstancedStereo` as a cached shader-platform
  setting. A boot switch against the current cooked shaders isn't safe.
  Test a separate VR cook with its own shader library and measure cook time,
  disk, both eyes and frame time before enabling it; do not change the
  shared depot's cook or turn on mobile multiview. The current build uses
  separate eye views.

### WiVRn layer submission investigation

In `Veloverse-backup-2026.12.29-19.27.17.log` (13:27 local), the Vulkan
window swapchain was recreated on frame 49; on frame 51 UE logged an XR
image release attempt for an image it hadn't marked ready, then
`xrEndFrame` returned `XR_ERROR_LAYER_INVALID`. The run continued and other
recreations got the release warning without another logged ensure. The
13:28 run also got the startup release warning but no invalid-layer error.
This puts XR image/layer lifetime around a resize high on the list, but
does not identify the rejected layer or prove which side is at fault.

- **UE/WiVRn boundary:** `FOpenXRSwapchain::ReleaseCurrentImage_RHIThread`
  emits the not-ready warning and skips the actual release. UE builds the
  projection/overlay headers and WiVRn validates them at `xrEndFrame`.
  Veloverse's VR pawn sets the camera, tracking origin and mirror mode; it
  doesn't acquire, release or submit images. The log says WiVRn did not
  expose `XR_KHR_composition_layer_depth`, so disabling depth submission is
  not an explanation or confirmed fix for this run.
- **Depth experiment:** the VR boot path sets `xr.OpenXRAllowDepthLayer=0`
  before HMD initialization. This removes optional OpenXR composition depth
  where a runtime would otherwise submit it, not stereo color or Unreal's
  depth buffer. Append `-RideVRAllowDepthLayer` to restore UE's default for
  a controlled A/B on a runtime that exposes the extension. It should make
  no difference on the logged WiVRn configuration.
- **Visibility mask:** UE abandons the mask when it can't build all the
  runtime meshes. `vr.HiddenAreaMask=0` gates **drawing** the mask, not UE's
  runtime query/build or layer submission. Leave it alone.
- **Format and alpha:** the 10-bit warning is UE's Vulkan OpenXR render
  bridge falling back to 8-bit sRGB for the XR target; the desktop Vulkan
  window swapchain is separate. Don't force another format or change the
  Vulkan path. `xr.OpenXRInvertAlpha` defaults off and is for supported
  alpha-composition extensions, not swapchain image readiness.
- **Project-side diagnostic:** the recurring stereo debug-layer warning
  comes from UE's debug canvas, not a Veloverse overlay. Start with a fixed
  mirror size and no `stat` overlays; compare startup and the same deliberate
  resize with and without `-RideVRLayerEmulation`. This sets
  `xr.OpenXRForceStereoLayerEmulation=1` before UE caches it, bypassing native
  overlay swapchains without replacing the main projection swapchain. It
  can change overlay composition and is opt-in, not a confirmed fix.
  If the error persists, repeat that startup/resize test with
  `-RideVRAcquireAnyThread` (sets `xr.OpenXRAcquireMode=1`, any thread) vs.
  no flag (UE defaults to mode 2, RHI thread only). Change one setting at a
  time. Capture UE `-LogCmds="LogHMD VeryVerbose"` and
  the WiVRn server log together around the resize. A reproducible layer
  rejection with image acquire/wait/release and layer details is needed
  for an engine/runtime fix.

## Packaging

For Linux x86-64 and Win64, build and stage the **PC Development** target with
the project OpenXR plugin enabled. Use the normal staged game data, including
the cooked hub world, ride track and cockpit, all OpenXR runtime modules and
plugin dependencies from the target receipt, and UE's staged platform
OpenXR loader (do not copy a headset runtime into the depot). Linux uses
Vulkan with WiVRn; Windows needs an OpenXR runtime compatible with the chosen
RHI, e.g. Meta Quest Link set as the active runtime. Launch that game
executable with `-RideVR -RideStart=900 -RideTrainer=sim -RideWatts=90`.
The Steam launch above was observed on Linux; it is not a Windows headset
test. No Android/Quest package is in scope.

## Measurement target

[Meta's Quest 3S specifications](https://www.meta.com/quest/quest-3s/)
list 1832 × 1920 display pixels per eye and 72 Hz support. The simulation's
target is that **render** size (3664 × 1920 for both eyes), not a claim that
WiVRn recommends that same size: distortion, streaming resolution and client
settings can change it. At 72 fps the whole per-frame budget is 13.89 ms,
including headroom for the runtime and streaming. A headless simulation does
not measure the actual headset, video encoding or Wi-Fi latency.

### Radeon 780M, packaged WiVRn baseline (before Step 2)

The 13:28 Steam log measured **10.1 fps**, about **95–100 ms GPU** and
**11 ms draw** at `r.ScreenPercentage=100`, with
`bInstancedStereoEnabled=0`. The GPU time, not the render-thread time,
dominates here. Even halving all GPU cost would not meet the 72 Hz budget.
Repeat the same route and WiVRn settings at 100%, 70% and 50% on the same
build, then compare steady-state GPU/frame times and headset clarity with
the old build. No post-change Quest performance or layer-error fix is
claimed without that test.

### Radeon 780M, headless Linux/Vulkan (Step 2)

Job 1003 ran the Step 2 scene budget at 100%, 70%, 70%, then 100%, before
the cockpit masking/damping change. Same Harbour start (900 m, 250 W,
daylight) and private Monado simulator described below; fixed 24 Hz
simulation with 90 warm-up and 90 measured frames per run. The times
are measured wall-clock frame times and GPU times, not the simulation
step or WiVRn frame delivery.

| Render scale and run | Median frame (ms) | Median GPU (ms) | Median draw (ms) |
| --- | ---: | ---: | ---: |
| 100%, first | 68.6 | 65.3 | 16.0 |
| 70%, first | 42.3 | 40.9 | 15.1 |
| 70%, second | 43.6 | 44.5 | 15.6 |
| 100%, second | 69.0 | 66.0 | 16.5 |

The lower scale cut median frame time by about 37% in this test. Mean
throughput went from 14.7–14.9 fps to 20.2–23.2 fps; the slower 70% run
had one 280 ms frame. Both are still well short of 72 Hz. The fixed-mirror
simulator did not reproduce the WiVRn layer error. Job 1003 also checked
default and `-RideVR -nohmd` launches with an invalid OpenXR manifest:
neither mounted or probed OpenXR or applied the VR boot CVars.
The final build (job 1004) launched stereo with depth submission off and
confirmed the requested +10/+5 cm eye offset and four masked headgear
slots, with no automatic recenter or layer rejection in that smoke test.
This does not verify either change on the Quest.

### Radeon 780M, headless Linux/Vulkan (Step 1)

Monado 25.1.0's simulated HMD used a private IPC socket and the null compositor,
without a display server or WiVRn. The QA build changed the null compositor's
reported eye size and pacing from 320 × 240 at 20 Hz to 1832 × 1920 at 72 Hz.
Distinct eye views and the first valid-pose recenter were captured in a
3664 × 1920 undistorted mirror; the physical F8 key and headset were not tested.

Job 933 ran three interleaved pairs at the same Harbour start (900 m, 250 W,
daylight, Medium scene preset, fixed 24 Hz simulation, 120 measured frames
after 120 warm-up frames). VR used the Step 1 TAA/raster-shadow overrides at
100% scale. Both
sides used the QA setting `r.VolumetricRenderTarget=0`. These are wall-clock
frame and GPU times, not the fixed simulation step.

| Pair | Flat 1080p frame p50 / p95 (ms) | Stereo frame p50 / p95 (ms) | Stereo GPU p50 / p95 (ms) |
| --- | ---: | ---: | ---: |
| 1 | 63.7 / 70.7 | 206.3 / 236.1 | 203.7 / 217.3 |
| 2 | 64.2 / 73.5 | 207.0 / 226.3 | 201.1 / 215.9 |
| 3 | 63.4 / 73.2 | 203.6 / 223.5 | 200.0 / 214.6 |

The paired tool flagged telemetry and spread, so this is not a precise
estimate of the stereo penalty. Nevertheless, all three stereo runs took
about 200 ms of GPU time at the median (roughly 5 fps end-to-end). Even giving
rendering the entire 13.89 ms budget, the same workload would need roughly
15–16× the measured p95 GPU throughput; render-thread p95 was also 20–26 ms.
The 780M is not a viable 72 Hz target at this quality. An upper-tier dedicated
GPU is the class to test after further profiling and workload reductions,
not a recommendation to buy one: these runs don't show that any particular
card, even a high-end one, can hold 72 Hz.

The first stereo still showed an eye-dependent cloud cutoff with the
benchmark's volumetric render-target override. The cutoff was absent in
job 935 with `r.VolumetricRenderTarget=1` (the engine default), with clouds
still on. The attached full-size eyes use that setting. The existing
world-space bike computer can show a duplicate image in the left eye, and
the existing jersey/arm mesh can intrude when looking down. These are
known limitations, not new VR panels. Job 935 did not benchmark those
visual variants.

### Flat-launch regression check

Compared the normal side of job 933 against master `95b21b840` in job 934:
same `bench_ab.sh` scene, Medium, 1920 × 1080, same flags except no
`-RideVR` on either side. A deliberately invalid `XR_RUNTIME_JSON` produced
no loader lookup or OpenXR error on the branch. Median-frame-time ranges
were **61.2–66.3 ms** on master (six runs) and **63.4–64.2 ms** on the
branch (three runs); logged engine initialization was **20.3–22.7 s** and
**15.7–22.7 s**, respectively. The t=12 s stills differ by 0.24 on average
per 8-bit RGB channel (95th percentile 1). No regression was resolved above
run-to-run noise. The builds ran in separate blocks, not alternated;
telemetry flagged clock variation, and the earlier branch-only self-check
(job 926) was noisier and slower on both sides. This is not a sub-ms proof or
a packaged-startup benchmark.

## Step 3 headset follow-up

On Quest, confirm both eyes show a legible HUD and menu, and check seated
reach/placement across the full range of eye offsets. Try keyboard and gamepad,
including recenter while tracking, route switching and a full quit/relaunch.
Check directional comfort and 780M frame time with vignette off and on before
treating this as release-ready. Keep direct-to-ride startup until a world-space
start flow has its own headset verification.
