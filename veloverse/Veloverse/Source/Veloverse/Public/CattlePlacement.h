// Highland cattle on the upland pasture (RideCattle.cpp): where a group may stand, how many are
// shown at each quality level, and what each animal does. No engine code, so tests/cattle_test.cpp
// runs it. Metres, seconds and radians.
#pragma once

#include <algorithm>
#include <cmath>
#include <cstdint>
#include <string>
#include <vector>

namespace Veloverse::Cattle
{
struct FPoint
{
	double X = 0.0;
	double Y = 0.0;
};

// Placement limits.
inline constexpr double RoadHalfWidthM = 1.75; // make_world_level's ROAD_HALF
inline constexpr double EdgeClearM = 12.0;     // from any road's edge to any part of an animal
inline constexpr double HalfLengthM = 1.3;     // nose or rump from the actor's origin
inline constexpr double WanderM = 3.5;         // how far a walk may take one from its spot
inline constexpr double SpacingM = 3.6;        // between two animals
inline constexpr double MaxSlopeDeg = 14.0;
inline constexpr double HoofErrorM = 0.07;     // a hoof off the plane through the four
inline constexpr double MinGroundM = 1.5;      // above the sea, which is at 0
inline constexpr double MaxRiseM = 6.0;      // above or below the road: not down a cliff or up a crag
inline constexpr double OpenM = 5.0;         // grass all round to here: no animal on bare ground
inline constexpr int MinTurf = 140;          // turf weight of 255, at each sample
inline constexpr double SiteEveryM = 260.0;    // along each pasture road
inline constexpr double PopInM = 60.0;         // a group never first appears nearer than this, ahead

// The order of EClip below; a calf has no chewing (that clip is its lying one, never used).
struct FKind
{
	double Stride;      // one walk loop, metres
	double Seconds[4];  // of each clip
	double HoofFore;    // hooves from the origin: ahead, behind and to each side
	double HoofHind;
	double HoofSide;
	double HalfLength;  // nose or rump from the origin
	double Back;        // a height a rider must see
};
// Cow.json and Calf.json: stride_m, takes at 24 frames a second; hooves and ends from the models.
inline constexpr FKind Cow{0.79, {160.0 / 24, 148.0 / 24, 120.0 / 24, 40.0 / 24}, 0.55, -0.72, 0.21, HalfLengthM, 0.9};
inline constexpr FKind Calf{0.5, {160.0 / 24, 120.0 / 24, 160.0 / 24, 32.0 / 24}, 0.30, -0.30, 0.11, 0.75, 0.5};

// A calf takes a cow's place, only in a group of three or more, and not in every one.
inline constexpr double CalfNearM = 2.5;  // from its mother, as both step
inline constexpr double CalfFarM = 5.0;
inline constexpr double CalfApartM = 1.5; // between two calves

// Whether a new group may be shown: Ahead is positive when the rider's view faces it.
inline bool MayAppear(double DistanceM, double Ahead) { return DistanceM >= PopInM || Ahead <= 0.0; }

// The ground layers whose grass makes a field; sand and rock carry only scattered plants.
inline bool IsTurf(const std::string& Layer)
{
	return Layer.rfind("Grass", 0) == 0 || Layer.rfind("Heath", 0) == 0 || Layer.rfind("Verge", 0) == 0;
}

// Turf(point) is how much of the ground at a point is such a layer: the thinnest of the spot and eight round it.
template <typename F> int OpenTurf(FPoint P, F&& Turf)
{
	int Least = Turf(P);
	for (int I = 0; I < 8; ++I)
	{
		const double A = I * 0.7853981633974483;
		Least = std::min(Least, Turf(FPoint{P.X + OpenM * std::cos(A), P.Y + OpenM * std::sin(A)}));
	}
	return Least;
}

inline bool Level(double GroundM, double RoadM) { return std::fabs(GroundM - RoadM) <= MaxRiseM; }

// The least distance from an animal's spot to a road's centreline.
inline constexpr double RoadClear(const FKind& K) { return RoadHalfWidthM + EdgeClearM + K.HalfLength; }
inline constexpr double RoadClearM = RoadClear(Cow);

struct FRng
{
	uint64_t State;
	explicit FRng(uint64_t Seed) : State(Seed * 0x9E3779B97F4A7C15ULL + 1) {}
	double Unit()
	{
		State ^= State >> 12;
		State ^= State << 25;
		State ^= State >> 27;
		return static_cast<double>((State * 0x2545F4914F6CDD1DULL) >> 11) * 0x1.0p-53;
	}
	double Range(double A, double B) { return A + (B - A) * Unit(); }
	int Int(int A, int B) { return std::min(B, A + static_cast<int>(Unit() * (B - A + 1))); }
};

struct FRoad
{
	std::vector<FPoint> Line;        // from junction A to B
	std::vector<std::string> Biomes; // every 50 m from A
};

struct FSite
{
	uint64_t Seed = 0;
	FPoint Road;     // the point on the road it is seen from
	FPoint Outward;  // unit, away from the road
	double Offset = 0.0;
	int Count = 0;   // 2..5 before the quality cap

