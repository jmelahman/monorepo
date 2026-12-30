// Checks RiderMotion.h without the engine, on the real skeletons (tests/data/rider_takes.inc, from
// rider/dump_takes.py): the hands stay on the steered bars and the feet on the pedals in every pose,
// the joints stay in range, the result doesn't depend on the frame rate, and Off is the take as it
// was. Run with tests/run.sh.
#include "rider_fits.h"

// The TT bike's arm rests (bike/build_bike.py's AERO_PAD), right side: the middle of the padded
// hollow, the way it slopes and half its length.
constexpr FVec PadAt{36.45, 9.5, 91.79}, PadAlong{0.985, 0.0, 0.174};
constexpr double PadHalf = 4.6;
// From the elbow-to-wrist line down to the skin that bears on the rest, just ahead of the elbow
// in the takes, where both riders' meshes press at most 3.5 mm into the 8 mm of padding.
constexpr double ArmDeep = 2.2;

// Seated on the extensions: the bar runs through both fists, wrists nearly straight, and the
// forearms lie in their rests, neither through them nor off them, in the takes and in motion.
static void Aerobars()
{
	for (int Fit = 0; Fit < Fits; ++Fit)
	{
		for (int Seat = 0; IsAero(Fit) && Seat < 2; ++Seat)
		{
			double Fist = 0.0, Tilt = 0.0, Low = 1e9, High = -1e9, Aside = 0.0, Apart = 0.0, BendLeast = 180.0, BendMost = 0.0;
			int Poses = 0;
			for (int Which = Seat ? 3 : 0; Which < (Seat ? 4 : 3); ++Which)
			{
				for (int Frame = 0; Frame < TakeFrames; ++Frame)
				{
					const FPose Was = Take(Fit, Which, Frame);
					for (double Scale : {0.0, 0.6, 1.0, 1.5}) // 0 is the take itself
					{
						for (double Wind : {0.0, 1.0})
						{
							FMotion M;
							M.Time = 37.0 * ++Poses;
							M.BreathPhase = std::fmod(0.31 * Poses, 1.0);
							M.Labour = 0.5 * Which;
							M.Scale = Scale;
							M.Rough = 1.0;
							M.Pedalling.X = 1.0;
							M.Wind = M.Tuck.X = Wind;
							FInput In;
							In.Scale = Scale;
							In.Effort = std::min(Which, 2);
							In.Crank = 2.0 * Pi * Frame / TakeFrames;
							FPose P = Was;
							if (Scale > 0.0)
							{
								Solve(P, ContactsOf(Was), M.Offsets(In), 0.0, Seat ? AeroCockpitTune : AeroTune);
							}
							FVec Fore[2];
							for (int S = 0; S < 2; ++S)
							{
								const double Side = S ? 1.0 : -1.0;
								const int Hand = S ? HandR : HandL;
								const auto Mirror = [Side](const FVec& V) { return FVec{V.X, Side * V.Y, V.Z}; };
								const FVec Elbow = P[Hand - 1].At, Wrist = P[Hand].At;
								// How far the bar's line passes from the middle of the fist's hollow.
								const FVec Off = Wrist + PalmOf(P[Hand], S == 1) - Mirror(Extension.At);
								Fist = std::max(Fist, Length(Off - Mirror(Extension.Along) * Dot(Off, Mirror(Extension.Along))));
								Fore[S] = Unit(Wrist - Elbow, {1.0, 0.0, 0.0});
								Tilt = std::max(Tilt, AngleBetween(P[Hand - 1].Rot.Inverse() * P[Hand].Rot,
								                                   Was[Hand - 1].Rot.Inverse() * Was[Hand].Rot));
								for (double Along : {-PadHalf + 1.0, 0.0, PadHalf})
								{
									const FVec Pad = Mirror(PadAt) + PadAlong * Along;
									const FVec Over = Lerp(Elbow, Wrist, (Pad.X - Elbow.X) / (Wrist.X - Elbow.X));
									const double Up = (Over.Z - Pad.Z) * PadAlong.X;
									Low = std::min(Low, Up);
									High = std::max(High, Up);
									Aside = std::max(Aside, std::abs(Over.Y - Pad.Y));
								}
								BendLeast = std::min(BendLeast, Bent(P, Hand - 2));
								BendMost = std::max(BendMost, Bent(P, Hand - 2));
							}
							Apart = std::max(Apart, std::acos(std::clamp(Dot(Fore[0], Fore[1]), -1.0, 1.0)) / Rad);
						}
					}
				}
			}
			std::printf("-- %s%s on the extensions, %d poses\n", FitNames[Fit], Seat ? " cockpit" : "", Poses);
			Check(Fist < 0.3, "the extensions run through the fists, cm off", Fist);
			Check(Tilt < 10.0, "wrists stay near the take's, degrees", Tilt);
			Check(Low > ArmDeep - 0.3, "forearms lie on the rests, not in them, cm", Low - ArmDeep);
			Check(High < ArmDeep + 3.0, "nor off them, cm", High - ArmDeep);
			Check(Aside < 2.5, "and between their sides, cm from the middle", Aside);
			Check(Apart < 10.0, "forearms roughly parallel, degrees apart", Apart);
			std::printf("   elbows bent %.0f to %.0f degrees\n", BendLeast, BendMost);
		}
	}
}

