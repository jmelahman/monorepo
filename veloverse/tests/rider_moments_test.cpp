// Checks the rider's one-off movements (RiderMoments.h, and the pose RiderMotion.h makes of them)
// without the engine: when one is picked, that a sprint, a bend or a pause ends or holds it, that a
// hand always steers, and that each hand leaves and comes back to its grip without a jump, on every
// fit and in both views. Run with tests/run.sh.
#include "rider_fits.h"

#include <functional>
#include <string>

using M = FMoments;

struct FDid
{
	int Kind = 0;
	double From = 0.0, To = -1.0, Grade = 0.0, Lean = 0.0, Power = 0.0;
};

struct FRide
{
	FMotion Rider;
	FInput In;
	double T = 0.0;
	std::vector<FDid> Did;

	FRide(double Power, double Cadence, double Grade, double Speed, bool bAero = false, std::uint32_t Seed = 606)
	{
		Rider.Seed = Seed;
		In.Power = Power;
		In.Target = -1.0;
		In.Cadence = Cadence;
		In.Grade = Grade;
		In.Speed = Speed;
		In.Scale = 1.0;
		In.bAero = bAero;
	}
	void Step(double Dt = 1.0 / 60.0)
	{
		T += Dt;
		In.Dt = Dt;
		In.Crank += In.Cadence / 60.0 * 2.0 * Pi * Dt;
		In.Effort = std::clamp(In.Power * 1.3 - 0.2, 0.0, 2.0);
		const int Was = Rider.Moments.Now, Times = Rider.Moments.Times;
		Rider.Step(In);
		const M& Now = Rider.Moments;
		if (Now.Times != Times && Now.Now != M::None)
		{
			Did.push_back({Now.Now, T, -1.0, In.Grade, std::abs(Rider.Turn.X), In.Power});
		}
		else if (Was != M::None && Now.Now == M::None && !Did.empty())
		{
			Did.back().To = T;
		}
	}
	void Run(double Seconds, double Fps = 60.0)
	{
		for (int I = 0, N = int(std::lround(Seconds * Fps)); I < N; ++I)
		{
			Step(1.0 / Fps);
		}
	}
	void Ask(int Kind, bool bLeft = false)
	{
		In.Ask = 1 + Kind;
		In.bAskLeft = bLeft;
		Step();
		In.Ask = 0;
	}
	double Count(int Kind) const
	{
		double N = 0.0;
		for (const FDid& D : Did)
		{
			N += D.Kind == Kind;
		}
		return N;
	}
};

// A road that suits each kind.
static FRide Suiting(int Kind, bool bAero = false)
{
	if (Kind == M::Stretch)
	{
		return {0.0, 0.0, -0.04, 11.0, bAero};
	}
	return {Kind == M::Drops ? 0.8 : 0.6, 85.0, 0.0, 9.0, bAero};
}

