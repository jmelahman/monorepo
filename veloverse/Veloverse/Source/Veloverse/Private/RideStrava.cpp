#include "RideStrava.h"

#include "RideRecord.h"

#include "Async/Async.h"
#include "Containers/Ticker.h"
#include "Dom/JsonObject.h"
#include "HAL/FileManager.h"
#include "HAL/PlatformProcess.h"
#include "HAL/PlatformTime.h"
#include "HttpModule.h"
#include "Interfaces/IHttpRequest.h"
#include "Interfaces/IHttpResponse.h"
#include "Misc/CoreDelegates.h"
#include "Misc/FileHelper.h"
#include "Misc/Paths.h"
#include "Serialization/JsonReader.h"
#include "Serialization/JsonSerializer.h"
#include "Serialization/JsonWriter.h"

#include <memory>

#if PLATFORM_WINDOWS
#include "Windows/AllowWindowsPlatformTypes.h"
#endif
THIRD_PARTY_INCLUDES_START
#include "StravaLocal.h"
THIRD_PARTY_INCLUDES_END
#if PLATFORM_WINDOWS
#include "Windows/HideWindowsPlatformTypes.h"
#endif

namespace Strava = Veloverse::Strava;

namespace
{
constexpr double ApprovalSeconds = 180.0;

std::string Utf8(const FString& S) { return std::string(TCHAR_TO_UTF8(*S)); }
FString Wide(const std::string& S) { return FString(UTF8_TO_TCHAR(S.c_str())); }
long long Now() { return FDateTime::UtcNow().ToUnixTimestamp(); }

FString ConfigFile() { return FRideProfile::Folder() / TEXT("strava.json"); }
FString StateFile(const FString& Ride) { return FPaths::ChangeExtension(Ride, TEXT("strava")); }

TSharedPtr<FJsonObject> ReadObject(const FString& File)
{
	FString Text;
	TSharedPtr<FJsonObject> Object;
	if (FFileHelper::LoadFileToString(Text, *File))
	{
		FJsonSerializer::Deserialize(TJsonReaderFactory<>::Create(Text), Object);
	}
	return Object;
}

FString ToText(const TSharedRef<FJsonObject>& Object)
{
	FString Text;
	FJsonSerializer::Serialize(Object, TJsonWriterFactory<>::Create(&Text));
	return Text;
}

// ---- strava.json ----------------------------------------------------------------------------------

// Re-read at most once a second: the menu asks every frame.
TSharedPtr<FJsonObject> ConfigCache;
double ConfigRead = -10.0;

TSharedRef<FJsonObject> Config()
{
	if (!ConfigCache || FPlatformTime::Seconds() - ConfigRead > 1.0)
	{
#if !PLATFORM_WINDOWS
		// A file made by hand may be open to others.
		chmod(TCHAR_TO_UTF8(*ConfigFile()), S_IRUSR | S_IWUSR);
#endif
		ConfigCache = ReadObject(ConfigFile());
		if (!ConfigCache)
		{
			ConfigCache = MakeShared<FJsonObject>();
		}
		ConfigRead = FPlatformTime::Seconds();
	}
	return ConfigCache.ToSharedRef();
}

bool SaveConfig(const TSharedRef<FJsonObject>& Object)
{
	IFileManager::Get().MakeDirectory(*FRideProfile::Folder(), true);
	ConfigCache = Object;
	ConfigRead = FPlatformTime::Seconds();
#if PLATFORM_WINDOWS
	const bool bOk = FFileHelper::SaveStringToFile(ToText(Object), *ConfigFile(), FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM);
#else
	const bool bOk = Strava::WritePrivateFile(Utf8(ConfigFile()), Utf8(ToText(Object)));
#endif
	if (!bOk)
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE couldn't save strava.json"));
	}
	return bOk;
}

Strava::FAccount Tokens()
{
	const TSharedRef<FJsonObject> O = Config();
	auto Field = [&O](const TCHAR* Name)
	{
		FString Value;
		O->TryGetStringField(Name, Value);
		return Utf8(Value);
	};
	Strava::FAccount A{Field(TEXT("client_id")), Field(TEXT("client_secret")), Field(TEXT("access_token")),
	                   Field(TEXT("refresh_token")), 0};
	double Expires = 0.0;
	if (O->TryGetNumberField(TEXT("expires_at"), Expires))
	{
		A.ExpiresAt = static_cast<long long>(Expires);
	}
	return A;
}

