// Checks StravaUpload.h without the engine: the auth choice, the token refresh's form and the
// upload's multipart body,
// the login's callback, and the upload's refresh and polling against a fake Strava on 127.0.0.1.
// Run with tests/run.sh.
#include "FitFile.h"
#include "StravaLocal.h"

#include <algorithm>
#include <cstdio>
#include <cstring>
#include <thread>

using namespace Veloverse::Strava;

static int Failures = 0;

static void Check(bool Ok, const char* What)
{
	std::printf("%s %s\n", Ok ? "ok  " : "FAIL", What);
	Failures += Ok ? 0 : 1;
}

// ---- A fake Strava on 127.0.0.1 ------------------------------------------------------------------

static int Connect(int Port)
{
	const int S = socket(AF_INET, SOCK_STREAM, 0);
	sockaddr_in A{};
	A.sin_family = AF_INET;
	A.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
	A.sin_port = htons(static_cast<uint16_t>(Port));
	if (connect(S, reinterpret_cast<sockaddr*>(&A), sizeof(A)) != 0)
	{
		close(S);
		return -1;
	}
	return S;
}

// Reads a whole request or reply: the head, then Content-Length bytes.
static std::string ReadAll(int S)
{
	std::string Text;
	char Buffer[4096];
	while (Readable(S, 3000))
	{
		const ssize_t Got = recv(S, Buffer, sizeof(Buffer), 0);
		if (Got <= 0)
		{
			break;
		}
		Text.append(Buffer, static_cast<size_t>(Got));
		const size_t Head = Text.find("\r\n\r\n");
		const size_t Length = Text.find("Content-Length: ");
		if (Head != std::string::npos &&
		    Text.size() >= Head + 4 + (Length < Head ? std::atoll(Text.c_str() + Length + 16) : 0))
		{
			break;
		}
	}
	return Text;
}

struct FServed
{
	int Status;
	std::string Body;
};

// Answers each connection with the next scripted reply, and keeps what was asked.
struct FFakeStrava
{
	int Socket = -1, Port = 0;
	std::vector<std::string> Asked;
	std::thread Thread;

	explicit FFakeStrava(std::vector<FServed> Script)
	{
		Socket = socket(AF_INET, SOCK_STREAM, 0);
		sockaddr_in A{};
		A.sin_family = AF_INET;
		A.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
		socklen_t Length = sizeof(A);
		if (bind(Socket, reinterpret_cast<sockaddr*>(&A), sizeof(A)) != 0 || listen(Socket, 16) != 0 ||
		    getsockname(Socket, reinterpret_cast<sockaddr*>(&A), &Length) != 0)
		{
			std::abort();
		}
		Port = ntohs(A.sin_port);
		Thread = std::thread(
		    [this, Script]
		    {
			    for (const FServed& R : Script)
			    {
				    if (!Readable(Socket, 3000))
				    {
					    return;
				    }
				    const int Peer = accept(Socket, nullptr, nullptr);
				    Asked.push_back(ReadAll(Peer));
				    const std::string Out = "HTTP/1.1 " + std::to_string(R.Status) + " X\r\nContent-Length: " +
				                            std::to_string(R.Body.size()) + "\r\n\r\n" + R.Body;
				    send(Peer, Out.data(), Out.size(), MSG_NOSIGNAL);
				    close(Peer);
			    }
		    });
	}
	std::string Base() const { return "http://127.0.0.1:" + std::to_string(Port); }
	void Finish()
	{
		Thread.join();
		close(Socket);
	}
};

static FResponse Send(const FRequest& R)
{
	const size_t Host = R.Url.find("127.0.0.1:") + 10;
	const size_t Path = R.Url.find('/', Host);
	const int S = Connect(std::atoi(R.Url.c_str() + Host));
	if (S < 0)
	{
		return {};
	}
	std::string Out = R.Verb + " " + R.Url.substr(Path) + " HTTP/1.1\r\nAuthorization: " + R.Authorization +
	                  "\r\nContent-Type: " + R.ContentType + "\r\nContent-Length: " + std::to_string(R.Body.size()) +
	                  "\r\n\r\n" + R.Body;
	send(S, Out.data(), Out.size(), MSG_NOSIGNAL);
	const std::string In = ReadAll(S);
	close(S);
	const size_t Head = In.find("\r\n\r\n");
	return Head == std::string::npos ? FResponse{} : FResponse{std::atoi(In.c_str() + 9), In.substr(Head + 4)};
}

