#include "RideGameMode.h"

#include "Components/HierarchicalInstancedStaticMeshComponent.h"
#include "Engine/StaticMesh.h"
#include "EngineUtils.h"
#include "LandscapeGrassType.h"
#include "Materials/Material.h"
#include "RideHUD.h"
#include "RidePawn.h"
#include "RidePlayerController.h"

ARideGameMode::ARideGameMode()
{
	DefaultPawnClass = ARidePawn::StaticClass();
	HUDClass = ARideHUD::StaticClass();
	PlayerControllerClass = ARidePlayerController::StaticClass();
}

static void StillGrassShadows();
static void TrimFadedGrass();

void ARideGameMode::StartPlay()
{
	TrimFadedGrass();
	StillGrassShadows();
	ThinScatterWithQuality(GetWorld());
	LevelAdded = FWorldDelegates::LevelAddedToWorld.AddUObject(this, &ARideGameMode::OnLevelAdded);
	Super::StartPlay();
}

void ARideGameMode::EndPlay(const EEndPlayReason::Type Reason)
{
	FWorldDelegates::LevelAddedToWorld.Remove(LevelAdded);
	Super::EndPlay(Reason);
}

// Plants and stones thin; the kit's props share their batches (stone lanterns, paper lanterns, fences,
// vending machines) and must not: a lane on Low lost every lantern. Everything from Poly Haven is
// ground cover, and of our own kit only the tufts and hydrangeas are.
static bool IsPlant(const UHierarchicalInstancedStaticMeshComponent* Scatter)
{
	const UStaticMesh* Mesh = Scatter->GetStaticMesh();
	if (!Mesh)
	{
		return false;
	}
	const FString Path = Mesh->GetPathName();
	if (!Path.Contains(TEXT("/Gen/")))
	{
		return true;
	}
	const FString Name = Mesh->GetName();
	return Name.StartsWith(TEXT("V_tuft")) || Name.StartsWith(TEXT("V_ajisai"));
}

// How far trees sway: past it Nanite draws them without their wind (WPO), which spares the
// programmable raster and the shadow cache's invalidations for every distant tree. Only trees:
// plants and props fold away from the road by WPO and would stand up on the tarmac without it.
// -RideTreeSway=<m> sets it (0 sways them to the horizon).
static int32 TreeSwayCm()
{
	static const int32 Cm = []
	{
		float Metres = 150.f;
		FParse::Value(FCommandLine::Get(), TEXT("RideTreeSway="), Metres);
		return FMath::Max(0, FMath::RoundToInt32(Metres * 100.f));
	}();
	return Cm;
}

// For captures: trees past this many metres aren't drawn. Across the water at a low sun the haze
// hides the far hills but not their trees, which float as specks (the teaser's bridge, 5 Dec).
// -RideTreeCull=<m>; 0, the default, draws them all.
static int32 TreeCullCm()
{
	static const int32 Cm = []
	{
		float Metres = 0.f;
		FParse::Value(FCommandLine::Get(), TEXT("RideTreeCull="), Metres);
		return FMath::Max(0, FMath::RoundToInt32(Metres * 100.f));
	}();
	return Cm;
}

static bool IsTree(const UInstancedStaticMeshComponent* Scatter)
{
	const UStaticMesh* Mesh = Scatter->GetStaticMesh();
	return Mesh && Mesh->GetPathName().Contains(TEXT("Trees/"));
}

// Our scanned plants and props (M_MS_Plant, M_MS_Prop) have no wind: their WPO only folds them off
// the road, and plants toward their cull distance (oc_climb.py's _road_fold). The shadow maps
// can't tell that from wind, and redrew every rock, log and fern under the trees each frame.
// Rigid keeps their shadows cached. -RideStillShadows=0 redraws them, for A/B runs.
static bool KeepsStill(const UMaterialInterface* Material)
{
	const UMaterial* Master = Material ? Material->GetMaterial() : nullptr;
	const FName Name = Master ? Master->GetFName() : NAME_None;
	return Name == TEXT("M_MS_Plant") || Name == TEXT("M_MS_Prop");
}

static bool CachesStillShadows()
{
	static const bool bOn = []
	{
		int32 On = 1;
		FParse::Value(FCommandLine::Get(), TEXT("RideStillShadows="), On);
		return On != 0;
	}();
	return bOn;
}

// Grass and plants shrink to nothing by their material's "Fade end" (oc_climb.py's _distance_fade),
// but blades share a material across layers, so it holds the nearest cull distance of them all: a
// layer culled farther out (the towns' lawn: 185 m, faded by 56 m) went on drawing zero-size
// blades. Cull each where it has gone. Both distances scale with the rider's grass reach.
// -RideGrassTrim=0 keeps the grass types' own distances, for A/B runs.
static void TrimFadedGrass()
{
	int32 On = 1;
	FParse::Value(FCommandLine::Get(), TEXT("RideGrassTrim="), On);
	if (On == 0)
	{
		return;
	}
	for (TObjectIterator<ULandscapeGrassType> It; It; ++It)
	{
		for (FGrassVariety& Variety : It->GrassVarieties)
		{
			const int32 Slots = Variety.GrassMesh ? Variety.GrassMesh->GetStaticMaterials().Num() : 0;
			float Gone = 0.f; // where the last of its materials has faded; 0 if any never does
			for (int32 Slot = 0; Slot < Slots; ++Slot)
			{
				const UMaterialInterface* Over = Variety.OverrideMaterials.IsValidIndex(Slot) ? Variety.OverrideMaterials[Slot].Get() : nullptr;
				const UMaterialInterface* Material = Over ? Over : Variety.GrassMesh->GetMaterial(Slot);
				float FadeEnd = 0.f;
				if (!Material || !Material->GetScalarParameterValue(FMaterialParameterInfo(TEXT("Fade end")), FadeEnd) || FadeEnd <= 0.f)
				{
					Gone = 0.f;
					break;
				}
				Gone = FMath::Max(Gone, FadeEnd);
			}
			const int32 End = FMath::CeilToInt32(Gone);
			if (End > 0 && End < Variety.EndCullDistance.Default)
			{
				UE_LOG(LogTemp, Display, TEXT("RIDE grass trim: %s %s culled at %d m, was %d m"), *It->GetName(), *Variety.GrassMesh->GetName(), End / 100, Variety.EndCullDistance.Default / 100);
				Variety.EndCullDistance.Default = End;
				Variety.StartCullDistance.Default = FMath::Min(Variety.StartCullDistance.Default, End);
			}
		}
	}
}

