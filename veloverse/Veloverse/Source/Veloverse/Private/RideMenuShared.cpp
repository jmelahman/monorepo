// Share page and Shared-tab unavailable detail panel (step 3 of .ai/steam-workshop.md).
// Everything here is reachable only when VeloverseWorkshop::Provider() is non-null.
#include "RideMenuStyle.h"

#include "Engine/Texture2D.h"
#include "HAL/PlatformProcess.h"
#include "ImageCore.h"
#include "ImageUtils.h"
#include "Misc/Paths.h"
#include "RidePawn.h"
#include "RidePlayerController.h"
#include "RideTrack.h"
#include "SharedRoute.h"
#include "Units.h"
#include "WorkshopProvider.h"

using namespace VeloverseMenu;
namespace U = Veloverse::Units;

namespace
{
void Shade(const FPainter& P, float W, float Alpha) { P.Rect(0.f, 0.f, W, 1080.f, WithAlpha(Night, Alpha)); }

float Label(const FPainter& P, float X, float Y, const FString& Text, const FLinearColor& Colour = Muted,
            EAlign Align = EAlign::Left, float Px = 13.f)
{
	return P.Text(X, Y, Text.ToUpper(), P.Font("Bold", Px, 0.14f), Colour, Align);
}

void Stat(const FPainter& P, float X, float Y, const FString& Value, const FString& Unit, const FString& Name,
          float Px = 40.f)
{
	const float Wd = P.Text(X, Y, Value, P.Font("Bold", Px), Ink);
	if (!Unit.IsEmpty())
	{
		P.Text(X + Wd + 6.f, Y, Unit, P.Font("Medium", Px * 0.42f), Muted);
	}
	Label(P, X, Y + 28.f, Name);
}
void BlendPixel(FColor* Pixels, int32 W, int32 H, int32 X, int32 Y, const FLinearColor& Col, float Alpha)
{
	if (X < 0 || Y < 0 || X >= W || Y >= H || Alpha <= 0.f)
	{
		return;
	}
	FColor& Dst = Pixels[Y * W + X];
	const float A = FMath::Clamp(Alpha * Col.A, 0.f, 1.f);
	const float Inv = 1.f - A;
	const FColor Src = Col.ToFColor(true);
	Dst.R = static_cast<uint8>(FMath::Clamp(FMath::RoundToInt(Src.R * A + Dst.R * Inv), 0, 255));
	Dst.G = static_cast<uint8>(FMath::Clamp(FMath::RoundToInt(Src.G * A + Dst.G * Inv), 0, 255));
	Dst.B = static_cast<uint8>(FMath::Clamp(FMath::RoundToInt(Src.B * A + Dst.B * Inv), 0, 255));
	Dst.A = 255;
}

void DrawDisc(FColor* Pixels, int32 W, int32 H, FVector2f Center, float Radius, const FLinearColor& Col, float Alpha = 1.f)
{
	const int32 X0 = FMath::Max(0, FMath::FloorToInt(Center.X - Radius - 1.5f));
	const int32 X1 = FMath::Min(W - 1, FMath::CeilToInt(Center.X + Radius + 1.5f));
	const int32 Y0 = FMath::Max(0, FMath::FloorToInt(Center.Y - Radius - 1.5f));
	const int32 Y1 = FMath::Min(H - 1, FMath::CeilToInt(Center.Y + Radius + 1.5f));
	for (int32 Y = Y0; Y <= Y1; ++Y)
	{
		for (int32 X = X0; X <= X1; ++X)
		{
			const float D = FVector2f::Distance(FVector2f(X + 0.5f, Y + 0.5f), Center);
			const float Edge = FMath::Clamp(Radius + 0.5f - D, 0.f, 1.f);
			if (Edge > 0.f)
			{
				BlendPixel(Pixels, W, H, X, Y, Col, Alpha * Edge);
			}
		}
	}
}

void DrawSegment(FColor* Pixels, int32 W, int32 H, FVector2f A, FVector2f B, float Radius, const FLinearColor& Col,
                 float Alpha = 1.f)
{
	const float Pad = Radius + 1.5f;
	const int32 X0 = FMath::Max(0, FMath::FloorToInt(FMath::Min(A.X, B.X) - Pad));
	const int32 X1 = FMath::Min(W - 1, FMath::CeilToInt(FMath::Max(A.X, B.X) + Pad));
	const int32 Y0 = FMath::Max(0, FMath::FloorToInt(FMath::Min(A.Y, B.Y) - Pad));
	const int32 Y1 = FMath::Min(H - 1, FMath::CeilToInt(FMath::Max(A.Y, B.Y) + Pad));
	const FVector2f AB = B - A;
	const float LenSq = AB.SizeSquared();
	for (int32 Y = Y0; Y <= Y1; ++Y)
	{
		for (int32 X = X0; X <= X1; ++X)
		{
			const FVector2f P(X + 0.5f, Y + 0.5f);
			const float T = LenSq > 1e-4f ? FMath::Clamp(FVector2f::DotProduct(P - A, AB) / LenSq, 0.f, 1.f) : 0.f;
			const float D = FVector2f::Distance(P, A + AB * T);
			const float Edge = FMath::Clamp(Radius + 0.5f - D, 0.f, 1.f);
			if (Edge > 0.f)
			{
				BlendPixel(Pixels, W, H, X, Y, Col, Alpha * Edge);
			}
		}
	}
}
} // namespace

