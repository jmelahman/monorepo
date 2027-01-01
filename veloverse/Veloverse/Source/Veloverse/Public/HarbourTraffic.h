// Sparse moving car traffic along Harbour Isle's city avenues (22 m wide, parked cars at +-9.8 m).
// Discovered dynamically from DA_RideTrack's city grid axis (J606_N -> URB_E) and streamed parked
// HarbourCars instances (Saloon, Hatch, Estate, Taxi, Van) — no hardcoded world coordinates.
// Reuses LakefrontLife's FCorridor, FWorldPose, FSample and deterministic hash utils.
// Plain C++20 with no engine types, in metres, tested by tests/harbour_traffic_test.cpp.
#pragma once

#include "LakefrontLife.h"

#include <algorithm>
#include <array>
#include <cmath>
#include <cstdint>
#include <limits>
#include <vector>

namespace Veloverse::Traffic
{
using Lakefront::Clamp01;
using Lakefront::DistXY;
using Lakefront::FCorridor;
using Lakefront::FSample;
using Lakefront::FWorldPose;
using Lakefront::Hash01;
using Lakefront::HashU32;
using Lakefront::NormalizeDeg;
using Lakefront::Smooth01;

// Cross-section of a harbour city avenue (scripts/city.py & scripts/make_features.py):
// asphalt spans +-11.3 m, centre dashes sit at 0 m, parallel-parked cars sit at +-9.80 m
// (half-width <= 1.10 m -> inner face at +-8.70 m). Driving lanes at +-4.20 m leave >3.4 m
// clear gap to parked cars and >6.2 m edge-to-edge gap between opposing lanes.
inline constexpr double AvenueHalfM = 11.0;
inline constexpr double AvenueSlabHalfM = 11.3; // make_features.py _city_streets: width/2 + 0.3
inline constexpr double AvenueSlabLiftM = 0.03; // make_features.py _city_streets: lift=0.03
inline constexpr double ParkedOffsetM = 9.80;

// Reproduces make_features.py's flat city avenue slab top across cross-slopes:
// top = max(ground_z(pos - 11.3*n), ground_z(pos + 11.3*n)) + 0.03.
// Falls back to CenterGroundZ only when neither kerb sample hit.
inline double AvenueSlabTopZ(bool bHitLeft, double LeftGroundZ, bool bHitCenter, double CenterGroundZ,
                             bool bHitRight, double RightGroundZ)
{
	if (bHitLeft && bHitRight)
	{
		return std::max(LeftGroundZ, RightGroundZ) + AvenueSlabLiftM;
	}
	if (bHitLeft)
	{
		return LeftGroundZ + AvenueSlabLiftM;
	}
	if (bHitRight)
	{
		return RightGroundZ + AvenueSlabLiftM;
	}
	return (bHitCenter ? CenterGroundZ : 0.0) + AvenueSlabLiftM;
}
inline constexpr double LaneOffsetM = 4.20;
inline constexpr double LaneMinAbsM = 2.40;
inline constexpr double LaneMaxAbsM = 7.40;
inline constexpr double CarHalfLengthM = 2.43; // max half-length of HarbourCars fleet (Estate 2.34 m + margin)
inline constexpr double CarHalfWidthM = 1.10;  // max half-width of HarbourCars fleet (1.08 m + margin)

inline constexpr double EndMarginM = 14.0;      // trim inward from outer parked car positions
inline constexpr double MaxCarGapM = 70.0;      // split an avenue run across wider unpaved gaps
inline constexpr double MinAvenueLenM = 120.0;  // ignore short stubs that only fit 1-2 blocks
inline constexpr double RoadCrossClearM = 28.0; // split where an at-grade ridden road crosses
inline constexpr double OverpassMinLiftM = 4.5; // elevated 606 deck clears >=5.2 m above avenues

inline constexpr double CarFollowGapM = 12.0;  // target centre-to-centre gap (~7 m bumper gap)
inline constexpr double CarHardGapM = 9.0;     // absolute minimum centre-to-centre gap
inline constexpr double CarSlowGapM = 28.0;    // start easing down inside this ahead gap
inline constexpr double CarSpeedMinMps = 7.0;  // ~25 km/h calm urban cruise
inline constexpr double CarSpeedMaxMps = 11.5; // ~41 km/h

inline constexpr double RiderBlockLatM = 4.2;   // lateral distance from car lane centre that yields
inline constexpr double RiderYieldDistM = 24.0; // begin braking for rider/pacer ahead
inline constexpr double RiderStopGapM = 8.5;    // centre-to-centre hold gap (~6 m bumper to bike)

inline constexpr double ObsBlockMarginM = 0.35; // extra lateral margin past car + obstacle half-widths
inline constexpr double ObsStopExtraM = 2.0;    // extra longitudinal hold gap ahead of blocking obstacle

inline constexpr double RowClusterTolM = 3.0;
inline constexpr double PairGapMinM = 17.5; // 2 * 9.80 m = 19.6 m between opposing parked-car rows
inline constexpr double PairGapMaxM = 21.5;

// Five HarbourCars fleet archetypes (/Game/World/CityProps/HarbourCars).
enum class ECarType : int
{
	Saloon = 0,
	Hatch = 1,
	Estate = 2,
	Taxi = 3,
	Van = 4,
	Count = 5,
};
inline constexpr int CarTypeCount = static_cast<int>(ECarType::Count);
inline constexpr int PlateAtlasCount = 8; // Registrations.png holds 8 vertical plates (0..7)

// Weighted archetype selection: Saloon, Hatch, Estate common (3 each); Taxi and Van rarer (1 each).
inline int SelectCarType(uint32_t Seed)
{
	static constexpr ECarType Weighted[] = {
		ECarType::Saloon, ECarType::Saloon, ECarType::Saloon,
		ECarType::Hatch,  ECarType::Hatch,  ECarType::Hatch,
		ECarType::Estate, ECarType::Estate, ECarType::Estate,
		ECarType::Taxi,   ECarType::Van,
	};
	return static_cast<int>(Weighted[HashU32(Seed) % (sizeof(Weighted) / sizeof(Weighted[0]))]);
}

// Pool slot archetype order synchronized with SelectCarType:
// Low (3) gets Saloon/Hatch/Estate; Medium (8) covers all 5 types (2:2:2:1:1); High (12) adds common + Taxi.
inline constexpr int CarSlotOrder[12] = {
	static_cast<int>(ECarType::Saloon),
	static_cast<int>(ECarType::Hatch),
	static_cast<int>(ECarType::Estate),
	static_cast<int>(ECarType::Taxi),
	static_cast<int>(ECarType::Van),
	static_cast<int>(ECarType::Saloon),
	static_cast<int>(ECarType::Hatch),
	static_cast<int>(ECarType::Estate),
	static_cast<int>(ECarType::Saloon),
	static_cast<int>(ECarType::Hatch),
	static_cast<int>(ECarType::Estate),
	static_cast<int>(ECarType::Taxi),
};

inline int PoolSlotArchetype(int SlotIdx)
{
	const size_t Count = sizeof(CarSlotOrder) / sizeof(CarSlotOrder[0]);
	const size_t Idx = static_cast<size_t>(SlotIdx >= 0 ? SlotIdx : 0) % Count;
	return CarSlotOrder[Idx];
}

inline std::array<bool, CarTypeCount> AllCarTypesAvailable()
{
	return {true, true, true, true, true};
}

// Taxi always keeps its yellow paint; all other types vary across the paint palette.
inline bool CarUsesCustomPaint(int ArchetypeIdx)
{
	return ArchetypeIdx != static_cast<int>(ECarType::Taxi);
}

inline int SelectPaintIndex(int StyleSeed, int PaletteSize)
{
	if (PaletteSize <= 0)
	{
		return 0;
	}
	return static_cast<int>(HashU32(static_cast<uint32_t>(StyleSeed) + 7U) % static_cast<uint32_t>(PaletteSize));
}

// Independent hash salt from SelectPaintIndex so number plate varies independently of paint colour.
inline int SelectPlateIndex(int StyleSeed)
{
	return static_cast<int>(HashU32(static_cast<uint32_t>(StyleSeed) ^ 0x9E3779B9U) %
	                        static_cast<uint32_t>(PlateAtlasCount));
}

// Wheel placement in Unreal StaticMesh local space (cm, +X right, -Y forward, +Z up, Z=0 road).
struct FWheelHubPlacement
{
	double XCm = 0.0;
	double YCm = 0.0;
	double ZCm = 0.0;
	double RadiusM = 0.343;
	double MeshYawDeg = 0.0; // 0 on +X side, 180 on -X side under the spin pivot
};

// Converts one stats.json hub_m entry (Blender +X right, +Y forward, +Z up, metres) into Unreal
// StaticMesh local space (cm, +X right, -Y forward, +Z up) because FBX import negates Y.
inline FWheelHubPlacement MakeWheelHubFromStatsM(double BlenderXM, double BlenderYM, double BlenderZM)
{
	return {
		BlenderXM * 100.0,
		-BlenderYM * 100.0,
		BlenderZM * 100.0,
		BlenderZM,
		BlenderXM < 0.0 ? 180.0 : 0.0,
	};
}

struct FCarTypeHubs
{
	double TrackM = 0.792;
	double RearAxleM = -1.380;
	double FrontAxleM = 1.380;
	double RadiusM = 0.343;
};

// Exact hub_m dimensions from fleet/final/<Type>/stats.json (scale 1, road origin Z=0).
inline FCarTypeHubs CarHubsForType(ECarType Type)
{
	switch (Type)
	{
	case ECarType::Hatch:
		return {0.7524, -1.150, 1.150, 0.31556};
	case ECarType::Estate:
		return {0.792, -1.468, 1.380, 0.343};
	case ECarType::Saloon:
	case ECarType::Taxi:
	case ECarType::Van:
	default:
		return {0.792, -1.380, 1.380, 0.343};
	}
}

inline std::array<FWheelHubPlacement, 4> WheelHubsForType(ECarType Type)
{
	const FCarTypeHubs H = CarHubsForType(Type);
	return {
		MakeWheelHubFromStatsM(-H.TrackM, H.RearAxleM, H.RadiusM),
		MakeWheelHubFromStatsM(-H.TrackM, H.FrontAxleM, H.RadiusM),
		MakeWheelHubFromStatsM(H.TrackM, H.RearAxleM, H.RadiusM),
		MakeWheelHubFromStatsM(H.TrackM, H.FrontAxleM, H.RadiusM),
	};
}

struct FQualityConfig
{
	int Tier = 1; // 0 Low, 1 Medium, 2+ High/Epic
	int MaxVisibleCars = 8;
	double CullEnterM = 195.0;
	double CullExitM = 225.0;
	double ShadowDistM = 55.0;
	double CarStrideM = 190.0; // average spacing per car per avenue direction pair
};

inline FQualityConfig QualityConfig(int OverallQuality)
{
	if (OverallQuality <= 0)
	{
		return {0, 3, 135.0, 160.0, 0.0, 280.0};
	}
	if (OverallQuality == 1)
	{
		return {1, 8, 195.0, 225.0, 55.0, 190.0};
	}
	return {2, 12, 240.0, 270.0, 75.0, 150.0};
}

// Local frame aligned with the city avenues (U along avenues, V = right of U).
struct FGridFrame
{
	double Ox = 0.0, Oy = 0.0;
	double Ux = 1.0, Uy = 0.0;
	double Vx = 0.0, Vy = 1.0;
	bool bValid = false;

