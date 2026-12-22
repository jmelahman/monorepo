// Checks standing on the pedals (RiderMotion.h's FStand and the pose it leads to) without the
// engine: when the rider gets up and sits down again, how the move runs against the pedal stroke,
// and that hands, feet and joints hold right through it, on every fit. Run with tests/run.sh.
#include "rider_fits.h"

#include <chrono>
#include <functional>

// A ride as functions of time: the trainer's readings and the road.
struct FRoad
{
	using FAt = std::function<double(double)>;
	FAt Power = [](double) { return 0.8; };
	FAt Cadence = [](double) { return 85.0; };
	FAt Grade = [](double) { return 0.0; };
	FAt Speed = [](double) { return 9.0; };
	FAt Curve = [](double) { return 0.0; };
	double Target = -1.0, Scale = 1.0;
	bool bAero = false;
};

static FRoad::FAt Same(double X)
{
	return [X](double) { return X; };
}

struct FSpell
{
	double From = 0.0, To = -1.0, Top = -1.0, Floor = -1.0; // up, down, right up, right down, s
	double Turns = 0.0, DownTurns = 0.0;                    // of the pedals each way took
	double Phase = 0.0;                                     // the crank as it started, turns
	FStand::EWhy Why = FStand::Seated;
};

// One ride, step by step, as ARidePawn::Place drives it.
struct FRide
{
	FMotion M;
	FInput In;
	double T = 0.0, TopAt = 0.0;
	std::vector<FSpell> Spells;

	explicit FRide(std::uint32_t Seed = 606) { M.Seed = Seed; }

	void Step(const FRoad& R, double Dt)
	{
		T += Dt;
		In.Dt = Dt;
		In.Scale = R.Scale;
		In.Cadence = R.Cadence(T);
		In.Crank += In.Cadence / 60.0 * 2.0 * Pi * Dt;
		In.Power = R.Power(T);
		In.Target = R.Target;
		In.Grade = R.Grade(T);
		In.Speed = R.Speed(T);
		In.CurveSoon = In.CurveExit = R.Curve(T);
		In.Effort = std::clamp(In.Power * 1.3 - 0.2, 0.0, 2.0);
		In.bAero = R.bAero;
		const bool bWas = M.Stand.bUp;
		M.Step(In);
		In.Rock = In.BikeRoll = -std::cos(In.Crank) * M.StandRock() * M.Stand.Up();
		const double Turns = In.Crank / (2.0 * Pi), Up = M.Stand.Up();
		if (M.Stand.bUp && !bWas)
		{
			Spells.push_back({T});
			Spells.back().Phase = Turns - std::floor(Turns);
			Spells.back().Why = M.Stand.Why;
			TopAt = Turns;
		}
		else if (!M.Stand.bUp && bWas)
		{
			Spells.back().To = T;
			TopAt = Turns;
		}
		if (!Spells.empty())
		{
			FSpell& S = Spells.back();
			if (S.Top < 0.0 && M.Stand.bUp && Up > 0.95)
			{
				S.Top = T;
				S.Turns = Turns - TopAt;
			}
			if (S.Floor < 0.0 && S.To >= 0.0 && Up < 0.05)
			{
				S.Floor = T;
				S.DownTurns = Turns - TopAt;
			}
		}
	}
};

static FRide Go(const FRoad& R, double Until, std::uint32_t Seed = 606, double Fps = 60.0)
{
	FRide Ride(Seed);
	for (int I = 0, N = int(std::lround(Until * Fps)); I < N; ++I)
	{
		Ride.Step(R, 1.0 / Fps);
	}
	return Ride;
}

static FRoad Road(double Power, double Cadence, double Grade, double Kph)
{
	FRoad R;
	R.Power = Same(Power);
	R.Cadence = Same(Cadence);
	R.Grade = Same(Grade);
	R.Speed = Same(Kph / 3.6);
	return R;
}

