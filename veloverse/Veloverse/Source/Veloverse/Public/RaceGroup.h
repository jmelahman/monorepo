// A race against robo riders on a loop: laps, a bunch that drafts, attacks, chases, tires and sprints,
// and the order they finish in.
//
// Fairness: every rider, the player's included, goes by StepFelt (RidePhysics.h) with the same bike,
// weight, WheelShelter and speed limit behind a wheel (PacerGroup.h). Nobody is sped up or held back
// by where the player is. A robo rider has only its own power: FTP from the race's W/kg, and a store of
// work above it (JouleMax) that hard riding spends and easy riding, such as in shelter, refills.
// They see the player as one more rider: an attack is a rider going clear of the bunch, whoever it is.
//
// Corners: the player isn't slowed by them, so neither are the robo riders.
//
// The road is ridden in five columns, measured outward from the player's line: one to drift back in,
// two to sit in and two to pass in, the first of those the player's own passing line.
//
// The same seed and the same player's ride give the same race. Plain C++ with no engine types.
#pragma once

#include "PacerGroup.h"

#include <algorithm>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <iterator>
#include <string>
#include <vector>

namespace Veloverse
{
struct FRaceConfig
{
	int32_t Laps = 3;
	int32_t Field = 9;      // robo riders, 1..12
	float Wkg = 2.5f;       // the field's middling FTP, W/kg
	double RiderKg = 80.0;  // the player's weight, which every rider is given, so W/kg compares
	double BikeKg = 10.0;
	uint32_t Seed = 1;
};

enum class ERaceHabit : uint8_t
{
	Sprinter, // sits in, saves it for the last 200 m
	Attacker, // goes up the road, follows others who do
	Chaser,   // strong and steady: sets the pace, brings attacks back
	Sitter,   // stays sheltered, seldom works
	Clinger,  // a weaker rider holding on
};

enum class ERaceMood : uint8_t
{
	Sit,    // in the shelter of the rider in front
	Pull,   // on the front of a group
	Ease,   // done with a pull, drifting back down the side
	MoveUp, // coming up the side for a better place
	Attack,
	Chase, // after one rider (FRacer::Target)
	Sprint,
};

enum class ERaceEvent : uint8_t
{
	Start,
	Lead,    // Rider has taken over the front of the race
	Attack,  // Rider has gone clear of a group
	Bridge,  // Rider has got across to Other alone or with others in tow
	Caught,  // Rider's attack is over: the group has them back
	Dropped, // Rider has lost the main group
	Rejoin,
	Lap,  // Rider leads into lap N
	Bell, // Rider leads into the last lap
	Sprint,
	Finish, // Rider is Nth
	Over,
};

struct FRaceNote
{
	double Time = 0.0;
	ERaceEvent What = ERaceEvent::Start;
	int32_t Rider = 0;
	int32_t Other = -1;
	int32_t N = 0;
};

struct FRacer
{
	const char* Name = "";
	bool bPlayer = false;
	ERaceHabit Habit = ERaceHabit::Sitter;
	ERaceMood Mood = ERaceMood::Sit;

	double FtpW = 200.0;
	double PeakW = 700.0;
	double JouleMax = 18000.0; // work above FTP they can do before they are empty
	double Joules = 18000.0;   // of it, left
	bool bBlown = false;       // ran it dry: below FTP until some is back
	double SprintFromM = 250.0;

	double PosM = 0.0; // raced, from the line; below 0 on the grid
	double Speed = 0.0;
	double Watts = 0.0;
	double Draft = 0.0;
	int32_t Column = 0;
	float OffCm = 0.f; // outward from the player's line
	float OffVel = 0.f;

	int32_t Target = -1;
	double ChasedM = 0.0;   // how far ahead the target was when they set out
	double MoodS = 0.0;     // how long in this mood
	double MoodEndS = 0.0;  // when it ends by itself, if it does
	double RestedS = 0.0;   // since the last attack or bridge
	double ColumnS = 0.0;   // since the last change of column
	double WakeS = -1.0;    // when they react to the attack by WakeFor
	int32_t WakeFor = -1;
	double ClearS = 1e9;    // since they were last seen going clear
	bool bClear = false;    // from an attack until caught or left to it
	bool bAway = false;     // and with a gap to show for it
	bool bDropped = false;
	double InMainS = 0.0;

	double FinishS = -1.0;
	int32_t Place = 0; // once finished, from 1
	bool Finished() const { return Place > 0; }
	double Fresh() const { return Joules / JouleMax; }
};

class FRaceGroup
{
public:
	static constexpr double GroupGapM = 12.0; // riders closer than this are one group
	static constexpr double BikeM = 1.75;     // a bike's length
	static constexpr float ShouldersCm = 50.f; // riders closer than this sideways would touch
	static constexpr int32_t Columns = 5;
	static constexpr float ColumnCm[Columns] = {120.f, 60.f, 0.f, -FPlayerLine::PassCm, -150.f};
	static constexpr int32_t Outside = 0; // to drift back in after a pull
	static constexpr int32_t Home = 2;    // the player's column; it and 1 are the bunch's
	static constexpr int32_t Passing = 3; // the player's passing line; the last is the robo riders'
	static constexpr double RowM = 2.7;   // the grid's rows

	bool Active() const { return !Riders.empty(); }
	bool Started() const { return bGone; } // the race waits on the grid for the player to pedal
	bool Over() const { return Active() && Placed == static_cast<int32_t>(Racers.size()); }
	const FRaceConfig& Config() const { return Cfg; }
	const std::vector<FPacerRider>& All() const { return Riders; } // the robo riders, to draw
	const std::vector<FRacer>& Field() const { return Racers; }    // the same, and then the player
	const std::vector<FRaceNote>& Notes() const { return Story; }
	int32_t PlayerIdx() const { return static_cast<int32_t>(Racers.size()) - 1; }
	const FRacer& Player() const { return Racers.back(); }
	double Time() const { return Clock; }

