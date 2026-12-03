// Checks StravaUpload.h without the engine: the auth choice, the token refresh's form and the
// upload's multipart body. Run with tests/run.sh.
#include "StravaUpload.h"

#include <cstdio>

using namespace Veloverse::Strava;

static int Failures = 0;

static void Check(bool Ok, const char* What)
{
	std::printf("%s %s\n", Ok ? "ok  " : "FAIL", What);
	Failures += Ok ? 0 : 1;
}

int main()
{
	Check(ChooseAuth("", "", "", "") == EAuth::Browser, "nothing configured opens the browser");
	Check(ChooseAuth("", "123", "", "r") == EAuth::Browser, "half an app opens the browser");
	Check(ChooseAuth("a", "", "", "") == EAuth::Token, "an access token alone uploads with it");
	Check(ChooseAuth("a", "123", "", "r") == EAuth::Token, "half an app falls back to the access token");
	Check(ChooseAuth("", "123", "s", "r") == EAuth::Refresh, "an app refreshes");
	Check(ChooseAuth("a", "123", "s", "r") == EAuth::Refresh, "an app refreshes even with a token");

	Check(UrlEncode("abcXYZ019-_.~") == "abcXYZ019-_.~", "unreserved characters pass");
	Check(UrlEncode("a b+c/=&") == "a%20b%2Bc%2F%3D%26", "reserved characters are escaped");
	Check(UrlEncode("\xC3\xA9") == "%C3%A9", "UTF-8 is escaped by byte");
	Check(RefreshForm("123", "s&cret", "r=1") ==
	          "client_id=123&client_secret=s%26cret&grant_type=refresh_token&refresh_token=r%3D1",
	      "the refresh form");

	const std::vector<uint8_t> Fit = {14, 0x10, 0, 0, 0, 0, 0, 0, '.', 'F', 'I', 'T', 0, 0};
	const std::vector<uint8_t> Body = UploadBody("Coast loop\r\nX-Evil: 1", "ride \"1\".fit", Fit);
	const std::string Text(Body.begin(), Body.end());
	const std::string B = std::string("--") + Boundary;
	Check(Text.rfind(B + "\r\n", 0) == 0, "the body opens with the boundary");
	Check(Text.size() >= B.size() + 6 && Text.compare(Text.size() - B.size() - 4, B.size() + 4, B + "--\r\n") == 0,
	      "the body closes with the boundary");
	Check(Text.find("name=\"data_type\"\r\n\r\nfit\r\n") != std::string::npos, "the data type is fit");
	Check(Text.find("name=\"trainer\"\r\n\r\n1\r\n") != std::string::npos, "it's a trainer ride");
	Check(Text.find("name=\"name\"\r\n\r\nCoast loop  X-Evil: 1\r\n") != std::string::npos,
	      "line breaks in the name can't start a header");
	Check(Text.find("filename=\"ride _1_.fit\"") != std::string::npos, "quotes in the file name are replaced");
	const std::string FitText(Fit.begin(), Fit.end());
	const size_t At = Text.find("application/octet-stream\r\n\r\n");
	Check(At != std::string::npos && Text.compare(At + 28, Fit.size(), FitText) == 0, "the .fit's bytes follow, NULs and all");
	const std::vector<uint8_t> Unnamed = UploadBody("", "r.fit", Fit);
	Check(std::string(Unnamed.begin(), Unnamed.end()).find("\r\n\r\nVeloverse Ride\r\n") != std::string::npos,
	      "an unnamed ride is named");

	std::printf("%s\n", Failures ? "FAILED" : "passed");
	return Failures ? 1 : 0;
}