struct FRun
{
	FOutcome Out;
	std::vector<std::string> Asked;
	FAccount Tokens;
	int Saves = 0;
};

static FRun Run(const std::vector<FServed>& Script, FAccount Account, const std::string& Resume = "", int MaxPolls = 30)
{
	FFakeStrava Server(Script);
	FUpload Upload(Server.Base(), std::move(Account), "Coast loop", "ride.fit", {1, 2, 3}, Resume);
	Upload.PollSeconds = 0.0;
	Upload.MaxPolls = MaxPolls;
	FRun R;
	FRequest Request = Upload.Start(1000);
	for (bool bMore = true; bMore;)
	{
		const FResponse Reply = Send(Request);
		bMore = Upload.Next(Reply, 1000, Request);
		R.Saves += Upload.TakeNewTokens() ? 1 : 0;
	}
	Server.Finish();
	R.Out = Upload.Outcome();
	R.Asked = Server.Asked;
	R.Tokens = Upload.Tokens();
	return R;
}

static bool Has(const std::string& Text, const std::string& Part) { return Text.find(Part) != std::string::npos; }

static void Callbacks()
{
	const std::string Url = AuthorizeUrl("123", 4567, "abc");
	Check(Url.rfind("https://www.strava.com/oauth/authorize?client_id=123&", 0) == 0 &&
	          Has(Url, "redirect_uri=http%3A%2F%2F127.0.0.1%3A4567%2Fcallback") && Has(Url, "scope=activity%3Awrite&") &&
	          Has(Url, "state=abc") && Has(Url, "response_type=code"),
	      "the approval page's address asks for uploads only");
	Check(NewState().size() == 32 && NewState() != NewState(), "each state is new");

	const std::string Good = "GET /callback?state=abc&code=c%2F1&scope=read,activity:write HTTP/1.1";
	const FCallback Code = ParseCallback(Good, "abc");
	Check(Code.Kind == ECallback::Code && Code.Code == "c/1", "an approval gives its code");
	Check(ParseCallback(Good, "xyz").Kind == ECallback::BadState, "another state is refused");
	Check(ParseCallback("GET /callback?code=c&scope=activity:write HTTP/1.1", "abc").Kind == ECallback::BadState,
	      "no state is refused");
	Check(ParseCallback(Good, "").Kind == ECallback::BadState, "no expected state refuses all");
	Check(ParseCallback("GET /callback?state=abc&error=access_denied HTTP/1.1", "abc").Kind == ECallback::Denied,
	      "Cancel is a denial");
	Check(ParseCallback("GET /callback?state=abc&code=c&scope=read HTTP/1.1", "abc").Kind == ECallback::MissingScope,
	      "an unticked upload box is noticed");
	Check(ParseCallback("GET /favicon.ico HTTP/1.1", "abc").Kind == ECallback::Ignored &&
	          ParseCallback("POST /callback?state=abc&code=c HTTP/1.1", "abc").Kind == ECallback::Ignored &&
	          ParseCallback("GET /callback?", "abc").Kind == ECallback::Ignored &&
	          ParseCallback("", "abc").Kind == ECallback::Ignored,
	      "other requests are ignored");
	Check(CodeForm("1", "s&", "c") == "client_id=1&client_secret=s%26&code=c&grant_type=authorization_code",
	      "the exchange form");
	Check(Base64("12345:abc123") == "MTIzNDU6YWJjMTIz" && Base64("a") == "YQ==", "base64");
	const FRequest Revoke = RevokeRequest("", {"12345", "abc123", "a", "r", 0});
	Check(Revoke.Url == "/oauth/revoke" && Revoke.Authorization == "Basic MTIzNDU6YWJjMTIz" &&
	          Revoke.Body == "token=r&token_type_hint=refresh_token",
	      "disconnecting revokes the refresh token");
}

