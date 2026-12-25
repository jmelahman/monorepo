#include "VeloverseUpdater.h"

#include "Dom/JsonObject.h"
#include "HAL/FileManager.h"
#include "HAL/PlatformMisc.h"
#include "HAL/PlatformProcess.h"
#include "HttpModule.h"
#include "Interfaces/IHttpRequest.h"
#include "Interfaces/IHttpResponse.h"
#include "Misc/Base64.h"
#include "Misc/Paths.h"
#include "RideRecord.h"
#include "Serialization/JsonReader.h"
#include "Serialization/JsonSerializer.h"

#if PLATFORM_LINUX
#include <fcntl.h>
#include <sys/file.h>
#include <unistd.h>
#elif PLATFORM_WINDOWS
#include "Windows/AllowWindowsPlatformTypes.h"
#include <windows.h>
#include "Windows/HideWindowsPlatformTypes.h"
#endif

THIRD_PARTY_INCLUDES_START
#define UI UI_ST
#include <openssl/evp.h>
#undef UI
THIRD_PARTY_INCLUDES_END

namespace
{
constexpr const TCHAR* DefaultManifestUrl =
    TEXT("https://github.com/Veloverse/Veloverse/releases/latest/download/latest.json");
// Base64-encoded 32-byte Ed25519 public key for verifying latest.json.
constexpr const TCHAR* EmbeddedPubKeyEd25519 = TEXT("YOw5bExT/1OXKZC83ECUrEIttZFNl4yee3+QZ9tbIn8=");

#if PLATFORM_LINUX
// Process-wide lock fd so level travel or URideMenu recreation never drops or leaks the flock.
int32 GProcessLockFd = -1;
#elif PLATFORM_WINDOWS
// Process-wide LockFileEx handle (non-inheritable) matching cmd/veloverse/platform_windows.go.
HANDLE GProcessLockHandle = INVALID_HANDLE_VALUE;
#endif

struct FSemVer
{
	int32 Major = 0;
	int32 Minor = 0;
	int32 Patch = 0;
	TArray<FString> PreRelease;
	bool bValid = false;
};

FSemVer ParseSemVer(FString Raw)
{
	FSemVer Out;
	Raw.TrimStartAndEndInline();
	if (Raw.StartsWith(TEXT("v")) || Raw.StartsWith(TEXT("V")))
	{
		Raw.RightChopInline(1);
	}
	// Strip +build metadata per SemVer 2.0.0.
	int32 PlusIdx = INDEX_NONE;
	if (Raw.FindChar(TEXT('+'), PlusIdx))
	{
		Raw = Raw.Left(PlusIdx);
	}
	int32 DashIdx = INDEX_NONE;
	if (Raw.FindChar(TEXT('-'), DashIdx))
	{
		Raw.Mid(DashIdx + 1).ParseIntoArray(Out.PreRelease, TEXT("."), true);
		Raw = Raw.Left(DashIdx);
	}
	TArray<FString> Parts;
	Raw.ParseIntoArray(Parts, TEXT("."), true);
	if (Parts.Num() < 2 || Parts.Num() > 3)
	{
		return Out;
	}
	if (!Parts[0].IsNumeric() || !Parts[1].IsNumeric() || (Parts.Num() == 3 && !Parts[2].IsNumeric()))
	{
		return Out;
	}
	Out.Major = FCString::Atoi(*Parts[0]);
	Out.Minor = FCString::Atoi(*Parts[1]);
	Out.Patch = Parts.Num() == 3 ? FCString::Atoi(*Parts[2]) : 0;
	Out.bValid = true;
	return Out;
}

int32 ComparePreRelease(const TArray<FString>& A, const TArray<FString>& B)
{
	if (A.IsEmpty() && B.IsEmpty())
	{
		return 0;
	}
	// Release (no pre-release) > any pre-release.
	if (A.IsEmpty() != B.IsEmpty())
	{
		return A.IsEmpty() ? 1 : -1;
	}
	const int32 Count = FMath::Min(A.Num(), B.Num());
	for (int32 I = 0; I < Count; ++I)
	{
		const bool ANum = A[I].IsNumeric();
		const bool BNum = B[I].IsNumeric();
		if (ANum && BNum)
		{
			const int64 AV = FCString::Atoi64(*A[I]);
			const int64 BV = FCString::Atoi64(*B[I]);
			if (AV != BV)
			{
				return AV > BV ? 1 : -1;
			}
		}
		else if (ANum != BNum)
		{
			// Numeric identifiers have lower precedence than non-numeric per SemVer 2.0.0.
			return ANum ? -1 : 1;
		}
		else if (A[I] != B[I])
		{
			return A[I] > B[I] ? 1 : -1;
		}
	}
	if (A.Num() != B.Num())
	{
		return A.Num() > B.Num() ? 1 : -1;
	}
	return 0;
}
} // namespace

