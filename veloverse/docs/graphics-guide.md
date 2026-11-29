# Veloverse Graphics & Performance Tuning Guide

On first launch, Veloverse inspects your GPU type and video memory (VRAM) and picks a conservative starting preset so your first ride is smooth without stuttering or crashes:

| Hardware class | Starting preset | Default upscaling |
| --- | --- | --- |
| Integrated GPU (iGPU) | **Low** | Performance (50%) |
| Dedicated GPU `< 5 GB` VRAM | **Medium** | Balanced (67%) |
| Dedicated GPU `5–8 GB` VRAM | **High** | Quality (75%) |
| Dedicated GPU `9+ GB` VRAM | **Epic** | Quality (75%) |

If Veloverse started you on **Low** or **Medium**, the world looks **dramatically sharper and denser** as you step settings up. You can adjust everything live from **Settings → Graphics** and **Settings → Detail** (no restart required).

---

## High-Leverage Options to Try First

If you have FPS headroom and want the biggest visual upgrade for the smallest performance cost, try these **in order**:

### 1. Upscaling (`Settings → Graphics → Upscaling`)
- **What it does:** Renders the 3D world at a fraction of your monitor's resolution and reconstructs it with Unreal's Temporal Super Resolution (TSR):
  - **Performance** (50%) → **Balanced** (67%) → **Quality** (75%) → **Off** (100% native)
- **Why try it first:** Stepping from **Performance → Quality** immediately sharpens pine needles, distant mountains, road markings, and grass blades. **Quality (75%)** is the sweet spot for almost every GPU — nearly indistinguishable from native 100% at a fraction of the GPU cost.

### 2. Foliage & View Distance (`Settings → Detail → Foliage` / `View Distance`)
- **What it does:** Controls grass density, meadow reach, and how far ahead roadside trees, rocks, and coastal cliffs stay at full Nanite detail.
- **Why try it second:** Veloverse is a cycling world — your eyes are always 20–100 m up the road. Raising **Foliage** and **View Distance** from **Low/Medium → High** fills in the grass carpet right up to the road shoulder and removes pop-in on climbs.

### 3. Global Illumination (`Settings → Detail → Global Illumination`)
- **What it does:** Controls Lumen's bounce lighting in forests, under bridges, and across snowy alpine ridges.
- **Why try it third:** Stepping **Global Illumination** up to **High** transforms Greenwood's forest canopy and Vael's valleys from flat shadows into rich, lifelike sunlight and sky bounce. If you ever need to reclaim FPS on a mid-range card, dropping GI from **Epic → High** (or **High → Medium**) is the single biggest FPS win.

### 4. Shadows (`Settings → Detail → Shadows`)
- **What it does:** Controls Virtual Shadow Map resolution and draw distance for trees, buildings, and riders.
- **Tip:** **High** looks crisp on virtually all monitors. **Epic** has a noticeable GPU cost in dense forests like Greenwood and Harbor Town with only subtle visual gains.

### 5. Reflections & Effects (`Settings → Detail → Reflections` / `Effects`)
- **What it does:** Water reflections on Harbor Bay / Vael Fjord, wet-road speculars during rain, and rain/snow particles.
- **Tip:** Lowest priority when upgrading; **Medium** or **High** is plenty unless you ride in wet weather frequently.

---

## Quick Recipes by Goal

- **"I'm on a laptop / iGPU and want it to look better without dropping below 30–40 FPS":**
  Keep **Overall Quality = Low**, then raise **Upscaling → Balanced (67%)** and **View Distance → Medium**.
- **"I have a mid-range GPU (RTX 3060 / 4060 / RX 6600–7600) and want 60 FPS":**
  Start at **High** with **Upscaling = Quality (75%)**. If a dense forest dips below 60 FPS, drop **Shadows → Medium** first (keeps Lumen lighting and lush grass intact).
- **"I have a high-end GPU (RTX 4070+ / RX 7800 XT+)":**
  Set **Overall Quality = Epic** with **Upscaling = Quality (75%)** (or **Off** at 1080p/1440p).