	double LengthM() const { return Cfg.Laps * LapM; }
	double ToGoM(int32_t I) const { return LengthM() - Racers[I].PosM; }
	int32_t Lap(int32_t I) const
	{
		return std::clamp(static_cast<int32_t>(std::floor(Racers[I].PosM / LapM)) + 1, 1, Cfg.Laps);
	}
	bool LastLap(int32_t I) const { return bGone && Lap(I) == Cfg.Laps; }
	// 1 for the first on the road, or the place once finished.
	int32_t Position(int32_t I) const
	{
		return Racers[I].Finished() ? Racers[I].Place : Placed + 1 + RankOf[I];
	}
	// Metres to the first rider still racing; 0 when that is I.
	double GapToFrontM(int32_t I) const
	{
		return Order.empty() || Racers[I].Finished() ? 0.0 : Racers[Order[0]].PosM - Racers[I].PosM;
	}
	// Metres back to the front of the next group on the road; below 0 when there is none.
	double GapBehindM(int32_t I) const
	{
		if (Racers[I].Finished())
		{
			return -1.0;
		}
		for (size_t R = RankOf[I] + 1; R < Order.size(); ++R)
		{
			if (GroupOf[Order[R]] != GroupOf[I])
			{
				return Racers[I].PosM - Racers[Order[R]].PosM;
			}
		}
		return -1.0;
	}
	// The riders' numbers as they finished.
	std::vector<int32_t> Result() const
	{
		std::vector<int32_t> Out(Placed, 0);
		for (size_t I = 0; I < Racers.size(); ++I)
		{
			if (Racers[I].Finished())
			{
				Out[Racers[I].Place - 1] = static_cast<int32_t>(I);
			}
		}
		return Out;
	}

	float PlayerDraft() const { return Line.Draft(); }
	float PlayerPassOffsetCm() const { return Line.OffsetCm(); }
	// Give it the player's speed after their step, before their next Step here.
	double PlayerSpeedLimit(double Speed, double Dt) const { return Held(Line.Cap(), Player().Speed, Speed, Dt); }

	void Reset() { *this = {}; }

	// Loops only. The player starts in the middle of the grid, the line a few rows ahead of them.
	void Init(const FRaceConfig& InCfg, double StartDistCm, double TrackLenCm, bool bClosed, float PlayerLaneCm = 70.f)
	{
		Reset();
		if (!bClosed || TrackLenCm < 20000.0)
		{
			return;
		}
		Cfg = InCfg;
		Cfg.Laps = std::max(Cfg.Laps, 1);
		Cfg.Field = std::clamp(Cfg.Field, 1, static_cast<int32_t>(std::size(Names)));
		Cfg.Wkg = std::clamp(Cfg.Wkg, 1.0f, 5.5f);
		TrackCm = TrackLenCm;
		LapM = TrackLenCm / 100.0;
		Rng = 0x9E3779B97F4A7C15ull ^ (static_cast<uint64_t>(Cfg.Seed) * 0xD1B54A32D192ED03ull);

		// Two to a row, the player on their own line in a middle one.
		const int32_t Total = Cfg.Field + 1;
		const int32_t PlayerSlot = (Total / 4) * 2 + 1;
		LineCm = StartDistCm + (0.5 + (PlayerSlot / 2) * RowM) * 100.0;

		static constexpr ERaceHabit Habits[] = {ERaceHabit::Chaser,   ERaceHabit::Attacker, ERaceHabit::Sprinter,
		                                        ERaceHabit::Sitter,   ERaceHabit::Clinger,  ERaceHabit::Attacker,
		                                        ERaceHabit::Sprinter, ERaceHabit::Chaser,   ERaceHabit::Sitter,
		                                        ERaceHabit::Attacker, ERaceHabit::Clinger,  ERaceHabit::Chaser};
		static_assert(std::size(Habits) == std::size(Names));
		std::vector<int32_t> Slots;
		for (int32_t S = 0; S < Total; ++S)
		{
			if (S != PlayerSlot)
			{
				Slots.push_back(S);
			}
		}
		for (size_t S = Slots.size() - 1; S > 0; --S)
		{
			std::swap(Slots[S], Slots[static_cast<size_t>(Roll() * static_cast<double>(S + 1))]);
		}
		for (int32_t I = 0; I < Cfg.Field; ++I)
		{
			Racers.push_back(MakeRacer(Names[I], Habits[I]));
			SeatAt(Racers.back(), Slots[I]);
			FPacerRider R;
			R.CrankTurns = std::fmod(static_cast<float>(I) * 0.37f, 1.f);
			R.Cadence = 0.f;
			R.JerseyIdx = I;
			Riders.push_back(R);
		}
		FRacer Me;
		Me.Name = "You";
		Me.bPlayer = true;
		Me.FtpW = Cfg.Wkg * Cfg.RiderKg;
		SeatAt(Me, PlayerSlot);
		Racers.push_back(Me);
		LastPlayerCm = StartDistCm;
		Rank();
		Show(PlayerLaneCm);
	}

	// Call before the player's own step, as FPacerGroup::Step. Feel is their Climb difficulty.
	template <typename GradeFn>
	void Step(double Dt, double PlayerDistCm, float PlayerLaneCm, double PlayerWatts, double PlayerSpeed,
	          GradeFn&& GradeAtCm, double Feel = 1.0)
	{
		if (Riders.empty() || Dt <= 0.0)
		{
			return;
		}
		FRacer& Me = Racers.back();
		Me.PosM += TrackDeltaM(PlayerDistCm, LastPlayerCm, TrackCm, true);
		LastPlayerCm = PlayerDistCm;
		Me.Speed = PlayerSpeed;
		Me.Watts = PlayerWatts;
		if (!bGone)
		{
			if (PlayerWatts < 10.0)
			{
				Show(PlayerLaneCm);
				return;
			}
			bGone = true;
			for (FRacer& R : Racers)
			{
				R.Speed = PlayerSpeed; // a rolling start if they are rolling
			}
			Note(ERaceEvent::Start, PlayerIdx());
		}
		Clock += Dt;
		for (FRacer& R : Racers)
		{
			R.MoodS += Dt;
			R.RestedS += Dt;
			R.ColumnS += Dt;
			R.ClearS += Dt;
		}
		ThinkS -= Dt;
		if (ThinkS <= 0.0)
		{
			ThinkS += ThinkEveryS;
			Think(GradeAtCm);
		}

		const double Before = Me.PosM;
		for (size_t I = 0; I + 1 < Racers.size(); ++I)
		{
			Move(static_cast<int32_t>(I), Dt, GradeAtCm, Feel);
		}
		for (size_t I = 0; I + 1 < Racers.size(); ++I)
		{
			Steer(static_cast<int32_t>(I), Dt);
		}
		// The player crossed the line in their own last step, so theirs is timed from now.
		if (!Me.Finished() && Before >= LengthM())
		{
			Me.FinishS = Clock - Dt - (Before - LengthM()) / std::max(Me.Speed, 0.5);
		}
		Finishes();
		Rank();
		Show(PlayerLaneCm);

		const double RefW = ClearWatts(WheelAheadOfPlayer(), GradeAtCm(PlayerDistCm), Feel);
		Line.Step(Riders, RefW, Dt, TrackCm, true, PlayerDistCm, PlayerLaneCm, PlayerWatts,
		          {ColumnClear(PlayerIdx(), Passing), ColumnClear(PlayerIdx(), Home), true, -1.0});
		Me.Draft = Line.Draft();
		const float Out = FPlayerLine::Outward(PlayerLaneCm);
		Me.OffCm = Out * Line.OffsetCm();
		Me.Column = Line.Passing() ? Passing : Home;
	}

