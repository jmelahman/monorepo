#include "RideWorldLife.h"

#include "RideCattle.h"

#include "Animation/AnimSequence.h"
#include "Animation/Skeleton.h"
#include "Camera/PlayerCameraManager.h"
#include "RidePawn.h"
#include "RideTrack.h"
#include "RiderKit.h"
#include "RiderShapes.h"
#include "Components/InstancedStaticMeshComponent.h"
#include "Components/PoseableMeshComponent.h"
#include "Components/SceneComponent.h"
#include "Components/SkeletalMeshComponent.h"
#include "Components/StaticMeshComponent.h"
#include "Components/WindDirectionalSourceComponent.h"
#include "Engine/Level.h"
#include "Engine/SkeletalMesh.h"
#include "Engine/StaticMesh.h"
#include "Engine/WindDirectionalSource.h"
#include "Engine/World.h"
#include "EngineUtils.h"
#include "GameFramework/Actor.h"
#include "GameFramework/GameUserSettings.h"
#include "Scalability.h"
#include "GameFramework/PlayerController.h"
#include "HAL/PlatformTime.h"
#include "Materials/Material.h"
#include "Materials/MaterialInstanceDynamic.h"
#include "Misc/CommandLine.h"
#include "Misc/Parse.h"
#include "Misc/Paths.h"
#include "ProceduralMeshComponent.h"

