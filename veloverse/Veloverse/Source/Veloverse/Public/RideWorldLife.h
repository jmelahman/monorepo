// G7 ambient world life: gently bobbing harbour boats, soaring coastal gulls & woodland birds
// with animated wingbeats, and organic wind-gust modulation on WindDirectionalSource.
#pragma once

#include "CoreMinimal.h"
#include "UObject/Object.h"
#include "RideWorldLife.generated.h"

class ARidePawn;
class UPoseableMeshComponent;
class UStaticMeshComponent;
class USkeletalMesh;
class USkeletalMeshComponent;

// The same animated bike and rider for pacers and ambient traffic.
struct FRideCyclistVisual
{
	TObjectPtr<UStaticMeshComponent> Bike;
	TArray<TObjectPtr<UStaticMeshComponent>> Parts;
	TObjectPtr<USkeletalMeshComponent> Rider;
	float CrankSeen = 0.f;   // -RidePacerLog: the drawn crank's last angle, radians
	double CrankTurned = 0.0; // and all it has turned since the last line

	void Roll(double DistanceCm, float PedalPhase, float Effort);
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
	FRideCyclistVisual Passing;
	// The people on foot, in their own clothes (rider/build_walkers.py). Their meshes load with the
	// ride, so that meeting them on the way doesn't stall it.
	UPROPERTY(Transient) TArray<TObjectPtr<USkeletalMesh>> WalkerMeshes;
	UPROPERTY(Transient) TArray<TObjectPtr<UPoseableMeshComponent>> Walkers;
	TArray<TArray<FTransform>> RestPoses; // each walker's own bind pose, component space
	FTransform Bench;
	void InitPromenade(ARidePawn* Owner, const FTransform& Anchor);
	void TickPromenade(double Seconds);
	void ClearPromenade();
	void BindWorld(UWorld* World);
	void UnbindWorld();
	void DiscoverComponent(UInstancedStaticMeshComponent* Comp, ULevel* Level);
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
	TWeakObjectPtr<UInstancedStaticMeshComponent> PromenadeComp;
	TWeakObjectPtr<ULevel> PromenadeLevel;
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
