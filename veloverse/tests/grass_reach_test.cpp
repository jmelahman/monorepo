#include "GrassReach.h"

#include <cassert>
#include <cmath>

int main()
{
	// UE BaseScalability.ini: Low, Medium, High, Epic.
	for (float View : {0.4f, 0.6f, 0.8f, 1.f})
	{
		const auto Standard = Veloverse::GrassReach(100.f, View);
		assert(std::abs(Standard.Cull * View - 2.5f) < 0.0001f);
		assert(std::abs(Standard.Fade - 2.5f) < 0.0001f);
		for (float Percent : {20.f, 100.f, 160.f})
		{
			const auto Reach = Veloverse::GrassReach(Percent, View);
			const float Resident = Reach.Cull * Reach.GuardScale;
			assert(Resident <= 2.8001f);
			assert(std::abs(Resident - Reach.Fade) < 0.0001f);
		}
	}
	const auto Custom = Veloverse::GrassReach(160.f, 0.1f);
	assert(Custom.Cull <= 7.f && Custom.Fade <= Custom.Cull * 0.1f);
}
