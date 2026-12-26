// The stats the rider can put in the power panel's four slots: their keys in the profile, the ride's
// running totals behind them and each one's value. Totals are running sums fed one FSample a second
// (the recorder's), so nothing walks the whole ride each frame, averages change once a second and a
// pause changes nothing. They come out as RideStats.h's summary of the same samples would. Plain
// C++ with no engine types, tested in tests/panel_stats_test.cpp.
#pragma once

#include "RideReview.h"
#include "RideStats.h"

#include <array>
#include <cmath>
#include <cstddef>
#include <cstring>
#include <optional>
#include <string>
#include <vector>

namespace Veloverse
{
enum class EPanelStat : unsigned char
{
	HeartRate,
	AverageHeartRate,
	MaxHeartRate,
	HeartRateZone,
	Cadence,
	AverageCadence,
	AveragePower,
	WeightedPower,
	MaxPower,
	Power3s,
	Power10s,
	Power30s,
	Best5s,
	Best1m,
	Best5m,
	Best20m,
	LapPower,
	FtpPercent,
	Wkg,
	AverageWkg,
	Intensity,
	Tss,
	Energy,
	Calories,
	AverageSpeed,
	MaxSpeed,
	Gradient,
	DistanceLeft,
	ClimbLeft,
	TimeOfDay,
	Empty,
	Count,
};

constexpr int PanelStatCount = static_cast<int>(EPanelStat::Count);

// What the panel draws in place of a stat's name (its shapes are in PowerPanel.cpp).
enum class EPanelIcon : unsigned char
{
	None,
	Heart,
	Cadence,
	Power,
	Best,
	Load,
	Energy,
	Calories,
	Speed,
	Gradient,
	Distance,
	Climb,
	Clock,
};

struct FPanelStatName
{
	const char* Key;   // as saved in the profile
	const char* Label; // on the bike computer
	const char* Name;  // in the picker
	EPanelIcon Icon;   // on the panel
	const char* Tag;   // under the icon, telling apart the stats that share it: 4 characters at most
	const char* Unit = ""; // where the unit tells it apart too, so it shows even beside a dash
};

// In EPanelStat's order.
constexpr std::array<FPanelStatName, PanelStatCount> PanelStatNames = {{
	{"heart_rate", "HEART RATE", "Heart rate", EPanelIcon::Heart, ""},
	{"avg_heart_rate", "AVG HEART", "Average heart rate", EPanelIcon::Heart, "AVG"},
	{"max_heart_rate", "MAX HEART", "Max heart rate", EPanelIcon::Heart, "MAX"},
	{"heart_zone", "HR ZONE", "Heart-rate zone", EPanelIcon::Heart, "ZONE"},
	{"cadence", "CADENCE", "Cadence", EPanelIcon::Cadence, ""},
	{"avg_cadence", "AVG CADENCE", "Average cadence", EPanelIcon::Cadence, "AVG"},
	{"avg_power", "AVG POWER", "Average power", EPanelIcon::Power, "AVG"},
	{"weighted_power", "WEIGHTED", "Weighted power", EPanelIcon::Power, "NP"},
	{"max_power", "MAX POWER", "Max power", EPanelIcon::Power, "MAX"},
	{"power_3s", "3 S POWER", "3 s power", EPanelIcon::Power, "3S"},
	{"power_10s", "10 S POWER", "10 s power", EPanelIcon::Power, "10S"},
	{"power_30s", "30 S POWER", "30 s power", EPanelIcon::Power, "30S"},
	{"best_5s", "BEST 5 S", "Best 5 s power", EPanelIcon::Best, "5S"},
	{"best_1m", "BEST 1 MIN", "Best 1 min power", EPanelIcon::Best, "1M"},
	{"best_5m", "BEST 5 MIN", "Best 5 min power", EPanelIcon::Best, "5M"},
	{"best_20m", "BEST 20 MIN", "Best 20 min power", EPanelIcon::Best, "20M"},
	{"lap_power", "LAP POWER", "Lap average power", EPanelIcon::Power, "LAP"},
	{"ftp_percent", "% FTP", "Percent of FTP", EPanelIcon::Power, "FTP"},
	{"wkg", "W/KG", "Live W/kg", EPanelIcon::Power, "", "w/kg"},
	{"avg_wkg", "AVG W/KG", "Average W/kg", EPanelIcon::Power, "AVG", "w/kg"},
	{"intensity", "INTENSITY", "Intensity", EPanelIcon::Load, "INT"},
	{"tss", "STRESS", "Training stress", EPanelIcon::Load, "TSS"},
	{"energy", "ENERGY", "Energy (kJ)", EPanelIcon::Energy, ""},
	{"calories", "CALORIES", "Calories (est.)", EPanelIcon::Calories, ""},
	{"avg_speed", "AVG SPEED", "Average speed", EPanelIcon::Speed, "AVG"},
	{"max_speed", "MAX SPEED", "Max speed", EPanelIcon::Speed, "MAX"},
	{"gradient", "GRADIENT", "Gradient", EPanelIcon::Gradient, ""},
	{"distance_left", "TO GO", "Distance left", EPanelIcon::Distance, ""},
	{"climb_left", "CLIMB LEFT", "Climbing left", EPanelIcon::Climb, ""},
	{"time_of_day", "CLOCK", "Time of day", EPanelIcon::Clock, ""},
	{"empty", "", "Empty", EPanelIcon::None, ""},
}};

constexpr int PanelSlotCount = 4;
using FPanelSlots = std::array<EPanelStat, PanelSlotCount>;
constexpr FPanelSlots DefaultPanelSlots = {EPanelStat::HeartRate, EPanelStat::Cadence, EPanelStat::AveragePower,
                                           EPanelStat::WeightedPower};
constexpr std::array<const char*, PanelSlotCount> PanelSlotKeys = {"panel_slot1", "panel_slot2", "panel_slot3",
                                                                  "panel_slot4"};

inline const char* PanelStatKey(EPanelStat Stat) { return PanelStatNames[static_cast<std::size_t>(Stat)].Key; }

inline std::optional<EPanelStat> PanelStatFromKey(const std::string& Key)
{
	for (int I = 0; I < PanelStatCount; ++I)
	{
		if (Key == PanelStatNames[I].Key)
		{
			return static_cast<EPanelStat>(I);
		}
	}
	return std::nullopt;
}

// A slot the profile doesn't have (one from before the panel could be set up), or one naming a stat
// this build doesn't know, gets that slot's default.
template <typename Lookup>
inline void ReadPanelSlots(Lookup Get, FPanelSlots& Out)
{
	for (int I = 0; I < PanelSlotCount; ++I)
	{
		const std::optional<std::string> Key = Get(PanelSlotKeys[I]);
		Out[I] = (Key ? PanelStatFromKey(*Key) : std::nullopt).value_or(DefaultPanelSlots[I]);
	}
}

template <typename Put>
inline void WritePanelSlots(const FPanelSlots& In, Put Set)
{
	for (int I = 0; I < PanelSlotCount; ++I)
	{
		Set(PanelSlotKeys[I], PanelStatKey(In[I]));
	}
}

// The big number is the live power, or the mean of the last 3 s when the rider asks for it. Saved as
// its own key, so a profile from before the choice shows the live power.
constexpr const char* PanelPowerKey = "panel_power";

template <typename Lookup>
inline void ReadPanelPower(Lookup Get, bool& b3s)
{
	const std::optional<std::string> Stored = Get(PanelPowerKey);
	b3s = Stored && *Stored == "3s";
}

template <typename Put>
inline void WritePanelPower(bool b3s, Put Set)
{
	Set(PanelPowerKey, b3s ? "3s" : "live");
}

// The ride so far, kept as running sums.
class FPanelTotals
{
public:
	// Takes the samples added since the last call; fewer than before means a new ride. bPowerNow:
	// a power source is connected, so zeros are real ones.
	void Update(const std::vector<FSample>& Samples, bool bPowerNow)
	{
		if (Samples.size() < Taken)
		{
			const double Origin = LapOrigin, Length = LapLength;
			*this = FPanelTotals();
			SetLap(Origin, Length);
		}
		bSeenPower = bSeenPower || bPowerNow;
		while (Taken < Samples.size())
		{
			Add(Samples[Taken]);
		}
	}