bool SaveTokens(const Strava::FAccount& A)
{
	const TSharedRef<FJsonObject> O = Config();
	O->SetStringField(TEXT("access_token"), Wide(A.AccessToken));
	O->SetStringField(TEXT("refresh_token"), Wide(A.RefreshToken));
	O->SetNumberField(TEXT("expires_at"), static_cast<double>(A.ExpiresAt));
	return SaveConfig(O);
}

void RemoveTokens(const TSharedRef<FJsonObject>& O)
{
	for (const TCHAR* Field : {TEXT("access_token"), TEXT("refresh_token"), TEXT("expires_at"), TEXT("auto_upload")})
	{
		O->RemoveField(Field);
	}
}

// ---- Sending --------------------------------------------------------------------------------------

void Post(const Strava::FRequest& Request, TFunction<void(const Strava::FResponse&)> OnDone)
{
	TSharedRef<IHttpRequest, ESPMode::ThreadSafe> Http = FHttpModule::Get().CreateRequest();
	Http->SetURL(Wide(Request.Url));
	Http->SetVerb(Wide(Request.Verb));
	Http->SetTimeout(30.f);
	if (!Request.Authorization.empty())
	{
		Http->SetHeader(TEXT("Authorization"), Wide(Request.Authorization));
	}
	if (!Request.ContentType.empty())
	{
		Http->SetHeader(TEXT("Content-Type"), Wide(Request.ContentType));
		Http->SetContent(TArray<uint8>(reinterpret_cast<const uint8*>(Request.Body.data()), static_cast<int32>(Request.Body.size())));
	}
	Http->OnProcessRequestComplete().BindLambda(
	    [OnDone = MoveTemp(OnDone)](FHttpRequestPtr, FHttpResponsePtr Response, bool bConnected)
	    {
		    Strava::FResponse Reply;
		    if (bConnected && Response.IsValid())
		    {
			    Reply = {Response->GetResponseCode(), Utf8(Response->GetContentAsString())};
		    }
		    OnDone(Reply);
	    });
	Http->ProcessRequest();
}

void Send(const Strava::FRequest& Request, TFunction<void(const Strava::FResponse&)> OnDone)
{
	if (Request.Delay <= 0.0)
	{
		Post(Request, MoveTemp(OnDone));
		return;
	}
	FTSTicker::GetCoreTicker().AddTicker(FTickerDelegate::CreateLambda(
	                                         [Request, OnDone = MoveTemp(OnDone)](float)
	                                         {
		                                         Post(Request, OnDone);
		                                         return false;
	                                         }),
	                                     static_cast<float>(Request.Delay));
}

// ---- Connecting -----------------------------------------------------------------------------------

FString LastMessage;
FString Link;
std::shared_ptr<std::atomic<bool>> Waiting; // the listener's cancel flag, while one waits
uint32 Generation = 0; // bumped by disconnecting, so replies to what came before are dropped

void StopWaiting()
{
	if (Waiting)
	{
		*Waiting = true;
		Waiting.reset();
	}
	Link.Reset();
}

void Approved(const Strava::FCallback& Callback)
{
	StopWaiting();
	switch (Callback.Kind)
	{
	case Strava::ECallback::Code: break;
	case Strava::ECallback::Denied: LastMessage = TEXT("You cancelled on Strava's page."); return;
	case Strava::ECallback::MissingScope: LastMessage = TEXT("Uploading wasn't allowed. Connect again and leave its box ticked."); return;
	case Strava::ECallback::BadState: LastMessage = TEXT("The reply didn't match this attempt. Connect again."); return;
	default: LastMessage = TEXT("No reply from Strava in time. Connect again."); return;
	}
	LastMessage = TEXT("Connecting...");
	Strava::FAccount A = Tokens();
	const uint32 Mine = Generation;
	Send(Strava::FormPost(std::string(Strava::Site) + "/oauth/token", Strava::CodeForm(A.ClientId, A.ClientSecret, Callback.Code)),
	     [A, Mine](const Strava::FResponse& Reply) mutable
	     {
		     if (Mine != Generation)
		     {
			     return;
		     }
		     A.RefreshToken.clear();
		     if (Reply.Status != 200 || !Strava::ReadTokens(Reply.Body, A))
		     {
			     LastMessage = Reply.Status == 0 ? TEXT("Couldn't reach Strava. Connect again.")
			                                     : TEXT("Strava refused the sign-in. Check the client ID and secret.");
			     return;
		     }
		     LastMessage = SaveTokens(A) ? TEXT("Connected.") : TEXT("Couldn't save strava.json.");
	     });
}

