// Where the Highland cattle may stand and what they do (CattlePlacement.h).
#include "CattlePlacement.h"

#include <cassert>
#include <cmath>
#include <cstdio>

using namespace Veloverse::Cattle;

static FRoad Straight(const char* Biome, double Length)
{
	FRoad Road;
	for (double X = 0; X <= Length; X += 4)
	{
		Road.Line.push_back({X, 0});
	}
	Road.Biomes.assign(static_cast<size_t>(Length / 50) + 1, Biome);
	return Road;
}

static FGround Plane(double Height, double Slope)
{
	FGround G;
	G.Middle = Height;
	const double X[4] = {Cow.HoofFore, Cow.HoofFore, Cow.HoofHind, Cow.HoofHind};
	for (int I = 0; I < 4; ++I)
	{
		G.Hoof[I] = Height + Slope * X[I];
	}
	return G;
}

int main()
{
	// Only on the heath, and clear of the road by 12 m from its edge even after a walk.
	for (const char* Biome : {"Harbor", "Greenwood", "Vael", "Frostholm", "The Coast"})
	{
		assert(Sites({Straight(Biome, 2000)}).empty());
	}
	const std::vector<FRoad> Heath = {Straight("The Moor", 2000)};
	const std::vector<FSite> Found = Sites(Heath);
	assert(Found.size() >= 6 && Found.size() <= 8);
	FNearRoads Roads;
	Roads.Add(Heath[0].Line, {1000, 0}, 2000);
	for (const FSite& S : Found)
	{
		assert(S.Count >= 2 && S.Count <= 5);
		assert(S.Offset - HalfLengthM - RoadHalfWidthM >= EdgeClearM); // walks are checked step by step
		assert(Roads.Clear(S.Centre()));
		assert(std::fabs(std::fabs(S.Centre().Y) - S.Offset) < 1e-9);
	}
	// Not down a sea cliff below the road, nor up a crag above it.
	assert(Level(30, 33) && Level(38, 33));
	assert(!Level(2.4, 33) && !Level(45, 33));
	assert(IsTurf("Heath") && IsTurf("Grass") && !IsTurf("Sand") && !IsTurf("Rock"));
	// Grass all round: a bare patch 5 m off is enough to refuse.
	assert(OpenTurf({0, 0}, [](FPoint) { return 200; }) == 200);
	assert(OpenTurf({0, 0}, [](FPoint P) { return P.X > 4 ? 0 : 200; }) < MinTurf);
	const std::vector<FSite> Again = Sites(Heath);
	assert(Again.size() == Found.size() && Again[2].Offset == Found[2].Offset);
	// A second road nearby counts too.
	assert(!Roads.Clear({100, RoadClearM - 0.1}) && Roads.Clear({100, RoadClearM + 0.1}));
	Roads.Add({{90, 40}, {110, 40}}, {100, 40}, 50);
	assert(!Roads.Clear({100, 30}));

	// Gentle, smooth, dry ground; the body follows the slope.
	const FStance Flat = Stand(Plane(10, 0));
	assert(Flat.bOk && std::fabs(Flat.Height - 10) < 1e-9 && Flat.Pitch == 0);
	const FStance Up = Stand(Plane(10, 0.1));
	assert(Up.bOk && Up.Pitch > 0 && std::fabs(Up.Height - 10) < 1e-9);
	assert(!Stand(Plane(10, 0.3)).bOk);
	assert(!Stand(Plane(MinGroundM - 0.1, 0)).bOk);
	FGround Bump = Plane(10, 0);
	Bump.Hoof[1] += 0.4;
	assert(!Stand(Bump).bOk);
	FGround Hollow = Plane(10, 0);
	Hollow.Middle -= 0.3;
	assert(!Stand(Hollow).bOk);

	// Lower levels show fewer, nearer.
	for (int Tier = 1; Tier < 4; ++Tier)
	{
		assert(Quality(Tier).Groups >= Quality(Tier - 1).Groups);
		assert(Quality(Tier).SpawnM > Quality(Tier - 1).SpawnM);
	}
	assert(Quality(-1).Groups == Quality(0).Groups && Quality(9).Groups == Quality(3).Groups);
	assert(Quality(0).Groups * Quality(0).PerGroup <= 6);
	// The full mesh carries the nearest cows (15 m off at least), farther from Medium up.
	assert(Quality(0).FullMeshM >= 22);
	for (int Tier = 1; Tier < 4; ++Tier)
	{
		assert(Quality(Tier).FullMeshM >= 30);
	}
	// A new group never pops in near and ahead.
	assert(!MayAppear(30, 0.5) && MayAppear(30, -0.5) && MayAppear(PopInM, 1.0));

	// A lying one stays lying; a standing one grazes most of the time, walks a few steps between
	// raising and lowering its head, and never steps where it mustn't.
	FBehaviour Lying;
	Lying.Start(3, true);
	for (int I = 0; I < 6000; ++I)
	{
		assert(Lying.Advance(0.05, true) == 0 && Lying.Clip == EClip::Chew);
	}
	FBehaviour A;
	A.Start(5, false);
	double Walked = 0, Grazing = 0;
	for (int I = 0; I < 72000; ++I)
	{
		const EClip Before = A.Clip;
		Walked += A.Advance(0.05, true);
		Grazing += A.Clip == EClip::Graze;
		if (Before != A.Clip && A.Clip == EClip::Walk)
		{
			assert(Before == EClip::Look);
		}
		if (Before == EClip::Walk && A.Clip != EClip::Walk)
		{
			assert(A.Clip == EClip::Look);
		}
	}
	assert(Walked > 10 && Walked < 600 && Grazing > 72000 * 0.4);
	FBehaviour Penned;
	Penned.Start(5, false);
	for (int I = 0; I < 72000; ++I)
	{
		assert(Penned.Advance(0.05, false) == 0);
	}
	// A calf takes a cow's place in some groups of three or more: one at Low and Medium, two at most
	// above, and never more than one in a group under five.
	for (int Tier = 0; Tier < 4; ++Tier)
	{
		int With = 0, Without = 0, Two = 0;
		for (uint64_t Seed = 1; Seed < 500; ++Seed)
		{
			assert(Calves(2, Quality(Tier), Seed) == 0);
			const int N = Calves(Quality(Tier).PerGroup, Quality(Tier), Seed);
			With += N > 0;
			Without += N == 0;
			Two += N == 2;
			assert(N <= (Tier < 2 ? 1 : 2) && Calves(4, Quality(Tier), Seed) <= 1);
		}
		assert(With > 200 && Without > 100 && (Two > 0) == (Tier >= 2));
	}
	// The calf keeps from its mother all along both walks, not just at their ends.
	assert(PathsKeep({0, 0}, {0, 0}, {3, 0}, {3, 0}, CalfNearM, CalfFarM));
	assert(!PathsKeep({0, 0}, {0, 0}, {2.4, 0}, {2.4, 0}, CalfNearM, CalfFarM));
	assert(!PathsKeep({0, 0}, {0, 0}, {3, 0}, {5.1, 0}, CalfNearM, CalfFarM));
	assert(!PathsKeep({0, 0}, {0, 0}, {3, -2}, {-3, 2}, CalfNearM, CalfFarM)); // passes too close
	assert(!PathsKeep({-3, 0}, {3, 0}, {0, -3}, {0, 3}, CalfNearM, 100));      // crosses
	assert(PathsKeep({0, 0}, {2, 0}, {0, 3}, {2, 3}, CalfNearM, CalfFarM));
	// Its own stride and loops, and it never lies or chews.
	FBehaviour Young;
	Young.Start(5, false, Calf);
	double Steps = 0;
	int Walking = 0;
	for (int I = 0; I < 72000; ++I)
	{
		Walking += Young.Clip == EClip::Walk;
		Steps += Young.Advance(0.05, true);
		assert(Young.Clip != EClip::Chew);
	}
	assert(Walking > 0 && std::fabs(Steps / (Walking * 0.05) - Calf.Stride / (32.0 / 24)) < 0.01);
	// Its own hooves: a bump only a cow's would span.
	const FStance Small = Stand(Plane(10, 0), Calf);
	assert(Small.bOk && Calf.HoofFore - Calf.HoofHind < Cow.HoofFore - Cow.HoofHind);
	assert(RoadClear(Calf) - Calf.HalfLength == RoadClear(Cow) - Cow.HalfLength);

	// Each in its own phase.
	FBehaviour B, C;
	B.Start(11, false);
	C.Start(12, false);
	assert(std::fabs(B.ClipTime() - C.ClipTime()) > 0.05);

	std::puts("cattle ok");
	return 0;
}
