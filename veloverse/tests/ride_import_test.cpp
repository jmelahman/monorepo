// Checks RideImport.h without the engine: our own .fit and .gpx rides read back as they were
// written, hand-written GPX from other apps parses, and broken files fail cleanly. Run with
// tests/run.sh.
#include "RideImport.h"

#include <cstdio>

using namespace Veloverse;

static int Failures = 0;

static void Check(bool Ok, const char* What, double Got)
{
	std::printf("%s %s (%.6f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}

static double Mean(const std::vector<FSample>& Samples, double FSample::*Field)
{
	double Sum = 0.0;
	for (const FSample& S : Samples)
	{
		Sum += S.*Field;
	}
	return Samples.empty() ? 0.0 : Sum / Samples.size();
}

// Ten minutes round an 800 m circle at 8 m/s: 300 W and 150 W minutes, 20 +- 10 m of climbing.
static std::vector<FSample> Circle()
{
	std::vector<FSample> Ride;
	for (int I = 1; I <= 600; ++I)
	{
		FSample S;
		S.Seconds = I;
		S.Metres = I * 8.0;
		S.Speed = 8.0;
		S.Watts = I % 120 < 60 ? 300.0 : 150.0;
		S.Cadence = 90.0;
		S.HeartRate = 140.0;
		S.Elevation = 20.0 + 10.0 * std::sin(I / 100.0);
		S.East = 800.0 * std::cos(I / 100.0);
		S.South = 800.0 * std::sin(I / 100.0);
		Ride.push_back(S);
	}
	return Ride;
}

static void FitRoundTrip()
{
	const std::vector<FSample> Ride = Circle();
	const int64_t Start = 1794460000;
	const std::vector<uint8_t> File = Fit::Activity(Ride, Summarize(Ride, 250.0), Start, 250.0);
	FImportedRide In;
	Check(ParseFitRide(File.data(), File.size(), In), "our .fit parses", double(File.size()));
	Check(In.StartUnix == Start, ".fit keeps the start time", double(In.StartUnix - Start));
	Check(std::abs(double(In.Samples.size()) - 600.0) <= 2.0, ".fit keeps a sample a second", double(In.Samples.size()));
	if (In.Samples.empty())
	{
		return;
	}
	const FSample& Last = In.Samples.back();
	Check(std::abs(Last.Metres - 4800.0) < 25.0, ".fit keeps the distance", Last.Metres);
	Check(std::abs(Last.Seconds - 600.0) <= 2.0, ".fit keeps the riding time", Last.Seconds);
	Check(std::abs(Mean(In.Samples, &FSample::Watts) - Mean(Ride, &FSample::Watts)) < 3.0, ".fit keeps the power",
	      Mean(In.Samples, &FSample::Watts));
	Check(std::abs(Mean(In.Samples, &FSample::Cadence) - 90.0) < 1.0, ".fit keeps the cadence",
	      Mean(In.Samples, &FSample::Cadence));
	Check(std::abs(Mean(In.Samples, &FSample::HeartRate) - 140.0) < 1.0, ".fit keeps the heart rate",
	      Mean(In.Samples, &FSample::HeartRate));
	Check(std::abs(Mean(In.Samples, &FSample::Elevation) - Mean(Ride, &FSample::Elevation)) < 1.0,
	      ".fit keeps the elevation", Mean(In.Samples, &FSample::Elevation));

	// Truncated or corrupted files fail without reading past the end.
	FImportedRide Bad;
	Check(!ParseFitRide(File.data(), 10, Bad), "a 10-byte .fit fails", 0.0);
	std::vector<uint8_t> NoMagic = File;
	NoMagic[9] = 'X';
	Check(!ParseFitRide(NoMagic.data(), NoMagic.size(), Bad), "a .fit without its magic fails", 0.0);
	for (size_t Cut : {size_t(14), size_t(20), size_t(100), File.size() / 2, File.size() - 3})
	{
		// Any outcome is fine as long as it returns: a cut file must not crash or hang the importer.
		ParseFitRide(File.data(), Cut, Bad);
	}
	Check(true, "cut .fit files return", 0.0);
}

static void GpxRoundTrip()
{
	const std::vector<FSample> Ride = Circle();
	const int64_t Start = 1794460000;
	const std::string Xml = WriteGpxRide("Coast & Harbour <loop>", Start, Ride);
	Check(Xml.find("Coast &amp; Harbour &lt;loop&gt;") != std::string::npos, ".gpx escapes the name", 0.0);
	FImportedRide In;
	Check(ParseGpxRide(Xml, In), "our .gpx parses", double(Xml.size()));
	Check(In.Name == "Coast & Harbour <loop>", ".gpx keeps the name", double(In.Name.size()));
	// The first point is a second in, so the start is the first point's time.
	Check(std::abs(double(In.StartUnix - Start)) <= 1.0, ".gpx keeps the start time", double(In.StartUnix - Start));
	Check(std::abs(double(In.Samples.size()) - 600.0) <= 2.0, ".gpx keeps a sample a second", double(In.Samples.size()));
	if (In.Samples.empty())
	{
		return;
	}
	// Distance comes from the positions: the arc's chords, 8 m each, less the first.
	Check(std::abs(In.Samples.back().Metres - 4792.0) < 30.0, ".gpx distance from positions", In.Samples.back().Metres);
	Check(std::abs(Mean(In.Samples, &FSample::Watts) - Mean(Ride, &FSample::Watts)) < 3.0, ".gpx keeps the power",
	      Mean(In.Samples, &FSample::Watts));
	Check(std::abs(Mean(In.Samples, &FSample::HeartRate) - 140.0) < 1.0, ".gpx keeps the heart rate",
	      Mean(In.Samples, &FSample::HeartRate));
	Check(std::abs(Mean(In.Samples, &FSample::Cadence) - 90.0) < 1.0, ".gpx keeps the cadence",
	      Mean(In.Samples, &FSample::Cadence));
}

static void ForeignGpx()
{
	// Another app's track: a gpx: prefix, single quotes, spaces round '=', no extensions, a point
	// every 10 s moving 0.001 degrees east, and a 5-minute coffee stop after the eighth.
	std::string Xml = "<?xml version='1.0'?>\n<gpx:gpx xmlns:gpx='http://www.topografix.com/GPX/1/1'>"
	                  "<gpx:trk><gpx:name>Morning Ride</gpx:name><gpx:trkseg>";
	const int64_t Start = ImportDetail::ParseIso8601Utc("2026-06-01T07:00:00Z");
	char Buf[256];
	for (int I = 0; I < 12; ++I)
	{
		const int64_t T = Start + I * 10 + (I >= 8 ? 300 : 0);
		std::snprintf(Buf, sizeof(Buf),
		              "<gpx:trkpt lat='41.900000' lon = '%.6f'><gpx:ele>180</gpx:ele>"
		              "<gpx:time>2026-06-01T07:%02d:%02dZ</gpx:time></gpx:trkpt>",
		              -87.65 + 0.001 * (I >= 8 ? I - 1 : I), int((T - Start) / 60), int((T - Start) % 60));
		Xml += Buf;
	}
	Xml += "</gpx:trkseg></gpx:trk></gpx:gpx>";
	FImportedRide In;
	Check(ParseGpxRide(Xml, In), "a prefixed, single-quoted .gpx parses", 0.0);
	Check(In.Name == "Morning Ride", "its name", double(In.Name.size()));
	Check(In.StartUnix == Start, "its start", double(In.StartUnix - Start));
	if (In.Samples.empty())
	{
		Check(false, "it has samples", 0.0);
		return;
	}
	// 10 x 0.001 degrees of longitude at 41.9 N is 10 x 82.9 m.
	Check(std::abs(In.Samples.back().Metres - 829.0) < 10.0, "its distance", In.Samples.back().Metres);
	Check(In.Samples.back().Seconds < 150.0, "the coffee stop is not riding time", In.Samples.back().Seconds);

	FImportedRide Empty;
	Check(!ParseGpxRide("", Empty), "an empty .gpx fails", 0.0);
	Check(!ParseGpxRide("<gpx><trk><trkseg></trkseg></trk></gpx>", Empty), "a .gpx without points fails", 0.0);
	Check(!ParseGpxRide("<gpx><trk><trkseg><trkpt lat=\"1\" lon=\"2\"><time>2026-06-01T07:00:00Z", Empty),
	      "a cut .gpx fails", 0.0);
}

static void Times()
{
	using ImportDetail::ParseIso8601Utc;
	Check(ParseIso8601Utc("1970-01-01T00:00:00Z") == 0, "the epoch", 0.0);
	Check(ParseIso8601Utc("2024-01-01T00:00:00Z") == 1704067200, "2024", double(ParseIso8601Utc("2024-01-01T00:00:00Z")));
	Check(ParseIso8601Utc("2024-02-29T12:00:00Z") == 1709208000, "a leap day", double(ParseIso8601Utc("2024-02-29T12:00:00Z")));
	Check(ParseIso8601Utc("2024-01-01T00:00:00.750Z") == 1704067200, "fractional seconds",
	      double(ParseIso8601Utc("2024-01-01T00:00:00.750Z")));
	Check(ParseIso8601Utc("2024-01-01T02:00:00+02:00") == 1704067200, "an offset",
	      double(ParseIso8601Utc("2024-01-01T02:00:00+02:00")));
	Check(ParseIso8601Utc("yesterday") <= 0, "not a time", double(ParseIso8601Utc("yesterday")));
}

int main()
{
	FitRoundTrip();
	GpxRoundTrip();
	ForeignGpx();
	Times();
	std::printf("%s\n", Failures ? "FAILED" : "passed");
	return Failures ? 1 : 0;
}