static FTune TuneOf(int Fit, bool bOver)
{
	return bOver ? (IsAero(Fit) ? AeroCockpitTune : CockpitTune) : (IsAero(Fit) ? AeroTune : RoadTune);
}

static void Triggers()
{
	// Each reason needs power and the road together.
	const auto Count = [](const FRoad& R, double Until, std::uint32_t Seed = 606) { return double(Go(R, Until, Seed).Spells.size()); };
	{
		const FRide Sprint = Go(Road(1.8, 95.0, 0.0, 35.0), 10.0);
		Check(!Sprint.Spells.empty() && Sprint.Spells[0].Why == FStand::Sprint && Sprint.Spells[0].From < 3.0, "a sprint, 1.8 x FTP at 35 km/h: up within 3 s",
		      Sprint.Spells.empty() ? -1.0 : Sprint.Spells[0].From);
	}
	Check(Count(Road(1.8, 95.0, 0.0, 10.0), 60.0) == 0.0, "the same power at 10 km/h: seated");
	Check(Count(Road(1.35, 95.0, 0.0, 35.0), 60.0) == 0.0, "1.35 x FTP at 35 km/h: seated");
	Check(Count(Road(1.8, 95.0, -0.04, 50.0), 60.0) == 0.0, "a sprint downhill: seated");
	{
		const FRide Climb = Go(Road(0.9, 60.0, 0.09, 9.0), 10.0);
		Check(!Climb.Spells.empty() && Climb.Spells[0].Why == FStand::Climb && Climb.Spells[0].From < 6.0, "9% at 60 rpm: up within 6 s",
		      Climb.Spells.empty() ? -1.0 : Climb.Spells[0].From);
	}
	Check(Count(Road(0.9, 60.0, 0.04, 14.0), 60.0) == 0.0, "4% at 60 rpm: seated for the first minute");
	Check(Count(Road(0.9, 88.0, 0.09, 9.0), 60.0) == 0.0, "9% spinning at 88 rpm: the same");
	Check(Count(Road(0.45, 60.0, 0.09, 5.5), 600.0) == 0.0, "9% taken easy, 0.45 x FTP: seated throughout");
	Check(Count(Road(0.9, 85.0, 0.0, 32.0), 1800.0) == 0.0, "half an hour on the flat: seated throughout");

	// A long climb gets a stretch now and then, and the times are never twice the same.
	double First[3] = {};
	for (int Seed = 0; Seed < 3; ++Seed)
	{
		const FRide Long = Go(Road(0.8, 80.0, 0.05, 14.0), 1200.0, 606 + Seed);
		First[Seed] = Long.Spells.empty() ? -1.0 : Long.Spells[0].From;
		double Low = 1e9, High = 0.0, Rest = 1e9, RestMost = 0.0;
		bool bStretch = true;
		for (std::size_t I = 0; I < Long.Spells.size(); ++I)
		{
			const FSpell& S = Long.Spells[I];
			bStretch &= S.Why == FStand::Stretch;
			if (S.To > 0.0)
			{
				Low = std::min(Low, S.To - S.From);
				High = std::max(High, S.To - S.From);
			}
			if (I > 0)
			{
				Rest = std::min(Rest, S.From - Long.Spells[I - 1].To);
				RestMost = std::max(RestMost, S.From - Long.Spells[I - 1].To);
			}
		}
		Check(bStretch && Long.Spells.size() >= 6 && Long.Spells.size() <= 14, "twenty minutes at 5%: 6 to 14 stretches", double(Long.Spells.size()));
		Check(Low >= 8.0 && High < 15.0 && High > Low + 1.0, "of 8 to 14 s, not all alike, s", High - Low);
		Check(Rest > 74.0 && RestMost < 153.0 && RestMost > Rest + 5.0, "75 to 150 s apart, not all alike, s", Rest);
	}
	Check(First[0] != First[1] && First[1] != First[2], "another ride stretches at other times", First[1] - First[0]);
	Check(Go(Road(0.8, 80.0, 0.05, 14.0), 400.0).Spells[0].From == First[0], "the same seed repeats exactly");
}

