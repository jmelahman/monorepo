// 3D world-space rain, Frostholm snow, road splashes, and pack tyre spray.
// Replaces the scrolling camera-locked rain cylinder shell with 4,500 world-space drops and 180
// splashes in one UProceduralMeshComponent draw call, its whole mesh re-uploaded every frame.
#pragma once

#include "CoreMinimal.h"

class UMaterialInterface;
class UProceduralMeshComponent;

class FRideRainField
{
public:
	void Init(UProceduralMeshComponent* InMesh, UMaterialInterface* InMat);
	void Update(float Dt, const FVector& CameraPos, const FVector& CameraForward, const FVector& BikeVel,
	            const FVector& RoadPos, float RainAmount, float SnowAmount, float WetAmount,
	            const TArray<FVector>& SpraySources);

private:
	struct FDrop
	{
		FVector Pos = FVector::ZeroVector; // world cm
		float Speed = 1100.f;              // fall speed cm/s
		float Width = 1.6f;                // cm
		float Length = 26.f;               // cm
		float Alpha = 0.22f;
		float Phase = 0.f;
	};
	struct FSplash
	{
		FVector Pos = FVector::ZeroVector;
		FVector Vel = FVector::ZeroVector;
		float Age = 0.f;
		float Life = 0.35f;
		float Size = 6.f;
		float Alpha = 0.18f;
	};

	UProceduralMeshComponent* Mesh = nullptr;
	bool bInitialized = false;
	bool bSeeded = false;
	float Clock = 0.f;
	TArray<FDrop> Drops;
	TArray<FSplash> Splashes;
	TArray<FVector> Verts;
	TArray<int32> Tris;
	TArray<FVector> Normals;
	TArray<FVector2D> UVs;
	TArray<FLinearColor> Colors;
};
