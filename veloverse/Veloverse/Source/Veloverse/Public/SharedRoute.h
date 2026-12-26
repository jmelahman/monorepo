// A route shared between riders: route.json, a small data file from a stranger (.ai/steam-workshop.md,
// "Treating a shared file as untrusted"). It holds a format version, a map id, a road-network
// version, loop yes/no and the stops, and nothing else. The reader takes only that; it shares no
// code with the CustomRoutes.json loader and nothing read here is written into that file. Plain
// C++ with no engine types, tested by tests/shared_route_test.cpp. No exceptions (Unreal builds
// without them).
#pragma once

#include "RouteGraph.h"

#include <algorithm>
#include <cstddef>
#include <filesystem>
#include <fstream>
#include <functional>
#include <string>
#include <string_view>
#include <system_error>
#include <vector>

#if !defined(_WIN32)
#include <fcntl.h>
#include <sys/stat.h>
#include <unistd.h>
#endif

namespace Veloverse::SharedRoute
{
inline constexpr const char* FileName = "route.json";
inline constexpr std::size_t MaxBytes = 16 * 1024;
inline constexpr std::size_t MinStops = 2;
inline constexpr std::size_t MaxStops = 12;
inline constexpr std::size_t MaxIdLength = 64; // a stop's or the map's
inline constexpr std::size_t MaxRoutes = 200;
inline constexpr std::size_t MaxNameChars = 48; // code points
inline constexpr int Format = 1;
// Raise when roads or junctions change. Informational: whether a route fits is decided by its stops.
inline constexpr int RoadsVersion = 1;
inline constexpr int MaxVersion = 9999;

// Why a route can't be ridden. NeedsMap and NoLongerFits are good files; the rest are rejected.
enum class EWhy
{
	Ok,
	NeedsMap,
	NoLongerFits,
	NoFolder,   // missing, not a folder, or a link
	NoFile,
	ExtraFile,  // anything beside route.json
	NotRegular, // a link (soft or hard), folder, pipe...
	TooBig,
	Unreadable,
	NotJson,
	Escape, // a backslash in a string; nothing we write needs one
	UnknownField,
	RepeatedField,
	MissingField,
	WrongType,
	TooDeep,
	BadVersion,
	BadMap,
	StopCount,
	BadStop,
};

// What the rider is told. A rejected file gets no detail.
inline const char* Message(EWhy Why)
{
	switch (Why)
	{
	case EWhy::Ok:
		return "";
	case EWhy::NeedsMap:
		return "Needs a map you don't have";
	case EWhy::NoLongerFits:
		return "No longer fits this map";
	default:
		return "Can't read this route";
	}
}

struct FFile
{
	std::string Map;
	int Roads = RoadsVersion;
	bool bLoop = false;
	std::vector<std::string> Stops;
};

namespace Detail
{
inline bool IsDigit(char C) { return C >= '0' && C <= '9'; }

// A reader for this one schema, without recursion: an object of fields, the stops the only array.
struct FReader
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

	EWhy String(std::string& Out)
	{
		if (!Take('"'))
		{
			return EWhy::NotJson;
		}
		Out.clear();
		for (; At < Text.size(); ++At)
		{
			const char C = Text[At];
			if (C == '"')
			{
				++At;
				return EWhy::Ok;
			}
			if (C == '\\')
			{
				return EWhy::Escape;
			}
			if (static_cast<unsigned char>(C) < 0x20)
			{
				return EWhy::NotJson;
			}
			Out.push_back(C);
		}
		return EWhy::NotJson;
	}

	// The value here isn't of the type wanted: say how, having looked only at its start.
	EWhy Other(EWhy Wrong)
	{
		const char C = Peek();
		if (C == '{' || C == '[')
		{
			return EWhy::TooDeep;
		}
		if (C == '"' || C == '-' || IsDigit(C) || Word("true") || Word("false") || Word("null"))
		{
			return Wrong;
		}
		return EWhy::NotJson;
	}

