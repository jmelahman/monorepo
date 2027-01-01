// G7 ambient world life: gently bobbing harbour boats, soaring coastal gulls & woodland birds
// with animated wingbeats, organic wind-gust modulation on WindDirectionalSource, and pooled
// lakefront walkers, standing spectators and the other cyclists on the ridden road.
#pragma once

#include "CoreMinimal.h"
#include "GullFlight.h"
#include "HarbourTraffic.h"
#include "LakefrontLife.h"
#include "RoadRiders.h"
#include "UObject/StrongObjectPtr.h"
#include "UObject/Object.h"
#include "WorldLifeAudio.h"
#include "RideWorldLife.generated.h"

class ARidePawn;
class UAnimSequence;
class UMaterialInstanceDynamic;
class URideCattle;
class URideTrack;
class UPoseableMeshComponent;
class UStaticMeshComponent;
class USkeletalMesh;
class USkeletalMeshComponent;
class USceneComponent;
class UStaticMesh;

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
	static constexpr float PedalLoopSec = 2.f; // s per crank revolution (rider/README.md Pedal clip)

	TObjectPtr<UStaticMeshComponent> Bike;
	TArray<TObjectPtr<UStaticMeshComponent>> Parts;
	TObjectPtr<USkeletalMeshComponent> Rider;
	TArray<TObjectPtr<UMaterialInstanceDynamic>> KitMids; // cached for cheap pooled re-colouring
	float LiftCm = 0.f;      // how far the tyres are lifted onto the rendered road, eased
	float CrankSeen = 0.f;   // -RidePacerLog: the drawn crank's last angle, radians
	double CrankTurned = 0.0; // and all it has turned since the last line

	void Roll(double DistanceCm, float PedalPhase, float Effort);
	void SetActive(bool bVisible, bool bCastShadow);
	void Destroy();
};

class AWindDirectionalSource;
class UInstancedStaticMeshComponent;
class ULevel;
class UProceduralMeshComponent;
class UWorld;

// What the other cyclists on the road need to know of the ride.
struct FRideRoadView
{
	const URideTrack* Track = nullptr;
	double DistanceCm = 0.0;
	float PlayerLaneCm = 0.f;
	float SpeedMps = 0.f;
	bool bShow = false; // riding, off the start screen
	bool bRace = false;
	std::vector<Veloverse::RoadRiders::FOther> Others; // pacers and the ghost
	TFunction<bool(const FVector&)> IsPath;            // a dirt path under that point
};

UCLASS()
class VELOVERSE_API URideWorldLife : public UObject
{
	GENERATED_BODY()

public:
	void Init(UWorld* World, ARidePawn* Owner, const FVector& InitialFocus);
	void Tick(float Dt, const FVector& RiderLoc, bool bCoastal,
	          const TArray<FVector>& OtherRiders, const FRideRoadView& Road, bool bGullZone,
	          Veloverse::WorldLifeAudio::FSnapshot& LifeAudio);
	void Shutdown();
	static void AddReferencedObjects(UObject* InThis, FReferenceCollector& Collector);

private:
	UPROPERTY(Transient) TObjectPtr<URideCattle> Cattle;

	// Plain C++ structs below are NOT USTRUCT()s; all UObject pointers inside them are rooted via
	// URideWorldLife::AddReferencedObjects rather than ignored inner UPROPERTY annotations.
	struct FWalkerRig
	{
		TObjectPtr<USkeletalMesh> Mesh;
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
		TObjectPtr<UPoseableMeshComponent> Comp;
		int32 RigIdx = INDEX_NONE;
		int32 AgentId = INDEX_NONE;
		bool bVisible = false;
		bool bShadow = false;
	};

	struct FCyclistSlot
	{
		FRideCyclistVisual Visual;
		int32 AgentId = INDEX_NONE;
		bool bVisible = false;
		bool bShadow = false;
	};

	struct FCarWheelSpec
	{
		TObjectPtr<UStaticMesh> Mesh;
		FVector HubLocalCm = FVector::ZeroVector;
		double UnscaledRadiusM = 0.35;
		double MeshYawDeg = 0.0;
	};

	struct FCarArchetype
	{
		FName Name;
		double Scale = 1.0;
		bool bTintBody = false;
		bool bLoaded = false;
		TArray<TObjectPtr<UStaticMesh>> BodyMeshes;
		TArray<FCarWheelSpec> Wheels;
	};

	struct FCarWheelRig
	{
		TObjectPtr<USceneComponent> Pivot;
		TObjectPtr<UStaticMeshComponent> Mesh;
		double ScaledRadiusM = 0.35;
	};

