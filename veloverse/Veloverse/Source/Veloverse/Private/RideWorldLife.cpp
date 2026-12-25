#include "RideWorldLife.h"

#include "RidePawn.h"
#include "Components/PoseableMeshComponent.h"
#include "Components/SkeletalMeshComponent.h"
#include "Components/InstancedStaticMeshComponent.h"
#include "Components/WindDirectionalSourceComponent.h"
#include "Engine/Level.h"
#include "Engine/SkeletalMesh.h"
#include "Engine/StaticMesh.h"
#include "Engine/WindDirectionalSource.h"
#include "Engine/World.h"
#include "EngineUtils.h"
#include "GameFramework/Actor.h"
#include "Materials/Material.h"
#include "ProceduralMeshComponent.h"

namespace
{
// scripts/import_walkers.py's people. Neighbours in this list walk side by side.
const TCHAR* const Outfits[] = {TEXT("jacket"), TEXT("skirt"), TEXT("coat"), TEXT("jumper")};
} // namespace

void URideWorldLife::Init(UWorld* World, ARidePawn* Owner, const FVector& InitialFocus)
{
	if (!World || !Owner)
	{
		return;
	}
	BoatGroups.Reset();
	Birds.Reset();
	Clock = 0.0;
	PromenadeComp = nullptr;
	PromenadeLevel = nullptr;
	WalkerMeshes.Reset();
	for (const TCHAR* Outfit : Outfits)
	{
		const FString Name = FString::Printf(TEXT("SK_Walker_%s"), Outfit);
		const FSoftObjectPath Path(FString::Printf(TEXT("/Game/Rider/Walkers/%s.%s"), *Name, *Name));
		if (USkeletalMesh* Mesh = Cast<USkeletalMesh>(Path.TryLoad()))
		{
			WalkerMeshes.Add(Mesh);
		}
		else
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE promenade: no %s (scripts/import_walkers.py)"), *Name);
		}
	}

	// 1. Discover floating harbour boats (feat_boat_sloop, feat_boat_trawler, feat_boat_dinghy, feat_boat_launch)
	// in the levels already loaded, and follow cells as World Partition streams them in and out.
	UnbindWorld();
	BindWorld(World);
	OwnerPawn = Owner;
	for (TObjectIterator<UInstancedStaticMeshComponent> It; It; ++It)
	{
		UInstancedStaticMeshComponent* Comp = *It;
		if (!Comp || Comp->GetWorld() != World)
		{
			continue;
		}
		ULevel* Level = nullptr;
		if (const AActor* Actor = Comp->GetOwner())
		{
			Level = Actor->GetLevel();
		}
		if (!Level)
		{
			Level = Comp->GetTypedOuter<ULevel>();
		}
		DiscoverComponent(Comp, Level);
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
	       ActiveBoatCount(), ActiveGroupCount(), Birds.Num(), WindSource.IsValid() ? TEXT("yes") : TEXT("no"));
}

void URideWorldLife::BindWorld(UWorld* World)
{
	if (!World)
	{
		return;
	}
	BoundWorld = World;
	LevelAddedHandle = FWorldDelegates::LevelAddedToWorld.AddUObject(this, &URideWorldLife::OnLevelAdded);
	LevelRemovedHandle =
	    FWorldDelegates::PreLevelRemovedFromWorld.AddUObject(this, &URideWorldLife::OnLevelRemoved);
}

void URideWorldLife::UnbindWorld()
{
	if (LevelAddedHandle.IsValid())
	{
		FWorldDelegates::LevelAddedToWorld.Remove(LevelAddedHandle);
	}
	if (LevelRemovedHandle.IsValid())
	{
		FWorldDelegates::PreLevelRemovedFromWorld.Remove(LevelRemovedHandle);
	}
	LevelAddedHandle.Reset();
	LevelRemovedHandle.Reset();
}

