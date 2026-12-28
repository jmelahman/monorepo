#include "../Veloverse/Source/VeloverseVRBoot/Public/RideVR.h"

using namespace Veloverse::VR;

static_assert(Requested(true, false, true));
static_assert(!Requested(false, false, true));
static_assert(!Requested(true, true, true));
static_assert(!Requested(true, false, false));
static_assert(ShouldRecenter(true, true));
static_assert(!ShouldRecenter(true, false));
static_assert(!ShouldRecenter(false, true));
static_assert(SeatEyeHeight / WorldUnitsPerMetre == 1.2f);

int main() {}
