#include "../Veloverse/Source/VeloverseVRBoot/Public/RideVR.h"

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
static_assert(ShouldRecenter(true, true));
static_assert(!ShouldRecenter(true, false));
static_assert(!ShouldRecenter(false, true));
static_assert(SeatEyeHeight / WorldUnitsPerMetre == 1.2f);

int main() {}
