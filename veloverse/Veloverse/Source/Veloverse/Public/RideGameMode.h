#pragma once

#include "CoreMinimal.h"
#include "GameFramework/GameModeBase.h"
#include "RideGameMode.generated.h"

UCLASS()
class VELOVERSE_API ARideGameMode : public AGameModeBase
{
	GENERATED_BODY()

public:
	ARideGameMode();
	virtual void StartPlay() override;
	virtual void EndPlay(const EEndPlayReason::Type Reason) override;

	// The scatter that thins with Foliage quality: instanced meshes given a draw distance (grass, ferns,
	// litter, small props). Trees, buildings and walls draw to the horizon and never thin, so a lower
	// setting keeps the shape of the land and loses only what is underfoot. Trees also stop swaying
	// past TreeSwayCm. World Partition streams the scatter in after StartPlay, so this runs on each
	// level as it's added.
	static void ThinScatterWithQuality(UWorld* World);
	// Logs every instanced scatter component's density-scaling flag and instance counts (-RideLogScatter).
	static void LogScatterCounts(UWorld* World);

private:
	void OnLevelAdded(ULevel* Level, UWorld* World);
	FDelegateHandle LevelAdded;
};
