#include "RideRain.h"
#include "Materials/MaterialInterface.h"
#include "ProceduralMeshComponent.h"

namespace
{
constexpr int32 NumDrops = 4500;
constexpr int32 NumSplashes = 180;
constexpr int32 TotalQuads = NumDrops + NumSplashes;
constexpr float BoxHalfXY = 1150.f; // 23 m x 23 m near-to-mid volume around rider
constexpr float BoxHalfZ = 650.f;   // 13 m tall
constexpr float NearCullCm = 175.f; // keep oversized near-lens streaks out of the frame

FORCEINLINE float WrapCoord(float Val, float Center, float Half)
{
	const float Span = 2.f * Half;
	float D = Val - (Center - Half);
	D = FMath::Fmod(D, Span);
	if (D < 0.f)
	{
		D += Span;
	}
	return (Center - Half) + D;
}
} // namespace

void FRideRainField::Init(UProceduralMeshComponent* InMesh, UMaterialInterface* InMat)
{
	Mesh = InMesh;
	if (!Mesh)
	{
		return;
	}
	Mesh->SetCastShadow(false);
	Mesh->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	Mesh->bUseAsyncCooking = false;
	if (InMat)
	{
		Mesh->SetMaterial(0, InMat);
	}
	Drops.SetNum(NumDrops);
	Splashes.SetNum(NumSplashes);
	Verts.SetNumZeroed(TotalQuads * 4);
	Normals.Init(FVector::UpVector, TotalQuads * 4);
	UVs.SetNum(TotalQuads * 4);
	Colors.SetNum(TotalQuads * 4);
	Tris.SetNum(TotalQuads * 6);
	for (int32 I = 0; I < TotalQuads; ++I)
	{
		const int32 V = I * 4;
		const int32 T = I * 6;
		UVs[V + 0] = FVector2D(0.f, 0.f);
		UVs[V + 1] = FVector2D(1.f, 0.f);
		UVs[V + 2] = FVector2D(1.f, 1.f);
		UVs[V + 3] = FVector2D(0.f, 1.f);
		Tris[T + 0] = V + 0;
		Tris[T + 1] = V + 1;
		Tris[T + 2] = V + 2;
		Tris[T + 3] = V + 0;
		Tris[T + 4] = V + 2;
		Tris[T + 5] = V + 3;
	}
	FRandomStream Rng(1337);
	for (FDrop& D : Drops)
	{
		D.Speed = Rng.FRandRange(1050.f, 1550.f);
		D.Width = Rng.FRandRange(0.36f, 0.62f);
		D.Length = Rng.FRandRange(48.f, 92.f);
		D.Alpha = Rng.FRandRange(0.20f, 0.40f);
		D.Phase = Rng.FRandRange(0.f, 6.28318f);
	}
	for (FSplash& S : Splashes)
	{
		S.Age = Rng.FRandRange(0.f, 0.4f);
		S.Life = Rng.FRandRange(0.18f, 0.42f);
		S.Size = Rng.FRandRange(4.f, 11.f);
		S.Alpha = Rng.FRandRange(0.08f, 0.22f);
	}
	// Seed initial bounds to cover the full 34x34x17 m local volume so UE5 never frustum-culls
	// the section (UpdateMeshSection_LinearColor reuses the initial LocalBox).
	Verts[0] = FVector(-BoxHalfXY, -BoxHalfXY, -BoxHalfZ);
	Verts[1] = FVector(BoxHalfXY, BoxHalfXY, BoxHalfZ);
	Mesh->CreateMeshSection_LinearColor(0, Verts, Tris, Normals, UVs, Colors, TArray<FProcMeshTangent>(), false);
	Mesh->BoundsScale = 2.f;
	Mesh->SetVisibility(false);
	bInitialized = true;
}

