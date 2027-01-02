// Stereo rock reflections and water drops, at the ride mixer's 44.1 kHz.
#pragma once

#include <array>
#include <cmath>
#include <cstdint>

namespace Veloverse
{
struct FCaveAudio
{
	// Unequal 37/61 ms paths, scattered back into both walls. The one-poles
	// absorb more high end on each bounce. No allocation on the audio thread.
	std::array<float, 1637> Left{};
	std::array<float, 2693> Right{};
	unsigned L = 0, R = 0;
	float LowL = 0, LowR = 0;
	float Phase = 0, Pitch = 0, Pan = 0, Envelope = 0;
	int Next = 0;
	uint32_t Seed = 1438;

	float Random()
	{
		Seed = Seed * 1664525u + 1013904223u;
		return (Seed >> 8) / 16777216.f;
	}

	// Send: something else in the cave to echo; only its reflections come out here.
	void Step(float Bike, float Ambience, float& OutL, float& OutR, float Send = 0.f)
	{
		if (--Next <= 0)
		{
			Next = 13000 + int(Random() * 67000);
			Pitch = 0.09f + Random() * 0.13f;
			Pan = 0.15f + Random() * 0.7f;
			Envelope = 1.f;
			Phase = 0.f;
		}
		// Rising bubble resonance as a drop hits a pool.
		float Drop = 0.f;
		if (Envelope > 0.0001f)
		{
			Phase += Pitch * (1.f - 0.55f * Envelope);
			Drop = Ambience * 0.19f * Envelope * std::sin(Phase);
			Envelope *= 0.9992f;
		}
		LowL += 0.42f * (Left[L] - LowL);
		LowR += 0.42f * (Right[R] - LowR);
		Left[L] = Bike + Send + Drop + 0.52f * (LowL + LowR);
		Right[R] = Bike + Send + Drop + 0.52f * (LowL - LowR);
		L = (L + 1) % Left.size();
		R = (R + 1) % Right.size();
		OutL = Drop * Pan + 0.36f * LowL;
		OutR = Drop * (1.f - Pan) + 0.36f * LowR;
	}
};
}