FVeloverseUpdater::FVeloverseUpdater() : Alive(MakeShared<bool>(true)) {}

FVeloverseUpdater::~FVeloverseUpdater()
{
	if (Alive.IsValid())
	{
		*Alive = false;
	}
}

FString FVeloverseUpdater::LockFilePath() { return FRideProfile::Folder() / TEXT("running.lock"); }

FString FVeloverseUpdater::ManifestUrl()
{
	const FString Override = FPlatformMisc::GetEnvironmentVariable(TEXT("VELOVERSE_MANIFEST_URL"));
	return Override.IsEmpty() ? FString(DefaultManifestUrl) : Override;
}

FString FVeloverseUpdater::PublicKeyEd25519()
{
	const FString Override = FPlatformMisc::GetEnvironmentVariable(TEXT("VELOVERSE_PUBKEY_ED25519"));
	return Override.IsEmpty() ? FString(EmbeddedPubKeyEd25519) : Override;
}

void FVeloverseUpdater::AcquireRunningLock()
{
#if PLATFORM_LINUX
	if (GProcessLockFd >= 0)
	{
		return;
	}
	const FString Path = LockFilePath();
	IFileManager::Get().MakeDirectory(*FPaths::GetPath(Path), true);
	const FTCHARToUTF8 PathUtf8(*Path);
	// O_CLOEXEC ensures child processes (including update.sh) never inherit this lock descriptor.
	const int Fd = open(PathUtf8.Get(), O_CREAT | O_RDWR | O_CLOEXEC, 0644);
	if (Fd >= 0)
	{
		if (flock(Fd, LOCK_EX | LOCK_NB) == 0)
		{
			GProcessLockFd = Fd;
		}
		else
		{
			close(Fd);
		}
	}
#elif PLATFORM_WINDOWS
	if (GProcessLockHandle != INVALID_HANDLE_VALUE)
	{
		return;
	}
	const FString Path = LockFilePath();
	IFileManager::Get().MakeDirectory(*FPaths::GetPath(Path), true);
	SECURITY_ATTRIBUTES Sa = {};
	Sa.nLength = sizeof(Sa);
	Sa.bInheritHandle = 0; // equivalent to O_CLOEXEC: child updater never inherits the lock
	const HANDLE H = CreateFileW(*Path, GENERIC_READ | GENERIC_WRITE,
	                             FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE, &Sa, OPEN_ALWAYS,
	                             FILE_ATTRIBUTE_NORMAL, nullptr);
	if (H != INVALID_HANDLE_VALUE)
	{
		OVERLAPPED Ov = {};
		if (LockFileEx(H, LOCKFILE_EXCLUSIVE_LOCK | LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &Ov))
		{
			GProcessLockHandle = H;
		}
		else
		{
			CloseHandle(H);
		}
	}
#endif
}

bool FVeloverseUpdater::IsNewerVersion(const FString& Candidate, const FString& Current)
{
	const FSemVer A = ParseSemVer(Candidate);
	const FSemVer B = ParseSemVer(Current);
	if (!A.bValid || !B.bValid)
	{
		return false;
	}
	if (A.Major != B.Major)
	{
		return A.Major > B.Major;
	}
	if (A.Minor != B.Minor)
	{
		return A.Minor > B.Minor;
	}
	if (A.Patch != B.Patch)
	{
		return A.Patch > B.Patch;
	}
	return ComparePreRelease(A.PreRelease, B.PreRelease) > 0;
}

bool FVeloverseUpdater::VerifyEd25519Signature(const TArray<uint8>& Payload, const FString& SigBase64,
                                               const FString& PubKeyBase64)
{
	TArray<uint8> SigBytes;
	TArray<uint8> PubBytes;
	if (!FBase64::Decode(SigBase64, SigBytes) || SigBytes.Num() != 64)
	{
		return false;
	}
	if (!FBase64::Decode(PubKeyBase64, PubBytes) || PubBytes.Num() != 32)
	{
		return false;
	}
	EVP_PKEY* Key = EVP_PKEY_new_raw_public_key(EVP_PKEY_ED25519, nullptr, PubBytes.GetData(), PubBytes.Num());
	if (!Key)
	{
		return false;
	}
	EVP_MD_CTX* Ctx = EVP_MD_CTX_new();
	bool bOk = false;
	if (Ctx && EVP_DigestVerifyInit(Ctx, nullptr, nullptr, nullptr, Key) == 1)
	{
		bOk = EVP_DigestVerify(Ctx, SigBytes.GetData(), SigBytes.Num(), Payload.GetData(), Payload.Num()) == 1;
	}
	if (Ctx)
	{
		EVP_MD_CTX_free(Ctx);
	}
	EVP_PKEY_free(Key);
	return bOk;
}

