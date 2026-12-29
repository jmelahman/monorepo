"""Builds /Game/Coast/Materials/M_NightStars and /Game/Coast/Materials/M_NightAurora, and refreshes
/Game/World/Features/M_FeatureWarmGlass (so lit windows respond to MPC_Night "Night" at night)
without rebuilding L_World.

Run via: bash scripts/ue_run.sh rebuild_night_mats.py <scratch>/<ticket>/qa/night_mats.log
"""

import os
import sys

sys.path.append(os.path.dirname(os.path.abspath(__file__)))
import ue_lib
import unreal

MATS = "/Game/Coast/Materials"
WORLD_FEATURES = "/Game/World/Features"

STAR_HLSL = r"""
float2 d = UV * 2.0 - 1.0;
float r2 = dot(d, d);
float core = exp(-r2 * 11.5);
float halo = 0.20 * exp(-r2 * 2.6);
float mask = saturate(1.0 - r2);
mask *= mask;
float phase = ColA * 6.2831853;
float twinkle = 0.80 + 0.20 * sin(Time * (1.2 + ColA * 2.3) + phase);
return Col * (core + halo) * mask * twinkle * Opacity;
"""

AURORA_HLSL = r"""
float u = UV.x;
// Breathe along the lower edge, leaving gaps of sky between the folds.
float v = UV.y + 0.037 * sin(UV.x * 33.0 + Time * 0.14 + Curtain * 5.0)
               + 0.018 * sin(UV.x * 72.0 - Time * 0.09);
float p = Curtain * 6.2831853;

// Soft edge taper at ribbon ends so curtains never terminate abruptly.
float edgeX = smoothstep(0.0, 0.13, u) * smoothstep(1.0, 0.87, u);

// Slow drifting horizontal warp across the magnetic curtain folds.
float drift = Time * (0.009 + 0.003 * Curtain);
float w1 = sin((u * 9.0 + drift * 2.4) * 6.2831853 + p);
float w2 = sin((u * 21.0 - drift * 1.7 + v * 0.45) * 6.2831853 + p * 1.7);
float uWarp = u + 0.014 * w1 + 0.005 * w2;

// Layered vertical plasma rays with dark gaps between drifting shafts.
float raysA = 0.5 + 0.5 * sin((uWarp * 52.0 + drift * 1.3) * 6.2831853 + p);
float raysB = 0.5 + 0.5 * sin((uWarp * 118.0 - drift * 2.1) * 6.2831853 + p * 2.3);
float raysC = 0.5 + 0.5 * sin((uWarp * 245.0 + drift * 3.1) * 6.2831853 + p * 0.7);
float rays = pow(raysA, 1.8) * 0.52 + pow(raysB, 2.4) * 0.34 + pow(raysC, 3.0) * 0.22;
rays = 0.22 + 0.95 * rays;

// Travelling substorm brightness waves so curtains breathe across a 20 s clip.
float band = 0.45 + 0.55 * sin((u * 2.4 - Time * 0.045) * 6.2831853 + p * 1.3);
float gap = smoothstep(0.14, 0.62, band + 0.25 * w1);

// Realistic vertical profile: sharp luminous lower arc, tall fading upper veil.
float baseRise = smoothstep(0.0, 0.11, v);
float lowEdge = baseRise * exp(-max(0.0, v - 0.09) * 4.5) * (1.0 - smoothstep(0.72, 1.0, v));
float upperVeil = baseRise * exp(-max(0.0, v - 0.10) * 1.95) * (1.0 - smoothstep(0.84, 1.0, v));

// Physical auroral emission colours:
//   - faint crimson/magenta N2+ rim along very bottom edge of intense arcs
//   - bright 557.7 nm atomic oxygen emerald green core
//   - cyan-teal transition
//   - tall nitrogen violet-magenta upper rays
float3 fringeCol = float3(0.76, 0.13, 0.42);
float3 greenCol  = float3(0.11, 1.00, 0.42);
float3 tealCol   = float3(0.06, 0.80, 0.72);
float3 violetCol = float3(0.64, 0.18, 1.00);

float fringeW = smoothstep(0.02, 0.065, v) * (1.0 - smoothstep(0.075, 0.135, v)) * saturate(band);
float3 col = lerp(greenCol, tealCol, smoothstep(0.24, 0.54, v));
col = lerp(col, violetCol, smoothstep(0.19, 0.54, v));
col = lerp(col, fringeCol, fringeW * 0.48);

// Higher curtains favour softer upper violet rays slightly more than the lowest arc.
float curtainWeight = lerp(1.0, 0.68, Curtain);
float intensity = (lowEdge * 1.35 + upperVeil * 0.85) * rays * gap * edgeX;
intensity *= curtainWeight * Opacity;
return col * intensity * 0.065;
"""


