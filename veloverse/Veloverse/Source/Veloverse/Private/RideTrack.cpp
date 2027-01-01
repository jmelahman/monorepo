#include "RideTrack.h"

#include "LineFit.h"

#include "Algo/BinarySearch.h"

float URideTrack::Length() const
{
	if (Centre.Num() < 2)
	{
		return 0.f;
	}
	return (bClosed ? Centre.Num() : Centre.Num() - 1) * Step;
}

float URideTrack::Wrap(float S) const
{
	const float L = Length();
	if (L <= 0.f)
	{
		return 0.f;
	}
	return bClosed ? FMath::Fmod(FMath::Fmod(S, L) + L, L) : FMath::Clamp(S, 0.f, L);
}

int32 URideTrack::Index(int32 I) const
{
	const int32 N = Centre.Num();
	return bClosed ? ((I % N) + N) % N : FMath::Clamp(I, 0, N - 1);
}

void URideTrack::At(float S, FVector& OutPosition, float& OutYaw) const
{
	if (Centre.Num() < 2)
	{
		OutPosition = Centre.Num() ? Centre[0] : FVector::ZeroVector;
		OutYaw = 0.f;
		return;
	}
	S = Wrap(S);
	const float F = S / Step;
	const int32 I = bClosed ? FMath::Min(FMath::FloorToInt32(F), Centre.Num() - 1)
	                        : FMath::Min(FMath::FloorToInt32(F), Centre.Num() - 2);
	const float T = F - I;
	// C2-continuous uniform cubic B-spline across the 1 m polyline vertices: smooths out
	// 1 cm quantization zig-zag in routes.json with continuous position, tangent, AND curvature
	// so neither the bike nor rear wheel ever jitters or fishtails at 1 m sample boundaries.
	const FVector P0 = Centre[Index(I - 1)];
	const FVector P1 = Centre[I];
	const FVector P2 = Centre[Index(I + 1)];
	const FVector P3 = Centre[Index(I + 2)];
	const float U = 1.f - T;
	const float T2 = T * T;
	const float T3 = T2 * T;
	OutPosition = (U * U * U * P0 +
	               (3.f * T3 - 6.f * T2 + 4.f) * P1 +
	               (-3.f * T3 + 3.f * T2 + 3.f * T + 1.f) * P2 +
	               T3 * P3) *
	              (1.f / 6.f);
	// C2-continuous uniform cubic B-spline of 10 m chords for OutYaw: 5x less sensitive to
	// 1 cm polyline quantization than a 2 m derivative, eliminating rhythmic 1 m lateral
	// jogs in Point(S, Lateral) and bike FrameYaw on straight roads.
	auto Chord = [this](int32 K)
	{
		return Centre[Index(K + 5)] - Centre[Index(K - 5)];
	};
	const FVector Along = (U * U * U * Chord(I - 1) +
	                       (3.f * T3 - 6.f * T2 + 4.f) * Chord(I) +
	                       (-3.f * T3 + 3.f * T2 + 3.f * T + 1.f) * Chord(I + 1) +
	                       T3 * Chord(I + 2)) *
	                      (1.f / 6.f);
	OutYaw = FMath::RadiansToDegrees(FMath::Atan2(Along.Y, Along.X));
}

void URideTrack::Smooth(float S, FVector& OutPosition, float& OutYaw) const
{
	At(S, OutPosition, OutYaw);
	const int32 N = Centre.Num();
	if (N < 2)
	{
		return;
	}
	const float F = Wrap(S) / Step;
	const int32 I = FMath::Min(FMath::FloorToInt32(F), bClosed ? N - 1 : N - 2);
	const auto PointAt = [this, N](int32 J, double& X, double& Y)
	{
		FVector P = Centre[Index(J)];
		if (!bClosed && (J < 0 || J >= N))
		{
			// Past either end the road runs on as it came, so the bike doesn't bunch up there.
			const int32 End = J < 0 ? 0 : N - 1;
			P = 2.0 * Centre[End] - Centre[Index(2 * End - J)];
		}
		X = P.X;
		Y = P.Y;
	};
	const Veloverse::FLineFit Fit = Veloverse::FitLine(PointAt, I, F - I);
	OutPosition.X = Fit.X;
	OutPosition.Y = Fit.Y;
	if (FMath::Square(Fit.DX) + FMath::Square(Fit.DY) > 1.0)
	{
		OutYaw = static_cast<float>(FMath::RadiansToDegrees(FMath::Atan2(Fit.DY, Fit.DX)));
	}
}

