// Plain C++ tabular-digit layout with no engine types, so tests/digit_layout_test.cpp checks it
// without Unreal. Every ASCII digit ('0'..'9') gets an equal cell of width CellWidth; runs of
// non-digits stay whole so their kerning is kept.
#pragma once

#include <cstddef>
#include <vector>

namespace Veloverse
{
enum class EDigitAlign : unsigned char
{
	Left,
	Centre,
	Right,
};

struct FDigitRun
{
	std::size_t Start = 0;
	std::size_t Length = 0;
	float Width = 0.f; // cell width for a digit, measured width for a non-digit run
	float X = 0.f;     // left edge of the cell (digit) or of the run (non-digit)
	bool bDigit = false;
};

struct FDigitLayout
{
	float Total = 0.f;
	std::vector<FDigitRun> Runs;
};

template <typename CharT>
inline bool IsAsciiDigit(CharT Ch)
{
	return Ch >= CharT('0') && Ch <= CharT('9');
}

// MeasureRun(Start, Length) returns the rendered width of that non-digit slice.
template <typename CharT, typename MeasureFn>
inline FDigitLayout LayoutDigits(const CharT* Text, std::size_t Len, float CellWidth, EDigitAlign Align,
                                 float OriginX, MeasureFn&& MeasureRun)
{
	FDigitLayout Out;
	std::size_t I = 0;
	while (I < Len)
	{
		if (IsAsciiDigit(Text[I]))
		{
			FDigitRun R;
			R.Start = I;
			R.Length = 1;
			R.Width = CellWidth;
			R.bDigit = true;
			Out.Runs.push_back(R);
			Out.Total += CellWidth;
			++I;
		}
		else
		{
			const std::size_t Start = I;
			while (I < Len && !IsAsciiDigit(Text[I]))
			{
				++I;
			}
			FDigitRun R;
			R.Start = Start;
			R.Length = I - Start;
			R.Width = MeasureRun(Start, R.Length);
			R.bDigit = false;
			Out.Runs.push_back(R);
			Out.Total += R.Width;
		}
	}
	float At = Align == EDigitAlign::Left   ? OriginX
	         : Align == EDigitAlign::Centre ? OriginX - Out.Total * 0.5f
	                                        : OriginX - Out.Total;
	for (FDigitRun& R : Out.Runs)
	{
		R.X = At;
		At += R.Width;
	}
	return Out;
}
} // namespace Veloverse
