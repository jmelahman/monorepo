// Bounded, engine-free JSON for untrusted Workshop files. No exceptions or locale dependence.
#pragma once

#include <charconv>
#include <cmath>
#include <cstddef>
#include <map>
#include <string>
#include <string_view>
#include <vector>

namespace Veloverse::StrictJson
{
enum class EError { Ok, Syntax, Escape, Number, Duplicate, Depth, Size };

// The next code point of UTF-8 from At, or -1 for a byte that isn't the start of a good one.
inline long NextCodePoint(std::string_view S, std::size_t& At)
{
	const auto Lead = static_cast<unsigned char>(S[At++]);
	if (Lead < 0x80)
	{
		return Lead;
	}
	const int More = Lead >= 0xF0 && Lead <= 0xF4 ? 3 : Lead >= 0xE0 && Lead <= 0xEF ? 2 : Lead >= 0xC2 && Lead <= 0xDF ? 1 : 0;
	if (More == 0 || At + More > S.size())
	{
		return -1;
	}
	long Code = Lead & (0x3F >> More);
	for (int I = 0; I < More; ++I)
	{
		const auto Byte = static_cast<unsigned char>(S[At + I]);
		if ((Byte & 0xC0) != 0x80)
		{
			return -1;
		}
		Code = (Code << 6) | (Byte & 0x3F);
	}
	const long Least = More == 1 ? 0x80 : More == 2 ? 0x800 : 0x10000;
	if (Code < Least || Code > 0x10FFFF || (Code >= 0xD800 && Code <= 0xDFFF))
	{
		return -1;
	}
	At += More;
	return Code;
}

// Controls, text-direction marks and other characters that hide or reorder text.
inline bool IsHidden(long C)
{
	return C < 0x20 || (C >= 0x7F && C <= 0x9F) || C == 0xAD || C == 0x061C || C == 0x180E || C == 0x200B ||
	       C == 0x200E || C == 0x200F || (C >= 0x2028 && C <= 0x202E) || (C >= 0x2060 && C <= 0x206F) || C == 0xFEFF ||
	       (C >= 0xFFF9 && C <= 0xFFFF) || (C >= 0xE0000 && C <= 0xE0FFF);
}

inline bool IsDigit(char C) { return C >= '0' && C <= '9'; }

// Cursor shared by the strict reader and the route schema.
struct FCursor
{
	std::string_view Text;
	std::size_t At = 0;

	void Space()
	{
		while (At < Text.size() && (Text[At] == ' ' || Text[At] == '\t' || Text[At] == '\r' || Text[At] == '\n'))
		{
			++At;
		}
	}
	char Peek()
	{
		Space();
		return At < Text.size() ? Text[At] : '\0';
	}
	bool Take(char C)
	{
		if (Peek() != C || At >= Text.size())
		{
			return false;
		}
		++At;
		return true;
	}
	bool Word(std::string_view W)
	{
		Space();
		if (Text.substr(At, W.size()) != W)
		{
			return false;
		}
		At += W.size();
		return true;
	}

	static void Encode(std::string& Out, long C)
	{
		if (C < 0x80) Out.push_back(static_cast<char>(C));
		else
		{
			const int More = C < 0x800 ? 1 : C < 0x10000 ? 2 : 3;
			Out.push_back(static_cast<char>((More == 1 ? 0xC0 : More == 2 ? 0xE0 : 0xF0) | (C >> (6 * More))));
			for (int I = More - 1; I >= 0; --I) Out.push_back(static_cast<char>(0x80 | ((C >> (6 * I)) & 63)));
		}
	}

	long Hex()
	{
		if (Text.size() - At < 4) return -1;
		long Value = 0;
		for (int I = 0; I < 4; ++I)
		{
			const char C = Text[At++];
			if (IsDigit(C)) Value = 16 * Value + (C - '0');
			else if (C >= 'a' && C <= 'f') Value = 16 * Value + (C - 'a' + 10);
			else if (C >= 'A' && C <= 'F') Value = 16 * Value + (C - 'A' + 10);
			else return -1;
		}
		return Value;
	}

	EError ReadString(std::string& Out, bool Escapes = true)
	{
		if (!Take('"')) return EError::Syntax;
		Out.clear();
		while (At < Text.size())
		{
			const auto Start = At;
			const long C = NextCodePoint(Text, At);
			if (C < 0x20) return EError::Syntax;
			if (C == '"') return EError::Ok;
			if (C != '\\') { Out.append(Text.substr(Start, At - Start)); continue; }
			if (!Escapes) return EError::Escape;
			if (At == Text.size()) return EError::Syntax;
			switch (Text[At++])
			{
			case '"': Out += '"'; break;
			case '\\': Out += '\\'; break;
			case '/': Out += '/'; break;
			case 'b': Out += '\b'; break;
			case 'f': Out += '\f'; break;
			case 'n': Out += '\n'; break;
			case 'r': Out += '\r'; break;
			case 't': Out += '\t'; break;
			case 'u':
			{
				long Code = Hex();
				if (Code < 0) return EError::Syntax;
				if (Code >= 0xD800 && Code <= 0xDBFF)
				{
					if (Text.substr(At, 2) != "\\u") return EError::Syntax;
					At += 2;
					const long Low = Hex();
					if (Low < 0xDC00 || Low > 0xDFFF) return EError::Syntax;
					Code = 0x10000 + ((Code - 0xD800) << 10) + (Low - 0xDC00);
				}
				else if (Code >= 0xDC00 && Code <= 0xDFFF) return EError::Syntax;
				Encode(Out, Code);
				break;
			}
			default: return EError::Syntax;
			}
		}
		return EError::Syntax;
	}

