// Real Steam Workshop provider backed by Valve's ISteamUGC through Unreal's SteamShared plugin.
// Only instantiated when [Veloverse.Workshop] bEnabled=True (or -RideWorkshop=1) and no
// -RideFakeWorkshop= stand-in is active. Never calls SteamAPI_RestartAppIfNecessary.
#include "WorkshopProvider.h"

#include "Containers/Ticker.h"
#include "HAL/FileManager.h"
#include "HAL/PlatformProcess.h"
#include "Misc/FileHelper.h"
#include "Misc/Guid.h"
#include "Misc/Paths.h"
#include "Modules/ModuleManager.h"

#if PLATFORM_WINDOWS || PLATFORM_LINUX || PLATFORM_MAC
#include "SteamSharedModule.h"

THIRD_PARTY_INCLUDES_START
#include "steam/steam_api.h"
THIRD_PARTY_INCLUDES_END
#endif

namespace
{
#if PLATFORM_WINDOWS || PLATFORM_LINUX || PLATFORM_MAC

class FSteamWorkshopProvider final : public IWorkshopProvider
{
public:
	FSteamWorkshopProvider()
	{
		FSteamSharedModule* SteamShared = FModuleManager::Get().LoadModulePtr<FSteamSharedModule>(TEXT("SteamShared"));
		if (!SteamShared)
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: SteamShared plugin not available"));
			return;
		}
		SteamClient = SteamShared->ObtainSteamClientInstanceHandle();
		if (!SteamClient.IsValid() || !SteamClient->IsInitialized() || !SteamUGC() || !SteamUtils())
		{
			SteamClient.Reset();
			UE_LOG(LogTemp, Display, TEXT("RIDE workshop: %s"), VeloverseWorkshop::StartFromSteamMessage);
			return;
		}
		AppId = SteamUtils()->GetAppID();
		if (AppId == 0)
		{
			SteamClient.Reset();
			UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: Steam returned app id 0; disabling Workshop"));
			return;
		}
		bConnected = true;
		ItemInstalledCb.Register(this, &FSteamWorkshopProvider::OnItemInstalled);
		DownloadItemResultCb.Register(this, &FSteamWorkshopProvider::OnDownloadItemResult);
		SubscribedListChangedCb.Register(this, &FSteamWorkshopProvider::OnSubscribedListChanged);
		PublishedFileSubscribedCb.Register(this, &FSteamWorkshopProvider::OnPublishedFileSubscribed);
		PublishedFileUnsubscribedCb.Register(this, &FSteamWorkshopProvider::OnPublishedFileUnsubscribed);
		CallbackTicker = FTSTicker::GetCoreTicker().AddTicker(
		    FTickerDelegate::CreateLambda(
		        [this](float)
		        {
			        if (bConnected)
			        {
				        SteamAPI_RunCallbacks();
			        }
			        return bConnected;
		        }),
		    0.f);
		SyncDownloadsAndTitles();
	}

	virtual ~FSteamWorkshopProvider() override
	{
		bShuttingDown = true;
		if (CallbackTicker.IsValid())
		{
			FTSTicker::GetCoreTicker().RemoveTicker(CallbackTicker);
			CallbackTicker.Reset();
		}
		for (const TSharedPtr<FPublishJob>& Job : PublishJobs)
		{
			Job->CreateResult.Cancel();
			Job->UpdateResult.Cancel();
			CleanupStaging(Job->StagingDir);
		}
		PublishJobs.Reset();
		for (const TSharedPtr<FQueryJob>& Job : QueryJobs)
		{
			Job->QueryResult.Cancel();
			if (bConnected && SteamUGC() && Job->Handle != k_UGCQueryHandleInvalid)
			{
				SteamUGC()->ReleaseQueryUGCRequest(Job->Handle);
				Job->Handle = k_UGCQueryHandleInvalid;
			}
		}
		QueryJobs.Reset();
		for (const TSharedPtr<FUnsubJob>& Job : UnsubJobs)
		{
			Job->Result.Cancel();
		}
		UnsubJobs.Reset();
		if (bConnected)
		{
			ItemInstalledCb.Unregister();
			DownloadItemResultCb.Unregister();
			SubscribedListChangedCb.Unregister();
			PublishedFileSubscribedCb.Unregister();
			PublishedFileUnsubscribedCb.Unregister();
			bConnected = false;
		}
		SteamClient.Reset();
	}

	virtual FString Name() const override { return TEXT("Steam Workshop"); }

	virtual bool IsAvailable() const override { return bConnected; }