	EWhy Version(int& Out)
	{
		const char C = Peek();
		if (C != '-' && !IsDigit(C))
		{
			return Other(EWhy::BadVersion);
		}
		const bool bNegative = Take('-');
		if (At >= Text.size() || !IsDigit(Text[At]))
		{
			return EWhy::NotJson;
		}
		if (Text[At] == '0' && At + 1 < Text.size() && IsDigit(Text[At + 1]))
		{
			return EWhy::NotJson;
		}
		int Value = 0;
		for (; At < Text.size() && IsDigit(Text[At]); ++At)
		{
			// Held just past the top, so no length of digits overflows.
			Value = std::min(Value * 10 + (Text[At] - '0'), MaxVersion + 1);
		}
		const bool bWhole = At >= Text.size() || (Text[At] != '.' && Text[At] != 'e' && Text[At] != 'E');
		if (bNegative || !bWhole || Value < 1 || Value > MaxVersion)
		{
			return EWhy::BadVersion;
		}
		Out = Value;
		return EWhy::Ok;
	}
};

inline bool IsMapId(std::string_view Id)
{
	return !Id.empty() && Id.size() <= MaxIdLength &&
	       std::all_of(Id.begin(), Id.end(), [](char C) { return (C >= 'a' && C <= 'z') || IsDigit(C) || C == '_'; });
}

inline bool IsStopId(std::string_view Id)
{
	return !Id.empty() && Id.size() <= MaxIdLength &&
	       std::all_of(Id.begin(), Id.end(), [](char C)
	                   { return (C >= 'a' && C <= 'z') || (C >= 'A' && C <= 'Z') || IsDigit(C) || C == '_'; });
}

inline EWhy Stops(FReader& In, std::vector<std::string>& Out)
{
	if (In.Peek() == '{')
	{
		return EWhy::TooDeep;
	}
	if (!In.Take('['))
	{
		return In.Other(EWhy::WrongType);
	}
	if (In.Take(']'))
	{
		return EWhy::Ok;
	}
	do
	{
		if (In.Peek() != '"')
		{
			return In.Other(EWhy::WrongType);
		}
		std::string Id;
		if (const EWhy Why = In.String(Id); Why != EWhy::Ok)
		{
			return Why;
		}
		if (!IsStopId(Id))
		{
			return EWhy::BadStop;
		}
		if (Out.size() == MaxStops)
		{
			return EWhy::StopCount;
		}
		Out.push_back(std::move(Id));
	} while (In.Take(','));
	return In.Take(']') ? EWhy::Ok : EWhy::NotJson;
}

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

inline bool IsSpace(long C)
{
	return C == ' ' || C == 0xA0 || C == 0x1680 || (C >= 0x2000 && C <= 0x200A) || C == 0x202F || C == 0x205F ||
	       C == 0x3000;
}
} // namespace Detail

// A name fit to draw as plain text: UTF-8, hidden characters gone, spaces single and trimmed, at
// most MaxNameChars. Empty if nothing visible is left.
inline std::string CleanName(std::string_view Name)
{
	std::string Out;
	std::size_t At = 0, Count = 0;
	bool bSpace = false, bVisible = false;
	while (At < Name.size() && Count < MaxNameChars)
	{
		const std::size_t From = At;
		const long C = Detail::NextCodePoint(Name, At);
		if (C < 0 || Detail::IsHidden(C))
		{
			continue;
		}
		if (Detail::IsSpace(C))
		{
			bSpace = !Out.empty();
			continue;
		}
		if (bSpace)
		{
			if (Count + 2 > MaxNameChars)
			{
				break;
			}
			Out.push_back(' ');
			++Count;
			bSpace = false;
		}
		Out.append(Name.substr(From, At - From));
		++Count;
		bVisible = bVisible || (C != 0x200C && C != 0x200D); // the joiners draw nothing alone
	}
	return bVisible ? Out : std::string();
}

