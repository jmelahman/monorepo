// The Kit page: what the rider wears and rides. Every part's options as named tiles in one long
// list in the middle, a section a part, the sidebar at the left marking the one in view, and at the right the rider on a turntable, seen close up on the part
// being chosen (ARidePawn::KitPreview). Every pick is worn and saved as it's clicked.
//
// The tiles are photographs of the game's own rider and bikes (scripts/bake_kit_tiles.py): each
// part once in black and once in white, which mixed give it in any colour, so a colour added to
// RiderKit.h or RideRewards.h has its tile without another picture.
#include "RideMenu.h"

#include "Engine/Texture2D.h"
#include "ImageCore.h"
#include "ImageUtils.h"
#include "Misc/Paths.h"
#include "RideMenuStyle.h"
#include "RidePawn.h"
#include "RiderKit.h"
#include "RiderShapes.h"

using namespace VeloverseMenu;

namespace
{
namespace K = Veloverse::Kit;
namespace S = Veloverse::Shapes;
namespace KS = Veloverse::KitSections;

constexpr int32 KitTabs = static_cast<int32>(ERideKitTab::Count);

// What a section dresses, or K::Parts for the ones that aren't a single part.
int32 PartOf(ERideKitTab Tab)
{
	switch (Tab)
	{
	case ERideKitTab::Helmet: return K::Helmet;
	case ERideKitTab::Jersey: return K::Jersey;
	case ERideKitTab::Bibs: return K::Shorts;
	case ERideKitTab::Socks: return K::Socks;
	case ERideKitTab::Shoes: return K::Shoes;
	case ERideKitTab::Gloves: return K::Gloves;
	default: return K::Parts;
	}
}

EKitView ViewOf(ERideKitTab Tab)
{
	switch (Tab)
	{
	case ERideKitTab::Helmet: return EKitView::Head;
	case ERideKitTab::Jersey: return EKitView::Torso;
	case ERideKitTab::Bibs: return EKitView::Legs;
	case ERideKitTab::Socks: return EKitView::Socks;
	case ERideKitTab::Shoes: return EKitView::Shoes;
	case ERideKitTab::Gloves: return EKitView::Hands;
	case ERideKitTab::Bike: return EKitView::Bike;
	case ERideKitTab::Rider: return EKitView::Rider;
	default: return EKitView::Whole;
	}
}

FString PickName(int32 Part, int32 Pick)
{
	const K::FPart& Kp = K::Part(Part);
	if (Pick < 0)
	{
		return TEXT("Original"); // the colour the body came in, which no swatch has
	}
	if (Pick < Kp.Swatches.Num())
	{
		return Kp.Swatches[Pick].Name;
	}
	const Veloverse::FReward* Reward = K::KitReward(Pick - Kp.Swatches.Num());
	return Reward ? FString(UTF8_TO_TCHAR(Reward->Name)) : FString();
}

FString TileKey(const TCHAR* Kind, int32 I) { return FString::Printf(TEXT("%s%d"), Kind, I); }

// A tile's picture is 210 frame units wide: 117 high with the name over its foot, or 173 with the
// name in a strip below.
constexpr float TileW = 210.f, TileH = 117.f, TallPicture = 173.f, TallH = 212.f, TileGap = 14.f;
// The white the photographs were taken in, linear.
constexpr float TileWhite = 0.8f;

int32 PictureHeight(int32 WidthPx, bool bTall)
{
	return FMath::Max(1, FMath::RoundToInt32(WidthPx * (bTall ? TallPicture : TileH) / TileW));
}

// A photograph at W x H, linear; empty if it isn't there.
TArray<FLinearColor> ReadPicture(const FString& Name, int32 W, int32 H)
{
	TArray<FLinearColor> Out;
	const FString File = FPaths::ConvertRelativePathToFull(FPaths::ProjectContentDir() /
	                                                       FString::Printf(TEXT("Menu/Kit/%s.jpg"), *Name));
	FImage Full, Sized;
	if (!FPaths::FileExists(File) || !FImageUtils::LoadImage(*File, Full))
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE kit tiles: no picture at %s"), *File);
		return Out;
	}
	Full.ChangeFormat(ERawImageFormat::BGRA8, EGammaSpace::sRGB);
	FImageCore::ResizeImageAllocDest(Full, Sized, W, H);
	Sized.ChangeFormat(ERawImageFormat::BGRA8, EGammaSpace::sRGB);
	const TArrayView64<FColor> Pixels = Sized.AsBGRA8();
	Out.Reserve(static_cast<int32>(Pixels.Num()));
	for (const FColor& Px : Pixels)
	{
		Out.Add(FLinearColor(Px));
	}
	return Out;
}
} // namespace

