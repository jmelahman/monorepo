// Checks Veloverse::LayoutDigits: equal-length values keep every digit, punctuation mark and unit
// at the same position regardless of proportional glyph widths.
#include "DigitLayout.h"

#include <cmath>
#include <cstdio>
#include <string>

namespace
{
int Failures = 0;

void Check(bool Ok, const char* What)
{
	if (!Ok)
	{
		std::fprintf(stderr, "FAIL: %s\n", What);
		++Failures;
	}
}

bool Near(float A, float B)
{
	return std::fabs(A - B) < 1e-4f;
}

// Simulated proportional font widths (Inter-like: '1' is narrow, '0'/'8' are wide).
float PropChar(char C)
{
	switch (C)
	{
	case '1': return 4.5f;
	case '7': return 5.9f;
	case '2':
	case '5': return 6.5f;
	case '3':
	case '6':
	case '8':
	case '9': return 6.8f;
	case '4': return 7.0f;
	case '0': return 7.1f;
	case ':':
	case '.':
	case ',': return 3.3f;
	case ' ': return 2.4f;
	case 'W': return 9.8f;
	default: return 6.0f;
	}
}

Veloverse::FDigitLayout RunLayout(const std::string& S, float Cell, Veloverse::EDigitAlign Align,
                                  float OriginX = 100.f)
{
	auto Measure = [&](std::size_t Start, std::size_t Length)
	{
		float W = 0.f;
		for (std::size_t I = Start; I < Start + Length; ++I)
		{
			W += PropChar(S[I]);
		}
		return W;
	};
	return Veloverse::LayoutDigits(S.data(), S.size(), Cell, Align, OriginX, Measure);
}

void CheckSamePositions(const std::string& A, const std::string& B, float Cell, const char* Label)
{
	for (Veloverse::EDigitAlign Align : {Veloverse::EDigitAlign::Left, Veloverse::EDigitAlign::Centre,
	                                     Veloverse::EDigitAlign::Right})
	{
		const auto LA = RunLayout(A, Cell, Align);
		const auto LB = RunLayout(B, Cell, Align);
		Check(Near(LA.Total, LB.Total), Label);
		Check(LA.Runs.size() == LB.Runs.size(), Label);
		if (LA.Runs.size() == LB.Runs.size())
		{
			for (std::size_t I = 0; I < LA.Runs.size(); ++I)
			{
				Check(LA.Runs[I].bDigit == LB.Runs[I].bDigit, Label);
				Check(Near(LA.Runs[I].X, LB.Runs[I].X), Label);
				Check(Near(LA.Runs[I].Width, LB.Runs[I].Width), Label);
			}
		}
	}
}
} // namespace

int main()
{
	constexpr float Cell = 7.1f;

	// Core ticket comparisons: equal-length values place every digit and unit identically.
	CheckSamePositions("111", "888", Cell, "111 vs 888");
	CheckSamePositions("111 W", "888 W", Cell, "111 W vs 888 W");
	CheckSamePositions("111", "208", Cell, "111 vs 208");
	CheckSamePositions("1:11:11", "8:58:58", Cell, "1:11:11 vs 8:58:58");
	CheckSamePositions("11.1 km", "88.8 km", Cell, "11.1 km vs 88.8 km");
	CheckSamePositions("+1.1 %", "+8.8 %", Cell, "+1.1 % vs +8.8 %");
	CheckSamePositions("1,111 W", "8,888 W", Cell, "1,111 W vs 8,888 W");
	CheckSamePositions("1111", "8888", Cell, "1111 vs 8888");

	// Tighter cell scale keeps positions aligned and shrinks width by exactly 1 cell per digit.
	const float Tight = Cell * 0.95f;
	CheckSamePositions("111", "888", Tight, "tight 111 vs 888");
	CheckSamePositions("1111 W", "8888 W", Tight, "tight 1111 W vs 8888 W");
	const auto Three = RunLayout("111 W", Tight, Veloverse::EDigitAlign::Left, 20.f);
	const auto Four = RunLayout("1111 W", Tight, Veloverse::EDigitAlign::Left, 20.f);
	Check(Near(Four.Total - Three.Total, Tight), "four digits wider than three by one cell");
	Check(Near(Four.Runs.back().X - Three.Runs.back().X, Tight), "unit moves by one cell on digit gain");

	// Non-digit runs stay grouped so kerning is preserved.
	const auto Mixed = RunLayout("12.3 km/h", Cell, Veloverse::EDigitAlign::Left, 0.f);
	Check(Mixed.Runs.size() == 5, "non-digit runs grouped (1, 2, ., 3, ' km/h')");
	Check(!Mixed.Runs[4].bDigit && Mixed.Runs[4].Length == 5, "trailing unit kept as one run");

	// Empty string and pure non-digits work cleanly.
	const auto Empty = RunLayout("", Cell, Veloverse::EDigitAlign::Centre, 50.f);
	Check(Empty.Runs.empty() && Near(Empty.Total, 0.f), "empty string");
	const auto Dash = RunLayout("FREE", Cell, Veloverse::EDigitAlign::Centre, 50.f);
	Check(Dash.Runs.size() == 1 && !Dash.Runs[0].bDigit && Near(Dash.Runs[0].X, 50.f - 12.f), "pure text centred");

	return Failures ? 1 : 0;
}