	bool bLevelAvenue = false;

	bool InitFromNetwork(const FRoadNetwork& Net)
	{
		bValid = false;
		bLevelAvenue = Lakefront::InnerPromenade(Net) != nullptr;
		if (bLevelAvenue)
		{
			// Inner Sound's level avenue runs due east, not along a ridden link.
			const FPoint3 H = Net.Node("H")->At;
			return InitFromPoints(H, {H.X + 100.0, H.Y, H.Z});
		}
		const FNetNode* J606 = Net.Node("J606_N");
		const FNetNode* UrbE = Net.Node("URB_E");
		if (!J606 || !UrbE)
		{
			return false;
		}
		double Dx = UrbE->At.X - J606->At.X;
		double Dy = UrbE->At.Y - J606->At.Y;
		const double Len = std::hypot(Dx, Dy);
		if (Len < 50.0)
		{
			return false;
		}
		// Match scripts/city.py: grid squares to the J606_N -> URB_E leg.
		Ox = J606->At.X;
		Oy = J606->At.Y;
		Ux = Dx / Len;
		Uy = Dy / Len;
		// UE XY right vector of U is (-Uy, Ux).
		Vx = -Uy;
		Vy = Ux;
		bValid = true;
		return true;
	}

	bool InitFromPoints(const FPoint3& Origin, const FPoint3& AlongEnd)
	{
		bValid = false;
		double Dx = AlongEnd.X - Origin.X;
		double Dy = AlongEnd.Y - Origin.Y;
		const double Len = std::hypot(Dx, Dy);
		if (Len < 10.0)
		{
			return false;
		}
		Ox = Origin.X;
		Oy = Origin.Y;
		Ux = Dx / Len;
		Uy = Dy / Len;
		Vx = -Uy;
		Vy = Ux;
		bValid = true;
		return true;
	}

	void ToLocal(double X, double Y, double& OutA, double& OutB) const
	{
		const double Dx = X - Ox;
		const double Dy = Y - Oy;
		OutA = Dx * Ux + Dy * Uy;
		OutB = Dx * Vx + Dy * Vy;
	}