void URideMenu::OpenCustomRouteEditor(int32 CustomIndex, bool bFromShare)
{
	ARidePawn* Pawn = Rider();
	if (!Pawn || !Pawn->CustomRoutes.IsValidIndex(CustomIndex))
	{
		return;
	}
	const ARidePawn::FCustomRoute& Cr = Pawn->CustomRoutes[CustomIndex];
	EditingCustomIndex = CustomIndex;
	bReturnToShare = bFromShare;
	RouteStops = Cr.Stops;
	bRouteLoop = Cr.bLoop;
	RouteName = Cr.Title;
	OpenRouteBuilder();
}

void URideMenu::OpenSharePage(int32 CustomIndex)
{
	ARidePawn* Pawn = Rider();
	if (!VeloverseWorkshop::Provider() || !Pawn || !Pawn->CustomRoutes.IsValidIndex(CustomIndex))
	{
		return;
	}
	SurveyRoutes();
	const ARidePawn::FCustomRoute& Cr = Pawn->CustomRoutes[CustomIndex];
	ShareCustomIndex = CustomIndex;
	ShareName = Cr.Title;
	bShareNaming = false;
	bShareBusy = false;
	bShareDone = false;
	bShareOk = false;
	ShareResultId.Reset();
	ShareStatus.Reset();
	BuildSharePreview(Cr.Track.Get());
	Show(ERideMenuPage::ShareRoute);
}

void URideMenu::SetRouteTab(int32 NewTab)
{
	const int32 MaxTab = VeloverseWorkshop::Provider() ? 2 : 1;
	RouteTab = FMath::Clamp(NewTab, 0, MaxTab);
	RouteListScroll = 0.f;
	RouteListScrollFor = INDEX_NONE;
	Invalidate(EInvalidateWidgetReason::Paint);
}

void URideMenu::SelectPendingRoute(int32 RouteIndex)
{
	PendingRoute = RouteIndex;
	PendingStart = 0;
	RouteListScrollFor = INDEX_NONE;
	Invalidate(EInvalidateWidgetReason::Paint);
}

void URideMenu::SelectPendingShared(int32 SharedIndex)
{
	ARidePawn* Pawn = Rider();
	PendingShared = SharedIndex;
	PendingStart = 0;
	if (Pawn && Pawn->SharedRoutes.IsValidIndex(SharedIndex))
	{
		const URideTrack* Tr = Pawn->SharedRoutes[SharedIndex].Track.Get();
		PendingRoute = Tr ? Pawn->Routes.IndexOfByKey(Tr) : INDEX_NONE;
	}
	else
	{
		PendingRoute = INDEX_NONE;
	}
	RouteListScrollFor = INDEX_NONE;
	Invalidate(EInvalidateWidgetReason::Paint);
}

void URideMenu::RefreshSharedList()
{
	if (ARidePawn* Pawn = Rider())
	{
		Pawn->RefreshSharedRoutes();
		SurveyRoutes();
		PendingShared = INDEX_NONE;
		Invalidate(EInvalidateWidgetReason::Paint);
	}
}

bool URideMenu::RideSelectedShared()
{
	ARidePawn* Pawn = Rider();
	if (!Pawn || !Pawn->SharedRoutes.IsValidIndex(PendingShared))
	{
		return false;
	}
	const ARidePawn::FSharedRouteEntry& Entry = Pawn->SharedRoutes[PendingShared];
	if (Entry.Why != Veloverse::SharedRoute::EWhy::Ok || !Entry.Track.IsValid())
	{
		return false;
	}
	const int32 RouteIdx = Pawn->Routes.IndexOfByKey(Entry.Track.Get());
	if (RouteIdx == INDEX_NONE)
	{
		return false;
	}
	Pawn->UseRoute(RouteIdx, bPendingReverse);
	Pawn->UseStart(0);
	Pawn->SetupPacer();
	Pawn->bStarted ? Controller()->Resume() : StartRide();
	return true;
}

