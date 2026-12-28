// Where the woodland birds sing, how often and how loud. Engine-free, so tests/ride_birds_test.cpp
// covers it. RideAudio.cpp spawns the calls.
#pragma once

#include <algorithm>

namespace Veloverse::Birds
{

inline float Ease(float From, float To, float X)
{
	const float T = std::clamp((X - From) / (To - From), 0.f, 1.f);
	return T * T * (3.f - 2.f * T);
}

// How much of a town stretch is really out in the woods, 0..1: under trees (the sound field's forest
// proximity) and well away from the harbour. The Harbor stretch runs 1.7 km past the roundabout
// into the forest before Greenwood's begins; no downtown street passes both.
inline float Woods(float ForestProx, float OceanM)
{
	return Ease(0.45f, 0.75f, ForestProx) * Ease(250.f, 400.f, OceanM);
}

// TownLevel is the bird level with the town's hush, WoodsLevel without it.
inline float Level(bool bTown, float TownLevel, float WoodsLevel, float WoodsHere)
{
	return bTown ? TownLevel + (WoodsLevel - TownLevel) * WoodsHere : TownLevel;
}

struct FCalls
{
	float MinGapSec, MaxGapSec; // between calls at a bird level of 1
	float NearM, FarM;
	float LowM, HighM; // above the listener
	float Gain;        // before the distance rolloff
};

// In the woods: clearly heard, still behind the wind and the bike. Elsewhere: the odd far call.
inline constexpr FCalls Forest{3.5f, 9.f, 10.f, 30.f, 4.f, 12.f, 0.45f};
inline constexpr FCalls Sparse{20.f, 44.f, 34.f, 78.f, 6.f, 18.f, 0.08f};

// A dawn chorus (above 1) calls sooner, up to half as often again.
inline float Gap(const FCalls& C, float BirdLevel, float Random01)
{
	return (C.MinGapSec + (C.MaxGapSec - C.MinGapSec) * Random01) / std::clamp(BirdLevel, 0.05f, 1.5f);
}

// Any of Count recordings but the last one.
inline int Pick(int Count, int Last, unsigned Random)
{
	if (Count < 2 || Last < 0)
	{
		return Count > 0 ? static_cast<int>(Random % static_cast<unsigned>(Count)) : 0;
	}
	const int P = static_cast<int>(Random % static_cast<unsigned>(Count - 1));
	return P >= Last ? P + 1 : P;
}

} // namespace Veloverse::Birds