static void Choosing()
{
	const auto Tally = [](FRide Ride, double Hours)
	{
		Ride.Run(Hours * 3600.0, 10.0);
		return Ride;
	};
	const FRide Flat = Tally({0.6, 85.0, 0.0, 9.0}, 3.0);
	double Gap = 1e9, Most = 0.0, Thirst = 1e9, Drank = -1e9;
	bool bRepeats = false;
	for (std::size_t I = 0; I < Flat.Did.size(); ++I)
	{
		const FDid& D = Flat.Did[I];
		if (I > 0)
		{
			Gap = std::min(Gap, D.From - Flat.Did[I - 1].To);
			Most = std::max(Most, D.From - Flat.Did[I - 1].To);
			bRepeats |= D.Kind == Flat.Did[I - 1].Kind;
		}
		if (D.Kind == M::Drink)
		{
			Thirst = std::min(Thirst, D.From - Drank);
			Drank = D.From;
		}
	}
	Check(Flat.Did.size() > 35 && Flat.Did.size() < 90, "three easy hours on the flat: 35 to 90 movements", double(Flat.Did.size()));
	Check(Gap >= M::LeastGap - 0.2 && Most > Gap + 60.0 && Most < M::MostGap + 10.0, "90 to 240 s apart, not all alike", Gap);
	Check(!bRepeats, "never the same twice running");
	Check(Thirst >= M::DrinkGap - 0.2, "and drinks at least five minutes apart", Thirst);
	Check(Flat.Count(M::Drink) > 2 && Flat.Count(M::Shake) > 2 && Flat.Count(M::Glance) == 0.0 && Flat.Count(M::Tops) > 2 && Flat.Count(M::Drops) > 0,
	      "Medium: drinks, shakes, tops and drops all come up, no glances", Flat.Count(M::Drink));
	Check(Flat.Count(M::Stretch) == 0.0 && Flat.Count(M::SitUp) == 0.0, "but no stretch or sitting up");

	const FRide Same = Tally({0.6, 85.0, 0.0, 9.0}, 0.5), Else = Tally({0.6, 85.0, 0.0, 9.0, false, 607}, 0.5);
	Check(Same.Did.size() > 3 && Same.Did[3].From == Flat.Did[3].From && Same.Did[3].Kind == Flat.Did[3].Kind, "the same seed repeats exactly");
	Check(Else.Did[0].From != Flat.Did[0].From, "another ride does them at other times", Else.Did[0].From - Flat.Did[0].From);

	// Motion levels (as RidePawn.cpp sets Scale and bGlance): glances only at High.
	struct FLevel
	{
		const char* Name;
		double Scale;
		bool bGlance;
	};
	for (const FLevel& L : {FLevel{"Off", 0.0, false}, FLevel{"Low", 0.6, false}, FLevel{"Medium", 1.0, false},
	                        FLevel{"High", 1.5, true}, FLevel{"High scale without bGlance", 1.5, false}})
	{
		FRide At{0.6, 85.0, 0.0, 9.0};
		At.In.Scale = L.Scale;
		At.In.bGlance = L.bGlance;
		At = Tally(At, 3.0);
		if (L.Scale <= 0.0)
		{
			Check(At.Did.empty(), "Motion Off: none");
			continue;
		}
		double LGap = 1e9, LMost = 0.0;
		bool bLRepeat = false;
		for (std::size_t I = 1; I < At.Did.size(); ++I)
		{
			LGap = std::min(LGap, At.Did[I].From - At.Did[I - 1].To);
			LMost = std::max(LMost, At.Did[I].From - At.Did[I - 1].To);
			bLRepeat |= At.Did[I].Kind == At.Did[I - 1].Kind;
		}
		const bool bOthers = At.Count(M::Drink) > 1 && At.Count(M::Shake) > 1 && At.Count(M::Tops) > 1 && At.Count(M::Drops) > 0;
		const std::string Tag = std::string(L.Name) + ": ";
		Check(L.bGlance ? At.Count(M::Glance) > 2 : At.Count(M::Glance) == 0.0, (Tag + "glance count").c_str(), At.Count(M::Glance));
		Check(bOthers, (Tag + "other movements still happen").c_str(), double(At.Did.size()));
		Check(!bLRepeat && LGap >= M::LeastGap / L.Scale - 0.2 && LMost < M::MostGap / L.Scale + 10.0,
		      (Tag + "timing kept with no repeats, min gap s").c_str(), LGap);
	}

	FRide Low{0.6, 85.0, 0.0, 9.0}, High = Low;
	Low.In.Scale = 0.5;
	High.In.Scale = 1.5;
	High.In.bGlance = true;
	const double Few = double(Tally(Low, 3.0).Did.size()), Many = double(Tally(High, 3.0).Did.size());
	Check(Few < 0.7 * double(Flat.Did.size()) && Many > 1.2 * double(Flat.Did.size()), "and the setting scales how often", Few);

	FRide Dry{0.6, 85.0, 0.0, 9.0};
	Dry.In.bBottle = false;
	Dry = Tally(Dry, 2.0);
	Check(Dry.Count(M::Drink) == 0.0 && Dry.Did.size() > 20, "no bottle: no drinks, and the rest go on");
	Check(Tally({1.6, 95.0, 0.0, 12.0}, 1.0).Did.empty(), "an hour's sprint: none");
	Check(Tally({0.3, 80.0, -0.08, 15.0}, 1.0).Did.empty(), "an hour down 8%: none while pedalling");
	FRide Bend{0.6, 85.0, 0.0, 9.0};
	Bend.In.CurveSoon = Bend.In.CurveExit = 0.05;
	Check(Tally(Bend, 1.0).Did.empty(), "an hour round one bend: none");
	const FRide Down = Tally({0.0, 0.0, -0.04, 11.0}, 1.0);
	Check(Down.Count(M::Stretch) > 0.0 && Down.Count(M::Drink) == 0.0, "coasting down 4%: a stretch but no drink", Down.Count(M::Stretch));
	Check(Tally({0.6, 85.0, 0.0, 9.0, true}, 2.0).Count(M::Tops) == 0.0, "a TT bike has no tops");

	FRide Hard{1.15, 90.0, 0.0, 10.0};
	Hard.Run(60.0);
	const double Before = Hard.Count(M::SitUp);
	Hard.In.Power = 0.5;
	Hard.Run(20.0);
	Check(Before == 0.0 && Hard.Count(M::SitUp) == 1.0, "easing off after a hard minute: sits up within 20 s", Hard.Did.empty() ? -1.0 : Hard.Did.back().From);

	// A road that wanders over every threshold: whatever starts, starts where it should.
	bool bRight = true;
	double N = 0.0;
	for (int Seed = 0; Seed < 4; ++Seed)
	{
		FRide Ride{0.6, 85.0, 0.0, 9.0, false, std::uint32_t(700 + Seed)};
		for (int I = 0; I < 36000; ++I)
		{
			const auto Wander = [&](double Period, int Channel) { return Noise(Ride.T / Period, Channel, 40 + Seed); };
			Ride.In.Power = std::max(0.0, 0.8 + 0.9 * Wander(25.0, 1));
			Ride.In.Grade = 0.06 * Wander(40.0, 2);
			Ride.In.Cadence = Wander(30.0, 3) < -0.5 ? 0.0 : 85.0;
			Ride.In.CurveSoon = Ride.In.CurveExit = std::max(0.0, 0.06 * Wander(12.0, 4));
			Ride.Step(0.1);
		}
		for (const FDid& D : Ride.Did)
		{
			bRight &= D.Lean < 0.3 && D.Power < 1.3 && (D.Kind != M::Drink || (std::abs(D.Grade) < 0.035 && D.Power < 1.0));
		}
		N += double(Ride.Did.size());
	}
	Check(bRight && N >= 8.0, "four wandering hours: none starts in a bend or sprint, nor a drink on a hill", N);
}

