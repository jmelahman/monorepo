#include "NightSky.h"
#include "ValleyMist.h"

#include <cmath>
#include <cstdio>
#include <cstdlib>

static void Check(bool Ok, const char* What)
{
	if (!Ok)
	{
		std::printf("FAIL: %s\n", What);
		std::exit(1);
	}
}

static bool Near(float A, float B, float Eps = 1e-4f)
{
	return std::fabs(A - B) <= Eps;
}

int main()
{
	using namespace Veloverse;

	// 1. Coast, Harbor, Moor, mainland Greenwood, and other maps keep exact sea-level mist.
	const double UnchangedSpots[][2] = {
	    {218400.0, 288200.0},   // Harbor Quay
	    {1200.0, 825400.0},     // Big Sur Cliff Overlook (The Coast)
	    {423500.0, -159000.0},  // Moor Crossroads (The Moor)
	    {-549500.0, 86700.0},   // Southernmost mainland Greenwood (greenwood_fig8)
	    {-269800.0, 369000.0},  // Greenwood Crossroads
	    {312000.0, -344300.0},  // Moor shore
	};
	for (const auto& Spot : UnchangedSpots)
	{
		const FHeightFogLayer L = MistLayerFor(Spot[0], Spot[1], "harbour_isle", SeaMistDensity, 0.f);
		Check(Near(L.Density, SeaMistDensity), "outside mountains keeps exact sea mist density");
		Check(Near(L.HeightFalloff, SeaMistFalloff), "outside mountains keeps exact sea mist falloff");
		Check(Near(L.BaseCm, 0.f), "outside mountains keeps sea-level base");
	}
	{
		const FHeightFogLayer OtherMap = MistLayerFor(-500000.0, -100000.0, "central_park", SeaMistDensity, 0.f);
		Check(Near(OtherMap.Density, SeaMistDensity) && Near(OtherMap.HeightFalloff, SeaMistFalloff),
		      "other maps never activate Vael mist");
	}

	// 2. Zero outside morning (midday, evening, overcast/rain).
	const double VaelClimbX = -471700.0;
	const double VaelClimbY = -113200.0;
	Check(MistLayerFor(VaelClimbX, VaelClimbY, "harbour_isle", 0.f, 0.f).Density == 0.f,
	      "midday/evening has zero mist in Vael");
	Check(MistLayerFor(VaelClimbX, VaelClimbY, "harbour_isle", SeaMistDensity, 0.6f).Density == 0.f,
	      "overcast/rain morning has zero valley mist in Vael");

	// 3. Thins monotonically towards midday.
	float Prev = 1e9f;
	for (int Step = 10; Step >= 0; --Step)
	{
		const float MorningMist = SeaMistDensity * (static_cast<float>(Step) / 10.f);
		const FHeightFogLayer L = MistLayerFor(VaelClimbX, VaelClimbY, "harbour_isle", MorningMist, 0.f);
		const float AtValley = MistDensityAtHeightM(L, 120.f);
		Check(AtValley <= Prev + 1e-6f, "valley mist thins monotonically towards midday");
		if (Step == 0)
		{
			Check(AtValley == 0.f, "valley mist reaches exact zero at midday");
		}
		Prev = AtValley;
	}

	// 4. Inside Vael on clear morning: visible in valley, readable on road, clear at summit.
	const FHeightFogLayer Vael = MistLayerFor(VaelClimbX, VaelClimbY, "harbour_isle", SeaMistDensity, 0.f);
	Check(Near(VaelMistWeight(VaelClimbX, VaelClimbY, "harbour_isle"), 1.f), "Vael climb has full weight");
	Check(Near(VaelMistWeight(-693800.0, -137200.0, "harbour_isle"), 1.f), "Vael summit has full weight");
	Check(Near(VaelMistWeight(-614700.0, -21000.0, "harbour_isle"), 1.f), "Vael north flank has full weight");

	const float AtBridgehead = MistDensityAtHeightM(Vael, 30.f);
	const float AtLowerValley = MistDensityAtHeightM(Vael, 110.f);
	const float AtMidValley = MistDensityAtHeightM(Vael, 170.f);
	const float AtAbove = MistDensityAtHeightM(Vael, 325.f);
	const float AtSummit = MistDensityAtHeightM(Vael, 515.f);

	Check(AtBridgehead <= 0.08f, "bridgehead road (30 m) stays readable (<= 0.08)");
	Check(AtLowerValley >= 0.03f && AtLowerValley <= 0.06f, "lower valley (110 m) has visible, readable mist");
	Check(AtMidValley >= 0.02f && AtMidValley < AtLowerValley, "mid valley (170 m) thins with climb");
	Check(AtAbove < 0.012f, "rider climbs into clear air by 325 m");
	Check(AtSummit < 0.003f, "summit (515 m) stays clear");

	// 5. No sudden steps along the road crossing into Vael (West Bridge) or out to Frostholm (High Pass).
	{
		float PrevD30 = -1.f;
		float PrevD120 = -1.f;
		for (int Ym = 1200; Ym >= -1200; Ym -= 10)
		{
			const FHeightFogLayer L = MistLayerFor(-380000.0, static_cast<double>(Ym) * 100.0,
			                                       "harbour_isle", SeaMistDensity, 0.f);
			const float D30 = MistDensityAtHeightM(L, 30.f);
			const float D120 = MistDensityAtHeightM(L, 120.f);
			Check(D30 <= 0.08f, "no bridge density spike at 30 m");
			if (PrevD30 >= 0.f)
			{
				Check(std::fabs(D30 - PrevD30) < 0.002f, "no sudden step at 30 m across West Bridge");
				Check(std::fabs(D120 - PrevD120) < 0.002f, "no sudden step at 120 m across West Bridge");
			}
			PrevD30 = D30;
			PrevD120 = D120;
		}
	}
	{
		float PrevD180 = -1.f;
		for (int Xm = -3600; Xm <= -1000; Xm += 10)
		{
			const FHeightFogLayer L = MistLayerFor(static_cast<double>(Xm) * 100.0, -402000.0,
			                                       "harbour_isle", SeaMistDensity, 0.f);
			const float D180 = MistDensityAtHeightM(L, 180.f);
			if (PrevD180 >= 0.f)
			{
				Check(std::fabs(D180 - PrevD180) < 0.001f, "no sudden step at 180 m across High Pass");
			}
			PrevD180 = D180;
		}
	}

	// 6. Toggle off restores exact sea-level mist (for paired A/B benchmarks).
	{
		const FHeightFogLayer Off = MistLayerFor(VaelClimbX, VaelClimbY, "harbour_isle", SeaMistDensity, 0.f, false);
		Check(Near(Off.Density, SeaMistDensity) && Near(Off.HeightFalloff, SeaMistFalloff) && Near(Off.BaseCm, 0.f),
		      "disabling valley mist restores exact sea-level mist");
	}

	// Frostholm Bridgehead and Snow Loop crest. The control keeps Vael on.
	const auto Frost = MistLayerFor(54300., -464900., "harbour_isle", SeaMistDensity, 0.f);
	Check(Near(MistDensityAtHeightM(Frost, 103.f), MistDensityAtHeightM(Vael, 103.f)), "mist at Bridgehead");
	Check(MistDensityAtHeightM(Frost, 410.f) < 0.006f, "clear above Frostholm");
	Check(Near(MistLayerFor(54300., -464900., "harbour_isle", SeaMistDensity, 0.f, true, false).Density,
	           SeaMistDensity), "Frostholm control");
	Check(FrostholmWeight(54300., -464900., "central_park") == 0.f, "map gate");
	Check(FrostholmWeight(-300000., -402000., "harbour_isle") == 0.f, "no Vael flurries");
	Check(MistLayerFor(54300., -464900., "harbour_isle", 0.f, 0.f).Density == 0.f, "clear night");
	for (int Axis = 0; Axis < 2; ++Axis)
	{
		float Last = -1.f;
		for (int M = 0; M <= 2500; M += 10)
		{
			const double X = Axis ? 54300. : (800 + M) * 100.;
			const double Y = Axis ? (-4800 + M) * 100. : -465000.;
			const auto L = MistLayerFor(X, Y, "harbour_isle", SeaMistDensity, 0.f);
			const float D = MistDensityAtHeightM(L, 20.f);
			Check(D < 0.086f && (Last < 0.f || std::fabs(D - Last) < 0.002f), "smooth Moor approach");
			Last = D;
		}
		Check(Near(Last, SeaMistDensity * std::exp2(-1.2f)), "back to sea mist");
	}
	Check(PassFlurry(1, 1, 240, 8) > 0.95f && PassFlurry(1, 1, 240, 22) == 0.f, "gust then lull");
	Check(PassFlurry(1, 1, 103, 8) == 0 && PassFlurry(1, 1, 410, 8) == 0, "valley and crest clear");
	Check(PassFlurry(0, 1, 240, 8) == 0 && PassFlurry(1, MorningMistFraction(0, 0), 240, 8) == 0 &&
	      PassFlurry(1, MorningMistFraction(SeaMistDensity, 0.6f), 240, 8) == 0, "region, night and weather gates");

	// Exposure is Vael-only, even where the two regions share morning mist.
	const auto Lift = [](double X, double Y, float Mist = SeaMistDensity, float Cloud = 0.f, int Preset = 1) {
		return VaelMorningLift(X, Y, "harbour_isle", Mist, Cloud, RideDayBlend(false, Preset, 0.f).MorningEnvelope);
	};
	Check(Near(Lift(VaelClimbX, VaelClimbY), 0.45f), "approved Vael lift");
	for (int Preset : {0, 2, 3, TimeOfDayNight})
	{
		Check(Lift(VaelClimbX, VaelClimbY, SeaMistDensity, 0.f, Preset) == 0.f,
		      "level sky, fixed midday, evening and night exclude lift even with mist");
	}
	// LateMorning blends 35% toward Midday. Its remaining mist crosses both
	// day-part boundaries, but the local exposure must not.
	const auto AutoLift = [&](float Seconds) {
		const auto Day = RideDayBlend(true, 0, Seconds);
		const float Mist = SeaMistDensity * 0.65f * (Day.From == 1 ? 1.f - Day.T : Day.From == 3 ? Day.T : 0.f);
		return VaelMorningLift(VaelClimbX, VaelClimbY, "harbour_isle", Mist, 0.f, Day.MorningEnvelope);
	};
	const auto Out = RideDayBlend(true, 0, 585.f);
	Check(Out.DayPart == 2 && Near(Out.T, 0.5f) && AutoLift(585.f) == 0.f, "no midday lift at 9:45");
	const auto Back = RideDayBlend(true, 0, 3546.149f);
	Check(Back.DayPart == 3 && Near(Back.T, 0.4f) && AutoLift(3546.149f) == 0.f, "no evening lift on return");
	Check(AutoLift(240.f) > 0.f && AutoLift(3750.f) > 0.f, "both Auto morning legs lift");
	Check(Near(AutoLift(0.f), 0.2925f) && Near(AutoLift(3899.f), AutoLift(3900.f)) &&
	      Near(AutoLift(3900.f), AutoLift(3901.f)), "continuous late morning at loop wrap");
	// Walk both sides of each cutoff and the wrap at one-second resolution.
	float LastLift = AutoLift(0.f);
	for (int Second = 1; Second <= 3901; ++Second)
	{
		const float Now = AutoLift(Second);
		if (Second >= 467 && Second <= 3567)
		{
			Check(Now == 0.f, "no lift throughout Auto midday and evening");
		}
		Check(std::fabs(Now - LastLift) < 0.003f, "continuous Auto lift");
		LastLift = Now;
	}
	Check(Near(Lift(VaelClimbX, VaelClimbY, SeaMistDensity / 2), 0.225f), "half morning fade");
	Check(Lift(VaelClimbX, VaelClimbY, 0.f) == 0 && Lift(VaelClimbX, VaelClimbY, SeaMistDensity, 0.6f) == 0,
	      "no lift at midday, evening, night or under cloud");
	Check(VaelMorningLift(VaelClimbX, VaelClimbY, "central_park", SeaMistDensity, 0.f, 1.f) == 0, "other map");
	for (const auto& Spot : UnchangedSpots)
	{
		Check(Lift(Spot[0], Spot[1]) == 0, "no exposure change outside Vael");
	}
	Check(Lift(54300., -464900.) == 0 && Lift(-289236., -401986.) == 0 && Lift(-376008., -548514.) == 0 &&
	      Lift(-115000., -709800.) == 0, "no lift on Frostholm, High Pass or fjord");
	for (int M = 0; M < 1000; ++M)
	{
		const double Y = (M - 150) * 100.;
		const double X = (M - 3800) * 100.;
		Check(std::fabs(Lift(-380000., Y) - Lift(-380000., Y + 100.)) < 0.001f, "smooth bridge lift");
		Check(std::fabs(Lift(X, -300000.) - Lift(X + 100., -300000.)) < 0.001f, "smooth pass lift");
	}

	std::printf("valley_mist: ok\n");
}
