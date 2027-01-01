#include "HarbourTraffic.h"

#include <cassert>
#include <cmath>
#include <iostream>
#include <vector>

using namespace Veloverse;
using namespace Veloverse::Traffic;

namespace
{
FRoadNetwork MakeHarbourNet()
{
	FRoadNetwork Net;
	Net.Nodes.push_back({"J606_N", "606 North", true, {1000.0, 0.0, 12.0}});
	Net.Nodes.push_back({"URB_E", "East Lakefront", true, {3000.0, 200.0, 3.0}});
	Net.Nodes.push_back({"QUAY", "Harbor Quay", true, {2000.0, 1000.0, 3.0}});
	Net.Nodes.push_back({"LOOP", "Loop", true, {1800.0, 400.0, 10.0}});

	// Elevated 606 deck running 7 m overhead across the avenues.
	FNetRoad Deck;
	Deck.A = "J606_N";
	Deck.B = "URB_E";
	for (int I = 0; I <= 200; ++I)
	{
		const double T = I / 200.0;
		Deck.Points.push_back({1000.0 + 2000.0 * T, 200.0 * T, 10.0});
	}
	// At-grade QUAY-LOOP road cutting perpendicularly through the avenues at A ~ 800..900.
	FNetRoad Side;
	Side.A = "QUAY";
	Side.B = "LOOP";
	for (int I = 0; I <= 100; ++I)
	{
		const double T = I / 100.0;
		Side.Points.push_back({1850.0, 1000.0 - 600.0 * T, 3.0});
	}
	Net.Roads = {Deck, Side};
	Net.Index();
	return Net;
}

void SeedParkedCarsAlongAvenue(FSimulation& Sim, uint64_t SourceKey, double CenterB, double MinA, double MaxA,
                               double StepM = 28.0, double Z = 3.0)
{
	const FGridFrame& F = Sim.GetFrame();
	for (double A = MinA; A <= MaxA; A += StepM)
	{
		const FPoint3 Left = F.ToWorld(A, CenterB - ParkedOffsetM, Z);
		const FPoint3 Right = F.ToWorld(A + 7.0, CenterB + ParkedOffsetM, Z);
		Sim.AddParkedCar(SourceKey, Left.X, Left.Y, Left.Z);
		Sim.AddParkedCar(SourceKey, Right.X, Right.Y, Right.Z);
	}
}

void TestInnerSound()
{
	FRoadNetwork Net;
	for (auto Id : {"H", "W", "R", "T"})
	{
		Net.Nodes.push_back({Id, Id, true, {0, 0, 5}});
	}
	FNetRoad HW;
	HW.A = "H";
	HW.B = "W";
	for (int I = 0; I <= 700; ++I)
	{
		HW.Points.push_back({-0.76 * I, 0.65 * I, 5.0});
	}
	Net.Roads.push_back(HW);
	Net.Index();
	const auto Path = Lakefront::ExtractStitchedPath(Net);
	assert(Path.size() == 601);
	assert(Path.front().X == HW.Points[3].X && Path.back().X == HW.Points[603].X);
	FSimulation Sim;
	assert(Sim.Init(Net, QualityConfig(1)));
	SeedParkedCarsAlongAvenue(Sim, 1, 80, -524, -178, 28, 4.96);
	Sim.RebuildAvenues();
	assert(Sim.GetAvenues().size() == 1 && !Sim.GetCars().empty());
	for (const auto& Sample : Sim.GetAvenues()[0].Corridor.GetSamples())
	{
		assert(Sample.bSurfaceConfirmed && std::abs(Sample.SurfaceZ - 4.96) < 1e-5);
	}
}

void TestAvenueDiscoveryAndAtGradeSplit()
{
	const FRoadNetwork Net = MakeHarbourNet();
	FSimulation Sim;
	assert(Sim.Init(Net, QualityConfig(1)));

	// One long avenue at B = 600 crossed at-grade by QUAY-LOOP (~A = 800..900).
	SeedParkedCarsAlongAvenue(Sim, 1, 600.0, 100.0, 1500.0, 26.0, 3.0);
	// A short 70 m stub must be ignored.
	SeedParkedCarsAlongAvenue(Sim, 2, 702.0, 200.0, 270.0, 22.0, 3.0);
	Sim.RebuildAvenues();

	assert(Sim.GetAvenues().size() == 2); // split around QUAY-LOOP, stub ignored
	for (const FAvenue& Ave : Sim.GetAvenues())
	{
		assert(std::abs(Ave.CenterB - 600.0) < 0.25);
		assert(Ave.Corridor.Length() >= MinAvenueLenM);
		// Verify no avenue sample passes too close to the at-grade QUAY-LOOP road.
		for (const Lakefront::FSample& S : Ave.Corridor.GetSamples())
		{
			assert(std::abs(S.Pos.X - 1850.0) >= RoadCrossClearM - 4.0);
		}
	}
	assert(!Sim.GetCars().empty());
}

void TestElevatedOverpassDoesNotSplitAvenue()
{
	const FRoadNetwork Net = MakeHarbourNet();
	FSimulation Sim;
	assert(Sim.Init(Net, QualityConfig(1)));

	// Avenue right under the elevated 606 deck (Deck Z = 10 m, Avenue Z = 3 m -> 7 m clearance).
	SeedParkedCarsAlongAvenue(Sim, 1, 100.0, 100.0, 900.0, 28.0, 3.0);
	Sim.RebuildAvenues();

	assert(Sim.GetAvenues().size() == 1);
	assert(Sim.GetAvenues()[0].Corridor.Length() > 750.0);
}

void TestLaneKeepingAndBends()
{
	// Gently curving 900 m avenue corridor.
	std::vector<FPoint3> Curve;
	for (int I = 0; I <= 450; ++I)
	{
		const double X = static_cast<double>(I) * 2.0;
		const double Y = 35.0 * std::sin(X / 220.0);
		Curve.push_back({X, Y, 3.0 + 0.005 * X});
	}
	Lakefront::FCorridor Corr;
	assert(Corr.Build(Curve, 4.0));
	Corr.SetWaterSide(1.0);

	FSimulation Sim;
	assert(Sim.InitWithCorridor(Corr, QualityConfig(1)));
	const FPoint3 FarRider{450.0, 120.0, 3.0};
	for (int Step = 0; Step < 200; ++Step)
	{
		Sim.Tick(0.1, FarRider);
		for (const FCar& C : Sim.GetCars())
		{
			// Exact right-hand lane keeping: +LaneOffsetM for Dir=+1, -LaneOffsetM for Dir=-1.
			const double WantOff = (C.Dir >= 0 ? 1.0 : -1.0) * LaneOffsetM;
			assert(std::abs(C.LaneOffsetM - WantOff) < 1e-6);

			const FCarPose Pose = Sim.PoseOf(C);
			double GotS = 0.0, GotOff = 0.0;
			assert(Sim.GetAvenues()[0].Corridor.Project(Pose.Pos.X, Pose.Pos.Y, GotS, GotOff, 12.0));
			assert(std::abs(GotOff - WantOff) < 0.25);

			// Heading aligns closely with the curve tangent in Dir.
			const double WantYaw = Sim.GetAvenues()[0].Corridor.TangentYawDeg(GotS, C.Dir);
			assert(std::abs(NormalizeDeg(Pose.YawDeg - WantYaw)) < 1.0);
			// Pitch follows the gentle 0.5% uphill grade (~+0.29 deg in +S, -0.29 deg in -S).
			assert(std::abs(Pose.PitchDeg - (C.Dir >= 0 ? 0.286 : -0.286)) < 0.2);
			assert(C.DistanceM > 0.0);
		}
	}
	// Wheel travel distance must strictly increase for moving cars.
	for (const FCar& C : Sim.GetCars())
	{
		assert(C.DistanceM > 100.0);
	}
}

void TestCarSpacingNeverOverlaps()
{
	std::vector<FPoint3> Line;
	for (int I = 0; I <= 200; ++I)
	{
		Line.push_back({static_cast<double>(I) * 2.5, 0.0, 3.0});
	}
	Lakefront::FCorridor Corr;
	assert(Corr.Build(Line, 4.0));
	FSimulation Sim;
	assert(Sim.InitWithCorridor(Corr, QualityConfig(2))); // denser pool

	// Place a slow obstacle right in front of the +S lane to force bunching.
	const FPoint3 Obs = Corr.PointAt(380.0, LaneOffsetM);
	Sim.AddProp(9, Obs.X, Obs.Y, Obs.Z, 1.0, 1.0);
	Sim.MutableAvenues()[0].Obstacles.push_back({380.0, LaneOffsetM, 1.0, 1.0, false});

	const FPoint3 FarRider{250.0, 60.0, 3.0};
	for (int Step = 0; Step < 400; ++Step)
	{
		Sim.Tick(0.1, FarRider);
		const std::vector<FCar>& Cars = Sim.GetCars();
		for (size_t I = 0; I < Cars.size(); ++I)
		{
			for (size_t J = I + 1; J < Cars.size(); ++J)
			{
				if (Cars[I].AvenueIdx == Cars[J].AvenueIdx && Cars[I].Dir == Cars[J].Dir)
				{
					const double Gap = std::abs(Cars[I].S - Cars[J].S);
					assert(Gap >= CarHardGapM - 0.05);
				}
			}
			// Never overlap parked/blocking obstacle in lane.
			if (Cars[I].Dir > 0 && Cars[I].S < 380.0)
			{
				assert(380.0 - Cars[I].S >= CarHalfLengthM + 1.0 + 0.9);
			}
		}
	}
}

void TestRiderAndPacerClearance()
{
	std::vector<FPoint3> Line;
	for (int I = 0; I <= 200; ++I)
	{
		Line.push_back({static_cast<double>(I) * 2.5, 0.0, 3.0});
	}
	Lakefront::FCorridor Corr;
	assert(Corr.Build(Line, 4.0));
	FSimulation Sim;
	assert(Sim.InitWithCorridor(Corr, QualityConfig(1)));

	// Stand the rider directly in the +S lane and a pacer directly in the -S lane.
	const FPoint3 Rider = Corr.PointAt(250.0, LaneOffsetM);
	const FPoint3 Pacer = Corr.PointAt(250.0, -LaneOffsetM);
	const std::vector<FPoint3> Pacers = {Pacer};

	bool bSawRiderStop = false;
	for (int Step = 0; Step < 400; ++Step)
	{
		Sim.Tick(0.1, Rider, Pacers);
		for (const FCar& C : Sim.GetCars())
		{
			const FPoint3 P = Sim.PoseOf(C).Pos;
			const double Dr = DistXY(P, Rider);
			const double Dp = DistXY(P, Pacer);
			if (C.bStoppedForRider)
			{
				bSawRiderStop = true;
			}
			// If a car approached from behind (S < 250 for +S, S > 250 for -S), it must stop well clear.
			assert(Dr >= 4.0 || std::abs(C.S - 250.0) > 6.5);
			assert(Dp >= 4.0 || std::abs(C.S - 250.0) > 6.5);
			if (C.Dir > 0 && C.S < 250.0 && 250.0 - C.S < RiderStopGapM - 1.5)
			{
				assert(C.EffectiveSpeedMps < 0.05);
			}
			if (C.Dir < 0 && C.S > 250.0 && C.S - 250.0 < RiderStopGapM - 1.5)
			{
				assert(C.EffectiveSpeedMps < 0.05);
			}
		}
	}
	assert(bSawRiderStop);
}

void TestOutOfSightWrapOnly()
{
	std::vector<FPoint3> Line;
	for (int I = 0; I <= 240; ++I)
	{
		Line.push_back({static_cast<double>(I) * 2.5, 0.0, 3.0}); // 600 m avenue
	}
	Lakefront::FCorridor Corr;
	assert(Corr.Build(Line, 4.0));
	FSimulation Sim;
	assert(Sim.InitWithCorridor(Corr, QualityConfig(1)));

	// Case 1: rider stands near the end of the avenue (S = 580 m). Cars must NOT teleport in sight.
	const FPoint3 NearEnd = Corr.PointAt(580.0, 35.0);
	std::vector<double> PrevS;
	PrevS.reserve(Sim.GetCars().size());
	for (const FCar& C : Sim.GetCars())
	{
		PrevS.push_back(C.S);
	}
	for (int Step = 0; Step < 250; ++Step)
	{
		Sim.Tick(0.1, NearEnd);
		for (size_t I = 0; I < Sim.GetCars().size(); ++I)
		{
			const double Jump = std::abs(Sim.GetCars()[I].S - PrevS[I]);
			assert(Jump < 3.0); // smooth motion or hold — never pop near rider!
			PrevS[I] = Sim.GetCars()[I].S;
		}
	}

	// Case 2: rider far from both ends (400 m away). Cars wrap cleanly when reaching MaxS/MinS.
	const FPoint3 FarAway{300.0, 400.0, 3.0};
	bool bSawWrap = false;
	for (int Step = 0; Step < 600; ++Step)
	{
		Sim.Tick(0.1, FarAway);
		for (size_t I = 0; I < Sim.GetCars().size(); ++I)
		{
			if (std::abs(Sim.GetCars()[I].S - PrevS[I]) > 200.0)
			{
				bSawWrap = true;
			}
			PrevS[I] = Sim.GetCars()[I].S;
		}
	}
	assert(bSawWrap);
}

void TestQualityTiers()
{
	const FQualityConfig Low = QualityConfig(0);
	const FQualityConfig Med = QualityConfig(1);
	const FQualityConfig High = QualityConfig(2);
	assert(Low.MaxVisibleCars < Med.MaxVisibleCars);
	assert(Med.MaxVisibleCars < High.MaxVisibleCars);
	assert(Low.CarStrideM > Med.CarStrideM && Med.CarStrideM > High.CarStrideM);
	assert(Low.ShadowDistM == 0.0 && Med.ShadowDistM > 0.0);
	assert(Low.CullExitM > Low.CullEnterM && Med.CullExitM > Med.CullEnterM);
}

void TestCrossSlopeUsesUpperCurbHeight()
{
	const FRoadNetwork Net = MakeHarbourNet();
	FSimulation Sim;
	assert(Sim.Init(Net, QualityConfig(1)));
	const FGridFrame& F = Sim.GetFrame();
	// South curb (-9.8 m) at Z = 10.6 m, north curb (+9.8 m) at Z = 10.0 m.
	// Flat city street slab sits at the higher curb (10.6 m), not the 10.3 m average.
	for (double A = 100.0; A <= 500.0; A += 30.0)
	{
		const FPoint3 High = F.ToWorld(A, 300.0 - ParkedOffsetM, 10.6);
		const FPoint3 Low = F.ToWorld(A + 10.0, 300.0 + ParkedOffsetM, 10.0);
		Sim.AddParkedCar(1, High.X, High.Y, High.Z);
		Sim.AddParkedCar(1, Low.X, Low.Y, Low.Z);
	}
	Sim.RebuildAvenues();
	assert(Sim.GetAvenues().size() == 1);
	for (const Lakefront::FSample& S : Sim.GetAvenues()[0].Corridor.GetSamples())
	{
		assert(std::abs(S.SurfaceZ - 10.6) < 0.02);
	}
}

void TestFiveCarTypesAndWeights()
{
	int Counts[CarTypeCount] = {};
	constexpr int Samples = 5500;
	for (uint32_t Seed = 0; Seed < Samples; ++Seed)
	{
		const int T = SelectCarType(Seed * 2654435761U + 17U);
		assert(T >= 0 && T < CarTypeCount);
		++Counts[T];
	}
	const int Saloon = Counts[static_cast<int>(ECarType::Saloon)];
	const int Hatch = Counts[static_cast<int>(ECarType::Hatch)];
	const int Estate = Counts[static_cast<int>(ECarType::Estate)];
	const int Taxi = Counts[static_cast<int>(ECarType::Taxi)];
	const int Van = Counts[static_cast<int>(ECarType::Van)];
	// Common types (~27.3% each) are roughly 3x rarer Taxi and Van (~9.1% each).
	assert(Saloon > 1300 && Saloon < 1700);
	assert(Hatch > 1300 && Hatch < 1700);
	assert(Estate > 1300 && Estate < 1700);
	assert(Taxi > 350 && Taxi < 650);
	assert(Van > 350 && Van < 650);
	assert(Saloon > 2 * Taxi && Hatch > 2 * Taxi && Estate > 2 * Taxi);
	assert(Saloon > 2 * Van && Hatch > 2 * Van && Estate > 2 * Van);

	// PoolSlotArchetype: Medium (8 slots) covers all 5 types with common types twice as frequent.
	int MedCounts[CarTypeCount] = {};
	for (int Slot = 0; Slot < QualityConfig(1).MaxVisibleCars; ++Slot)
	{
		const int T = PoolSlotArchetype(Slot);
		assert(T >= 0 && T < CarTypeCount);
		++MedCounts[T];
	}
	assert(MedCounts[static_cast<int>(ECarType::Saloon)] == 2);
	assert(MedCounts[static_cast<int>(ECarType::Hatch)] == 2);
	assert(MedCounts[static_cast<int>(ECarType::Estate)] == 2);
	assert(MedCounts[static_cast<int>(ECarType::Taxi)] == 1);
	assert(MedCounts[static_cast<int>(ECarType::Van)] == 1);

	// Low (3 slots) gets the three common silhouettes.
	assert(PoolSlotArchetype(0) == static_cast<int>(ECarType::Saloon));
	assert(PoolSlotArchetype(1) == static_cast<int>(ECarType::Hatch));
	assert(PoolSlotArchetype(2) == static_cast<int>(ECarType::Estate));
}

void TestPaintAndPlateVariationAndPersistence()
{
	// Taxi always stays yellow; the other four types use custom paint tints.
	assert(CarUsesCustomPaint(static_cast<int>(ECarType::Saloon)));
	assert(CarUsesCustomPaint(static_cast<int>(ECarType::Hatch)));
	assert(CarUsesCustomPaint(static_cast<int>(ECarType::Estate)));
	assert(!CarUsesCustomPaint(static_cast<int>(ECarType::Taxi)));
	assert(CarUsesCustomPaint(static_cast<int>(ECarType::Van)));

	constexpr int PaletteSize = 10;
	bool SawPaint[PaletteSize] = {};
	bool SawPlate[PlateAtlasCount] = {};
	int DistinctPlatesForPaint0 = 0;
	bool SawPlateForPaint0[PlateAtlasCount] = {};
	for (int Seed = 0; Seed < 400; ++Seed)
	{
		const int P = SelectPaintIndex(Seed, PaletteSize);
		const int R = SelectPlateIndex(Seed);
		assert(P >= 0 && P < PaletteSize);
		assert(R >= 0 && R < PlateAtlasCount);
		// Deterministic per car seed.
		assert(SelectPaintIndex(Seed, PaletteSize) == P);
		assert(SelectPlateIndex(Seed) == R);
		SawPaint[P] = true;
		SawPlate[R] = true;
		if (P == 0 && !SawPlateForPaint0[R])
		{
			SawPlateForPaint0[R] = true;
			++DistinctPlatesForPaint0;
		}
	}
	for (bool B : SawPaint)
	{
		assert(B);
	}
	for (bool B : SawPlate)
	{
		assert(B);
	}
	// Plates vary independently of paint colour.
	assert(DistinctPlatesForPaint0 >= 6);

	// A car's archetype, paint and plate persist for its whole life across ticks and wraps.
	std::vector<FPoint3> Line;
	for (int I = 0; I <= 240; ++I)
	{
		Line.push_back({static_cast<double>(I) * 2.5, 0.0, 3.0});
	}
	Lakefront::FCorridor Corr;
	assert(Corr.Build(Line, 4.0));
	FSimulation Sim;
	assert(Sim.InitWithCorridor(Corr, QualityConfig(1)));
	assert(!Sim.GetCars().empty());
	std::vector<int> OrigId, OrigType, OrigSeed;
	for (const FCar& C : Sim.GetCars())
	{
		assert(C.ArchetypeIdx >= 0 && C.ArchetypeIdx < CarTypeCount);
		OrigId.push_back(C.Id);
		OrigType.push_back(C.ArchetypeIdx);
		OrigSeed.push_back(C.StyleSeed);
	}
	const FPoint3 FarAway{300.0, 400.0, 3.0};
	for (int Step = 0; Step < 400; ++Step)
	{
		Sim.Tick(0.1, FarAway);
	}
	assert(Sim.GetCars().size() == OrigId.size());
	for (size_t I = 0; I < OrigId.size(); ++I)
	{
		const FCar& C = Sim.GetCars()[I];
		assert(C.Id == OrigId[I]);
		assert(C.ArchetypeIdx == OrigType[I]);
		assert(C.StyleSeed == OrigSeed[I]);
	}
}

void TestWheelHubPlacementFromStats()
{
	// Blender (+X right, +Y forward, +Z up, m) -> UE (+X right, -Y forward, +Z up, cm).
	const FWheelHubPlacement LeftFront = MakeWheelHubFromStatsM(-0.792, 1.380, 0.343);
	assert(std::abs(LeftFront.XCm - (-79.2)) < 1e-6);
	assert(std::abs(LeftFront.YCm - (-138.0)) < 1e-6);
	assert(std::abs(LeftFront.ZCm - 34.3) < 1e-6);
	assert(std::abs(LeftFront.RadiusM - 0.343) < 1e-6);
	assert(std::abs(LeftFront.MeshYawDeg - 180.0) < 1e-6);

	const FWheelHubPlacement RightRear = MakeWheelHubFromStatsM(0.792, -1.468, 0.343);
	assert(std::abs(RightRear.XCm - 79.2) < 1e-6);
	assert(std::abs(RightRear.YCm - 146.8) < 1e-6);
	assert(std::abs(RightRear.ZCm - 34.3) < 1e-6);
	assert(std::abs(RightRear.MeshYawDeg - 0.0) < 1e-6);

	const ECarType AllTypes[CarTypeCount] = {
		ECarType::Saloon, ECarType::Hatch, ECarType::Estate, ECarType::Taxi, ECarType::Van,
	};
	for (ECarType Type : AllTypes)
	{
		const auto Hubs = WheelHubsForType(Type);
		int LeftCount = 0;
		int RightCount = 0;
		int FrontCount = 0;
		int RearCount = 0;
		for (size_t I = 0; I < Hubs.size(); ++I)
		{
			const FWheelHubPlacement& H = Hubs[I];
			// Tyre meets Z = 0 road origin with no extra wheel-height correction.
			assert(std::abs(H.ZCm - H.RadiusM * 100.0) < 1e-6);
			if (H.XCm < 0.0)
			{
				assert(std::abs(H.MeshYawDeg - 180.0) < 1e-6);
				++LeftCount;
			}
			else
			{
				assert(std::abs(H.MeshYawDeg - 0.0) < 1e-6);
				++RightCount;
			}
			if (H.YCm < 0.0)
			{
				++FrontCount;
			}
			else
			{
				++RearCount;
			}
			for (size_t J = I + 1; J < Hubs.size(); ++J)
			{
				const double Dist = std::hypot(H.XCm - Hubs[J].XCm, H.YCm - Hubs[J].YCm);
				assert(Dist > 100.0);
			}
		}
		assert(LeftCount == 2 && RightCount == 2 && FrontCount == 2 && RearCount == 2);
	}

	// Hatch uses smaller wheels and narrower/shorter wheelbase.
	const auto HatchHubs = WheelHubsForType(ECarType::Hatch);
	assert(std::abs(std::abs(HatchHubs[0].XCm) - 75.24) < 1e-6);
	assert(std::abs(HatchHubs[0].YCm - 115.0) < 1e-6);
	assert(std::abs(HatchHubs[1].YCm - (-115.0)) < 1e-6);
	assert(std::abs(HatchHubs[0].RadiusM - 0.31556) < 1e-6);

	// Estate has longer rear axle offset (+146.8 cm) than front (-138.0 cm) in UE space.
	const auto EstateHubs = WheelHubsForType(ECarType::Estate);
	assert(std::abs(EstateHubs[0].YCm - 146.8) < 1e-6);
	assert(std::abs(EstateHubs[1].YCm - (-138.0)) < 1e-6);

	// Flat street slab top across cross-slopes: max(left, right) + 0.03 m (make_features.py _slab);
	// centre crown is ignored when kerb hits exist and used only as a fallback.
	assert(std::abs(AvenueSlabTopZ(true, 19.65, true, 19.80, true, 19.95) - 19.98) < 1e-6);
	assert(std::abs(AvenueSlabTopZ(true, 20.40, true, 20.10, true, 19.80) - 20.43) < 1e-6);
	// Crowned terrain regression: centre higher than both kerbs must not lift cars above the slab.
	assert(std::abs(AvenueSlabTopZ(true, 10.00, true, 10.45, true, 10.15) - 10.18) < 1e-6);
	// Single-kerb hit still ignores centre; centre is fallback only when neither kerb hit.
	assert(std::abs(AvenueSlabTopZ(true, 10.10, true, 10.45, false, -1e9) - 10.13) < 1e-6);
	assert(std::abs(AvenueSlabTopZ(false, -1e9, true, 10.45, true, 10.20) - 10.23) < 1e-6);
	assert(std::abs(AvenueSlabTopZ(false, -1e9, true, 10.45, false, -1e9) - 10.48) < 1e-6);
}

void TestPoolAssignmentPreservesVehicleIdentity()
{
	auto MakeCar = [](int Id, ECarType Type, int Seed)
	{
		FCar C;
		C.Id = Id;
		C.ArchetypeIdx = static_cast<int>(Type);
		C.StyleSeed = Seed;
		return C;
	};

	const std::vector<FCar> Cars = {
		MakeCar(101, ECarType::Saloon, 11),
		MakeCar(102, ECarType::Saloon, 22),
		MakeCar(103, ECarType::Saloon, 33),
		MakeCar(104, ECarType::Taxi, 44),
		MakeCar(105, ECarType::Van, 55),
		MakeCar(106, ECarType::Hatch, 66),
	};

	// Start with Low-tier 3-slot pool seeded [Saloon, Hatch, Estate].
	std::vector<FPoolSlotState> Slots;
	for (int I = 0; I < 3; ++I)
	{
		Slots.push_back({-1, PoolSlotArchetype(I), false});
	}

	// Step 1: choose Saloon #101, Taxi #104, Van #105.
	// Pass 1 must keep Saloon #101 on slot 0 without reconfiguration; Taxi and Van must reconfigure slots 1 & 2
	// rather than substituting Hatch/Estate bodies.
	{
		const FPoolStepResult Step = AssignPoolSlots(Slots, Cars, {3, 0, 4});
		assert(Step.ReleasedSlots.empty());
		assert(Step.Acquired.size() == 3);
		int SaloonReconfig = -1, TaxiReconfig = -1, VanReconfig = -1;
		for (const FPoolAcquisition& A : Step.Acquired)
		{
			const FCar& C = Cars[static_cast<size_t>(A.CarIdx)];
			assert(Slots[static_cast<size_t>(A.SlotIdx)].CarId == C.Id);
			assert(Slots[static_cast<size_t>(A.SlotIdx)].ArchetypeIdx == C.ArchetypeIdx);
			assert(A.ArchetypeIdx == C.ArchetypeIdx);
			if (C.Id == 101)
			{
				SaloonReconfig = A.bReconfigured ? 1 : 0;
			}
			else if (C.Id == 104)
			{
				TaxiReconfig = A.bReconfigured ? 1 : 0;
			}
			else if (C.Id == 105)
			{
				VanReconfig = A.bReconfigured ? 1 : 0;
			}
		}
		assert(SaloonReconfig == 0);
		assert(TaxiReconfig == 1);
		assert(VanReconfig == 1);
	}

	// Step 2: cull Taxi #104 and Van #105; bring in two more Saloons (#102, #103) so all 3 slots become Saloons.
	{
		const FPoolStepResult Step = AssignPoolSlots(Slots, Cars, {0, 1, 2});
		assert(Step.ReleasedSlots.size() == 2);
		assert(Step.Acquired.size() == 2);
		for (const FPoolSlotState& S : Slots)
		{
			assert(S.bVisible);
			assert(S.ArchetypeIdx == static_cast<int>(ECarType::Saloon));
		}
	}

	// Step 3: Taxi #104 and Hatch #106 re-enter while Saloon #101 stays visible (only Saloon slots were free).
	// Neither may inherit a Saloon body: their slots must reconfigure to Taxi and Hatch, preserving identity.
	{
		const FPoolStepResult Step = AssignPoolSlots(Slots, Cars, {0, 3, 5});
		assert(Step.ReleasedSlots.size() == 2);
		assert(Step.Acquired.size() == 2);
		bool SawTaxi = false;
		bool SawHatch = false;
		for (const FPoolSlotState& S : Slots)
		{
			assert(S.bVisible);
			if (S.CarId == 101)
			{
				assert(S.ArchetypeIdx == static_cast<int>(ECarType::Saloon));
			}
			else if (S.CarId == 104)
			{
				assert(S.ArchetypeIdx == static_cast<int>(ECarType::Taxi));
				assert(!CarUsesCustomPaint(S.ArchetypeIdx));
				SawTaxi = true;
			}
			else if (S.CarId == 106)
			{
				assert(S.ArchetypeIdx == static_cast<int>(ECarType::Hatch));
				SawHatch = true;
			}
			else
			{
				assert(false);
			}
		}
		assert(SawTaxi && SawHatch);
	}

	// Step 4: Missing archetypes must be skipped rather than remapped onto another body via modulo.
	{
		const std::array<bool, CarTypeCount> Partial = {true, true, false, true, false}; // Estate & Van missing
		std::vector<FPoolSlotState> PartialSlots = {
			{-1, static_cast<int>(ECarType::Saloon), false},
			{-1, static_cast<int>(ECarType::Hatch), false},
			{-1, -1, false}, // uninitialized slot where missing Estate would have sat
			{-1, static_cast<int>(ECarType::Taxi), false},
		};
		// Request Saloon (#101), Taxi (#104), Van (#105 - missing), Hatch (#106).
		const FPoolStepResult Step = AssignPoolSlots(PartialSlots, Cars, {0, 3, 4, 5}, Partial);
		assert(Step.Acquired.size() == 3);
		for (const FPoolSlotState& S : PartialSlots)
		{
			if (S.bVisible)
			{
				assert(S.CarId != 105);
				assert(S.ArchetypeIdx != static_cast<int>(ECarType::Van));
				assert(S.ArchetypeIdx != static_cast<int>(ECarType::Estate));
			}
		}
		// ForcedArchetype targeting an unavailable type assigns zero slots.
		std::vector<FPoolSlotState> ForcedSlots = {{-1, static_cast<int>(ECarType::Saloon), false}};
		const FPoolStepResult ForcedStep =
		    AssignPoolSlots(ForcedSlots, Cars, {0}, Partial, static_cast<int>(ECarType::Van));
		assert(ForcedStep.Acquired.empty());
		assert(!ForcedSlots[0].bVisible);
	}
}
} // namespace

int main()
{
	TestAvenueDiscoveryAndAtGradeSplit();
	TestInnerSound();
	TestElevatedOverpassDoesNotSplitAvenue();
	TestLaneKeepingAndBends();
	TestCarSpacingNeverOverlaps();
	TestRiderAndPacerClearance();
	TestOutOfSightWrapOnly();
	TestQualityTiers();
	TestCrossSlopeUsesUpperCurbHeight();
	TestFiveCarTypesAndWeights();
	TestPaintAndPlateVariationAndPersistence();
	TestWheelHubPlacementFromStats();
	TestPoolAssignmentPreservesVehicleIdentity();
	std::cout << "harbour_traffic_test: all passed\n";
	return 0;
}