	struct FCarSlot
	{
		TObjectPtr<USceneComponent> Root;
		TArray<TObjectPtr<UStaticMeshComponent>> AllMeshes;
		TArray<TObjectPtr<UMaterialInstanceDynamic>> BodyMids;
		TArray<TObjectPtr<UMaterialInstanceDynamic>> TrimMids;
		TArray<FCarWheelRig> Wheels;
		int32 ArchetypeIdx = 0;
		int32 CarId = INDEX_NONE;
		int32 StyleSeed = MIN_int32;
		bool bVisible = false;
		bool bShadow = false;
	};

	// Preloaded walker rigs (rider/build_walkers.py), indexed to match LakefrontLife OutfitIdx 0..3.
	TArray<FWalkerRig> WalkerRigs;
	TArray<FWalkerSlot> WalkerPool;
	TArray<FCyclistSlot> CyclistPool;
	Veloverse::RoadRiders::FSimulation RoadSim;
	TStrongObjectPtr<const URideTrack> RoadTrack;               // the one the riders' metres are along
	TMap<int32, TStrongObjectPtr<const URideTrack>> DetachedTracks; // riders left on a turned-off road
	FVector RoadRiderLoc = FVector::ZeroVector;
	bool bRoadRidersEnabled = true;
	float RoadStageS = -1.f;
	double RoadShownS = 0.0;
	double RoadLogAccum = 0.0;
	double RoadTickMs = 0.0;
	TArray<FCarArchetype> CarArchetypes;
	TArray<FCarSlot> CarPool;
	UPROPERTY(Transient) TArray<TObjectPtr<UStaticMesh>> LoadedCarMeshes;
	UPROPERTY(Transient) TObjectPtr<UMaterialInstanceDynamic> CarHeadMid;
	UPROPERTY(Transient) TObjectPtr<UMaterialInstanceDynamic> CarTailMid;
	float LastCarHeadStrength = -1.f;
	float LastCarTailStrength = -1.f;
	int32 ForcedCarType = INDEX_NONE;
	Veloverse::Lakefront::FSimulation LakefrontSim;
	Veloverse::Traffic::FSimulation TrafficSim;
	bool bLakefrontEnabled = true;
	bool bTrafficEnabled = true;
	bool bWaterSideResolved = false;
	bool bInnerPromenade = false;
	bool bLogLife = false;
	int32 QualityTier = -1;
	uint64 FrameCounter = 0;
	size_t SurfaceProbeCursor = 0;
	size_t TrafficProbeCursor = 0;
	double SurfaceProbeAccum = 0.0;
	double TrafficProbeAccum = 0.0;
	double LogAccum = 0.0;
	double QualityCheckAccum = 0.0;
	double LastTrafficMs = 0.0;
	int32 LastVisibleCars = 0;

	void InitLakefront(UWorld* World, ARidePawn* Owner);
	void InitTraffic(ARidePawn* Owner);
	void BuildPools(ARidePawn* Owner, const Veloverse::Lakefront::FQualityConfig& Cfg);
	void BuildCarPool(ARidePawn* Owner, const Veloverse::Traffic::FQualityConfig& Cfg);
	void ConfigureCarSlot(ARidePawn* Owner, FCarSlot& Slot, int32 ArchIdx);
	void ClearLakefront();
	void ClearTraffic();
	void ResolveWaterSide(UWorld* World, ARidePawn* Owner);
	void ProbePromenadeHeights(UWorld* World, ARidePawn* Owner, const FVector& RiderLoc);
	void ProbeTrafficHeights(UWorld* World, ARidePawn* Owner, const FVector& RiderLoc);
	void UpdateQuality(ARidePawn* Owner);
	void TickLakefront(UWorld* World, ARidePawn* Owner, float Dt, const FVector& RiderLoc);
	void TickRoadRiders(float Dt, const FVector& RiderLoc, const FRideRoadView& Road,
	                    TArray<FVector>& OutRiders);
	void ClearRoadRiders();
	void TickTraffic(UWorld* World, ARidePawn* Owner, float Dt, const FVector& RiderLoc,
	                 const TArray<FVector>& OtherRiders, Veloverse::WorldLifeAudio::FSnapshot& LifeAudio);
	int32 DetectQualityTier(const ARidePawn* Owner) const;

	void BindWorld(UWorld* World);
	void UnbindWorld();
	bool DiscoverComponent(UInstancedStaticMeshComponent* Comp, ULevel* Level, bool& bOutTrafficChanged);
	void OnLevelAdded(ULevel* Level, UWorld* World);
	void OnLevelRemoved(ULevel* Level, UWorld* World);
	int32 ActiveBoatCount() const;
	int32 ActiveGroupCount() const;
	void LogBoatCount(const TCHAR* When) const;

