// Local rebuildable chart index and projected sample cache. Worker-owned; never writes a ride.
#pragma once

#include "CustomCharts/RideSources.h"

#include <filesystem>
#include <fstream>
#if defined(__linux__)
#include <sys/stat.h>
#endif

namespace Veloverse::Charts
{
namespace Detail
{
namespace fs = std::filesystem;
using FStop = std::function<bool()>;
inline constexpr std::size_t RideBytes = 8 * MiB, IndexBytes = 64 * MiB;

inline fs::path Path(std::string_view Utf8)
{
	return fs::path(std::u8string(Utf8.begin(), Utf8.end()));
}
inline std::string Utf8(const fs::path& P)
{
	const auto Text = P.u8string();
	return {Text.begin(), Text.end()};
}
inline bool RideName(std::string_view Name)
{
	return IsText(Name, 256) && Name.ends_with(".json") &&
	       Name.find_first_of("/\\:") == std::string::npos;
}
inline bool ReadBytes(const fs::path& File, std::size_t Size, std::string& Out, const FStop& Stop)
{
	std::ifstream Input(File, std::ios::binary);
	if (!Input) return false;
	Out.resize(Size);
	for (std::size_t Offset = 0; Offset < Size;)
	{
		if (Stop && Stop()) return false;
		const auto Count = std::min<std::size_t>(65536, Size - Offset);
		if (!Input.read(Out.data() + Offset, static_cast<std::streamsize>(Count))) return false;
		Offset += Count;
	}
	return Input.peek() == std::char_traits<char>::eof() && !Input.bad();
}

struct FFingerprint
{
	std::uint64_t Size = 0, Stamp = 0, Signature = 0;
	bool operator==(const FFingerprint&) const = default;
};

// The stamp covers ordinary writes. Include a head/tail signature when scanning so timestamp-
// preserving replacements with changed summary or trailing samples also invalidate cached data.
inline std::uint64_t Hash(std::string_view Text, std::uint64_t Value = 14695981039346656037ull)
{
	for (unsigned char C : Text) { Value ^= C; Value *= 1099511628211ull; }
	return Value;
}
inline std::optional<FFingerprint> Fingerprint(const fs::path& P)
{
	std::error_code Ec;
	if (!fs::is_regular_file(fs::symlink_status(P, Ec))) return {};
	const auto Size = fs::file_size(P, Ec);
	if (Ec) return {};
	const auto Stamp = fs::last_write_time(P, Ec);
	if (Ec) return {};
	std::ifstream File(P, std::ios::binary);
	if (!File) return {};
	std::array<char, 4096> Block;
	const auto Count = static_cast<std::streamsize>(std::min<std::uintmax_t>(Size, Block.size()));
	if (!File.read(Block.data(), Count)) return {};
	auto Signature = Hash({Block.data(), static_cast<std::size_t>(Count)});
	if (Size > Block.size())
	{
		if (!File.seekg(-Count, std::ios::end) || !File.read(Block.data(), Count)) return {};
		Signature = Hash({Block.data(), static_cast<std::size_t>(Count)}, Signature);
	}
	#if defined(__linux__)
	// ctime/inode also detect replacements preserving size, mtime and unchanged file ends.
	struct stat Info{};
	if (::lstat(P.c_str(), &Info) != 0 || !S_ISREG(Info.st_mode)) return {};
	const std::uint64_t Identity[] = {static_cast<std::uint64_t>(Info.st_ino),
	    static_cast<std::uint64_t>(Info.st_ctim.tv_sec), static_cast<std::uint64_t>(Info.st_ctim.tv_nsec)};
	Signature = Hash({reinterpret_cast<const char*>(Identity), sizeof(Identity)}, Signature);
#endif
	return FFingerprint{Size, static_cast<std::uint64_t>(Stamp.time_since_epoch().count()), Signature};
}

struct FSaveText : StrictJson::FCursor
{
	const FStop& Stop;
	std::size_t NextCheck = 0;
	bool Continuing()
	{
		if (At < NextCheck) return true;
		NextCheck = At + 16384;
		return !Stop || !Stop();
	}
	// Lexical JSON number check when no caller needs a binary64 value.
	bool SkipNumber()
	{
		Space();
		if (At < Text.size() && Text[At] == '-') ++At;
		if (At == Text.size() || !StrictJson::IsDigit(Text[At])) return false;
		if (Text[At++] != '0')
			while (At < Text.size() && StrictJson::IsDigit(Text[At])) { ++At; if (!Continuing()) return false; }
		const auto Digits = [&]()
		{
			const auto Start = At;
			while (At < Text.size() && StrictJson::IsDigit(Text[At])) { ++At; if (!Continuing()) return false; }
			return At != Start;
		};
		if (At < Text.size() && Text[At] == '.') { ++At; if (!Digits()) return false; }
		if (At < Text.size() && (Text[At] == 'e' || Text[At] == 'E'))
		{
			++At;
			if (At < Text.size() && (Text[At] == '+' || Text[At] == '-')) ++At;
			if (!Digits()) return false;
		}
		return true;
	}
	bool Skip(int Depth = 0)
	{
		if (Depth == 20 || !Continuing()) return false;
		if (Peek() == '"')
		{
			std::string Ignored;
			return ReadString(Ignored) == StrictJson::EError::Ok;
		}
		if (Peek() == '[' || Peek() == '{')
		{
			const bool Obj = Take('{');
			if (!Obj) Take('[');
			const char End = Obj ? '}' : ']';
			if (Take(End)) return true;
			std::set<std::string> Keys;
			do
			{
				if (Obj)
				{
					std::string Key;
					if (ReadString(Key) != StrictJson::EError::Ok || !Keys.insert(std::move(Key)).second || !Take(':')) return false;
				}
				if (!Skip(Depth + 1)) return false;
			} while (Take(','));
			return Take(End);
		}
		return Word("true") || Word("false") || Word("null") || SkipNumber();
	}

