// Region-aware morning valley mist rules. Engine-free C++, so tests/valley_mist_test.cpp covers
// them without Unreal (in the style of RideSky.h).
//
// Sea-level morning mist sits at Z = 0 with falloff 0.6 (~17 m half-height), so it vanishes long
// before Vael's climb (30 m at the bridgehead to 515 m at the summit). On clear mornings in Vael and Frostholm,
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

// Shared mountain valley mist parameters (at full clear morning, weight = 1):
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

inline bool HasMountainValleys(std::string_view MapId)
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
	if (!HasMountainValleys(MapId))
	{
		return 0.f;
	}
	const float XM = static_cast<float>(WorldXCm * 0.01);
	const float YM = static_cast<float>(WorldYCm * 0.01);
	const float North = 1.f - MistSmoothStep(-100.f, 800.f, YM);
	const float East = 1.f - MistSmoothStep(-2900.f, -1400.f, XM);
	return North * East;
}

// Tour / Snow Loop coordinates in metres. Complete Vael's fade across High Pass,
// wrap around the fjord to the south, and ease out over the bridge to the Moor.
inline float FrostholmWeight(double WorldXCm, double WorldYCm, std::string_view MapId)
{
	if (!HasMountainValleys(MapId))
	{
		return 0.f;
	}
	const float X = static_cast<float>(WorldXCm * 0.01);
	const float Y = static_cast<float>(WorldYCm * 0.01);
	const float South = 1.f - MistSmoothStep(-4100.f, -2800.f, Y);
	const float West = 1.f - MistSmoothStep(1050.f, 2400.f, X);
	return South * West * (1.f - VaelMistWeight(WorldXCm, WorldYCm, MapId));
}

// Clear-morning fraction [0, 1] from FDaylight::Mist (0.06 at morning, thinning toward 0 at midday,
// 0 at midday/evening/weather>=2) and sky cloud cover [0, 1].
inline float MorningMistFraction(float DaylightMist, float Cloud)
{
	const float ByTime = std::clamp(DaylightMist / SeaMistDensity, 0.f, 1.f);
	const float ClearSky = 1.f - MistSmoothStep(0.15f, 0.50f, Cloud);
	return ByTime * ClearSky;
}

// Auto mist overlaps Midday and Evening. Fade exposure inside the same
// day-part cutoffs used by the ride, without shortening the sky or fog blends.
struct FRideDayBlend
{
	int DayPart;
	float MorningEnvelope;
	float T;
	int From; // Auto blend starts at 1 late morning, 2 midday or 3 evening.
};

inline FRideDayBlend RideDayBlend(bool Auto, int Preset, float Seconds)
{
	if (!Auto)
	{
		return {Preset, Preset == 1 ? 1.f : 0.f, 0.f, Preset};
	}
	const float Phase = std::fmod(std::max(0.f, Seconds) / (65.f * 60.f), 1.f);
	if (Phase < 0.30f)
	{
		static constexpr float EndMorning = 0.35f;
		const float T = MistSmoothStep(0.f, 0.30f, Phase);
		return {T < EndMorning ? 1 : 2, 1.f - MistSmoothStep(0.f, EndMorning, T), T, 1};
	}
	if (Phase < 0.84f)
	{
		const float T = MistSmoothStep(0.30f, 0.84f, Phase);
		return {T > 0.65f ? 3 : 2, 0.f, T, 2};
	}
	static constexpr float StartMorning = 0.45f;
	const float T = MistSmoothStep(0.84f, 1.f, Phase);
	return {T < StartMorning ? 3 : 1, MistSmoothStep(StartMorning, 1.f, T), T, 3};
}

// The mist continues into Frostholm; the exposure lift must finish on the
// Vael side of High Pass (-2892, -4020 m). D.Mist blends continuously in Auto.
inline float VaelMorningLift(double WorldXCm, double WorldYCm, std::string_view MapId,
                             float DaylightMist, float Cloud, float MorningEnvelope)
{
	const float X = static_cast<float>(WorldXCm * 0.01);
	const float Y = static_cast<float>(WorldYCm * 0.01);
	const float Pass = 1.f - MistSmoothStep(-3700.f, -2900.f, X);
	const float Fjord = MistSmoothStep(-4000.f, -3200.f, Y);
	return 0.45f * VaelMistWeight(WorldXCm, WorldYCm, MapId) * Pass * Fjord *
	       MorningMistFraction(DaylightMist, Cloud) * MorningEnvelope;
}

// Thin banks drift across the upper road, leaving lulls even for a stationary
// rider. Fade out again before the 410 m overlook. No rain, wetness or sky change.
inline float PassFlurry(float Frost, float Morning, float HeightM, float Seconds)
{
	const float Band = MistSmoothStep(145.f, 215.f, HeightM) * (1.f - MistSmoothStep(305.f, 390.f, HeightM));
	const float Wave = std::sin(Seconds * 0.21f) + 0.35f * std::sin(Seconds * 0.09f);
	return Frost * Morning * Band * MistSmoothStep(0.f, 1.2f, Wave);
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
// Outside both mountain regions (or bValleyMistEnabled is false), returns the exact existing sea-level mist.
// Across region boundaries, log-interpolates falloff and interpolates sea-level density before
// shifting to BaseM so no density spike can occur at intermediate heights.
inline FHeightFogLayer MistLayerFor(double WorldXCm, double WorldYCm, std::string_view MapId,
                                    float DaylightMist, float Cloud, bool bValleyMistEnabled = true,
                                    bool bFrostholmEnabled = true)
{
	const float SafeMist = std::max(0.f, DaylightMist);
	const float Vael = VaelMistWeight(WorldXCm, WorldYCm, MapId);
	const float Frost = bFrostholmEnabled ? FrostholmWeight(WorldXCm, WorldYCm, MapId) : 0.f;
	const float W = bValleyMistEnabled ? Vael + Frost : 0.f;
	if (W <= 0.f)
	{
		return {SafeMist, SeaMistFalloff, SeaMistBaseM * 100.f};
	}
	const float Morning = MorningMistFraction(SafeMist, Cloud);
	if (SafeMist <= 0.f)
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
