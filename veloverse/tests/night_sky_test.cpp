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
	Near(CloudCoverFor(TimeOfDayNight, 0, 180.f, 24.f), 0.f, 1e-4f, "auto-weather night is clear");
	Near(CloudCoverFor(TimeOfDayNight, 1, 180.f, 24.f), 0.f, 1e-4f, "clear night cloud 0");
	Near(CloudCoverFor(TimeOfDayNight, 2, 42.f, 24.f), 0.80f, 1e-4f, "overcast night cloud 0.80");
	Near(CloudCoverFor(TimeOfDayNight, 3, 30.f, 24.f), 1.0f, 1e-4f, "rain night cloud 1.0");

	// Night lighting balance & weather progression.
	const FNightLight ClearNight = NightLightFor(1, 0.f);
	const FNightLight AuroraNight = NightLightFor(1, 1.f);
	const FNightLight OvercastNight = NightLightFor(2, 1.f);
	const FNightLight RainNight = NightLightFor(3, 1.f);
	Check(ClearNight.MoonLux > 0.f && ClearNight.MoonLux < 500.f, "moonlight dimmer than sun");
	Check(ClearNight.SkyIntensity < 0.1f, "night sky dim");
	Check(ClearNight.ExposureBiasOffset < -1.0f, "clear night bias dark enough to feel like night");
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
	Near(AuroraRegionWeight(20000.0, 260000.0, "harbour_isle"), 0.f, 1e-4f, "harbour has no aurora");
	Near(AuroraRegionWeight(-560000.0, 140000.0, "harbour_isle"), 0.f, 1e-4f, "greenwood has no aurora");
	Near(AuroraRegionWeight(580000.0, 100000.0, "harbour_isle"), 0.f, 1e-4f, "moor has no aurora");
	Near(AuroraRegionWeight(-440000.0, -560000.0, "harbour_isle"), 0.f, 1e-4f, "vael has no aurora");
	Near(AuroraRegionWeight(420000.0, -550000.0, "harbour_isle"), 1.f, 1e-4f, "frostholm full aurora");
	Near(AuroraRegionWeight(420000.0, -550000.0, "central_park"), 0.f, 1e-4f,
	     "other maps have no aurora");

	const float MidEastBridge = AuroraRegionWeight(420000.0, -310000.0, "harbour_isle");
	Check(MidEastBridge > 0.1f && MidEastBridge < 0.9f, "smooth fade entering Frostholm from south");
	const float MidHighPass = AuroraRegionWeight(-40000.0, -550000.0, "harbour_isle");
	Check(MidHighPass > 0.1f && MidHighPass < 0.9f, "smooth fade crossing high pass from Vael");

	// Monotonicity along the High Pass from Vael into Frostholm.
	float Prev = 0.f;
	for (int X = -1400; X <= 600; X += 100)
	{
		const float W = AuroraRegionWeight(X * 100.0, -550000.0, "harbour_isle");
		Check(W >= Prev - 1e-6f, "aurora fade monotonic east across High Pass");
		Prev = W;
	}

	// Time & cloud gating.
	Near(AuroraVisibility(420000.0, -550000.0, "harbour_isle", TimeOfDayMidday, 0.f), 0.f, 1e-4f,
	     "no aurora at midday");
	Near(AuroraVisibility(420000.0, -550000.0, "harbour_isle", TimeOfDayEvening, 0.f), 0.f, 1e-4f,
	     "no aurora at evening");
	Near(AuroraVisibility(420000.0, -550000.0, "harbour_isle", TimeOfDayNight, 0.f), 1.f, 1e-4f,
	     "full aurora on clear Frostholm night");
	Near(AuroraVisibility(420000.0, -550000.0, "harbour_isle", TimeOfDayNight, 0.80f), 0.f, 1e-4f,
	     "aurora hidden under overcast");
	Near(AuroraVisibility(420000.0, -550000.0, "harbour_isle", TimeOfDayNight, 1.0f), 0.f, 1e-4f,
	     "aurora hidden under rain");
	const float PartialCloud = AuroraVisibility(420000.0, -550000.0, "harbour_isle", TimeOfDayNight, 0.35f);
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