	using FProjected = std::array<std::vector<double>, 8>;
	static constexpr std::string_view Names[] = {"m","w","rpm","bpm","ms","ele_m","east_m","south_m"};
	bool Samples(unsigned Mask, std::size_t& Count, FProjected* Out)
	{
		if (!Take('{')) return false;
		std::set<std::string> Seen;
		if (Take('}')) return true;
		do
		{
			std::string Key;
			if (ReadString(Key) != StrictJson::EError::Ok || !Seen.insert(Key).second || !Take(':')) return false;
			const auto Col = std::find(std::begin(Names), std::end(Names), Key) - std::begin(Names);
			const bool Decode = Col < 8 && (Mask & (1u << Col));
			if ((Col != 0 && !Decode) || Peek() != '[')
			{
				if (!Skip()) return false;
				continue;
			}
			Take('[');
			std::size_t N = 0;
			if (!Take(']'))
			{
				do
				{
					if (!Continuing() || ++N > MaxRideSamples) return false;
					double Value = Null;
					if (!Word("null"))
					{
						const auto Begin = At;
						if (Decode)
						{
							bool Int;
							if (ReadNumber(Value, Int, Magnitude) != StrictJson::EError::Ok)
							{
								At = Begin;
								if (!Skip()) return false;
								Value = Null;
							}
						}
						else if (!Skip()) return false;
					}
					if (Decode) (*Out)[Col].push_back(Value);
				} while (Take(','));
				if (!Take(']')) return false;
			}
			if (Col == 0) Count = N;
		} while (Take(','));
		return Take('}');
	}
	bool Scan(std::size_t& Count, std::string* Compact = nullptr, unsigned Mask = 0, FProjected* Out = nullptr)
	{
		if (Text.starts_with("\xef\xbb\xbf")) At = 3;
		if (!Take('{')) return false;
		std::set<std::string> Seen;
		if (Compact) *Compact = "{";
		if (!Take('}'))
		{
			do
			{
				if (!Continuing()) return false;
				Space();
				const auto Begin = At;
				std::string Key;
				if (ReadString(Key) != StrictJson::EError::Ok || !Seen.insert(Key).second || !Take(':')) return false;
				if (Key == "samples") { if (!Samples(Mask, Count, Out)) return false; }
				else
				{
					if (!Skip()) return false;
					if (Compact && OneOf(Key, {"started","summary","route","map","workout","ftp_w","weight_kg","max_bpm",
					                           "curve_w","climbs","workouts","plan_session"}))
					{
						if (Compact->size() + At - Begin + 2 > MaxBytes) return false;
						if (Compact->size() > 1) *Compact += ',';
						Compact->append(Text.substr(Begin, At - Begin));
					}
				}
			} while (Take(','));
			if (!Take('}')) return false;
		}
		if (Compact) *Compact += '}';
		Space();
		return At == Text.size();
	}
};

struct FTrainingView
{
	const J& Value;
	std::optional<std::string> String(const char* Key) const
	{
		if (const auto* V = Value.Find(Key); V && V->Kind == K::String) return V->String;
		return {};
	}
	std::optional<double> Number(const char* Key) const
	{
		if (const auto* V = Value.Find(Key); V && V->Kind == K::Number) return V->Number;
		return {};
	}
	bool IsNull(const char* Key) const
	{
		const auto* V = Value.Find(Key);
		return V && V->Kind == K::Null;
	}
	std::optional<FTrainingView> Child(const char* Key) const
	{
		if (const auto* V = Value.Find(Key); V && V->Kind == K::Object) return FTrainingView{*V};
		return {};
	}
	template<class F> void EachObject(const char* Key, F Visit) const
	{
		if (const auto* V = Value.Find(Key); V && V->Kind == K::Array)
			for (const auto& Item : V->Array) if (Item.Kind == K::Object) Visit(FTrainingView{Item});
	}
};
inline double Scalar(const J& V, const char* Key)
{
	return FTrainingView{V}.Number(Key).value_or(Null);
}
inline std::string Label(const J& V, const char* Key)
{
	const auto Text = FTrainingView{V}.String(Key);
	if (!Text) return {};
	std::string Result;
	for (std::size_t At = 0; At < Text->size();)
	{
		const auto Begin = At;
		const long C = StrictJson::NextCodePoint(*Text, At);
		if (Result.size() + At - Begin > 256) break;
		if (!StrictJson::IsHidden(C)) Result.append(*Text, Begin, At - Begin);
	}
	return Result;
}
inline double CivilStart(std::string_view Text)
{
	if (Text.size() < 19 || Text[4] != '-' || Text[7] != '-' || Text[10] != 'T' ||
	    Text[13] != ':' || Text[16] != ':') return Null;
	const auto ParsePart = [&](std::size_t Begin, std::size_t Count)
	{
		const auto Part = Text.substr(Begin, Count);
		if (!std::all_of(Part.begin(), Part.end(), StrictJson::IsDigit)) return -1;
		int Value = 0;
		std::from_chars(Part.data(), Part.data() + Part.size(), Value);
		return Value;
	};
	const int Y = ParsePart(0,4), M = ParsePart(5,2), D = ParsePart(8,2);
	const int H = ParsePart(11,2), Min = ParsePart(14,2), S = ParsePart(17,2);
	const std::chrono::year_month_day Date{
	    std::chrono::year{Y}, std::chrono::month{static_cast<unsigned>(M)}, std::chrono::day{static_cast<unsigned>(D)}};
	if (Y < 1 || M < 1 || D < 1 || !Date.ok() || H < 0 || H > 23 || Min < 0 || Min > 59 || S < 0 || S > 59)
		return Null;
	return std::chrono::sys_days(Date).time_since_epoch().count() * 86400.0 + H * 3600 + Min * 60 + S;
}

inline bool DecodeSummary(std::string_view Compact, FRideSummary& Ride)
{
	J Root;
	if (StrictJson::Parse(Compact, Root, MaxBytes) != StrictJson::EError::Ok) return false;
	const auto* S = Root.Find("summary");
	Ride.Start = CivilStart(Label(Root, "started"));
	if (!S || S->Kind != K::Object || Missing(Ride.Start)) return false;
	Ride.Route = Label(Root, "route");
	Ride.Map = Label(Root, "map");
	Ride.Workout = Label(Root, "workout");
	Ride.Ftp = Scalar(Root, "ftp_w");
	Ride.Weight = Scalar(Root, "weight_kg");
	Ride.MaxBpm = Scalar(Root, "max_bpm");
	Ride.Seconds = Scalar(*S, "seconds");
	Ride.Metres = Scalar(*S, "metres");
	Ride.Climbed = Scalar(*S, "climbed_m");
	Ride.AverageWatts = Scalar(*S, "average_w");
	Ride.WeightedWatts = Scalar(*S, "normalized_w");
	Ride.MaxWatts = Scalar(*S, "max_w");
	Ride.Kilojoules = Scalar(*S, "kj");
	Ride.AverageRpm = Scalar(*S, "average_rpm");
	Ride.AverageBpm = Scalar(*S, "average_bpm");
	Ride.PeakBpm = Scalar(*S, "max_bpm");
	Ride.AverageSpeed = Scalar(*S, "average_ms");
	Ride.RelativePower = Scalar(*S, "intensity");
	Ride.Variability = Scalar(*S, "vi");
	Ride.Load = Scalar(*S, "tss");
	Ride.Efficiency = Scalar(*S, "ef");
	Ride.Drift = Scalar(*S, "decoupling_pct");
	const auto ReadArray = [](const J& V, const char* Key, std::span<double> Out)
	{
		const auto* A = V.Find(Key);
		if (!A || A->Kind != K::Array) return false;
		for (std::size_t I = 0; I < std::min(Out.size(), A->Array.size()); ++I)
			if (A->Array[I].Kind == K::Number) Out[I] = A->Array[I].Number;
		return true;
	};
	ReadArray(*S, "zone_seconds", Ride.Zones);
	if (!ReadArray(Root, "curve_w", Ride.Efforts))
	{
		std::array<double, 5> Legacy{Null,Null,Null,Null,Null};
		ReadArray(*S, "best_w", Legacy);
		constexpr int Slots[] = {1,4,6,8,10};
		for (std::size_t I = 0; I < Legacy.size(); ++I) Ride.Efforts[Slots[I]] = Legacy[I];
	}
	FTrainingView{Root}.EachObject("climbs", [&](const FTrainingView& C)
	{
		const auto* Pr = C.Value.Find("pr");
		Ride.Segments.push_back({Label(C.Value,"name"), Scalar(C.Value,"seconds"), Scalar(C.Value,"w"),
		                        Scalar(C.Value,"rank"), Scalar(C.Value,"of"), Pr && Pr->Kind == K::Bool && Pr->Number == 1});
	});
	Ride.Training = ReadRideTraining(FTrainingView{Root});
	return true;
}

inline void Word(std::string& Out, std::uint64_t Key)
{
	for (unsigned I = 0; I < 8; ++I) Out.push_back(static_cast<char>((Key >> (I * 8)) & 255));
}
inline bool Word(std::string_view& In, std::uint64_t& Word)
{
	if (In.size() < 8) return false;
	Word = 0;
	for (unsigned I = 0; I < 8; ++I) Word |= static_cast<std::uint64_t>(static_cast<unsigned char>(In[I])) << (I * 8);
	In.remove_prefix(8);
	return true;
}
inline bool Blob(std::string_view& In, std::string& Out, std::size_t Limit)
{
	std::uint64_t Size;
	if (!Word(In, Size) || Size > In.size() || Size > Limit) return false;
	Out.assign(In.substr(0, Size));
	In.remove_prefix(static_cast<std::size_t>(Size));
	return true;
}
inline void Blob(std::string& Out, std::string_view Value) { Word(Out, Value.size()); Out += Value; }
} // namespace Detail

class FRideIndex
{
	struct FEntry
	{
		Detail::FFingerprint Version;
		std::string Compact;
		std::size_t Samples = 0;
		std::optional<FRideSummary> Ride;
	};
	using FEntries = std::map<std::string, FEntry, std::less<>>;
	struct FCached
	{
		std::string Id;
		Detail::FFingerprint Version;
		unsigned Mask;
		Detail::FSaveText::FProjected Data;
		std::size_t Bytes;
		std::uint64_t Age;
	};
	Detail::fs::path Folder, Index;
	FEntries Entries;
	std::vector<FRideSummary> Rides;
	std::vector<FCached> Cache;
	std::size_t CacheBytes = 0;
	std::uint64_t Age = 0, Generation = 0;
	bool Loaded = false, Warn = false;
	std::optional<Detail::FFingerprint> DiskVersion;

