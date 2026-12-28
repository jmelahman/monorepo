// Settings > Strava: connecting the rider's own Strava API app, and the automatic upload switch.
#include "RideMenuStyle.h"

#include "RideStrava.h"

#include "HAL/PlatformApplicationMisc.h"
#include "HAL/PlatformProcess.h"

using namespace VeloverseMenu;

void URideMenu::PaintStravaSettings(FPaintContext& C, float Left, float Right, float Y) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	const FRideStrava::FAccountState Account = FRideStrava::Account();
	const float Width = Right - Left;
	auto Button = [&](const TCHAR* Key, float& X, const FString& Label, EButton Style, TFunction<void()> Click)
	{
		const float Wd = C.ButtonWidth(Label, 16.f, false, 22.f);
		C.Button(Key, X, Y, Wd, 48.f, Label, Style, MoveTemp(Click), nullptr, 16.f);
		X += Wd + 14.f;
	};
	float X = Left;
	if (Account.bConnected)
	{
		P.Text(Left, Y + 34.f, TEXT("Connected to Strava"), P.Font("Bold", 20.f), Ok);
		Y += 70.f;
		P.Text(Left, Y + 26.f, TEXT("Upload rides automatically"), P.Font("Bold", 20.f), Ink);
		P.Text(Left, Y + 52.f, TEXT("Sends each ride to Strava as it's saved"), P.Font("Medium", 15.f), Muted);
		const TArray<FString> Options = {TEXT("Off"), TEXT("On")};
		C.Segmented(TEXT("strava_auto"), Right - C.SegmentedWidth(Options, 15.f, 96.f), Y + 12.f, Options,
		            Account.bAutoUpload ? 1 : 0, [](int32 I) { FRideStrava::SetAutoUpload(I == 1); }, 42.f, 15.f, 96.f);
		Y += 96.f;
		Button(TEXT("strava_disconnect"), X, TEXT("Disconnect"), EButton::Outline, [] { FRideStrava::Disconnect(); });
	}
	else
	{
		P.Wrap(Left, Y + 14.f, Width, 24.f,
		       TEXT("Upload rides to your Strava account through your own free API app (Strava asks for a subscription). "
		            "Make one at strava.com/settings/api with the Authorization Callback Domain set to localhost, then "
		            "enter its client ID and client secret here. Click a box, then type or press Ctrl+V."),
		       P.Font("Medium", 16.f), Soft, 4);
		Y += 116.f;
		auto Field = [&](const TCHAR* Key, int32 Which, const TCHAR* Name, const FString& Shown, const TCHAR* Empty)
		{
			P.Text(Left, Mid(Y + 24.f, 18.f), Name, P.Font("Bold", 18.f), Ink);
			const float Bx = Left + 170.f, Bw = FMath::Min(Width - 170.f, 520.f);
			const bool bOn = StravaField == Which;
			P.Round(Bx, Y, Bw, 48.f, 10.f, InkA(C.Hot(Key) || bOn ? 0.1f : 0.05f));
			P.Border(Bx, Y, Bw, 48.f, 10.f, bOn ? C.Accent : InkA(0.2f));
			const FString Text = Shown.IsEmpty() && !bOn ? FString(Empty) : Shown + (bOn ? TEXT("|") : TEXT(""));
			P.Text(Bx + 16.f, Mid(Y + 24.f, 17.f), P.Fit(Text, P.Font("Medium", 17.f), Bw - 32.f), P.Font("Medium", 17.f),
			       Shown.IsEmpty() ? Muted : Ink);
			C.Ring(Key, Bx, Y, Bw, 48.f, 10.f);
			C.Hit(Key, Bx, Y, Bw, 48.f).OnClick = [M, Which] { M->StravaField = Which; };
			Y += 62.f;
		};
		// The saved app's id shows until another is typed; typing starts from it.
		const FString Id = StravaId.IsEmpty() && StravaField != 1 ? Account.ClientId : StravaId;
		Field(TEXT("strava_id"), 1, TEXT("Client ID"), Id, TEXT("A number"));
		// The secret is never shown.
		Field(TEXT("strava_secret"), 2, TEXT("Client secret"), FString::ChrN(StravaSecret.Len(), TEXT('•')),
		      Account.bHasApp ? TEXT("Saved") : TEXT("Hidden as you type"));
		Y += 12.f;
		if (FRideStrava::ApprovalLink().IsEmpty())
		{
			Button(TEXT("strava_connect"), X, TEXT("Connect Strava"), EButton::Primary,
			       [M, Id]
			       {
				       FRideStrava::Connect(Id, M->StravaSecret);
				       M->StravaSecret.Reset();
				       M->StravaField = 0;
			       });
			Button(TEXT("strava_api"), X, TEXT("Open Strava's API page"), EButton::Outline,
			       [] { FPlatformProcess::LaunchURL(TEXT("https://www.strava.com/settings/api"), nullptr, nullptr); });
		}
		else
		{
			Button(TEXT("strava_cancel"), X, TEXT("Cancel"), EButton::Outline, [] { FRideStrava::CancelConnect(); });
			Button(TEXT("strava_copy"), X, TEXT("Copy the approval link"), EButton::Outline,
			       [] { FPlatformApplicationMisc::ClipboardCopy(*FRideStrava::ApprovalLink()); });
		}
	}
	if (Account.bHasApp)
	{
		Button(TEXT("strava_forget"), X, TEXT("Forget my app"), EButton::Quiet,
		       [M]
		       {
			       FRideStrava::ForgetApp();
			       M->StravaId.Reset();
		       });
	}
	Button(TEXT("strava_help"), X, TEXT("Setup help"), EButton::Quiet,
	       [] { FPlatformProcess::LaunchURL(StravaHelpUrl, nullptr, nullptr); });
	Y += 64.f;
	if (!FRideStrava::Message().IsEmpty())
	{
		P.Text(Left, Y + 20.f, P.Fit(FRideStrava::Message(), P.Font("Medium", 16.f), Width), P.Font("Medium", 16.f), C.Accent);
	}
	Y += 56.f;
	X = Left;
	Button(TEXT("strava_hand"), X, TEXT("Upload a ride by hand"), EButton::Outline,
	       [] { FRideStrava::OpenManualUpload(FString()); });
}

void URideMenu::PasteText(FString& Into) const
{
	FString Text;
	FPlatformApplicationMisc::ClipboardPaste(Text);
	for (const TCHAR Ch : Text.TrimStartAndEnd())
	{
		if (Ch >= 32 && Ch != 127 && Into.Len() < 48)
		{
			Into.AppendChar(Ch);
		}
	}
}