// Between the extension and the base bar the forearm goes over its rest's raised edge, not through
// it: how deep any of the rest's hollow (bike/build_bike.py's arm_cup) comes into a round forearm.
static void Crossing()
{
	constexpr double Arm = 2.6, Half = 4.2, Wall = 1.7;
	for (int Fit = 0; Fit < Fits; ++Fit)
	{
		for (int Seat = 0; IsAero(Fit) && Seat < 2; ++Seat)
		{
			double Deep = -1e9;
			for (int Step = 0; Step <= 200; ++Step)
			{
				const int Frame = Step * 7 % TakeFrames;
				const FPose Was = Take(Fit, Seat ? 3 : 1, Frame);
				FMotion M;
				M.Time = 37.0 + Step;
				M.Scale = 1.0;
				M.Pedalling.X = 1.0;
				M.Stand.Grip[0].Second.X = M.Stand.Grip[1].Second.X = 0.005 * Step;
				FInput In;
				In.Scale = 1.0;
				In.Effort = 1.0;
				In.Crank = 2.0 * Pi * Frame / TakeFrames;
				FPose P = Was;
				Solve(P, ContactsOf(Was), M.Offsets(In), 0.0, Seat ? AeroCockpitTune : AeroTune);
				for (int S = 0; S < 2; ++S)
				{
					const FVec Elbow = P[S ? LowerArmR : LowerArmL].At, Fore = P[S ? HandR : HandL].At - Elbow;
					for (double Along = -1.0; Along < 1.01; Along += 0.2)
					{
						const double Wide = Half * (1.0 - 0.3 * std::pow(std::abs(Along), 4.0));
						for (double Out = -1.0; Out < 1.01; Out += 0.2)
						{
							const double Y = Wide * Out, Rise = Wall * (Y / Half) * (Y / Half);
							const FVec At = PadAt + PadAlong * (PadHalf * Along) + FVec{-PadAlong.Z * Rise, Y, PadAlong.X * Rise};
							const FVec Off = FVec{At.X, S ? At.Y : -At.Y, At.Z} - Elbow;
							const double T = std::clamp(Dot(Off, Fore) / Dot(Fore, Fore), 0.0, 1.0);
							Deep = std::max(Deep, Arm - Length(Off - Fore * T));
						}
					}
				}
			}
			std::printf("-- %s, %s, between the grips\n", FitNames[Fit], Seat ? "over the bars" : "from outside");
			// The rest gives 8 mm; the remainder is a brush of its edge as the hand leaves.
			Check(Deep < 1.5, "forearms clear the rests' edges, cm deep", Deep);
		}
	}
}