// The listener, with each request sent from another thread.
static FCallback Listen(const std::vector<std::string>& Paths, double Seconds, bool bCancel = false)
{
	FCallbackListener Listener;
	if (!Listener.Open())
	{
		return {};
	}
	const int Port = Listener.Port();
	std::thread Browser(
	    [Paths, Port]
	    {
		    for (const std::string& Path : Paths)
		    {
			    const int S = Connect(Port);
			    const std::string Out = "GET " + Path + " HTTP/1.1\r\nHost: x\r\n\r\n";
			    send(S, Out.data(), Out.size(), MSG_NOSIGNAL);
			    ReadAll(S);
			    close(S);
		    }
	    });
	const std::atomic<bool> Cancel{bCancel};
	const FCallback Got = Listener.Wait("abc", Seconds, Cancel);
	Browser.join();
	Check(Connect(Port) < 0, "the listener closes after one answer");
	return Got;
}

static void Listener()
{
	const FCallback Got = Listen({"/favicon.ico", "/callback?state=nope&code=bad&scope=activity:write",
	                              "/callback?state=abc&code=good&scope=activity:write"},
	                             5.0);
	Check(Got.Kind == ECallback::Code && Got.Code == "good", "the listener waits past strays for our state");
	Check(Listen({"/callback?state=nope&code=bad"}, 0.5).Kind == ECallback::BadState, "only a wrong state: refused");
	Check(Listen({}, 0.2).Kind == ECallback::TimedOut, "the listener times out");
	Check(Listen({}, 5.0, true).Kind == ECallback::Cancelled, "the listener can be cancelled");
}

