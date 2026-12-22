// The wind on the bridges: whether the rider is on a deck, how the layer fades and gusts, and how
// loud it is there. Engine-free, so tests/ride_bridge_test.cpp covers it; RideAudio.cpp plays it.
#pragma once

#include <algorithm>
#include <cmath>
#include <cstdint>

namespace Veloverse::Bridge
{

// What the road probe found under the rider. Miss is anything that isn't road: no hit, a seam
// that shows the sea bed, or something lying on the deck.
enum class EProbe : std::uint8_t
{
	Miss,
	Road,
	Bridge,
};

// The layer takes this long to come all the way in or go all the way out.
inline constexpr float FadeSec = 1.5f;
// A miss keeps the last answer for this long, and for as long as a deck is over water.
inline constexpr float MissHoldSec = 2.f;

// The bed's level on a high deck in open water, before gusts. The bed's RMS is 0.125, so this is
// about 0.028, a little over the moor's bed.
inline constexpr float WindGain = 0.22f;
// The whistle through the rails: a resonance picked out of the same bed, about 0.006 RMS.
inline constexpr float HumGain = 0.009f;
// The moor's grass is hushed by this much on a deck, over water.
inline constexpr float MoorDuck = 0.7f;
// Gusts swing between these.
inline constexpr float GustMin = 0.55f;
inline constexpr float GustMax = 1.3f;
// The speed wind (RideAudio.cpp) takes over with speed, so the bridge's gives way: from all of it
// at SlowMps to SpeedShareFast at FastMps (60 km/h). Together they are under 3 dB over the speed
// wind alone there.
inline constexpr float SlowMps = 2.f;
inline constexpr float FastMps = 16.7f;
inline constexpr float SpeedShareFast = 0.55f;
// Open water: this far around the rider is looked at, and water this close counts.
inline constexpr float OpenRadiusM = 150.f;
inline constexpr float WetM = 10.f;
// The rider is still over the water, for holding a deck through misses, this close to it: the
// East bridge's bare stretch ends 14 m up its shore.
inline constexpr float OverWaterM = 20.f;

inline float Ease(float From, float To, float X)
{
	const float T = std::clamp((X - From) / (To - From), 0.f, 1.f);
	return T * T * (3.f - 2.f * T);
}

struct FDeck
{
	bool bOn = false;
	float MissSec = 0.f;

	// The only way off a deck over water is onto road, so misses there change nothing however long
	// they last: the East bridge has 400 m with no road mesh of its own (seen 22 Dec).
	bool Update(EProbe Probe, float Dt, bool bOverWater)
	{
		if (Probe == EProbe::Miss)
		{
			MissSec = bOn && bOverWater ? 0.f : MissSec + Dt;
			bOn = bOn && MissSec <= MissHoldSec;
		}
		else
		{
			MissSec = 0.f;
			bOn = Probe == EProbe::Bridge;
		}
		return bOn;
	}
};

// Stepped every sample. It turns round from where it is, so nothing jumps.
struct FFade
{
	float Ramp = 0.f;

	float Step(bool bOn, float Dt)
	{
		Ramp = std::clamp(Ramp + (bOn ? Dt : -Dt) / FadeSec, 0.f, 1.f);
		return Level();
	}
	float Level() const { return Ramp * Ramp * (3.f - 2.f * Ramp); }
};

// Irregular gusts: each eases from the last level to a new one over 1.2 to 5 s.
struct FGusts
{
	std::uint32_t Seed = 0x2F6B91D3u;
	float From = 1.f;
	float To = 1.f;
	float AtSec = 0.f;
	float LengthSec = 1.f;

	float Rand() // 0..1
	{
		Seed ^= Seed << 13;
		Seed ^= Seed >> 17;
		Seed ^= Seed << 5;
		return static_cast<float>(Seed & 0x00FFFFFFu) / 16777215.f;
	}

	float Step(float Dt)
	{
		AtSec += Dt;
		if (AtSec >= LengthSec)
		{
			AtSec = 0.f;
			LengthSec = 1.2f + 3.8f * Rand();
			From = To;
			To = GustMin + (GustMax - GustMin) * Rand();
		}
		return From + (To - From) * Ease(0.f, LengthSec, AtSec);
	}
};

// The decks stand 9 to 20 m over the sea.
inline float HeightGain(float HeightM)
{
	return 0.65f + 0.35f * Ease(8.f, 18.f, HeightM);
}

// OpenWater is the share of the surroundings that is water, 0..1.
inline float OpenGain(float OpenWater)
{
	return 0.6f + 0.4f * Ease(0.35f, 1.f, OpenWater);
}

inline float SpeedShare(float Mps)
{
	return 1.f - (1.f - SpeedShareFast) * Ease(SlowMps, FastMps, Mps);
}

// The layer's level before the fade and the gusts, 0..1.
inline float PlaceGain(float HeightM, float OpenWater, float Mps)
{
	return HeightGain(HeightM) * OpenGain(OpenWater) * SpeedShare(Mps);
}

// The share of eight points OpenRadiusM around (X, Y), in metres, that are water.
// WaterDistM(X, Y) is the distance to the nearest water there.
template <class F>
float OpenWater(F&& WaterDistM, double X, double Y)
{
	constexpr double Diagonal = 0.7071067811865476;
	constexpr double Around[8][2] = {{1, 0},  {Diagonal, Diagonal},   {0, 1},  {-Diagonal, Diagonal},
	                                 {-1, 0}, {-Diagonal, -Diagonal}, {0, -1}, {Diagonal, -Diagonal}};
	int Wet = 0;
	for (const auto& Dir : Around)
	{
		Wet += WaterDistM(X + Dir[0] * OpenRadiusM, Y + Dir[1] * OpenRadiusM) < WetM ? 1 : 0;
	}
	return static_cast<float>(Wet) / 8.f;
}

} // namespace Veloverse::Bridge
