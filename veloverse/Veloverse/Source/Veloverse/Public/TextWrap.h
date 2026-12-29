// Word wrapping with caller-supplied font metrics; the width and budget are both in draw pixels.
#pragma once

#include <string>
#include <string_view>
#include <utility>

namespace Veloverse
{
template <class Char, class Measure, class Draw>
int WrapText(std::basic_string_view<Char> Text, float PixelBudget, int MaxLines, Measure Width, Draw Emit)
{
	using String = std::basic_string<Char>;
	using View = std::basic_string_view<Char>;
	constexpr Char SpaceChar = ' ', Newline = '\n';
	constexpr Char Separators[] = {SpaceChar, Newline};
	const String Dots(3, Char('.'));

	auto Fit = [&](String Line)
	{
		while (!Line.empty() && Width(Line + Dots) > PixelBudget)
		{
			Line.pop_back();
			while (!Line.empty() && Line.back() == SpaceChar)
			{
				Line.pop_back();
			}
		}
		return !Line.empty() || Width(Dots) <= PixelBudget ? Line + Dots : String{};
	};

	int Lines = 0;
	String Line;
	bool ClippedWord = false;
	while (!Text.empty() && Lines < MaxLines)
	{
		if (Text.front() == SpaceChar)
		{
			Text.remove_prefix(1);
			continue;
		}
		if (Text.front() == Newline)
		{
			Text.remove_prefix(1);
			if (!ClippedWord && Lines + 1 == MaxLines && Text.find_first_not_of(SpaceChar) != View::npos)
			{
				Line = Fit(std::move(Line));
			}
			Emit(Lines++, View(Line));
			Line.clear();
			ClippedWord = false;
			continue;
		}

		const View Word = Text.substr(0, Text.find_first_of(View(Separators, 2)));
		String Next = Line;
		if (!Next.empty())
		{
			Next += SpaceChar;
		}
		Next += Word;
		if (!ClippedWord && Width(Next) <= PixelBudget)
		{
			Line = std::move(Next);
		}
		else if (Lines + 1 == MaxLines)
		{
			Emit(Lines, View(ClippedWord ? Line : Fit(std::move(Next))));
			return Lines + 1;
		}
		else if (!Line.empty() || ClippedWord)
		{
			Emit(Lines++, View(Line));
			Line.clear();
			ClippedWord = false;
			continue; // retry the word on the next line
		}
		else
		{
			Line = Fit(std::move(Next));
			ClippedWord = true;
		}
		Text.remove_prefix(Word.size());
	}
	if (!Line.empty() || ClippedWord)
	{
		Emit(Lines++, View(Line));
	}
	return Lines;
}
} // namespace Veloverse