static void Uploads()
{
	const FAccount Fresh{"1", "secret", "old-access", "old-refresh", 100000};
	const FAccount Stale{"1", "secret", "old-access", "old-refresh", 900};
	const FServed Tokens{200, "{\"token_type\":\"Bearer\",\"access_token\":\"new-access\",\"expires_at\":22600,"
	                          "\"expires_in\":21600,\"refresh_token\":\"new-refresh\"}"};
	const FServed Taken{201, "{\"id\":77,\"id_str\":\"77\",\"external_id\":\"ride.fit\",\"error\":null,"
	                         "\"status\":\"Your activity is still being processed.\",\"activity_id\":null}"};
	const FServed Waiting{200, Taken.Body};
	const FServed Ready{200, "{\"id_str\":\"77\",\"error\":null,\"status\":\"Your activity is ready.\","
	                         "\"activity_id\":153243126000}"};

	FRun R = Run({Taken, Waiting, Ready}, Fresh);
	Check(R.Out.Result == EResult::Uploaded && R.Out.ActivityId == "153243126000" && R.Saves == 0,
	      "posted, polled until ready");
	Check(ActivityUrl(R.Out.ActivityId) == "https://www.strava.com/activities/153243126000" && ActivityUrl("x/1").empty(),
	      "the activity's link");
	Check(R.Asked.size() == 3 && R.Asked[0].rfind("POST /api/v3/uploads HTTP", 0) == 0 &&
	          Has(R.Asked[0], "Bearer old-access") && R.Asked[1].rfind("GET /api/v3/uploads/77 HTTP", 0) == 0,
	      "a fresh token isn't refreshed");

	R = Run({Tokens, Taken, Ready}, Stale);
	Check(R.Out.Result == EResult::Uploaded && R.Saves == 1 && R.Tokens.AccessToken == "new-access" &&
	          R.Tokens.RefreshToken == "new-refresh" && R.Tokens.ExpiresAt == 22600,
	      "an old token is refreshed and the new pair kept");
	Check(R.Asked.size() == 3 && R.Asked[0].rfind("POST /oauth/token HTTP", 0) == 0 &&
	          Has(R.Asked[0], "grant_type=refresh_token&refresh_token=old-refresh") &&
	          Has(R.Asked[1], "Bearer new-access"),
	      "the upload uses the new token");

	R = Run({{401, "{}"}, Tokens, Taken, Ready}, Fresh);
	Check(R.Out.Result == EResult::Uploaded && R.Saves == 1, "a 401 refreshes and tries again");
	R = Run({{401, "{}"}, Tokens, {401, "{}"}}, Fresh);
	Check(R.Out.Result == EResult::Failed && Has(R.Out.Message, "Connect again") && R.Asked.size() == 3,
	      "a second 401 gives up");
	R = Run({{400, "{}"}}, {"1", "secret", "", "revoked", 0});
	Check(R.Out.Result == EResult::Failed && Has(R.Out.Message, "Connect again"), "a revoked app says so");

	const std::string Dup = "{\"error\":\"ride.fit duplicate of activity 21234316\",\"status\":\"There was an error "
	                        "processing your activity.\",\"activity_id\":null}";
	R = Run({Taken, {200, Dup}}, Fresh);
	Check(R.Out.Result == EResult::Duplicate && R.Out.ActivityId == "21234316" && Has(R.Out.Message, "Delete"),
	      "a duplicate is already uploaded and says to delete first");
	R = Run({{400, Dup}}, Fresh);
	Check(R.Out.Result == EResult::Duplicate && Has(R.Out.Message, "Delete"), "a duplicate refused at once too");
	std::string Id;
	Check(IsDuplicate("2025.fit duplicate of <a href='/activities/99' target='_blank'>Ride</a>", Id) && Id == "99",
	      "a duplicate named by a link");

	// Re-uploading a ride that was already uploaded: starts a fresh POST (ignores any stale upload_id),
	// and never loses the existing activity link on a duplicate answer.
	const FState PriorUploaded{"uploaded", "Uploaded to Strava.", "111222", "77"};
	Check(ResumeIdFor(PriorUploaded, false) == "77" && ResumeIdFor(PriorUploaded, true).empty(),
	      "fresh upload ignores any saved upload_id");
	const FServed NewReady{200, "{\"id_str\":\"88\",\"error\":null,\"status\":\"Your activity is ready.\","
	                            "\"activity_id\":999888}"};
	const FServed NewTaken{201, "{\"id\":88,\"id_str\":\"88\",\"external_id\":\"ride.fit\",\"error\":null,"
	                            "\"status\":\"Your activity is still being processed.\",\"activity_id\":null}"};
	R = Run({NewTaken, NewReady}, Fresh, ResumeIdFor(PriorUploaded, true));
	const FState Reuploaded = NextState(PriorUploaded, R.Out);
	Check(R.Asked.size() == 2 && R.Asked[0].rfind("POST /api/v3/uploads HTTP", 0) == 0 &&
	          R.Asked[1].rfind("GET /api/v3/uploads/88 HTTP", 0) == 0 && Reuploaded.State == "uploaded" &&
	          Reuploaded.ActivityId == "999888" && Reuploaded.UploadId.empty(),
	      "fresh upload after uploaded posts anew and replaces the activity");

	const std::string DupNoId =
	    "{\"error\":\"ride.fit duplicate of an existing activity\",\"status\":\"There was an error.\"}";
	R = Run({{400, DupNoId}}, Fresh, ResumeIdFor(PriorUploaded, true));
	const FState KeptLink = NextState(PriorUploaded, R.Out);
	Check(R.Asked.size() == 1 && R.Asked[0].rfind("POST /api/v3/uploads HTTP", 0) == 0 &&
	          R.Out.Result == EResult::Duplicate && KeptLink.State == "uploaded" && KeptLink.ActivityId == "111222" &&
	          ActivityUrl(KeptLink.ActivityId) == "https://www.strava.com/activities/111222" &&
	          Has(KeptLink.Message, "Delete") && KeptLink.UploadId.empty(),
	      "duplicate without an id keeps the existing activity link");

	R = Run({NewTaken, {200, Dup}}, Fresh, ResumeIdFor(PriorUploaded, true));
	const FState NamedDup = NextState(PriorUploaded, R.Out);
	Check(R.Out.Result == EResult::Duplicate && NamedDup.State == "uploaded" && NamedDup.ActivityId == "21234316" &&
	          Has(NamedDup.Message, "Delete") && NamedDup.UploadId.empty(),
	      "duplicate naming an activity updates to that link");

	R = Run({NewTaken, Waiting, {500, ""}}, Fresh, ResumeIdFor(PriorUploaded, true), 2);
	const FState ReProc = NextState(PriorUploaded, R.Out);
	Check(ReProc.State == "processing" && ReProc.ActivityId == "111222" && ReProc.UploadId == "88",
	      "processing after re-upload keeps the old activity id and saves the new upload_id");

	R = Run({{500, "{}"}}, Fresh, ResumeIdFor(PriorUploaded, true));
	const FState ReFail = NextState(PriorUploaded, R.Out);
	Check(ReFail.State == "failed" && ReFail.ActivityId == "111222" && ReFail.UploadId.empty(),
	      "failed re-upload keeps the old activity id and clears stale upload_id");

	R = Run({Taken, {200, "{\"error\":\"Time information is <b>missing</b>.\",\"status\":\"There was an error\"}"}}, Fresh);
	Check(R.Out.Result == EResult::Failed && R.Out.Message == "Strava: Time information is missing." &&
	          R.Out.UploadId.empty(),
	      "the real error is shown, without its HTML");
	R = Run({Taken, Waiting, {500, ""}}, Fresh, "", 2);
	Check(R.Out.Result == EResult::Processing && R.Out.UploadId == "77", "polling gives up and keeps the upload's id");
	R = Run({Ready}, Fresh, "77");
	Check(R.Out.Result == EResult::Uploaded && R.Asked.size() == 1 && R.Asked[0].rfind("GET ", 0) == 0,
	      "checking again doesn't post again");
	R = Run({{429, "{}"}}, Fresh);
	Check(R.Out.Result == EResult::Failed && Has(R.Out.Message, "limit"), "the rate limit is explained");

	FUpload Offline("http://127.0.0.1:1", Fresh, "n", "r.fit", {1});
	FRequest Next = Offline.Start(1000);
	Check(!Offline.Next(Send(Next), 1000, Next) && Offline.Outcome().Result == EResult::Failed, "offline fails");

	const std::map<std::string, std::string> F =
	    JsonFields("{\"athlete\":{\"access_token\":\"inner\"},\"a\":[1,\"x\"],\"b\":\"q\\\"\\/\",\"c\":null,\"d\":5}");
	Check(F.size() == 2 && F.at("b") == "q\"/" && F.at("d") == "5", "only top-level fields are read");
}