bool FVeloverseUpdater::IsSteamBuild()
{
	// steam-release/make_depot.py puts the marker in each depot's folder, so one build serves both.
	static const bool bSteam = FPaths::FileExists(FPaths::ProjectDir() / TEXT("SteamBuild.txt"));
	return bSteam;
}

void FVeloverseUpdater::CheckForUpdates(const FString& CurrentVersion)
{
	if (IsSteamBuild())
	{
		UE_LOG(LogTemp, Display, TEXT("UPDATER off: Steam build"));
		return;
	}
	if (State == EVeloverseUpdateState::Checking || State == EVeloverseUpdateState::Launching)
	{
		return;
	}
	State = EVeloverseUpdateState::Checking;
	StatusText = TEXT("Checking for updates...");

	const FString Url = ManifestUrl();
	TSharedRef<IHttpRequest, ESPMode::ThreadSafe> Req = FHttpModule::Get().CreateRequest();
	Req->SetURL(Url);
	Req->SetVerb(TEXT("GET"));
	Req->SetTimeout(15.f);

	TWeakPtr<bool> WeakAlive = Alive;
	Req->OnProcessRequestComplete().BindLambda(
	    [this, WeakAlive, CurrentVersion](FHttpRequestPtr, FHttpResponsePtr Resp, bool bOk)
	    {
		    TSharedPtr<bool> Pin = WeakAlive.Pin();
		    if (!Pin.IsValid() || !*Pin)
		    {
			    return;
		    }
		    if (!bOk || !Resp.IsValid() || Resp->GetResponseCode() != 200)
		    {
			    State = EVeloverseUpdateState::Failed;
			    StatusText = TEXT("Could not reach update server");
			    UE_LOG(LogTemp, Warning, TEXT("UPDATER manifest fetch failed (code %d)"),
			           Resp.IsValid() ? Resp->GetResponseCode() : 0);
			    return;
		    }
		    OnManifestFetched(CurrentVersion, Resp->GetContent());
	    });
	Req->ProcessRequest();
}

void FVeloverseUpdater::OnManifestFetched(const FString& CurrentVersion, const TArray<uint8>& ManifestBytes)
{
	const FString PubKey = PublicKeyEd25519();
	if (PubKey.IsEmpty())
	{
		ApplyVerifiedManifest(CurrentVersion, ManifestBytes);
		return;
	}

	const FString SigUrl = ManifestUrl() + TEXT(".sig");
	TSharedRef<IHttpRequest, ESPMode::ThreadSafe> Req = FHttpModule::Get().CreateRequest();
	Req->SetURL(SigUrl);
	Req->SetVerb(TEXT("GET"));
	Req->SetTimeout(15.f);

	TWeakPtr<bool> WeakAlive = Alive;
	Req->OnProcessRequestComplete().BindLambda(
	    [this, WeakAlive, CurrentVersion, ManifestBytes, PubKey](FHttpRequestPtr, FHttpResponsePtr Resp, bool bOk)
	    {
		    TSharedPtr<bool> Pin = WeakAlive.Pin();
		    if (!Pin.IsValid() || !*Pin)
		    {
			    return;
		    }
		    if (!bOk || !Resp.IsValid() || Resp->GetResponseCode() != 200)
		    {
			    State = EVeloverseUpdateState::Failed;
			    StatusText = TEXT("Missing update signature");
			    UE_LOG(LogTemp, Warning, TEXT("UPDATER signature fetch failed (code %d)"),
			           Resp.IsValid() ? Resp->GetResponseCode() : 0);
			    return;
		    }
		    TSharedPtr<FJsonObject> SigObj;
		    const TSharedRef<TJsonReader<>> Reader = TJsonReaderFactory<>::Create(Resp->GetContentAsString());
		    if (!FJsonSerializer::Deserialize(Reader, SigObj) || !SigObj.IsValid())
		    {
			    State = EVeloverseUpdateState::Failed;
			    StatusText = TEXT("Invalid update signature");
			    return;
		    }
		    const TSharedPtr<FJsonObject>* Sigs = nullptr;
		    FString Ed25519Sig;
		    if (!SigObj->TryGetObjectField(TEXT("signatures"), Sigs) || !Sigs || !(*Sigs).IsValid() ||
		        !(*Sigs)->TryGetStringField(TEXT("ed25519"), Ed25519Sig) ||
		        !VerifyEd25519Signature(ManifestBytes, Ed25519Sig, PubKey))
		    {
			    State = EVeloverseUpdateState::Failed;
			    StatusText = TEXT("Update signature verification failed");
			    UE_LOG(LogTemp, Error, TEXT("UPDATER Ed25519 signature verification FAILED"));
			    return;
		    }
		    ApplyVerifiedManifest(CurrentVersion, ManifestBytes);
	    });
	Req->ProcessRequest();
}