// The landscape grows its grass types' plants itself, as the ride goes: mark the types, which are
// loaded with the landscape's material, and each new batch of plants takes it from them.
static void StillGrassShadows()
{
	if (!CachesStillShadows())
	{
		return;
	}
	int32 Still = 0, Casting = 0, Changed = 0;
	for (TObjectIterator<ULandscapeGrassType> It; It; ++It)
	{
		for (FGrassVariety& Variety : It->GrassVarieties)
		{
			if (!Variety.GrassMesh || !Variety.bCastDynamicShadow)
			{
				continue;
			}
			++Casting;
			bool bStill = Variety.GrassMesh->GetStaticMaterials().Num() > 0;
			for (int32 Slot = 0; Slot < Variety.GrassMesh->GetStaticMaterials().Num(); ++Slot)
			{
				const UMaterialInterface* Over = Variety.OverrideMaterials.IsValidIndex(Slot) ? Variety.OverrideMaterials[Slot].Get() : nullptr;
				bStill &= KeepsStill(Over ? Over : Variety.GrassMesh->GetMaterial(Slot));
			}
			if (bStill)
			{
				++Still;
				Changed += Variety.ShadowCacheInvalidationBehavior != EShadowCacheInvalidationBehavior::Rigid;
				Variety.ShadowCacheInvalidationBehavior = EShadowCacheInvalidationBehavior::Rigid;
			}
		}
	}
	if (Changed > 0)
	{
		UE_LOG(LogTemp, Display, TEXT("RIDE still shadows: %d of %d shadow-casting ground cover meshes, %d new"), Still, Casting, Changed);
	}
}

struct FScatterCount
{
	int32 Thinned = 0, Instances = 0, Trees = 0, Culled = 0;
};

static void PrepareScatter(UInstancedStaticMeshComponent* Scatter, FScatterCount& Count)
{
	UHierarchicalInstancedStaticMeshComponent* Thins = Cast<UHierarchicalInstancedStaticMeshComponent>(Scatter);
	if (Thins && Thins->InstanceEndCullDistance > 0 && IsPlant(Thins))
	{
#if WITH_EDITOR
		Thins->bCanEnableDensityScaling = true;
#endif
		Thins->bEnableDensityScaling = true;
		// foliage.DensityScale applies from here on, and again whenever the setting changes.
		Thins->UpdateDensityScaling();
		++Count.Thinned;
		Count.Instances += Thins->GetInstanceCount();
	}
	if (TreeSwayCm() > 0 && Scatter->GetWorldPositionOffsetDisableDistance() == 0 && IsTree(Scatter))
	{
		Scatter->SetWorldPositionOffsetDisableDistance(TreeSwayCm());
		++Count.Trees;
	}
	if (TreeCullCm() > 0 && IsTree(Scatter))
	{
		Scatter->SetCullDistances(0, TreeCullCm());
		++Count.Culled;
	}
}

static void LogScatter(const TCHAR* When, const FScatterCount& Count)
{
	UE_LOG(LogTemp, Display, TEXT("RIDE scatter %s: %d components thin with quality (%d instances), %d tree groups sway to %d m, %d culled at %d m"),
	       When, Count.Thinned, Count.Instances, Count.Trees, TreeSwayCm() / 100, Count.Culled, TreeCullCm() / 100);
}

void ARideGameMode::ThinScatterWithQuality(UWorld* World)
{
	FScatterCount Count;
	for (TObjectIterator<UInstancedStaticMeshComponent> It; It; ++It)
	{
		if (It->GetWorld() == World)
		{
			PrepareScatter(*It, Count);
		}
	}
	LogScatter(TEXT("at the start"), Count);
}

void ARideGameMode::OnLevelAdded(ULevel* Level, UWorld* World)
{
	if (!Level || World != GetWorld())
	{
		return;
	}
	TrimFadedGrass();
	StillGrassShadows();
	// Streamed cells arrive by the hundred: log the running total now and then, not each cell.
	static FScatterCount Total;
	static double LastLog = 0.0;
	for (AActor* Actor : Level->Actors)
	{
		if (!Actor)
		{
			continue;
		}
		TInlineComponentArray<UInstancedStaticMeshComponent*> Scatter(Actor);
		for (UInstancedStaticMeshComponent* Each : Scatter)
		{
			PrepareScatter(Each, Total);
		}
	}
	if (FPlatformTime::Seconds() - LastLog > 5.0)
	{
		LastLog = FPlatformTime::Seconds();
		LogScatter(TEXT("streamed in so far"), Total);
	}
}