int32 URideWorldLife::ActiveBoatCount() const
{
	int32 Total = 0;
	for (const FBoatGroup& G : BoatGroups)
	{
		if (G.bActive)
		{
			Total += G.BaseTransforms.Num();
		}
	}
	return Total;
}

int32 URideWorldLife::ActiveGroupCount() const
{
	int32 Groups = 0;
	for (const FBoatGroup& G : BoatGroups)
	{
		if (G.bActive)
		{
			++Groups;
		}
	}
	return Groups;
}

void URideWorldLife::LogBoatCount(const TCHAR* When) const
{
	UE_LOG(LogTemp, Display, TEXT("RIDE world life: %d bobbing boats (%d groups) %s"), ActiveBoatCount(),
	       ActiveGroupCount(), When);
}

void URideWorldLife::DiscoverComponent(UInstancedStaticMeshComponent* Comp, ULevel* Level)
{
	if (!Comp)
	{
		return;
	}
	const UStaticMesh* Mesh = Comp->GetStaticMesh();
	if (!Mesh)
	{
		return;
	}
	const FString Name = Mesh->GetName().ToLower();
	// HarbourProps: the water-facing bench 33 m ahead of ride_00_harbor.
	// Bind to the built instance, not the current route or the player's direction.
	if (Name == TEXT("sm_tp2_bench"))
	{
		if (PromenadeComp.IsValid())
		{
			return;
		}
		for (int32 I = 0; I < Comp->GetInstanceCount(); ++I)
		{
			FTransform Anchor;
			if (Comp->GetInstanceTransform(I, Anchor, true) &&
			    FVector::DistSquaredXY(Anchor.GetLocation(), FVector(142878, 359072, 0)) < 50 * 50)
			{
				if (ARidePawn* Owner = OwnerPawn.Get())
				{
					ClearPromenade();
					InitPromenade(Owner, Anchor);
					PromenadeComp = Comp;
					PromenadeLevel = Level;
				}
				break;
			}
		}
		return;
	}
	if (!Name.Contains(TEXT("boat_")) || Name.Contains(TEXT("boathouse")))
	{
		return;
	}
	const int32 Count = Comp->GetInstanceCount();
	if (Count <= 0)
	{
		return;
	}
	for (FBoatGroup& G : BoatGroups)
	{
		if (G.Comp.Get() == Comp)
		{
			// Re-streamed cell: reuse the rest transforms cached on first sight so motion never accumulates.
			G.bActive = true;
			G.Level = Level;
			return;
		}
	}
	FBoatGroup Group;
	Group.Comp = Comp;
	Group.Level = Level;
	Group.bActive = true;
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
	BoatGroups.Add(MoveTemp(Group));
}

void URideWorldLife::OnLevelAdded(ULevel* Level, UWorld* World)
{
	if (!Level || World != BoundWorld.Get())
	{
		return;
	}
	BoatGroups.RemoveAll([](const FBoatGroup& G) { return !G.bActive && !G.Comp.IsValid(); });
	const int32 BeforeGroups = ActiveGroupCount();
	const int32 BeforeBoats = ActiveBoatCount();
	for (AActor* Actor : Level->Actors)
	{
		if (!Actor)
		{
			continue;
		}
		TInlineComponentArray<UInstancedStaticMeshComponent*> Comps(Actor);
		for (UInstancedStaticMeshComponent* Comp : Comps)
		{
			DiscoverComponent(Comp, Level);
		}
	}
	if (ActiveGroupCount() != BeforeGroups || ActiveBoatCount() != BeforeBoats)
	{
		LogBoatCount(TEXT("after a level streamed in"));
	}
}

