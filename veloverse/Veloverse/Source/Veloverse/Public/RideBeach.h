#pragma once

#include <algorithm>

namespace Veloverse::Beach
{
// West Lakefront to Big Sur, in world metres (scripts/beach.py). Y increases
// monotonically here. Use position, not tour chainage: custom rides run both ways.
inline float Cover(double X, double Y)
{
	if (X < 820.0 || X > 1000.0)
		return 0.f;
	return static_cast<float>(std::clamp(std::min(Y - 4480.0, 4720.0 - Y) / 24.0, 0.0, 1.0));
}

inline constexpr double ExtraCrr = 0.005; // hard-packed, not loose beach sand
} // namespace Veloverse::Beach
