// g++ -std=c++20 -O3 -I Veloverse/Source/Veloverse/Public tests/custom_chart_index_bench.cpp -o INDEX_BENCH
// INDEX_BENCH DEMO_RIDES SCRATCH_INDEX; use a new scratch index for a cold build.
#include "CustomCharts/RideIndex.h"

#include <iomanip>
#include <iostream>

int main(int Argc, char** Argv)
{
	if (Argc != 3) return 2;
	const auto Begin = std::chrono::steady_clock::now();
	Veloverse::Charts::FRideIndex Index(Argv[1],Argv[2]);
	const auto Result = Index.Refresh();
	const double Ms = std::chrono::duration<double,std::milli>(std::chrono::steady_clock::now()-Begin).count();
	std::cout << Index.Summaries().size() << " rides, " << std::fixed << std::setprecision(2) << Ms
	          << " ms, skipped=" << Index.Skipped() << '\n';
	return Result == Veloverse::Charts::EError::Ok && !Index.Skipped() ? 0 : 1;
}
