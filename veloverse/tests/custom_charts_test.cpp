#include "CustomCharts/RideSources.h"
#include "CustomCharts/Layout.h"

#include <cassert>
#include <filesystem>
#include <fstream>
#include <iostream>
#include <sstream>

using namespace Veloverse;
using namespace Veloverse::Charts;
namespace fs = std::filesystem;

static const auto Root = fs::path(__FILE__).parent_path().parent_path();
static constexpr const char* Names[] = {
    "fitness","calendar","power-comparison","cadence","zones","hour","heart-drift","histogram","ramp","intervals",
    "repeat-interval","intensity","monthly-efficiency","monthly-drift","durability","critical-power","work-reserve",
    "plan-sessions","plan-load"};

static std::string Read(const fs::path& Path)
{
	std::ifstream File(Path, std::ios::binary);
	assert(File);
	std::ostringstream Out;
	Out << File.rdbuf();
	return Out.str();
}

static std::string File(std::string_view Name)
{
	return Read(Root / "Veloverse/Content/Charts" / (std::string(Name) + ".chart.json"));
}

static FChart Compile(std::string_view Json)
{
	FChart Chart;
	const auto Error = Parse(Json, Chart);
	if (Error != EError::Ok) std::cerr << Message(Error) << "\n" << Json << "\n";
	assert(Error == EError::Ok);
	return Chart;
}

static void Near(double Got, double Want)
{
	if (std::abs(Got - Want) > 1e-8 || Missing(Got)) std::cerr << "Got " << Got << ", wanted " << Want << '\n';
	assert(std::abs(Got - Want) <= 1e-8);
}

static FContext Context()
{
	FContext C;
	C.Today = 4; // Monday, 1970-01-05
	C.SelectedRide = "C";
	C.Ftp = 250;
	return C;
}

static std::vector<FRideSummary> Demo()
{
	std::vector<FRideSummary> Rides(3);
	constexpr int Ages[] = {94, 7, 0};
	constexpr double Loads[] = {10, 20, 40};
	for (int I = 0; I < 3; ++I)
	{
		auto& R = Rides[I];
		R.Id = static_cast<char>('A' + I);
		R.Start = (4 - Ages[I]) * 86400 + 8 * 3600;
		R.Load = Loads[I];
		R.AverageWatts = 200 + I * 25;
		R.Zones = {10, 20, 30, 40, 0, 0, 0};
		R.Efforts[5] = I == 0 ? 400 : 340; // 120s
		R.Efforts[6] = 280;
		R.Efforts[7] = 260;
		R.Efforts[8] = 250; // recent work = 12kJ + 0.24kJ/s, exactly
		R.Training.Workouts.push_back({"Workout", "rev", {{1, "Warmup", 30, std::nullopt, 150},
		                                                   {2, "Work", 60, 240, 220.0 + I * 10}}});
	}
	Rides[0].Training.PlanRide = FPlanRide{"plan", "old", 2};
	Rides[1].Training.PlanRide = FPlanRide{"plan", "current", 1};
	Rides[2].Training.PlanRide = FPlanRide{"plan", "current", 1};
	Rides[2].Training.Workouts.push_back({"Other", "rev2", {{1, "Work", 45, 130, 120}}});
	Rides[2].SampleRows = 2200;
	Rides[2].Efficiency = 2;
	Rides[2].Drift = 20;
	Rides[2].Weight = 72;
	return Rides;
}

static const FIndexedPlanSession Sessions[] = {{"Workout","",1,false,50},{"Second","",1,true,60}};

static FRideSources Source(std::span<const FRideSummary> Rides, bool Sensors = true)
{
	FRideSources S;
	S.Rides = Rides;
	S.Plan = "plan";
	S.Enrollment = "current";
	S.Sessions = Sessions;
	S.Samples = [Sensors](const FRideSummary& Ride, std::span<const ESample> Cols, const FSampleRow& Emit,
	                      const std::function<bool()>& Cancelled)
	{
		std::array<double, 8> Row;
		for (std::size_t I = 0; I < Ride.SampleRows; ++I)
		{
			if ((I % 64 == 0) && Cancelled()) return EError::Cancelled;
			for (std::size_t C = 0; C < Cols.size(); ++C)
				Row[C] = Cols[C] == ESample::Watts ? 1000 : !Sensors ? Null : Cols[C] == ESample::Rpm ? 90 :
				         Cols[C] == ESample::Bpm ? (I < Ride.SampleRows / 2 ? 100 : 125) : Null;
			if (!Emit({Row.data(), Cols.size()})) return EError::Cancelled;
		}
		return EError::Ok;
	};
	return S;
}

static FResult Run(std::string_view Name, const FContext& C, const ISources& S)
{
	auto R = Evaluate(Compile(File(Name)), C, S);
	if (R.Error != EError::Ok) std::cerr << Name << ": " << Message(R.Error) << '\n';
	assert(R.Error == EError::Ok);
	return R;
}