static void Times()
{
	// Twenty minutes of readings that wander across every threshold: each spell up and down still
	// lasts, and none is cut to a flicker.
	double Up = 1e9, Down = 1e9, N = 0.0;
	for (int Seed = 0; Seed < 4; ++Seed)
	{
		FRoad R;
		const auto Wobble = [Seed](double T, double Period, int Channel) { return Noise(T / Period, Channel, 90 + Seed); };
		R.Power = [=](double T) { return 1.4 + 0.6 * Wobble(T, 0.7, 1) + 0.4 * Wobble(T, 4.0, 2); };
		R.Cadence = [=](double T) { return 70.0 + 14.0 * Wobble(T, 1.5, 3); };
		R.Grade = [=](double T) { return 0.065 + 0.03 * Wobble(T, 3.0, 4); };
		R.Speed = [=](double T) { return (15.0 + 5.0 * Wobble(T, 5.0, 5)) / 3.6; };
		const FRide Ride = Go(R, 1200.0, 606 + Seed);
		N += double(Ride.Spells.size());
		for (std::size_t I = 0; I < Ride.Spells.size(); ++I)
		{
			const FSpell& S = Ride.Spells[I];
			Up = S.To > 0.0 ? std::min(Up, S.To - S.From) : Up;
			Down = I > 0 ? std::min(Down, S.From - Ride.Spells[I - 1].To) : Down;
		}
	}
	Check(N > 20.0, "wandering readings do get the rider up", N);
	Check(Up >= FStand::LeastSprint, "every spell up lasts at least 3 s", Up);
	Check(Down >= FStand::LeastDown, "every spell down lasts at least 8 s", Down);
	double Most = 0.0;
	for (const FSpell& S : Go(Road(1.7, 95.0, 0.0, 38.0), 300.0).Spells)
	{
		Most = std::max(Most, S.To > 0.0 ? S.To - S.From : 0.0);
	}
	Check(Most > 13.0 && Most < 23.0, "and even a sprint without end sits again, s", Most);
}

static void Workouts()
{
	// ERG: the trainer holds the power near the step's target, and its readings wander well past it.
	const auto Step = [](double Target, double Mean, double Spread, double Kph)
	{
		FRoad R = Road(Mean, 85.0, 0.0, Kph);
		R.Target = Target;
		R.Power = [=](double T) { return Mean + Spread * Noise(T / 0.8, 1, 31) + 0.5 * Spread * Noise(T / 5.0, 2, 31); };
		return R;
	};
	const FRoad Noisy = Step(1.05, 1.05, 0.9, 34.0);
	Check(Go(Noisy, 1200.0).Spells.empty(), "a threshold step with readings to 2 x FTP: seated for 20 minutes");
	FRoad Free = Noisy;
	Free.Target = -1.0;
	Check(!Go(Free, 1200.0).Spells.empty(), "the same readings ridden free do get the rider up");
	Check(!Go(Step(1.8, 1.8, 0.2, 38.0), 15.0).Spells.empty(), "a sprint step does stand");
	Check(Go(Step(1.8, 0.9, 0.1, 30.0), 60.0).Spells.empty(), "but not before the legs answer it");
}

