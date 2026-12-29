// Night mode lighting, cloud-cover rules, Frostholm northern lights visibility and procedural
// star-sky / aurora curtain geometry. Engine-free C++20 so tests/night_sky_test.cpp verifies it
// without Unreal (in the style of RideSky.h and ValleyMist.h).
#pragma once

#include <algorithm>
#include <array>
#include <cmath>
#include <cstdint>
#include <string_view>
#include <vector>

namespace Veloverse
{

inline constexpr int TimeOfDayAuto = 0;
inline constexpr int TimeOfDayMorning = 1;
inline constexpr int TimeOfDayMidday = 2;
inline constexpr int TimeOfDayEvening = 3;
inline constexpr int TimeOfDayNight = 4;
inline constexpr int TimeOfDayCount = 5;

inline constexpr float NightPi = 3.14159265358979323846f;

inline bool IsNight(int TimeOfDay)
{
	return TimeOfDay == TimeOfDayNight;
}

inline float NightSmoothStep(float Edge0, float Edge1, float X)
{
	if (Edge0 == Edge1)
	{
		return X >= Edge1 ? 1.f : 0.f;
	}
	const float T = std::clamp((X - Edge0) / (Edge1 - Edge0), 0.f, 1.f);
	return T * T * (3.f - 2.f * T);
}

// Effective cloud cover [0, 1].
// Morning/Midday/Evening/Auto use the exact existing lux-ratio formula; Night resolves directly
// from Weather because moonlight (~180 lux) would otherwise read as 99.7% cloud cover against
// daytime ClearLux (58,000-70,000 lux), crushing Rayleigh sky, opening auto-exposure, and hiding
// stars and northern lights on clear nights.
inline float CloudCoverFor(int TimeOfDay, int Weather, float Lux, float Elevation)
{
	if (IsNight(TimeOfDay))
	{
		if (Weather == 2)
		{
			return 0.80f;
		}
		if (Weather >= 3)
		{
			return 1.0f;
		}
		return 0.f;
	}
	const float ClearLux = Elevation <= 18.f ? 70000.f : 58000.f;
	return std::clamp(1.f - Lux / ClearLux, 0.f, 1.f);
}

struct FNightLight
{
	float MoonElevationDeg = 24.f;
	float AzimuthTurnDeg = 145.f;
	float MoonLux = 180.f;
	float SkyIntensity = 0.030f;
	// SkyIntensity meters the scene. The captured night sky is itself very dim;
	// amplify its diffuse contribution independently to keep shaded bends readable.
	float SkyFill = 130.f;
	float FogDensity = 0.009f;
	float Rain = 0.f;
	float Wet = 0.f;
	float Cloud = 0.f;
	float TemperatureK = 7800.f;
	float Shafts = 0.8f;
	float Haze = 0.9f;
	std::array<float, 3> SkyTint = {0.28f, 0.42f, 0.78f};
	std::array<float, 3> SkyLuminance = {0.06f, 0.09f, 0.20f};
	std::array<std::uint8_t, 3> FogTint = {42, 62, 108};
	// Offset relative to CameraLook's plain AutoExposureBias (-0.35 EV), plus Min/Max bounds
	// around the raw scene EV so auto-exposure stays genuinely dark without crushing road edges.
	float ExposureBiasOffset = 0.85f;
	float ExposureMinBelowEv = 0.6f;
	float ExposureMaxAboveEv = 1.8f;
};

// Moonlight, sky, fog, cloud, and exposure settings for Night mode across Clear / Overcast / Rain.
// AuroraStrength [0, 1] adds a faint cool-emerald sky bounce so Frostholm snow catches northern
// lights without washing out the night mood.
inline FNightLight NightLightFor(int Weather, float AuroraStrength = 0.f)
{
	const float A = std::clamp(AuroraStrength, 0.f, 1.f);
	FNightLight L;
	if (Weather == 2)
	{
		// Overcast night: softer moonlight, slightly lifted sky & bias so bends stay readable.
		L.MoonLux = 42.f;
		L.SkyIntensity = 0.060f;
		L.FogDensity = 0.022f;
		L.Cloud = 0.80f;
		L.TemperatureK = 7200.f;
		L.Shafts = 0.25f;
		L.Haze = 1.6f;
		L.SkyTint = {0.36f, 0.44f, 0.60f};
		L.SkyLuminance = {0.08f, 0.10f, 0.15f};
		L.FogTint = {38, 48, 72};
		L.ExposureBiasOffset = 1.65f;
		L.SkyFill = 65.f;
		L.ExposureMinBelowEv = 0.9f;
		L.ExposureMaxAboveEv = 1.8f;
	}
	else if (Weather >= 3)
	{
		// Rain night: wet asphalt mirrors lamps/headlight; slightly brighter floor for safety.
		L.MoonLux = 30.f;
		L.SkyIntensity = 0.072f;
		L.FogDensity = 0.030f;
		L.Rain = 1.f;
		L.Wet = 1.f;
		L.Cloud = 1.0f;
		L.TemperatureK = 7000.f;
		L.Shafts = 0.20f;
		L.Haze = 2.0f;
		L.SkyTint = {0.34f, 0.42f, 0.56f};
		L.SkyLuminance = {0.07f, 0.09f, 0.14f};
		L.FogTint = {36, 46, 68};
		L.ExposureBiasOffset = 1.85f;
		L.SkyFill = 55.f;
		L.ExposureMinBelowEv = 1.1f;
		L.ExposureMaxAboveEv = 1.9f;
	}
	else if (A > 0.f)
	{
		// Faint aurora glow on snowpack on clear Frostholm nights.
		L.SkyIntensity += 0.010f * A;
		L.SkyTint[0] = std::lerp(L.SkyTint[0], 0.22f, 0.35f * A);
		L.SkyTint[1] = std::lerp(L.SkyTint[1], 0.62f, 0.35f * A);
		L.SkyTint[2] = std::lerp(L.SkyTint[2], 0.66f, 0.35f * A);
		L.SkyLuminance[1] += 0.025f * A;
	}
	return L;
}

// Balanced night headlight intensity (candelas) so the road beam reads crisply against 180 lux
// moonlight / 1,480 lux street lamps without burning pacer riders white ahead of the bike.
inline float NightHeadlightCandelas(int Weather)
{
	if (Weather >= 3)
	{
		return 22000.f;
	}
	if (Weather == 2)
	{
		return 20000.f;
	}
	return 18000.f;
}

// Use the same stretches as snowfall. A world-space rectangle includes the northern Moor
// and misses the western fjord. Fade on the Frostholm side of each actual region change,
// including across the start line, without dipping on an all-snow loop.
template <class Stretches, class IsSnow>
float AuroraRegionWeight(const Stretches& Rows, double DistanceM, double LengthM,
                         std::string_view MapId, IsSnow Snow)
{
	if (MapId != "harbour_isle" || LengthM <= 0.)
	{
		return 0.f;
	}
	double EdgeM = 500.;
	bool PreviousSnow = false;
	for (const auto& Row : Rows)
	{
		PreviousSnow = Snow(Row);
	}
	bool HereSnow = PreviousSnow;
	for (const auto& Row : Rows)
	{
		const bool ThisSnow = Snow(Row);
		if (Row.Metres <= DistanceM)
		{
			HereSnow = ThisSnow;
		}
		if (ThisSnow != PreviousSnow)
		{
			const double Delta = std::abs(DistanceM - Row.Metres);
			EdgeM = std::min(EdgeM, std::min(Delta, LengthM - Delta));
		}
		PreviousSnow = ThisSnow;
	}
	return !HereSnow ? 0.f : NightSmoothStep(0.f, 500.f, static_cast<float>(EdgeM));
}

// Smooth [0, 1] clear-sky visibility multiplier from cloud cover [0, 1].
inline float ClearNightSkyFactor(int TimeOfDay, float CloudCover)
{
	if (!IsNight(TimeOfDay))
	{
		return 0.f;
	}
	return 1.f - NightSmoothStep(0.15f, 0.55f, CloudCover);
}

// Deterministic PRNG (splitmix-style) for reproducible star placement across runs and tests.
struct FNightRng
{
	std::uint64_t State = 0xA9E1C7D35B48F211ULL;

