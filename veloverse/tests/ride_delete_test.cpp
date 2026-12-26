#include "RideDelete.h"

#include <cassert>
#include <cstdlib>
#include <filesystem>
#include <fstream>
#include <iostream>
#include <string>
#include <unistd.h>

namespace fs = std::filesystem;
using Veloverse::DeleteRideFiles;
using Veloverse::FDeleteRideResult;

namespace
{
struct FTempDir
{
	fs::path Path;
	explicit FTempDir(const char* Tag)
	{
		const fs::path Base = fs::temp_directory_path() / (std::string("vv_ride_delete_") + Tag + "_" +
		                                                 std::to_string(static_cast<long>(::getpid())));
		fs::remove_all(Base);
		fs::create_directories(Base);
		Path = Base;
	}
	~FTempDir()
	{
		std::error_code Ec;
		fs::remove_all(Path, Ec);
	}
};

void WriteFile(const fs::path& Path, const std::string& Body = "{}")
{
	fs::create_directories(Path.parent_path());
	std::ofstream Out(Path, std::ios::binary);
	Out << Body;
	assert(Out.good());
}

void TestDeletesOnlyTargetAndSidecars()
{
	FTempDir Tmp("target");
	const fs::path Rides = Tmp.Path / "Rides";
	const fs::path Other = Tmp.Path / "Other";
	fs::create_directories(Rides);
	fs::create_directories(Other);

	// Target ride with misleading text inside the JSON pointing to a different ride and outside file.
	const std::string Misleading = R"({"started":"20200101-000000","route":"../profile","file":"20261226-120001.json"})";
	const fs::path Json = Rides / "20261226-120000.json";
	const fs::path Fit = Rides / "20261226-120000.fit";
	const fs::path Gpx = Rides / "20261226-120000.gpx";
	const fs::path Strava = Rides / "20261226-120000.strava";
	WriteFile(Json, Misleading);
	WriteFile(Fit, "fit");
	WriteFile(Gpx, "gpx");
	WriteFile(Strava, "strava");

	// Neighbours with similar names and unrelated files must all stay.
	const fs::path Neighbours[] = {
		Rides / "20261226-120000-2.json",
		Rides / "20261226-120000-2.fit",
		Rides / "20261226-1200000.json",
		Rides / "20261226-1200000.fit",
		Rides / "20261226-120000_copy.fit",
		Rides / "20261226-120000.json.bak",
		Rides / "20261226-120000.fit.bak",
		Rides / "20261226-120000.csv",
		Rides / "20261226-120001.json",
		Rides / "20261226-120001.fit",
		Rides / "20200101-000000.json",
		Rides / "20200101-000000.fit",
		Tmp.Path / "profile.json",
		Tmp.Path / "segments.json",
		Other / "20261226-120000.json",
		Other / "20261226-120000.fit",
	};
	for (const fs::path& P : Neighbours)
	{
		WriteFile(P, "keep");
	}

	const FDeleteRideResult R = DeleteRideFiles(Rides, Json);
	assert(R.bOk);
	assert(R.Deleted.size() == 4);
	assert(R.Skipped.empty());
	assert(!fs::exists(Json));
	assert(!fs::exists(Fit));
	assert(!fs::exists(Gpx));
	assert(!fs::exists(Strava));

	for (const fs::path& P : Neighbours)
	{
		assert(fs::exists(P));
	}
}

void TestDeletesJsonAloneOrPartialSidecars()
{
	FTempDir Tmp("partial");
	const fs::path Rides = Tmp.Path / "Rides";
	const fs::path JsonOnly = Rides / "20261225-090000.json";
	WriteFile(JsonOnly);
	const FDeleteRideResult R1 = DeleteRideFiles(Rides, JsonOnly);
	assert(R1.bOk);
	assert(R1.Deleted.size() == 1);
	assert(!fs::exists(JsonOnly));

	const fs::path Json = Rides / "20261225-100000.json";
	const fs::path Gpx = Rides / "20261225-100000.gpx";
	WriteFile(Json);
	WriteFile(Gpx);
	const FDeleteRideResult R2 = DeleteRideFiles(Rides, Json);
	assert(R2.bOk);
	assert(R2.Deleted.size() == 2);
	assert(!fs::exists(Json));
	assert(!fs::exists(Gpx));
}

void TestRefusesOutsideTraversalAndBadNames()
{
	FTempDir Tmp("refuse");
	const fs::path Rides = Tmp.Path / "Rides";
	const fs::path Sub = Rides / "sub";
	const fs::path Outside = Tmp.Path / "profile.json";
	const fs::path SubJson = Sub / "20261226-080000.json";
	const fs::path DotJson = Rides / ".json";
	const fs::path FitOnly = Rides / "20261226-080001.fit";
	WriteFile(Outside);
	WriteFile(SubJson);
	WriteFile(DotJson);
	WriteFile(FitOnly);
	fs::create_directories(Rides / "dir_entry.json");

	// Parent traversal.
	assert(!DeleteRideFiles(Rides, Rides / ".." / "profile.json").bOk);
	assert(fs::exists(Outside));

	// Outside directory.
	assert(!DeleteRideFiles(Rides, Outside).bOk);
	assert(fs::exists(Outside));

	// Nested subdirectory inside Rides.
	assert(!DeleteRideFiles(Rides, SubJson).bOk);
	assert(fs::exists(SubJson));

	// Relative filename.
	assert(!DeleteRideFiles(Rides, fs::path("20261226-080000.json")).bOk);

	// Empty stem ".json".
	assert(!DeleteRideFiles(Rides, DotJson).bOk);
	assert(fs::exists(DotJson));

	// Non-.json entry.
	assert(!DeleteRideFiles(Rides, FitOnly).bOk);
	assert(fs::exists(FitOnly));

	// Directory named *.json.
	assert(!DeleteRideFiles(Rides, Rides / "dir_entry.json").bOk);
	assert(fs::is_directory(Rides / "dir_entry.json"));

	// Missing .json must not delete orphan sidecars.
	const fs::path Missing = Rides / "20261226-080001.json";
	assert(!DeleteRideFiles(Rides, Missing).bOk);
	assert(fs::exists(FitOnly));
}

void TestSymlinksAndDirectorySidecars()
{
	FTempDir Tmp("sym");
	const fs::path Rides = Tmp.Path / "Rides";
	const fs::path Outside = Tmp.Path / "important.json";
	const fs::path OutsideFit = Tmp.Path / "important.fit";
	WriteFile(Outside, "secret");
	WriteFile(OutsideFit, "secretfit");
	fs::create_directories(Rides);

	// Symlinked .json pointing outside Rides must be refused.
	const fs::path SymJson = Rides / "20261226-070000.json";
	fs::create_symlink(Outside, SymJson);
	assert(!DeleteRideFiles(Rides, SymJson).bOk);
	assert(fs::exists(Outside));
	assert(fs::exists(SymJson));

	// Regular .json with a symlinked .fit and directory .gpx sidecars:
	// only the regular .json is deleted; symlink/target and directory stay untouched.
	const fs::path RealJson = Rides / "20261226-070100.json";
	const fs::path SymFit = Rides / "20261226-070100.fit";
	const fs::path DirGpx = Rides / "20261226-070100.gpx";
	const fs::path RealStrava = Rides / "20261226-070100.strava";
	WriteFile(RealJson);
	fs::create_symlink(OutsideFit, SymFit);
	fs::create_directories(DirGpx);
	WriteFile(RealStrava);

	const FDeleteRideResult R = DeleteRideFiles(Rides, RealJson);
	assert(R.bOk);
	assert(!fs::exists(RealJson));
	assert(!fs::exists(RealStrava));
	assert(fs::symlink_status(SymFit).type() == fs::file_type::symlink);
	assert(fs::exists(OutsideFit));
	assert(fs::is_directory(DirGpx));
	assert(R.Skipped.size() == 2);
}

void TestReadOnlyFolderKeepsRide()
{
	if (::geteuid() == 0)
	{
		return; // root bypasses POSIX directory mode bits
	}
	FTempDir Tmp("readonly");
	const fs::path Rides = Tmp.Path / "Rides";
	const fs::path Json = Rides / "20261226-060000.json";
	const fs::path Fit = Rides / "20261226-060000.fit";
	WriteFile(Json);
	WriteFile(Fit);

	fs::permissions(Rides, fs::perms::owner_read | fs::perms::owner_exec, fs::perm_options::replace);
	const FDeleteRideResult R = DeleteRideFiles(Rides, Json);
	fs::permissions(Rides, fs::perms::owner_all, fs::perm_options::replace);

	assert(!R.bOk);
	assert(!R.Error.empty());
	assert(fs::exists(Json));
	assert(fs::exists(Fit));
}

void TestSymlinkedRidesDirMatches()
{
	FTempDir Tmp("dirlink");
	const fs::path RealRides = Tmp.Path / "RealRides";
	const fs::path LinkRides = Tmp.Path / "LinkRides";
	WriteFile(RealRides / "20261226-050000.json");
	WriteFile(RealRides / "20261226-050000.fit");
	fs::create_symlink(RealRides, LinkRides);

	const FDeleteRideResult R = DeleteRideFiles(RealRides, LinkRides / "20261226-050000.json");
	assert(R.bOk);
	assert(!fs::exists(RealRides / "20261226-050000.json"));
	assert(!fs::exists(RealRides / "20261226-050000.fit"));
}
} // namespace

int main()
{
	TestDeletesOnlyTargetAndSidecars();
	TestDeletesJsonAloneOrPartialSidecars();
	TestRefusesOutsideTraversalAndBadNames();
	TestSymlinksAndDirectorySidecars();
	TestReadOnlyFolderKeepsRide();
	TestSymlinkedRidesDirMatches();
	std::cout << "ride_delete_test: ok\n";
	return 0;
}
