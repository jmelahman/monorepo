// Checks RiderKit.h's deduplication rules against the live RideRewards.h kit table and
// KitSections.h without the engine. Run with tests/run.sh cpp.
#include "KitSections.h"
#include "RideRewards.h"

#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>

using namespace Veloverse;
using namespace Veloverse::KitSections;

#define CHECK(X)                                                        \
	do                                                                  \
	{                                                                   \
		if (!(X))                                                       \
		{                                                               \
			std::fprintf(stderr, "FAILED line %d: %s\n", __LINE__, #X); \
			std::exit(1);                                               \
		}                                                               \
	} while (0)

namespace
{
struct FBaseSwatch
{
	const char* Name;
	FLinearRgb Colour;
};

struct FKitPartData
{
	const char* Name;
	int RewardSlot; // 0..5 = Jersey, Accent, Shorts, Socks, Helmet, Shoes
	std::vector<FBaseSwatch> Base;
};

float SrgbChannelToLinear(unsigned Byte)
{
	const double S = static_cast<double>(Byte) / 255.0;
	const double Lin = S <= 0.04045 ? S / 12.92 : std::pow((S + 0.055) / 1.055, 2.4);
	return static_cast<float>(Lin);
}

FLinearRgb HexToLinear(unsigned Rgb)
{
	return {SrgbChannelToLinear((Rgb >> 16) & 0xFF), SrgbChannelToLinear((Rgb >> 8) & 0xFF),
	        SrgbChannelToLinear(Rgb & 0xFF)};
}

std::vector<const FReward*> AllKits()
{
	std::vector<const FReward*> Out;
	for (const FReward& R : Rewards())
	{
		if (!R.bBike)
		{
			Out.push_back(&R);
		}
	}
	return Out;
}

int KitIndexOf(const std::vector<const FReward*>& Kits, const char* Key)
{
	for (std::size_t I = 0; I < Kits.size(); ++I)
	{
		if (std::strcmp(Kits[I]->Key, Key) == 0)
		{
			return static_cast<int>(I);
		}
	}
	return -1;
}

const FKitPartData& FindPart(const std::vector<FKitPartData>& Parts, const char* Name)
{
	for (const FKitPartData& P : Parts)
	{
		if (std::strcmp(P.Name, Name) == 0)
		{
			return P;
		}
	}
	std::fprintf(stderr, "missing part %s\n", Name);
	std::exit(1);
}

int BaseIndexOf(const FKitPartData& Part, const char* Name)
{
	for (std::size_t I = 0; I < Part.Base.size(); ++I)
	{
		if (std::strcmp(Part.Base[I].Name, Name) == 0)
		{
			return static_cast<int>(I);
		}
	}
	return -1;
}
} // namespace

int main()
{
	// Mirrors RiderKit.h's six kit-coloured base palettes in linear space.
	const std::vector<FKitPartData> Parts = {
		{"Jersey", 0, {
			{"Navy", {0.010f, 0.024f, 0.075f}}, {"Black", {0.012f, 0.012f, 0.013f}},
			{"White", {0.80f, 0.80f, 0.78f}},   {"Red", {0.45f, 0.02f, 0.02f}},
			{"Green", {0.01f, 0.10f, 0.04f}},   {"Sky", {0.10f, 0.35f, 0.70f}},
			{"Yellow", {0.85f, 0.62f, 0.02f}},  {"Purple", {0.12f, 0.03f, 0.25f}},
		}},
		{"Accent", 1, {
			{"Orange", {0.80f, 0.22f, 0.05f}}, {"White", {0.80f, 0.80f, 0.78f}},
			{"Black", {0.012f, 0.012f, 0.013f}}, {"Red", {0.60f, 0.02f, 0.02f}},
			{"Yellow", {0.85f, 0.62f, 0.02f}}, {"Teal", {0.02f, 0.40f, 0.35f}},
			{"Pink", {0.80f, 0.15f, 0.35f}},   {"Lime", {0.35f, 0.75f, 0.05f}},
		}},
		{"Shorts", 2, {
			{"Black", {0.012f, 0.012f, 0.013f}}, {"Navy", {0.010f, 0.024f, 0.075f}},
			{"Gray", {0.08f, 0.08f, 0.085f}},    {"White", {0.80f, 0.80f, 0.78f}},
		}},
		{"Socks", 3, {
			{"White", {0.80f, 0.80f, 0.78f}}, {"Black", {0.012f, 0.012f, 0.013f}},
			{"Gray", {0.25f, 0.25f, 0.26f}},  {"Navy", {0.010f, 0.024f, 0.075f}},
		}},
		{"Helmet", 4, {
			{"Navy", {0.010f, 0.024f, 0.075f}}, {"Black", {0.012f, 0.012f, 0.013f}},
			{"White", {0.80f, 0.80f, 0.78f}},   {"Red", {0.45f, 0.02f, 0.02f}},
			{"Yellow", {0.85f, 0.62f, 0.02f}},  {"Sky", {0.10f, 0.35f, 0.70f}},
		}},
		{"Shoes", 5, {
			{"White", {0.80f, 0.80f, 0.78f}}, {"Black", {0.012f, 0.012f, 0.013f}},
			{"Gray", {0.25f, 0.25f, 0.26f}},  {"Red", {0.45f, 0.02f, 0.02f}},
		}},
	};

	const std::vector<const FReward*> Kits = AllKits();
	CHECK(Kits.size() == 7);

	auto SwatchAt = [&](const FKitPartData& P, int Idx) -> FLinearRgb
	{
		const int BaseN = static_cast<int>(P.Base.size());
		if (Idx < BaseN)
		{
			return P.Base[Idx].Colour;
		}
		return HexToLinear(Kits[Idx - BaseN]->Colours[P.RewardSlot]);
	};
	auto NameAt = [&](const FKitPartData& P, int Idx) -> const char*
	{
		const int BaseN = static_cast<int>(P.Base.size());
		return Idx < BaseN ? P.Base[Idx].Name : Kits[Idx - BaseN]->Name;
	};
	auto Canonical = [&](const FKitPartData& P, int Idx) -> int
	{
		const int BaseN = static_cast<int>(P.Base.size());
		const int TotalN = BaseN + static_cast<int>(Kits.size());
		return CanonicalSwatch(Idx, BaseN, TotalN, [&](int I) { return SwatchAt(P, I); });
	};

	// 1. Zero duplicate visible colours across all 6 parts:
	//    every kept kit swatch is strictly > SwatchMatchDeltaE from every base swatch
	//    and from every other kept kit swatch.
	int TotalBefore = 0, TotalAfter = 0;
	for (const FKitPartData& P : Parts)
	{
		const int BaseN = static_cast<int>(P.Base.size());
		const int TotalN = BaseN + static_cast<int>(Kits.size());
		TotalBefore += TotalN;

		std::vector<int> KeptKits;
		for (int I = 0; I < BaseN; ++I)
		{
			CHECK(Canonical(P, I) == I);
		}
		for (int I = BaseN; I < TotalN; ++I)
		{
			const int Canon = Canonical(P, I);
			CHECK(Canon >= 0 && Canon < TotalN);
			// Every collapsed index maps to a canonical entry within threshold.
			CHECK(DeltaE2000(SwatchAt(P, Canon), SwatchAt(P, I)) <= SwatchMatchDeltaE);
			if (Canon == I)
			{
				for (int B = 0; B < BaseN; ++B)
				{
					CHECK(DeltaE2000(SwatchAt(P, B), SwatchAt(P, I)) > SwatchMatchDeltaE);
				}
				for (const int Prev : KeptKits)
				{
					CHECK(DeltaE2000(SwatchAt(P, Prev), SwatchAt(P, I)) > SwatchMatchDeltaE);
				}
				KeptKits.push_back(I);
			}
		}
		TotalAfter += BaseN + static_cast<int>(KeptKits.size());
	}
	CHECK(TotalBefore == 76);
	CHECK(TotalAfter == 46); // 30 duplicates removed across the 6 parts

	// 2. Canonical names match user expectations (base swatch names beat kit names).
	auto CheckMapsTo = [&](const char* PartName, const char* KitKey, const char* ExpectedName)
	{
		const FKitPartData& P = FindPart(Parts, PartName);
		const int K = KitIndexOf(Kits, KitKey);
		CHECK(K >= 0);
		const int RawIdx = static_cast<int>(P.Base.size()) + K;
		const int CanonIdx = Canonical(P, RawIdx);
		CHECK(std::strcmp(NameAt(P, CanonIdx), ExpectedName) == 0);
	};

	// Helmet: 13 -> 7 (Navy, Black, White, Red, Yellow, Sky, Meadow)
	CheckMapsTo("Helmet", "crit", "Black");
	CheckMapsTo("Helmet", "dusk", "Black");
	CheckMapsTo("Helmet", "tide", "White");
	CheckMapsTo("Helmet", "coast", "White");
	CheckMapsTo("Helmet", "polka", "White");
	CheckMapsTo("Helmet", "summit", "Red");
	CheckMapsTo("Helmet", "meadow", "Meadow");

	// Jersey: 15 -> 10
	CheckMapsTo("Jersey", "crit", "Black");
	CheckMapsTo("Jersey", "polka", "White");
	CheckMapsTo("Jersey", "summit", "Red");
	CheckMapsTo("Jersey", "dusk", "Purple");
	CheckMapsTo("Jersey", "coast", "Sky");
	CheckMapsTo("Jersey", "tide", "Tide");
	CheckMapsTo("Jersey", "meadow", "Meadow");

	// Accent: 15 -> 10
	CheckMapsTo("Accent", "tide", "White");
	CheckMapsTo("Accent", "summit", "White");
	CheckMapsTo("Accent", "dusk", "Orange");
	CheckMapsTo("Accent", "polka", "Red");
	CheckMapsTo("Accent", "crit", "Yellow");
	CheckMapsTo("Accent", "meadow", "Meadow");
	CheckMapsTo("Accent", "coast", "Coast");

	// Shorts: 11 -> 5
	CheckMapsTo("Shorts", "tide", "Navy");
	CheckMapsTo("Shorts", "meadow", "Navy");
	CheckMapsTo("Shorts", "dusk", "Black");
	CheckMapsTo("Shorts", "summit", "Black");
	CheckMapsTo("Shorts", "crit", "Black");
	CheckMapsTo("Shorts", "polka", "White");
	CheckMapsTo("Shorts", "coast", "Coast");

	// Socks: 11 -> 6
	CheckMapsTo("Socks", "tide", "White");
	CheckMapsTo("Socks", "coast", "White");
	CheckMapsTo("Socks", "polka", "White");
	CheckMapsTo("Socks", "summit", "White");
	CheckMapsTo("Socks", "dusk", "Black");
	CheckMapsTo("Socks", "meadow", "Meadow");
	CheckMapsTo("Socks", "crit", "Crit");

	// Shoes: 11 -> 8
	CheckMapsTo("Shoes", "meadow", "Black");
	CheckMapsTo("Shoes", "summit", "Black");
	CheckMapsTo("Shoes", "polka", "Red");
	CheckMapsTo("Shoes", "tide", "Tide");
	CheckMapsTo("Shoes", "dusk", "Dusk");
	CheckMapsTo("Shoes", "coast", "Coast");
	CheckMapsTo("Shoes", "crit", "Crit");

	// 3. All 7 premade kits stay distinct after canonicalization and preserve their intended look.
	std::vector<std::vector<int>> OutfitPicks(Kits.size());
	for (std::size_t K = 0; K < Kits.size(); ++K)
	{
		for (const FKitPartData& P : Parts)
		{
			const int RawIdx = static_cast<int>(P.Base.size()) + static_cast<int>(K);
			OutfitPicks[K].push_back(Canonical(P, RawIdx));
		}
		for (std::size_t Prev = 0; Prev < K; ++Prev)
		{
			CHECK(OutfitPicks[K] != OutfitPicks[Prev]);
		}
	}

	// 4. Legacy duplicate saved indices highlight the canonical swatch and resolve identically
	//    to equipping the premade kit directly.
	const FKitPartData& Helmet = FindPart(Parts, "Helmet");
	const int CritIdx = KitIndexOf(Kits, "crit");
	const int LegacyCritHelmet = static_cast<int>(Helmet.Base.size()) + CritIdx;
	const int BaseBlackHelmet = BaseIndexOf(Helmet, "Black");
	CHECK(LegacyCritHelmet == 12 && BaseBlackHelmet == 1);
	CHECK(Canonical(Helmet, LegacyCritHelmet) == BaseBlackHelmet);

	std::vector<int> LegacyCritPicks;
	for (const FKitPartData& P : Parts)
	{
		LegacyCritPicks.push_back(static_cast<int>(P.Base.size()) + CritIdx);
	}
	bool LegacyMatchesCanonical = true;
	for (std::size_t I = 0; I < Parts.size(); ++I)
	{
		LegacyMatchesCanonical =
		    LegacyMatchesCanonical && Canonical(Parts[I], LegacyCritPicks[I]) == OutfitPicks[CritIdx][I];
	}
	CHECK(LegacyMatchesCanonical);

	std::puts("ok   rider kit deduplication (76 -> 46 swatches)");
	return 0;
}