// The file's text, checked on its own; Out is good only on Ok.
inline EWhy Parse(std::string_view Text, FFile& Out)
{
	if (Text.size() > MaxBytes)
	{
		return EWhy::TooBig;
	}
	Detail::FReader In{Text};
	if (!In.Take('{'))
	{
		return EWhy::NotJson;
	}
	static constexpr const char* Fields[] = {"format", "map", "roads", "loop", "stops"};
	bool bSeen[5] = {};
	FFile File;
	if (!In.Take('}'))
	{
		do
		{
			std::string Key;
			if (const EWhy Why = In.String(Key); Why != EWhy::Ok)
			{
				return Why;
			}
			int Field = 0;
			while (Field < 5 && Key != Fields[Field])
			{
				++Field;
			}
			if (Field == 5)
			{
				return EWhy::UnknownField;
			}
			if (bSeen[Field])
			{
				return EWhy::RepeatedField;
			}
			bSeen[Field] = true;
			if (!In.Take(':'))
			{
				return EWhy::NotJson;
			}
			EWhy Why = EWhy::Ok;
			if (Field == 0)
			{
				int Version = 0;
				Why = In.Version(Version);
				if (Why == EWhy::Ok && Version != Format)
				{
					Why = EWhy::BadVersion;
				}
			}
			else if (Field == 1)
			{
				Why = In.Peek() == '"' ? In.String(File.Map) : In.Other(EWhy::WrongType);
				if (Why == EWhy::Ok && !Detail::IsMapId(File.Map))
				{
					Why = EWhy::BadMap;
				}
			}
			else if (Field == 2)
			{
				Why = In.Version(File.Roads);
			}
			else if (Field == 3)
			{
				if (In.Word("true"))
				{
					File.bLoop = true;
				}
				else if (!In.Word("false"))
				{
					Why = In.Other(EWhy::WrongType);
				}
			}
			else
			{
				Why = Detail::Stops(In, File.Stops);
			}
			if (Why != EWhy::Ok)
			{
				return Why;
			}
		} while (In.Take(','));
		if (!In.Take('}'))
		{
			return EWhy::NotJson;
		}
	}
	In.Space();
	if (In.At != Text.size())
	{
		return EWhy::NotJson;
	}
	if (!std::all_of(std::begin(bSeen), std::end(bSeen), [](bool B) { return B; }))
	{
		return EWhy::MissingField;
	}
	// At least two places: a stop repeated in a row counts once.
	if (File.Stops.size() < MinStops ||
	    std::adjacent_find(File.Stops.begin(), File.Stops.end(), std::not_equal_to<>()) == File.Stops.end())
	{
		return EWhy::StopCount;
	}
	Out = std::move(File);
	return EWhy::Ok;
}

// The file's text, with the forks' fixed names. Empty if the reader would reject it.
inline std::string Write(const FFile& File)
{
	std::string Out = "{\"format\":" + std::to_string(Format) + ",\"map\":\"" + File.Map +
	                  "\",\"roads\":" + std::to_string(File.Roads) + ",\"loop\":" + (File.bLoop ? "true" : "false") +
	                  ",\"stops\":[";
	for (std::size_t I = 0; I < File.Stops.size(); ++I)
	{
		// Checked here too: a quote in an id would otherwise change what the text says.
		if (!Detail::IsStopId(File.Stops[I]))
		{
			return {};
		}
		Out += (I ? ",\"" : "\"") + FixedForkId(File.Stops[I]) + "\"";
	}
	Out += "]}\n";
	FFile Back;
	return Detail::IsMapId(File.Map) && Parse(Out, Back) == EWhy::Ok ? Out : std::string();
}

namespace Detail
{
// A real folder (not a link to one) holding nothing but, perhaps, route.json.
inline EWhy CheckFolder(std::filesystem::path& Folder, bool& bHasFile)
{
	namespace fs = std::filesystem;
	std::error_code Error;
	if (!Folder.has_filename()) // "dir/" would be followed through a link
	{
		Folder = Folder.parent_path();
	}
	if (!fs::is_directory(fs::symlink_status(Folder, Error)))
	{
		return EWhy::NoFolder;
	}
	bHasFile = false;
	fs::directory_iterator It(Folder, Error);
	for (; !Error && It != fs::directory_iterator(); It.increment(Error))
	{
		if (It->path().filename() != fs::path(FileName))
		{
			return EWhy::ExtraFile;
		}
		bHasFile = true;
	}
	return Error ? EWhy::Unreadable : EWhy::Ok;
}
} // namespace Detail

// route.json's bytes from the folder Steam gives, its kind and size checked before reading.
inline EWhy ReadFolder(std::filesystem::path Folder, std::string& Out)
{
	namespace fs = std::filesystem;
	bool bHasFile = false;
	if (const EWhy Why = Detail::CheckFolder(Folder, bHasFile); Why != EWhy::Ok)
	{
		return Why;
	}
	if (!bHasFile)
	{
		return EWhy::NoFile;
	}
	const fs::path Path = Folder / FileName;
	std::error_code Error;
	if (!fs::is_regular_file(fs::symlink_status(Path, Error)) || fs::hard_link_count(Path, Error) != 1 || Error)
	{
		return EWhy::NotRegular;
	}
	std::string Text(MaxBytes + 1, '\0');
	std::size_t Got = 0;
#if defined(_WIN32)
	const auto Size = fs::file_size(Path, Error);
	if (Error)
	{
		return EWhy::Unreadable;
	}
	if (Size > MaxBytes)
	{
		return EWhy::TooBig;
	}
	std::ifstream Stream(Path, std::ios::binary);
	if (!Stream)
	{
		return EWhy::Unreadable;
	}
	Stream.read(Text.data(), static_cast<std::streamsize>(Text.size()));
	Got = static_cast<std::size_t>(Stream.gcount());
#else
	// No following a link put there since, and no waiting on a pipe.
	const int File = ::open(Path.c_str(), O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC);
	if (File < 0)
	{
		return EWhy::Unreadable;
	}
	struct stat Info = {};
	EWhy Why = EWhy::Ok;
	if (::fstat(File, &Info) != 0 || !S_ISREG(Info.st_mode) || Info.st_nlink != 1)
	{
		Why = EWhy::NotRegular;
	}
	else if (Info.st_size > static_cast<off_t>(MaxBytes))
	{
		Why = EWhy::TooBig;
	}
	while (Why == EWhy::Ok && Got < Text.size())
	{
		const auto Read = ::read(File, Text.data() + Got, Text.size() - Got);
		if (Read == 0)
		{
			break;
		}
		if (Read < 0)
		{
			Why = EWhy::Unreadable;
			break;
		}
		Got += static_cast<std::size_t>(Read);
	}
	::close(File);
	if (Why != EWhy::Ok)
	{
		return Why;
	}
#endif
	if (Got > MaxBytes) // grew after the check
	{
		return EWhy::TooBig;
	}
	Text.resize(Got);
	Out = std::move(Text);
	return EWhy::Ok;
}

