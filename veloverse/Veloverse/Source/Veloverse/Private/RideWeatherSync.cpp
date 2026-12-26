#include "RideWeatherSync.h"

#include "Camera/PlayerCameraManager.h"
#include "Engine/World.h"
#include "GameFramework/PlayerController.h"
#include "MapDef.h"
#include "Materials/MaterialParameterCollection.h"
#include "Materials/MaterialParameterCollectionInstance.h"
#include "Misc/PackageName.h"
#include "RideTrack.h"

ARideWeatherSync::ARideWeatherSync()
{
	PrimaryActorTick.bCanEverTick = true;
	// After the sequence has moved the camera this frame.
	PrimaryActorTick.TickGroup = TG_PostUpdateWork;
}

void ARideWeatherSync::BeginPlay()
{
	Super::BeginPlay();
	const FString LevelPackage = GetWorld() ? UWorld::RemovePIEPrefix(GetWorld()->GetOutermost()->GetName()) : FString();
	const Veloverse::FMapDef* FoundMap = Veloverse::Maps::FindByLevel(TCHAR_TO_UTF8(*LevelPackage));
	if (FoundMap && FoundMap->TrackAsset && FoundMap->TrackAsset[0])
	{
		Track = LoadObject<URideTrack>(nullptr, UTF8_TO_TCHAR(FoundMap->TrackAsset));
	}
	if (!Track && !LevelPackage.IsEmpty())
	{
		const FString Folder = FPackageName::GetLongPackagePath(LevelPackage);
		Track = LoadObject<URideTrack>(nullptr, *(Folder + TEXT("/Ride/DA_RideTrack.DA_RideTrack")));
	}
	if (!Track)
	{
		Track = LoadObject<URideTrack>(nullptr, TEXT("/Game/Coast/Ride/DA_RideTrack.DA_RideTrack"));
	}
}

void ARideWeatherSync::Tick(float Dt)
{
	Super::Tick(Dt);
	const APlayerController* Player = GetWorld()->GetFirstPlayerController();
	if (!Track || !Track->Collection || !Player || !Player->PlayerCameraManager)
	{
		return;
	}
	const float Where = Track->Nearest(Player->PlayerCameraManager->GetCameraLocation());
	const FRideWeather W = Track->WeatherAt(Where / 100.f);
	if (UMaterialParameterCollectionInstance* Values = GetWorld()->GetParameterCollectionInstance(Track->Collection))
	{
		Values->SetScalarParameterValue(TEXT("Rain"), W.Rain);
		Values->SetScalarParameterValue(TEXT("Wet"), W.Wet);
	}
}