bool URideMenu::RemoveSelectedShared()
{
	ARidePawn* Pawn = Rider();
	if (!Pawn || !Pawn->SharedRoutes.IsValidIndex(PendingShared))
	{
		return false;
	}
	const URideTrack* Gone = Pawn->SharedRoutes[PendingShared].Track.Get();
	const bool bOk = Pawn->RemoveSharedRoute(PendingShared);
	if (Gone)
	{
		Surveys.RemoveAll([Gone](const FRouteSurvey& X) { return X.Track.Get() == Gone; });
	}
	PendingShared = INDEX_NONE;
	PendingRoute = INDEX_NONE;
	PendingStart = 0;
	Invalidate(EInvalidateWidgetReason::Paint);
	return bOk;
}

void URideMenu::BuildSharePreview(const URideTrack* Track)
{
	SharePreviewPng.Reset();
	SharePreviewTexture = nullptr;
	SharePreviewBrush.SetResourceObject(nullptr);

	const int32 W = 640;
	const float Aspect = (MapWidth > 1.f && MapHeight > 1.f) ? (MapHeight / MapWidth) : (9.f / 16.f);
	const int32 H = FMath::Clamp(FMath::RoundToInt(W * Aspect), 360, 600);

	TArray<FColor> Pixels;
	Pixels.Init(Hex(0x0A0C0B).ToFColor(true), W * H);
	for (FColor& Px : Pixels)
	{
		Px.A = 255;
	}

	const Veloverse::FMapDef& Map = CurrentMap();
	bool bHasBackground = false;
	if (Map.MenuMapImage && Map.MenuMapImage[0])
	{
		const FString ImagePath = FPaths::ProjectContentDir() / UTF8_TO_TCHAR(Map.MenuMapImage);
		FImage Src;
		if (FImageUtils::LoadImage(*ImagePath, Src) && Src.SizeX > 0 && Src.SizeY > 0)
		{
			FImage Bgra;
			Src.CopyTo(Bgra, ERawImageFormat::BGRA8, EGammaSpace::sRGB);
			const FColor* SrcPx = reinterpret_cast<const FColor*>(Bgra.RawData.GetData());
			const int32 SW = Bgra.SizeX, SH = Bgra.SizeY;
			for (int32 Y = 0; Y < H; ++Y)
			{
				const float SY = (Y + 0.5f) * SH / static_cast<float>(H) - 0.5f;
				const int32 Y0 = FMath::Clamp(FMath::FloorToInt(SY), 0, SH - 1);
				const int32 Y1 = FMath::Clamp(Y0 + 1, 0, SH - 1);
				const float FY = FMath::Clamp(SY - Y0, 0.f, 1.f);
				for (int32 X = 0; X < W; ++X)
				{
					const float SX = (X + 0.5f) * SW / static_cast<float>(W) - 0.5f;
					const int32 X0 = FMath::Clamp(FMath::FloorToInt(SX), 0, SW - 1);
					const int32 X1 = FMath::Clamp(X0 + 1, 0, SW - 1);
					const float FX = FMath::Clamp(SX - X0, 0.f, 1.f);
					const FColor& C00 = SrcPx[Y0 * SW + X0];
					const FColor& C10 = SrcPx[Y0 * SW + X1];
					const FColor& C01 = SrcPx[Y1 * SW + X0];
					const FColor& C11 = SrcPx[Y1 * SW + X1];
					auto Mix = [&](uint8 A, uint8 B, uint8 C, uint8 D) -> uint8
					{
						const float Top = FMath::Lerp(static_cast<float>(A), static_cast<float>(B), FX);
						const float Bot = FMath::Lerp(static_cast<float>(C), static_cast<float>(D), FX);
						return static_cast<uint8>(FMath::Clamp(FMath::RoundToInt(FMath::Lerp(Top, Bot, FY)), 0, 255));
					};
					FColor& Out = Pixels[Y * W + X];
					Out.R = Mix(C00.R, C10.R, C01.R, C11.R);
					Out.G = Mix(C00.G, C10.G, C01.G, C11.G);
					Out.B = Mix(C00.B, C10.B, C01.B, C11.B);
					Out.A = 255;
				}
			}
			bHasBackground = true;
		}
	}

	const FRouteSurvey* S = Track ? SurveyOf(Track) : nullptr;
	if (S && S->Map.Num() > 1)
	{
		TArray<FVector2f> Road;
		Road.Reserve(S->Map.Num());
		if (bHasBackground && MapWidth > 1.f && MapHeight > 1.f)
		{
			const float SX = W / MapWidth;
			const float SY = H / MapHeight;
			for (const FVector2f& Pt : S->Map)
			{
				Road.Add(FVector2f(Pt.X * SX, Pt.Y * SY));
			}
		}
		else
		{
			FVector2f Lo(1e9f, 1e9f), Hi(-1e9f, -1e9f);
			for (const FVector2f& Pt : S->Map)
			{
				Lo.X = FMath::Min(Lo.X, Pt.X);
				Lo.Y = FMath::Min(Lo.Y, Pt.Y);
				Hi.X = FMath::Max(Hi.X, Pt.X);
				Hi.Y = FMath::Max(Hi.Y, Pt.Y);
			}
			const float SpanX = FMath::Max(Hi.X - Lo.X, 1.f);
			const float SpanY = FMath::Max(Hi.Y - Lo.Y, 1.f);
			const float Pad = 40.f;
			const float ScaleFit = FMath::Min((W - 2.f * Pad) / SpanX, (H - 2.f * Pad) / SpanY);
			const FVector2f MidPt = (Lo + Hi) * 0.5f;
			const FVector2f DstMid(W * 0.5f, H * 0.5f);
			for (const FVector2f& Pt : S->Map)
			{
				Road.Add(DstMid + (Pt - MidPt) * ScaleFit);
			}
		}
		const FLinearColor Dark = Hex(0x080A09);
		const FLinearColor Accent = Rider() ? Rider()->Profile.Accent() : Hex(0xFFAD50);
		for (int32 I = 0; I + 1 < Road.Num(); ++I)
		{
			DrawSegment(Pixels.GetData(), W, H, Road[I], Road[I + 1], 4.2f, Dark, 0.88f);
		}
		int32 Island = 0;
		for (int32 I = 0; I + 1 < Road.Num(); ++I)
		{
			const float Share = static_cast<float>(I) / static_cast<float>(Road.Num() - 1);
			while (Island + 1 < S->Islands.Num() && S->Islands[Island + 1].Key <= Share)
			{
				++Island;
			}
			const FLinearColor Col =
			    S->Islands.IsValidIndex(Island) ? IslandColour(S->Islands[Island].Value, Map) : Accent;
			DrawSegment(Pixels.GetData(), W, H, Road[I], Road[I + 1], 2.4f, Col, 1.f);
		}
		DrawDisc(Pixels.GetData(), W, H, Road[0], 7.5f, Ink);
		DrawDisc(Pixels.GetData(), W, H, Road[0], 4.8f, Accent);
	}

	const FImageView View(Pixels.GetData(), W, H, EGammaSpace::sRGB);
	TArray64<uint8> Png64;
	if (FImageUtils::CompressImage(Png64, TEXT("png"), View) && Png64.Num() > 0 &&
	    Png64.Num() <= static_cast<int64>(MAX_int32))
	{
		SharePreviewPng.SetNumUninitialized(static_cast<int32>(Png64.Num()));
		FMemory::Memcpy(SharePreviewPng.GetData(), Png64.GetData(), static_cast<SIZE_T>(Png64.Num()));
		SharePreviewTexture = FImageUtils::ImportBufferAsTexture2D(SharePreviewPng);
		if (SharePreviewTexture)
		{
			SharePreviewBrush.SetResourceObject(SharePreviewTexture);
			SharePreviewBrush.ImageSize = FVector2D(W, H);
			SharePreviewBrush.DrawAs = ESlateBrushDrawType::RoundedBox;
		}
	}
}

