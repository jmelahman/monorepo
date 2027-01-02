// The Lantern Cut. Dress the shared Vael road, not a particular itinerary:
// custom turns, the tour and the reverse loop all see exactly the same bore.
#include "RidePawn.h"
#include "RideTrack.h"
#include "InnerCityPaving.h"
#include "InnerRoadGrass.h"
#include "Engine/StaticMesh.h"
#include "LandscapeProxy.h"
#include "Components/PointLightComponent.h"
#include "Components/StaticMeshComponent.h"
#include "Materials/MaterialInstanceDynamic.h"
#include "ProceduralMeshComponent.h"

namespace
{
constexpr int Span = 260;
constexpr int Sides = 32;

UPointLightComponent* Lantern(AActor* Owner, UStaticMesh* Box, UMaterialInterface* Glass, UMaterialInterface* Metal,
             FVector Foot, FVector Out)
{
	// Hood, glass and a deep footplate let into the uneven wall.
	auto Part = [&](double Across, double Z, FVector Size, UMaterialInterface* Mat)
	{
		auto* Piece = NewObject<UStaticMeshComponent>(Owner);
		Piece->SetStaticMesh(Box);
		Piece->SetMaterial(0, Mat);
		Piece->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		Piece->SetCastShadow(false);
		Piece->SetWorldTransform(FTransform(Out.Rotation(), Foot + Out * Across + FVector::UpVector * Z, Size / 100));
		Piece->RegisterComponent();
	};
	Part(65, 0, {112, 16, 52}, Metal);
	Part(0, 0, {19, 23, 42}, Glass);
	for (int Z : {-23, 23})
		Part(0, Z, {32, 34, 5}, Metal);
	for (int Y : {-1, 1})
		Part(-10, Y * 10, {3, 25, 2}, Metal);

	auto* Light = NewObject<UPointLightComponent>(Owner);
	Light->SetWorldLocation(Foot - Out * 48);
	Light->SetIntensityUnits(ELightUnits::Candelas);
	Light->SetIntensity(4800.f);
	Light->SetAttenuationRadius(1450.f);
	Light->SetLightColor(FLinearColor(1.f, 0.46f, 0.17f));
	Light->SetSourceRadius(12.f);
	Light->SetCastShadows(false);
	Light->RegisterComponent();
	return Light;
}
}

