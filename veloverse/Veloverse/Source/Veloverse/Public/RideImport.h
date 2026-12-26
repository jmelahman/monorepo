// Plain-C++ importers for Garmin/Zwift .fit activity files and .gpx tracks, plus .gpx export.
// No Unreal Engine types so it stays self-contained and easy to test.
#pragma once

#include "FitFile.h"
#include "RideStats.h"

#include <algorithm>
#include <array>
#include <cctype>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <initializer_list>
#include <string>
#include <vector>

namespace Veloverse
{
struct FImportedRide
{
	int64_t StartUnix = 0; // UTC seconds since 1970-01-01
	std::string Name;
	std::vector<FSample> Samples; // 1 Hz riding samples
	bool bHasPositions = false;   // any point says where it was
};

namespace ImportDetail
{
inline uint16_t ReadU16(const uint8_t* P, bool bBig)
{
	return bBig ? static_cast<uint16_t>((uint16_t(P[0]) << 8) | P[1])
	            : static_cast<uint16_t>((uint16_t(P[1]) << 8) | P[0]);
}

inline uint32_t ReadU32(const uint8_t* P, bool bBig)
{
	return bBig ? ((uint32_t(P[0]) << 24) | (uint32_t(P[1]) << 16) | (uint32_t(P[2]) << 8) | P[3])
	            : ((uint32_t(P[3]) << 24) | (uint32_t(P[2]) << 16) | (uint32_t(P[1]) << 8) | P[0]);
}

inline int32_t ReadS32(const uint8_t* P, bool bBig) { return static_cast<int32_t>(ReadU32(P, bBig)); }

inline double SafeDouble(const std::string& S, double Fallback = 0.0)
{
	if (S.empty())
	{
		return Fallback;
	}
	char* End = nullptr;
	const double V = std::strtod(S.c_str(), &End);
	return (End != S.c_str() && std::isfinite(V)) ? V : Fallback;
}

// Raw record read from a FIT or GPX file before resampling to 1 Hz.
struct FRawPoint
{
	int64_t Unix = 0;
	double DistanceM = -1.0;
	double Watts = 0.0;
	double Cadence = 0.0;
	double HeartRate = 0.0;
	double SpeedMs = -1.0;
	double ElevationM = 0.0;
	bool bHasElevation = false;
	double Lat = 0.0, Lon = 0.0;
	bool bHasLat = false, bHasLon = false;
	bool HasPos() const { return bHasLat && bHasLon && std::abs(Lat) <= 90.0 && std::abs(Lon) <= 180.0; }
};

inline double HaversineM(double Lat1, double Lon1, double Lat2, double Lon2)
{
	constexpr double Rad = 3.14159265358979323846 / 180.0;
	const double DLat = (Lat2 - Lat1) * Rad;
	const double DLon = (Lon2 - Lon1) * Rad;
	const double A = std::sin(DLat * 0.5) * std::sin(DLat * 0.5) +
	                 std::cos(Lat1 * Rad) * std::cos(Lat2 * Rad) * std::sin(DLon * 0.5) * std::sin(DLon * 0.5);
	return 2.0 * Geo::EarthRadius * std::atan2(std::sqrt(std::max(0.0, A)), std::sqrt(std::max(0.0, 1.0 - A)));
}

inline void BuildSamples(const std::vector<FRawPoint>& Raw, int64_t FallbackStartUnix, FImportedRide& Out)
{
	if (Raw.size() < 2)
	{
		return;
	}
	int64_t FirstRecordUnix = 0;
	for (const FRawPoint& P : Raw)
	{
		if (P.Unix > 0)
		{
			FirstRecordUnix = P.Unix;
			break;
		}
	}
	// Prefer SessionStartUnix when it sits within 10 s before the first record so Veloverse's own
	// .fit files round-trip with exact start-timestamp deduplication.
	int64_t Start = FirstRecordUnix > 0 ? FirstRecordUnix : FallbackStartUnix;
	if (FallbackStartUnix > 0 && FirstRecordUnix > 0 && FirstRecordUnix >= FallbackStartUnix &&
	    FirstRecordUnix - FallbackStartUnix <= 10)
	{
		Start = FallbackStartUnix;
	}
	if (Start <= 0)
	{
		return;
	}
	Out.StartUnix = Start;

	// Establish a local tangent origin from the first valid GPS point (if any).
	double OriginLat = 0.0, OriginLon = 0.0;
	bool bHasOrigin = false;
	for (const FRawPoint& P : Raw)
	{
		if (P.HasPos())
		{
			OriginLat = P.Lat;
			OriginLon = P.Lon;
			bHasOrigin = true;
			break;
		}
	}
	Out.bHasPositions = bHasOrigin;
	constexpr double Rad = 3.14159265358979323846 / 180.0;
	const double CosLat = bHasOrigin ? std::cos(OriginLat * Rad) : 1.0;

	// Build normalized timeline with filled distance/speed/position, merging equal-timestamp points
	// and compressing long pauses (> 30 s) so coffee stops don't dilute average power/speed.
	struct FNorm
	{
		double T = 0.0;
		FSample S;
	};
	std::vector<FNorm> Norm;
	Norm.reserve(Raw.size());
	double CumDist = 0.0;
	double LastEle = 0.0;
	bool bHaveEle = false;
	double LastLat = 0.0, LastLon = 0.0;
	bool bHavePos = false;
	double LastRawT = -1.0;
	double PausedSec = 0.0;

	for (const FRawPoint& P : Raw)
	{
		const double RawT = P.Unix > 0 ? static_cast<double>(P.Unix - Start) : (LastRawT >= 0.0 ? LastRawT + 1.0 : 0.0);
		if (RawT < 0.0)
		{
			continue;
		}
		if (LastRawT >= 0.0 && RawT - LastRawT > 30.0)
		{
			PausedSec += (RawT - LastRawT - 1.0);
		}
		const double T = RawT - PausedSec;

		if (P.DistanceM >= 0.0 && P.DistanceM <= 1e6 && std::isfinite(P.DistanceM))
		{
			CumDist = std::max(CumDist, P.DistanceM);
		}
		else if (P.HasPos() && bHavePos)
		{
			const double Step = HaversineM(LastLat, LastLon, P.Lat, P.Lon);
			if (std::isfinite(Step) && Step < 2000.0)
			{
				CumDist += Step;
			}
		}
		double Speed = (P.SpeedMs >= 0.0 && std::isfinite(P.SpeedMs)) ? P.SpeedMs : -1.0;
		if (Speed < 0.0)
		{
			if (!Norm.empty() && T > Norm.back().T)
			{
				Speed = std::max(0.0, (CumDist - Norm.back().S.Metres) / (T - Norm.back().T));
			}
			else
			{
				Speed = 0.0;
			}
		}
		if (P.bHasElevation && std::isfinite(P.ElevationM) && P.ElevationM >= -500.0 && P.ElevationM <= 9000.0)
		{
			LastEle = P.ElevationM;
			bHaveEle = true;
		}
		double East = 0.0, South = 0.0;
		if (P.HasPos())
		{
			LastLat = P.Lat;
			LastLon = P.Lon;
			bHavePos = true;
			if (bHasOrigin)
			{
				East = (P.Lon - OriginLon) * Rad * Geo::EarthRadius * CosLat;
				South = -(P.Lat - OriginLat) * Rad * Geo::EarthRadius;
			}
		}
		else if (!Norm.empty())
		{
			East = Norm.back().S.East;
			South = Norm.back().S.South;
		}

		FSample S;
		S.Seconds = T;
		S.Metres = CumDist;
		S.Watts = std::isfinite(P.Watts) ? std::clamp(P.Watts, 0.0, 2500.0) : 0.0;
		S.Cadence = std::isfinite(P.Cadence) ? std::clamp(P.Cadence, 0.0, 250.0) : 0.0;
		S.HeartRate = std::isfinite(P.HeartRate) ? std::clamp(P.HeartRate, 0.0, 240.0) : 0.0;
		S.Speed = std::isfinite(Speed) ? std::clamp(Speed, 0.0, 45.0) : 0.0;
		S.Elevation = bHaveEle ? LastEle : 0.0;
		S.East = East;
		S.South = South;
		if (!Norm.empty() && T <= Norm.back().T)
		{
			// Merge non-zero channels on equal timestamps instead of zero-overwriting.
			FSample& Prev = Norm.back().S;
			Prev.Metres = std::max(Prev.Metres, S.Metres);
			if (S.Watts > 0.0) Prev.Watts = S.Watts;
			if (S.Cadence > 0.0) Prev.Cadence = S.Cadence;
			if (S.HeartRate > 0.0) Prev.HeartRate = S.HeartRate;
			if (S.Speed > 0.0) Prev.Speed = S.Speed;
			if (P.bHasElevation) Prev.Elevation = S.Elevation;
			if (P.HasPos())
			{
				Prev.East = S.East;
				Prev.South = S.South;
			}
		}
		else
		{
			Norm.push_back({T, S});
		}
		LastRawT = std::max(LastRawT, RawT);
	}

	if (Norm.size() < 2)
	{
		return;
	}
	const int64_t TotalSec = std::min<int64_t>(86400, static_cast<int64_t>(std::floor(Norm.back().T)));
	if (TotalSec < 30)
	{
		return;
	}
	Out.Samples.clear();
	Out.Samples.reserve(static_cast<size_t>(TotalSec));
	size_t Cursor = 0;
	for (int64_t Sec = 1; Sec <= TotalSec; ++Sec)
	{
		const double Target = static_cast<double>(Sec);
		while (Cursor + 1 < Norm.size() && Norm[Cursor + 1].T < Target)
		{
			++Cursor;
		}
		const FNorm& A = Norm[Cursor];
		const FNorm& B = (Cursor + 1 < Norm.size()) ? Norm[Cursor + 1] : A;
		const double Span = B.T - A.T;
		const double Alpha = (Span > 1e-6) ? std::clamp((Target - A.T) / Span, 0.0, 1.0) : 0.0;
		FSample S;
		S.Seconds = Target;
		S.Metres = A.S.Metres + (B.S.Metres - A.S.Metres) * Alpha;
		S.Watts = A.S.Watts + (B.S.Watts - A.S.Watts) * Alpha;
		S.Cadence = A.S.Cadence + (B.S.Cadence - A.S.Cadence) * Alpha;
		S.HeartRate = A.S.HeartRate + (B.S.HeartRate - A.S.HeartRate) * Alpha;
		S.Speed = A.S.Speed + (B.S.Speed - A.S.Speed) * Alpha;
		S.Elevation = A.S.Elevation + (B.S.Elevation - A.S.Elevation) * Alpha;
		S.East = A.S.East + (B.S.East - A.S.East) * Alpha;
		S.South = A.S.South + (B.S.South - A.S.South) * Alpha;
		Out.Samples.push_back(S);
	}
}

// Reads up to Out.size() integers from S, each after the next separator in Seps (as std::sscanf's
// "%d-%d" would, without MSVC's C4996 warning). Returns how many it read.
inline int ReadInts(const char* S, const char* Seps, std::initializer_list<int*> Out)
{
	int Got = 0;
	for (int* V : Out)
	{
		if (Got > 0)
		{
			if (*S != Seps[Got - 1])
			{
				break;
			}
			++S;
		}
		char* End = nullptr;
		const long X = std::strtol(S, &End, 10);
		if (End == S)
		{
			break;
		}
		*V = static_cast<int>(X);
		S = End;
		++Got;
	}
	return Got;
}

// Parse ISO-8601 timestamp ("YYYY-MM-DDTHH:MM:SSZ" or with "+HH:MM" / "-HH:MM" offset) into UTC Unix seconds.
inline int64_t ParseIso8601Utc(const std::string& S)
{
	int Y = 0, Mo = 0, D = 0, H = 0, Mi = 0, Se = 0;
	if (ReadInts(S.c_str(), "--T::", {&Y, &Mo, &D, &H, &Mi, &Se}) < 6)
	{
		return 0;
	}
	if (Y < 1970 || Y > 2200 || Mo < 1 || Mo > 12 || D < 1 || D > 31 || H < 0 || H > 23 || Mi < 0 || Mi > 59 || Se < 0 ||
	    Se > 60)
	{
		return 0;
	}
	// Optional timezone offset after the 'T' portion (e.g. +02:00, -06:00).
	int64_t TzOffsetSec = 0;
	const size_t TPos = S.find('T');
	if (TPos != std::string::npos)
	{
		const size_t SignPos = S.find_first_of("+-", TPos + 1);
		if (SignPos != std::string::npos)
		{
			int TzH = 0, TzM = 0;
			if (ReadInts(S.c_str() + SignPos + 1, ":", {&TzH, &TzM}) >= 1)
			{
				const int64_t Sign = (S[SignPos] == '-') ? -1 : 1;
				TzOffsetSec = Sign * (TzH * 3600 + TzM * 60);
			}
		}
	}
	// Howard Hinnant's days_from_civil algorithm (exact, no locale/TZ issues).
	Y -= (Mo <= 2) ? 1 : 0;
	const int Era = (Y >= 0 ? Y : Y - 399) / 400;
	const unsigned Yoe = static_cast<unsigned>(Y - Era * 400);
	const unsigned Doy = (153 * (Mo + (Mo > 2 ? -3 : 9)) + 2) / 5 + static_cast<unsigned>(D) - 1;
	const unsigned Doe = Yoe * 365 + Yoe / 4 - Yoe / 100 + Doy;
	const int64_t Days = static_cast<int64_t>(Era) * 146097 + static_cast<int64_t>(Doe) - 719468;
	return Days * 86400 + H * 3600 + Mi * 60 + std::min(Se, 59) - TzOffsetSec;
}

inline std::string UnescapeXml(const std::string& S)
{
	std::string Out;
	Out.reserve(S.size());
	for (size_t I = 0; I < S.size(); ++I)
	{
		if (S[I] == '&')
		{
			const size_t Semi = S.find(';', I + 1);
			if (Semi != std::string::npos && Semi - I <= 8)
			{
				const std::string Ent = S.substr(I + 1, Semi - I - 1);
				if (Ent == "amp") { Out.push_back('&'); I = Semi; continue; }
				if (Ent == "lt") { Out.push_back('<'); I = Semi; continue; }
				if (Ent == "gt") { Out.push_back('>'); I = Semi; continue; }
				if (Ent == "quot") { Out.push_back('"'); I = Semi; continue; }
				if (Ent == "apos") { Out.push_back('\''); I = Semi; continue; }
			}
		}
		Out.push_back(S[I]);
	}
	return Out;
}

// Apply a single FIT record (global 20) field to Pt.
inline void ApplyFitRecordField(uint8_t Num, uint8_t Size, const uint8_t* Fp, bool bBig, FRawPoint& Pt)
{
	if (Num == 0 && Size == 4)
	{
		const int32_t V = ReadS32(Fp, bBig);
		if (V != 0x7FFFFFFF)
		{
			Pt.Lat = V * (180.0 / 2147483648.0);
			Pt.bHasLat = true;
		}
	}
	else if (Num == 1 && Size == 4)
	{
		const int32_t V = ReadS32(Fp, bBig);
		if (V != 0x7FFFFFFF)
		{
			Pt.Lon = V * (180.0 / 2147483648.0);
			Pt.bHasLon = true;
		}
	}
	else if (Num == 2 && Size == 2)
	{
		const uint16_t V = ReadU16(Fp, bBig);
		if (V != 0xFFFF && !Pt.bHasElevation)
		{
			const double Ele = V / 5.0 - 500.0;
			if (Ele >= -500.0 && Ele <= 9000.0)
			{
				Pt.ElevationM = Ele;
				Pt.bHasElevation = true;
			}
		}
	}
	else if (Num == 78 && Size == 4)
	{
		const uint32_t V = ReadU32(Fp, bBig);
		if (V != 0xFFFFFFFF)
		{
			const double Ele = V / 5.0 - 500.0;
			if (Ele >= -500.0 && Ele <= 9000.0)
			{
				Pt.ElevationM = Ele;
				Pt.bHasElevation = true;
			}
		}
	}
	else if (Num == 3 && Size == 1 && Fp[0] != 0xFF)
	{
		Pt.HeartRate = Fp[0];
	}
	else if (Num == 4 && Size == 1 && Fp[0] != 0xFF)
	{
		Pt.Cadence = Fp[0];
	}
	else if (Num == 5 && Size == 4)
	{
		const uint32_t V = ReadU32(Fp, bBig);
		if (V != 0xFFFFFFFF)
		{
			const double D = V / 100.0;
			if (D <= 1e6)
			{
				Pt.DistanceM = D;
			}
		}
	}
	else if (Num == 6 && Size == 2)
	{
		const uint16_t V = ReadU16(Fp, bBig);
		if (V != 0xFFFF && Pt.SpeedMs < 0.0)
		{
			Pt.SpeedMs = V / 1000.0;
		}
	}
	else if (Num == 73 && Size == 4)
	{
		const uint32_t V = ReadU32(Fp, bBig);
		if (V != 0xFFFFFFFF)
		{
			Pt.SpeedMs = V / 1000.0;
		}
	}
	else if (Num == 7 && Size == 2)
	{
		const uint16_t V = ReadU16(Fp, bBig);
		if (V != 0xFFFF)
		{
			Pt.Watts = V;
		}
	}
}
} // namespace ImportDetail

// Parse a binary Garmin/Zwift .fit activity file.
inline bool ParseFitRide(const uint8_t* Data, size_t Size, FImportedRide& Out)
{
	Out = FImportedRide{};
	if (!Data || Size < 14)
	{
		return false;
	}
	const uint8_t HeaderSize = Data[0];
	if (HeaderSize < 12 || static_cast<size_t>(HeaderSize) >= Size)
	{
		return false;
	}
	if (std::memcmp(Data + 8, ".FIT", 4) != 0)
	{
		return false;
	}
	const uint32_t DataSize = ImportDetail::ReadU32(Data + 4, false);
	const size_t End = std::min(Size, static_cast<size_t>(HeaderSize) + static_cast<size_t>(DataSize));

	struct FDefField
	{
		uint8_t Num = 0;
		uint8_t Size = 0;
		uint8_t Type = 0;
	};
	struct FLocalDef
	{
		bool bValid = false;
		bool bBigEndian = false;
		uint16_t Global = 0;
		std::vector<FDefField> Fields;
		size_t DevBytes = 0;
	};
	std::array<FLocalDef, 16> LocalDefs;
	std::vector<ImportDetail::FRawPoint> Raw;
	Raw.reserve(3600);

	uint32_t LastFitTs = 0;
	int64_t SessionStartUnix = 0;

	size_t Pos = HeaderSize;
	while (Pos < End)
	{
		const uint8_t Hdr = Data[Pos++];
		if ((Hdr & 0x80) != 0)
		{
			// Compressed timestamp data message.
			const uint8_t Local = (Hdr >> 5) & 0x03;
			const uint8_t Offset = Hdr & 0x1F;
			if (LastFitTs > 0)
			{
				const uint32_t Low = LastFitTs & 0x1F;
				LastFitTs = (Offset >= Low) ? ((LastFitTs & ~0x1Fu) + Offset)
				                            : ((LastFitTs & ~0x1Fu) + 32u + Offset);
			}
			const FLocalDef& Def = LocalDefs[Local];
			if (!Def.bValid)
			{
				break;
			}
			ImportDetail::FRawPoint Pt;
			if (LastFitTs > 0)
			{
				Pt.Unix = static_cast<int64_t>(LastFitTs) + Fit::EpochOffset;
			}
			bool bOk = true;
			for (const FDefField& F : Def.Fields)
			{
				if (Pos + F.Size > End)
				{
					bOk = false;
					break;
				}
				const uint8_t* Fp = Data + Pos;
				Pos += F.Size;
				if (Def.Global == 20)
				{
					ImportDetail::ApplyFitRecordField(F.Num, F.Size, Fp, Def.bBigEndian, Pt);
				}
			}
			if (!bOk || Pos + Def.DevBytes > End)
			{
				break;
			}
			Pos += Def.DevBytes;
			if (Def.Global == 20 && Pt.Unix > 0)
			{
				Raw.push_back(Pt);
			}
			continue;
		}

		const bool bDef = (Hdr & 0x40) != 0;
		const bool bHasDev = (Hdr & 0x20) != 0;
		const uint8_t Local = Hdr & 0x0F;

		if (bDef)
		{
			if (Pos + 5 > End)
			{
				break;
			}
			Pos += 1; // reserved
			const bool bBig = Data[Pos++] != 0;
			const uint16_t Global = ImportDetail::ReadU16(Data + Pos, bBig);
			Pos += 2;
			const uint8_t NumFields = Data[Pos++];
			if (Pos + static_cast<size_t>(NumFields) * 3 > End)
			{
				break;
			}
			FLocalDef Def;
			Def.bValid = true;
			Def.bBigEndian = bBig;
			Def.Global = Global;
			Def.Fields.reserve(NumFields);
			for (uint8_t I = 0; I < NumFields; ++I)
			{
				Def.Fields.push_back({Data[Pos], Data[Pos + 1], Data[Pos + 2]});
				Pos += 3;
			}
			if (bHasDev)
			{
				if (Pos >= End)
				{
					break;
				}
				const uint8_t NumDev = Data[Pos++];
				if (Pos + static_cast<size_t>(NumDev) * 3 > End)
				{
					break;
				}
				for (uint8_t I = 0; I < NumDev; ++I)
				{
					Def.DevBytes += Data[Pos + 1];
					Pos += 3;
				}
			}
			LocalDefs[Local] = std::move(Def);
		}
		else
		{
			const FLocalDef& Def = LocalDefs[Local];
			if (!Def.bValid)
			{
				break;
			}
			ImportDetail::FRawPoint Pt;
			bool bOk = true;
			for (const FDefField& F : Def.Fields)
			{
				if (Pos + F.Size > End)
				{
					bOk = false;
					break;
				}
				const uint8_t* Fp = Data + Pos;
				Pos += F.Size;
				if (F.Num == 253 && F.Size == 4)
				{
					const uint32_t Ts = ImportDetail::ReadU32(Fp, Def.bBigEndian);
					if (Ts != 0xFFFFFFFF && Ts > 0)
					{
						LastFitTs = Ts;
						Pt.Unix = static_cast<int64_t>(Ts) + Fit::EpochOffset;
					}
				}
				else if (Def.Global == 18 && F.Num == 2 && F.Size == 4)
				{
					const uint32_t Ts = ImportDetail::ReadU32(Fp, Def.bBigEndian);
					if (Ts != 0xFFFFFFFF && Ts > 0 && SessionStartUnix == 0)
					{
						SessionStartUnix = static_cast<int64_t>(Ts) + Fit::EpochOffset;
					}
				}
				else if (Def.Global == 20)
				{
					ImportDetail::ApplyFitRecordField(F.Num, F.Size, Fp, Def.bBigEndian, Pt);
				}
			}
			if (!bOk || Pos + Def.DevBytes > End)
			{
				break;
			}
			Pos += Def.DevBytes;
			if (Def.Global == 20)
			{
				if (Pt.Unix == 0 && LastFitTs > 0)
				{
					Pt.Unix = static_cast<int64_t>(LastFitTs) + Fit::EpochOffset;
				}
				if (Pt.Unix > 0)
				{
					Raw.push_back(Pt);
				}
			}
		}
	}

	ImportDetail::BuildSamples(Raw, SessionStartUnix, Out);
	return Out.Samples.size() >= 30;
}

// Parse a standard GPX 1.1 track with optional power / heart rate / cadence extensions.
inline bool ParseGpxRide(const std::string& Xml, FImportedRide& Out)
{
	Out = FImportedRide{};

	// Namespace-agnostic tag extractor: matches <Tag>, <Tag ...>, <ns:Tag>, <ns:Tag ...>.
	auto ExtractLocalTag = [](const std::string& Chunk, const char* LocalName) -> std::string
	{
		const size_t NameLen = std::strlen(LocalName);
		size_t P = 0;
		while ((P = Chunk.find('<', P)) != std::string::npos)
		{
			const size_t Gt = Chunk.find('>', P + 1);
			if (Gt == std::string::npos)
			{
				break;
			}
			const size_t NameStart = P + 1;
			if (NameStart < Gt && Chunk[NameStart] != '/' && Chunk[NameStart] != '?' && Chunk[NameStart] != '!')
			{
				size_t NameEnd = NameStart;
				while (NameEnd < Gt && !std::isspace(static_cast<unsigned char>(Chunk[NameEnd])) && Chunk[NameEnd] != '/')
				{
					++NameEnd;
				}
				const std::string FullTag = Chunk.substr(NameStart, NameEnd - NameStart);
				const size_t Colon = FullTag.rfind(':');
				const std::string Local = (Colon != std::string::npos) ? FullTag.substr(Colon + 1) : FullTag;
				if (Local.size() == NameLen && Local == LocalName && Chunk[Gt - 1] != '/')
				{
					const std::string Close = "</" + FullTag + ">";
					const size_t End = Chunk.find(Close, Gt + 1);
					if (End != std::string::npos)
					{
						return Chunk.substr(Gt + 1, End - (Gt + 1));
					}
				}
			}
			P = Gt + 1;
		}
		return {};
	};

	// Attribute extractor supporting double/single quotes and optional whitespace around '='.
	auto ExtractAttr = [](const std::string& Tag, const char* Name, double& Value) -> bool
	{
		const size_t NameLen = std::strlen(Name);
		size_t P = 0;
		while ((P = Tag.find(Name, P)) != std::string::npos)
		{
			const bool bWordBoundary = (P == 0 || std::isspace(static_cast<unsigned char>(Tag[P - 1])));
			size_t Q = P + NameLen;
			while (Q < Tag.size() && std::isspace(static_cast<unsigned char>(Tag[Q])))
			{
				++Q;
			}
			if (bWordBoundary && Q < Tag.size() && Tag[Q] == '=')
			{
				++Q;
				while (Q < Tag.size() && std::isspace(static_cast<unsigned char>(Tag[Q])))
				{
					++Q;
				}
				if (Q < Tag.size() && (Tag[Q] == '"' || Tag[Q] == '\''))
				{
					const char Quote = Tag[Q++];
					const size_t End = Tag.find(Quote, Q);
					if (End != std::string::npos)
					{
						char* ParseEnd = nullptr;
						const double V = std::strtod(Tag.substr(Q, End - Q).c_str(), &ParseEnd);
						if (ParseEnd != nullptr && std::isfinite(V))
						{
							Value = V;
							return true;
						}
					}
				}
			}
			P += NameLen;
		}
		return false;
	};

	// Prefer <trk><name> over <metadata><name>.
	const size_t TrkStart = Xml.find("<trk");
	if (TrkStart != std::string::npos)
	{
		const size_t TrkEnd = Xml.find("</trk>", TrkStart);
		const std::string TrkChunk = Xml.substr(TrkStart, TrkEnd != std::string::npos ? (TrkEnd - TrkStart) : 512);
		Out.Name = ImportDetail::UnescapeXml(ExtractLocalTag(TrkChunk, "name"));
	}
	if (Out.Name.empty())
	{
		Out.Name = ImportDetail::UnescapeXml(ExtractLocalTag(Xml, "name"));
	}

	// The next <trkpt ...> from Pos, with or without a namespace prefix (<gpx:trkpt>), and its tag
	// name as written, so its close can be matched.
	auto FindTrkpt = [&Xml](size_t From, std::string& FullTag) -> size_t
	{
		for (size_t P = Xml.find('<', From); P != std::string::npos; P = Xml.find('<', P + 1))
		{
			size_t NameEnd = P + 1;
			while (NameEnd < Xml.size() && (std::isalnum(static_cast<unsigned char>(Xml[NameEnd])) ||
			                                Xml[NameEnd] == ':' || Xml[NameEnd] == '_' || Xml[NameEnd] == '-'))
			{
				++NameEnd;
			}
			const std::string Tag = Xml.substr(P + 1, NameEnd - (P + 1));
			const size_t Colon = Tag.rfind(':');
			if ((Colon == std::string::npos ? Tag : Tag.substr(Colon + 1)) == "trkpt")
			{
				FullTag = Tag;
				return P;
			}
		}
		return std::string::npos;
	};

	std::vector<ImportDetail::FRawPoint> Raw;
	size_t Pos = 0;
	std::string TrkptTag;
	while (true)
	{
		const size_t Start = FindTrkpt(Pos, TrkptTag);
		if (Start == std::string::npos)
		{
			break;
		}
		const size_t TagEnd = Xml.find('>', Start);
		if (TagEnd == std::string::npos)
		{
			break;
		}
		const std::string Head = Xml.substr(Start, TagEnd - Start + 1);
		const bool bSelfClosing = (TagEnd > Start && Xml[TagEnd - 1] == '/');
		std::string Body;
		if (bSelfClosing)
		{
			Pos = TagEnd + 1;
		}
		else
		{
			const std::string Close = "</" + TrkptTag + ">";
			const size_t End = Xml.find(Close, TagEnd + 1);
			if (End == std::string::npos)
			{
				break;
			}
			Body = Xml.substr(TagEnd + 1, End - (TagEnd + 1));
			Pos = End + Close.size();
		}

		ImportDetail::FRawPoint Pt;
		double Lat = 0.0, Lon = 0.0;
		if (ExtractAttr(Head, "lat", Lat) && ExtractAttr(Head, "lon", Lon))
		{
			Pt.Lat = Lat;
			Pt.Lon = Lon;
			Pt.bHasLat = true;
			Pt.bHasLon = true;
		}
		const std::string Ele = ExtractLocalTag(Body, "ele");
		if (!Ele.empty())
		{
			const double V = ImportDetail::SafeDouble(Ele, -9999.0);
			if (V >= -500.0 && V <= 9000.0)
			{
				Pt.ElevationM = V;
				Pt.bHasElevation = true;
			}
		}
		const std::string Time = ExtractLocalTag(Body, "time");
		if (!Time.empty())
		{
			Pt.Unix = ImportDetail::ParseIso8601Utc(Time);
		}
		const std::string Pwr = ExtractLocalTag(Body, "power");
		if (!Pwr.empty())
		{
			Pt.Watts = ImportDetail::SafeDouble(Pwr, 0.0);
		}
		const std::string Hr = ExtractLocalTag(Body, "hr");
		if (!Hr.empty())
		{
			Pt.HeartRate = ImportDetail::SafeDouble(Hr, 0.0);
		}
		const std::string Cad = ExtractLocalTag(Body, "cad");
		if (!Cad.empty())
		{
			Pt.Cadence = ImportDetail::SafeDouble(Cad, 0.0);
		}
		Raw.push_back(Pt);
	}

	ImportDetail::BuildSamples(Raw, 0, Out);
	return Out.Samples.size() >= 30;
}

// Write a Veloverse ride out as a standard GPX 1.1 file with power, HR, and cadence extensions.
inline std::string WriteGpxRide(const std::string& Name, int64_t StartUnix, const std::vector<FSample>& Samples,
                                double OrigLat = Geo::OriginLat, double OrigLon = Geo::OriginLon)
{
	std::string Out;
	Out.reserve(Samples.size() * 140 + 512);
	Out += "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"
	       "<gpx version=\"1.1\" creator=\"Veloverse\" "
	       "xmlns=\"http://www.topografix.com/GPX/1/1\" "
	       "xmlns:gpxtpx=\"http://www.garmin.com/xmlschemas/TrackPointExtension/v1\">\n"
	       "  <trk>\n    <name>";
	for (const char C : Name)
	{
		if (C == '&') Out += "&amp;";
		else if (C == '<') Out += "&lt;";
		else if (C == '>') Out += "&gt;";
		else Out.push_back(C);
	}
	Out += "</name>\n    <type>cycling</type>\n    <trkseg>\n";
	char Buf[512];
	const int64_t SafeStart = StartUnix > 0 ? StartUnix : 1704067200; // fallback 2024-01-01 UTC
	for (const FSample& S : Samples)
	{
		double Lat = 0.0, Lon = 0.0;
		Geo::ToLatLon(S.East, S.South, Lat, Lon, OrigLat, OrigLon);
		const int64_t Ts = SafeStart + static_cast<int64_t>(std::llround(S.Seconds));
		// Euclidean floor division so H/Mi/Se are always in [0..23]/[0..59].
		const int64_t Days = Ts >= 0 ? (Ts / 86400) : ((Ts - 86399) / 86400);
		const int64_t Rem = Ts - Days * 86400;
		const int64_t Z = Days + 719468;
		const int64_t Era = (Z >= 0 ? Z : Z - 146096) / 146097;
		const unsigned Doe = static_cast<unsigned>(Z - Era * 146097);
		const unsigned Yoe = (Doe - Doe / 1460 + Doe / 36524 - Doe / 146096) / 365;
		const int64_t Y0 = static_cast<int64_t>(Yoe) + Era * 400;
		const unsigned Doy = Doe - (365 * Yoe + Yoe / 4 - Yoe / 100);
		const unsigned Mp = (5 * Doy + 2) / 153;
		const unsigned D = Doy - (153 * Mp + 2) / 5 + 1;
		const unsigned Mo = Mp + (Mp < 10 ? 3 : -9);
		const int64_t Y = Y0 + (Mo <= 2 ? 1 : 0);
		const int H = static_cast<int>(Rem / 3600);
		const int Mi = static_cast<int>((Rem % 3600) / 60);
		const int Se = static_cast<int>(Rem % 60);

		std::snprintf(Buf, sizeof(Buf),
		              "      <trkpt lat=\"%.6f\" lon=\"%.6f\"><ele>%.1f</ele>"
		              "<time>%04lld-%02u-%02uT%02d:%02d:%02dZ</time>"
		              "<extensions><power>%d</power><gpxtpx:TrackPointExtension>"
		              "<gpxtpx:hr>%d</gpxtpx:hr><gpxtpx:cad>%d</gpxtpx:cad>"
		              "</gpxtpx:TrackPointExtension></extensions></trkpt>\n",
		              Lat, Lon, S.Elevation, static_cast<long long>(Y), Mo, D, H, Mi, Se,
		              static_cast<int>(std::llround(S.Watts)), static_cast<int>(std::llround(S.HeartRate)),
		              static_cast<int>(std::llround(S.Cadence)));
		Out += Buf;
	}
	Out += "    </trkseg>\n  </trk>\n</gpx>\n";
	return Out;
}
} // namespace Veloverse