	// Where the laps are counted from (metres ridden) and how long one is: 0 on a road that isn't
	// a loop. A change starts a new lap.
	void SetLap(double Origin, double Length)
	{
		if (Origin == LapOrigin && Length == LapLength)
		{
			return;
		}
		LapOrigin = Origin;
		LapLength = Length;
		Lap = 0;
		LapSum = 0.0;
		LapCount = 0;
	}

	std::size_t Count() const { return Taken; }
	bool SeenPower() const { return bSeenPower; }

	// Averages and maxima; nullopt until there's something to show.
	std::optional<double> AveragePower() const { return Power(Sum / N()); }
	std::optional<double> WeightedPower() const
	{
		return Power(Taken < 30 ? Sum / N() : std::pow(Fourth / static_cast<double>(Taken - 29), 0.25));
	}
	std::optional<double> MaxPower() const { return Power(Max); }
	std::optional<double> Kilojoules() const { return Power(Sum / 1000.0); }
	// The mean of the last Seconds (3, 10 or 30), or of the ride while it's shorter.
	std::optional<double> Rolling(int Seconds) const
	{
		for (const FWindow& W : Windows)
		{
			if (W.Seconds == Seconds)
			{
				return Power(W.Sum / static_cast<double>(Taken < static_cast<std::size_t>(Seconds) ? Taken : Seconds));
			}
		}
		return std::nullopt;
	}
	// The best Seconds (5, 60, 300 or 1200) so far, once the ride is that long.
	std::optional<double> Best(int Seconds) const
	{
		for (const FWindow& W : Windows)
		{
			if (W.Seconds == Seconds && Taken >= static_cast<std::size_t>(Seconds))
			{
				return Power(W.Best / Seconds);
			}
		}
		return std::nullopt;
	}
	std::optional<double> LapPower() const
	{
		return LapLength > 0.0 && LapCount > 0 ? Power(LapSum / LapCount) : std::nullopt;
	}
	std::optional<double> AverageCadence() const
	{
		return Pedalling ? std::optional(CadenceSum / Pedalling) : std::nullopt;
	}
	std::optional<double> AverageHeartRate() const
	{
		return Beating ? std::optional(HeartSum / Beating) : std::nullopt;
	}
	std::optional<double> MaxHeartRate() const { return Beating ? std::optional(HeartMax) : std::nullopt; }
	std::optional<double> AverageSpeed() const
	{
		return LastSeconds > 0.0 ? std::optional(LastMetres / LastSeconds) : std::nullopt;
	}
	std::optional<double> MaxSpeed() const { return Taken ? std::optional(Fastest) : std::nullopt; }
	std::optional<double> Intensity(double Ftp) const
	{
		const std::optional<double> Np = WeightedPower();
		return Np ? std::optional(*Np / (Ftp < 1.0 ? 1.0 : Ftp)) : std::nullopt;
	}
	std::optional<double> Tss(double Ftp) const
	{
		const std::optional<double> If = Intensity(Ftp);
		return If ? std::optional(static_cast<double>(Taken) * *If * *If / 3600.0 * 100.0) : std::nullopt;
	}

private:
	struct FWindow
	{
		int Seconds;
		double Sum = 0.0, Best = 0.0;
	};
	static constexpr std::size_t Kept = 1201; // the longest window, and the sample leaving it