static void Examples()
{
	const auto Doc = Read(Root / ".ai/custom-charts.md");
	const auto Rides = Demo();
	const auto S = Source(Rides);
	auto C = Context();
	for (const auto* Name : Names)
	{
		assert(Doc.find("```json\n" + File(Name) + "```") != std::string::npos);
		auto R = Run(Name, C, S);
		assert(R.HasData);
		const auto Chart = Compile(File(Name));
		for (float Width : {800.f, 1450.f})
		{
			const auto Plot = Layout(Chart, R, {0,0,Width,590});
			assert(!Plot.Small && !Plot.Panels.empty() && !Plot.Shapes.empty());
			assert(!Plot.Hits.empty() && Plot.Navigate(-1, 1, 0, 0) == 0);
			assert(Plot.Hit(Plot.Hits.front().At) >= 0);
			assert(!Tooltip(Chart, R, Plot, 0).empty());
			for (const auto& Panel : Plot.Panels)
			{
				assert(Panel.Plot.W > 0 && Panel.Plot.H > 0);
				const auto Sorted = [](const std::vector<FTick>& Ticks) {
					return std::is_sorted(Ticks.begin(),Ticks.end(), [](const auto& A,const auto& B){ return A.At < B.At; }) ||
					       std::is_sorted(Ticks.rbegin(),Ticks.rend(), [](const auto& A,const auto& B){ return A.At < B.At; });
				};
				assert(Sorted(Panel.X) && Sorted(Panel.Y));
				if (!Panel.Polar)
				{
					for (const auto& Tick : Panel.X)
						assert(Tick.At >= Panel.Plot.X-.01f && Tick.At <= Panel.Plot.X+Panel.Plot.W+.01f);
					for (const auto& Tick : Panel.Y)
						assert(Tick.At >= Panel.Plot.Y-.01f && Tick.At <= Panel.Plot.Y+Panel.Plot.H+.01f);
				}
			}
		}
		assert(Layout(Chart,R,{0,0,180,90}).Small);
		FRideSources Empty;
		assert(!Run(Name, C, Empty).HasData);
		assert(Run(Name, C, Source(std::span(Rides).last(1))).HasData);
	}
	const auto Get = [](const FResult& R, int Stream, std::string_view Col, int At = -1)
	{
		return R.Get(Stream, Col, At < 0 ? R.Rows(Stream) - 1 : At);
	};
	const double Fast = 1 - std::exp(-1.0 / 7), Slow = 1 - std::exp(-1.0 / 42);
	const auto Trend = Run("fitness", C, S);
	const double Before = 10 * Slow * std::exp(-93.0 / 42) + 20 * Slow * std::exp(-6.0 / 42) -
	                      10 * Fast * std::exp(-93.0 / 7) - 20 * Fast * std::exp(-6.0 / 7);
	Near(Get(Trend, 0, "form"), Before);
	const double Fitness = Slow * (10 * std::exp(-94.0 / 42) + 20 * std::exp(-7.0 / 42) + 40);
	Near(Get(Trend, 0, "fitness"), Fitness);
	Near(Get(Trend, 0, "fatigue"), Fast * (10 * std::exp(-94.0 / 7) + 20 * std::exp(-1.0) + 40));
	const auto Calendar = Run("calendar", C, S);
	Near(Get(Calendar, 0, "weekday"), 0);
	Near(Get(Calendar, 0, "load"), 40);
	Near(Get(Calendar, 0, "monday"), 4);
	const auto Compare = Run("power-comparison", C, S);
	Near(Get(Compare, 0, "best", 5), 340);
	Near(Get(Compare, 1, "best", 5), 400);
	C.Inputs["days_back"] = 4;
	const auto Short = Run("power-comparison", C, S);
	Near(Get(Short, 0, "best", 5), 340);
	Near(Get(Short, 1, "best", 5), 340);
	C.Inputs["days_back"] = 4.5;
	assert(Evaluate(Compile(File("power-comparison")), C, S).Error == EError::Invalid);
	C.Inputs.clear();
	const auto Scatter = Run("cadence", C, S);
	Near(Get(Scatter, 0, "rpm_low"), 90);
	Near(Get(Scatter, 0, "w_low"), 1000);
	Near(Get(Scatter, 0, "seconds"), 2200);
	const auto Zones = Run("zones", C, S);
	Near(Get(Zones, 0, "seconds", 2), 30);
	Near(Get(Zones, 0, "monday", 2), -3);
	const auto Clock = Run("hour", C, S);
	Near(Get(Clock, 0, "hour"), 8);
	Near(Get(Clock, 0, "rides"), 3);
	const auto Drift = Run("heart-drift", C, S);
	Near(Get(Drift, 2, "efficiency", 0), 10);
	Near(Get(Drift, 2, "efficiency", 1), 8);
	Near(Get(Drift, 2, "drift", 1), 20);
	const auto Hist = Run("histogram", C, S);
	assert(Hist.Rows(0) == 3);
	Near(Get(Hist, 0, "low"), 240);
	Near(Get(Hist, 0, "rides"), 1);
	const auto Ramp = Run("ramp", C, S);
	Near(Get(Ramp, 0, "load"), 40);
	Near(Get(Ramp, 1, "change"), Fitness - Slow * (10 * std::exp(-87.0 / 42) + 20));
	const auto Target = Run("intervals", C, S);
	Near(Get(Target, 0, "planned_w", 1), 240);
	assert(Missing(Get(Target, 0, "planned_w", 0)));
	Near(Get(Target, 0, "run"), 2);
	assert(Target.Text(Get(Target, 0, "label", 0)) == "Warmup");
	const auto Repeat = Run("repeat-interval", C, S);
	Near(Get(Repeat, 1, "actual_w", 0), 220);
	Near(Get(Repeat, 1, "actual_w", 2), 240);
	C.Inputs["step_number"] = 1;
	const auto RepeatFirst = Run("repeat-interval", C, S);
	assert(RepeatFirst.Rows(1) == 4);
	Near(Get(RepeatFirst, 1, "actual_w", 3), 120);
	C.Inputs.clear();
	const auto Split = Run("intensity", C, S);
	Near(Get(Split, 0, "seconds", 0), 30); // Easy
	Near(Get(Split, 0, "seconds", 1), 40); // Hard
	Near(Get(Split, 0, "seconds", 2), 30); // Moderate
	const auto Efficiency = Run("monthly-efficiency", C, S);
	Near(Get(Efficiency, 0, "value"), 2);
	Near(Get(Efficiency, 0, "count"), 1);
	const auto Monthly = Run("monthly-drift", C, S);
	Near(Get(Monthly, 0, "value"), 20);
	Near(Get(Monthly, 0, "count"), 1);
	const auto Durability = Run("durability", C, S);
	for (int I = 0; I < 2; ++I)
	{
		Near(Get(Durability, 0, "threshold", I), 1000 * (I + 1));
		Near(Get(Durability, 0, "seconds", I), 100);
		Near(Get(Durability, 0, "power", I), 1000);
	}
	const auto Fit = Run("critical-power", C, S);
	Near(Get(Fit, 1, "critical"), 240); // intermediate stream used by the card readouts
	Near(Get(Fit, 1, "reserve"), 12);
	Near(Get(Fit, 2, "critical"), 240);
	Near(Get(Fit, 2, "reserve"), 12);
	Near(Get(Fit, 2, "prediction"), 300);
	const auto Balance = Run("work-reserve", C, S);
	assert(Balance.Rows(2) == 2200);
	Near(Get(Balance, 2, "left", 0), 11.24);
	Near(Get(Balance, 2, "left"), 0);
	const auto Plan = Run("plan-sessions", C, S);
	Near(Get(Plan, 0, "planned"), 2);
	Near(Get(Plan, 0, "done"), 1);
	const auto PlanLoad = Run("plan-load", C, S);
	Near(Get(PlanLoad, 0, "planned"), 110);
	Near(Get(PlanLoad, 0, "recorded"), 40);
	Near(Get(PlanLoad, 0, "linked"), 1);
}