	bool Load(FEntries& Out, const Detail::FStop& Stop) const
	{
		const auto Version = Detail::Fingerprint(Index);
		std::string Bytes;
		if (!Version || Version->Size > Detail::IndexBytes ||
		    !Detail::ReadBytes(Index, Version->Size, Bytes, Stop) || !Bytes.starts_with("VVCH1\n")) return false;
		auto In = std::string_view(Bytes).substr(6);
		std::uint64_t Check, Count;
		if (!Detail::Word(In, Check) || Detail::Hash(In) != Check ||
		    !Detail::Word(In, Count) || Count > MaxRides) return false;
		for (std::size_t I = 0; I < Count; ++I)
		{
			std::string Name;
			FEntry E;
			std::uint64_t Samples;
			if ((Stop && Stop()) || !Detail::Blob(In, Name, 256) || !Detail::RideName(Name) ||
			    !Detail::Word(In, E.Version.Size) || !Detail::Word(In, E.Version.Stamp) ||
			    !Detail::Word(In, E.Version.Signature) || !Detail::Word(In, Samples) || Samples > MaxRideSamples ||
			    !Detail::Blob(In, E.Compact, MaxBytes)) return false;
			E.Samples = static_cast<std::size_t>(Samples);
			if (!E.Compact.empty())
			{
				E.Ride.emplace();
				if (!Detail::DecodeSummary(E.Compact, *E.Ride)) return false;
				E.Ride->Id = Name;
				E.Ride->FileBytes = E.Version.Size;
				E.Ride->SampleRows = E.Samples;
			}
			if (!Out.emplace(std::move(Name), std::move(E)).second) return false;
		}
		return In.empty();
	}