static void Never()
{
	// Up in a sprint, then each thing that ends it. The hips are on their way at once, minimum or not.
	const auto After = [](const char* What, const std::function<void(FRoad&)>& Change)
	{
		for (double At : {2.5, 6.0}) // on the way up, and right up
		{
			FRoad R = Road(1.8, 95.0, 0.0, 38.0);
			FRide Ride;
			while (Ride.T < At || !Ride.M.Stand.bUp)
			{
				Ride.Step(R, 1.0 / 60.0);
			}
			Change(R);
			const double From = Ride.T;
			while (Ride.M.Stand.bUp && Ride.T < From + 5.0)
			{
				Ride.Step(R, 1.0 / 60.0);
			}
			const double Took = Ride.T - From;
			const std::size_t Then = Ride.Spells.size();
			for (int I = 0; I < 3600; ++I)
			{
				Ride.Step(R, 1.0 / 60.0);
			}
			Check(Took < 1.0 && Ride.Spells.size() == Then && Ride.M.Stand.Up() < 0.01, What, Took);
		}
	};
	After("coasting sits the rider down", [](FRoad& R) { R.Cadence = Same(0.0); });
	After("so does a descent", [](FRoad& R) { R.Grade = Same(-0.03); });
	After("a hard bend", [](FRoad& R) { R.Curve = Same(0.03); });
	After("and rolling to a stop", [](FRoad& R) { R.Speed = Same(1.0); });

	FRoad Off = Road(1.8, 95.0, 0.0, 38.0);
	Off.Scale = 0.0;
	Check(Go(Off, 120.0).Spells.empty(), "Motion Off never stands");
	FRide Ride = Go(Road(1.8, 95.0, 0.0, 38.0), 8.0);
	const double Was = Ride.M.Stand.Up();
	Ride.Step(Off, 1.0 / 60.0);
	const FOffsets O = Ride.M.Offsets(Ride.In);
	Check(Was > 0.95 && O.Stand == 0.0 && Length(O.Eye) == 0.0, "turned Off while up, the rider and the view are seated at once", O.Stand);
}

// The first spell of a ride that gives one.
static FSpell FirstSpell(const FRoad& R, double Until, double Fps = 60.0)
{
	const FRide Ride = Go(R, Until, 606, Fps);
	return Ride.Spells.empty() ? FSpell{} : Ride.Spells[0];
}

static void Transitions()
{
	for (double Rpm : {50.0, 60.0, 70.0, 80.0, 100.0})
	{
		const bool bSprint = Rpm > 72.0;
		for (bool bAero : {false, true})
		{
			FRoad R = bSprint ? Road(1.8, Rpm, 0.0, 38.0) : Road(0.95, Rpm, 0.09, 9.0);
			R.bAero = bAero;
			const FSpell S = FirstSpell(R, 60.0);
			std::printf("-- %.0f rpm%s\n", Rpm, bAero ? ", TT" : "");
			const double OffTop = std::abs(std::remainder(S.Phase - 0.25, 0.5));
			Check(S.Top > 0.0 && OffTop < Rpm / 3600.0 + 1e-6, "starts as a pedal passes the top, turns", OffTop);
			// The hands take about a stroke more to reach the base bar.
			Check(S.Turns > 0.9 && S.Turns < (bAero ? 3.2 : 2.0), "up in one to two strokes", S.Turns);
			Check(S.DownTurns > 1.0 && S.DownTurns < 2.4, "down in one to two and a bit", S.DownTurns);
		}
	}
	const auto At = [](double Fps, double Until)
	{
		return Go(Road(0.95, 60.0, 0.09, 9.0), Until, 606, Fps).M.Stand.Up();
	};
	double Off30 = 0.0, Off60 = 0.0;
	const double Start = FirstSpell(Road(0.95, 60.0, 0.09, 9.0), 20.0, 240.0).From;
	for (double T = std::ceil(Start * 2.0) / 2.0 + 0.5; T < Start + 3.0; T += 0.5)
	{
		Off30 = std::max(Off30, std::abs(At(30.0, T) - At(240.0, T)));
		Off60 = std::max(Off60, std::abs(At(60.0, T) - At(240.0, T)));
	}
	Check(Off30 < 0.06 && Off60 < 0.03, "30 and 60 fps stand as 240 does, but for the frame it starts on", Off30);
}

// The torso and head in the world: the bike rolls about the tyres, and the rider's frame with it.
static FVec World(const FPose& P, int Bone, double Roll)
{
	return FTurn{Roll, 0.0, 0.0}.Rot() * P[Bone].At;
}

