// Engine-free world-life audio policy. Positions are world metres, velocities m/s, time seconds.
#pragma once

#include <algorithm>
#include <array>
#include <cmath>
#include <cstddef>
#include <cstdint>
#include <optional>

namespace Veloverse::WorldLifeAudio
{
struct FVec3
{
	double X = 0.0;
	double Y = 0.0;
	double Z = 0.0;

	FVec3 operator-(const FVec3& Other) const { return {X - Other.X, Y - Other.Y, Z - Other.Z}; }
	double Dot(const FVec3& Other) const { return X * Other.X + Y * Other.Y + Z * Other.Z; }
	double Length() const { return std::sqrt(Dot(*this)); }
};

struct FListener
{
	FVec3 PositionM;
	FVec3 VelocityMps;
	FVec3 RightXY{0.0, 1.0, 0.0}; // normalized horizontal projection of the camera's right vector
	double RiderSpeedMps = 0.0;    // ground speed, not camera motion (used for livestock gating)
};

struct FSpatial
{
	double Gain = 0.0;  // linear multiplier
	double Pan = 0.0;   // -1 left, +1 right
	double Pitch = 1.0; // playback rate multiplier
};

inline double Falloff(double DistanceM, double NearM, double FarM)
{
	const double T = std::clamp((DistanceM - NearM) / (FarM - NearM), 0.0, 1.0);
	const double Fade = 1.0 - T * T * (3.0 - 2.0 * T);
	return Fade * Fade;
}

inline double PanAt(const FListener& Listener, const FVec3& DeltaM)
{
	const double HorizontalM = std::hypot(DeltaM.X, DeltaM.Y);
	const double RightM = DeltaM.X * Listener.RightXY.X + DeltaM.Y * Listener.RightXY.Y;
	return std::clamp(RightM / std::max(HorizontalM, 1.0), -1.0, 1.0);
}

enum class ECallKind { Gull, RegionalBird, Cow, Goat, Sheep };

struct FCallProfile
{
	double NearM;
	double FarM;
	double PeakGain;
	double MinGapSec;
	double MaxGapSec;
};

constexpr FCallProfile Profile(ECallKind Kind)
{
	switch (Kind)
	{
	case ECallKind::Gull:         return {22.0, 150.0, 0.19, 34.0, 68.0};
	case ECallKind::RegionalBird: return {12.0, 95.0, 0.15, 12.0, 28.0};
	case ECallKind::Cow:          return {10.0, 85.0, 0.15, 38.0, 74.0};
	case ECallKind::Goat:         return { 8.0, 64.0, 0.13, 32.0, 62.0};
	case ECallKind::Sheep:        return { 9.0, 72.0, 0.13, 34.0, 66.0};
	}
	return {1.0, 2.0, 0.0, 1.0, 1.0};
}

constexpr bool IsLivestock(ECallKind Kind)
{
	return Kind == ECallKind::Cow || Kind == ECallKind::Goat || Kind == ECallKind::Sheep;
}

// Activity is zero if the entity/clip is unavailable or the habitat/weather disallows calls.
// It may exceed one for a dawn chorus. Altitude is relative to the listener, not sea level.
inline FSpatial SpatializeCall(ECallKind Kind, const FListener& Listener, const FVec3& SourceM,
                               double Activity = 1.0)
{
	const FCallProfile Params = Profile(Kind);
	const FVec3 DeltaM = SourceM - Listener.PositionM;
	const double HeightM = std::abs(DeltaM.Z);
	const double HeightGain = Kind == ECallKind::Gull ? Falloff(HeightM, 12.0, 100.0)
	                        : Kind == ECallKind::RegionalBird ? Falloff(HeightM, 8.0, 55.0)
	                        : 1.0;
	return {Params.PeakGain * std::clamp(Activity, 0.0, 1.5) * HeightGain *
	            Falloff(DeltaM.Length(), Params.NearM, Params.FarM),
	        PanAt(Listener, DeltaM), 1.0};
}

class FCallEmitter
{
public:
	// Seed each instance independently with a stable source ID (and optionally a session seed).
	FCallEmitter(ECallKind InKind, std::uint64_t Seed) : Kind(InKind), RandomState(Seed) {}

private:
	friend class FCallScheduler;

	double Random01()
	{
		// SplitMix64; fixed integer arithmetic makes scheduling repeatable in tests and across builds.
		std::uint64_t Bits = (RandomState += 0x9e3779b97f4a7c15ULL);
		Bits = (Bits ^ (Bits >> 30)) * 0xbf58476d1ce4e5b9ULL;
		Bits = (Bits ^ (Bits >> 27)) * 0x94d049bb133111ebULL;
		return static_cast<double>(Bits >> 40) / 16777216.0;
	}

	ECallKind Kind;
	std::uint64_t RandomState;
	bool bEligible = false;
	double NextCallSec = 0.0;
};

struct FCallStart
{
	std::size_t Slot;
	FSpatial Spatial;
};

class FCallScheduler
{
public:
	static constexpr std::size_t MaxVoices = 3;
	static constexpr double QuietApproachSec = 3.0;
	static constexpr double QuietApproachMaxMps = 9.0;

