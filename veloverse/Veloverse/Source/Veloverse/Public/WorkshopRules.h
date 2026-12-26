// Engine-free helpers for Steam Workshop route sharing (step 2 of .ai/steam-workshop.md).
// No Unreal or Steam SDK headers so tests/run.sh compiles and checks these directly.
#pragma once

#include <cctype>
#include <cstdint>
#include <limits>
#include <string>
#include <string_view>
#include <vector>

namespace Veloverse::WorkshopRules
{
inline constexpr const char* TermsUrl = "https://steamcommunity.com/sharedfiles/workshoplegalagreement";
inline constexpr const char* StartFromSteamMessage = "Start the game from Steam to share routes";
inline constexpr const char* LegalAgreementMessage =
    "Accept Steam's Workshop Legal Agreement to make this route visible.";
inline constexpr const char* SharedAfterRideMessage = "Shared to the Workshop. View it from Routes after your ride.";
inline constexpr const char* UpdatedAfterRideMessage = "Updated. View it from Routes after your ride.";
inline constexpr const char* LegalAfterRideMessage =
    "Accept Steam's Workshop Legal Agreement from Routes after your ride.";
inline constexpr const char* DeletedItemMessage =
    "This route was deleted from the Workshop. Share it again to make a new one.";

// Bit values matching Valve's EItemState in isteamugc.h.
inline constexpr std::uint32_t ItemStateSubscribed = 1u;
inline constexpr std::uint32_t ItemStateLegacyItem = 2u;
inline constexpr std::uint32_t ItemStateInstalled = 4u;
inline constexpr std::uint32_t ItemStateNeedsUpdate = 8u;
inline constexpr std::uint32_t ItemStateDownloading = 16u;
inline constexpr std::uint32_t ItemStateDownloadPending = 32u;
inline constexpr std::uint32_t ItemStateDisabledLocally = 64u;

inline constexpr std::size_t MaxListedItems = 200;
inline constexpr std::size_t MaxPreviewBytes = 1024 * 1024; // Steam SetItemPreview limit (1 MB)

struct FRouteKey
{
	std::string MapId;
	std::string Title;
	std::vector<std::string> Stops;
	bool bLoop = true;
};

inline bool EqualsIgnoreCaseAscii(std::string_view A, std::string_view B)
{
	if (A.size() != B.size())
	{
		return false;
	}
	for (std::size_t I = 0; I < A.size(); ++I)
	{
		const unsigned char CA = static_cast<unsigned char>(A[I]);
		const unsigned char CB = static_cast<unsigned char>(B[I]);
		if (std::tolower(CA) != std::tolower(CB))
		{
			return false;
		}
	}
	return true;
}

inline bool MatchesRouteKey(const FRouteKey& A, const FRouteKey& B)
{
	return EqualsIgnoreCaseAscii(A.MapId, B.MapId) && A.Title == B.Title && A.bLoop == B.bLoop && A.Stops == B.Stops;
}

// Strict ASCII decimal parser for Steam PublishedFileId_t (non-zero uint64, no whitespace or sign).
inline bool ParseItemId(std::string_view Text, std::uint64_t& OutId)
{
	if (Text.empty() || Text.size() > 20)
	{
		return false;
	}
	std::uint64_t Value = 0;
	const std::uint64_t MaxValue = std::numeric_limits<std::uint64_t>::max();
	for (const char Ch : Text)
	{
		if (Ch < '0' || Ch > '9')
		{
			return false;
		}
		const std::uint64_t Digit = static_cast<std::uint64_t>(Ch - '0');
		if (Value > (MaxValue - Digit) / 10)
		{
			return false;
		}
		Value = Value * 10 + Digit;
	}
	if (Value == 0)
	{
		return false;
	}
	OutId = Value;
	return true;
}

inline std::string ItemUrl(std::uint64_t ItemId)
{
	return "https://steamcommunity.com/sharedfiles/filedetails/?id=" + std::to_string(ItemId);
}

inline std::string BrowseUrl(std::uint32_t AppId)
{
	return "https://steamcommunity.com/app/" + std::to_string(AppId) + "/workshop/";
}

inline bool ShouldListItem(std::uint32_t ItemState, bool bUnsubscribedThisSession = false)
{
	return !bUnsubscribedThisSession && (ItemState & ItemStateSubscribed) != 0 &&
	       (ItemState & ItemStateInstalled) != 0 && (ItemState & ItemStateDisabledLocally) == 0;
}

inline bool NeedsDownload(std::uint32_t ItemState, bool bUnsubscribedThisSession = false)
{
	if (bUnsubscribedThisSession || (ItemState & ItemStateDisabledLocally) != 0 ||
	    (ItemState & ItemStateSubscribed) == 0)
	{
		return false;
	}
	if ((ItemState & (ItemStateDownloading | ItemStateDownloadPending)) != 0)
	{
		return false;
	}
	return (ItemState & ItemStateInstalled) == 0 || (ItemState & ItemStateNeedsUpdate) != 0;
}

enum class EUnsubscribeState : std::uint8_t
{
	Pending,       // UnsubscribeItem sent; stale ItemStateSubscribed must still be hidden
	ConfirmedGone, // Steam confirmed item is unsubscribed; stays hidden until re-subscribed
};

// Pure state transition for a hidden unsubscribed item. Returns true if the id should be removed
// from the hidden map so it can be listed and downloaded again.
// Only transition Pending -> ConfirmedGone once Steam reports !Subscribed (or fires
// RemoteStoragePublishedFileUnsubscribed_t), so stale GetItemState right after UnsubscribeItem
// never looks like a re-subscribe.
inline bool ShouldClearUnsubscribed(EUnsubscribeState& InOutState, bool bUnsubscribeCallFailed,
                                    bool bExplicitResubscribeEvent, bool bSteamReportsSubscribed)
{
	if (bUnsubscribeCallFailed || bExplicitResubscribeEvent)
	{
		return true;
	}
	if (!bSteamReportsSubscribed)
	{
		InOutState = EUnsubscribeState::ConfirmedGone;
		return false;
	}
	return InOutState == EUnsubscribeState::ConfirmedGone;
}

inline bool IsDeletedItemError(int EResultCode)
{
	return EResultCode == 9 /* k_EResultFileNotFound */ || EResultCode == 86 /* k_EResultItemDeleted */;
}

inline bool ShouldClearItemId(bool bWasUpdate, int EResultCode)
{
	return bWasUpdate && IsDeletedItemError(EResultCode);
}

// Persist the Workshop item id even on a partial failure (e.g. CreateItem succeeded before
// SubmitItemUpdate failed or needed legal-agreement acceptance) so retrying updates instead of
// creating a duplicate item, unless the update failed because the item was deleted on Steam.
inline bool ShouldPersistItemId(bool bClearItemId, std::string_view ItemId)
{
	return !bClearItemId && !ItemId.empty();
}

inline bool ShouldOpenItemPage(bool bOk, bool bNeedsLegalAgreement, bool bRiding)
{
	return !bRiding && (bOk || bNeedsLegalAgreement);
}

// Plain-language error message for Valve EResult codes (no Steam header required).
inline const char* PlainSteamError(int EResultCode)
{
	switch (EResultCode)
	{
	case 1: // k_EResultOK
		return "";
	case 3: // k_EResultNoConnection
		return "Couldn't reach Steam. Check your connection and try again.";
	case 8: // k_EResultInvalidParam
		return "Steam rejected this route's details. Check the name and try again.";
	case 9: // k_EResultFileNotFound
		return "Steam couldn't find this route on the Workshop.";
	case 12: // k_EResultInvalidName
		return "That route name isn't allowed on Steam. Choose a different name.";
	case 14: // k_EResultDuplicateName
		return "A route with that name already exists on the Workshop.";
	case 15: // k_EResultAccessDenied
		return "You don't have permission to share or update this route on Steam.";
	case 16: // k_EResultTimeout
		return "Steam took too long to respond. Try again.";
	case 17: // k_EResultBanned
		return "Your Steam account can't share routes right now.";
	case 20: // k_EResultServiceUnavailable
		return "Steam Workshop is unavailable right now. Try again shortly.";
	case 21: // k_EResultNotLoggedOn
		return StartFromSteamMessage;
	case 24: // k_EResultInsufficientPrivilege
		return "Your Steam account isn't allowed to share routes right now.";
	case 25: // k_EResultLimitExceeded
		return "You've reached Steam's limit for shared routes or file size.";
	case 29: // k_EResultDuplicateRequest
		return "That change was already sent to Steam.";
	case 35: // k_EResultConnectFailed
		return "Couldn't connect to Steam. Check your connection and try again.";
	case 37: // k_EResultIOFailure
		return "Steam couldn't read or write the route file. Try again.";
	case 40: // k_EResultBlocked
		return "This action was blocked by Steam.";
	case 43: // k_EResultAccountDisabled
		return "Your Steam account can't share routes right now.";
	case 44: // k_EResultServiceReadOnly
		return "Steam Workshop is read-only right now. Try again later.";
	case 54: // k_EResultDiskFull
		return "Not enough disk space to finish this on Steam.";
	case 55: // k_EResultRemoteCallFailed
		return "Couldn't reach Steam. Try again.";
	case 69: // k_EResultParentalControlRestricted
		return "Steam parental controls prevent sharing routes.";
	case 80: // k_EResultDisabled
		return "Steam Workshop is currently disabled.";
	case 84: // k_EResultRateLimitExceeded
		return "Too many sharing requests in a row. Wait a moment and try again.";
	case 86: // k_EResultItemDeleted
		return "This route was deleted from the Workshop.";
	default:
		return "Steam couldn't finish sharing this route. Try again.";
	}
}
} // namespace Veloverse::WorkshopRules