	FPoint3 ToWorld(double A, double B, double Z) const
	{
		return {Ox + Ux * A + Vx * B, Oy + Uy * A + Vy * B, Z};
	}
};

struct FObstacle
{
	uint64_t SourceKey = 0;
	double X = 0.0;
	double Y = 0.0;
	double Z = 0.0;
	double HalfAlongM = CarHalfLengthM;
	double HalfAcrossM = CarHalfWidthM;
	bool bParkedCar = true;
};

struct FCorridorObstacle
{
	double S = 0.0;
	double OffsetM = 0.0; // signed right-side offset from corridor centreline
	double HalfAlongM = 0.0;
	double HalfAcrossM = 0.0;
	bool bParkedCar = true;
};

struct FAvenue
{
	int64_t Key = 0; // stable key derived from grid coordinate B (rounded 0.1 m) + segment start
	double CenterB = 0.0;
	double MinA = 0.0;
	double MaxA = 0.0;
	FCorridor Corridor;
	std::vector<FCorridorObstacle> Obstacles; // sorted by S
};

struct FCar
{
	int Id = 0;
	int AvenueIdx = 0;
	int64_t AvenueKey = 0;
	int ArchetypeIdx = 0; // ECarType: 0 Saloon, 1 Hatch, 2 Estate, 3 Taxi, 4 Van
	int StyleSeed = 0;
	int Dir = 1; // +1 along +S, -1 along -S

	double S = 0.0;
	double LaneOffsetM = Traffic::LaneOffsetM; // signed right offset (+LaneOffsetM for Dir=+1, - for Dir=-1)
	double BaseSpeedMps = 9.0;
	double EffectiveSpeedMps = 9.0;
	double DistanceM = 0.0; // monotonic travel distance for wheel rotation
	bool bStoppedForRider = false;
	bool bStoppedForObstacle = false;
};

inline double LaneOf(const FCar& C)
{
	return (C.Dir >= 0 ? 1.0 : -1.0) * std::clamp(std::abs(C.LaneOffsetM), LaneMinAbsM, LaneMaxAbsM);
}

struct FCarPose
{
	FPoint3 Pos;
	double YawDeg = 0.0;
	double PitchDeg = 0.0;
};

// Engine-free visual pool slot state and archetype-preserving assignment.
// Keeps each virtual car bound to its own ArchetypeIdx across culls and pool saturation:
// prefers a free slot that already holds the matching mesh rig, and otherwise reconfigures
// a free slot to the car's archetype instead of substituting a different body.
struct FPoolSlotState
{
	int CarId = -1;
	int ArchetypeIdx = 0;
	bool bVisible = false;
};

struct FPoolAcquisition
{
	int SlotIdx = -1;
	int CarIdx = -1;
	int ArchetypeIdx = 0;
	bool bReconfigured = false;
};

struct FPoolStepResult
{
	std::vector<int> ReleasedSlots;
	std::vector<FPoolAcquisition> Acquired;
};

inline FPoolStepResult AssignPoolSlots(std::vector<FPoolSlotState>& Slots, const std::vector<FCar>& Cars,
                                       const std::vector<int>& ChosenIndices,
                                       const std::array<bool, CarTypeCount>& Available,
                                       int ForcedArchetype = -1)
{
	FPoolStepResult Result;
	const int SlotCount = static_cast<int>(Slots.size());
	auto WantArchetype = [&](const FCar& C) -> int
	{
		const int Arch = (ForcedArchetype >= 0 && ForcedArchetype < CarTypeCount) ? ForcedArchetype : C.ArchetypeIdx;
		if (Arch < 0 || Arch >= CarTypeCount || !Available[static_cast<size_t>(Arch)])
		{
			return -1;
		}
		return Arch;
	};

	std::vector<bool> KeepSlot(static_cast<size_t>(SlotCount), false);
	std::vector<int> Unassigned;
	Unassigned.reserve(ChosenIndices.size());

	for (int CarIdx : ChosenIndices)
	{
		if (CarIdx < 0 || static_cast<size_t>(CarIdx) >= Cars.size())
		{
			continue;
		}
		const FCar& C = Cars[static_cast<size_t>(CarIdx)];
		const int WantArch = WantArchetype(C);
		if (WantArch < 0)
		{
			continue;
		}
		bool bFound = false;
		for (int S = 0; S < SlotCount; ++S)
		{
			if (Slots[static_cast<size_t>(S)].CarId == C.Id &&
			    Slots[static_cast<size_t>(S)].ArchetypeIdx == WantArch)
			{
				KeepSlot[static_cast<size_t>(S)] = true;
				bFound = true;
				break;
			}
		}
		if (!bFound)
		{
			Unassigned.push_back(CarIdx);
		}
	}

	for (int S = 0; S < SlotCount; ++S)
	{
		FPoolSlotState& Slot = Slots[static_cast<size_t>(S)];
		if (!KeepSlot[static_cast<size_t>(S)] && (Slot.bVisible || Slot.CarId != -1))
		{
			Slot.CarId = -1;
			Slot.bVisible = false;
			Result.ReleasedSlots.push_back(S);
		}
	}

	// Pass 1: bind unassigned cars to free slots that already carry their exact archetype.
	std::vector<int> NeedReconfig;
	NeedReconfig.reserve(Unassigned.size());
	for (int CarIdx : Unassigned)
	{
		const FCar& C = Cars[static_cast<size_t>(CarIdx)];
		const int WantArch = WantArchetype(C);
		int Pick = -1;
		for (int S = 0; S < SlotCount; ++S)
		{
			if (!KeepSlot[static_cast<size_t>(S)] && Slots[static_cast<size_t>(S)].ArchetypeIdx == WantArch)
			{
				Pick = S;
				break;
			}
		}
		if (Pick != -1)
		{
			KeepSlot[static_cast<size_t>(Pick)] = true;
			Slots[static_cast<size_t>(Pick)].CarId = C.Id;
			Slots[static_cast<size_t>(Pick)].bVisible = true;
			Result.Acquired.push_back({Pick, CarIdx, WantArch, false});
		}
		else
		{
			NeedReconfig.push_back(CarIdx);
		}
	}

	// Pass 2: reconfigure any remaining free slot to the car's true archetype (never substitute another body).
	for (int CarIdx : NeedReconfig)
	{
		const FCar& C = Cars[static_cast<size_t>(CarIdx)];
		const int WantArch = WantArchetype(C);
		int Pick = -1;
		for (int S = 0; S < SlotCount; ++S)
		{
			if (!KeepSlot[static_cast<size_t>(S)])
			{
				Pick = S;
				break;
			}
		}
		if (Pick != -1)
		{
			KeepSlot[static_cast<size_t>(Pick)] = true;
			FPoolSlotState& Slot = Slots[static_cast<size_t>(Pick)];
			Slot.CarId = C.Id;
			Slot.ArchetypeIdx = WantArch;
			Slot.bVisible = true;
			Result.Acquired.push_back({Pick, CarIdx, WantArch, true});
		}
	}

	return Result;
}

inline FPoolStepResult AssignPoolSlots(std::vector<FPoolSlotState>& Slots, const std::vector<FCar>& Cars,
                                       const std::vector<int>& ChosenIndices, int ForcedArchetype = -1)
{
	return AssignPoolSlots(Slots, Cars, ChosenIndices, AllCarTypesAvailable(), ForcedArchetype);
}

// Pure simulation of sparse moving cars along discovered harbour avenues.
class FSimulation
{
public:
	void Reset()
	{
		Frame = {};
		RiddenPoints.clear();
		RawObstacles.clear();
		Avenues.clear();
		Cars.clear();
		Quality = QualityConfig(1);
		NextCarId = 1;
		bInitialized = false;
	}

