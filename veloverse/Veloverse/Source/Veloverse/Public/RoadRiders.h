// A few other cyclists on the road the player is riding: now and then one comes the other way,
// is passed, or comes by from behind. They live in the ride track's own coordinates (metres along
// it, metres right of its centreline), so they follow its bends, height and junctions. Plain C++
// with no engine types, in metres and seconds, tested by tests/road_riders_test.cpp.
#pragma once

#include <algorithm>
#include <cmath>
#include <cstdint>
#include <vector>

namespace Veloverse::RoadRiders
{
// Across the road, in the player's direction of travel; the road is 1.75 m either side.
inline constexpr double SameHomeM = 1.20;      // going the player's way: right of the player's 0.70 line
inline constexpr double OncomingHomeM = -0.95; // coming the other way, on their own right
inline constexpr double EdgeM = 1.55;          // no further out than this to make room
inline constexpr double PathEdgeM = 0.90;      // ... and on a dirt path
inline constexpr double HardEdgeM = 1.72;      // ... unless there is no other way past
inline constexpr double ClearM = 0.80;         // centre to centre, the room a rider gives
inline constexpr double MinSideM = 0.60;       // never nearer than this alongside
inline constexpr double BikeM = 1.90;          // bikes closer than this along the road are alongside
inline constexpr double SideRateMps = 1.0;
inline constexpr double LookS = 4.0;           // how early a rider moves over

// Met by a rider at 30 km/h every one to three minutes: the gap between meetings is drawn evenly.
inline constexpr double GapMinS = 65.0;
inline constexpr double GapMaxS = 170.0;
inline constexpr double PairChance = 0.15;
inline constexpr double OncomingShare = 0.70;
inline constexpr double SlowerShare = 0.15; // the rest come by from behind

// Out of sight: this far along the road and, round bends and switchbacks, in a straight line.
inline constexpr double SpawnAheadM = 360.0;
inline constexpr double SpawnAheadStraightM = 260.0;
inline constexpr double SpawnBehindM = 170.0;
inline constexpr double SpawnBehindStraightM = 130.0;
inline constexpr double DropAheadM = 450.0;
inline constexpr double DropAheadStraightM = 300.0;
inline constexpr double DropBehindM = 220.0;
inline constexpr double DropBehindStraightM = 150.0;
inline constexpr double LostM = 1500.0;   // gone whatever the straight line says
inline constexpr double MinLoopM = 1200.0; // a shorter loop has nowhere out of sight

inline constexpr double MaxSpeedMps = 13.0;
inline constexpr double TeleportM = 40.0; // the player moving this far in a step is a new place
inline constexpr double CadenceMinRpm = 60.0;
inline constexpr double CadenceMaxRpm = 90.0;

inline double UnitHash(uint32_t X)
{
	X ^= X >> 16;
	X *= 0x7feb352dU;
	X ^= X >> 15;
	X *= 0x846ca68bU;
	X ^= X >> 16;
	return static_cast<double>(X) / 4294967296.0;
}

inline double CadenceForId(int Id)
{
	const uint32_t Key = static_cast<uint32_t>(Id) * 0x9e3779b9U + 0x517cc1b7U;
	return CadenceMinRpm + (CadenceMaxRpm - CadenceMinRpm) * UnitHash(Key);
}

inline double CrankPhaseForId(int Id)
{
	const uint32_t Key = static_cast<uint32_t>(Id) * 0x85ebca6bU + 0xc2b2ae35U;
	return UnitHash(Key);
}

struct FRider
{
	int Id = 0;
	uint32_t Seed = 0; // kit, bike and body
	int Dir = 1;       // +1 the player's way, -1 oncoming
	double M = 0.0;    // metres along the track
	double LatM = 0.0; // metres right of the centreline, mirrored where the level rides on the left
	double Speed = 0.0;
	double Cruise = 7.0; // on the flat
	double DistanceM = 0.0;
	double CadenceRpm = 75.0; // deterministic [60, 90] rpm from Id
	double CrankTurns = 0.0;  // crank angle in revolutions [0, 1)
	double TrackLenM = 0.0;
	bool bClosed = true;
	bool bDetached = false; // on a road the player has turned off, ridden on until out of sight
	double DetachedM = 0.0;
};

// Anyone else on the player's road: pacers, the ghost, cars.
struct FOther
{
	double M = 0.0;
	double LatM = 0.0; // right of the centreline, as the track has it
	double Speed = 0.0; // along its own heading
	int Dir = 1;
	double HalfLenM = 0.0; // beyond a bike's
	double HalfWideM = 0.0;
};

struct FView
{
	double TrackLenM = 0.0;
	bool bClosed = true;
	double PlayerM = 0.0;
	double PlayerLatM = 0.7;
	double PlayerSpeed = 0.0;
	double Side = 1.0;      // +1 traffic keeps right, -1 the level rides left of its centreline
	bool bRace = false;
	std::vector<FOther> Others;
};

// Speed up downhill and slow on climbs; Grade is rise over run the way the rider is going.
inline double GradeFactor(double Grade) { return std::clamp(1.0 - 6.0 * Grade, 0.55, 1.5); }

// The bank of a bike at Speed round a bend of Curvature (radians a metre, positive to the right).
inline double LeanDeg(double Speed, double Curvature)
{
	return std::clamp(std::atan(Speed * Speed * Curvature / 9.81) * 57.29577951308232, -20.0, 20.0);
}

inline double Delta(double A, double B, double LenM, bool bClosed)
{
	double D = A - B;
	if (bClosed && LenM > 0.0)
	{
		D = std::remainder(D, LenM);
	}
	return D;
}

class FSimulation
{
public:
	explicit FSimulation(uint32_t InSeed = 1, int InMax = 3) : Seed(InSeed), Max(InMax) { Reset(); }