	virtual FString UnavailableMessage() const override
	{
		return bConnected ? FString() : FString(VeloverseWorkshop::StartFromSteamMessage);
	}

	virtual void SetItemsChangedCallback(TFunction<void()> Callback) override
	{
		OnItemsChanged = MoveTemp(Callback);
	}

	virtual bool ListItems(TArray<FWorkshopItem>& OutItems) const override
	{
		OutItems.Reset();
		if (!bConnected || !SteamUGC())
		{
			return false;
		}
		const TArray<uint64> Ids = CollectItemIds();
		for (const uint64 Id : Ids)
		{
			if (static_cast<std::size_t>(OutItems.Num()) >= Veloverse::WorkshopRules::MaxListedItems)
			{
				break;
			}
			const uint32 State = SteamUGC()->GetItemState(static_cast<PublishedFileId_t>(Id));
			if (!Veloverse::WorkshopRules::ShouldListItem(State, UnsubscribedThisSession.Contains(Id)))
			{
				continue;
			}
			uint64 SizeOnDisk = 0;
			char FolderBuf[4096] = {};
			uint32 Timestamp = 0;
			if (!SteamUGC()->GetItemInstallInfo(static_cast<PublishedFileId_t>(Id), &SizeOnDisk, FolderBuf,
			                                    sizeof(FolderBuf), &Timestamp))
			{
				continue;
			}
			FWorkshopItem Entry;
			Entry.Id = FString::Printf(TEXT("%llu"), static_cast<unsigned long long>(Id));
			if (const FString* CachedTitle = TitleCache.Find(Id))
			{
				Entry.Title = *CachedTitle;
			}
			Entry.Folder = UTF8_TO_TCHAR(FolderBuf);
			if (!Entry.Folder.IsEmpty())
			{
				OutItems.Add(MoveTemp(Entry));
			}
		}
		return true;
	}

	virtual void Publish(const FWorkshopPublishRequest& Request,
	                     TFunction<void(const FWorkshopPublishResult&)> Done) override
	{
		auto FailNow = [&Done](const FString& Error, const FString& ItemId = FString(), bool bNeedsLegal = false)
		{
			if (Done)
			{
				FWorkshopPublishResult Result;
				Result.bOk = false;
				Result.ItemId = ItemId;
				Result.Error = Error;
				Result.bNeedsLegalAgreement = bNeedsLegal;
				Done(Result);
			}
		};
		if (!bConnected || !SteamUGC())
		{
			FailNow(VeloverseWorkshop::StartFromSteamMessage);
			return;
		}
		const std::string CleanTitleUtf8 = Veloverse::SharedRoute::CleanName(TCHAR_TO_UTF8(*Request.Title));
		if (CleanTitleUtf8.empty())
		{
			FailNow(TEXT("Enter a name for this route."));
			return;
		}
		const std::string RouteJson = Veloverse::SharedRoute::Write(Request.File);
		if (RouteJson.empty())
		{
			FailNow(TEXT("This route can't be shared right now."));
			return;
		}
		std::uint64_t ExistingId = 0;
		const bool bWasUpdate = !Request.ExistingId.IsEmpty();
		if (bWasUpdate && !Veloverse::WorkshopRules::ParseItemId(TCHAR_TO_UTF8(*Request.ExistingId), ExistingId))
		{
			FailNow(TEXT("Couldn't read the existing Workshop item id."));
			return;
		}

		// Stage ONLY route.json inside content/ so no stray files are ever uploaded.
		const FString StagingDir =
		    FPaths::ProjectSavedDir() / TEXT("WorkshopStaging") / FGuid::NewGuid().ToString(EGuidFormats::Digits);
		const FString ContentDir = StagingDir / TEXT("content");
		const FString RoutePath = ContentDir / TEXT("route.json");
		IFileManager& Files = IFileManager::Get();
		if (!Files.MakeDirectory(*ContentDir, true) ||
		    !FFileHelper::SaveArrayToFile(
		        TArrayView<const uint8>(reinterpret_cast<const uint8*>(RouteJson.data()),
		                                static_cast<int32>(RouteJson.size())),
		        *RoutePath))
		{
			CleanupStaging(StagingDir);
			FailNow(TEXT("Couldn't prepare this route file for upload."));
			return;
		}
		FString PreviewPath;
		if (Request.PreviewPng.Num() > 0)
		{
			if (static_cast<std::size_t>(Request.PreviewPng.Num()) <= Veloverse::WorkshopRules::MaxPreviewBytes)
			{
				const FString Candidate = StagingDir / TEXT("preview.png");
				if (FFileHelper::SaveArrayToFile(Request.PreviewPng, *Candidate))
				{
					PreviewPath = FPaths::ConvertRelativePathToFull(Candidate);
				}
				else
				{
					UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: failed to write preview picture; uploading without it"));
				}
			}
			else
			{
				UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: preview picture is %d bytes (limit 1 MB); uploading without it"),
				       Request.PreviewPng.Num());
			}
		}

