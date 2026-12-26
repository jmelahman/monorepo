// Local-folder stand-in for Steam Workshop (step 3 of .ai/steam-workshop.md). Plain C++ with no
// engine types and no exceptions, tested by tests/shared_route_store_test.cpp.
//
// Layout inside Root:
//   items/<id>/route.json   the workshop item's content folder (kept clean for SharedRoute::Load)
//   titles/<id>.txt         optional UTF-8 item title (simulates Steam's moderated title)
//   previews/<id>.png       optional preview picture written on publish (outside items/<id>/)
//   removed.txt             newline-separated ids hidden by Unsubscribe
//   opened.log              record of OpenItemPage and Browse calls for test verification
#pragma once

#include "SharedRoute.h"

#include <algorithm>
#include <cstdint>
#include <filesystem>
#include <fstream>
#include <set>
#include <sstream>
#include <string>
#include <string_view>
#include <system_error>
#include <vector>

#if !defined(_WIN32)
#include <fcntl.h>
#include <sys/stat.h>
#include <unistd.h>
#endif

namespace Veloverse::SharedRouteStore
{
inline constexpr std::size_t MaxTitleBytes = 1024;
inline constexpr std::size_t MaxRemovedBytes = 64 * 1024;
inline constexpr std::size_t MaxPreviewBytes = 8 * 1024 * 1024;

struct FItem
{
	std::string Id;
	std::string Title;
	std::filesystem::path Folder;
};

inline bool IsSafeItemId(std::string_view Id)
{
	return !Id.empty() && Id.size() <= SharedRoute::MaxIdLength &&
	       std::all_of(Id.begin(), Id.end(), [](char C)
	                   { return (C >= 'a' && C <= 'z') || (C >= 'A' && C <= 'Z') || (C >= '0' && C <= '9') || C == '_' || C == '-'; });
}

namespace Detail
{
inline bool ParsePositiveInt(std::string_view Id, std::uint64_t& Out)
{
	if (Id.empty() || Id.size() > 15)
	{
		return false;
	}
	std::uint64_t V = 0;
	for (char C : Id)
	{
		if (C < '0' || C > '9')
		{
			return false;
		}
		V = V * 10 + static_cast<std::uint64_t>(C - '0');
	}
	if (V == 0)
	{
		return false;
	}
	Out = V;
	return true;
}

inline bool ReadRegularCapped(const std::filesystem::path& Path, std::size_t MaxBytes, std::string& Out)
{
	namespace fs = std::filesystem;
	std::error_code Error;
	const fs::file_status St = fs::symlink_status(Path, Error);
	if (Error || !fs::is_regular_file(St))
	{
		return false;
	}
	std::string Data(MaxBytes + 1, '\0');
	std::size_t Got = 0;
#if defined(_WIN32)
	const auto Size = fs::file_size(Path, Error);
	if (Error || Size > MaxBytes)
	{
		return false;
	}
	std::ifstream Stream(Path, std::ios::binary);
	if (!Stream)
	{
		return false;
	}
	Stream.read(Data.data(), static_cast<std::streamsize>(Data.size()));
	Got = static_cast<std::size_t>(Stream.gcount());
#else
	const int Fd = ::open(Path.c_str(), O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC);
	if (Fd < 0)
	{
		return false;
	}
	struct stat Info = {};
	bool Ok = ::fstat(Fd, &Info) == 0 && S_ISREG(Info.st_mode) && Info.st_size <= static_cast<off_t>(MaxBytes);
	while (Ok && Got < Data.size())
	{
		const auto Read = ::read(Fd, Data.data() + Got, Data.size() - Got);
		if (Read == 0)
		{
			break;
		}
		if (Read < 0)
		{
			Ok = false;
			break;
		}
		Got += static_cast<std::size_t>(Read);
	}
	::close(Fd);
	if (!Ok)
	{
		return false;
	}
#endif
	if (Got > MaxBytes)
	{
		return false;
	}
	Data.resize(Got);
	Out = std::move(Data);
	return true;
}

inline bool WriteFileNoFollow(const std::filesystem::path& Path, const void* Data, std::size_t Size)
{
	std::error_code Error;
	if (std::filesystem::exists(std::filesystem::symlink_status(Path, Error)))
	{
		std::filesystem::remove(Path, Error);
		if (Error)
		{
			return false;
		}
	}
	std::ofstream Stream(Path, std::ios::binary | std::ios::trunc);
	if (!Stream)
	{
		return false;
	}
	if (Size > 0)
	{
		Stream.write(static_cast<const char*>(Data), static_cast<std::streamsize>(Size));
	}
	Stream.close();
	return !Stream.fail();
}

inline std::set<std::string> ReadRemoved(const std::filesystem::path& Root)
{
	std::set<std::string> Out;
	std::string Text;
	if (!ReadRegularCapped(Root / "removed.txt", MaxRemovedBytes, Text))
	{
		return Out;
	}
	std::istringstream Lines(Text);
	for (std::string Line; std::getline(Lines, Line);)
	{
		while (!Line.empty() && (Line.back() == '\r' || Line.back() == ' ' || Line.back() == '\t'))
		{
			Line.pop_back();
		}
		if (IsSafeItemId(Line))
		{
			Out.insert(Line);
		}
	}
	return Out;
}

inline bool WriteRemoved(const std::filesystem::path& Root, const std::set<std::string>& Removed)
{
	std::string Text;
	for (const std::string& Id : Removed)
	{
		Text += Id + "\n";
	}
	return WriteFileNoFollow(Root / "removed.txt", Text.data(), Text.size());
}
} // namespace Detail

class FLocalStore
{
public:
	explicit FLocalStore(std::filesystem::path InRoot) : Root(std::move(InRoot)) {}