	// A note in words, for the log.
	std::string Said(const FRaceNote& E) const
	{
		const char* Who = Racers[E.Rider].Name;
		const char* Other = E.Other >= 0 ? Racers[E.Other].Name : "";
		char B[160];
		switch (E.What)
		{
		case ERaceEvent::Start: return "They're off";
		case ERaceEvent::Lead: std::snprintf(B, sizeof B, "%s takes the front from %s", Who, Other); break;
		case ERaceEvent::Attack: std::snprintf(B, sizeof B, "%s ATTACKS", Who); break;
		case ERaceEvent::Bridge: std::snprintf(B, sizeof B, "%s bridges across to %s", Who, Other); break;
		case ERaceEvent::Caught: std::snprintf(B, sizeof B, "%s is caught", Who); break;
		case ERaceEvent::Dropped: std::snprintf(B, sizeof B, "%s is dropped", Who); break;
		case ERaceEvent::Rejoin: std::snprintf(B, sizeof B, "%s gets back on", Who); break;
		case ERaceEvent::Lap: std::snprintf(B, sizeof B, "--- lap %d, %s leads ---", E.N, Who); break;
		case ERaceEvent::Bell: std::snprintf(B, sizeof B, "--- BELL: last lap, %s leads ---", Who); break;
		case ERaceEvent::Sprint: std::snprintf(B, sizeof B, "%s opens the sprint, %d m to go", Who, E.N); break;
		case ERaceEvent::Finish: std::snprintf(B, sizeof B, "%2d. %s", E.N, Who); break;
		case ERaceEvent::Over: return "All in";
		}
		return B;
	}

	static const char* HabitName(ERaceHabit H)
	{
		static constexpr const char* Said[] = {"sprinter", "attacker", "chaser", "sitter", "clinger"};
		return Said[static_cast<int32_t>(H)];
	}

private:
	static constexpr double ThinkEveryS = 0.2;
	static constexpr double SitMost = 1.3; // x FTP, to stay on a wheel
	static constexpr double SetOffS = 8.0; // everyone pushes off the grid for this long
	static constexpr double BlownBelow = 0.03, BackAbove = 0.15; // shares of JouleMax
	static constexpr const char* Names[] = {"Dynamo", "Ratchet", "Bolt",   "Cog",   "Gasket", "Piston",
	                                        "Sprocket", "Rivet", "Gimbal", "Servo", "Widget", "Flux"};

	// ---- Chance: splitmix64, the same on every machine --------------------------------------------
	double Roll()
	{
		uint64_t Z = (Rng += 0x9E3779B97F4A7C15ull);
		Z = (Z ^ (Z >> 30)) * 0xBF58476D1CE4E5B9ull;
		Z = (Z ^ (Z >> 27)) * 0x94D049BB133111EBull;
		return static_cast<double>((Z ^ (Z >> 31)) >> 11) * 0x1.0p-53;
	}
	double Between(double Lo, double Hi) { return Lo + (Hi - Lo) * Roll(); }
	// True on average once in Seconds, asked at every Think.
	bool Every(double Seconds) { return Roll() < ThinkEveryS / Seconds; }

	// ---- The field --------------------------------------------------------------------------------
	FRacer MakeRacer(const char* Name, ERaceHabit Habit)
	{
		// By habit: the FTP and the sprint as multiples, the store in J/kg, the sprint's start.
		struct FTraits
		{
			double FtpLo, FtpHi, PeakLo, PeakHi, StoreLo, StoreHi, SprintLo, SprintHi;
		};
		static constexpr FTraits Traits[] = {
		    {0.96, 1.04, 4.1, 4.8, 220.0, 260.0, 180.0, 250.0}, // Sprinter
		    {0.98, 1.07, 3.2, 3.8, 230.0, 280.0, 260.0, 420.0}, // Attacker
		    {1.00, 1.09, 2.9, 3.5, 190.0, 230.0, 280.0, 450.0}, // Chaser
		    {0.94, 1.02, 3.0, 3.8, 190.0, 240.0, 180.0, 300.0}, // Sitter
		    {0.80, 0.88, 2.8, 3.4, 170.0, 210.0, 180.0, 300.0}, // Clinger
		};
		const FTraits& T = Traits[static_cast<int32_t>(Habit)];
		FRacer R;
		R.Name = Name;
		R.Habit = Habit;
		R.FtpW = Cfg.Wkg * Cfg.RiderKg * Between(T.FtpLo, T.FtpHi);
		R.PeakW = R.FtpW * Between(T.PeakLo, T.PeakHi);
		R.JouleMax = Cfg.RiderKg * Between(T.StoreLo, T.StoreHi);
		R.Joules = R.JouleMax;
		R.SprintFromM = Between(T.SprintLo, T.SprintHi);
		return R;
	}

	static void SeatAt(FRacer& R, int32_t Slot)
	{
		R.PosM = -0.5 - (Slot / 2) * RowM;
		R.Column = 1 + Slot % 2;
		R.OffCm = ColumnCm[R.Column];
	}

	double MaxPower(const FRacer& R) const
	{
		return R.bBlown ? 0.85 * R.FtpW : std::min(R.PeakW, R.FtpW + R.Joules / 8.0);
	}

	// Behind a wheel that allows Cap: braked firmly from the speed they had, so that no push off the
	// line or surge, however hard, rides into it.
	static double Held(double Cap, double Was, double Next, double Dt)
	{
		return Cap < Next ? std::max(Cap, std::min(Was, Next) - 3.0 * Dt) : Next;
	}

	// ---- Who is where -----------------------------------------------------------------------------
	// Metres J is ahead of I on the road, whatever lap either is on.
	double AheadM(int32_t I, int32_t J) const
	{
		const double Half = 0.5 * LapM;
		double D = std::fmod(Racers[J].PosM - Racers[I].PosM, LapM);
		D = D > Half ? D - LapM : D < -Half ? D + LapM : D;
		return D;
	}

