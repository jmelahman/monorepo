// What the menu offers for a race against the robo riders and what the ride shows of one. Engine-free;
// the race itself is RaceGroup.h.
#pragma once

#include "RaceGroup.h"

#include <algorithm>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <string>

namespace Veloverse
{
inline constexpr int32_t MinRaceLaps = 1, MaxRaceLaps = 20;
inline constexpr float MinRaceWkg = 1.0f, MaxRaceWkg = 5.0f;

inline float RoundRaceWkg(float Wkg)
{
	return std::round(std::clamp(Wkg, MinRaceWkg, MaxRaceWkg) * 10.f) / 10.f;
}

// The field's strength: the rider's choice, or (0) their own FTP per kg, a race they are level with.
inline float RaceWkg(float Chosen, float Ftp, float WeightKg)
{
	return RoundRaceWkg(Chosen > 0.f ? Chosen : Ftp / std::max(WeightKg, 30.f));
}

inline int32_t StepRaceLaps(int32_t Laps, int32_t By) { return std::clamp(Laps + By, MinRaceLaps, MaxRaceLaps); }

// The roads FRaceGroup::Init takes: loops of 200 m or more.
inline bool RaceOffered(bool bClosed, double TrackCm) { return bClosed && TrackCm >= 20000.0; }

// Who the rider goes with: one stepper over the pacer's modes (0 solo, 1 one, 2 a group) and a race,
// so that choosing either turns the other off.
struct FCompany
{
	int32_t PacerMode = 0;
	bool bRace = false;
};

inline constexpr int32_t CompanyRace = 3;

// Which of the stepper's values shows; a saved race shows as solo where there is none to have.
inline int32_t CompanyShown(const FCompany& C, bool bRaceOffered)
{
	return C.bRace && bRaceOffered ? CompanyRace : C.bRace ? 0 : std::clamp(C.PacerMode, 0, 2);
}

inline FCompany StepCompany(const FCompany& C, int32_t By, bool bRaceOffered)
{
	const int32_t Count = bRaceOffered ? CompanyRace + 1 : CompanyRace;
	const int32_t Next = ((CompanyShown(C, bRaceOffered) + By) % Count + Count) % Count;
	return Next == CompanyRace ? FCompany{0, true} : FCompany{Next, false};
}

// What the route page's stepper and boxes hold; Wkg as saved, 0 for level with the rider.
struct FRaceChoice
{
	FCompany Company;
	int32_t Laps = 3;
	float Wkg = 0.f;
};

// Whether a choice on the route page takes effect at once. Under way, anything to do with a race
// waits for Confirm, so that stepping past "Race" or backing out leaves the ride as it was.
inline bool AppliesAtOnce(bool bRiding, bool bRaceActive, const FCompany& Running, const FCompany& Chosen)
{
	return !bRiding || (!bRaceActive && !Running.bRace && !Chosen.bRace);
}

// Whether Confirm has to set the company up afresh.
inline bool ChoiceChanged(const FRaceChoice& Running, const FRaceChoice& Chosen, float Ftp, float WeightKg)
{
	if (Running.Company.bRace != Chosen.Company.bRace || Running.Company.PacerMode != Chosen.Company.PacerMode)
	{
		return true;
	}
	return Chosen.Company.bRace && (Running.Laps != Chosen.Laps ||
	                                RaceWkg(Running.Wkg, Ftp, WeightKg) != RaceWkg(Chosen.Wkg, Ftp, WeightKg));
}

// The player's race as the ride shows it.
struct FRaceState
{
	bool bStarted = false; // else waiting on the grid for them to pedal
	bool bFinished = false;
	bool bLastLap = false;
	int32_t Place = 1, Of = 1;
	int32_t Lap = 1, Laps = 1, LapsToGo = 1; // to go, with the one being ridden
	double AheadM = -1.0, BehindM = -1.0;    // to the next rider still racing; below 0 for none
	double TimeS = 0.0, GapS = 0.0;          // once finished; the gap is to the winner
	double SinceS = 0.0;                     // since the finish
	double DoneM = 0.0, LengthM = 0.0;       // raced from the line, and the whole race
	std::string Winner;                      // once finished; empty when the player won
};

inline FRaceState RaceStateOf(const FRaceGroup& Race)
{
	FRaceState S;
	if (!Race.Active())
	{
		return S;
	}
	const int32_t Me = Race.PlayerIdx();
	const FRacer& You = Race.Player();
	S.DoneM = You.PosM;
	S.LengthM = Race.LengthM();
	S.bStarted = Race.Started();
	S.bFinished = You.Finished();
	S.bLastLap = !S.bFinished && Race.LastLap(Me);
	S.Place = Race.Position(Me);
	S.Of = Me + 1;
	S.Lap = Race.Lap(Me);
	S.Laps = Race.Config().Laps;
	S.LapsToGo = S.Laps - S.Lap + 1;
	if (S.bFinished)
	{
		const int32_t First = Race.Result().front();
		S.TimeS = You.FinishS;
		S.SinceS = Race.Time() - You.FinishS;
		if (First != Me)
		{
			S.GapS = std::max(You.FinishS - Race.Field()[First].FinishS, 0.0);
			S.Winner = Race.Field()[First].Name;
		}
		return S;
	}
	for (int32_t I = 0; I < Me; ++I)
	{
		const FRacer& Other = Race.Field()[I];
		if (Other.Finished())
		{
			continue;
		}
		const double Gap = Other.PosM - You.PosM;
		if (Gap >= 0.0 && (S.AheadM < 0.0 || Gap < S.AheadM))
		{
			S.AheadM = Gap;
		}
		else if (Gap < 0.0 && (S.BehindM < 0.0 || -Gap < S.BehindM))
		{
			S.BehindM = -Gap;
		}
	}
	return S;
}

// 4:07, or 1:02:03.
inline std::string RaceClock(double Seconds)
{
	const int T = static_cast<int>(std::lround(std::max(Seconds, 0.0)));
	char Out[24];
	if (T >= 3600)
	{
		std::snprintf(Out, sizeof Out, "%d:%02d:%02d", T / 3600, T / 60 % 60, T % 60);
	}
	else
	{
		std::snprintf(Out, sizeof Out, "%d:%02d", T / 60, T % 60);
	}
	return Out;
}

inline std::string RacePlace(int32_t N)
{
	const char* End = N % 100 >= 11 && N % 100 <= 13 ? "th" : N % 10 == 1 ? "st" : N % 10 == 2 ? "nd" : N % 10 == 3 ? "rd" : "th";
	return std::to_string(N) + End;
}

// How far behind the winner, or that there is nobody to be behind.
inline std::string RaceGapLine(const FRaceState& S)
{
	if (S.Winner.empty())
	{
		return "You won";
	}
	char Out[64];
	std::snprintf(Out, sizeof Out, "%.1f s behind %s", S.GapS, S.Winner.c_str());
	return Out;
}

// The one line under the ride's telemetry. The parts are split by a middle dot.
inline std::string RaceLineText(const FRaceState& S)
{
	const std::string Dot = "  \xc2\xb7  ";
	const std::string Place = RacePlace(S.Place) + " of " + std::to_string(S.Of);
	if (S.bFinished)
	{
		return "FINISHED" + Dot + Place + Dot + RaceClock(S.TimeS) + Dot + RaceGapLine(S);
	}
	const std::string ToGo = std::to_string(S.LapsToGo) + (S.LapsToGo == 1 ? " LAP TO GO" : " LAPS TO GO");
	if (!S.bStarted)
	{
		return "PEDAL TO START" + Dot + ToGo;
	}
	std::string Out = Place + Dot + ToGo;
	char Gap[32];
	if (S.AheadM >= 0.0)
	{
		std::snprintf(Gap, sizeof Gap, "AHEAD %.0f m", S.AheadM);
		Out += Dot + Gap;
	}
	else if (S.Place == 1) // else everyone ahead has finished, and there is no gap to give
	{
		Out += Dot + "LEADING";
	}
	if (S.BehindM >= 0.0)
	{
		std::snprintf(Gap, sizeof Gap, "BEHIND %.0f m", S.BehindM);
		Out += Dot + Gap;
	}
	return Out;
}
}
