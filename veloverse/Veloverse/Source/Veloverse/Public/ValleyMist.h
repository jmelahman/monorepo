// Region-aware morning valley mist rules. Engine-free C++, so tests/valley_mist_test.cpp covers
// them without Unreal (in the style of RideSky.h).
//
// Sea-level morning mist sits at Z = 0 with falloff 0.6 (~17 m half-height), so it vanishes long
// before Vael's climb (30 m at the bridgehead to 515 m at the summit). On clear mornings in Vael,
// the second fog layer smoothly broadens its height falloff so luminous mist fills the lower valley
// (~0..250 m), riders climb out into clear air above ~300 m, and the summit stays clear while
// looking down on layered valley mist with ridges rising above. Coast, harbour, moor and mainland
// Greenwood keep their exact sea-level mist; midday, evening and overcast/rain have zero mist.
#pragma once

#include <algorithm>
#include <cmath>
#include <string_view>

namespace Veloverse
{

constexpr float SeaMistDensity = 0.06f;
constexpr float SeaMistFalloff = 0.6f;
constexpr float SeaMistBaseM = 0.f;

// Vael valley mist parameters (at full clear morning, weight = 1):
// Gentle falloff (~100 m half-height) avoids a sharp horizontal cutoff so the mist never reads as a
// flat white sheet from above, stays clear at the 515 m summit (< 0.003, well below primary W.Fog),
// keeps the road readable at the 30 m bridgehead (< 0.08) and inside the 100..200 m valley
// (0.025..0.05), and pools softly in the valley hollows when seen from above.
constexpr float VaelMistFalloff = 0.10f;
constexpr float VaelMistBaseM = 150.f;
constexpr float VaelMistDensityAtSea = 0.098f;

struct FHeightFogLayer
{
	float Density = 0.f;                // ExponentialHeightFog SecondFogData.FogDensity
	float HeightFalloff = SeaMistFalloff; // ExponentialHeightFog SecondFogData.FogHeightFalloff
	float BaseCm = 0.f;                 // world Z of the layer's base, cm
};

inline float MistSmoothStep(float Edge0, float Edge1, float X)
{
	if (Edge0 == Edge1)
	{
		return X >= Edge1 ? 1.f : 0.f;
	}
	const float T = std::clamp((X - Edge0) / (Edge1 - Edge0), 0.f, 1.f);
	return T * T * (3.f - 2.f * T);
}

inline bool HasVaelValley(std::string_view MapId)
{
	return MapId == "harbour_isle";
}

// Smooth [0, 1] weight for Vael's valley mist from world XY (cm) on the given map.
// Exact 0 across Harbor, Coast, Moor and mainland Greenwood (whose southernmost road is Y = +867 m),
// ramping smoothly across the West Bridge (Y = +800 m .. -100 m) to exact 1 over all of Vael
// (Y <= -177 m, X <= -2898 m), and ramping smoothly back to 0 east of the High Pass into Frostholm
// (X = -2900 m .. -1400 m).
inline float VaelMistWeight(double WorldXCm, double WorldYCm, std::string_view MapId)
{
	if (!HasVaelValley(MapId))
	{
		return 0.f;
	}
	const float XM = static_cast<float>(WorldXCm * 0.01);
	const float YM = static_cast<float>(WorldYCm * 0.01);
	const float North = 1.f - MistSmoothStep(-100.f, 800.f, YM);
	const float East = 1.f - MistSmoothStep(-2900.f, -1400.f, XM);
	return North * East;
}

// Clear-morning fraction [0, 1] from FDaylight::Mist (0.06 at morning, thinning toward 0 at midday,
// 0 at midday/evening/weather>=2) and sky cloud cover [0, 1].
inline float MorningMistFraction(float DaylightMist, float Cloud)
{
	const float ByTime = std::clamp(DaylightMist / SeaMistDensity, 0.f, 1.f);
	const float ClearSky = 1.f - MistSmoothStep(0.15f, 0.50f, Cloud);
	return ByTime * ClearSky;
}

// Local effective SecondFogData density at world height WorldZM (metres), matching Unreal's
// HeightFogCommon.ush formula: Density * exp2(-HeightFalloff * 0.1 * (Z_m - Base_m)).
inline float MistDensityAtHeightM(const FHeightFogLayer& Layer, float WorldZM)
{
	if (Layer.Density <= 0.f)
	{
		return 0.f;
	}
	const float BaseM = Layer.BaseCm * 0.01f;
	const float Exponent = std::clamp(-Layer.HeightFalloff * 0.1f * (WorldZM - BaseM), -125.f, 126.f);
	return Layer.Density * std::exp2(Exponent);
}

// Second fog layer for the rider's current world position, map, daylight mist density and cloud.
// When VaelWeight == 0 (or bValleyMistEnabled is false), returns the exact existing sea-level mist.
// Across region boundaries, log-interpolates falloff and interpolates sea-level density before
// shifting to BaseM so no density spike can occur at intermediate heights.
inline FHeightFogLayer MistLayerFor(double WorldXCm, double WorldYCm, std::string_view MapId,
                                    float DaylightMist, float Cloud, bool bValleyMistEnabled = true)
{
	const float SafeMist = std::max(0.f, DaylightMist);
	const float W = bValleyMistEnabled ? VaelMistWeight(WorldXCm, WorldYCm, MapId) : 0.f;
	if (W <= 0.f)
	{
		return {SafeMist, SeaMistFalloff, SeaMistBaseM * 100.f};
	}
	const float Morning = MorningMistFraction(SafeMist, Cloud);
	if (Morning <= 0.f)
	{
		return {0.f, SeaMistFalloff, SeaMistBaseM * 100.f};
	}
	const float LogFalloff =
	    std::log(SeaMistFalloff) + (std::log(VaelMistFalloff) - std::log(SeaMistFalloff)) * W;
	const float Falloff = std::exp(LogFalloff);
	const float BaseM = SeaMistBaseM + (VaelMistBaseM - SeaMistBaseM) * W;
	const float SeaEquivDensity = SafeMist + (VaelMistDensityAtSea * Morning - SafeMist) * W;
	const float DensityAtBase = SeaEquivDensity * std::exp2(-Falloff * 0.1f * BaseM);
	return {DensityAtBase, Falloff, BaseM * 100.f};
}

} // namespace Veloverse