static const std::string Prefix = R"({"version":1,"title":"test","data":[{"id":"a","from":"one","steps":[)";
static const std::string Suffix = R"(]}],"views":[{"x":["linear","raw","x"],"y":["linear","raw","y"],"layers":[{"data":"a","mark":"point","x":"x","y":"y"}]}]})";

static void MissingData()
{
	auto Rides = Demo();
	Rides.back().Weight = Null;
	Rides.back().Efficiency = Null;
	auto S = Source(Rides, false);
	const auto C = Context();
	assert(!Run("cadence", C, S).HasData);
	assert(!Run("heart-drift", C, S).HasData);
	assert(!Run("monthly-efficiency", C, S).HasData);
	auto Chart = Compile(R"({"version":1,"title":"weight","data":[{"id":"a","from":"rides","scope":"selected",
	  "steps":[["formula","wkg",["/","$average_w","$weight_kg"]]]}],"views":[{"x":["linear","s","start"],
	  "y":["linear","raw","W/kg"],"layers":[{"data":"a","mark":"point","x":"start","y":"wkg"}]}]})");
	auto R = Evaluate(Chart, C, S);
	assert(R.Error == EError::Ok && !R.HasData && Missing(R.Get(0, "wkg", 0)));
	Rides.back().Training = {};
	assert(!Run("intervals", C, S).HasData);
	Near(Run("plan-load", C, S).Get(0, "recorded", 0), 20);
}