// ---- The tiles' pictures -------------------------------------------------------------------------

void URideMenu::DropKitTiles()
{
	KitPlan.Reset();
	KitPictures.Empty();
	KitSources.Empty();
	KitPlannedPx = 0;
	KitPlannedSkin = -1;
}

// No gloves has photographs of its own: the hand without the mitt's cuff and knit, in the skin worn.
void URideMenu::PlanBareHand(int32 Skin, int32 At)
{
	FKitPlan Plan;
	Plan.Key = TileKey(K::Part(K::Gloves).Key, 0);
	Plan.Base = TEXT("bare_black");
	Plan.Layers.Emplace(TEXT("bare_white"), K::SwatchColour(K::Skin, Skin));
	// A skin changed again before the last picture was mixed: that one mustn't land on top of this.
	KitPlan.RemoveAll([&Plan](const FKitPlan& Old) { return Old.Key == Plan.Key; });
	KitPlan.Insert(MoveTemp(Plan), FMath::Min(At, KitPlan.Num()));
}

// Every section's tiles, in the order they're drawn.
void URideMenu::PlanKitTiles(int32 WidthPx, int32 Skin)
{
	DropKitTiles();
	KitPlannedPx = WidthPx;
	KitPlannedSkin = Skin;
	auto Part = [this, Skin](int32 Which)
	{
		const FString Name = K::Part(Which).Key;
		for (int32 I = 0; I < K::SwatchCount(Which); ++I)
		{
			if (Which == K::Gloves && I == 0)
			{
				PlanBareHand(Skin, KitPlan.Num());
				continue;
			}
			FKitPlan& Plan = KitPlan.AddDefaulted_GetRef();
			Plan.Key = TileKey(*Name, I);
			Plan.Base = Name + TEXT("_black");
			Plan.Layers.Emplace(Name + TEXT("_white"), K::SwatchColour(Which, I));
		}
	};
	auto Whole = [this](const FString& Key, const FString& Picture)
	{
		FKitPlan& Plan = KitPlan.AddDefaulted_GetRef();
		Plan.Key = Key;
		Plan.Base = Picture;
		Plan.bTall = true;
	};
	for (int32 I = 0; I < static_cast<int32>(UE_ARRAY_COUNT(S::Bodies)); ++I)
	{
		Whole(TileKey(TEXT("body"), I), FString(TEXT("body_")) + UTF8_TO_TCHAR(S::Bodies[I].Key));
	}
	Part(K::Skin);
	for (int32 I = 0; I < static_cast<int32>(S::BikeCount); ++I)
	{
		Whole(TileKey(TEXT("bike"), I), FString(TEXT("bike_")) + UTF8_TO_TCHAR(S::Bikes[I].Key));
	}
	for (int32 I = 0; I < K::KitCount(); ++I)
	{
		Whole(TileKey(TEXT("outfit"), I), TEXT("outfit_black"));
		for (int32 Which = K::Jersey; Which <= K::Shoes; ++Which)
		{
			KitPlan.Last().Layers.Emplace(FString(TEXT("outfit_")) + K::Part(Which).Key,
			                              K::SwatchColour(Which, K::KitSwatchIndex(Which, I)));
		}
	}
	for (const int32 Which : {K::Helmet, K::Jersey, K::Accent, K::Shorts, K::Socks, K::Shoes, K::Gloves})
	{
		Part(Which);
	}
}