namespace
{
using namespace Veloverse::Lakefront;

// Linear PBR paint tints for HarbourCars M_Car_Paint (calibrated to stats.json; yellow reserved for Taxi).
const FLinearColor CarPaints[] = {
	FLinearColor(0.068f, 0.184f, 0.249f, 1.f), // harbour slate blue
	FLinearColor(0.055f, 0.060f, 0.070f, 1.f), // charcoal graphite
	FLinearColor(0.480f, 0.510f, 0.540f, 1.f), // metallic silver
	FLinearColor(0.420f, 0.045f, 0.030f, 1.f), // burgundy
	FLinearColor(0.035f, 0.172f, 0.123f, 1.f), // forest green
	FLinearColor(0.320f, 0.280f, 0.220f, 1.f), // warm pewter
	FLinearColor(0.032f, 0.065f, 0.180f, 1.f), // deep navy
	FLinearColor(0.680f, 0.700f, 0.680f, 1.f), // pearl white
	FLinearColor(0.320f, 0.025f, 0.020f, 1.f), // crimson red
	FLinearColor(0.140f, 0.160f, 0.180f, 1.f), // gunmetal grey
};

UStaticMesh* LoadCityMesh(const TCHAR* RelPath)
{
	const FString FullPath = FString::Printf(TEXT("/Game/World/CityProps/%s.%s"), RelPath,
	                                         *FPaths::GetBaseFilename(RelPath));
	return Cast<UStaticMesh>(FSoftObjectPath(FullPath).TryLoad());
}

void SetCarSlotActive(UWorld* /*unused*/, USceneComponent* Root, const TArray<TObjectPtr<UStaticMeshComponent>>& Meshes,
                      bool bVisible, bool bCastShadow)
{
	if (Root)
	{
		Root->SetVisibility(bVisible, true);
	}
	for (UStaticMeshComponent* Comp : Meshes)
	{
		if (Comp)
		{
			Comp->SetCastShadow(bVisible && bCastShadow);
		}
	}
}

// scripts/import_walkers.py's people.
const TCHAR* const Outfits[] = {TEXT("jacket"), TEXT("skirt"), TEXT("coat"), TEXT("jumper")};

// Bike mix weighted toward everyday lakefront rides (road, endurance, gravel) with occasional TT.
constexpr int32 AmbientBikePalette[] = {0, 1, 2, 3, 4, 5, 0, 2, 4, 6, 1, 7};

FRideCyclistLook MakeCyclistLook(int32 Seed)
{
	const uint32 U = static_cast<uint32>(Seed);
	FRideCyclistLook Look;
	Look.BodyIdx = static_cast<int32>(HashU32(U + 3) % Veloverse::Shapes::BodyCount);
	Look.BikeIdx = AmbientBikePalette[HashU32(U + 11) % UE_ARRAY_COUNT(AmbientBikePalette)];
	Look.SkinIdx = static_cast<int32>(HashU32(U + 17) % UE_ARRAY_COUNT(Veloverse::Kit::SkinTones));
	Look.HairIdx = static_cast<int32>(HashU32(U + 23) % UE_ARRAY_COUNT(Veloverse::Kit::Hairs));
	Look.JerseyIdx = static_cast<int32>(HashU32(U + 31) % UE_ARRAY_COUNT(Veloverse::Kit::Jerseys));
	Look.AccentIdx = static_cast<int32>(HashU32(U + 37) % UE_ARRAY_COUNT(Veloverse::Kit::Accents));
	Look.ShortsIdx = static_cast<int32>(HashU32(U + 41) % UE_ARRAY_COUNT(Veloverse::Kit::ShortsSwatches));
	Look.SocksIdx = static_cast<int32>(HashU32(U + 43) % UE_ARRAY_COUNT(Veloverse::Kit::SockSwatches));
	Look.HelmetIdx = static_cast<int32>(HashU32(U + 47) % UE_ARRAY_COUNT(Veloverse::Kit::Helmets));
	Look.ShoesIdx = static_cast<int32>(HashU32(U + 53) % UE_ARRAY_COUNT(Veloverse::Kit::ShoeSwatches));
	Look.GlovesIdx = static_cast<int32>(HashU32(U + 59) % UE_ARRAY_COUNT(Veloverse::Kit::GloveSwatches));
	return Look;
}

uint64 LevelSourceKey(const ULevel* Level)
{
	return static_cast<uint64>(reinterpret_cast<UPTRINT>(Level));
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

FTransform ToUeTransform(const FWorldPose& Pose)
{
	return FTransform(FRotator(0.0, Pose.YawDeg, 0.0),
	                  FVector(Pose.Pos.X * 100.0, Pose.Pos.Y * 100.0, Pose.Pos.Z * 100.0));
}

// SM_TP2_Bench's slats top out 59 cm over its foot, high for this figure: they sit at the front edge
// of the slats (36 cm ahead of the pivot), thighs sloping down, so the feet reach the ground.
constexpr double BenchSeatTopCm = 59.0;
constexpr double SitHipOverSeatCm = 9.0;
constexpr double SitHipForwardCm = 28.0;
constexpr double SitFootAheadCm = 45.0; // ankles ahead of the hips

// Poses one walker (walking, or standing or sitting still looking out at the water) with cached bone
// indices. A sitter's transform is on the ground under the bench pivot, facing the water.
template <typename FPredict>
void PoseWalker(UPoseableMeshComponent& Body, const TArray<FTransform>& Rest, int32 PelvisIdx, int32 Spine1Idx,
                int32 Spine2Idx, int32 Spine3Idx, int32 NeckIdx, int32 HeadIdx, const int32 ThighIdx[2],
                const int32 CalfIdx[2], const int32 FootIdx[2], const int32 BallIdx[2], const int32 UpperArmIdx[2],
                const int32 LowerArmIdx[2], const int32 HandIdx[2], double HipHeight, double UpperLegSq,
                double LowerLegSq, double LegReach, double UpperArmLen, double StrideClock, double ClockSeconds,
                int32 SeedIndex, double SpeedMps, const FTransform& Now, FPredict&& Predict,
                const FVector* GlanceTargetWorld, double SeatCm)
{
	const bool bSitting = SeatCm > 0.0; // the seat's height above the feet; 0 for everyone else
	Body.SetWorldTransform(Now);

	TArray<FTransform, TInlineAllocator<128>> Posed(Rest);
	TBitArray<> Placed(false, Rest.Num());
	auto Place = [&](int32 I, const FQuat& Rotation, const FVector& Location)
	{
		Posed[I].SetRotation(Rotation);
		Posed[I].SetLocation(Location);
		Placed[I] = true;
	};

	const bool bWalking = SpeedMps > 0.05;
	const double Weight = bWalking ? FMath::Clamp(SpeedMps / WalkerBaseSpeedMps, 0.0, 1.0) : 0.0;
	const double Period = WalkerBasePeriodS * FMath::Sqrt(HipHeight / 92.0);
	const double SpeedScale = bWalking ? FMath::Sqrt(FMath::Max(0.25, SpeedMps / WalkerBaseSpeedMps)) : 1.0;
	const double RealPeriod = Period / SpeedScale;
	const double Phase = FMath::Frac(StrideClock / Period + SeedIndex * 0.31);
	const double Swing = bWalking ? FMath::Cos(Phase * TWO_PI) : 0.0;
	const double Stand = bWalking ? FMath::Sin(Phase * TWO_PI) : 0.0;

	struct FLeg
	{
		int32 Thigh, Calf, Foot;
		FVector Ankle;
		FQuat Shoe;
	};
	FLeg Legs[2] = {
		{ThighIdx[0], CalfIdx[0], FootIdx[0], FVector::ZeroVector, FQuat::Identity},
		{ThighIdx[1], CalfIdx[1], FootIdx[1], FVector::ZeroVector, FQuat::Identity},
	};
	for (int32 I = 0; I < 2; ++I)
	{
		FLeg& Leg = Legs[I];
		const FVector Rested = Rest[Leg.Foot].GetLocation();
		const double Track = 0.72 * Rest[Leg.Thigh].GetLocation().Y;
		if (bSitting)
		{
			Leg.Ankle = FVector(SitHipForwardCm + SitFootAheadCm + (I == 0 ? 4.0 : -3.0), 1.1 * Track, Rested.Z);
			Leg.Shoe = Rest[Leg.Foot].GetRotation();
			continue;
		}
		if (!bWalking)
		{
			// Quiet standing stance: both feet flat on the concrete slab.
			Leg.Ankle = FVector(I == 0 ? 3.0 : -3.0, Track, Rested.Z);
			Leg.Shoe = Rest[Leg.Foot].GetRotation();
			continue;
		}
		const double P = FMath::Frac(Phase + I * 0.5);
		const double U = FMath::Max(0.0, (P - Lift) / (1 - Lift));
		// Lock each planted foot rigidly in world space across curves and lateral pair-folding.
		constexpr double Over = 0.26;
		const double PlantDt = (Over - P) * RealPeriod;
		const FTransform From = Predict(PlantDt);
		const FTransform To = Predict(PlantDt + RealPeriod);
		const FTransform Last = Predict(PlantDt - RealPeriod);
		FTransform Plant;
		Plant.Blend(From, To, FMath::SmoothStep(0., 1., U));
		const FTransform Relative = Plant.GetRelativeTransform(Now);
		const double Step = P < Over ? FVector::Distance(Last.GetLocation(), From.GetLocation())
		                             : FVector::Distance(From.GetLocation(), To.GetLocation());
		const double RefStep = FMath::Max(40.0, SpeedMps * 100.0 * RealPeriod);
		const double Pitch = FMath::DegreesToRadians(ShoePitch(P)) * FMath::Min(1., Step / RefStep);
		const double Pivot = Pitch > 0 ? Rest[BallIdx[I]].GetLocation().X - Rested.X : -5.;
		const FQuat Tip(FVector::RightVector, Pitch);
		const FVector Arm(-Pivot, 0, Rested.Z);
		const double Raise = FMath::Min(5., Step * 0.05 + 4 * From.GetRotation().AngularDistance(To.GetRotation()));
		Leg.Ankle = Relative.TransformPosition(FVector(Pivot, Track, 0) + Tip.RotateVector(Arm));
		Leg.Ankle.Z += Raise * FMath::Sin(PI * U);
		Leg.Shoe = Relative.GetRotation() * Tip * Rest[Leg.Foot].GetRotation();
	}

	struct FPiece
	{
		FQuat Turn;
		FVector From, To;
		FVector Move(const FVector& V) const { return To + Turn.RotateVector(V - From); }
	};
	const FPiece Still{FQuat::Identity, FVector::ZeroVector, FVector::ZeroVector};
	auto Trunk = [&](int32 Idx, const FPiece& Below, double Yaw, double Roll, double Lean)
	{
		const FTransform& Xf = Rest[Idx];
		const FQuat Turn = FQuat(FVector::UpVector, FMath::DegreesToRadians(Yaw)) *
		                   FQuat(FVector::ForwardVector, FMath::DegreesToRadians(Roll)) *
		                   FQuat(FVector::RightVector, FMath::DegreesToRadians(Lean));
		return FPiece{Turn, Xf.GetLocation(), Below.Move(Xf.GetLocation())};
	};
	auto Put = [&](int32 Idx, const FPiece& Piece) { Place(Idx, Piece.Turn * Rest[Idx].GetRotation(), Piece.To); };

	const double IdleBreath = bWalking ? 0.0 : FMath::Sin(ClockSeconds * 1.45 + SeedIndex * 1.7);
	const double IdleSway = bWalking || bSitting ? 0.0 : FMath::Sin(ClockSeconds * 0.55 + SeedIndex * 2.1);
	FPiece Pelvis =
	    Trunk(PelvisIdx, Still, 5 * Weight * Swing, bWalking ? -2.5 * Weight * Stand : 0.9 * IdleSway, 0);
	Pelvis.To.Y -= bWalking ? 1.6 * Weight * Stand : -0.8 * IdleSway;
	double Drop = 1.0 + (bWalking ? Weight * (0.8 + 3.2 * Swing * Swing) : 0.4);
	for (const FLeg& Leg : Legs)
	{
		const FVector Hip = Pelvis.Move(Rest[Leg.Thigh].GetLocation());
		const double Height = FMath::Sqrt(FMath::Max(0., LegReach * LegReach - FVector::DistSquaredXY(Hip, Leg.Ankle)));
		Drop = FMath::Max(Drop, Hip.Z - Leg.Ankle.Z - Height);
	}
	if (bSitting)
	{
		const FVector Hips = 0.5 * (Pelvis.Move(Rest[ThighIdx[0]].GetLocation()) +
		                            Pelvis.Move(Rest[ThighIdx[1]].GetLocation()));
		Pelvis.To.X += SitHipForwardCm - Hips.X;
		Pelvis.To.Z += SeatCm + SitHipOverSeatCm - Hips.Z;
	}
	else
	{
		Pelvis.To.Z -= Drop;
	}

	double Look = 0.0;
	if (bSitting)
	{
		Look = 24.0 * FMath::Sin(ClockSeconds * 0.23 + SeedIndex * 2.3) * FMath::Sin(ClockSeconds * 0.11 + SeedIndex);
	}
	else if (!bWalking)
	{
		// Standing spectators slowly gaze across the harbour water.
		Look = 16.0 * FMath::Sin(ClockSeconds * 0.38 + SeedIndex * 2.3);
	}
	else if (GlanceTargetWorld)
	{
		const double Glance = FMath::SmoothStep(0.55, 0.9, FMath::Sin(ClockSeconds * 0.55 + SeedIndex * 2.4));
		const double Beside = Now.InverseTransformPosition(*GlanceTargetWorld).Y / 80.0;
		Look = 30.0 * Glance * FMath::Clamp(Beside, -1., 1.);
	}

	const FPiece Waist =
	    Trunk(Spine1Idx, Pelvis, 1.5 * Weight * Swing, bWalking ? -0.5 * Weight * Stand : -0.4 * IdleSway,
	          bWalking ? 1.5 : 0.6 + 0.4 * IdleBreath);
	const FPiece Belly =
	    Trunk(Spine2Idx, Waist, -1.5 * Weight * Swing, bWalking ? 0.5 * Weight * Stand : 0.0,
	          bWalking ? 2.0 : 0.8 + 0.5 * IdleBreath);
	const FPiece Chest =
	    Trunk(Spine3Idx, Belly, -5 * Weight * Swing, bWalking ? 1.0 * Weight * Stand : 0.0,
	          bWalking ? 2.5 : 0.9 + 0.6 * IdleBreath);
	const FPiece Neck = Trunk(NeckIdx, Chest, -1.5 * Weight * Swing + 0.4 * Look, 0, bWalking ? 1.5 : 0.6);
	const FPiece Head = Trunk(HeadIdx, Neck, Look, 0, bWalking ? 1.0 : 0.4);
	Put(PelvisIdx, Pelvis);
	Put(Spine1Idx, Waist);
	Put(Spine2Idx, Belly);
	Put(Spine3Idx, Chest);
	Put(NeckIdx, Neck);
	Put(HeadIdx, Head);

	auto Aim = [&](int32 Joint, int32 Child, const FVector& Start, const FVector& End)
	{
		const FVector Axis = Rest[Child].GetLocation() - Rest[Joint].GetLocation();
		Place(Joint, FQuat::FindBetweenVectors(Axis, End - Start) * Rest[Joint].GetRotation(), Start);
	};
	for (const FLeg& Leg : Legs)
	{
		const FVector Hip = Pelvis.Move(Rest[Leg.Thigh].GetLocation());
		const FVector Line = Leg.Ankle - Hip;
		const double LineLen = FMath::Max(1e-3, Line.Size());
		const double Along = (UpperLegSq - LowerLegSq + Line.SizeSquared()) / (2 * LineLen);
		const FVector LineDir = Line / LineLen;
		const FVector Bend = FVector::VectorPlaneProject(FVector::ForwardVector, LineDir).GetSafeNormal();
		const FVector Knee = Hip + LineDir * Along + Bend * FMath::Sqrt(FMath::Max(0., UpperLegSq - Along * Along));
		Aim(Leg.Thigh, Leg.Calf, Hip, Knee);
		Aim(Leg.Calf, Leg.Foot, Knee, Leg.Ankle);
		Place(Leg.Foot, Leg.Shoe, Leg.Ankle);
	}
	for (int32 SideIdx = 0; SideIdx < 2; ++SideIdx)
	{
		const double Side = SideIdx == 0 ? -1.0 : 1.0;
		const FVector Shoulder = Chest.Move(Rest[UpperArmIdx[SideIdx]].GetLocation());
		if (bSitting)
		{
			// Hands resting on the thighs, elbows a little out and back.
			const FLeg& Leg = Legs[SideIdx];
			const FVector Hip = Pelvis.Move(Rest[Leg.Thigh].GetLocation());
			const FVector Knee = Posed[Leg.Calf].GetLocation();
			const FVector Wrist = FMath::Lerp(Hip, Knee, 0.55) + FVector(0, 0, 10.0 + 0.4 * IdleBreath);
			const double ForearmLen =
			    FVector::Distance(Rest[LowerArmIdx[SideIdx]].GetLocation(), Rest[HandIdx[SideIdx]].GetLocation());
			const FVector Line = Wrist - Shoulder;
			const double Len = FMath::Clamp(Line.Size(), 1.0, 0.999 * (UpperArmLen + ForearmLen));
			const FVector Dir = Line.GetSafeNormal();
			const double Along = (FMath::Square(UpperArmLen) - FMath::Square(ForearmLen) + Len * Len) / (2 * Len);
			const FVector Bend = FVector::VectorPlaneProject(FVector(-1.0, 0.7 * Side, 0), Dir).GetSafeNormal();
			const FVector Elbow = Shoulder + Dir * Along +
			                      Bend * FMath::Sqrt(FMath::Max(0., FMath::Square(UpperArmLen) - Along * Along));
			Aim(UpperArmIdx[SideIdx], LowerArmIdx[SideIdx], Shoulder, Elbow);
			Aim(LowerArmIdx[SideIdx], HandIdx[SideIdx], Elbow, Shoulder + Dir * Len);
			continue;
		}
		const double Late = bWalking ? FMath::Cos((Phase - 0.04) * TWO_PI) : 0.0;
		const double Sweep =
		    Side * Weight * Late * ((SideIdx == 0) == (SeedIndex % 2 == 0) ? 0.34 : 0.26);
		const double IdleArm = bWalking ? 0.0 : 0.025 * IdleBreath;
		const FVector Elbow =
		    Shoulder + FVector(Sweep - 0.08, Side * (0.15 + IdleArm), -1).GetSafeNormal() * UpperArmLen;
		Aim(UpperArmIdx[SideIdx], LowerArmIdx[SideIdx], Shoulder, Elbow);
		Aim(LowerArmIdx[SideIdx], HandIdx[SideIdx], Elbow, Elbow + FVector(1.25 * Sweep + 0.16, Side * 0.02, -1));
	}

	const USkinnedAsset* SkinnedAsset = Body.GetSkinnedAsset();
	if (!IsValid(SkinnedAsset))
	{
		return;
	}
	const FReferenceSkeleton& Ref = SkinnedAsset->GetRefSkeleton();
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

void FRideCyclistVisual::SetActive(bool bVisible, bool bCastShadow)
{
	if (Bike)
	{
		Bike->SetVisibility(bVisible, true);
		if (bVisible)
		{
			for (UStaticMeshComponent* Part : Parts)
			{
				if (Part)
				{
					Part->SetCastShadow(bCastShadow);
				}
			}
		}
	}
	if (Rider)
	{
		Rider->SetCastShadow(bVisible && bCastShadow);
		Rider->SetComponentTickEnabled(bVisible);
	}
}

void URideWorldLife::AddReferencedObjects(UObject* InThis, FReferenceCollector& Collector)
{
	URideWorldLife* This = CastChecked<URideWorldLife>(InThis);
	Super::AddReferencedObjects(InThis, Collector);

	for (FWalkerRig& Rig : This->WalkerRigs)
	{
		Collector.AddReferencedObject(Rig.Mesh, This);
	}
	for (FWalkerSlot& Slot : This->WalkerPool)
	{
		Collector.AddReferencedObject(Slot.Comp, This);
	}
	for (FCyclistSlot& Slot : This->CyclistPool)
	{
		Collector.AddReferencedObject(Slot.Visual.Bike, This);
		for (TObjectPtr<UStaticMeshComponent>& Part : Slot.Visual.Parts)
		{
			Collector.AddReferencedObject(Part, This);
		}
		Collector.AddReferencedObject(Slot.Visual.Rider, This);
		for (TObjectPtr<UMaterialInstanceDynamic>& Mid : Slot.Visual.KitMids)
		{
			Collector.AddReferencedObject(Mid, This);
		}
	}
	for (FCarArchetype& Arch : This->CarArchetypes)
	{
		for (TObjectPtr<UStaticMesh>& Mesh : Arch.BodyMeshes)
		{
			Collector.AddReferencedObject(Mesh, This);
		}
		for (FCarWheelSpec& Wheel : Arch.Wheels)
		{
			Collector.AddReferencedObject(Wheel.Mesh, This);
		}
	}
	for (FCarSlot& Slot : This->CarPool)
	{
		Collector.AddReferencedObject(Slot.Root, This);
		for (TObjectPtr<UStaticMeshComponent>& Mesh : Slot.AllMeshes)
		{
			Collector.AddReferencedObject(Mesh, This);
		}
		for (TObjectPtr<UMaterialInstanceDynamic>& Mid : Slot.BodyMids)
		{
			Collector.AddReferencedObject(Mid, This);
		}
		for (TObjectPtr<UMaterialInstanceDynamic>& Mid : Slot.TrimMids)
		{
			Collector.AddReferencedObject(Mid, This);
		}
		for (FCarWheelRig& Wheel : Slot.Wheels)
		{
			Collector.AddReferencedObject(Wheel.Pivot, This);
			Collector.AddReferencedObject(Wheel.Mesh, This);
		}
	}
	for (FBird& Bird : This->Birds)
	{
		Collector.AddReferencedObject(Bird.Mesh, This);
		Collector.AddReferencedObject(Bird.GullComp, This);
	}
}

void URideWorldLife::Init(UWorld* World, ARidePawn* Owner, const FVector& InitialFocus)
{
	if (!World || !Owner)
	{
		return;
	}
	BoatGroups.Reset();
	for (FBird& B : Birds)
	{
		if (B.Mesh)
		{
			B.Mesh->DestroyComponent();
		}
		if (B.GullComp)
		{
			B.GullComp->DestroyComponent();
		}
	}
	Birds.Reset();
	ScannedPropSources.Reset();
	ScannedTrafficSources.Reset();
	Clock = 0.0;
	FrameCounter = 0;
	SurfaceProbeCursor = 0;
	TrafficProbeCursor = 0;
	SurfaceProbeAccum = 0.0;
	TrafficProbeAccum = 0.0;
	LogAccum = 0.0;
	QualityCheckAccum = 0.0;
	LastTrafficMs = 0.0;
	LastVisibleCars = 0;
	bWaterSideResolved = false;

	int32 LifeEnabled = 1;
	FParse::Value(FCommandLine::Get(), TEXT("RideLakefrontLife="), LifeEnabled);
	bLakefrontEnabled = LifeEnabled != 0;
	int32 TrafficEnabled = 1;
	FParse::Value(FCommandLine::Get(), TEXT("RideTraffic="), TrafficEnabled);
	bTrafficEnabled = TrafficEnabled != 0;
	ForcedCarType = INDEX_NONE;
	FString CarTypeArg;
	if (FParse::Value(FCommandLine::Get(), TEXT("RideCarType="), CarTypeArg))
	{
		if (CarTypeArg.Equals(TEXT("Saloon"), ESearchCase::IgnoreCase)) ForcedCarType = static_cast<int32>(Veloverse::Traffic::ECarType::Saloon);
		else if (CarTypeArg.Equals(TEXT("Hatch"), ESearchCase::IgnoreCase)) ForcedCarType = static_cast<int32>(Veloverse::Traffic::ECarType::Hatch);
		else if (CarTypeArg.Equals(TEXT("Estate"), ESearchCase::IgnoreCase)) ForcedCarType = static_cast<int32>(Veloverse::Traffic::ECarType::Estate);
		else if (CarTypeArg.Equals(TEXT("Taxi"), ESearchCase::IgnoreCase)) ForcedCarType = static_cast<int32>(Veloverse::Traffic::ECarType::Taxi);
		else if (CarTypeArg.Equals(TEXT("Van"), ESearchCase::IgnoreCase)) ForcedCarType = static_cast<int32>(Veloverse::Traffic::ECarType::Van);
	}
	int32 RoadRidersEnabled = 1;
	FParse::Value(FCommandLine::Get(), TEXT("RideRoadRiders="), RoadRidersEnabled);
	bRoadRidersEnabled = RoadRidersEnabled != 0;
	// -RideRoadStage=S: S seconds into the ride, one rider to pass and one coming, for captures.
	RoadStageS = -1.f;
	FParse::Value(FCommandLine::Get(), TEXT("RideRoadStage="), RoadStageS);
	int32 BirdsEnabled = 1; // -RideBirds=0 rides without birds, for paired frame-time benches
	FParse::Value(FCommandLine::Get(), TEXT("RideBirds="), BirdsEnabled);
	bBirdsEnabled = BirdsEnabled != 0;
	GullProbe.Empty();
	FParse::Value(FCommandLine::Get(), TEXT("RideGullProbe="), GullProbe, false);
	bLogLife = FParse::Param(FCommandLine::Get(), TEXT("RideLifeLog"));
	bGullsInitialized = false;
	BirdMsAccum = 0.0;
	BirdMsPeak = 0.0;
	BirdMsRunPeak = 0.0;
	BirdTracePeak = 0.0;
	BirdMsFrames = 0;
	BirdLogAccum = 0.0;
	bHasLastCamLoc = false;
	BirdZoneFrames = 0;
	BirdFrames3x8 = 0;
	BirdFrames1x25 = 0;

	// 1. Preload walker skeletal meshes & bone caches once per ride.
	ClearLakefront();
	ClearTraffic();
	ClearRoadRiders();
	WalkerRigs.Reset();
	if (bLakefrontEnabled)
	{
		for (const TCHAR* Outfit : Outfits)
		{
			const FString Name = FString::Printf(TEXT("SK_Walker_%s"), Outfit);
			const FSoftObjectPath Path(FString::Printf(TEXT("/Game/Rider/Walkers/%s.%s"), *Name, *Name));
			USkeletalMesh* Mesh = Cast<USkeletalMesh>(Path.TryLoad());
			if (!Mesh)
			{
				UE_LOG(LogTemp, Warning, TEXT("RIDE lakefront: no %s (scripts/import_walkers.py)"), *Name);
				continue;
			}
			const FReferenceSkeleton& Ref = Mesh->GetRefSkeleton();
			FWalkerRig Rig;
			Rig.Mesh = Mesh;
			Rig.Pelvis = Ref.FindBoneIndex(TEXT("pelvis"));
			Rig.Spine1 = Ref.FindBoneIndex(TEXT("spine_01"));
			Rig.Spine2 = Ref.FindBoneIndex(TEXT("spine_02"));
			Rig.Spine3 = Ref.FindBoneIndex(TEXT("spine_03"));
			Rig.Neck = Ref.FindBoneIndex(TEXT("neck_01"));
			Rig.Head = Ref.FindBoneIndex(TEXT("head"));
			Rig.Thigh[0] = Ref.FindBoneIndex(TEXT("thigh_l"));
			Rig.Thigh[1] = Ref.FindBoneIndex(TEXT("thigh_r"));
			Rig.Calf[0] = Ref.FindBoneIndex(TEXT("calf_l"));
			Rig.Calf[1] = Ref.FindBoneIndex(TEXT("calf_r"));
			Rig.Foot[0] = Ref.FindBoneIndex(TEXT("foot_l"));
			Rig.Foot[1] = Ref.FindBoneIndex(TEXT("foot_r"));
			Rig.Ball[0] = Ref.FindBoneIndex(TEXT("ball_l"));
			Rig.Ball[1] = Ref.FindBoneIndex(TEXT("ball_r"));
			Rig.UpperArm[0] = Ref.FindBoneIndex(TEXT("upperarm_l"));
			Rig.UpperArm[1] = Ref.FindBoneIndex(TEXT("upperarm_r"));
			Rig.LowerArm[0] = Ref.FindBoneIndex(TEXT("lowerarm_l"));
			Rig.LowerArm[1] = Ref.FindBoneIndex(TEXT("lowerarm_r"));
			Rig.Hand[0] = Ref.FindBoneIndex(TEXT("hand_l"));
			Rig.Hand[1] = Ref.FindBoneIndex(TEXT("hand_r"));
			const bool bPosable =
			    Rig.Pelvis != INDEX_NONE && Rig.Spine1 != INDEX_NONE && Rig.Spine2 != INDEX_NONE &&
			    Rig.Spine3 != INDEX_NONE && Rig.Neck != INDEX_NONE && Rig.Head != INDEX_NONE &&
			    Rig.Thigh[0] != INDEX_NONE && Rig.Thigh[1] != INDEX_NONE && Rig.Calf[0] != INDEX_NONE &&
			    Rig.Calf[1] != INDEX_NONE && Rig.Foot[0] != INDEX_NONE && Rig.Foot[1] != INDEX_NONE &&
			    Rig.Ball[0] != INDEX_NONE && Rig.Ball[1] != INDEX_NONE && Rig.UpperArm[0] != INDEX_NONE &&
			    Rig.UpperArm[1] != INDEX_NONE && Rig.LowerArm[0] != INDEX_NONE && Rig.LowerArm[1] != INDEX_NONE &&
			    Rig.Hand[0] != INDEX_NONE && Rig.Hand[1] != INDEX_NONE;
			if (!bPosable)
			{
				UE_LOG(LogTemp, Warning, TEXT("RIDE lakefront: %s has another rig"), *Mesh->GetName());
				continue;
			}
			Rig.RestPose = Ref.GetRefBonePose();
			for (int32 Bone = 1; Bone < Rig.RestPose.Num(); ++Bone)
			{
				Rig.RestPose[Bone] *= Rig.RestPose[Ref.GetParentIndex(Bone)];
			}
			const FVector Hip = Rig.RestPose[Rig.Thigh[0]].GetLocation();
			const FVector Knee = Rig.RestPose[Rig.Calf[0]].GetLocation();
			const FVector Ankle = Rig.RestPose[Rig.Foot[0]].GetLocation();
			Rig.HipHeight = Hip.Z;
			Rig.UpperLegSq = FVector::DistSquared(Hip, Knee);
			Rig.LowerLegSq = FVector::DistSquared(Knee, Ankle);
			Rig.LegReach = 0.995 * (FVector::Distance(Hip, Knee) + FVector::Distance(Knee, Ankle));
			Rig.UpperArmLen = FVector::Distance(Rig.RestPose[Rig.UpperArm[0]].GetLocation(),
			                                    Rig.RestPose[Rig.LowerArm[0]].GetLocation());
			WalkerRigs.Add(MoveTemp(Rig));
		}
	}

	// 2. Build the lakefront corridor & harbour traffic frame from DA_RideTrack's road network.
	UnbindWorld();
	BindWorld(World);
	OwnerPawn = Owner;
	InitLakefront(World, Owner);
	InitTraffic(Owner);
	if (QualityTier < 0)
	{
		QualityTier = DetectQualityTier(Owner);
	}
	Cattle = NewObject<URideCattle>(this);
	Cattle->Init(World, Owner, Owner->RoadGraphTrack());

	// 3. Discover floating harbour boats, lakefront obstacles & parked cars in already-loaded levels.
	bool bPropsChanged = false;
	bool bTrafficChanged = false;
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
		bPropsChanged |= DiscoverComponent(Comp, Level, bTrafficChanged);
	}
	if (bPropsChanged && LakefrontSim.Valid())
	{
		LakefrontSim.RebuildStandingAgents();
	}
	if (bTrafficChanged && TrafficSim.Valid())
	{
		TrafficSim.RebuildAvenues();
		UE_LOG(LogTemp, Display, TEXT("RIDE traffic: %d avenues, %d virtual cars (pool %d, quality=%d)"),
		       static_cast<int32>(TrafficSim.GetAvenues().size()), static_cast<int32>(TrafficSim.GetCars().size()),
		       CarPool.Num(), QualityTier);
	}

	// 4. Discover WindDirectionalSource for gentle organic sea-breeze gusts.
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

	// 5. Spawn soaring coastal gulls & woodland birds around the rider's sky.
	GullMesh = nullptr;
	GullNumBones = 0;
	for (int32 C = 0; C < 3; ++C)
	{
		GullClips[C] = FBakedGullClip();
	}
	if (bBirdsEnabled)
	{
		GullMesh = LoadObject<USkeletalMesh>(nullptr, TEXT("/Game/Wildlife/Gull/SK_Gull.SK_Gull"));
		static const TCHAR* GullClipNames[3] = {TEXT("Glide"), TEXT("Flap"), TEXT("Settle")};
		UAnimSequence* LoadedAnims[3] = {nullptr, nullptr, nullptr};
		for (int32 C = 0; C < 3; ++C)
		{
			const FString Path =
			    FString::Printf(TEXT("/Game/Wildlife/Gull/A_Gull_%s.A_Gull_%s"), GullClipNames[C], GullClipNames[C]);
			LoadedAnims[C] = LoadObject<UAnimSequence>(nullptr, *Path);
			if (!LoadedAnims[C])
			{
				GullMesh = nullptr;
			}
		}
		if (GullMesh)
		{
			// Pre-sample the 24 Hz keyframes once on Init so runtime posing blends from L1 memory
			// instead of decompressing UAnimSequence tracks per bone every frame.
			const FReferenceSkeleton& Ref = GullMesh->GetRefSkeleton();
			const TArray<FTransform>& Bind = Ref.GetRefBonePose();
			GullNumBones = Ref.GetNum();
			for (int32 C = 0; C < 3; ++C)
			{
				const UAnimSequence* Anim = LoadedAnims[C];
				const USkeleton* Skel = Anim->GetSkeleton();
				const double PlayLen = static_cast<double>(Anim->GetPlayLength());
				const int32 Intervals = FMath::Max(1, FMath::RoundToInt32(PlayLen * Veloverse::Gull::ClipFps));
				FBakedGullClip& Baked = GullClips[C];
				Baked.Intervals = Intervals;
				Baked.PlayLength = PlayLen;
				Baked.Keys.SetNum((Intervals + 1) * GullNumBones);
				TArray<int32, TInlineAllocator<32>> SkelMap;
				SkelMap.SetNum(GullNumBones);
				for (int32 Bone = 0; Bone < GullNumBones; ++Bone)
				{
					SkelMap[Bone] =
					    Skel ? Skel->GetReferenceSkeleton().FindBoneIndex(Ref.GetBoneName(Bone)) : INDEX_NONE;
				}
				for (int32 K = 0; K <= Intervals; ++K)
				{
					const double TSample = (static_cast<double>(K) / static_cast<double>(Intervals)) * PlayLen;
					const FAnimExtractContext Ctx(TSample);
					const int32 Base = K * GullNumBones;
					for (int32 Bone = 0; Bone < GullNumBones; ++Bone)
					{
						FTransform Out = Bind[Bone];
						if (SkelMap[Bone] != INDEX_NONE)
						{
							Anim->GetBoneTransform(Out, FSkeletonPoseBoneIndex(SkelMap[Bone]), Ctx, false);
						}
						Baked.Keys[Base + Bone] = Out;
					}
				}
			}
		}
		else
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE birds: /Game/Wildlife/Gull is missing; falling back to procedural gulls"));
		}

		auto MakeGullComp = [&]() -> UPoseableMeshComponent*
		{
			UPoseableMeshComponent* Comp = NewObject<UPoseableMeshComponent>(Owner);
			Comp->SetMobility(EComponentMobility::Movable);
			Comp->SetCastShadow(false);
			Comp->SetCollisionEnabled(ECollisionEnabled::NoCollision);
			if (IsValid(GullMesh))
			{
				Comp->SetSkinnedAssetAndUpdate(GullMesh);
			}
			Comp->SetUsingAbsoluteLocation(true);
			Comp->SetUsingAbsoluteRotation(true);
			Comp->SetUsingAbsoluteScale(true);
			Comp->SetVisibility(false);
			Comp->RegisterComponent();
			return Comp;
		};

		if (!GullProbe.IsEmpty() && GullMesh)
		{
			FBird B;
			B.GullComp = MakeGullComp();
			B.Wingspan = static_cast<float>(Veloverse::Gull::NativeWingspanCm);
			B.bDark = false;
			B.bPlacedInZone = true;
			Birds.Add(MoveTemp(B));
		}
		else
		{
			UMaterialInterface* BaseMat = UMaterial::GetDefaultMaterial(MD_Surface);
			constexpr int32 BirdCount = 16;
			Birds.Reserve(BirdCount);
			for (int32 I = 0; I < BirdCount; ++I)
			{
				FBird B;
				const float F = static_cast<float>(I) / static_cast<float>(BirdCount);
				const float Az = F * TWO_PI + 0.4f;
				const float Dist = 5000.f + (I % 5) * 4200.f;
				B.Center = InitialFocus + FVector(FMath::Cos(Az) * Dist, FMath::Sin(Az) * Dist, 0.f);
				B.Radius = 6500.f + (I % 4) * 3200.f;
				B.Altitude = 2600.f + (I % 6) * 950.f;
				B.Angle = F * TWO_PI * 2.3f;
				B.AngularSpeed = (I % 2 == 0 ? 1.f : -1.f) * (0.11f + (I % 4) * 0.025f);
				B.FlapPhase = F * TWO_PI * 5.f;
				B.GlideCycle = F * static_cast<float>(Veloverse::Gull::CycleSec);
				B.bDark = (I >= 12);
				B.Wingspan = B.bDark ? 165.f : static_cast<float>(Veloverse::Gull::WingspanCm(I));

				if (!B.bDark && GullMesh)
				{
					const double RadiusM = Veloverse::Gull::OrbitRadiusM(I, false);
					B.Radius = static_cast<float>(RadiusM * 100.0);
					B.Altitude = static_cast<float>(Veloverse::Gull::OrbitAltitudeM(I, false) * 100.0);
					B.AngularSpeed = static_cast<float>(Veloverse::Gull::AngularSpeedRad(I, RadiusM));
					B.GullComp = MakeGullComp();
					B.bLow = false;
					B.RecentreCount = 0;
					B.RecentreWait = static_cast<double>(I) * Veloverse::Gull::ZoneEntryStaggerSec;
					B.PoseWait = (static_cast<double>(I) / 12.0) * 0.08;
				}
				else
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
					B.Mesh = Comp;
					BuildBirdMesh(Comp, B.Wingspan, 0.f, B.bDark);
				}
				Birds.Add(MoveTemp(B));
			}
		}
	}