	bool Init(const FRoadNetwork& Net, const FQualityConfig& InQuality)
	{
		Reset();
		if (!Frame.InitFromNetwork(Net))
		{
			return false;
		}
		Quality = InQuality;
		// Sample ridden roads so avenues never cut across at-grade roads (elevated 606 passes overhead).
		for (const FNetRoad& R : Net.Roads)
		{
			for (size_t I = 0; I < R.Points.size(); I += 2)
			{
				RiddenPoints.push_back(R.Points[I]);
			}
			if (!R.Points.empty())
			{
				RiddenPoints.push_back(R.Points.back());
			}
		}
		bInitialized = true;
		return true;
	}

	// Alternate initializer for direct/curved corridor unit tests without a full city network.
	bool InitWithCorridor(const FCorridor& InCorridor, const FQualityConfig& InQuality)
	{
		Reset();
		if (!InCorridor.Valid())
		{
			return false;
		}
		const FSample First = InCorridor.SampleAt(0.0);
		const FSample Last = InCorridor.SampleAt(InCorridor.Length());
		Frame.InitFromPoints(First.Pos, Last.Pos);
		Quality = InQuality;

		FAvenue Ave;
		Ave.Key = 1;
		Ave.CenterB = 0.0;
		Ave.MinA = 0.0;
		Ave.MaxA = InCorridor.Length();
		Ave.Corridor = InCorridor;
		Ave.Corridor.SetWaterSide(1.0); // Right side of +S tangent
		Avenues.push_back(std::move(Ave));
		bInitialized = true;
		PopulateAvenue(0, true);
		return true;
	}

	void SetQuality(const FQualityConfig& InQuality)
	{
		if (Quality.Tier == InQuality.Tier && bInitialized)
		{
			return;
		}
		Quality = InQuality;
		if (bInitialized && !Avenues.empty())
		{
			Cars.clear();
			for (size_t I = 0; I < Avenues.size(); ++I)
			{
				PopulateAvenue(static_cast<int>(I), true);
			}
		}
	}

	bool Valid() const { return bInitialized; }
	const FQualityConfig& GetQuality() const { return Quality; }
	const FGridFrame& GetFrame() const { return Frame; }
	const std::vector<FAvenue>& GetAvenues() const { return Avenues; }
	std::vector<FAvenue>& MutableAvenues() { return Avenues; }
	const std::vector<FCar>& GetCars() const { return Cars; }

	bool AddParkedCar(uint64_t SourceKey, double X, double Y, double Z, double HalfAlongM = CarHalfLengthM,
	                  double HalfAcrossM = CarHalfWidthM)
	{
		return AddObstacle(SourceKey, X, Y, Z, HalfAlongM, HalfAcrossM, true);
	}

	bool AddProp(uint64_t SourceKey, double X, double Y, double Z, double HalfAlongM, double HalfAcrossM)
	{
		return AddObstacle(SourceKey, X, Y, Z, HalfAlongM, HalfAcrossM, false);
	}

	void RemoveObstaclesFromSource(uint64_t SourceKey)
	{
		const size_t Before = RawObstacles.size();
		RawObstacles.erase(
		    std::remove_if(RawObstacles.begin(), RawObstacles.end(),
		                   [SourceKey](const FObstacle& O) { return O.SourceKey == SourceKey; }),
		    RawObstacles.end());
		if (RawObstacles.size() != Before)
		{
			RebuildAvenues();
		}
	}