def _custom(g, code, inputs, out_type=unreal.CustomMaterialOutputType.CMOT_FLOAT3):
    pins = []
    for name in inputs:
        pin = unreal.CustomInput()
        pin.set_editor_property("input_name", name)
        pins.append(pin)
    node = g.node(
        unreal.MaterialExpressionCustom,
        code=code,
        output_type=out_type,
        inputs=pins,
    )
    for name, src in inputs.items():
        if isinstance(src, tuple):
            g.link(src[0], node, name, pin_a=src[1])
        else:
            g.link(src, node, name)
    return node


def night_stars_material():
    g = ue_lib.Graph("M_NightStars", MATS, in_place=True)
    vc = g.node(unreal.MaterialExpressionVertexColor)
    col = _custom(
        g,
        STAR_HLSL,
        {
            "UV": g.node(unreal.MaterialExpressionTextureCoordinate),
            "Col": g.mask(vc, "rgb"),
            "ColA": (vc, "A"),
            "Time": g.param("Time", 0.0),
            "Opacity": g.param("Opacity", 1.0),
        },
    )
    inverse = g.node(unreal.MaterialExpressionEyeAdaptationInverse)
    glow = g.mul(col, inverse)
    g.output(None, None, None, None, None, glow)
    g.material.set_editor_property("shading_model", unreal.MaterialShadingModel.MSM_UNLIT)
    return g.finish(
        blend_mode=unreal.BlendMode.BLEND_ADDITIVE,
        two_sided=True,
        use_translucency_vertex_fog=False,
    )


def night_aurora_material():
    g = ue_lib.Graph("M_NightAurora", MATS, in_place=True)
    vc = g.node(unreal.MaterialExpressionVertexColor)
    col = _custom(
        g,
        AURORA_HLSL,
        {
            "UV": g.node(unreal.MaterialExpressionTextureCoordinate),
            "Curtain": g.mask(vc, "r"),
            "Time": g.param("Time", 0.0),
            "Opacity": g.param("Opacity", 1.0),
        },
    )
    inverse = g.node(unreal.MaterialExpressionEyeAdaptationInverse)
    glow = g.mul(col, inverse)
    g.output(None, None, None, None, None, glow)
    g.material.set_editor_property("shading_model", unreal.MaterialShadingModel.MSM_UNLIT)
    return g.finish(
        blend_mode=unreal.BlendMode.BLEND_ADDITIVE,
        two_sided=True,
        use_translucency_vertex_fog=False,
    )


def ensure_night_materials(*, rebuild=False):
    """World builds may precede the standalone refresh on a clean Content tree."""
    assets = unreal.EditorAssetLibrary
    if not assets.does_asset_exist(f"{MATS}/MPC_Night"):
        mpc = unreal.AssetToolsHelpers.get_asset_tools().create_asset(
            "MPC_Night",
            MATS,
            unreal.MaterialParameterCollection,
            unreal.MaterialParameterCollectionFactoryNew(),
        )
        param = unreal.CollectionScalarParameter()
        param.set_editor_property("parameter_name", "Night")
        param.set_editor_property("default_value", 0.0)
        mpc.set_editor_property("scalar_parameters", [param])
        if not assets.save_loaded_asset(mpc, only_if_is_dirty=False):
            raise RuntimeError("Could not save MPC_Night")
    else:
        mpc = unreal.load_asset(f"{MATS}/MPC_Night")
    if not mpc or not any(
        str(p.get_editor_property("parameter_name")) == "Night"
        for p in mpc.get_editor_property("scalar_parameters")
    ):
        raise RuntimeError("MPC_Night is missing its Night scalar")
    if rebuild or not assets.does_asset_exist(f"{MATS}/M_NightStars"):
        night_stars_material()
    if rebuild or not assets.does_asset_exist(f"{MATS}/M_NightAurora"):
        night_aurora_material()
    return mpc


def main():
    import climb_world

    ensure_night_materials(rebuild=os.environ.get("OC_GLASS_ONLY") != "1")
    if os.environ.get("OC_SKY_ONLY") == "1":
        unreal.log("NIGHT_MATS sky only")
    elif unreal.EditorAssetLibrary.does_asset_exist(f"{WORLD_FEATURES}/M_FeatureWarmGlass"):
        climb_world._feature_shop_glass(WORLD_FEATURES)
        unreal.log("NIGHT_MATS updated M_FeatureWarmGlass")
    else:
        unreal.log_warning(f"NIGHT_MATS skipped M_FeatureWarmGlass (not in {WORLD_FEATURES})")
    unreal.log("NIGHT_MATS done")


if __name__ == "__main__":
    main()