	UE_LOG(LogTemp, Display,
	       TEXT("RIDE world life: %d bobbing boats (%d groups), %d soaring birds (gull=%s), wind=%s, lakefront=%s, traffic=%s"),
	       ActiveBoatCount(), ActiveGroupCount(), Birds.Num(), GullMesh ? TEXT("skeletal") : TEXT("procedural"),
	       WindSource.IsValid() ? TEXT("yes") : TEXT("no"),
	       bLakefrontEnabled ? (LakefrontSim.Valid() ? TEXT("on") : TEXT("no-lakefront-roads")) : TEXT("off"),
	       bTrafficEnabled ? (TrafficSim.Valid() ? TEXT("on") : TEXT("no-city-grid")) : TEXT("off"));
}

int32 URideWorldLife::DetectQualityTier(const ARidePawn* Owner) const
{
	// Read live Scalability levels so runtime quality switches (-RideSwitchQuality / graphics offers)
	// take effect even when -RideQuality=N seeded the initial preset at launch.
	const Scalability::FQualityLevels Live = Scalability::GetQualityLevels();
	int32 Q = Live.GetSingleQualityLevel();
	if (Q < 0)
	{
		Q = Live.ViewDistanceQuality;
	}
	if (Q < 0)
	{
		if (const UGameUserSettings* Settings = UGameUserSettings::GetGameUserSettings())
		{
			Q = Settings->GetOverallScalabilityLevel();
			if (Q < 0)
			{
				Q = Settings->GetViewDistanceQuality();
			}
		}
	}
	if (Q < 0)
	{
		int32 CmdQ = -1;
		if (FParse::Value(FCommandLine::Get(), TEXT("RideQuality="), CmdQ) && CmdQ >= 0)
		{
			Q = CmdQ;
		}
		else if (Owner && Owner->Profile.GraphicsQuality >= 0)
		{
			Q = Owner->Profile.GraphicsQuality;
		}
		else
		{
			Q = 1;
		}
	}
	return FMath::Clamp(Q, 0, 3);
}

void URideWorldLife::InitLakefront(UWorld* World, ARidePawn* Owner)
{
	if (!bLakefrontEnabled || !Owner)
	{
		return;
	}
	const URideTrack* GraphTrack = Owner->RoadGraphTrack();
	if (!GraphTrack || GraphTrack->NetRoads.IsEmpty())
	{
		return;
	}
	const Veloverse::FRoadNetwork Net = GraphTrack->Network();
	const std::vector<Veloverse::FPoint3> Stitched = ExtractStitchedPath(Net);
	if (Stitched.empty())
	{
		return;
	}
	FCorridor Corridor;
	if (!Corridor.Build(Stitched, SampleStepM))
	{
		return;
	}
	bInnerPromenade = InnerPromenade(Net) != nullptr;
	if (bInnerPromenade)
	{
		// Water is left on HW. Landscape traces would seat people under the paving.
		Corridor.SetWaterSide(-1.0);
		for (FSample& Sample : Corridor.MutableSamples())
		{
			Sample.bSurfaceConfirmed = true;
		}
	}
	QualityTier = DetectQualityTier(Owner);
	const FQualityConfig Cfg = QualityConfig(QualityTier);
	if (!LakefrontSim.Init(Corridor, Cfg))
	{
		return;
	}
	bWaterSideResolved = bInnerPromenade;
	ResolveWaterSide(World, Owner);
	BuildPools(Owner, Cfg);

	UE_LOG(LogTemp, Display,
	       TEXT("RIDE lakefront: %.0f m corridor, waterSide=%.0f, quality=%d (pool %d walkers), %d virtual agents"),
	       LakefrontSim.GetCorridor().Length(), LakefrontSim.GetCorridor().WaterSide(), QualityTier,
	       WalkerPool.Num(), static_cast<int32>(LakefrontSim.GetAgents().size()));
}

void URideWorldLife::ResolveWaterSide(UWorld* World, ARidePawn* Owner)
{
	if (!World || !Owner || !LakefrontSim.Valid() || bWaterSideResolved)
	{
		return;
	}
	const FCorridor& C = LakefrontSim.GetCorridor();
	const double Len = C.Length();
	FCollisionQueryParams Params(SCENE_QUERY_STAT(LakefrontWaterSide), false, Owner);
	int32 RightLower = 0;
	int32 LeftLower = 0;
	constexpr int32 Probes = 11;
	for (int32 K = 1; K <= Probes; ++K)
	{
		const double S = (Len * K) / (Probes + 1);
		const FSample P = C.SampleAt(S);
		const FVector Right(-P.Ty, P.Tx, 0.0);
		const FVector RoadCm(P.Pos.X * 100.0, P.Pos.Y * 100.0, P.Pos.Z * 100.0);
		const FVector PosR = RoadCm + Right * 1600.0;
		const FVector PosL = RoadCm - Right * 1600.0;
		FHitResult HitR, HitL;
		const bool bR = World->LineTraceSingleByChannel(HitR, PosR + FVector(0, 0, 800), PosR - FVector(0, 0, 1500),
		                                                ECC_Visibility, Params);
		const bool bL = World->LineTraceSingleByChannel(HitL, PosL + FVector(0, 0, 800), PosL - FVector(0, 0, 1500),
		                                                ECC_Visibility, Params);
		if (!bR && !bL)
		{
			continue;
		}
		const double ZR = bR ? HitR.ImpactPoint.Z : (RoadCm.Z - 1500.0);
		const double ZL = bL ? HitL.ImpactPoint.Z : (RoadCm.Z - 1500.0);
		if (ZR + 120.0 < ZL)
		{
			++RightLower;
		}
		else if (ZL + 120.0 < ZR)
		{
			++LeftLower;
		}
	}
	if (RightLower + LeftLower >= 2)
	{
		const double Side = RightLower >= LeftLower ? 1.0 : -1.0;
		LakefrontSim.SetWaterSide(Side);
		bWaterSideResolved = true;
		UE_LOG(LogTemp, Display, TEXT("RIDE lakefront: water side resolved to %.0f (+%d / -%d votes)"), Side,
		       RightLower, LeftLower);
	}
}

void URideWorldLife::ProbePromenadeHeights(UWorld* World, ARidePawn* Owner, const FVector& RiderLoc)
{
	if (!World || !Owner || !LakefrontSim.Valid() || !bWaterSideResolved)
	{
		return;
	}
	FCorridor& C = LakefrontSim.MutableCorridor();
	std::vector<FSample>& Samples = C.MutableSamples();
	if (Samples.empty())
	{
		return;
	}
	const double RiderXM = RiderLoc.X / 100.0;
	const double RiderYM = RiderLoc.Y / 100.0;
	const double MaxProbeSq = FMath::Square(LakefrontSim.GetQuality().CullExitM);
	FCollisionQueryParams Params(SCENE_QUERY_STAT(LakefrontSlabZ), false, Owner);
	int32 Probed = 0;
	constexpr int32 Stride = 5; // probe every 10 m and interpolate the intermediate samples
	const size_t SlotCount = (Samples.size() + Stride - 1) / Stride;
	size_t Slot = SurfaceProbeCursor % SlotCount;
	for (size_t Checked = 0; Checked < SlotCount && Probed < 4; ++Checked)
	{
		const size_t I = Slot * Stride;
		Slot = (Slot + 1) % SlotCount;
		FSample& S = Samples[I];
		if (S.bSurfaceConfirmed)
		{
			continue;
		}
		const double Dx = S.Pos.X - RiderXM;
		const double Dy = S.Pos.Y - RiderYM;
		if (Dx * Dx + Dy * Dy > MaxProbeSq)
		{
			continue;
		}
		const double Rx = -S.Ty * C.WaterSide();
		const double Ry = S.Tx * C.WaterSide();
		const FVector AtCm((S.Pos.X + Rx * WalkOuterOffsetM) * 100.0, (S.Pos.Y + Ry * WalkOuterOffsetM) * 100.0,
		                   (S.Pos.Z + SlabOffsetAboveNetM) * 100.0);
		FHitResult Hit;
		if (World->LineTraceSingleByChannel(Hit, AtCm + FVector(0, 0, 120), AtCm - FVector(0, 0, 150),
		                                    ECC_Visibility, Params) &&
		    Hit.ImpactNormal.Z > 0.9f)
		{
			const double HitZM = Hit.ImpactPoint.Z / 100.0;
			// The deck is laid from the trail's height, so it can sit lower than that (where the
			// trail climbs) but never far above: collision found higher up isn't what's drawn, and
			// stood everyone 37 cm off the Lakefront promenade.
			const double Above = HitZM - (S.Pos.Z + SlabOffsetAboveNetM);
			if (Above > -0.6 && Above < 0.1)
			{
				S.SurfaceZ = HitZM;
				S.bSurfaceConfirmed = true;
				// Copy gently to nearby unconfirmed samples for smooth continuity until neighbours confirm.
				for (size_t J = (I > 2 ? I - 2 : 0); J <= FMath::Min(Samples.size() - 1, I + 2); ++J)
				{
					if (!Samples[J].bSurfaceConfirmed)
					{
						Samples[J].SurfaceZ = HitZM + (Samples[J].Pos.Z - S.Pos.Z);
					}
				}
			}
		}
		++Probed;
	}
	SurfaceProbeCursor = Slot;
}

void URideWorldLife::BuildPools(ARidePawn* Owner, const FQualityConfig& Cfg)
{
	// Destroy any previous pool components first.
	for (FWalkerSlot& Slot : WalkerPool)
	{
		if (Slot.Comp)
		{
			Slot.Comp->DestroyComponent();
		}
	}
	WalkerPool.Reset();

	if (!Owner)
	{
		return;
	}
	if (WalkerRigs.Num() > 0)
	{
		const int32 Limit = bInnerPromenade ? 3 : Cfg.MaxVisibleWalkers;
		WalkerPool.Reserve(Limit);
		for (int32 I = 0; I < Limit; ++I)
		{
			const int32 RigIdx = I % WalkerRigs.Num();
			if (!WalkerRigs.IsValidIndex(RigIdx) || !IsValid(WalkerRigs[RigIdx].Mesh))
			{
				continue;
			}
			UPoseableMeshComponent* Comp = NewObject<UPoseableMeshComponent>(Owner);
			Comp->SetMobility(EComponentMobility::Movable);
			Comp->SetCollisionEnabled(ECollisionEnabled::NoCollision);
			Comp->SetSkinnedAssetAndUpdate(WalkerRigs[RigIdx].Mesh);
			Comp->SetCastShadow(false);
			Comp->SetVisibility(false, true);
			Comp->RegisterComponent();

			FWalkerSlot Slot;
			Slot.Comp = Comp;
			Slot.RigIdx = RigIdx;
			WalkerPool.Add(MoveTemp(Slot));
		}
	}
}

void URideWorldLife::ClearLakefront()
{
	for (FWalkerSlot& Slot : WalkerPool)
	{
		if (Slot.Comp)
		{
			Slot.Comp->DestroyComponent();
		}
	}
	WalkerPool.Reset();
	LakefrontSim.Reset();
	SurfaceProbeCursor = 0;
	bWaterSideResolved = false;
}

void URideWorldLife::InitTraffic(ARidePawn* Owner)
{
	if (!bTrafficEnabled || !Owner)
	{
		return;
	}
	const URideTrack* GraphTrack = Owner->RoadGraphTrack();
	if (!GraphTrack || GraphTrack->NetRoads.IsEmpty())
	{
		return;
	}
	const Veloverse::FRoadNetwork Net = GraphTrack->Network();
	if (QualityTier < 0)
	{
		QualityTier = DetectQualityTier(Owner);
	}
	const Veloverse::Traffic::FQualityConfig Cfg = Veloverse::Traffic::QualityConfig(QualityTier);
	if (!TrafficSim.Init(Net, Cfg))
	{
		return;
	}

	CarArchetypes.Reset();
	CarArchetypes.SetNum(Veloverse::Traffic::CarTypeCount);
	LoadedCarMeshes.Reset();
	CarHeadMid = nullptr;
	CarTailMid = nullptr;
	LastCarHeadStrength = -1.f;
	LastCarTailStrength = -1.f;

	if (UMaterialInterface* HeadMat = Cast<UMaterialInterface>(
	        FSoftObjectPath(TEXT("/Game/World/CityProps/HarbourCars/M_Car_Head.M_Car_Head")).TryLoad()))
	{
		CarHeadMid = UMaterialInstanceDynamic::Create(HeadMat, this);
	}
	if (UMaterialInterface* TailMat = Cast<UMaterialInterface>(
	        FSoftObjectPath(TEXT("/Game/World/CityProps/HarbourCars/M_Car_Tail.M_Car_Tail")).TryLoad()))
	{
		CarTailMid = UMaterialInstanceDynamic::Create(TailMat, this);
	}

	int32 LoadedArchetypeCount = 0;
	auto LoadArchetype = [&](Veloverse::Traffic::ECarType Type, const TCHAR* Name, const TCHAR* WheelName)
	{
		const int32 TypeIdx = static_cast<int32>(Type);
		FCarArchetype Arch;
		Arch.Name = Name;
		Arch.Scale = 1.0;
		Arch.bTintBody = Veloverse::Traffic::CarUsesCustomPaint(TypeIdx);

		const FString BodyRel = FString::Printf(TEXT("HarbourCars/%s"), Name);
		const FString WheelRel = FString::Printf(TEXT("HarbourCars/%s"), WheelName);
		if (UStaticMesh* BodyMesh = LoadCityMesh(*BodyRel))
		{
			LoadedCarMeshes.AddUnique(BodyMesh);
			Arch.BodyMeshes.Add(BodyMesh);
		}
		if (UStaticMesh* WheelMesh = LoadCityMesh(*WheelRel))
		{
			LoadedCarMeshes.AddUnique(WheelMesh);
			const std::array<Veloverse::Traffic::FWheelHubPlacement, 4> Hubs =
			    Veloverse::Traffic::WheelHubsForType(Type);
			for (const Veloverse::Traffic::FWheelHubPlacement& Hub : Hubs)
			{
				FCarWheelSpec W;
				W.Mesh = WheelMesh;
				W.HubLocalCm = FVector(Hub.XCm, Hub.YCm, Hub.ZCm);
				W.UnscaledRadiusM = Hub.RadiusM;
				W.MeshYawDeg = Hub.MeshYawDeg;
				Arch.Wheels.Add(MoveTemp(W));
			}
		}
		if (Arch.BodyMeshes.Num() > 0 && Arch.Wheels.Num() == 4)
		{
			Arch.bLoaded = true;
			++LoadedArchetypeCount;
		}
		else
		{
			Arch.BodyMeshes.Reset();
			Arch.Wheels.Reset();
			Arch.bLoaded = false;
			UE_LOG(LogTemp, Warning, TEXT("RIDE traffic: missing HarbourCars meshes for %s (skipping type)"), Name);
		}
		// Keep fixed ECarType indices so a missing asset never shifts or substitutes another body.
		CarArchetypes[TypeIdx] = MoveTemp(Arch);
	};

	// Order matches Veloverse::Traffic::ECarType: Saloon, Hatch, Estate, Taxi, Van.
	LoadArchetype(Veloverse::Traffic::ECarType::Saloon, TEXT("Saloon"), TEXT("SaloonWheel"));
	LoadArchetype(Veloverse::Traffic::ECarType::Hatch, TEXT("Hatch"), TEXT("HatchWheel"));
	LoadArchetype(Veloverse::Traffic::ECarType::Estate, TEXT("Estate"), TEXT("EstateWheel"));
	LoadArchetype(Veloverse::Traffic::ECarType::Taxi, TEXT("Taxi"), TEXT("SaloonWheel"));
	LoadArchetype(Veloverse::Traffic::ECarType::Van, TEXT("Van"), TEXT("VanWheel"));

	BuildCarPool(Owner, Cfg);
	UE_LOG(LogTemp, Display, TEXT("RIDE traffic: loaded %d/%d HarbourCars car archetypes, quality=%d (pool %d cars)"),
	       LoadedArchetypeCount, Veloverse::Traffic::CarTypeCount, QualityTier, CarPool.Num());
}