static void Interrupting()
{
	double Slowest = 0.0, Jump = 0.0;
	bool bSteers = true, bBack = true, bTurns = true;
	for (bool bAero : {false, true})
	{
		for (int Kind = 1; Kind < M::KindCount; ++Kind)
		{
			if (bAero && Kind == M::Tops)
			{
				continue;
			}
			for (int Why = 0; Why < 2; ++Why) // a sprint, or a bend
			{
				for (double At = 0.1; At < 9.0; At += 0.35)
				{
					FRide Ride = Suiting(Kind, bAero);
					Ride.Run(5.0);
					Ride.Ask(Kind, true);
					Ride.Run(At);
					if (Ride.Rider.Moments.Now != Kind)
					{
						break; // over by itself
					}
					if (Why == 0)
					{
						Ride.In.Power = 1.7;
						Ride.In.Cadence = 95.0;
					}
					else
					{
						Ride.In.CurveSoon = Ride.In.CurveExit = 0.06;
					}
					double Took = 0.0, Was[2] = {Ride.Rider.Moments.U[0], Ride.Rider.Moments.U[1]};
					while (Ride.Rider.Moments.Now == Kind && Took < 12.0)
					{
						Ride.Step();
						Took += 1.0 / 60.0;
						const M& Now = Ride.Rider.Moments;
						const bool bGrip = M::IsGrip(M::EKind(Kind)), bFar0 = bGrip && Now.U[0] >= M::GripEnd, bFar1 = bGrip && Now.U[1] >= M::GripEnd;
						bSteers &= Now.U[0] <= 0.0 || Now.U[1] <= 0.0 || bFar0 || bFar1;
						for (int S = 0; S < 2; ++S)
						{
							Jump = std::max(Jump, std::abs(Now.U[S] - Was[S]) * 60.0);
							Was[S] = Now.U[S];
						}
					}
					// A bend leaves both hands where they hold the bars.
					const bool bHeld = Why == 1 && M::IsGrip(M::EKind(Kind));
					bBack &= bHeld || Took < 8.0;
					bTurns &= bHeld || !Ride.Rider.Moments.HandsOff();
					Slowest = std::max(Slowest, bHeld ? 0.0 : Took);
				}
			}
		}
	}
	Check(bBack && bTurns, "a sprint or a bend at any moment: back on its grip, s at most", Slowest);
	Check(bSteers, "one hand holds the bars throughout");
	Check(Jump < 1.8, "and none leaps along its path", Jump);

	FRide Ride = Suiting(M::Drink);
	Ride.Run(5.0);
	Ride.Ask(M::Drink);
	Ride.Run(2.5);
	const double U = Ride.Rider.Moments.U[1], Held = Ride.Rider.Moments.Held;
	for (int I = 0; I < 600; ++I)
	{
		Ride.Step(0.0);
	}
	Check(Ride.Rider.Moments.U[1] == U && Ride.Rider.Moments.Held == Held && U > M::Grab, "a pause holds it where it is", U);
	Ride.In.Scale = 0.0;
	Ride.Step();
	Check(Ride.Rider.Moments.Now == M::None && !Ride.Rider.Moments.HandsOff(), "Motion Off lets go of it at once");

	// Lowering Motion during a glance returns the head smoothly; asking for a glance still plays
	// at Low and Medium (and never at Off).
	{
		FRide Gl{0.6, 85.0, 0.0, 9.0};
		Gl.In.Scale = 1.5;
		Gl.In.bGlance = true;
		while (Gl.Rider.Moments.Now != M::Glance && Gl.T < 3600.0)
		{
			Gl.Step();
		}
		while (Gl.Rider.Moments.Now == M::Glance && Gl.Rider.Moments.Look.At() < 0.5)
		{
			Gl.Step();
		}
		const double PeakLook = Gl.Rider.Moments.Look.At();
		const bool bWasGoing = Gl.Rider.Moments.Now == M::Glance && Gl.Rider.Moments.bGoing;
		Gl.In.Scale = 1.0;
		Gl.In.bGlance = false;
		double WasLook = PeakLook, WasYaw = Gl.Rider.Offsets(Gl.In).EyeYaw, LookStep = 0.0, YawStep = 0.0, Took = 0.0;
		while (Gl.Rider.Moments.Now == M::Glance && Took < 6.0)
		{
			Gl.Step();
			Took += 1.0 / 60.0;
			const double L = Gl.Rider.Moments.Look.At(), Y = Gl.Rider.Offsets(Gl.In).EyeYaw;
			LookStep = std::max(LookStep, std::abs(L - WasLook));
			YawStep = std::max(YawStep, std::abs(Y - WasYaw));
			WasLook = L;
			WasYaw = Y;
		}
		Check(bWasGoing && Gl.Rider.Moments.Now == M::None && Took < 4.0 && LookStep < 0.03 && YawStep < 1.0,
		      "lowering Motion during a glance brings the head back smoothly, s", Took);

		for (double S : {0.6, 1.0})
		{
			FRide AskGl{0.6, 85.0, 0.0, 9.0};
			AskGl.In.Scale = S;
			AskGl.In.bGlance = false;
			AskGl.Run(5.0);
			AskGl.Ask(M::Glance);
			double Far = 0.0;
			for (int I = 0; I < 60 * 10 && AskGl.Rider.Moments.Now == M::Glance; ++I)
			{
				AskGl.Step();
				Far = std::max(Far, AskGl.Rider.Moments.Look.At());
			}
			Check(Far > 0.95 && AskGl.Rider.Moments.Now == M::None,
			      S < 0.8 ? "asked glance plays at Low" : "asked glance plays at Medium", Far);
		}
		FRide AskOff{0.6, 85.0, 0.0, 9.0};
		AskOff.In.Scale = 0.0;
		AskOff.In.bGlance = false;
		AskOff.Ask(M::Glance);
		Check(AskOff.Rider.Moments.Now == M::None, "asked glance never plays at Off");
	}

	// The bottle is out of the cage only while the hand is past it.
	FRide Sip = Suiting(M::Drink);
	Sip.Run(5.0);
	Sip.Ask(M::Drink);
	double Out = 0.0;
	bool bWas = false;
	int Turns = 0;
	while (Sip.Rider.Moments.Now == M::Drink && Sip.T < 60.0)
	{
		Sip.Step();
		const bool bHas = Sip.Rider.Moments.HasBottle();
		Turns += bHas != bWas;
		bWas = bHas;
		Out += bHas ? 1.0 / 60.0 : 0.0;
	}
	Check(Turns == 2 && !bWas && Out > 4.0 && Out < 10.0, "the bottle leaves the cage once and goes back, s out", Out);
}