static void Refusals()
{
	FChart Chart;
	const auto Invalid = [&](const std::string& Json, EError Want = EError::Invalid)
	{
		const auto Got = Parse(Json, Chart);
		assert(Got == Want && *Message(Got));
	};
	const std::string Good = Prefix + R"(["formula","x",1],["formula","y",2])" + Suffix;
	Chart = Compile(Good);
	Invalid("{\"version\":2}", EError::Newer);
	Invalid("{\"version\":0}", EError::Older);
	Invalid(Good + " false");
	Invalid("{\"version\":1,\"version\":1}");
	Invalid("{\"version\":1,\"versi\\u006fn\":1}");
	Invalid("{\"version\":1,\"spoof\":0," + Good.substr(13));
	Invalid(std::string(MaxBytes + 1, ' '), EError::Limit);
	Invalid(std::string(20000, '['), EError::Limit);
	Invalid(Prefix + "[\"formula\",\"x\",1" + std::string(1024, '0') + "]," + Suffix);
	for (const auto* Value : {"NaN","Infinity","-Infinity","1e400","1.0e101","01","1.","-","+3","1e"})
		Invalid(Prefix + "[\"formula\",\"x\"," + Value + R"(],["formula","y",1])" + Suffix);
	for (const auto* Steps : {R"(["formula","x",1],["formula","y","$foo"])",
	                         R"(["formula","x",1],["formula","x",2])",
	                         R"(["formula","x",1],["formula","y",["if",true,2,"bad"]])",
	                         R"(["formula","x",1],["exec","y",0])",
	                         R"(["formula","x",1],["formula","y","@prev"])"})
		Invalid(Prefix + Steps + Suffix);
	std::string Deep = "1";
	for (int I = 0; I < 12; ++I) Deep = "[\"abs\"," + Deep + "]";
	Invalid(Prefix + "[\"formula\",\"x\"," + Deep + R"(],["formula","y",1])" + Suffix, EError::Limit);
	Invalid("{\"version\":1,\"title\":\"\\ud800\"}");
	Invalid("{\"version\":1,\"title\":\"\xC0\x80\"}");
	Invalid("{\"version\":1,\"title\":\"\\u202E\"}");
	FRideSources Empty;
	assert(Evaluate(Chart, Context(), Empty, {1, MemoryLimit, {}}).Error == EError::Limit);
	assert(Evaluate(Chart, Context(), Empty, {WorkLimit, 1, {}}).Error == EError::Limit);
	assert(Evaluate(Chart, Context(), Empty, {WorkLimit, MemoryLimit, [] { return true; }}).Error == EError::Cancelled);
	auto Ride = Demo().back();
	Ride.SampleRows = MaxRideSamples + 1;
	auto S = Source(std::span(&Ride, 1));
	assert(Evaluate(Compile(File("cadence")), Context(), S).Error == EError::Limit);
	const auto Unicode = Compile("{\"version\":1,\"title\":\"é\\u00e9\\ud83d\\udeb2\"," + Good.substr(Good.find("\"data\"")));
	assert(Unicode.Title == "éé🚲");
}


// A small projected numeric source with interleaved partitions and missing values.
struct FRows final : ISources
{
	std::vector<std::array<double, 4>> Data;
	EError Measure(const FRequest&, FEstimate& Out) const override
	{
		Out = {Data.size(), 0, 0};
		return EError::Ok;
	}
	EError Read(const FRequest& Req, const FEmit& Emit, const std::function<bool()>&) const override
	{
		for (const auto& R : Data)
		{
			std::array<FCell, 4> Row;
			assert(Req.Columns.size() <= Row.size());
			for (std::size_t I = 0; I < Req.Columns.size(); ++I)
			{
				const auto& N = Req.Columns[I].Name;
				Row[I] = R[N == "start" ? 0 : N == "average_w" ? 1 : N == "ftp_w" ? 2 : 3];
			}
			if (!Emit({Row.data(), Req.Columns.size()})) return EError::Cancelled;
		}
		return EError::Ok;
	}
};