	// How far J is, sideways, from the strip between Lo and Hi: 0 within it. A rider changing
	// column is in both and all between.
	float SideCm(int32_t J, float Lo, float Hi) const
	{
		const float To = ColumnCm[Racers[J].Column], At = Racers[J].OffCm;
		return std::max({0.f, std::min(To, At) - Hi, Lo - std::max(To, At)});
	}
	float SideCm(int32_t I, int32_t J) const
	{
		const float To = ColumnCm[Racers[I].Column], At = Racers[I].OffCm;
		return SideCm(J, std::min(To, At), std::max(To, At));
	}

	// Room for I to go across to a column: nobody alongside, or about to be, anywhere on the way.
	bool ColumnClear(int32_t I, int32_t To) const
	{
		const float Goal = ColumnCm[To], At = Racers[I].OffCm;
		for (int32_t J = 0; J < static_cast<int32_t>(Racers.size()); ++J)
		{
			if (J == I || SideCm(J, std::min(Goal, At), std::max(Goal, At)) >= ShouldersCm)
			{
				continue;
			}
			const double Ahead = AheadM(I, J);
			const double Closing = Racers[I].Speed - Racers[J].Speed;
			// The player may put the power down at any moment, so they are left more.
			const double Room = BikeM + (Racers[J].bPlayer ? 1.2 : 0.5);
			if (Ahead > -(Room + 1.2 * std::max(-Closing, 0.0)) &&
			    Ahead < BikeM + 0.4 + 1.2 * std::max(Closing, 0.0))
			{
				return false;
			}
		}
		return true;
	}

	// Metres of clear road ahead of I in a column.
	double RoadAhead(int32_t I, int32_t In, int32_t But = -1) const
	{
		double Best = 60.0;
		for (int32_t J = 0; J < static_cast<int32_t>(Racers.size()); ++J)
		{
			const double Ahead = J == I ? -1.0 : AheadM(I, J);
			if (J != But && Ahead > 0.0 && SideCm(J, ColumnCm[In], ColumnCm[In]) < FPlayerLine::InLineCm)
			{
				Best = std::min(Best, Ahead);
			}
		}
		return Best;
	}

	static bool Tucked(int32_t Column) { return Column == 1 || Column == Home; }

	void Rank()
	{
		Order.clear();
		for (int32_t I = 0; I < static_cast<int32_t>(Racers.size()); ++I)
		{
			if (!Racers[I].Finished())
			{
				Order.push_back(I);
			}
		}
		std::stable_sort(Order.begin(), Order.end(),
		                 [this](int32_t A, int32_t B) { return Racers[A].PosM > Racers[B].PosM; });
		RankOf.assign(Racers.size(), 0);
		GroupOf.assign(Racers.size(), -1);
		GroupFirst.clear();
		GroupSize.clear();
		for (size_t R = 0; R < Order.size(); ++R)
		{
			if (R == 0 || Racers[Order[R - 1]].PosM - Racers[Order[R]].PosM > GroupGapM)
			{
				GroupFirst.push_back(static_cast<int32_t>(R));
				GroupSize.push_back(0);
			}
			RankOf[Order[R]] = static_cast<int32_t>(R);
			GroupOf[Order[R]] = static_cast<int32_t>(GroupSize.size()) - 1;
			++GroupSize.back();
		}
		// The main group: the largest, the first of equals.
		Main = GroupSize.empty()
		           ? -1
		           : static_cast<int32_t>(std::max_element(GroupSize.begin(), GroupSize.end()) - GroupSize.begin());
	}
	int32_t InGroup(int32_t I) const { return RankOf[I] - GroupFirst[GroupOf[I]]; } // 0 on its front
	int32_t FrontOf(int32_t Group) const { return Order[GroupFirst[Group]]; }
	int32_t LastOf(int32_t Group) const { return Order[GroupFirst[Group] + GroupSize[Group] - 1]; }

	// ---- Deciding ---------------------------------------------------------------------------------
	void Set(FRacer& R, ERaceMood Mood, double ForS = 1e9)
	{
		R.Mood = Mood;
		R.MoodS = 0.0;
		R.MoodEndS = ForS;
		if (Mood != ERaceMood::Chase)
		{
			R.Target = -1;
		}
	}
	void After(FRacer& R, int32_t Target, double ForS)
	{
		Set(R, ERaceMood::Chase, ForS);
		R.Target = Target;
		R.ChasedM = Racers[Target].PosM - R.PosM;
	}

	void Note(ERaceEvent What, int32_t Rider, int32_t Other = -1, int32_t N = 0)
	{
		Story.push_back({Clock, What, Rider, Other, N});
	}

	// How long this rider will sit on the front before handing over.
	double PullS(const FRacer& R)
	{
		switch (R.Habit)
		{
		case ERaceHabit::Chaser: return Between(25.0, 55.0);
		case ERaceHabit::Attacker: return Between(15.0, 35.0);
		default: return Between(10.0, 22.0);
		}
	}

	template <typename GradeFn>
	void Think(GradeFn&& GradeAtCm)
	{
		if (Order.empty())
		{
			return;
		}
		// The race's own temper: the pace on the front goes up and down by it.
		if (Clock >= TemperEndS)
		{
			Temper = Between(0.84, 1.02);
			TemperEndS = Clock + Between(30.0, 90.0);
		}
		if (Placed == 0)
		{
			WatchLead();
			WatchForAttacks();
			WatchMain();
		}
		for (const int32_t I : std::vector<int32_t>(Order))
		{
			if (!Racers[I].bPlayer)
			{
				Decide(I, GradeAtCm);
			}
		}
	}

	void WatchLead()
	{
		const int32_t First = Order[0];
		LeadS = First == Foremost ? LeadS + ThinkEveryS : 0.0;
		Foremost = First;
		if (LeadS >= 4.0 && First != Leader)
		{
			if (Leader >= 0)
			{
				Note(ERaceEvent::Lead, First, Leader);
			}
			Leader = First;
		}
		if (Racers[First].PosM >= 0.0 && Lap(First) > LapsCalled)
		{
			LapsCalled = Lap(First);
			if (LapsCalled > 1 || Cfg.Laps == 1)
			{
				Note(LapsCalled == Cfg.Laps ? ERaceEvent::Bell : ERaceEvent::Lap, First, -1, LapsCalled);
			}
		}
	}