	void Save() const
	{
		std::string Body;
		Detail::Word(Body, Entries.size());
		for (const auto& [Name,E] : Entries)
		{
			Detail::Blob(Body, Name);
			Detail::Word(Body, E.Version.Size);
			Detail::Word(Body, E.Version.Stamp);
			Detail::Word(Body, E.Version.Signature);
			Detail::Word(Body, E.Samples);
			Detail::Blob(Body, E.Compact);
			if (Body.size() > Detail::IndexBytes - 14) return;
		}
		const auto Temp = Detail::fs::path(Index).concat(".tmp");
		std::error_code Ec;
		Detail::fs::remove(Temp, Ec);
		std::ofstream File(Temp, std::ios::binary);
		std::string Header = "VVCH1\n";
		Detail::Word(Header, Detail::Hash(Body));
		File << Header << Body;
		File.close();
		if (File) Detail::fs::rename(Temp, Index, Ec);
		Detail::fs::remove(Temp, Ec);
	}

public:
	explicit FRideIndex(Detail::fs::path RideFolder, Detail::fs::path CacheFile)
	    : Folder(std::move(RideFolder)), Index(std::move(CacheFile)) {}
	std::uint64_t Revision() const { return Generation; }
	bool Skipped() const { return Warn; }
	std::span<const FRideSummary> Summaries() const { return Rides; }