struct FView
{
	int Fit = 0;
	bool bOver = false;
	FTune Tune() const { return bOver ? (IsAero(Fit) ? AeroCockpitTune : CockpitTune) : (IsAero(Fit) ? AeroTune : RoadTune); }
	FPose Pose(FRide& Ride, FHands& Fingers, FPose& Was) const
	{
		const int Frame = bOver ? 0 : int(std::lround(Ride.In.Crank / (2.0 * Pi) * TakeFrames)) % TakeFrames;
		Was = Take(Fit, bOver ? 3 : 1, Frame);
		const FContacts Held = ContactsOf(Was), Other = ContactsOf(Take(Fit, bOver ? 1 : 3, 0));
		if (bOver)
		{
			SettleShoulders(Was, UpperAtRest, Tune());
		}
		// Measure the movement against the settled grip, not the folded source take.
		FPose P = Was;
		Fingers = Solve(P, Held, Ride.Rider.Offsets(Ride.In), 0.0, Tune(), &Other);
		return P;
	}
};

// The least distance between two segments, near enough: sampled.
static double Apart(const FVec& A, const FVec& B, const FVec& C, const FVec& D)
{
	double Least = 1e9;
	for (int I = 0; I <= 8; ++I)
	{
		const FVec X = Lerp(A, B, I / 8.0), Way = D - C;
		Least = std::min(Least, Length(X - (C + Way * std::clamp(Dot(X - C, Way) / Dot(Way, Way), 0.0, 1.0))));
	}
	return Least;
}