	// A rider who opens a gap on the group they led is going clear: those behind may answer.
	void WatchForAttacks()
	{
		for (size_t G = 0; G < GroupSize.size(); ++G)
		{
			// The gap can be inside a group (just opening) or already have split it.
			for (int32_t R = GroupFirst[G]; R < GroupFirst[G] + GroupSize[G]; ++R)
			{
				if (R + 1 >= static_cast<int32_t>(Order.size()) || (R != GroupFirst[G] && R != GroupFirst[G] + 1))
				{
					continue;
				}
				FRacer& Up = Racers[Order[R]];
				const FRacer& Next = Racers[Order[R + 1]];
				const double Gap = Up.PosM - Next.PosM;
				const bool bMeant = Up.bPlayer || Up.Mood == ERaceMood::Attack || Up.Mood == ERaceMood::Chase;
				const size_t Third = static_cast<size_t>(R) + 3; // two more close behind Next: a group is left
				const bool bGroup = Third < Order.size() && Next.PosM - Racers[Order[Third]].PosM < 25.0;
				if (!bMeant || !bGroup || Up.ClearS < 25.0 || Clock < 30.0 || Gap < 5.0 || Gap > 25.0 || Up.Speed < Next.Speed + 0.6 ||
				    Up.Mood == ERaceMood::Sprint || Next.bBlown)
				{
					continue;
				}
				Up.ClearS = 0.0;
				Up.bClear = true;
				Up.bAway = false;
				Note(ERaceEvent::Attack, Order[R]);
				for (int32_t Q = R + 1; Q < static_cast<int32_t>(Order.size()); ++Q)
				{
					FRacer& Who = Racers[Order[Q]];
					if (Up.PosM - Who.PosM > 40.0 || Who.bPlayer)
					{
						continue;
					}
					static constexpr double Answers[] = {0.25, 0.45, 0.55, 0.12, 0.0};
					if (Who.Fresh() > 0.35 && Roll() < Answers[static_cast<int32_t>(Who.Habit)])
					{
						Who.WakeS = Clock + Between(0.4, 3.0);
						Who.WakeFor = Order[R];
					}
				}
			}
		}
	}

	void WatchMain()
	{
		for (const int32_t I : Order)
		{
			FRacer& R = Racers[I];
			const int32_t G = GroupOf[I];
			R.bAway = R.bAway || (R.bClear && G < Main);
			// A move that half the race is in is the race, and settles down.
			if (R.bClear && G == 0 && R.ClearS > 20.0 && GroupSize[G] >= 4 && G == Main)
			{
				R.bClear = false;
			}
			if (R.bClear && R.ClearS > 6.0)
			{
				// Back in a group that isn't of their own making: whoever is with them that was not clear.
				bool bBack = false;
				for (int32_t Q = GroupFirst[G]; Q < GroupFirst[G] + GroupSize[G]; ++Q)
				{
					bBack = bBack || (G == Main && !Racers[Order[Q]].bClear && GroupSize[G] >= 3);
				}
				if (bBack)
				{
					R.bClear = false;
					if (R.bAway)
					{
						Note(ERaceEvent::Caught, I);
					}
				}
			}
			if (G == Main && GroupSize[G] >= 3)
			{
				R.InMainS += ThinkEveryS;
				if (R.bDropped && R.InMainS > 5.0)
				{
					R.bDropped = false;
					Note(ERaceEvent::Rejoin, I);
				}
				continue;
			}
			// Off the back, not in the half of a bunch that has split.
			const bool bBehind = G > Main && GroupSize[Main] >= 3 && GroupSize[G] * 2 <= GroupSize[Main];
			if (bBehind && !R.bDropped && R.InMainS > 10.0 && Racers[LastOf(Main)].PosM - R.PosM > 30.0)
			{
				R.bDropped = true;
				R.bClear = false;
				Note(ERaceEvent::Dropped, I);
			}
			if (!bBehind || R.bDropped)
			{
				R.InMainS = 0.0;
			}
		}
	}

	template <typename GradeFn>
	void Decide(int32_t I, GradeFn&& GradeAtCm)
	{
		FRacer& R = Racers[I];
		const int32_t G = GroupOf[I], Place = InGroup(I), Size = GroupSize[G];
		const double ToGo = ToGoM(I);
		const double Grade = GradeAtCm(LineCm + R.PosM * 100.0);
		const bool bLate = ToGo < 1500.0;

		// The sprint: at their own distance, or sooner when someone near has opened theirs.
		if (R.Mood == ERaceMood::Sprint)
		{
			return;
		}
		bool bOpened = false, bCompany = false;
		for (const int32_t J : Order)
		{
			const double Off = std::abs(Racers[J].PosM - R.PosM);
			bCompany = bCompany || (J != I && Off < 40.0);
			bOpened = bOpened || (J != I && Off < 12.0 && Racers[J].Mood == ERaceMood::Sprint);
		}
		if (bCompany && (ToGo < R.SprintFromM || (bOpened && ToGo < R.SprintFromM * 1.35)))
		{
			Set(R, ERaceMood::Sprint);
			if (!bSprintCalled)
			{
				bSprintCalled = true;
				Note(ERaceEvent::Sprint, I, -1, static_cast<int32_t>(ToGo));
			}
			return;
		}

		// Someone has gone, and this rider has made up their mind to go too.
		if (R.WakeS >= 0.0 && Clock >= R.WakeS)
		{
			const FRacer& Gone = Racers[R.WakeFor];
			if (!Gone.Finished() && !R.bBlown && Gone.PosM - R.PosM > 3.0 && Gone.PosM - R.PosM < 45.0)
			{
				After(R, R.WakeFor, 45.0);
			}
			R.WakeS = -1.0;
		}

		switch (R.Mood)
		{
		case ERaceMood::Chase:
		{
			const FRacer& T = Racers[R.Target];
			const double Gap = T.PosM - R.PosM;
			if (Gap < 4.0)
			{
				// Across from one group to another, not merely up to the front of their own.
				if (R.ChasedM > GroupGapM)
				{
					Note(ERaceEvent::Bridge, I, R.Target);
				}
				R.RestedS = 0.0;
				Set(R, ERaceMood::Sit);
			}
			else if (R.MoodS > R.MoodEndS || R.Fresh() < 0.15 || T.Finished() || Gap > 160.0)
			{
				R.RestedS = 0.0;
				Set(R, ERaceMood::Sit);
			}
			return;
		}
		case ERaceMood::Attack:
			if (R.MoodS > R.MoodEndS || R.Fresh() < 0.2)
			{
				R.RestedS = 0.0;
				Set(R, Place == 0 ? ERaceMood::Pull : ERaceMood::Sit, PullS(R));
			}
			return;
		default: break;
		}

		if (MayAttack(I, Grade))
		{
			Set(R, ERaceMood::Attack, Between(18.0, 40.0));
			R.RestedS = 0.0;
			return;
		}
		if (MayBridge(I))
		{
			After(R, LastOf(G - 1), 90.0);
			R.RestedS = 0.0;
			return;
		}

		switch (R.Mood)
		{
		case ERaceMood::Pull:
			if (Place != 0)
			{
				Set(R, ERaceMood::Sit);
			}
			else if (R.MoodS > R.MoodEndS && Size > 1 && !bLate)
			{
				Set(R, ERaceMood::Ease, 25.0);
			}
			break;
		case ERaceMood::Ease:
			// Back in once a few are past, or at the tail.
			if (Place >= std::min(Size - 1, EaseTo(R)) || R.MoodS > R.MoodEndS)
			{
				Set(R, ERaceMood::Sit);
			}
			break;
		case ERaceMood::MoveUp:
			if (Place <= WantPlace(R, bLate) || R.MoodS > R.MoodEndS || R.Fresh() < 0.35)
			{
				Set(R, Place == 0 ? ERaceMood::Pull : ERaceMood::Sit, PullS(R));
			}
			break;
		case ERaceMood::Sit:
			if (Place == 0)
			{
				Set(R, ERaceMood::Pull, PullS(R));
			}
			else if (R.Fresh() > 0.5 && Size > 2)
			{
				// Those who like the front come up when it has gone soft; the others when they have
				// slid too far back for what is coming.
				const FRacer& Front = Racers[FrontOf(G)];
				const bool bSoft = Front.Watts < 0.93 * R.FtpW && Grade > -0.01;
				const bool bWorks = R.Habit == ERaceHabit::Chaser || (R.Habit == ERaceHabit::Attacker && G > 0);
				// With the race going away up the road, anyone who can will take a turn.
				const bool bLosing = G > 0 && R.Habit != ERaceHabit::Clinger && Front.MoodS > 15.0 &&
				                     Racers[LastOf(G - 1)].Speed > Front.Speed - 0.1;
				if ((bWorks && bSoft && Every(8.0)) || (bLosing && Every(15.0)) ||
				    (Place > WantPlace(R, bLate) && Every(bLate ? 6.0 : 45.0)))
				{
					Set(R, ERaceMood::MoveUp, 20.0);
				}
			}
			break;
		default: break;
		}
	}

