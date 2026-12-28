// Local Advanced Stats files. Caller supplies the rider's Charts directory, never a Rides path.
#pragma once

#include "Builder.h"

#include <atomic>
#include <cerrno>
#include <cstdio>
#include <filesystem>
#include <fstream>
#include <span>
#include <fcntl.h>
#ifdef _WIN32
#include <io.h>
#include <share.h>
#include <sys/stat.h>
#else
#include <unistd.h>
#if defined(__linux__)
#include <sys/syscall.h>
#endif
#endif

namespace Veloverse::Charts::Store
{
namespace fs = std::filesystem;
inline constexpr std::string_view ChartSuffix = ".chart.json";
inline constexpr std::size_t MaxLayoutIds = 4096;
inline constexpr std::size_t MaxLayoutBytes = 512 * 1024;

inline std::string Lower(std::string_view Text)
{
	std::string Out(Text);
	for (auto& C : Out) if (C >= 'A' && C <= 'Z') C += 'a' - 'A';
	return Out;
}
inline bool ReservedStem(std::string_view Stem)
{
	const auto Name = Lower(Stem);
	return Detail::OneOf(Name, {"con", "prn", "aux", "nul"}) ||
	       (Name.size() == 4 && (Name.starts_with("com") || Name.starts_with("lpt")) &&
	        Name.back() >= '1' && Name.back() <= '9');
}
inline bool ChartName(std::string_view Name)
{
	if (!Name.ends_with(ChartSuffix)) return false;
	const auto Stem = Name.substr(0, Name.size() - ChartSuffix.size());
	return Detail::IsId(Stem) && !ReservedStem(Stem);
}
// Chart basenames and their collision keys are ASCII. Never ask filesystem to
// transcode an unrelated directory entry (invalid UTF-16 can throw on Windows).
template <typename Char>
std::optional<std::string> AsciiBasename(std::basic_string_view<Char> Native)
{
	std::string Name;
	for (const Char C : Native)
	{
		if (static_cast<unsigned>(C) >= 128) return {};
		Name += static_cast<char>(C);
	}
	return Name;
}
inline std::string MakeStem(std::string_view Title)
{
	std::string Stem;
	bool Gap = false;
	for (auto C : Title)
	{
		if (C >= 'A' && C <= 'Z') C += 'a' - 'A';
		if ((C >= 'a' && C <= 'z') || StrictJson::IsDigit(C))
		{
			if (Stem.empty() && StrictJson::IsDigit(C)) Stem = "graph_";
			if (Gap && !Stem.empty()) Stem += '_';
			Stem += C;
			Gap = false;
			if (Stem.size() >= 32) break;
		}
		else Gap = true;
	}
	Stem.resize(std::min<std::size_t>(Stem.size(), 32));
	if (Stem.ends_with('_')) Stem.pop_back();
	if (Stem.empty()) return "graph";
	if (ReservedStem(Stem)) Stem += "_graph";
	return Stem;
}
inline std::string Numbered(std::string_view Stem, unsigned Number, std::string_view Suffix)
{
	const auto Tail = Number == 1 ? std::string{} : "_" + std::to_string(Number);
	auto Base = Stem.substr(0, 32 - Tail.size());
	while (Base.ends_with('_')) Base.remove_suffix(1);
	return std::string(Base) + Tail + std::string(Suffix);
}

// IDs are internal, not paths. The discovery layer keeps the actual spelling of local basenames.
inline std::string LocalId(std::string_view Filename)
{
	return ChartName(Filename) ? "local:" + Lower(Filename) : std::string{};
}
inline std::string ShippedId(std::string_view Resource)
{
	if (Resource.empty() || Resource.size() > 32 || Resource.front() < 'a' || Resource.front() > 'z' ||
	    !std::all_of(Resource.begin(), Resource.end(), [](char C) {
		    return (C >= 'a' && C <= 'z') || StrictJson::IsDigit(C) || C == '-' || C == '_';
	    })) return {};
	return "shipped:" + std::string(Resource);
}

enum class ELayout { Ready, Missing, Damaged, Recovered, Newer, Unreadable };
class FLayout
{
	std::vector<std::string> Ordered;
	std::set<std::string, std::less<>> Hidden;

