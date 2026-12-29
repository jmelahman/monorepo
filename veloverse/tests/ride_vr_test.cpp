#include "../Veloverse/Source/VeloverseVRBoot/Public/RideVR.h"

#include <cassert>

using namespace Veloverse::VR;

static_assert(Requested(true, false, true));
static_assert(!Requested(false, false, true));
static_assert(!Requested(true, true, true));
static_assert(!Requested(true, false, false));
static_assert(ParseRenderScale("") == 70);
static_assert(ParseRenderScale("75") == 75);
static_assert(ParseRenderScale("50") == 50);
static_assert(ParseRenderScale("100") == 100);
static_assert(ParseRenderScale("49") == 50);
static_assert(ParseRenderScale("101") == 100);
static_assert(ParseRenderScale("-5") == 50);
static_assert(ParseRenderScale("+080") == 80);
static_assert(ParseRenderScale("999999999999999999") == 100);
static_assert(ParseRenderScale("80junk") == 70);
static_assert(ParseRenderScale("80.5") == 70);
static_assert(ParseRenderScale("-") == 70);
// Seated defaults keep the user's +20 cm forward adjustment (SeatEyeBack -7 cm) at 120 cm eye height.
static_assert(SeatEyeHeight / WorldUnitsPerMetre == 1.2f);
static_assert(SeatEyeBack == -7.f);
static_assert(ClampEyeOffset(12.f) == 12.f);
static_assert(ClampEyeOffset(-40.f) == -40.f);
static_assert(ClampEyeOffset(40.f) == 40.f);
static_assert(ClampEyeOffset(-60.f) == -50.f);
static_assert(ClampEyeOffset(60.f) == 50.f);

static_assert(ParseRenderScale("bad", 85) == 85);
static_assert(ParseRenderScale("55", 85) == 55);
static_assert(HorizonPitch(true, 12.f) == 0.f);
static_assert(HorizonPitch(false, 10.f) == 3.5f);
static_assert(HorizonPitch(false, -40.f) == -8.f);
static_assert(BikeRollTarget(0, 12.f) == 0.f);
static_assert(BikeRollTarget(0, -12.f) == 0.f);
static_assert(BikeRollTarget(-1, 8.f) == 0.f);
static_assert(BikeRollTarget(1, 6.f) == 6.f);
static_assert(BikeRollTarget(2, -13.5f) == -13.5f);
static_assert(BikeRollTarget(3, 30.f) == 22.f);
static_assert(BikeRollTarget(3, -30.f) == -22.f);
static_assert(TurnVignette(0.f, 0.1f) == 0.f);
static_assert(TurnVignette(100.f, 0.f) == 0.f); // teleport
static_assert(TurnVignette(-5.f, 0.1f) == 1.f);

// Flatscreen rain/spray parameters stay at baseline; VR comfort raises near cull, drops boost/density/alpha.
constexpr FRainComfort FlatRain = RainComfort(false);
constexpr FRainComfort VRRain = RainComfort(true);
static_assert(FlatRain.NearCullCm == 175.f && FlatRain.NearFadeSpanCm == 120.f);
static_assert(FlatRain.NearBoostScale == 0.45f && FlatRain.AlphaScale == 1.f && FlatRain.MaxStreakHalfCm == 0.f);
static_assert(KeepRainDrop(0, FlatRain) && KeepRainDrop(1, FlatRain) && KeepRainDrop(4, FlatRain));
static_assert(FlatRain.SprayDropNearCullCm == 90.f && FlatRain.SprayDropNearFadeSpanCm == 130.f && FlatRain.SprayDropAlphaScale == 1.f);
static_assert(FlatRain.SprayMistNearCullCm == 130.f && FlatRain.SprayMistNearFadeSpanCm == 200.f && FlatRain.SprayMistAlphaScale == 1.f);

static_assert(VRRain.NearCullCm == 400.f && VRRain.NearFadeSpanCm == 200.f);
static_assert(VRRain.NearBoostScale == 0.f && VRRain.AlphaScale == 0.5f && VRRain.MaxStreakHalfCm == 24.f);
static_assert(VRRain.DropStrideNum == 2 && VRRain.DropStrideDen == 5);
static_assert(KeepRainDrop(0, VRRain) && KeepRainDrop(1, VRRain) && !KeepRainDrop(2, VRRain) && !KeepRainDrop(3, VRRain) && !KeepRainDrop(4, VRRain));
static_assert(VRRain.SprayDropNearCullCm > FlatRain.SprayDropNearCullCm && VRRain.SprayDropNearFadeSpanCm > FlatRain.SprayDropNearFadeSpanCm);
static_assert(VRRain.SprayDropAlphaScale < 1.f && VRRain.SprayDropAlphaScale > 0.f);
static_assert(VRRain.SprayMistNearCullCm > FlatRain.SprayMistNearCullCm && VRRain.SprayMistNearFadeSpanCm > FlatRain.SprayMistNearFadeSpanCm);
static_assert(VRRain.SprayMistAlphaScale < 1.f && VRRain.SprayMistAlphaScale > 0.f);

int main()
{
	assert(BikePoseBlend(0.f) == 1.f); // initialise at the new route, with no previous pose
	const float Step = BikePoseBlend(1.f / 72.f);
	const float Half = BikePoseBlend(1.f / 144.f);
	assert(Step > 0.f && Step < 1.f);
	assert(BikePoseBlend(1.f / 72.f, MinBikeDamping) > Step);
	assert(BikePoseBlend(1.f / 72.f, MaxBikeDamping) < Step);
	assert(TurnVignette(0.3f, 0.1f) == 0.f);
	assert(std::abs(TurnVignette(1.7f, 0.1f) - 0.5f) < 1e-6f);
	assert(std::abs(Step - (Half + (1.f - Half) * Half)) < 1e-6f);

	int KeptVR = 0;
	for (int I = 0; I < 4500; ++I)
	{
		KeptVR += KeepRainDrop(I, VRRain) ? 1 : 0;
		assert(KeepRainDrop(I, FlatRain));
	}
	assert(KeptVR == 1800); // exact 40% deterministic subset
}
