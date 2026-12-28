// Delete only the library entry's own file. The display name is never a path.
#pragma once

#include <algorithm>
#include <filesystem>
#include <string>
#include <string_view>
#include <system_error>

namespace Veloverse
{
// ProfileDir comes from the game's profile resolver; FileName comes from enumerating Workouts.
// Return a short user-facing reason on failure, or nullptr on success.
inline const char* DeleteWorkoutFile(const std::filesystem::path& ProfileDir, const std::string& FileName)
{
	namespace fs = std::filesystem;
	if (FileName.empty() || FileName == "." || FileName == ".." ||
	    FileName.find_first_of("/\\:") != std::string::npos || FileName.find('\0') != std::string::npos)
	{
		return "Invalid workout filename.";
	}
	const size_t Dot = FileName.find_last_of('.');
	std::string Ext = Dot == std::string::npos ? "" : FileName.substr(Dot);
	std::transform(Ext.begin(), Ext.end(), Ext.begin(), [](char C) { return C >= 'A' && C <= 'Z' ? C + 'a' - 'A' : C; });
	if (Dot == 0 || (Ext != ".zwo" && Ext != ".erg" && Ext != ".mrc"))
	{
		return "Not a workout file.";
	}
	if (!ProfileDir.is_absolute() ||
	    std::find(ProfileDir.begin(), ProfileDir.end(), "..") != ProfileDir.end())
	{
		return "Invalid profile folder.";
	}

	std::error_code Ec;
	// Check both folders before resolving anything: a linked Workouts or profile is not a
	// license to delete a file from whatever folder it points at.
	const fs::path Workouts = ProfileDir / "Workouts";
	if (!fs::is_directory(fs::symlink_status(ProfileDir, Ec)) || Ec ||
	    !fs::is_directory(fs::symlink_status(Workouts, Ec)) || Ec)
	{
		return "Workouts folder is missing or linked.";
	}
	const fs::path Profile = fs::canonical(ProfileDir, Ec);
	if (Ec)
	{
		return "Profile folder not found.";
	}
	const fs::path Folder = fs::canonical(Workouts, Ec);
	if (Ec || Folder != Profile / "Workouts")
	{
		return "Workouts folder is missing or linked.";
	}

	const auto Utf8 = std::u8string_view(reinterpret_cast<const char8_t*>(FileName.data()), FileName.size());
	const fs::path File = Folder / fs::path(Utf8);
	const auto Status = fs::symlink_status(File, Ec);
	if (Ec)
	{
		return "Workout file not found or inaccessible.";
	}
	if (!fs::is_regular_file(Status) || fs::hard_link_count(File, Ec) != 1 || Ec ||
	    fs::canonical(File, Ec) != File || Ec)
	{
		return "Workout file is not a regular, unlinked file.";
	}
	return fs::remove(File, Ec) && !Ec ? nullptr : "Could not remove the workout file.";
}
} // namespace Veloverse