void FRideRainField::Update(float Dt, const FVector& CameraPos, const FVector& CameraForward, const FVector& BikeVel,
                            const FVector& RoadPos, float RainAmount, float SnowAmount, float WetAmount,
                            const TArray<FVector>& SpraySources)
{
	if (!bInitialized || !Mesh)
	{
		return;
	}
	const float Precip = FMath::Clamp(RainAmount, 0.f, 1.f);
	const float Snow = FMath::Clamp(SnowAmount, 0.f, 1.f);
	const float SpeedMs = BikeVel.Size() / 100.f;
	const bool bAnySpray = WetAmount > 0.1f && SpeedMs > 3.5f && SpraySources.Num() > 0;
	if (Precip < 0.01f && !bAnySpray)
	{
		if (Mesh->IsVisible())
		{
			Mesh->SetVisibility(false);
		}
		return;
	}
	if (!Mesh->IsVisible())
	{
		Mesh->SetVisibility(true);
	}
	const float SafeDt = FMath::Clamp(Dt, 0.f, 0.08f);
	Clock += SafeDt;

	// Center the 3D volume 9 m ahead of the camera and move the component there so local-space
	// vertices stay high-precision and never get frustum-culled far from the world origin.
	const FVector Fwd2D = FVector(CameraForward.X, CameraForward.Y, 0.f).GetSafeNormal();
	const FVector BoxCenter = CameraPos + Fwd2D * 900.f + FVector(0.f, 0.f, 150.f);
	Mesh->SetWorldLocationAndRotation(BoxCenter, FRotator::ZeroRotator);
	if (!bSeeded)
	{
		FRandomStream Rng(4242);
		for (FDrop& D : Drops)
		{
			D.Pos = BoxCenter + FVector(Rng.FRandRange(-BoxHalfXY, BoxHalfXY), Rng.FRandRange(-BoxHalfXY, BoxHalfXY),
			                            Rng.FRandRange(-BoxHalfZ, BoxHalfZ));
		}
		bSeeded = true;
	}

	// Organic wind gusts and squall waves so rain breathes rather than repeating uniformly.
	const float Squall = 0.68f + 0.22f * FMath::Sin(Clock * 0.43f) + 0.12f * FMath::Sin(Clock * 0.19f + 1.4f);
	const float ActiveRatio = FMath::Clamp(Precip * Squall, 0.f, 1.f);
	const int32 ActiveDrops = FMath::RoundToInt32(NumDrops * ActiveRatio);

	const float GustX = 260.f * FMath::Sin(Clock * 0.31f) + 120.f * FMath::Cos(Clock * 0.77f);
	const float GustY = 200.f * FMath::Cos(Clock * 0.27f) + 95.f * FMath::Sin(Clock * 0.63f);
	const FVector WindVel(GustX, GustY, 0.f);
	const FLinearColor RainCol(0.84f, 0.85f, 0.87f, 1.f);
	const FLinearColor SnowCol(0.92f, 0.95f, 1.00f, 1.f);
	const FLinearColor Tint = FMath::Lerp(RainCol, SnowCol, Snow);

	// Update 3D drops in world space.
	for (int32 I = 0; I < NumDrops; ++I)
	{
		const int32 V = I * 4;
		if (I >= ActiveDrops)
		{
			Verts[V + 0] = Verts[V + 1] = Verts[V + 2] = Verts[V + 3] = FVector::ZeroVector;
			Colors[V + 0] = Colors[V + 1] = Colors[V + 2] = Colors[V + 3] = FLinearColor(0, 0, 0, 0);
			continue;
		}
		FDrop& D = Drops[I];
		const float Fall = FMath::Lerp(D.Speed, D.Speed * 0.14f, Snow);
		const float Swirl = Snow * 95.f;
		const FVector DropVel(
		    WindVel.X + Swirl * FMath::Sin(Clock * 1.6f + D.Phase),
		    WindVel.Y + Swirl * FMath::Cos(Clock * 1.3f + D.Phase * 1.3f),
		    -Fall);
		D.Pos += DropVel * SafeDt;
		D.Pos.X = WrapCoord(D.Pos.X, BoxCenter.X, BoxHalfXY);
		D.Pos.Y = WrapCoord(D.Pos.Y, BoxCenter.Y, BoxHalfXY);
		D.Pos.Z = WrapCoord(D.Pos.Z, BoxCenter.Z, BoxHalfZ);

		const FVector ToCam = CameraPos - D.Pos;
		const float Dist = ToCam.Size();
		if (Dist < NearCullCm || Dist > 2800.f || D.Pos.Z < RoadPos.Z - 40.f)
		{
			Verts[V + 0] = Verts[V + 1] = Verts[V + 2] = Verts[V + 3] = FVector::ZeroVector;
			Colors[V + 0] = Colors[V + 1] = Colors[V + 2] = Colors[V + 3] = FLinearColor(0, 0, 0, 0);
			continue;
		}
		const float NearFade = FMath::Clamp((Dist - NearCullCm) / 120.f, 0.f, 1.f);
		const float FarFade = FMath::Clamp((2800.f - Dist) / 900.f, 0.f, 1.f);
		const float NearBoost = 1.f + 0.45f * FMath::Clamp((700.f - Dist) / 450.f, 0.f, 1.f);
		const float A = D.Alpha * NearFade * FarFade * FMath::Lerp(0.95f * NearBoost, 1.35f, Snow);

		// Orient streak along apparent velocity (DropVel - BikeVel) perpendicular to view ray.
		const FVector RelVel = DropVel - BikeVel * 0.85f;
		const FVector StreakDir = RelVel.GetSafeNormal();
		const FVector ViewDir = ToCam / Dist;
		FVector Side = FVector::CrossProduct(ViewDir, StreakDir).GetSafeNormal();
		if (Side.IsNearlyZero())
		{
			Side = FVector::RightVector;
		}
		// Keep distant rain streaks crisp fine lines (~1.2 px) without vanishing into sub-pixel aliasing,
		// and preserve fluffy snow flake size.
		const float MinScreenW = Dist * 0.00095f;
		const float RainW = FMath::Max(D.Width, MinScreenW);
		const float HalfW = FMath::Lerp(RainW * 0.5f, D.Width * 4.6f, Snow);
		const float HalfL = FMath::Lerp(D.Length * 0.5f * NearBoost, D.Width * 4.6f, Snow);
		const FVector Up = StreakDir * HalfL;
		const FVector Rt = Side * HalfW;

		const FVector LocalPos = D.Pos - BoxCenter;
		Verts[V + 0] = LocalPos - Up - Rt;
		Verts[V + 1] = LocalPos - Up + Rt;
		Verts[V + 2] = LocalPos + Up + Rt;
		Verts[V + 3] = LocalPos + Up - Rt;
		// Premultiply alpha into RGB for additive M_RainDrop.
		const FLinearColor C(Tint.R * A, Tint.G * A, Tint.B * A, 1.f);
		Colors[V + 0] = Colors[V + 1] = Colors[V + 2] = Colors[V + 3] = C;
	}

	// Update road splashes & rear-wheel tyre spray.
	FRandomStream SprayRng(static_cast<int32>(Clock * 1000.f) ^ 0x5A17);
	const int32 SprayCount = bAnySpray ? FMath::Min(120, NumSplashes / 2) : 0;
	const int32 RoadSplashCount = (Precip > 0.1f && Snow < 0.5f) ? (NumSplashes - SprayCount) : 0;
	const FVector CamRight = FVector::CrossProduct(FVector::UpVector, Fwd2D).GetSafeNormal();
	for (int32 I = 0; I < NumSplashes; ++I)
	{
		const int32 V = (NumDrops + I) * 4;
		FSplash& S = Splashes[I];
		const bool bIsSpray = I < SprayCount;
		const bool bIsRoadSplash = !bIsSpray && (I - SprayCount) < RoadSplashCount;
		if (!bIsSpray && !bIsRoadSplash)
		{
			Verts[V + 0] = Verts[V + 1] = Verts[V + 2] = Verts[V + 3] = FVector::ZeroVector;
			Colors[V + 0] = Colors[V + 1] = Colors[V + 2] = Colors[V + 3] = FLinearColor(0, 0, 0, 0);
			continue;
		}
		S.Age += SafeDt;
		if (S.Age >= S.Life)
		{
			S.Age = 0.f;
			if (bIsSpray)
			{
				const FVector& Src = SpraySources[I % SpraySources.Num()];
				S.Pos = Src + FVector(SprayRng.FRandRange(-6.f, 6.f), SprayRng.FRandRange(-6.f, 6.f),
				                      SprayRng.FRandRange(2.f, 12.f));
				S.Vel = -Fwd2D * (SpeedMs * 28.f) + CamRight * SprayRng.FRandRange(-25.f, 25.f) +
				        FVector(0.f, 0.f, SprayRng.FRandRange(20.f, 65.f));
				S.Life = SprayRng.FRandRange(0.18f, 0.35f);
				S.Size = SprayRng.FRandRange(7.f, 14.f);
				S.Alpha = FMath::Clamp((SpeedMs - 3.f) / 10.f, 0.f, 1.f) * WetAmount * 0.07f;
			}
			else
			{
				const float Ahead = SprayRng.FRandRange(350.f, 1800.f);
				const float Lat = SprayRng.FRandRange(-145.f, 145.f);
				S.Pos = RoadPos + Fwd2D * Ahead + CamRight * Lat + FVector(0.f, 0.f, 2.f);
				S.Vel = FVector(0.f, 0.f, SprayRng.FRandRange(12.f, 32.f));
				S.Life = SprayRng.FRandRange(0.08f, 0.16f);
				S.Size = SprayRng.FRandRange(1.8f, 3.0f);
				S.Alpha = Precip * (1.f - Snow) * 0.07f;
			}
		}
		S.Pos += S.Vel * SafeDt;
		S.Vel.Z -= 240.f * SafeDt;
		const float LifeT = FMath::Clamp(S.Age / FMath::Max(S.Life, 0.01f), 0.f, 1.f);
		const float Fade = FMath::Sin(LifeT * PI);
		const float Half = S.Size * (0.6f + 0.7f * LifeT) * 0.5f;
		const FVector ToCam = (CameraPos - S.Pos).GetSafeNormal();
		const FVector Rt = FVector::CrossProduct(FVector::UpVector, ToCam).GetSafeNormal() * Half;
		const FVector Up = FVector::CrossProduct(ToCam, Rt.GetSafeNormal()).GetSafeNormal() * Half;

		const FVector LocalS = S.Pos - BoxCenter;
		Verts[V + 0] = LocalS - Up - Rt;
		Verts[V + 1] = LocalS - Up + Rt;
		Verts[V + 2] = LocalS + Up + Rt;
		Verts[V + 3] = LocalS + Up - Rt;
		const float SA = S.Alpha * Fade;
		const FLinearColor C(0.76f * SA, 0.82f * SA, 0.90f * SA, 1.f);
		Colors[V + 0] = Colors[V + 1] = Colors[V + 2] = Colors[V + 3] = C;
	}

	Mesh->UpdateMeshSection_LinearColor(0, Verts, Normals, UVs, Colors, TArray<FProcMeshTangent>());
}
