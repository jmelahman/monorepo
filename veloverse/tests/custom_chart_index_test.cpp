#include "CustomCharts/RideIndex.h"

#include <cassert>
#include <iostream>

namespace Ch = Veloverse::Charts;
namespace fs = std::filesystem;

static void Write(const fs::path& File, std::string_view Contents)
{
	std::ofstream Out(File, std::ios::binary);
	Out << Contents;
	assert(Out);
}

static constexpr std::string_view Demo = R"({
"started":"2026-12-28T08:00:00","route":"Harbour","ftp_w":215,
"summary":{"seconds":3,"average_w":200,"best_w":[250,245,220,190,170],"tss":42},
"workouts":[{"name":"Endurance hour","revision":"v1:0123456789abcdef","intervals":[{"step":1,"label":"Easy","seconds":3,"planned_w":201,"actual_w":200}]}],
"plan_session":{"plan":"ftp_builder","enrollment":"0123456789abcdef0123456789abcdef","session":1},
"samples":{"m":[3,6,9],"w":[150,200,250],"rpm":[0,90],"bpm":[120,null,140]}
})";

int main()
{
	const auto Tmp = fs::temp_directory_path() / ("vv-chart-index-" + std::to_string(
	    std::chrono::steady_clock::now().time_since_epoch().count()));
	assert(fs::create_directory(Tmp));
	const auto Folder = Tmp / "Rides", Cache = Tmp / "Index";
	fs::create_directory(Folder);
	const auto A = Folder / "a.json", B = Folder / "b.json";

	Ch::FRideIndex Index(Folder,Cache);
	assert(Index.Refresh() == Ch::EError::Ok && Index.Summaries().empty() && fs::exists(Cache));
	Write(A,Demo);
	Write(Folder / "broken.json", "{broken");
	Write(Folder / "ignored.fit", "not a ride summary");
	assert(Index.Refresh() == Ch::EError::Ok && Index.Skipped());
	assert(Index.Summaries().size() == 1);
	const auto CheckRide = [&](const Ch::FRideSummary& R)
	{
		assert(R.Id == "a.json" && R.Route == "Harbour" && R.Start == Ch::Detail::CivilStart("2026-12-28T08:00:00"));
		assert(R.AverageWatts == 200 && R.SampleRows == 3 && R.Efforts[1] == 250 && Ch::Missing(R.Weight));
		assert(R.Training.Workouts.size() == 1 && R.Training.Workouts[0].Intervals[0].ActualWatts == 200);
		assert(R.Training.PlanRide && R.Training.PlanRide->Plan == "ftp_builder");
	};
	CheckRide(Index.Summaries()[0]);
	const auto CheckSamples = [](Ch::FRideIndex& I, int First)
	{
		const Ch::ESample Fields[] = {Ch::ESample::Watts,Ch::ESample::Rpm,Ch::ESample::Bpm,Ch::ESample::Elevation};
		int Row = 0;
		assert(I.Samples(I.Summaries()[0], Fields, [&](std::span<const double> Values)
		{
			assert(Values[0] == (Row == 0 ? First : Row == 1 ? 200 : 250));
			if (Row == 2) assert(Ch::Missing(Values[1])); else assert(Values[1] == Row * 90);
			if (Row == 1) assert(Ch::Missing(Values[2])); else assert(Values[2] == 120 + Row * 10);
			assert(Ch::Missing(Values[3]));
			++Row;
			return true;
		}, {}) == Ch::EError::Ok && Row == 3);
	};
	CheckSamples(Index,150);
	CheckSamples(Index,150); // warm projected columns
	assert(fs::file_size(A) == Demo.size());

	const auto Rev = Index.Revision();
	assert(Index.Refresh() == Ch::EError::Ok && Rev == Index.Revision());
	auto Replacement = std::string(Demo);
	Replacement.replace(Replacement.find("[150"),4,"[175");
	const auto Last = fs::last_write_time(A);
	Write(B,Replacement);
	fs::last_write_time(B,Last);
	fs::rename(B,A);
	assert(Index.Refresh() == Ch::EError::Ok && Rev != Index.Revision());
	CheckSamples(Index,175);
	Write(B,Demo); // imported saves use the same ride directory
	assert(Index.Refresh() == Ch::EError::Ok && Index.Summaries().size() == 2);
	fs::remove(B);
	fs::remove(Folder / "broken.json");
	assert(Index.Refresh() == Ch::EError::Ok && Index.Summaries().size() == 1 && !Index.Skipped());
	Ch::FRideIndex Warm(Folder,Cache);
	assert(Warm.Refresh() == Ch::EError::Ok);
	CheckRide(Warm.Summaries()[0]);
	CheckSamples(Warm,175);

	Write(Cache,"broken");
	assert(Index.Refresh() == Ch::EError::Ok && fs::file_size(Cache) > 6);
	fs::remove(Cache);
	Ch::FRideIndex Rebuilt(Folder,Cache);
	assert(Rebuilt.Refresh() == Ch::EError::Ok && fs::exists(Cache));
	CheckRide(Rebuilt.Summaries()[0]);
	assert(Rebuilt.Refresh([] { return true; }) == Ch::EError::Cancelled);
	fs::remove_all(Tmp);
	std::cout << "chart index: saved summaries, projected columns, freshness, corruption, and rebuild passed\n";
}
