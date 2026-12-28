// Run one chart per process for isolated peak RSS. See the commands in .ai/custom-charts.md.
#include "CustomCharts/RideSources.h"

#include <filesystem>
#include <fstream>
#include <iostream>
#include <sstream>

#include <sys/resource.h>

using namespace Veloverse;
using namespace Veloverse::Charts;
namespace fs = std::filesystem;

static std::string Read(const fs::path& Path)
{
	std::ifstream In(Path, std::ios::binary);
	std::ostringstream Bytes;
	Bytes << In.rdbuf();
	return Bytes.str();
}

// Benchmark-only reader for the controlled demo JSON. Scan each file but decode only projected
// numeric arrays. Neither this nor the TSV index reader is a game save loader.
static EError Samples(const fs::path& File, const FRideSummary& Ride, std::span<const ESample> Cols,
                      const FSampleRow& Emit, const std::function<bool()>& Cancelled)
{
	const auto Json = Read(File);
	if (Json.size() != Ride.FileBytes) return EError::Source;
	const auto Start = Json.find("\"samples\":{");
	if (Start == std::string::npos) return EError::Source;
	constexpr std::string_view Names[] = {"m","w","rpm","bpm","ms","ele_m","east_m","south_m"};
	std::array<std::vector<double>, 8> Values;
	for (std::size_t I = 0; I < Cols.size(); ++I)
	{
		const std::string Needle = "\"" + std::string(Names[static_cast<int>(Cols[I])]) + "\":[";
		const auto At = Json.find(Needle, Start);
		if (At == std::string::npos) continue;
		StrictJson::FCursor Cursor{Json, At + Needle.size()};
		Values[I].reserve(Ride.SampleRows);
		for (std::size_t R = 0; R < Ride.SampleRows; ++R)
		{
			if ((R & 1023) == 0 && Cancelled()) return EError::Cancelled;
			bool Integer;
			double N;
			if (Cursor.ReadNumber(N, Integer, Magnitude) != StrictJson::EError::Ok ||
			    !Cursor.Take(R + 1 == Ride.SampleRows ? ']' : ',')) return EError::Source;
			Values[I].push_back(N);
		}
	}
	std::array<double, 8> Row;
	for (std::size_t R = 0; R < Ride.SampleRows; ++R)
	{
		for (std::size_t I = 0; I < Cols.size(); ++I) Row[I] = Values[I].empty() ? Null : Values[I][R];
		if (!Emit({Row.data(), Cols.size()})) return EError::Cancelled;
	}
	return EError::Ok;
}

int main(int Argc, char** Argv)
{
	if (Argc != 4)
	{
		std::cerr << "usage: custom_charts_bench CHART INDEX SAMPLE_DIR\n";
		return 2;
	}
	const auto Start = std::chrono::steady_clock::now();
	FChart Chart;
	if (const auto E = Parse(Read(Argv[1]), Chart); E != EError::Ok) { std::cerr << Message(E) << '\n'; return 1; }
	std::ifstream Index(Argv[2]);
	std::vector<FRideSummary> Rides;
	std::map<std::string, fs::path, std::less<>> Paths;
	FContext C;
	C.Ftp = 268;
	C.Weight = 74;
	C.MaxBpm = 188;
	if (!(Index >> C.Today)) return 1;
	for (int I; Index >> I;)
	{
		auto& R = Rides.emplace_back();
		std::string File;
		Index >> R.Start >> R.SampleRows >> R.FileBytes >> R.AverageWatts >> R.Load >> R.Efficiency >> R.Drift;
		for (auto& Z : R.Zones) Index >> Z;
		for (auto& W : R.Efforts) Index >> W;
		if (!(Index >> File)) return 1;
		R.Id = std::to_string(10000 + I);
		R.Ftp = C.Ftp;
		R.Weight = C.Weight;
		R.MaxBpm = C.MaxBpm;
		// Demo generator predates the training metadata; populate an explicit QA fixture for it.
		R.Training.Workouts.push_back({"Demo workout","demo-revision",{{1,"Warmup",60,150,140},
		                                                              {2,"Steady",300,245,R.AverageWatts}}});
		R.Training.PlanRide = FPlanRide{"demo","demo-enrollment",1 + I % 3};
		Paths.emplace(R.Id, fs::path(Argv[3]) / File);
	}
	if (Rides.empty()) return 1;
	C.SelectedRide = Rides.back().Id;
	const FIndexedPlanSession Sessions[] = {{"Demo workout","",1,true,50},{"Demo workout","",1,true,50},
	                                        {"Demo workout","",2,false,55}};
	FRideSources S;
	S.Rides = Rides;
	S.Plan = "demo";
	S.Enrollment = "demo-enrollment";
	S.Sessions = Sessions;
	S.Samples = [&](const FRideSummary& R, std::span<const ESample> Cols, const FSampleRow& Emit,
	                const std::function<bool()>& Cancelled)
	{
		return Samples(Paths.at(R.Id), R, Cols, Emit, Cancelled);
	};
	const auto R = Evaluate(Chart, C, S);
	const std::chrono::duration<double, std::milli> Elapsed = std::chrono::steady_clock::now() - Start;
	rusage Usage{};
	getrusage(RUSAGE_SELF, &Usage);
	if (R.Error != EError::Ok) { std::cerr << Message(R.Error) << " work=" << R.Usage.Work << '\n'; return 1; }
	std::cout << fs::path(Argv[1]).stem().stem().string() << '\t' << Rides.size() << '\t' << Elapsed.count() << '\t'
	          << Usage.ru_maxrss << '\t' << R.Usage.Peak << '\t' << R.Usage.Work << '\t' << R.HasData << '\n';
}
