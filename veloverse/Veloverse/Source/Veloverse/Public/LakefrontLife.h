// Ambient walkers, standing spectators and cyclists along Harbour Isle's lakefront promenade.
// Built dynamically from DA_RideTrack's road network (URB_E -> QUAY -> URB_W) and streamed world
// props (benches, trash cans, bollards, lamps) — no hardcoded coordinates. Plain C++20 with no
// engine types, in metres, tested by tests/lakefront_life_test.cpp.
#pragma once

#include "RouteGraph.h"

#include <algorithm>
#include <cmath>
#include <cstdint>
#include <optional>
#include <string>
#include <utility>
#include <vector>

namespace Veloverse::Lakefront
{
// Promenade cross-section, metres from road centreline on the water side (make_features.py):
// road ends at 1.75 m, concrete slabs run 1.70..7.40 m, lamps at 2.50 m, overlook bollards at
// 3.00 m, lake-side benches & trash cans at 3.80 m, first step down at 7.40 m.
inline constexpr double RoadHalfM = 1.75;
inline constexpr double SlabInnerM = 1.70;
inline constexpr double SlabOuterM = 7.40;
inline constexpr double RoadClearMinM = 2.15;
inline constexpr double EdgeClearMaxM = 6.95;

inline constexpr double WalkInnerOffsetM = 3.08;     // +S walkers & inner half of pairs
inline constexpr double WalkPairOuterOffsetM = 3.88; // shared middle strip for side-by-side pairs
inline constexpr double WalkOuterOffsetM = 4.68;     // -S walkers & inner half of -S pairs
inline constexpr double StandingOffsetM = 3.80;      // beside benches, facing the water
inline constexpr double BikeFwdOffsetM = 5.75;       // +S cyclists
inline constexpr double BikeRevOffsetM = 6.65;       // -S cyclists
inline constexpr double BollardBypassOffsetM = 2.20; // slips road-side of 3.00 m overlook bollards

inline constexpr double PairBehindM = 1.15;      // single-file trail spacing when folding past props
inline constexpr double PairRampM = 5.5;         // cosine transition length for folding/unfolding
inline constexpr double PairMeetHalfM = 9.0;     // oncoming pairs begin folding inside this S gap
inline constexpr double EndMarginM = 16.0;       // stay inside outer junction mouths (URB_E / URB_W)
// Walking groups heading the same way never come closer than GroupGapM along the path: a faster
// group stops gaining at GroupHoldGapM and settles about GroupEaseGapM behind.
inline constexpr double GroupGapM = 12.0;
inline constexpr double GroupHoldGapM = 13.0;
inline constexpr double GroupEaseGapM = 22.0;
inline constexpr int MaxGroupSize = 3;
inline constexpr double TrioLagM = 0.45;          // third walker's slight lag, so three never march abreast
inline constexpr double SitterSpacingM = 150.0;   // between seated people
inline constexpr double StandingSpacingM = 36.0;  // between people standing by benches
inline constexpr double SitterBypassOffsetM = 5.10; // -S lane swings water-side of a sitter's feet
inline constexpr double CyclistFollowGapM = 3.0; // min centre-to-centre gap, same-lane cyclists
inline constexpr double CyclistSlowGapM = 6.2;

inline constexpr double WalkerPaceMinMps = 0.95;
inline constexpr double WalkerPaceMaxMps = 1.60;
inline constexpr double CyclistSpeedMinMps = 3.6;
inline constexpr double CyclistSpeedMaxMps = 6.8;

inline constexpr double SampleStepM = 2.0;
inline constexpr double SlabOffsetAboveNetM = 0.04; // NetPoints are 6 cm below tarmac; slabs 2 cm below
inline constexpr double WalkerBasePeriodS = 1.13;
inline constexpr double WalkerBaseSpeedMps = 1.10;
inline constexpr double OutfitLookAheadS = 25.0;  // a walker comes into view about this long before passing
inline constexpr double OutfitLaterCostMps = 1.0; // a later meeting counts as this much farther per second

enum class EAgentKind : uint8_t
{
	Walker,
	Standing,
	Cyclist,
	Sitting,
};

enum class EPropKind : uint8_t
{
	Bench,
	Trashcan,
	Bollard,
	Lamp,
};

struct FQualityConfig
{
	int Tier = 1; // 0 Low, 1 Medium, 2+ High/Epic
	int MaxVisibleWalkers = 8;
	int MaxVisibleCyclists = 6;
	double CullEnterM = 145.0;
	double CullExitM = 165.0;
	double ShadowDistM = 55.0;
	double WalkerStrideM = 116.0; // corridor length per walking group
	double CyclistStrideM = 155.0;
};

inline FQualityConfig QualityConfig(int OverallQuality)
{
	if (OverallQuality <= 0)
	{
		return {0, 4, 2, 95.0, 112.0, 0.0, 220.0, 340.0};
	}
	if (OverallQuality == 1)
	{
		return {1, 8, 6, 145.0, 165.0, 55.0, 116.0, 155.0};
	}
	return {2, 12, 10, 185.0, 205.0, 70.0, 92.0, 115.0};
}

struct FSample
{
	FPoint3 Pos;
	double Tx = 1.0, Ty = 0.0; // unit forward tangent in XY
	double S = 0.0;            // cumulative arc length in metres
	double SurfaceZ = 0.0;     // promenade slab Z (initialised from road Z + SlabOffsetAboveNetM)
	bool bSurfaceConfirmed = false;
};

struct FPropObstacle
{
	EPropKind Kind = EPropKind::Bench;
	uint64_t SourceKey = 0; // lets streaming unload remove only that component's obstacles
	double S = 0.0;
	double OffsetM = 0.0; // signed distance toward water side
	double HalfAlongM = 1.60;
	double HalfAcrossM = 0.55;
	FPoint3 Pivot;           // world position of the instance (benches: where to seat someone)
	double FaceYawDeg = 0.0; // the way its front looks
	bool bSeat = false;      // a lake-side bench someone can sit on, facing the water
};

struct FStandingSpot
{
	uint64_t SourceKey = 0;
	double S = 0.0;
	double OffsetM = StandingOffsetM;
	double YawOffsetDeg = 0.0; // small natural variation off dead-square to water
};

struct FWorldPose
{
	FPoint3 Pos;
	double YawDeg = 0.0;
};

struct FAgent
{
	int Id = 0;
	EAgentKind Kind = EAgentKind::Walker;
	int GroupId = -1;
	int OutfitIdx = 0; // 0..3 for walkers/standing/sitting
	int StyleSeed = 0; // deterministic kit/bike/body mix for cyclists
	int Dir = 1;       // +1 along +S, -1 along -S (0 for Standing and Sitting)
	int GroupSize = 1; // walkers in this group, 1..MaxGroupSize
	int Rank = 0;      // 0 leads the group; 1 and 2 keep beside or behind it
	int LeaderIdx = -1;

