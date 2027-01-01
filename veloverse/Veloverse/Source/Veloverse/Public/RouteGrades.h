#pragma once

namespace Veloverse
{
struct FRouteGrades
{
	float Climb = 0.f;
	float MaxGrade = 0.f;
	float AvgClimbGrade = 0.f;
};

// Sample both directions on the same chords. Include the short final climb interval,
// but never treat a partial grade window at a summit as a sustained 100 m effort.
template <typename HeightCm>
FRouteGrades SurveyGrades(float LengthCm, HeightCm Height, bool bReverse)
{
	FRouteGrades Result;
	const float Sign = bReverse ? -1.f : 1.f;
	for (float At = 0.f; At < LengthCm; At += 1000.f)
	{
		const float End = At + 1000.f < LengthCm ? At + 1000.f : LengthCm;
		const float Rise = Sign * (Height(End) - Height(At));
		if (Rise > 0.f)
		{
			Result.Climb += Rise / 100.f;
		}
	}
	double Sum = 0.0;
	int Count = 0;
	for (float At = 10000.f; At <= LengthCm; At += 5000.f)
	{
		const float Grade = Sign * (Height(At) - Height(At - 10000.f)) / 100.f;
		if (Grade > Result.MaxGrade)
		{
			Result.MaxGrade = Grade;
		}
		if (Grade >= 1.f)
		{
			Sum += Grade;
			++Count;
		}
	}
	Result.AvgClimbGrade = Count ? static_cast<float>(Sum / Count) : 0.f;
	return Result;
}
}