static void Transforms()
{
	const auto Make = [](std::string Steps)
	{
		return Compile(R"({"version":1,"title":"math","data":[{"id":"a","from":"rides","steps":[)" + Steps + Suffix);
	};
	FRows S;
	S.Data = {{0,1,3,0},{1,8,4,0},{2,2,3,0},{3,Null,3,0},{4,4,4,0},{5,4,3,0},{6,6,3,0}};
	const auto W = Evaluate(Make(R"(
	  ["formula","x","$start"],["mean","average_w","y",2,["ftp_w"]],
	  ["lag","average_w","lagged",2,["ftp_w"]],["diff","average_w","delta",1,["ftp_w"]],
	  ["total","average_w","sum",["ftp_w"]],["scan","r",8,["/","@prev","$average_w"],["ftp_w"]]
	)"), Context(), S);
	assert(W.Error == EError::Ok && Missing(W.Get(0, "y", 3)) && Missing(W.Get(0, "y", 5)));
	Near(W.Get(0, "y", 2), 1.5);
	Near(W.Get(0, "y", 4), 6);
	Near(W.Get(0, "y", 6), 5);
	Near(W.Get(0, "lagged", 3), 1);
	Near(W.Get(0, "delta", 4), -4);
	Near(W.Get(0, "sum", 6), 13);
	Near(W.Get(0, "r", 5), 1); // null scan row did not clear the state
	const auto G = Evaluate(Make(R"(
	  ["group",["ftp_w"],[["y","percentile","average_w",75],["n","count","average_w"],["rows","count",null]]],
	  ["formula","x","$ftp_w"],["sort",[["y","desc"]]]
	)"), Context(), S);
	assert(G.Error == EError::Ok);
	Near(G.Get(0, "y", 0), 7);
	Near(G.Get(0, "y", 1), 4.5);
	Near(G.Get(0, "n", 1), 4);
	Near(G.Get(0, "rows", 1), 5);
	const auto K = Evaluate(Make(R"(
	  ["bin","average_w",0,6,4,"x","y"],["sort",[["x","desc"]]]
	)"), Context(), S);
	assert(K.Error == EError::Ok);
	Near(K.Get(0, "y", 0), 6); // last bin clipped to high
	assert(Missing(K.Get(0, "x", 6)));
	const auto J = Compile(R"({"version":1,"title":"keys","data":[{"id":"keys","from":"rides"},
	  {"id":"a","from":"rides","steps":[["join","keys",[["ftp_w","ftp_w"]],[["average_w","y"]]]]}],
	  "views":[{"x":["linear","raw","x"],"y":["linear","raw","y"],
	  "layers":[{"data":"a","mark":"point","x":"start","y":"y"}]}]})");
	assert(Evaluate(J, Context(), S).Error == EError::Repeated);
	S.Data = {{0,9e99,0,0},{1,9e99,0,0},{2,1,0,0},{3,2,0,0}};
	const auto Recovery = Evaluate(Make(R"(
	  ["formula","x","$start"],["mean","average_w","y",2],["total","average_w","sum"]
	)"), Context(), S);
	assert(Recovery.Error == EError::Ok && Missing(Recovery.Get(0, "y", 1)) && Missing(Recovery.Get(0, "sum", 3)));
	Near(Recovery.Get(0, "y", 3), 1.5);
	const auto Lazy = Evaluate(Compile(Prefix + R"(
	  ["formula","x",["if",["or",true,null],["mod",-1,7],["log",-1]]],
	  ["formula","y",["if",["isnull",["pow",0,0]],["day",-1],0]],
	  ["formula","month",["month","$y"]],["formula","year",["year","$y"]]
	)" + Suffix), Context(), S);
	Near(Lazy.Get(0, "x", 0), 6);
	Near(Lazy.Get(0, "y", 0), -1);
	Near(Lazy.Get(0, "month", 0), 12);
	Near(Lazy.Get(0, "year", 0), 1969);
	assert(FormatUnit(68, "s") == "1 min 8 s" && FormatUnit(3680, "s") == "1 h 1 min");
	assert(FormatUnit(0, "weekday") == "Mon" && FormatUnit(6, "weekday") == "Sun");
	assert(FormatUnit(12, "month") == "Dec" && FormatUnit(0, "month", EScale::Time) == "Jan 1970");
	assert(FormatUnit(24, "clock-hour") == "24:00" && FormatUnit(0, "day") == "1970-01-01");
}

static void Projection()
{
	auto Ride = Demo().back();
	auto S = Source(std::span(&Ride, 1));
	S.Samples = [](const FRideSummary& R, std::span<const ESample> Cols, const FSampleRow& Emit,
	               const std::function<bool()>&)
	{
		assert(Cols.size() == 1 && Cols[0] == ESample::Watts);
		const double Watts[] = {200};
		for (std::size_t I = 0; I < R.SampleRows; ++I) if (!Emit(Watts)) return EError::Cancelled;
		return EError::Ok;
	};
	const auto C = Compile(R"({"version":1,"title":"projection","data":[{"id":"sample","from":"samples"},
	  {"id":"unused","from":"sample","steps":[["formula","unused_rpm","$rpm"]]}],
	  "views":[{"x":["linear","s","time"],"y":["linear","W","power"],"layers":[
	  {"data":"sample","mark":"line","x":"second","y":"watts"}]}]})");
	const auto R = Evaluate(C, Context(), S);
	assert(R.Error == EError::Ok && R.Rows(0) == 2200 && R.Rows(1) == 0);
	Near(R.Get(0, "watts", 0), 200);
	assert(Missing(R.Get(0, "rpm", 0)));
}

static void SampleLimits()
{
	std::vector<FRideSummary> Rides(12);
	for (int I = 0; I < 12; ++I)
	{
		Rides[I].Id = std::to_string(I);
		Rides[I].SampleRows = I == 11 ? 49600 : 86400;
		Rides[I].Start = I * 60;
	}
	auto S = Source(Rides);
	const std::string Head = R"({"version":1,"title":"limits","data":[{"id":"a","from":"samples","scope":"all","steps":[)";
	std::string Expensive = R"("$second")";
	for (int I = 0; I < 11; ++I) Expensive = "[\"pow\"," + Expensive + ",1]";
	const auto Costly = Compile(Head + "[\"formula\",\"x\"," + Expensive + R"(],["formula","y",2])" + Suffix);
	assert(Evaluate(Costly, Context(), S).Error == EError::Limit); // actual default credit cap
	const auto Point = Compile(Head + R"(["formula","x","$second"],["formula","y",2])" + Suffix);
	assert(Evaluate(Point, Context(), S).Error == EError::Limit);  // non-path mark cap
	auto Line = Point;
	Line.Views[0].Layers[0].Mark = EMark::Line;
	// One whole per-second ride fits, without pre-binning.
	S.Rides = std::span(Rides).first(1);
	const auto R = Evaluate(Line, Context(), S);
	assert(R.Error == EError::Ok && R.HasData && R.Rows(0) == 86400);
	S.Rides = Rides;
	assert(Evaluate(Line, Context(), S).Error == EError::Limit);
	Rides.back().SampleRows += 1;
	assert(Evaluate(Point, Context(), S).Error == EError::Limit);  // source preflight, no decoding
}

static void Authoring()
{
	const auto Days = [](std::string Scope)
	{
		return Compile(R"({"version":1,"title":"days","inputs":[{"id":"span","label":"Days","min":1,"max":3650,"default":8}],
		  "data":[{"id":"daily","from":"days")" + Scope + R"(}],
		  "views":[{"x":["time","day","Day"],"y":["linear","points","Load"],
		  "layers":[{"data":"daily","mark":"bar","x":"date","y":"load"}]}]})");
	};
	const auto Rides = Demo();
	const auto S = Source(Rides);
	auto C = Context();
	assert(Evaluate(Days(""), C, S).Rows(0) == 270);
	assert(Evaluate(Days(R"(,"scope":"all")"), C, S).Rows(0) == 95);
	assert(Evaluate(Days(R"(,"scope":3650)"), C, S).Rows(0) == 3650);
	const auto Week = Days(R"(,"scope":"@span")");
	auto R = Evaluate(Week, C, S);
	assert(R.Rows(0) == 8);
	Near(R.Get(0, "load", 0), 20);
	Near(R.Get(0, "load", 7), 40);
	C.Inputs["span"] = 2;
	assert(Evaluate(Week, C, S).Rows(0) == 2);
	assert(Evaluate(Week, C, FRideSources{}).Rows(0) == 0);

	FChart Bad;
	std::string Message;
	assert(Parse(R"({"version":1,"title":"oops","data":[{"id":"active","from":"one"},
	  {"id":"halves","from":"active","steps":[["formula","x","$foo"]]}]})", Bad, &Message) == EError::Invalid);
	// Views must be present for stream validation.
	auto Broken = Prefix + R"(["formula","x","$foo"])" + Suffix;
	assert(Parse(Broken, Bad, &Message) == EError::Invalid);
	assert(Message == "Chart file is invalid: data 1 (a), step 1: unknown field $foo.");
	Broken = Prefix + R"(["formula","x","$evil\n\u202e /path"])" + Suffix;
	assert(Parse(Broken, Bad, &Message) == EError::Invalid);
	assert(Message.size() <= 120 && Message.find("evil") == std::string::npos);
	assert(Parse(R"({"version":1,"version":1})", Bad, &Message) == EError::Invalid);
	assert(Message.find("byte ") != std::string::npos && Message.find("duplicate key") != std::string::npos);
	assert(FormatUnit(3.2, "W/kg") == "3.20 W/kg");
	assert(FormatUnit(12.5, "kJ/kg") == "12.5 kJ/kg");

	auto Coasting = S;
	Coasting.Samples = [](const FRideSummary& Ride, std::span<const ESample> Cols, const FSampleRow& Emit,
	                     const std::function<bool()>&)
	{
		std::array<double, 2> Row;
		assert(Cols.size() == 2);
		for (std::size_t I = 0; I < Ride.SampleRows; ++I)
		{
			for (std::size_t J = 0; J < Cols.size(); ++J)
				Row[J] = Cols[J] == ESample::Watts ? 200 : (I == 0 ? 90 : 0);
			if (!Emit(Row)) return EError::Cancelled;
		}
		return EError::Ok;
	};
	R = Run("cadence", Context(), Coasting);
	assert(R.Rows(0) == 1);
	Near(R.Get(0, "seconds", 0), 1);
}