	double S = 0.0;
	double BaseOffsetM = WalkInnerOffsetM;
	double CurrentOffsetM = WalkInnerOffsetM;
	double BaseSpeedMps = 1.2;
	double EffectiveSpeedMps = 1.2;
	double DistanceM = 0.0;    // monotonic travel distance for wheel/crank phase
	double StrideClockS = 0.0; // monotonic walk phase clock (seconds scaled by pace)
	double Fold = 0.0;         // 0 side-by-side .. 1 single-file behind leader
	FPoint3 Seat;              // Sitting: the bench instance's pivot
	double FaceYawDeg = 0.0;   // Sitting: the way the bench faces
	double LookYawDeg = 0.0;   // standing facing variation
	bool bOutOfBounds = false;
};

// Deterministic 32-bit hash for reproducible mixes without global RNG state.
inline uint32_t HashU32(uint32_t X)
{
	X ^= X >> 16;
	X *= 0x7feb352dU;
	X ^= X >> 15;
	X *= 0x846ca68bU;
	X ^= X >> 16;
	return X;
}

inline double Hash01(uint32_t Seed, uint32_t Salt = 0)
{
	return static_cast<double>(HashU32(Seed ^ (Salt * 0x9e3779b9U))) / 4294967296.0;
}

inline double Clamp01(double V) { return std::clamp(V, 0.0, 1.0); }

inline double Smooth01(double T)
{
	T = Clamp01(T);
	return T * T * (3.0 - 2.0 * T);
}

inline double NormalizeDeg(double Deg)
{
	Deg = std::fmod(Deg + 180.0, 360.0);
	if (Deg < 0.0)
	{
		Deg += 360.0;
	}
	return Deg - 180.0;
}

inline bool IsLakefrontNode(const std::string& Id)
{
	return Id == "QUAY" || Id == "URB_W" || Id == "URB_E";
}

inline bool IsLakefrontRoad(const FNetRoad& Road)
{
	return IsLakefrontNode(Road.A) && IsLakefrontNode(Road.B) && Road.Points.size() >= 20;
}

inline double DistXY(const FPoint3& A, const FPoint3& B)
{
	return std::hypot(B.X - A.X, B.Y - A.Y);
}

// Builds a single stitched polyline across contiguous lakefront roads (URB_E -> QUAY -> URB_W),
// bridged seamlessly through any NetTurn connector at QUAY (or straight across the short mouth gap).
// Returns empty if no lakefront road exists in Net (e.g. small test levels).
inline std::vector<FPoint3> ExtractStitchedPath(const FRoadNetwork& Net)
{
	std::vector<int> LakeRoads;
	for (int I = 0; I < static_cast<int>(Net.Roads.size()); ++I)
	{
		if (IsLakefrontRoad(Net.Roads[I]))
		{
			LakeRoads.push_back(I);
		}
	}
	if (LakeRoads.empty())
	{
		return {};
	}

	auto AppendDedup = [](std::vector<FPoint3>& Dst, const std::vector<FPoint3>& Src, bool bReverse)
	{
		const size_t N = Src.size();
		for (size_t K = 0; K < N; ++K)
		{
			const FPoint3& P = bReverse ? Src[N - 1 - K] : Src[K];
			if (Dst.empty() || DistXY(Dst.back(), P) > 0.25)
			{
				Dst.push_back(P);
			}
		}
	};

	auto FindConnector = [&](int FromIdx, bool bFromB, int ToIdx, bool bToA) -> std::vector<FPoint3>
	{
		for (const FNetTurn& T : Net.Turns)
		{
			if (T.From == FromIdx && T.bFromB == bFromB && T.To == ToIdx && T.bToA == bToA)
			{
				return T.Points;
			}
			if (T.From == ToIdx && T.bFromB == !bToA && T.To == FromIdx && T.bToA == !bFromB)
			{
				std::vector<FPoint3> Rev = T.Points;
				std::reverse(Rev.begin(), Rev.end());
				return Rev;
			}
		}
		return {};
	};

	// Order canonically from URB_E -> QUAY -> URB_W when both halves exist.
	int EastToQuay = -1;
	bool bEastFwd = true;
	int QuayToWest = -1;
	bool bWestFwd = true;
	for (int Idx : LakeRoads)
	{
		const FNetRoad& R = Net.Roads[Idx];
		if ((R.A == "URB_E" && R.B == "QUAY") || (R.A == "QUAY" && R.B == "URB_E"))
		{
			EastToQuay = Idx;
			bEastFwd = (R.A == "URB_E");
		}
		else if ((R.A == "QUAY" && R.B == "URB_W") || (R.A == "URB_W" && R.B == "QUAY"))
		{
			QuayToWest = Idx;
			bWestFwd = (R.A == "QUAY");
		}
	}

	std::vector<FPoint3> Raw;
	if (EastToQuay >= 0 && QuayToWest >= 0)
	{
		AppendDedup(Raw, Net.Roads[EastToQuay].Points, !bEastFwd);
		const std::vector<FPoint3> Conn = FindConnector(EastToQuay, bEastFwd, QuayToWest, bWestFwd);
		AppendDedup(Raw, Conn, false);
		AppendDedup(Raw, Net.Roads[QuayToWest].Points, !bWestFwd);
		return Raw;
	}
	if (EastToQuay >= 0)
	{
		AppendDedup(Raw, Net.Roads[EastToQuay].Points, !bEastFwd);
		return Raw;
	}
	if (QuayToWest >= 0)
	{
		AppendDedup(Raw, Net.Roads[QuayToWest].Points, !bWestFwd);
		return Raw;
	}
	AppendDedup(Raw, Net.Roads[LakeRoads[0]].Points, false);
	return Raw;
}

class FCorridor
{
public:
	bool Build(const std::vector<FPoint3>& RawPoints, double StepM = SampleStepM)
	{
		Samples.clear();
		TotalLenM = 0.0;
		if (RawPoints.size() < 2)
		{
			return false;
		}
		std::vector<double> Cum;
		Cum.reserve(RawPoints.size());
		Cum.push_back(0.0);
		for (size_t I = 1; I < RawPoints.size(); ++I)
		{
			Cum.push_back(Cum.back() + DistXY(RawPoints[I - 1], RawPoints[I]));
		}
		const double Len = Cum.back();
		if (Len < 40.0)
		{
			return false;
		}
		Step = std::max(0.5, StepM);
		const size_t Count = static_cast<size_t>(std::floor(Len / Step)) + 1;
		Samples.reserve(Count + 1);
		size_t Cursor = 0;
		for (size_t I = 0; I < Count; ++I)
		{
			const double S = static_cast<double>(I) * Step;
			while (Cursor + 2 < RawPoints.size() && Cum[Cursor + 1] < S)
			{
				++Cursor;
			}
			const double SegLen = std::max(1e-6, Cum[Cursor + 1] - Cum[Cursor]);
			const double T = std::clamp((S - Cum[Cursor]) / SegLen, 0.0, 1.0);
			const FPoint3& A = RawPoints[Cursor];
			const FPoint3& B = RawPoints[Cursor + 1];
			FSample Out;
			Out.Pos = {A.X + (B.X - A.X) * T, A.Y + (B.Y - A.Y) * T, A.Z + (B.Z - A.Z) * T};
			Out.S = S;
			Out.SurfaceZ = Out.Pos.Z + SlabOffsetAboveNetM;
			Samples.push_back(Out);
		}
		if (Len - Samples.back().S > 0.25)
		{
			FSample Tail;
			Tail.Pos = RawPoints.back();
			Tail.S = Len;
			Tail.SurfaceZ = Tail.Pos.Z + SlabOffsetAboveNetM;
			Samples.push_back(Tail);
		}
		TotalLenM = Samples.back().S;
		ComputeTangents();
		return true;
	}

