// Landscape builds at Cull * GuardBand, but the renderer draws at Cull * ViewScale.
// Keep both products in world space: compensating only Cull grows a 6.25x Low
// generation radius and can overflow GPU Scene even with reduced density.
#pragma once

#include <algorithm>

namespace Veloverse
{
struct FGrassReach
{
	float Cull;
	float GuardScale;
	float Fade;
};

constexpr FGrassReach GrassReach(float Percent, float ViewScale)
{
	// Bound residency before view compensation. Never exceed the previous 2.8x
	// build budget, even at 160% reach or a custom sub-Low view distance.
	const float Radius = std::clamp(Percent * 0.025f, 0.5f, 2.8f);
	const float GuardScale = std::clamp(ViewScale, 0.4f, 1.f);
	const float Cull = Radius / GuardScale;
	return {Cull, GuardScale, std::min(Radius, Cull * ViewScale)};
}
}
