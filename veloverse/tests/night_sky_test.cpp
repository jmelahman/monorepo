#include "NightSky.h"

#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <vector>

static void Check(bool Ok, const char* What)
{
	if (!Ok)
	{
		std::printf("FAIL: %s\n", What);
		std::exit(1);
	}
}

static void Near(float A, float B, float Eps, const char* What)
{
	if (std::fabs(A - B) > Eps)
	{
		std::printf("FAIL: %s (got %.4f, expected %.4f)\n", What, A, B);
		std::exit(1);
	}
}

int main()
{
	using namespace Veloverse;

	// Time of day identifiers.
	Check(TimeOfDayCount == 5, "five time-of-day choices (Auto/Morning/Midday/Evening/Night)");
	Check(!IsNight(TimeOfDayAuto), "auto is not night");
	Check(!IsNight(TimeOfDayMorning), "morning is not night");
	Check(!IsNight(TimeOfDayMidday), "midday is not night");
	Check(!IsNight(TimeOfDayEvening), "evening is not night");
	Check(IsNight(TimeOfDayNight), "night is night");

	// Cloud cover: daytime uses exact existing formula; night never trips the 0.997 lux trap.
	Near(CloudCoverFor(TimeOfDayMidday, 1, 58000.f, 40.f), 0.f, 1e-4f, "clear midday cloud 0");
	Near(CloudCoverFor(TimeOfDayMorning, 1, 35000.f, 10.f), 0.5f, 1e-4f, "morning lux ratio");
	Near(CloudCoverFor(TimeOfDayEvening, 3, 900.f, 6.5f), 1.f - 900.f / 70000.f, 1e-4f,
	     "evening rain ratio unchanged");
	Near(CloudCoverFor(TimeOfDayNight, 0, 85.f, 24.f), 0.f, 1e-4f, "auto-weather night is clear");
	Near(CloudCoverFor(TimeOfDayNight, 1, 85.f, 24.f), 0.f, 1e-4f, "clear night cloud 0");
	Near(CloudCoverFor(TimeOfDayNight, 2, 42.f, 24.f), 0.80f, 1e-4f, "overcast night cloud 0.80");
	Near(CloudCoverFor(TimeOfDayNight, 3, 30.f, 24.f), 1.0f, 1e-4f, "rain night cloud 1.0");

	// Night lighting balance & weather progression.
	const FNightLight ClearNight = NightLightFor(1, 0.f);
	const FNightLight AuroraNight = NightLightFor(1, 1.f);
	const FNightLight OvercastNight = NightLightFor(2, 1.f);
	const FNightLight RainNight = NightLightFor(3, 1.f);
	Check(ClearNight.MoonLux > OvercastNight.MoonLux && ClearNight.MoonLux <= 120.f,
	      "clear moonlight brighter than overcast and suitably dim");
	Check(OvercastNight.MoonLux > RainNight.MoonLux && RainNight.MoonLux > 0.f,
	      "moonlight dims across overcast and rain");
	Check(ClearNight.SkyIntensity < 0.1f, "night sky dim");
	for (const auto& L : {ClearNight, RainNight, OvercastNight})
	{
		const float Fill = L.SkyIntensity * L.SkyFill;
		Check(Fill >= 3.f && Fill <= 5.f, "balanced shaded road fill");
	}
	Check(ClearNight.ExposureBiasOffset < 1.f, "clear night lift below one stop");
	Check(AuroraNight.SkyIntensity > ClearNight.SkyIntensity, "aurora lifts snow sky fill slightly");
	Check(AuroraNight.SkyTint[1] > ClearNight.SkyTint[1], "aurora tints snow bounce faintly green");
	Check(OvercastNight.Cloud > 0.7f && OvercastNight.Rain == 0.f, "overcast night dry & cloudy");
	Check(RainNight.Rain == 1.f && RainNight.Wet == 1.f, "rain night wet & raining");
	Check(RainNight.ExposureBiasOffset > ClearNight.ExposureBiasOffset,
	      "rain night slightly lifted for readability");
	Check(OvercastNight.SkyIntensity == NightLightFor(2, 0.f).SkyIntensity,
	      "aurora bounce ignored under overcast");

	// Headlight stays sane at night (bright enough to read the road, well below dusk's 324k cd).
	const float ClearHl = NightHeadlightCandelas(1);
	const float RainHl = NightHeadlightCandelas(3);
	Check(ClearHl >= 5000.f && ClearHl <= 25000.f, "clear night headlight in balanced range");
	Check(RainHl > ClearHl && RainHl <= 30000.f, "rain night headlight brighter but capped");

	// Frostholm northern lights regional fade (exact 0 elsewhere, smooth ramp, exact 1 in Frostholm).
	struct Stretch { double Metres; bool Snow; };
	const std::vector<Stretch> Tour = {{0, false}, {40550, true}, {53950, false}};
	const auto Snow = [](Stretch Row) { return Row.Snow; };
	const auto Weight = [&](double M) { return AuroraRegionWeight(Tour, M, 74000, "harbour_isle", Snow); };
	Near(Weight(40500), 0.f, 1e-4f, "Vael");
	Near(Weight(40800), 0.5f, 1e-4f, "entry fade");
	Near(Weight(42400), 1.f, 1e-4f, "western fjord");
	Near(Weight(53700), 0.5f, 1e-4f, "exit fade");
	Near(Weight(55500), 0.f, 1e-4f, "northern Moor");
	Near(AuroraRegionWeight(Tour, 42400, 74000, "central_park", Snow), 0.f, 1e-4f, "other map");
	const std::vector<Stretch> Loop = {{0, true}, {2000, false}, {5000, true}};
	Near(AuroraRegionWeight(Loop, 0, 6000, "harbour_isle", Snow), 1.f, 1e-4f, "snow across start");
	Near(ClearNightSkyFactor(TimeOfDayNight, 0.f), 1.f, 1e-4f, "clear");
	for (int Day = 0; Day < TimeOfDayNight; ++Day)
	{
		Near(ClearNightSkyFactor(Day, 0.f), 0.f, 1e-4f, "day");
	}
	for (int Weather : {2, 3})
	{
		Near(ClearNightSkyFactor(TimeOfDayNight, NightLightFor(Weather).Cloud), 0.f, 1e-4f, "cloud");
	}

	const float PartialCloud = ClearNightSkyFactor(TimeOfDayNight, 0.35f);
	Check(PartialCloud > 0.1f && PartialCloud < 0.9f, "aurora dims smoothly under partial cloud");

	// Star dome generator: deterministic, normalized, horizon-culled, varied brightness.
	const std::vector<FStarSpec> StarsA = GenerateStarSky(1200, 42);
	const std::vector<FStarSpec> StarsB = GenerateStarSky(1200, 42);
	Check(StarsA.size() > 800 && StarsA.size() <= 1200, "reasonable star count generated");
	Check(StarsA.size() == StarsB.size(), "star generation deterministic");
	float MinLum = 1e9f, MaxLum = 0.f;
	for (const FStarSpec& S : StarsA)
	{
		const float Len = std::sqrt(S.Dir[0] * S.Dir[0] + S.Dir[1] * S.Dir[1] + S.Dir[2] * S.Dir[2]);
		Near(Len, 1.f, 1e-3f, "star direction unit length");
		Check(S.Dir[2] >= 0.04f, "star above horizon");
		const float Lum = 0.2126f * S.Color[0] + 0.7152f * S.Color[1] + 0.0722f * S.Color[2];
		MinLum = std::min(MinLum, Lum);
		MaxLum = std::max(MaxLum, Lum);
	}
	Check(MaxLum > MinLum * 5.f, "stars span realistic brightness magnitudes");

	// Aurora curtain geometry: curved multi-ribbon mesh behind Frostholm's mountains.
	const auto Curtains = DefaultAuroraCurtains();
	std::vector<FAuroraRibbonVert> Verts;
	std::vector<std::uint32_t> Tris;
	for (const FAuroraRibbonSpec& Spec : Curtains)
	{
		Check(Spec.DistanceM >= 8000.f, "aurora curtains sit far behind Frostholm peaks");
		AppendAuroraRibbon(Spec, Verts, Tris);
	}
	Check(!Verts.empty() && !Tris.empty() && Tris.size() % 3 == 0, "aurora mesh indexed triangles");
	float MinDistM = 1e9f, MaxZ = -1e9f, MinZ = 1e9f;
	for (const FAuroraRibbonVert& V : Verts)
	{
		const float D = std::hypot(V.PosM[0], V.PosM[1]);
		MinDistM = std::min(MinDistM, D);
		MinZ = std::min(MinZ, V.PosM[2]);
		MaxZ = std::max(MaxZ, V.PosM[2]);
		Check(V.PosM[1] < 0.f || std::fabs(V.PosM[0]) > 4000.f, "aurora sits over northern sky");
		Check(V.U >= 0.f && V.U <= 1.f && V.V >= 0.f && V.V <= 1.f, "aurora UVs in [0,1]");
	}
	Check(MinDistM >= 5500.f, "even nearest wave fold stays behind mountain ridges");
	Check(MinZ >= 800.f && MaxZ >= 5500.f, "aurora spans realistic sky altitude");

	std::printf("night_sky: ok (%zu stars, %zu aurora verts, %zu aurora tris)\n", StarsA.size(), Verts.size(),
	            Tris.size() / 3);
}