	explicit FNightRng(std::uint64_t Seed = 0xA9E1C7D35B48F211ULL) : State(Seed) {}

	std::uint64_t NextU64()
	{
		State += 0x9E3779B97F4A7C15ULL;
		std::uint64_t Z = State;
		Z = (Z ^ (Z >> 30U)) * 0xBF58476D1CE4E5B9ULL;
		Z = (Z ^ (Z >> 27U)) * 0x94D049BB133111EBULL;
		return Z ^ (Z >> 31U);
	}

	float NextFloat()
	{
		return static_cast<float>(NextU64() >> 40U) * (1.f / 16777216.f);
	}
};

struct FStarSpec
{
	std::array<float, 3> Dir = {0.f, 0.f, 1.f};   // unit vector (UE-like Z-up)
	float AngularRadiusRad = 0.002f;              // quad half-size angle on sky dome
	std::array<float, 3> Color = {1.f, 1.f, 1.f}; // linear RGB brightness * blackbody tint
	float TwinklePhase = 0.f;                     // packed into vertex alpha for shader twinkle
};

// Generates a realistic night star sky above the horizon (Z > MinElev), combining uniform random
// field stars with a tilted Milky Way galactic band for natural density variation.
inline std::vector<FStarSpec> GenerateStarSky(int Count = 1600, std::uint64_t Seed = 20261228ULL)
{
	std::vector<FStarSpec> Out;
	const int Total = std::max(0, Count);
	Out.reserve(static_cast<std::size_t>(Total));
	FNightRng Rng(Seed);

	// Tilted Milky Way plane normal (~52 deg inclined, running roughly NW-to-SE overhead).
	constexpr float BandNx = 0.58f;
	constexpr float BandNy = 0.49f;
	constexpr float BandNz = 0.65f;
	const float BandLen = std::sqrt(BandNx * BandNx + BandNy * BandNy + BandNz * BandNz);
	const float Bx = BandNx / BandLen;
	const float By = BandNy / BandLen;
	const float Bz = BandNz / BandLen;

	// Build orthonormal basis (U, V) spanning the galactic band plane.
	const float UxRaw = -By;
	const float UyRaw = Bx;
	const float ULen = std::sqrt(UxRaw * UxRaw + UyRaw * UyRaw);
	const float Ux = UxRaw / ULen;
	const float Uy = UyRaw / ULen;
	const float Vx = By * 0.f - Bz * Uy;
	const float Vy = Bz * Ux - Bx * 0.f;
	const float Vz = Bx * Uy - By * Ux;

	const int MilkyCount = Total * 38 / 100;
	for (int I = 0; I < Total; ++I)
	{
		const bool bMilky = I < MilkyCount;
		float Dx = 0.f, Dy = 0.f, Dz = 0.f;
		if (bMilky)
		{
			const float Angle = Rng.NextFloat() * 2.f * NightPi;
			// Sum of 3 uniforms approximates Gaussian spread across the galactic band.
			const float Spread = (Rng.NextFloat() + Rng.NextFloat() + Rng.NextFloat() - 1.5f) * 0.16f;
			const float Ca = std::cos(Angle);
			const float Sa = std::sin(Angle);
			Dx = Ux * Ca + Vx * Sa + Bx * Spread;
			Dy = Uy * Ca + Vy * Sa + By * Spread;
			Dz = Vz * Sa + Bz * Spread;
			if (Dz < 0.04f)
			{
				Dz = -Dz;
				Dx = -Dx;
				Dy = -Dy;
			}
			const float InvLen = 1.f / std::max(1e-6f, std::sqrt(Dx * Dx + Dy * Dy + Dz * Dz));
			Dx *= InvLen;
			Dy *= InvLen;
			Dz *= InvLen;
		}
		else
		{
			// Uniform upper hemisphere with soft bias away from extreme zenith clumping.
			const float Z = 0.05f + 0.95f * Rng.NextFloat();
			const float R = std::sqrt(std::max(0.f, 1.f - Z * Z));
			const float Phi = Rng.NextFloat() * 2.f * NightPi;
			Dx = R * std::cos(Phi);
			Dy = R * std::sin(Phi);
			Dz = Z;
		}

		// Fade dim stars close to horizon to mimic atmospheric extinction.
		const float HorizonFade = NightSmoothStep(0.05f, 0.22f, Dz);
		if (HorizonFade <= 0.01f)
		{
			continue;
		}

		// Apparent magnitude distribution: many faint stars, a few crisp bright anchors.
		const float U = Rng.NextFloat();
		float Lum = 0.22f + 1.35f * std::pow(U, 4.2f);
		float Radius = 0.0014f + 0.0022f * std::pow(U, 3.0f);
		if (bMilky)
		{
			Lum *= 0.72f;
			Radius *= 0.88f;
		}
		if (!bMilky && U > 0.965f)
		{
			// Handful of bright hero stars (like Polaris/Vega/Sirius equivalents).
			Lum *= 1.55f;
			Radius = std::min(0.0046f, Radius * 1.25f);
		}
		Lum *= HorizonFade;

		// Subtle blackbody temperature variety: blue-white, neutral white, warm gold/amber.
		const float Temp = Rng.NextFloat();
		float Cr = 1.f, Cg = 1.f, Cb = 1.f;
		if (Temp < 0.28f)
		{
			// Blue-white O/B/A star
			Cr = 0.76f;
			Cg = 0.88f;
			Cb = 1.00f;
		}
		else if (Temp < 0.72f)
		{
			// Crisp white F/G star
			Cr = 0.96f;
			Cg = 0.97f;
			Cb = 1.00f;
		}
		else if (Temp < 0.92f)
		{
			// Soft yellow G/K star
			Cr = 1.00f;
			Cg = 0.91f;
			Cb = 0.76f;
		}
		else
		{
			// Warm amber K/M star
			Cr = 1.00f;
			Cg = 0.78f;
			Cb = 0.58f;
		}

		FStarSpec S;
		S.Dir = {Dx, Dy, Dz};
		S.AngularRadiusRad = Radius;
		S.Color = {Cr * Lum, Cg * Lum, Cb * Lum};
		S.TwinklePhase = Rng.NextFloat();
		Out.push_back(S);
	}
	return Out;
}

// One sweeping S-curved northern lights curtain behind Frostholm's northern horizon.
// Coordinates are camera-relative metres (UE Z-up, -Y is world North in harbour_isle).
struct FAuroraRibbonVert
{
	std::array<float, 3> PosM = {0.f, 0.f, 0.f};
	float U = 0.f;      // 0..1 along ribbon length
	float V = 0.f;      // 0..1 bottom edge to upper rays
	float Curtain = 0.f; // normalized curtain index [0, 1] for phase offset in shader
};

struct FAuroraRibbonSpec
{
	float DistanceM = 9500.f;    // far behind Frostholm's peaks (~1-3 km)
	float BaseHeightM = 1300.f;  // elevation angle ~8 deg at 9.5 km
	float HeightM = 4600.f;      // reaches ~32 deg overhead
	float HalfSpanDeg = 68.f;    // broad arc spanning the northern sky
	float CenterAzDeg = -90.f;   // world North (-Y in harbour_isle)
	float WaveAmpM = 1150.f;     // deep organic folds so it never reads as a flat strip
	float WaveFreq = 2.6f;       // primary S-curve frequency
	float WavePhase = 0.f;
	float TiltOutM = 520.f;      // subtle magnetic-field-line lean at the top edge
	float CurtainId = 0.f;
	int Segments = 96;
};

inline std::array<FAuroraRibbonSpec, 4> DefaultAuroraCurtains()
{
	return {{
	    {9000.f, 1150.f, 4400.f, 68.f, -90.f, 1200.f, 2.5f, 0.2f, 550.f, 0.00f, 96},
	    {11000.f, 1700.f, 5400.f, 76.f, -84.f, 1550.f, 3.2f, 1.7f, 720.f, 0.33f, 96},
	    {13200.f, 2250.f, 6100.f, 82.f, -96.f, 1800.f, 2.1f, 3.1f, 900.f, 0.67f, 96},
	    {15000.f, 1900.f, 5200.f, 60.f, -72.f, 1050.f, 3.8f, 4.6f, 640.f, 1.00f, 80},
	}};
}

inline void AppendAuroraRibbon(const FAuroraRibbonSpec& Spec, std::vector<FAuroraRibbonVert>& OutVerts,
                               std::vector<std::uint32_t>& OutTris)
{
	const int Segs = std::max(4, Spec.Segments);
	const std::uint32_t BaseIdx = static_cast<std::uint32_t>(OutVerts.size());
	constexpr float DegToRad = NightPi / 180.f;
	for (int I = 0; I <= Segs; ++I)
	{
		const float U = static_cast<float>(I) / static_cast<float>(Segs);
		const float AzDeg = Spec.CenterAzDeg + (U * 2.f - 1.f) * Spec.HalfSpanDeg;
		const float AzRad = AzDeg * DegToRad;
		// Layered harmonic curve creates realistic sweeping S-bends and tight folds.
		const float Fold = std::sin(U * Spec.WaveFreq * 2.f * NightPi + Spec.WavePhase)
		                   + 0.42f * std::sin(U * Spec.WaveFreq * 4.7f * NightPi - Spec.WavePhase * 1.3f)
		                   + 0.18f * std::cos(U * Spec.WaveFreq * 8.3f * NightPi + Spec.WavePhase * 0.7f);
		const float R = Spec.DistanceM + Spec.WaveAmpM * 0.65f * Fold;
		const float BaseZ = Spec.BaseHeightM + 260.f * std::sin(U * 3.1f * NightPi + Spec.WavePhase * 0.9f);
		// Slight arch tapering toward both horizon ends.
		const float EndTaper = 0.58f + 0.42f * std::sin(U * NightPi);
		const float TopZ = BaseZ + Spec.HeightM * EndTaper;

		const float Ca = std::cos(AzRad);
		const float Sa = std::sin(AzRad);
		const float RTop = R + Spec.TiltOutM;

		OutVerts.push_back({{R * Ca, R * Sa, BaseZ}, U, 0.f, Spec.CurtainId});
		OutVerts.push_back({{RTop * Ca, RTop * Sa, TopZ}, U, 1.f, Spec.CurtainId});
	}
	for (int I = 0; I < Segs; ++I)
	{
		const std::uint32_t B0 = BaseIdx + static_cast<std::uint32_t>(I * 2);
		const std::uint32_t T0 = B0 + 1U;
		const std::uint32_t B1 = B0 + 2U;
		const std::uint32_t T1 = B0 + 3U;
		OutTris.push_back(B0);
		OutTris.push_back(B1);
		OutTris.push_back(T0);
		OutTris.push_back(T0);
		OutTris.push_back(B1);
		OutTris.push_back(T1);
	}
}

} // namespace Veloverse