	FPoint Centre() const { return {Road.X + Outward.X * Offset, Road.Y + Outward.Y * Offset}; }
};

inline bool IsPasture(const std::string& Biome) { return Biome == "The Moor"; } // make_world_level's CHAIN_NAMES

// A site every SiteEveryM along the roads through pasture, alternating sides by seed.
inline std::vector<FSite> Sites(const std::vector<FRoad>& Roads)
{
	std::vector<FSite> Out;
	for (size_t R = 0; R < Roads.size(); ++R)
	{
		const FRoad& Road = Roads[R];
		double Along = 0.0;
		double Next = SiteEveryM * 0.5;
		for (size_t I = 1; I < Road.Line.size(); ++I)
		{
			const double Dx = Road.Line[I].X - Road.Line[I - 1].X;
			const double Dy = Road.Line[I].Y - Road.Line[I - 1].Y;
			const double Len = std::hypot(Dx, Dy);
			Along += Len;
			if (Along < Next || Len <= 0.0)
			{
				continue;
			}
			Next += SiteEveryM;
			const size_t B = static_cast<size_t>(Along / 50.0);
			if (Road.Biomes.empty() || !IsPasture(Road.Biomes[std::min(B, Road.Biomes.size() - 1)]))
			{
				continue;
			}
			FSite S;
			S.Seed = (R + 1) * 1009 + Out.size();
			FRng Rng(S.Seed);
			const double Side = Rng.Unit() < 0.5 ? -1.0 : 1.0;
			S.Road = Road.Line[I];
			S.Outward = {-Dy / Len * Side, Dx / Len * Side};
			S.Offset = Rng.Range(RoadClearM + 2.0, RoadClearM + 8.0); // near enough to be in the rider's view
			S.Count = Rng.Int(2, 5);
			Out.push_back(S);
		}
	}
	return Out;
}

inline double SegmentDistance(FPoint P, FPoint A, FPoint B)
{
	const double Dx = B.X - A.X;
	const double Dy = B.Y - A.Y;
	const double LenSq = Dx * Dx + Dy * Dy;
	const double T =
	    LenSq > 0.0 ? std::clamp(((P.X - A.X) * Dx + (P.Y - A.Y) * Dy) / LenSq, 0.0, 1.0) : 0.0;
	return std::hypot(P.X - A.X - Dx * T, P.Y - A.Y - Dy * T);
}

// The pieces of every road and junction near a site, so each spot is measured against a few.
struct FNearRoads
{
	std::vector<std::pair<FPoint, FPoint>> Segments;