	bool Valid() const { return Samples.size() >= 2 && TotalLenM >= 40.0; }
	double Length() const { return TotalLenM; }
	double WaterSide() const { return Side; }
	void SetWaterSide(double InSide) { Side = (InSide >= 0.0) ? 1.0 : -1.0; }
	const std::vector<FSample>& GetSamples() const { return Samples; }
	std::vector<FSample>& MutableSamples() { return Samples; }

	// Interpolates road centreline, tangent and promenade slab height at arc length S.
	FSample SampleAt(double S) const
	{
		if (Samples.empty())
		{
			return {};
		}
		if (S <= 0.0)
		{
			return Samples.front();
		}
		if (S >= TotalLenM)
		{
			return Samples.back();
		}
		const size_t Guess = std::min(static_cast<size_t>(S / Step), Samples.size() - 2);
		size_t I = Guess;
		while (I + 1 < Samples.size() && Samples[I + 1].S < S)
		{
			++I;
		}
		while (I > 0 && Samples[I].S > S)
		{
			--I;
		}
		const FSample& A = Samples[I];
		const FSample& B = Samples[I + 1];
		const double Seg = std::max(1e-6, B.S - A.S);
		const double T = std::clamp((S - A.S) / Seg, 0.0, 1.0);
		FSample Out;
		Out.Pos = {A.Pos.X + (B.Pos.X - A.Pos.X) * T, A.Pos.Y + (B.Pos.Y - A.Pos.Y) * T,
		           A.Pos.Z + (B.Pos.Z - A.Pos.Z) * T};
		double Tx = A.Tx + (B.Tx - A.Tx) * T;
		double Ty = A.Ty + (B.Ty - A.Ty) * T;
		const double Norm = std::hypot(Tx, Ty);
		if (Norm > 1e-6)
		{
			Tx /= Norm;
			Ty /= Norm;
		}
		Out.Tx = Tx;
		Out.Ty = Ty;
		Out.S = S;
		Out.SurfaceZ = A.SurfaceZ + (B.SurfaceZ - A.SurfaceZ) * T;
		Out.bSurfaceConfirmed = A.bSurfaceConfirmed && B.bSurfaceConfirmed;
		return Out;
	}

	// Converts (S, WaterOffsetM) into world XY + promenade slab Z.
	FPoint3 PointAt(double S, double WaterOffsetM) const
	{
		const FSample P = SampleAt(S);
		// UE XY right vector is (-Ty, Tx); multiply by WaterSide (+1 right, -1 left).
		const double Rx = -P.Ty * Side;
		const double Ry = P.Tx * Side;
		return {P.Pos.X + Rx * WaterOffsetM, P.Pos.Y + Ry * WaterOffsetM, P.SurfaceZ};
	}

	// World yaw (degrees) facing out toward the water at station S.
	double WaterYawDeg(double S) const
	{
		const FSample P = SampleAt(S);
		return std::atan2(P.Tx * Side, -P.Ty * Side) * (180.0 / 3.14159265358979323846);
	}

	// World yaw (degrees) along +S or -S tangent at station S.
	double TangentYawDeg(double S, int Dir) const
	{
		const FSample P = SampleAt(S);
		const double Sign = Dir >= 0 ? 1.0 : -1.0;
		return std::atan2(P.Ty * Sign, P.Tx * Sign) * (180.0 / 3.14159265358979323846);
	}

	// Projects a world XY position onto the corridor; returns false if farther than MaxDistM.
	bool Project(double X, double Y, double& OutS, double& OutWaterOffsetM, double MaxDistM = 20.0) const
	{
		if (Samples.size() < 2)
		{
			return false;
		}
		double BestDistSq = MaxDistM * MaxDistM;
		size_t BestI = 0;
		bool bFound = false;
		// Coarse stride search, then refine locally for speed on 1,800-sample corridors.
		const size_t Stride = std::max<size_t>(1, Samples.size() / 128);
		for (size_t I = 0; I < Samples.size(); I += Stride)
		{
			const double Dx = X - Samples[I].Pos.X;
			const double Dy = Y - Samples[I].Pos.Y;
			const double D2 = Dx * Dx + Dy * Dy;
			if (D2 < BestDistSq + 400.0)
			{
				if (!bFound || D2 < BestDistSq)
				{
					BestDistSq = D2;
					BestI = I;
					bFound = true;
				}
			}
		}
		if (!bFound)
		{
			return false;
		}
		const size_t Lo = BestI > Stride ? BestI - Stride : 0;
		const size_t Hi = std::min(Samples.size() - 1, BestI + Stride);
		double ExactSq = MaxDistM * MaxDistM;
		bool bExact = false;
		double BestS = 0.0;
		double BestOff = 0.0;
		for (size_t I = Lo; I + 1 <= Hi; ++I)
		{
			const FSample& A = Samples[I];
			const FSample& B = Samples[I + 1];
			const double Abx = B.Pos.X - A.Pos.X;
			const double Aby = B.Pos.Y - A.Pos.Y;
			const double Ab2 = Abx * Abx + Aby * Aby;
			const double T = Ab2 > 1e-9 ? std::clamp(((X - A.Pos.X) * Abx + (Y - A.Pos.Y) * Aby) / Ab2, 0.0, 1.0) : 0.0;
			const double Px = A.Pos.X + Abx * T;
			const double Py = A.Pos.Y + Aby * T;
			const double Dx = X - Px;
			const double Dy = Y - Py;
			const double D2 = Dx * Dx + Dy * Dy;
			if (D2 <= ExactSq)
			{
				ExactSq = D2;
				bExact = true;
				BestS = A.S + (B.S - A.S) * T;
				const double Len = std::sqrt(std::max(1e-9, Ab2));
				const double Rx = -(Aby / Len) * Side;
				const double Ry = (Abx / Len) * Side;
				BestOff = Dx * Rx + Dy * Ry;
			}
		}
		if (!bExact)
		{
			return false;
		}
		OutS = BestS;
		OutWaterOffsetM = BestOff;
		return true;
	}

private:
	void ComputeTangents()
	{
		const size_t N = Samples.size();
		for (size_t I = 0; I < N; ++I)
		{
			// 8 m chord smooths out minor quantization while preserving road curves.
			const size_t A = I >= 2 ? I - 2 : 0;
			const size_t B = std::min(N - 1, I + 2);
			double Dx = Samples[B].Pos.X - Samples[A].Pos.X;
			double Dy = Samples[B].Pos.Y - Samples[A].Pos.Y;
			const double Norm = std::hypot(Dx, Dy);
			if (Norm > 1e-6)
			{
				Dx /= Norm;
				Dy /= Norm;
			}
			Samples[I].Tx = Dx;
			Samples[I].Ty = Dy;
		}
	}

