// G7 ambient world life: gently bobbing harbour boats, soaring coastal gulls & woodland birds
// with animated wingbeats, organic wind-gust modulation on WindDirectionalSource, and pooled
// lakefront walkers, standing spectators and cyclists driven by DA_RideTrack's road network.
#pragma once

#include "CoreMinimal.h"
#include "LakefrontLife.h"
#include "UObject/Object.h"
#include "RideWorldLife.generated.h"

class ARidePawn;
class UMaterialInstanceDynamic;
class UPoseableMeshComponent;
class UStaticMeshComponent;
class USkeletalMesh;
class USkeletalMeshComponent;

// Varied cyclist body, bike shape and kit swatches (indices into Veloverse::Shapes and ::Kit).
struct FRideCyclistLook
{
	int32 BodyIdx = 0;
	int32 BikeIdx = 0;
	int32 SkinIdx = 2;
	int32 HairIdx = 1;
	int32 JerseyIdx = 0;
	int32 AccentIdx = 0;
	int32 ShortsIdx = 0;
	int32 SocksIdx = 0;
	int32 HelmetIdx = 0;
	int32 ShoesIdx = 0;
	int32 GlovesIdx = 0;
};

// The same animated bike and rider for pacers and ambient traffic.
struct FRideCyclistVisual
{
	TObjectPtr<UStaticMeshComponent> Bike;
	TArray<TObjectPtr<UStaticMeshComponent>> Parts;
	TObjectPtr<USkeletalMeshComponent> Rider;
	TArray<TObjectPtr<UMaterialInstanceDynamic>> KitMids; // cached for cheap pooled re-colouring
	float CrankSeen = 0.f;                                // -RidePacerLog: the drawn crank's last angle, radians
	double CrankTurned = 0.0;                             // and all it has turned since the last line

	void Roll(double DistanceCm, float PedalPhase, float Effort);
	void SetActive(bool bVisible, bool bCastShadow);
	void Destroy();
};

class AWindDirectionalSource;
class UInstancedStaticMeshComponent;
class ULevel;
class UProceduralMeshComponent;
class UWorld;

UCLASS()
class VELOVERSE_API URideWorldLife : public UObject
{
	GENERATED_BODY()

public:
	void Init(UWorld* World, ARidePawn* Owner, const FVector& InitialFocus);
	void Tick(float Dt, const FVector& RiderLoc, bool bCoastal);
	void Shutdown();

private:
	struct FWalkerRig
	{
		UPROPERTY(Transient) TObjectPtr<USkeletalMesh> Mesh;
		TArray<FTransform> RestPose; // component space bind pose
		int32 Pelvis = INDEX_NONE;
		int32 Spine1 = INDEX_NONE;
		int32 Spine2 = INDEX_NONE;
		int32 Spine3 = INDEX_NONE;
		int32 Neck = INDEX_NONE;
		int32 Head = INDEX_NONE;
		int32 Thigh[2] = {INDEX_NONE, INDEX_NONE};
		int32 Calf[2] = {INDEX_NONE, INDEX_NONE};
		int32 Foot[2] = {INDEX_NONE, INDEX_NONE};
		int32 Ball[2] = {INDEX_NONE, INDEX_NONE};
		int32 UpperArm[2] = {INDEX_NONE, INDEX_NONE};
		int32 LowerArm[2] = {INDEX_NONE, INDEX_NONE};
		int32 Hand[2] = {INDEX_NONE, INDEX_NONE};
		double HipHeight = 92.0;
		double UpperLegSq = 0.0;
		double LowerLegSq = 0.0;
		double LegReach = 0.0;
		double UpperArmLen = 0.0;
	};

	struct FWalkerSlot
	{
		UPROPERTY(Transient) TObjectPtr<UPoseableMeshComponent> Comp;
		int32 RigIdx = INDEX_NONE;
		int32 AgentId = INDEX_NONE;
		bool bVisible = false;
		bool bShadow = false;
	};

	struct FCyclistSlot
	{
		FRideCyclistVisual Visual;
		int32 AgentId = INDEX_NONE;
		int32 StyleSeed = MIN_int32;
		bool bVisible = false;
		bool bShadow = false;
	};

	// Preloaded walker rigs (rider/build_walkers.py), indexed to match LakefrontLife OutfitIdx 0..3.
	TArray<FWalkerRig> WalkerRigs;
	TArray<FWalkerSlot> WalkerPool;
	TArray<FCyclistSlot> CyclistPool;
	Veloverse::Lakefront::FSimulation LakefrontSim;
	bool bLakefrontEnabled = true;
	bool bWaterSideResolved = false;
	bool bLogLife = false;
	int32 QualityTier = -1;
	uint64 FrameCounter = 0;
	size_t SurfaceProbeCursor = 0;
	double SurfaceProbeAccum = 0.0;
	double LogAccum = 0.0;
	double QualityCheckAccum = 0.0;

	void InitLakefront(UWorld* World, ARidePawn* Owner);
	void BuildPools(ARidePawn* Owner, const Veloverse::Lakefront::FQualityConfig& Cfg);
	void ClearLakefront();
	void ResolveWaterSide(UWorld* World, ARidePawn* Owner);
	void ProbePromenadeHeights(UWorld* World, ARidePawn* Owner, const FVector& RiderLoc);
	void UpdateQuality(ARidePawn* Owner);
	void TickLakefront(UWorld* World, ARidePawn* Owner, float Dt, const FVector& RiderLoc);
	int32 DetectQualityTier(const ARidePawn* Owner) const;

	void BindWorld(UWorld* World);
	void UnbindWorld();
	bool DiscoverComponent(UInstancedStaticMeshComponent* Comp, ULevel* Level);
	void OnLevelAdded(ULevel* Level, UWorld* World);
	void OnLevelRemoved(ULevel* Level, UWorld* World);
	int32 ActiveBoatCount() const;
	int32 ActiveGroupCount() const;
	void LogBoatCount(const TCHAR* When) const;

	struct FBoatGroup
	{
		TWeakObjectPtr<UInstancedStaticMeshComponent> Comp;
		TWeakObjectPtr<ULevel> Level;
		TArray<FTransform> BaseTransforms;
		TArray<float> Phases;
		TArray<float> Periods;
		bool bActive = true;
	};
	TArray<FBoatGroup> BoatGroups;
	TWeakObjectPtr<UWorld> BoundWorld;
	TWeakObjectPtr<ARidePawn> OwnerPawn;
	TSet<uint64> ScannedPropSources;
	FDelegateHandle LevelAddedHandle;
	FDelegateHandle LevelRemovedHandle;

	struct FBird
	{
		UPROPERTY() TObjectPtr<UProceduralMeshComponent> Mesh;
		FVector Center = FVector::ZeroVector;
		float Radius = 9000.f;      // cm
		float Altitude = 4000.f;    // cm above Center.Z
		float Angle = 0.f;          // rad
		float AngularSpeed = 0.14f; // rad/s
		float FlapPhase = 0.f;
		float GlideCycle = 0.f;
		float Wingspan = 135.f;     // cm
		bool bDark = false;
	};
	TArray<FBird> Birds;

	TWeakObjectPtr<AWindDirectionalSource> WindSource;
	float BaseWindSpeed = 1.f;
	float BaseWindStrength = 1.f;
	double Clock = 0.0;

	void BuildBirdMesh(UProceduralMeshComponent* Comp, float Wingspan, float WingLift, bool bDark);
};