	std::size_t Taken = 0;
	bool bSeenPower = false;
	double Sum = 0.0, Max = 0.0, Fourth = 0.0;
	std::array<FWindow, 7> Windows = {{{3}, {5}, {10}, {30}, {60}, {300}, {1200}}};
	std::vector<double> Recent = std::vector<double>(Kept, 0.0); // the last watts, round and round
	double CadenceSum = 0.0, HeartSum = 0.0, HeartMax = 0.0, Fastest = 0.0, LastSeconds = 0.0, LastMetres = 0.0;
	int Pedalling = 0, Beating = 0;
	double LapOrigin = 0.0, LapLength = 0.0, LapSum = 0.0;
	long long Lap = 0;
	int LapCount = 0;

	double N() const { return Taken ? static_cast<double>(Taken) : 1.0; }
	std::optional<double> Power(double Value) const
	{
		return Taken && bSeenPower ? std::optional(Value) : std::nullopt;
	}

	void Add(const FSample& S)
	{
		const std::size_t I = Taken++;
		bSeenPower = bSeenPower || S.Watts > 0.0;
		Recent[I % Kept] = S.Watts;
		Sum += S.Watts;
		Max = S.Watts > Max ? S.Watts : Max;
		for (FWindow& W : Windows)
		{
			W.Sum += S.Watts;
			if (I >= static_cast<std::size_t>(W.Seconds))
			{
				W.Sum -= Recent[(I - W.Seconds) % Kept];
			}
			if (Taken == static_cast<std::size_t>(W.Seconds) || (Taken > static_cast<std::size_t>(W.Seconds) && W.Sum > W.Best))
			{
				W.Best = W.Sum;
			}
			if (W.Seconds == 30 && Taken >= 30)
			{
				Fourth += std::pow(W.Sum / 30.0, 4.0); // normalized power's rolling average
			}
		}
		if (S.Cadence > 0.0)
		{
			CadenceSum += S.Cadence;
			++Pedalling;
		}
		if (S.HeartRate > 0.0)
		{
			HeartSum += S.HeartRate;
			HeartMax = S.HeartRate > HeartMax ? S.HeartRate : HeartMax;
			++Beating;
		}
		Fastest = S.Speed > Fastest ? S.Speed : Fastest;
		LastSeconds = S.Seconds;
		LastMetres = S.Metres;
		if (LapLength > 0.0)
		{
			const long long Now = static_cast<long long>(std::floor((S.Metres - LapOrigin) / LapLength));
			if (Now != Lap)
			{
				Lap = Now;
				LapSum = 0.0;
				LapCount = 0;
			}
			LapSum += S.Watts;
			++LapCount;
		}
	}
};

// The ascent along a road, summed once so "climbing left" is a lookup.
class FClimbProfile
{
public:
	// Heights in metres, every Step metres from the start of a road Length metres long.
	void Build(const std::vector<double>& Heights, double Step, double Length)
	{
		Spacing = Step;
		End = Length;
		Gain.assign(Heights.size(), 0.0);
		for (std::size_t I = 1; I < Heights.size(); ++I)
		{
			const double Up = Heights[I] - Heights[I - 1];
			Gain[I] = Gain[I - 1] + (Up > 0.0 ? Up : 0.0);
		}
	}