void URideWorldLife::ConfigureCarSlot(ARidePawn* Owner, FCarSlot& Slot, int32 ArchIdx)
{
	if (!Owner || !CarArchetypes.IsValidIndex(ArchIdx) || !CarArchetypes[ArchIdx].bLoaded)
	{
		return;
	}
	const FCarArchetype& Arch = CarArchetypes[ArchIdx];
	auto BindBodyMaterials = [&](UStaticMeshComponent* Comp)
	{
		const TArray<FName> SlotNames = Comp->GetMaterialSlotNames();
		for (int32 MatIdx = 0; MatIdx < Comp->GetNumMaterials(); ++MatIdx)
		{
			UMaterialInterface* Mat = Comp->GetMaterial(MatIdx);
			if (!Mat)
			{
				continue;
			}
			const FName SlotName = SlotNames.IsValidIndex(MatIdx) ? SlotNames[MatIdx] : NAME_None;
			if (SlotName == TEXT("Head") && CarHeadMid)
			{
				Comp->SetMaterial(MatIdx, CarHeadMid);
				continue;
			}
			if (SlotName == TEXT("Tail") && CarTailMid)
			{
				Comp->SetMaterial(MatIdx, CarTailMid);
				continue;
			}
			FLinearColor UnusedColor;
			if (Arch.bTintBody && Mat->GetVectorParameterValue(FMaterialParameterInfo(TEXT("Tint")), UnusedColor))
			{
				if (UMaterialInstanceDynamic* Mid = Comp->CreateDynamicMaterialInstance(MatIdx, Mat))
				{
					Slot.BodyMids.Add(Mid);
				}
				continue;
			}
			float UnusedScalar = 0.f;
			if (Mat->GetScalarParameterValue(FMaterialParameterInfo(TEXT("PlateIndex")), UnusedScalar))
			{
				if (UMaterialInstanceDynamic* Mid = Comp->CreateDynamicMaterialInstance(MatIdx, Mat))
				{
					Slot.TrimMids.Add(Mid);
				}
			}
		}
	};

	// Fast in-place reconfigure for HarbourCars slots (always 1 body + 4 hub-centred wheels).
	if (Slot.Root && Slot.AllMeshes.Num() == 5 && Slot.Wheels.Num() == 4 &&
	    Arch.BodyMeshes.Num() == 1 && Arch.Wheels.Num() == 4)
	{
		Slot.Root->SetRelativeScale3D(FVector(Arch.Scale));
		Slot.ArchetypeIdx = ArchIdx;
		Slot.StyleSeed = MIN_int32;
		Slot.BodyMids.Reset();
		Slot.TrimMids.Reset();
		if (UStaticMeshComponent* BodyComp = Slot.AllMeshes[0])
		{
			BodyComp->EmptyOverrideMaterials();
			BodyComp->SetStaticMesh(Arch.BodyMeshes[0]);
			BindBodyMaterials(BodyComp);
		}
		for (int32 W = 0; W < 4; ++W)
		{
			const FCarWheelSpec& Spec = Arch.Wheels[W];
			FCarWheelRig& Rig = Slot.Wheels[W];
			if (Rig.Pivot)
			{
				Rig.Pivot->SetRelativeLocation(Spec.HubLocalCm);
				Rig.Pivot->SetRelativeRotation(FRotator::ZeroRotator);
			}
			if (Rig.Mesh)
			{
				Rig.Mesh->SetStaticMesh(Spec.Mesh);
				Rig.Mesh->SetRelativeLocation(FVector::ZeroVector);
				Rig.Mesh->SetRelativeRotation(FRotator(0.0, Spec.MeshYawDeg, 0.0));
			}
			Rig.ScaledRadiusM = FMath::Max(0.10, Spec.UnscaledRadiusM * Arch.Scale);
		}
		return;
	}

	// Full component build (initial creation or legacy multi-mesh swap).
	for (UStaticMeshComponent* M : Slot.AllMeshes)
	{
		if (M)
		{
			M->DestroyComponent();
		}
	}
	for (FCarWheelRig& W : Slot.Wheels)
	{
		if (W.Pivot)
		{
			W.Pivot->DestroyComponent();
		}
	}
	if (Slot.Root)
	{
		Slot.Root->DestroyComponent();
	}
	Slot.Root = nullptr;
	Slot.AllMeshes.Reset();
	Slot.BodyMids.Reset();
	Slot.TrimMids.Reset();
	Slot.Wheels.Reset();

	USceneComponent* Root = NewObject<USceneComponent>(Owner);
	Root->SetMobility(EComponentMobility::Movable);
	Root->SetRelativeScale3D(FVector(Arch.Scale));
	Root->SetVisibility(false, true);
	Root->RegisterComponent();

	Slot.Root = Root;
	Slot.ArchetypeIdx = ArchIdx;
	Slot.StyleSeed = MIN_int32;

	for (UStaticMesh* Mesh : Arch.BodyMeshes)
	{
		UStaticMeshComponent* Comp = NewObject<UStaticMeshComponent>(Owner);
		Comp->SetMobility(EComponentMobility::Movable);
		Comp->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		Comp->SetStaticMesh(Mesh);
		Comp->SetCastShadow(false);
		Comp->SetVisibility(false, true);
		Comp->SetupAttachment(Root);
		Comp->RegisterComponent();
		BindBodyMaterials(Comp);
		Slot.AllMeshes.Add(Comp);
	}

	for (const FCarWheelSpec& Spec : Arch.Wheels)
	{
		USceneComponent* Pivot = NewObject<USceneComponent>(Owner);
		Pivot->SetMobility(EComponentMobility::Movable);
		Pivot->SetRelativeLocation(Spec.HubLocalCm);
		Pivot->SetVisibility(false, true);
		Pivot->SetupAttachment(Root);
		Pivot->RegisterComponent();

		UStaticMeshComponent* WComp = NewObject<UStaticMeshComponent>(Owner);
		WComp->SetMobility(EComponentMobility::Movable);
		WComp->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		WComp->SetStaticMesh(Spec.Mesh);
		WComp->SetRelativeLocation(FVector::ZeroVector);
		WComp->SetRelativeRotation(FRotator(0.0, Spec.MeshYawDeg, 0.0));
		WComp->SetCastShadow(false);
		WComp->SetVisibility(false, true);
		WComp->SetupAttachment(Pivot);
		WComp->RegisterComponent();

		FCarWheelRig Rig;
		Rig.Pivot = Pivot;
		Rig.Mesh = WComp;
		Rig.ScaledRadiusM = FMath::Max(0.10, Spec.UnscaledRadiusM * Arch.Scale);
		Slot.AllMeshes.Add(WComp);
		Slot.Wheels.Add(MoveTemp(Rig));
	}
}

void URideWorldLife::BuildCarPool(ARidePawn* Owner, const Veloverse::Traffic::FQualityConfig& Cfg)
{
	for (FCarSlot& Slot : CarPool)
	{
		for (UStaticMeshComponent* M : Slot.AllMeshes)
		{
			if (M)
			{
				M->DestroyComponent();
			}
		}
		for (FCarWheelRig& W : Slot.Wheels)
		{
			if (W.Pivot)
			{
				W.Pivot->DestroyComponent();
			}
		}
		if (Slot.Root)
		{
			Slot.Root->DestroyComponent();
		}
	}
	CarPool.Reset();

	if (!Owner || CarArchetypes.Num() == 0)
	{
		return;
	}
	bool bAnyLoaded = false;
	for (const FCarArchetype& Arch : CarArchetypes)
	{
		if (Arch.bLoaded)
		{
			bAnyLoaded = true;
			break;
		}
	}
	if (!bAnyLoaded)
	{
		return;
	}
	CarPool.Reserve(Cfg.MaxVisibleCars);
	for (int32 I = 0; I < Cfg.MaxVisibleCars; ++I)
	{
		const int32 ArchIdx =
		    (ForcedCarType >= 0 && ForcedCarType < CarArchetypes.Num())
		        ? ForcedCarType
		        : Veloverse::Traffic::PoolSlotArchetype(I);
		FCarSlot Slot;
		Slot.ArchetypeIdx = INDEX_NONE;
		if (CarArchetypes.IsValidIndex(ArchIdx) && CarArchetypes[ArchIdx].bLoaded)
		{
			ConfigureCarSlot(Owner, Slot, ArchIdx);
			SetCarSlotActive(Owner->GetWorld(), Slot.Root, Slot.AllMeshes, false, false);
		}
		CarPool.Add(MoveTemp(Slot));
	}
}

void URideWorldLife::ClearTraffic()
{
	for (FCarSlot& Slot : CarPool)
	{
		for (UStaticMeshComponent* M : Slot.AllMeshes)
		{
			if (M)
			{
				M->DestroyComponent();
			}
		}
		for (FCarWheelRig& W : Slot.Wheels)
		{
			if (W.Pivot)
			{
				W.Pivot->DestroyComponent();
			}
		}
		if (Slot.Root)
		{
			Slot.Root->DestroyComponent();
		}
	}
	CarPool.Reset();
	CarArchetypes.Reset();
	LoadedCarMeshes.Reset();
	CarHeadMid = nullptr;
	CarTailMid = nullptr;
	LastCarHeadStrength = -1.f;
	LastCarTailStrength = -1.f;
	TrafficSim.Reset();
	TrafficProbeCursor = 0;
	LastTrafficMs = 0.0;
	LastVisibleCars = 0;
}

void URideWorldLife::ProbeTrafficHeights(UWorld* World, ARidePawn* Owner, const FVector& RiderLoc)
{
	if (!World || !Owner || !TrafficSim.Valid())
	{
		return;
	}
	std::vector<Veloverse::Traffic::FAvenue>& Avenues = TrafficSim.MutableAvenues();
	if (Avenues.empty())
	{
		return;
	}
	const double RiderXM = RiderLoc.X / 100.0;
	const double RiderYM = RiderLoc.Y / 100.0;
	const double MaxProbeSq = FMath::Square(TrafficSim.GetQuality().CullExitM);
	FCollisionQueryParams Params(SCENE_QUERY_STAT(TrafficRoadZ), true, Owner); // trace complex glTF street slabs

	constexpr int32 Stride = 2; // Corridor samples are 4 m apart -> probe every 8 m
	size_t TotalSlots = 0;
	for (const Veloverse::Traffic::FAvenue& Ave : Avenues)
	{
		TotalSlots += (Ave.Corridor.GetSamples().size() + Stride - 1) / Stride;
	}
	if (TotalSlots == 0)
	{
		return;
	}
	auto TraceGroundAt = [&](double XM, double YM, double RefZM, bool& bOutStreet, double& OutZ) -> bool
	{
		const FVector AtCm(XM * 100.0, YM * 100.0, RefZM * 100.0);
		TArray<FHitResult> Hits;
		if (!World->LineTraceMultiByChannel(Hits, AtCm + FVector(0, 0, 220), AtCm - FVector(0, 0, 250),
		                                    ECC_Visibility, Params))
		{
			return false;
		}
		bool bFoundStreet = false;
		bool bFoundGround = false;
		double BestStreetZ = -1e9;
		double BestGroundZ = -1e9;
		for (const FHitResult& Hit : Hits)
		{
			if (Hit.ImpactNormal.Z <= 0.85f)
			{
				continue;
			}
			const double HitZM = Hit.ImpactPoint.Z / 100.0;
			if (HitZM < RefZM - 2.5 || HitZM > RefZM + 1.8)
			{
				continue;
			}
			bool bIsStreet = false;
			if (const UPrimitiveComponent* Comp = Hit.GetComponent())
			{
				bIsStreet = Comp->GetName().Contains(TEXT("CityStreets")) ||
				            Comp->GetName().Contains(TEXT("city_tile"));
				if (!bIsStreet)
				{
					if (const UStaticMeshComponent* Smc = Cast<UStaticMeshComponent>(Comp))
					{
						if (const UStaticMesh* Sm = Smc->GetStaticMesh())
						{
							bIsStreet = Sm->GetName().Contains(TEXT("city_tile"));
						}
					}
				}
			}
			if (!bIsStreet)
			{
				if (const AActor* Act = Hit.GetActor())
				{
					bIsStreet = Act->GetName().Contains(TEXT("CityStreets"));
				}
			}
			if (bIsStreet)
			{
				if (!bFoundStreet || HitZM > BestStreetZ)
				{
					BestStreetZ = HitZM;
					bFoundStreet = true;
				}
			}
			else if (!bFoundGround || HitZM > BestGroundZ)
			{
				BestGroundZ = HitZM;
				bFoundGround = true;
			}
		}
		if (bFoundStreet)
		{
			bOutStreet = true;
			OutZ = BestStreetZ;
			return true;
		}
		if (bFoundGround)
		{
			bOutStreet = false;
			OutZ = BestGroundZ;
			return true;
		}
		return false;
	};

	int32 Probed = 0;
	size_t Cursor = TrafficProbeCursor % TotalSlots;
	for (size_t Checked = 0; Checked < TotalSlots && Probed < 4; ++Checked)
	{
		size_t Rem = Cursor;
		Cursor = (Cursor + 1) % TotalSlots;
		for (Veloverse::Traffic::FAvenue& Ave : Avenues)
		{
			std::vector<FSample>& Samples = Ave.Corridor.MutableSamples();
			const size_t AveSlots = (Samples.size() + Stride - 1) / Stride;
			if (Rem >= AveSlots)
			{
				Rem -= AveSlots;
				continue;
			}
			const size_t I = Rem * Stride;
			FSample& S = Samples[I];
			if (S.bSurfaceConfirmed)
			{
				break;
			}
			const double Dx = S.Pos.X - RiderXM;
			const double Dy = S.Pos.Y - RiderYM;
			if (Dx * Dx + Dy * Dy > MaxProbeSq)
			{
				break;
			}
			// CityStreets ISMs are built with NoCollision (ue_lib.py), sitting flat across cross-slopes
			// at max(ground_z(-11.3*n), ground_z(+11.3*n)) + 0.03 (make_features.py _city_streets).
			// Sample centre and both kerb edges so cars never sink into cross-sloped street slabs.
			const double RightX = -S.Ty;
			const double RightY = S.Tx;
			constexpr double HalfM = Veloverse::Traffic::AvenueSlabHalfM;
			bool bStreetC = false, bStreetL = false, bStreetR = false;
			double Zc = -1e9, Zl = -1e9, Zr = -1e9;
			const bool bHitC = TraceGroundAt(S.Pos.X, S.Pos.Y, S.Pos.Z, bStreetC, Zc);
			const bool bHitL = TraceGroundAt(S.Pos.X - RightX * HalfM, S.Pos.Y - RightY * HalfM, S.Pos.Z, bStreetL, Zl);
			const bool bHitR = TraceGroundAt(S.Pos.X + RightX * HalfM, S.Pos.Y + RightY * HalfM, S.Pos.Z, bStreetR, Zr);
			if (bHitC || bHitL || bHitR)
			{
				double HitZM = S.Pos.Z;
				if (bStreetC)
				{
					HitZM = Zc;
				}
				else
				{
					HitZM = Veloverse::Traffic::AvenueSlabTopZ(bHitL, Zl, bHitC, Zc, bHitR, Zr);
				}
				S.SurfaceZ = HitZM;
				S.bSurfaceConfirmed = true;
				for (size_t J = (I > 1 ? I - 1 : 0); J <= FMath::Min(Samples.size() - 1, I + 1); ++J)
				{
					if (!Samples[J].bSurfaceConfirmed)
					{
						Samples[J].SurfaceZ = HitZM + (Samples[J].Pos.Z - S.Pos.Z);
					}
				}
			}
			++Probed;
			break;
		}
	}
	TrafficProbeCursor = Cursor;
}

