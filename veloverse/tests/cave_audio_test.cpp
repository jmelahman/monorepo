#include "CaveAudio.h"
#include <cassert>

int main()
{
	Veloverse::FCaveAudio Room;
	float L, R;
	for (int I = 0; I < 88200; ++I)
	{
		Room.Step(I == 0 ? 1.f : 0.f, 0.f, L, R);
		if (I < 1637 || I > 80000)
			assert(std::abs(L) + std::abs(R) < 0.00001f);
		if (I == 1637)
			assert(L > 0.1f && R == 0.f);
		if (I == 2693)
			assert(R > 0.1f);
	}
	float Peak = 0;
	for (int I = 0; I < 220500; ++I)
	{
		Room.Step(0, 1, L, R);
		assert(std::isfinite(L + R) && std::abs(L) + std::abs(R) < 0.4f);
		Peak = std::max(Peak, std::abs(L - R));
	}
	assert(Peak > 0.02f);
}
