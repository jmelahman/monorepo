#include "RideWorldLife.h"

#include "Components/InstancedStaticMeshComponent.h"
#include "Components/WindDirectionalSourceComponent.h"
#include "Engine/StaticMesh.h"
#include "Engine/WindDirectionalSource.h"
#include "EngineUtils.h"
#include "Materials/Material.h"
#include "ProceduralMeshComponent.h"

void URideWorldLife::Init(UWorld* World, AActor* Owner, const FVector& InitialFocus)
{
	if (!World || !Owner)
	{
		return;
	}
	BoatGroups.Reset();
	Birds.Reset();
	Clock = 0.0;

	// 1. Discover floating harbour boats (feat_boat_sloop, feat_boat_trawler, feat_boat_dinghy, feat_boat_launch).
	int32 TotalBoats = 0;
	for (TObjectIterator<UInstancedStaticMeshComponent> It; It; ++It)
	{
		UInstancedStaticMeshComponent* Comp = *It;
		if (!Comp || Comp->GetWorld() != World)
		{
			continue;
		}
		const UStaticMesh* Mesh = Comp->GetStaticMesh();
		if (!Mesh)
		{
			continue;
		}
		const FString Name = Mesh->GetName().ToLower();
		if (!Name.Contains(TEXT("boat_")) || Name.Contains(TEXT("boathouse")))
		{
			continue;
		}
		const int32 Count = Comp->GetInstanceCount();
		if (Count <= 0)
		{
			continue;
		}
		FBoatGroup Group;
		Group.Comp = Comp;
		Group.BaseTransforms.Reserve(Count);
		Group.Phases.Reserve(Count);
		Group.Periods.Reserve(Count);
		for (int32 I = 0; I < Count; ++I)
		{
			FTransform Xf;
			Comp->GetInstanceTransform(I, Xf, true);
			Group.BaseTransforms.Add(Xf);
			const FVector Loc = Xf.GetLocation();
			const float Hash = FMath::Frac(FMath::Sin(Loc.X * 0.00137f + Loc.Y * 0.00291f) * 43758.5453f);
			Group.Phases.Add(Hash * TWO_PI);
			Group.Periods.Add(3.2f + Hash * 1.8f);
		}
		TotalBoats += Count;
		BoatGroups.Add(MoveTemp(Group));
	}

	// 2. Discover WindDirectionalSource for gentle organic sea-breeze gusts.
	for (TActorIterator<AWindDirectionalSource> It(World); It; ++It)
	{
		if (AWindDirectionalSource* W = *It)
		{
			WindSource = W;
			if (const UWindDirectionalSourceComponent* Wc = W->GetComponent())
			{
				BaseWindSpeed = FMath::Max(Wc->Speed, 0.2f);
				BaseWindStrength = FMath::Max(Wc->Strength, 0.2f);
			}
			break;
		}
	}

	// 3. Spawn soaring coastal gulls & woodland birds around the rider's sky.
	UMaterialInterface* BaseMat = UMaterial::GetDefaultMaterial(MD_Surface);
	constexpr int32 BirdCount = 16;
	Birds.Reserve(BirdCount);
	for (int32 I = 0; I < BirdCount; ++I)
	{
		UProceduralMeshComponent* Comp = NewObject<UProceduralMeshComponent>(Owner);
		Comp->SetMobility(EComponentMobility::Movable);
		Comp->SetCastShadow(false);
		Comp->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		Comp->bUseAsyncCooking = false;
		if (BaseMat)
		{
			Comp->SetMaterial(0, BaseMat);
		}
		Comp->RegisterComponent();

		FBird B;
		B.Mesh = Comp;
		const float F = static_cast<float>(I) / static_cast<float>(BirdCount);
		const float Az = F * TWO_PI + 0.4f;
		const float Dist = 5000.f + (I % 5) * 4200.f;
		B.Center = InitialFocus + FVector(FMath::Cos(Az) * Dist, FMath::Sin(Az) * Dist, 0.f);
		B.Radius = 6500.f + (I % 4) * 3200.f;
		B.Altitude = 2600.f + (I % 6) * 950.f;
		B.Angle = F * TWO_PI * 2.3f;
		B.AngularSpeed = (I % 2 == 0 ? 1.f : -1.f) * (0.11f + (I % 4) * 0.025f);
		B.FlapPhase = F * TWO_PI * 5.f;
		B.GlideCycle = F * 11.f;
		B.bDark = (I >= 12); // 12 white coastal gulls + 4 darker woodland hawks
		B.Wingspan = B.bDark ? 165.f : (115.f + (I % 3) * 18.f);

		BuildBirdMesh(Comp, B.Wingspan, 0.f, B.bDark);
		Birds.Add(MoveTemp(B));
	}

	UE_LOG(LogTemp, Display, TEXT("RIDE world life: %d bobbing boats (%d groups), %d soaring birds, wind=%s"),
	       TotalBoats, BoatGroups.Num(), Birds.Num(), WindSource.IsValid() ? TEXT("yes") : TEXT("no"));
}

