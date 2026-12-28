// The engine-free half of Strava (RideStrava.cpp): logging in, keeping the access token fresh,
// uploading a ride and waiting for Strava to process it. It says which request to send and reads
// the reply; the caller does the sending. No Unreal types, so tests/strava_upload_test.cpp checks
// it against a local fake server with the system compiler.
// Endpoints and the scope are from developers.strava.com/docs/authentication and /docs/uploads.
#pragma once

#include "RideImport.h"

#include <cstdint>
#include <cstdlib>
#include <map>
#include <random>
#include <string>
#include <utility>
#include <vector>

namespace Veloverse::Strava
{
// How an upload authorises, from strava.json's fields.
enum class EAuth
{
	Browser, // nothing usable: open Strava's upload page and the .fit's folder instead
	Refresh, // an app's client id, secret and refresh token: get a fresh access token first
	Token,   // only an access token: upload with it as it is
};

inline EAuth ChooseAuth(const std::string& AccessToken, const std::string& ClientId, const std::string& ClientSecret,
                        const std::string& RefreshToken)
{
	if (!ClientId.empty() && !ClientSecret.empty() && !RefreshToken.empty())
	{
		return EAuth::Refresh;
	}
	return AccessToken.empty() ? EAuth::Browser : EAuth::Token;
}

// RFC 3986 percent-encoding for an application/x-www-form-urlencoded value.
inline std::string UrlEncode(const std::string& Value)
{
	static const char* Hex = "0123456789ABCDEF";
	std::string Out;
	for (const unsigned char C : Value)
	{
		if ((C >= 'A' && C <= 'Z') || (C >= 'a' && C <= 'z') || (C >= '0' && C <= '9') || C == '-' || C == '_' ||
		    C == '.' || C == '~')
		{
			Out.push_back(static_cast<char>(C));
		}
		else
		{
			Out.push_back('%');
			Out.push_back(Hex[C >> 4]);
			Out.push_back(Hex[C & 15]);
		}
	}
	return Out;
}

// The POST body for https://www.strava.com/oauth/token.
inline std::string RefreshForm(const std::string& ClientId, const std::string& ClientSecret,
                               const std::string& RefreshToken)
{
	return "client_id=" + UrlEncode(ClientId) + "&client_secret=" + UrlEncode(ClientSecret) +
	       "&grant_type=refresh_token&refresh_token=" + UrlEncode(RefreshToken);
}

inline constexpr const char* Boundary = "----VeloverseStravaBoundary7MA4YWxkTrZu0gW";

// A form field's value with no line breaks, so a ride's name can't end its part early.
inline std::string OneLine(const std::string& Value)
{
	std::string Out;
	for (const char C : Value)
	{
		Out.push_back(C == '\r' || C == '\n' ? ' ' : C);
	}
	return Out;
}

// The route a ride began on, from the name its file keeps. Rides saved before the file kept the first
// route on its own hold every route the rider took, joined by one of these; the first is the start.
inline std::string FirstRoute(const std::string& Joined)
{
	static const char* const Joins[] = {", then ", " \xE2\x86\x92 ", " + Free Ride"};
	size_t Cut = Joined.size();
	for (const char* Join : Joins)
	{
		const size_t At = Joined.find(Join);
		if (At != std::string::npos && At > 0 && At < Cut)
		{
			Cut = At;
		}
	}
	return Joined.substr(0, Cut);
}

// What Strava is told the ride was: the workout if it did one, else the route it began on. Route is
// the file's joined name; Start and Workout are the fields newer files keep (a route may itself
// hold a separator, which only Start survives). "" if the ride has neither.
inline std::string ActivityLabel(const std::string& Route, const std::string& Start = "",
                                 const std::string& Workout = "")
{
	if (!Workout.empty())
	{
		return Workout;
	}
	return Start.empty() ? FirstRoute(Route) : Start;
}

// What the activity is called on Strava, from ActivityLabel.
inline std::string ActivityName(const std::string& Route)
{
	return Route.empty() ? std::string("Veloverse Ride") : "Veloverse - " + Route;
}

// Whether any of the .fit's records says where it was. An imported indoor ride may not.
inline bool HasPositions(const std::vector<uint8_t>& Fit)
{
	FImportedRide Ride;
	ParseFitRide(Fit.data(), Fit.size(), Ride); // the flag holds for a ride too short to import, too
	return Ride.bHasPositions;
}

// The multipart/form-data body for https://www.strava.com/api/v3/uploads: a virtual ride as .fit.
inline std::vector<uint8_t> UploadBody(const std::string& Route, const std::string& FitName,
                                       const std::vector<uint8_t>& Fit)
{
	std::string Head;
	auto Field = [&Head](const std::string& Name, const std::string& Value)
	{
		Head += std::string("--") + Boundary + "\r\nContent-Disposition: form-data; name=\"" + Name + "\"\r\n\r\n" +
		        OneLine(Value) + "\r\n";
	};
	Field("data_type", "fit");
	Field("name", ActivityName(Route));
	Field("sport_type", "VirtualRide");
	// Strava makes a trainer activity stationary, which drops its map.
	if (!HasPositions(Fit))
	{
		Field("trainer", "1");
	}
	std::string File = FitName;
	for (char& C : File)
	{
		C = (C == '"' || C == '\r' || C == '\n') ? '_' : C;
	}
	Head += std::string("--") + Boundary + "\r\nContent-Disposition: form-data; name=\"file\"; filename=\"" + File +
	        "\"\r\nContent-Type: application/octet-stream\r\n\r\n";
	const std::string Tail = std::string("\r\n--") + Boundary + "--\r\n";
	std::vector<uint8_t> Body(Head.begin(), Head.end());
	Body.insert(Body.end(), Fit.begin(), Fit.end());
	Body.insert(Body.end(), Tail.begin(), Tail.end());
	return Body;
}

// ---- Logging in ----------------------------------------------------------------------------------

inline constexpr const char* Site = "https://www.strava.com";
inline constexpr const char* Scope = "activity:write"; // uploads, and nothing else

inline std::string UrlDecode(const std::string& Value)
{
	auto Digit = [](char C)
	{
		return C >= '0' && C <= '9' ? C - '0' : C >= 'a' && C <= 'f' ? C - 'a' + 10 : C >= 'A' && C <= 'F' ? C - 'A' + 10 : -1;
	};
	std::string Out;
	for (size_t I = 0; I < Value.size(); ++I)
	{
		if (Value[I] == '%' && I + 2 < Value.size() && Digit(Value[I + 1]) >= 0 && Digit(Value[I + 2]) >= 0)
		{
			Out.push_back(static_cast<char>(Digit(Value[I + 1]) * 16 + Digit(Value[I + 2])));
			I += 2;
		}
		else
		{
			Out.push_back(Value[I] == '+' ? ' ' : Value[I]);
		}
	}
	return Out;
}

// An unguessable value Strava hands back with the code, so only our own approval page is answered.
inline std::string NewState()
{
	static const char* Hex = "0123456789abcdef";
	std::random_device Random;
	std::string Out;
	for (int I = 0; I < 32; ++I)
	{
		Out.push_back(Hex[Random() & 15]);
	}
	return Out;
}

inline std::string RedirectUri(int Port) { return "http://127.0.0.1:" + std::to_string(Port) + "/callback"; }

// approval_prompt=force, so connecting again always shows the page (and its checkbox for uploads).
inline std::string AuthorizeUrl(const std::string& ClientId, int Port, const std::string& State)
{
	return std::string(Site) + "/oauth/authorize?client_id=" + UrlEncode(ClientId) +
	       "&redirect_uri=" + UrlEncode(RedirectUri(Port)) + "&response_type=code&approval_prompt=force&scope=" +
	       UrlEncode(Scope) + "&state=" + UrlEncode(State);
}

enum class ECallback
{
	Ignored,      // not the callback (a favicon, say)
	BadState,     // not from the approval page we opened
	Denied,       // the rider pressed Cancel
	MissingScope, // approved with the upload box unticked
	Code,         // approved: exchange it
	TimedOut,     // the listener gave up (StravaLocal.h)
	Cancelled,
};

struct FCallback
{
	ECallback Kind = ECallback::Ignored;
	std::string Code;
};

// The listener's request line, "GET /callback?state=..&code=..&scope=.. HTTP/1.1".
inline FCallback ParseCallback(const std::string& RequestLine, const std::string& State)
{
	const std::string Prefix = "GET /callback?";
	const size_t End = RequestLine.find(' ', Prefix.size());
	if (RequestLine.rfind(Prefix, 0) != 0 || End == std::string::npos)
	{
		return {};
	}
	std::map<std::string, std::string> Query;
	const std::string Text = RequestLine.substr(Prefix.size(), End - Prefix.size());
	for (size_t At = 0; At <= Text.size();)
	{
		size_t Next = Text.find('&', At);
		Next = Next == std::string::npos ? Text.size() : Next;
		const std::string Pair = Text.substr(At, Next - At);
		const size_t Eq = Pair.find('=');
		if (Eq != std::string::npos)
		{
			Query[UrlDecode(Pair.substr(0, Eq))] = UrlDecode(Pair.substr(Eq + 1));
		}
		At = Next + 1;
	}
	if (State.empty() || Query["state"] != State)
	{
		return {ECallback::BadState, ""};
	}
	if (!Query["error"].empty())
	{
		return {ECallback::Denied, ""};
	}
	if (Query["code"].empty())
	{
		return {};
	}
	std::string Granted = "," + Query["scope"] + ",";
	for (char& C : Granted)
	{
		C = C == ' ' ? ',' : C;
	}
	if (Granted.find(std::string(",") + Scope + ",") == std::string::npos)
	{
		return {ECallback::MissingScope, ""};
	}
	return {ECallback::Code, Query["code"]};
}

// The POST body that trades the approval's code for the tokens.
inline std::string CodeForm(const std::string& ClientId, const std::string& ClientSecret, const std::string& Code)
{
	return "client_id=" + UrlEncode(ClientId) + "&client_secret=" + UrlEncode(ClientSecret) +
	       "&code=" + UrlEncode(Code) + "&grant_type=authorization_code";
}

inline std::string Base64(const std::string& Value)
{
	static const char* Set = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
	std::string Out;
	uint32_t Bits = 0;
	int Count = 0;
	for (const unsigned char C : Value)
	{
		Bits = (Bits << 8) | C;
		for (Count += 8; Count >= 6; Count -= 6)
		{
			Out.push_back(Set[(Bits >> (Count - 6)) & 63]);
		}
	}
	if (Count > 0)
	{
		Out.push_back(Set[(Bits << (6 - Count)) & 63]);
	}
	while (Out.size() % 4)
	{
		Out.push_back('=');
	}
	return Out;
}

// ---- Replies -------------------------------------------------------------------------------------

// The top-level fields of a JSON object, strings unescaped and numbers as written; nulls, objects
// and arrays are left out. Enough for Strava's token and upload replies.
inline std::map<std::string, std::string> JsonFields(const std::string& Json)
{
	std::map<std::string, std::string> Out;
	size_t At = 0;
	int Depth = 0;
	std::string Key;
	bool bValue = false;
	auto Put = [&](const std::string& Value)
	{
		if (Depth == 1 && bValue && !Key.empty())
		{
			Out[Key] = Value;
			Key.clear();
			bValue = false;
		}
	};
	auto Text = [&]
	{
		std::string Value;
		for (++At; At < Json.size() && Json[At] != '"'; ++At)
		{
			if (Json[At] != '\\' || At + 1 >= Json.size())
			{
				Value.push_back(Json[At]);
				continue;
			}
			const char C = Json[++At];
			if (C == 'u' && At + 4 < Json.size())
			{
				const long Point = std::strtol(Json.substr(At + 1, 4).c_str(), nullptr, 16);
				Value.push_back(Point > 0 && Point < 128 ? static_cast<char>(Point) : '?');
				At += 4;
			}
			else
			{
				Value.push_back(C == 'n' || C == 'r' || C == 't' ? ' ' : C);
			}
		}
		++At;
		return Value;
	};
	while (At < Json.size())
	{
		const char C = Json[At];
		if (C == '"')
		{
			const std::string Value = Text();
			if (Depth == 1 && !bValue)
			{
				Key = Value;
			}
			else
			{
				Put(Value);
			}
			continue;
		}
		if (C == '{' || C == '[')
		{
			if (Depth == 1)
			{
				Key.clear();
				bValue = false;
			}
			++Depth;
		}
		else if (C == '}' || C == ']')
		{
			--Depth;
		}
		else if (C == ':' && Depth == 1)
		{
			bValue = true;
		}
		else if (C == ',' && Depth == 1)
		{
			Key.clear();
			bValue = false;
		}
		else if (Depth == 1 && bValue && C != ' ' && C != '\n' && C != '\r' && C != '\t')
		{
			size_t End = Json.find_first_of(",}] \n\r\t", At);
			End = End == std::string::npos ? Json.size() : End;
			const std::string Value = Json.substr(At, End - At);
			if (Value == "null")
			{
				Key.clear();
				bValue = false;
			}
			Put(Value);
			At = End;
			continue;
		}
		++At;
	}
	return Out;
}

// Strava's errors may hold HTML: the tags go, and a long one is cut.
inline std::string PlainText(const std::string& Value)
{
	std::string Out;
	bool bTag = false;
	for (const char C : Value)
	{
		if (C == '<' || C == '>')
		{
			bTag = C == '<';
		}
		else if (!bTag)
		{
			Out.push_back(C);
		}
	}
	if (Out.size() > 140)
	{
		Out = Out.substr(0, 137) + "...";
	}
	return Out;
}

inline bool IsId(const std::string& Value)
{
	return !Value.empty() && Value != "0" && Value.find_first_not_of("0123456789") == std::string::npos;
}

// Whether an error says the ride is already there ("ride.fit duplicate of activity 123", or with
// the activity as a link), and if it names it, which activity.
inline bool IsDuplicate(const std::string& Error, std::string& ActivityId)
{
	const size_t At = Error.find("duplicate of");
	if (At == std::string::npos)
	{
		return false;
	}
	const size_t From = Error.find_first_of("0123456789", At);
	if (From != std::string::npos)
	{
		const size_t To = Error.find_first_not_of("0123456789", From);
		ActivityId = Error.substr(From, To == std::string::npos ? To : To - From);
	}
	return true;
}

inline std::string ActivityUrl(const std::string& ActivityId)
{
	return IsId(ActivityId) ? std::string(Site) + "/activities/" + ActivityId : std::string();
}

// ---- The account and its requests ----------------------------------------------------------------

// What strava.json holds.
struct FAccount
{
	std::string ClientId, ClientSecret, AccessToken, RefreshToken;
	long long ExpiresAt = 0; // the access token's, Unix seconds; 0 unknown
};

// The tokens from a token or refresh reply. False (the account unchanged) if it has none.
inline bool ReadTokens(const std::string& Json, FAccount& Account)
{
	std::map<std::string, std::string> F = JsonFields(Json);
	if (F["access_token"].empty())
	{
		return false;
	}
	Account.AccessToken = F["access_token"];
	// Strava may rotate the refresh token, and the old one stops working at once.
	if (!F["refresh_token"].empty())
	{
		Account.RefreshToken = F["refresh_token"];
	}
	Account.ExpiresAt = std::atoll(F["expires_at"].c_str());
	return true;
}

inline bool NeedsRefresh(const FAccount& A, long long Now)
{
	return ChooseAuth(A.AccessToken, A.ClientId, A.ClientSecret, A.RefreshToken) == EAuth::Refresh &&
	       (A.AccessToken.empty() || A.ExpiresAt - Now < 300);
}

struct FRequest
{
	std::string Verb, Url, ContentType, Authorization, Body;
	double Delay = 0.0; // seconds to wait before sending
};

struct FResponse
{
	int Status = 0; // 0: nothing came back
	std::string Body;
};

inline FRequest FormPost(const std::string& Url, const std::string& Form)
{
	return {"POST", Url, "application/x-www-form-urlencoded", "", Form};
}

// Takes this app's access away, on Disconnect.
inline FRequest RevokeRequest(const std::string& Base, const FAccount& A)
{
	const bool bRefresh = !A.RefreshToken.empty();
	FRequest R = FormPost(Base + "/oauth/revoke", "token=" + UrlEncode(bRefresh ? A.RefreshToken : A.AccessToken) +
	                                                  "&token_type_hint=" + (bRefresh ? "refresh_token" : "access_token"));
	R.Authorization = "Basic " + Base64(A.ClientId + ":" + A.ClientSecret);
	return R;
}

// ---- One ride's upload ---------------------------------------------------------------------------

enum class EResult
{
	Uploaded,   // on Strava
	Duplicate,  // it already was
	Processing, // Strava has it but hasn't finished: ask again with UploadId
	Failed,
};

struct FOutcome
{
	EResult Result = EResult::Failed;
	std::string Message, ActivityId, UploadId;
};

// Refreshes the token if it has run out, posts the .fit, then polls until Strava has made the
// activity or refused it. Send Start()'s request, then give each reply to Next() until it returns
// false; Outcome() then says how it went.
class FUpload
{
public:
	double PollSeconds = 2.0; // Strava asks for a second or more
	int MaxPolls = 30;