static void Names()
{
	Check(ActivityName("The Grand Tour") == "Veloverse - The Grand Tour", "a route's name");
	Check(ActivityName("A, then B") == "Veloverse - A, then B", "a changed route's name");
	Check(ActivityName("") == "Veloverse Ride", "no route");
	const std::string Route = "C\xC3\xB4te \xE2\x86\x92 Vael";
	const std::vector<uint8_t> Body = UploadBody(Route, "r.fit", {1});
	Check(Has(std::string(Body.begin(), Body.end()), "\r\n\r\nVeloverse - " + Route + "\r\n"), "non-ASCII is kept");
}

// A ride as the game saves it: the positions read back, and the upload keeps its map.
static void Positions()
{
	std::vector<Veloverse::FSample> Ride;
	for (int I = 1; I <= 40; ++I)
	{
		Veloverse::FSample S;
		S.Seconds = I;
		S.Metres = I * 8.0;
		S.Speed = 8.0;
		S.East = I * 8.0;
		S.South = I * 2.0;
		Ride.push_back(S);
	}
	const Veloverse::FSummary Sum = Veloverse::Summarize(Ride, 250.0);
	for (const bool bPositions : {true, false})
	{
		const std::vector<uint8_t> Fit = Veloverse::Fit::Activity(Ride, Sum, 1794460000, 250.0, bPositions);
		Check(HasPositions(Fit) == bPositions, bPositions ? "a saved ride has positions" : "a ride without them");
		const std::vector<uint8_t> Body = UploadBody("Coast loop", "r.fit", Fit);
		const std::string Text(Body.begin(), Body.end());
		Check(Has(Text, "name=\"trainer\"") != bPositions && Has(Text, "VirtualRide"),
		      bPositions ? "positions: no trainer field" : "no positions: trainer");
	}

	// The records themselves: valid degrees, where the ride went.
	const std::vector<uint8_t> Fit = Veloverse::Fit::Activity(Ride, Sum, 1794460000, 250.0);
	Veloverse::FImportedRide Read;
	Check(Veloverse::ParseFitRide(Fit.data(), Fit.size(), Read) && Read.bHasPositions && Read.Samples.size() == 40,
	      "the .fit reads back");
	const Veloverse::FSample& Last = Read.Samples.back();
	Check(std::abs(Last.East - 312.0) < 0.1 && std::abs(Last.South - 78.0) < 0.1, "its positions are the ride's");
	Veloverse::ImportDetail::FRawPoint Point;
	double Lat = 0.0, Lon = 0.0;
	Veloverse::Geo::ToLatLon(Ride[0].East, Ride[0].South, Lat, Lon);
	for (int Field = 0; Field < 2; ++Field)
	{
		const int32_t V = static_cast<int32_t>(Veloverse::Fit::Semicircles(Field ? Lon : Lat));
		uint8_t Bytes[4];
		std::memcpy(Bytes, &V, 4);
		Veloverse::ImportDetail::ApplyFitRecordField(static_cast<uint8_t>(Field), 4, Bytes, false, Point);
		Check(std::search(Fit.begin(), Fit.end(), Bytes, Bytes + 4) != Fit.end(), Field ? "the longitude" : "the latitude");
	}
	Check(Point.HasPos() && std::abs(Point.Lat - Lat) < 1e-6 && std::abs(Point.Lon - Lon) < 1e-6, "valid degrees");
}

