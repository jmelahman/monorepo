// The engine-free half of the Strava upload (FRideRecorder::UploadToStrava): which way to
// authorise, the token refresh's form and the upload's multipart body. No Unreal types, so
// tests/strava_upload_test.cpp checks it with the system compiler.
#pragma once

#include <cstdint>
#include <string>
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

// The multipart/form-data body for https://www.strava.com/api/v3/uploads: a trainer ride as .fit.
inline std::vector<uint8_t> UploadBody(const std::string& RideName, const std::string& FitName,
                                       const std::vector<uint8_t>& Fit)
{
	std::string Head;
	auto Field = [&Head](const std::string& Name, const std::string& Value)
	{
		Head += std::string("--") + Boundary + "\r\nContent-Disposition: form-data; name=\"" + Name + "\"\r\n\r\n" +
		        OneLine(Value) + "\r\n";
	};
	Field("data_type", "fit");
	Field("name", RideName.empty() ? "Veloverse Ride" : RideName);
	Field("trainer", "1");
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
} // namespace Veloverse::Strava
