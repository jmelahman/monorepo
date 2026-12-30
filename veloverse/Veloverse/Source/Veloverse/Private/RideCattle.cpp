#include "RideCattle.h"

#include "Algo/Count.h"
#include "Animation/AnimSequence.h"
#include "Animation/Skeleton.h"
#include "Camera/PlayerCameraManager.h"
#include "Components/InstancedStaticMeshComponent.h"
#include "Components/PoseableMeshComponent.h"
#include "Engine/SkeletalMesh.h"
#include "Engine/StaticMesh.h"
#include "Engine/World.h"
#include "GameFramework/PlayerController.h"
#include "LandscapeComponent.h"
#include "RidePawn.h"
#include "RideTrack.h"
#include "UObject/UObjectIterator.h"

DEFINE_LOG_CATEGORY_STATIC(LogRideCattle, Log, All);

namespace Cattle = Veloverse::Cattle;

namespace
{
Cattle::FPoint Point(const FVector& Cm) { return {Cm.X / 100.0, Cm.Y / 100.0}; }

const Cattle::FKind& Kind(bool bCalf) { return bCalf ? Cattle::Calf : Cattle::Cow; }

// How much of the landscape at a point grows a field's grass, 0 to 255, from the maps the grass is grown from.
int32 Turf(const FRideCattleGroup& Group, Cattle::FPoint P)
{
	for (const TWeakObjectPtr<ULandscapeComponent>& Weak : Group.Ground)
	{
		ULandscapeComponent* Ground = Weak.Get();
		if (!Ground || !Ground->Bounds.GetBox().IsInsideXY(FVector(P.X * 100, P.Y * 100, 0)))
		{
			continue;
		}
		const FVector Local = Ground->GetComponentTransform().InverseTransformPosition(
		    FVector(P.X * 100, P.Y * 100, Ground->Bounds.Origin.Z));
		const int32 X = FMath::RoundToInt32(Local.X), Y = FMath::RoundToInt32(Local.Y);
		const int32 Side = Ground->ComponentSizeQuads + 1;
		if (X < 0 || Y < 0 || X >= Side || Y >= Side)
		{
			continue;
		}
		FLandscapeComponentGrassData& Data = *Ground->GrassData;
		int32 Sum = 0;
		for (const TPair<FName, int32>& Layer : Data.WeightOffsets)
		{
			const int32 At = Layer.Value + Y * Side + X;
			if (Cattle::IsTurf(TCHAR_TO_UTF8(*Layer.Key.ToString())) && Data.HeightWeightData.IsValidIndex(At))
			{
				Sum += Data.HeightWeightData[At];
			}
		}
		return FMath::Min(Sum, 255);
	}
	return 0;
}

// Ground cover an animal stands in.
bool IsCover(const FString& Name)
{
	for (const TCHAR* Word : {TEXT("Grass"), TEXT("Heather"), TEXT("Flower"), TEXT("Fern"), TEXT("Clover")})
	{
		if (Name.Contains(Word))
		{
			return true;
		}
	}
	return false;
}

bool IsWater(const FString& Name)
{
	for (const TCHAR* Word : {TEXT("Water"), TEXT("Lake"), TEXT("Tarn"), TEXT("Stream"), TEXT("River"), TEXT("Pond")})
	{
		if (Name.Contains(Word))
		{
			return true;
		}
	}
	return false;
}
} // namespace