	static bool ValidId(std::string_view Id)
	{
		if (Id.starts_with("local:"))
		{
			const auto Key = LocalId(Id.substr(6));
			return !Key.empty() && Key == Id;
		}
		if (Id.starts_with("shipped:"))
		{
			const auto Key = ShippedId(Id.substr(8));
			return !Key.empty() && Key == Id;
		}
		return false;
	}

public:
	const auto& Order() const { return Ordered; }
	const auto& HiddenIds() const { return Hidden; }

	// Default shipped IDs arrive in their on-screen order. Local arrivals are independent of
	// directory iteration order. Unavailable IDs stay in preferences, not in Visible/HiddenPresent.
	void Reconcile(std::span<const std::string> Shipped, std::span<const std::string> Local)
	{
		std::set<std::string, std::less<>> Seen(Ordered.begin(), Ordered.end());
		const auto Add = [&](const auto& Ids, std::string_view Origin)
		{
			for (const auto& Id : Ids)
				if (Ordered.size() < MaxLayoutIds && Id.starts_with(Origin) && ValidId(Id) && Seen.insert(Id).second)
					Ordered.push_back(Id);
		};
		Add(Shipped, "shipped:");
		const std::set<std::string, std::less<>> Sorted(Local.begin(), Local.end());
		Add(Sorted, "local:");
	}

	std::vector<std::string> Present(std::span<const std::string> Available, bool WantHidden = false) const
	{
		const std::set<std::string, std::less<>> Exists(Available.begin(), Available.end());
		std::vector<std::string> Result;
		for (const auto& Id : Ordered)
			if (Exists.contains(Id) && Hidden.contains(Id) == WantHidden) Result.push_back(Id);
		return Result;
	}

	bool Swap(std::string_view Id, int Direction, std::span<const std::string> Available)
	{
		if (Direction != -1 && Direction != 1) return false;
		const auto Visible = Present(Available);
		const auto Item = std::find(Visible.begin(), Visible.end(), Id);
		if (Item == Visible.end()) return false;
		const auto Index = Item - Visible.begin() + Direction;
		if (Index < 0 || Index >= static_cast<std::ptrdiff_t>(Visible.size())) return false;
		std::iter_swap(std::find(Ordered.begin(), Ordered.end(), Id),
		               std::find(Ordered.begin(), Ordered.end(), Visible[static_cast<std::size_t>(Index)]));
		return true;
	}

	bool Hide(std::string_view Id)
	{
		const auto It = std::find(Ordered.begin(), Ordered.end(), Id);
		return It != Ordered.end() && Hidden.insert(*It).second;
	}
	bool UndoHide(std::string_view Id)
	{
		const auto At = Hidden.find(Id);
		if (At == Hidden.end()) return false;
		Hidden.erase(At);
		return true;
	}

	bool Restore(std::string_view Id)
	{
		const auto It = Hidden.find(Id);
		if (It == Hidden.end()) return false;
		const auto Slot = std::find(Ordered.begin(), Ordered.end(), *It);
		std::rotate(Slot, Slot + 1, Ordered.end());
		Hidden.erase(It);
		return true;
	}

	// Call only after a confirmed file move succeeded. A later manual recovery is a new arrival.
	bool ForgetLocal(std::string_view Id)
	{
		const auto It = std::find(Ordered.begin(), Ordered.end(), Id);
		if (!Id.starts_with("local:") || It == Ordered.end()) return false;
		if (const auto H = Hidden.find(Id); H != Hidden.end()) Hidden.erase(H);
		Ordered.erase(It);
		return true;
	}

	std::string Write() const
	{
		const auto Array = [](const auto& Ids)
		{
			std::string Bytes = "[";
			for (const auto& Id : Ids)
			{
				if (Bytes.size() > 1) Bytes += ',';
				Bytes += Builder::DetailBuilder::Quote(Id);
			}
			return Bytes + ']';
		};
		return "{\"version\":1,\"order\":" + Array(Ordered) + ",\"hidden\":" + Array(Hidden) + "}\n";
	}