// ---- Uploading ------------------------------------------------------------------------------------

struct FQueued
{
	FString Ride;
	bool bFresh = false;
};
TArray<FQueued> Queue; // rides' .json files; the first is uploading
TMap<FString, FRideStrava::FRideState> States;

FRideStrava::ERide ParseState(const std::string& Name)
{
	return Name == "uploaded"     ? FRideStrava::ERide::Uploaded
	       : Name == "processing" ? FRideStrava::ERide::Processing
	                              : FRideStrava::ERide::Failed;
}

Strava::FState ReadRideState(const FString& Ride)
{
	Strava::FState Out;
	if (const TSharedPtr<FJsonObject> O = ReadObject(StateFile(Ride)))
	{
		FString Name, Message, ActivityId, UploadId;
		O->TryGetStringField(TEXT("state"), Name);
		O->TryGetStringField(TEXT("message"), Message);
		O->TryGetStringField(TEXT("activity_id"), ActivityId);
		O->TryGetStringField(TEXT("upload_id"), UploadId);
		Out = {Utf8(Name), Utf8(Message), Utf8(ActivityId), Utf8(UploadId)};
	}
	return Out;
}

bool IsQueued(const FString& Ride)
{
	return Queue.ContainsByPredicate([&Ride](const FQueued& Item) { return Item.Ride == Ride; });
}

const TCHAR* StateName(FRideStrava::ERide State)
{
	switch (State)
	{
	case FRideStrava::ERide::Uploaded: return TEXT("uploaded");
	case FRideStrava::ERide::Processing: return TEXT("processing");
	default: return TEXT("failed");
	}
}

void Record(const FString& Ride, FRideStrava::ERide State, const FString& Message, const std::string& ActivityId,
            const std::string& UploadId)
{
	TSharedRef<FJsonObject> O = MakeShared<FJsonObject>();
	O->SetStringField(TEXT("state"), StateName(State));
	O->SetStringField(TEXT("message"), Message);
	O->SetStringField(TEXT("activity_id"), Wide(ActivityId));
	O->SetStringField(TEXT("upload_id"), Wide(UploadId));
	FFileHelper::SaveStringToFile(ToText(O), *StateFile(Ride), FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM);
	States.Remove(Ride);
}

void Pump();

void FinishFirst()
{
	Queue.RemoveAt(0);
	Pump();
}

void Step(const std::shared_ptr<Strava::FUpload>& Flow, const Strava::FRequest& Request, uint32 Mine,
          const Strava::FState& Prior)
{
	Send(Request,
	     [Flow, Mine, Prior](const Strava::FResponse& Reply)
	     {
		     if (Mine != Generation)
		     {
			     return;
		     }
		     Strava::FRequest Next;
		     const bool bMore = Flow->Next(Reply, Now(), Next);
		     // Saved at once: a rotated refresh token leaves the old one useless.
		     if (Flow->TakeNewTokens())
		     {
			     SaveTokens(Flow->Tokens());
		     }
		     if (bMore)
		     {
			     Step(Flow, Next, Mine, Prior);
			     return;
		     }
		     const Strava::FState Saved = Strava::NextState(Prior, Flow->Outcome());
		     UE_LOG(LogTemp, Display, TEXT("RIDE strava upload: %s"), *Wide(Saved.Message));
		     Record(Queue[0].Ride, ParseState(Saved.State), Wide(Saved.Message), Saved.ActivityId, Saved.UploadId);
		     FinishFirst();
	     });
}

