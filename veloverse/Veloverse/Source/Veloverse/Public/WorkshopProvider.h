// Engine-side interface for sharing and subscribing to routes (step 3 of .ai/steam-workshop.md).
// Step 2 will add the Steam Workshop implementation behind this same interface; for now only a
// developer flag (-RideFakeWorkshop=DIR) turns on the local-folder stand-in, so player builds see
// nothing unless a provider is registered.
#pragma once

#include "CoreMinimal.h"
#include "SharedRoute.h"

struct FWorkshopItem
{
	FString Id;
	FString Title;
	FString Folder;
};

struct FWorkshopPublishRequest
{
	FString ExistingId; // empty creates a new item; non-empty updates it
	FString Title;
	Veloverse::SharedRoute::FFile File;
	TArray<uint8> PreviewPng; // optional PNG preview drawn by the game
};

struct FWorkshopPublishResult
{
	bool bOk = false;
	FString ItemId;
	FString Error; // plain message for the rider when !bOk
};

class VELOVERSE_API IWorkshopProvider
{
public:
	virtual ~IWorkshopProvider() = default;
	virtual FString Name() const = 0;
	virtual bool ListItems(TArray<FWorkshopItem>& OutItems) const = 0;
	virtual void Publish(const FWorkshopPublishRequest& Request,
	                     TFunction<void(const FWorkshopPublishResult&)> Done) = 0;
	virtual void OpenItemPage(const FString& ItemId) = 0;
	virtual void Browse() = 0;
	virtual bool Unsubscribe(const FString& ItemId) = 0;
};

namespace VeloverseWorkshop
{
inline constexpr const TCHAR* TermsUrl = TEXT("https://steamcommunity.com/sharedfiles/workshoplegalagreement");

VELOVERSE_API IWorkshopProvider* Provider();
VELOVERSE_API void SetProvider(TUniquePtr<IWorkshopProvider> NewProvider);
VELOVERSE_API void InitFromCommandLine();
VELOVERSE_API void Reset();
} // namespace VeloverseWorkshop