void URideCattle::Init(UWorld* World, ARidePawn* Owner, const URideTrack* Graph)
{
	Pawn = Owner;
	FParse::Value(FCommandLine::Get(), TEXT("RideCowProbe="), Probe, false);
	int32 Enabled = 1; // -RideCattle=0 rides without them, for before-and-after frame times
	FParse::Value(FCommandLine::Get(), TEXT("RideCattle="), Enabled);
	if (!Enabled || !World || !Graph || Graph->NetRoads.IsEmpty())
	{
		return;
	}
	Mesh = LoadObject<USkeletalMesh>(nullptr, TEXT("/Game/Wildlife/Cow/SK_Cow.SK_Cow"));
	static const TCHAR* Names[4] = {TEXT("Graze"), TEXT("Look"), TEXT("Chew"), TEXT("Walk")};
	for (int32 I = 0; I < 4; ++I)
	{
		const FString Path = FString::Printf(TEXT("/Game/Wildlife/Cow/A_Cow_%s.A_Cow_%s"), Names[I], Names[I]);
		Anims[I] = LoadObject<UAnimSequence>(nullptr, *Path);
		if (!Anims[I])
		{
			Mesh = nullptr;
		}
	}
	if (!Mesh)
	{
		UE_LOG(LogRideCattle, Warning, TEXT("RideCattle: /Game/Wildlife/Cow is missing, no cattle"));
		return;
	}
	CalfMesh = LoadObject<USkeletalMesh>(nullptr, TEXT("/Game/Wildlife/Calf/SK_Calf.SK_Calf"));
	for (int32 I = 0; I < 4; ++I)
	{
		if (I != static_cast<int32>(Cattle::EClip::Chew)) // the calf's Lie take is never used
		{
			const FString Path = FString::Printf(TEXT("/Game/Wildlife/Calf/A_Calf_%s.A_Calf_%s"), Names[I], Names[I]);
			CalfAnims[I] = LoadObject<UAnimSequence>(nullptr, *Path);
			if (!CalfAnims[I])
			{
				CalfMesh = nullptr;
			}
		}
	}
	if (!CalfMesh)
	{
		UE_LOG(LogRideCattle, Warning, TEXT("RideCattle: /Game/Wildlife/Calf is missing, no calves"));
	}

	auto Line = [&](int32 First, int32 Count)
	{
		std::vector<Cattle::FPoint> Out;
		for (int32 I = First; I < First + Count && Graph->NetPoints.IsValidIndex(I); ++I)
		{
			Out.push_back(Point(Graph->NetPoints[I]));
		}
		return Out;
	};
	std::vector<Cattle::FRoad> Roads;
	for (const FRideNetRoad& R : Graph->NetRoads)
	{
		Cattle::FRoad Road;
		Road.Line = Line(R.First, R.Count);
		for (const FString& Biome : R.Islands)
		{
			Road.Biomes.emplace_back(TCHAR_TO_UTF8(*Biome));
		}
		Lines.push_back(Road.Line);
		Roads.push_back(std::move(Road));
	}
	for (const FRideNetTurn& T : Graph->NetTurns)
	{
		Lines.push_back(Line(T.First, T.Count));
	}
	Sites = Cattle::Sites(Roads);
	RetryAt.assign(Sites.size(), 0.0);
	for (const Cattle::FSite& S : Sites)
	{
		double Best = TNumericLimits<double>::Max();
		double Z = 0.0;
		for (const FVector& P : Graph->NetPoints)
		{
			const double D = FMath::Square(P.X / 100 - S.Road.X) + FMath::Square(P.Y / 100 - S.Road.Y);
			if (D < Best)
			{
				Best = D;
				Z = P.Z;
			}
		}
		SiteHeight.push_back(Z);
		if (const URideTrack* Ridden = Owner->RiddenTrack())
		{
			const FVector Where(S.Road.X * 100, S.Road.Y * 100, Z);
			const float Along = Ridden->Nearest(Where);
			FVector On;
			float Yaw = 0.f;
			Ridden->At(Along, On, Yaw);
			if (FVector::Dist2D(On, Where) < 500)
			{
				const FVector Right = FRotator(0, Yaw + 90, 0).Vector();
				const FVector To(S.Centre().X * 100 - On.X, S.Centre().Y * 100 - On.Y, 0);
				UE_LOG(LogRideCattle, Log, TEXT("RideCattle: site %llu at %.0f m of the route, %s, %d head"),
				       static_cast<unsigned long long>(S.Seed), Along / 100,
				       FVector::DotProduct(Right, To) > 0 ? TEXT("right") : TEXT("left"), S.Count);
			}
		}
	}
	UE_LOG(LogRideCattle, Log, TEXT("RideCattle: %d sites on the pasture roads"), static_cast<int32>(Sites.size()));
}

void URideCattle::CollectAudio(Veloverse::WorldLifeAudio::FSnapshot& Out) const
{
	for (const FRideCattleGroup& Group : Groups)
	{
		if (!Group.bPlaced || !Group.bShown || Group.Site == INDEX_NONE)
			continue;
		for (const FRideCow& Cow : Group.Cows)
		{
			if (!Cow.bCalf && IsValid(Cow.Comp.Get()) && Cow.Comp->IsVisible())
			{
				const FVector P = Cow.At * 0.01;
				Out.AddCall(Veloverse::WorldLifeAudio::ECallKind::Cow, Group.Site, Cow.AudioMember,
				            {P.X, P.Y, P.Z + 1.2});
			}
		}
	}
}

void URideCattle::Shutdown()
{
	while (!Groups.IsEmpty())
	{
		Drop(Groups.Num() - 1);
	}
	Sites.clear();
	Mesh = nullptr;
	CalfMesh = nullptr;
}

void URideCattle::Drop(int32 Index)
{
	for (FRideCow& Cow : Groups[Index].Cows)
	{
		if (Cow.Comp)
		{
			Cow.Comp->DestroyComponent();
		}
	}
	Groups.RemoveAt(Index);
}

bool URideCattle::Ground(const FVector2D& At, double GuessZ, double& OutZ) const
{
	// The landscape itself must be the first thing met, so nothing stands under rock or deck.
	FHitResult Hit;
	const FVector Top(At.X, At.Y, GuessZ + 6000);
	const FVector Bottom(At.X, At.Y, GuessZ - 6000);
	FCollisionQueryParams Params(SCENE_QUERY_STAT(RideCattle), true, Pawn);
	if (!Pawn->GetWorld()->LineTraceSingleByChannel(Hit, Top, Bottom, ECC_WorldStatic, Params) ||
	    !Hit.GetComponent() || !Hit.GetComponent()->GetClass()->GetName().Contains(TEXT("Landscape")))
	{
		return false;
	}
	OutZ = Hit.ImpactPoint.Z;
	return true;
}

// A rider's eye on the road must see its back over the ground: none hides behind a bank.
bool URideCattle::Seen(const FVector& Road, const FVector& At, double Back) const
{
	FHitResult Hit;
	FCollisionQueryParams Params(SCENE_QUERY_STAT(RideCattleView), true, Pawn);
	return !Pawn->GetWorld()->LineTraceSingleByChannel(Hit, Road + FVector(0, 0, 160), At + FVector(0, 0, Back * 100),
	                                                   ECC_WorldStatic, Params) ||
	       !Hit.GetComponent() || !Hit.GetComponent()->GetClass()->GetName().Contains(TEXT("Landscape"));
}

