// How loud the open coast's surf is where the rider is. Engine-free, so tests/ride_surf_test.cpp
// covers it. RideAudio.cpp slews towards the result, so none of it has to smooth in time.
#pragma once

#include <algorithm>
#include <cmath>

namespace Veloverse::Surf
{

// Full up to this far from the water, then halved (-6 dB) for every doubling of the distance.
inline constexpr float ShoreM = 40.f;
// The tail is eased down to silence between these.
inline constexpr float TailStartM = 120.f;
inline constexpr float SilentM = 220.f;
// Trees (the sound field's forest proximity, 0..1) start to muffle above OpenForest and take off
// the most, -12 dB, from DeepForest up.
inline constexpr float OpenForest = 0.15f;
inline constexpr float DeepForest = 0.75f;
inline constexpr float DeepForestGain = 0.25f;
// The surf fades out over this much of a coast stretch next to one with no sea sounds.
inline constexpr double BoundaryFadeM = 250.0;

inline float Ease(float From, float To, float X)
{
	const float T = std::clamp((X - From) / (To - From), 0.f, 1.f);
	return T * T * (3.f - 2.f * T);
}

inline float DistanceGain(float Metres)
{
	return ShoreM / std::max(Metres, ShoreM) * Ease(SilentM, TailStartM, Metres);
}

inline float TreeGain(float ForestProx)
{
	return 1.f - (1.f - DeepForestGain) * Ease(OpenForest, DeepForest, ForestProx);
}

// OceanM is the distance to the water along the ground and HeightM the height above the sea.
// Cliffs also fade it: nothing from 75 m up.
inline float Gain(float OceanM, float HeightM, float ForestProx)
{
	const float Height = std::max(HeightM, 0.f);
	return DistanceGain(std::hypot(OceanM, Height)) * Ease(75.f, 6.f, Height) * TreeGain(ForestProx);
}

// A stretch of the route, from Metres to the next one's start.
struct FStretch
{
	double Metres = 0.0;
	bool bSea = false; // coast, harbour or town: it has sea sounds
};

// 1 well inside the sea stretches, falling to 0 where they meet one without, and 0 from there on:
// no step either way, and nothing at all in the other stretches. The first stretch also covers
// anything before its start. A loop wraps round at LengthM.
inline float BoundaryGain(const FStretch* Stretches, int Count, double AtM, double LengthM, bool bLoop)
{
	double NearestM = BoundaryFadeM;
	for (int I = 0; I < Count; ++I)
	{
		if (Stretches[I].bSea)
		{
			continue;
		}
		const double From = I == 0 ? 0.0 : Stretches[I].Metres;
		const double To = I + 1 < Count ? Stretches[I + 1].Metres : LengthM;
		if (AtM >= From && AtM < To)
		{
			return 0.f;
		}
		double Ahead = From - AtM;
		double Behind = AtM - To;
		if (bLoop)
		{
			Ahead += Ahead < 0.0 ? LengthM : 0.0;
			Behind += Behind < 0.0 ? LengthM : 0.0;
		}
		if (Ahead >= 0.0)
		{
			NearestM = std::min(NearestM, Ahead);
		}
		if (Behind >= 0.0)
		{
			NearestM = std::min(NearestM, Behind);
		}
	}
	return Ease(0.f, static_cast<float>(BoundaryFadeM), static_cast<float>(NearestM));
}

} // namespace Veloverse::Surf
