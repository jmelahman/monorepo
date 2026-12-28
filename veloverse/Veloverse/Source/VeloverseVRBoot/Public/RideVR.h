#pragma once

namespace Veloverse::VR
{
constexpr bool Requested(bool bFlag, bool bNoHmd, bool bGame)
{
	return bFlag && !bNoHmd && bGame;
}

constexpr bool ShouldRecenter(bool bNeedsCentre, bool bHasPose)
{
	return bNeedsCentre && bHasPose;
}

// Eye at the seated rider's head, relative to the ground under the bottom bracket.
// Tracking offsets, IPD and the two projections come from OpenXR, not from the bike.
constexpr float WorldUnitsPerMetre = 100.f;
constexpr float SeatEyeHeight = 120.f;
constexpr float SeatEyeBack = -27.f;
}