void URideMenu::SubmitShare()
{
	IWorkshopProvider* Workshop = VeloverseWorkshop::Provider();
	ARidePawn* Pawn = Rider();
	if (!Workshop || !Pawn || !Pawn->CustomRoutes.IsValidIndex(ShareCustomIndex) || bShareBusy)
	{
		return;
	}
	bShareNaming = false;
	const std::string CleanUtf8 = Veloverse::SharedRoute::CleanName(TCHAR_TO_UTF8(*ShareName));
	if (CleanUtf8.empty())
	{
		bShareDone = true;
		bShareOk = false;
		ShareStatus = TEXT("Enter a name for this route.");
		Invalidate(EInvalidateWidgetReason::Paint);
		return;
	}
	const ARidePawn::FCustomRoute& Cr = Pawn->CustomRoutes[ShareCustomIndex];
	Veloverse::SharedRoute::FFile File;
	const FString MapId = Cr.MapId.IsEmpty() ? Pawn->CurrentMapId() : Cr.MapId;
	File.Map = TCHAR_TO_UTF8(*MapId);
	File.Roads = Veloverse::SharedRoute::RoadsVersion;
	File.bLoop = Cr.bLoop;
	for (const FString& S : Cr.Stops)
	{
		File.Stops.push_back(TCHAR_TO_UTF8(*S));
	}
	if (Veloverse::SharedRoute::Write(File).empty())
	{
		bShareDone = true;
		bShareOk = false;
		ShareStatus = TEXT("This route can't be shared right now.");
		Invalidate(EInvalidateWidgetReason::Paint);
		return;
	}
	FWorkshopPublishRequest Request;
	Request.ExistingId = Cr.WorkshopId;
	Request.Title = UTF8_TO_TCHAR(CleanUtf8.c_str());
	Request.File = MoveTemp(File);
	Request.PreviewPng = SharePreviewPng;
	const bool bWasUpdate = !Request.ExistingId.IsEmpty();
	const int32 TargetCustomIdx = ShareCustomIndex;
	bShareBusy = true;
	ShareStatus = bWasUpdate ? TEXT("Updating shared route...") : TEXT("Sharing route...");
	TWeakObjectPtr<URideMenu> WeakThis(this);
	Workshop->Publish(Request,
	                  [WeakThis, TargetCustomIdx, bWasUpdate](const FWorkshopPublishResult& Result)
	                  {
		                  URideMenu* Self = WeakThis.Get();
		                  if (!Self)
		                  {
			                  return;
		                  }
		                  Self->bShareBusy = false;
		                  Self->bShareDone = true;
		                  Self->bShareOk = Result.bOk;
		                  if (Result.bOk)
		                  {
			                  Self->ShareResultId = Result.ItemId;
			                  Self->ShareStatus = bWasUpdate
			                                          ? FString::Printf(TEXT("Updated shared route #%s."), *Result.ItemId)
			                                          : FString::Printf(TEXT("Shared! Item #%s is ready."), *Result.ItemId);
			                  if (ARidePawn* R = Self->Rider())
			                  {
				                  R->SetCustomRouteWorkshopId(TargetCustomIdx, Result.ItemId);
				                  R->RefreshSharedRoutes();
			                  }
			                  Self->SurveyRoutes();
			                  if (IWorkshopProvider* W = VeloverseWorkshop::Provider())
			                  {
				                  W->OpenItemPage(Result.ItemId);
			                  }
		                  }
		                  else
		                  {
			                  Self->ShareStatus = Result.Error.IsEmpty()
			                                          ? FString(TEXT("Could not share this route."))
			                                          : Result.Error;
		                  }
		                  Self->Invalidate(EInvalidateWidgetReason::Paint);
	                  });
	Invalidate(EInvalidateWidgetReason::Paint);
}

