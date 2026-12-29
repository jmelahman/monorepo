#include "../Veloverse/Source/VeloverseVRBoot/Public/VRSettings.h"

#include <cassert>
#include <limits>

using namespace Veloverse::VR;

int main()
{
	FSettings Settings;
	assert(Settings.RenderScale == 70);
	assert(Settings.ForwardCm == 0.f && Settings.UpCm == 0.f);
	assert(Settings.BikeDamping == 0.22f);
	assert(!Settings.bHorizonLock && Settings.bShowHud && Settings.Vignette == 0.f);

	Settings = {25, 80.f, -200.f, 0.01f, false, 2.f, false};
	Settings.Clamp();
	assert(Settings.RenderScale == 50);
	assert(Settings.ForwardCm == 50.f && Settings.UpCm == -50.f);
	assert(Settings.BikeDamping == 0.05f && Settings.Vignette == 1.f);
	assert(!Settings.bHorizonLock && !Settings.bShowHud);

	Settings = {150, -80.f, 200.f, 1.f, true, -0.1f, true};
	Settings.Clamp();
	assert(Settings.RenderScale == 100);
	assert(Settings.ForwardCm == -50.f && Settings.UpCm == 50.f);
	assert(Settings.BikeDamping == 0.60f && Settings.Vignette == 0.f);

	const float NaN = std::numeric_limits<float>::quiet_NaN();
	const float Inf = std::numeric_limits<float>::infinity();
	Settings = {85, NaN, -Inf, Inf, true, NaN, true};
	Settings.Clamp();
	assert(Settings.RenderScale == 85);
	assert(Settings.ForwardCm == 0.f && Settings.UpCm == 0.f);
	assert(Settings.BikeDamping == 0.22f && Settings.Vignette == 0.f);
	assert(Bounded(1.e300, 50, 100, 70) == 100);
	assert(Bounded(-1.e300, 50, 100, 70) == 50);
	assert(Bounded(82.5, 50, 100, 70) == 82.5);
}
