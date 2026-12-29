#pragma once

#include <cmath>

namespace Veloverse::VR
{
constexpr bool Requested(bool bFlag, bool bNoHmd, bool bGame)
{
	return bFlag && !bNoHmd && bGame;
}

constexpr int DefaultRenderScale = 70;
constexpr int MinRenderScale = 50;
constexpr int MaxRenderScale = 100;

// Parse the value of -RideVRScale, not the command line. Saturate as we read so even
// very large integers clamp without overflowing, but reject malformed values entirely.
constexpr int ParseRenderScale(const char* Value)
{
	const bool bNegative = *Value == '-';
	if (bNegative || *Value == '+')
	{
		++Value;
	}
	if (!*Value)
	{
		return DefaultRenderScale;
	}
	int Percent = 0;
	for (; *Value; ++Value)
	{
		if (*Value < '0' || *Value > '9')
		{
			return DefaultRenderScale;
		}
		if (Percent < MaxRenderScale)
		{
			Percent = Percent * 10 + (*Value - '0');
		}
	}
	return bNegative || Percent < MinRenderScale ? MinRenderScale
	    : Percent > MaxRenderScale ? MaxRenderScale : Percent;
}

// Eye at the seated rider's head, relative to the ground under the bottom bracket.
// Tracking offsets, IPD and the two projections come from OpenXR, not from the bike.
constexpr float WorldUnitsPerMetre = 100.f;
constexpr float SeatEyeHeight = 120.f;
constexpr float SeatEyeBack = -27.f;

constexpr float ClampEyeOffset(float Cm)
{
	return Cm < -30.f ? -30.f : Cm > 30.f ? 30.f : Cm;
}

// Smooth only bike pitch and the shared tyre height correction, not the tracked head pose.
// A zero step means a fresh pose (spawn or route reset), not a blend from the old location.
inline float BikePoseBlend(float Dt)
{
	return Dt > 0.f ? -std::expm1(-Dt / 0.22f) : 1.f;
}
}
