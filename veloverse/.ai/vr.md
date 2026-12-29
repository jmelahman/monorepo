# Developer VR spike — Step 1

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
3. With no other Unreal instance running, run from `veloverse/` in this checkout:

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
   For a connected trainer, replace `-RideTrainer=sim -RideWatts=90` with
   `-RideTrainer=ble`; the spike does not add trainer pairing UI in VR.
4. Sit on the trainer, face the bars, and press **F8** with the desktop game
   window focused. This aligns the seated position and heading, leaving pitch
   and roll to your head. Press **Esc** in the desktop game window to quit.
   Stop immediately if the frame rate or motion feels uncomfortable.

### What you see

The headset shows the world and bike cockpit with OpenXR head tracking and eye
projections, at 100 Unreal units per metre. It does not show the Slate HUD or
menus; the desktop mirror still has the HUD. This launch goes directly into a
ride. No Quest-controller actions, in-headset menus, new bike display, comfort
or physical headset sign-off are included. The nominal neutral eye is 120 cm
above the road under the bike and is not an individual bike fit. The ride still
translates and turns with the road; only the rig pitch/roll and cosmetic head
motion are removed. If no stereo device starts, look for the `RideVR` warning
in the log: the game falls back to the desktop for that launch.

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
`-RideVR` to `-vr -RideNoMenu` for the game. VR selects raster shadows, no
Lumen/SSR, TAA, no DOF, and the runtime's recommended eye dimensions at 1.0
pixel density. The flat graphics settings are not changed or saved by that
override. Instanced stereo and mobile multiview are not enabled globally:
both affect shader permutations, and a Vulkan VR-only cook has not been
verified. The spike uses separate eye views.

## Packaging

For Linux x86-64 and Win64, build and stage the **PC Development** target with
the project OpenXR plugin enabled. Use the normal staged game data, including
the cooked hub world, ride track and cockpit, all OpenXR runtime modules and
plugin dependencies from the target receipt, and UE's staged platform
OpenXR loader (do not copy a headset runtime into the depot). Linux uses
Vulkan with WiVRn; Windows needs an OpenXR runtime compatible with the chosen
RHI, e.g. Meta Quest Link set as the active runtime. Launch that game
executable with `-RideVR -RideStart=900 -RideTrainer=sim -RideWatts=90`.
These are packaging requirements, not claims of a packaged/Windows headset
test. No Android/Quest package is in scope.

## Measurement target

[Meta's Quest 3S specifications](https://www.meta.com/quest/quest-3s/)
list 1832 × 1920 display pixels per eye and 72 Hz support. The simulation's
target is that **render** size (3664 × 1920 for both eyes), not a claim that
WiVRn recommends that same size: distortion, streaming resolution and client
settings can change it. At 72 fps the whole per-frame budget is 13.89 ms,
including headroom for the runtime and streaming. A headless simulation does
not measure the actual headset, video encoding or Wi-Fi latency.

### Radeon 780M, headless Linux/Vulkan

Monado 25.1.0's simulated HMD used a private IPC socket and the null compositor,
without a display server or WiVRn. The QA build changed the null compositor's
reported eye size and pacing from 320 × 240 at 20 Hz to 1832 × 1920 at 72 Hz.
Distinct eye views and the first valid-pose recenter were captured in a
3664 × 1920 undistorted mirror; the physical F8 key and headset were not tested.

Job 933 ran three interleaved pairs at the same Harbour start (900 m, 250 W,
daylight, Medium scene preset, fixed 24 Hz simulation, 120 measured frames
after 120 warm-up frames). For VR the render overrides above applied. Both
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
