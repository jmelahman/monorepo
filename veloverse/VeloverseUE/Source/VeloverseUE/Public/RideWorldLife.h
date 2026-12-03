// G7 ambient world life: gently bobbing harbour boats, soaring coastal gulls & woodland birds
// with animated wingbeats, and organic wind-gust modulation on WindDirectionalSource.
#pragma once

#include "CoreMinimal.h"
#include "UObject/Object.h"
#include "RideWorldLife.generated.h"

class AActor;
class AWindDirectionalSource;
class UInstancedStaticMeshComponent;
class UProceduralMeshComponent;
class UWorld;

UCLASS()
class VELOVERSEUE_API URideWorldLife : public UObject
{
	GENERATED_BODY()

public:
	void Init(UWorld* World, AActor* Owner, const FVector& InitialFocus);
	void Tick(float Dt, const FVector& RiderLoc, bool bCoastal);
	void Shutdown();

private:
	struct FBoatGroup
	{
		TWeakObjectPtr<UInstancedStaticMeshComponent> Comp;
		TArray<FTransform> BaseTransforms;
		TArray<float> Phases;
		TArray<float> Periods;
	};
	TArray<FBoatGroup> BoatGroups;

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
