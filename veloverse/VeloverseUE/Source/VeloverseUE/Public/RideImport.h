// Plain-C++ importers for Garmin/Zwift .fit activity files and .gpx tracks, plus .gpx export.
// No Unreal Engine types so it stays self-contained and easy to test.
#pragma once

#include "FitFile.h"
#include "RideStats.h"

#include <algorithm>
#include <array>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>

namespace Veloverse
{
struct FImportedRide
{
	int64_t StartUnix = 0; // UTC seconds since 1970-01-01
	std::string Name;
	std::vector<FSample> Samples; // 1 Hz riding samples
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
	bool bHasPos = false;
};

inline double HaversineM(double Lat1, double Lon1, double Lat2, double Lon2)
{
	constexpr double Rad = 3.14159265358979323846 / 180.0;
	const double DLat = (Lat2 - Lat1) * Rad;
	const double DLon = (Lon2 - Lon1) * Rad;
	const double A = std::sin(DLat * 0.5) * std::sin(DLat * 0.5) +
	                 std::cos(Lat1 * Rad) * std::cos(Lat2 * Rad) * std::sin(DLon * 0.5) * std::sin(DLon * 0.5);
	return 2.0 * Geo::EarthRadius * std::atan2(std::sqrt(A), std::sqrt(std::max(0.0, 1.0 - A)));
}

inline void BuildSamples(const std::vector<FRawPoint>& Raw, int64_t FallbackStartUnix, FImportedRide& Out)
{
	if (Raw.size() < 2)
	{
		return;
	}
	int64_t Start = FallbackStartUnix;
	for (const FRawPoint& P : Raw)
	{
		if (P.Unix > 0)
		{
			Start = P.Unix;
			break;
		}
	}
	if (Start <= 0)
	{
		return;
	}
	Out.StartUnix = Start;

	// Establish a local tangent origin from the first GPS point (if any).
	double OriginLat = 0.0, OriginLon = 0.0;
	bool bHasOrigin = false;
	for (const FRawPoint& P : Raw)
	{
		if (P.bHasPos)
		{
			OriginLat = P.Lat;
			OriginLon = P.Lon;
			bHasOrigin = true;
			break;
		}
	}
	constexpr double Rad = 3.14159265358979323846 / 180.0;
	const double CosLat = bHasOrigin ? std::cos(OriginLat * Rad) : 1.0;

	// Build normalized timeline with filled distance/speed/position.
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
	double LastT = -1.0;

	for (const FRawPoint& P : Raw)
	{
		const double T = P.Unix > 0 ? static_cast<double>(P.Unix - Start) : (LastT >= 0.0 ? LastT + 1.0 : 0.0);
		if (T < 0.0)
		{
			continue;
		}
		if (P.DistanceM >= 0.0)
		{
			CumDist = std::max(CumDist, P.DistanceM);
		}
		else if (P.bHasPos && bHavePos)
		{
			CumDist += HaversineM(LastLat, LastLon, P.Lat, P.Lon);
		}
		double Speed = P.SpeedMs;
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
		if (P.bHasElevation)
		{
			LastEle = P.ElevationM;
			bHaveEle = true;
		}
		double East = 0.0, South = 0.0;
		if (P.bHasPos)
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
		S.Watts = std::clamp(P.Watts, 0.0, 2500.0);
		S.Cadence = std::clamp(P.Cadence, 0.0, 250.0);
		S.HeartRate = std::clamp(P.HeartRate, 0.0, 240.0);
		S.Speed = std::clamp(Speed, 0.0, 45.0);
		S.Elevation = bHaveEle ? LastEle : 0.0;
		S.East = East;
		S.South = South;
		if (!Norm.empty() && T <= Norm.back().T)
		{
			Norm.back().S = S;
		}
		else
		{
			Norm.push_back({T, S});
		}
		LastT = T;
	}

	if (Norm.size() < 2)
	{
		return;
	}
	// Cap imported rides at 24 hours so corrupt timestamps can't allocate huge buffers.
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
		const double Alpha = (Span > 1e-6 && Span <= 30.0) ? std::clamp((Target - A.T) / Span, 0.0, 1.0) : 0.0;
		FSample S;
		S.Seconds = Target;
		S.Metres = A.S.Metres + (B.S.Metres - A.S.Metres) * Alpha;
		S.Watts = (Span > 30.0) ? 0.0 : (A.S.Watts + (B.S.Watts - A.S.Watts) * Alpha);
		S.Cadence = (Span > 30.0) ? 0.0 : (A.S.Cadence + (B.S.Cadence - A.S.Cadence) * Alpha);
		S.HeartRate = (Span > 30.0) ? 0.0 : (A.S.HeartRate + (B.S.HeartRate - A.S.HeartRate) * Alpha);
		S.Speed = (Span > 30.0) ? 0.0 : (A.S.Speed + (B.S.Speed - A.S.Speed) * Alpha);
		S.Elevation = A.S.Elevation + (B.S.Elevation - A.S.Elevation) * Alpha;
		S.East = A.S.East + (B.S.East - A.S.East) * Alpha;
		S.South = A.S.South + (B.S.South - A.S.South) * Alpha;
		Out.Samples.push_back(S);
	}
}

