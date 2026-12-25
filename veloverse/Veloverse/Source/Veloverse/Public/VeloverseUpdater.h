// Non-blocking release update checker and atomic in-place upgrade launcher.
// Fetches https://github.com/Veloverse/Veloverse/releases/latest/download/latest.json (plus
// Ed25519 signature in latest.json.sig verified via UE's bundled OpenSSL), compares semver against
// ProjectVersion, and hands off the actual download + atomic symlink swap to the bundled update.sh
// helper after releasing ~/.config/Veloverse/running.lock (flock).
#pragma once

#include "CoreMinimal.h"

enum class EVeloverseUpdateState : uint8
{
	Idle,
	Checking,
	UpToDate,
	Available,
	Launching,
	Failed,
};

class FVeloverseUpdater
{
public:
	FVeloverseUpdater();
	~FVeloverseUpdater();

	// Acquires an exclusive non-blocking flock on ~/.config/Veloverse/running.lock (Linux) so the
	// external updater can wait cleanly for the process to exit without PID reuse races.
	void AcquireRunningLock();

	// True in a Steam depot's folder (it holds SteamBuild.txt): Steam does the updating, so there is
	// no check and no upgrade button.
	static bool IsSteamBuild();

	// Non-blocking check against https://veloverse.app/releases/latest.json.
	void CheckForUpdates(const FString& CurrentVersion);

	// Spawns the detached update.sh helper and requests a clean game exit (or opens the release
	// notes URL if update.sh is not present, e.g. in an editor build).
	bool LaunchUpgrade();

	bool HasUpdate() const { return State == EVeloverseUpdateState::Available; }
	EVeloverseUpdateState GetState() const { return State; }
	const FString& GetLatestVersion() const { return LatestVersion; }
	const FString& GetNotesUrl() const { return NotesUrl; }
	const FString& GetStatusText() const { return StatusText; }

	// Returns true when Candidate is strictly newer than Current (Major.Minor.Patch[-prerelease]).
	static bool IsNewerVersion(const FString& Candidate, const FString& Current);

	// Verifies a raw 64-byte Ed25519 signature (base64) over Payload against a 32-byte raw public
	// key (base64) using OpenSSL EVP_PKEY_ED25519.
	static bool VerifyEd25519Signature(const TArray<uint8>& Payload, const FString& SigBase64,
	                                   const FString& PubKeyBase64);

private:
	void OnManifestFetched(const FString& CurrentVersion, const TArray<uint8>& ManifestBytes);
	void ApplyVerifiedManifest(const FString& CurrentVersion, const TArray<uint8>& ManifestBytes);
	static FString LockFilePath();
	static FString ManifestUrl();
	static FString PublicKeyEd25519();

	TSharedPtr<bool> Alive;
	EVeloverseUpdateState State = EVeloverseUpdateState::Idle;
	FString LatestVersion;
	FString NotesUrl;
	FString StatusText;
};