	// Re-clusters streamed parked cars into contiguous city avenue corridors while preserving
	// confirmed surface heights and active cars on existing avenues.
	void RebuildAvenues()
	{
		if (!bInitialized || !Frame.bValid)
		{
			return;
		}

		struct FProjectedCar
		{
			size_t ObsIdx = 0;
			double A = 0.0;
			double B = 0.0;
			double Z = 0.0;
		};
		std::vector<FProjectedCar> Parked;
		Parked.reserve(RawObstacles.size());
		for (size_t I = 0; I < RawObstacles.size(); ++I)
		{
			if (!RawObstacles[I].bParkedCar)
			{
				continue;
			}
			double A = 0.0, B = 0.0;
			Frame.ToLocal(RawObstacles[I].X, RawObstacles[I].Y, A, B);
			Parked.push_back({I, A, B, RawObstacles[I].Z});
		}
		if (Parked.size() < 2)
		{
			return;
		}

		// 1. Cluster parked cars into curb-side rows by constant grid B coordinate.
		std::sort(Parked.begin(), Parked.end(), [](const FProjectedCar& X, const FProjectedCar& Y) { return X.B < Y.B; });
		struct FRow
		{
			double MeanB = 0.0;
			std::vector<FProjectedCar> Items;
		};
		std::vector<FRow> Rows;
		for (const FProjectedCar& P : Parked)
		{
			if (Rows.empty() || P.B - Rows.back().Items.back().B > RowClusterTolM)
			{
				FRow R;
				R.Items.push_back(P);
				Rows.push_back(std::move(R));
			}
			else
			{
				Rows.back().Items.push_back(P);
			}
		}
		for (FRow& R : Rows)
		{
			double Sum = 0.0;
			for (const FProjectedCar& P : R.Items)
			{
				Sum += P.B;
			}
			R.MeanB = Sum / static_cast<double>(R.Items.size());
		}

		// 2. Pair opposing curb-side rows (~19.6 m apart = 2 * 9.80 m) to recover avenue centrelines.
		std::vector<bool> Used(Rows.size(), false);
		struct FAveLine
		{
			double CenterB = 0.0;
			std::vector<FProjectedCar> Items;
		};
		std::vector<FAveLine> Lines;
		for (size_t I = 0; I < Rows.size(); ++I)
		{
			if (Used[I])
			{
				continue;
			}
			for (size_t J = I + 1; J < Rows.size(); ++J)
			{
				if (Used[J])
				{
					continue;
				}
				const double Gap = Rows[J].MeanB - Rows[I].MeanB;
				if (Gap >= PairGapMinM && Gap <= PairGapMaxM)
				{
					Used[I] = true;
					Used[J] = true;
					FAveLine Line;
					Line.CenterB = 0.5 * (Rows[I].MeanB + Rows[J].MeanB);
					Line.Items.reserve(Rows[I].Items.size() + Rows[J].Items.size());
					Line.Items.insert(Line.Items.end(), Rows[I].Items.begin(), Rows[I].Items.end());
					Line.Items.insert(Line.Items.end(), Rows[J].Items.begin(), Rows[J].Items.end());
					std::sort(Line.Items.begin(), Line.Items.end(),
					          [](const FProjectedCar& X, const FProjectedCar& Y) { return X.A < Y.A; });
					Lines.push_back(std::move(Line));
					break;
				}
			}
		}

		// 3. Split each avenue line across unpaved gaps or at-grade ridden road crossings.
		std::vector<FAvenue> NewAvenues;
		for (const FAveLine& Line : Lines)
		{
			if (Line.Items.size() < 2)
			{
				continue;
			}
			// Filter out any parked car sitting inside an at-grade ridden road crossing band.
			std::vector<FProjectedCar> ClearItems;
			ClearItems.reserve(Line.Items.size());
			for (const FProjectedCar& P : Line.Items)
			{
				if (!SegmentCrossesAtGradeRoad(Line.CenterB, P.A, P.A, P.Z))
				{
					ClearItems.push_back(P);
				}
			}
			if (ClearItems.size() < 2)
			{
				continue;
			}
			size_t RunStart = 0;
			auto FlushRun = [&](size_t StartIdx, size_t EndIdx)
			{
				if (EndIdx <= StartIdx)
				{
					return;
				}
				const double MinA = ClearItems[StartIdx].A;
				const double MaxA = ClearItems[EndIdx].A;
				if (MaxA - MinA < MinAvenueLenM)
				{
					return;
				}
				// Build sample points spaced every 4 m with initial Z from the upper curb envelope
				// (matching make_features.py's flat _slab top at max(z_left, z_right) across cross-slopes).
				std::vector<FProjectedCar> NegSide, PosSide;
				for (size_t K = StartIdx; K <= EndIdx; ++K)
				{
					if (ClearItems[K].B < Line.CenterB)
					{
						NegSide.push_back(ClearItems[K]);
					}
					else
					{
						PosSide.push_back(ClearItems[K]);
					}
				}
				std::vector<FPoint3> Pts;
				const double Step = 4.0;
				const int Count = static_cast<int>(std::ceil((MaxA - MinA) / Step)) + 1;
				Pts.reserve(std::max(2, Count));
				for (int K = 0; K < std::max(2, Count); ++K)
				{
					const double A = (K == std::max(2, Count) - 1) ? MaxA : (MinA + K * Step);
					const double Z = InterpolateUpperZ(ClearItems, StartIdx, EndIdx, NegSide, PosSide, A);
					Pts.push_back(Frame.ToWorld(A, Line.CenterB, Z));
				}
				FAvenue Ave;
				Ave.CenterB = Line.CenterB;
				Ave.MinA = MinA;
				Ave.MaxA = MaxA;
				Ave.Key = (static_cast<int64_t>(std::llround(Line.CenterB * 10.0)) << 24) ^
				          (static_cast<int64_t>(std::llround(MinA / 20.0)) & 0xFFFFFFLL);
				if (!Ave.Corridor.Build(Pts, 4.0))
				{
					return;
				}
				Ave.Corridor.SetWaterSide(1.0); // Right side of +S tangent
				// Initialize SurfaceZ directly from parked-car road heights (no promenade +4 cm offset).
				for (FSample& S : Ave.Corridor.MutableSamples())
				{
					S.SurfaceZ = S.Pos.Z;
					// The parked wheels give the exact slab level, not the ground beneath it.
					S.bSurfaceConfirmed = Frame.bLevelAvenue;
				}
				NewAvenues.push_back(std::move(Ave));
			};

			for (size_t K = 1; K < ClearItems.size(); ++K)
			{
				const double PrevA = ClearItems[K - 1].A;
				const double CurA = ClearItems[K].A;
				const double MidZ = 0.5 * (ClearItems[K - 1].Z + ClearItems[K].Z);
				const bool bGapTooWide = (CurA - PrevA) > MaxCarGapM;
				const bool bCrossesAtGradeRoad = SegmentCrossesAtGradeRoad(Line.CenterB, PrevA, CurA, MidZ);
				if (bGapTooWide || bCrossesAtGradeRoad)
				{
					FlushRun(RunStart, K - 1);
					RunStart = K;
				}
			}
			FlushRun(RunStart, ClearItems.size() - 1);
		}

		// 4. Project all obstacles (parked cars + props) onto their nearest avenue corridor.
		for (FAvenue& Ave : NewAvenues)
		{
			for (const FObstacle& O : RawObstacles)
			{
				double S = 0.0, Off = 0.0;
				if (Ave.Corridor.Project(O.X, O.Y, S, Off, AvenueHalfM + 3.5))
				{
					if (std::abs(Off) <= AvenueHalfM + 3.0)
					{
						Ave.Obstacles.push_back({S, Off, O.HalfAlongM, O.HalfAcrossM, O.bParkedCar});
					}
				}
			}
			std::sort(Ave.Obstacles.begin(), Ave.Obstacles.end(),
			          [](const FCorridorObstacle& X, const FCorridorObstacle& Y) { return X.S < Y.S; });
		}

		// 5. Carry over confirmed surface Z samples and live cars from matching previous avenues.
		std::vector<FCar> KeptCars;
		std::vector<bool> HadMatch(NewAvenues.size(), false);
		for (size_t NewIdx = 0; NewIdx < NewAvenues.size(); ++NewIdx)
		{
			FAvenue& NewAve = NewAvenues[NewIdx];
			for (size_t OldIdx = 0; OldIdx < Avenues.size(); ++OldIdx)
			{
				const FAvenue& OldAve = Avenues[OldIdx];
				if (std::abs(OldAve.CenterB - NewAve.CenterB) > 2.5)
				{
					continue;
				}
				const double Overlap = std::min(OldAve.MaxA, NewAve.MaxA) - std::max(OldAve.MinA, NewAve.MinA);
				if (Overlap < 40.0)
				{
					continue;
				}
				HadMatch[NewIdx] = true;
				// Copy confirmed road-surface heights where the segments overlap.
				for (FSample& Ns : NewAve.Corridor.MutableSamples())
				{
					double OldS = 0.0, OldOff = 0.0;
					if (OldAve.Corridor.Project(Ns.Pos.X, Ns.Pos.Y, OldS, OldOff, 3.0))
					{
						const FSample Os = OldAve.Corridor.SampleAt(OldS);
						if (Os.bSurfaceConfirmed)
						{
							Ns.SurfaceZ = Os.SurfaceZ;
							Ns.bSurfaceConfirmed = true;
						}
					}
				}
				// Re-anchor existing live cars onto the updated corridor without teleporting.
				for (const FCar& C : Cars)
				{
					if (C.AvenueIdx != static_cast<int>(OldIdx))
					{
						continue;
					}
					const FPoint3 WorldP = OldAve.Corridor.PointAt(C.S, C.LaneOffsetM);
					double NewS = 0.0, NewOff = 0.0;
					if (!NewAve.Corridor.Project(WorldP.X, WorldP.Y, NewS, NewOff, 4.0))
					{
						continue;
					}
					const double MinS = EndMarginM;
					const double MaxS = std::max(MinS + 10.0, NewAve.Corridor.Length() - EndMarginM);
					if (NewS < MinS || NewS > MaxS)
					{
						continue;
					}
					FCar Moved = C;
					Moved.AvenueIdx = static_cast<int>(NewIdx);
					Moved.AvenueKey = NewAve.Key;
					Moved.S = NewS;
					KeptCars.push_back(Moved);
				}
				break;
			}
		}

		Avenues = std::move(NewAvenues);
		Cars = std::move(KeptCars);
		for (size_t I = 0; I < Avenues.size(); ++I)
		{
			if (!HadMatch[I])
			{
				PopulateAvenue(static_cast<int>(I), false);
			}
		}
	}

