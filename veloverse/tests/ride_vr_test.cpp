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
static_assert(SeatEyeHeight / WorldUnitsPerMetre == 1.2f);
static_assert(ClampEyeOffset(12.f) == 12.f);
static_assert(ClampEyeOffset(-40.f) == -30.f);
static_assert(ClampEyeOffset(40.f) == 30.f);

int main()
{
	assert(BikePoseBlend(0.f) == 1.f); // initialise at the new route, with no previous pose
	const float Step = BikePoseBlend(1.f / 72.f);
	const float Half = BikePoseBlend(1.f / 144.f);
	assert(Step > 0.f && Step < 1.f);
	assert(std::abs(Step - (Half + (1.f - Half) * Half)) < 1e-6f);
}