		TSharedPtr<FPublishJob> Job = MakeShared<FPublishJob>();
		Job->Owner = this;
		Job->Title = UTF8_TO_TCHAR(CleanTitleUtf8.c_str());
		Job->StagingDir = StagingDir;
		Job->ContentDir = FPaths::ConvertRelativePathToFull(ContentDir);
		Job->PreviewPath = PreviewPath;
		Job->bWasUpdate = bWasUpdate;
		Job->ItemId = ExistingId;
		Job->Done = MoveTemp(Done);
		PublishJobs.Add(Job);

		if (bWasUpdate)
		{
			StartSubmitUpdate(Job);
		}
		else
		{
			const SteamAPICall_t Call = SteamUGC()->CreateItem(static_cast<AppId_t>(AppId), k_EWorkshopFileTypeCommunity);
			if (Call == k_uAPICallInvalid)
			{
				FinishPublish(Job, false, TEXT("Steam couldn't start sharing this route."));
				return;
			}
			UE_LOG(LogTemp, Display, TEXT("RIDE workshop: CreateItem started for '%s'"), *Job->Title);
			Job->CreateResult.Set(Call, Job.Get(), &FPublishJob::OnCreateItem);
		}
	}

	virtual void OpenItemPage(const FString& ItemId) override
	{
		std::uint64_t Parsed = 0;
		if (ItemId.IsEmpty())
		{
			OpenUrl(VeloverseWorkshop::TermsUrl);
			return;
		}
		if (!Veloverse::WorkshopRules::ParseItemId(TCHAR_TO_UTF8(*ItemId), Parsed))
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: ignoring invalid item id '%s'"), *ItemId);
			return;
		}
		const std::string UrlUtf8 = Veloverse::WorkshopRules::ItemUrl(Parsed);
		OpenUrl(UTF8_TO_TCHAR(UrlUtf8.c_str()));
	}

	virtual void Browse() override
	{
		if (!bConnected)
		{
			UE_LOG(LogTemp, Display, TEXT("RIDE workshop browse unavailable: %s"),
			       VeloverseWorkshop::StartFromSteamMessage);
			return;
		}
		const std::string UrlUtf8 = Veloverse::WorkshopRules::BrowseUrl(AppId);
		OpenUrl(UTF8_TO_TCHAR(UrlUtf8.c_str()));
	}

	virtual bool Unsubscribe(const FString& ItemId) override
	{
		if (!bConnected || !SteamUGC())
		{
			return false;
		}
		std::uint64_t Parsed = 0;
		if (!Veloverse::WorkshopRules::ParseItemId(TCHAR_TO_UTF8(*ItemId), Parsed))
		{
			return false;
		}
		const SteamAPICall_t Call = SteamUGC()->UnsubscribeItem(static_cast<PublishedFileId_t>(Parsed));
		if (Call == k_uAPICallInvalid)
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: UnsubscribeItem failed to start for %llu"),
			       static_cast<unsigned long long>(Parsed));
			return false;
		}
		TSharedPtr<FUnsubJob> Job = MakeShared<FUnsubJob>();
		Job->Owner = this;
		Job->ItemId = static_cast<uint64>(Parsed);
		UnsubscribedThisSession.Add(static_cast<uint64>(Parsed), Veloverse::WorkshopRules::EUnsubscribeState::Pending);
		TitleCache.Remove(static_cast<uint64>(Parsed));
		RequestedDownloads.Remove(static_cast<uint64>(Parsed));
		UnsubJobs.Add(Job);
		Job->Result.Set(Call, Job.Get(), &FUnsubJob::OnUnsubscribed);
		return true;
	}