	void Add(const std::vector<FPoint>& Line, FPoint Centre, double Radius)
	{
		for (size_t I = 1; I < Line.size(); ++I)
		{
			if (SegmentDistance(Centre, Line[I - 1], Line[I]) <= Radius)
			{
				Segments.emplace_back(Line[I - 1], Line[I]);
			}
		}
	}
	bool Clear(FPoint P, double Need = RoadClearM) const
	{
		return std::all_of(Segments.begin(), Segments.end(), [&](const auto& S)
		                   { return SegmentDistance(P, S.first, S.second) >= Need; });
	}
};

// Whether two animals keep from Least to Most apart wherever each is on its way from 0 to 1.
inline bool PathsKeep(FPoint A0, FPoint A1, FPoint B0, FPoint B1, double Least, double Most)
{
	// A - B runs over the parallelogram of these corners.
	const FPoint C[4] = {{A0.X - B0.X, A0.Y - B0.Y}, {A1.X - B0.X, A1.Y - B0.Y},
	                     {A1.X - B1.X, A1.Y - B1.Y}, {A0.X - B1.X, A0.Y - B1.Y}};
	double Nearest = 1e30;
	int Left = 0, Right = 0;
	for (int I = 0; I < 4; ++I)
	{
		if (std::hypot(C[I].X, C[I].Y) > Most)
		{
			return false;
		}
		const FPoint N = C[(I + 1) % 4];
		Nearest = std::min(Nearest, SegmentDistance({}, C[I], N));
		const double Turn = (N.X - C[I].X) * -C[I].Y - (N.Y - C[I].Y) * -C[I].X;
		Left += Turn > 1e-9;
		Right += Turn < -1e-9;
	}
	const bool bThrough = (Left == 4 || Right == 4); // they can stand on one spot
	return !bThrough && Nearest >= Least;
}

// The ground under one animal: heights under its middle and four hooves (left fore, right fore,
// left hind, right hind), Fore and Side metres out.
struct FGround
{
	double Middle = 0.0;
	double Hoof[4] = {};
};

struct FStance
{
	bool bOk = false;
	double Height = 0.0; // of the plane under the origin
	double Pitch = 0.0;  // + nose up
	double Roll = 0.0;   // + right side up
};

// The plane through the hooves, refused when it is steep, rough, hollow or under water.
inline FStance Stand(const FGround& G, const FKind& K = Cow)
{
	const double Fore = (G.Hoof[0] + G.Hoof[1]) / 2;
	const double Hind = (G.Hoof[2] + G.Hoof[3]) / 2;
	const double Left = (G.Hoof[0] + G.Hoof[2]) / 2;
	const double Right = (G.Hoof[1] + G.Hoof[3]) / 2;
	const double Slope = (Fore - Hind) / (K.HoofFore - K.HoofHind);
	const double Cross = (Right - Left) / (2 * K.HoofSide);
	FStance S;
	S.Height = Hind - Slope * K.HoofHind;
	S.Pitch = std::atan(Slope);
	S.Roll = std::atan(Cross);
	const double X[4] = {K.HoofFore, K.HoofFore, K.HoofHind, K.HoofHind};
	const double Y[4] = {-K.HoofSide, K.HoofSide, -K.HoofSide, K.HoofSide};
	bool bFlat = std::fabs(G.Middle - S.Height) <= HoofErrorM * 2;
	double Lowest = G.Middle;
	for (int I = 0; I < 4; ++I)
	{
		bFlat &= std::fabs(G.Hoof[I] - (S.Height + Slope * X[I] + Cross * Y[I])) <= HoofErrorM;
		Lowest = std::min(Lowest, G.Hoof[I]);
	}
	S.bOk = bFlat && Lowest >= MinGroundM &&
	        std::atan(std::hypot(Slope, Cross)) <= MaxSlopeDeg * 3.14159265358979 / 180.0;
	return S;
}

// How much is shown at a scalability level (0 Low .. 3 Epic).
struct FQuality
{
	int Groups;
	int PerGroup;
	double SpawnM;  // a group is placed within this of the rider and dropped beyond it + 40
	double ShadowM;
	double PoseM;     // posed every frame within this, a few times a second beyond
	double FullMeshM; // the full mesh within this: a cow by the road is 15 m off at its nearest
	int Calves;       // at most, in a group
};

inline FQuality Quality(int Tier)
{
	static constexpr FQuality Table[] = {
	    {2, 3, 170.0, 35.0, 45.0, 30.0, 1},
	    {3, 4, 230.0, 60.0, 70.0, 30.0, 1},
	    {4, 5, 300.0, 90.0, 100.0, 30.0, 2},
	    {4, 5, 320.0, 110.0, 120.0, 30.0, 2},
	};
	return Table[std::clamp(Tier, 0, 3)];
}

// How many of a placed group of Animals are calves.
inline int Calves(int Animals, const FQuality& Q, uint64_t Seed)
{
	FRng Rng(Seed * 53 + 11);
	if (Animals < 3 || Rng.Unit() >= 0.6)
	{
		return 0;
	}
	return Q.Calves > 1 && Animals >= 5 && Rng.Unit() < 0.5 ? 2 : 1;
}

enum class EClip
{
	Graze,
	Look,
	Chew,
	Walk
};
inline constexpr double FadeSeconds = 0.5;

// What one animal does: a lying one chews for good; a standing one grazes, looks up and about, and
// now and then raises its head (the first half of Look), takes a few steps and lowers it again.
struct FBehaviour
{
	FRng Rng{1};
	const FKind* Kind = &Cow;
	bool bLying = false;
	EClip Clip = EClip::Graze;
	double Time = 0.0; // into the clip
	double End = Length(EClip::Graze);
	EClip Was = EClip::Graze; // fading out
	double WasTime = 0.0;
	double Fade = 1.0; // 1 once the current clip has taken over
	bool bRaising = false;
	bool bLowering = false;