	// ResumeId: an upload Strava already has, to ask after instead of posting the file again.
	FUpload(std::string InBase, FAccount InAccount, std::string InRoute, std::string InFitName,
	        std::vector<uint8_t> InFit, std::string ResumeId = "")
	    : Base(std::move(InBase)), Account(std::move(InAccount)), Route(std::move(InRoute)),
	      FitName(std::move(InFitName)), Fit(std::move(InFit)), UploadId(IsId(ResumeId) ? ResumeId : "")
	{
	}

	const FAccount& Tokens() const { return Account; }
	const FOutcome& Outcome() const { return Out; }
	// True once after each refresh: save Tokens() then.
	bool TakeNewTokens() { return std::exchange(bNewTokens, false); }

	FRequest Start(long long Now) { return NeedsRefresh(Account, Now) ? Refresh() : Work(0.0); }

	bool Next(const FResponse& Reply, long long Now, FRequest& Request)
	{
		if (Step == EStep::Refresh)
		{
			if (Reply.Status == 200 && ReadTokens(Reply.Body, Account))
			{
				bNewTokens = true;
			}
			// A refresh that fails can still use an access token that hasn't run out.
			else if (Account.AccessToken.empty() || (Account.ExpiresAt > 0 && Account.ExpiresAt <= Now))
			{
				return Fail(Reply.Status == 400 || Reply.Status == 401
				                ? "Strava no longer accepts this connection. Connect again in Settings."
				                : "Couldn't reach Strava to sign in. Try again later.");
			}
			Request = Work(0.0);
			return true;
		}
		if (Reply.Status == 401)
		{
			if (!bRefreshed && !Account.RefreshToken.empty() && !Account.ClientSecret.empty())
			{
				Request = Refresh();
				return true;
			}
			return Fail("Strava refused the connection. Connect again in Settings.");
		}
		return Step == EStep::Post ? Posted(Reply, Request) : Polled(Reply, Request);
	}

private:
	enum class EStep
	{
		Refresh,
		Post,
		Poll,
	};