	const std::filesystem::path& RootPath() const { return Root; }

	std::vector<FItem> List() const
	{
		namespace fs = std::filesystem;
		std::vector<FItem> Out;
		std::error_code Error;
		const fs::path ItemsDir = Root / "items";
		if (!fs::is_directory(fs::symlink_status(ItemsDir, Error)) || Error)
		{
			return Out;
		}
		const std::set<std::string> Removed = Detail::ReadRemoved(Root);
		const fs::path TitlesDir = Root / "titles";
		for (fs::directory_iterator It(ItemsDir, Error); !Error && It != fs::directory_iterator(); It.increment(Error))
		{
			const std::string Id = It->path().filename().string();
			if (!IsSafeItemId(Id) || Removed.count(Id))
			{
				continue;
			}
			std::string Title;
			Detail::ReadRegularCapped(TitlesDir / (Id + ".txt"), MaxTitleBytes, Title);
			// Trim trailing CR/LF that editors or shell echo leave in title files.
			while (!Title.empty() && (Title.back() == '\n' || Title.back() == '\r'))
			{
				Title.pop_back();
			}
			Out.push_back({Id, std::move(Title), It->path()});
		}
		std::sort(Out.begin(), Out.end(), [](const FItem& A, const FItem& B) { return A.Id < B.Id; });
		return Out;
	}

	bool Publish(const std::string& ExistingId, const std::string& Title, const SharedRoute::FFile& File,
	             const std::vector<std::uint8_t>& PreviewPng, std::string& OutId, std::string& OutError) const
	{
		namespace fs = std::filesystem;
		OutId.clear();
		OutError.clear();
		if (SharedRoute::Write(File).empty())
		{
			OutError = "This route can't be shared right now";
			return false;
		}
		const std::string CleanTitle = SharedRoute::CleanName(Title);
		if (CleanTitle.empty())
		{
			OutError = "Enter a name for this route";
			return false;
		}
		if (PreviewPng.size() > MaxPreviewBytes)
		{
			OutError = "The map picture is too large";
			return false;
		}
		std::error_code Error;
		const fs::path ItemsDir = Root / "items";
		const fs::path TitlesDir = Root / "titles";
		const fs::path PreviewsDir = Root / "previews";
		fs::create_directories(ItemsDir, Error);
		if (Error)
		{
			OutError = "Could not create the share folder";
			return false;
		}
		std::string Id = ExistingId;
		if (!Id.empty())
		{
			if (!IsSafeItemId(Id))
			{
				OutError = "Could not update this shared route";
				return false;
			}
		}
		else
		{
			std::uint64_t MaxId = 0;
			for (fs::directory_iterator It(ItemsDir, Error); !Error && It != fs::directory_iterator();
			     It.increment(Error))
			{
				std::uint64_t V = 0;
				if (Detail::ParsePositiveInt(It->path().filename().string(), V))
				{
					MaxId = std::max(MaxId, V);
				}
			}
			for (const std::string& Rem : Detail::ReadRemoved(Root))
			{
				std::uint64_t V = 0;
				if (Detail::ParsePositiveInt(Rem, V))
				{
					MaxId = std::max(MaxId, V);
				}
			}
			Id = std::to_string(MaxId + 1);
		}
		const fs::path ItemFolder = ItemsDir / Id;
		Error.clear();
		if (!fs::exists(fs::symlink_status(ItemFolder, Error)))
		{
			fs::create_directory(ItemFolder, Error);
			if (Error)
			{
				OutError = "Could not create the route item folder";
				return false;
			}
		}
		if (!SharedRoute::WriteFolder(ItemFolder, File))
		{
			OutError = "Could not write the route file";
			return false;
		}
		Error.clear();
		fs::create_directories(TitlesDir, Error);
		if (Error || !Detail::WriteFileNoFollow(TitlesDir / (Id + ".txt"), CleanTitle.data(), CleanTitle.size()))
		{
			OutError = "Could not save the route title";
			return false;
		}
		if (!PreviewPng.empty())
		{
			Error.clear();
			fs::create_directories(PreviewsDir, Error);
			if (Error || !Detail::WriteFileNoFollow(PreviewsDir / (Id + ".png"), PreviewPng.data(), PreviewPng.size()))
			{
				OutError = "Could not save the map picture";
				return false;
			}
		}
		std::set<std::string> Removed = Detail::ReadRemoved(Root);
		if (Removed.erase(Id) > 0)
		{
			Detail::WriteRemoved(Root, Removed);
		}
		OutId = Id;
		return true;
	}

	bool Unsubscribe(const std::string& Id) const
	{
		if (!IsSafeItemId(Id))
		{
			return false;
		}
		std::error_code Error;
		std::filesystem::create_directories(Root, Error);
		if (Error)
		{
			return false;
		}
		std::set<std::string> Removed = Detail::ReadRemoved(Root);
		Removed.insert(Id);
		return Detail::WriteRemoved(Root, Removed);
	}

	void LogAction(std::string_view Action) const
	{
		std::error_code Error;
		std::filesystem::create_directories(Root, Error);
		if (Error)
		{
			return;
		}
		std::ofstream Stream(Root / "opened.log", std::ios::binary | std::ios::app);
		if (Stream)
		{
			Stream << Action << "\n";
		}
	}

	void OpenItemPage(const std::string& Id) const
	{
		if (IsSafeItemId(Id))
		{
			LogAction("item " + Id);
		}
	}

	void Browse() const { LogAction("browse"); }

private:
	std::filesystem::path Root;
};
} // namespace Veloverse::SharedRouteStore
