// Plain C++ number formatting with thousands commas and no engine types, so
// tests/number_format_test.cpp checks it without Unreal.
#pragma once

#include <cmath>
#include <cstdio>
#include <string>

namespace Veloverse
{
// "1,140" (Places = 0) or "1,924.5" (Places = 1).
inline std::string FormatThousands(double Value, int Places = 0)
{
	if (Places < 0)
	{
		Places = 0;
	}
	char Buf[64];
	std::snprintf(Buf, sizeof(Buf), "%.*f", Places, std::fabs(Value));
	std::string Out(Buf);
	const size_t Dot = Out.find('.');
	const size_t End = Dot == std::string::npos ? Out.size() : Dot;
	for (size_t At = End; At > 3; At -= 3)
	{
		Out.insert(At - 3, 1, ',');
	}
	// Suppress "-0" / "-0.0".
	if (Value < 0.0 && Out.find_first_of("123456789") != std::string::npos)
	{
		Out.insert(0, 1, '-');
	}
	return Out;
}
} // namespace Veloverse