	std::vector<FSample> Samples;
	double TotalLenM = 0.0;
	double Step = SampleStepM;
	double Side = -1.0;
};

// Pure simulation of lakefront walkers, standing spectators and cyclists.
class FSimulation
{
public:
	void Reset()
	{
		Corridor = {};
		Props.clear();
		StandingSpots.clear();
		SitSpots.clear();
		Agents.clear();
		Worn.clear();
		bPopulated = false;
	}

	bool Init(const FCorridor& InCorridor, const FQualityConfig& InQuality)
	{
		Reset();
		if (!InCorridor.Valid())
		{
			return false;
		}
		Corridor = InCorridor;
		Quality = InQuality;
		Populate();
		return true;
	}

	void SetQuality(const FQualityConfig& InQuality)
	{
		if (Quality.Tier == InQuality.Tier && bPopulated)
		{
			return;
		}
		Quality = InQuality;
		if (Corridor.Valid())
		{
			Populate();
		}
	}

	void SetWaterSide(double Side)
	{
		Corridor.SetWaterSide(Side);
	}

	bool Valid() const { return Corridor.Valid() && bPopulated; }
	const FCorridor& GetCorridor() const { return Corridor; }
	FCorridor& MutableCorridor() { return Corridor; }
	const FQualityConfig& GetQuality() const { return Quality; }
	const std::vector<FAgent>& GetAgents() const { return Agents; }
	const std::vector<FPropObstacle>& GetProps() const { return Props; }
	const std::vector<FStandingSpot>& GetStandingSpots() const { return StandingSpots; }
	const std::vector<FStandingSpot>& GetSitSpots() const { return SitSpots; }

	// Registers one discovered world prop; ignores anything outside the promenade band.
	// PivotZ and BenchYawDeg (the long axis) are only needed for benches people may sit on.
	bool AddProp(EPropKind Kind, uint64_t SourceKey, double X, double Y, double HalfAlongM, double HalfAcrossM,
	             double PivotZ = 0.0, std::optional<double> BenchYawDeg = std::nullopt)
	{
		if (!Corridor.Valid())
		{
			return false;
		}
		double S = 0.0, Off = 0.0;
		if (!Corridor.Project(X, Y, S, Off, 12.0))
		{
			return false;
		}
		// Only obstacles sitting on the water-side promenade [1.5, 7.6] m matter.
		if (Off < 1.5 || Off > 7.6)
		{
			return false;
		}
		// Deduplicate props reported twice across reloads/re-streaming.
		for (const FPropObstacle& P : Props)
		{
			if (P.Kind == Kind && std::abs(P.S - S) < 0.35 && std::abs(P.OffsetM - Off) < 0.35)
			{
				return false;
			}
		}
		// Keep Props sorted by S so per-frame folding & bypass queries only inspect nearby obstacles.
		const auto It = std::lower_bound(Props.begin(), Props.end(), S,
		                                 [](const FPropObstacle& P, double Val) { return P.S < Val; });
		FPropObstacle New{Kind, SourceKey, S, Off, HalfAlongM, HalfAcrossM, {X, Y, PivotZ}};
		if (Kind == EPropKind::Bench && BenchYawDeg)
		{
			// The bench is backless, so whoever sits takes the side that looks at the water.
			const double Water = Corridor.WaterYawDeg(S);
			double Face = NormalizeDeg(*BenchYawDeg + 90.0);
			if (std::abs(NormalizeDeg(Face - Water)) > 90.0)
			{
				Face = NormalizeDeg(Face + 180.0);
			}
			New.FaceYawDeg = Face;
			New.bSeat = std::abs(NormalizeDeg(Face - Water)) < 35.0;
		}
		Props.insert(It, New);
		return true;
	}

	void RemovePropsFromSource(uint64_t SourceKey)
	{
		const size_t Before = Props.size();
		Props.erase(std::remove_if(Props.begin(), Props.end(),
		                           [SourceKey](const FPropObstacle& P) { return P.SourceKey == SourceKey; }),
		            Props.end());
		if (Props.size() != Before)
		{
			RebuildStandingAgents();
		}
	}

	// Call after discovering a batch of props (or streaming in a cell) to refresh who sits on and
	// stands beside the lake-side benches. Whoever is seated on a bench that is still there stays.
	void RebuildStandingAgents()
	{
		std::vector<double> WasSeated;
		for (const FStandingSpot& Sit : SitSpots)
		{
			WasSeated.push_back(Sit.S);
		}
		StandingSpots.clear();
		SitSpots.clear();
		Agents.erase(std::remove_if(Agents.begin(), Agents.end(),
		                            [](const FAgent& A)
		                            { return A.Kind == EAgentKind::Standing || A.Kind == EAgentKind::Sitting; }),
		             Agents.end());
		if (!Corridor.Valid())
		{
			return;
		}
		const double MinS = EndMarginM + 10.0;
		const double MaxS = Corridor.Length() - EndMarginM - 10.0;
		if (MaxS <= MinS)
		{
			return;
		}
		// Lake-side benches (~3.8 m out from road centreline).
		std::vector<const FPropObstacle*> Benches;
		for (const FPropObstacle& P : Props)
		{
			if (P.Kind == EPropKind::Bench && P.OffsetM >= 3.2 && P.OffsetM <= 4.5 && P.S >= MinS && P.S <= MaxS)
			{
				Benches.push_back(&P);
			}
		}
		// Identity, pick and outfit come from each bench's own arc length (rounded to 0.5 m), so
		// streaming other benches in or out doesn't reshuffle them.
		auto KeyOf = [](const FPropObstacle& B)
		{ return static_cast<uint32_t>(std::max<long long>(0, std::llround(B.S * 2.0))); };

		std::vector<std::pair<double, const FPropObstacle*>> Seats;
		for (const FPropObstacle* B : Benches)
		{
			if (B->bSeat)
			{
				const bool bKept = std::any_of(WasSeated.begin(), WasSeated.end(),
				                               [B](double S) { return std::abs(S - B->S) < 0.5; });
				Seats.push_back({bKept ? -1.0 : Hash01(KeyOf(*B), 61), B});
			}
		}
		std::sort(Seats.begin(), Seats.end(), [](const auto& A, const auto& B) { return A.first < B.first; });
		auto Near = [](const std::vector<FStandingSpot>& Spots, double S, double Gap)
		{
			return std::any_of(Spots.begin(), Spots.end(),
			                   [S, Gap](const FStandingSpot& Spot) { return std::abs(Spot.S - S) < Gap; });
		};
		for (const auto& [Order, B] : Seats)
		{
			if (Near(SitSpots, B->S, SitterSpacingM))
			{
				continue;
			}
			const uint32_t Key = KeyOf(*B);
			SitSpots.push_back({B->SourceKey, B->S, B->OffsetM, 0.0});

			FAgent A;
			A.Id = 200000 + static_cast<int>(Key & 0x7FFFFFU);
			A.Kind = EAgentKind::Sitting;
			A.GroupId = A.Id;
			// Only the jacket (0) and jumper (3) wear trousers; the long skirt (1) and coat (2)
			// don't fold to a seat.
			A.OutfitIdx = HashU32(Key * 17U + 3U) % 2U == 0U ? 0 : 3;
			A.Dir = 0;
			A.S = B->S;
			A.BaseOffsetM = B->OffsetM;
			A.CurrentOffsetM = B->OffsetM;
			A.BaseSpeedMps = 0.0;
			A.EffectiveSpeedMps = 0.0;
			A.Seat = B->Pivot;
			A.FaceYawDeg = B->FaceYawDeg;
			Agents.push_back(A);
		}

		auto SpotClear = [&](double S, double Off) -> bool
		{
			if (S < MinS || S > MaxS || Off < RoadClearMinM + 0.3 || Off > EdgeClearMaxM - 0.3)
			{
				return false;
			}
			for (const FPropObstacle& P : Props)
			{
				if (std::abs(P.S - S) < P.HalfAlongM + 0.70 && std::abs(P.OffsetM - Off) < P.HalfAcrossM + 0.55)
				{
					return false;
				}
			}
			return !Near(StandingSpots, S, StandingSpacingM) && !Near(SitSpots, S, GroupGapM + 6.0);
		};
		std::sort(Benches.begin(), Benches.end(), [](const FPropObstacle* A, const FPropObstacle* B) { return A->S < B->S; });
		for (const FPropObstacle* B : Benches)
		{
			const uint32_t BenchKey = KeyOf(*B);
			if (Hash01(BenchKey, 31) > 0.45)
			{
				continue;
			}
			const double Candidates[4] = {-2.55, 2.55, -3.1, 3.1};
			for (double Delta : Candidates)
			{
				const double CandS = B->S + Delta;
				const double CandOff = B->OffsetM;
				if (SpotClear(CandS, CandOff))
				{
					FStandingSpot Spot;
					Spot.SourceKey = B->SourceKey;
					Spot.S = CandS;
					Spot.OffsetM = CandOff;
					Spot.YawOffsetDeg = (Hash01(BenchKey, 47) - 0.5) * 32.0;
					StandingSpots.push_back(Spot);

					FAgent A;
					A.Id = 100000 + static_cast<int>(BenchKey & 0x7FFFFFU);
					A.Kind = EAgentKind::Standing;
					A.GroupId = A.Id;
					A.OutfitIdx = static_cast<int>(HashU32(BenchKey * 13U + 7U) % 4U);
					A.Dir = 0;
					A.S = Spot.S;
					A.BaseOffsetM = Spot.OffsetM;
					A.CurrentOffsetM = Spot.OffsetM;
					A.BaseSpeedMps = 0.0;
					A.EffectiveSpeedMps = 0.0;
					A.LookYawDeg = Spot.YawOffsetDeg;
					Agents.push_back(A);
					break;
				}
			}
		}
		// Refresh leader indices only; do not snap already-moving walkers when levels stream.
		RepairLeaderIndices();
	}