	static int32_t EaseTo(const FRacer& R) { return R.Habit == ERaceHabit::Chaser ? 2 : 4; }

	// How far back in the group they are happy to be.
	static int32_t WantPlace(const FRacer& R, bool bLate)
	{
		static constexpr int32_t Early[] = {6, 4, 2, 7, 9}, Late[] = {2, 3, 1, 3, 5};
		return (bLate ? Late : Early)[static_cast<int32_t>(R.Habit)];
	}

	bool MayAttack(int32_t I, double Grade)
	{
		const FRacer& R = Racers[I];
		const double Done = R.PosM / LengthM(), ToGo = ToGoM(I);
		if (R.Habit != ERaceHabit::Attacker || R.bDropped || Clock < 45.0 || Done < 0.06 || ToGo < 600.0 ||
		    R.Fresh() < 0.45 || R.RestedS < 60.0 || GroupSize[GroupOf[I]] < 3 || InGroup(I) > 6)
		{
			return false;
		}
		// Oftener uphill and near the end; as often in a short race as a long one.
		const double RaceS = std::clamp(LengthM() / 8.0, 300.0, 3600.0);
		double Mean = RaceS / 8.0;
		Mean *= Grade > 0.025 ? 0.35 : 1.0;
		Mean *= ToGo < 3000.0 ? 0.5 : 1.0;
		return Every(Mean);
	}

	// Across to the group in front on their own legs, when it is near enough for what they have left.
	bool MayBridge(int32_t I)
	{
		const FRacer& R = Racers[I];
		const int32_t G = GroupOf[I];
		if (G == 0 || (R.Habit != ERaceHabit::Attacker && R.Habit != ERaceHabit::Chaser) || R.Fresh() < 0.6 ||
		    R.RestedS < 30.0 || InGroup(I) > 4 || ToGoM(I) < 500.0)
		{
			return false;
		}
		const double Gap = Racers[LastOf(G - 1)].PosM - R.PosM;
		return Gap < 90.0 && Every(20.0);
	}

	// ---- Riding -----------------------------------------------------------------------------------
	// The power on the front of a group, as a share of FTP.
	double Tempo(int32_t I) const
	{
		const FRacer& R = Racers[I];
		static constexpr double Pulls[] = {0.88, 0.96, 1.03, 0.88, 0.94};
		double T = Pulls[static_cast<int32_t>(R.Habit)] * Temper;
		const int32_t G = GroupOf[I];
		if (Clock < 20.0)
		{
			return Clock < 4.0 ? 1.8 : 1.1; // off the line together
		}
		if (R.bClear)
		{
			T = 1.05; // away: all they can hold
		}
		else if (G > 0 && !R.bDropped)
		{
			// Something is up the road. The strong ride after it while they have it in them.
			const double Gap = Racers[LastOf(G - 1)].PosM - R.PosM;
			if (R.Habit == ERaceHabit::Chaser && R.Fresh() > 0.3 && Gap < 300.0)
			{
				T = 1.12;
			}
			else
			{
				T = std::max(T, R.Fresh() > 0.4 && Gap < 300.0 ? 1.05 : 0.97);
			}
		}
		else if (R.bDropped)
		{
			const bool bNear = G > 0 && Racers[LastOf(G - 1)].PosM - R.PosM < 50.0;
			T = bNear && R.Fresh() > 0.3 ? 1.15 : 0.95;
		}
		// Winding up for the finish.
		const double ToGo = ToGoM(I);
		if (ToGo < 1500.0 && !R.bDropped)
		{
			T = std::max(T, 0.98) + 0.14 * (1.0 - ToGo / 1500.0);
		}
		return T;
	}

	FRider Bike(double Draft) const
	{
		FRider B;
		B.MassKg = Cfg.RiderKg + Cfg.BikeKg;
		B.CdA *= 1.0 - Draft;
		return B;
	}

	// The power for a speed and an acceleration on a slope.
	double PowerFor(double Speed, double Accel, double Grade, double Feel, double Draft) const
	{
		const FRider B = Bike(Draft);
		const double Push = Resistance(B, Speed, FeltGrade(Grade, Feel)) + (B.MassKg + B.WheelMassKg) * Accel;
		return std::max(Push * std::max(Speed, 1.0) / B.Drivetrain, 0.0);
	}
	double ClearWatts(double Speed, double Grade, double Feel) const
	{
		return Speed > 0.0 ? std::max(PowerFor(Speed, 0.0, Grade, Feel, 0.0), 60.0) : 60.0;
	}