static void Pose()
{
	for (int Fit = 0; Fit < Fits; ++Fit)
	{
		for (int Seat = 0; Seat < 2; ++Seat)
		{
			const FTune Tune = TuneOf(Fit, Seat);
			FWorst W;
			double KneeIn = 1e9, Below = 180.0, Ahead = -1.0, High = -1e9, Off = 0.0;
			const FPose Fists = Take(Fit, 1, 0); // round the extensions, on a TT bike
			const FPose Hoods = Take(0, Seat ? 3 : 1, 0); // on the base bar, the wrists of a road bike's hoods
			int Poses = 0;
			// Every effort, crank angle, rock and steer, right up and part of the way.
			for (double Effort : {0.0, 0.5, 1.0, 1.5, 2.0})
			{
				for (int Frame = 0; Frame < TakeFrames; ++Frame)
				{
					const int Low = std::min(int(Effort), 1);
					const FPose A = Take(Fit, Seat ? 3 : Low, Seat ? 0 : Frame);
					const FPose B = Take(Fit, Seat ? 3 : Low + 1, Seat ? 0 : Frame);
					const FPose Was = Blend(A, B, Effort - Low);
					const FContacts On = Mix(ContactsOf(A), ContactsOf(B), Effort - Low);
					for (double Up : {0.0, 0.1, 0.25, 0.5, 0.75, 0.9, 1.0})
					{
						for (double Base : {0.0, 0.2, 0.5, 0.8, 1.0})
						{
							// The hips rise only with both hands on the base bar; and only a TT has one.
							if (IsAero(Fit) ? (Up > 0.0 && Base < 1.0) : Base > 0.0)
							{
								continue;
							}
							for (double Rock : {0.0, 6.0, 10.0})
							{
								for (double Steer : {-7.0, 0.0, 7.0})
								{
									FMotion M;
									M.Time = 37.0 * ++Poses;
									M.BreathPhase = std::fmod(0.31 * Poses, 1.0);
									M.Labour = Effort * 0.5;
									M.Scale = Poses % 2 ? 1.0 : 1.5;
									M.Rough = 1.0;
									M.Pedalling.X = 1.0;
									M.Turn.X = M.Gaze.X = Steer / 14.0;
									M.Stand.Body.Second.X = Up;
									M.Stand.Grip[1].Second.X = Base;
									M.Stand.Grip[0].Second.X = Base < 1.0 ? 0.5 * Base : 1.0;
									FInput In;
									In.Scale = M.Scale;
									In.Effort = Effort;
									In.Crank = 2.0 * Pi * Frame / TakeFrames;
									In.Rock = -Rock * Up * std::cos(In.Crank);
									In.BikeRoll = In.Rock + Steer;
									const FOffsets O = M.Offsets(In);
									FPose P = Was;
									Solve(P, On, O, Steer, Tune);
									// Between the two grips the wrist is on its way, and WholeRide() minds its pace.
									const double Wrist = W.Wrist;
									Measure(W, Was, P, Standing(On, O, Tune.bOver), Steer, Base > 0.0 ? &Hoods : nullptr);
									W.Wrist = Base > 0.0 && Base < 1.0 ? Wrist : W.Wrist;
									for (int Hand : {HandL, HandR})
									{
										if (Base < 1.0 || Steer != 0.0)
										{
											continue;
										}
										// The part of the hand that is round the extension, seated in the chase view.
										const double Side = Hand == HandR ? 1.0 : -1.0;
										const auto Mirror = [Side](const FVec& V) { return FVec{V.X, Side * V.Y, V.Z}; };
										const FVec Held = Fists[Hand].Rot.Inverse() * (Mirror(Extension.At) - Fists[Hand].At);
										Off = std::max(Off, Length(P[Hand].At + P[Hand].Rot * Held - Mirror(BaseBar.At)));
									}
									for (int Upper : {UpperArmL, UpperArmR})
									{
										if (Up < 1.0)
										{
											continue;
										}
										const FVec Arm = Unit(P[Upper + 2].At - P[Upper].At, {1.0, 0.0, 0.0});
										const FVec Bow = P[Upper + 1].At - P[Upper].At;
										Ahead = std::max(Ahead, Unit(Bow - Arm * Dot(Bow, Arm), {1.0, 0.0, 0.0}).X);
										High = std::max(High, P[Upper + 1].At.Z - P[Upper + 2].At.Z);
									}
									KneeIn = std::min({KneeIn, P[CalfR].At.Y, -P[CalfL].At.Y});
									if (Seat)
									{
										Below = std::min(Below, ShouldersBelowView(P, O.Eye, O.EyeTip));
									}
								}
							}
						}
					}
				}
			}
			std::printf("-- %s%s, %d poses\n", FitNames[Fit], Seat ? " cockpit" : "", Poses);
			Check(W.Hand < 0.5, "wrists within 5 mm of their place on the steered bars, cm", W.Hand);
			Check(W.Knuckle < 0.05, "knuckles stay on the bar, cm", W.Knuckle);
			if (IsAero(Fit))
			{
				Check(Off < 0.5, "palms round the base bar in both views, cm", Off);
			}
			Check(W.Foot < 0.5, "feet within 5 mm of the pedals, cm", W.Foot);
			Check(W.FootTurn < 0.01, "shoes flush on the pedals, degrees", W.FootTurn);
			Check(W.Stretch < 0.05, "no bone stretches, cm", W.Stretch);
			Check(W.ElbowMin > 4.0 && W.ElbowMax < 126.0, "elbows never lock or fold", W.ElbowMin);
			// Steeper arms than seated, whose limit is 45; and steeper yet down to a base bar, at full rock and steer.
			Check(W.Wrist < (IsAero(Fit) ? 66.0 : 56.0), "wrists in range, degrees", W.Wrist);
			Check(W.Collar < 28.0, "shoulder blades in range, degrees", W.Collar); // 25 seated
			Check(W.HeadTurn < 45.0, "neck in range, degrees", W.HeadTurn);
			if (Seat)
			{
				Check(High < 8.0, "and stay down out of the cockpit view, cm over the wrists", High);
				Check(Below > 30.0, "shoulders under the cockpit view, degrees below its middle", Below);
			}
			else
			{
				Check(Ahead < 0.0, "right up, the elbows point back, not ahead", Ahead);
				Check(W.KneeMin > 15.0 && W.KneeMax < 152.0, "knees in range", W.KneeMin);
				Check(KneeIn > 3.0, "knees clear of the top tube, cm", KneeIn);
			}
		}

		// Right up at full rock: the hips are over the pedals and off the saddle, and the bike goes
		// side to side under a rider who all but doesn't.
		double Low[3] = {1e9, 1e9, 1e9}, High[3] = {-1e9, -1e9, -1e9}, Bars[2] = {1e9, -1e9}, Pushed = 1e9;
		double Forward = 1e9, Lift = 1e9;
		for (int Frame = 0; Frame < TakeFrames; ++Frame)
		{
			const FPose Was = Take(Fit, 1, Frame);
			FMotion M;
			M.Scale = 1.0;
			M.Stand.Body.Second.X = 1.0;
			M.Stand.Grip[0].Second.X = M.Stand.Grip[1].Second.X = IsAero(Fit) ? 1.0 : 0.0;
			FInput In;
			In.Scale = 1.0;
			In.Effort = 1.0;
			In.Crank = 2.0 * Pi * Frame / TakeFrames;
			In.Rock = In.BikeRoll = -8.0 * std::cos(In.Crank);
			FPose P = Was;
			Solve(P, ContactsOf(Was), M.Offsets(In), 0.0, TuneOf(Fit, false));
			const int Bones[3] = {Pelvis, Spine3, Head};
			for (int I = 0; I < 3; ++I)
			{
				const double Y = World(P, Bones[I], In.BikeRoll).Y - World(Was, Bones[I], 0.0).Y;
				Low[I] = std::min(Low[I], Y);
				High[I] = std::max(High[I], Y);
			}
			const double Bar = (FTurn{In.BikeRoll, 0.0, 0.0}.Rot() * FVec{45.0, 0.0, 95.0}).Y;
			Bars[0] = std::min(Bars[0], Bar);
			Bars[1] = std::max(Bars[1], Bar);
			if (Frame == 0) // the right leg pushing: the bike leans left, away from it
			{
				Pushed = Bar;
			}
			Forward = std::min(Forward, P[Pelvis].At.X - Was[Pelvis].At.X);
			Lift = std::min(Lift, P[Pelvis].At.Z - Was[Pelvis].At.Z);
		}
		std::printf("-- %s, right up\n", FitNames[Fit]);
		Check(Forward > 14.0 && Lift > 1.0, "the hips are off the saddle and over the pedals, cm forward", Forward);
		Check(Pushed < -5.0, "the bike leans away from the pushing leg, cm at the bars", Pushed);
		const double Travel = std::max({High[0] - Low[0], High[1] - Low[1], High[2] - Low[2]});
		Check(Bars[1] - Bars[0] > 20.0 && Travel < 0.3 * (Bars[1] - Bars[0]), "hips, chest and head stay put as the bars swing, cm", Travel);
	}
}

