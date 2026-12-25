// The water a wet road's tyres throw up: engine-free, so tests/wheel_spray_test.cpp can run it.
//
// Water leaves the tread along its tangent. For a wheel rolling at V, the tread at an angle A past
// the contact (back and up) moves at V(1 - cos A) forward and V sin A up over the road: seen from
// the bike, back and up in the wheel's plane, which is the fan behind a rear tyre. Drag then stops
// the drops in the air, the finest within centimetres, so mist hangs where it was made while the
// bike rides on. Distances are cm, speeds cm/s, angles radians, times s.
#pragma once

#include <algorithm>
#include <cmath>
#include <cstdint>
#include <vector>

namespace Veloverse::Spray
{
struct FVec
{
	float X = 0.f, Y = 0.f, Z = 0.f;
};
inline FVec operator+(const FVec& A, const FVec& B) { return {A.X + B.X, A.Y + B.Y, A.Z + B.Z}; }
inline FVec operator-(const FVec& A, const FVec& B) { return {A.X - B.X, A.Y - B.Y, A.Z - B.Z}; }
inline FVec operator*(const FVec& A, float S) { return {A.X * S, A.Y * S, A.Z * S}; }

constexpr float Gravity = 981.f;
constexpr float WheelRadius = 33.9f;
constexpr float OnsetMs = 1.8f; // below it the water clings to the tyre
constexpr float FullMs = 11.5f;
constexpr int MaxDrops = 2000;
constexpr int MaxMist = 420;
constexpr float DropsPerS = 2800.f; // off one rear tyre at full flow
constexpr float MistPerS = 260.f;
constexpr float FrontShare = 0.35f;

// How much water a tyre throws, 0-1: nothing while the bike stands or the road is dry.
inline float Flow(float SpeedMs, float Wet)
{
	const float T = std::clamp((SpeedMs - OnsetMs) / (FullMs - OnsetMs), 0.f, 1.f);
	return std::pow(T, 1.1f) * std::clamp(Wet, 0.f, 1.f);
}

// One tyre on the road. Contact is where it touches; Fwd, Right and Up are the wheel's own, so the
// fan leans and steers with it.
struct FWheel
{
	FVec Contact, Fwd, Right, Up;
	float SpeedMs = 0.f;
	float Share = 1.f; // of a rear tyre's drops: less for the front, and for riders far off
	bool bFront = false;
};

struct FParticle
{
	FVec Pos, Vel;
	FVec Air;            // the wind it settles into; mist is also drawn along behind the rider
	float Age = 0.f;
	float Life = 0.f;    // 0: unused
	float Tau = 0.3f;    // how long drag takes to stop it
	float Size = 0.5f;   // across, when new
	float Alpha = 0.f;
	float Ground = 0.f;  // the road's height where it left the tyre
};

// Exact under linear drag, so one long frame lands a drop where many short ones do.
inline void Advance(FParticle& P, float Dt)
{
	const FVec End = P.Air + FVec{0.f, 0.f, -Gravity * P.Tau};
	const float Keep = std::exp(-Dt / P.Tau);
	const FVec Over = P.Vel - End;
	P.Pos = P.Pos + End * Dt + Over * (P.Tau * (1.f - Keep));
	P.Vel = End + Over * Keep;
	P.Age += Dt;
}

class FField
{
public:
	std::vector<FParticle> Drops = std::vector<FParticle>(MaxDrops);
	std::vector<FParticle> Mist = std::vector<FParticle>(MaxMist);

	void Clear()
	{
		for (FParticle& P : Drops) { P.Life = 0.f; }
		for (FParticle& P : Mist) { P.Life = 0.f; }
		DropsDue = MistDue = 0.f;
	}

	bool Any() const
	{
		const auto Live = [](const FParticle& P) { return P.Life > 0.f; };
		return std::any_of(Drops.begin(), Drops.end(), Live) || std::any_of(Mist.begin(), Mist.end(), Live);
	}

	// Moves what is in the air, then adds what the tyres threw during these Dt seconds.
	void Step(float Dt, const std::vector<FWheel>& Wheels, float Wet, const FVec& Wind)
	{
		if (Dt <= 0.f)
		{
			return;
		}
		for (FParticle& P : Drops) { Move(P, Dt); }
		for (FParticle& P : Mist) { Move(P, Dt); }
		float Total = 0.f;
		for (const FWheel& W : Wheels)
		{
			Total += Flow(W.SpeedMs, Wet) * W.Share;
		}
		if (Total <= 0.f)
		{
			DropsDue = MistDue = 0.f;
			return;
		}
		// A big bunch shares what there is room for: drops last about half a second, mist 1.3.
		const float DropRate = std::min(Total * DropsPerS, MaxDrops / 0.5f);
		const float MistRate = std::min(Total * MistPerS, MaxMist / 1.3f);
		for (DropsDue += DropRate * Dt; DropsDue >= 1.f; DropsDue -= 1.f)
		{
			Throw(Pick(Wheels, Wet, Total), Wet, Wind, Dt, false);
		}
		for (MistDue += MistRate * Dt; MistDue >= 1.f; MistDue -= 1.f)
		{
			Throw(Pick(Wheels, Wet, Total), Wet, Wind, Dt, true);
		}
	}

private:
	uint32_t Seed = 0x2545F491u;
	size_t NextDrop = 0, NextMist = 0;
	float DropsDue = 0.f, MistDue = 0.f;