	// Advances all virtual cars by Dt seconds. RiderPos and OtherRiders (pacers/race riders)
	// are in metres; cars yield and hold short instead of driving through or crowding them.
	void Tick(double Dt, const FPoint3& RiderPos, const std::vector<FPoint3>& OtherRiders = {})
	{
		if (!bInitialized || Avenues.empty() || Dt <= 0.0)
		{
			return;
		}
		Dt = std::min(Dt, 0.25);

		// Pre-project rider and pacers only onto avenues within a safe bounding distance.
		struct FThreat
		{
			int AvenueIdx = 0;
			double S = 0.0;
			double Off = 0.0;
		};
		std::vector<FThreat> Threats;
		Threats.reserve(1 + OtherRiders.size());
		auto ProjectThreat = [&](const FPoint3& P)
		{
			for (size_t AIdx = 0; AIdx < Avenues.size(); ++AIdx)
			{
				double S = 0.0, Off = 0.0;
				if (Avenues[AIdx].Corridor.Project(P.X, P.Y, S, Off, AvenueHalfM + RiderBlockLatM))
				{
					const FSample Sample = Avenues[AIdx].Corridor.SampleAt(S);
					// Ignore riders passing overhead on the elevated 606 deck.
					if (std::abs(P.Z - Sample.SurfaceZ) < OverpassMinLiftM)
					{
						Threats.push_back({static_cast<int>(AIdx), S, Off});
					}
				}
			}
		};
		ProjectThreat(RiderPos);
		for (const FPoint3& P : OtherRiders)
		{
			ProjectThreat(P);
		}

		// 1. Target speed: follow gap to lead car, parked cars/props blocking lane, and rider/pacers.
		for (size_t I = 0; I < Cars.size(); ++I)
		{
			FCar& C = Cars[I];
			if (C.AvenueIdx < 0 || C.AvenueIdx >= static_cast<int>(Avenues.size()))
			{
				continue;
			}
			const FAvenue& Ave = Avenues[C.AvenueIdx];
			double Target = C.BaseSpeedMps;
			bool bRiderStop = false;
			bool bObsStop = false;

			// 1a. Car-to-car spacing (same avenue, same direction/lane).
			for (size_t J = 0; J < Cars.size(); ++J)
			{
				if (I == J)
				{
					continue;
				}
				const FCar& Lead = Cars[J];
				if (Lead.AvenueIdx != C.AvenueIdx || Lead.Dir != C.Dir)
				{
					continue;
				}
				const double Ahead = (Lead.S - C.S) * static_cast<double>(C.Dir);
				if (Ahead > 0.0 && Ahead < CarSlowGapM)
				{
					const double Factor = Clamp01((Ahead - CarFollowGapM) / std::max(0.1, CarSlowGapM - CarFollowGapM));
					Target = std::min(Target, Lead.EffectiveSpeedMps * Factor);
				}
			}

			// 1b. Parked cars & props that intrude into this car's lane envelope.
			const double ObsWindow = CarSlowGapM;
			const auto ObsBegin =
			    std::lower_bound(Ave.Obstacles.begin(), Ave.Obstacles.end(), C.S - ObsWindow,
			                     [](const FCorridorObstacle& O, double Val) { return O.S < Val; });
			for (auto It = ObsBegin; It != Ave.Obstacles.end() && It->S <= C.S + ObsWindow; ++It)
			{
				if (!ObstacleBlocksLane(*It, C.LaneOffsetM))
				{
					continue;
				}
				const double Ahead = (It->S - C.S) * static_cast<double>(C.Dir);
				const double StopDist = CarHalfLengthM + It->HalfAlongM + ObsStopExtraM;
				if (Ahead >= -CarHalfLengthM && Ahead < StopDist + 16.0)
				{
					const double Factor = Clamp01((Ahead - StopDist) / 16.0);
					Target = std::min(Target, C.BaseSpeedMps * Factor);
					if (Factor < 0.05)
					{
						bObsStop = true;
					}
				}
			}

			// 1c. Rider & pacer yield/stop clearance (never drive through or crowd cyclists).
			for (const FThreat& T : Threats)
			{
				if (T.AvenueIdx != C.AvenueIdx)
				{
					continue;
				}
				if (std::abs(T.Off - C.LaneOffsetM) > RiderBlockLatM)
				{
					continue;
				}
				const double Ahead = (T.S - C.S) * static_cast<double>(C.Dir);
				if (Ahead >= -4.0 && Ahead < RiderYieldDistM)
				{
					const double Factor =
					    Clamp01((Ahead - RiderStopGapM) / std::max(0.1, RiderYieldDistM - RiderStopGapM));
					Target = std::min(Target, C.BaseSpeedMps * Factor);
					bRiderStop = true;
				}
			}

			C.bStoppedForRider = bRiderStop && Target < 0.5;
			C.bStoppedForObstacle = bObsStop && Target < 0.5;
			const double Response = (Target < C.EffectiveSpeedMps) ? 5.5 : 2.5;
			C.EffectiveSpeedMps += (Target - C.EffectiveSpeedMps) * std::min(1.0, Dt * Response);
			if (C.EffectiveSpeedMps < 0.01 && Target <= 0.01)
			{
				C.EffectiveSpeedMps = 0.0;
			}
		}

		// 2. Integrate position with hard car-to-car gap clamp and out-of-sight end wrapping.
		const double SafeWrapDist = Quality.CullExitM + 15.0;
		for (size_t I = 0; I < Cars.size(); ++I)
		{
			FCar& C = Cars[I];
			if (C.AvenueIdx < 0 || C.AvenueIdx >= static_cast<int>(Avenues.size()))
			{
				continue;
			}
			const FAvenue& Ave = Avenues[C.AvenueIdx];
			const double MinS = EndMarginM;
			const double MaxS = std::max(MinS + 10.0, Ave.Corridor.Length() - EndMarginM);

			double Move = C.EffectiveSpeedMps * Dt;
			// Hard clamp: never creep closer than CarHardGapM behind another car in the same lane.
			for (size_t J = 0; J < Cars.size(); ++J)
			{
				if (I == J)
				{
					continue;
				}
				const FCar& Lead = Cars[J];
				if (Lead.AvenueIdx != C.AvenueIdx || Lead.Dir != C.Dir)
				{
					continue;
				}
				const double Ahead = (Lead.S - C.S) * static_cast<double>(C.Dir);
				if (Ahead > 0.0 && Ahead - Move < CarHardGapM)
				{
					Move = std::max(0.0, Ahead - CarHardGapM);
					C.EffectiveSpeedMps = std::min(C.EffectiveSpeedMps, Move / std::max(1e-4, Dt));
				}
			}

			// Hard clamp: never creep through a lane-blocking parked car or prop.
			for (const FCorridorObstacle& O : Ave.Obstacles)
			{
				if (!ObstacleBlocksLane(O, C.LaneOffsetM))
				{
					continue;
				}
				const double Ahead = (O.S - C.S) * static_cast<double>(C.Dir);
				const double HardStop = CarHalfLengthM + O.HalfAlongM + 1.0;
				if (Ahead > 0.0 && Ahead - Move < HardStop)
				{
					Move = std::max(0.0, Ahead - HardStop);
					C.EffectiveSpeedMps = std::min(C.EffectiveSpeedMps, Move / std::max(1e-4, Dt));
					C.bStoppedForObstacle = true;
				}
			}

			// Hard clamp: never creep into the rider or a pacer in the lane.
			for (const FThreat& T : Threats)
			{
				if (T.AvenueIdx != C.AvenueIdx || std::abs(T.Off - C.LaneOffsetM) > RiderBlockLatM)
				{
					continue;
				}
				const double Ahead = (T.S - C.S) * static_cast<double>(C.Dir);
				if (Ahead > 0.0 && Ahead - Move < RiderStopGapM - 1.0)
				{
					Move = std::max(0.0, Ahead - (RiderStopGapM - 1.0));
					C.EffectiveSpeedMps = std::min(C.EffectiveSpeedMps, Move / std::max(1e-4, Dt));
					C.bStoppedForRider = true;
				}
			}

			C.S += Move * static_cast<double>(C.Dir);
			C.DistanceM += Move;

			if (C.S > MaxS)
			{
				const FPoint3 LeavePos = Ave.Corridor.PointAt(MaxS, C.LaneOffsetM);
				const FPoint3 EnterPos = Ave.Corridor.PointAt(MinS, C.LaneOffsetM);
				if (DistXY(LeavePos, RiderPos) > SafeWrapDist && DistXY(EnterPos, RiderPos) > SafeWrapDist &&
				    IsSpawnClear(C.AvenueIdx, MinS, C.Dir, I))
				{
					C.S = MinS;
				}
				else
				{
					// End is within view or entry occupied: hold at end or swap into clear opposite lane out of sight.
					const double OppLane = -LaneOffsetM;
					if (DistXY(LeavePos, RiderPos) > SafeWrapDist && IsSpawnClear(C.AvenueIdx, MaxS, -1, I))
					{
						C.S = MaxS;
						C.Dir = -1;
						C.LaneOffsetM = OppLane;
					}
					else
					{
						C.S = MaxS;
						C.EffectiveSpeedMps = 0.0;
					}
				}
			}
			else if (C.S < MinS)
			{
				const FPoint3 LeavePos = Ave.Corridor.PointAt(MinS, C.LaneOffsetM);
				const FPoint3 EnterPos = Ave.Corridor.PointAt(MaxS, C.LaneOffsetM);
				if (DistXY(LeavePos, RiderPos) > SafeWrapDist && DistXY(EnterPos, RiderPos) > SafeWrapDist &&
				    IsSpawnClear(C.AvenueIdx, MaxS, C.Dir, I))
				{
					C.S = MaxS;
				}
				else
				{
					const double OppLane = LaneOffsetM;
					if (DistXY(LeavePos, RiderPos) > SafeWrapDist && IsSpawnClear(C.AvenueIdx, MinS, 1, I))
					{
						C.S = MinS;
						C.Dir = 1;
						C.LaneOffsetM = OppLane;
					}
					else
					{
						C.S = MinS;
						C.EffectiveSpeedMps = 0.0;
					}
				}
			}
		}
	}