static void Posing()
{
	for (int Kind = 1; Kind < M::KindCount; ++Kind)
	{
		double Speed = 0.0, Kick = 0.0, Turn = 0.0, Stretched = 0.0, Folded = 0.0, Straight = 180.0, Collar = 0.0, Bent90 = 0.0;
		double Off = 0.0, Home = 0.0, Inward = 1e9, Leg = 1e9, Body = 1e9, Cage = 0.0, Lips = 0.0, FingerStep = 0.0, Drawn = 0.0, Lens = 1e9;
		for (int Fit = 0; Fit < Fits; ++Fit)
		{
			if (Kind == M::Tops && IsAero(Fit))
			{
				continue;
			}
			for (const FView& View : {FView{Fit, false}, FView{Fit, true}})
			{
				for (bool bLeft : {false, true})
				{
					FRide Ride = Suiting(Kind, IsAero(Fit));
					Ride.Run(5.0);
					FHands F, WasF;
					FPose Base, Was2, Was1, Bare;
					Was1 = Was2 = View.Pose(Ride, WasF, Base);
					Ride.Ask(Kind, bLeft);
					Was2 = Was1;
					Was1 = View.Pose(Ride, WasF, Base);
					bool bHad = false;
					FBone Bottle = InCage();
					for (int I = 0; I < 60 * 70 && Ride.Rider.Moments.Now != M::None; ++I)
					{
						Ride.Step();
						const M& Now = Ride.Rider.Moments;
						const FPose P = View.Pose(Ride, F, Base);
						for (int S = 0; S < 2; ++S)
						{
							const int Hand = S ? HandR : HandL, Fore = Hand - 1, Upper = Hand - 2;
							const FVec V = P[Hand].At - Was1[Hand].At;
							Speed = std::max(Speed, Length(V) * 60.0);
							Kick = std::max(Kick, Length(V - (Was1[Hand].At - Was2[Hand].At)));
							Turn = std::max(Turn, AngleBetween(Was1[Hand].Rot, P[Hand].Rot) * 60.0);
							Stretched = std::max(Stretched, std::abs(Length(P[Hand].At - P[Fore].At) - Length(Base[Hand].At - Base[Fore].At)));
							Folded = std::max(Folded, Bent(P, Upper));
							Straight = std::min(Straight, Bent(P, Upper));
							Collar = std::max(Collar, AngleBetween(P[Spine3].Rot.Inverse() * P[Upper - 1].Rot, Base[Spine3].Rot.Inverse() * Base[Upper - 1].Rot));
							const FVec Along = P[Hand].Rot.Inverse() * Unit(P[Hand].At - P[Fore].At, {1.0, 0.0, 0.0});
							Bent90 = std::max(Bent90, std::acos(std::clamp(-Along.Y, -1.0, 1.0)) / Rad);
							// The elbow stays outside the shoulder or the middle of the arm, or no further in than the take has it.
							const double Side = S ? 1.0 : -1.0;
							const auto Outside = [&](const FPose& X) { return Side * X[Fore].At.Y - std::min(Side * X[Upper].At.Y, 0.5 * Side * (X[Upper].At.Y + X[Hand].At.Y)); };
							Inward = std::min(Inward, std::max(Outside(P), Side * (P[Fore].At.Y - Base[Fore].At.Y)));
							if (Now.U[S] > 0.0 && !View.bOver)
							{
								const FVec Knuckles = P[Hand].At + P[Hand].Rot * FVec{0.0, -9.0, 0.0};
								for (int Thigh : {ThighL, ThighR})
								{
									Leg = std::min({Leg, Apart(P[Fore].At, P[Hand].At, P[Thigh].At, P[Thigh + 1].At),
									                Apart(P[Hand].At, Knuckles, P[Thigh].At, P[Thigh + 1].At),
									                Apart(P[Hand].At, Knuckles, P[Thigh + 1].At, P[Thigh + 2].At)});
								}
								Body = std::min({Body, Apart(P[Fore].At, Knuckles, P[Spine1].At, P[Spine3].At)});
							}
							const FFingers &A = F.Of[S], &B = WasF.Of[S];
							FingerStep = std::max({FingerStep, std::abs(A.Other - B.Other), std::abs(A.Bottle - B.Bottle), std::abs(A.Open - B.Open)});
						}
						// The hand that holds the bars holds them.
						FRide Still = Ride;
						Still.Rider.Moments.U[0] = Still.Rider.Moments.U[1] = 0.0;
						FHands None;
						const FPose Q = View.Pose(Still, None, Bare);
						for (int S = 0; S < 2; ++S)
						{
							Off = std::max(Off, Now.U[S] > 0.0 ? 0.0 : Length(P[S ? HandR : HandL].At - Q[S ? HandR : HandL].At));
						}
						if (Now.HasBottle())
						{
							const FBone At = InHand(P[HandR]);
							if (View.bOver)
							{
								// How far the bottle's side, or the back of the hand on it, is from the eye.
								const FVec Eye = CockpitEye + Ride.Rider.Offsets(Ride.In).Eye;
								const FVec Top = At.At + At.Rot * FVec{0.0, 0.0, BottleTall};
								Lens = std::min({Lens, Apart(At.At, Top, Eye, Eye + FVec{0.01, 0.0, 0.0}) - 3.7,
								                 Apart(P[HandR].At, P[HandR].At + P[HandR].Rot * FVec{0.0, -8.0, 0.0}, Eye, Eye + FVec{0.01, 0.0, 0.0}) - 2.5});
							}
							if (!bHad)
							{
								Cage = std::max(Cage, Length(At.At - Bottle.At));
							}
							Drawn = std::max(Drawn, Length(At.At - Bottle.At) * 60.0);
							Bottle = At;
							bHad = true;
							if (Now.Tip.X > 0.9)
							{
								const FVec Mouth = View.bOver ? CockpitEye + Ride.Rider.Offsets(Ride.In).Eye + MouthOver : P[Head].At + P[Head].Rot * LipsInHead;
								Lips = std::max(Lips, Length(At.At + At.Rot * FVec{0.0, 0.0, BottleTall} - Mouth));
							}
						}
						else if (bHad)
						{
							Cage = std::max(Cage, Length(Bottle.At - InCage().At));
							bHad = false;
							Bottle = InCage();
						}
						Was2 = Was1;
						Was1 = P;
						WasF = F;
					}
					// Over, the pose is what it would have been without it.
					FRide Never = Ride;
					Never.Rider.Moments = {};
					FHands None;
					const FPose P = View.Pose(Ride, None, Base), Q = View.Pose(Never, None, Base);
					for (int B = 0; B < BoneCount; ++B)
					{
						Home = std::max(Home, Length(P[B].At - Q[B].At) + AngleBetween(P[B].Rot, Q[B].Rot));
					}
					Home += F.Of[0].Other + F.Of[0].Open + F.Of[1].Other + F.Of[1].Bottle + F.Of[1].Open;
				}
			}
		}
		const auto Say = [Kind](const char* What) { static std::string Line; Line = std::string(M::Names[Kind]) + ": " + What; return Line.c_str(); };
		Check(Speed < 170.0, Say("the hands' top speed, cm/s"), Speed);
		Check(Kick < 0.5, Say("no hand jumps, cm a frame a frame"), Kick);
		Check(Turn < (Kind == M::Shake ? 900.0 : 420.0), Say("nor spins, degrees/s"), Turn);
		Check(FingerStep < 0.09, Say("the fingers open and close, a frame"), FingerStep);
		Check(Stretched < 1e-3, Say("the forearms keep their length, cm"), Stretched);
		Check(Folded < 139.0 && Straight > 5.0, Say("the elbows neither fold up nor lock, degrees"), Folded);
		Check(Inward > -3.0, Say("nor point in, cm"), Inward);
		Check(Collar < 30.0, Say("the shoulder blades, degrees"), Collar);
		Check(Bent90 < 68.0, Say("the wrists, degrees"), Bent90);
		Check(Off < 0.02, Say("the hand on the bars stays, cm"), Off);
		Check(Home < 1e-6, Say("and all is as it was after"), Home);
		if (Kind == M::Drink || Kind == M::Shake)
		{
			Check(Leg > 7.0, Say("clear of the legs, bone to bone, cm"), Leg);
			Check(Body > 12.0, Say("and the chest, cm"), Body);
		}
		if (Kind == M::Drink)
		{
			Check(Cage < 0.1, Say("the bottle is in the hand as it leaves the cage and returns, cm"), Cage);
			Check(Drawn < 190.0, Say("and moves with it, cm/s"), Drawn);
			Check(Lips < 1.2, Say("and its spout is at the lips, cm"), Lips);
			Check(Lens > 10.0, Say("and it stays off the lens over the bars, cm"), Lens);
		}
	}
}