bool URideCattle::Stand(const FVector& At, double Yaw, const Cattle::FKind& K, double& OutZ,
                        FRotator& OutTilt) const
{
	const FRotator Turn(0, Yaw, 0);
	Cattle::FGround G;
	double Z = 0.0;
	if (!Ground(FVector2D(At), At.Z, Z))
	{
		return false;
	}
	G.Middle = Z / 100;
	const double X[4] = {K.HoofFore, K.HoofFore, K.HoofHind, K.HoofHind};
	const double Y[4] = {-K.HoofSide, K.HoofSide, -K.HoofSide, K.HoofSide};
	for (int32 I = 0; I < 4; ++I)
	{
		const FVector Hoof = At + Turn.RotateVector(FVector(X[I] * 100, Y[I] * 100, 0));
		if (!Ground(FVector2D(Hoof), At.Z, Z))
		{
			return false;
		}
		G.Hoof[I] = Z / 100;
	}
	const Cattle::FStance S = Cattle::Stand(G, K);
	OutZ = S.Height * 100;
	// Unreal's positive roll drops the right side.
	OutTilt = FRotator(FMath::RadiansToDegrees(S.Pitch), 0, -FMath::RadiansToDegrees(S.Roll));
	return S.bOk;
}

namespace
{
constexpr double GatherReach = 2900; // cm: the spots, their walks and a tree's crown
constexpr double SpotReach = 1800;   // cm: the spots and the open ground round them
constexpr double GatherSliceMs = 1.0;
} // namespace

// Whether the grass maps under a site are built: they are made near the camera and dropped again,
// so a piece without them says nothing about its ground.
bool URideCattle::GrassKnown(FRideCattleGroup& Group, const FVector& Centre) const
{
	Group.Ground.Reset();
	bool bKnown = true;
	const FBox Spots(Centre - FVector(SpotReach, SpotReach, 1e6), Centre + FVector(SpotReach, SpotReach, 1e6));
	for (TObjectIterator<ULandscapeComponent> It; It; ++It)
	{
		if (It->GetWorld() == Pawn->GetWorld() && It->IsRegistered() && It->Bounds.GetBox().Intersect(Spots))
		{
			Group.Ground.Add(*It);
			bKnown &= It->GrassData->NumElements >= 0;
		}
	}
	return bKnown && !Group.Ground.IsEmpty();
}

bool URideCattle::Gather(FRideCattleGroup& Group, const FVector& Centre) const
{
	const double Began = FPlatformTime::Seconds();
	const FSphere Around(Centre, GatherReach);
	const FBox Near(Centre - FVector(GatherReach), Centre + FVector(GatherReach));
	if (Group.NextMesh == INDEX_NONE)
	{
		Group.NextMesh = 0;
		for (TObjectIterator<UStaticMeshComponent> It; It; ++It)
		{
			if (It->GetWorld() == Pawn->GetWorld() && It->IsRegistered() && It->GetStaticMesh() &&
			    It->GetOwner() != Pawn && It->Bounds.GetBox().Intersect(Near))
			{
				Group.Meshes.Add(*It);
			}
		}
	}
	auto Add = [&](const FTransform& To, const UStaticMesh* Static)
	{
		const FBox Box = Static->GetBoundingBox();
		const double Height = Box.GetSize().Z * FMath::Abs(To.GetScale3D().Z);
		if (Height < 70)
		{
			return;
		}
		// A tree's box is its crown, which may hang over an animal.
		const double Keep = Height > 400 ? 0.55 : 1.0;
		const FVector Mid = Box.GetCenter();
		const FVector Half = Box.GetExtent() * FVector(Keep, Keep, 1);
		Group.Obstacles.push_back({To, FBox(Mid - Half, Mid + Half), Cattle::HalfLengthM * 100, Static->GetFName()});
	};
	while (Group.NextMesh < Group.Meshes.Num() && (FPlatformTime::Seconds() - Began) * 1000 < GatherSliceMs)
	{
		const UStaticMeshComponent* Comp = Group.Meshes[Group.NextMesh++].Get();
		const UStaticMesh* Static = Comp ? Comp->GetStaticMesh() : nullptr;
		if (!Static)
		{
			continue;
		}
		const FString Name = Static->GetName();
		const bool bWater = IsWater(Name);
		if (IsCover(Name) && !bWater)
		{
			continue;
		}
		if (const UInstancedStaticMeshComponent* Many = Cast<UInstancedStaticMeshComponent>(Comp))
		{
			for (const int32 I : Many->GetInstancesOverlappingSphere(Around.Center, Around.W, true))
			{
				FTransform To;
				if (Many->GetInstanceTransform(I, To, true))
				{
					Add(To, Static);
				}
			}
		}
		else if (bWater)
		{
			const FBox Box = Static->GetBoundingBox();
			// Water counts whatever its height, anywhere it reaches within half a metre of the ground.
			Group.Obstacles.push_back({Comp->GetComponentTransform(), Box.ExpandBy(FVector(0, 0, 50)), 200, Static->GetFName(), true});
		}
		else if (Comp->Bounds.BoxExtent.GetMax() < 6000) // not a whole island's mesh
		{
			Add(Comp->GetComponentTransform(), Static);
		}
	}
	const double Ms = (FPlatformTime::Seconds() - Began) * 1000;
	++Group.GatherFrames;
	Group.GatherMs += Ms;
	Group.GatherWorstMs = FMath::Max(Group.GatherWorstMs, Ms);
	return Group.NextMesh >= Group.Meshes.Num();
}