	// The climbing from From to To metres along it; To past the end goes round a loop again.
	double Between(double From, double To) const
	{
		if (To <= End)
		{
			return Up(To) - Up(From);
		}
		return Up(End) - Up(From) + Up(To - End);
	}

private:
	std::vector<double> Gain;
	double Spacing = 1.0, End = 0.0;

	double Up(double Metres) const
	{
		if (Gain.empty() || Metres <= 0.0)
		{
			return 0.0;
		}
		const double At = Metres / Spacing;
		const std::size_t I = static_cast<std::size_t>(At);
		if (I + 1 >= Gain.size())
		{
			return Gain.back();
		}
		return Gain[I] + (Gain[I + 1] - Gain[I]) * (At - static_cast<double>(I));
	}
};

// What the values need beyond the totals: the sensors and the road right now, and the rider.
struct FPanelLive
{
	double Watts = 0.0, Cadence = 0.0, HeartRate = 0.0; // HeartRate 0 without a strap
	bool bHasPower = false, bHasCadence = false;
	double Grade = 0.0; // rise over run
	std::optional<double> ToGo, ClimbLeft; // m
	double SecondsOfDay = 0.0;
	double Ftp = 200.0, WeightKg = 75.0, MaxHeartRate = 190.0;
};

// The big number, or nullopt for a dash without a power source. The 3 s average is the "3 s power"
// stat's; until the ride has a second to average, it's the live power.
inline std::optional<double> PanelPower(const FPanelTotals& T, const FPanelLive& L, bool b3s)
{
	if (!L.bHasPower)
	{
		return std::nullopt;
	}
	const std::optional<double> Mean = b3s ? T.Rolling(3) : std::nullopt;
	return Mean ? Mean : std::optional(L.Watts);
}

// A rider's work in kilocalories burned: kJ of pedalling over 4.184 kJ a kcal at about 24% gross
// efficiency, the usual "a kJ is about a kcal". An estimate.
inline double EstimatedCalories(double Kilojoules) { return Kilojoules / (4.184 * 0.24); }

// The stat's value, or nullopt for a dash. Watts, bpm, rpm, kJ and kcal as they are; speeds in m/s;
// distances and heights in m; percent of FTP and gradient in percent; the zone from 1 to 5; time of
// day in seconds since midnight.
inline std::optional<double> PanelValue(EPanelStat Stat, const FPanelTotals& T, const FPanelLive& L)
{
	const double Weight = L.WeightKg < 30.0 ? 30.0 : L.WeightKg;
	auto Now = [&L](bool bHas, double Value) { return bHas ? std::optional(Value) : std::nullopt; };
	const bool bBeating = L.HeartRate > 0.0;
	switch (Stat)
	{
	case EPanelStat::HeartRate: return Now(bBeating, L.HeartRate);
	case EPanelStat::AverageHeartRate: return T.AverageHeartRate();
	case EPanelStat::MaxHeartRate: return T.MaxHeartRate();
	case EPanelStat::HeartRateZone:
		return Now(bBeating, HeartZone(L.HeartRate, L.MaxHeartRate < 1.0 ? 1.0 : L.MaxHeartRate) + 1.0);
	case EPanelStat::Cadence: return Now(L.bHasCadence, L.Cadence);
	case EPanelStat::AverageCadence: return T.AverageCadence();
	case EPanelStat::AveragePower: return T.AveragePower();
	case EPanelStat::WeightedPower: return T.WeightedPower();
	case EPanelStat::MaxPower: return T.MaxPower();
	case EPanelStat::Power3s: return L.bHasPower ? T.Rolling(3) : std::nullopt;
	case EPanelStat::Power10s: return L.bHasPower ? T.Rolling(10) : std::nullopt;
	case EPanelStat::Power30s: return L.bHasPower ? T.Rolling(30) : std::nullopt;
	case EPanelStat::Best5s: return T.Best(5);
	case EPanelStat::Best1m: return T.Best(60);
	case EPanelStat::Best5m: return T.Best(300);
	case EPanelStat::Best20m: return T.Best(1200);
	case EPanelStat::LapPower: return T.LapPower();
	case EPanelStat::FtpPercent: return Now(L.bHasPower, L.Watts / (L.Ftp < 1.0 ? 1.0 : L.Ftp) * 100.0);
	case EPanelStat::Wkg: return Now(L.bHasPower, L.Watts / Weight);
	case EPanelStat::AverageWkg:
	{
		const std::optional<double> Avg = T.AveragePower();
		return Avg ? std::optional(*Avg / Weight) : std::nullopt;
	}
	case EPanelStat::Intensity: return T.Intensity(L.Ftp);
	case EPanelStat::Tss: return T.Tss(L.Ftp);
	case EPanelStat::Energy: return T.Kilojoules();
	case EPanelStat::Calories:
	{
		const std::optional<double> Kj = T.Kilojoules();
		return Kj ? std::optional(EstimatedCalories(*Kj)) : std::nullopt;
	}
	case EPanelStat::AverageSpeed: return T.AverageSpeed();
	case EPanelStat::MaxSpeed: return T.MaxSpeed();
	case EPanelStat::Gradient: return L.Grade * 100.0;
	case EPanelStat::DistanceLeft: return L.ToGo;
	case EPanelStat::ClimbLeft: return L.ClimbLeft;
	case EPanelStat::TimeOfDay: return L.SecondsOfDay;
	case EPanelStat::Empty:
	case EPanelStat::Count: break;
	}
	return std::nullopt;
}
} // namespace Veloverse