static void WholeRide()
{
	// Sit, stand, sit frame by frame: the contacts, and no jolt that riding steadily stood up hasn't.
	for (int Fit = 0; Fit < Fits; ++Fit)
	{
		for (bool bCut : {false, true}) // the rider sits when they please, or stops pedalling half way up
		{
			FRoad R = Road(0.95, 65.0, 0.09, 9.0);
			R.bAero = IsAero(Fit);
			FRide Ride;
			double HandOff = 0.0, FootOff = 0.0, Steady = 0.0, Moving = 0.0, HandJolt = 0.0, HipsFirst = 0.0;
			FVec Last[2][3], LastHand[2][2];
			int N = 0;
			bool bStopped = false;
			while (Ride.T < 45.0)
			{
				if (bCut && !bStopped && Ride.M.Stand.Up() > 0.5)
				{
					// The legs stop in about a third of a second, as the pawn eases them.
					bStopped = true;
					R.Cadence = [At = Ride.T](double T) { return 65.0 * (1.0 - SmoothStep((T - At) / 0.35)); };
				}
				Ride.Step(R, 1.0 / 60.0);
				const double Up = Ride.M.Stand.Up();
				const FOffsets O = Ride.M.Offsets(Ride.In);
				const FPose Was = Take(Fit, 1, 0);
				const FContacts On = ContactsOf(Was);
				FPose P = Was;
				Solve(P, On, O, 0.0, TuneOf(Fit, false));
				const FContacts Goal = Standing(On, O);
				++N;
				for (int S = 0; S < 2; ++S)
				{
					const FVec Hand = P[S ? HandR : HandL].At;
					HandOff = std::max(HandOff, Length(Hand - Goal.Hand[S].At));
					FootOff = std::max(FootOff, Length(P[S ? FootR : FootL].At - Goal.Foot[S].At));
					if (N > 2)
					{
						HandJolt = std::max(HandJolt, Length(Hand - LastHand[1][S] * 2.0 + LastHand[0][S]));
					}
					LastHand[0][S] = LastHand[1][S];
					LastHand[1][S] = Hand;
					// Off the extensions before the hips leave the saddle, and back only once they're down.
					if (IsAero(Fit) && O.Base[S] < 0.85)
					{
						HipsFirst = std::max(HipsFirst, Up);
					}
				}
				const int Bones[3] = {Pelvis, UpperArmR, Head};
				for (int I = 0; I < 3; ++I)
				{
					const FVec At = World(P, Bones[I], Ride.In.BikeRoll);
					if (N > 2)
					{
						double& Which = Up > 0.99 ? Steady : Moving;
						Which = std::max(Which, Length(At - Last[1][I] * 2.0 + Last[0][I]));
					}
					Last[0][I] = Last[1][I];
					Last[1][I] = At;
				}
			}
			std::printf("-- %s, %s\n", FitNames[Fit], bCut ? "stopping half way up" : "sit, stand, sit");
			Check(!Ride.Spells.empty() && Ride.Spells[0].Floor > 0.0, "up and down again, s", Ride.Spells.empty() ? -1.0 : Ride.Spells[0].Floor);
			Check(HandOff < 0.5 && FootOff < 0.5, "hands and feet held all the way, cm", std::max(HandOff, FootOff));
			Check(Moving < 0.12, "no jolt, cm a frame a frame", Moving);
			if (!bCut)
			{
				Check(Steady < 0.12, "nor stood up, cm a frame a frame", Steady);
			}
			Check(HandJolt < 0.25, "the hands move smoothly between grips, cm a frame a frame", HandJolt);
			if (IsAero(Fit))
			{
				Check(HipsFirst < 0.2, "the hands are on the base bar before the hips rise", HipsFirst);
			}
		}
	}
}