	// Advances all virtual agents by Dt seconds. RiderPos is in metres (for out-of-sight wraps).
	void Tick(double Dt, const FPoint3& RiderPos)
	{
		if (!Corridor.Valid() || Dt <= 0.0)
		{
			return;
		}
		Dt = std::min(Dt, 0.25);
		const double MinS = EndMarginM;
		const double MaxS = std::max(MinS + 10.0, Corridor.Length() - EndMarginM);

		// 1. Walking groups keep their distance from the group ahead; cyclists match the rider ahead.
		for (size_t I = 0; I < Agents.size(); ++I)
		{
			FAgent& A = Agents[I];
			const bool bWalker = A.Kind == EAgentKind::Walker;
			if ((!bWalker && A.Kind != EAgentKind::Cyclist) || A.Rank > 0)
			{
				continue;
			}
			double Target = A.BaseSpeedMps;
			for (size_t J = 0; J < Agents.size(); ++J)
			{
				const FAgent& B = Agents[J];
				if (I == J || B.Kind != A.Kind || B.Dir != A.Dir || B.Rank > 0)
				{
					continue;
				}
				const double Ahead = (B.S - A.S) * static_cast<double>(A.Dir);
				const double Gap = bWalker ? Ahead - TrailM(B.GroupSize) : Ahead;
				const double Hold = bWalker ? GroupHoldGapM : CyclistFollowGapM;
				const double Ease = bWalker ? GroupEaseGapM : CyclistSlowGapM;
				if (Ahead > 0.0 && Gap < Ease)
				{
					const double Factor = Clamp01((Gap - Hold) / (Ease - Hold));
					Target = std::min(Target, B.EffectiveSpeedMps * Factor);
				}
			}
			A.EffectiveSpeedMps += (Target - A.EffectiveSpeedMps) * std::min(1.0, Dt * 4.0);
		}

		// 2. Out of the rider's sight a faster group held up by a slower one simply gets past it.
		PassOutOfSight(RiderPos, MinS, MaxS);

		// 3. Advance, wrapping out of sight or turning at the corridor ends. A group only comes back
		//    into a stretch that is clear; otherwise it waits at the end.
		for (size_t I = 0; I < Agents.size(); ++I)
		{
			FAgent& A = Agents[I];
			const bool bWalker = A.Kind == EAgentKind::Walker;
			if ((!bWalker && A.Kind != EAgentKind::Cyclist) || A.Rank > 0)
			{
				continue;
			}
			const double Move = A.EffectiveSpeedMps * Dt;
			A.S += Move * static_cast<double>(A.Dir);
			A.DistanceM += Move;
			if (bWalker)
			{
				const double SpeedRatio = std::max(0.25, A.EffectiveSpeedMps / WalkerBaseSpeedMps);
				A.StrideClockS += Dt * std::sqrt(SpeedRatio);
			}
			const bool bPastMax = A.Dir > 0 && A.S > MaxS;
			const bool bPastMin = A.Dir < 0 && A.S < MinS;
			if (!bPastMax && !bPastMin)
			{
				continue;
			}
			const double End = bPastMax ? MaxS : MinS;
			const double Far = bPastMax ? MinS : MaxS;
			const double SafeDist = Quality.CullExitM + 10.0;
			const bool bUnseen = DistXY(Corridor.PointAt(A.S, A.BaseOffsetM), RiderPos) > SafeDist &&
			                     DistXY(Corridor.PointAt(Far, A.BaseOffsetM), RiderPos) > SafeDist;
			if (bUnseen && (!bWalker || Clear(I, Far, A.Dir)))
			{
				A.S = Far + (A.S - End);
				continue;
			}
			A.S = End;
			const int Back = bPastMax ? -1 : 1;
			if (bWalker && !Clear(I, End, Back))
			{
				A.EffectiveSpeedMps = 0.0;
				continue;
			}
			A.Dir = Back;
			if (bWalker)
			{
				A.BaseOffsetM = Back > 0 ? WalkInnerOffsetM : WalkOuterOffsetM;
			}
			else
			{
				A.BaseOffsetM = Back > 0 ? BikeFwdOffsetM : BikeRevOffsetM;
			}
		}

		// 4. Lateral offset (bypassing bollards and sitters' feet) and each group's formation.
		for (FAgent& A : Agents)
		{
			if (A.Kind == EAgentKind::Standing || A.Kind == EAgentKind::Sitting)
			{
				A.CurrentOffsetM = A.BaseOffsetM;
				continue;
			}
			if (A.Rank > 0)
			{
				continue;
			}
			const double DesiredOff =
			    A.Kind == EAgentKind::Walker
			        ? LaneOffset(A.BaseOffsetM, A.Dir, A.S)
			        : std::clamp(A.BaseOffsetM, RoadClearMinM, EdgeClearMaxM);
			// Smoothly track lateral offset changes (bounces or bypasses) without snapping.
			const double MaxLatStep = 2.0 * Dt;
			const double LatDiff = DesiredOff - A.CurrentOffsetM;
			A.CurrentOffsetM =
			    std::abs(LatDiff) <= MaxLatStep ? DesiredOff : A.CurrentOffsetM + (LatDiff > 0 ? MaxLatStep : -MaxLatStep);
			if (A.GroupSize > 1)
			{
				const double TargetFold = GroupFoldFactor(A.S, A.Dir, A.GroupSize);
				A.Fold += (TargetFold - A.Fold) * std::min(1.0, Dt * 3.5);
			}
		}
		PlaceFollowers(MinS, MaxS);
	}

