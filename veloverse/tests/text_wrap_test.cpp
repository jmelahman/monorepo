// Engine-free model of Slate's rounded pixel metrics and the vertical room callers reserve.
#include "TextWrap.h"

#include <cassert>
#include <string>
#include <vector>

int main()
{
	using Lines = std::vector<std::string>;
	auto Check = [](std::string_view Text, float Budget, float Advance, int MaxLines, Lines Expected)
	{
		Lines Actual;
		auto Width = [=](std::string_view Line) { return Line.size() * Advance; };
		const int Count = Veloverse::WrapText(Text, Budget, MaxLines, Width,
		                                     [&](int Index, std::string_view Line)
		                                     {
			                                     assert(Index == static_cast<int>(Actual.size()));
			                                     assert(Width(Line) <= Budget);
			                                     Actual.emplace_back(Line);
		                                     });
		assert(Count == static_cast<int>(Expected.size()));
		assert(Actual == Expected);
	};

	// A line that fits at 1080p doesn't fit at 720p when the rounded advances
	// shrink less than the panel. Do not just scale the 1080p measurement.
	Check("one two three four", 110.f, 8.f, 4, {"one two three", "four"});
	Check("one two three four", 110.f * (2.f / 3.f), 6.f, 4, {"one two", "three four"});
	// The next control starts after two lines; ellipsize using the same pixel metrics.
	Check("one two three four five six", 73.f, 6.f, 2, {"one two", "three fou..."});
	Check("  one  two  ", 42.f, 6.f, 1, {"one two"});
	Check("one\ntwo three", 60.f, 6.f, 2, {"one", "two three"});
	Check("one\ntwo", 60.f, 6.f, 1, {"one..."});
	Check("unbreakable two", 42.f, 6.f, 2, {"unbr...", "two"});
	Check("unbreakable\ntwo", 42.f, 6.f, 2, {"unbr...", "two"});
	Check("   ", 42.f, 6.f, 2, {});
	Check("one", 42.f, 6.f, 0, {});
}