	// The speed of the wheel in the player's line that they are behind or going round; 0 for none.
	double WheelAheadOfPlayer() const
	{
		const int32_t Me = PlayerIdx();
		double Near = FPlayerLine::ReachM, Speed = 0.0;
		for (int32_t J = 0; J < Me; ++J)
		{
			const double D = AheadM(Me, J);
			if (std::abs(Racers[J].OffCm) < FPlayerLine::InLineCm && D > -FPlayerLine::PassGapM && D < Near)
			{
				Near = D;
				Speed = Racers[J].Speed;
			}
		}
		return Speed;
	}

	// The rider to sit behind: the next one up the group who is holding the pace.
	int32_t WheelFor(int32_t I) const
	{
		const int32_t First = GroupFirst[GroupOf[I]];
		int32_t Any = -1;
		for (int32_t R = RankOf[I] - 1; R >= First; --R)
		{
			const FRacer& W = Racers[Order[R]];
			Any = Any < 0 && W.Mood != ERaceMood::Ease ? Order[R] : Any;
			const bool bLosing = R > First && Racers[Order[R - 1]].PosM - W.PosM > 4.5 &&
			                     W.Speed < Racers[Order[R - 1]].Speed;
			if (W.Mood != ERaceMood::Ease && !W.bBlown && !bLosing && (Tucked(W.Column) || R == First))
			{
				return Order[R];
			}
		}
		return Any;
	}

	// The power that brings I up to, or keeps it, Gap metres behind J.
	double Follow(int32_t I, int32_t J, double Gap, double Grade, double Feel) const
	{
		const FRacer& R = Racers[I];
		const double Err = Racers[J].PosM - R.PosM - Gap;
		const double Want = Racers[J].Speed + std::clamp(0.5 * Err, -1.5, 1.8);
		return PowerFor(R.Speed, std::clamp((Want - R.Speed) / 0.8, -1.0, 1.2), Grade, Feel, R.Draft);
	}

	double WantWatts(int32_t I, double Grade, double Feel) const
	{
		const FRacer& R = Racers[I];
		if (R.Finished())
		{
			return 0.5 * R.FtpW;
		}
		const double Climb = Grade > 0.02 ? 1.08 : Grade < -0.02 ? 0.85 : 1.0;
		const double Front = Tempo(I) * Climb * R.FtpW;
		switch (R.Mood)
		{
		case ERaceMood::Sprint: return R.PeakW;
		case ERaceMood::Attack: return (R.MoodS < 12.0 ? 1.95 : 1.3) * R.FtpW;
		case ERaceMood::Chase:
		{
			const double Gap = Racers[R.Target].PosM - R.PosM;
			const double Hard = (R.MoodS < 15.0 ? 1.7 : 1.35) * R.FtpW;
			return Gap < 8.0 ? std::min(Hard, Follow(I, R.Target, FPlayerLine::HoldGapM, Grade, Feel)) : Hard;
		}
		case ERaceMood::MoveUp:
		{
			// Past the others at a walking pace more than theirs, not in a rush.
			const double Pace = Racers[FrontOf(GroupOf[I])].Speed + 1.0;
			return std::min(1.6 * R.FtpW,
			                PowerFor(R.Speed, std::clamp((Pace - R.Speed) / 0.8, -1.0, 1.0), Grade, Feel, R.Draft));
		}
		case ERaceMood::Ease:
		{
			// The pace of whoever has taken over; until someone has, just soft.
			const int32_t Puller = FrontOf(GroupOf[I]);
			if (Puller == I || Racers[Puller].Mood == ERaceMood::Ease)
			{
				return 0.6 * R.FtpW;
			}
			const double Pace = Racers[Puller].Speed - (Tucked(R.Column) ? 0.0 : 0.8);
			return std::min(0.9 * R.FtpW,
			                PowerFor(R.Speed, std::clamp((Pace - R.Speed) / 0.8, -1.0, 1.0), Grade, Feel, R.Draft));
		}
		case ERaceMood::Sit:
			if (const int32_t W = WheelFor(I); W >= 0 && Clock > SetOffS)
			{
				// Right behind them in the same column, or half a length off their wheel in the other.
				double Gap = Racers[W].Column == R.Column ? FPlayerLine::HoldGapM : 1.3;
				Gap += !Tucked(R.Column) && R.ColumnS > 3.0 ? 1.5 : 0.0; // back to where there is room
				// Going with an attack is a decision (WakeFor), not something a wheel does to them.
				const double Most = (R.Fresh() > 0.25 ? SitMost : 1.08) * R.FtpW;
				return std::min(Most, Follow(I, W, Gap, Grade, Feel));
			}
			return Front;
		default: return Front;
		}
	}

	template <typename GradeFn>
	void Move(int32_t I, double Dt, GradeFn&& GradeAtCm, double Feel)
	{
		FRacer& R = Racers[I];
		const double Grade = std::clamp(static_cast<double>(GradeAtCm(LineCm + R.PosM * 100.0)), -0.20, 0.25);

		// Legs: work above FTP comes out of the store, and below it goes back, slower as it fills.
		const double Goal = std::min(WantWatts(I, Grade, Feel), MaxPower(R));
		R.Watts += (Goal - R.Watts) * (1.0 - std::exp(-Dt / 0.35));
		const double Over = R.Watts - R.FtpW;
		R.Joules -= Over > 0.0 ? Over * Dt : Over * (1.0 - R.Fresh()) * Dt;
		R.Joules = std::clamp(R.Joules, 0.0, R.JouleMax);
		R.bBlown = R.Fresh() < (R.bBlown ? BackAbove : BlownBelow);

		// Shelter, and the speed limit behind a wheel: both as the player has them (FPlayerLine::Step).
		double Shelter = 0.0, Cap = 1e9;
		for (int32_t J = 0; J < static_cast<int32_t>(Racers.size()); ++J)
		{
			const double Ahead = J == I ? -1.0 : AheadM(I, J);
			if (Ahead <= 0.0 || Ahead > 20.0)
			{
				continue;
			}
			Shelter = std::max(Shelter, WheelShelter(Ahead, std::abs(Racers[J].OffCm - R.OffCm)));
			if (SideCm(I, J) < FPlayerLine::InLineCm)
			{
				const double Gap = R.Column >= Passing ? FPlayerLine::PassGapM + 0.2 : FPlayerLine::HoldGapM;
				Cap = std::min(Cap, std::max(Racers[J].Speed + 0.5 * (Ahead - Gap), 0.0));
			}
		}
		R.Draft += (Shelter - R.Draft) * (1.0 - std::exp(-Dt * 3.0));
		const double Next = StepFelt(Bike(R.Draft), R.Speed, R.Watts, Grade, Dt, Feel);
		R.Speed = Held(Cap, R.Speed, Next, Dt);
		R.PosM += R.Speed * Dt;
		if (!R.Finished() && R.PosM >= LengthM())
		{
			R.FinishS = Clock - (R.PosM - LengthM()) / std::max(R.Speed, 0.5);
		}

		// Legs still when there is nothing to push.
		FPacerRider& Seen = Riders[I];
		const double Turning = R.Watts < 25.0 ? 0.0 : std::clamp(80.0 - Grade * 120.0 + (R.Watts - R.FtpW) * 0.06, 65.0, 112.0);
		Seen.Cadence += static_cast<float>((Turning - Seen.Cadence) * (1.0 - std::exp(-Dt / 0.6)));
		Seen.CrankTurns = std::fmod(Seen.CrankTurns + static_cast<float>(Dt) * Seen.Cadence / 60.f, 1.f);
	}