	EError Refresh(const Detail::FStop& Stop = {})
	{
		namespace fs = std::filesystem;
		if (!Loaded)
		{
			FEntries Disk;
			if (Load(Disk, Stop))
			{
				Entries = std::move(Disk);
				DiskVersion = Detail::Fingerprint(Index);
			}
			if (Stop && Stop()) return EError::Cancelled;
		}
		std::error_code Ec;
		const bool Exists = fs::exists(Folder, Ec);
		if (Ec) return EError::Source;
		std::map<std::string, Detail::FFingerprint, std::less<>> Seen;
		bool Skipped = false;
		if (Exists) for (fs::directory_iterator It(Folder, Ec); !Ec && It != fs::directory_iterator(); It.increment(Ec))
		{
			if (Stop && Stop()) return EError::Cancelled;
			const auto Id = Detail::Utf8(It->path().filename());
			if (!Detail::RideName(Id)) continue;
			if (const auto V = Detail::Fingerprint(It->path())) Seen.emplace(Id, *V);
			else Skipped = true;
			if (Seen.size() > MaxRides) return EError::Limit;
		}
		if (Ec) return EError::Source;
		bool Changed = Seen.size() != Entries.size();
		FEntries Edited;
		std::size_t CompactBytes = 0;
		for (const auto& [Id, Version] : Seen)
		{
			if (Stop && Stop()) return EError::Cancelled;
			const auto Old = Entries.find(Id);
			if (Old != Entries.end() && Old->second.Version == Version)
			{
				CompactBytes += Old->second.Compact.size();
				if (CompactBytes > Detail::IndexBytes) return EError::Limit;
				continue;
			}
			Changed = true;
			auto& E = Edited[Id];
			E.Version = Version;
			std::string Raw;
			const auto File = Folder / Detail::Path(Id);
			E.Ride.emplace();
			if (Version.Size > Detail::RideBytes || !Detail::ReadBytes(File, Version.Size, Raw, Stop) ||
			    !Detail::FSaveText{{Raw}, Stop}.Scan(E.Samples, &E.Compact) ||
			    !Detail::DecodeSummary(E.Compact, *E.Ride) || Detail::Fingerprint(File) != Version)
			{
				if (Stop && Stop()) return EError::Cancelled;
				E.Compact.clear();
				E.Ride.reset();
				E.Samples = 0;
			}
			else
			{
				E.Ride->Id = Id;
				E.Ride->SampleRows = E.Samples;
				E.Ride->FileBytes = Version.Size;
				CompactBytes += E.Compact.size();
				if (CompactBytes > Detail::IndexBytes) return EError::Limit;
			}
		}
		if (Changed || !Loaded)
		{
			for (auto It = Entries.begin(); It != Entries.end();)
				if (!Seen.contains(It->first) || Edited.contains(It->first)) It = Entries.erase(It); else ++It;
			Entries.merge(Edited);
			Rides.clear();
			for (const auto& [Id,E] : Entries) if (E.Ride) Rides.push_back(*E.Ride);
			std::sort(Rides.begin(), Rides.end(), [](const auto& A, const auto& B)
			{
				return A.Start != B.Start ? A.Start < B.Start : A.Id < B.Id;
			});
			++Generation;

		}
		if (Changed || !DiskVersion || Detail::Fingerprint(Index) != DiskVersion)
		{
			Save();
			DiskVersion = Detail::Fingerprint(Index);
		}
		Loaded = true;
		Warn = Skipped || Rides.size() != Seen.size();
		return EError::Ok;
	}