void FVeloverseUpdater::ApplyVerifiedManifest(const FString& CurrentVersion, const TArray<uint8>& ManifestBytes)
{
	FUTF8ToTCHAR Converter(reinterpret_cast<const ANSICHAR*>(ManifestBytes.GetData()), ManifestBytes.Num());
	const FString JsonText(Converter.Length(), Converter.Get());
	TSharedPtr<FJsonObject> Root;
	const TSharedRef<TJsonReader<>> Reader = TJsonReaderFactory<>::Create(JsonText);
	if (!FJsonSerializer::Deserialize(Reader, Root) || !Root.IsValid())
	{
		State = EVeloverseUpdateState::Failed;
		StatusText = TEXT("Invalid update manifest");
		return;
	}
	FString RemoteVer;
	if (!Root->TryGetStringField(TEXT("version"), RemoteVer) || RemoteVer.IsEmpty())
	{
		State = EVeloverseUpdateState::Failed;
		StatusText = TEXT("Update manifest missing version");
		return;
	}
	LatestVersion = RemoteVer;
	Root->TryGetStringField(TEXT("notes_url"), NotesUrl);
	if (NotesUrl.IsEmpty())
	{
		NotesUrl = TEXT("https://github.com/Veloverse/Veloverse/releases");
	}

	// Ensure the manifest actually publishes a build for this OS before offering an upgrade.
#if PLATFORM_WINDOWS
	const TCHAR* PlatformKey = TEXT("windows-x86_64");
#else
	const TCHAR* PlatformKey = TEXT("linux-x86_64");
#endif
	const TSharedPtr<FJsonObject>* Platforms = nullptr;
	const bool bHasPlatform = Root->TryGetObjectField(TEXT("platforms"), Platforms) && Platforms &&
	                          (*Platforms).IsValid() && (*Platforms)->HasField(PlatformKey);

	if (bHasPlatform && IsNewerVersion(RemoteVer, CurrentVersion))
	{
		State = EVeloverseUpdateState::Available;
		StatusText = FString::Printf(TEXT("Update v%s available"), *RemoteVer);
		UE_LOG(LogTemp, Display, TEXT("UPDATER update available: %s -> %s"), *CurrentVersion, *RemoteVer);
	}
	else
	{
		State = EVeloverseUpdateState::UpToDate;
		StatusText = FString::Printf(TEXT("Up to date (v%s)"), *CurrentVersion);
		UE_LOG(LogTemp, Display, TEXT("UPDATER up to date (local %s, remote %s)"), *CurrentVersion, *RemoteVer);
	}
}

