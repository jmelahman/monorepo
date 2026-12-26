#include "WorkshopProvider.h"

#include "Containers/Ticker.h"
#include "Misc/CommandLine.h"
#include "Misc/ConfigCacheIni.h"
#include "Misc/CoreDelegates.h"
#include "Misc/Parse.h"
#include "SharedRouteStore.h"

namespace
{
std::filesystem::path ToPath(const FString& Text)
{
	const FTCHARToUTF8 Utf8(*Text);
	return std::filesystem::path(
	    std::u8string_view(reinterpret_cast<const char8_t*>(Utf8.Get()), static_cast<std::size_t>(Utf8.Length())));
}

FString FromUtf8(const std::string& Text)
{
	return FString(UTF8_TO_TCHAR(Text.c_str()));
}

FWorkshopPublishResult RunStorePublish(const Veloverse::SharedRouteStore::FLocalStore& Store,
                                       const FWorkshopPublishRequest& Request, const FString& Dir)
{
	const std::string ExistingId = TCHAR_TO_UTF8(*Request.ExistingId);
	const std::string Title = TCHAR_TO_UTF8(*Request.Title);
	std::vector<std::uint8_t> Png;
	Png.reserve(static_cast<std::size_t>(Request.PreviewPng.Num()));
	Png.assign(Request.PreviewPng.GetData(), Request.PreviewPng.GetData() + Request.PreviewPng.Num());
	std::string OutId, OutError;
	FWorkshopPublishResult Result;
	Result.bOk = Store.Publish(ExistingId, Title, Request.File, Png, OutId, OutError);
	Result.ItemId = FromUtf8(OutId);
	Result.Error = FromUtf8(OutError);
	if (Result.bOk)
	{
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop publish %s: item %s (%s)"),
		       ExistingId.empty() ? TEXT("new") : TEXT("update"), *Result.ItemId, *Dir);
	}
	else
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE workshop publish failed: %s"), *Result.Error);
	}
	return Result;
}

class FFakeWorkshopProvider final : public IWorkshopProvider
{
public:
	FFakeWorkshopProvider(FString InDir, float InDelaySeconds = 0.f)
	    : Store(MakeShared<Veloverse::SharedRouteStore::FLocalStore>(ToPath(InDir)))
	    , Dir(MoveTemp(InDir))
	    , DelaySeconds(FMath::Clamp(InDelaySeconds, 0.f, 30.f))
	{
	}

	virtual FString Name() const override { return TEXT("Local folder"); }

	virtual bool ListItems(TArray<FWorkshopItem>& OutItems) const override
	{
		OutItems.Reset();
		for (const Veloverse::SharedRouteStore::FItem& Item : Store->List())
		{
			FWorkshopItem Entry;
			Entry.Id = FromUtf8(Item.Id);
			Entry.Title = FromUtf8(Item.Title);
			const std::u8string FolderU8 = Item.Folder.u8string();
			const std::string FolderUtf8(reinterpret_cast<const char*>(FolderU8.data()), FolderU8.size());
			Entry.Folder = FromUtf8(FolderUtf8);
			OutItems.Add(MoveTemp(Entry));
		}
		return true;
	}

	virtual void Publish(const FWorkshopPublishRequest& Request,
	                     TFunction<void(const FWorkshopPublishResult&)> Done) override
	{
		if (DelaySeconds <= 0.f)
		{
			const FWorkshopPublishResult Result = RunStorePublish(*Store, Request, Dir);
			if (Done)
			{
				Done(Result);
			}
			return;
		}
		TSharedRef<Veloverse::SharedRouteStore::FLocalStore> StoreRef = Store;
		FString DirCopy = Dir;
		FWorkshopPublishRequest RequestCopy = Request;
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop publish delayed %.2f s (%s)"), DelaySeconds,
		       RequestCopy.ExistingId.IsEmpty() ? TEXT("new") : TEXT("update"));
		FTSTicker::GetCoreTicker().AddTicker(
		    FTickerDelegate::CreateLambda([StoreRef, RequestCopy, DirCopy, Done](float)
		                                  {
			                                  const FWorkshopPublishResult Result =
			                                      RunStorePublish(*StoreRef, RequestCopy, DirCopy);
			                                  if (Done)
			                                  {
				                                  Done(Result);
			                                  }
			                                  return false;
		                                  }),
		    DelaySeconds);
	}

	virtual void OpenItemPage(const FString& ItemId) override
	{
		Store->OpenItemPage(TCHAR_TO_UTF8(*ItemId));
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop open item page: %s"), *ItemId);
	}

	virtual void Browse() override
	{
		Store->Browse();
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop browse"));
	}

	virtual bool Unsubscribe(const FString& ItemId) override
	{
		const bool bOk = Store->Unsubscribe(TCHAR_TO_UTF8(*ItemId));
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop unsubscribe %s: %s"), *ItemId, bOk ? TEXT("ok") : TEXT("failed"));
		return bOk;
	}

private:
	TSharedRef<Veloverse::SharedRouteStore::FLocalStore> Store;
	FString Dir;
	float DelaySeconds = 0.f;
};

TUniquePtr<IWorkshopProvider> GProvider;
bool GbCommandLineChecked = false;
bool GbExitHookRegistered = false;
} // namespace

namespace VeloverseWorkshop
{
bool IsEnabled()
{
	FString Override;
	if (FParse::Value(FCommandLine::Get(), TEXT("RideWorkshop="), Override))
	{
		return Override == TEXT("1") || Override.Equals(TEXT("true"), ESearchCase::IgnoreCase) ||
		       Override.Equals(TEXT("on"), ESearchCase::IgnoreCase);
	}
	if (FParse::Param(FCommandLine::Get(), TEXT("RideWorkshop")))
	{
		return true;
	}
	bool bEnabled = false;
	if (GConfig)
	{
		GConfig->GetBool(TEXT("Veloverse.Workshop"), TEXT("bEnabled"), bEnabled, GGameIni);
	}
	return bEnabled;
}

IWorkshopProvider* Provider() { return GProvider.Get(); }

void SetProvider(TUniquePtr<IWorkshopProvider> NewProvider)
{
	GProvider = MoveTemp(NewProvider);
	GbCommandLineChecked = true;
}

void InitFromCommandLine()
{
	if (!GbExitHookRegistered)
	{
		GbExitHookRegistered = true;
		FCoreDelegates::OnPreExit.AddStatic(&Reset);
	}
	if (GbCommandLineChecked)
	{
		return;
	}
	GbCommandLineChecked = true;
	FString Dir;
	if (FParse::Value(FCommandLine::Get(), TEXT("RideFakeWorkshop="), Dir) && !Dir.IsEmpty())
	{
		float Delay = 0.f;
		FParse::Value(FCommandLine::Get(), TEXT("RideFakeWorkshopDelay="), Delay);
		GProvider = MakeUnique<FFakeWorkshopProvider>(Dir, Delay);
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop stand-in active: %s (delay %.2f s)"), *Dir,
		       FMath::Clamp(Delay, 0.f, 30.f));
		return;
	}
	if (!IsEnabled())
	{
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop: disabled (Steam not started)"));
		return;
	}
	GProvider = MakeSteamProvider();
	if (GProvider)
	{
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop: enabled (%s)"),
		       GProvider->IsAvailable() ? TEXT("Steam connected") : TEXT("Steam not running"));
	}
}

void Reset()
{
	GProvider.Reset();
	GbCommandLineChecked = false;
}
} // namespace VeloverseWorkshop