	static ELayout Read(std::string_view Bytes, FLayout& Out)
	{
		using K = StrictJson::EKind;
		StrictJson::FValue Root;
		if (StrictJson::Parse(Bytes, Root, MaxLayoutBytes) != StrictJson::EError::Ok) return ELayout::Damaged;
		const auto* Version = Root.Find("version");
		if (!Version || !Version->Integer) return ELayout::Damaged;
		if (Version->Number > 1) return ELayout::Newer;
		const auto* Order = Root.Find("order");
		const auto* HiddenList = Root.Find("hidden");
		if (Version->Number != 1 || Root.Object.size() != 3 || !Order || !HiddenList ||
		    !Detail::Tuple(*Order, 0, MaxLayoutIds) || !Detail::Tuple(*HiddenList, 0, Order->Array.size()))
			return ELayout::Damaged;
		FLayout Draft;
		std::set<std::string, std::less<>> Seen;
		for (const auto& V : Order->Array)
		{
			if (V.Kind != K::String || !ValidId(V.String) || !Seen.insert(V.String).second) return ELayout::Damaged;
			Draft.Ordered.push_back(V.String);
		}
		for (const auto& V : HiddenList->Array)
			if (V.Kind != K::String || !Seen.contains(V.String) || !Draft.Hidden.insert(V.String).second)
				return ELayout::Damaged;
		Out = std::move(Draft);
		return ELayout::Ready;
	}
};

enum class EFile { Ok, Missing, Exists, TooLarge, Io, Invalid, Conflict, Blocked };
struct FRead
{
	EFile Result;
	std::string Bytes;
};
struct FChange
{
	EFile Result;
	std::string Name; // Published or archived basename, on success.
};

// All calls return with handles closed (in particular before a Windows rename). WriteNew must
// exclusively create, write, flush and close, removing only its own partial file on failure.
// MoveNew must not replace; Replace must never unlink the old file before the rename.
class IFiles
{
public:
	virtual ~IFiles() = default;
	virtual EFile Directory(const fs::path& Path, bool Create) = 0;
	virtual EFile List(const fs::path& Path, std::vector<std::string>& Names) = 0;
	virtual FRead Read(const fs::path& Path, std::size_t Limit) = 0;
	virtual EFile WriteNew(const fs::path& Path, std::string_view Bytes) = 0;
	virtual EFile MoveNew(const fs::path& From, const fs::path& To) = 0;
	virtual EFile Replace(const fs::path& From, const fs::path& To) = 0;
	virtual void Remove(const fs::path& Path) = 0; // Best effort for a closed temp file only.
};

class FNativeFiles final : public IFiles
{
	static EFile Status(const fs::file_status& S, const std::error_code& Ec)
	{
		return Ec == std::errc::no_such_file_or_directory || S.type() == fs::file_type::not_found ? EFile::Missing :
		       Ec ? EFile::Io : EFile::Ok;
	}

public:
	EFile Directory(const fs::path& Path, bool Create) override
	{
		std::error_code Ec;
		auto S = fs::symlink_status(Path, Ec);
		if (Status(S, Ec) == EFile::Missing && Create)
		{
			Ec.clear();
			fs::create_directory(Path, Ec);
			if (Ec) return EFile::Io;
			S = fs::symlink_status(Path, Ec);
		}
		const auto Found = Status(S, Ec);
		return Found == EFile::Ok && !fs::is_directory(S) ? EFile::Io : Found;
	}
	EFile List(const fs::path& Path, std::vector<std::string>& Names) override
	{
		std::error_code Ec;
		for (fs::directory_iterator It(Path, Ec); !Ec && It != fs::directory_iterator(); It.increment(Ec))
		{
			const auto Part = It->path().filename();
			if (auto Name = AsciiBasename(std::basic_string_view<fs::path::value_type>(Part.native())))
				Names.push_back(std::move(*Name));
		}
		return Ec ? EFile::Io : EFile::Ok;
	}
	FRead Read(const fs::path& Path, std::size_t Limit) override
	{
		std::error_code Ec;
		const auto S = fs::symlink_status(Path, Ec);
		const auto Found = Status(S, Ec);
		if (Found != EFile::Ok) return {Found, {}};
		if (!fs::is_regular_file(S)) return {EFile::Io, {}};
		std::ifstream In(Path, std::ios::binary);
		if (!In) return {EFile::Io, {}};
		std::string Bytes(Limit + 1, '\0');
		In.read(Bytes.data(), static_cast<std::streamsize>(Bytes.size()));
		if (In.bad() || (In.fail() && !In.eof())) return {EFile::Io, {}};
		Bytes.resize(static_cast<std::size_t>(In.gcount()));
		if (Bytes.size() > Limit) return {EFile::TooLarge, {}};
		return {EFile::Ok, std::move(Bytes)};
	}
	EFile WriteNew(const fs::path& Path, std::string_view Bytes) override
	{
#ifdef _WIN32
		int Fd = -1;
		const auto OpenError = ::_wsopen_s(&Fd, Path.c_str(), _O_CREAT | _O_EXCL | _O_WRONLY | _O_BINARY | _O_NOINHERIT,
		                                 _SH_DENYRW, _S_IREAD | _S_IWRITE);
		if (OpenError != 0) return OpenError == EEXIST ? EFile::Exists : EFile::Io;
#else
		const int Fd = ::open(Path.c_str(), O_CREAT | O_EXCL | O_WRONLY | O_CLOEXEC, 0600);
#endif
		if (Fd < 0) return errno == EEXIST ? EFile::Exists : EFile::Io;
		bool Written = true;
		while (!Bytes.empty())
		{
			const auto Count = static_cast<unsigned>(std::min<std::size_t>(Bytes.size(), 65536));
#ifdef _WIN32
			const auto N = ::_write(Fd, Bytes.data(), Count);
#else
			const auto N = ::write(Fd, Bytes.data(), Count);
#endif
			if (N < 0 && errno == EINTR) continue;
			if (N <= 0) { Written = false; break; }
			Bytes.remove_prefix(static_cast<std::size_t>(N));
		}
#ifdef _WIN32
		const bool Flushed = Written && ::_commit(Fd) == 0;
		const bool Closed = ::_close(Fd) == 0;
#else
		const bool Flushed = Written && ::fsync(Fd) == 0;
		const bool Closed = ::close(Fd) == 0;
#endif
		if (Flushed && Closed) return EFile::Ok;
		Remove(Path);
		return EFile::Io;
	}
	EFile MoveNew(const fs::path& From, const fs::path& To) override
	{
#ifdef _WIN32
		// The wide CRT rename does not replace a destination; filesystem::rename does.
		if (::_wrename(From.c_str(), To.c_str()) == 0) return EFile::Ok;
		if (errno == EEXIST) return EFile::Exists;
		std::error_code Ec;
		const auto S = fs::symlink_status(To, Ec);
		return Status(S, Ec) == EFile::Ok ? EFile::Exists : EFile::Io;
#else
#if defined(__linux__) && defined(SYS_renameat2)
		constexpr unsigned NoReplace = 1; // Linux RENAME_NOREPLACE
		if (::syscall(SYS_renameat2, AT_FDCWD, From.c_str(), AT_FDCWD, To.c_str(), NoReplace) == 0) return EFile::Ok;
		if (errno == EEXIST) return EFile::Exists;
		if (errno != ENOSYS && errno != EINVAL && errno != EOPNOTSUPP) return EFile::Io;
#endif
		// Portable no-clobber fallback on a filesystem that supports hard links. A crash
		// before unlink can leave both names, but cannot lose the original.
		std::error_code Ec;
		fs::create_hard_link(From, To, Ec);
		if (Ec) return Ec == std::errc::file_exists ? EFile::Exists : EFile::Io;
		if (fs::remove(From, Ec) && !Ec) return EFile::Ok;
		Remove(To);
		return EFile::Io;
#endif
	}
	EFile Replace(const fs::path& From, const fs::path& To) override
	{
		std::error_code Ec;
		fs::rename(From, To, Ec);
		return Ec ? EFile::Io : EFile::Ok;
	}
	void Remove(const fs::path& Path) override
	{
		std::error_code Ec;
		fs::remove(Path, Ec);
	}
};

struct FLayoutLoad
{
	FLayout Layout;
	ELayout State = ELayout::Missing;
	std::optional<std::string> Original; // Compare-and-save expectation; null means missing.
	std::string Backup;
};

class FStore
{
	IFiles& Files;
	fs::path Charts;
	inline static std::atomic<unsigned> Sequence{0};

