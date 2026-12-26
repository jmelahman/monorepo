// The power panel's stats (PanelStats.h) against RideStats.h's summary of the same samples.
#include "PanelStats.h"

#include <cmath>
#include <cstdio>
#include <cstring>
#include <map>
#include <string>
#include <tuple>

using namespace Veloverse;

namespace
{
int Failures = 0;

void Check(bool bOk, const char* What, double Got = 0.0)
{
	if (!bOk)
	{
		std::printf("FAIL %s (got %g)\n", What, Got);
		++Failures;
	}
}

void Near(std::optional<double> Got, double Want, const char* What)
{
	Check(Got && std::abs(*Got - Want) <= 1e-6 * std::max(1.0, std::abs(Want)), What, Got ? *Got : -1.0);
}

// A lumpy ride: surges, coasting, a strap that comes on late.
std::vector<FSample> Lumpy(int Secs)
{
	std::vector<FSample> Out;
	double Metres = 0.0;
	for (int I = 0; I < Secs; ++I)
	{
		FSample S;
		S.Seconds = I + 1;
		S.Watts = I % 97 < 7 ? 0.0 : 150.0 + 100.0 * std::sin(I / 41.0) + (I % 600 < 20 ? 250.0 : 0.0);
		S.Cadence = S.Watts > 0.0 ? 80.0 + I % 15 : 0.0;
		S.HeartRate = I < 60 ? 0.0 : 130.0 + I % 30;
		S.Speed = 7.0 + std::sin(I / 13.0);
		Metres += S.Speed;
		S.Metres = Metres;
		Out.push_back(S);
	}
	return Out;
}
} // namespace