static void View()
{
	const auto Eye = [](double Scale)
	{
		FRoad R = Road(1.8, 95.0, 0.0, 38.0);
		R.Scale = Scale;
		const FRide Ride = Go(R, 8.0);
		return Ride.M.Offsets(Ride.In).Eye;
	};
	const FVec Low = Eye(0.6), Medium = Eye(1.0), High = Eye(1.5);
	Check(Medium.Z > 4.0 && Medium.Z < 7.0 && Medium.X > 2.0 && Medium.X < 6.0, "standing raises the view and moves it forward a little, cm", Medium.Z);
	Check(Low.Z < 0.7 * Medium.Z && High.Z > 1.3 * Medium.Z && High.Z < 9.0, "less at Low, more at High, cm", High.Z);
	Check(Medium.Y == 0.0, "and it never swings with the rock");
	// The fastest it goes, over the whole ride.
	FRide Ride;
	const FRoad R = Road(1.8, 95.0, 0.0, 38.0);
	double Was = 0.0, Rate = 0.0;
	for (int I = 0; I < 3600; ++I)
	{
		Ride.Step(R, 1.0 / 60.0);
		const double Z = Ride.M.Offsets(Ride.In).Eye.Z;
		Rate = std::max(Rate, std::abs(Z - Was) * 60.0);
		Was = Z;
	}
	Check(Rate < 15.0, "at an easy pace, cm a second", Rate);
}

