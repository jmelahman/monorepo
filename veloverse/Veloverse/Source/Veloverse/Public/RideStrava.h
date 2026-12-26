// The rider's Strava connection and their rides' uploads. strava.json in the profile folder holds
// their own API app and its tokens (readable only by them; never logged or shown), and a
// <ride>.strava file beside each ride says how its upload went. The requests and replies are
// StravaUpload.h's. Game thread only.
#pragma once

#include "CoreMinimal.h"

class FRideStrava
{
public:
	struct FAccountState
	{
		bool bConnected = false;
		bool bHasApp = false; // a client id and secret are saved
		bool bAutoUpload = false;
		FString ClientId;
	};
	static FAccountState Account();

	// Opens Strava's approval page and waits (3 minutes) for its redirect to 127.0.0.1. An empty
	// secret reuses the saved app's.
	static void Connect(const FString& ClientId, const FString& ClientSecret);
	static void CancelConnect();
	static FString ApprovalLink(); // while waiting: the page's address, if no browser opened
	static FString Message();      // how the last connect or disconnect went
	static void Disconnect();      // revokes and removes the tokens; the app stays saved
	static void ForgetApp();       // and removes the app's id and secret
	static void SetAutoUpload(bool bOn);

	enum class ERide : uint8
	{
		None,
		Busy,
		Uploaded,
		Processing, // Strava hasn't finished: Upload() asks again
		Failed,     // Upload() tries again
	};
	struct FRideState
	{
		ERide State = ERide::None;
		FString Message;
		FString Url; // the activity on Strava, once uploaded
	};
	static FRideState Ride(const FString& RideJsonFile);
	static void Upload(const FString& RideJsonFile);      // queued, one at a time
	static void UploadAgain(const FString& RideJsonFile); // fresh upload: ignores any saved upload_id
	static void AutoUpload(const FString& RideJsonFile);  // if switched on
	// The fallback without a connection: Strava's upload page and the ride's .fit folder.
	static void OpenManualUpload(const FString& RideJsonFile);
};
