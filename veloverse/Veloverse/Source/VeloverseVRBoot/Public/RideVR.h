#pragma once

#include "VRSettings.h"

namespace Veloverse::VR
{
constexpr bool Requested(bool bFlag, bool bNoHmd, bool bGame)
{
	return bFlag && !bNoHmd && bGame;
}

// Parse the value of -RideVRScale, not the command line. Saturate as we read so even
// very large integers clamp without overflowing, but reject malformed values entirely.
constexpr int ParseRenderScale(const char* Value, int Fallback = DefaultRenderScale)
{
	const bool bNegative = *Value == '-';
	if (bNegative || *Value == '+')
	{
		++Value;
	}
	if (!*Value)
	{
		return Fallback;
	}
	int Percent = 0;
	for (; *Value; ++Value)
	{
		if (*Value < '0' || *Value > '9')
		{
			return Fallback;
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
constexpr float SeatEyeBack = -7.f;

// Smooth only the bike and comfort rig, not the tracked head pose.
inline float BikePoseBlend(float Dt, float Tau = DefaultBikeDamping)
{
	return Dt > 0.f ? -std::expm1(-Dt / Tau) : 1.f;
}

// Follow only a small part of the grade with the rig (never bank or change HMD tracking).
constexpr float HorizonPitch(bool bLock, float SmoothedRoadPitch)
{
	const float Gentle = SmoothedRoadPitch * 0.35f;
	return bLock ? 0.f : Gentle < -8.f ? -8.f : Gentle > 8.f ? 8.f : Gentle;
}

// Clamp bike-only corner lean and pedal rock to +-22 deg, and force 0 when motion comfort is Off.
// The head/horizon rig stays at roll 0 regardless of this value.
constexpr float BikeRollTarget(int MotionLevel, float BikeRoll)
{
	return MotionLevel <= 0 ? 0.f : BikeRoll < -22.f ? -22.f : BikeRoll > 22.f ? 22.f : BikeRoll;
}

// Degrees/second of bike yaw, not head motion or a route teleport. Ease the weight at both ends.
constexpr float TurnVignette(float WrappedYawDelta, float Dt)
{
	const float Rate = Dt > 0.f ? (WrappedYawDelta < 0.f ? -WrappedYawDelta : WrappedYawDelta) / Dt : 0.f;
	const float T = Rate < 4.f ? 0.f : Rate > 30.f ? 1.f : (Rate - 4.f) / 26.f;
	return T * T * (3.f - 2.f * T);
}
}
