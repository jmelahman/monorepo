// Pure C++ helper for building and navigating the output screen resolution list in Settings > Graphics.
#pragma once

#include <algorithm>
#include <cmath>
#include <cstdlib>
#include <vector>

namespace Veloverse::ScreenResolutions
{
struct FRes
{
	int X = 0;
	int Y = 0;

	bool IsValid() const { return X > 0 && Y > 0; }
	bool operator==(const FRes& Other) const { return X == Other.X && Y == Other.Y; }
};

inline std::vector<FRes> StandardResolutions()
{
	return {{1280, 720}, {1600, 900}, {1920, 1080}, {2560, 1440}, {3840, 2160}};
}

// Uses Supported when non-empty (else the standard fallback list), always includes valid
// Current and Desktop resolutions, drops invalid entries, sorts ascending, and deduplicates.
inline std::vector<FRes> BuildList(const std::vector<FRes>& Supported, FRes Current, FRes Desktop)
{
	std::vector<FRes> Out;
	Out.reserve(Supported.size() + 7);
	for (const FRes& R : Supported)
	{
		if (R.IsValid())
		{
			Out.push_back(R);
		}
	}
	if (Out.empty())
	{
		Out = StandardResolutions();
	}
	if (Current.IsValid())
	{
		Out.push_back(Current);
	}
	if (Desktop.IsValid())
	{
		Out.push_back(Desktop);
	}
	std::sort(Out.begin(), Out.end(), [](const FRes& A, const FRes& B)
	          { return A.X != B.X ? A.X < B.X : A.Y < B.Y; });
	Out.erase(std::unique(Out.begin(), Out.end()), Out.end());
	return Out;
}

// Returns the exact match index, else the closest resolution by Manhattan distance, else 0.
inline int FindIndex(const std::vector<FRes>& List, FRes Target)
{
	if (List.empty())
	{
		return 0;
	}
	int Best = 0;
	int BestDist = std::abs(List[0].X - Target.X) + std::abs(List[0].Y - Target.Y);
	for (size_t I = 1; I < List.size(); ++I)
	{
		const int Dist = std::abs(List[I].X - Target.X) + std::abs(List[I].Y - Target.Y);
		if (Dist < BestDist)
		{
			Best = static_cast<int>(I);
			BestDist = Dist;
		}
	}
	return Best;
}

inline int StepIndex(int Current, int Delta, int Count)
{
	if (Count <= 0)
	{
		return 0;
	}
	return std::clamp(Current + Delta, 0, Count - 1);
}
} // namespace Veloverse::ScreenResolutions