// A standing rider, hands and feet placed afresh each frame, against the seated one's limit.
static void Cost()
{
	const FPose Was = Take(0, 1, 0);
	const FContacts On = ContactsOf(Was);
	FMotion M;
	FInput In;
	In.Dt = 1.0 / 60.0;
	In.Scale = 1.0;
	In.Effort = 1.0;
	In.Cadence = 65.0;
	In.Hold = 1;
	double Sum = 0.0;
	const auto Start = std::chrono::steady_clock::now();
	for (int I = 0; I < 2000; ++I)
	{
		In.Crank += 0.11;
		M.Step(In);
		const FOffsets O = M.Offsets(In);
		FPose P = Was;
		Solve(P, Standing(On, O), O, 3.0, RoadTune);
		Sum += P[HandL].At.X;
	}
	const double Ms = std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - Start).count() / 2000.0;
	Check(Sum > 0.0 && M.Stand.Up() > 0.99 && Ms < 0.1, "a standing rider costs under 0.1 ms, unoptimised", Ms);
}

int main()
{
	Triggers();
	Times();
	Workouts();
	Never();
	Transitions();
	Pose();
	WholeRide();
	View();
	Cost();
	std::printf("%s\n", Failures == 0 ? "PASS" : "FAILED");
	return Failures == 0 ? 0 : 1;
}