bool URideCattle::Blocked(const FRideCattleGroup& Group, const FVector& At, const Cattle::FKind& K, FName* By) const
{
	for (const FRideCattleObstacle& O : Group.Obstacles)
	{
		const FVector Scale = O.To.GetScale3D().GetAbs().ComponentMax(FVector(1e-3));
		const FVector Local = O.To.InverseTransformPosition(At + FVector(0, 0, 40));
		// A margin round a solid thing is a cow's half length; a calf needs less.
		const double Margin = O.Margin - (O.bWater ? 0 : (Cattle::Cow.HalfLength - K.HalfLength) * 100);
		const FVector Grow(Margin / Scale.X, Margin / Scale.Y, 100 / Scale.Z);
		if (FBox(O.Box.Min - Grow, O.Box.Max + Grow).IsInsideOrOn(Local))
		{
			if (By)
			{
				*By = O.Mesh;
			}
			return true;
		}
	}
	return false;
}

FRideCow& URideCattle::AddCow(FRideCattleGroup& Group, const FVector& At, const FRotator& Facing,
                              uint64 Seed, bool bLie, bool bCalf)
{
	FRideCow& Cow = Group.Cows.AddDefaulted_GetRef();
	Cow.AudioMember = ++NextAudioMember;
	Cow.Comp = NewObject<UPoseableMeshComponent>(Pawn);
	Cow.Comp->SetMobility(EComponentMobility::Movable);
	Cow.Comp->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	Cow.bCalf = bCalf;
	Cow.Comp->SetSkinnedAssetAndUpdate(bCalf ? CalfMesh : Mesh);
	Cow.Comp->SetUsingAbsoluteLocation(true);
	Cow.Comp->SetUsingAbsoluteRotation(true);
	Cow.Comp->SetUsingAbsoluteScale(true);
	Cow.Comp->SetVisibility(false); // until the whole group is shown
	Cow.Comp->RegisterComponent();
	Cow.Spot = Cow.At = Cow.WalkFrom = Cow.WalkTo = At;
	Cow.Facing = Facing;
	Cow.TiltFrom = Cow.TiltTo = FRotator(Facing.Pitch, 0, Facing.Roll);
	Cow.Mind.Start(Seed, bLie, Kind(bCalf));
	Cow.Comp->SetWorldLocationAndRotation(At, Facing);
	Pose(Cow);
	return Cow;
}

void URideCattle::StartGroup(int32 Site)
{
	const Cattle::FSite& S = Sites[Site];
	FRideCattleGroup& Group = Groups.AddDefaulted_GetRef();
	Group.Site = Site;
	Group.Rng = Cattle::FRng(S.Seed * 31 + 7);
	for (const std::vector<Cattle::FPoint>& Line : Lines)
	{
		Group.Roads.Add(Line, S.Centre(), 80.0);
	}
}

