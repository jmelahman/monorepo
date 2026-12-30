// The Lantern Cut. Dress the shared Vael road, not a particular itinerary:
// custom turns, the tour and the reverse loop all see exactly the same bore.
#include "RidePawn.h"
#include "RideTrack.h"
#include "Components/PointLightComponent.h"
#include "Components/StaticMeshComponent.h"
#include "Materials/MaterialInstanceDynamic.h"
#include "ProceduralMeshComponent.h"

namespace
{
constexpr int Start = 1820; // one-metre samples from the snapped VAEL_W mouth
constexpr int Span = 260;
constexpr int Sides = 32;

void Lantern(AActor* Owner, UStaticMesh* Box, UMaterialInterface* Glass, UMaterialInterface* Metal,
             FVector Foot, FVector Out)
{
	// Hood, glass and a deep footplate let into the uneven wall.
	auto Part = [&](double Across, double Z, FVector Size, UMaterialInterface* Mat)
	{
		auto* Piece = NewObject<UStaticMeshComponent>(Owner);
		Piece->SetStaticMesh(Box);
		Piece->SetMaterial(0, Mat);
		Piece->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		Piece->SetCastShadow(false);
		Piece->SetWorldTransform(FTransform(Out.Rotation(), Foot + Out * Across + FVector::UpVector * Z, Size / 100));
		Piece->RegisterComponent();
	};
	Part(65, 0, {112, 28, 68}, Metal);
	Part(0, 0, {19, 23, 42}, Glass);
	for (int Z : {-23, 23})
		Part(0, Z, {32, 34, 5}, Metal);
	for (int Y : {-1, 1})
		Part(-10, Y * 10, {3, 25, 2}, Metal);

	auto* Light = NewObject<UPointLightComponent>(Owner);
	Light->SetWorldLocation(Foot - Out * 48);
	Light->SetIntensityUnits(ELightUnits::Candelas);
	Light->SetIntensity(1450.f);
	Light->SetAttenuationRadius(1450.f);
	Light->SetLightColor(FLinearColor(1.f, 0.56f, 0.24f));
	Light->SetSourceRadius(12.f);
	Light->SetCastShadows(false);
	Light->RegisterComponent();
}
}