void Pump()
{
	if (Queue.IsEmpty())
	{
		return;
	}
	const FString Ride = Queue[0].Ride;
	const bool bFresh = Queue[0].bFresh;
	const Strava::FState Prior = ReadRideState(Ride);
	const FString FitPath = FPaths::ChangeExtension(Ride, TEXT("fit"));
	TArray<uint8> Bytes;
	if (!FFileHelper::LoadFileToArray(Bytes, *FitPath, FILEREAD_Silent) || Bytes.Num() == 0)
	{
		Record(Ride, FRideStrava::ERide::Failed, TEXT("No .fit file found for this ride."), Prior.ActivityId, "");
		FinishFirst();
		return;
	}
	const std::string ResumeId = Strava::ResumeIdFor(Prior, bFresh);
	// What stays if the game closes before Strava answers.
	// The route as the ride's file keeps it, not as the review shows it.
	FString Route;
	if (const TSharedPtr<FJsonObject> Saved = ReadObject(Ride))
	{
		Saved->TryGetStringField(TEXT("route"), Route);
	}
	Record(Ride, FRideStrava::ERide::Failed, TEXT("The upload was interrupted."), Prior.ActivityId, ResumeId);
	const std::shared_ptr<Strava::FUpload> Flow = std::make_shared<Strava::FUpload>(
	    Strava::Site, Tokens(), Utf8(Route), Utf8(FPaths::GetCleanFilename(FitPath)),
	    std::vector<uint8_t>(Bytes.GetData(), Bytes.GetData() + Bytes.Num()), ResumeId);
	Step(Flow, Flow->Start(Now()), Generation, Prior);
}

void DropUploads()
{
	++Generation;
	Queue.Reset();
}
} // namespace

FRideStrava::FAccountState FRideStrava::Account()
{
	const Strava::FAccount A = Tokens();
	FAccountState Out;
	Out.ClientId = Wide(A.ClientId);
	Out.bHasApp = !A.ClientId.empty() && !A.ClientSecret.empty();
	Out.bConnected = Strava::ChooseAuth(A.AccessToken, A.ClientId, A.ClientSecret, A.RefreshToken) != Strava::EAuth::Browser;
	Config()->TryGetBoolField(TEXT("auto_upload"), Out.bAutoUpload);
	return Out;
}

void FRideStrava::Connect(const FString& ClientId, const FString& ClientSecret)
{
	StopWaiting();
	const FString Id = ClientId.TrimStartAndEnd();
	FString Secret = ClientSecret.TrimStartAndEnd();
	const Strava::FAccount Saved = Tokens();
	if (Secret.IsEmpty() && Utf8(Id) == Saved.ClientId)
	{
		Secret = Wide(Saved.ClientSecret);
	}
	if (!Strava::IsId(Utf8(Id)) || Secret.IsEmpty())
	{
		LastMessage = TEXT("Enter your app's client ID (a number) and its client secret.");
		return;
	}
	const TSharedRef<FJsonObject> O = Config();
	if (Utf8(Id) != Saved.ClientId)
	{
		DropUploads();
		RemoveTokens(O); // another app's
	}
	O->SetStringField(TEXT("client_id"), Id);
	O->SetStringField(TEXT("client_secret"), Secret);
	if (!SaveConfig(O))
	{
		LastMessage = TEXT("Couldn't save strava.json.");
		return;
	}
	const std::shared_ptr<Strava::FCallbackListener> Listener = std::make_shared<Strava::FCallbackListener>();
	if (!Listener->Open())
	{
		LastMessage = TEXT("Couldn't listen on 127.0.0.1 for Strava's reply.");
		return;
	}
	const std::string State = Strava::NewState();
	const std::shared_ptr<std::atomic<bool>> Cancel = std::make_shared<std::atomic<bool>>(false);
	Waiting = Cancel;
	Link = Wide(Strava::AuthorizeUrl(Utf8(Id), Listener->Port(), State));
	LastMessage = TEXT("Approve Veloverse in your browser...");
	static const FDelegateHandle OnExit = FCoreDelegates::OnPreExit.AddStatic(&StopWaiting);
	Async(EAsyncExecution::Thread,
	      [Listener, State, Cancel]
	      {
		      const Strava::FCallback Got = Listener->Wait(State, ApprovalSeconds, *Cancel);
		      if (!*Cancel)
		      {
			      AsyncTask(ENamedThreads::GameThread,
			                [Got, Cancel]
			                {
				                if (!*Cancel)
				                {
					                Approved(Got);
				                }
			                });
		      }
	      });
	FPlatformProcess::LaunchURL(*Link, nullptr, nullptr);
}

