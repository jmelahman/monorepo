// The rider's look: skin tone, hair and kit colours, picked on the Kit page (RideMenuKit.cpp) and kept in the profile.
// Each part is a palette of linear colours. The first listed default is the export's own colour
// (rider/README.md's tint masks, stats.json "masks"), so an untouched rider looks as built.
// RidePawn sets them on the rider's tint materials (import_rider.py's M_RiderTint: C1..C6).
//
// Past each palette sit the reward colourways (RideRewards.h's kits): every kit colours the six
// parts from Jersey to Shoes, and its colour is the swatch at the palette's size plus the kit's
// place among Rewards()' kits. A kit worn is six such picks, saved like any other, so a saved
// swatch pick keeps its index.
#pragma once

#include "CoreMinimal.h"
#include "KitSections.h"
#include "RideRewards.h"

namespace Veloverse::Kit
{
enum EPart : int32
{
	Skin,
	Hair,
	Jersey,
	Accent,
	Shorts,
	Socks,
	Helmet,
	Shoes,
	Gloves,
	Parts,
};

struct FSwatch
{
	const TCHAR* Name;
	FLinearColor Colour; // linear
};

struct FPart
{
	const TCHAR* Key;  // the profile's "kit" field
	const TCHAR* Name;
	const TCHAR* Hint;
	TArrayView<const FSwatch> Swatches;
	int32 Default; // the export's own colour
};

inline const FSwatch SkinTones[] = {
	{TEXT("Fair"), {0.62f, 0.43f, 0.34f}},  {TEXT("Light"), {0.55f, 0.36f, 0.27f}},
	{TEXT("Medium"), {0.48f, 0.30f, 0.22f}}, {TEXT("Tan"), {0.36f, 0.21f, 0.13f}},
	{TEXT("Brown"), {0.22f, 0.12f, 0.07f}},  {TEXT("Deep"), {0.11f, 0.06f, 0.035f}},
	// Darker still, at the user's request (15 Nov). Added at the end so saved picks keep their tone.
	{TEXT("Umber"), {0.068f, 0.037f, 0.022f}}, {TEXT("Ebony"), {0.040f, 0.023f, 0.015f}},
};
inline const FSwatch Hairs[] = {
	{TEXT("Black"), {0.012f, 0.010f, 0.009f}}, {TEXT("Dark brown"), {0.030f, 0.019f, 0.012f}},
	{TEXT("Brown"), {0.09f, 0.05f, 0.025f}},   {TEXT("Auburn"), {0.18f, 0.06f, 0.025f}},
	{TEXT("Blond"), {0.40f, 0.28f, 0.14f}},    {TEXT("Gray"), {0.30f, 0.29f, 0.28f}},
};
inline const FSwatch Jerseys[] = {
	{TEXT("Navy"), {0.010f, 0.024f, 0.075f}}, {TEXT("Black"), {0.012f, 0.012f, 0.013f}},
	{TEXT("White"), {0.80f, 0.80f, 0.78f}},   {TEXT("Red"), {0.45f, 0.02f, 0.02f}},
	{TEXT("Green"), {0.01f, 0.10f, 0.04f}},   {TEXT("Sky"), {0.10f, 0.35f, 0.70f}},
	{TEXT("Yellow"), {0.85f, 0.62f, 0.02f}},  {TEXT("Purple"), {0.12f, 0.03f, 0.25f}},
};
inline const FSwatch Accents[] = {
	{TEXT("Orange"), {0.80f, 0.22f, 0.05f}}, {TEXT("White"), {0.80f, 0.80f, 0.78f}},
	{TEXT("Black"), {0.012f, 0.012f, 0.013f}}, {TEXT("Red"), {0.60f, 0.02f, 0.02f}},
	{TEXT("Yellow"), {0.85f, 0.62f, 0.02f}}, {TEXT("Teal"), {0.02f, 0.40f, 0.35f}},
	{TEXT("Pink"), {0.80f, 0.15f, 0.35f}},   {TEXT("Lime"), {0.35f, 0.75f, 0.05f}},
};
inline const FSwatch ShortsSwatches[] = {
	{TEXT("Black"), {0.012f, 0.012f, 0.013f}}, {TEXT("Navy"), {0.010f, 0.024f, 0.075f}},
	{TEXT("Gray"), {0.08f, 0.08f, 0.085f}},    {TEXT("White"), {0.80f, 0.80f, 0.78f}},
};
inline const FSwatch SockSwatches[] = {
	{TEXT("White"), {0.80f, 0.80f, 0.78f}}, {TEXT("Black"), {0.012f, 0.012f, 0.013f}},
	{TEXT("Gray"), {0.25f, 0.25f, 0.26f}},  {TEXT("Navy"), {0.010f, 0.024f, 0.075f}},
};
inline const FSwatch Helmets[] = {
	{TEXT("Navy"), {0.010f, 0.024f, 0.075f}}, {TEXT("Black"), {0.012f, 0.012f, 0.013f}},
	{TEXT("White"), {0.80f, 0.80f, 0.78f}},   {TEXT("Red"), {0.45f, 0.02f, 0.02f}},
	{TEXT("Yellow"), {0.85f, 0.62f, 0.02f}},  {TEXT("Sky"), {0.10f, 0.35f, 0.70f}},
};
inline const FSwatch ShoeSwatches[] = {
	{TEXT("White"), {0.80f, 0.80f, 0.78f}}, {TEXT("Black"), {0.012f, 0.012f, 0.013f}},
	{TEXT("Gray"), {0.25f, 0.25f, 0.26f}},  {TEXT("Red"), {0.45f, 0.02f, 0.02f}},
};
// Index 0 = Bare hands (RidePawn maps Bare to the rider's current Skin tone).
inline const FSwatch GloveSwatches[] = {
	{TEXT("Bare"), {0.52f, 0.36f, 0.28f}},     {TEXT("Charcoal"), {0.018f, 0.020f, 0.024f}},
	{TEXT("Midnight"), {0.010f, 0.024f, 0.075f}}, {TEXT("White"), {0.80f, 0.80f, 0.78f}},
	{TEXT("Crimson"), {0.45f, 0.02f, 0.02f}},  {TEXT("Forest"), {0.01f, 0.10f, 0.04f}},
	{TEXT("Amber"), {0.80f, 0.22f, 0.05f}},    {TEXT("Teal"), {0.02f, 0.40f, 0.35f}},
};

inline const FPart& Part(int32 I)
{
	static const FPart All[Parts] = {
		{TEXT("skin"), TEXT("Skin tone"), TEXT("Face, arms and legs"), SkinTones, 2},
		{TEXT("hair"), TEXT("Hair"), TEXT("Brows and hair"), Hairs, 1},
		{TEXT("jersey"), TEXT("Jersey"), TEXT("Body and sleeves"), Jerseys, 0},
		{TEXT("accent"), TEXT("Accent"), TEXT("Side panels and cuffs"), Accents, 0},
		{TEXT("shorts"), TEXT("Bib shorts"), TEXT("To above the knee"), ShortsSwatches, 0},
		{TEXT("socks"), TEXT("Socks"), TEXT("Mid-calf"), SockSwatches, 0},
		{TEXT("helmet"), TEXT("Helmet"), TEXT("Shell; rim stays black"), Helmets, 0},
		{TEXT("shoes"), TEXT("Shoes"), TEXT("Uppers; soles stay black"), ShoeSwatches, 0},
		{TEXT("gloves"), TEXT("Gloves"), TEXT("Fingerless road mitts"), GloveSwatches, 1},
	};
	return All[FMath::Clamp(I, 0, Parts - 1)];
}

// A profile's pick for a part is its swatch index, or -1 for the export's own colour; the colour
// it wears is PickColour below.

// ---- The reward colourways, as swatches ----------------------------------------------------------

// The parts a colourway colours: Jersey, Accent, Shorts, Socks, Helmet, Shoes, in the order
// FReward::Colours carries them.
inline bool IsKitPart(int32 PartIndex)
{
	return PartIndex >= static_cast<int32>(Jersey) && PartIndex <= static_cast<int32>(Shoes);
}

// The colourways (RideRewards.h's kits), in Rewards()' order: the first is swatch index
// Part(Part).Swatches.Num() + 0 on each part it colours.
inline const FReward* KitReward(int32 KitIndex)
{
	int32 Seen = 0;
	for (const FReward& R : Rewards())
	{
		if (!R.bBike && Seen++ == KitIndex)
		{
			return &R;
		}
	}
	return nullptr;
}

inline int32 KitCount()
{
	int32 Count = 0;
	for (const FReward& R : Rewards())
	{
		Count += R.bBike ? 0 : 1;
	}
	return Count;
}

// How many swatches a part offers: its palette's own colours, then the colourways' colours for
// it. The profile's saved picks are indices into this list.
inline int32 SwatchCount(int32 PartIndex)
{
	return Part(PartIndex).Swatches.Num() + (IsKitPart(PartIndex) ? KitCount() : 0);
}

// The colour a part's swatch wears. A colourway's colour is sRGB in Rewards(), and linear here
// like every other swatch.
inline FLinearColor SwatchColour(int32 PartIndex, int32 Index)
{
	const FPart& P = Part(PartIndex);
	if (P.Swatches.IsValidIndex(Index))
	{
		return P.Swatches[Index].Colour;
	}
	if (const FReward* Kit = IsKitPart(PartIndex) ? KitReward(Index - P.Swatches.Num()) : nullptr)
	{
		const unsigned Rgb = Kit->Colours[PartIndex - static_cast<int32>(Jersey)];
		return FLinearColor(FColor(static_cast<uint8>(Rgb >> 16), static_cast<uint8>(Rgb >> 8),
		                           static_cast<uint8>(Rgb)));
	}
	return P.Swatches[P.Default].Colour;
}

// A swatch's colour is SwatchColour; its name is the palette's own (FSwatch::Name), or the
// colourway's (FReward::Name) once the index reaches past the palette.

// Raw slot index for the KitIndex'th colourway on a part (base palette size + KitIndex).
// Preserved so legacy saved profile indices remain valid without renumbering.
inline int32 RawKitSwatchIndex(int32 PartIndex, int32 KitIndex)
{
	return Part(PartIndex).Swatches.Num() + KitIndex;
}

// Canonical swatch index for Index on a part: prefers the closest base palette swatch (so "Black"
// beats "Crit", "White" beats "Tide"/"Coast"/"Polka", etc.) and deduplicates distinct kit-only
// colours across kits (KitSections::CanonicalSwatch). Base swatches and non-kit parts stay as-is.
inline int32 CanonicalSwatchIndex(int32 PartIndex, int32 Index)
{
	const FPart& P = Part(PartIndex);
	if (!IsKitPart(PartIndex) || Index < P.Swatches.Num() || Index >= SwatchCount(PartIndex))
	{
		return Index;
	}
	return KitSections::CanonicalSwatch(Index, P.Swatches.Num(), SwatchCount(PartIndex),
	                                    [PartIndex](int32 I)
	                                    {
		                                    const FLinearColor C = SwatchColour(PartIndex, I);
		                                    return KitSections::FLinearRgb{C.R, C.G, C.B};
	                                    });
}

// The canonical swatch index the KitIndex'th colourway wears on a part: what picking the colourway sets.
inline int32 KitSwatchIndex(int32 PartIndex, int32 KitIndex)
{
	return CanonicalSwatchIndex(PartIndex, RawKitSwatchIndex(PartIndex, KitIndex));
}

// Is the rider already wearing the KitIndex'th colourway on every part it colours? Compares
// canonical indices so both newly equipped outfits and legacy saved duplicate indices match.
inline bool KitWorn(const int32 (&Picks)[Parts], int32 KitIndex)
{
	for (int32 Part = static_cast<int32>(Jersey); Part <= static_cast<int32>(Shoes); ++Part)
	{
		if (CanonicalSwatchIndex(Part, Picks[Part]) != KitSwatchIndex(Part, KitIndex))
		{
			return false;
		}
	}
	return true;
}

// The colour a profile's pick wears: resolves legacy duplicate kit indices to their canonical
// swatch so old profiles render identically to the canonical pick, or the part's default when unset.
inline FLinearColor PickColour(int32 PartIndex, int32 Chosen)
{
	const int32 Raw = Chosen >= 0 ? Chosen : Part(PartIndex).Default;
	return SwatchColour(PartIndex, CanonicalSwatchIndex(PartIndex, Raw));
}
} // namespace Veloverse::Kit