	// Which column, and across to it.
	void Steer(int32_t I, double Dt)
	{
		FRacer& R = Racers[I];
		if (!R.Finished() && R.ColumnS > 1.2 && std::abs(R.OffCm - ColumnCm[R.Column]) < 6.f)
		{
			const int32_t To = PickColumn(I);
			if (To != R.Column && ColumnClear(I, To))
			{
				R.Column = To;
				R.ColumnS = 0.0;
			}
		}
		// The player's own spring and sideways speed.
		constexpr float Omega = 2.6f;
		const float Accel = -(Omega * Omega) * (R.OffCm - ColumnCm[R.Column]) - 2.f * Omega * R.OffVel;
		R.OffVel = std::clamp(R.OffVel + Accel * static_cast<float>(Dt), -65.f, 65.f);
		R.OffCm = std::clamp(R.OffCm + R.OffVel * static_cast<float>(Dt), ColumnCm[Columns - 1], ColumnCm[0]);
	}

	int32_t PickColumn(int32_t I) const
	{
		const FRacer& R = Racers[I];
		const int32_t At = R.Column;
		const double Here = RoadAhead(I, At, R.Target);
		const bool bHurry = R.Mood == ERaceMood::Sprint || R.Mood == ERaceMood::Attack ||
		                    R.Mood == ERaceMood::Chase || R.Mood == ERaceMood::MoveUp;
		if (bHurry && Here < 9.0)
		{
			// Held up: the way round with the most road. The player's passing line only if it is much the best.
			int32_t Best = At;
			double Road = Here + 3.0;
			for (int32_t To = 1; To < Columns; ++To)
			{
				const double There = RoadAhead(I, To, R.Target) - (To == Passing ? 6.0 : 0.0);
				if (To != At && There > Road && ColumnClear(I, To))
				{
					Best = To;
					Road = There;
				}
			}
			return Best;
		}
		if (R.Mood == ERaceMood::Ease)
		{
			// Off to the outside, away from those passing, or the far side if that is shut.
			return At == Outside || ColumnClear(I, Outside) ? Outside
			       : At == Home && R.MoodS > 4.0            ? Columns - 1
			                                                 : At;
		}
		if (!Tucked(At))
		{
			// Back in, to whichever side has room, and meanwhile out of the player's way.
			if (bHurry)
			{
				return At;
			}
			const int32_t Near = At == Outside ? 1 : Home, Far = 3 - Near;
			return ColumnClear(I, Near)  ? Near
			       : ColumnClear(I, Far) ? Far
			       : At == Passing       ? Columns - 1
			                             : At;
		}
		// Fill the column with the more room, or go round a wheel that is going backwards.
		if (RoadAhead(I, 3 - At) > Here + 1.5 && Here < 9.0)
		{
			return 3 - At;
		}
		if (R.Mood == ERaceMood::Sit && Here < 6.0 && At == Home)
		{
			const int32_t W = WheelFor(I);
			if (W >= 0 && Racers[W].PosM - R.PosM > Here + 3.0 && RoadAhead(I, Columns - 1) > Here + 3.0)
			{
				return Columns - 1;
			}
		}
		return At;
	}

	void Finishes()
	{
		// In the order they crossed, however many did in this step.
		for (;;)
		{
			int32_t First = -1;
			for (int32_t I = 0; I < static_cast<int32_t>(Racers.size()); ++I)
			{
				const FRacer& R = Racers[I];
				if (!R.Finished() && R.FinishS >= 0.0 && (First < 0 || R.FinishS < Racers[First].FinishS))
				{
					First = I;
				}
			}
			if (First < 0)
			{
				return;
			}
			Racers[First].Place = ++Placed;
			Note(ERaceEvent::Finish, First, -1, Placed);
			if (Over())
			{
				Note(ERaceEvent::Over, First);
			}
		}
	}

	// The robo riders as the pawn draws them.
	void Show(float PlayerLaneCm)
	{
		const float Out = FPlayerLine::Outward(PlayerLaneCm);
		for (size_t I = 0; I < Riders.size(); ++I)
		{
			Riders[I].DistanceCm = WrapTrack(LineCm + Racers[I].PosM * 100.0, TrackCm, true);
			Riders[I].LaneCm = PlayerLaneCm + Out * Racers[I].OffCm;
			Riders[I].Speed = Racers[I].Speed;
			Riders[I].Watts = Racers[I].Watts;
		}
	}

	FRaceConfig Cfg;
	std::vector<FPacerRider> Riders;
	std::vector<FRacer> Racers;
	std::vector<FRaceNote> Story;
	std::vector<int32_t> Order, RankOf, GroupOf, GroupFirst, GroupSize; // Rank()
	FPlayerLine Line;
	int32_t Main = -1;
	uint64_t Rng = 0;
	double TrackCm = 0.0, LapM = 1.0, LineCm = 0.0, LastPlayerCm = 0.0;
	double Clock = 0.0, ThinkS = 0.0;
	double Temper = 1.0, TemperEndS = 0.0;
	int32_t Placed = 0;
	int32_t Leader = -1, Foremost = -1, LapsCalled = 0;
	double LeadS = 0.0;
	bool bGone = false, bSprintCalled = false;
};
} // namespace Veloverse