// Bare arms roll with the hands (RollForearms) all through a movement: a twist past half a turn
// would throw the forearm over.
static void BareArms()
{
	for (int Kind = 1; Kind < M::KindCount; ++Kind)
	{
		double Most = 0.0, Spin = 0.0, Elbow = 0.0, Held = 0.0;
		for (int Fit = 0; Fit < Fits; ++Fit)
		{
			if (Kind == M::Tops && IsAero(Fit))
			{
				continue;
			}
			for (const FView& View : {FView{Fit, false}, FView{Fit, true}})
			{
				const double Rest = IsAero(Fit) && View.bOver ? AeroCockpitTune.BareDrop : 0.0;
				for (bool bLeft : {false, true})
				{
					FRide Ride = Suiting(Kind, IsAero(Fit));
					Ride.Run(5.0);
					Ride.Ask(Kind, bLeft);
					FPose Was, WasRolled, Base;
					FHands F;
					for (int I = 0; I < 60 * 70 && Ride.Rider.Moments.Now != M::None; ++I)
					{
						Ride.Step();
						const FPose P = View.Pose(Ride, F, Base);
						const FOffsets O = Ride.Rider.Offsets(Ride.In);
						FPose Q = P;
						RollForearms(Q, HandAtRest, {Rest * OnRest(O, 0), Rest * OnRest(O, 1)}, View.bOver);
						for (int S = 0; S < 2; ++S)
						{
							const int Hand = S ? HandR : HandL, Fore = Hand - 1;
							Most = std::max(Most, std::abs(TwistOf(P, Hand, HandAtRest[S])));
							Held = std::max(Held, Length(Q[Hand].At - P[Hand].At));
							if (I > 0)
							{
								Spin = std::max(Spin, AngleBetween(WasRolled[Fore].Rot, Q[Fore].Rot) * 60.0);
								Elbow = std::max(Elbow, Length((Q[Fore].At - WasRolled[Fore].At) - (P[Fore].At - Was[Fore].At)));
							}
						}
						Was = P;
						WasRolled = Q;
					}
				}
			}
		}
		std::printf("-- %s, bare arms\n", M::Names[Kind]);
		Check(Most < 150.0, "the wrists stay short of half a turn, degrees", Most);
		Check(Spin < 600.0, "no forearm flips over, degrees/s", Spin);
		Check(Elbow < 0.1, "nor does an elbow drop at once, cm a frame", Elbow);
		Check(Held < 1e-6, "and the hands stay where they were, cm", Held);
	}
}

int main()
{
	Choosing();
	Interrupting();
	Posing();
	BareArms();
	std::printf("%s\n", Failures ? "FAILED" : "PASS");
	return Failures ? 1 : 0;
}
