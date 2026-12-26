// Engine-free helpers for deleting a saved ride and its matching sidecar files (.fit, .gpx, .strava)
// safely inside the Rides folder. Never reads text from inside a ride file; builds every target
// path from the entry's own filename inside the canonical Rides directory and refuses symlinks,
// directories, traversal segments, and anything outside that folder.
#pragma once

#include <algorithm>
#include <cctype>
#include <filesystem>
#include <string>
#include <system_error>
#include <vector>

namespace Veloverse
{
struct FDeleteRideResult
{
	bool bOk = false;
	std::string Error;
	std::vector<std::filesystem::path> Deleted;
	std::vector<std::filesystem::path> Skipped;
};

namespace RideDeleteDetail
{
inline bool HasSeparator(const std::string& Name)
{
	return Name.find('/') != std::string::npos || Name.find('\\') != std::string::npos;
}

inline bool EndsWithJson(const std::string& Name)
{
	if (Name.size() <= 5)
	{
		return false; // rejects empty stems like ".json"
	}
	const char* Ext = ".json";
	for (size_t I = 0; I < 5; ++I)
	{
		const unsigned char Ch = static_cast<unsigned char>(Name[Name.size() - 5 + I]);
		if (static_cast<char>(std::tolower(Ch)) != Ext[I])
		{
			return false;
		}
	}
	return true;
}

inline bool HasDotDotSegment(const std::filesystem::path& Path)
{
	for (const std::filesystem::path& Part : Path)
	{
		if (Part == "..")
		{
			return true;
		}
	}
	return false;
}
} // namespace RideDeleteDetail

// Resolves the exact regular files to delete for EntryFile inside RidesDir: the .json itself first
// stored in OutPrimary, and any existing regular sibling .fit/.gpx/.strava in OutSidecars.
// Non-regular or symlinked sidecars are returned in OutSkipped and never deleted.
inline bool CollectRideDeleteTargets(const std::filesystem::path& RidesDir, const std::filesystem::path& EntryFile,
                                     std::filesystem::path& OutPrimary, std::vector<std::filesystem::path>& OutSidecars,
                                     std::vector<std::filesystem::path>& OutSkipped, std::string& OutError)
{
	namespace fs = std::filesystem;
	OutPrimary.clear();
	OutSidecars.clear();
	OutSkipped.clear();
	OutError.clear();

	if (RidesDir.empty() || EntryFile.empty())
	{
		OutError = "Missing ride path";
		return false;
	}
	if (!EntryFile.is_absolute())
	{
		OutError = "Ride path must be inside the Rides folder";
		return false;
	}
	if (RideDeleteDetail::HasDotDotSegment(EntryFile))
	{
		OutError = "Ride path cannot contain '..'";
		return false;
	}

	std::error_code Ec;
	const fs::path DirCanon = fs::canonical(RidesDir, Ec);
	if (Ec || !fs::is_directory(DirCanon, Ec))
	{
		OutError = "Rides folder not found";
		return false;
	}

	const fs::path Parent = EntryFile.parent_path();
	if (Parent.empty())
	{
		OutError = "Ride path is outside the Rides folder";
		return false;
	}
	const fs::path ParentCanon = fs::canonical(Parent, Ec);
	if (Ec || ParentCanon != DirCanon)
	{
		OutError = "Ride path is outside the Rides folder";
		return false;
	}

	const std::string FileName = EntryFile.filename().string();
	if (FileName.empty() || FileName == "." || FileName == ".." || RideDeleteDetail::HasSeparator(FileName) ||
	    !RideDeleteDetail::EndsWithJson(FileName))
	{
		OutError = "Ride entry must be a .json file inside the Rides folder";
		return false;
	}
	if (FileName.find('\0') != std::string::npos)
	{
		OutError = "Invalid ride filename";
		return false;
	}

	const std::string Stem = FileName.substr(0, FileName.size() - 5);
	if (Stem.empty() || Stem == "." || Stem == "..")
	{
		OutError = "Invalid ride filename";
		return false;
	}

	const fs::path Primary = DirCanon / FileName;
	const fs::file_status PrimaryStatus = fs::symlink_status(Primary, Ec);
	if (Ec || !fs::exists(PrimaryStatus))
	{
		OutError = "Ride file not found";
		return false;
	}
	if (fs::is_symlink(PrimaryStatus))
	{
		OutError = "Refusing to delete a symlinked ride file";
		return false;
	}
	if (!fs::is_regular_file(PrimaryStatus))
	{
		OutError = "Ride entry is not a regular file";
		return false;
	}
	const fs::path PrimaryCanon = fs::canonical(Primary, Ec);
	if (Ec || PrimaryCanon.parent_path() != DirCanon || PrimaryCanon.filename() != FileName)
	{
		OutError = "Ride file resolves outside the Rides folder";
		return false;
	}
	OutPrimary = PrimaryCanon;

	static constexpr const char* SidecarExts[] = {".fit", ".gpx", ".strava"};
	for (const char* Ext : SidecarExts)
	{
		const std::string SidecarName = Stem + Ext;
		if (RideDeleteDetail::HasSeparator(SidecarName))
		{
			continue;
		}
		const fs::path Candidate = DirCanon / SidecarName;
		Ec.clear();
		const fs::file_status Status = fs::symlink_status(Candidate, Ec);
		if (Ec || !fs::exists(Status))
		{
			continue;
		}
		if (fs::is_symlink(Status) || !fs::is_regular_file(Status))
		{
			OutSkipped.push_back(Candidate);
			continue;
		}
		const fs::path Canon = fs::canonical(Candidate, Ec);
		if (Ec || Canon.parent_path() != DirCanon || Canon.filename() != SidecarName)
		{
			OutSkipped.push_back(Candidate);
			continue;
		}
		OutSidecars.push_back(Canon);
	}
	return true;
}

// Deletes the ride's regular sidecars first, then the .json last, so a failed delete leaves the
// ride listed in Ride history.
inline FDeleteRideResult DeleteRideFiles(const std::filesystem::path& RidesDir, const std::filesystem::path& EntryFile)
{
	namespace fs = std::filesystem;
	FDeleteRideResult Result;
	fs::path Primary;
	std::vector<fs::path> Sidecars;
	if (!CollectRideDeleteTargets(RidesDir, EntryFile, Primary, Sidecars, Result.Skipped, Result.Error))
	{
		return Result;
	}

	std::error_code Ec;
	for (const fs::path& Sidecar : Sidecars)
	{
		Ec.clear();
		const bool bRemoved = fs::remove(Sidecar, Ec);
		if (Ec || !bRemoved)
		{
			Result.Error = "Could not delete " + Sidecar.filename().string();
			return Result;
		}
		Result.Deleted.push_back(Sidecar);
	}

	Ec.clear();
	const bool bRemovedPrimary = fs::remove(Primary, Ec);
	if (Ec || !bRemovedPrimary)
	{
		Result.Error = "Could not delete " + Primary.filename().string();
		return Result;
	}
	Result.Deleted.push_back(Primary);
	Result.bOk = true;
	return Result;
}
} // namespace Veloverse