void URideMenu::MakeKitTiles()
{
	const ARidePawn* Pawn = Rider();
	if (Current != ERideMenuPage::Kit || !Pawn)
	{
		if (KitPlannedPx > 0)
		{
			DropKitTiles();
		}
		return;
	}
	// As many pixels as the tile covers, up to the photographs' own size.
	const int32 WidthPx = FMath::Clamp(FMath::RoundToInt32(TileW * Scale * PixelScale), 64, 420);
	const int32 Skin = Pawn->KitWorn(K::Skin);
	if (WidthPx != KitPlannedPx)
	{
		PlanKitTiles(WidthPx, Skin);
	}
	else if (Skin != KitPlannedSkin)
	{
		KitPlannedSkin = Skin;
		PlanBareHand(Skin, 0);
	}
	const double Began = FPlatformTime::Seconds();
	while (!KitPlan.IsEmpty() && FPlatformTime::Seconds() - Began < 0.004)
	{
		const int32 Next = FMath::Max(
		    0, KitPlan.IndexOfByPredicate([this](const FKitPlan& P) { return KitInView.Contains(P.Key); }));
		const FKitPlan Plan = KitPlan[Next];
		KitPlan.RemoveAt(Next);
		const int32 H = PictureHeight(WidthPx, Plan.bTall);
		auto Source = [&](const FString& Name) -> const TArray<FLinearColor>&
		{
			if (const TArray<FLinearColor>* Known = KitSources.Find(Name))
			{
				return *Known;
			}
			return KitSources.Add(Name, ReadPicture(Name, WidthPx, H));
		};
		TArray<FLinearColor> Mixed = Source(Plan.Base);
		if (Mixed.Num() != WidthPx * H)
		{
			continue; // the tile keeps its plain colour
		}
		const TArray<FLinearColor> Black = Mixed;
		for (const TPair<FString, FLinearColor>& Each : Plan.Layers)
		{
			const TArray<FLinearColor>& White = Source(Each.Key);
			if (White.Num() != Mixed.Num())
			{
				continue;
			}
			const FLinearColor Colour = Each.Value / TileWhite;
			for (int32 I = 0; I < Mixed.Num(); ++I)
			{
				Mixed[I].R += FMath::Max(White[I].R - Black[I].R, 0.f) * Colour.R;
				Mixed[I].G += FMath::Max(White[I].G - Black[I].G, 0.f) * Colour.G;
				Mixed[I].B += FMath::Max(White[I].B - Black[I].B, 0.f) * Colour.B;
			}
		}
		TArray<FColor> Pixels;
		Pixels.SetNumUninitialized(Mixed.Num());
		for (int32 Y = 0; Y < H; ++Y)
		{
			// A name over the picture's foot reads on any colour: it darkens towards the bottom.
			const float Foot = FMath::Clamp((static_cast<float>(Y) / H - 0.5f) / 0.5f, 0.f, 1.f);
			const float Keep = Plan.bTall ? 1.f : FMath::Lerp(1.f, 0.12f, FMath::SmoothStep(0.f, 1.f, Foot));
			for (int32 X = 0; X < WidthPx; ++X)
			{
				FLinearColor Px = Mixed[Y * WidthPx + X] * Keep;
				Px.A = 1.f;
				Pixels[Y * WidthPx + X] = Px.ToFColorSRGB();
			}
		}
		const TConstArrayView64<uint8> Bytes(reinterpret_cast<const uint8*>(Pixels.GetData()), Pixels.Num() * sizeof(FColor));
		if (UTexture2D* Texture = UTexture2D::CreateTransient(WidthPx, H, PF_B8G8R8A8, NAME_None, Bytes))
		{
			Texture->SRGB = true;
			Texture->Filter = TF_Bilinear;
			Texture->LODGroup = TEXTUREGROUP_UI;
			Texture->UpdateResource();
			KitPictures.Add(Plan.Key, Texture);
		}
		if (KitPlan.IsEmpty())
		{
			KitSources.Empty(); // only the finished pictures are kept
			UE_LOG(LogTemp, Display, TEXT("RIDE kit tiles: %d pictures %d px wide"), KitPictures.Num(), WidthPx);
		}
	}
}

// ---- The page ------------------------------------------------------------------------------------

void URideMenu::SetKitTab(ERideKitTab Now)
{
	KitJump = static_cast<int32>(Now);
	KitTab = Now;
	bKitByFocus = false;
	Focus = DefaultFocus();
	KitScrollFocus = Focus;
	Invalidate(EInvalidateWidgetReason::Paint);
}

void URideMenu::ScrollKit(float By)
{
	KitJump = INDEX_NONE; // the rider's own scroll takes over
	bKitByFocus = false;
	KitScrollFocus.Reset(); // the keys bring their tile back into view
	KitScroll = FMath::Clamp(KitScroll + By, 0.f, KitScrollMax);
	Invalidate(EInvalidateWidgetReason::Paint);
}

FString URideMenu::KitState() const
{
	return FString::Printf(TEXT("mark %d view %d scroll %.0f of %.0f focus %s, paint %.2f ms"), static_cast<int32>(KitTab),
	                       KitSettled.Shown, KitScroll, KitScrollMax, *Focus, KitPaintMs);
}