void FRideStrava::CancelConnect()
{
	StopWaiting();
	LastMessage.Reset();
}

FString FRideStrava::ApprovalLink() { return Link; }
FString FRideStrava::Message() { return LastMessage; }

void FRideStrava::Disconnect()
{
	StopWaiting();
	DropUploads();
	const Strava::FAccount A = Tokens();
	const TSharedRef<FJsonObject> O = Config();
	RemoveTokens(O);
	LastMessage = SaveConfig(O) ? TEXT("Disconnected.") : TEXT("Couldn't save strava.json.");
	if (!A.ClientSecret.empty() && (!A.RefreshToken.empty() || !A.AccessToken.empty()))
	{
		Send(Strava::RevokeRequest(Strava::Site, A),
		     [](const Strava::FResponse& Reply)
		     {
			     if (Reply.Status != 200)
			     {
				     LastMessage = TEXT("Disconnected here. Also remove the app at strava.com/settings/apps.");
			     }
		     });
	}
}

void FRideStrava::ForgetApp()
{
	if (Account().bConnected)
	{
		Disconnect();
	}
	StopWaiting();
	const TSharedRef<FJsonObject> O = Config();
	O->RemoveField(TEXT("client_id"));
	O->RemoveField(TEXT("client_secret"));
	SaveConfig(O);
}

void FRideStrava::SetAutoUpload(bool bOn)
{
	const TSharedRef<FJsonObject> O = Config();
	O->SetBoolField(TEXT("auto_upload"), bOn);
	SaveConfig(O);
}

FRideStrava::FRideState FRideStrava::Ride(const FString& RideJsonFile)
{
	if (IsQueued(RideJsonFile))
	{
		return {ERide::Busy, TEXT("Uploading to Strava..."), FString()};
	}
	if (const FRideState* Known = States.Find(RideJsonFile))
	{
		return *Known;
	}
	FRideState Out;
	if (const TSharedPtr<FJsonObject> O = ReadObject(StateFile(RideJsonFile)))
	{
		FString Name, ActivityId;
		O->TryGetStringField(TEXT("state"), Name);
		O->TryGetStringField(TEXT("message"), Out.Message);
		O->TryGetStringField(TEXT("activity_id"), ActivityId);
		Out.State = ParseState(Utf8(Name));
		if (Out.State == ERide::Uploaded)
		{
			const std::string Url = Strava::ActivityUrl(Utf8(ActivityId));
			// A duplicate that didn't name its activity: the rider's own list of them.
			Out.Url = Url.empty() ? FString(TEXT("https://www.strava.com/athlete/training")) : Wide(Url);
		}
	}
	return States.Add(RideJsonFile, Out);
}

void FRideStrava::Upload(const FString& RideJsonFile)
{
	if (RideJsonFile.IsEmpty() || !Account().bConnected || Ride(RideJsonFile).State == ERide::Busy)
	{
		return;
	}
	Queue.Add({RideJsonFile, false});
	if (Queue.Num() == 1)
	{
		Pump();
	}
}

void FRideStrava::UploadAgain(const FString& RideJsonFile)
{
	if (RideJsonFile.IsEmpty() || !Account().bConnected || Ride(RideJsonFile).State == ERide::Busy)
	{
		return;
	}
	Queue.Add({RideJsonFile, true});
	if (Queue.Num() == 1)
	{
		Pump();
	}
}

void FRideStrava::AutoUpload(const FString& RideJsonFile)
{
	if (Account().bAutoUpload)
	{
		Upload(RideJsonFile);
	}
}

void FRideStrava::OpenManualUpload(const FString& RideJsonFile)
{
	FPlatformProcess::LaunchURL(TEXT("https://www.strava.com/upload/select"), nullptr, nullptr);
	const FString Folder = RideJsonFile.IsEmpty() ? FRideRecorder::RidesFolder() : FPaths::GetPath(RideJsonFile);
	FPlatformProcess::ExploreFolder(*Folder);
}