int main()
{
	const double Ftp = 220.0;
	// Fed a second at a time, as the ride does; checked at lengths either side of each window.
	const std::vector<FSample> All = Lumpy(2900);
	std::vector<FSample> Ride;
	FPanelTotals T;
	for (const FSample& S : All)
	{
		Ride.push_back(S);
		T.Update(Ride, true);
		const std::size_t N = Ride.size();
		if (N != 1 && N != 3 && N != 4 && N != 29 && N != 30 && N != 31 && N != 61 && N != 1199 && N != 1200 &&
		    N != 1201 && N != 2403 && N != 2900)
		{
			continue;
		}
		const FSummary Sum = Summarize(Ride, Ftp);
		Near(T.AveragePower(), Sum.AverageWatts, "average power");
		Near(T.WeightedPower(), Sum.NormalizedWatts, "weighted power");
		Near(T.MaxPower(), Sum.MaxWatts, "max power");
		Near(T.Kilojoules(), Sum.Kilojoules, "energy");
		if (Sum.AverageCadence > 0.0)
		{
			Near(T.AverageCadence(), Sum.AverageCadence, "average cadence");
		}
		else
		{
			Check(!T.AverageCadence(), "not pedalled yet is a dash");
		}
		Near(T.AverageSpeed(), Sum.AverageSpeed, "average speed");
		Near(T.Intensity(Ftp), Sum.Intensity, "intensity");
		Near(T.Tss(Ftp), Sum.Tss, "training stress");
		if (Sum.MaxHeartRate > 0.0)
		{
			Near(T.AverageHeartRate(), Sum.AverageHeartRate, "average heart rate");
			Near(T.MaxHeartRate(), Sum.MaxHeartRate, "max heart rate");
		}
		else
		{
			Check(!T.AverageHeartRate() && !T.MaxHeartRate(), "no heart rate yet is a dash");
		}
		for (const int Window : {5, 60, 300, 1200})
		{
			const double Want = BestAverage(Ride, static_cast<std::size_t>(Window));
			if (N >= static_cast<std::size_t>(Window))
			{
				Near(T.Best(Window), Want, "best effort");
			}
			else
			{
				Check(!T.Best(Window), "a best longer than the ride is a dash");
			}
		}
		for (const int Window : {3, 10, 30})
		{
			const std::size_t Count = std::min(N, static_cast<std::size_t>(Window));
			double Want = 0.0;
			for (std::size_t I = N - Count; I < N; ++I)
			{
				Want += Ride[I].Watts;
			}
			Near(T.Rolling(Window), Want / Count, "rolling power");
		}
		double Fastest = 0.0;
		for (const FSample& Each : Ride)
		{
			Fastest = std::max(Fastest, Each.Speed);
		}
		Near(T.MaxSpeed(), Fastest, "max speed");
	}

	// The values made from the totals and the moment.
	{
		const FSummary Sum = Summarize(Ride, Ftp);
		FPanelLive L;
		L.Watts = 264.0;
		L.Cadence = 91.0;
		L.HeartRate = 150.0;
		L.bHasPower = L.bHasCadence = true;
		L.Grade = 0.043;
		L.ToGo = 1234.0;
		L.ClimbLeft = 56.0;
		L.SecondsOfDay = 3600.0;
		L.Ftp = Ftp;
		L.WeightKg = 80.0;
		L.MaxHeartRate = 190.0;
		auto V = [&](EPanelStat Stat) { return PanelValue(Stat, T, L); };
		Near(V(EPanelStat::HeartRate), 150.0, "heart rate");
		Near(V(EPanelStat::HeartRateZone), HeartZone(150.0, 190.0) + 1.0, "heart-rate zone");
		Near(V(EPanelStat::Cadence), 91.0, "cadence");
		Near(V(EPanelStat::FtpPercent), 120.0, "percent of FTP");
		Near(V(EPanelStat::Wkg), 3.3, "W/kg");
		Near(V(EPanelStat::AverageWkg), Sum.AverageWatts / 80.0, "average W/kg");
		Near(V(EPanelStat::Calories), Sum.Kilojoules / (4.184 * 0.24), "calories");
		Near(V(EPanelStat::Gradient), 4.3, "gradient");
		Near(V(EPanelStat::DistanceLeft), 1234.0, "distance left");
		Near(V(EPanelStat::ClimbLeft), 56.0, "climbing left");
		Near(V(EPanelStat::TimeOfDay), 3600.0, "time of day");
		Check(!V(EPanelStat::Empty), "empty has no value");
		for (int I = 0; I < PanelStatCount; ++I)
		{
			const EPanelStat Stat = static_cast<EPanelStat>(I);
			// Every stat but lap power (no loop here) and Empty has something to show.
			Check(V(Stat).has_value() == (Stat != EPanelStat::LapPower && Stat != EPanelStat::Empty), PanelStatKey(Stat), I);
		}
	}

	// Nothing connected: dashes, never zeros.
	{
		std::vector<FSample> Still(100);
		for (int I = 0; I < 100; ++I)
		{
			Still[I].Seconds = I + 1;
		}
		FPanelTotals None;
		None.Update(Still, false);
		FPanelLive L;
		for (const EPanelStat Stat :
		     {EPanelStat::HeartRate, EPanelStat::AverageHeartRate, EPanelStat::MaxHeartRate, EPanelStat::HeartRateZone,
		      EPanelStat::Cadence, EPanelStat::AverageCadence, EPanelStat::AveragePower, EPanelStat::WeightedPower,
		      EPanelStat::MaxPower, EPanelStat::Power3s, EPanelStat::Power10s, EPanelStat::Power30s, EPanelStat::Best5s,
		      EPanelStat::Best1m, EPanelStat::FtpPercent, EPanelStat::Wkg, EPanelStat::AverageWkg, EPanelStat::Intensity,
		      EPanelStat::Tss, EPanelStat::Energy, EPanelStat::Calories})
		{
			Check(!PanelValue(Stat, None, L), PanelStatKey(Stat), static_cast<double>(Stat));
		}
		// Connected and not pedalling is a real zero.
		None.Update(Still, true);
		L.bHasPower = L.bHasCadence = true;
		Near(PanelValue(EPanelStat::AveragePower, None, L), 0.0, "connected: average zero");
		Near(PanelValue(EPanelStat::Cadence, None, L), 0.0, "connected: cadence zero");
		// A dropout keeps the averages and dashes what's live.
		L.bHasPower = false;
		Check(!PanelValue(EPanelStat::Power3s, None, L), "dropout: 3 s is a dash");
		Check(PanelValue(EPanelStat::AveragePower, None, L).has_value(), "dropout: average stays");
	}

	// A pause adds no samples, so nothing moves; a shorter ride is a new one.
	{
		FPanelTotals P;
		std::vector<FSample> Some = Lumpy(120);
		P.Update(Some, true);
		const double Avg = *P.AveragePower(), Np = *P.WeightedPower();
		for (int I = 0; I < 600; ++I)
		{
			P.Update(Some, true);
		}
		Check(P.Count() == 120 && *P.AveragePower() == Avg && *P.WeightedPower() == Np, "a pause changes nothing");
		Some.resize(10);
		P.Update(Some, true);
		Near(P.AveragePower(), Summarize(Some, Ftp).AverageWatts, "a new ride starts over");
		Check(P.Count() == 10, "a new ride's count");
	}

	// Laps on a loop: 1000 m long, at 10 m a second, 200 W then 300 W.
	{
		FPanelTotals Laps;
		std::vector<FSample> S;
		Laps.SetLap(0.0, 1000.0);
		for (int I = 1; I <= 150; ++I)
		{
			FSample Each;
			Each.Seconds = I;
			Each.Metres = I * 10.0;
			Each.Watts = I < 100 ? 200.0 : 300.0;
			S.push_back(Each);
			Laps.Update(S, true);
			if (I == 99)
			{
				Near(Laps.LapPower(), 200.0, "first lap");
			}
		}
		Near(Laps.LapPower(), 300.0, "second lap");
		Laps.SetLap(1500.0, 0.0);
		Check(!Laps.LapPower(), "no laps on an open road");
	}

	// Climbing left, on a road that goes up 10, down 5, up 20.
	{
		FClimbProfile C;
		C.Build({0.0, 10.0, 5.0, 25.0}, 100.0, 300.0);
		Near(C.Between(0.0, 300.0), 30.0, "the whole climb");
		Near(C.Between(50.0, 300.0), 25.0, "from part way");
		Near(C.Between(200.0, 500.0), 30.0, "round a loop");
	}

	// The profile: saved and read back, an old one, and keys this build doesn't know.
	{
		std::map<std::string, std::string> Stored;
		auto Get = [&Stored](const char* Key)
		{
			const auto It = Stored.find(Key);
			return It == Stored.end() ? std::optional<std::string>() : std::optional(It->second);
		};
		auto Set = [&Stored](const char* Key, const char* Value) { Stored[Key] = Value; };
		FPanelSlots Slots = {};
		ReadPanelSlots(Get, Slots);
		Check(Slots == DefaultPanelSlots, "an old profile gets the defaults");
		for (int I = 0; I < PanelStatCount; ++I)
		{
			const FPanelSlots Want = {static_cast<EPanelStat>(I), EPanelStat::Empty, EPanelStat::Best20m,
			                          EPanelStat::Calories};
			WritePanelSlots(Want, Set);
			ReadPanelSlots(Get, Slots);
			Check(Slots == Want, "slots survive the round trip", I);
		}
		Stored["panel_slot2"] = "heart_attack";
		Stored["panel_slot3"] = "";
		ReadPanelSlots(Get, Slots);
		Check(Slots[1] == DefaultPanelSlots[1] && Slots[2] == DefaultPanelSlots[2] && Slots[3] == EPanelStat::Calories,
		      "unknown values get that slot's default");
		for (int I = 0; I < PanelStatCount; ++I)
		{
			Check(PanelStatFromKey(PanelStatKey(static_cast<EPanelStat>(I))) == static_cast<EPanelStat>(I), "keys are unique", I);
		}
	}

	// The big number: live, or the last 3 s's mean, which is the "3 s power" stat's.
	{
		FPanelTotals P;
		std::vector<FSample> S;
		FPanelLive L;
		L.Watts = 500.0;
		L.bHasPower = true;
		Near(PanelPower(P, L, false), 500.0, "live power");
		Near(PanelPower(P, L, true), 500.0, "nothing recorded yet: live");
		for (const double Watts : {100.0, 200.0, 300.0, 400.0, 500.0})
		{
			FSample Each;
			Each.Seconds = S.size() + 1.0;
			Each.Watts = Watts;
			S.push_back(Each);
		}
		P.Update(S, true);
		L.Watts = 900.0;
		Near(PanelPower(P, L, false), 900.0, "live ignores the average");
		Near(PanelPower(P, L, true), 400.0, "3 s average of the last three seconds");
		Near(PanelPower(P, L, true), *PanelValue(EPanelStat::Power3s, P, L), "the stat agrees");
		L.WeightKg = 75.0;
		Near(PanelValue(EPanelStat::Wkg, P, L), 12.0, "W/kg stays live");
		L.bHasPower = false;
		Check(!PanelPower(P, L, false) && !PanelPower(P, L, true), "no power source is a dash");
	}

	// The big number's choice: saved and read back; an old or unknown profile shows live power.
	{
		std::map<std::string, std::string> Stored;
		auto Get = [&Stored](const char* Key)
		{
			const auto It = Stored.find(Key);
			return It == Stored.end() ? std::optional<std::string>() : std::optional(It->second);
		};
		auto Set = [&Stored](const char* Key, const char* Value) { Stored[Key] = Value; };
		bool b3s = true;
		ReadPanelPower(Get, b3s);
		Check(!b3s, "an old profile is live");
		for (const bool bWant : {true, false})
		{
			WritePanelPower(bWant, Set);
			ReadPanelPower(Get, b3s);
			Check(b3s == bWant, "the choice survives the round trip", bWant);
		}
		Stored[PanelPowerKey] = "10s";
		b3s = true;
		ReadPanelPower(Get, b3s);
		Check(!b3s, "an unknown value is live");
		Check(PanelStatFromKey("wkg") == EPanelStat::Wkg, "live W/kg can be saved in a slot");
	}

	// On the panel an icon, a short tag and the unit stand for each stat's name, so no two may look the same.
	{
		std::map<std::tuple<EPanelIcon, std::string, std::string>, int> Seen;
		for (int I = 0; I < PanelStatCount; ++I)
		{
			const FPanelStatName& Row = PanelStatNames[I];
			const bool bEmpty = static_cast<EPanelStat>(I) == EPanelStat::Empty;
			Check(Row.Key && Row.Label && Row.Name && Row.Tag && Row.Unit, "a stat has all its names", I);
			Check((Row.Icon == EPanelIcon::None) == bEmpty, "every stat but Empty has an icon", I);
			Check(std::strlen(Row.Tag) <= 4, "a tag fits under its icon", I);
			Check(++Seen[{Row.Icon, Row.Tag, Row.Unit}] == 1, "no two stats share an icon, tag and unit", I);
		}
		const auto Is = [](EPanelStat Stat, EPanelIcon Icon, const char* Tag, const char* Unit = "")
		{
			const FPanelStatName& Row = PanelStatNames[static_cast<std::size_t>(Stat)];
			return Row.Icon == Icon && std::string(Row.Tag) == Tag && std::string(Row.Unit) == Unit;
		};
		Check(Is(EPanelStat::HeartRate, EPanelIcon::Heart, ""), "heart rate is a bare heart");
		Check(Is(EPanelStat::AveragePower, EPanelIcon::Power, "AVG"), "average power's tag");
		Check(Is(EPanelStat::WeightedPower, EPanelIcon::Power, "NP"), "weighted power's tag");
		Check(Is(EPanelStat::Power3s, EPanelIcon::Power, "3S"), "3 s power's tag");
		Check(Is(EPanelStat::Best20m, EPanelIcon::Best, "20M"), "a best's icon and tag");
		Check(Is(EPanelStat::Wkg, EPanelIcon::Power, "", "w/kg"), "live W/kg is the bolt with its unit");
		Check(Is(EPanelStat::AverageWkg, EPanelIcon::Power, "AVG", "w/kg"), "average W/kg's tag and unit");
		Check(Is(EPanelStat::ClimbLeft, EPanelIcon::Climb, ""), "the table is in the enum's order");
	}

	if (Failures)
	{
		std::printf("%d failed\n", Failures);
		return 1;
	}
	std::printf("panel stats: ok\n");
	return 0;
}