void ARidePawn::BuildVaelCave()
{
	const URideTrack* Graph = RoadGraphTrack();
	if (!Graph)
		return;
	const bool bInner = UWorld::RemovePIEPrefix(GetWorld()->GetOutermost()->GetName()) == TEXT("/Game/World_v2/L_World_v2");
	if (bInner)
	{
		// The shared foliage materials sample v1's road map. Exclude landscape grass
		// locally instead: short overlapping boxes follow every fitted link and turn.
		auto Clear = [&](const TCHAR* Kind, int Index, int First, int Count, bool bReverse)
		{
			if (!Veloverse::InnerRoadGrass::ValidRange(First, Count, Graph->NetPoints.Num()))
			{
				UE_LOG(LogTemp, Warning, TEXT("RIDE skipping Inner Sound %s[%d]: First=%d Count=%d NetPoints=%d"),
				       Kind, Index, First, Count, Graph->NetPoints.Num());
				return;
			}
			if (bReverse)
				return;
			const int Last = First + Count - 1;
			for (int Begin = First; Begin < Last;)
			{
				FBox Bay(ForceInit);
				const int End = Veloverse::InnerRoadGrass::BayEnd(Begin, Last);
				for (int J = Begin; J <= End; ++J)
					Bay += Graph->NetPoints[J];
				Begin = End;
				// 2.25 m half width plus 1.75 m for overhanging shrubs and rocks.
				UObject* Key = NewObject<UInnerRoadGrassKey>(this);
				InnerRoadGrassBoxes.Add(Key);
				ALandscapeProxy::AddExclusionBox(Key, Bay.ExpandBy(400.));
			}
		};
		for (int I = 0; I < Graph->NetRoads.Num(); ++I)
		{
			const auto& Link = Graph->NetRoads[I];
			Clear(TEXT("road"), I, Link.First, Link.Count, false);
		}
		for (int I = 0; I < Graph->NetTurns.Num(); ++I)
		{
			const auto& Turn = Graph->NetTurns[I];
			Clear(TEXT("turn"), I, Turn.First, Turn.Count, Turn.FromRoad >= Turn.ToRoad);
		}
		// The Lakefront's plazas and promenades are meshes over painted grass, which grew through them.
		for (const auto& R : Veloverse::InnerCityPaving::Rects)
		{
			constexpr double Cell = Veloverse::InnerCityPaving::CellCm;
			UObject* Key = NewObject<UInnerRoadGrassKey>(this);
			InnerRoadGrassBoxes.Add(Key);
			// Half a metre more at the sides, for the boulders that lean over the edge.
			ALandscapeProxy::AddExclusionBox(
			    Key, FBox(FVector(R.X, R.Y, -50.) * Cell, FVector(R.X + R.W, R.Y + R.D, 50.) * Cell)
			             .ExpandBy(50.));
		}
	}
	const auto* Road = Graph->NetRoads.FindByPredicate([bInner](const FRideNetRoad& R)
	{
		if (bInner)
			return R.A == TEXT("F") && R.B == TEXT("J"); // never JF
		return R.A == TEXT("VAEL_W") && R.B == TEXT("FJORD_N");
	});
	if (!Road)
		return;
	int Start = 1820; // v1: one-metre samples from the snapped VAEL_W mouth
	if (bInner)
	{
		// Clear already diagnosed a malformed F-J road. Do not scan it for portals.
		if (!Veloverse::InnerRoadGrass::ValidRange(Road->First, Road->Count, Graph->NetPoints.Num()))
			return;
		// Resolve both portals after junction trimming; fail open on a stale survey.
		auto Station = [&](const TCHAR* Key) -> int
		{
			FVector P;
			if (GConfig && GConfig->GetVector(TEXT("Veloverse.InnerSound"), Key, P, GGameIni))
				for (int I = 0; I < Road->Count; ++I)
					if (FVector::DistSquared(Graph->NetPoints[Road->First + I], P * 100.) < 25. * 25.)
						return I;
			return INDEX_NONE;
		};
		Start = Station(TEXT("PortalA"));
		if (Start < 5 || Start >= Road->Count - Span - 5 || Station(TEXT("PortalB")) != Start + Span)
			return;
	}
	if (Road->Count <= Start + Span + 5)
		return;

	auto* Rock = LoadObject<UMaterialInterface>(nullptr, TEXT("/Game/World/Features/MI_MoorOutcrop.MI_MoorOutcrop"));
	auto* Box = LoadObject<UStaticMesh>(nullptr, TEXT("/Engine/BasicShapes/Cube.Cube"));
	auto* Glass = LoadObject<UMaterialInterface>(nullptr, TEXT("/Game/Coast/Materials/M_Lamp.M_Lamp"));
	auto* Metal = LoadObject<UMaterialInterface>(nullptr, TEXT("/Game/Coast/Materials/M_Metal.M_Metal"));
	if (!Rock || !Box || !Glass || !Metal)
		return;

	const FVector* Line = Graph->NetPoints.GetData() + Road->First + Start;
	const FVector Origin = Line[Span / 2];
	// Closed Vael monoliths from make_features.py. Fit their local boxes to
	// the rock cut so even the deepest overhang clears the camera corridor.
	auto* Block = LoadObject<UStaticMesh>(nullptr, TEXT("/Game/Rock_Pack/Mesh/Low/SM_Rock_A.SM_Rock_A"));
	auto* Slab = LoadObject<UStaticMesh>(nullptr, TEXT("/Game/Rock_Pack/Mesh/Low/SM_Rock_C.SM_Rock_C"));
	if (Block && Slab)
	{
		FRandomStream Stream(1438);
		for (int M : {0, Span})
		{
			const FVector Out = (Line[M] - Line[M == 0 ? 5 : Span - 5]).GetSafeNormal2D();
			const FVector Side = FVector::UpVector ^ Out;
			auto Boulder = [&](UStaticMesh* Mesh, float Offset, float Reach, float Z, FVector Half)
			{
				const auto Bounds = Mesh->GetBounds();
				const FVector Scale = Half / Bounds.BoxExtent;
				const FVector Centre = Line[M] + Out * Reach + Side * Offset + FVector::UpVector * Z;
				const FQuat Rotation = Out.Rotation().Quaternion();
				auto* RockPiece = NewObject<UStaticMeshComponent>(this);
				RockPiece->SetStaticMesh(Mesh);
				RockPiece->SetCollisionProfileName(TEXT("BlockAll"));
				RockPiece->SetWorldTransform(FTransform(Rotation, Centre - Rotation.RotateVector(Scale * Bounds.Origin), Scale));
				RockPiece->RegisterComponent();
			};
			for (float S : {-1.f, 1.f})
			{
				Boulder(Block, S * 955, 380, 265, {630, 645, Stream.FRandRange(540, 890)});
				Boulder(Slab, S * 620, 430, 105, {515, 335, 318});
				for (int I = 0; I < 15; ++I)
				{
					const float R = Stream.FRandRange(45, 175);
					Boulder(I % 2 ? Slab : Block, S * (292 + R + Stream.FRandRange(0, 510)),
					        Stream.FRandRange(550, 1270), 0, {R * 1.3, R, R * 1.25});
				}
			}
			Boulder(Slab, 75, 75, 895, {515, 1050, 423});
		}
	}
	TArray<FVector> Verts, Normals;
	TArray<int32> Triangles;
	// Sweep from the near talus over the ridge and back through the hollow.
	// Outer rings run beyond the mouths and slope back into the ground.
	auto Ring = [&](int M, float Shell)
	{
		const FVector Forward = (Line[M + 4] - Line[M - 4]).GetSafeNormal2D();
		const FVector Side = FVector::UpVector ^ Forward;
		const float Chamber = FMath::Exp(-FMath::Square((M - 126.f) / 23.f));
		const float Sign = M == 0 ? -1.f : 1.f;
		const int Base = Verts.Num();
		for (int I = 0; I <= Sides; ++I)
		{
			// Vertical haunches below the spring line, broken granite above.
			const float U = (I - Sides / 2.f) / 12.f;
			const float Angle = HALF_PI * FMath::Clamp(U, -1.f, 1.f);
			const float X = FMath::Sin(Angle), Z = FMath::Cos(Angle);
			const float Toe = FMath::Max(0.f, FMath::Abs(U) - 1.f) * 3.f;
			const float Vein = FMath::PerlinNoise2D({M * 0.13f + I * 0.08f, I * 0.27f});
			const float Chip = FMath::PerlinNoise2D({M * 0.73f, I * 0.65f});
			const float Relief = 82 * Vein + 35 * Chip;
			const float Width = 412 + FMath::Max(-62.f, Relief) + Chamber * (97 + X * 72);
			const float Height = 340 + Relief + Chamber * 390;
			const float Ridge = 1.f + 0.32f * FMath::PerlinNoise2D({M * 0.039f, I * 0.12f});
			const float Skirt = Shell * (1.f - Z * 0.65f);
			const float Lip = (M == 0 || M == Span) ? Sign * (Skirt * 720 + Shell * Relief * 4) : 0;
			float Across = X * (Width + Shell * Ridge * (870 + 540 * Toe));
			float Above = 222 + Z * Height - Toe * 520 + Shell * Ridge * (Z * 900 - Toe * 620);
			// Broken rock toes bury the outdoor verge, turning down below the road
			// just outside its 1.75 m half-width. Leave the riding surface untouched.
			if (Toe > 0 && Shell < 1)
			{
				const float Bank = FMath::Clamp((Toe - 0.22f) * 1.35f, 0.f, 1.f);
				const float Edge = 185.f + 12.f * Chip;
				const float Radius = FMath::Lerp(Width, Edge, Bank);
				const float Rise = 115.f * (1 - Bank) + 0.38f * Relief - 125.f * FMath::Max(0.f, Toe - 0.75f);
				Across = FMath::Lerp(X * Radius, Across, Shell);
				Above = FMath::Lerp(Rise, Above, Shell);
			}
			Verts.Add(Line[M] - Origin + Side * Across + FVector::UpVector * Above + Forward * Lip);
			if (Base && I)
			{
				const int A = Base + I - 1, B = A - Sides - 1;
				Triangles.Append({B, A, A + 1, B, A + 1, B + 1});
			}
		}
		if (!Shell && M % 12 == 4)
		{
			const int S = (M / 12) % 2 ? 1 : -1;
			const FVector Wall = Origin + Verts[Base + Sides / 2 + S * 12];
			auto* Lamp = Lantern(this, Box, Glass, Metal, Wall - Side * S * 33, Side * S);
			// One exclusion per lighting bay, keyed by its component lifetime.
			FBox Bay(Line[FMath::Max(0, M - 6)], Line[FMath::Max(0, M - 6)]);
			Bay += Line[FMath::Min(Span, M + 6)];
			CaveGrassBoxes.Emplace(Lamp);
			ALandscapeProxy::AddExclusionBox(CaveGrassBoxes.Last(), Bay.ExpandBy(700.));
		}
	};
	for (int M = 0; M <= Span; M += 2)
	{
		CaveSpine.Add(Line[M]);
		Ring(M, 0);
	}
	for (int I = 1; I < 5; ++I)
		Ring(Span, I / 5.f);
	for (int M = Span; M >= 0; M -= 2)
		Ring(M, 1);
	for (int I = 4; I >= 0; --I)
		Ring(0, I / 5.f);

	Normals.SetNumZeroed(Verts.Num());
	for (int I = 0; I < Triangles.Num(); I += 3)
	{
		const int A = Triangles[I], B = Triangles[I + 1], C = Triangles[I + 2];
		const FVector N = ((Verts[C] - Verts[A]) ^ (Verts[B] - Verts[A])).GetSafeNormal();
		Normals[A] += N;
		Normals[B] += N;
		Normals[C] += N;
	}
	for (FVector& N : Normals)
		N.Normalize();
	auto* Stone = NewObject<UProceduralMeshComponent>(this);
	Stone->SetWorldLocation(Origin);
	Stone->SetCollisionProfileName(TEXT("BlockAll"));
	Stone->bUseComplexAsSimpleCollision = true;
	auto* Wet = UMaterialInstanceDynamic::Create(Rock, Stone);
	Wet->SetScalarParameterValue(TEXT("Rock specular"), 0.96f);
	Stone->SetMaterial(0, Wet);
	Stone->CreateMeshSection_LinearColor(0, Verts, Triangles, Normals, {}, {}, {}, true);
	Stone->RegisterComponent();
	CaveShell = Stone;
	if (FParse::Param(FCommandLine::Get(), TEXT("RideCaveCheck")))
	{
		// Exercise the actual cooked triangles, not just the design radii.
		// Sweep both lanes with room for seated head tracking and chase lift.
		int Failures = 0;
		for (int M = 1; M < Span; ++M)
		{
			const FVector Right = FVector::UpVector ^ (Line[M + 1] - Line[M - 1]).GetSafeNormal2D();
			FHitResult Hit;
			const FVector Eye = Line[M] + FVector::UpVector * 165;
			if (!Stone->LineTraceComponent(Hit, Eye, Eye + FVector::UpVector * 1500, FCollisionQueryParams(NAME_None, true)))
				++Failures;
			for (int S : {-1, 1})
			{
				const FVector Seat = Eye + Right * (S * 100);
				if (Stone->SweepComponent(Hit, Seat, Seat + FVector::UpVector * 155, FQuat::Identity,
				                          FCollisionShape::MakeSphere(75.f), true))
					++Failures;
			}
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE Lantern Cut: %d roof/clearance failures at %d stations"), Failures, Span - 1);
	}
	UE_LOG(LogTemp, Display, TEXT("RIDE Lantern Cut: %d m on %s to %s"), Span, *Road->A, *Road->B);
}

float ARidePawn::CaveDepth(const FVector& Eye) const
{
	if (CaveSpine.IsEmpty() || FVector::DistSquared(Eye, CaveSpine[Span / 4]) > FMath::Square(16000.))
		return 0;
	double Best = FMath::Square(650.);
	float Depth = 0;
	for (int I = 1; I < CaveSpine.Num(); ++I)
	{
		const FVector A = CaveSpine[I - 1], D = CaveSpine[I] - A;
		const double T = FMath::Clamp(((Eye - A) | D) / D.SizeSquared(), 0., 1.);
		const double Dist = FVector::DistSquared(Eye, A + D * T);
		if (Dist < Best)
		{
			Best = Dist;
			const float M = 2.f * (I - 1 + T);
			Depth = FMath::Min(M, Span - M);
		}
	}
	return Depth;
}