// Bare hands in Chase and all cockpit grips share the twist without moving the hands.
static void BareArms()
{
	for (int Fit = 0; Fit < Fits; ++Fit)
	{
		for (int Seat = 0; Seat < 2; ++Seat)
		{
			const FTune Tune = Seat ? (IsAero(Fit) ? AeroCockpitTune : CockpitTune) : (IsAero(Fit) ? AeroTune : RoadTune);
			double Held = 0.0, Turned = 0.0, Stretch = 0.0, Most = 0.0, Left = 0.0, ShareError = 0.0, Sunk = 0.0, Level = 0.0;
			for (int Which = Seat ? 3 : 0; Which < (Seat ? 4 : 3); ++Which)
			{
				for (int Frame = 0; Frame < TakeFrames; ++Frame)
				{
					for (double Steer : {-10.0, 0.0, 10.0})
					{
						FMotion M;
						M.Time = 37.0 * (Frame + 1);
						M.Scale = M.Pedalling.X = 1.0;
						FInput In;
						In.Scale = 1.0;
						In.Effort = std::min(Which, 2);
						In.Crank = 2.0 * Pi * Frame / TakeFrames;
						FPose Was = Take(Fit, Which, Frame);
						const FContacts HeldOn = ContactsOf(Was);
						if (Seat)
						{
							SettleShoulders(Was, UpperAtRest, Tune);
						}
						Solve(Was, HeldOn, M.Offsets(In), Steer, Tune);
						FPose P = Was;
						RollForearms(P, HandAtRest, {Tune.BareDrop, Tune.BareDrop}, Tune.bOver);
						for (int S = 0; S < 2; ++S)
						{
							const int Hand = S ? HandR : HandL;
							const double Before = TwistOf(Was, Hand, HandAtRest[S]), After = TwistOf(P, Hand, HandAtRest[S]);
							Held = std::max(Held, Length(P[Hand].At - Was[Hand].At));
							Turned = std::max(Turned, AngleBetween(P[Hand].Rot, Was[Hand].Rot));
							Most = std::max(Most, std::abs(Before));
							Left = std::max(Left, std::abs(After));
							ShareError = std::max(ShareError, std::abs(After - Before / (Seat ? 3.0 : 2.0)));
							for (int Bone : {Hand, Hand - 1})
							{
								Stretch = std::max(Stretch, std::abs(Length(P[Bone].At - P[Bone - 1].At) -
								                                     Length(Was[Bone].At - Was[Bone - 1].At)));
							}
							const FVec Sink = Was[Hand - 1].At - P[Hand - 1].At;
							Sunk = std::max(Sunk, Sink.Z);
							Level = std::max(Level, std::abs(Sink.Z - Tune.BareDrop));
						}
					}
				}
			}
			std::printf("-- %s%s, bare arms, hands turned %.0f degrees\n", FitNames[Fit], Seat ? " cockpit" : "", Most);
			Check(Held < 1e-6 && Turned < 1e-4, "bare hands stay on the bars, cm", Held);
			Check(Most > 25.0 && Left < 50.0, "the wrist's twist is shared out, degrees left", Left);
			Check(ShareError < 3.0, "wrist retains its share, degrees off", ShareError);
			Check(Stretch < 1e-6, "no arm bone stretches, cm", Stretch);
			Check(Level < 0.1, "the elbows sink on to the rests, or stay, cm", Sunk);
		}
	}
}

// Bind rotations against the clavicles, from the common rig. The folded cockpit winds
// both the shoulders and wrists even when all procedural motion is off.
static void CockpitArms()
{
	for (int Fit = 0; Fit < Fits; ++Fit)
	{
		const FPose Was = Take(Fit, 3, 0);
		FPose P = Was;
		SettleShoulders(P, UpperAtRest, IsAero(Fit) ? AeroCockpitTune : CockpitTune);
		const double Drop = IsAero(Fit) ? AeroCockpitTune.BareDrop : 0.0;
		RollForearms(P, HandAtRest, {Drop, Drop}, true);
		std::printf("-- %s cockpit\n", FitNames[Fit]);
		for (int S = 0; S < 2; ++S)
		{
			const int Hand = S ? HandR : HandL, Upper = Hand - 2;
			const auto Shoulder = [&](const FPose& Pose)
			{
				return AngleBetween(Pose[Upper].Rot, Pose[Upper - 1].Rot * UpperAtRest[S].Normal());
			};
			Check(Shoulder(P) < Shoulder(Was) - 30.0 && Shoulder(P) < 115.0, "less shoulder compression, degrees", Shoulder(P));
			Check(std::abs(TwistOf(P, Hand, HandAtRest[S])) < 31.0, "wrist roll, degrees", TwistOf(P, Hand, HandAtRest[S]));
			Check(Length(P[Hand].At - Was[Hand].At) < 1e-6 && AngleBetween(P[Hand].Rot, Was[Hand].Rot) < 1e-4,
			      "the glove stays on the grip");
			for (int Bone : {Upper, Hand - 1})
			{
				const FVec Local = Was[Bone].Rot.Inverse() * (Was[Bone + 1].At - Was[Bone].At);
				const double Error = Length(P[Bone].At + P[Bone].Rot * Local - P[Bone + 1].At);
				Check(Error < 1e-5, "joint stays at the end of its bone, cm", Error);
			}
		}
	}
}