// One candidate spot a frame, so placing a group costs no hitch.
void URideCattle::PlaceNext(FRideCattleGroup& Group, int32 Want, const Cattle::FQuality& Quality,
                            const FVector& RiderLoc)
{
	const Cattle::FSite& S = Sites[Group.Site];
	const Cattle::FPoint C = S.Centre();
	const double GuessZ = SiteHeight[Group.Site];
	const FVector Middle(C.X * 100, C.Y * 100, GuessZ);
	const auto Seed = static_cast<unsigned long long>(S.Seed);
	const double Away = FVector::Dist2D(Middle, RiderLoc) / 100;
	// Checked before every spot: the maps can be dropped again while the rider rides away.
	bool bReady = true;
	if (Group.Ground.IsEmpty() || Group.Ground.ContainsByPredicate([](const TWeakObjectPtr<ULandscapeComponent>& G)
	                                                              { return !G.IsValid() || G->GrassData->NumElements < 0; }))
	{
		double Z = 0.0;
		bReady = (Ground(FVector2D(Middle), GuessZ, Z) || Ground(FVector2D(S.Road.X, S.Road.Y) * 100, GuessZ, Z)) &&
		         GrassKnown(Group, Middle);
	}
	if (!bReady)
	{
		Group.Ground.Reset();
		Group.LookAt = Clock + 1.0; // no try used up
		if (Group.Waits++ == 0)
		{
			UE_LOG(LogRideCattle, Log, TEXT("RideCattle: site %llu waits for its ground, rider %.0f m off"), Seed, Away);
		}
		return;
	}
	if (Group.NextMesh == INDEX_NONE || Group.NextMesh < Group.Meshes.Num())
	{
		if (Gather(Group, Middle))
		{
			UE_LOG(LogRideCattle, Log, TEXT("RideCattle: site %llu gathered %d meshes in %.2f ms over %d frames, worst %.2f ms"),
			       Seed, Group.Meshes.Num(), Group.GatherMs, Group.GatherFrames, Group.GatherWorstMs);
		}
		return;
	}
	if (Group.CalvesDue > 0)
	{
		PlaceCalf(Group);
		return;
	}
	++Group.Tries;
	Group.bPlaced = Group.Tries >= 120; // the Moor is rough: most spots fail
	const double Angle = Group.Rng.Range(0, 2 * PI);
	const double Radius = 13.0 * FMath::Sqrt(Group.Rng.Unit());
	const Cattle::FPoint P{C.X + Radius * FMath::Cos(Angle), C.Y + Radius * FMath::Sin(Angle)};
	const double Yaw = Group.Rng.Range(-180, 180);
	const bool bLie = !Group.Cows.IsEmpty() && Group.Rng.Unit() < 0.35;
	bool bFree = Group.Roads.Clear(P, Cattle::RoadClearM); // each step is checked too
	for (const FRideCow& Other : Group.Cows)
	{
		bFree &= FVector::Dist2D(Other.Spot, FVector(P.X * 100, P.Y * 100, 0)) >= Cattle::SpacingM * 100;
	}
	double Z = 0.0;
	FRotator Tilt;
	FName By;
	if (!bFree)
	{
		++Group.NotClear;
	}
	else if (!Ground(FVector2D(P.X, P.Y) * 100, GuessZ, Z))
	{
		++Group.NoGround;
	}
	else if (!Cattle::Level(Z / 100, GuessZ / 100))
	{
		++Group.Uneven;
	}
	else if (!Seen(FVector(S.Road.X * 100, S.Road.Y * 100, GuessZ), FVector(P.X * 100, P.Y * 100, Z), Cattle::Cow.Back))
	{
		++Group.Hidden;
	}
	else if (Cattle::OpenTurf(P, [&Group](Cattle::FPoint At) { return Turf(Group, At); }) < Cattle::MinTurf)
	{
		++Group.Bare;
	}
	else if (const FVector At(P.X * 100, P.Y * 100, Z); Blocked(Group, At, Cattle::Cow, &By))
	{
		Group.BlockedBy = By;
		++Group.Occupied;
	}
	else if (!Stand(At, Yaw, Cattle::Cow, Z, Tilt))
	{
		++Group.Uneven;
	}
	else
	{
		Tilt.Yaw = Yaw;
		AddCow(Group, FVector(At.X, At.Y, Z), Tilt, S.Seed * 977 + Group.Tries, bLie);
	}
	Group.bPlaced |= Group.Cows.Num() >= Want;
	if (Group.bPlaced)
	{
		UE_LOG(LogRideCattle, Log,
		       TEXT("RideCattle: site %llu took %d tries: %d near a road or another, %d off the landscape, %d occupied (%s), %d uneven, %d out of sight, %d on thin ground"),
		       static_cast<unsigned long long>(S.Seed), Group.Tries, Group.NotClear, Group.NoGround, Group.Occupied,
		       *Group.BlockedBy.ToString(), Group.Uneven, Group.Hidden, Group.Bare);
		if (Group.Cows.Num() < 2) // a lone animal is not a group: leave the site empty
		{
			for (FRideCow& Cow : Group.Cows)
			{
				Cow.Comp->DestroyComponent();
			}
			Group.Cows.Reset();
			RetryAt[Group.Site] = Clock + 60.0;
			UE_LOG(LogRideCattle, Log, TEXT("RideCattle: site %llu given up, rider %.0f m off, waited %d times"), Seed, Away,
			       Group.Waits);
		}
		else
		{
			UE_LOG(LogRideCattle, Log, TEXT("RideCattle: site %llu placed %d of %d, rider %.0f m off, waited %d times"),
			       Seed, Group.Cows.Num(), Want, Away, Group.Waits);
			Group.CalvesDue = CalfMesh ? Cattle::Calves(Group.Cows.Num(), Quality, S.Seed) : 0;
			Group.bPlaced = Group.CalvesDue == 0; // hidden until the calves are in
			if (const URideTrack* Ridden = Pawn->RiddenTrack())
			{
				for (const FRideCow& Cow : Group.Cows)
				{
					const float Along = Ridden->Nearest(Cow.At);
					FVector On;
					float Heading = 0.f;
					Ridden->At(Along, On, Heading);
					UE_LOG(LogRideCattle, Log, TEXT("RideCattle: head at %.0f m of the route, %.0f m right, %.1f m up"), Along / 100,
					       FVector::DotProduct(Cow.At - On, FRotator(0, Heading + 90, 0).Vector()) / 100, (Cow.At.Z - On.Z) / 100);
				}
			}
		}
	}
}