	float Rand()
	{
		Seed ^= Seed << 13;
		Seed ^= Seed >> 17;
		Seed ^= Seed << 5;
		return static_cast<float>(Seed >> 8) / 16777216.f;
	}
	float Rand(float A, float B) { return A + (B - A) * Rand(); }
	float Bell() { return Rand() + Rand() + Rand() - 1.5f; } // about -1.5 to 1.5, mostly near 0

	static void Move(FParticle& P, float Dt)
	{
		if (P.Life <= 0.f)
		{
			return;
		}
		Advance(P, Dt);
		if (P.Age >= P.Life || P.Pos.Z < P.Ground)
		{
			P.Life = 0.f;
		}
	}

	const FWheel& Pick(const std::vector<FWheel>& Wheels, float Wet, float Total)
	{
		float At = Rand() * Total;
		for (const FWheel& W : Wheels)
		{
			At -= Flow(W.SpeedMs, Wet) * W.Share;
			if (At < 0.f)
			{
				return W;
			}
		}
		return Wheels.back();
	}

	void Throw(const FWheel& W, float Wet, const FVec& Wind, float Dt, bool bMist)
	{
		const float V = W.SpeedMs * 100.f;
		const float Strength = Flow(W.SpeedMs, Wet);
		// Most water peels off low. Keep even the last drops below the axle: beyond
		// a quarter turn the tangent would throw a second plume forward over the rider.
		const float Scale = W.bFront ? 0.30f : 0.60f;
		const float Limit = W.bFront ? 0.75f : 1.26f;
		const float Angle = std::min(0.10f - Scale * std::log(1.f - 0.98f * Rand()), Limit * Rand(0.8f, 1.f));
		const float Grip = Rand(0.72f, 1.f);
		const float Across = Bell();
		FParticle P;
		P.Pos = W.Contact + W.Fwd * (-WheelRadius * std::sin(Angle)) +
		        W.Up * (WheelRadius * (1.f - std::cos(Angle)) + 0.5f) + W.Right * (Across * 1.0f);
		P.Vel = W.Fwd * (V * (1.f - Grip * std::cos(Angle))) + W.Up * (V * Grip * std::sin(Angle)) +
		        W.Right * (V * 0.033f * Across);
		if (!bMist && Rand() < 0.16f)
		{
			// Squeezed out sideways under the tread: a low wash either side.
			const float Side = Rand() < 0.5f ? -1.f : 1.f;
			P.Pos = W.Contact + W.Right * (Side * 1.2f) + W.Up * 0.5f;
			P.Vel = W.Fwd * (V * Rand(0.f, 0.25f)) + W.Right * (Side * V * Rand(0.08f, 0.24f)) + W.Up * (V * Rand(0.05f, 0.16f));
		}
		P.Air = Wind;
		P.Ground = W.Contact.Z - 1.f;
		if (bMist)
		{
			P.Tau = Rand(0.04f, 0.11f);
			P.Life = Rand(0.8f, 1.7f);
			P.Size = Rand(7.f, 13.f);
			// A slow tyre makes few puffs, which show one by one: fade them in with the flow.
			P.Alpha = Rand(0.6f, 1.f) * (0.5f + 0.2f * Strength) * std::min(1.f, 2.5f * Strength);
			// The rider's wake draws it along; Air's lift cancels all but a slow fall.
			P.Air = Wind + W.Fwd * (V * Rand(0.08f, 0.30f)) + FVec{0.f, 0.f, Gravity * P.Tau - Rand(4.f, 16.f)};
		}
		else
		{
			const float Big = Rand();
			P.Tau = 0.085f + 0.135f * Big * Big;
			P.Life = Rand(0.45f, 0.95f);
			P.Size = 0.22f + 0.40f * Big * Big;
			// Fainter each as they crowd: they add up along the view, and burnt out at 45 km/h.
			P.Alpha = Rand(0.5f, 1.f) * (1.4f - 0.8f * Strength);
		}
		// Thrown some time during the frame, from where the wheel was then.
		const float Ago = Rand() * Dt;
		P.Pos = P.Pos - W.Fwd * (V * Ago);
		Advance(P, Ago);
		if (P.Pos.Z < P.Ground)
		{
			return;
		}
		std::vector<FParticle>& Pool = bMist ? Mist : Drops;
		size_t& Next = bMist ? NextMist : NextDrop;
		Pool[Next] = P;
		Next = (Next + 1) % Pool.size();
	}
};
} // namespace Veloverse::Spray