static void LayoutContract()
{
	const auto Chart = Compile(R"({
	    "version":1,"title":"Peaks",
	    "data":[{"id":"t","from":"samples"}],
	    "views":[{"x":["linear","s","Second"],"y":["linear","W","Power"],"layers":[
	        {"data":"t","mark":"line","x":"second","y":"watts","label":"Power"}
	    ]}]
	})");
	auto C = Context();
	constexpr int Count = 15000;
	FRideSummary Ride;
	Ride.Id = std::string(C.SelectedRide);
	Ride.SampleRows = Count;
	FRideSources Source;
	Source.Rides = {&Ride, 1};
	Source.Samples = [](const auto&, std::span<const ESample> Fields, const FSampleRow& Emit,
	                    const std::function<bool()>&)
	{
		assert(Fields.size() == 1 && Fields[0] == ESample::Watts);
		for (int I = 0; I < Count; ++I)
		{
			const double N = I == 412 ? 380 : I == 854 ? 10 : I == 1000 ? Null : 120;
			if (!Emit({&N,1})) return EError::Cancelled;
		}
		return EError::Ok;
	};
	const auto Result = Evaluate(Chart,C,Source);
	assert(Result.HasData);
	const auto Plot = Layout(Chart,Result,{0,0,500,300});
	assert(Plot.Shapes.size() == 2); // null produces a real gap
	assert(Plot.Hits.size() < 4 * 500);
	bool Peak = false, Dip = false;
	for (const auto& Shape : Plot.Shapes)
		for (const auto& Vertex : Shape.Path)
		{
			Peak |= Vertex.Row == 412;
			Dip |= Vertex.Row == 854;
		}
	assert(Peak && Dip); // per-pixel thinning keeps extrema in addition to edges
	assert(Plot.Navigate(0,1,0,0) != 0);
	assert(Plot.Hit({-1,-1}) == -1);
	assert(Layout(Chart,Result,{0,0,500,300},false,[] { return true; }).Shapes.empty());

	const FAxis Date{EScale::Time,"day","Day"};
	const Detail::FDomain Calendar{Date,Result,EType::Number,0,105,{}};
	const auto Weeks = Calendar.Ticks(6,false);
	assert(Weeks.size() >= 3 && Weeks.size() <= 6);
	assert(Weeks.front().Label == "5 Jan");
	for (const auto& Week : Weeks)
		assert((std::lround(Week.At * 105) - 4) % 7 == 0);
	const FAxis Duration{EScale::Linear,"s","Duration"};
	const Detail::FDomain Hours{Duration,Result,EType::Number,0,36000,{}};
	assert(Hours.Ticks(5,false)[1].Label == "2 h");
}