// A calf takes the place of a cow: one try a frame, and the cow stays if none is found.
void URideCattle::PlaceCalf(FRideCattleGroup& Group)
{
	const Cattle::FSite& S = Sites[Group.Site];
	const double GuessZ = SiteHeight[Group.Site];
	int32 Out = INDEX_NONE;
	TArray<int32> Mothers;
	for (int32 I = 0; I < Group.Cows.Num(); ++I)
	{
		if (!Group.Cows[I].bCalf &&
		    !Group.Cows.ContainsByPredicate([I](const FRideCow& Other) { return Other.Mother == I; }))
		{
			Out = I;
		}
	}
	for (int32 I = 0; I < Group.Cows.Num(); ++I)
	{
		if (!Group.Cows[I].bCalf && I != Out)
		{
			Mothers.Add(I);
		}
	}
	if (++Group.CalfTries > 60 || Out == INDEX_NONE || Mothers.IsEmpty())
	{
		UE_LOG(LogRideCattle, Log, TEXT("RideCattle: site %llu found no room for a calf"),
		       static_cast<unsigned long long>(S.Seed));
		Group.CalvesDue = 0;
		Group.bPlaced = true;
		return;
	}
	const int32 Mother = Mothers[Group.Rng.Int(0, Mothers.Num() - 1)];
	const double Angle = Group.Rng.Range(0, 2 * PI);
	const double Radius = Group.Rng.Range(Cattle::CalfNearM + 0.2, Cattle::CalfFarM - 0.5);
	const double Yaw = Group.Cows[Mother].Facing.Yaw + Group.Rng.Range(-60, 60);
	const Cattle::FPoint M = Point(Group.Cows[Mother].Spot);
	const Cattle::FPoint P{M.X + Radius * FMath::Cos(Angle), M.Y + Radius * FMath::Sin(Angle)};
	bool bFree = Group.Roads.Clear(P, Cattle::RoadClear(Cattle::Calf));
	for (int32 I = 0; I < Group.Cows.Num(); ++I)
	{
		const FRideCow& Other = Group.Cows[I];
		bFree &= I == Out || FVector::Dist2D(Other.Spot, FVector(P.X * 100, P.Y * 100, 0)) >=
		                         (Other.bCalf ? Cattle::CalfApartM : Cattle::CalfNearM) * 100;
	}
	double Z = 0.0;
	FRotator Tilt;
	if (!bFree || !Ground(FVector2D(P.X, P.Y) * 100, GuessZ, Z) || !Cattle::Level(Z / 100, GuessZ / 100))
	{
		return;
	}
	const FVector At(P.X * 100, P.Y * 100, Z);
	if (!Seen(FVector(S.Road.X * 100, S.Road.Y * 100, GuessZ), At, Cattle::Calf.Back) ||
	    Cattle::OpenTurf(P, [&Group](Cattle::FPoint Q) { return Turf(Group, Q); }) < Cattle::MinTurf ||
	    Blocked(Group, At, Cattle::Calf) || !Stand(At, Yaw, Cattle::Calf, Z, Tilt))
	{
		return;
	}
	Tilt.Yaw = Yaw;
	Group.Cows[Out].Comp->DestroyComponent();
	AddCow(Group, FVector(At.X, At.Y, Z), Tilt, S.Seed * 991 + Group.CalfTries, false, true).Mother = Mother;
	Group.Cows.Swap(Out, Group.Cows.Num() - 1); // the calf into the cow's place
	Group.Cows.Pop();
	Group.bPlaced = --Group.CalvesDue == 0;
	FString Where;
	if (const URideTrack* Ridden = Pawn->RiddenTrack())
	{
		Where = FString::Printf(TEXT(" at %.0f m of the route"), Ridden->Nearest(FVector(At.X, At.Y, Z)) / 100);
	}
	UE_LOG(LogRideCattle, Log, TEXT("RideCattle: site %llu has a calf %.1f m from a cow%s"),
	       static_cast<unsigned long long>(S.Seed), Radius, *Where);
}

// Whether a walk to To stays clear of the road, obstacles and the others, and keeps a calf by its mother.
bool URideCattle::CanWalk(const FRideCattleGroup& Group, const FRideCow& Cow, const FVector& To) const
{
	const Cattle::FKind& K = Kind(Cow.bCalf);
	if ((!Cow.bCalf && FVector::Dist2D(To, Cow.Spot) > Cattle::WanderM * 100) ||
	    !Group.Roads.Clear(Point(To), Cattle::RoadClear(K)) || Blocked(Group, To, K))
	{
		return false;
	}
	const int32 Self = static_cast<int32>(&Cow - Group.Cows.GetData());
	for (int32 I = 0; I < Group.Cows.Num(); ++I)
	{
		const FRideCow& Other = Group.Cows[I];
		if (I == Self)
		{
			continue;
		}
		if (!Cow.bCalf && !Other.bCalf)
		{
			if (FVector::Dist2D(Other.At, To) < 280)
			{
				return false;
			}
			continue;
		}
		const bool bPair = Cow.Mother == I || Other.Mother == Self;
		const FVector End = Other.Mind.Clip == Cattle::EClip::Walk ? Other.WalkTo : Other.At;
		if (!Cattle::PathsKeep(Point(Cow.At), Point(To), Point(Other.At), Point(End),
		                       Cow.bCalf && Other.bCalf ? Cattle::CalfApartM : Cattle::CalfNearM,
		                       bPair ? Cattle::CalfFarM : 1e9))
		{
			return false;
		}
	}
	return true;
}

void URideCattle::Show(FRideCattleGroup& Group, const FVector& RiderLoc) const
{
	const APlayerController* Player = Pawn->GetWorld()->GetFirstPlayerController();
	const FVector View = Player && Player->PlayerCameraManager
	                         ? Player->PlayerCameraManager->GetCameraRotation().Vector()
	                         : Pawn->GetActorForwardVector();
	double Nearest = TNumericLimits<double>::Max();
	bool bMay = true;
	for (const FRideCow& Cow : Group.Cows)
	{
		const double Away = FVector::Dist(Cow.At, RiderLoc) / 100;
		Nearest = FMath::Min(Nearest, Away);
		bMay &= Cattle::MayAppear(Away, FVector::DotProduct((Cow.At - RiderLoc).GetSafeNormal2D(), View.GetSafeNormal2D()));
	}
	if (!bMay)
	{
		return;
	}
	for (const FRideCow& Cow : Group.Cows)
	{
		Cow.Comp->SetVisibility(true);
	}
	Group.bShown = true;
	UE_LOG(LogRideCattle, Log, TEXT("RideCattle: site %llu shown, nearest %.0f m off"),
	       static_cast<unsigned long long>(Sites[Group.Site].Seed), Nearest);
}