	EError Samples(const FRideSummary& Ride, std::span<const ESample> Fields, const FSampleRow& Emit,
	               const Detail::FStop& Stop)
	{
		const auto Entry = Entries.find(Ride.Id);
		if (Entry == Entries.end()) return EError::Source;
		const auto& Version = Entry->second.Version;
		unsigned Mask = 0;
		for (auto Field : Fields) Mask |= 1u << static_cast<unsigned>(Field);
		auto Cached = std::find_if(Cache.begin(), Cache.end(), [&](const FCached& C)
		{
			return C.Id == Ride.Id && C.Version == Version && (C.Mask & Mask) == Mask;
		});
		if (Cached == Cache.end() && Mask)
		{
			const auto File = Folder / Detail::Path(Ride.Id);
			std::string Raw;
			FCached New{Ride.Id, Version, Mask, {}, 0, ++Age};
			std::size_t Count = 0;
			if (Version.Size > Detail::RideBytes || Detail::Fingerprint(File) != Version ||
			    !Detail::ReadBytes(File, Version.Size, Raw, Stop) ||
			    !Detail::FSaveText{{Raw}, Stop}.Scan(Count, nullptr, Mask, &New.Data) ||
			    Count != Ride.SampleRows || Detail::Fingerprint(File) != Version)
				return Stop && Stop() ? EError::Cancelled : EError::Source;
			for (const auto& C : New.Data) New.Bytes += C.capacity() * sizeof(double);
			New.Bytes += sizeof(FCached) + New.Id.capacity() + 64;
			while (!Cache.empty() && CacheBytes + New.Bytes > 64 * MiB)
			{
				const auto Least = std::min_element(Cache.begin(), Cache.end(), [](const auto& A, const auto& B) { return A.Age < B.Age; });
				CacheBytes -= Least->Bytes;
				Cache.erase(Least);
			}
			CacheBytes += New.Bytes;
			Cache.push_back(std::move(New));
			Cached = Cache.end() - 1;
		}
		if (Cached != Cache.end()) Cached->Age = ++Age;
		std::array<double, 8> Row;
		for (std::size_t I = 0; I < Ride.SampleRows; ++I)
		{
			if ((I & 255) == 0 && Stop && Stop()) return EError::Cancelled;
			for (std::size_t F = 0; F < Fields.size(); ++F)
			{
				const auto& Col = Cached->Data[static_cast<unsigned>(Fields[F])];
				Row[F] = I < Col.size() ? Col[I] : Null;
			}
			if (!Emit({Row.data(), Fields.size()})) return EError::Cancelled;
		}
		return EError::Ok;
	}
};
} // namespace Veloverse::Charts