FVector URideTrack::Point(float S, float Lateral, float Up) const
{
	FVector P;
	float Yaw;
	At(S, P, Yaw);
	const float R = FMath::DegreesToRadians(Yaw);
	return FVector(P.X - FMath::Sin(R) * Lateral, P.Y + FMath::Cos(R) * Lateral, P.Z + Up);
}

float URideTrack::Height(float S) const
{
	FVector P;
	float Yaw;
	At(S, P, Yaw);
	return P.Z;
}

float URideTrack::Grade(float S, float Span) const
{
	const float Half = Span * 0.5f;
	float Back = S - Half, Ahead = S + Half;
	if (!bClosed)
	{
		Back = FMath::Max(Back, 0.f);
		Ahead = FMath::Min(Ahead, Length());
	}
	const float Run = Ahead - Back;
	return Run > 1.f ? (Height(Ahead) - Height(Back)) / Run : 0.f;
}

float URideTrack::Nearest(const FVector& Where) const
{
	int32 Best = 0;
	double BestDistance = TNumericLimits<double>::Max();
	for (int32 I = 0; I < Centre.Num(); ++I)
	{
		const double D = FVector::DistSquared2D(Centre[I], Where);
		if (D < BestDistance)
		{
			BestDistance = D;
			Best = I;
		}
	}
	return Best * Step;
}

FRideWeather URideTrack::WeatherAt(float Metres) const
{
	if (Weather.Num() == 0)
	{
		return FRideWeather();
	}
	if (Metres <= Weather[0].Metres)
	{
		return Weather[0];
	}
	if (Metres >= Weather.Last().Metres)
	{
		return Weather.Last();
	}
	// Rows are a few metres apart, so straight interpolation is close to the sim's easing.
	const int32 Hi = Algo::UpperBoundBy(Weather, Metres, &FRideWeather::Metres);
	const FRideWeather& A = Weather[Hi - 1];
	const FRideWeather& B = Weather[Hi];
	const float T = (Metres - A.Metres) / FMath::Max(B.Metres - A.Metres, 1e-3f);
	FRideWeather W;
	W.Metres = Metres;
	W.Lux = FMath::Lerp(A.Lux, B.Lux, T);
	W.Elevation = FMath::Lerp(A.Elevation, B.Elevation, T);
	W.Sky = FMath::Lerp(A.Sky, B.Sky, T);
	W.Fog = FMath::Lerp(A.Fog, B.Fog, T);
	W.Rain = FMath::Lerp(A.Rain, B.Rain, T);
	W.Wet = FMath::Lerp(A.Wet, B.Wet, T);
	return W;
}

void URideTrack::NormalizeSplitPins()
{
	if (NetNodes.IsEmpty() || NetRoads.IsEmpty())
	{
		return;
	}
	TMap<FString, int32> Degree;
	for (const FRideNetRoad& R : NetRoads)
	{
		Degree.FindOrAdd(R.A) += 1;
		Degree.FindOrAdd(R.B) += 1;
	}
	TMap<FString, int32> NodeIndex;
	for (int32 I = 0; I < NetNodes.Num(); ++I)
	{
		NodeIndex.Add(NetNodes[I].Id, I);
	}
	for (FRideNetNode& Split : NetNodes)
	{
		int32 Pos = INDEX_NONE;
		if (!Split.Id.FindLastChar(TEXT('_'), Pos) || Pos <= 0 || Pos + 1 >= Split.Id.Len())
		{
			continue;
		}
		bool bDigits = true;
		for (int32 K = Pos + 1; K < Split.Id.Len(); ++K)
		{
			if (!FChar::IsDigit(Split.Id[K]))
			{
				bDigits = false;
				break;
			}
		}
		if (!bDigits)
		{
			continue;
		}
		const FString BaseId = Split.Id.Left(Pos);
		const int32* BaseIdx = NodeIndex.Find(BaseId);
		if (!BaseIdx || Degree.FindRef(BaseId) != 2 || Degree.FindRef(Split.Id) < 3)
		{
			continue;
		}
		FRideNetNode& Base = NetNodes[*BaseIdx];
		if (Base.bNamed)
		{
			Split.bNamed = true;
			if (Split.Name.IsEmpty())
			{
				Split.Name = Base.Name;
			}
			Base.bNamed = false;
		}
	}
}

void URideTrack::PostLoad()
{
	Super::PostLoad();
	NormalizeSplitPins();
}