void URideWorldLife::OnLevelRemoved(ULevel* Level, UWorld* World)
{
	if (!Level || World != BoundWorld.Get())
	{
		return;
	}
	const int32 BeforeGroups = ActiveGroupCount();
	const int32 BeforeBoats = ActiveBoatCount();
	for (FBoatGroup& G : BoatGroups)
	{
		if (G.bActive && G.Level.Get() == Level)
		{
			G.bActive = false;
		}
	}
	if (ActiveGroupCount() != BeforeGroups || ActiveBoatCount() != BeforeBoats)
	{
		LogBoatCount(TEXT("after a level streamed out"));
	}
	if (PromenadeLevel.IsValid() && PromenadeLevel.Get() == Level)
	{
		ClearPromenade();
		UE_LOG(LogTemp, Display, TEXT("RIDE promenade: unregistered after a level streamed out"));
	}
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
	if (Passing.Bike)
	{
		TickPromenade(Clock);
	}
	const float T = static_cast<float>(Clock);

	// 1. Gently bob & roll moored harbour boats.
	for (FBoatGroup& G : BoatGroups)
	{
		if (!G.bActive)
		{
			continue;
		}
		UInstancedStaticMeshComponent* Comp = G.Comp.Get();
		if (!Comp)
		{
			G.bActive = false;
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
	UnbindWorld();
	BoundWorld = nullptr;
	OwnerPawn = nullptr;
	for (FBird& B : Birds)
	{
		if (B.Mesh)
		{
			B.Mesh->DestroyComponent();
		}
	}
	Birds.Reset();
	BoatGroups.Reset();
	ClearPromenade();
}

void URideWorldLife::ClearPromenade()
{
	Passing.Destroy();
	for (UPoseableMeshComponent* Walker : Walkers)
	{
		if (Walker)
		{
			Walker->DestroyComponent();
		}
	}
	Walkers.Reset();
	RestPoses.Reset();
	Bench = FTransform::Identity;
	PromenadeComp = nullptr;
	PromenadeLevel = nullptr;
}

void URideWorldLife::InitPromenade(ARidePawn* Owner, const FTransform& Anchor)
{
	// make_features.revetment: this run is level at 3 m, top slab 2 cm down.
	// The bench pivot is sunk into the slab; use only its XY and tangent.
	Bench = FTransform(FRotator(0, Anchor.Rotator().Yaw, 0), FVector(Anchor.GetLocation().X, Anchor.GetLocation().Y, 298));
	Passing = Owner->CreateCyclist(FLinearColor(0.95f, 0.35f, 0.04f), FLinearColor::White);
	if (!Passing.Rider || !Passing.Rider->GetSkeletalMeshAsset() || Passing.Parts.IsEmpty())
	{
		Passing.Destroy();
		return;
	}

	for (USkeletalMesh* Mesh : WalkerMeshes)
	{
		// Walk indexes the bind pose directly: leave out anyone on another rig rather than
		// dereferencing INDEX_NONE.
		const FReferenceSkeleton& Ref = Mesh->GetRefSkeleton();
		bool bPosable = true;
		for (const TCHAR* Joint :
		     {TEXT("pelvis"), TEXT("spine_01"), TEXT("spine_02"), TEXT("spine_03"), TEXT("neck_01"), TEXT("head"),
		      TEXT("thigh_l"), TEXT("thigh_r"), TEXT("calf_l"), TEXT("calf_r"), TEXT("foot_l"), TEXT("foot_r"),
		      TEXT("ball_l"), TEXT("ball_r"), TEXT("upperarm_l"), TEXT("upperarm_r"), TEXT("lowerarm_l"),
		      TEXT("lowerarm_r"), TEXT("hand_l"), TEXT("hand_r")})
		{
			bPosable &= Ref.FindBoneIndex(Joint) != INDEX_NONE;
		}
		if (!bPosable)
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE promenade: %s has another rig"), *Mesh->GetName());
			continue;
		}
		TArray<FTransform>& Rest = RestPoses.Add_GetRef(Ref.GetRefBonePose());
		for (int32 Bone = 1; Bone < Rest.Num(); ++Bone)
		{
			Rest[Bone] *= Rest[Ref.GetParentIndex(Bone)];
		}
		auto* Walker = NewObject<UPoseableMeshComponent>(Owner);
		Walker->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		Walker->SetSkinnedAssetAndUpdate(Mesh);
		Walker->RegisterComponent();
		Walkers.Add(Walker);
	}
	UE_LOG(LogTemp, Display, TEXT("RIDE promenade: %s, %d on foot"), *Bench.ToString(),
	       Walkers.Num());
}

namespace
{
constexpr double Stroll = 110; // cm/s

// Bench space (cm): X along shore, Y inland. The first pair walk between the lamp at X=-24 m and
// the seat, the second beyond the lamp at X=12 m. Ease into each stop before turning back.
FTransform WalkPath(double Seconds, int32 Index)
{
	const int32 Lane = Index % 2, Pair = Index / 2;
	const double Trip = FMath::Fmod(Seconds + 5 + Pair * 27, 44.);
	const bool Returning = Trip >= 22;
	const double T = Trip - (Returning ? 22 : 0);
	const double Turn = FMath::SmoothStep(18., 21., T);
	const double Remaining = FMath::Max(0., 17.5 - T);
	const double Along = Stroll * (T < 0.5 ? T * T : T < 17 ? T - 0.25 : 17 - Remaining * Remaining);
	const double X = (Returning ? -235 - Along : -2105 + Along) - Lane * 30 + Pair * 3500;
	return FTransform(FRotator(0, (Returning + Turn) * 180, 0), FVector(X, 40 + Lane * 91, 0));
}

// How far the shoe is tipped, in degrees, toe down positive: P is the foot's place in its stride,
// on the ground up to Lift. It lands on the heel, rolls flat, and leaves from the ball.
constexpr double Lift = 0.6;
double ShoePitch(double P)
{
	constexpr double Heel = -17, Toe = 40;
	if (P < 0.1)
	{
		return Heel * (1 - FMath::SmoothStep(0., 0.1, P));
	}
	if (P < Lift)
	{
		return Toe * FMath::Square(FMath::Max(0., P - 0.34) / (Lift - 0.34));
	}
	return FMath::Lerp(Toe, Heel, FMath::SmoothStep(0., 0.85, (P - Lift) / (1 - Lift)));
}

// Poses one person at their place on the path: an easy upright walk, the hips turning with the
// legs and the shoulders against them, with the head held level.
void Walk(UPoseableMeshComponent& Body, const TArray<FTransform>& Rest, double Seconds, int32 Index,
          const FTransform& Bench)
{
	const FTransform Path = WalkPath(Seconds, Index);
	Body.SetWorldTransform(Path * Bench);
	auto Bone = [&](FName Name) { return Rest[Body.GetBoneIndex(Name)]; };
	// Joints put somewhere this frame, in component space. The rig is in metres under a root
	// scaled by 100, so each keeps its bind scale: at a scale of 1 its part of the body vanishes.
	TArray<FTransform, TInlineAllocator<128>> Posed(Rest);
	TBitArray<> Placed(false, Rest.Num());
	auto Place = [&](FName Name, const FQuat& Rotation, const FVector& Location)
	{
		const int32 I = Body.GetBoneIndex(Name);
		Posed[I].SetRotation(Rotation);
		Posed[I].SetLocation(Location);
		Placed[I] = true;
	};
	// Longer legs swing slower.
	const double HipHeight = Bone("thigh_l").GetLocation().Z;
	const double Period = 1.13 * FMath::Sqrt(HipHeight / 92);
	const double Phase = FMath::Frac(Seconds / Period + Index * 0.31);
	const double Weight = FVector::Distance(WalkPath(Seconds + 0.1, Index).GetLocation(),
	                                        WalkPath(Seconds - 0.1, Index).GetLocation()) / 0.2 / Stroll;
	const double Swing = FMath::Cos(Phase * TWO_PI); // 1 as the left heel lands, -1 as the right does
	const double Stand = FMath::Sin(Phase * TWO_PI); // 1 on the left leg alone, -1 on the right

	// The feet first: they decide how low the hips ride.
	struct FLeg
	{
		FName Thigh, Calf, Foot;
		FVector Ankle;
		FQuat Shoe;
	};
	FLeg Legs[2] = {{TEXT("thigh_l"), TEXT("calf_l"), TEXT("foot_l")}, {TEXT("thigh_r"), TEXT("calf_r"), TEXT("foot_r")}};
	for (int32 I = 0; I < 2; ++I)
	{
		FLeg& Leg = Legs[I];
		const double P = FMath::Frac(Phase + I * 0.5);
		const double U = FMath::Max(0.0, (P - Lift) / (1 - Lift));
		// Each foot owns a fixed point on the slab while it is down. Sample both plants in bench
		// space so the stance also holds through turns.
		constexpr double Over = 0.26; // the body passes over the foot
		const double PlantTime = Seconds + (Over - P) * Period;
		const FTransform From = WalkPath(PlantTime, Index);
		const FTransform To = WalkPath(PlantTime + Period, Index);
		const FTransform Last = WalkPath(PlantTime - Period, Index);
		FTransform Plant;
		Plant.Blend(From, To, FMath::SmoothStep(0., 1., U));
		const FTransform Relative = Plant.GetRelativeTransform(Path);
		const double Step = P < Over ? FVector::Distance(Last.GetLocation(), From.GetLocation())
		                             : FVector::Distance(From.GetLocation(), To.GetLocation());
		// Tip the shoe about whichever end is on the ground, so that end neither slides nor sinks.
		const double Pitch = FMath::DegreesToRadians(ShoePitch(P)) * FMath::Min(1., Step / (Stroll * Period));
		const FVector Rested = Bone(Leg.Foot).GetLocation();
		const FName Ball = I ? TEXT("ball_r") : TEXT("ball_l");
		const double Pivot = Pitch > 0 ? Bone(Ball).GetLocation().X - Rested.X : -5.;
		const FQuat Tip(FVector::RightVector, Pitch);
		const FVector Arm(-Pivot, 0, Rested.Z);
		const double Raise = FMath::Min(5., Step * 0.05 +
		                                4 * From.GetRotation().AngularDistance(To.GetRotation()));
		const double Track = 0.72 * Bone(Leg.Thigh).GetLocation().Y;
		Leg.Ankle = Relative.TransformPosition(FVector(Pivot, Track, 0) + Tip.RotateVector(Arm));
		Leg.Ankle.Z += Raise * FMath::Sin(PI * U);
		Leg.Shoe = Relative.GetRotation() * Tip * Bone(Leg.Foot).GetRotation();
	}

	// One rigid piece of the trunk: its joint carried by the piece below, then turned.
	struct FPiece
	{
		FQuat Turn;
		FVector From, To;
		FVector Move(const FVector& V) const { return To + Turn.RotateVector(V - From); }
	};
	const FPiece Still{FQuat::Identity, FVector::ZeroVector, FVector::ZeroVector};
	auto Trunk = [&](FName Name, const FPiece& Below, double Yaw, double Roll, double Lean)
	{
		const FTransform Xf = Bone(Name);
		const FQuat Turn = FQuat(FVector::UpVector, FMath::DegreesToRadians(Yaw)) *
		                   FQuat(FVector::ForwardVector, FMath::DegreesToRadians(Roll)) *
		                   FQuat(FVector::RightVector, FMath::DegreesToRadians(Lean));
		return FPiece{Turn, Xf.GetLocation(), Below.Move(Xf.GetLocation())};
	};
	auto Put = [&](FName Name, const FPiece& Piece)
	{
		Place(Name, Piece.Turn * Bone(Name).GetRotation(), Piece.To);
	};
	FPiece Pelvis = Trunk("pelvis", Still, 5 * Weight * Swing, -2.5 * Weight * Stand, 0);
	Pelvis.To.Y -= 1.6 * Weight * Stand; // over the standing leg
	double Drop = 1.0 + Weight * (0.8 + 3.2 * Swing * Swing);
	for (const FLeg& Leg : Legs)
	{
		// No lower than that unless a leg would have to stretch.
		const FVector Hip = Pelvis.Move(Bone(Leg.Thigh).GetLocation());
		const double Reach = 0.995 * (FVector::Distance(Bone(Leg.Thigh).GetLocation(), Bone(Leg.Calf).GetLocation()) +
		                              FVector::Distance(Bone(Leg.Calf).GetLocation(), Bone(Leg.Foot).GetLocation()));
		const double Height = FMath::Sqrt(FMath::Max(0., Reach * Reach - FVector::DistSquaredXY(Hip, Leg.Ankle)));
		Drop = FMath::Max(Drop, Hip.Z - Leg.Ankle.Z - Height);
	}
	Pelvis.To.Z -= Drop;
	// Now and then each looks at the other.
	const double Glance = FMath::SmoothStep(0.55, 0.9, FMath::Sin(Seconds * 0.55 + Index * 2.4));
	const double Beside = Path.InverseTransformPosition(WalkPath(Seconds, Index ^ 1).GetLocation()).Y / 91;
	const double Look = 32 * Glance * FMath::Clamp(Beside, -1., 1.);
	const FPiece Waist = Trunk("spine_01", Pelvis, 1.5 * Weight * Swing, -0.5 * Weight * Stand, 1.5);
	const FPiece Belly = Trunk("spine_02", Waist, -1.5 * Weight * Swing, 0.5 * Weight * Stand, 2);
	const FPiece Chest = Trunk("spine_03", Belly, -5 * Weight * Swing, 1 * Weight * Stand, 2.5);
	const FPiece Neck = Trunk("neck_01", Chest, -1.5 * Weight * Swing + 0.4 * Look, 0, 1.5);
	const FPiece Head = Trunk("head", Neck, Look, 0, 1);
	Put("pelvis", Pelvis);
	Put("spine_01", Waist);
	Put("spine_02", Belly);
	Put("spine_03", Chest);
	Put("neck_01", Neck);
	Put("head", Head);

	// Rotate the bind-pose segment onto a solved limb, preserving its twist.
	auto Aim = [&](FName Joint, FName Child, const FVector& Start, const FVector& End)
	{
		const FVector Axis = Bone(Child).GetLocation() - Bone(Joint).GetLocation();
		Place(Joint, FQuat::FindBetweenVectors(Axis, End - Start) * Bone(Joint).GetRotation(), Start);
	};
	for (const FLeg& Leg : Legs)
	{
		const FVector Hip = Pelvis.Move(Bone(Leg.Thigh).GetLocation());
		const FVector Line = Leg.Ankle - Hip;
		const double UpperSq = FVector::DistSquared(Bone(Leg.Thigh).GetLocation(), Bone(Leg.Calf).GetLocation());
		const double LowerSq = FVector::DistSquared(Bone(Leg.Calf).GetLocation(), Bone(Leg.Foot).GetLocation());
		const double Along = (UpperSq - LowerSq + Line.SizeSquared()) / (2 * Line.Size());
		const FVector Bend = FVector::VectorPlaneProject(FVector::ForwardVector, Line.GetSafeNormal()).GetSafeNormal();
		const FVector Knee = Hip + Line.GetSafeNormal() * Along + Bend * FMath::Sqrt(FMath::Max(0., UpperSq - Along * Along));
		Aim(Leg.Thigh, Leg.Calf, Hip, Knee);
		Aim(Leg.Calf, Leg.Foot, Knee, Leg.Ankle);
		Place(Leg.Foot, Leg.Shoe, Leg.Ankle);
	}
	for (int32 Side : {-1, 1})
	{
		const bool Left = Side < 0;
		const FName Arm = Left ? TEXT("upperarm_l") : TEXT("upperarm_r");
		const FName Forearm = Left ? TEXT("lowerarm_l") : TEXT("lowerarm_r");
		const FName Hand = Left ? TEXT("hand_l") : TEXT("hand_r");
		const FVector Shoulder = Chest.Move(Bone(Arm).GetLocation());
		const double Length = FVector::Distance(Bone(Arm).GetLocation(), Bone(Forearm).GetLocation());
		// Loose arms trail the shoulders a little, and nobody swings both the same.
		const double Late = FMath::Cos((Phase - 0.04) * TWO_PI);
		const double Sweep = Side * Weight * Late * (Left == (Index % 2 == 0) ? 0.34 : 0.26);
		const FVector Elbow = Shoulder + FVector(Sweep - 0.08, Side * 0.15, -1).GetSafeNormal() * Length;
		Aim(Arm, Forearm, Shoulder, Elbow);
		Aim(Forearm, Hand, Elbow, Elbow + FVector(1.25 * Sweep + 0.2, Side * 0.02, -1));
	}

	// Write the pose in one pass: SetBoneTransformByName rebuilds the whole skeleton per joint.
	const FReferenceSkeleton& Ref = Body.GetSkinnedAsset()->GetRefSkeleton();
	const TArray<FTransform>& Bind = Ref.GetRefBonePose();
	for (int32 I = 1; I < Posed.Num(); ++I)
	{
		const FTransform& Parent = Posed[Ref.GetParentIndex(I)];
		if (Placed[I])
		{
			Body.BoneSpaceTransforms[I] = Posed[I].GetRelativeTransform(Parent);
		}
		else
		{
			Posed[I] = Bind[I] * Parent;
		}
	}
	Body.MarkRefreshTransformDirty();
}
} // namespace

void URideWorldLife::TickPromenade(double Seconds)
{
	for (int32 I = 0; I < Walkers.Num(); ++I)
	{
		Walk(*Walkers[I], RestPoses[I], Seconds, I, Bench);
	}

	// The bench is 3.8 m out from the trail centre. Bike lines at 5.05
	// and 6.65 m leave 75 cm before the first step down at 7.4 m.
	// Continuous out-and-back on the water side, with rounded turns. Integrate
	// the speed ramps so neither the wheel phase nor position resets at the seam.
	constexpr double Radius = 80, HalfLength = 3100, Cruise = 300, Slow = 90;
	constexpr double Ramp = 2, RampLength = (Cruise + Slow) * Ramp / 2;
	constexpr double Straight = 2 * Ramp + (2 * HalfLength - 2 * RampLength) / Cruise;
	constexpr double HalfTime = Straight + PI * Radius / Slow;
	const double Legs = (Seconds + 4) / HalfTime;
	const double Time = FMath::Frac(Legs) * HalfTime;
	const double Sign = FMath::Fmod(Legs, 2.) < 1 ? 1 : -1;
	auto Accelerate = [&](double S) { return S * (Slow + (Cruise - Slow) * S / (2 * Ramp)); };
	const double Line = Time < Ramp ? Accelerate(Time) :
	    Time < Straight - Ramp ? RampLength + Cruise * (Time - Ramp) :
	    2 * HalfLength - Accelerate(FMath::Max(0., Straight - Time));
	const double Angle = FMath::Max(0., Time - Straight) * Slow / Radius;
	const double Distance = FMath::FloorToDouble(Legs) * (2 * HalfLength + PI * Radius) + Line + Radius * Angle;
	const FVector Local(Sign * (Line - HalfLength + Radius * FMath::Sin(Angle)), -205 + Sign * Radius * FMath::Cos(Angle), 0);
	const double Yaw = Bench.Rotator().Yaw + (Sign < 0 ? 180 : 0) - FMath::RadiansToDegrees(Angle);
	Passing.Bike->SetWorldLocationAndRotation(Bench.TransformPosition(Local), FRotator(0, Yaw, 0));
	// 3.7 m rollout per crank revolution; rider clips are two seconds long.
	Passing.Roll(Distance, FMath::Fmod(Distance / 185., 2.), 0.3f);
}