void URideMenu::PaintShareRoute(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	ARidePawn* Pawn = C.Pawn;
	Shade(P, C.W, 0.72f);
	if (!Pawn || !Pawn->CustomRoutes.IsValidIndex(ShareCustomIndex) || !VeloverseWorkshop::Provider())
	{
		PaintHeader(C, TEXT("Share route"));
		return;
	}
	const ARidePawn::FCustomRoute& Cr = Pawn->CustomRoutes[ShareCustomIndex];
	const bool bUpdating = !Cr.WorkshopId.IsEmpty();
	PaintHeader(C, bUpdating ? TEXT("Update shared route") : TEXT("Share route"));

	const float Margin = FMath::Clamp(C.W * 0.033f, 32.f, 64.f);
	const float RightEdge = C.W - Margin;
	const float TotalW = FMath::Max(RightEdge - Margin, 640.f);
	const float ColGap = FMath::Clamp(TotalW * 0.035f, 32.f, 64.f);
	const float PicW = FMath::Clamp(TotalW * 0.44f, 480.f, 720.f);
	const float Aspect = (MapWidth > 1.f && MapHeight > 1.f) ? (MapHeight / MapWidth) : (9.f / 16.f);
	const float PicH = FMath::Clamp(PicW * Aspect, 360.f, 600.f);
	const float PicX = Margin, PicY = 148.f;

	if (SharePreviewTexture)
	{
		SharePreviewBrush.OutlineSettings = FSlateBrushOutlineSettings(16.f * P.S);
		SharePreviewBrush.OutlineSettings.RoundingType = ESlateBrushRoundingType::FixedRadius;
		P.Image(PicX, PicY, PicW, PicH, &SharePreviewBrush);
		P.Border(PicX, PicY, PicW, PicH, 16.f, InkA(0.16f));
	}
	else
	{
		C.Panel(PicX, PicY, PicW, PicH);
		P.Text(PicX + PicW * 0.5f, PicY + PicH * 0.5f + 6.f, TEXT("Map picture unavailable"),
		       P.Font("Medium", 16.f), Muted, EAlign::Centre);
	}

	// Compact route stats beneath the map picture.
	const FRouteSurvey* S = SurveyOf(Cr.Track.Get());
	const float StatsY = PicY + PicH + 46.f;
	if (S)
	{
		Stat(P, PicX, StatsY, U::Number(U::Long(S->Km * 1000.0), 1), U::LongUnit(), TEXT("Distance"), 30.f);
		Stat(P, PicX + PicW * 0.28f, StatsY, Thousands(U::Height(S->Climb)), U::HeightUnit(), TEXT("Climbing"), 30.f);
		Stat(P, PicX + PicW * 0.56f, StatsY, FString::FromInt(Cr.Stops.Num()), TEXT(""), TEXT("Stops"), 30.f);
		Stat(P, PicX + PicW * 0.78f, StatsY, Cr.bLoop ? TEXT("Loop") : TEXT("One way"), TEXT(""), TEXT("Format"), 26.f);
	}

	// Right column: route name, edit-stops link, Workshop terms line, actions and status.
	const float Dx = PicX + PicW + ColGap;
	const float Dw = FMath::Max(RightEdge - Dx, 360.f);
	float Y = 166.f;

	P.Text(Dx, Y, bUpdating ? TEXT("Update your route on the Workshop") : TEXT("Share your route on the Workshop"),
	       P.Serif(38.f), C.Accent);
	Y += 38.f;
	P.Wrap(Dx, Y, Dw, 24.f,
	       TEXT("Only the map, loop setting and stops are uploaded as route.json. "
	            "Riders see the title you enter below and this map picture."),
	       P.Font("Medium", 16.f), Soft, 3);
	Y += 72.f;

	if (bUpdating)
	{
		P.Round(Dx, Y, Dw, 44.f, 10.f, WithAlpha(C.Accent, 0.1f));
		P.Border(Dx, Y, Dw, 44.f, 10.f, WithAlpha(C.Accent, 0.35f));
		P.Text(Dx + 16.f, Mid(Y + 22.f, 15.f),
		       FString::Printf(TEXT("Already shared as item #%s — sharing again updates it."), *Cr.WorkshopId),
		       P.Font("Medium", 15.f), Ink);
		Y += 64.f;
	}

	Label(P, Dx, Y, TEXT("Name"));
	Y += 12.f;
	const float EditW = C.ButtonWidth(TEXT("Edit route"), 15.f, false, 18.f);
	const float NameW = FMath::Max(200.f, Dw - EditW - 12.f);
	const bool bTyping = bShareNaming;
	const float NL = C.Lift(TEXT("share_name"));
	P.Round(Dx, Y, NameW, 52.f, 12.f, InkA(bTyping || NL > 0.01f ? 0.1f : 0.05f));
	P.Border(Dx, Y, NameW, 52.f, 12.f, bTyping ? C.Accent : InkA(0.22f + 0.1f * NL));
	const FString ShownName = ShareName.IsEmpty() && !bTyping
	                              ? FString(TEXT("Name your route"))
	                              : ShareName + (bTyping ? TEXT("|") : TEXT(""));
	P.Text(Dx + 18.f, Mid(Y + 26.f, 18.f), P.Fit(ShownName, P.Font("Bold", 18.f), NameW - 36.f), P.Font("Bold", 18.f),
	       ShareName.IsEmpty() ? Muted : Ink);
	C.Ring(TEXT("share_name"), Dx, Y, NameW, 52.f, 12.f);
	C.Hit(TEXT("share_name"), Dx, Y, NameW, 52.f).OnClick = [M] { M->bShareNaming = true; };

	const int32 EditIdx = ShareCustomIndex;
	C.Button(TEXT("share_edit"), Dx + NameW + 12.f, Y + 2.f, EditW, 48.f, TEXT("Edit route"), EButton::Outline,
	         [M, EditIdx] { M->OpenCustomRouteEditor(EditIdx, true); }, nullptr, 15.f);
	Y += 86.f;

	// Workshop terms notice with clickable link (.ai/steam-workshop.md).
	const FSlateFontInfo TermsFont = P.Font("Medium", 16.f);
	const FString Prefix = TEXT("By submitting this item, you agree to the ");
	const FString LinkText = TEXT("workshop terms of service");
	const float PrefixW = P.Width(Prefix, TermsFont);
	const float LinkW = P.Width(LinkText, TermsFont);
	const float TermsH = 34.f;
	if (PrefixW + LinkW <= Dw)
	{
		P.Text(Dx, Mid(Y + TermsH * 0.5f, 16.f), Prefix, TermsFont, Soft);
		const float LinkX = Dx + PrefixW;
		const float TL = C.Lift(TEXT("share_terms"));
		P.Text(LinkX, Mid(Y + TermsH * 0.5f, 16.f), LinkText, TermsFont,
		       TL > 0.01f ? Ink : C.Accent);
		P.Lines({FVector2f(LinkX, Y + TermsH * 0.5f + 10.f), FVector2f(LinkX + LinkW, Y + TermsH * 0.5f + 10.f)},
		        TL > 0.01f ? Ink : WithAlpha(C.Accent, 0.8f), 1.4f);
		C.Ring(TEXT("share_terms"), LinkX - 4.f, Y, LinkW + 8.f, TermsH, 6.f);
		C.Hit(TEXT("share_terms"), LinkX - 4.f, Y, LinkW + 8.f, TermsH).OnClick = []
		{ FPlatformProcess::LaunchURL(VeloverseWorkshop::TermsUrl, nullptr, nullptr); };
		Y += 56.f;
	}
	else
	{
		P.Text(Dx, Mid(Y + 14.f, 16.f), Prefix.TrimEnd(), TermsFont, Soft);
		Y += 28.f;
		const float TL = C.Lift(TEXT("share_terms"));
		P.Text(Dx, Mid(Y + 14.f, 16.f), LinkText, TermsFont, TL > 0.01f ? Ink : C.Accent);
		P.Lines({FVector2f(Dx, Y + 24.f), FVector2f(Dx + LinkW, Y + 24.f)},
		        TL > 0.01f ? Ink : WithAlpha(C.Accent, 0.8f), 1.4f);
		C.Ring(TEXT("share_terms"), Dx - 4.f, Y, LinkW + 8.f, TermsH, 6.f);
		C.Hit(TEXT("share_terms"), Dx - 4.f, Y, LinkW + 8.f, TermsH).OnClick = []
		{ FPlatformProcess::LaunchURL(VeloverseWorkshop::TermsUrl, nullptr, nullptr); };
		Y += 52.f;
	}

	// Primary action + back / open page.
	const bool bCanShare = !bShareBusy && !ShareName.TrimStartAndEnd().IsEmpty();
	const FString SubmitLabel = bUpdating ? TEXT("Update shared route") : TEXT("Share route");
	const float SubmitW = FMath::Max(240.f, C.ButtonWidth(SubmitLabel, 22.f, false, 28.f));
	if (bCanShare)
	{
		C.Button(TEXT("share_submit"), Dx, Y, SubmitW, 60.f, SubmitLabel, EButton::Primary, [M] { M->SubmitShare(); },
		         nullptr, 22.f, true, 12.f);
	}
	else
	{
		P.Round(Dx, Y, SubmitW, 60.f, 12.f, WithAlpha(C.Accent, 0.22f));
		P.Border(Dx, Y, SubmitW, 60.f, 12.f, WithAlpha(C.Accent, 0.35f));
		P.Text(Dx + SubmitW * 0.5f, Mid(Y + 30.f, 22.f), SubmitLabel, P.Serif(22.f), InkA(0.45f), EAlign::Centre);
	}
	float BtnX = Dx + SubmitW + 14.f;
	const float BackW = C.ButtonWidth(TEXT("Back"), 17.f, false, 24.f);
	C.Button(TEXT("share_back"), BtnX, Y + 6.f, BackW, 48.f, TEXT("Back"), EButton::Outline, [M] { M->GoBack(); },
	         nullptr, 17.f);
	BtnX += BackW + 14.f;
	if (bShareOk && !ShareResultId.IsEmpty())
	{
		const float OpenW = C.ButtonWidth(TEXT("Open item page"), 17.f, false, 22.f);
		if (BtnX + OpenW <= RightEdge + 4.f)
		{
			const FString ItemId = ShareResultId;
			C.Button(TEXT("share_open"), BtnX, Y + 6.f, OpenW, 48.f, TEXT("Open item page"), EButton::Outline,
			         [ItemId]
			         {
				         if (IWorkshopProvider* W = VeloverseWorkshop::Provider())
				         {
					         W->OpenItemPage(ItemId);
				         }
			         },
			         nullptr, 17.f);
		}
	}
	Y += 86.f;

	if (!ShareStatus.IsEmpty())
	{
		const FLinearColor Tone = bShareBusy ? C.Accent : bShareOk ? Ok : Heart;
		P.Round(Dx, Y, Dw, 60.f, 12.f, WithAlpha(Tone, 0.1f));
		P.Border(Dx, Y, Dw, 60.f, 12.f, WithAlpha(Tone, 0.45f));
		P.Text(Dx + 20.f, Mid(Y + 30.f, 17.f), P.Fit(ShareStatus, P.Font("Bold", 17.f), Dw - 40.f), P.Font("Bold", 17.f),
		       Tone);
	}
}

