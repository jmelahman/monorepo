// Small groups of Highland cattle, some with a calf, on the upland pasture, spawned at run time round the rider from
// a small pool; where they may stand and what they do is CattlePlacement.h.
#pragma once

#include "CattlePlacement.h"
#include "CoreMinimal.h"
#include "UObject/Object.h"
#include "WorldLifeAudio.h"
#include "RideCattle.generated.h"

class ARidePawn;
class UAnimSequence;
class UPoseableMeshComponent;
class USkeletalMesh;
class UWorld;

// Something a cow mustn't stand in: a mesh's local box, grown by Margin (cm).
struct FRideCattleObstacle
{
	FTransform To;
	FBox Box;
	double Margin = 0.0;
	FName Mesh;
	bool bWater = false;
};

USTRUCT()
struct FRideCow
{
	GENERATED_BODY()

	UPROPERTY(Transient) TObjectPtr<UPoseableMeshComponent> Comp;
	Veloverse::Cattle::FBehaviour Mind;
	FVector Spot = FVector::ZeroVector; // where it was put, on the ground
	FVector At = FVector::ZeroVector;
	FRotator Facing = FRotator::ZeroRotator;
	// The ground a walk is heading for.
	FVector WalkFrom = FVector::ZeroVector;
	FVector WalkTo = FVector::ZeroVector;
	FRotator TiltFrom = FRotator::ZeroRotator;
	FRotator TiltTo = FRotator::ZeroRotator;
	bool bCanWalk = false;
	int32 Lod = -1;
	double PoseWait = 0.0;
	uint32 AudioMember = 0;
	bool bCalf = false;
	int32 Mother = INDEX_NONE; // a calf's, in the group's Cows
};

USTRUCT()
struct FRideCattleGroup
{
	GENERATED_BODY()

	int32 Site = INDEX_NONE;
	UPROPERTY(Transient) TArray<FRideCow> Cows;
	int32 Tries = 0;
	bool bPlaced = false;
	int32 CalvesDue = 0; // cows still to give their place to a calf
	int32 CalfTries = 0;
	bool bShown = false; // hidden until it can appear without popping in
	double LookAt = 0.0; // not before this time: waiting for the landscape's grass maps
	int32 Waits = 0;
	// Meshes still to be read for obstacles, a slice each frame.
	TArray<TWeakObjectPtr<class UStaticMeshComponent>> Meshes;
	int32 NextMesh = INDEX_NONE; // INDEX_NONE until the list is made
	int32 GatherFrames = 0;
	double GatherMs = 0.0;
	double GatherWorstMs = 0.0;
	std::vector<FRideCattleObstacle> Obstacles;
	// Why candidate spots were refused, for the log.
	int32 NotClear = 0;
	int32 NoGround = 0;
	int32 Occupied = 0;
	int32 Uneven = 0;
	int32 Hidden = 0;
	int32 Bare = 0;
	TArray<TWeakObjectPtr<class ULandscapeComponent>> Ground;
	FName BlockedBy;
	Veloverse::Cattle::FNearRoads Roads;
	Veloverse::Cattle::FRng Rng{1};
};

UCLASS()
class VELOVERSE_API URideCattle : public UObject
{
	GENERATED_BODY()

public:
	// Graph carries the road network; Tier is the scalability level, 0..3.
	void Init(UWorld* World, ARidePawn* Owner, const class URideTrack* Graph);
	void Tick(float Dt, const FVector& RiderLoc, int32 Tier);
	void Shutdown();
	void CollectAudio(Veloverse::WorldLifeAudio::FSnapshot& Out) const;

private:
	uint32 NextAudioMember = 0;
	UPROPERTY(Transient) TObjectPtr<ARidePawn> Pawn;
	UPROPERTY(Transient) TObjectPtr<USkeletalMesh> Mesh;
	UPROPERTY(Transient) TObjectPtr<UAnimSequence> Anims[4]; // Veloverse::Cattle::EClip
	UPROPERTY(Transient) TObjectPtr<USkeletalMesh> CalfMesh; // none: groups of cows only
	UPROPERTY(Transient) TObjectPtr<UAnimSequence> CalfAnims[4]; // no Chew
	UPROPERTY(Transient) TArray<FRideCattleGroup> Groups;
	std::vector<Veloverse::Cattle::FSite> Sites;
	std::vector<double> RetryAt; // per site: not before this time
	std::vector<std::vector<Veloverse::Cattle::FPoint>> Lines; // roads and junctions, metres
	std::vector<double> SiteHeight; // the road's, cm
	double Clock = 0.0;
	double ScanWait = 0.0;
	FString Probe; // -RideCowProbe=FORE:SIDE:YAW
	bool bProbed = false;

	void StartGroup(int32 Site);
	void PlaceNext(FRideCattleGroup& Group, int32 Want, const Veloverse::Cattle::FQuality& Quality,
	               const FVector& RiderLoc);
	void PlaceCalf(FRideCattleGroup& Group);
	bool GrassKnown(FRideCattleGroup& Group, const FVector& Centre) const;
	void Show(FRideCattleGroup& Group, const FVector& RiderLoc) const;
	void Drop(int32 Index);
	bool Ground(const FVector2D& At, double GuessZ, double& OutZ) const;
	bool Stand(const FVector& At, double Yaw, const Veloverse::Cattle::FKind& Kind, double& OutZ,
	           FRotator& OutTilt) const;
	bool CanWalk(const FRideCattleGroup& Group, const FRideCow& Cow, const FVector& To) const;
	bool Gather(FRideCattleGroup& Group, const FVector& Centre) const; // true once done
	bool Seen(const FVector& Road, const FVector& At, double Back) const;
	bool Blocked(const FRideCattleGroup& Group, const FVector& At, const Veloverse::Cattle::FKind& Kind,
	             FName* By = nullptr) const;
	FRideCow& AddCow(FRideCattleGroup& Group, const FVector& At, const FRotator& Facing,
	                 uint64 Seed, bool bLie, bool bCalf = false);
	void TickCow(FRideCattleGroup& Group, FRideCow& Cow, float Dt, double Distance,
	             const Veloverse::Cattle::FQuality& Quality);
	void Pose(const FRideCow& Cow);
};