private:
	struct FPublishJob
	{
		FSteamWorkshopProvider* Owner = nullptr;
		FString Title;
		FString StagingDir;
		FString ContentDir;
		FString PreviewPath;
		bool bWasUpdate = false;
		bool bNeedsLegalAgreement = false;
		bool bClearItemId = false;
		uint64 ItemId = 0;
		TFunction<void(const FWorkshopPublishResult&)> Done;
		CCallResult<FPublishJob, CreateItemResult_t> CreateResult;
		CCallResult<FPublishJob, SubmitItemUpdateResult_t> UpdateResult;

		void OnCreateItem(CreateItemResult_t* Result, bool bIOFailure)
		{
			if (Owner && !Owner->bShuttingDown)
			{
				Owner->HandleCreateItem(this, Result, bIOFailure);
			}
		}

		void OnSubmitUpdate(SubmitItemUpdateResult_t* Result, bool bIOFailure)
		{
			if (Owner && !Owner->bShuttingDown)
			{
				Owner->HandleSubmitUpdate(this, Result, bIOFailure);
			}
		}
	};

	struct FQueryJob
	{
		FSteamWorkshopProvider* Owner = nullptr;
		UGCQueryHandle_t Handle = k_UGCQueryHandleInvalid;
		CCallResult<FQueryJob, SteamUGCQueryCompleted_t> QueryResult;

		void OnQueryCompleted(SteamUGCQueryCompleted_t* Result, bool bIOFailure)
		{
			if (Owner && !Owner->bShuttingDown)
			{
				Owner->HandleQueryCompleted(this, Result, bIOFailure);
			}
		}
	};

	struct FUnsubJob
	{
		FSteamWorkshopProvider* Owner = nullptr;
		uint64 ItemId = 0;
		CCallResult<FUnsubJob, RemoteStorageUnsubscribePublishedFileResult_t> Result;

		void OnUnsubscribed(RemoteStorageUnsubscribePublishedFileResult_t* Param, bool bIOFailure)
		{
			if (Owner && !Owner->bShuttingDown)
			{
				Owner->HandleUnsubscribed(this, Param, bIOFailure);
			}
		}
	};

	static void CleanupStaging(const FString& Dir)
	{
		if (!Dir.IsEmpty())
		{
			IFileManager::Get().DeleteDirectory(*Dir, false, true);
		}
	}

	static FString PlainSteamError(int Code)
	{
		return UTF8_TO_TCHAR(Veloverse::WorkshopRules::PlainSteamError(Code));
	}

	void OpenUrl(const FString& Url) const
	{
		if (bConnected && SteamFriends() && SteamUtils() && SteamUtils()->IsOverlayEnabled())
		{
			SteamFriends()->ActivateGameOverlayToWebPage(TCHAR_TO_UTF8(*Url));
			return;
		}
		FPlatformProcess::LaunchURL(*Url, nullptr, nullptr);
	}

	TArray<uint64> CollectItemIds() const
	{
		TArray<uint64> Ids;
		TSet<uint64> Seen;
		auto Append = [&](const TArray<PublishedFileId_t>& Raw)
		{
			for (const PublishedFileId_t Pid : Raw)
			{
				const uint64 Id = static_cast<uint64>(Pid);
				if (Id != 0 && !Seen.Contains(Id))
				{
					Seen.Add(Id);
					Ids.Add(Id);
				}
			}
		};
		const uint32 NumSub = SteamUGC()->GetNumSubscribedItems();
		if (NumSub > 0)
		{
			TArray<PublishedFileId_t> SubIds;
			SubIds.SetNumUninitialized(static_cast<int32>(FMath::Min<uint32>(NumSub, 512)));
			const uint32 Got = SteamUGC()->GetSubscribedItems(SubIds.GetData(), static_cast<uint32>(SubIds.Num()));
			SubIds.SetNum(static_cast<int32>(Got));
			Append(SubIds);
		}
		return Ids;
	}

	void ReconcileUnsubscribed()
	{
		if (!bConnected || !SteamUGC())
		{
			return;
		}
		TArray<uint64> ToClear;
		for (auto& Pair : UnsubscribedThisSession)
		{
			const uint32 State = SteamUGC()->GetItemState(static_cast<PublishedFileId_t>(Pair.Key));
			const bool bSub = (State & Veloverse::WorkshopRules::ItemStateSubscribed) != 0;
			if (Veloverse::WorkshopRules::ShouldClearUnsubscribed(Pair.Value, false, false, bSub))
			{
				ToClear.Add(Pair.Key);
			}
		}
		for (const uint64 Id : ToClear)
		{
			UnsubscribedThisSession.Remove(Id);
			RequestedDownloads.Remove(Id);
			UE_LOG(LogTemp, Display, TEXT("RIDE workshop: item %llu re-subscribed; showing again"),
			       static_cast<unsigned long long>(Id));
		}
	}

	void SyncDownloadsAndTitles()
	{
		if (!bConnected || !SteamUGC())
		{
			return;
		}
		ReconcileUnsubscribed();
		const TArray<uint64> Ids = CollectItemIds();
		TArray<PublishedFileId_t> NeedTitles;
		for (const uint64 Id : Ids)
		{
			const bool bUnsub = UnsubscribedThisSession.Contains(Id);
			const uint32 State = SteamUGC()->GetItemState(static_cast<PublishedFileId_t>(Id));
			if (Veloverse::WorkshopRules::NeedsDownload(State, bUnsub) && !RequestedDownloads.Contains(Id))
			{
				RequestedDownloads.Add(Id);
				SteamUGC()->DownloadItem(static_cast<PublishedFileId_t>(Id), false);
			}
			if (Veloverse::WorkshopRules::ShouldListItem(State, bUnsub) && !TitleCache.Contains(Id))
			{
				NeedTitles.Add(static_cast<PublishedFileId_t>(Id));
			}
		}
		// Valve's CreateQueryUGCDetailsRequest returns up to kNumUGCResultsPerPage (50) items per query.
		constexpr int32 BatchSize = 50;
		for (int32 Start = 0; Start < NeedTitles.Num(); Start += BatchSize)
		{
			const int32 Count = FMath::Min(BatchSize, NeedTitles.Num() - Start);
			const UGCQueryHandle_t Handle =
			    SteamUGC()->CreateQueryUGCDetailsRequest(NeedTitles.GetData() + Start, static_cast<uint32>(Count));
			if (Handle == k_UGCQueryHandleInvalid)
			{
				continue;
			}
			const SteamAPICall_t Call = SteamUGC()->SendQueryUGCRequest(Handle);
			if (Call == k_uAPICallInvalid)
			{
				SteamUGC()->ReleaseQueryUGCRequest(Handle);
				continue;
			}
			TSharedPtr<FQueryJob> Job = MakeShared<FQueryJob>();
			Job->Owner = this;
			Job->Handle = Handle;
			QueryJobs.Add(Job);
			Job->QueryResult.Set(Call, Job.Get(), &FQueryJob::OnQueryCompleted);
		}
	}

	TSharedPtr<FPublishJob> FindPublishJob(const FPublishJob* Raw) const
	{
		for (const TSharedPtr<FPublishJob>& Job : PublishJobs)
		{
			if (Job.Get() == Raw)
			{
				return Job;
			}
		}
		return nullptr;
	}

	void StartSubmitUpdate(const TSharedPtr<FPublishJob>& Job)
	{
		const UGCUpdateHandle_t Handle =
		    SteamUGC()->StartItemUpdate(static_cast<AppId_t>(AppId), static_cast<PublishedFileId_t>(Job->ItemId));
		if (Handle == k_UGCUpdateHandleInvalid)
		{
			FinishPublish(Job, false, TEXT("Steam couldn't start updating this route."));
			return;
		}
		SteamUGC()->SetItemTitle(Handle, TCHAR_TO_UTF8(*Job->Title));
		SteamUGC()->SetItemContent(Handle, TCHAR_TO_UTF8(*Job->ContentDir));
		if (!Job->bWasUpdate)
		{
			// Keep an existing item's visibility unchanged on update; new items default to Public
			// (Steam still hides them under Developers & Testers until Workshop is opened).
			SteamUGC()->SetItemVisibility(Handle, k_ERemoteStoragePublishedFileVisibilityPublic);
		}
		if (!Job->PreviewPath.IsEmpty())
		{
			SteamUGC()->SetItemPreview(Handle, TCHAR_TO_UTF8(*Job->PreviewPath));
		}
		const SteamAPICall_t Call =
		    SteamUGC()->SubmitItemUpdate(Handle, Job->bWasUpdate ? "Updated route" : "Shared route");
		if (Call == k_uAPICallInvalid)
		{
			FinishPublish(Job, false, TEXT("Steam couldn't send this route update."));
			return;
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop: SubmitItemUpdate started for item %llu"),
		       static_cast<unsigned long long>(Job->ItemId));
		Job->UpdateResult.Set(Call, Job.Get(), &FPublishJob::OnSubmitUpdate);
	}

	void FinishPublish(const TSharedPtr<FPublishJob>& Job, bool bOk, const FString& Error)
	{
		CleanupStaging(Job->StagingDir);
		FWorkshopPublishResult Out;
		Out.bOk = bOk;
		Out.ItemId = Job->ItemId != 0 ? FString::Printf(TEXT("%llu"), static_cast<unsigned long long>(Job->ItemId))
		                               : FString();
		Out.Error = Error;
		Out.bNeedsLegalAgreement = Job->bNeedsLegalAgreement;
		Out.bClearItemId = Job->bClearItemId;
		if (bOk && Job->ItemId != 0)
		{
			TitleCache.Add(Job->ItemId, Job->Title);
		}
		TFunction<void(const FWorkshopPublishResult&)> DoneCopy = MoveTemp(Job->Done);
		PublishJobs.Remove(Job);
		if (DoneCopy)
		{
			DoneCopy(Out);
		}
	}

	void HandleCreateItem(FPublishJob* Raw, CreateItemResult_t* Result, bool bIOFailure)
	{
		TSharedPtr<FPublishJob> Job = FindPublishJob(Raw);
		if (!Job)
		{
			return;
		}
		if (bIOFailure || !Result)
		{
			FinishPublish(Job, false, TEXT("Couldn't reach Steam to create this route. Try again."));
			return;
		}
		if (Result->m_nPublishedFileId != 0)
		{
			Job->ItemId = static_cast<uint64>(Result->m_nPublishedFileId);
		}
		if (Result->m_bUserNeedsToAcceptWorkshopLegalAgreement)
		{
			Job->bNeedsLegalAgreement = true;
		}
		if (Result->m_eResult != k_EResultOK)
		{
			if (Veloverse::WorkshopRules::ShouldClearItemId(Job->bWasUpdate, static_cast<int>(Result->m_eResult)))
			{
				Job->bClearItemId = true;
				Job->ItemId = 0;
				UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: item deleted on Steam (EResult %d); clearing stored id"),
				       static_cast<int>(Result->m_eResult));
				FinishPublish(Job, false, UTF8_TO_TCHAR(Veloverse::WorkshopRules::DeletedItemMessage));
				return;
			}
			const FString Err = Job->bNeedsLegalAgreement
			                        ? UTF8_TO_TCHAR(Veloverse::WorkshopRules::LegalAgreementMessage)
			                        : PlainSteamError(static_cast<int>(Result->m_eResult));
			UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: CreateItem failed (EResult %d, legal=%d)"),
			       static_cast<int>(Result->m_eResult), Job->bNeedsLegalAgreement ? 1 : 0);
			FinishPublish(Job, false, Err);
			return;
		}
		StartSubmitUpdate(Job);
	}

	void HandleSubmitUpdate(FPublishJob* Raw, SubmitItemUpdateResult_t* Result, bool bIOFailure)
	{
		TSharedPtr<FPublishJob> Job = FindPublishJob(Raw);
		if (!Job)
		{
			return;
		}
		if (bIOFailure || !Result)
		{
			FinishPublish(Job, false, TEXT("Steam couldn't finish uploading this route. Try again."));
			return;
		}
		if (Result->m_bUserNeedsToAcceptWorkshopLegalAgreement)
		{
			Job->bNeedsLegalAgreement = true;
		}
		if (Result->m_eResult != k_EResultOK)
		{
			if (Veloverse::WorkshopRules::ShouldClearItemId(Job->bWasUpdate, static_cast<int>(Result->m_eResult)))
			{
				Job->bClearItemId = true;
				Job->ItemId = 0;
				UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: item deleted on Steam (EResult %d); clearing stored id"),
				       static_cast<int>(Result->m_eResult));
				FinishPublish(Job, false, UTF8_TO_TCHAR(Veloverse::WorkshopRules::DeletedItemMessage));
				return;
			}
			const FString Err = Job->bNeedsLegalAgreement
			                        ? UTF8_TO_TCHAR(Veloverse::WorkshopRules::LegalAgreementMessage)
			                        : PlainSteamError(static_cast<int>(Result->m_eResult));
			UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: SubmitItemUpdate failed for %llu (EResult %d, legal=%d)"),
			       static_cast<unsigned long long>(Job->ItemId), static_cast<int>(Result->m_eResult),
			       Job->bNeedsLegalAgreement ? 1 : 0);
			FinishPublish(Job, false, Err);
			return;
		}
		if (Job->bNeedsLegalAgreement)
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: item %llu requires Workshop Legal Agreement acceptance"),
			       static_cast<unsigned long long>(Job->ItemId));
			FinishPublish(Job, false, UTF8_TO_TCHAR(Veloverse::WorkshopRules::LegalAgreementMessage));
			return;
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop: item %llu published"),
		       static_cast<unsigned long long>(Job->ItemId));
		FinishPublish(Job, true, FString());
	}

	void HandleQueryCompleted(FQueryJob* Raw, SteamUGCQueryCompleted_t* Result, bool bIOFailure)
	{
		TSharedPtr<FQueryJob> Found;
		for (const TSharedPtr<FQueryJob>& Job : QueryJobs)
		{
			if (Job.Get() == Raw)
			{
				Found = Job;
				break;
			}
		}
		if (!Found)
		{
			return;
		}
		bool bChanged = false;
		if (!bIOFailure && Result && Result->m_eResult == k_EResultOK && SteamUGC())
		{
			for (uint32 I = 0; I < Result->m_unNumResultsReturned; ++I)
			{
				SteamUGCDetails_t Details = {};
				if (SteamUGC()->GetQueryUGCResult(Result->m_handle, I, &Details) && Details.m_eResult == k_EResultOK)
				{
					const uint64 Id = static_cast<uint64>(Details.m_nPublishedFileId);
					const FString NewTitle = UTF8_TO_TCHAR(Details.m_rgchTitle);
					const FString* Prev = TitleCache.Find(Id);
					if (!Prev || *Prev != NewTitle)
					{
						TitleCache.Add(Id, NewTitle);
						bChanged = true;
					}
				}
			}
		}
		else
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: title query failed (io=%d, EResult=%d)"), bIOFailure ? 1 : 0,
			       Result ? static_cast<int>(Result->m_eResult) : 0);
		}
		if (SteamUGC() && Found->Handle != k_UGCQueryHandleInvalid)
		{
			SteamUGC()->ReleaseQueryUGCRequest(Found->Handle);
			Found->Handle = k_UGCQueryHandleInvalid;
		}
		QueryJobs.Remove(Found);
		if (bChanged && OnItemsChanged)
		{
			OnItemsChanged();
		}
	}

	void HandleUnsubscribed(FUnsubJob* Raw, RemoteStorageUnsubscribePublishedFileResult_t* Param, bool bIOFailure)
	{
		TSharedPtr<FUnsubJob> Found;
		for (const TSharedPtr<FUnsubJob>& Job : UnsubJobs)
		{
			if (Job.Get() == Raw)
			{
				Found = Job;
				break;
			}
		}
		if (!Found)
		{
			return;
		}
		const bool bOk = !bIOFailure && Param && Param->m_eResult == k_EResultOK;
		const uint64 ItemId = Found->ItemId;
		UnsubJobs.Remove(Found);
		if (!bOk)
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: unsubscribe %llu failed (io=%d, EResult=%d)"),
			       static_cast<unsigned long long>(ItemId), bIOFailure ? 1 : 0,
			       Param ? static_cast<int>(Param->m_eResult) : 0);
			if (Veloverse::WorkshopRules::EUnsubscribeState* St = UnsubscribedThisSession.Find(ItemId))
			{
				if (Veloverse::WorkshopRules::ShouldClearUnsubscribed(*St, true, false, true))
				{
					UnsubscribedThisSession.Remove(ItemId);
					RequestedDownloads.Remove(ItemId);
					SyncDownloadsAndTitles();
					if (OnItemsChanged)
					{
						OnItemsChanged();
					}
				}
			}
			return;
		}
		if (Veloverse::WorkshopRules::EUnsubscribeState* St = UnsubscribedThisSession.Find(ItemId); St && SteamUGC())
		{
			const uint32 State = SteamUGC()->GetItemState(static_cast<PublishedFileId_t>(ItemId));
			const bool bSub = (State & Veloverse::WorkshopRules::ItemStateSubscribed) != 0;
			Veloverse::WorkshopRules::ShouldClearUnsubscribed(*St, false, false, bSub);
		}
		TitleCache.Remove(ItemId);
		RequestedDownloads.Remove(ItemId);
	}

	STEAM_CALLBACK_MANUAL(FSteamWorkshopProvider, OnItemInstalled, ItemInstalled_t, ItemInstalledCb)
	{
		if (!pParam || bShuttingDown || pParam->m_unAppID != AppId)
		{
			return;
		}
		const uint64 Id = static_cast<uint64>(pParam->m_nPublishedFileId);
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop: item installed %llu"), static_cast<unsigned long long>(Id));
		RequestedDownloads.Remove(Id);
		TitleCache.Remove(Id);
		SyncDownloadsAndTitles();
		if (OnItemsChanged)
		{
			OnItemsChanged();
		}
	}

	STEAM_CALLBACK_MANUAL(FSteamWorkshopProvider, OnDownloadItemResult, DownloadItemResult_t, DownloadItemResultCb)
	{
		if (!pParam || bShuttingDown || pParam->m_unAppID != AppId)
		{
			return;
		}
		const uint64 Id = static_cast<uint64>(pParam->m_nPublishedFileId);
		RequestedDownloads.Remove(Id);
		if (pParam->m_eResult != k_EResultOK)
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE workshop: download failed for %llu (EResult %d)"),
			       static_cast<unsigned long long>(Id), static_cast<int>(pParam->m_eResult));
			return;
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop: download finished %llu"), static_cast<unsigned long long>(Id));
		SyncDownloadsAndTitles();
		if (OnItemsChanged)
		{
			OnItemsChanged();
		}
	}

	STEAM_CALLBACK_MANUAL(FSteamWorkshopProvider, OnSubscribedListChanged, UserSubscribedItemsListChanged_t,
	                      SubscribedListChangedCb)
	{
		if (!pParam || bShuttingDown || pParam->m_nAppID != AppId)
		{
			return;
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop: subscriptions changed"));
		RequestedDownloads.Reset();
		SyncDownloadsAndTitles();
		if (OnItemsChanged)
		{
			OnItemsChanged();
		}
	}

	STEAM_CALLBACK_MANUAL(FSteamWorkshopProvider, OnPublishedFileSubscribed, RemoteStoragePublishedFileSubscribed_t,
	                      PublishedFileSubscribedCb)
	{
		if (!pParam || bShuttingDown || pParam->m_nAppID != AppId)
		{
			return;
		}
		const uint64 Id = static_cast<uint64>(pParam->m_nPublishedFileId);
		if (Veloverse::WorkshopRules::EUnsubscribeState* St = UnsubscribedThisSession.Find(Id))
		{
			if (Veloverse::WorkshopRules::ShouldClearUnsubscribed(*St, false, true, true))
			{
				UnsubscribedThisSession.Remove(Id);
				UE_LOG(LogTemp, Display, TEXT("RIDE workshop: item %llu subscribed again"),
				       static_cast<unsigned long long>(Id));
			}
		}
		RequestedDownloads.Remove(Id);
		SyncDownloadsAndTitles();
		if (OnItemsChanged)
		{
			OnItemsChanged();
		}
	}

	STEAM_CALLBACK_MANUAL(FSteamWorkshopProvider, OnPublishedFileUnsubscribed, RemoteStoragePublishedFileUnsubscribed_t,
	                      PublishedFileUnsubscribedCb)
	{
		if (!pParam || bShuttingDown || pParam->m_nAppID != AppId)
		{
			return;
		}
		const uint64 Id = static_cast<uint64>(pParam->m_nPublishedFileId);
		if (Veloverse::WorkshopRules::EUnsubscribeState* St = UnsubscribedThisSession.Find(Id))
		{
			Veloverse::WorkshopRules::ShouldClearUnsubscribed(*St, false, false, false);
		}
		TitleCache.Remove(Id);
		RequestedDownloads.Remove(Id);
		if (OnItemsChanged)
		{
			OnItemsChanged();
		}
	}

	TSharedPtr<FSteamClientInstanceHandler> SteamClient;
	uint32 AppId = 0;
	bool bConnected = false;
	bool bShuttingDown = false;
	FTSTicker::FDelegateHandle CallbackTicker;
	TMap<uint64, FString> TitleCache;
	TSet<uint64> RequestedDownloads;
	TMap<uint64, Veloverse::WorkshopRules::EUnsubscribeState> UnsubscribedThisSession;
	TArray<TSharedPtr<FPublishJob>> PublishJobs;
	TArray<TSharedPtr<FQueryJob>> QueryJobs;
	TArray<TSharedPtr<FUnsubJob>> UnsubJobs;
	TFunction<void()> OnItemsChanged;
};

#else

class FSteamWorkshopProvider final : public IWorkshopProvider
{
public:
	virtual FString Name() const override { return TEXT("Steam Workshop"); }
	virtual bool IsAvailable() const override { return false; }
	virtual FString UnavailableMessage() const override { return VeloverseWorkshop::StartFromSteamMessage; }
	virtual bool ListItems(TArray<FWorkshopItem>& OutItems) const override
	{
		OutItems.Reset();
		return false;
	}
	virtual void Publish(const FWorkshopPublishRequest&, TFunction<void(const FWorkshopPublishResult&)> Done) override
	{
		if (Done)
		{
			Done({false, FString(), VeloverseWorkshop::StartFromSteamMessage, false});
		}
	}
	virtual void OpenItemPage(const FString&) override {}
	virtual void Browse() override {}
	virtual bool Unsubscribe(const FString&) override { return false; }
};

#endif
} // namespace

namespace VeloverseWorkshop
{
TUniquePtr<IWorkshopProvider> MakeSteamProvider() { return MakeUnique<FSteamWorkshopProvider>(); }
} // namespace VeloverseWorkshop