static void PrivateFile()
{
	char Folder[] = "/tmp/veloverse-strava-XXXXXX";
	if (!mkdtemp(Folder))
	{
		Check(false, "a temp folder");
		return;
	}
	const std::string Path = std::string(Folder) + "/strava.json";
	umask(0);
	// A file left readable by all (made by hand) is replaced by one that isn't.
	if (FILE* Old = std::fopen(Path.c_str(), "w"))
	{
		std::fclose(Old);
	}
	chmod(Path.c_str(), 0644);
	Check(WritePrivateFile(Path, "{}"), "the file is written");
	struct stat Info{};
	Check(stat(Path.c_str(), &Info) == 0 && (Info.st_mode & 0777) == 0600 && Info.st_size == 2,
	      "only its owner can read it");
	unlink(Path.c_str());
	rmdir(Folder);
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
	Check(Text.find("name=\"sport_type\"\r\n\r\nVirtualRide\r\n") != std::string::npos, "it's a virtual ride");
	Check(Text.find("name=\"trainer\"\r\n\r\n1\r\n") != std::string::npos, "without positions it's a trainer ride");
	Check(Text.find("name=\"name\"\r\n\r\nVeloverse - Coast loop  X-Evil: 1\r\n") != std::string::npos,
	      "line breaks in the name can't start a header");
	Check(Text.find("filename=\"ride _1_.fit\"") != std::string::npos, "quotes in the file name are replaced");
	const std::string FitText(Fit.begin(), Fit.end());
	const size_t At = Text.find("application/octet-stream\r\n\r\n");
	Check(At != std::string::npos && Text.compare(At + 28, Fit.size(), FitText) == 0, "the .fit's bytes follow, NULs and all");
	const std::vector<uint8_t> Unnamed = UploadBody("", "r.fit", Fit);
	Check(std::string(Unnamed.begin(), Unnamed.end()).find("\r\n\r\nVeloverse Ride\r\n") != std::string::npos,
	      "an unnamed ride is named");
	Names();
	Positions();

	Callbacks();
	Listener();
	Uploads();
	PrivateFile();

	std::printf("%s\n", Failures ? "FAILED" : "passed");
	return Failures ? 1 : 0;
}