	uint32 NextBoatGeneration = 0;
	struct FBoatGroup
	{
		uint32 AudioGeneration = 0;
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
	TSet<uint64> ScannedTrafficSources;
	FDelegateHandle LevelAddedHandle;
	FDelegateHandle LevelRemovedHandle;

	struct FBird
	{
		TObjectPtr<UProceduralMeshComponent> Mesh;
		TObjectPtr<UPoseableMeshComponent> GullComp;
		FVector Center = FVector::ZeroVector;
		float Radius = 9000.f;      // cm
		float Altitude = 4000.f;    // cm above Center.Z
		float Angle = 0.f;          // rad
		float AngularSpeed = 0.14f; // rad/s
		float FlapPhase = 0.f;
		float GlideCycle = 0.f;
		float Wingspan = 135.f;     // cm
		bool bDark = false;
		bool bLow = false;
		uint32 AudioGeneration = 0;
		bool bPlacedInZone = false;
		bool bVisible = false;
		int32 ForcedLod = 0;        // 1 = LOD0, 2 = LOD1
		int32 RecentreCount = 0;
		double RecentreWait = 0.0;
		double PoseWait = 0.0;
		double WaterBaseZ = 0.0;      // cm, sea level beneath low orbit when placed
		double LowSafeFloorZ = 0.0;   // cm, target floor raised when lookahead spots an obstacle
		double SafeFloorLeadSec = 0.0;
		double CurrentZ = 0.0;        // cm, smoothed world Z so visible gulls never jump
		bool bHasCurrentZ = false;
		double LowCheckWait = 0.0;
		int32 LowLookaheadPhase = 0;

		struct FLowSearch
		{
			bool bActive = false;
			bool bInitial = false;
			int32 Gen = 0;
			int32 SideIdx = 0;
			int32 OffsetIdx = 0;
			int32 SampleIdx = 0; // 0 = center, 1..8 = inner ring, 9..16 = outer ring
			double PreferredSide = -1.0;
			double WaterSum = 0.0;
			int32 WaterCount = 0;
			Veloverse::Gull::FOrbit Candidate;
		} LowSearch;
	};
	struct FBakedGullClip
	{
		TArray<FTransform> Keys; // (Intervals + 1) * NumBones, baked at 24 Hz on Init
		int32 Intervals = 0;
		double PlayLength = 0.0;
	};
	TArray<FBird> Birds;
	UPROPERTY(Transient) TObjectPtr<USkeletalMesh> GullMesh;
	FBakedGullClip GullClips[3]; // Glide, Flap, Settle
	int32 GullNumBones = 0;
	bool bBirdsEnabled = true;
	bool bGullsInitialized = false;
	FVector LastCamLoc = FVector::ZeroVector;
	bool bHasLastCamLoc = false;
	FString GullProbe; // -RideGullProbe=FORE:SIDE:UP:YAW[:BANK[:LOD[:PHASE]]]
	double BirdMsAccum = 0.0;
	double BirdMsPeak = 0.0;
	double BirdMsRunPeak = 0.0;
	double BirdTracePeak = 0.0;
	int32 BirdMsFrames = 0;
	double BirdLogAccum = 0.0;
	int32 BirdZoneFrames = 0;
	int32 BirdFrames3x8 = 0;
	int32 BirdFrames1x25 = 0;

	TWeakObjectPtr<AWindDirectionalSource> WindSource;
	float BaseWindSpeed = 1.f;
	float BaseWindStrength = 1.f;
	double Clock = 0.0;

	void BuildBirdMesh(UProceduralMeshComponent* Comp, float Wingspan, float WingLift, bool bDark);
	void PoseGull(FBird& B, const Veloverse::Gull::FAnimSample& Sample);
	void UpdateGullTransform(FBird& B, const FVector& BodyCenter, float YawDeg, float BankDeg);
	bool IsOpenWaterPoint(const UWorld* World, double XCm, double YCm, double TopZCm, double MinClearZCm,
	                      double& OutWaterZCm) const;
	void ApplyGullOrbit(FBird& B, int32 Index, const Veloverse::Gull::FOrbit& O, double WaterZCm,
	                    double RiderZCm);
	void BeginPlaceGullOrbit(const UWorld* World, FBird& B, int32 Index, bool bInitial,
	                         const Veloverse::Gull::FPoint2& RiderM, const Veloverse::Gull::FPoint2& ForwardM,
	                         double RiderZCm, const Veloverse::Gull::FQuality& Q);
	bool StepLowGullSearch(const UWorld* World, FBird& B, int32 Index, const Veloverse::Gull::FPoint2& RiderM,
	                       const Veloverse::Gull::FPoint2& ForwardM, double RiderZCm,
	                       const Veloverse::Gull::FQuality& Q, int32& InOutTraceBudget);
};