static void CompactCards()
{
	const auto Card=ChartCardRect(0,0,0,1794);
	const auto Next=ChartCardRect(1,0,0,1794);
	assert(Card.H==370 && Next.Y==Card.Y && Next.X-Card.W==ChartCardGap);
	assert(ChartCardRect(2,0,0,1794).Y==370+ChartCardGap);
	for (const float Scale : {1.f,2.f/3.f})
		for (const float Y : {200.115f,330.494f,440.612f})
			assert(std::abs(SnapPixel(Y,Scale)*Scale-std::round(Y*Scale))<.0001f);

	assert(ChartDate(0,false,false)=="1 Jan" && ChartDate(0,false,true)=="1 Jan 1970");
	assert(ChartDate(0,true,false)=="Jan");
	assert(FormatUnit(5,"s")=="5 s" && FormatUnit(60,"s")=="1 min" &&
	       FormatUnit(1200,"s")=="20 min" && FormatUnit(3600,"s")=="1 h" && FormatUnit(4500,"s")=="1 h 15 min" && FormatUnit(2700,"s")=="45 min" && FormatUnit(28800,"s")=="8 h");
	const FAxis Duration{EScale::Log,"s","Duration"};
	const FResult Empty;
	const Detail::FDomain Log{Duration,Empty,EType::Number,1,3600,{}};
	const auto Labels=Log.Ticks(6,false);
	assert(Labels.size()==6 && Labels[1].Label=="5 s" && Labels[4].Label=="20 min");

	auto Rides=Demo();
	const auto S=Source(Rides);
	const auto Plot=[&](std::string_view Name){
		auto Chart=Compile(File(Name));
		auto R=Evaluate(Chart,Context(),S);
		return Layout(Chart,R,{0,0,Card.W,302});
	};
	const auto P=Plot("zones");
	assert(!P.Panels.empty() && !P.Panels.front().X.empty());
	for (const auto& Tick : P.Panels.front().X)
		assert(std::any_of(P.Shapes.begin(),P.Shapes.end(),[&](const auto& G){
			return G.Mark==EMark::Bar && std::abs(G.Rect.X+G.Rect.W/2-Tick.At)<.001f && G.Rect.W<=MaxBarWidth;
		}));
	const auto Hour=Compile(File("hour"));
	const auto Clock=[&](int Count){
		auto Rides=Demo();
		Rides.resize(Count,Rides.back());
		const auto Data=Evaluate(Hour,Context(),Source(Rides));
		return Layout(Hour,Data,{0,0,Card.W,302});
	};
	const auto One=Clock(1);
	assert(One.Panels[0].Y.size()==1 && One.Panels[0].Y.back().Label=="1 ride");
	const auto Many=Clock(35);
	const auto& Rings=Many.Panels[0].Y;
	assert(Rings.back().Label=="35 rides");
	assert(Rings[Rings.size()-2].Label.empty());
	for (const auto& Tick : Rings) assert(Tick.Label.find('.')==std::string::npos);

	const auto Repeat=Plot("repeat-interval");
	std::vector<FRect> Bars;
	for (const auto& G : Repeat.Shapes) if (G.Layer==0) Bars.push_back(G.Rect);
	assert(Bars.size()>=3);
	for (auto It=Bars.begin()+1; It!=Bars.end(); ++It)
	{
		assert(std::abs(It->W-Bars.front().W)<.001f);
		assert(std::abs((It->X-(It-1)->X)-(Bars[1].X-Bars[0].X))<.001f);
	}
	assert(ChartInputRow>32);

	const auto Hist=Plot("histogram");
	const auto& Edges=Hist.Panels.front().X;
	assert(Edges.size()>=4);
	for (const auto& G : Hist.Shapes)
	{
		assert(G.Rect.W > MaxBarWidth);
		assert(std::any_of(Edges.begin(),Edges.end(),[&](const auto& Tick){
			return std::abs(Tick.At-G.Rect.X+1.5f)<.001f;
		}));
	}
	const auto Priority=Plot("intensity");
	assert(Priority.Legend.size()==3 && Priority.Legend[0].Text=="Easy" &&
	       Priority.Legend[1].Text=="Moderate" && Priority.Legend[2].Text=="Hard");
	assert(Priority.Legend[0].Role=="zone2" && Priority.Legend[2].Role=="zone6");
	assert(ZonePaletteIndex(Priority.Legend[0])==1 && ZonePaletteIndex(Priority.Legend[2])==5);
	for (const auto& Legend : P.Legend)
		assert(ZonePaletteIndex(Legend)==Legend.Variant-1);
	const auto Efficiency=Plot("monthly-efficiency");
	assert(!Efficiency.Panels.empty() && Efficiency.Panels.front().TickGutter>=91.f);
	const auto Ramp=Plot("ramp");
	assert(Ramp.Panels.size()==2);
	const auto& Upper=Ramp.Panels[0];
	const auto& Lower=Ramp.Panels[1];
	assert(Upper.Plot.Y+Upper.Plot.H+AxisTitleOffset+7 < Lower.Plot.Y-9);
	assert(Upper.X.size()==Lower.X.size());
	for (std::size_t I=0; I<Upper.X.size(); ++I)
		assert(Upper.X[I].At==Lower.X[I].At && Upper.X[I].Label==Lower.X[I].Label);
	for (const auto& G : Ramp.Shapes)
	{
		const auto& Panel=Ramp.Panels[G.Panel].Plot;
		if (G.Mark==EMark::Point)
			assert(G.Rect.Y > Panel.Y && G.Rect.Y+G.Rect.H < Panel.Y+Panel.H);
		for (const auto& Pt : G.Path) assert(Pt.Top.Y > Panel.Y && Pt.Top.Y < Panel.Y+Panel.H);
	}
	const auto Cadence=Compile(File("cadence"));
	const auto R=Evaluate(Cadence,Context(),S);
	const auto Scatter=Layout(Cadence,R,{0,0,Card.W,302});
	const auto Tip=Tooltip(Cadence,R,Scatter,0);
	assert(Tip.front()=="Cadence: 90–95 rpm");
	assert(Tip[1]=="Power: 1000–1025 W");
	const auto Intervals=Compile(File("intervals"));
	Rides[0].Training.Workouts.clear();
	Rides[1].Training.Workouts[0].Intervals.clear();
	assert(!UsableRide(Intervals,Rides[0]) && !UsableRide(Intervals,Rides[1]) && UsableRide(Intervals,Rides[2]));
	assert(!UsableRide(Cadence,Rides[2]));
	Rides[2].AverageRpm=90;
	assert(UsableRide(Cadence,Rides[2]));
}

int main()
{
	Examples();
	MissingData();
	Refusals();
	Transforms();
	Projection();
	SampleLimits();
	Authoring();
	LayoutContract();
	CompactCards();
	std::cout << "custom charts: 19 worked examples and hostile inputs passed\n";
}