void URideCattle::Tick(float Dt, const FVector& RiderLoc, int32 Tier)
{
	if (!Mesh || !Pawn)
	{
		return;
	}
	Clock += Dt;
	const Cattle::FQuality Quality = Cattle::Quality(Tier);

	if (!Probe.IsEmpty())
	{
		// The proof animals: FORE:SIDE:YAW metres and degrees from the rider, rules aside.
		if (!bProbed)
		{
			TArray<FString> Parts;
			Probe.ParseIntoArray(Parts, TEXT(":"));
			const double Fore = Parts.IsValidIndex(0) ? FCString::Atod(*Parts[0]) : 10.5;
			const double Side = Parts.IsValidIndex(1) ? FCString::Atod(*Parts[1]) : 6.0;
			const double Turn = Parts.IsValidIndex(2) ? FCString::Atod(*Parts[2]) : 90.0;
			const FRotator Heading(0, Pawn->GetActorRotation().Yaw, 0);
			const FVector At = RiderLoc + Heading.RotateVector(FVector(Fore * 100, Side * 100, 0));
				double Z = 0.0;
				// A fourth field: 1 a calf there instead, 2 the calf with a cow 3 m beyond it.
				const int32 Young = Parts.IsValidIndex(3) && CalfMesh ? FCString::Atoi(*Parts[3]) : 0;
				if (Ground(FVector2D(At), RiderLoc.Z, Z))
			{
				bProbed = true;
				FRideCattleGroup& Group = Groups.AddDefaulted_GetRef();
				Group.bPlaced = true;
				const FRotator Face(0, Heading.Yaw + Turn, 0);
				AddCow(Group, FVector(At.X, At.Y, Z), Face, 1, false, Young > 0).Comp->SetVisibility(true);
				double Beyond = Z;
				const FVector Dam = At + Heading.RotateVector(FVector(0, Side < 0 ? -300 : 300, 0));
				if (Young == 2 && Ground(FVector2D(Dam), RiderLoc.Z, Beyond))
				{
					AddCow(Group, FVector(Dam.X, Dam.Y, Beyond), Face, 2, false).Comp->SetVisibility(true);
					Group.Cows[0].Mother = 1;
				}
				Group.bShown = true;
				UE_LOG(LogRideCattle, Log, TEXT("RideCattle: probe at (%.0f, %.0f, %.0f)"), At.X, At.Y, Z);
			}
		}
	}
	else
	{
		ScanWait -= Dt;
		if (ScanWait <= 0)
		{
			ScanWait = 0.5;
			const Cattle::FPoint Here = Point(RiderLoc);
			auto Far = [&](int32 I)
			{ return FMath::Sqrt(FMath::Square(Sites[I].Centre().X - Here.X) + FMath::Square(Sites[I].Centre().Y - Here.Y)); };
			for (int32 I = Groups.Num() - 1; I >= 0; --I)
			{
				if (Far(Groups[I].Site) > Quality.SpawnM + 40 || I >= Quality.Groups ||
				    Groups[I].Cows.Num() > Quality.PerGroup ||
				    Algo::CountIf(Groups[I].Cows, [](const FRideCow& Cow) { return Cow.bCalf; }) > Quality.Calves ||
				    (Groups[I].bPlaced && Groups[I].Cows.IsEmpty()))
				{
					Drop(I);
				}
			}
			while (Groups.Num() < Quality.Groups)
			{
				int32 Best = INDEX_NONE;
				for (int32 I = 0; I < static_cast<int32>(Sites.size()); ++I)
				{
					if (RetryAt[I] <= Clock && Far(I) < Quality.SpawnM && (Best == INDEX_NONE || Far(I) < Far(Best)) &&
					    !Groups.ContainsByPredicate([I](const FRideCattleGroup& G) { return G.Site == I; }))
					{
						Best = I;
					}
				}
				if (Best == INDEX_NONE)
				{
					break;
				}
				StartGroup(Best);
			}
		}
		for (FRideCattleGroup& Group : Groups)
		{
			if (!Group.bPlaced && Group.LookAt <= Clock)
			{
				PlaceNext(Group, FMath::Min(Sites[Group.Site].Count, Quality.PerGroup), Quality, RiderLoc);
				break;
			}
		}
		for (FRideCattleGroup& Group : Groups)
		{
			if (Group.bPlaced && !Group.bShown && !Group.Cows.IsEmpty())
			{
				Show(Group, RiderLoc);
			}
		}
	}

	for (FRideCattleGroup& Group : Groups)
	{
		for (FRideCow& Cow : Group.Cows)
		{
			TickCow(Group, Cow, Dt, FVector::Dist(Cow.At, RiderLoc) / 100, Quality);
		}
	}
}