	// Returns the current world position, yaw and road-grade pitch (degrees) for a car.
	FCarPose PoseOf(const FCar& C) const
	{
		if (C.AvenueIdx < 0 || C.AvenueIdx >= static_cast<int>(Avenues.size()))
		{
			return {};
		}
		const FCorridor& Corr = Avenues[C.AvenueIdx].Corridor;
		const double Lane = LaneOf(C);
		const FPoint3 Pos = Corr.PointAt(C.S, Lane);
		const double YawDeg = Corr.TangentYawDeg(C.S, C.Dir);
		const double S0 = std::max(0.0, C.S - 2.0);
		const double S1 = std::min(Corr.Length(), C.S + 2.0);
		double PitchDeg = 0.0;
		if (S1 - S0 > 0.5)
		{
			const double Z0 = Corr.SampleAt(S0).SurfaceZ;
			const double Z1 = Corr.SampleAt(S1).SurfaceZ;
			const double Dz = (Z1 - Z0) * static_cast<double>(C.Dir);
			PitchDeg = std::atan2(Dz, S1 - S0) * (180.0 / 3.14159265358979323846);
		}
		return {Pos, YawDeg, PitchDeg};
	}

	// Selects nearest cars within CullEnterM (retaining already-visible cars out to CullExitM).
	std::vector<int> SelectVisible(const FPoint3& RiderPos, const std::vector<int>& CurrentlyActive, int MaxCount) const
	{
		struct FCand
		{
			int Idx = 0;
			double DistSq = 0.0;
		};
		std::vector<FCand> Cands;
		const double EnterSq = Quality.CullEnterM * Quality.CullEnterM;
		const double ExitSq = Quality.CullExitM * Quality.CullExitM;
		for (int I = 0; I < static_cast<int>(Cars.size()); ++I)
		{
			const FCar& C = Cars[I];
			if (C.AvenueIdx < 0 || C.AvenueIdx >= static_cast<int>(Avenues.size()))
			{
				continue;
			}
			const FPoint3 P = Avenues[C.AvenueIdx].Corridor.PointAt(C.S, C.LaneOffsetM);
			const double Dx = P.X - RiderPos.X;
			const double Dy = P.Y - RiderPos.Y;
			const double D2 = Dx * Dx + Dy * Dy;
			const bool bWasActive =
			    std::find(CurrentlyActive.begin(), CurrentlyActive.end(), C.Id) != CurrentlyActive.end();
			if (D2 <= (bWasActive ? ExitSq : EnterSq))
			{
				Cands.push_back({I, D2});
			}
		}
		std::sort(Cands.begin(), Cands.end(), [](const FCand& A, const FCand& B) { return A.DistSq < B.DistSq; });
		std::vector<int> Out;
		const int Limit = std::min(MaxCount, static_cast<int>(Cands.size()));
		Out.reserve(Limit);
		for (int K = 0; K < Limit; ++K)
		{
			Out.push_back(Cands[K].Idx);
		}
		return Out;
	}