void URideMenu::PaintSharedDetail(FPaintContext& C, int32 SharedIdx, float DetailX, float DetailW,
                                  float RightEdge) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	ARidePawn* Pawn = C.Pawn;
	if (!Pawn || !Pawn->SharedRoutes.IsValidIndex(SharedIdx))
	{
		return;
	}
	const ARidePawn::FSharedRouteEntry& Entry = Pawn->SharedRoutes[SharedIdx];
	const FString Reason = UTF8_TO_TCHAR(Veloverse::SharedRoute::Message(Entry.Why));
	FString Explanation;
	switch (Entry.Why)
	{
	case Veloverse::SharedRoute::EWhy::NeedsMap:
		Explanation = TEXT("This route is for a map that isn't installed.");
		break;
	case Veloverse::SharedRoute::EWhy::NoLongerFits:
		Explanation = TEXT("The roads this route uses have changed or don't connect.");
		break;
	default:
		Explanation = TEXT("This shared file couldn't be verified.");
		break;
	}

	const float TitleSz = FMath::Clamp(DetailW * 0.056f, 40.f, 64.f);
	P.Text(DetailX - 4.f, 186.f, P.Fit(Entry.Name, P.Serif(TitleSz), DetailW), P.Serif(TitleSz), Muted);
	P.Text(DetailX, 226.f, Reason, P.Font("Bold", 20.f), Faint);

	const float ColGapDetail = FMath::Clamp(DetailW * 0.035f, 20.f, 40.f);
	const float MapX = DetailX, MapY = 264.f;
	const float MapMaxW = FMath::Clamp((DetailW - ColGapDetail) * 0.49f, 220.f, 567.f);
	const float K = FMath::Min(MapMaxW / FMath::Max(MapWidth, 1.f), 484.f / FMath::Max(MapHeight, 1.f));
	const float Mw = MapTexture ? MapWidth * K : MapMaxW;
	const float Mh = MapTexture ? MapHeight * K : 484.f;
	P.Round(MapX, MapY, Mw, Mh, 16.f, WithAlpha(Night, 0.55f));
	P.Border(MapX, MapY, Mw, Mh, 16.f, InkA(0.08f));
	P.Text(MapX + Mw * 0.5f, MapY + Mh * 0.5f - 10.f, Reason, P.Font("Bold", 20.f), Muted, EAlign::Centre);
	P.Wrap(MapX + 36.f, MapY + Mh * 0.5f + 22.f, Mw - 72.f, 22.f, Explanation, P.Font("Medium", 15.f), Faint, 3);

	const float Dx = MapX + Mw + ColGapDetail, Dw = FMath::Max(RightEdge - Dx, 220.f);
	P.Wrap(Dx, 304.f, Dw, 26.f, Explanation, P.Font("Medium", 17.f), Muted, 3);

	// Greyed-out Ride button (no hit box).
	P.Round(Dx, 686.f, Dw, 68.f, 12.f, InkA(0.04f));
	P.Border(Dx, 686.f, Dw, 68.f, 12.f, InkA(0.12f));
	P.Text(Dx + Dw * 0.5f, Mid(720.f, 28.f), TEXT("Ride"), P.Serif(28.f), InkA(0.28f), EAlign::Centre);

	// Quiet action row: greyed-out Edit copy, active Open page, active Remove.
	const float SubW = (Dw - 20.f) / 3.f;
	P.Round(Dx, 764.f, SubW, 42.f, 12.f, InkA(0.02f));
	P.Text(Dx + SubW * 0.5f, Mid(785.f, 15.f), TEXT("Edit copy"), P.Font("Medium", 15.f), InkA(0.28f), EAlign::Centre);

	const FString ItemId = Entry.ItemId;
	C.Button(TEXT("shared_open"), Dx + SubW + 10.f, 764.f, SubW, 42.f, TEXT("Open page"), EButton::Quiet,
	         [ItemId]
	         {
		         if (IWorkshopProvider* W = VeloverseWorkshop::Provider())
		         {
			         W->OpenItemPage(ItemId);
		         }
	         },
	         nullptr, 15.f);
	C.Button(TEXT("shared_remove"), Dx + 2.f * (SubW + 10.f), 764.f, SubW, 42.f, TEXT("Remove"), EButton::Quiet,
	         [M, SharedIdx]
	         {
		         M->PendingShared = SharedIdx;
		         M->RemoveSelectedShared();
	         },
	         nullptr, 15.f);
}