	static bool Same(const FRead& File, std::string_view Expected)
	{
		return File.Result == EFile::Ok && File.Bytes == Expected;
	}

	// Only called with fixed ASCII names or validated local basenames. A successful temp
	// write releases its handle before any conflict read or rename.
	EFile Save(const fs::path& Target, std::string_view Bytes, std::optional<std::string_view> Expected,
	           std::size_t Limit)
	{
		fs::path Temp;
		EFile Opened = EFile::Exists;
		for (unsigned Attempt = 0; Attempt < 128 && Opened == EFile::Exists; ++Attempt)
		{
			Temp = Charts / (".chart-write-" + std::to_string(Sequence.fetch_add(1, std::memory_order_relaxed)) + ".tmp");
			Opened = Files.WriteNew(Temp, Bytes);
		}
		if (Opened != EFile::Ok) return Opened == EFile::Exists ? EFile::Io : Opened;
		EFile Result;
		if (Expected)
		{
			// Best effort against external editors: compare immediately before replacement.
			// A non-participating writer racing the actual rename cannot be locked out.
			const auto Current = Files.Read(Target, Limit);
			Result = Same(Current, *Expected) ? Files.Replace(Temp, Target) :
			         Current.Result == EFile::Io ? EFile::Io : EFile::Conflict;
		}
		else Result = Files.MoveNew(Temp, Target);
		if (Result != EFile::Ok) Files.Remove(Temp);
		return Result;
	}