void ARidePawn::BuildVaelCave()
{
	const URideTrack* Graph = RoadGraphTrack();
	if (!Graph)
		return;
	const auto* Road = Graph->NetRoads.FindByPredicate([](const FRideNetRoad& R)
	{
		return R.A == TEXT("VAEL_W") && R.B == TEXT("FJORD_N");
	});
	if (!Road || Road->Count <= Start + Span + 5)
		return;

	auto* Rock = LoadObject<UMaterialInterface>(nullptr, TEXT("/Game/World/Features/MI_MoorOutcrop.MI_MoorOutcrop"));
	auto* Box = LoadObject<UStaticMesh>(nullptr, TEXT("/Engine/BasicShapes/Cube.Cube"));
	auto* Glass = LoadObject<UMaterialInterface>(nullptr, TEXT("/Game/Coast/Materials/M_Lamp.M_Lamp"));
	auto* Metal = LoadObject<UMaterialInterface>(nullptr, TEXT("/Game/Coast/Materials/M_Metal.M_Metal"));
	if (!Rock || !Box || !Glass || !Metal)
		return;

	const FVector* Line = Graph->NetPoints.GetData() + Road->First + Start;
	const FVector Origin = Line[Span / 2];
	TArray<FVector> Verts, Normals;
	TArray<int32> Triangles;
	// Sweep from the near talus over the ridge and back through the hollow.
	// Outer rings run beyond the mouths and slope back into the ground.
	auto Ring = [&](int M, float Shell)
	{
		const FVector Forward = (Line[M + 4] - Line[M - 4]).GetSafeNormal2D();
		const FVector Side = FVector::UpVector ^ Forward;
		const float Chamber = FMath::Exp(-FMath::Square((M - 126.f) / 23.f));
		const float Sign = M == 0 ? -1.f : 1.f;
		const int Base = Verts.Num();
		for (int I = 0; I <= Sides; ++I)
		{
			// Vertical haunches below the spring line, broken granite above.
			const float U = (I - Sides / 2.f) / 12.f;
			const float Angle = HALF_PI * FMath::Clamp(U, -1.f, 1.f);
			const float X = FMath::Sin(Angle), Z = FMath::Cos(Angle);
			const float Toe = FMath::Max(0.f, FMath::Abs(U) - 1.f) * 3.f;
			const float Vein = FMath::PerlinNoise2D({M * 0.13f + I * 0.08f, I * 0.27f});
			const float Chip = FMath::PerlinNoise2D({M * 0.73f, I * 0.65f});
			const float Relief = 54 * Vein + 23 * Chip;
			const float Width = 396 + Relief + Chamber * (190 + X * 145);
			const float Height = 340 + Relief + Chamber * 390;
			const float Ridge = 1.f + 0.32f * FMath::PerlinNoise2D({M * 0.039f, I * 0.12f});
			const float Skirt = Shell * (1.f - Z * 0.65f);
			const float Lip = (M == 0 || M == Span) ? Sign * (Skirt * 720 + Shell * Relief * 4) : 0;
			const float Across = X * (Width + Shell * Ridge * (870 + 540 * Toe));
			const float Above = 222 + Z * Height - Toe * 520 + Shell * Ridge * (Z * 900 - Toe * 620);
			Verts.Add(Line[M] - Origin + Side * Across + FVector::UpVector * Above + Forward * Lip);
			if (Base && I)
			{
				const int A = Base + I - 1, B = A - Sides - 1;
				Triangles.Append({B, A, A + 1, B, A + 1, B + 1});
			}
		}
		if (!Shell && M % 14 == 4)
		{
			const int S = (M / 14) % 2 ? 1 : -1;
			const FVector Wall = Origin + Verts[Base + Sides / 2 + S * 12];
			Lantern(this, Box, Glass, Metal, Wall - Side * S * 48, Side * S);
		}
	};
	for (int M = 0; M <= Span; M += 2)
	{
		CaveSpine.Add(Line[M]);
		Ring(M, 0);
	}
	for (int I = 1; I < 5; ++I)
		Ring(Span, I / 5.f);
	for (int M = Span; M >= 0; M -= 2)
		Ring(M, 1);
	for (int I = 4; I >= 0; --I)
		Ring(0, I / 5.f);

	Normals.SetNumZeroed(Verts.Num());
	for (int I = 0; I < Triangles.Num(); I += 3)
	{
		const int A = Triangles[I], B = Triangles[I + 1], C = Triangles[I + 2];
		const FVector N = ((Verts[C] - Verts[A]) ^ (Verts[B] - Verts[A])).GetSafeNormal();
		Normals[A] += N;
		Normals[B] += N;
		Normals[C] += N;
	}
	for (FVector& N : Normals)
		N.Normalize();
	auto* Stone = NewObject<UProceduralMeshComponent>(this);
	Stone->SetWorldLocation(Origin);
	Stone->SetCollisionProfileName(TEXT("BlockAll"));
	Stone->bUseComplexAsSimpleCollision = true;
	auto* Wet = UMaterialInstanceDynamic::Create(Rock, Stone);
	Wet->SetScalarParameterValue(TEXT("Rock specular"), 0.96f);
	Stone->SetMaterial(0, Wet);
	Stone->CreateMeshSection_LinearColor(0, Verts, Triangles, Normals, {}, {}, {}, true);
	Stone->RegisterComponent();
	UE_LOG(LogTemp, Display, TEXT("RIDE Lantern Cut: %d m on VAEL_W to FJORD_N"), Span);
}

float ARidePawn::CaveDepth(const FVector& Eye) const
{
	if (CaveSpine.IsEmpty() || FVector::DistSquared(Eye, CaveSpine[Span / 4]) > FMath::Square(16000.))
		return 0;
	double Best = FMath::Square(650.);
	float Depth = 0;
	for (int I = 1; I < CaveSpine.Num(); ++I)
	{
		const FVector A = CaveSpine[I - 1], D = CaveSpine[I] - A;
		const double T = FMath::Clamp(((Eye - A) | D) / D.SizeSquared(), 0., 1.);
		const double Dist = FVector::DistSquared(Eye, A + D * T);
		if (Dist < Best)
		{
			Best = Dist;
			const float M = 2.f * (I - 1 + T);
			Depth = FMath::Min(M, Span - M);
		}
	}
	return Depth;
}