// Writes route.json into an existing folder that holds nothing else, replacing an earlier one.
inline bool WriteFolder(std::filesystem::path Folder, const FFile& File)
{
	const std::string Text = Write(File);
	bool bHasFile = false;
	if (Text.empty() || Detail::CheckFolder(Folder, bHasFile) != EWhy::Ok)
	{
		return false;
	}
	const std::filesystem::path Path = Folder / FileName;
	std::error_code Error;
	std::filesystem::remove(Path, Error); // a link is removed, not written through
	if (Error)
	{
		return false;
	}
	std::ofstream Stream(Path, std::ios::binary | std::ios::trunc);
	Stream << Text;
	Stream.close();
	return !Stream.fail();
}

struct FItem
{
	std::filesystem::path Folder;
	std::string Title; // the item's Steam title, if Steam gave one
};

struct FShared
{
	std::filesystem::path Folder;
	EWhy Why = EWhy::Ok;
	FFile File;      // empty if rejected
	std::string Name; // fit to draw as plain text
	double Metres = 0.0; // worked out here, on Ok
	double Climb = 0.0;
};

// The installed map's roads, or null if the map isn't installed. Never answer with another map's.
using FRoadsFor = std::function<const FRoadNetwork*(const std::string& Map)>;

inline FShared Load(const FItem& Item, const FRoadsFor& RoadsFor)
{
	FShared Out;
	Out.Folder = Item.Folder;
	Out.Name = CleanName(Item.Title);
	std::string Text;
	Out.Why = ReadFolder(Item.Folder, Text);
	if (Out.Why == EWhy::Ok)
	{
		Out.Why = Parse(Text, Out.File);
	}
	const FRoadNetwork* Roads = nullptr;
	if (Out.Why == EWhy::Ok)
	{
		Roads = RoadsFor(Out.File.Map);
		if (!Roads)
		{
			Out.Why = EWhy::NeedsMap;
		}
		else if (const auto Plan = Roads->Plan(Out.File.Stops, Out.File.bLoop))
		{
			const FRouteLine Line = Roads->Line(*Plan);
			Out.Metres = Line.Metres;
			Out.Climb = Line.Climb;
			if (Line.Points.size() < 2)
			{
				Out.Why = EWhy::NoLongerFits;
			}
		}
		else
		{
			Out.Why = EWhy::NoLongerFits;
		}
	}
	if (Out.Name.empty() && Roads)
	{
		// After its first and last stops.
		const FNetNode* First = Roads->Node(Roads->CanonicalId(Out.File.Stops.front()));
		const FNetNode* Last = Roads->Node(Roads->CanonicalId(Out.File.Stops.back()));
		if (First && Last)
		{
			Out.Name = CleanName(First->Name == Last->Name ? First->Name : First->Name + " to " + Last->Name);
		}
	}
	if (Out.Name.empty())
	{
		Out.Name = "Shared route";
	}
	return Out;
}

// Each item on its own, so a bad one touches no other; the first MaxRoutes only.
inline std::vector<FShared> LoadAll(const std::vector<FItem>& Items, const FRoadsFor& RoadsFor)
{
	std::vector<FShared> Out;
	for (std::size_t I = 0; I < Items.size() && I < MaxRoutes; ++I)
	{
		Out.push_back(Load(Items[I], RoadsFor));
	}
	return Out;
}
} // namespace Veloverse::SharedRoute