void URideMenu::PaintKit(FPaintContext& C) const
{
	const double Began = FPlatformTime::Seconds();
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	ARidePawn* Pawn = C.Pawn;
	P.Rect(0.f, 0.f, C.W, 1080.f, WithAlpha(Night, 0.6f));
	PaintHeader(C, TEXT("Kit"));
	const FLinearColor Lit = FMath::Lerp(C.Accent, FLinearColor::White, 0.45f);

	constexpr float Top = 150.f, High = 866.f, Bottom = Top + High;
	static const TCHAR* const Names[KitTabs] = {TEXT("Rider"), TEXT("Bike"), TEXT("Outfits"), TEXT("Helmet"), TEXT("Jersey"),
	                                            TEXT("Bibs"),  TEXT("Socks"), TEXT("Shoes"),  TEXT("Gloves")};
	// The sidebar, with room under its entries for three more. Drawn once the list has said which
	// section is in view.
	auto Sidebar = [&]
	{
		C.Panel(64.f, Top, 240.f, High);
		for (int32 I = 0; I < KitTabs; ++I)
		{
			const FString Key = TileKey(TEXT("kittab"), I);
			const float Y = 166.f + I * 64.f;
			const bool bOn = static_cast<int32>(M->KitTab) == I;
			const float L = C.Lift(Key);
			if (bOn || L > 0.001f)
			{
				P.Round(80.f, Y, 208.f, 60.f, 12.f, bOn ? WithAlpha(C.Accent, 0.14f) : InkA(0.07f * L));
			}
			P.Text(103.f, Mid(Y + 30.f, 19.f), Names[I], P.Font("Bold", 19.f), bOn ? Lit : Ink);
			C.Ring(Key, 80.f, Y, 208.f, 60.f, 12.f);
			C.Hit(Key, 80.f, Y, 208.f, 60.f).OnClick = [M, I] { M->SetKitTab(static_cast<ERideKitTab>(I)); };
		}
	};
	if (!Pawn)
	{
		Sidebar();
		return;
	}
	const FRideProfile& Profile = Pawn->Profile;
	auto Edit = [M](auto Change)
	{
		if (ARidePawn* R = M->Rider())
		{
			FRideProfile Changed = R->Profile;
			Change(Changed);
			R->SetProfile(Changed);
		}
	};

	// The options: three tiles across, or two where the screen is narrow, so the preview keeps a
	// good share of it. A wider screen gives all it adds to the preview.
	const int32 Across = C.W >= 1700.f ? 3 : 2;
	const float Px = 336.f, Pad = 33.f;
	const float Pw = Across * TileW + (Across - 1) * TileGap + 2.f * Pad;
	const float Left = Px + Pad;
	C.Panel(Px, Top, Pw, High);
	const FSlateFontInfo HintFont = P.Font("Medium", 15.f);

	// One list, headings and all. A click scrolls it to its section a frame at a time.
	constexpr float ListTop = Top + 1.f, ListBottom = 1004.f, Heading = 115.f, Between = 34.f;
	if (M->KitJump != INDEX_NONE && KitScrollMax > 0.f)
	{
		const float To = FMath::Min(KitTops[M->KitJump], KitScrollMax);
		M->KitScroll = KS::Approach(KitScroll, To, C.Dt);
		if (KitScroll == To)
		{
			M->KitJump = INDEX_NONE;
		}
	}
	KitScroll = FMath::Clamp(KitScroll, 0.f, KitScrollMax);
	const float ClipX = Px + 1.f, ClipW = Pw - 2.f;
	const bool bKeyMoved = bKeys && Focus != KitScrollFocus;
	float Y = Top - KitScroll; // what comes next
	int32 Column = 0, Section = 0;
	float RowH = 0.f, SectionTop = 0.f, FirstRow = 0.f;
	float ScrollTo = KitScroll;
	float Tops[KitTabs] = {};
	M->KitInView.Reset();
	auto Seen = [&](float At, float H) { return At + H >= ListTop && At <= ListBottom; };
	auto EndRow = [&]
	{
		if (Column > 0)
		{
			Y += RowH + TileGap;
			Column = 0;
		}
	};
	auto Start = [&](ERideKitTab Which, const FString& Hint)
	{
		EndRow();
		Section = static_cast<int32>(Which);
		if (Section > 0)
		{
			Y += Between;
		}
		SectionTop = Y;
		Tops[Section] = Y + KitScroll - Top;
		if (Seen(Y, Heading))
		{
			P.Text(Left, Y + 65.f, Names[Section], P.Serif(36.f), Ink);
			P.Text(Left, Y + 93.f, P.Fit(Hint, HintFont, Pw - 2.f * Pad), HintFont, Muted);
		}
		Y += Heading;
		FirstRow = Y;
	};
	auto Group = [&](const TCHAR* Title)
	{
		EndRow();
		const bool bFirst = Y <= FirstRow;
		if (!bFirst)
		{
			Y += 20.f - TileGap;
		}
		if (Seen(Y, 32.f))
		{
			P.Text(Left, Mid(Y + 11.f, 13.f), FString(Title).ToUpper(), P.Font("Bold", 13.f, 0.14f), Muted);
		}
		Y += 32.f;
		if (bFirst)
		{
			FirstRow = Y;
		}
	};
	// One option. Plain is what it shows without a picture; Level is the one a locked bike needs.
	auto Tile = [&](const FString& Key, const FString& Name, const FLinearColor& Plain, bool bOn, float H, int32 Level,
	                TFunction<void()> Click)
	{
		const bool bTall = H > TileH + 1.f;
		const float X = Left + Column * (TileW + TileGap), At = Y;
		RowH = H;
		if (++Column == Across)
		{
			EndRow();
		}
		FHit& Out = C.Hit(Key, X, At, TileW, H);
		Out.ClipTop = ListTop;
		Out.ClipBottom = ListBottom;
		Out.Section = Section;
		Out.OnClick = MoveTemp(Click);
		if (bKeys && Focus == Key && KitScrollFocus != Key)
		{
			// The keys moved here: bring it into view, with its section's heading from the first row.
			const float Above = At <= FirstRow + 1.f ? SectionTop : At - 48.f;
			ScrollTo += FMath::Min(0.f, Above - ListTop) + FMath::Max(0.f, At + H + 16.f - ListBottom);
		}
		if (At + H < ListTop || At > ListBottom)
		{
			return;
		}
		M->KitInView.Add(Key);
		const float L = C.Lift(Key);
		const float PictureH = bTall ? TallPicture : H;
		const TObjectPtr<UTexture2D>* Picture = KitPictures.Find(Key);
		if (bTall)
		{
			P.Round(X, At, TileW, H, 12.f, InkA(0.05f + 0.05f * L));
		}
		if (Picture && *Picture)
		{
			const float R = 12.f * P.S;
			FSlateBrush Brush;
			Brush.SetResourceObject(*Picture);
			Brush.ImageSize = FVector2D((*Picture)->GetSizeX(), (*Picture)->GetSizeY());
			Brush.DrawAs = ESlateBrushDrawType::RoundedBox;
			Brush.OutlineSettings.RoundingType = ESlateBrushRoundingType::FixedRadius;
			Brush.OutlineSettings.CornerRadii = bTall ? FVector4(R, R, 0.f, 0.f) : FVector4(R, R, R, R);
			Brush.OutlineSettings.Width = 0.f;
			const float Light = Level > 0 ? 0.35f : 1.f;
			P.Image(X, At, TileW, PictureH, &Brush, FLinearColor(Light, Light, Light, 1.f));
		}
		else if (!bTall)
		{
			P.Round(X, At, TileW, PictureH, 12.f, Plain);
		}
		const FSlateFontInfo F = P.Font("Bold", 16.f);
		// Over a picture's darkened foot, in the strip below a tall one, or on the plain colour.
		const bool bOnPlain = !bTall && !(Picture && *Picture);
		const FLinearColor NameInk = bOnPlain ? TextOn(Plain) : bOn ? Lit : Level > 0 ? Muted : Ink;
		const float NameY = bTall ? At + PictureH + (H - PictureH) * 0.5f : At + H - 20.f;
		P.Text(X + 15.f, Mid(NameY, 16.f), P.Fit(Name, F, TileW - 30.f), F, NameInk);
		if (Level > 0)
		{
			const FString Needs = FString::Printf(TEXT("Level %d"), Level);
			const FSlateFontInfo Small = P.Font("Bold", 15.f);
			const float Wd = P.Width(Needs, Small) + 54.f, Px0 = X + (TileW - Wd) * 0.5f, Cy = At + PictureH * 0.5f;
			P.Round(Px0, Cy - 18.f, Wd, 36.f, 18.f, Hex(0x0A0C0B, 0.88f));
			P.Border(Px0, Cy - 18.f, Wd, 36.f, 18.f, InkA(0.22f));
			P.Icon(Icons::Lock, Px0 + 15.f, Cy - 8.f, 16.f, Ink);
			P.Text(Px0 + 38.f, Mid(Cy, 15.f), Needs, Small, Ink);
		}
		if (bOn)
		{
			P.Border(X, At, TileW, H, 12.f, C.Accent, 3.f);
			P.Disc(X + TileW - 24.f, At + 24.f, 14.f, C.Accent);
			P.Icon(Icons::Check, X + TileW - 32.f, At + 16.f, 16.f, C.OnAccent, 2.6f);
		}
		else
		{
			P.Border(X, At, TileW, H, 12.f, InkA(0.14f + 0.36f * L), 1.f + L);
		}
		C.Ring(Key, X, At, TileW, H, 12.f);
	};
	// A part's own colours, then the outfits', in one group.
	auto Colours = [&](int32 Which, float H)
	{
		const K::FPart& Kp = K::Part(Which);
		const int32 Worn = Pawn->KitWorn(Which);
		const auto Same = [Which](int32 A, int32 B)
		{
			return PickName(Which, A) == PickName(Which, B) &&
			       K::SwatchColour(Which, A).ToFColorSRGB() == K::SwatchColour(Which, B).ToFColorSRGB();
		};
		const int32 WornAs = Worn >= 0 && Worn < K::SwatchCount(Which) ? KS::DrawnAs(Worn, Same) : Worn;
		for (int32 I = 0; I < K::SwatchCount(Which); ++I)
		{
			if (KS::DrawnAs(I, Same) != I)
			{
				continue;
			}
			const bool bBare = Which == K::Gloves && I == 0;
			Tile(TileKey(Kp.Key, I), PickName(Which, I),
			     bBare ? K::SwatchColour(K::Skin, Pawn->KitWorn(K::Skin)) : K::SwatchColour(Which, I), I == WornAs, H, 0,
			     [Edit, Which, I] { Edit([Which, I](FRideProfile& Pr) { Pr.Kit[Which] = I; }); });
		}
	};

	P.Out.PushClip(FSlateClippingZone(P.G.ToPaintGeometry(FVector2f(ClipW * P.S, (ListBottom - ListTop) * P.S),
	                                                      FSlateLayoutTransform(FVector2f(ClipX * P.S, ListTop * P.S)))));
	FString Wears[KitTabs]; // the preview's caption, for each section
	const auto Named = [](int32 Which, int32 Pick) { return Pick < 0 ? FString(TEXT("the original colour")) : PickName(Which, Pick); };
	const auto Worn = [&](ERideKitTab Which) -> FString& { return Wears[static_cast<int32>(Which)]; };

	Start(ERideKitTab::Rider, TEXT("Who's on the bike"));
	{
		Group(TEXT("Body"));
		const int32 Body = S::BodyIndex(TCHAR_TO_UTF8(*Profile.Body));
		for (int32 I = 0; I < static_cast<int32>(UE_ARRAY_COUNT(S::Bodies)); ++I)
		{
			Tile(TileKey(TEXT("body"), I), UTF8_TO_TCHAR(S::Bodies[I].Name), FLinearColor::Black, I == Body, TallH, 0,
			     [Edit, I] { Edit([I](FRideProfile& Pr) { Pr.Body = UTF8_TO_TCHAR(S::Bodies[I].Key); }); });
		}
		Group(TEXT("Skin tone"));
		Colours(K::Skin, TileH);
		Group(TEXT("Hair"));
		Colours(K::Hair, 72.f);
		Worn(ERideKitTab::Rider) = FString::Printf(TEXT("%s skin, %s hair"), *PickName(K::Skin, Pawn->KitWorn(K::Skin)),
		                                           *PickName(K::Hair, Pawn->KitWorn(K::Hair)).ToLower());
	}
	{
		// The converter must outlive Riding, which points into it.
		const FTCHARToUTF8 RidingUtf8(*Profile.Bike);
		const char* Riding = RidingUtf8.Get();
		const int32 Ridden = S::BikeIndex(Riding);
		bool bAnyLocked = false;
		for (int32 I = 0; I < static_cast<int32>(S::BikeCount); ++I)
		{
			bAnyLocked |= !S::BikeUnlocked(S::Bikes[I], Profile.Xp, Riding);
		}
		Start(ERideKitTab::Bike,
		      bAnyLocked ? FString::Printf(TEXT("You're level %d. New bikes open as you level up."),
		                                   static_cast<int32>(Veloverse::LevelFor(Profile.Xp).Level))
		                 : FString(TEXT("Every bike is open.")));
		for (int32 I = 0; I < static_cast<int32>(S::BikeCount); ++I)
		{
			const S::FBike& B = S::Bikes[I];
			const bool bLocked = !S::BikeUnlocked(B, Profile.Xp, Riding);
			// A locked bike can be looked at but not taken: its tile names the level that opens it.
			Tile(TileKey(TEXT("bike"), I), UTF8_TO_TCHAR(B.Name), FLinearColor::Black, I == Ridden, TallH,
			     bLocked ? S::BikeLevel(B) : 0,
			     [Edit, I, bLocked]
			     {
				     if (!bLocked)
				     {
					     Edit([I](FRideProfile& Pr) { Pr.Bike = UTF8_TO_TCHAR(S::Bikes[I].Key); });
				     }
			     });
		}
		Worn(ERideKitTab::Bike) = FString(TEXT("Riding ")) + UTF8_TO_TCHAR(S::Bikes[Ridden].Name);
	}
	Start(ERideKitTab::Outfits, TEXT("A whole kit in one click, jersey to shoes"));
	Worn(ERideKitTab::Outfits) = TEXT("Wearing your own mix");
	for (int32 I = 0; I < K::KitCount(); ++I)
	{
		const Veloverse::FReward* Reward = K::KitReward(I);
		const FString Name = Reward ? FString(UTF8_TO_TCHAR(Reward->Name)) : FString();
		const bool bWorn = K::KitWorn(Profile.Kit, I);
		if (bWorn)
		{
			Worn(ERideKitTab::Outfits) = TEXT("Wearing ") + Name;
		}
		Tile(TileKey(TEXT("outfit"), I), Name, FLinearColor::Black, bWorn, TallH, 0,
		     [Edit, I]
		     {
			     Edit([I](FRideProfile& Pr)
			     {
				     for (int32 Which = K::Jersey; Which <= K::Shoes; ++Which)
				     {
					     Pr.Kit[Which] = K::KitSwatchIndex(Which, I);
				     }
			     });
		     });
	}
	for (const ERideKitTab Which : {ERideKitTab::Helmet, ERideKitTab::Jersey, ERideKitTab::Bibs, ERideKitTab::Socks,
	                                ERideKitTab::Shoes, ERideKitTab::Gloves})
	{
		const int32 Part = PartOf(Which);
		Start(Which, K::Part(Part).Hint);
		if (Which == ERideKitTab::Jersey)
		{
			Group(TEXT("Jersey"));
			Colours(K::Jersey, TileH);
			Group(TEXT("Accent"));
			Colours(K::Accent, TileH);
			const int32 Body = Pawn->KitWorn(K::Jersey), Trim = Pawn->KitWorn(K::Accent);
			Worn(Which) = Body < 0 && Trim < 0
			                  ? FString(TEXT("Wearing the original colours"))
			                  : FString::Printf(TEXT("Wearing %s with %s"), *Named(K::Jersey, Body), *Named(K::Accent, Trim));
		}
		else
		{
			Colours(Part, TileH);
			const int32 Pick = Pawn->KitWorn(Part);
			Worn(Which) = Part == K::Gloves && Pick == 0 ? FString(TEXT("Bare hands")) : TEXT("Wearing ") + Named(Part, Pick);
		}
	}
	EndRow();
	P.Out.PopClip();

	// Room under the last section lets it scroll up to its heading like the others.
	const float ViewH = ListBottom - Top;
	const float Content = Y + KitScroll - TileGap - Top;
	KitScrollMax = FMath::Max(0.f, Content + KS::EndSpace(ViewH, Content - Tops[KitTabs - 1]) - ViewH);
	FMemory::Memcpy(M->KitTops, Tops, sizeof(Tops));
	const FHit* Focused = Find(Focus);
	if (bKeyMoved && Focused && Focused->Section != INDEX_NONE)
	{
		M->KitJump = INDEX_NONE;
		M->bKitByFocus = true;
	}
	KitScroll = FMath::Clamp(ScrollTo, 0.f, KitScrollMax);
	if (bKeys)
	{
		KitScrollFocus = Focus;
	}
	const int32 Mark = M->KitJump != INDEX_NONE ? M->KitJump
	                   : bKeys && M->bKitByFocus && Focused && Focused->Section != INDEX_NONE
	                       ? Focused->Section
	                       : KS::Marked(Tops, KitTabs, KitScroll);
	if (Mark != static_cast<int32>(M->KitTab))
	{
		UE_LOG(LogTemp, Display, TEXT("RIDE kit mark %s at scroll %.0f"), Names[Mark], KitScroll);
		M->KitTab = static_cast<ERideKitTab>(Mark);
	}
	const int32 Before = M->KitSettled.Shown;
	const ERideKitTab Viewed = static_cast<ERideKitTab>(M->KitSettled.Tick(Mark, M->KitJump != INDEX_NONE, C.Dt));
	if (static_cast<int32>(Viewed) != Before)
	{
		UE_LOG(LogTemp, Display, TEXT("RIDE kit preview %s"), Names[static_cast<int32>(Viewed)]);
	}
	Sidebar();
	if (KitScrollMax > 0.f)
	{
		const float TrackTop = Top + 16.f, TrackH = High - 32.f;
		const float ThumbH = FMath::Max(32.f, TrackH * ViewH / (ViewH + KitScrollMax));
		const float ThumbY = TrackTop + (TrackH - ThumbH) * KitScroll / KitScrollMax;
		P.Round(Px + Pw - 14.f, TrackTop, 4.f, TrackH, 2.f, InkA(0.1f));
		P.Round(Px + Pw - 14.f, ThumbY, 4.f, ThumbH, 2.f, InkA(0.36f));
	}

	// The preview, in all the room that's left.
	const float Vx = Px + Pw + 32.f, Vw = FMath::Max(C.W - 64.f - Vx, 200.f);
	// Rendered half as sharp again as it's shown, less on a screen past 1440p, where that costs
	// more than it shows.
	const float Shown = P.S * PixelScale; // screen pixels a frame unit
	const float Sharp = FMath::Min(FMath::Min(1.5f * Shown, FMath::Max(2.f, Shown)), 2560.f / Vw);
	const FIntPoint Pixels(FMath::RoundToInt32(Vw * Sharp / 8.f) * 8, FMath::RoundToInt32(High * Sharp / 8.f) * 8);
	if (const FSlateBrush* Shot = Pawn->KitPreview(16.f * P.S, ViewOf(Viewed), Pixels))
	{
		P.Image(Vx, Top, Vw, High, Shot);
	}
	else
	{
		P.Round(Vx, Top, Vw, High, 16.f, FLinearColor(0.11f, 0.11f, 0.11f, 0.9f)); // the backdrop's grey
	}
	P.Border(Vx, Top, Vw, High, 16.f, InkA(0.14f));
	const FString View = TEXT("kitview");
	C.Ring(View, Vx, Top, Vw, High, 16.f);
	FHit& Turn = C.Hit(View, Vx, Top, Vw, High);
	// The near side follows the pointer: a drag right across is three quarters of a turn.
	Turn.OnDrag = [M](float Share)
	{
		if (M->KitDragShare != NotDragging)
		{
			if (ARidePawn* R = M->Rider())
			{
				R->TurnKit((M->KitDragShare - Share) * 270.f);
			}
		}
		M->KitDragShare = Share;
	};
	auto Nudge = [M](float Degrees)
	{
		if (ARidePawn* R = M->Rider())
		{
			R->TurnKit(Degrees);
		}
	};
	Turn.OnLeft = [Nudge] { Nudge(30.f); };
	Turn.OnRight = [Nudge] { Nudge(-30.f); };
	auto Chip = [&](float X, float Cy, const FString& Text, const TCHAR* Icon, bool bRight)
	{
		const FSlateFontInfo F = P.Font("Medium", 16.f);
		const float Lead = Icon ? 30.f : 0.f;
		const FString Fits = P.Fit(Text, F, Vw - 50.f - 40.f - Lead);
		const float Wd = P.Width(Fits, F) + 40.f + Lead;
		const float X0 = bRight ? X - Wd : X;
		P.Round(X0, Cy - 23.f, Wd, 46.f, 23.f, Hex(0x0A0C0B, 0.72f));
		P.Border(X0, Cy - 23.f, Wd, 46.f, 23.f, InkA(0.14f));
		if (Icon)
		{
			P.Icon(Icon, X0 + 18.f, Cy - 9.f, 18.f, Soft);
		}
		P.Text(X0 + 20.f + Lead, Mid(Cy, 16.f), Fits, F, Ink);
	};
	Chip(Vx + Vw - 25.f, Top + 49.f, bKeys && Focus == View ? TEXT("Left and right turn it") : TEXT("Drag to turn"),
	     Icons::Cadence, true);
	Chip(Vx + 25.f, Bottom - 49.f, Wears[Mark], nullptr, false);
	const float Ms = static_cast<float>((FPlatformTime::Seconds() - Began) * 1000.0);
	M->KitPaintMs = KitPaintMs > 0.f ? FMath::Lerp(KitPaintMs, Ms, 0.05f) : Ms;
}