	const std::vector<FRider>& Riders() const { return All; }
	void SetMax(int InMax) { Max = InMax; }

	void Reset()
	{
		All.clear();
		bPlaced = false;
		NextMeetS = Clock + Range(20.0, 90.0);
		Draw();
	}

	// For captures: one to be passed just ahead, and one coming.
	void Stage(const FView& View, double SlowerAheadM, double OncomingAheadM)
	{
		All.clear();
		Add(View, 1, View.PlayerM + SlowerAheadM, std::max(2.5, View.PlayerSpeed * 0.45), 0.0);
		Add(View, -1, View.PlayerM + OncomingAheadM, 6.5, 0.0);
		LastPlayerM = View.PlayerM;
		bPlaced = true;
		NextMeetS = Clock + 300.0; // nobody else while they are about
	}

	// The player's track changed under them (a turn, a continued route). NewM(Rider, Out) says
	// where a rider is on the new one; one that isn't on it stays on the old road, detached.
	template <class FFind> void Retrack(double LenM, bool bClosed, FFind&& NewM)
	{
		for (FRider& R : All)
		{
			double At = 0.0;
			if (!R.bDetached && NewM(R, At))
			{
				R.M = At;
				R.TrackLenM = LenM;
				R.bClosed = bClosed;
			}
			else
			{
				R.bDetached = true;
			}
		}
		bPlaced = false;
	}

	// Road.Grade(Rider, M) is rise over run along its track; Road.Straight(Rider, M) the straight
	// line from the player to that point; Road.Edge(Rider, M) how far from the centreline there
	// is path to ride on (EdgeM on a road, less on a path). A detached rider's are asked of the
	// road it is on.
	template <class FRoad> void Step(double Dt, const FView& View, FRoad&& Road)
	{
		if (View.bRace)
		{
			if (!All.empty() || bPlaced)
			{
				Reset();
			}
			return;
		}
		if (bPlaced && std::abs(Delta(View.PlayerM, LastPlayerM, View.TrackLenM, View.bClosed)) > TeleportM)
		{
			Reset();
		}
		bPlaced = true;
		LastPlayerM = View.PlayerM;
		while (Dt > 1e-9)
		{
			const double H = std::min(Dt, 0.05);
			Dt -= H;
			Clock += H;
			Move(H, View, Road);
		}
		Drop(View, Road);
		Spawn(View, Road);
	}

private:
	std::vector<FRider> All;
	uint32_t Seed = 1;
	uint32_t Draws = 0;
	int Max = 3;
	int NextId = 1;
	double Clock = 0.0;
	double NextMeetS = 0.0;
	double LastPlayerM = 0.0;
	double RetryS = 0.0;
	bool bPlaced = false;
	double KindDraw = 0.0;
	double SpeedDraw = 0.0;
	bool bPair = false;