int main()
{
	CockpitArms();
	Aerobars();
	Crossing();
	BareArms();
	// Every fit, effort, crank angle, steer, bend and Motion level at once, at moments all through
	// the drifts: the hands and feet, and the joints.
	for (int Fit = 0; Fit < Fits; ++Fit)
	{
		for (int Seat = 0; Seat < 2; ++Seat) // the whole rider, then the arms over the bars
		{
			const FTune Tune = Seat ? (IsAero(Fit) ? AeroCockpitTune : CockpitTune)
			                        : (IsAero(Fit) ? AeroTune : RoadTune);
			FWorst W;
			double Below = 180.0;
			int Poses = 0;
			for (double Effort = 0.0; Effort <= 2.0; Effort += Seat ? 1.0 : 0.25)
			{
				for (int Frame = 0; Frame < TakeFrames; ++Frame)
				{
					const int Low = std::min(int(Effort), 1);
					const FPose A = Take(Fit, Seat ? 3 : Low, Seat ? 0 : Frame);
					const FPose B = Take(Fit, Seat ? 3 : Low + 1, Seat ? 0 : Frame);
					const FPose Was = Blend(A, B, Effort - Low);
					const FContacts On = Mix(ContactsOf(A), ContactsOf(B), Effort - Low);
					for (double Steer : {-21.5, -7.0, -1.0, 0.0, 1.0, 7.0, 21.5})
					{
						for (double Bend : {-1.0, -0.5, 0.0, 0.5, 1.0})
						{
							for (double Scale : {0.6, 1.0, 1.5})
							{
								FMotion M;
								M.Time = 37.0 * ++Poses;
								M.BreathPhase = std::fmod(0.31 * Poses, 1.0);
								M.Labour = Effort * 0.5;
								M.Scale = Scale;
								M.Rough = 1.0;
								M.Turn.X = M.Gaze.X = Bend;
								M.Pedalling.X = Poses % 3 ? 1.0 : 0.0;
								M.Coasting.X = 1.0 - M.Pedalling.X;
								// A third slow, a third in full wind, a third in full wind and settled low.
								M.Wind = Poses / 3 % 3 ? 1.0 : 0.0;
								M.Tuck.X = Poses / 3 % 3 == 2 ? 1.0 : 0.0;
								FInput In;
								In.Scale = Scale;
								In.Effort = Effort;
								In.Crank = 2.0 * Pi * Frame / TakeFrames;
								In.BikeRoll = 18.0 * Bend;
								FPose P = Was;
								Solve(P, On, M.Offsets(In), Steer, Tune);
								Measure(W, Was, P, On, Steer);
								if (Seat && std::abs(Steer) < 8.0)
								{
									Below = std::min(Below, ShouldersBelowView(P));
								}
							}
						}
					}
				}
			}
			std::printf("-- %s%s, %d poses\n", FitNames[Fit], Seat ? " cockpit" : "", Poses);
			Check(W.Hand < 0.5, "wrists within 5 mm of their place on the steered bars, cm", W.Hand);
			Check(W.Knuckle < 0.05, "knuckles stay on the bar, cm", W.Knuckle);
			Check(W.Foot < 0.5, "feet within 5 mm of the pedals, cm", W.Foot);
			Check(W.FootTurn < 0.01, "shoes flush on the pedals, degrees", W.FootTurn);
			Check(W.Stretch < 0.05, "no bone stretches, cm", W.Stretch);
			Check(W.ElbowMin > 4.0 && W.ElbowMax < 126.0, "elbows never lock or fold", W.ElbowMin);
			Check(W.KneeMin > 20.0 && W.KneeMax < 152.0, "knees in range", W.KneeMin);
			Check(W.Wrist < 45.0, "wrists in range, degrees", W.Wrist);
			Check(W.Collar < 25.0, "shoulder blades in range, degrees", W.Collar);
			Check(W.HeadTurn < 45.0, "neck in range, degrees", W.HeadTurn);
			Check(W.Saddle < 3.0, "hips on the saddle, cm", W.Saddle);
			if (Seat)
			{
				Check(Below > 30.0, "shoulders under the cockpit view, degrees below its middle", Below);
			}
		}
	}

	// Off and straight: the take, whatever the ride is doing.
	{
		double Worst = 0.0;
		for (int Fit = 0; Fit < Fits; ++Fit)
		{
			for (int Which = 0; Which < 4; ++Which)
			{
				FMotion M;
				FInput In;
				In.Dt = 1.0 / 60.0;
				In.Effort = 2.0;
				In.Speed = 12.0;
				In.CurveSoon = In.CurveExit = 0.05;
				In.BikeRoll = 10.0;
				for (int I = 0; I < 200; ++I)
				{
					M.Step(In);
				}
				const FPose Was = Take(Fit, Which, 3);
				FPose P = Was;
				Solve(P, ContactsOf(Was), M.Offsets(In), 0.0, IsAero(Fit) ? AeroTune : RoadTune);
				for (int I = 0; I < BoneCount; ++I)
				{
					Worst = std::max({Worst, Length(P[I].At - Was[I].At), 0.1 * AngleBetween(P[I].Rot, Was[I].Rot)});
				}
			}
		}
		Check(Worst < 1e-3, "Motion Off is the take as it was, cm", Worst);
	}

	// A ride through an S-bend, for the checks on time: straight, right, left, straight.
	const auto Curve = [](double T) { return T < 4.0 ? 0.0 : T < 8.0 ? 0.02 : T < 12.0 ? -0.02 : 0.0; };
	const auto Ride = [&](double Fps, double Until, std::uint32_t Seed, std::vector<FPose>* Frames = nullptr,
	                      double PauseAt = -1.0)
	{
		FMotion M;
		M.Seed = Seed;
		FPose P;
		double T = 0.0;
		const int Steps = int(std::lround(Until * Fps));
		for (int I = 0; I < Steps; ++I)
		{
			FInput In;
			In.Dt = 1.0 / Fps;
			T = (I + 1) / Fps;
			In.Scale = 1.0;
			In.Crank = 2.0 * Pi * 85.0 / 60.0 * T;
			In.Cadence = 85.0;
			In.Effort = 1.0;
			In.Speed = 10.0;
			In.CurveSoon = Curve(T + LeanLead);
			In.CurveExit = Curve(T + 1.8);
			In.Rough = 0.5;
			M.Step(In);
			if (PauseAt >= 0.0 && T >= PauseAt)
			{
				PauseAt = -1.0;
				for (int J = 0; J < 100; ++J)
				{
					FInput Held = In;
					Held.Dt = 0.0;
					M.Step(Held);
				}
			}
			const FPose Was = Take(0, 1, 0);
			P = Was;
			Solve(P, ContactsOf(Was), M.Offsets(In), 0.0, RoadTune);
			if (Frames)
			{
				Frames->push_back(P);
			}
		}
		return P;
	};
	const auto Apart = [](const FPose& A, const FPose& B)
	{
		double D = 0.0;
		for (int I = 0; I < BoneCount; ++I)
		{
			D = std::max(D, Length(A[I].At - B[I].At));
		}
		return D;
	};
	for (double Until : {3.0, 5.0, 9.0, 15.0})
	{
		const FPose Fine = Ride(240.0, Until, 606);
		Check(Apart(Ride(30.0, Until, 606), Fine) < 0.12, "30 fps rides as 240 does, cm", Apart(Ride(30.0, Until, 606), Fine));
		Check(Apart(Ride(60.0, Until, 606), Fine) < 0.06, "60 fps rides as 240 does, cm", Apart(Ride(60.0, Until, 606), Fine));
	}
	Check(Apart(Ride(60.0, 9.0, 606), Ride(60.0, 9.0, 606)) == 0.0, "the same seed repeats exactly");
	Check(Apart(Ride(60.0, 9.0, 606), Ride(60.0, 9.0, 7)) > 0.05, "another seed doesn't");
	Check(Apart(Ride(60.0, 9.0, 606, nullptr, 5.0), Ride(60.0, 9.0, 606)) == 0.0, "a pause leaves no trace");

	// Nothing pops: at 60 fps no joint's speed changes sharply between frames.
	{
		std::vector<FPose> F;
		Ride(60.0, 16.0, 606, &F);
		double Jump = 0.0, Hands = 0.0;
		for (std::size_t I = 2; I < F.size(); ++I)
		{
			for (int B = 0; B < BoneCount; ++B)
			{
				Jump = std::max(Jump, Length(F[I][B].At - F[I - 1][B].At * 2.0 + F[I - 2][B].At));
			}
			for (int B : {HandL, HandR})
			{
				Hands = std::max(Hands, Length(F[I][B].At - F[I - 1][B].At));
			}
		}
		Check(Jump < 0.06, "no joint's speed jumps between frames, cm", Jump);
		Check(Hands < 0.02, "the hands are still on the bars, cm a frame", Hands);
	}

	// Into a right bend: the rider goes before the bike, drops the inside elbow, looks to the exit
	// and holds the head nearer level than the bike.
	{
		FMotion M;
		FInput In;
		In.Dt = 1.0 / 60.0;
		In.Scale = 1.0;
		In.Effort = 1.0;
		In.Speed = 10.0;
		double Bike = 0.0, BikeHalf = -1.0, RiderHalf = -1.0;
		for (double T = 0.0; T < 8.0; T += In.Dt)
		{
			const auto Right = [](double At) { return At < 4.0 ? 0.0 : 0.024; };
			In.CurveSoon = Right(T + LeanLead);
			In.CurveExit = Right(T + 1.8);
			const double Lean = std::min(std::atan(100.0 * Right(T) / 9.81) / Rad, 13.5);
			Bike += (Lean - Bike) * (1.0 - std::exp(-In.Dt / 0.35)); // as ARidePawn::Place eases it
			In.BikeRoll = Bike;
			M.Step(In);
			BikeHalf = BikeHalf < 0.0 && Bike > 6.7 ? T : BikeHalf;
			RiderHalf = RiderHalf < 0.0 && M.Turn.X > 0.5 ? T : RiderHalf;
		}
		Check(BikeHalf - RiderHalf > 0.15 && BikeHalf - RiderHalf < 0.7, "the rider leans just before the bike, s",
		      BikeHalf - RiderHalf);
		const FPose Was = Take(0, 1, 0);
		FPose P = Was;
		Solve(P, ContactsOf(Was), M.Offsets(In), 0.0, RoadTune);
		const double Inner = P[LowerArmR].At.Z - Was[LowerArmR].At.Z, Outer = P[LowerArmL].At.Z - Was[LowerArmL].At.Z;
		Check(Inner < -0.5 && Inner < Outer - 0.5, "the inside elbow drops, cm", Inner);
		Check(P[UpperArmR].At.Z < P[UpperArmL].At.Z - 0.5, "the inside shoulder is the lower, cm",
		      P[UpperArmR].At.Z - P[UpperArmL].At.Z);
		// Roll of the head against the world: the bike's lean and the head's own turn.
		const FRot Turned = P[Head].Rot * Was[Head].Rot.Inverse();
		const FVec Up = Turned * FVec{0.0, 0.0, 1.0}, Nose = Turned * FVec{1.0, 0.0, 0.0};
		const double HeadLean = Bike + std::atan2(Up.Y, Up.Z) / Rad;
		Check(HeadLean > 0.0 && HeadLean < 0.75 * Bike, "the head stays nearer level than the bike, degrees", HeadLean);
		Check(Nose.Y > 0.05, "the head turns to the exit", Nose.Y);
	}

	// Coasting in a hard bend puts the outside pedal down; an easy bend leaves the crank alone.
	{
		for (double Bend : {-0.9, 0.9})
		{
			double Worst = 0.0;
			for (double Start = 0.0; Start < 6.28; Start += 0.3)
			{
				double Crank = Start;
				for (int I = 0; I < 180; ++I)
				{
					Crank = OutsidePedalDown(Crank, Bend, 1.0 / 60.0);
				}
				const double Outside = -std::sin(Crank) * (Bend < 0.0 ? 1.0 : -1.0); // its height, -1 lowest
				Worst = std::max(Worst, Outside + 1.0);
			}
			Check(Worst < 0.01, Bend < 0.0 ? "left bend, right pedal down" : "right bend, left pedal down", Worst);
		}
		Check(OutsidePedalDown(1.0, 0.2, 0.1) == 1.0, "an easy bend leaves the crank alone");
		Check(OutsidePedalDown(1.0, 0.9, 0.0) == 1.0, "a pause leaves the crank alone");
	}

	// Subtle when easy, laboured when hard, and never a loop.
	{
		const auto Travel = [](double Effort)
		{
			FMotion M;
			FInput In;
			In.Dt = 1.0 / 60.0;
			In.Scale = 1.0;
			In.Effort = Effort;
			double Low = 1e9, High = -1e9;
			const FPose Was = Take(0, 1, 0);
			for (int I = 0; I < 3600; ++I)
			{
				M.Step(In);
				FPose P = Was;
				Solve(P, ContactsOf(Was), M.Offsets(In), 0.0, RoadTune);
				Low = std::min(Low, P[UpperArmL].At.Z);
				High = std::max(High, P[UpperArmL].At.Z);
			}
			return High - Low;
		};
		const double Easy = Travel(0.0), Hard = Travel(2.0);
		Check(Easy > 0.2 && Easy < 2.5, "easy, the shoulders move a little, cm", Easy);
		Check(Hard > 1.3 * Easy && Hard < 5.0, "hard, they move more, cm", Hard);
		double Best = 0.0; // the closest any later stretch comes to repeating the first 20 s
		for (double Lag = 20.0; Lag < 600.0; Lag += 0.5)
		{
			double XY = 0.0, XX = 0.0, YY = 0.0;
			for (double T = 0.0; T < 20.0; T += 0.25)
			{
				const double X = Noise(T / 5.3, 2, 606) + Noise(T / 4.7, 3, 606);
				const double Y = Noise((T + Lag) / 5.3, 2, 606) + Noise((T + Lag) / 4.7, 3, 606);
				XY += X * Y;
				XX += X * X;
				YY += Y * Y;
			}
			Best = std::max(Best, XY / std::sqrt(XX * YY));
		}
		Check(Best < 0.995, "the drift doesn't come round again in ten minutes", Best);
	}

	// Speed's own layer, at the four corners of slow and fast by easy and hard.
	{
		struct FSeen
		{
			double Shake = 0.0, Drop = 0.0, Elbow = 0.0, HandOff = 0.0, FootOff = 0.0, Jump = 0.0, HeadTurn = 0.0;
		};
		// A minute at each, against the same moments without speed's part.
		const auto Corner = [](int Fit, double Kph, double Effort)
		{
			FMotion M;
			FInput In;
			In.Dt = 1.0 / 60.0;
			In.Scale = 1.0;
			In.Effort = Effort;
			In.Speed = Kph / 3.6;
			In.Cadence = Effort > 0.5 ? 90.0 : 0.0;
			const FPose Was = Take(Fit, Effort > 1.0 ? 2 : 0, 0);
			const FContacts On = ContactsOf(Was);
			FSeen Seen;
			FPose Last[2];
			double N = 0.0;
			for (int I = 0; I < 3900; ++I)
			{
				In.Crank += In.Cadence / 60.0 * 2.0 * Pi * In.Dt;
				M.Step(In);
				if (I < 300)
				{
					continue;
				}
				const FOffsets O = M.Offsets(In);
				FMotion Calm = M; // the same moment without speed's part
				Calm.Wind = Calm.Tuck.X = 0.0;
				const FOffsets Without = Calm.Offsets(In);
				Seen.Shake = std::max({Seen.Shake, std::abs(O.Head.Yaw - Without.Head.Yaw), std::abs(O.Head.Pitch - Without.Head.Pitch),
				                       std::abs(O.Spine.Roll - Without.Spine.Roll)});
				FPose P = Was;
				Solve(P, On, O, 0.0, IsAero(Fit) ? AeroTune : RoadTune);
				N += 1.0;
				Seen.Drop += Was[UpperArmL].At.Z - P[UpperArmL].At.Z;
				Seen.Elbow += Bent(P, UpperArmL) - Bent(Was, UpperArmL);
				Seen.HeadTurn = std::max(Seen.HeadTurn, AngleBetween(P[Head].Rot, Was[Head].Rot));
				for (int S = 0; S < 2; ++S)
				{
					Seen.HandOff = std::max(Seen.HandOff, Length(P[S ? HandR : HandL].At - On.Hand[S].At));
					Seen.FootOff = std::max(Seen.FootOff, Length(P[S ? ThighR + 2 : ThighL + 2].At - On.Foot[S].At));
				}
				if (N > 2.0)
				{
					for (int B : {UpperArmL, UpperArmR, LowerArmL, LowerArmR, Head})
					{
						Seen.Jump = std::max(Seen.Jump, Length(P[B].At - Last[1][B].At * 2.0 + Last[0][B].At));
					}
				}
				Last[0] = Last[1];
				Last[1] = P;
			}
			Seen.Drop /= N;
			Seen.Elbow /= N;
			return Seen;
		};
		const FSeen SlowEasy = Corner(0, 18.0, 0.0), SlowHard = Corner(0, 12.0, 2.0);
		const FSeen FastEasy = Corner(0, 65.0, 0.0), FastHard = Corner(0, 65.0, 2.0);
		Check(SlowEasy.Shake == 0.0, "slow and easy has none of speed's movement", SlowEasy.Shake);
		Check(SlowHard.Shake == 0.0, "slow and hard, a climb, has none either", SlowHard.Shake);
		Check(FastEasy.Shake > 0.5 && FastEasy.Shake < 3.0, "fast and easy, the wind moves the rider a little, degrees", FastEasy.Shake);
		Check(FastHard.Shake > 0.3 && FastHard.Shake < FastEasy.Shake, "fast and hard, less, on top of the stroke, degrees", FastHard.Shake);
		Check(FastEasy.Drop > SlowEasy.Drop + 2.0, "fast and easy, the shoulders settle lower, cm", FastEasy.Drop - SlowEasy.Drop);
		Check(FastEasy.Elbow > SlowEasy.Elbow + 5.0, "and the elbows bend, degrees", FastEasy.Elbow - SlowEasy.Elbow);
		Check(std::abs(FastHard.Drop - SlowHard.Drop) < 0.5, "pedalling hard at speed doesn't settle low, cm", FastHard.Drop - SlowHard.Drop);
		for (const FSeen* Each : {&SlowEasy, &SlowHard, &FastEasy, &FastHard})
		{
			Check(Each->HandOff < 0.5 && Each->FootOff < 0.5, "hands and feet held, cm", std::max(Each->HandOff, Each->FootOff));
			Check(Each->Jump < 0.06, "nothing shakes, cm a frame a frame", Each->Jump);
			Check(Each->HeadTurn < 12.0, "the head stays calm, degrees", Each->HeadTurn);
		}
		int Tt = 0;
		while (!IsAero(Tt))
		{
			++Tt;
		}
		const double TtDrop = Corner(Tt, 65.0, 0.0).Drop - Corner(Tt, 18.0, 0.0).Drop;
		Check(TtDrop > 0.0 && TtDrop < 0.6 * (FastEasy.Drop - SlowEasy.Drop), "a TT rider, low already, settles less, cm", TtDrop);
		Check(WindOf(35.0 / 3.6) == 0.0 && WindOf(70.0 / 3.6) == 1.0, "the wind starts at 35 km/h");
	}

	// Into the settled posture and out of it: smoothly, and up again for the legs, the brakes or a bend.
	{
		const auto Descend = [](double Fps, double Until, double Effort, double Bend, double Brake, double* Most = nullptr)
		{
			FMotion M;
			FInput In;
			In.Dt = 1.0 / Fps;
			In.Scale = 1.0;
			double Was = 0.0;
			for (int I = 0; I < int(std::lround(Until * Fps)); ++I)
			{
				const double T = I / Fps;
				In.Speed = std::min(5.0 + 1.5 * T, 16.0) - (T > 14.0 ? Brake * (T - 14.0) : 0.0);
				In.Effort = T > 14.0 ? Effort : 0.0;
				In.CurveSoon = T > 14.0 ? Bend : 0.0;
				M.Step(In);
				if (Most)
				{
					*Most = std::max(*Most, std::abs(M.Tuck.X - Was) * Fps);
				}
				Was = M.Tuck.X;
			}
			return M.Tuck.X;
		};
		double Rate = 0.0;
		const double Settled = Descend(60.0, 14.0, 0.0, 0.0, 0.0);
		Check(Settled > 0.9, "a fast, easy descent settles the rider low", Settled);
		Check(Descend(60.0, 17.0, 1.5, 0.0, 0.0, &Rate) < 0.05, "pedalling hard brings the rider up", Descend(60.0, 17.0, 1.5, 0.0, 0.0));
		Check(Descend(60.0, 16.5, 0.0, 0.0, 2.0, &Rate) < 0.25, "so does braking", Descend(60.0, 16.5, 0.0, 0.0, 2.0));
		Check(Descend(60.0, 17.0, 0.0, 0.02, 0.0, &Rate) < 0.6, "and a bend, partly", Descend(60.0, 17.0, 0.0, 0.02, 0.0));
		Check(Rate < 1.0, "never at a jerk, of the way a second", Rate);
		Check(std::abs(Descend(30.0, 8.0, 0.0, 0.0, 0.0) - Descend(240.0, 8.0, 0.0, 0.0, 0.0)) < 0.02,
		      "30 fps settles as 240 does", Descend(30.0, 8.0, 0.0, 0.0, 0.0) - Descend(240.0, 8.0, 0.0, 0.0, 0.0));
	}

	// Coasting fast holds the pedals level; slow, pedalling or in a hard bend leaves them.
	{
		FMotion M;
		M.Coasting.X = 1.0;
		M.Pace.X = 16.0;
		double Worst = 0.0;
		for (double Start = 0.0; Start < 6.28; Start += 0.3)
		{
			double Crank = Start;
			for (int I = 0; I < 180; ++I)
			{
				Crank = LevelPedals(Crank, PedalsLevel(M), 1.0 / 60.0);
			}
			Worst = std::max(Worst, std::abs(std::sin(Crank)));
		}
		Check(Worst < 0.01, "coasting fast, the pedals come level", Worst);
		M.Turn.X = 0.5;
		Check(PedalsLevel(M) == 0.0, "but not in a hard bend");
		M.Turn.X = 0.0;
		M.Pace.X = 8.0;
		Check(PedalsLevel(M) == 0.0, "nor when slow");
	}

	{
		const FPose Was = Take(0, 1, 0);
		const FContacts On = ContactsOf(Was);
		FMotion M;
		FInput In;
		In.Dt = 1.0 / 60.0;
		In.Scale = 1.0;
		In.Effort = 1.0;
		double Sum = 0.0;
		const auto Start = std::chrono::steady_clock::now();
		for (int I = 0; I < 2000; ++I)
		{
			M.Step(In);
			FPose P = Was;
			Solve(P, On, M.Offsets(In), 3.0, RoadTune);
			Sum += P[HandL].At.X;
		}
		const double Ms = std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now() - Start).count() / 2000.0;
		Check(Sum > 0.0 && Ms < 0.1, "a rider costs under 0.1 ms, unoptimised", Ms);
	}

	std::printf("%s\n", Failures == 0 ? "PASS" : "FAILED");
	return Failures == 0 ? 0 : 1;
}
