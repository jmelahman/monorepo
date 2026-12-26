#include "WorkshopProvider.h"

#include "Misc/CommandLine.h"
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

class FFakeWorkshopProvider final : public IWorkshopProvider
{
public:
	explicit FFakeWorkshopProvider(FString InDir) : Store(ToPath(InDir)), Dir(MoveTemp(InDir)) {}

	virtual FString Name() const override { return TEXT("Local folder"); }

	virtual bool ListItems(TArray<FWorkshopItem>& OutItems) const override
	{
		OutItems.Reset();
		for (const Veloverse::SharedRouteStore::FItem& Item : Store.List())
		{
			FWorkshopItem Entry;
			Entry.Id = FromUtf8(Item.Id);
			Entry.Title = FromUtf8(Item.Title);
			const std::string FolderUtf8 = Item.Folder.u8string().empty()
			                                   ? std::string()
			                                   : std::string(reinterpret_cast<const char*>(Item.Folder.u8string().data()),
			                                                 Item.Folder.u8string().size());
			Entry.Folder = FromUtf8(FolderUtf8);
			OutItems.Add(MoveTemp(Entry));
		}
		return true;
	}

	virtual void Publish(const FWorkshopPublishRequest& Request,
	                     TFunction<void(const FWorkshopPublishResult&)> Done) override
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
		if (Done)
		{
			Done(Result);
		}
	}

	virtual void OpenItemPage(const FString& ItemId) override
	{
		Store.OpenItemPage(TCHAR_TO_UTF8(*ItemId));
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop open item page: %s"), *ItemId);
	}

	virtual void Browse() override
	{
		Store.Browse();
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop browse"));
	}

	virtual bool Unsubscribe(const FString& ItemId) override
	{
		const bool bOk = Store.Unsubscribe(TCHAR_TO_UTF8(*ItemId));
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop unsubscribe %s: %s"), *ItemId, bOk ? TEXT("ok") : TEXT("failed"));
		return bOk;
	}

private:
	Veloverse::SharedRouteStore::FLocalStore Store;
	FString Dir;
};

TUniquePtr<IWorkshopProvider> GProvider;
bool GbCommandLineChecked = false;
} // namespace

namespace VeloverseWorkshop
{
IWorkshopProvider* Provider() { return GProvider.Get(); }

void SetProvider(TUniquePtr<IWorkshopProvider> NewProvider)
{
	GProvider = MoveTemp(NewProvider);
	GbCommandLineChecked = true;
}

void InitFromCommandLine()
{
	if (GbCommandLineChecked)
	{
		return;
	}
	GbCommandLineChecked = true;
	FString Dir;
	if (FParse::Value(FCommandLine::Get(), TEXT("RideFakeWorkshop="), Dir) && !Dir.IsEmpty())
	{
		GProvider = MakeUnique<FFakeWorkshopProvider>(Dir);
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop stand-in active: %s"), *Dir);
	}
}

void Reset()
{
	GProvider.Reset();
	GbCommandLineChecked = false;
}
} // namespace VeloverseWorkshop