	FRequest Refresh()
	{
		Step = EStep::Refresh;
		bRefreshed = true;
		return FormPost(Base + "/oauth/token", RefreshForm(Account.ClientId, Account.ClientSecret, Account.RefreshToken));
	}

	FRequest Work(double Delay)
	{
		const std::string Auth = "Bearer " + Account.AccessToken;
		if (!UploadId.empty())
		{
			Step = EStep::Poll;
			return {"GET", Base + "/api/v3/uploads/" + UploadId, "", Auth, "", Delay};
		}
		Step = EStep::Post;
		const std::vector<uint8_t> Body = UploadBody(Route, FitName, Fit);
		return {"POST", Base + "/api/v3/uploads", std::string("multipart/form-data; boundary=") + Boundary, Auth,
		        std::string(Body.begin(), Body.end()), Delay};
	}

	bool Done(EResult Result, const std::string& Message, const std::string& ActivityId = "")
	{
		Out = {Result, Message, ActivityId, Result == EResult::Processing ? UploadId : ""};
		return false;
	}
	bool Fail(const std::string& Message) { return Done(EResult::Failed, Message); }

	// The reply's activity or refusal; false if it has neither yet.
	bool Settled(std::map<std::string, std::string>& F)
	{
		const std::string Error = F["error"];
		if (!Error.empty())
		{
			std::string Id;
			if (IsDuplicate(Error, Id))
			{
				Done(EResult::Duplicate, "Already on Strava.", Id);
			}
			else
			{
				Fail("Strava: " + PlainText(Error));
			}
			return true;
		}
		if (IsId(F["activity_id"]))
		{
			Done(EResult::Uploaded, "Uploaded to Strava.", F["activity_id"]);
			return true;
		}
		if (F["status"].find("deleted") != std::string::npos)
		{
			Fail("Strava says the activity was deleted.");
			return true;
		}
		return false;
	}

