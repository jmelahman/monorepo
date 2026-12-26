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

	std::puts("ok   kit sections");
	return 0;
}