	EError ReadNumber(double& Out, bool& Integer, double MaxMagnitude)
	{
		Space();
		const auto Start = At;
		if (At < Text.size() && Text[At] == '-') ++At;
		if (At == Text.size() || !IsDigit(Text[At])) return EError::Syntax;
		if (Text[At++] != '0') while (At < Text.size() && IsDigit(Text[At])) ++At;
		Integer = true; // Integer slots accept integer tokens only, not rounded fractions.
		const auto Digits = [&]()
		{
			const auto First = At;
			while (At < Text.size() && IsDigit(Text[At])) ++At;
			return At > First;
		};
		if (At < Text.size() && Text[At] == '.')
		{
			Integer = false;
			++At;
			if (!Digits()) return EError::Syntax;
		}
		if (At < Text.size() && (Text[At] == 'e' || Text[At] == 'E'))
		{
			Integer = false;
			++At;
			if (At < Text.size() && (Text[At] == '+' || Text[At] == '-')) ++At;
			if (!Digits()) return EError::Syntax;
		}
		const auto End = Text.data() + At;
		const auto Converted = std::from_chars(Text.data() + Start, End, Out);
		if (Converted.ec != std::errc{} || Converted.ptr != End || !std::isfinite(Out) ||
		    std::abs(Out) > MaxMagnitude) return EError::Number;
		if (Out == 0) Out = 0;
		return EError::Ok;
	}
};

enum class EKind { Null, Bool, Number, String, Array, Object };
struct FSpan { std::size_t First = 0, End = 0; }; // Half-open UTF-8 byte offsets.
struct FValue
{
	EKind Kind = EKind::Null;
	double Number = 0;
	bool Integer = false;
	std::string String;
	std::vector<FValue> Array;
	std::map<std::string, FValue, std::less<>> Object;
	FSpan Span, KeySpan;

	const FValue* Find(std::string_view Key) const
	{
		const auto It = Object.find(Key);
		return It == Object.end() ? nullptr : &It->second;
	}
};

struct FReader : FCursor
{
	std::size_t MaxDepth;
	double MaxMagnitude;

	EError Value(FValue& Out, std::size_t Depth)
	{
		Space();
		Out.Span.First = At;
		const auto Why = ReadValue(Out, Depth);
		Out.Span.End = At;
		return Why;
	}

	EError ReadValue(FValue& Out, std::size_t Depth)
	{
		switch (Peek())
		{
		case '{':
		case '[':
		{
			if (Depth >= MaxDepth) return EError::Depth;
			const bool Object = Take('{');
			if (!Object) Take('[');
			Out.Kind = Object ? EKind::Object : EKind::Array;
			const char End = Object ? '}' : ']';
			if (Take(End)) return EError::Ok;
			do
			{
				FValue* Item;
				if (Object)
				{
					Space();
					const auto KeyStart = At;
					std::string Key;
					if (auto Why = ReadString(Key); Why != EError::Ok) return Why;
					const FSpan KeySpan{KeyStart, At};
					if (!Take(':')) return EError::Syntax;
					const auto [It, Inserted] = Out.Object.try_emplace(std::move(Key));
					if (!Inserted) { At = KeyStart; return EError::Duplicate; }
					Item = &It->second;
					Item->KeySpan = KeySpan;
				}
				else Item = &Out.Array.emplace_back();
				if (auto Why = Value(*Item, Depth + 1); Why != EError::Ok) return Why;
			} while (Take(','));
			return Take(End) ? EError::Ok : EError::Syntax;
		}
		case '"': Out.Kind = EKind::String; return ReadString(Out.String);
		case 'n': return Word("null") ? EError::Ok : EError::Syntax;
		case 't':
		case 'f':
			Out.Kind = EKind::Bool;
			if (Word("true")) { Out.Number = 1; return EError::Ok; }
			return Word("false") ? EError::Ok : EError::Syntax;
		default:
			Out.Kind = EKind::Number;
			return ReadNumber(Out.Number, Out.Integer, MaxMagnitude);
		}
	}
};

inline EError Parse(std::string_view Text, FValue& Out, std::size_t MaxBytes, std::size_t MaxDepth = 20,
                    double MaxMagnitude = 1e100, std::size_t* Offset = nullptr)
{
	if (Text.size() > MaxBytes) return EError::Size;
	FReader Reader{{Text}, MaxDepth, MaxMagnitude};
	FValue Value;
	const auto Why = Reader.Value(Value, 0);
	if (Offset) *Offset = Reader.At;
	if (Why != EError::Ok) return Why;
	Reader.Space();
	if (Offset) *Offset = Reader.At;
	if (Reader.At != Text.size()) return EError::Syntax;
	Out = std::move(Value);
	return EError::Ok;
}
} // namespace Veloverse::StrictJson