	// Poll each tracked emitter once per update on a monotonic playback clock. Submit Activity=0
	// for unavailable/culled sources to reset their approach gate without wiping their cooldown.
	// A successful start reserves a slot until Finish; renderers own the actual clip and tail.
	std::optional<FCallStart> TryStart(FCallEmitter& Emitter, const FListener& Listener,
	                                   const FVec3& SourceM, double Activity, double NowSec)
	{
		const ECallKind Kind = Emitter.Kind;
		const FSpatial Spatial = SpatializeCall(Kind, Listener, SourceM, Activity);
		const bool bStock = IsLivestock(Kind);
		if (Spatial.Gain < 0.005 ||
		    (bStock && Listener.RiderSpeedMps > QuietApproachMaxMps))
		{
			Emitter.bEligible = false;
			return {};
		}

		if (!Emitter.bEligible)
		{
			Emitter.bEligible = true;
			const double EntryDelaySec = (bStock ? QuietApproachSec : 1.0) + 4.0 * Emitter.Random01();
			Emitter.NextCallSec = std::max(Emitter.NextCallSec, NowSec + EntryDelaySec);
		}

		const std::size_t Family = bStock ? 2 : (Kind == ECallKind::Gull ? 0 : 1);
		if (NowSec < Emitter.NextCallSec || NowSec < NextStartSec || NowSec < FamilyReadySec[Family])
		{
			return {};
		}

		for (std::size_t Slot = 0; Slot < MaxVoices; ++Slot)
		{
			if (!Busy[Slot])
			{
				Busy[Slot] = true;
				const FCallProfile Params = Profile(Kind);
				const double Cadence = Kind == ECallKind::RegionalBird ? std::clamp(Activity, 0.25, 1.5) : 1.0;
				Emitter.NextCallSec = NowSec +
				    std::lerp(Params.MinGapSec, Params.MaxGapSec, Emitter.Random01()) / Cadence;
				NextStartSec = NowSec + 2.0;
				FamilyReadySec[Family] = NowSec + FamilyGapSec[Family];
				return FCallStart{Slot, Spatial};
			}
		}
		return {}; // No stolen voices, and no cooldown for a call that could not play.
	}

	void Finish(std::size_t Slot)
	{
		if (Slot < MaxVoices)
		{
			Busy[Slot] = false;
		}
	}

private:
	static constexpr std::array<double, 3> FamilyGapSec{12.0, 5.0, 8.0}; // gull, regional, livestock
	std::array<double, 3> FamilyReadySec{};
	std::array<bool, MaxVoices> Busy{};
	double NextStartSec = 0.0;
};

// RoadOffsetM is the listener's horizontal distance to the car's drivable corridor (nearest lane
// segment, not the ridden route). The 3D source distance still attenuates cars on streets below.
inline FSpatial CarPassBy(const FListener& Listener, const FVec3& CarM, const FVec3& CarVelocityMps,
                          double RoadOffsetM, bool bParked)
{
	const double SpeedMps = CarVelocityMps.Length();
	if (bParked || SpeedMps <= 0.0)
	{
		return {};
	}

	const FVec3 DeltaM = CarM - Listener.PositionM;
	const double DistanceM = DeltaM.Length();
	const double Gain = 0.22 * std::clamp(SpeedMps / 12.0, 0.0, 1.0) *
	                    Falloff(DistanceM, 6.0, 95.0) * Falloff(RoadOffsetM, 8.0, 55.0);
	if (Gain <= 0.0)
	{
		return {};
	}

	// Positive closing speed raises pitch. Only use relative radial motion, soften the physical
	// shift, and bound it for camera changes/abrupt inputs. Co-location has no defined direction.
	const double ClosingMps = (Listener.VelocityMps - CarVelocityMps).Dot(DeltaM) /
	                          std::max(DistanceM, 1.0);
	const double Pitch = 1.0 + std::clamp(0.65 * ClosingMps / 343.0, -0.03, 0.03);
	return {Gain, PanAt(Listener, DeltaM), Pitch};
}
}

namespace Veloverse::WorldLifeAudio
{
// Game-thread handoff. No simulation references or heap storage cross the feed lock.
struct FCallSource
{
	std::uint64_t Id;
	ECallKind Kind;
	FVec3 PositionM;
	double Activity;
};

struct FLoopSource
{
	std::uint64_t Id;
	FVec3 PositionM;
	FSpatial Spatial;
};

template <std::size_t Capacity>
struct FLoopCandidates
{
	std::array<FLoopSource, Capacity> Items{};
	std::size_t Count = 0;

	void Add(FLoopSource Source)
	{
		if (Source.Spatial.Gain < 0.0001)
			return;
		std::size_t I = Count;
		while (I && Items[I - 1].Spatial.Gain < Source.Spatial.Gain)
		{
			if (I < Capacity)
				Items[I] = Items[I - 1];
			--I;
		}
		if (I < Capacity)
		{
			Items[I] = Source;
			Count = std::min(Count + 1, Capacity);
		}
	}
};

struct FSnapshot
{
	FListener Listener;
	std::array<FCallSource, 64> Calls{};
	std::size_t Count = 0;
	FLoopCandidates<8> Cars;
	FLoopCandidates<4> Hulls;

	void AddCall(ECallKind Kind, std::uint32_t Group, std::uint32_t Member, FVec3 PositionM,
	             double Activity = 1.0)
	{
		if (Count == Calls.size() || (PositionM - Listener.PositionM).Length() >= Profile(Kind).FarM)
			return;
		const auto Id = (std::uint64_t(Kind) << 60) | (std::uint64_t(Group & 0x0fffffff) << 32) | Member;
		Calls[Count++] = {Id, Kind, PositionM, Activity};
	}

	void AddHull(std::uint32_t Generation, std::uint32_t Index, FVec3 PositionM)
	{
		const auto Delta = PositionM - Listener.PositionM;
		Hulls.Add({(std::uint64_t(Generation) << 32) | Index, PositionM,
		           {0.08 * Falloff(Delta.Length(), 4, 36), PanAt(Listener, Delta), 1.0}});
	}
};
}
