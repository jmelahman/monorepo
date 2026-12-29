#include "RideRain.h"
#include "RideVR.h"
#include "Materials/MaterialInterface.h"
#include "HAL/IConsoleManager.h"
#include "ProceduralMeshComponent.h"

namespace
{
constexpr int32 NumDrops = 4500;
constexpr int32 NumSplashes = 90;
constexpr int32 TotalQuads = NumDrops + NumSplashes;
constexpr float BoxHalfXY = 1150.f; // 23 m x 23 m near-to-mid volume around rider
constexpr float BoxHalfZ = 650.f;   // 13 m tall
constexpr int32 SprayQuads = Veloverse::Spray::MaxDrops + Veloverse::Spray::MaxMist;

TAutoConsoleVariable<int32> CVarSpray(TEXT("ride.Spray"), 1, TEXT("Tyre spray on wet roads: 0 off, 1 on"));

// Two triangles and the corner UVs for each of Quads quads.
void QuadGrid(int32 Quads, TArray<int32>& OutTris, TArray<FVector2D>& OutUVs)
{
	OutUVs.SetNum(Quads * 4);
	OutTris.SetNum(Quads * 6);
	for (int32 I = 0; I < Quads; ++I)
	{
		const int32 V = I * 4;
		const int32 T = I * 6;
		OutUVs[V + 0] = FVector2D(0.f, 0.f);
		OutUVs[V + 1] = FVector2D(1.f, 0.f);
		OutUVs[V + 2] = FVector2D(1.f, 1.f);
		OutUVs[V + 3] = FVector2D(0.f, 1.f);
		OutTris[T + 0] = V + 0;
		OutTris[T + 1] = V + 1;
		OutTris[T + 2] = V + 2;
		OutTris[T + 3] = V + 0;
		OutTris[T + 4] = V + 2;
		OutTris[T + 5] = V + 3;
	}
}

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
	Colors.SetNum(TotalQuads * 4);
	QuadGrid(TotalQuads, Tris, UVs);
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
	TArray<int32> SprayTris;
	SprayVerts.SetNumZeroed(SprayQuads * 4);
	SprayNormals.Init(FVector::UpVector, SprayQuads * 4);
	SprayColors.Init(FLinearColor(0, 0, 0, 0), SprayQuads * 4);
	QuadGrid(SprayQuads, SprayTris, SprayUVs);
	SprayVerts[0] = Verts[0]; // the same volume
	SprayVerts[1] = Verts[1];
	Mesh->CreateMeshSection_LinearColor(1, SprayVerts, SprayTris, SprayNormals, SprayUVs, SprayColors,
	                                    TArray<FProcMeshTangent>(), false);
	if (InMat)
	{
		Mesh->SetMaterial(1, InMat);
	}
	Mesh->SetMeshSectionVisible(1, false);
	Mesh->BoundsScale = 2.f;
	Mesh->SetVisibility(false);
	bInitialized = true;
}

