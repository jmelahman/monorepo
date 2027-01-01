#include "RouteGrades.h"

#include <cassert>
#include <cmath>

int main()
{
	using Veloverse::SurveyGrades;
	// A 100 m summit ramp, then a short flat approach to the turnaround.
	const auto Summit = [](float At) { return At < 10000.f ? At * 0.08f : 800.f; };
	const auto Up = SurveyGrades(10050.f, Summit, false);
	const auto Down = SurveyGrades(10050.f, Summit, true);
	assert(std::abs(Up.Climb - 8.f) < 0.001f && Up.MaxGrade == 8.f && Up.AvgClimbGrade == 8.f);
	assert(Down.Climb == 0.f && Down.MaxGrade == 0.f && Down.AvgClimbGrade == 0.f);

	// The 10% ramp over 50 m is followed by a 5% descent. Measure full 100 m windows.
	const auto Lap = [](float At) { return At < 5000.f ? At * 0.1f : (15000.f - At) * 0.05f; };
	const auto Forward = SurveyGrades(15000.f, Lap, false);
	const auto Reverse = SurveyGrades(15000.f, Lap, true);
	assert(Forward.Climb == Reverse.Climb && Forward.Climb == 5.f);
	assert(Forward.MaxGrade == 2.5f && Reverse.MaxGrade == 5.f);
	assert(Forward.AvgClimbGrade == 2.5f && Reverse.AvgClimbGrade == 5.f);

	const auto Tail = SurveyGrades(1050.f, Summit, false);
	assert(std::abs(Tail.Climb - 0.84f) < 0.001f && Tail.MaxGrade == 0.f);
}