	bool Posted(const FResponse& Reply, FRequest& Request)
	{
		if (Reply.Status == 0)
		{
			return Fail("No connection to Strava.");
		}
		std::map<std::string, std::string> F = JsonFields(Reply.Body);
		if (Settled(F))
		{
			return false;
		}
		if (Reply.Status == 429)
		{
			return Fail("Strava's request limit is reached. Try again in 15 minutes.");
		}
		const std::string Id = !F["id_str"].empty() ? F["id_str"] : F["id"];
		if (Reply.Status < 200 || Reply.Status >= 300 || !IsId(Id))
		{
			return Fail("Strava error HTTP " + std::to_string(Reply.Status) + ".");
		}
		UploadId = Id;
		Request = Work(PollSeconds);
		return true;
	}

	bool Polled(const FResponse& Reply, FRequest& Request)
	{
		if (Reply.Status == 200)
		{
			std::map<std::string, std::string> F = JsonFields(Reply.Body);
			if (Settled(F))
			{
				return false;
			}
		}
		else if (Reply.Status >= 400 && Reply.Status < 500 && Reply.Status != 429)
		{
			return Fail("Strava error HTTP " + std::to_string(Reply.Status) + ".");
		}
		if (Reply.Status == 429 || ++Polls >= MaxPolls)
		{
			return Done(EResult::Processing, "Strava is still processing the ride. Check again shortly.");
		}
		Request = Work(PollSeconds);
		return true;
	}

	std::string Base;
	FAccount Account;
	std::string Route, FitName;
	std::vector<uint8_t> Fit;
	std::string UploadId;
	FOutcome Out;
	EStep Step = EStep::Post;
	int Polls = 0;
	bool bRefreshed = false, bNewTokens = false;
};
} // namespace Veloverse::Strava