	static bool ObstacleBlocksLane(const FCorridorObstacle& O, double LaneOffM)
	{
		return std::abs(O.OffsetM - LaneOffM) < (CarHalfWidthM + O.HalfAcrossM + ObsBlockMarginM);
	}

private:
	bool AddObstacle(uint64_t SourceKey, double X, double Y, double Z, double HalfAlongM, double HalfAcrossM,
	                 bool bParkedCar)
	{
		if (!bInitialized)
		{
			return false;
		}
		for (const FObstacle& O : RawObstacles)
		{
			if (O.bParkedCar == bParkedCar && std::abs(O.X - X) < 0.5 && std::abs(O.Y - Y) < 0.5)
			{
				return false;
			}
		}
		RawObstacles.push_back({SourceKey, X, Y, Z, HalfAlongM, HalfAcrossM, bParkedCar});
		return true;
	}

	template <typename TItem>
	static double InterpolateUpperZ(const std::vector<TItem>& AllItems, size_t StartIdx, size_t EndIdx,
	                                const std::vector<TItem>& NegSide, const std::vector<TItem>& PosSide, double A)
	{
		if (!NegSide.empty() && !PosSide.empty())
		{
			const double Zn = InterpolateRunZ(NegSide, 0, NegSide.size() - 1, A);
			const double Zp = InterpolateRunZ(PosSide, 0, PosSide.size() - 1, A);
			return std::max(Zn, Zp);
		}
		return InterpolateRunZ(AllItems, StartIdx, EndIdx, A);
	}

	template <typename TItem>
	static double InterpolateRunZ(const std::vector<TItem>& Items, size_t StartIdx, size_t EndIdx, double A)
	{
		if (A <= Items[StartIdx].A)
		{
			return Items[StartIdx].Z;
		}
		if (A >= Items[EndIdx].A)
		{
			return Items[EndIdx].Z;
		}
		for (size_t I = StartIdx; I < EndIdx; ++I)
		{
			const double A0 = Items[I].A;
			const double A1 = Items[I + 1].A;
			if (A >= A0 && A <= A1)
			{
				const double T = (A1 - A0) > 1e-6 ? Clamp01((A - A0) / (A1 - A0)) : 0.0;
				return Items[I].Z + (Items[I + 1].Z - Items[I].Z) * T;
			}
		}
		return Items[EndIdx].Z;
	}

	bool SegmentCrossesAtGradeRoad(double CenterB, double A0, double A1, double AveZ) const
	{
		const double LoA = std::min(A0, A1);
		const double HiA = std::max(A0, A1);
		const double ClearSq = RoadCrossClearM * RoadCrossClearM;
		for (const FPoint3& P : RiddenPoints)
		{
			if (std::abs(P.Z - AveZ) >= OverpassMinLiftM)
			{
				continue;
			}
			double Pa = 0.0, Pb = 0.0;
			Frame.ToLocal(P.X, P.Y, Pa, Pb);
			const double ClampedA = std::clamp(Pa, LoA, HiA);
			const double Da = Pa - ClampedA;
			const double Db = Pb - CenterB;
			if (Da * Da + Db * Db < ClearSq)
			{
				return true;
			}
		}
		return false;
	}

	bool IsSpawnClear(int AveIdx, double S, int Dir, size_t IgnoreIdx = std::numeric_limits<size_t>::max()) const
	{
		const FAvenue& Ave = Avenues[AveIdx];
		const double Lane = (Dir >= 0 ? 1.0 : -1.0) * LaneOffsetM;
		for (size_t I = 0; I < Cars.size(); ++I)
		{
			if (I == IgnoreIdx)
			{
				continue;
			}
			const FCar& C = Cars[I];
			if (C.AvenueIdx == AveIdx && C.Dir == Dir && std::abs(C.S - S) < CarFollowGapM + 2.0)
			{
				return false;
			}
		}
		for (const FCorridorObstacle& O : Ave.Obstacles)
		{
			if (ObstacleBlocksLane(O, Lane) && std::abs(O.S - S) < CarHalfLengthM + O.HalfAlongM + ObsStopExtraM)
			{
				return false;
			}
		}
		return true;
	}

	void PopulateAvenue(int AveIdx, bool bForceAtLeastOne)
	{
		if (AveIdx < 0 || AveIdx >= static_cast<int>(Avenues.size()))
		{
			return;
		}
		const FAvenue& Ave = Avenues[AveIdx];
		const double MinS = EndMarginM;
		const double MaxS = std::max(MinS + 20.0, Ave.Corridor.Length() - EndMarginM);
		const double Usable = MaxS - MinS;
		if (Usable < 30.0)
		{
			return;
		}
		const int BaseCount =
		    std::max(bForceAtLeastOne ? 2 : 1, static_cast<int>(std::round(Usable / Quality.CarStrideM)));
		// Cap sparse traffic per individual segment so avenues never look congested.
		const int Count = std::min(BaseCount, 6);
		const uint32_t AveSeed = static_cast<uint32_t>(HashU32(static_cast<uint32_t>(Ave.Key & 0xFFFFFFFFLL)));
		for (int K = 0; K < Count; ++K)
		{
			const uint32_t Seed = AveSeed ^ static_cast<uint32_t>(K * 193 + 37);
			const int Dir = (K % 2 == 0) ? 1 : -1;
			const double CandS =
			    std::clamp(MinS + (static_cast<double>(K) + 0.15 + 0.70 * Hash01(Seed, 17)) * (Usable / Count), MinS,
			               MaxS);
			if (!IsSpawnClear(AveIdx, CandS, Dir))
			{
				continue;
			}
			FCar C;
			C.Id = NextCarId++;
			C.AvenueIdx = AveIdx;
			C.AvenueKey = Ave.Key;
			C.ArchetypeIdx = SelectCarType(Seed + 11U);
			C.StyleSeed = static_cast<int>(HashU32(Seed + 23U));
			C.Dir = Dir;
			C.S = CandS;
			C.LaneOffsetM = (Dir >= 0 ? 1.0 : -1.0) * LaneOffsetM;
			C.BaseSpeedMps = CarSpeedMinMps + (CarSpeedMaxMps - CarSpeedMinMps) * Hash01(Seed, 31);
			C.EffectiveSpeedMps = C.BaseSpeedMps;
			C.DistanceM = Hash01(Seed, 43) * 20.0;
			Cars.push_back(C);
		}
	}

	FGridFrame Frame;
	FQualityConfig Quality;
	std::vector<FPoint3> RiddenPoints;
	std::vector<FObstacle> RawObstacles;
	std::vector<FAvenue> Avenues;
	std::vector<FCar> Cars;
	int NextCarId = 1;
	bool bInitialized = false;
};

} // namespace Veloverse::Traffic
