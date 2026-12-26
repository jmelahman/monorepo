#include "RideGameMode.h"

#include "Algo/AnyOf.h"
#include "Components/HierarchicalInstancedStaticMeshComponent.h"
#include "Engine/StaticMesh.h"
#include "EngineUtils.h"
#include "GrassReach.h"
#include "LandscapeGrassType.h"
#include "Materials/Material.h"
#include "Materials/MaterialInstanceDynamic.h"
#include "RideHUD.h"
#include "RidePawn.h"
#include "RidePlayerController.h"
#include "ScatterKind.h"

#include <string_view>

ARideGameMode::ARideGameMode()
{
	DefaultPawnClass = ARidePawn::StaticClass();
	HUDClass = ARideHUD::StaticClass();
	PlayerControllerClass = ARidePlayerController::StaticClass();
}

static void StillGrassShadows();
static void TrimFadedGrass();
static void ThickenNearGrass();

void ARideGameMode::StartPlay()
{
	TrimFadedGrass();
	ThickenNearGrass();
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

// Only natural scatter (plants, blades, flowers, trees, rocks, logs, roots, coastal debris) thins
// with Foliage quality. Placed objects (benches, bins, signs, lamps, bollards, fences, guardrails,
// walls, vehicles, building props, waymarkers) use an allowlist so new assets default to staying.
static bool IsPlant(const UHierarchicalInstancedStaticMeshComponent* Scatter)
{
	const UStaticMesh* Mesh = Scatter->GetStaticMesh();
	if (!Mesh)
	{
		return false;
	}
	const FTCHARToUTF8 Path(*Mesh->GetPathName());
	const FTCHARToUTF8 Name(*Mesh->GetName());
	return Veloverse::ShouldThinScatter(std::string_view(Path.Get(), Path.Length()), std::string_view(Name.Get(), Name.Length()));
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

// The turf beside the lane read as patchy from the bike, though not farther off, where the low angle
// closes its gaps. Each turf layer's blades grow again as extra clumps that shrink away a short way
// from the camera, on a copy of their material with its own "Fade end", so the distance keeps its
// density. The extras follow the layer's paint: rock, sand, snow and the woods' litter stay bare.
// -RideNearGrass=<share> sets the extra clumps per clump there already (0: none, for A/B runs) and
// -RideNearGrassReach=<m> where the last of them has gone, at the standard grass reach.
static void ThickenNearGrass()
{
	static const TCHAR* const Turf[] = {TEXT("GT_world_Grass"), TEXT("GT_world_Dirt"), TEXT("GT_world_Forest"), TEXT("GT_world_Heath")};
	static const FName FadeEnd(TEXT("Fade end"));
	float Share = 1.5f, Metres = 25.f;
	FParse::Value(FCommandLine::Get(), TEXT("RideNearGrass="), Share);
	FParse::Value(FCommandLine::Get(), TEXT("RideNearGrassReach="), Metres);
	if (Share <= 0.f || Metres <= 0.f)
	{
		return;
	}
	// Grass types measure at a reach of 1; the standard setting draws them farther.
	const float End = Metres * 100.f / Veloverse::GrassReach(100.f, 1.f).Fade;
	for (TObjectIterator<ULandscapeGrassType> It; It; ++It)
	{
		const FString Name = It->GetName();
		if (!Algo::AnyOf(Turf, [&Name](const TCHAR* Each) { return Name == Each; }))
		{
			continue;
		}
		TArray<FGrassVariety> Extra;
		TMap<UMaterialInterface*, UMaterialInstanceDynamic*> Copies;
		bool bDone = false; // the types stay loaded from one ride to the next
		for (const FGrassVariety& Variety : It->GrassVarieties)
		{
			if (Variety.OverrideMaterials.Num() > 0 && Cast<UMaterialInstanceDynamic>(Variety.OverrideMaterials[0]))
			{
				bDone = true;
				break;
			}
			if (!Variety.GrassMesh || !Variety.GrassMesh->GetPathName().Contains(TEXT("/Blades/")) || Variety.EndCullDistance.Default <= End)
			{
				continue;
			}
			FGrassVariety& Near = Extra.Add_GetRef(Variety);
			Near.OverrideMaterials.Reset();
			for (int32 Slot = 0; Slot < Variety.GrassMesh->GetStaticMaterials().Num(); ++Slot)
			{
				UMaterialInterface* Base = Variety.OverrideMaterials.IsValidIndex(Slot) && Variety.OverrideMaterials[Slot] ? Variety.OverrideMaterials[Slot].Get() : Variety.GrassMesh->GetMaterial(Slot);
				UMaterialInstanceDynamic*& Copy = Copies.FindOrAdd(Base);
				if (!Copy && Base)
				{
					Copy = UMaterialInstanceDynamic::Create(Base, *It);
					Copy->SetScalarParameterValue(FadeEnd, End);
				}
				Near.OverrideMaterials.Add(Copy);
			}
			Near.GrassDensity.Default *= Share;
			if (Name == TEXT("GT_world_Dirt"))
			{
				// The harbour's lawn runs on under the promenade's slabs, and its tallest tips come through.
				for (FFloatInterval* Size : {&Near.ScaleX, &Near.ScaleY, &Near.ScaleZ})
				{
					Size->Min *= 0.8f;
					Size->Max *= 0.8f;
				}
			}
			Near.EndCullDistance.Default = FMath::CeilToInt32(End);
			Near.StartCullDistance.Default = Near.EndCullDistance.Default;
		}
		if (!bDone && Extra.Num() > 0)
		{
			It->GrassVarieties.Append(Extra);
			UE_LOG(LogTemp, Display, TEXT("RIDE near grass: %s has %d more blade varieties, %.1f times as dense, gone by %.0f m"), *Name, Extra.Num(), Share, Metres);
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
	else if (Thins && Thins->bEnableDensityScaling)
	{
		Thins->bEnableDensityScaling = false;
		Thins->UpdateDensityScaling();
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

void ARideGameMode::LogScatterCounts(UWorld* World)
{
	struct FMeshStats
	{
		int32 Components = 0, Total = 0, Built = 0, BuiltRender = 0, Render = 0, CullCm = 0;
		bool bThins = false, bDensityOn = false;
		float Density = 1.f;
	};
	TMap<FString, FMeshStats> ByMesh;
	int32 ScaledComps = 0, ScaledTotal = 0, ScaledRender = 0;
	int32 FixedComps = 0, FixedTotal = 0, FixedRender = 0;
	for (TObjectIterator<UHierarchicalInstancedStaticMeshComponent> It; It; ++It)
	{
		UHierarchicalInstancedStaticMeshComponent* Comp = *It;
		if (Comp->GetWorld() != World)
		{
			continue;
		}
		const UStaticMesh* Mesh = Comp->GetStaticMesh();
		if (!Mesh)
		{
			continue;
		}
		FMeshStats& S = ByMesh.FindOrAdd(Mesh->GetPathName());
		const int32 N = Comp->GetInstanceCount();
		const int32 BuiltN = Comp->NumBuiltInstances;
		const int32 BuiltRenderN = Comp->NumBuiltRenderInstances;
		const int32 RenderN = Comp->InstanceCountToRender;
		S.Components += 1;
		S.Total += N;
		S.Built += BuiltN;
		S.BuiltRender += BuiltRenderN;
		S.Render += RenderN;
		S.CullCm = FMath::Max(S.CullCm, Comp->InstanceEndCullDistance);
		S.bThins |= IsPlant(Comp);
		S.bDensityOn |= Comp->bEnableDensityScaling != 0;
		S.Density = FMath::Min(S.Density, Comp->CurrentDensityScaling);
		if (Comp->bEnableDensityScaling)
		{
			++ScaledComps;
			ScaledTotal += N;
			ScaledRender += RenderN;
		}
		else
		{
			++FixedComps;
			FixedTotal += N;
			FixedRender += RenderN;
		}
	}
	ByMesh.KeySort([](const FString& A, const FString& B) { return A < B; });
	float CVarScale = 1.f;
	if (const IConsoleVariable* Var = IConsoleManager::Get().FindConsoleVariable(TEXT("foliage.DensityScale")))
	{
		CVarScale = Var->GetFloat();
	}
	UE_LOG(LogTemp, Display, TEXT("RIDE scatter counts: foliage.DensityScale=%.2f scaled=%d comps (%d/%d render/total) fixed=%d comps (%d/%d render/total)"),
	       CVarScale, ScaledComps, ScaledRender, ScaledTotal, FixedComps, FixedRender, FixedTotal);
	for (const TPair<FString, FMeshStats>& Pair : ByMesh)
	{
		const FMeshStats& S = Pair.Value;
		if (S.CullCm <= 0 && !S.bDensityOn)
		{
			continue;
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE scatter mesh: plant=%d scaling=%d scale=%.2f cull=%d comps=%d total=%d built=%d built_render=%d render=%d %s"),
		       S.bThins ? 1 : 0, S.bDensityOn ? 1 : 0, S.Density, S.CullCm, S.Components, S.Total, S.Built, S.BuiltRender, S.Render, *Pair.Key);
	}
}

void ARideGameMode::OnLevelAdded(ULevel* Level, UWorld* World)
{
	if (!Level || World != GetWorld())
	{
		return;
	}
	TrimFadedGrass();
	ThickenNearGrass();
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