	static std::set<std::string> NamesFolded(std::span<const std::string> Names)
	{
		std::set<std::string> Used;
		for (const auto& Name : Names) Used.insert(Lower(Name));
		return Used;
	}

	FChange Archive(const fs::path& From, const fs::path& Folder, std::string_view Stem, std::string_view Suffix,
	                std::size_t Limit, const FRead& Expected)
	{
		std::vector<std::string> Entries;
		if (Files.List(Folder, Entries) != EFile::Ok) return {EFile::Io, {}};
		const auto Used = NamesFolded(Entries);
		for (unsigned Index = 1; Index <= 100000; ++Index)
		{
			auto Name = Numbered(Stem, Index, Suffix);
			if (Used.contains(Name)) continue;
			const auto Current = Files.Read(From, Limit);
			if (Current.Result != Expected.Result || Current.Bytes != Expected.Bytes)
				return {Current.Result == EFile::Io ? EFile::Io : EFile::Conflict, {}};
			const auto Result = Files.MoveNew(From, Folder / Name);
			if (Result != EFile::Exists) return {Result, Result == EFile::Ok ? std::move(Name) : std::string{}};
		}
		return {EFile::Io, {}};
	}

public:
	FStore(IFiles& Ops, fs::path Folder) : Files(Ops), Charts(std::move(Folder)) {}

	EFile Discover(std::vector<std::string>& Out)
	{
		const auto Dir = Files.Directory(Charts, false);
		if (Dir != EFile::Ok) return Dir;
		std::vector<std::string> Names;
		if (const auto Listed = Files.List(Charts, Names); Listed != EFile::Ok) return Listed;
		std::sort(Names.begin(), Names.end());
		std::set<std::string> Seen;
		for (auto& Name : Names)
			if (ChartName(Name) && Seen.insert(Lower(Name)).second) Out.push_back(std::move(Name));
		return EFile::Ok;
	}