void URideWorldLife::UpdateQuality(ARidePawn* Owner)
{
	if (!Owner)
	{
		return;
	}
	const int32 NewTier = DetectQualityTier(Owner);
	if (NewTier == QualityTier)
	{
		return;
	}
	QualityTier = NewTier;
	if (bLakefrontEnabled && LakefrontSim.Valid())
	{
		const FQualityConfig Cfg = QualityConfig(QualityTier);
		LakefrontSim.SetQuality(Cfg);
		BuildPools(Owner, Cfg);
		UE_LOG(LogTemp, Display, TEXT("RIDE lakefront: quality changed to %d (pool %d walkers)"),
		       QualityTier, WalkerPool.Num());
	}
	if (bTrafficEnabled && TrafficSim.Valid())
	{
		const Veloverse::Traffic::FQualityConfig TCfg = Veloverse::Traffic::QualityConfig(QualityTier);
		TrafficSim.SetQuality(TCfg);
		BuildCarPool(Owner, TCfg);
		UE_LOG(LogTemp, Display, TEXT("RIDE traffic: quality changed to %d (pool %d cars)"), QualityTier,
		       CarPool.Num());
	}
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

bool URideWorldLife::DiscoverComponent(UInstancedStaticMeshComponent* Comp, ULevel* Level,
                                       bool& bOutTrafficChanged)
{
	if (!Comp)
	{
		return false;
	}
	const UStaticMesh* Mesh = Comp->GetStaticMesh();
	if (!Mesh)
	{
		return false;
	}
	bool bPropsAdded = false;
	const FString Name = Mesh->GetName().ToLower();
	const uint64 CompKey = static_cast<uint64>(reinterpret_cast<UPTRINT>(Comp));
	const uint64 SrcKey = LevelSourceKey(Level);

	// 1. Dynamically discover lakefront promenade obstacles for avoidance and standing spots.
	if (LakefrontSim.Valid() && bWaterSideResolved)
	{
		EPropKind PropKind = EPropKind::Bench;
		double HalfAlong = 0.0;
		double HalfAcross = 0.0;
		bool bTrackProp = false;
		bool bBench = false;
		bool bFilterLampCylinder = false;
		if (Name == TEXT("sm_tp2_bench"))
		{
			PropKind = EPropKind::Bench;
			HalfAlong = 1.60;
			HalfAcross = 0.52;
			bTrackProp = true;
			bBench = true;
		}
		else if (Name == TEXT("sm_tp2_trashcan"))
		{
			PropKind = EPropKind::Trashcan;
			HalfAlong = 0.42;
			HalfAcross = 0.42;
			bTrackProp = true;
		}
		else if (Name == TEXT("sm_tp2_bollard_1"))
		{
			PropKind = EPropKind::Bollard;
			HalfAlong = 0.42;
			HalfAcross = 0.42;
			bTrackProp = true;
		}
		else if (Name == TEXT("cylinder"))
		{
			// climb_world.py builds trail swan-neck lamp poles as slender BasicShapes/Cylinder instances.
			PropKind = EPropKind::Lamp;
			HalfAlong = 0.35;
			HalfAcross = 0.35;
			bTrackProp = true;
			bFilterLampCylinder = true;
		}
		if (bTrackProp && !ScannedPropSources.Contains(CompKey))
		{
			ScannedPropSources.Add(CompKey);
			const int32 Count = Comp->GetInstanceCount();
			for (int32 I = 0; I < Count; ++I)
			{
				FTransform Xf;
				if (!Comp->GetInstanceTransform(I, Xf, true))
				{
					continue;
				}
				if (bFilterLampCylinder)
				{
					const FVector Sc = Xf.GetScale3D();
					if (Sc.Z < 3.0 || FMath::Max(Sc.X, Sc.Y) > 0.35)
					{
						continue;
					}
				}
				const FVector Loc = Xf.GetLocation();
				const std::optional<double> BenchYaw =
				    bBench ? std::optional<double>(Xf.Rotator().Yaw) : std::nullopt;
				bPropsAdded |= LakefrontSim.AddProp(PropKind, SrcKey, Loc.X / 100.0, Loc.Y / 100.0, HalfAlong,
				                                    HalfAcross, Loc.Z / 100.0, BenchYaw);
			}
		}
	}

	// 1b. Dynamically discover parked cars & city props for harbour avenue traffic.
	if (TrafficSim.Valid() && !ScannedTrafficSources.Contains(CompKey))
	{
		const FString MeshPath = Mesh->GetPathName();
		const bool bParkedCar =
		    MeshPath.Contains(TEXT("/HarbourCars/")) &&
		    (Name == TEXT("saloon") || Name == TEXT("hatch") || Name == TEXT("estate") ||
		     Name == TEXT("taxi") || Name == TEXT("van"));
		const bool bCityProp = (Name == TEXT("old_street_lamp") || Name == TEXT("bus_stop_lod0") ||
		                        Name == TEXT("sm_bin_001") || Name == TEXT("sm_bench01") ||
		                        Name == TEXT("sm_bench02") || Name == TEXT("sm_lamp_001") ||
		                        Name == TEXT("sm_traffic_lamp_001") || Name == TEXT("sm_tp2_billboard") ||
		                        Name == TEXT("sm_tp2_bollard_1") || Name == TEXT("sm_tp2_bench") ||
		                        Name == TEXT("sm_tp2_trashcan"));
		if (bParkedCar || bCityProp)
		{
			ScannedTrafficSources.Add(CompKey);
			const int32 Count = Comp->GetInstanceCount();
			for (int32 I = 0; I < Count; ++I)
			{
				FTransform Xf;
				if (!Comp->GetInstanceTransform(I, Xf, true))
				{
					continue;
				}
				const FVector Loc = Xf.GetLocation();
				if (bParkedCar)
				{
					bOutTrafficChanged |= TrafficSim.AddParkedCar(
					    SrcKey, Loc.X / 100.0, Loc.Y / 100.0, Loc.Z / 100.0,
					    Veloverse::Traffic::CarHalfLengthM, Veloverse::Traffic::CarHalfWidthM);
				}
				else
				{
					bOutTrafficChanged |=
					    TrafficSim.AddProp(SrcKey, Loc.X / 100.0, Loc.Y / 100.0, Loc.Z / 100.0, 0.8, 0.6);
				}
			}
		}
	}

	// 2. Harbour boats.
	if (!Name.Contains(TEXT("boat_")) || Name.Contains(TEXT("boathouse")))
	{
		return bPropsAdded;
	}
	const int32 Count = Comp->GetInstanceCount();
	if (Count <= 0)
	{
		return bPropsAdded;
	}
	for (FBoatGroup& G : BoatGroups)
	{
		if (G.Comp.Get() == Comp)
		{
			// Re-streamed cell: reuse the rest transforms cached on first sight so motion never accumulates.
			if (!G.bActive)
				G.AudioGeneration = ++NextBoatGeneration;
			G.bActive = true;
			G.Level = Level;
			return bPropsAdded;
		}
	}
	FBoatGroup Group;
	Group.AudioGeneration = ++NextBoatGeneration;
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
	return bPropsAdded;
}

void URideWorldLife::OnLevelAdded(ULevel* Level, UWorld* World)
{
	if (!Level || World != BoundWorld.Get())
	{
		return;
	}
	const bool bWasResolved = bWaterSideResolved;
	if (!bWaterSideResolved)
	{
		ResolveWaterSide(World, OwnerPawn.Get());
	}
	BoatGroups.RemoveAll([](const FBoatGroup& G) { return !G.bActive && !G.Comp.IsValid(); });
	const int32 BeforeGroups = ActiveGroupCount();
	const int32 BeforeBoats = ActiveBoatCount();
	bool bPropsChanged = false;
	bool bTrafficChanged = false;
	if (!bWasResolved && bWaterSideResolved)
	{
		// Water side just resolved after streaming started: scan all currently loaded levels once.
		ScannedPropSources.Reset();
		for (TObjectIterator<UInstancedStaticMeshComponent> It; It; ++It)
		{
			UInstancedStaticMeshComponent* Comp = *It;
			if (!Comp || Comp->GetWorld() != World)
			{
				continue;
			}
			ULevel* OwnerLevel = Comp->GetOwner() ? Comp->GetOwner()->GetLevel() : Comp->GetTypedOuter<ULevel>();
			bPropsChanged |= DiscoverComponent(Comp, OwnerLevel, bTrafficChanged);
		}
	}
	else
	{
		for (AActor* Actor : Level->Actors)
		{
			if (!Actor)
			{
				continue;
			}
			TInlineComponentArray<UInstancedStaticMeshComponent*> Comps(Actor);
			for (UInstancedStaticMeshComponent* Comp : Comps)
			{
				bPropsChanged |= DiscoverComponent(Comp, Level, bTrafficChanged);
			}
		}
	}
	if (bPropsChanged && LakefrontSim.Valid())
	{
		LakefrontSim.RebuildStandingAgents();
	}
	if (bTrafficChanged && TrafficSim.Valid())
	{
		TrafficSim.RebuildAvenues();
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
	if (LakefrontSim.Valid())
	{
		LakefrontSim.RemovePropsFromSource(LevelSourceKey(Level));
	}
	if (TrafficSim.Valid())
	{
		TrafficSim.RemoveObstaclesFromSource(LevelSourceKey(Level));
	}
	if (LakefrontSim.Valid() || TrafficSim.Valid())
	{
		// Allow re-scanning if this level streams back in later.
		for (AActor* Actor : Level->Actors)
		{
			if (!Actor)
			{
				continue;
			}
			TInlineComponentArray<UInstancedStaticMeshComponent*> Comps(Actor);
			for (UInstancedStaticMeshComponent* Comp : Comps)
			{
				const uint64 Key = static_cast<uint64>(reinterpret_cast<UPTRINT>(Comp));
				ScannedPropSources.Remove(Key);
				ScannedTrafficSources.Remove(Key);
			}
		}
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

void URideWorldLife::PoseGull(FBird& B, const Veloverse::Gull::FAnimSample& Sample)
{
	if (!GullMesh || !B.GullComp || GullNumBones <= 0)
	{
		return;
	}
	UPoseableMeshComponent& Body = *B.GullComp;
	if (Body.BoneSpaceTransforms.Num() != GullNumBones)
	{
		return;
	}
	const FBakedGullClip& Prim = GullClips[static_cast<int32>(Sample.Primary)];
	if (Prim.Intervals <= 0 || Prim.Keys.Num() < (Prim.Intervals + 1) * GullNumBones)
	{
		return;
	}
	const double PrimPos =
	    FMath::Clamp(Sample.PrimaryTime / FMath::Max(Prim.PlayLength, 1e-6), 0.0, 1.0) * Prim.Intervals;
	const int32 PK0 = FMath::Clamp(FMath::FloorToInt32(PrimPos), 0, Prim.Intervals - 1);
	const int32 PK1 = PK0 + 1;
	const float PFrac = static_cast<float>(PrimPos - PK0);
	const int32 PBase0 = PK0 * GullNumBones;
	const int32 PBase1 = PK1 * GullNumBones;

	if (Sample.BlendAlpha <= 0.0)
	{
		for (int32 Bone = 0; Bone < GullNumBones; ++Bone)
		{
			Body.BoneSpaceTransforms[Bone].Blend(Prim.Keys[PBase0 + Bone], Prim.Keys[PBase1 + Bone], PFrac);
		}
	}
	else
	{
		const FBakedGullClip& Sec = GullClips[static_cast<int32>(Sample.Secondary)];
		const double SecPos =
		    FMath::Clamp(Sample.SecondaryTime / FMath::Max(Sec.PlayLength, 1e-6), 0.0, 1.0) * Sec.Intervals;
		const int32 SK0 = FMath::Clamp(FMath::FloorToInt32(SecPos), 0, Sec.Intervals - 1);
		const int32 SK1 = SK0 + 1;
		const float SFrac = static_cast<float>(SecPos - SK0);
		const int32 SBase0 = SK0 * GullNumBones;
		const int32 SBase1 = SK1 * GullNumBones;
		const float Alpha = static_cast<float>(Sample.BlendAlpha);
		for (int32 Bone = 0; Bone < GullNumBones; ++Bone)
		{
			FTransform Now;
			Now.Blend(Prim.Keys[PBase0 + Bone], Prim.Keys[PBase1 + Bone], PFrac);
			FTransform Next;
			Next.Blend(Sec.Keys[SBase0 + Bone], Sec.Keys[SBase1 + Bone], SFrac);
			Now.BlendWith(Next, Alpha);
			Body.BoneSpaceTransforms[Bone] = Now;
		}
	}
	Body.MarkRefreshTransformDirty();
}

void URideWorldLife::UpdateGullTransform(FBird& B, const FVector& BodyCenter, float YawDeg, float BankDeg)
{
	if (!B.GullComp)
	{
		return;
	}
	const float Scale = static_cast<float>(Veloverse::Gull::UniformScale(B.Wingspan));
	const FQuat Rot = FRotator(0.f, YawDeg, BankDeg).Quaternion();
	const FVector PivotWorld = Rot.RotateVector(FVector(0.0, 0.0, Veloverse::Gull::PivotOffsetZCm(B.Wingspan)));
	B.GullComp->SetWorldTransform(FTransform(Rot, BodyCenter - PivotWorld, FVector(Scale)));
}

constexpr double GullSeabedMaxZCm = -80.0; // seabed at least 0.8 m under the sea plane

static bool IsGullWaterHit(const FHitResult& Hit)
{
	const UPrimitiveComponent* Comp = Hit.GetComponent();
	if (!Comp)
	{
		return false;
	}
	auto HasWaterWord = [](const FString& S)
	{
		return S.Contains(TEXT("Sea"), ESearchCase::IgnoreCase) || S.Contains(TEXT("Water"), ESearchCase::IgnoreCase) ||
		       S.Contains(TEXT("Ocean"), ESearchCase::IgnoreCase);
	};
	if (const UMaterialInterface* Mat = Comp->GetMaterial(0))
	{
		if (HasWaterWord(Mat->GetName()))
		{
			return true;
		}
	}
	if (HasWaterWord(Comp->GetName()))
	{
		return true;
	}
	if (const AActor* Actor = Hit.GetActor())
	{
		if (HasWaterWord(Actor->GetName()))
		{
			return true;
		}
	}
	return false;
}

bool URideWorldLife::IsOpenWaterPoint(const UWorld* World, double XCm, double YCm, double TopZCm, double MinClearZCm,
                                      double& OutWaterZCm) const
{
	if (!World)
	{
		return false;
	}
	// Fast simple trace on ECC_WorldStatic first (avoids world-wide complex queries against dense
	// instanced scatter). If the simple trace hits a non-instanced UStaticMeshComponent (such as a
	// 1 km curved road_trail or revetment whose simple convex hull spans the harbour bay), test only
	// that single component complex and ignore its hull if the ray misses its actual triangles.
	const FVector Start(XCm, YCm, TopZCm);
	const FVector End(XCm, YCm, -2000.0);
	FCollisionQueryParams SimpleParams(SCENE_QUERY_STAT(GullOpenWater), false, OwnerPawn.Get());
	FCollisionQueryParams ComplexParams(SCENE_QUERY_STAT(GullOpenWaterMesh), true, OwnerPawn.Get());
	FHitResult Hit;
	bool bWater = false;
	bool bSeabed = false;
	for (int32 Iter = 0; Iter < 4; ++Iter)
	{
		const bool bHit = World->LineTraceSingleByChannel(Hit, Start, End, ECC_WorldStatic, SimpleParams);
		if (!bHit)
		{
			return false;
		}
		bSeabed = Hit.ImpactPoint.Z < GullSeabedMaxZCm && Hit.GetComponent() &&
		          Hit.GetComponent()->GetName().Contains(TEXT("Landscape"));
		if (bSeabed || IsGullWaterHit(Hit))
		{
			bWater = true;
			break;
		}
		UPrimitiveComponent* Comp = Hit.GetComponent();
		if (Comp && Comp->IsA<UStaticMeshComponent>() && !Comp->IsA<UInstancedStaticMeshComponent>())
		{
			FHitResult ComplexHit;
			if (!Comp->LineTraceComponent(ComplexHit, Start, End, ComplexParams))
			{
				SimpleParams.AddIgnoredComponent(Comp);
				continue;
			}
		}
		return false;
	}
	if (!bWater)
	{
		return false;
	}
	// Keep low gulls clear of moored harbour boat masts as well.
	constexpr double BoatClearSqCm = 1400.0 * 1400.0;
	for (const FBoatGroup& G : BoatGroups)
	{
		if (!G.bActive)
		{
			continue;
		}
		for (const FTransform& Xf : G.BaseTransforms)
		{
			const FVector Loc = Xf.GetLocation();
			const double Dx = Loc.X - XCm;
			const double Dy = Loc.Y - YCm;
			if (Dx * Dx + Dy * Dy < BoatClearSqCm && MinClearZCm < Loc.Z + 1800.0)
			{
				return false;
			}
		}
	}
	OutWaterZCm = bSeabed ? 0.0 : Hit.ImpactPoint.Z;
	return true;
}

void URideWorldLife::ApplyGullOrbit(FBird& B, int32 Index, const Veloverse::Gull::FOrbit& O, double WaterZCm,
                                    double RiderZCm)
{
	++B.AudioGeneration;
	B.Center = FVector(O.Center.X * 100.0, O.Center.Y * 100.0, RiderZCm);
	B.Radius = static_cast<float>(O.RadiusM * 100.0);
	B.Altitude = static_cast<float>(O.AltitudeM * 100.0);
	B.Angle = static_cast<float>(O.AngleRad);
	B.AngularSpeed = static_cast<float>(O.AngularSpeedRad);
	B.bLow = O.bLow;
	B.WaterBaseZ = WaterZCm;
	B.LowSafeFloorZ = WaterZCm;
	B.SafeFloorLeadSec = Veloverse::Gull::ObstacleLookaheadFarSec;
	B.LowCheckWait = 0.20 + (Index % 4) * 0.07;
	B.LowLookaheadPhase = Index % 3;
	B.LowSearch = FBird::FLowSearch{};
	const double BaseZ = O.bLow ? FMath::Max(RiderZCm, WaterZCm) : FMath::Max(RiderZCm, 0.0);
	const double ThermalZ =
	    Veloverse::Gull::ThermalAmp(O.bLow) * 100.0 * FMath::Sin(static_cast<float>(Clock) * 0.25f + Index * 0.9f);
	B.CurrentZ = BaseZ + B.Altitude + ThermalZ;
	B.bHasCurrentZ = true;
}

void URideWorldLife::BeginPlaceGullOrbit(const UWorld* World, FBird& B, int32 Index, bool bInitial,
                                         const Veloverse::Gull::FPoint2& RiderM,
                                         const Veloverse::Gull::FPoint2& ForwardM, double RiderZCm,
                                         const Veloverse::Gull::FQuality& Q)
{
	const int32 Gen = bInitial ? 0 : B.RecentreCount++;
	B.LowSearch = FBird::FLowSearch{};

	int32 ActiveLowOrSearching = 0;
	const int32 ActiveCap = FMath::Min(Birds.Num(), Q.MaxGulls);
	for (int32 J = 0; J < ActiveCap; ++J)
	{
		if (J == Index)
		{
			continue;
		}
		const FBird& Other = Birds[J];
		const bool bOtherLow =
		    Other.GullComp && Other.bPlacedInZone && Other.bLow && Other.LowSafeFloorZ < Other.WaterBaseZ + 2000.0;
		const bool bOtherSearching = Other.GullComp && Other.LowSearch.bActive;
		if (bOtherLow || bOtherSearching)
		{
			++ActiveLowOrSearching;
		}
	}

	const bool bTryLow = World && Veloverse::Gull::CanUseLowLane(ActiveLowOrSearching, Q) &&
	                     (!bInitial || Veloverse::Gull::IsLowGull(Index));
	if (bTryLow)
	{
		B.LowSearch.bActive = true;
		B.LowSearch.bInitial = bInitial;
		B.LowSearch.Gen = Gen;
		B.LowSearch.SideIdx = 0;
		B.LowSearch.OffsetIdx = 0;
		B.LowSearch.SampleIdx = 0;
		B.LowSearch.PreferredSide = bWaterSideResolved ? LakefrontSim.GetCorridor().WaterSide() : -1.0;
		B.LowSearch.WaterSum = 0.0;
		B.LowSearch.WaterCount = 0;
		return;
	}

	const Veloverse::Gull::FOrbit High =
	    bInitial ? Veloverse::Gull::InitialOrbit(Index, RiderM, ForwardM, Q, false)
	             : Veloverse::Gull::RecentreOrbit(Index, Gen, RiderM, ForwardM, Q, false);
	ApplyGullOrbit(B, Index, High, 0.0, RiderZCm);
}

bool URideWorldLife::StepLowGullSearch(const UWorld* World, FBird& B, int32 Index,
                                       const Veloverse::Gull::FPoint2& RiderM,
                                       const Veloverse::Gull::FPoint2& ForwardM, double RiderZCm,
                                       const Veloverse::Gull::FQuality& Q, int32& InOutTraceBudget)
{
	if (!B.LowSearch.bActive)
	{
		return true;
	}
	if (!World)
	{
		const Veloverse::Gull::FOrbit High =
		    B.LowSearch.bInitial ? Veloverse::Gull::InitialOrbit(Index, RiderM, ForwardM, Q, false)
		                         : Veloverse::Gull::RecentreOrbit(Index, B.LowSearch.Gen, RiderM, ForwardM, Q, false);
		ApplyGullOrbit(B, Index, High, 0.0, RiderZCm);
		return true;
	}

	static constexpr double OffsetsM[] = {22.0, 28.0, 36.0, 46.0, 56.0};
	static constexpr int32 NumOffsets = UE_ARRAY_COUNT(OffsetsM);
	static constexpr int32 InnerSamples = 8;
	static constexpr int32 OuterSamples = 6;
	static constexpr int32 TotalSamples = 1 + InnerSamples + OuterSamples;

	TArray<Veloverse::Gull::FPoint2> ActiveLowCenters;
	const int32 ActiveCap = FMath::Min(Birds.Num(), Q.MaxGulls);
	for (int32 J = 0; J < ActiveCap; ++J)
	{
		if (J == Index)
		{
			continue;
		}
		const FBird& Other = Birds[J];
		if (Other.GullComp && Other.bPlacedInZone && Other.bLow && Other.LowSafeFloorZ < Other.WaterBaseZ + 2000.0)
		{
			ActiveLowCenters.Add({Other.Center.X / 100.0, Other.Center.Y / 100.0});
		}
	}

	auto AdvanceCandidate = [&]() -> bool
	{
		B.LowSearch.SampleIdx = 0;
		B.LowSearch.WaterSum = 0.0;
		B.LowSearch.WaterCount = 0;
		++B.LowSearch.OffsetIdx;
		if (B.LowSearch.OffsetIdx >= NumOffsets)
		{
			B.LowSearch.OffsetIdx = 0;
			++B.LowSearch.SideIdx;
		}
		return B.LowSearch.SideIdx < 2;
	};

	const double ClearM = B.LowSearch.bInitial ? 45.0 : Veloverse::Gull::LowLaneClearM;
	const double TopZCm = FMath::Max(RiderZCm, 0.0) + 6000.0;

	while (B.LowSearch.bActive && InOutTraceBudget > 0)
	{
		if (B.LowSearch.SideIdx >= 2)
		{
			break;
		}
		if (B.LowSearch.SampleIdx == 0)
		{
			const double Side = B.LowSearch.SideIdx == 0 ? B.LowSearch.PreferredSide : -B.LowSearch.PreferredSide;
			const double OffsetM = OffsetsM[B.LowSearch.OffsetIdx];
			B.LowSearch.Candidate =
			    B.LowSearch.bInitial
			        ? Veloverse::Gull::InitialOrbit(Index, RiderM, ForwardM, Q, true, Side, OffsetM)
			        : Veloverse::Gull::RecentreOrbit(Index, B.LowSearch.Gen, RiderM, ForwardM, Q, true, Side, OffsetM);
			if (!B.LowSearch.Candidate.bLow ||
			    !Veloverse::Gull::IsLowLaneClear(B.LowSearch.Candidate.Center, ActiveLowCenters, ClearM))
			{
				if (!AdvanceCandidate())
				{
					break;
				}
				continue;
			}
		}

		const Veloverse::Gull::FOrbit& Cand = B.LowSearch.Candidate;
		const double Cx = Cand.Center.X * 100.0;
		const double Cy = Cand.Center.Y * 100.0;
		double Px = Cx;
		double Py = Cy;
		if (B.LowSearch.SampleIdx >= 1 && B.LowSearch.SampleIdx <= InnerSamples)
		{
			const int32 K = B.LowSearch.SampleIdx - 1;
			const double A = (TWO_PI * K) / InnerSamples;
			const double RCm = Cand.RadiusM * 100.0;
			Px = Cx + FMath::Cos(A) * RCm;
			Py = Cy + FMath::Sin(A) * RCm;
		}
		else if (B.LowSearch.SampleIdx > InnerSamples)
		{
			const int32 K = B.LowSearch.SampleIdx - 1 - InnerSamples;
			const double A = (TWO_PI * (K + 0.5)) / OuterSamples;
			const double OuterRCm = (Cand.RadiusM + Veloverse::Gull::WaterMarginM) * 100.0;
			Px = Cx + FMath::Cos(A) * OuterRCm;
			Py = Cy + FMath::Sin(A) * OuterRCm;
		}

		--InOutTraceBudget;
		const double MinClearZCm = FMath::Max(RiderZCm, 0.0) + (Cand.AltitudeM - Veloverse::Gull::LowThermalAmpM) * 100.0;
		double Wz = 0.0;
		if (!IsOpenWaterPoint(World, Px, Py, TopZCm, MinClearZCm, Wz))
		{
			if (!AdvanceCandidate())
			{
				break;
			}
			continue;
		}
		B.LowSearch.WaterSum += Wz;
		++B.LowSearch.WaterCount;
		++B.LowSearch.SampleIdx;
		if (B.LowSearch.SampleIdx >= TotalSamples)
		{
			const double AvgWz = B.LowSearch.WaterCount > 0 ? B.LowSearch.WaterSum / B.LowSearch.WaterCount : 0.0;
			ApplyGullOrbit(B, Index, Cand, AvgWz, RiderZCm);
			return true;
		}
	}

	if (B.LowSearch.SideIdx >= 2)
	{
		const Veloverse::Gull::FOrbit High =
		    B.LowSearch.bInitial ? Veloverse::Gull::InitialOrbit(Index, RiderM, ForwardM, Q, false)
		                         : Veloverse::Gull::RecentreOrbit(Index, B.LowSearch.Gen, RiderM, ForwardM, Q, false);
		ApplyGullOrbit(B, Index, High, 0.0, RiderZCm);
		return true;
	}
	return false;
}

void URideWorldLife::Tick(float Dt, const FVector& RiderLoc, bool bCoastal,
                          const TArray<FVector>& OtherRiders, const FRideRoadView& Road, bool bGullZone,
                          Veloverse::WorldLifeAudio::FSnapshot& LifeAudio)
{
	Clock += Dt;
	++FrameCounter;
	const float T = static_cast<float>(Clock);
	if (Cattle)
	{
		Cattle->Tick(Dt, RiderLoc, QualityTier);
		Cattle->CollectAudio(LifeAudio);
	}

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
			const FVector HullM = Xf.GetLocation() * 0.01;
			LifeAudio.AddHull(G.AudioGeneration, I, {HullM.X, HullM.Y, HullM.Z});
		}
		Comp->MarkRenderStateDirty();
	}

	// 2. Animate soaring birds & recenter distant flocks gently ahead of the rider.
	const double BirdStartSec = FPlatformTime::Seconds();
	const Veloverse::Gull::FQuality GullQ = Veloverse::Gull::Quality(QualityTier);
	int32 GullsShown = 0;
	int32 GullsLowShown = 0;
	int32 GullsLod0 = 0;
	int32 GullsLod1 = 0;
	int32 GullsPosed = 0;
	int32 GullsInFrame8 = 0;
	int32 GullsInFrame25 = 0;
	double MaxGullWidthPx = 0.0;
	int32 DarkShown = 0;

	if (!GullProbe.IsEmpty() && Birds.Num() == 1 && Birds[0].GullComp)
	{
		// Single-gull flight proof: FORE:SIDE:UP:YAW[:BANK[:LOD[:PHASE]]] metres & degrees from rider.
		TArray<FString> Parts;
		GullProbe.ParseIntoArray(Parts, TEXT(":"));
		const double Fore = Parts.IsValidIndex(0) ? FCString::Atod(*Parts[0]) : 19.0;
		const double Side = Parts.IsValidIndex(1) ? FCString::Atod(*Parts[1]) : 0.0;
		const double Up = Parts.IsValidIndex(2) ? FCString::Atod(*Parts[2]) : 11.0;
		const double Yaw = Parts.IsValidIndex(3) ? FCString::Atod(*Parts[3]) : 90.0;
		const double Bank = Parts.IsValidIndex(4) ? FCString::Atod(*Parts[4]) : 0.0;
		const int32 ReqLod = Parts.IsValidIndex(5) ? FCString::Atoi(*Parts[5]) : 0;
		const double Phase = Parts.IsValidIndex(6) ? FCString::Atod(*Parts[6]) : 0.0;

		FBird& B = Birds[0];
		const float OwnerYaw = OwnerPawn.IsValid() ? OwnerPawn->GetActorRotation().Yaw : 0.f;
		const FRotator Heading(0.f, OwnerYaw, 0.f);
		const FVector BodyCenter = RiderLoc + Heading.RotateVector(FVector(Fore * 100.0, Side * 100.0, Up * 100.0));
		if (!B.bVisible)
		{
			B.GullComp->SetVisibility(true);
			B.bVisible = true;
		}
		UpdateGullTransform(B, BodyCenter, OwnerYaw + static_cast<float>(Yaw), static_cast<float>(Bank));
		const double DistanceM = FVector::Dist(BodyCenter, RiderLoc) / 100.0;
		const int32 WantLod =
		    ReqLod > 0 ? FMath::Clamp(ReqLod, 1, 2) : Veloverse::Gull::SelectForcedLod(DistanceM, B.ForcedLod, GullQ);
		if (WantLod != B.ForcedLod)
		{
			B.ForcedLod = WantLod;
			B.GullComp->SetForcedLOD(WantLod);
		}
		const Veloverse::Gull::FAnimSample Sample = Veloverse::Gull::SampleCycle(Clock, Phase);
		PoseGull(B, Sample);
		++GullsShown;
		++GullsPosed;
		if (B.ForcedLod == 1) ++GullsLod0;
		else ++GullsLod1;
	}
	else
	{
		const FVector FwdVec = OwnerPawn.IsValid() ? OwnerPawn->GetActorForwardVector().GetSafeNormal2D() : FVector(1.0, 0.0, 0.0);
		const Veloverse::Gull::FPoint2 ForwardM{FwdVec.X, FwdVec.Y};
		FVector CamLoc = RiderLoc - FwdVec * (Veloverse::Gull::ChaseBackM * 100.0) + FVector(0.0, 0.0, 181.0);
		FVector CamFwd = FwdVec;
		FVector CamRight(-FwdVec.Y, FwdVec.X, 0.0);
		FVector CamUp(0.0, 0.0, 1.0);
		double CamFovDeg = Veloverse::Gull::ChaseFovDeg();
		const UWorld* World = BoundWorld.Get();
		if (World)
		{
			if (const APlayerController* Player = World->GetFirstPlayerController())
			{
				if (Player->PlayerCameraManager)
				{
					CamLoc = Player->PlayerCameraManager->GetCameraLocation();
					const FRotationMatrix CamMat(Player->PlayerCameraManager->GetCameraRotation());
					CamFwd = CamMat.GetScaledAxis(EAxis::X).GetSafeNormal();
					CamRight = CamMat.GetScaledAxis(EAxis::Y).GetSafeNormal();
					CamUp = CamMat.GetScaledAxis(EAxis::Z).GetSafeNormal();
					const float LiveFov = Player->PlayerCameraManager->GetFOVAngle();
					if (LiveFov > 1.f)
					{
						CamFovDeg = static_cast<double>(LiveFov);
					}
				}
			}
		}
		const FVector ViewDir2D = CamFwd.GetSafeNormal2D().IsNearlyZero() ? FwdVec : CamFwd.GetSafeNormal2D();
		const Veloverse::Gull::FPoint3 CamPosM{CamLoc.X / 100.0, CamLoc.Y / 100.0, CamLoc.Z / 100.0};
		Veloverse::Gull::FPoint2 CamVelM{FwdVec.X * 10.0, FwdVec.Y * 10.0};
		if (bHasLastCamLoc && Dt > 1e-4f)
		{
			const double Vx = (CamLoc.X - LastCamLoc.X) / (100.0 * Dt);
			const double Vy = (CamLoc.Y - LastCamLoc.Y) / (100.0 * Dt);
			const double Spd = FMath::Sqrt(Vx * Vx + Vy * Vy);
			if (Spd <= 35.0)
			{
				CamVelM = {Vx, Vy};
			}
		}
		LastCamLoc = CamLoc;
		bHasLastCamLoc = true;
		const Veloverse::Gull::FPoint3 CamFwdP{CamFwd.X, CamFwd.Y, CamFwd.Z};
		const Veloverse::Gull::FPoint3 CamRightP{CamRight.X, CamRight.Y, CamRight.Z};
		const Veloverse::Gull::FPoint3 CamUpP{CamUp.X, CamUp.Y, CamUp.Z};
		const Veloverse::Gull::FPoint2 RiderM{RiderLoc.X / 100.0, RiderLoc.Y / 100.0};
		const double HideM = Veloverse::Gull::HideDistanceM(GullQ);
		// Shared trace budget so no single frame spikes above 1 ms when placing/guarding low gulls.
		int32 WaterTraceBudget = 3;
		double FrameTraceMs = 0.0;

		auto BirdOrbit = [](const FBird& Bird) -> Veloverse::Gull::FOrbit
		{
			Veloverse::Gull::FOrbit O;
			O.Center = {Bird.Center.X / 100.0, Bird.Center.Y / 100.0};
			O.RadiusM = Bird.Radius / 100.0;
			O.AltitudeM = Bird.Altitude / 100.0;
			O.AngleRad = Bird.Angle;
			O.AngularSpeedRad = Bird.AngularSpeed;
			O.bLow = Bird.bLow;
			return O;
		};
		auto GullNominalZCm = [&](const FBird& Bird, int32 Idx) -> double
		{
			const double ThermalZ =
			    Veloverse::Gull::ThermalAmp(Bird.bLow) * 100.0 * FMath::Sin(T * 0.25f + Idx * 0.9f);
			const double BaseZ = Bird.bLow ? FMath::Max(RiderLoc.Z, Bird.WaterBaseZ) : FMath::Max(RiderLoc.Z, 0.0);
			return BaseZ + Bird.Altitude + ThermalZ;
		};
		auto GullBodyCenter = [&](FBird& Bird, int32 Idx, bool bSmoothStep) -> FVector
		{
			const double X = Bird.Center.X + FMath::Cos(Bird.Angle) * Bird.Radius;
			const double Y = Bird.Center.Y + FMath::Sin(Bird.Angle) * Bird.Radius;
			const double NominalZCm = GullNominalZCm(Bird, Idx);
			if (!bSmoothStep || !Bird.bHasCurrentZ)
			{
				Bird.CurrentZ = NominalZCm;
				Bird.bHasCurrentZ = true;
			}
			else
			{
				const Veloverse::Gull::FOrbit O = BirdOrbit(Bird);
				const double NextZM = Veloverse::Gull::AdvanceAltitudeM(
				    Bird.CurrentZ / 100.0, NominalZCm / 100.0, Bird.LowSafeFloorZ / 100.0, Bird.SafeFloorLeadSec, O,
				    CamPosM, CamVelM, Dt);
				Bird.CurrentZ = NextZM * 100.0;
				if (Bird.bLow && Bird.LowSafeFloorZ > NominalZCm && Bird.CurrentZ < Bird.LowSafeFloorZ)
				{
					Bird.SafeFloorLeadSec = FMath::Max(0.0, Bird.SafeFloorLeadSec - static_cast<double>(Dt));
				}
			}
			return FVector(X, Y, Bird.CurrentZ);
		};

		for (int32 I = 0; I < Birds.Num(); ++I)
		{
			FBird& B = Birds[I];
			if (B.GullComp)
			{
				if (I >= GullQ.MaxGulls)
				{
					B.LowSearch.bActive = false;
					if (B.bVisible)
					{
						B.GullComp->SetVisibility(false);
						B.bVisible = false;
					}
					continue;
				}
				if (B.LowSearch.bActive)
				{
					if (!bGullZone)
					{
						B.LowSearch.bActive = false;
						B.bPlacedInZone = false;
						B.RecentreWait = static_cast<double>(I) * Veloverse::Gull::ZoneEntryStaggerSec;
						continue;
					}
					const bool bInitialSearch = B.LowSearch.bInitial;
					const double T0 = FPlatformTime::Seconds();
					const bool bDone = StepLowGullSearch(World, B, I, RiderM, ForwardM, RiderLoc.Z, GullQ, WaterTraceBudget);
					FrameTraceMs += (FPlatformTime::Seconds() - T0) * 1000.0;
					if (!bDone)
					{
						continue;
					}
					B.bPlacedInZone = true;
					if (bInitialSearch)
					{
						B.bVisible = true;
						B.GullComp->SetVisibility(true);
						B.PoseWait = 0.0;
					}
				}
				if (bGullZone)
				{
					if (!B.bPlacedInZone)
					{
						if (!bGullsInitialized)
						{
							// Start of a coastal ride: place high gulls now and spread low-orbit water checks across frames.
							BeginPlaceGullOrbit(World, B, I, true, RiderM, ForwardM, RiderLoc.Z, GullQ);
							if (B.LowSearch.bActive)
							{
								if (!StepLowGullSearch(World, B, I, RiderM, ForwardM, RiderLoc.Z, GullQ, WaterTraceBudget))
								{
									continue;
								}
							}
							B.bPlacedInZone = true;
							B.bVisible = true;
							B.GullComp->SetVisibility(true);
							B.PoseWait = 0.0;
						}
						else
						{
							// Entering a coast zone mid-ride: stagger arrivals beyond CullM so none pop in.
							B.RecentreWait -= Dt;
							if (B.RecentreWait > 0.0)
							{
								continue;
							}
							BeginPlaceGullOrbit(World, B, I, false, RiderM, ForwardM, RiderLoc.Z, GullQ);
							if (B.LowSearch.bActive)
							{
								if (!StepLowGullSearch(World, B, I, RiderM, ForwardM, RiderLoc.Z, GullQ, WaterTraceBudget))
								{
									continue;
								}
							}
							B.bPlacedInZone = true;
						}
					}
				}
				else if (!B.bPlacedInZone)
				{
					continue;
				}

				B.Angle += B.AngularSpeed * Dt;
				FVector BodyCenter = GullBodyCenter(B, I, B.bVisible);
				double DistanceM = FVector::Dist(BodyCenter, RiderLoc) / 100.0;
				const FVector ToDirNow = (BodyCenter - RiderLoc).GetSafeNormal2D();
				const double AheadNow = FVector::DotProduct(ToDirNow, ViewDir2D);

				if (B.bVisible && (DistanceM > HideM || Veloverse::Gull::ShouldRecycleBehind(DistanceM, AheadNow)))
				{
					B.GullComp->SetVisibility(false);
					B.bVisible = false;
					if (bGullZone)
					{
						BeginPlaceGullOrbit(World, B, I, false, RiderM, ForwardM, RiderLoc.Z, GullQ);
						if (B.LowSearch.bActive)
						{
							if (!StepLowGullSearch(World, B, I, RiderM, ForwardM, RiderLoc.Z, GullQ, WaterTraceBudget))
							{
								B.bPlacedInZone = false;
								continue;
							}
						}
						BodyCenter = GullBodyCenter(B, I, false);
						DistanceM = FVector::Dist(BodyCenter, RiderLoc) / 100.0;
					}
					else
					{
						B.bPlacedInZone = false;
						B.RecentreWait = static_cast<double>(I) * Veloverse::Gull::ZoneEntryStaggerSec;
						continue;
					}
				}

				if (!B.bVisible)
				{
					if (!bGullZone)
					{
						if (DistanceM > HideM)
						{
							B.bPlacedInZone = false;
							B.RecentreWait = static_cast<double>(I) * Veloverse::Gull::ZoneEntryStaggerSec;
						}
						continue;
					}
					if (DistanceM > HideM)
					{
						BeginPlaceGullOrbit(World, B, I, false, RiderM, ForwardM, RiderLoc.Z, GullQ);
						if (B.LowSearch.bActive)
						{
							if (!StepLowGullSearch(World, B, I, RiderM, ForwardM, RiderLoc.Z, GullQ, WaterTraceBudget))
							{
								B.bPlacedInZone = false;
								continue;
							}
						}
						BodyCenter = GullBodyCenter(B, I, false);
						DistanceM = FVector::Dist(BodyCenter, RiderLoc) / 100.0;
					}
					const FVector ToDir = (BodyCenter - RiderLoc).GetSafeNormal2D();
					const double Ahead = FVector::DotProduct(ToDir, ViewDir2D);
					if (DistanceM <= HideM && Veloverse::Gull::MayAppear(DistanceM, Ahead, GullQ))
					{
						B.GullComp->SetVisibility(true);
						B.bVisible = true;
						B.PoseWait = 0.0;
					}
					else
					{
						continue;
					}
				}

				// Tangent heading + natural bank into the turn (rotated around body pivot).
				const float Dir = B.AngularSpeed >= 0.f ? 1.f : -1.f;
				const float YawRad = B.Angle + Dir * HALF_PI;
				const float YawDeg = FMath::RadiansToDegrees(YawRad);
				const float BankDeg = -Dir * (14.f + 6.f * FMath::Sin(T * 0.4f + I));

				// Staggered lookahead guard along the orbit (5.0 / 3.0 / 1.5 s ahead) so a low gull climbs
				// smoothly at 3.5-5.5 m/s before reaching any newly streamed obstacle — never jumping.
				if (B.bLow && World && WaterTraceBudget > 0)
				{
					B.LowCheckWait -= Dt;
					if (B.LowCheckWait <= 0.0)
					{
						B.LowCheckWait = 0.50;
						--WaterTraceBudget;
						const double LeadSec = Veloverse::Gull::ObstacleLookaheadSec(B.LowLookaheadPhase++);
						const Veloverse::Gull::FPoint2 AheadPtM = Veloverse::Gull::OrbitPointAt(BirdOrbit(B), LeadSec);
						const double TopZCm = FMath::Max(RiderLoc.Z, B.WaterBaseZ) + 6000.0;
						double WaterZCm = 0.0;
						const double T0 = FPlatformTime::Seconds();
						const bool bOpen =
						    IsOpenWaterPoint(World, AheadPtM.X * 100.0, AheadPtM.Y * 100.0, TopZCm, BodyCenter.Z, WaterZCm);
						FrameTraceMs += (FPlatformTime::Seconds() - T0) * 1000.0;
						if (!bOpen)
						{
							const double SafeZCm =
							    FMath::Max(RiderLoc.Z, B.WaterBaseZ) + Veloverse::Gull::MinHighAltitudeM * 100.0;
							if (SafeZCm > B.LowSafeFloorZ)
							{
								B.LowSafeFloorZ = SafeZCm;
								B.SafeFloorLeadSec = LeadSec;
							}
							else
							{
								B.SafeFloorLeadSec = FMath::Min(B.SafeFloorLeadSec, LeadSec);
							}
						}
					}
				}

				UpdateGullTransform(B, BodyCenter, YawDeg, BankDeg);
				if (bGullZone && B.bPlacedInZone && B.bVisible && B.GullComp->IsVisible())
				{
					const FVector P = BodyCenter * 0.01;
					LifeAudio.AddCall(Veloverse::WorldLifeAudio::ECallKind::Gull, I, B.AudioGeneration,
					                  {P.X, P.Y, P.Z});
				}

				const int32 WantLod = Veloverse::Gull::SelectForcedLod(DistanceM, B.ForcedLod, GullQ);
				if (WantLod != B.ForcedLod)
				{
					B.ForcedLod = WantLod;
					B.GullComp->SetForcedLOD(WantLod);
				}

				const Veloverse::Gull::FAnimSample Sample = Veloverse::Gull::SampleCycle(Clock, B.GlideCycle);
				B.PoseWait -= Dt;
				if (B.PoseWait <= 0.0)
				{
					PoseGull(B, Sample);
					B.PoseWait = Veloverse::Gull::PoseIntervalSec(DistanceM, Sample.bFlapping, GullQ);
					++GullsPosed;
				}

				const Veloverse::Gull::FProjection Proj = Veloverse::Gull::ProjectToCamera(
				    {BodyCenter.X / 100.0, BodyCenter.Y / 100.0, BodyCenter.Z / 100.0}, CamPosM, CamFwdP, CamRightP,
				    CamUpP, CamFovDeg, Veloverse::Gull::ChaseAspect, Veloverse::Gull::ChaseWidthPx, B.Wingspan / 100.0);
				if (Proj.bInFrame)
				{
					MaxGullWidthPx = FMath::Max(MaxGullWidthPx, Proj.WidthPx);
					if (Proj.WidthPx >= Veloverse::Gull::InFrameMinPx)
					{
						++GullsInFrame8;
					}
					if (Proj.WidthPx >= Veloverse::Gull::CloseMinPx)
					{
						++GullsInFrame25;
					}
				}

				++GullsShown;
				if (B.bLow)
				{
					++GullsLowShown;
				}
				if (B.ForcedLod == 1) ++GullsLod0;
				else ++GullsLod1;
				continue;
			}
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
			++DarkShown;
		}
		bGullsInitialized = true;
		BirdTracePeak = FMath::Max(BirdTracePeak, FrameTraceMs);
	}
	if (bLogLife)
	{
		const double BirdMs = (FPlatformTime::Seconds() - BirdStartSec) * 1000.0;
		BirdMsAccum += BirdMs;
		BirdMsPeak = FMath::Max(BirdMsPeak, BirdMs);
		BirdMsRunPeak = FMath::Max(BirdMsRunPeak, BirdMs);
		++BirdMsFrames;
		if (bGullZone && GullProbe.IsEmpty())
		{
			++BirdZoneFrames;
			if (GullsInFrame8 >= 3)
			{
				++BirdFrames3x8;
			}
			if (GullsInFrame25 >= 1)
			{
				++BirdFrames1x25;
			}
		}
		BirdLogAccum += Dt;
		if (BirdLogAccum >= 1.0)
		{
			const double AvgMs = BirdMsFrames > 0 ? BirdMsAccum / BirdMsFrames : 0.0;
			const double Share3x8 = BirdZoneFrames > 0 ? (100.0 * BirdFrames3x8 / BirdZoneFrames) : 0.0;
			const double Share1x25 = BirdZoneFrames > 0 ? (100.0 * BirdFrames1x25 / BirdZoneFrames) : 0.0;
			UE_LOG(LogTemp, Display,
			       TEXT("RIDE birds: q=%d zone=%d gulls=%d/%d (low=%d lod0=%d lod1=%d posed=%d) "
			            "in_frame=%d>=8px %d>=25px max=%.0fpx share3x8=%.1f%% share1x25=%.1f%% "
			            "dark=%d tick=%.3f ms avg=%.3f ms peak=%.3f ms (trace=%.3f ms) run_peak=%.3f ms"),
			       QualityTier, bGullZone ? 1 : 0, GullsShown, GullQ.MaxGulls, GullsLowShown, GullsLod0, GullsLod1,
			       GullsPosed, GullsInFrame8, GullsInFrame25, MaxGullWidthPx, Share3x8, Share1x25, DarkShown, BirdMs,
			       AvgMs, BirdMsPeak, BirdTracePeak, BirdMsRunPeak);
			BirdMsAccum = 0.0;
			BirdMsPeak = 0.0;
			BirdTracePeak = 0.0;
			BirdMsFrames = 0;
			BirdLogAccum = 0.0;
		}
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

	// Cars yield to the riders on the road as they do to the pacers.
	TArray<FVector> Riders = OtherRiders;
	TickRoadRiders(Dt, RiderLoc, Road, Riders);

	// 4. Pooled lakefront walkers, standing spectators & sparse harbour avenue traffic.
	const bool bRunLakefront = bLakefrontEnabled && LakefrontSim.Valid();
	const bool bRunTraffic = bTrafficEnabled && TrafficSim.Valid();
	if (bRunLakefront || bRunTraffic)
	{
		if (ARidePawn* Owner = OwnerPawn.Get())
		{
			QualityCheckAccum += Dt;
			if (QualityCheckAccum >= 1.0)
			{
				QualityCheckAccum = 0.0;
				UpdateQuality(Owner);
			}
			if (bRunLakefront)
			{
				TickLakefront(BoundWorld.Get(), Owner, Dt, RiderLoc);
			}
			if (bRunTraffic)
			{
				TickTraffic(BoundWorld.Get(), Owner, Dt, RiderLoc, Riders, LifeAudio);
			}
			else
			{
				LastTrafficMs = 0.0;
				LastVisibleCars = 0;
			}
			if (bLogLife && !bRunLakefront)
			{
				LogAccum += Dt;
				if (LogAccum >= 1.0)
				{
					LogAccum = 0.0;
					UE_LOG(LogTemp, Display,
					       TEXT("RIDE life: q=%d cars=%d/%d aves=%d traffic=%.3f ms"), QualityTier,
					       LastVisibleCars, CarPool.Num(),
					       static_cast<int32>(TrafficSim.GetAvenues().size()), LastTrafficMs);
				}
			}
		}
	}
}

void URideWorldLife::ClearRoadRiders()
{
	for (FCyclistSlot& Slot : CyclistPool)
	{
		Slot.Visual.Destroy();
	}
	CyclistPool.Reset();
	RoadSim = Veloverse::RoadRiders::FSimulation(static_cast<uint32>(FPlatformTime::Cycles()));
	RoadTrack.Reset();
	DetachedTracks.Reset();
	RoadShownS = 0.0;
}

void URideWorldLife::TickRoadRiders(float Dt, const FVector& RiderLoc, const FRideRoadView& Road,
                                    TArray<FVector>& OutRiders)
{
	using namespace Veloverse::RoadRiders;
	ARidePawn* Owner = OwnerPawn.Get();
	const URideTrack* Track = Road.Track;
	if (!Owner || !bRoadRidersEnabled || !Road.bShow || !Track || Track->Length() <= 0.f)
	{
		if (RoadTrack.IsValid())
		{
			RoadSim.Reset();
			RoadTrack.Reset();
			DetachedTracks.Reset();
			for (FCyclistSlot& Slot : CyclistPool)
			{
				Slot.AgentId = INDEX_NONE;
				Slot.bVisible = false;
				Slot.Visual.SetActive(false, false);
			}
		}
		return;
	}
	const double StartSec = bLogLife ? FPlatformTime::Seconds() : 0.0;
	// The pool, made as the ride starts so that nobody's arrival costs a hitch.
	const int32 PoolSize = QualityTier <= 0 ? 2 : 3;
	while (CyclistPool.Num() < PoolSize)
	{
		const int32 I = CyclistPool.Num();
		FRideCyclistLook Look = MakeCyclistLook(I * 97 + 19);
		Look.BodyIdx = I % 6;
		Look.BikeIdx = AmbientBikePalette[I % UE_ARRAY_COUNT(AmbientBikePalette)];
		FCyclistSlot Slot;
		Slot.Visual = Owner->CreateAmbientCyclist(Look);
		if (!Slot.Visual.Bike)
		{
			return;
		}
		Slot.Visual.SetActive(false, false);
		CyclistPool.Add(MoveTemp(Slot));
	}
	RoadSim.SetMax(PoolSize);

	const double Side = Track->KeepLeft > 0.f ? -1.0 : 1.0;
	const double LenM = Track->Length() / 100.0;
	const auto TrackOf = [this, Track](const FRider& R) -> const URideTrack*
	{
		const TStrongObjectPtr<const URideTrack>* Old = R.bDetached ? DetachedTracks.Find(R.Id) : nullptr;
		return Old ? Old->Get() : Track;
	};
	const auto CentreAt = [](const URideTrack& On, double M)
	{ return On.Point(On.Wrap(static_cast<float>(M * 100.0)), 0.f, 0.f); };

	if (FVector::DistSquaredXY(RiderLoc, RoadRiderLoc) > FMath::Square(4000.0) && RoadTrack.IsValid())
	{
		RoadSim.Reset(); // the player was put somewhere else
		DetachedTracks.Reset();
	}
	RoadRiderLoc = RiderLoc;
	if (RoadTrack.IsValid() && RoadTrack.Get() != Track)
	{
		// A turn, or a route carried on: the same road under each rider on the new track, if it is.
		const URideTrack& Old = *RoadTrack.Get();
		for (const FRider& R : RoadSim.Riders())
		{
			if (!R.bDetached)
			{
				DetachedTracks.Add(R.Id, TStrongObjectPtr<const URideTrack>(&Old));
			}
		}
		RoadSim.Retrack(LenM, Track->bClosed,
		                [this, &Old, Track, &CentreAt](const FRider& R, double& OutM)
		                {
			                const FVector Was = CentreAt(Old, R.M);
			                const float S = Track->Nearest(Was);
			                const FVector Now = Track->Point(S, 0.f, 0.f);
			                float OldYaw = 0.f, NewYaw = 0.f;
			                FVector Unused;
			                Old.At(Old.Wrap(static_cast<float>(R.M * 100.0)), Unused, OldYaw);
			                Track->At(S, Unused, NewYaw);
			                if (FVector::DistXY(Was, Now) > 150.0 || FMath::Abs(Was.Z - Now.Z) > 200.0 ||
			                    FMath::Abs(FMath::FindDeltaAngleDegrees(OldYaw, NewYaw)) > 45.f)
			                {
				                return false;
			                }
			                OutM = S / 100.0;
			                DetachedTracks.Remove(R.Id);
			                return true;
		                });
	}
	RoadTrack = TStrongObjectPtr<const URideTrack>(Track);

	FView View;
	View.TrackLenM = LenM;
	View.bClosed = Track->bClosed;
	View.PlayerM = Track->Wrap(static_cast<float>(Road.DistanceCm)) / 100.0;
	View.PlayerLatM = Road.PlayerLaneCm / 100.0;
	View.PlayerSpeed = Road.SpeedMps;
	View.Side = Side;
	View.bRace = Road.bRace;
	View.Others = Road.Others;

	struct FGround
	{
		TFunctionRef<const URideTrack*(const FRider&)> TrackOf;
		const FRideRoadView& Road;
		FVector Player;
		double Side;

		double Grade(const FRider& R, double M) const
		{
			const URideTrack& On = *TrackOf(R);
			return On.Grade(On.Wrap(static_cast<float>(M * 100.0)));
		}
		double Straight(const FRider& R, double M) const
		{
			const URideTrack& On = *TrackOf(R);
			return FVector::DistXY(On.Point(On.Wrap(static_cast<float>(M * 100.0)), 0.f, 0.f), Player) / 100.0;
		}
		double Edge(const FRider& R, double M) const
		{
			const URideTrack& On = *TrackOf(R);
			const FVector At = On.Point(On.Wrap(static_cast<float>(M * 100.0)),
			                            static_cast<float>(R.LatM * Side * 100.0), 0.f);
			return Road.IsPath && Road.IsPath(At) ? PathEdgeM : EdgeM;
		}
	} Ground{TrackOf, Road, RiderLoc, Side};

	if (RoadStageS >= 0.f && !Road.bRace)
	{
		const double Was = RoadShownS;
		RoadShownS += Dt;
		if (Was < RoadStageS && RoadShownS >= RoadStageS)
		{
			RoadSim.Stage(View, 25.0, 150.0);
			DetachedTracks.Reset();
		}
	}
	RoadSim.Step(Dt, View, Ground);

	// Each rider keeps its slot, and so its kit, for as long as it is about.
	const std::vector<FRider>& All = RoadSim.Riders();
	for (FCyclistSlot& Slot : CyclistPool)
	{
		const bool bStillThere = std::any_of(All.begin(), All.end(),
		                                     [&Slot](const FRider& R) { return R.Id == Slot.AgentId; });
		if (!bStillThere && (Slot.bVisible || Slot.AgentId != INDEX_NONE))
		{
			DetachedTracks.Remove(Slot.AgentId);
			Slot.AgentId = INDEX_NONE;
			Slot.bVisible = false;
			Slot.bShadow = false;
			Slot.Visual.SetActive(false, false);
		}
	}
	const double ShadowM = Veloverse::Lakefront::QualityConfig(QualityTier).ShadowDistM;
	int32 Shown = 0;
	double NearestM = -1.0;
	for (const FRider& R : All)
	{
		FCyclistSlot* Slot = CyclistPool.FindByPredicate([&R](const FCyclistSlot& S) { return S.AgentId == R.Id; });
		if (!Slot)
		{
			Slot = CyclistPool.FindByPredicate([](const FCyclistSlot& S) { return S.AgentId == INDEX_NONE; });
			if (!Slot)
			{
				continue;
			}
			Slot->AgentId = R.Id;
			Owner->ApplyCyclistKit(Slot->Visual, MakeCyclistLook(static_cast<int32>(R.Seed)));
		}
		const URideTrack& On = *TrackOf(R);
		const double Away = Ground.Straight(R, R.M);
		const bool bWantShadow = ShadowM > 0.0 && Away <= ShadowM;
		if (!Slot->bVisible || bWantShadow != Slot->bShadow)
		{
			Slot->bVisible = true;
			Slot->bShadow = bWantShadow;
			Slot->Visual.SetActive(true, bWantShadow);
		}
		// Banked into the bend: curvature from the road's heading either side, the way they ride.
		float Before = 0.f, After = 0.f;
		FVector Unused;
		On.At(On.Wrap(static_cast<float>((R.M - 3.0 * R.Dir) * 100.0)), Unused, Before);
		On.At(On.Wrap(static_cast<float>((R.M + 3.0 * R.Dir) * 100.0)), Unused, After);
		const double Curve = FMath::DegreesToRadians(FMath::FindDeltaAngleDegrees(Before, After)) / 6.0;
		Owner->PlaceAmbientCyclist(Slot->Visual, On, R.M * 100.0, static_cast<float>(R.LatM * Side * 100.0),
		                           R.Dir, static_cast<float>(LeanDeg(R.Speed, Curve)), Dt);
		const double DistCm = R.DistanceM * 100.0;
		const float Effort = FMath::GetMappedRangeValueClamped(FVector2f(3.6f, 9.f), FVector2f(0.2f, 1.f),
		                                                       static_cast<float>(R.Speed));
		Slot->Visual.Roll(DistCm, static_cast<float>(R.CrankTurns) * FRideCyclistVisual::PedalLoopSec, Effort);
		OutRiders.Add(Slot->Visual.Bike->GetComponentLocation());
		++Shown;
		NearestM = NearestM < 0.0 ? Away : FMath::Min(NearestM, Away);
	}

	if (bLogLife)
	{
		RoadLogAccum += Dt;
		RoadTickMs = (FPlatformTime::Seconds() - StartSec) * 1000.0;
		if (RoadLogAccum >= 1.0)
		{
			RoadLogAccum = 0.0;
			FString Who;
			for (const FRider& R : All)
			{
				Who += FString::Printf(TEXT(" [%d %s %+.0f m lat %+.2f %.1f m/s%s]"), R.Id,
				                       R.Dir > 0 ? TEXT("same") : TEXT("oncoming"),
				                       Delta(R.M, View.PlayerM, R.TrackLenM, R.bClosed), R.LatM * Side, R.Speed,
				                       R.bDetached ? TEXT(" off-route") : TEXT(""));
			}
			UE_LOG(LogTemp, Display, TEXT("RIDE road riders: %d/%d nearest=%.0f m tick=%.3f ms%s"), Shown,
			       CyclistPool.Num(), NearestM, RoadTickMs, *Who);
		}
	}
}

void URideWorldLife::TickLakefront(UWorld* World, ARidePawn* Owner, float Dt, const FVector& RiderLoc)
{
	const double StartSec = bLogLife ? FPlatformTime::Seconds() : 0.0;
	const Veloverse::FPoint3 RiderM{RiderLoc.X / 100.0, RiderLoc.Y / 100.0, RiderLoc.Z / 100.0};

	// Lazily sample exact slab heights near the rider (<= 4 traces per 0.2 s).
	SurfaceProbeAccum += Dt;
	if (SurfaceProbeAccum >= 0.2)
	{
		SurfaceProbeAccum = 0.0;
		ProbePromenadeHeights(World, Owner, RiderLoc);
	}

	LakefrontSim.Tick(Dt, RiderM);

	const FQualityConfig& Cfg = LakefrontSim.GetQuality();
	const double ShadowSq = Cfg.ShadowDistM > 0.0 ? FMath::Square(Cfg.ShadowDistM) : -1.0;
	const std::vector<FAgent>& Agents = LakefrontSim.GetAgents();

	// 1. Assign pooled walker/standing slots (pinned by AgentId so outfits never swap in view).
	int32 VisibleWalkers = 0;
	if (WalkerPool.Num() > 0 && WalkerRigs.Num() > 0)
	{
		std::vector<int> ActiveWalkerIds;
		ActiveWalkerIds.reserve(WalkerPool.Num());
		for (const FWalkerSlot& Slot : WalkerPool)
		{
			if (Slot.bVisible && Slot.AgentId != INDEX_NONE)
			{
				ActiveWalkerIds.push_back(Slot.AgentId);
			}
		}
		const std::vector<int> Chosen =
		    LakefrontSim.SelectVisible(EAgentKind::Walker, RiderM, ActiveWalkerIds, WalkerPool.Num(), true);

		const std::vector<int> Dressed = LakefrontSim.DressVisible(Chosen, WalkerRigs.Num());
		TBitArray<> KeepSlot(false, WalkerPool.Num());
		TArray<int32> Unassigned; // positions in Chosen
		for (int32 C = 0; C < static_cast<int32>(Chosen.size()); ++C)
		{
			const int Idx = Chosen[C];
			const int32 Id = Agents[Idx].Id;
			bool bFound = false;
			for (int32 S = 0; S < WalkerPool.Num(); ++S)
			{
				if (WalkerPool[S].AgentId == Id)
				{
					KeepSlot[S] = true;
					bFound = true;
					break;
				}
			}
			if (!bFound)
			{
				Unassigned.Add(C);
			}
		}
		// Release slots whose agents moved past CullExitM.
		for (int32 S = 0; S < WalkerPool.Num(); ++S)
		{
			if (!KeepSlot[S] && (WalkerPool[S].bVisible || WalkerPool[S].AgentId != INDEX_NONE))
			{
				WalkerPool[S].AgentId = INDEX_NONE;
				WalkerPool[S].bVisible = false;
				WalkerPool[S].bShadow = false;
				if (IsValid(WalkerPool[S].Comp))
				{
					WalkerPool[S].Comp->SetVisibility(false, true);
					WalkerPool[S].Comp->SetCastShadow(false);
				}
			}
		}
		// Acquire free slots, preferring one already wearing the outfit.
		for (int32 C : Unassigned)
		{
			const FAgent& A = Agents[Chosen[C]];
			const int32 WantRig = Dressed[C];
			int32 Pick = INDEX_NONE;
			for (int32 S = 0; S < WalkerPool.Num(); ++S)
			{
				if (!KeepSlot[S] && WalkerPool[S].RigIdx == WantRig)
				{
					Pick = S;
					break;
				}
			}
			if (Pick == INDEX_NONE)
			{
				for (int32 S = 0; S < WalkerPool.Num(); ++S)
				{
					if (!KeepSlot[S])
					{
						Pick = S;
						break;
					}
				}
			}
			// No free slot wears it: change the slot's mesh rather than the walker's outfit.
			if (Pick != INDEX_NONE && WalkerPool[Pick].RigIdx != WantRig)
			{
				if (IsValid(WalkerPool[Pick].Comp) && WalkerRigs.IsValidIndex(WantRig) &&
				    IsValid(WalkerRigs[WantRig].Mesh))
				{
					WalkerPool[Pick].Comp->SetSkinnedAssetAndUpdate(WalkerRigs[WantRig].Mesh);
					WalkerPool[Pick].RigIdx = WantRig;
				}
				else
				{
					Pick = INDEX_NONE;
				}
			}
			if (Pick != INDEX_NONE)
			{
				KeepSlot[Pick] = true;
				WalkerPool[Pick].AgentId = A.Id;
				WalkerPool[Pick].bVisible = true;
				if (IsValid(WalkerPool[Pick].Comp))
				{
					WalkerPool[Pick].Comp->SetVisibility(true, true);
				}
			}
		}

		// Map AgentId -> index for fast O(1) lookup of active slots.
		TMap<int32, int32> IdToIdx;
		IdToIdx.Reserve(static_cast<int32>(Chosen.size()));
		for (int Idx : Chosen)
		{
			IdToIdx.Add(Agents[Idx].Id, Idx);
		}
		for (int32 S = 0; S < WalkerPool.Num(); ++S)
		{
			FWalkerSlot& Slot = WalkerPool[S];
			if (!Slot.bVisible || !IsValid(Slot.Comp))
			{
				continue;
			}
			const int32* AgentIdxPtr = IdToIdx.Find(Slot.AgentId);
			if (!AgentIdxPtr)
			{
				continue;
			}
			++VisibleWalkers;
			const FAgent& A = Agents[*AgentIdxPtr];
			const FWorldPose Pose = LakefrontSim.PoseOf(A);
			const FTransform Now = ToUeTransform(Pose);
			const double DistSqM = FMath::Square(Pose.Pos.X - RiderM.X) + FMath::Square(Pose.Pos.Y - RiderM.Y);
			const bool bWantShadow = ShadowSq > 0.0 && DistSqM <= ShadowSq;
			if (bWantShadow != Slot.bShadow)
			{
				Slot.bShadow = bWantShadow;
				Slot.Comp->SetCastShadow(bWantShadow);
			}

			// Distance-LOD pose throttling: near full rate, mid half rate, far quarter rate.
			const uint64 Stride = DistSqM < 45.0 * 45.0 ? 1 : (DistSqM < 95.0 * 95.0 ? 2 : 4);
			if ((FrameCounter + static_cast<uint64>(S)) % Stride != 0)
			{
				Slot.Comp->SetWorldTransform(Now);
				continue;
			}
			FVector PartnerWorld;
			const FVector* GlancePtr = nullptr;
			// Followers glance at their leader, the leader at whoever walks beside them.
			const int32 Mate = A.Rank > 0 ? A.LeaderIdx : (A.GroupSize > 1 ? *AgentIdxPtr + 1 : INDEX_NONE);
			if (Mate >= 0 && Mate < static_cast<int32>(Agents.size()))
			{
				const FWorldPose P = LakefrontSim.PoseOf(Agents[Mate]);
				PartnerWorld = FVector(P.Pos.X * 100.0, P.Pos.Y * 100.0, P.Pos.Z * 100.0);
				GlancePtr = &PartnerWorld;
			}
			if (!WalkerRigs.IsValidIndex(Slot.RigIdx) || !IsValid(Slot.Comp->GetSkinnedAsset()))
			{
				continue;
			}
			const FWalkerRig& Rig = WalkerRigs[Slot.RigIdx];
			PoseWalker(*Slot.Comp, Rig.RestPose, Rig.Pelvis, Rig.Spine1, Rig.Spine2, Rig.Spine3, Rig.Neck, Rig.Head,
			           Rig.Thigh, Rig.Calf, Rig.Foot, Rig.Ball, Rig.UpperArm, Rig.LowerArm, Rig.Hand, Rig.HipHeight,
			           Rig.UpperLegSq, Rig.LowerLegSq, Rig.LegReach, Rig.UpperArmLen, A.StrideClockS, Clock, A.Id,
			           A.EffectiveSpeedMps, Now,
			           [&](double DeltaSec) { return ToUeTransform(LakefrontSim.PredictWalkerPose(A, DeltaSec)); },
			           GlancePtr,
			           A.Kind == EAgentKind::Sitting
			               ? FMath::Clamp((A.Seat.Z - Pose.Pos.Z) * 100.0 + BenchSeatTopCm, 35.0, 62.0)
			               : 0.0);
		}
	}

	if (bLogLife)
	{
		const double Ms = (FPlatformTime::Seconds() - StartSec) * 1000.0;
		LogAccum += Dt;
		if (LogAccum >= 1.0)
		{
			LogAccum = 0.0;
			UE_LOG(LogTemp, Display,
			       TEXT("RIDE life: q=%d walkers=%d/%d props=%d standing=%d tick=%.3f ms "
			            "cars=%d/%d aves=%d traffic=%.3f ms"),
			       QualityTier, VisibleWalkers, WalkerPool.Num(),
			       static_cast<int32>(LakefrontSim.GetProps().size()),
			       static_cast<int32>(LakefrontSim.GetStandingSpots().size()), Ms, LastVisibleCars, CarPool.Num(),
			       static_cast<int32>(TrafficSim.GetAvenues().size()), LastTrafficMs);
			// Where people are seated, for aiming -RideDrone at them.
			for (const FAgent& A : Agents)
			{
				const FWorldPose P = LakefrontSim.PoseOf(A);
				if (A.Kind == EAgentKind::Sitting &&
				    FMath::Square(P.Pos.X - RiderM.X) + FMath::Square(P.Pos.Y - RiderM.Y) < FMath::Square(80.0))
				{
					UE_LOG(LogTemp, Display, TEXT("RIDE seated: id=%d rider=%.1f,%.1f at %.2f,%.2f,%.2f yaw %.1f"), A.Id,
					       RiderM.X, RiderM.Y, P.Pos.X, P.Pos.Y, P.Pos.Z, P.YawDeg);
				}
			}
		}
	}
}

void URideWorldLife::TickTraffic(UWorld* World, ARidePawn* Owner, float Dt, const FVector& RiderLoc,
                                 const TArray<FVector>& OtherRiders, Veloverse::WorldLifeAudio::FSnapshot& LifeAudio)
{
	const double StartSec = bLogLife ? FPlatformTime::Seconds() : 0.0;
	const Veloverse::FPoint3 RiderM{RiderLoc.X / 100.0, RiderLoc.Y / 100.0, RiderLoc.Z / 100.0};

	// Lazily sample exact asphalt heights underneath any overhead 606 spans (<= 4 traces per 0.2 s).
	TrafficProbeAccum += Dt;
	if (TrafficProbeAccum >= 0.2)
	{
		TrafficProbeAccum = 0.0;
		ProbeTrafficHeights(World, Owner, RiderLoc);
	}

	std::vector<Veloverse::FPoint3> PacersM;
	PacersM.reserve(OtherRiders.Num());
	for (const FVector& P : OtherRiders)
	{
		PacersM.push_back({P.X / 100.0, P.Y / 100.0, P.Z / 100.0});
	}
	TrafficSim.Tick(Dt, RiderM, PacersM);

	// Scale moving car headlamps, tail lamps, and taxi roof sign with exposure and dusk lamps.
	if ((CarHeadMid || CarTailMid) && Owner)
	{
		const float Lamps = Owner->CurrentLampsAlpha();
		const float InvExp = Owner->CurrentExposureInverse();
		const float HeadStrength = FMath::Lerp(0.55f, 4.5f, Lamps) * InvExp;
		const float TailStrength = FMath::Lerp(0.20f, 3.0f, Lamps) * InvExp;
		if (CarHeadMid && (LastCarHeadStrength < 0.f ||
		                   FMath::Abs(HeadStrength - LastCarHeadStrength) > 0.02f * FMath::Max(1.f, LastCarHeadStrength)))
		{
			CarHeadMid->SetScalarParameterValue(TEXT("Strength"), HeadStrength);
			LastCarHeadStrength = HeadStrength;
		}
		if (CarTailMid && (LastCarTailStrength < 0.f ||
		                   FMath::Abs(TailStrength - LastCarTailStrength) > 0.02f * FMath::Max(1.f, LastCarTailStrength)))
		{
			CarTailMid->SetScalarParameterValue(TEXT("Strength"), TailStrength);
			LastCarTailStrength = TailStrength;
		}
	}

	int32 VisibleCars = 0;
	const auto& Cars = TrafficSim.GetCars();
	if (CarPool.Num() > 0 && !Cars.empty())
	{
		const Veloverse::Traffic::FQualityConfig& Cfg = TrafficSim.GetQuality();
		const double ShadowSq = Cfg.ShadowDistM > 0.0 ? FMath::Square(Cfg.ShadowDistM) : -1.0;

		std::vector<int> ActiveIds;
		ActiveIds.reserve(CarPool.Num());
		for (const FCarSlot& Slot : CarPool)
		{
			if (Slot.bVisible && Slot.CarId != INDEX_NONE)
			{
				ActiveIds.push_back(Slot.CarId);
			}
		}
		const std::vector<int> Chosen = TrafficSim.SelectVisible(RiderM, ActiveIds, CarPool.Num());

		std::vector<Veloverse::Traffic::FPoolSlotState> SlotStates;
		SlotStates.reserve(CarPool.Num());
		for (const FCarSlot& Slot : CarPool)
		{
			SlotStates.push_back({Slot.CarId, Slot.ArchetypeIdx, Slot.bVisible});
		}
		std::array<bool, Veloverse::Traffic::CarTypeCount> Available{};
		for (int32 T = 0; T < Veloverse::Traffic::CarTypeCount; ++T)
		{
			Available[static_cast<size_t>(T)] = CarArchetypes.IsValidIndex(T) && CarArchetypes[T].bLoaded;
		}
		const int32 ForcedArch =
		    (ForcedCarType >= 0 && ForcedCarType < Veloverse::Traffic::CarTypeCount) ? ForcedCarType : -1;
		const Veloverse::Traffic::FPoolStepResult Step =
		    Veloverse::Traffic::AssignPoolSlots(SlotStates, Cars, Chosen, Available, ForcedArch);

		for (int S : Step.ReleasedSlots)
		{
			CarPool[S].CarId = INDEX_NONE;
			CarPool[S].bVisible = false;
			CarPool[S].bShadow = false;
			SetCarSlotActive(World, CarPool[S].Root, CarPool[S].AllMeshes, false, false);
		}
		for (const Veloverse::Traffic::FPoolAcquisition& Acq : Step.Acquired)
		{
			FCarSlot& Slot = CarPool[Acq.SlotIdx];
			if (Acq.bReconfigured)
			{
				ConfigureCarSlot(Owner, Slot, Acq.ArchetypeIdx);
			}
			const Veloverse::Traffic::FCar& C = Cars[Acq.CarIdx];
			Slot.CarId = C.Id;
			Slot.bVisible = true;
			Slot.bShadow = false;
			if (Slot.StyleSeed != C.StyleSeed)
			{
				Slot.StyleSeed = C.StyleSeed;
				const FLinearColor Paint =
				    CarPaints[Veloverse::Traffic::SelectPaintIndex(C.StyleSeed, UE_ARRAY_COUNT(CarPaints))];
				for (UMaterialInstanceDynamic* Mid : Slot.BodyMids)
				{
					if (Mid)
					{
						Mid->SetVectorParameterValue(TEXT("Tint"), Paint);
						Mid->SetScalarParameterValue(TEXT("InstanceVary"), 0.0f);
					}
				}
				const float PlateIdx = static_cast<float>(Veloverse::Traffic::SelectPlateIndex(C.StyleSeed));
				for (UMaterialInstanceDynamic* Mid : Slot.TrimMids)
				{
					if (Mid)
					{
						Mid->SetScalarParameterValue(TEXT("PlateIndex"), PlateIdx);
					}
				}
			}
			SetCarSlotActive(World, Slot.Root, Slot.AllMeshes, true, false);
		}

		TMap<int32, int32> IdToIdx;
		IdToIdx.Reserve(static_cast<int32>(Chosen.size()));
		for (int Idx : Chosen)
		{
			IdToIdx.Add(Cars[Idx].Id, Idx);
		}
		TMap<int32, double> ListenerAlong;
		const FQuat HarbourMeshToActor(FVector::UpVector, HALF_PI); // local -Y forward -> actor +X forward
		for (FCarSlot& Slot : CarPool)
		{
			if (!Slot.bVisible || !Slot.Root)
			{
				continue;
			}
			const int32* CarIdxPtr = IdToIdx.Find(Slot.CarId);
			if (!CarIdxPtr)
			{
				continue;
			}
			++VisibleCars;
			const Veloverse::Traffic::FCar& C = Cars[*CarIdxPtr];
			const Veloverse::Traffic::FCarPose Pose = TrafficSim.PoseOf(C);
			const double DistSqM = FMath::Square(Pose.Pos.X - RiderM.X) + FMath::Square(Pose.Pos.Y - RiderM.Y);
			const bool bWantShadow = ShadowSq > 0.0 && DistSqM <= ShadowSq;
			if (bWantShadow != Slot.bShadow)
			{
				Slot.bShadow = bWantShadow;
				SetCarSlotActive(World, Slot.Root, Slot.AllMeshes, true, bWantShadow);
			}
			const FQuat WorldRot = FRotator(Pose.PitchDeg, Pose.YawDeg, 0.0).Quaternion() * HarbourMeshToActor;
			Slot.Root->SetWorldLocationAndRotation(
			    FVector(Pose.Pos.X * 100.0, Pose.Pos.Y * 100.0, Pose.Pos.Z * 100.0), WorldRot);

			// Project once per avenue, but measure to this car's actual lane.
			const auto& Ear = LifeAudio.Listener.PositionM;
			const Veloverse::WorldLifeAudio::FVec3 CarM{Pose.Pos.X, Pose.Pos.Y, Pose.Pos.Z};
			if (C.EffectiveSpeedMps > 0 && (CarM - Ear).Length() < 95.0)
			{
				const auto& Corridor = TrafficSim.GetAvenues()[C.AvenueIdx].Corridor;
				if (!ListenerAlong.Contains(C.AvenueIdx))
				{
					double Along, Off;
					const bool bHit = Corridor.Project(Ear.X, Ear.Y, Along, Off, 65.0);
					ListenerAlong.Add(C.AvenueIdx, bHit ? Along : -1.0);
				}
				const double S = ListenerAlong[C.AvenueIdx];
				if (S >= 0)
				{
					const auto LanePoint = Corridor.PointAt(S, Veloverse::Traffic::LaneOf(C));
					const double Offset = std::hypot(Ear.X - LanePoint.X, Ear.Y - LanePoint.Y);
					const FVector V = FRotator(Pose.PitchDeg, Pose.YawDeg, 0).Vector() * C.EffectiveSpeedMps;
					const auto Spatial = Veloverse::WorldLifeAudio::CarPassBy(
					    LifeAudio.Listener, CarM, {V.X, V.Y, V.Z}, Offset, false);
					LifeAudio.Cars.Add({static_cast<uint64>(C.Id), CarM, Spatial});
				}
			}

			// Spin wheels forward around local +X for HarbourCars (-Y nose).
			const FVector SpinAxis(1.0, 0.0, 0.0);
			for (const FCarWheelRig& W : Slot.Wheels)
			{
				if (W.Pivot)
				{
					const double AngleRad = C.DistanceM / W.ScaledRadiusM;
					W.Pivot->SetRelativeRotation(FQuat(SpinAxis, AngleRad));
				}
			}
		}
	}

	LastVisibleCars = VisibleCars;
	if (bLogLife)
	{
		LastTrafficMs = (FPlatformTime::Seconds() - StartSec) * 1000.0;
		if (VisibleCars > 0 && FrameCounter % 30 == 0 && Owner)
		{
			const FVector RiderFwd = Owner->GetActorForwardVector().GetSafeNormal2D();
			FString Near;
			for (const FCarSlot& Slot : CarPool)
			{
				if (!Slot.bVisible || !Slot.Root)
				{
					continue;
				}
				const FVector CarLoc = Slot.Root->GetComponentLocation();
				const double DistM = FVector::Dist2D(CarLoc, RiderLoc) / 100.0;
				if (DistM > 160.0)
				{
					continue;
				}
				const FVector ToCar = (CarLoc - RiderLoc).GetSafeNormal2D();
				const double AheadDot = FVector::DotProduct(ToCar, RiderFwd);
				const FVector CarFwd =
				    Slot.Root->GetComponentTransform().TransformVectorNoScale(FVector(0.0, -1.0, 0.0));
				const double DirDot = FVector::DotProduct(CarFwd.GetSafeNormal2D(), RiderFwd);
				if (!Near.IsEmpty())
				{
					Near += TEXT(", ");
				}
				Near += FString::Printf(TEXT("%s#%d@%.0fm(%.1f,%.1f,%.1f;ahead=%.2f,dir=%.2f)"),
				                        *CarArchetypes[Slot.ArchetypeIdx].Name.ToString(), Slot.CarId, DistM,
				                        CarLoc.X / 100.0, CarLoc.Y / 100.0, CarLoc.Z / 100.0, AheadDot, DirDot);
			}
			if (!Near.IsEmpty())
			{
				UE_LOG(LogTemp, Display, TEXT("RIDE traffic near t=%.1f: %s"), Clock, *Near);
			}
		}
	}
}

void URideWorldLife::Shutdown()
{
	if (Cattle)
	{
		Cattle->Shutdown();
		Cattle = nullptr;
	}
	UnbindWorld();
	BoundWorld = nullptr;
	OwnerPawn = nullptr;
	for (FBird& B : Birds)
	{
		if (B.Mesh)
		{
			B.Mesh->DestroyComponent();
		}
		if (B.GullComp)
		{
			B.GullComp->DestroyComponent();
		}
	}
	Birds.Reset();
	GullMesh = nullptr;
	GullNumBones = 0;
	for (int32 C = 0; C < 3; ++C)
	{
		GullClips[C] = FBakedGullClip();
	}
	BoatGroups.Reset();
	ScannedPropSources.Reset();
	ScannedTrafficSources.Reset();
	ClearLakefront();
	ClearTraffic();
	ClearRoadRiders();
	WalkerRigs.Reset();
}