void URideWorldLife::BuildBirdMesh(UProceduralMeshComponent* Comp, float Wingspan, float WingLift, bool bDark)
{
	if (!Comp)
	{
		return;
	}
	const float HalfSpan = Wingspan * 0.5f;
	const float MidSpan = HalfSpan * 0.48f;
	const float BodyLen = Wingspan * 0.34f;
	const float MidZ = WingLift * HalfSpan * 0.22f + 4.f;
	const float TipZ = WingLift * HalfSpan * 0.44f - 2.f;

	// Crisp 6-triangle gull silhouette: fuselage + inner/outer swept wings on both sides.
	TArray<FVector> Verts = {
		FVector(BodyLen * 0.55f, 0.f, 0.f),                  // 0 nose
		FVector(-BodyLen * 0.45f, 0.f, 0.f),                 // 1 tail
		FVector(BodyLen * 0.12f, -MidSpan, MidZ),            // 2 left elbow front
		FVector(-BodyLen * 0.18f, -MidSpan, MidZ),           // 3 left elbow back
		FVector(-BodyLen * 0.10f, -HalfSpan, TipZ),          // 4 left wingtip
		FVector(BodyLen * 0.12f, MidSpan, MidZ),             // 5 right elbow front
		FVector(-BodyLen * 0.18f, MidSpan, MidZ),            // 6 right elbow back
		FVector(-BodyLen * 0.10f, HalfSpan, TipZ),           // 7 right wingtip
	};
	// Double-sided triangles so birds read cleanly from below against bright sky.
	TArray<int32> Tris = {
		0, 2, 3,  0, 3, 1,  2, 4, 3, // left wing top
		0, 3, 2,  0, 1, 3,  2, 3, 4, // left wing bottom
		0, 6, 5,  0, 1, 6,  5, 6, 7, // right wing top
		0, 5, 6,  0, 6, 1,  5, 7, 6, // right wing bottom
	};
	TArray<FVector> Normals;
	Normals.Init(FVector(0.f, 0.f, 1.f), Verts.Num());
	TArray<FVector2D> UVs;
	UVs.Init(FVector2D::ZeroVector, Verts.Num());
	const FColor BodyCol = bDark ? FColor(38, 36, 34, 255) : FColor(232, 230, 224, 255);
	const FColor TipCol = bDark ? FColor(24, 22, 20, 255) : FColor(52, 54, 58, 255);
	TArray<FColor> Colors = {BodyCol, BodyCol, BodyCol, BodyCol, TipCol, BodyCol, BodyCol, TipCol};
	TArray<FProcMeshTangent> Tangents;

	if (Comp->GetNumSections() == 0)
	{
		Comp->CreateMeshSection(0, Verts, Tris, Normals, UVs, Colors, Tangents, false);
	}
	else
	{
		Comp->UpdateMeshSection(0, Verts, Normals, UVs, Colors, Tangents);
	}
}

