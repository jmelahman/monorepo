// Engine-side interface for sharing and subscribing to routes (.ai/steam-workshop.md).
// Backed by either Steam Workshop (when [Veloverse.Workshop] bEnabled=True or -RideWorkshop=1) or
// the local-folder stand-in (-RideFakeWorkshop=DIR). When disabled, no provider is registered,
// Steam is never started, and player builds show no sharing UI.
#pragma once

#include "CoreMinimal.h"
#include "SharedRoute.h"
#include "WorkshopRules.h"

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
	bool bNeedsLegalAgreement = false;
	bool bClearItemId = false; // true when an update found the item was deleted on Steam
};

class VELOVERSE_API IWorkshopProvider
{
public:
	virtual ~IWorkshopProvider() = default;
	virtual FString Name() const = 0;
	virtual bool IsAvailable() const { return true; }
	virtual FString UnavailableMessage() const { return FString(); }
	virtual void SetItemsChangedCallback(TFunction<void()> /*Callback*/) {}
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
inline constexpr const TCHAR* StartFromSteamMessage = TEXT("Start the game from Steam to share routes");

VELOVERSE_API bool IsEnabled();
VELOVERSE_API IWorkshopProvider* Provider();
VELOVERSE_API void SetProvider(TUniquePtr<IWorkshopProvider> NewProvider);
VELOVERSE_API void InitFromCommandLine();
VELOVERSE_API void Reset();
// Creates the Steam Workshop provider (implemented in SteamWorkshopProvider.cpp).
TUniquePtr<IWorkshopProvider> MakeSteamProvider();
} // namespace VeloverseWorkshop
