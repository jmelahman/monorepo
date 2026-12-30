// Checks KitSections.h without the engine: which section the Kit page marks. Run with tests/run.sh.
#include "KitSections.h"

#include <cstdio>
#include <cstdlib>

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

int main()
{
	// Sections of uneven height, the second and the last short.
	const float Tops[] = {0.f, 900.f, 1130.f, 2400.f, 3000.f};
	constexpr int Count = 5;
	constexpr float View = 850.f, LastHeight = 270.f;
	const float Max = Tops[Count - 1] + LastHeight + EndSpace(View, LastHeight) - View;

	// Scrolled to any section's heading, that section is the one marked, the last included.
	CHECK(Max == Tops[Count - 1]);
	for (int I = 0; I < Count; ++I)
	{
		CHECK(Marked(Tops, Count, Tops[I]) == I);
	}
	// The mark moves as a heading reaches the lead line.
	CHECK(Marked(Tops, Count, Tops[1] - Lead - 1.f) == 0);
	CHECK(Marked(Tops, Count, Tops[1] - Lead) == 1);
	CHECK(EndSpace(View, 2000.f) == 0.f);

	// A click scrolls all the way there, and stops.
	float Scroll = 0.f;
	int Frames = 0;
	while (Scroll != Max && Frames < 600)
	{
		const float Before = Scroll;
		Scroll = Approach(Scroll, Max, 1.f / 60.f);
		CHECK(Scroll > Before && Scroll <= Max);
		++Frames;
	}
	CHECK(Scroll == Max && Frames < 90);

	// The preview waits for the mark to settle.
	FSettled Preview;
	for (int I = 0; I < 40; ++I) // a fast scroll: a new section every few frames
	{
		CHECK(Preview.Tick(1 + I / 4 % 4, false, 1.f / 60.f) == 0);
	}
	for (int I = 0; I < 60; ++I) // a jump holds the view until it ends
	{
		CHECK(Preview.Tick(3, true, 1.f / 60.f) == 0);
	}
	CHECK(Preview.Tick(3, false, 1.f / 60.f) == 3);
	CHECK(Preview.Tick(4, false, 1.f / 60.f) == 3);
	CHECK(Preview.Tick(4, false, Settle) == 4);

	// Two tiles of one colour and name are drawn once, as the first.
	const int Looks[] = {7, 8, 7, 9};
	const auto Same = [&](int A, int B) { return Looks[A] == Looks[B]; };
	CHECK(DrawnAs(0, Same) == 0);
	CHECK(DrawnAs(2, Same) == 0);
	CHECK(DrawnAs(3, Same) == 3);

	// CIEDE2000 and CanonicalSwatch:
	// - Identical colours have distance 0.
	// - Base swatches stay canonical and never collapse into each other.
	// - Kit swatches prefer the closest base swatch within threshold.
	// - Duplicate kit-only swatches collapse to the earliest kept kit swatch.
	// - Out-of-range indices pass through unchanged.
	const FLinearRgb BaseBlack{0.012f, 0.012f, 0.013f};
	const FLinearRgb BaseWhite{0.80f, 0.80f, 0.78f};
	const FLinearRgb BaseWhiteClone{0.79f, 0.79f, 0.77f}; // intentionally close base swatch
	const FLinearRgb KitBlack{0.006f, 0.009f, 0.020f};   // #111827
	const FLinearRgb KitTeal{0.004f, 0.175f, 0.279f};    // #0E7490
	const FLinearRgb KitPureWhite{1.f, 1.f, 1.f};        // #FFFFFF
	const FLinearRgb Palette[] = {BaseBlack, BaseWhite, BaseWhiteClone, KitTeal, KitBlack, KitTeal, KitPureWhite};
	const auto Col = [&](int I) { return Palette[I]; };
	constexpr int BaseN = 3, TotalN = 7;

	CHECK(DeltaE2000(BaseBlack, BaseBlack) == 0.f);
	CHECK(DeltaE2000(BaseBlack, BaseWhite) > 50.f);
	CHECK(CanonicalSwatch(-1, BaseN, TotalN, Col) == -1);
	CHECK(CanonicalSwatch(TotalN, BaseN, TotalN, Col) == TotalN);
	// Base swatches remain distinct even when close.
	CHECK(CanonicalSwatch(0, BaseN, TotalN, Col) == 0);
	CHECK(CanonicalSwatch(1, BaseN, TotalN, Col) == 1);
	CHECK(CanonicalSwatch(2, BaseN, TotalN, Col) == 2);
	// Distinct kit teal stays canonical at 3; duplicate kit teal at 5 collapses to 3.
	CHECK(CanonicalSwatch(3, BaseN, TotalN, Col) == 3);
	CHECK(CanonicalSwatch(5, BaseN, TotalN, Col) == 3);
	// Kit black at 4 collapses to base black at 0; kit white at 6 collapses to closest base white (1).
	CHECK(CanonicalSwatch(4, BaseN, TotalN, Col) == 0);
	CHECK(CanonicalSwatch(6, BaseN, TotalN, Col) == 1);

	// Non-transitive chaining: kit 2 (dist ~9.8 from kit 1) collapses to kit 1, so kit 3
	// (closer to kit 2 than kit 1, > SwatchMatchDeltaE from kit 1) stays distinct.
	const FLinearRgb Chain[] = {
		{0.012f, 0.012f, 0.013f}, // 0: base black
		{0.040f, 0.509f, 0.939f}, // 1: #38BDF8 (kept kit)
		{0.100f, 0.350f, 0.700f}, // 2: #59A0DA (collapses to 1: dE00 ~ 9.83)
		{0.080f, 0.220f, 0.450f}, // 3: darker blue (>10 from #38BDF8, <10 from #59A0DA)
	};
	const auto ChainCol = [&](int I) { return Chain[I]; };
	CHECK(DeltaE2000(Chain[1], Chain[2]) <= SwatchMatchDeltaE);
	CHECK(DeltaE2000(Chain[1], Chain[3]) > SwatchMatchDeltaE);
	CHECK(CanonicalSwatch(1, 1, 4, ChainCol) == 1);
	CHECK(CanonicalSwatch(2, 1, 4, ChainCol) == 1);
	CHECK(CanonicalSwatch(3, 1, 4, ChainCol) == 3);

	std::puts("ok   kit sections");
	return 0;
}