	FRead ReadChart(std::string_view Name)
	{
		if (!ChartName(Name)) return {EFile::Invalid, {}};
		const auto Dir = Files.Directory(Charts, false);
		return Dir == EFile::Ok ? Files.Read(Charts / Name, MaxBytes) : FRead{Dir, {}};
	}
	FChange CreateChart(std::string_view Bytes)
	{
		FChart Check;
		if (Parse(Bytes, Check) != EError::Ok) return {EFile::Invalid, {}};
		if (Files.Directory(Charts, true) != EFile::Ok) return {EFile::Io, {}};
		std::vector<std::string> Entries;
		if (Files.List(Charts, Entries) != EFile::Ok) return {EFile::Io, {}};
		const auto Used = NamesFolded(Entries);
		const auto Stem = MakeStem(Check.Title);
		for (unsigned Index = 1; Index <= 100000; ++Index)
		{
			auto Name = Numbered(Stem, Index, ChartSuffix);
			if (Used.contains(Name)) continue;
			const auto Result = Save(Charts / Name, Bytes, {}, MaxBytes);
			if (Result != EFile::Exists) return {Result, Result == EFile::Ok ? std::move(Name) : std::string{}};
		}
		return {EFile::Io, {}};
	}
	EFile ReplaceChart(std::string_view Name, std::string_view Expected, std::string_view Bytes)
	{
		FChart Check;
		if (!ChartName(Name) || Parse(Bytes, Check) != EError::Ok) return EFile::Invalid;
		const auto Dir = Files.Directory(Charts, false);
		if (Dir != EFile::Ok) return Dir == EFile::Missing ? EFile::Conflict : EFile::Io;
		if (Bytes == Expected)
		{
			const auto Current = ReadChart(Name);
			return Same(Current, Expected) ? EFile::Ok : Current.Result == EFile::Io ? EFile::Io : EFile::Conflict;
		}
		return Save(Charts / Name, Bytes, Expected, MaxBytes);
	}
	FChange DeleteChart(std::string_view Name, std::string_view Expected)
	{
		const auto Before = ReadChart(Name);
		if (!Same(Before, Expected))
			return {Before.Result == EFile::Invalid || Before.Result == EFile::Io ? Before.Result : EFile::Conflict, {}};
		const auto Deleted = Charts / "Deleted";
		if (Files.Directory(Deleted, true) != EFile::Ok) return {EFile::Io, {}};
		return Archive(Charts / Name, Deleted, Lower(Name.substr(0, Name.size() - ChartSuffix.size())),
		               ChartSuffix, MaxBytes, Before);
	}

	FLayoutLoad LoadLayout(std::span<const std::string> Shipped, std::span<const std::string> Local)
	{
		FLayoutLoad Out;
		const auto Dir = Files.Directory(Charts, false);
		if (Dir == EFile::Ok)
		{
			const auto Path = Charts / "layout.json";
			auto Current = Files.Read(Path, MaxLayoutBytes);
			switch (Current.Result)
			{
			case EFile::Ok:
				Out.State = FLayout::Read(Current.Bytes, Out.Layout);
				if (Out.State == ELayout::Ready) Out.Original = Current.Bytes;
				break;
			case EFile::Missing: break;
			case EFile::TooLarge: Out.State = ELayout::Damaged; break;
			default: Out.State = ELayout::Unreadable; break;
			}
			if (Out.State == ELayout::Damaged)
			{
				auto Backup = Archive(Path, Charts, "layout_damaged", ".json", MaxLayoutBytes, Current);
				if (Backup.Result == EFile::Ok)
				{
					Out.State = ELayout::Recovered;
					Out.Backup = std::move(Backup.Name);
				}
			}
		}
		else if (Dir != EFile::Missing) Out.State = ELayout::Unreadable;
		Out.Layout.Reconcile(Shipped, Local);
		return Out;
	}

	EFile SaveLayout(FLayoutLoad& Draft)
	{
		if (Draft.State == ELayout::Newer || Draft.State == ELayout::Damaged || Draft.State == ELayout::Unreadable)
			return EFile::Blocked;
		if (Files.Directory(Charts, true) != EFile::Ok) return EFile::Io;
		const std::string Bytes = Draft.Layout.Write();
		const auto Result = Save(Charts / "layout.json", Bytes, Draft.Original, MaxLayoutBytes);
		if (Result == EFile::Ok)
		{
			Draft.State = ELayout::Ready;
			Draft.Original = Bytes;
		}
		return Result == EFile::Exists ? EFile::Conflict : Result;
	}
};
} // namespace Veloverse::Charts::Store