void URideCattle::TickCow(FRideCattleGroup& Group, FRideCow& Cow, float Dt, double Distance,
                          const Cattle::FQuality& Quality)
{
	Cattle::FBehaviour& Mind = Cow.Mind;
	const bool bWasWalking = Mind.Clip == Cattle::EClip::Walk;
	// Look for ground to walk onto only when the current clip is about to end.
	if (!Mind.bLying && !bWasWalking && Mind.Time + Dt >= Mind.End)
	{
		const Cattle::FKind& K = Kind(Cow.bCalf);
		double Yaw = Cow.Facing.Yaw;
		// A cow drifts back to its spot; a calf towards its mother, or a little away when close.
		FVector Home = Cow.Spot - Cow.At;
		bool bSteer = Home.Size2D() > 150;
		double Wobble = 0.0;
		if (Group.Cows.IsValidIndex(Cow.Mother))
		{
			const FVector Dam = Group.Cows[Cow.Mother].At - Cow.At;
			bSteer = Dam.Size2D() > 370 || Dam.Size2D() < 300;
			Home = Dam.Size2D() < 300 ? -Dam : Dam;
			Wobble = Mind.Rng.Range(-30, 30);
		}
		if (bSteer)
		{
			const double Toward = FMath::RadiansToDegrees(FMath::Atan2(Home.Y, Home.X));
			Yaw += FMath::Clamp(FMath::FindDeltaAngleDegrees(Yaw, Toward), -40.0, 40.0);
		}
		Yaw += Wobble;
		const FVector To = Cow.At + FRotator(0, Yaw, 0).Vector() * K.Stride * 300;
		double Z = 0.0;
		FRotator Tilt;
		Cow.bCanWalk = CanWalk(Group, Cow, To) && Stand(FVector(To.X, To.Y, Cow.At.Z), Yaw, K, Z, Tilt);
		if (Cow.bCanWalk)
		{
			Cow.WalkFrom = Cow.At;
			Cow.WalkTo = FVector(To.X, To.Y, Z);
			Cow.TiltFrom = FRotator(Cow.Facing.Pitch, 0, Cow.Facing.Roll);
			Cow.TiltTo = Tilt;
		}
	}
	const double Moved = Mind.Advance(Dt, Cow.bCanWalk);
	if (Moved > 0)
	{
		const FVector Step = Cow.WalkTo - Cow.WalkFrom;
		const double Length = FMath::Max(1.0, Step.Size2D());
		const double Done = FMath::Min(1.0, (FVector::Dist2D(Cow.At, Cow.WalkFrom) + Moved * 100) / Length);
		Cow.At = Cow.WalkFrom + Step * Done;
		// It turns as it goes, not on the spot.
		const double Toward = FMath::RadiansToDegrees(FMath::Atan2(Step.Y, Step.X));
		Cow.Facing.Yaw = FMath::FixedTurn(Cow.Facing.Yaw, Toward, 25.0f * Dt);
		Cow.Facing.Pitch = FMath::Lerp(Cow.TiltFrom.Pitch, Cow.TiltTo.Pitch, Done);
		Cow.Facing.Roll = FMath::Lerp(Cow.TiltFrom.Roll, Cow.TiltTo.Roll, Done);
		Cow.Comp->SetWorldLocationAndRotation(Cow.At, Cow.Facing);
	}
	Cow.Comp->SetCastShadow(Distance < Quality.ShadowM);
	const int32 Lod = Distance > Quality.FullMeshM + (Cow.Lod == 2 ? -1 : 1) ? 2 : 1;
	if (Lod != Cow.Lod)
	{
		Cow.Lod = Lod;
		Cow.Comp->SetForcedLOD(Lod);
	}
	Cow.PoseWait -= Dt;
	if (Distance < Quality.PoseM || Cow.PoseWait <= 0)
	{
		Cow.PoseWait = 0.1;
		Pose(Cow);
	}
}

void URideCattle::Pose(const FRideCow& Cow)
{
	const Cattle::FBehaviour& Mind = Cow.Mind;
	const FReferenceSkeleton& Ref = (Cow.bCalf ? CalfMesh : Mesh)->GetRefSkeleton();
	UPoseableMeshComponent& Body = *Cow.Comp;
	if (Body.BoneSpaceTransforms.Num() != Ref.GetNum())
	{
		return;
	}
	auto Sample = [&](Cattle::EClip Clip, double Time, int32 Bone, FTransform& Out)
	{
		const UAnimSequence* Anim = (Cow.bCalf ? CalfAnims : Anims)[static_cast<int32>(Clip)];
		const USkeleton* Skeleton = Anim->GetSkeleton();
		const int32 At = Skeleton ? Skeleton->GetReferenceSkeleton().FindBoneIndex(Ref.GetBoneName(Bone)) : INDEX_NONE;
		if (At != INDEX_NONE)
		{
			Anim->GetBoneTransform(Out, FSkeletonPoseBoneIndex(At), FAnimExtractContext(Time), false);
		}
	};
	for (int32 I = 0; I < Ref.GetNum(); ++I)
	{
		FTransform Now = Ref.GetRefBonePose()[I];
		Sample(Mind.Clip, Mind.ClipTime(), I, Now);
		if (Mind.Fade < 1)
		{
			FTransform Was = Ref.GetRefBonePose()[I];
			Sample(Mind.Was, Mind.WasClipTime(), I, Was);
			Was.BlendWith(Now, FMath::SmoothStep(0.0, 1.0, Mind.Fade));
			Now = Was;
		}
		Body.BoneSpaceTransforms[I] = Now;
	}
	Body.MarkRefreshTransformDirty();
}
