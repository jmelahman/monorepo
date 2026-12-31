// Fixed-storage procedural plunge pool, at RideAudio's stereo mix rate.
#pragma once

#include "WorldLifeAudio.h"

namespace Veloverse::WorldLifeAudio
{
struct FWaterfallTarget
{
	float Roar = 0, Spray = 0;
	float Left = 1, Right = 1;
};

inline FWaterfallTarget WaterfallAt(const FListener& Ear, FVec3 PoolM)
{
	const FVec3 Delta = PoolM - Ear.PositionM;
	const double Distance = Delta.Length();
	// Leave some energy in the far ear even broadside; this is a wide curtain.
	const float Pan = static_cast<float>(0.78 * PanAt(Ear, Delta));
	return {static_cast<float>(Falloff(Distance, 15, 260)),
	        static_cast<float>(Falloff(Distance, 8, 85)),
	        std::sqrt(1.f - Pan), std::sqrt(1.f + Pan)};
}

class FWaterfall
{
public:
	static constexpr int Rate = 44100;

	// Feed lock held. Latch even a one-tick teleport until the old image has faded.
	void Aim(FWaterfallTarget Next, bool Reset)
	{
		Target = Next;
		if (Reset && Level.Roar > 0)
			Releasing = true;
	}

	void Mix(float& Left, float& Right)
	{
		if (Level.Roar == 0 && Target.Roar == 0)
			return;
		if (Level.Roar == 0)
		{
			Level.Left = Target.Left;
			Level.Right = Target.Right;
		}
		if (Releasing || Target.Roar == 0)
		{
			// Fade the old stereo image in place; reach exact silence before reseeding filters.
			constexpr float Step = 1.f / (0.045f * Rate);
			Level.Roar = std::max(0.f, Level.Roar - Step);
			Level.Spray = std::max(0.f, Level.Spray - Step);
			if (Level.Roar == 0)
			{
				Releasing = false;
				Level = {};
				Mid = Side = {};
				return;
			}
		}
		else
		{
			constexpr float Slew = 1.f / (0.065f * Rate);
			Level.Roar += Slew * (Target.Roar - Level.Roar);
			Level.Spray += Slew * (Target.Spray - Level.Spray);
			Level.Left += Slew * (Target.Left - Level.Left);
			Level.Right += Slew * (Target.Right - Level.Right);
		}

		const float Centre = Mid.Step(Noise(), Level);
		const float Width = 0.46f * Side.Step(Noise(), Level);
		Left += Level.Left * (Centre + Width);
		Right += Level.Right * (Centre - Width);
	}

private:
	struct FBandBank
	{
		float Sub = 0, Bass = 0, Body = 0, Air = 0, Swell = 0;

		float Step(float White, const FWaterfallTarget& Gain)
		{
			// Parallel one-poles, alpha = 1-exp(-2*pi*f/44100). Each state stays
			// within the input bounds. Differences reject DC and soften the top octave.
			Sub += 0.00426f * (White - Sub);   // 30 Hz
			Bass += 0.01765f * (White - Bass); // 125 Hz
			Body += 0.12035f * (White - Body); // 900 Hz
			Air += 0.49536f * (White - Air);   // 4800 Hz
			Swell += 0.0001f * (White - Swell);
			const float Motion = std::clamp(18.f * Swell, -0.22f, 0.22f);
			const float Roar = 0.65f * (Bass - Sub) + 0.22f * (Body - Bass);
			return Gain.Roar * Roar * (1.f + Motion) +
			       Gain.Spray * 0.065f * (Air - Body) * (1.f - Motion);
		}
	};

	float Noise()
	{
		Random ^= Random << 13;
		Random ^= Random >> 17;
		Random ^= Random << 5;
		return static_cast<float>(Random >> 8) / 8388608.f - 1.f;
	}

	std::uint32_t Random = 0xa739db21u;
	FBandBank Mid, Side;
	FWaterfallTarget Target, Level;
	bool Releasing = false;
};
}