void URideWorldLife::Tick(float Dt, const FVector& RiderLoc, bool bCoastal)
{
	Clock += Dt;
	const float T = static_cast<float>(Clock);

	// 1. Gently bob & roll moored harbour boats.
	for (FBoatGroup& G : BoatGroups)
	{
		UInstancedStaticMeshComponent* Comp = G.Comp.Get();
		if (!Comp)
		{
			continue;
		}
		const int32 N = FMath::Min(G.BaseTransforms.Num(), Comp->GetInstanceCount());
		for (int32 I = 0; I < N; ++I)
		{
			const float W = TWO_PI / G.Periods[I];
			const float Ph = G.Phases[I];
			const float Heave = 4.5f * FMath::Sin(T * W + Ph) + 1.5f * FMath::Sin(T * W * 1.63f + Ph * 2.f);
			const float Roll = 2.4f * FMath::Sin(T * W * 0.87f + Ph + 0.8f);
			const float Pitch = 1.2f * FMath::Cos(T * W * 1.12f + Ph);
			FTransform Xf = G.BaseTransforms[I];
			Xf.AddToTranslation(FVector(0.f, 0.f, Heave));
			const FQuat Sway(FRotator(Pitch, 0.f, Roll));
			Xf.SetRotation(Xf.GetRotation() * Sway);
			Comp->UpdateInstanceTransform(I, Xf, true, false, true);
		}
		Comp->MarkRenderStateDirty();
	}

	// 2. Animate soaring birds & recenter distant flocks gently ahead of the rider.
	for (int32 I = 0; I < Birds.Num(); ++I)
	{
		FBird& B = Birds[I];
		if (!B.Mesh)
		{
			continue;
		}
		const float DistSq2D = FVector::DistSquaredXY(B.Center, RiderLoc);
		if (DistSq2D > 160000.f * 160000.f) // > 1.6 km away -> drift flock center to rider's region
		{
			const float Az = static_cast<float>(I) * 1.17f + T * 0.05f;
			const float Rad = 7000.f + (I % 5) * 4000.f;
			B.Center = FVector(RiderLoc.X + FMath::Cos(Az) * Rad, RiderLoc.Y + FMath::Sin(Az) * Rad, RiderLoc.Z);
		}
		B.Angle += B.AngularSpeed * Dt;
		const float X = B.Center.X + FMath::Cos(B.Angle) * B.Radius;
		const float Y = B.Center.Y + FMath::Sin(B.Angle) * B.Radius;
		const float ThermalZ = 220.f * FMath::Sin(T * 0.25f + I * 0.9f);
		const float Z = FMath::Max(RiderLoc.Z, 0.f) + B.Altitude + ThermalZ;

		// Tangent heading + natural bank into the turn.
		const float Dir = B.AngularSpeed >= 0.f ? 1.f : -1.f;
		const float YawDeg = FMath::RadiansToDegrees(B.Angle + Dir * HALF_PI);
		const float BankDeg = -Dir * (14.f + 6.f * FMath::Sin(T * 0.4f + I));
		B.Mesh->SetWorldLocationAndRotation(FVector(X, Y, Z), FRotator(0.f, YawDeg, BankDeg));

		// Alternate 3 seconds of smooth wingbeats with ~8 seconds of thermal gliding.
		const float Cycle = FMath::Fmod(T + B.GlideCycle, 11.f);
		const float FlapEnv = Cycle < 3.0f ? FMath::Sin(Cycle / 3.0f * PI) : 0.f;
		const float WingLift = FlapEnv > 0.02f ? FlapEnv * FMath::Sin(T * 11.5f + B.FlapPhase)
		                                       : 0.14f + 0.04f * FMath::Sin(T * 1.1f + I);
		BuildBirdMesh(B.Mesh, B.Wingspan, WingLift, B.bDark);
	}

	// 3. Organic wind gusts on WindDirectionalSource.
	if (AWindDirectionalSource* W = WindSource.Get())
	{
		if (UWindDirectionalSourceComponent* Wc = W->GetComponent())
		{
			const float Gust = 1.f + 0.25f * FMath::Sin(T * 0.52f) + 0.15f * FMath::Sin(T * 0.23f + 1.4f);
			const float CoastMul = bCoastal ? 1.15f : 0.92f;
			Wc->SetSpeed(BaseWindSpeed * Gust * CoastMul);
			Wc->SetStrength(BaseWindStrength * Gust * CoastMul);
		}
	}
}

void URideWorldLife::Shutdown()
{
	for (FBird& B : Birds)
	{
		if (B.Mesh)
		{
			B.Mesh->DestroyComponent();
		}
	}
	Birds.Reset();
	BoatGroups.Reset();
}