// Parse ISO-8601 UTC timestamp "YYYY-MM-DDTHH:MM:SSZ" into Unix seconds.
inline int64_t ParseIso8601Utc(const std::string& S)
{
	int Y = 0, Mo = 0, D = 0, H = 0, Mi = 0, Se = 0;
	if (std::sscanf(S.c_str(), "%d-%d-%dT%d:%d:%d", &Y, &Mo, &D, &H, &Mi, &Se) < 6)
	{
		return 0;
	}
	// Howard Hinnant's days_from_civil algorithm (exact, no locale/TZ issues).
	Y -= (Mo <= 2) ? 1 : 0;
	const int Era = (Y >= 0 ? Y : Y - 399) / 400;
	const unsigned Yoe = static_cast<unsigned>(Y - Era * 400);
	const unsigned Doy = (153 * (Mo + (Mo > 2 ? -3 : 9)) + 2) / 5 + static_cast<unsigned>(D) - 1;
	const unsigned Doe = Yoe * 365 + Yoe / 4 - Yoe / 100 + Doy;
	const int64_t Days = static_cast<int64_t>(Era) * 146097 + static_cast<int64_t>(Doe) - 719468;
	return Days * 86400 + H * 3600 + Mi * 60 + Se;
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
					if (F.Num == 0 && F.Size == 4)
					{
						const int32_t V = ImportDetail::ReadS32(Fp, Def.bBigEndian);
						if (V != 0x7FFFFFFF)
						{
							Pt.Lat = V * (180.0 / 2147483648.0);
							Pt.bHasPos = true;
						}
					}
					else if (F.Num == 1 && F.Size == 4)
					{
						const int32_t V = ImportDetail::ReadS32(Fp, Def.bBigEndian);
						if (V != 0x7FFFFFFF)
						{
							Pt.Lon = V * (180.0 / 2147483648.0);
						}
					}
					else if (F.Num == 2 && F.Size == 2)
					{
						const uint16_t V = ImportDetail::ReadU16(Fp, Def.bBigEndian);
						if (V != 0xFFFF && !Pt.bHasElevation)
						{
							Pt.ElevationM = V / 5.0 - 500.0;
							Pt.bHasElevation = true;
						}
					}
					else if (F.Num == 78 && F.Size == 4)
					{
						const uint32_t V = ImportDetail::ReadU32(Fp, Def.bBigEndian);
						if (V != 0xFFFFFFFF)
						{
							Pt.ElevationM = V / 5.0 - 500.0;
							Pt.bHasElevation = true;
						}
					}
					else if (F.Num == 3 && F.Size == 1 && Fp[0] != 0xFF)
					{
						Pt.HeartRate = Fp[0];
					}
					else if (F.Num == 4 && F.Size == 1 && Fp[0] != 0xFF)
					{
						Pt.Cadence = Fp[0];
					}
					else if (F.Num == 5 && F.Size == 4)
					{
						const uint32_t V = ImportDetail::ReadU32(Fp, Def.bBigEndian);
						if (V != 0xFFFFFFFF)
						{
							Pt.DistanceM = V / 100.0;
						}
					}
					else if (F.Num == 6 && F.Size == 2)
					{
						const uint16_t V = ImportDetail::ReadU16(Fp, Def.bBigEndian);
						if (V != 0xFFFF && Pt.SpeedMs < 0.0)
						{
							Pt.SpeedMs = V / 1000.0;
						}
					}
					else if (F.Num == 73 && F.Size == 4)
					{
						const uint32_t V = ImportDetail::ReadU32(Fp, Def.bBigEndian);
						if (V != 0xFFFFFFFF)
						{
							Pt.SpeedMs = V / 1000.0;
						}
					}
					else if (F.Num == 7 && F.Size == 2)
					{
						const uint16_t V = ImportDetail::ReadU16(Fp, Def.bBigEndian);
						if (V != 0xFFFF)
						{
							Pt.Watts = V;
						}
					}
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
					if (F.Num == 0 && F.Size == 4)
					{
						const int32_t V = ImportDetail::ReadS32(Fp, Def.bBigEndian);
						if (V != 0x7FFFFFFF)
						{
							Pt.Lat = V * (180.0 / 2147483648.0);
							Pt.bHasPos = true;
						}
					}
					else if (F.Num == 1 && F.Size == 4)
					{
						const int32_t V = ImportDetail::ReadS32(Fp, Def.bBigEndian);
						if (V != 0x7FFFFFFF)
						{
							Pt.Lon = V * (180.0 / 2147483648.0);
						}
					}
					else if (F.Num == 2 && F.Size == 2)
					{
						const uint16_t V = ImportDetail::ReadU16(Fp, Def.bBigEndian);
						if (V != 0xFFFF && !Pt.bHasElevation)
						{
							Pt.ElevationM = V / 5.0 - 500.0;
							Pt.bHasElevation = true;
						}
					}
					else if (F.Num == 78 && F.Size == 4)
					{
						const uint32_t V = ImportDetail::ReadU32(Fp, Def.bBigEndian);
						if (V != 0xFFFFFFFF)
						{
							Pt.ElevationM = V / 5.0 - 500.0;
							Pt.bHasElevation = true;
						}
					}
					else if (F.Num == 3 && F.Size == 1 && Fp[0] != 0xFF)
					{
						Pt.HeartRate = Fp[0];
					}
					else if (F.Num == 4 && F.Size == 1 && Fp[0] != 0xFF)
					{
						Pt.Cadence = Fp[0];
					}
					else if (F.Num == 5 && F.Size == 4)
					{
						const uint32_t V = ImportDetail::ReadU32(Fp, Def.bBigEndian);
						if (V != 0xFFFFFFFF)
						{
							Pt.DistanceM = V / 100.0;
						}
					}
					else if (F.Num == 6 && F.Size == 2)
					{
						const uint16_t V = ImportDetail::ReadU16(Fp, Def.bBigEndian);
						if (V != 0xFFFF && Pt.SpeedMs < 0.0)
						{
							Pt.SpeedMs = V / 1000.0;
						}
					}
					else if (F.Num == 73 && F.Size == 4)
					{
						const uint32_t V = ImportDetail::ReadU32(Fp, Def.bBigEndian);
						if (V != 0xFFFFFFFF)
						{
							Pt.SpeedMs = V / 1000.0;
						}
					}
					else if (F.Num == 7 && F.Size == 2)
					{
						const uint16_t V = ImportDetail::ReadU16(Fp, Def.bBigEndian);
						if (V != 0xFFFF)
						{
							Pt.Watts = V;
						}
					}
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
	auto ExtractTag = [](const std::string& Chunk, const char* Tag) -> std::string
	{
		const std::string Open = std::string("<") + Tag + ">";
		const std::string Close = std::string("</") + Tag + ">";
		const size_t A = Chunk.find(Open);
		if (A == std::string::npos)
		{
			return {};
		}
		const size_t B = Chunk.find(Close, A + Open.size());
		if (B == std::string::npos)
		{
			return {};
		}
		return Chunk.substr(A + Open.size(), B - (A + Open.size()));
	};
	auto ExtractAttr = [](const std::string& Tag, const char* Name, double& Value) -> bool
	{
		const std::string Key = std::string(Name) + "=\"";
		const size_t A = Tag.find(Key);
		if (A == std::string::npos)
		{
			return false;
		}
		const size_t B = Tag.find('"', A + Key.size());
		if (B == std::string::npos)
		{
			return false;
		}
		Value = std::strtod(Tag.substr(A + Key.size(), B - (A + Key.size())).c_str(), nullptr);
		return true;
	};

	Out.Name = ExtractTag(Xml, "name");
	std::vector<ImportDetail::FRawPoint> Raw;
	size_t Pos = 0;
	while (true)
	{
		const size_t Start = Xml.find("<trkpt", Pos);
		if (Start == std::string::npos)
		{
			break;
		}
		const size_t TagEnd = Xml.find('>', Start);
		const size_t End = Xml.find("</trkpt>", Start);
		if (TagEnd == std::string::npos || End == std::string::npos || TagEnd > End)
		{
			break;
		}
		const std::string Head = Xml.substr(Start, TagEnd - Start + 1);
		const std::string Body = Xml.substr(TagEnd + 1, End - (TagEnd + 1));
		ImportDetail::FRawPoint Pt;
		double Lat = 0.0, Lon = 0.0;
		if (ExtractAttr(Head, "lat", Lat) && ExtractAttr(Head, "lon", Lon))
		{
			Pt.Lat = Lat;
			Pt.Lon = Lon;
			Pt.bHasPos = true;
		}
		const std::string Ele = ExtractTag(Body, "ele");
		if (!Ele.empty())
		{
			Pt.ElevationM = std::strtod(Ele.c_str(), nullptr);
			Pt.bHasElevation = true;
		}
		const std::string Time = ExtractTag(Body, "time");
		if (!Time.empty())
		{
			Pt.Unix = ImportDetail::ParseIso8601Utc(Time);
		}
		std::string Pwr = ExtractTag(Body, "power");
		if (Pwr.empty())
		{
			Pwr = ExtractTag(Body, "gpxtpx:power");
		}
		if (!Pwr.empty())
		{
			Pt.Watts = std::strtod(Pwr.c_str(), nullptr);
		}
		std::string Hr = ExtractTag(Body, "gpxtpx:hr");
		if (Hr.empty())
		{
			Hr = ExtractTag(Body, "hr");
		}
		if (!Hr.empty())
		{
			Pt.HeartRate = std::strtod(Hr.c_str(), nullptr);
		}
		std::string Cad = ExtractTag(Body, "gpxtpx:cad");
		if (Cad.empty())
		{
			Cad = ExtractTag(Body, "cad");
		}
		if (!Cad.empty())
		{
			Pt.Cadence = std::strtod(Cad.c_str(), nullptr);
		}
		Raw.push_back(Pt);
		Pos = End + 8;
	}

	ImportDetail::BuildSamples(Raw, 0, Out);
	return Out.Samples.size() >= 30;
}

// Write a Veloverse ride out as a standard GPX 1.1 file with power, HR, and cadence extensions.
inline std::string WriteGpxRide(const std::string& Name, int64_t StartUnix, const std::vector<FSample>& Samples)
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
	for (const FSample& S : Samples)
	{
		double Lat = 0.0, Lon = 0.0;
		Geo::ToLatLon(S.East, S.South, Lat, Lon);
		const int64_t Ts = StartUnix + static_cast<int64_t>(std::llround(S.Seconds));
		// Convert Unix timestamp to ISO-8601 UTC.
		const int64_t Days = Ts / 86400;
		const int64_t Rem = Ts % 86400;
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