	double Random() { return UnitHash(Seed + 0x9e3779b9U * ++Draws); }
	double Range(double A, double B) { return A + (B - A) * Random(); }

	void Draw()
	{
		KindDraw = Random();
		SpeedDraw = Random();
		bPair = Random() < PairChance;
	}

	bool Add(const FView& View, int Dir, double M, double Cruise, double Grade)
	{
		if (View.bClosed)
		{
			M = std::fmod(M, View.TrackLenM);
			M += M < 0.0 ? View.TrackLenM : 0.0;
		}
		else if (M < 0.0 || M > View.TrackLenM)
		{
			return false;
		}
		FRider R;
		R.Id = NextId++;
		R.Seed = static_cast<uint32_t>(Random() * 1000000.0);
		R.Dir = Dir;
		R.M = M;
		R.LatM = Dir > 0 ? SameHomeM : OncomingHomeM;
		R.Cruise = Cruise;
		R.Speed = std::min(MaxSpeedMps, Cruise * GradeFactor(Grade));
		R.CadenceRpm = CadenceForId(R.Id);
		R.CrankTurns = CrankPhaseForId(R.Id);
		R.TrackLenM = View.TrackLenM;
		R.bClosed = View.bClosed;
		All.push_back(R);
		return true;
	}

	template <class FRoad> void Spawn(const FView& View, FRoad& Road)
	{
		if (View.TrackLenM < MinLoopM || Clock < RetryS)
		{
			return;
		}
		// Long overdue (the riders there are allowed were all busy): start the wait afresh.
		if (Clock > NextMeetS + 60.0)
		{
			NextMeetS = Clock + Range(30.0, 120.0);
		}
		const double Vp = std::max(View.PlayerSpeed, 0.0);
		int Kind = KindDraw < OncomingShare ? 0 : (KindDraw < OncomingShare + SlowerShare ? 1 : 2);
		// Nobody is passed by a player dawdling, nor comes past one flying downhill or one not yet
		// under way, whose speed says nothing about whether they will be caught.
		if ((Kind == 1 && Vp < 6.0) || (Kind == 2 && (Vp < 3.0 || Vp > 9.5)))
		{
			Kind = 0;
		}
		double Speed = 0.0, Travel = 0.0;
		if (Kind == 0)
		{
			Speed = 5.5 + 3.0 * SpeedDraw;
			Travel = SpawnAheadM / (Vp + Speed);
		}
		else if (Kind == 1)
		{
			Speed = std::clamp(Vp * (0.55 + 0.15 * SpeedDraw), 3.5, 7.0);
			Travel = SpawnAheadM / std::max(Vp - Speed, 1.5);
		}
		else
		{
			Speed = std::clamp(Vp * (1.25 + 0.15 * SpeedDraw), 6.0, 12.5);
			Travel = SpawnBehindM / std::max(Speed - Vp, 1.5);
		}
		const int Count = bPair ? 2 : 1;
		if (Clock < NextMeetS - Travel || static_cast<int>(All.size()) + Count > Max)
		{
			return;
		}
		const int Dir = Kind == 0 ? -1 : 1;
		const double Sign = Kind == 2 ? -1.0 : 1.0;
		const double Need = Kind == 2 ? SpawnBehindStraightM : SpawnAheadStraightM;
		double Along = Kind == 2 ? SpawnBehindM : SpawnAheadM;
		FRider Probe;
		Probe.TrackLenM = View.TrackLenM;
		Probe.bClosed = View.bClosed;
		// A switchback can bring a far stretch of road close by: look further along.
		for (int Try = 0; Try < 4 && Road.Straight(Probe, View.PlayerM + Sign * Along) < Need; ++Try)
		{
			Along += 60.0;
		}
		const double M = View.PlayerM + Sign * Along;
		const double Grade = Road.Grade(Probe, M) * Dir;
		// The speed wanted is as it is met, about where the player is now.
		const double Here = GradeFactor(Road.Grade(Probe, View.PlayerM) * Dir);
		const double Cruise = Kind == 0 ? Speed : Speed / Here;
		if (Road.Straight(Probe, M) < Need || !Add(View, Dir, M, Cruise, Grade))
		{
			RetryS = Clock + 2.0;
			return;
		}
		if (bPair)
		{
			// The second sits on the first's wheel, a length or two back.
			Add(View, Dir, M - Dir * Range(3.5, 6.0), Cruise, Grade);
		}
		NextMeetS = std::max(NextMeetS + Range(GapMinS, GapMaxS), Clock + Travel + GapMinS * 0.5);
		Draw();
	}