Veloverse::FRoadNetwork URideTrack::Network() const
{
	Veloverse::FRoadNetwork Net;
	auto M = [](const FVector& P) { return Veloverse::FPoint3{P.X / 100.0, P.Y / 100.0, P.Z / 100.0}; };
	auto Run = [&](int32 First, int32 Count)
	{
		std::vector<Veloverse::FPoint3> Out;
		for (int32 I = First; I < First + Count && NetPoints.IsValidIndex(I); ++I)
		{
			Out.push_back(M(NetPoints[I]));
		}
		return Out;
	};
	for (const FRideNetNode& N : NetNodes)
	{
		Net.Nodes.push_back({TCHAR_TO_UTF8(*N.Id), TCHAR_TO_UTF8(*N.Name), N.bNamed, M(N.Position)});
	}
	for (const FRideNetRoad& R : NetRoads)
	{
		Veloverse::FNetRoad Road{TCHAR_TO_UTF8(*R.A), TCHAR_TO_UTF8(*R.B), Run(R.First, R.Count), {}};
		for (const FString& Island : R.Islands)
		{
			Road.Islands.push_back(TCHAR_TO_UTF8(*Island));
		}
		Net.Roads.push_back(MoveTemp(Road));
	}
	for (const FRideNetTurn& T : NetTurns)
	{
		if (NetRoads.IsValidIndex(T.FromRoad) && NetRoads.IsValidIndex(T.ToRoad))
		{
			Net.Turns.push_back({TCHAR_TO_UTF8(*T.Node), T.FromRoad, T.bFromB, T.ToRoad, T.bToA, Run(T.First, T.Count)});
		}
	}
	Net.Index();
	return Net;
}

URideTrack* URideTrack::Along(UObject* Outer, const Veloverse::FRouteLine& Line, bool bLoop, const FString& InTitle,
                              const FString& InBlurb) const
{
	URideTrack* T = NewObject<URideTrack>(Outer);
	T->Title = InTitle;
	T->Blurb = InBlurb;
	T->Step = 100.f;
	T->bClosed = bLoop;
	T->KeepLeft = KeepLeft;
	T->SunAzimuth = SunAzimuth;
	T->RainShell = RainShell;
	T->Collection = Collection;
	T->Centre.Reserve(static_cast<int32>(Line.Points.size()));
	for (const Veloverse::FPoint3& P : Line.Points)
	{
		T->Centre.Add(FVector(P.X * 100.0, P.Y * 100.0, P.Z * 100.0));
	}
	for (const auto& [Name, Metres] : Line.Stretches)
	{
		FRideStretch& S = T->Stretches.AddDefaulted_GetRef();
		S.Name = UTF8_TO_TCHAR(Name.c_str());
		S.Metres = static_cast<float>(Metres);
	}
	return T;
}

URideTrack* URideTrack::Reversed(UObject* Outer) const
{
	URideTrack* T = NewObject<URideTrack>(Outer);
	T->Title = Title + TEXT(" (Reverse)");
	T->Blurb = ReverseBlurb.IsEmpty() ? Blurb : ReverseBlurb;
	T->ReverseBlurb = Blurb;
	T->Step = Step;
	T->bClosed = bClosed;
	T->KeepLeft = KeepLeft;
	T->SunAzimuth = SunAzimuth;
	T->StartAt = StartAt;
	T->RainShell = RainShell;
	T->Collection = Collection;
	T->NetNodes = NetNodes;
	T->NetRoads = NetRoads;
	T->NetTurns = NetTurns;
	T->NetPoints = NetPoints;
	const int32 N = Centre.Num();
	T->Centre.Reserve(N);
	for (int32 I = N - 1; I >= 0; --I)
	{
		T->Centre.Add(Centre[I]);
	}
	const float TotalM = Length() / 100.f;
	if (Stretches.Num() > 0 && TotalM > 0.f)
	{
		T->Stretches.Reserve(Stretches.Num());
		for (int32 I = Stretches.Num() - 1; I >= 0; --I)
		{
			const float EndM = (I + 1 < Stretches.Num()) ? Stretches[I + 1].Metres : TotalM;
			FRideStretch& S = T->Stretches.AddDefaulted_GetRef();
			S.Name = Stretches[I].Name;
			S.Metres = FMath::Clamp(TotalM - EndM, 0.f, TotalM);
		}
		T->Stretches.Sort([](const FRideStretch& A, const FRideStretch& B) { return A.Metres < B.Metres; });
	}
	if (Weather.Num() > 0 && TotalM > 0.f)
	{
		T->Weather.Reserve(Weather.Num());
		for (int32 I = Weather.Num() - 1; I >= 0; --I)
		{
			FRideWeather W = Weather[I];
			W.Metres = FMath::Clamp(TotalM - W.Metres, 0.f, TotalM);
			T->Weather.Add(W);
		}
		T->Weather.Sort([](const FRideWeather& A, const FRideWeather& B) { return A.Metres < B.Metres; });
	}
	return T;
}