	// Returns the current world position & facing yaw (degrees) for an agent.
	FWorldPose PoseOf(const FAgent& A) const
	{
		if (A.Kind == EAgentKind::Standing)
		{
			return {Corridor.PointAt(A.S, A.CurrentOffsetM), NormalizeDeg(Corridor.WaterYawDeg(A.S) + A.LookYawDeg)};
		}
		if (A.Kind == EAgentKind::Sitting)
		{
			// Beside the middle of the bench, feet on the slab: a bench may be set into it,
			// so its pivot says where the seat is and not where the ground is.
			const double Side = (A.Id % 2 == 0 ? 0.45 : -0.45);
			const double Rad = (A.FaceYawDeg + 90.0) * 3.14159265358979323846 / 180.0;
			return {{A.Seat.X + Side * std::cos(Rad), A.Seat.Y + Side * std::sin(Rad),
			         Corridor.PointAt(A.S, A.CurrentOffsetM).Z},
			        A.FaceYawDeg};
		}
		return {Corridor.PointAt(A.S, A.CurrentOffsetM), Corridor.TangentYawDeg(A.S, A.Dir)};
	}

	// Predicts a walker's transform DeltaSec ahead/behind for foot-planted IK (matches current lane & fold).
	FWorldPose PredictWalkerPose(const FAgent& A, double DeltaSec) const
	{
		if (A.Kind == EAgentKind::Standing || A.Kind == EAgentKind::Sitting)
		{
			return PoseOf(A);
		}
		const double MinS = EndMarginM;
		const double MaxS = std::max(MinS + 10.0, Corridor.Length() - EndMarginM);
		const double PredS = std::clamp(A.S + A.EffectiveSpeedMps * static_cast<double>(A.Dir) * DeltaSec, MinS, MaxS);
		double PredOff = A.CurrentOffsetM;
		if (A.Rank > 0 && A.LeaderIdx >= 0 && A.LeaderIdx < static_cast<int>(Agents.size()))
		{
			const FAgent& Leader = Agents[A.LeaderIdx];
			const double LeadPredS =
			    std::clamp(Leader.S + Leader.EffectiveSpeedMps * static_cast<double>(Leader.Dir) * DeltaSec, MinS, MaxS);
			const double F = GroupFoldFactor(LeadPredS, Leader.Dir, Leader.GroupSize);
			const double Side = FollowerSideM(A.Rank, Leader.Dir);
			PredOff = Side + (LaneOffset(Leader.BaseOffsetM, Leader.Dir, LeadPredS) - Side) * F;
		}
		else if (A.Kind == EAgentKind::Walker)
		{
			PredOff = LaneOffset(A.BaseOffsetM, A.Dir, PredS);
		}
		PredOff = std::clamp(PredOff, RoadClearMinM, EdgeClearMaxM);
		return {Corridor.PointAt(PredS, PredOff), Corridor.TangentYawDeg(PredS, A.Dir)};
	}

	// How far (metres) a group's tail trails its leader when in single file.
	static double TrailM(int GroupSize) { return (GroupSize - 1) * PairBehindM; }

	// The lane a walking leader wants at S.
	double LaneOffset(double Base, int Dir, double S) const
	{
		const double Off = Dir > 0 ? Base + (BollardBypassOffsetM - Base) * BollardBypassFactor(S)
		                           : Base + (SitterBypassOffsetM - Base) * SitterBypassFactor(S);
		return std::clamp(Off, RoadClearMinM, EdgeClearMaxM);
	}

	// Where a follower walks when the group is abreast: the middle strip, then the far lane.
	static double FollowerSideM(int Rank, int Dir)
	{
		return Rank == 1 ? WalkPairOuterOffsetM : (Dir > 0 ? WalkOuterOffsetM : WalkInnerOffsetM);
	}

	// Evaluates how much a group must fold into single file at station S travelling in Dir (0..1).
	double GroupFoldFactor(double S, int Dir, int GroupSize) const
	{
		double Fold = 0.0;
		// 1. Fold around any prop occupying the shared middle strip (binary-search window around S).
		const double PropWindow = 10.0;
		const auto BeginIt = std::lower_bound(Props.begin(), Props.end(), S - PropWindow,
		                                      [](const FPropObstacle& P, double Val) { return P.S < Val; });
		for (auto It = BeginIt; It != Props.end() && It->S <= S + PropWindow; ++It)
		{
			const FPropObstacle& P = *It;
			if (P.OffsetM >= 3.2 && P.OffsetM <= 4.55)
			{
				const double ClearHalf = P.HalfAlongM + 1.1;
				const double D = std::abs(S - P.S);
				if (D < ClearHalf + PairRampM)
				{
					Fold = std::max(Fold, 1.0 - Smooth01((D - ClearHalf) / PairRampM));
				}
			}
		}
		// 2. Fold around any bollard in the inner lane (the +S lane, and a three's outer walker on -S).
		if (Dir > 0 || GroupSize == MaxGroupSize)
		{
			Fold = std::max(Fold, BollardBypassFactor(S));
		}
		// 3. Fold around people standing beside or sitting on benches.
		for (const std::vector<FStandingSpot>* Spots : {&StandingSpots, &SitSpots})
		{
			for (const FStandingSpot& Spot : *Spots)
			{
				const double D = std::abs(S - Spot.S);
				if (D < 1.6 + PairRampM)
				{
					Fold = std::max(Fold, 1.0 - Smooth01((D - 1.6) / PairRampM));
				}
			}
		}
		// 4. Fold politely where two oncoming groups don't fit side by side.
		for (const FAgent& Other : Agents)
		{
			if (Other.Kind != EAgentKind::Walker || Other.Rank > 0 || Other.Dir == Dir ||
			    GroupSize + Other.GroupSize <= MaxGroupSize)
			{
				continue;
			}
			const double D = std::abs(S - Other.S);
			if (D < PairMeetHalfM + PairRampM)
			{
				Fold = std::max(Fold, 1.0 - Smooth01((D - PairMeetHalfM) / PairRampM));
			}
		}
		return Clamp01(Fold);
	}

	// Returns 1 beside a seated person, easing to 0 away from them.
	double SitterBypassFactor(double S) const
	{
		double Bypass = 0.0;
		for (const FStandingSpot& Spot : SitSpots)
		{
			const double D = std::abs(S - Spot.S);
			if (D < 2.0 + PairRampM)
			{
				Bypass = std::max(Bypass, 1.0 - Smooth01((D - 2.0) / PairRampM));
			}
		}
		return Bypass;
	}