void FRideRainField::Update(float Dt, const FVector& CameraPos, const FVector& CameraForward, const FVector& BikeVel,
                            const FVector& RoadPos, float RainAmount, float SnowAmount, float WetAmount,
                            const std::vector<Veloverse::Spray::FWheel>& Tyres, float SprayDt, const FVector& ToSun,
                            bool bVRComfort)
{
	if (!bInitialized || !Mesh)
	{
		return;
	}
	const Veloverse::VR::FRainComfort Comfort = Veloverse::VR::RainComfort(bVRComfort);
	const float Precip = FMath::Clamp(RainAmount, 0.f, 1.f);
	const float Snow = FMath::Clamp(SnowAmount, 0.f, 1.f);
	// PlaceRain supplies only rolling, unsheltered tyres. Clear before the dry-weather
	// early return so the next wet frame cannot bring an old wake back.
	const bool bSpray = CVarSpray.GetValueOnGameThread() != 0 && WetAmount > 0.01f && !Tyres.empty();
	if (!bSpray && (bSprayShown || Spray.Any()))
	{
		Spray.Clear();
		Mesh->SetMeshSectionVisible(1, false);
		bSprayShown = false;
	}
	if (Precip < 0.01f && !bSpray)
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
	if (bVRComfort && !bLoggedVRComfort && Precip >= 0.01f)
	{
		UE_LOG(LogTemp, Display,
		       TEXT("RideVR: rain comfort active (near=%.0f+%.0f cm, boost=%.2f, keep=%d/%d, alpha=%.2f, maxHalf=%.0f cm, sprayDrop=%.0f+%.0f/%.2f, sprayMist=%.0f+%.0f/%.2f)"),
		       Comfort.NearCullCm, Comfort.NearFadeSpanCm, 1.f + Comfort.NearBoostScale,
		       Comfort.DropStrideNum, Comfort.DropStrideDen, Comfort.AlphaScale, Comfort.MaxStreakHalfCm,
		       Comfort.SprayDropNearCullCm, Comfort.SprayDropNearFadeSpanCm, Comfort.SprayDropAlphaScale,
		       Comfort.SprayMistNearCullCm, Comfort.SprayMistNearFadeSpanCm, Comfort.SprayMistAlphaScale);
		bLoggedVRComfort = true;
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
		if (I >= ActiveDrops || !Veloverse::VR::KeepRainDrop(I, Comfort))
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
		if (Dist < Comfort.NearCullCm || Dist > 2800.f || D.Pos.Z < RoadPos.Z - 40.f)
		{
			Verts[V + 0] = Verts[V + 1] = Verts[V + 2] = Verts[V + 3] = FVector::ZeroVector;
			Colors[V + 0] = Colors[V + 1] = Colors[V + 2] = Colors[V + 3] = FLinearColor(0, 0, 0, 0);
			continue;
		}
		const float NearFade = FMath::Clamp((Dist - Comfort.NearCullCm) / Comfort.NearFadeSpanCm, 0.f, 1.f);
		const float FarFade = FMath::Clamp((2800.f - Dist) / 900.f, 0.f, 1.f);
		const float NearBoost = 1.f + Comfort.NearBoostScale * FMath::Clamp((700.f - Dist) / 450.f, 0.f, 1.f);
		const float A = D.Alpha * Comfort.AlphaScale * NearFade * FarFade * FMath::Lerp(0.95f * NearBoost, 1.35f, Snow);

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
		float HalfL = FMath::Lerp(D.Length * 0.5f * NearBoost, D.Width * 4.6f, Snow);
		if (Comfort.MaxStreakHalfCm > 0.f)
		{
			HalfL = FMath::Min(HalfL, Comfort.MaxStreakHalfCm);
		}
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

	// Update road splashes.
	FRandomStream SprayRng(static_cast<int32>(Clock * 1000.f) ^ 0x5A17);
	const int32 RoadSplashCount = (Precip > 0.1f && Snow < 0.5f) ? NumSplashes : 0;
	const FVector CamRight = FVector::CrossProduct(FVector::UpVector, Fwd2D).GetSafeNormal();
	for (int32 I = 0; I < NumSplashes; ++I)
	{
		const int32 V = (NumDrops + I) * 4;
		FSplash& S = Splashes[I];
		if (I >= RoadSplashCount)
		{
			Verts[V + 0] = Verts[V + 1] = Verts[V + 2] = Verts[V + 3] = FVector::ZeroVector;
			Colors[V + 0] = Colors[V + 1] = Colors[V + 2] = Colors[V + 3] = FLinearColor(0, 0, 0, 0);
			continue;
		}
		S.Age += SafeDt;
		if (S.Age >= S.Life)
		{
			S.Age = 0.f;
			const float Ahead = SprayRng.FRandRange(350.f, 1800.f);
			const float Lat = SprayRng.FRandRange(-145.f, 145.f);
			S.Pos = RoadPos + Fwd2D * Ahead + CamRight * Lat + FVector(0.f, 0.f, 2.f);
			S.Vel = FVector(0.f, 0.f, SprayRng.FRandRange(12.f, 32.f));
			S.Life = SprayRng.FRandRange(0.08f, 0.16f);
			S.Size = SprayRng.FRandRange(1.8f, 3.0f);
			S.Alpha = Precip * (1.f - Snow) * 0.07f;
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

	if (bSpray)
	{
		UpdateSpray(SprayDt, SafeDt, CameraPos, BikeVel, WindVel * 0.25f, WetAmount, Tyres, ToSun, BoxCenter, bVRComfort);
	}
}

void FRideRainField::UpdateSpray(float Dt, float ViewDt, const FVector& CameraPos, const FVector& BikeVel,
                                 const FVector& Wind, float Wet, const std::vector<Veloverse::Spray::FWheel>& Tyres,
                                 const FVector& ToSun, const FVector& Origin, bool bVRComfort)
{
	using namespace Veloverse::Spray;
	const Veloverse::VR::FRainComfort Comfort = Veloverse::VR::RainComfort(bVRComfort);
	const auto Of = [](const FVec& V) { return FVector(V.X, V.Y, V.Z); };
	// A new route or a restart: leave nothing hanging where the bike was. The particles' floats keep
	// under a millimetre at the island's far side (10 km out).
	if (!Tyres.empty())
	{
		const FVector Tyre = Of(Tyres[0].Contact);
		if (FVector::DistSquared(Tyre, LastTyre) > FMath::Square(1000.f))
		{
			Spray.Clear();
		}
		LastTyre = Tyre;
	}
	// The blur a drop leaves is its speed past the camera, which mostly rides with the bike; a cut
	// is not a speed.
	FVector CameraVel = ViewDt > 0.f ? (CameraPos - LastCamera) / ViewDt : BikeVel;
	if (CameraVel.SizeSquared() > FMath::Square(4000.f))
	{
		CameraVel = BikeVel;
	}
	LastCamera = CameraPos;
	Spray.Step(FMath::Min(Dt, 0.1f), Tyres, Wet, {static_cast<float>(Wind.X), static_cast<float>(Wind.Y), 0.f});

	const FLinearColor Clear(0, 0, 0, 0);
	const FLinearColor Water(0.80f, 0.85f, 0.92f, 1.f);
	int32 Quad = 0;
	bool bAny = false;
	const auto Put = [&](const FVector& At, const FVector& Rt, const FVector& Up, float A)
	{
		const int32 V = Quad++ * 4;
		const FVector L = At - Origin;
		SprayVerts[V + 0] = L - Up - Rt;
		SprayVerts[V + 1] = L - Up + Rt;
		SprayVerts[V + 2] = L + Up + Rt;
		SprayVerts[V + 3] = L + Up - Rt;
		// Premultiplied for the additive M_RainDrop.
		SprayColors[V + 0] = SprayColors[V + 1] = SprayColors[V + 2] = SprayColors[V + 3] =
			FLinearColor(Water.R * A, Water.G * A, Water.B * A, 1.f);
		bAny = true;
	};
	// Water scatters light forward: spray between the eye and the sun, or the bright cloud over it,
	// is the brightest.
	const auto Lit = [&](const FVector& View) // from the camera to the drop
	{
		return 0.8f + 0.9f * FMath::Cube(FMath::Max(0.f, static_cast<float>(View | ToSun)));
	};
	for (const FParticle& P : Spray.Drops)
	{
		if (P.Life <= 0.f)
		{
			continue;
		}
		const FVector At = Of(P.Pos);
		const FVector Off = At - CameraPos;
		const float Dist = FMath::Max(static_cast<float>(Off.Size()), 1.f);
		const float Near = FMath::Clamp((Dist - Comfort.SprayDropNearCullCm) / Comfort.SprayDropNearFadeSpanCm, 0.f, 1.f);
		if (Near <= 0.f || Dist > 6000.f)
		{
			continue;
		}
		const FVector View = Off / Dist;
		const FVector Past = Of(P.Vel) - CameraVel;
		const float Speed = static_cast<float>(Past.Size());
		// Only what crosses the view draws a line; one coming at the eye stays a dot.
		const FVector Along = Speed > 1.f ? FVector(Past / Speed) : FVector::UpVector;
		FVector Side = FVector::CrossProduct(View, Along).GetSafeNormal();
		if (Side.IsNearlyZero())
		{
			Side = FVector::RightVector;
		}
		// At least about a pixel wide, and fainter for it, or drops flicker in and out.
		const float Wide = FMath::Max(P.Size, Dist * 0.0012f);
		const float Thin = FMath::Pow(P.Size / Wide, 0.6f);
		const float Long = FMath::Max(Wide * 1.5f, FMath::Min(Speed / 110.f, 12.f));
		const float T = P.Age / P.Life;
		Put(At, Side * (Wide * 0.5f), Along * (Long * 0.5f),
		    0.70f * Comfort.SprayDropAlphaScale * P.Alpha * Thin * Near * (1.f - T * T) * Lit(View));
	}
	for (const FParticle& P : Spray.Mist)
	{
		if (P.Life <= 0.f)
		{
			continue;
		}
		const FVector At = Of(P.Pos);
		const FVector Off = At - CameraPos;
		const float Dist = FMath::Max(static_cast<float>(Off.Size()), 1.f);
		const float Near = FMath::Clamp((Dist - Comfort.SprayMistNearCullCm) / Comfort.SprayMistNearFadeSpanCm, 0.f, 1.f);
		if (Near <= 0.f || Dist > 8000.f)
		{
			continue;
		}
		const FVector View = Off / Dist;
		const float T = P.Age / P.Life;
		const float Half = P.Size * (1.f + 3.4f * FMath::Sqrt(T)) * 0.5f;
		const FVector Rt = FVector::CrossProduct(FVector::UpVector, View).GetSafeNormal();
		const FVector Up = FVector::CrossProduct(View, Rt);
		// The same water in a wider puff is fainter.
		const float A = 0.026f * Comfort.SprayMistAlphaScale * P.Alpha * FMath::Clamp(P.Age / 0.06f, 0.f, 1.f) *
		                (1.f - T) * Near * Lit(View);
		// Kept off the road, which would cut the puff in a straight line.
		Put(FVector(At.X, At.Y, FMath::Max(At.Z, static_cast<double>(P.Ground + Half * 0.8f))), Rt * Half, Up * (Half * 0.65f), A);
	}
	for (int32 V = Quad * 4; V < SprayVerts.Num(); ++V)
	{
		SprayVerts[V] = FVector::ZeroVector;
		SprayColors[V] = Clear;
	}
	if (bAny)
	{
		Mesh->UpdateMeshSection_LinearColor(1, SprayVerts, SprayNormals, SprayUVs, SprayColors, TArray<FProcMeshTangent>());
	}
	if (bAny != bSprayShown)
	{
		Mesh->SetMeshSectionVisible(1, bAny);
		bSprayShown = bAny;
	}
}
