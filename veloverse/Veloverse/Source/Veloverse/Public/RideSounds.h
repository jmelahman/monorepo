// What the bike and interface sounds should do: which loop plays, how loud and how fast, when the
// spindown starts and when a workout countdown ticks. Plain C++ with no engine types, tested by
// tests/ride_sounds_test.cpp; RideAudio.cpp does the loading and mixing.
#pragma once

#include <algorithm>
#include <cmath>
#include <cstddef>

namespace Veloverse
{
namespace Sounds
{
// Linear playback gains from docs/audio/sound-effects.md. Bike ones sit under the Bike slider,
// interface ones under Music.
inline constexpr float TickingGain = 0.08f;
inline constexpr float PedalGain = 0.10f;
inline constexpr float CoastGain = 0.10f;
inline constexpr float SpindownGain = 0.10f;
inline constexpr float CountdownGain = 0.35f;
inline constexpr float LapGain = 0.35f;

inline constexpr float CoastMinSpeed = 2.0f;    // m/s: slower than this the wheel isn't "coasting"
inline constexpr float SpindownArmSpeed = 3.0f; // m/s: a stop only counts after rolling this fast
inline constexpr float PedalMinCadence = 10.0f; // rpm
inline constexpr int CountdownSeconds = 5;      // matches the head unit's next-block countdown

struct FBikeTargets
{
	bool bPedaling = false;
	bool bCoasting = false;
	float Pedal = 0.f;       // pedal loop level before PedalGain; follows power
	float Coast = 0.f;       // coast and ticking loops' level before their gains
	float PedalRate = 1.f;   // playback speed; follows cadence
	float TickingRate = 1.f; // follows wheel speed
};

inline FBikeTargets BikeTargets(float Speed, float Cadence, float Watts, bool bActive)
{
	FBikeTargets T;
	T.bCoasting = bActive && Speed > CoastMinSpeed && Cadence < PedalMinCadence;
	T.bPedaling = bActive && Cadence >= PedalMinCadence && Speed > 0.3f;
	T.Coast = T.bCoasting ? 1.f : 0.f;
	T.Pedal = T.bPedaling ? std::clamp(Watts / 220.f, 0.25f, 1.4f) : 0.f;
	T.PedalRate = T.bPedaling ? std::clamp(Cadence / 80.f, 0.85f, 1.2f) : 1.f;
	T.TickingRate = std::clamp(Speed / 7.f, 0.7f, 1.3f);
	return T;
}

// The pedal loop's gain at a (smoothed) level: a sprint doesn't lift it far above its own gain.
inline float PedalLoopGain(float Level)
{
	return PedalGain * std::min(Level, 1.2f);
}

// Fires once when a rolling bike, not being pedalled, slows past the coasting speed: the coast
// loops fade there, and the spindown takes over.
class FSpindown
{
public:
	bool Update(float Speed, float Cadence, bool bActive)
	{
		const float Fell = Last - Speed;
		Last = Speed;
		if (!bActive)
		{
			bArmed = false;
			return false;
		}
		if (Speed > SpindownArmSpeed)
		{
			bArmed = true;
			return false;
		}
		if (!bArmed || Speed > CoastMinSpeed || Cadence >= PedalMinCadence)
		{
			return false;
		}
		bArmed = false;
		// A jump to a new start sets the speed to nothing at once: that isn't rolling to a stop.
		return Fell < 1.f;
	}

private:
	float Last = 0.f;
	bool bArmed = false;
};

// Once a second over the last CountdownSeconds of a workout step.
class FCountdown
{
public:
	// The seconds left to tick for now (5..1), or 0 for no tick.
	int Update(std::size_t Step, double StepLeft)
	{
		const int Second = static_cast<int>(std::ceil(StepLeft - 1e-6));
		if (Second < 1 || Second > CountdownSeconds || (Step == LastStep && Second == LastSecond))
		{
			return 0;
		}
		LastStep = Step;
		LastSecond = Second;
		return Second;
	}

	void Reset() { LastSecond = 0; }

private:
	std::size_t LastStep = 0;
	int LastSecond = 0;
};
// A lap line crossed (a closed route's start) or a climb segment begun.
class FLapStart
{
public:
	struct FEvent
	{
		bool bLap = false;
		bool bSegment = false;
	};

	// Metres is the unwrapped distance along the route, LapMetres its length (0 when it doesn't
	// loop), SegmentStarts a count that goes up as each segment timer starts.
	FEvent Update(double Metres, double LapMetres, int SegmentStarts)
	{
		FEvent E;
		const long long Lap = LapMetres > 0.0 ? static_cast<long long>(std::floor(Metres / LapMetres)) : 0;
		if (bSeen)
		{
			// Only riding over the line counts: not a jump to another start or another route.
			E.bLap = LapMetres > 0.0 && LapMetres == LastLength && Lap == LastLap + 1 && Metres - Last < 100.0;
			E.bSegment = SegmentStarts > LastStarts;
		}
		bSeen = true;
		Last = Metres;
		LastLength = LapMetres;
		LastLap = Lap;
		LastStarts = SegmentStarts;
		return E;
	}

private:
	bool bSeen = false;
	double Last = 0.0, LastLength = 0.0;
	long long LastLap = 0;
	int LastStarts = 0;
};
} // namespace Sounds
} // namespace Veloverse
