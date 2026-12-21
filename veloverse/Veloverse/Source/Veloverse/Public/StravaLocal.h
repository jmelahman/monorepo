// Strava's two needs from the machine itself, engine-free so tests/strava_upload_test.cpp checks
// them: a one-shot listener on 127.0.0.1 for the approval page's redirect, and a file only the
// rider can read for the tokens. On Windows include the winsock headers' UE wrappers first.
#pragma once

#include "StravaUpload.h"

#include <atomic>
#include <chrono>
#include <cstdio>

#ifdef _WIN32
#include <winsock2.h>
#include <ws2tcpip.h>
#else
#include <arpa/inet.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <sys/select.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <unistd.h>
#endif

namespace Veloverse::Strava
{
#ifdef _WIN32
using FSocketHandle = SOCKET;
inline void CloseSocket(FSocketHandle S) { closesocket(S); }
inline bool Valid(FSocketHandle S) { return S != INVALID_SOCKET; }
inline constexpr FSocketHandle NoSocket = INVALID_SOCKET;
inline constexpr int SendFlags = 0;
#else
using FSocketHandle = int;
inline void CloseSocket(FSocketHandle S) { close(S); }
inline bool Valid(FSocketHandle S) { return S >= 0; }
inline constexpr FSocketHandle NoSocket = -1;
inline constexpr int SendFlags = MSG_NOSIGNAL;
#endif

inline bool Readable(FSocketHandle S, int Milliseconds)
{
	fd_set Set;
	FD_ZERO(&Set);
	FD_SET(S, &Set);
	timeval Wait{Milliseconds / 1000, (Milliseconds % 1000) * 1000};
	return select(static_cast<int>(S) + 1, &Set, nullptr, nullptr, &Wait) > 0;
}

// Listens on 127.0.0.1 only, at a port the system picks.
class FCallbackListener
{
public:
	FCallbackListener() = default;
	FCallbackListener(const FCallbackListener&) = delete;
	FCallbackListener& operator=(const FCallbackListener&) = delete;
	~FCallbackListener() { Close(); }

	bool Open()
	{
#ifdef _WIN32
		WSADATA Data;
		if (WSAStartup(MAKEWORD(2, 2), &Data) != 0)
		{
			return false;
		}
		bStarted = true;
#endif
		Socket = socket(AF_INET, SOCK_STREAM, 0);
		sockaddr_in Address{};
		Address.sin_family = AF_INET;
		Address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
#ifdef _WIN32
		int Length = sizeof(Address);
#else
		socklen_t Length = sizeof(Address);
#endif
		if (!Valid(Socket) || bind(Socket, reinterpret_cast<sockaddr*>(&Address), sizeof(Address)) != 0 ||
		    listen(Socket, 8) != 0 || getsockname(Socket, reinterpret_cast<sockaddr*>(&Address), &Length) != 0)
		{
			Close();
			return false;
		}
		BoundPort = ntohs(Address.sin_port);
		return true;
	}

	int Port() const { return BoundPort; }

	// Blocks until the approval page's redirect arrives with our state, the time runs out or
	// bCancel is set, then stops listening. A request with another state is turned away and the
	// wait goes on, so a stray page can't end it; if nothing better comes, that's the answer.
	FCallback Wait(const std::string& State, double Seconds, const std::atomic<bool>& bCancel)
	{
		using Clock = std::chrono::steady_clock;
		const Clock::time_point End = Clock::now() + std::chrono::milliseconds(static_cast<long long>(Seconds * 1000.0));
		FCallback Result{ECallback::TimedOut, ""};
		while (Valid(Socket) && Clock::now() < End)
		{
			if (bCancel)
			{
				Result = {ECallback::Cancelled, ""};
				break;
			}
			if (!Readable(Socket, 100))
			{
				continue;
			}
			const FSocketHandle Peer = accept(Socket, nullptr, nullptr);
			if (!Valid(Peer))
			{
				continue;
			}
			// The request line is all that's read for.
			std::string Request;
			char Buffer[1024];
			const Clock::time_point Patience = Clock::now() + std::chrono::seconds(2);
			while (Request.find("\r\n") == std::string::npos && Request.size() < 8192 && Clock::now() < Patience && !bCancel)
			{
				if (!Readable(Peer, 100))
				{
					continue;
				}
				const int Got = static_cast<int>(recv(Peer, Buffer, sizeof(Buffer), 0));
				if (Got <= 0)
				{
					break;
				}
				Request.append(Buffer, static_cast<size_t>(Got));
			}
			const FCallback Got = ParseCallback(Request.substr(0, Request.find("\r\n")), State);
			Reply(Peer, Got.Kind);
			CloseSocket(Peer);
			if (Got.Kind == ECallback::BadState)
			{
				Result = Got;
			}
			else if (Got.Kind != ECallback::Ignored)
			{
				Result = Got;
				break;
			}
		}
		Close();
		return Result;
	}

private:
	static void Reply(FSocketHandle Peer, ECallback Kind)
	{
		const char* Status = Kind == ECallback::Ignored  ? "404 Not Found"
		                     : Kind == ECallback::BadState ? "400 Bad Request"
		                                                   : "200 OK";
		const char* Say = Kind == ECallback::Code ? "Veloverse has your approval. Close this tab and go back to the game."
		                  : Kind == ECallback::Denied ? "Strava wasn't connected. Close this tab and go back to the game."
		                  : Kind == ECallback::MissingScope
		                      ? "Veloverse needs permission to upload activities. Connect again and leave that box ticked."
		                      : "Nothing here.";
		const std::string Page = std::string("<!doctype html><meta charset=utf-8><title>Veloverse</title><p>") + Say;
		const std::string Text = std::string("HTTP/1.1 ") + Status +
		                         "\r\nContent-Type: text/html; charset=utf-8\r\nCache-Control: no-store\r\n"
		                         "Connection: close\r\nContent-Length: " +
		                         std::to_string(Page.size()) + "\r\n\r\n" + Page;
		send(Peer, Text.data(), static_cast<int>(Text.size()), SendFlags);
	}

	void Close()
	{
		if (Valid(Socket))
		{
			CloseSocket(Socket);
			Socket = NoSocket;
		}
#ifdef _WIN32
		if (bStarted)
		{
			WSACleanup();
			bStarted = false;
		}
#endif
	}

	FSocketHandle Socket = NoSocket;
	int BoundPort = 0;
#ifdef _WIN32
	bool bStarted = false;
#endif
};

#ifndef _WIN32
// Writes the file so only its owner can read it, from the first byte: a new 0600 file, renamed
// over the old one. (On Windows the profile folder under %APPDATA% is already the user's own.)
inline bool WritePrivateFile(const std::string& Path, const std::string& Content)
{
	const std::string Temp = Path + ".new";
	unlink(Temp.c_str());
	const int File = open(Temp.c_str(), O_WRONLY | O_CREAT | O_EXCL, S_IRUSR | S_IWUSR);
	if (File < 0)
	{
		return false;
	}
	bool bOk = fchmod(File, S_IRUSR | S_IWUSR) == 0;
	for (size_t At = 0; bOk && At < Content.size();)
	{
		const ssize_t Wrote = write(File, Content.data() + At, Content.size() - At);
		bOk = Wrote > 0;
		At += bOk ? static_cast<size_t>(Wrote) : 0;
	}
	bOk = close(File) == 0 && bOk;
	bOk = bOk && std::rename(Temp.c_str(), Path.c_str()) == 0;
	if (!bOk)
	{
		unlink(Temp.c_str());
	}
	return bOk;
}
#endif
} // namespace Veloverse::Strava