	template <class FRoad> void Drop(const FView& View, FRoad& Road)
	{
		All.erase(std::remove_if(All.begin(), All.end(),
		                         [&](const FRider& R)
		                         {
			                         if (R.bDetached)
			                         {
				                         return R.DetachedM > 600.0 || Road.Straight(R, R.M) > DropAheadStraightM;
			                         }
			                         const double D = Delta(R.M, View.PlayerM, R.TrackLenM, R.bClosed);
			                         if (std::abs(D) > LostM)
			                         {
				                         return true;
			                         }
			                         const bool bFar = D > 0.0 ? D > DropAheadM : -D > DropBehindM;
			                         return bFar && Road.Straight(R, R.M) >
			                                            (D > 0.0 ? DropAheadStraightM : DropBehindStraightM);
		                         }),
		          All.end());
	}

	// One to keep clear of, in the frame of the rider looking: Rel ahead of it, Lat to its right.
	struct FNear
	{
		double Rel, Lat, Speed, Long, Wide;
		bool bOpposite;
		// Which side of it to go: its right (+1) or its left (-1), seen the rider's way. Oncomers
		// each keep right; the faster of two going one way goes by on the left.
		double Way;
		bool bWheel; // ahead and going no slower: sat on, not steered round
	};

	template <class FRoad> void Move(double H, const FView& View, FRoad& Road)
	{
		std::vector<FNear> Near;
		for (FRider& R : All)
		{
			const int Dir = R.Dir;
			const double Grade = Road.Grade(R, R.M) * Dir;
			double Want = std::min(MaxSpeedMps, R.Cruise * GradeFactor(Grade));
			double Cap = MaxSpeedMps;
			const double Edge = Road.Edge(R, R.M);
			const double Home = std::clamp(Dir > 0 ? SameHomeM : OncomingHomeM, -Edge, Edge);
			// Everything below is across the road in the rider's own right-hand sense.
			const double HomeMine = Home * Dir;
			double Mine = R.LatM * Dir;
			Near.clear();
			auto Look = [&](double M, double Lat, double Speed, int OtherDir, double HalfLen, double HalfWide)
			{
				const double Rel = Delta(M, R.M, R.TrackLenM, R.bClosed) * Dir;
				const bool bOpposite = OtherDir != Dir;
				const double Closing = R.Speed - (bOpposite ? -Speed : Speed);
				const double Long = BikeM + HalfLen;
				const bool bAlongside = std::abs(Rel) < Long + 0.6;
				const bool bComing = Rel * Closing > 0.0 && std::abs(Rel) - Long < std::abs(Closing) * LookS;
				// Following a wheel counts too, however slowly it is closing.
				const bool bFollowing = !bOpposite && Rel > 0.0 && Rel < 8.0;
				if (bAlongside || bComing || bFollowing)
				{
					const bool bWheel = bFollowing && !bAlongside && Closing < 0.5;
					double Way = 1.0;
					if (!bOpposite)
					{
						// Level pegging, each stays the side it is on.
						Way = std::abs(Closing) > 0.3 ? (Closing > 0.0 ? -1.0 : 1.0)
						                              : (Mine >= Lat * Dir ? 1.0 : -1.0);
					}
					Near.push_back(
					    {Rel, Lat * Dir, bOpposite ? -Speed : Speed, Long, HalfWide, bOpposite, Way, bWheel});
				}
			};
			if (!R.bDetached)
			{
				Look(View.PlayerM, View.PlayerLatM * View.Side, View.PlayerSpeed, 1, 0.0, 0.0);
				for (const FOther& O : View.Others)
				{
					Look(O.M, O.LatM * View.Side, O.Speed, O.Dir, O.HalfLenM, O.HalfWideM);
				}
				for (const FRider& O : All)
				{
					if (&O != &R && !O.bDetached)
					{
						Look(O.M, O.LatM, O.Speed, O.Dir, 0.0, 0.0);
					}
				}
			}
			// Left on the old road, it can't see the player on the new one: it waits for them.
			if (R.bDetached && Road.Straight(R, R.M + Dir * 4.0) < 4.0)
			{
				Cap = 0.0;
			}
			auto Fits = [&](double Lat)
			{
				for (const FNear& N : Near)
				{
					const double Gap = (Lat - N.Lat) * N.Way;
					if (!N.bWheel && Gap < ClearM + N.Wide - 1e-6)
					{
						return false;
					}
				}
				return std::abs(Lat) <= Edge + 1e-6;
			};
			// Home if it's free, else the free line nearest it.
			double Target = HomeMine;
			bool bRoom = Fits(HomeMine);
			if (!bRoom)
			{
				double Best = 1e9;
				for (const FNear& N : Near)
				{
					const double Lat = N.Lat + N.Way * (ClearM + N.Wide);
					if (Fits(Lat) && std::abs(Lat - HomeMine) < Best)
					{
						Best = std::abs(Lat - HomeMine);
						Target = Lat;
						bRoom = true;
					}
				}
				if (!bRoom)
				{
					Target = std::clamp(Mine, -Edge, Edge);
				}
			}
			Mine += std::clamp(Target - Mine, -SideRateMps * H, SideRateMps * H);
			// Hold back behind anything ahead that there's no way past yet.
			for (const FNear& N : Near)
			{
				if (N.Rel > 0.0 && (!bRoom || std::abs(Mine - N.Lat) < MinSideM + N.Wide + 0.1) &&
				    (!N.bOpposite || !bRoom))
				{
					const double Spare = N.Rel - N.Long - 1.2;
					Cap = std::min(Cap, std::max(0.0, N.Speed + 0.8 * Spare));
				}
			}
			// And never alongside closer than a handlebar, whatever it takes.
			for (const FNear& N : Near)
			{
				const double Side = MinSideM + N.Wide;
				if (std::abs(N.Rel) < N.Long && std::abs(Mine - N.Lat) < Side)
				{
					// Out of it the way they're already leaning, never across the other.
					const double Out = Mine >= N.Lat ? 1.0 : -1.0;
					double Lat = N.Lat + Out * Side;
					if (std::abs(Lat) > Edge + HardEdgeM - EdgeM)
					{
						Lat = N.Lat - Out * Side;
					}
					Mine = Lat;
				}
			}
			R.LatM = Mine * Dir;
			Want = std::min(Want, Cap);
			// Legs take a couple of seconds to change pace; brakes don't.
			R.Speed += (Want - R.Speed) * (1.0 - std::exp(-H / (Want < R.Speed ? 0.4 : 2.0)));
			R.Speed = std::min(R.Speed, Cap);
			R.M += Dir * R.Speed * H;
			R.DistanceM += R.Speed * H;
			R.DetachedM += R.bDetached ? R.Speed * H : 0.0;
			if (R.bClosed && R.TrackLenM > 0.0)
			{
				R.M = std::fmod(R.M + R.TrackLenM, R.TrackLenM);
			}
			else
			{
				// The end of a one-way route: pulled up there.
				if (R.M <= 0.0 || R.M >= R.TrackLenM)
				{
					R.M = std::clamp(R.M, 0.0, R.TrackLenM);
					R.Speed = 0.0;
				}
			}
			if (R.Speed > 0.0)
			{
				R.CrankTurns = std::fmod(R.CrankTurns + H * (R.CadenceRpm / 60.0), 1.0);
			}
		}
	}
};
} // namespace Veloverse::RoadRiders