bool FVeloverseUpdater::LaunchUpgrade()
{
	if (IsSteamBuild() || State == EVeloverseUpdateState::Launching)
	{
		return false;
	}
#if PLATFORM_LINUX || PLATFORM_WINDOWS
	// Only run in-place upgrade when launched from a versioned install (<root>/versions/<ver>/).
	FString Norm = FPaths::ConvertRelativePathToFull(FPaths::RootDir());
	FPaths::CollapseRelativeDirectories(Norm);
	Norm.RemoveFromEnd(TEXT("/"));
	Norm.RemoveFromEnd(TEXT("\\"));

	const FString Parent = FPaths::GetPath(Norm);
	const bool bVersionedInstall = FPaths::GetCleanFilename(Parent) == TEXT("versions");
	const FString InstallRoot = FPaths::GetPath(Parent);

#if PLATFORM_LINUX
	// Prefer the static Go launcher at <InstallRoot>/veloverse, falling back to legacy per-version updaters.
	FString UpdaterBin = InstallRoot / TEXT("veloverse");
	if (!FPaths::FileExists(UpdaterBin))
	{
		UpdaterBin = Norm / TEXT("veloverse-updater");
	}
	if (!FPaths::FileExists(UpdaterBin))
	{
		UpdaterBin = Norm / TEXT("update.sh");
	}
#else
	FString UpdaterBin = InstallRoot / TEXT("veloverse.exe");
	if (!FPaths::FileExists(UpdaterBin))
	{
		UpdaterBin = Norm / TEXT("veloverse-updater.exe");
	}
#endif

	if (!bVersionedInstall || !FPaths::FileExists(UpdaterBin))
	{
		StatusText = TEXT("Manual install detected — download latest release from browser");
		if (!NotesUrl.IsEmpty())
		{
			FPlatformProcess::LaunchURL(*NotesUrl, nullptr, nullptr);
		}
		return false;
	}

	const FString UpdateLogPath = FRideProfile::Folder() / TEXT("update.log");
	IFileManager::Get().MakeDirectory(*FPaths::GetPath(UpdateLogPath), true);
	const FString LockPath = LockFilePath();

#if PLATFORM_LINUX
	// Spawn updater directly via fork + setsid + execv (no shell quoting or UE arg splitting).
	const FTCHARToUTF8 ScriptUtf8(*UpdaterBin);
	const FTCHARToUTF8 RootUtf8(*InstallRoot);
	const FTCHARToUTF8 LockUtf8(*LockPath);
	const FTCHARToUTF8 LogUtf8(*UpdateLogPath);

	const pid_t Pid = fork();
	if (Pid < 0)
	{
		State = EVeloverseUpdateState::Failed;
		StatusText = TEXT("Failed to launch updater");
		return false;
	}
	if (Pid == 0)
	{
		// Detached session so the updater outlives the game's process group.
		setsid();
		const char* Argv[] = {
			ScriptUtf8.Get(),
			"--upgrade",
			"--dir",
			RootUtf8.Get(),
			"--lock-file",
			LockUtf8.Get(),
			"--relaunch",
			"--log",
			LogUtf8.Get(),
			nullptr,
		};
		execv(ScriptUtf8.Get(), const_cast<char* const*>(Argv));
		_exit(127);
	}

	State = EVeloverseUpdateState::Launching;
	StatusText = FString::Printf(TEXT("Upgrading to v%s..."), *LatestVersion);
	UE_LOG(LogTemp, Display, TEXT("UPDATER spawned %s (pid %d); exiting for atomic swap"), *UpdaterBin, (int32)Pid);
	FPlatformMisc::RequestExit(false);
	return true;
#else
	auto CleanWinPath = [](FString P) -> FString
	{
		FPaths::MakePlatformFilename(P);
		while (P.Len() > 3 && P.EndsWith(TEXT("\\")))
		{
			P.LeftChopInline(1);
		}
		// Avoid trailing backslash escaping the closing quote for drive roots (e.g. "C:\.").
		if (P.EndsWith(TEXT("\\")))
		{
			P += TEXT(".");
		}
		return P;
	};
	const FString WinUpdater = CleanWinPath(UpdaterBin);
	const FString WinRoot = CleanWinPath(InstallRoot);
	const FString WinLock = CleanWinPath(LockPath);
	const FString WinLog = CleanWinPath(UpdateLogPath);
	const FString Args = FString::Printf(TEXT("--upgrade --dir \"%s\" --lock-file \"%s\" --relaunch --log \"%s\""),
	                                     *WinRoot, *WinLock, *WinLog);
	uint32 Pid = 0;
	FProcHandle Proc = FPlatformProcess::CreateProc(*WinUpdater, *Args, true /*bLaunchDetached*/,
	                                                false /*bLaunchHidden*/, false /*bLaunchReallyHidden*/, &Pid, 0,
	                                                *WinRoot, nullptr);
	if (!Proc.IsValid())
	{
		State = EVeloverseUpdateState::Failed;
		StatusText = TEXT("Failed to launch updater");
		return false;
	}
	FPlatformProcess::CloseProc(Proc);
	State = EVeloverseUpdateState::Launching;
	StatusText = FString::Printf(TEXT("Upgrading to v%s..."), *LatestVersion);
	UE_LOG(LogTemp, Display, TEXT("UPDATER spawned %s (pid %u); exiting for atomic swap"), *WinUpdater, Pid);
	FPlatformMisc::RequestExit(false);
	return true;
#endif
#else
	if (!NotesUrl.IsEmpty())
	{
		FPlatformProcess::LaunchURL(*NotesUrl, nullptr, nullptr);
	}
	return false;
#endif
}