	// Returns 1 when an overlook bollard blocks WalkInnerOffsetM (3.08 m), easing to 0 away from it.
	double BollardBypassFactor(double S) const
	{
		double Bypass = 0.0;
		const double PropWindow = 10.0;
		const auto BeginIt = std::lower_bound(Props.begin(), Props.end(), S - PropWindow,
		                                      [](const FPropObstacle& P, double Val) { return P.S < Val; });
		for (auto It = BeginIt; It != Props.end() && It->S <= S + PropWindow; ++It)
		{
			const FPropObstacle& P = *It;
			if (P.Kind == EPropKind::Bollard && std::abs(P.OffsetM - WalkInnerOffsetM) < P.HalfAcrossM + 0.55)
			{
				const double ClearHalf = P.HalfAlongM + 1.0;
				const double D = std::abs(S - P.S);
				if (D < ClearHalf + PairRampM)
				{
					Bypass = std::max(Bypass, 1.0 - Smooth01((D - ClearHalf) / PairRampM));
				}
			}
		}
		return Clamp01(Bypass);
	}

	// Selects the nearest agents of Kind within EnterM (keeping already-active agents up to ExitM).
	// Returns indices into Agents, sorted nearest-first, capped at MaxCount.
	std::vector<int> SelectVisible(EAgentKind Kind, const FPoint3& RiderPos, const std::vector<int>& CurrentlyActive,
	                               int MaxCount, bool bIncludeStanding = false) const
	{
		struct FCand
		{
			int Idx = 0;
			double DistSq = 0.0;
		};
		std::vector<FCand> Cands;
		const double EnterSq = Quality.CullEnterM * Quality.CullEnterM;
		const double ExitSq = Quality.CullExitM * Quality.CullExitM;
		for (int I = 0; I < static_cast<int>(Agents.size()); ++I)
		{
			const FAgent& A = Agents[I];
			const bool bMatch = (A.Kind == Kind) || (bIncludeStanding && (A.Kind == EAgentKind::Standing ||
			                                                              A.Kind == EAgentKind::Sitting));
			if (!bMatch)
			{
				continue;
			}
			const FPoint3 P = Corridor.PointAt(A.S, A.CurrentOffsetM);
			const double Dx = P.X - RiderPos.X;
			const double Dy = P.Y - RiderPos.Y;
			const double D2 = Dx * Dx + Dy * Dy;
			const bool bWasActive =
			    std::find(CurrentlyActive.begin(), CurrentlyActive.end(), A.Id) != CurrentlyActive.end();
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

	// Dresses the walkers and spectators in view (SelectVisible's result, nearest first) and returns
	// an outfit for each. Whoever stays in view keeps theirs, so nobody changes in front of the
	// rider; a newcomer takes the outfit whose wearers are, and will soon be, farthest from them.
	// Couples pick together and never match each other. Best effort once every outfit is nearby.
	std::vector<int> DressVisible(const std::vector<int>& Chosen, int OutfitCount)
	{
		const int Count = std::max(1, OutfitCount);
		std::vector<int> Out(Chosen.size(), -1);
		for (size_t I = 0; I < Chosen.size(); ++I)
		{
			const FAgent& A = Agents[Chosen[I]];
			if (A.Kind == EAgentKind::Sitting)
			{
				Out[I] = A.OutfitIdx % Count; // picked to suit sitting
			}
			for (const std::pair<int, int>& W : Worn)
			{
				if (W.first == A.Id && W.second < Count)
				{
					Out[I] = W.second;
				}
			}
		}

		// How far off (metres) the closest wearer of Outfit is from the agent.
		auto Room = [&](int AgentIdx, int Outfit)
		{
			double Best = 1e9;
			for (size_t J = 0; J < Chosen.size(); ++J)
			{
				if (Out[J] == Outfit && Chosen[J] != AgentIdx)
				{
					Best = std::min(Best, EncounterM(Agents[AgentIdx], Agents[Chosen[J]]));
				}
			}
			return Best;
		};

		for (size_t I = 0; I < Chosen.size(); ++I)
		{
			if (Out[I] >= 0)
			{
				continue;
			}
			const FAgent& A = Agents[Chosen[I]];
			double BestRoom = -1.0;
			int Pick = 0;
			// Start at the agent's own hashed outfit, so ties keep the mix varied and repeatable.
			for (int K = 0; K < Count; ++K)
			{
				const int O = (A.OutfitIdx + K) % Count;
				bool bMateWears = false;
				for (size_t J = 0; J < Chosen.size(); ++J)
				{
					bMateWears |= J != I && Out[J] == O && Agents[Chosen[J]].GroupId == A.GroupId;
				}
				const double Mine = Room(Chosen[I], O);
				if (!(bMateWears && Count >= MaxGroupSize) && Mine > BestRoom)
				{
					BestRoom = Mine;
					Pick = O;
				}
			}
			Out[I] = Pick;
		}

		Worn.clear();
		for (size_t I = 0; I < Chosen.size(); ++I)
		{
			Worn.push_back({Agents[Chosen[I]].Id, Out[I]});
		}
		return Out;
	}

private:
	// Closest the two come along the path within OutfitLookAheadS, later meetings counting for less.
	static double EncounterM(const FAgent& A, const FAgent& B)
	{
		const double Gap = B.S - A.S;
		const double Rate = B.Dir * B.BaseSpeedMps - A.Dir * A.BaseSpeedMps;
		const double Meet = std::abs(Rate) > 1e-6 ? std::clamp(-Gap / Rate, 0.0, OutfitLookAheadS) : 0.0;
		return std::min(std::abs(Gap), std::abs(Gap + Rate * Meet) + OutfitLaterCostMps * Meet);
	}

	// Whether nobody else heading Dir is within the following distance of S.
	bool Clear(size_t Self, double S, int Dir) const
	{
		for (size_t J = 0; J < Agents.size(); ++J)
		{
			const FAgent& B = Agents[J];
			if (J != Self && B.Kind == EAgentKind::Walker && B.Rank == 0 && B.Dir == Dir &&
			    std::abs(B.S - S) < GroupEaseGapM + TrailM(MaxGroupSize))
			{
				return false;
			}
		}
		return true;
	}

	void PassOutOfSight(const FPoint3& RiderPos, double MinS, double MaxS)
	{
		const double SafeDist = Quality.CullExitM + 10.0;
		auto Unseen = [&](double S) { return DistXY(Corridor.PointAt(S, WalkPairOuterOffsetM), RiderPos) > SafeDist; };
		for (size_t I = 0; I < Agents.size(); ++I)
		{
			FAgent& A = Agents[I];
			if (A.Kind != EAgentKind::Walker || A.Rank > 0 || !Unseen(A.S))
			{
				continue;
			}
			for (size_t J = 0; J < Agents.size(); ++J)
			{
				const FAgent& B = Agents[J];
				const double Ahead = (B.S - A.S) * static_cast<double>(A.Dir);
				if (J == I || B.Kind != A.Kind || B.Rank > 0 || B.Dir != A.Dir || Ahead <= 0.0 ||
				    Ahead > GroupEaseGapM + TrailM(MaxGroupSize) || A.BaseSpeedMps <= B.BaseSpeedMps + 0.1)
				{
					continue;
				}
				const double To = B.S + A.Dir * (GroupEaseGapM + TrailM(MaxGroupSize) + 0.5);
				if (To > MinS && To < MaxS && Unseen(To) && Clear(I, To, A.Dir))
				{
					A.S = To;
					break;
				}
			}
		}
	}

	void PlaceFollowers(double MinS, double MaxS)
	{
		for (FAgent& P : Agents)
		{
			if (P.Rank == 0 || P.LeaderIdx < 0)
			{
				continue;
			}
			const FAgent& A = Agents[P.LeaderIdx];
			P.Fold = A.Fold;
			P.Dir = A.Dir;
			P.EffectiveSpeedMps = A.EffectiveSpeedMps;
			P.DistanceM = A.DistanceM;
			// Each walks its own phase, so a group never marches in lockstep.
			P.StrideClockS = A.StrideClockS + 0.37 * P.Rank;
			const double Abreast = P.Rank == 2 ? TrioLagM : 0.0;
			const double Lag = Abreast + (P.Rank * PairBehindM - Abreast) * A.Fold;
			P.S = std::clamp(A.S - static_cast<double>(A.Dir) * Lag, MinS, MaxS);
			const double Side = FollowerSideM(P.Rank, A.Dir);
			P.CurrentOffsetM = std::clamp(Side + (A.CurrentOffsetM - Side) * A.Fold, RoadClearMinM, EdgeClearMaxM);
		}
	}

	void SnapInitialOffsets()
	{
		if (!Corridor.Valid())
		{
			return;
		}
		const double MinS = EndMarginM;
		const double MaxS = std::max(MinS + 10.0, Corridor.Length() - EndMarginM);
		for (FAgent& A : Agents)
		{
			if (A.Kind != EAgentKind::Walker || A.Rank > 0)
			{
				continue;
			}
			A.CurrentOffsetM = LaneOffset(A.BaseOffsetM, A.Dir, A.S);
			A.Fold = A.GroupSize > 1 ? GroupFoldFactor(A.S, A.Dir, A.GroupSize) : 0.0;
		}
		PlaceFollowers(MinS, MaxS);
	}

	void RepairLeaderIndices()
	{
		for (size_t I = 0; I < Agents.size(); ++I)
		{
			Agents[I].LeaderIdx = -1;
			for (size_t J = 0; Agents[I].Rank > 0 && J < I; ++J)
			{
				if (Agents[J].Rank == 0 && Agents[J].GroupId == Agents[I].GroupId)
				{
					Agents[I].LeaderIdx = static_cast<int>(J);
				}
			}
		}
	}

	void Populate()
	{
		Agents.clear();
		Worn.clear();
		const double MinS = EndMarginM;
		const double MaxS = std::max(MinS + 20.0, Corridor.Length() - EndMarginM);
		const double Usable = MaxS - MinS;
		int NextId = 1;
		int NextGroup = 1;

		// 1. Walkers: mostly singles and pairs, the odd three, spread out along each direction.
		const int MostPerDir = std::max(1, static_cast<int>(Usable / (2.0 * GroupEaseGapM)));
		const int PerDir = std::clamp(static_cast<int>(std::round(Usable / Quality.WalkerStrideM / 2.0)), 1, MostPerDir);
		for (int G = 0; G < 2 * PerDir; ++G)
		{
			const uint32_t Seed = static_cast<uint32_t>(G * 97 + 13);
			const int Dir = (G % 2 == 0) ? 1 : -1;
			const double Kind = Hash01(Seed, 11);
			const int Size = Kind < 0.55 ? 1 : (Kind < 0.90 ? 2 : 3);
			const int Slot = G / 2;
			const double BaseS =
			    MinS + (Slot + (Dir > 0 ? 0.0 : 0.25) + 0.5 * Hash01(Seed, 19)) * (Usable / PerDir);
			const double Pace = WalkerPaceMinMps + (WalkerPaceMaxMps - WalkerPaceMinMps) * Hash01(Seed, 23);
			const int Outfit = static_cast<int>(HashU32(Seed + 5) % 4U);
			const int GroupId = NextGroup++;
			for (int Rank = 0; Rank < Size; ++Rank)
			{
				FAgent A;
				A.Id = NextId++;
				A.Kind = EAgentKind::Walker;
				A.GroupId = GroupId;
				A.GroupSize = Size;
				A.Rank = Rank;
				A.OutfitIdx = (Outfit + Rank) % 4;
				A.Dir = Dir;
				A.S = std::clamp(BaseS, MinS, MaxS);
				A.BaseOffsetM = Rank > 0 ? FollowerSideM(Rank, Dir) : (Dir > 0 ? WalkInnerOffsetM : WalkOuterOffsetM);
				A.CurrentOffsetM = A.BaseOffsetM;
				A.BaseSpeedMps = Pace;
				A.EffectiveSpeedMps = Pace;
				A.StrideClockS = Hash01(Seed, 37) * 5.0;
				Agents.push_back(A);
			}
		}

		// 2. Cyclists (both directions, varied speeds & bike/kit mixes, occasional drafting pairs).
		const int BikeCount = std::max(2, static_cast<int>(std::round(Usable / Quality.CyclistStrideM)));
		for (int C = 0; C < BikeCount; ++C)
		{
			const uint32_t Seed = static_cast<uint32_t>(C * 131 + 211);
			const int Dir = (C % 2 == 0) ? 1 : -1;
			const double BaseS = MinS + (static_cast<double>(C) + 0.1 + 0.8 * Hash01(Seed, 41)) * (Usable / BikeCount);
			const double Speed = CyclistSpeedMinMps + (CyclistSpeedMaxMps - CyclistSpeedMinMps) * Hash01(Seed, 43);
			const double Off = Dir > 0 ? BikeFwdOffsetM : BikeRevOffsetM;

			FAgent A;
			A.Id = NextId++;
			A.Kind = EAgentKind::Cyclist;
			A.GroupId = NextGroup++;
			A.StyleSeed = static_cast<int>(HashU32(Seed + 53));
			A.Dir = Dir;
			A.S = std::clamp(BaseS, MinS, MaxS);
			A.BaseOffsetM = Off;
			A.CurrentOffsetM = Off;
			A.BaseSpeedMps = Speed;
			A.EffectiveSpeedMps = Speed;
			A.DistanceM = Hash01(Seed, 59) * 30.0;
			Agents.push_back(A);
		}

		RepairLeaderIndices();
		bPopulated = true;
		RebuildStandingAgents();
		SnapInitialOffsets();
	}

	FCorridor Corridor;
	FQualityConfig Quality;
	std::vector<FPropObstacle> Props;
	std::vector<FStandingSpot> StandingSpots;
	std::vector<FStandingSpot> SitSpots;
	std::vector<FAgent> Agents;
	std::vector<std::pair<int, int>> Worn; // {agent id, outfit} of everyone DressVisible last saw
	bool bPopulated = false;
};

} // namespace Veloverse::Lakefront