	double Length(EClip C) const { return Kind->Seconds[static_cast<int>(C)]; }

	void Start(uint64_t Seed, bool bLie, const FKind& K = Cow)
	{
		Kind = &K;
		Rng = FRng(Seed);
		bLying = bLie;
		Clip = Was = bLie ? EClip::Chew : EClip::Graze;
		End = Length(Clip) * (bLie ? 1 : Rng.Int(1, 3));
		Time = WasTime = Rng.Unit() * Length(Clip); // its own phase
		Fade = 1.0;
		bRaising = bLowering = false;
	}

	double ClipTime() const { return std::fmod(Time, Length(Clip)); }
	double WasClipTime() const { return std::fmod(WasTime, Length(Was)); }

	void Play(EClip Next, double From, double To)
	{
		Was = Clip;
		WasTime = Time;
		Fade = Next == Clip ? 1.0 : 0.0;
		Clip = Next;
		Time = From;
		End = To;
	}

	// bMayWalk: there is good ground ahead. Returns how far it walked, metres.
	double Advance(double Dt, bool bMayWalk)
	{
		const double Moved = Clip == EClip::Walk ? Kind->Stride * Dt / Length(EClip::Walk) : 0.0;
		Time += Dt;
		WasTime += Dt;
		Fade = std::min(1.0, Fade + Dt / FadeSeconds);
		if (Time < End)
		{
			return Moved;
		}
		if (bLying)
		{
			Time -= Length(EClip::Chew);
			return Moved;
		}
		const double Look = Length(EClip::Look);
		if (bRaising)
		{
			bRaising = false;
			if (bMayWalk)
			{
				Play(EClip::Walk, 0.0, Length(EClip::Walk) * Rng.Int(2, 3));
			}
			else
			{
				bLowering = true;
				Play(EClip::Look, Look / 2, Look);
			}
		}
		else if (Clip == EClip::Walk)
		{
			bLowering = true;
			Play(EClip::Look, Look / 2, Look);
		}
		else if (Clip == EClip::Look)
		{
			bLowering = false;
			Play(EClip::Graze, 0.0, Length(EClip::Graze) * Rng.Int(1, 3));
		}
		else if (const double Roll = Rng.Unit(); bMayWalk && Roll < 0.3)
		{
			bRaising = true;
			Play(EClip::Look, 0.0, Look / 2);
		}
		else if (Roll < 0.75)
		{
			Play(EClip::Look, 0.0, Look);
		}
		else
		{
			Play(EClip::Graze, 0.0, Length(EClip::Graze));
		}
		return Moved;
	}
};
} // namespace Veloverse::Cattle
