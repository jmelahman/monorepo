// Checks WorkshopRules.h without the engine or Steam SDK.
#include "WorkshopRules.h"

#include <cstdio>
#include <cstdlib>
#include <string>

namespace Rules = Veloverse::WorkshopRules;

static int Failures = 0;

static void Check(bool Ok, const char* What)
{
	if (!Ok)
	{
		std::fprintf(stderr, "FAIL: %s\n", What);
		++Failures;
	}
}

int main()
{
	// Item ID parsing: strict non-zero ASCII uint64.
	std::uint64_t Id = 0;
	Check(Rules::ParseItemId("1", Id) && Id == 1, "parse id 1");
	Check(Rules::ParseItemId("3456789012", Id) && Id == 3456789012ull, "parse 10-digit id");
	Check(Rules::ParseItemId("18446744073709551615", Id) && Id == UINT64_MAX, "parse uint64 max");
	Check(!Rules::ParseItemId("", Id), "reject empty id");
	Check(!Rules::ParseItemId("0", Id), "reject zero id");
	Check(!Rules::ParseItemId(" 123", Id), "reject leading space");
	Check(!Rules::ParseItemId("123 ", Id), "reject trailing space");
	Check(!Rules::ParseItemId("-1", Id), "reject negative");
	Check(!Rules::ParseItemId("+1", Id), "reject plus sign");
	Check(!Rules::ParseItemId("12ab", Id), "reject alpha");
	Check(!Rules::ParseItemId("18446744073709551616", Id), "reject uint64 overflow");
	Check(!Rules::ParseItemId("999999999999999999999", Id), "reject too long");

	// URLs.
	Check(Rules::ItemUrl(1234567890ull) == "https://steamcommunity.com/sharedfiles/filedetails/?id=1234567890",
	      "item url format");
	Check(Rules::BrowseUrl(5971810u) == "https://steamcommunity.com/app/5971810/workshop/", "browse url format");

	// Item state filtering & download decisions.
	Check(Rules::ShouldListItem(Rules::ItemStateSubscribed | Rules::ItemStateInstalled), "list installed subscribed");
	Check(!Rules::ShouldListItem(Rules::ItemStateInstalled), "hide installed but unsubscribed item");
	Check(!Rules::ShouldListItem(Rules::ItemStateSubscribed | Rules::ItemStateInstalled, true),
	      "hide item unsubscribed this session");
	Check(!Rules::ShouldListItem(Rules::ItemStateSubscribed), "skip not-yet-installed item");
	Check(!Rules::ShouldListItem(Rules::ItemStateSubscribed | Rules::ItemStateInstalled | Rules::ItemStateDisabledLocally),
	      "skip disabled-locally item");

	Check(Rules::NeedsDownload(Rules::ItemStateSubscribed), "needs download when not installed");
	Check(Rules::NeedsDownload(Rules::ItemStateSubscribed | Rules::ItemStateInstalled | Rules::ItemStateNeedsUpdate),
	      "needs download when update available");
	Check(!Rules::NeedsDownload(Rules::ItemStateSubscribed | Rules::ItemStateInstalled), "no download when up to date");
	Check(!Rules::NeedsDownload(Rules::ItemStateSubscribed | Rules::ItemStateDownloading), "skip active download");
	Check(!Rules::NeedsDownload(Rules::ItemStateSubscribed | Rules::ItemStateDownloadPending),
	      "skip pending download");
	Check(!Rules::NeedsDownload(Rules::ItemStateSubscribed | Rules::ItemStateDisabledLocally),
	      "skip download when disabled locally");
	Check(!Rules::NeedsDownload(Rules::ItemStateNeedsUpdate), "skip download when not subscribed");
	Check(!Rules::NeedsDownload(Rules::ItemStateSubscribed, true), "skip download when unsubscribed this session");

	// Unsubscribe state transitions: stale state stays hidden, re-subscribe and failed remove recover.
	{
		Rules::EUnsubscribeState St = Rules::EUnsubscribeState::Pending;
		const bool bClearedStale = Rules::ShouldClearUnsubscribed(St, false, false, true);
		Check(!bClearedStale && St == Rules::EUnsubscribeState::Pending, "remove then stale subscribed stays pending");
		Check(!Rules::ShouldListItem(Rules::ItemStateSubscribed | Rules::ItemStateInstalled, !bClearedStale),
		      "remove then stale state stays hidden");
		Check(!Rules::NeedsDownload(Rules::ItemStateSubscribed, !bClearedStale),
		      "remove then stale state does not download");

		const bool bClearedGone = Rules::ShouldClearUnsubscribed(St, false, false, false);
		Check(!bClearedGone && St == Rules::EUnsubscribeState::ConfirmedGone,
		      "seeing unsubscribed moves to ConfirmedGone");
		Check(!Rules::ShouldListItem(Rules::ItemStateInstalled, !bClearedGone),
		      "confirmed gone remains hidden while unsubscribed");

		const bool bClearedResub = Rules::ShouldClearUnsubscribed(St, false, false, true);
		Check(bClearedResub, "re-subscribe after confirmed gone clears hidden state");
		Check(Rules::ShouldListItem(Rules::ItemStateSubscribed | Rules::ItemStateInstalled, !bClearedResub),
		      "re-subscribed item is listed again");
		Check(Rules::NeedsDownload(Rules::ItemStateSubscribed, !bClearedResub),
		      "re-subscribed item downloads again");
	}
	{
		Rules::EUnsubscribeState St = Rules::EUnsubscribeState::Pending;
		const bool bClearedExplicit = Rules::ShouldClearUnsubscribed(St, false, true, true);
		Check(bClearedExplicit, "explicit re-subscribe event clears Pending immediately");
		Check(Rules::ShouldListItem(Rules::ItemStateSubscribed | Rules::ItemStateInstalled, !bClearedExplicit),
		      "explicitly re-subscribed item is listed");
		Check(Rules::NeedsDownload(Rules::ItemStateSubscribed, !bClearedExplicit),
		      "explicitly re-subscribed item downloads");
	}
	{
		Rules::EUnsubscribeState St = Rules::EUnsubscribeState::Pending;
		const bool bClearedFail = Rules::ShouldClearUnsubscribed(St, true, false, true);
		Check(bClearedFail, "failed unsubscribe clears hidden state");
		Check(Rules::ShouldListItem(Rules::ItemStateSubscribed | Rules::ItemStateInstalled, !bClearedFail),
		      "failed remove is listed again");
	}
	{
		Rules::EUnsubscribeState St = Rules::EUnsubscribeState::ConfirmedGone;
		Check(Rules::ShouldClearUnsubscribed(St, true, false, false),
		      "failed unsubscribe clears ConfirmedGone too");
	}

	// Deleted-item clearing & persisting item id.
	Check(Rules::IsDeletedItemError(9), "FileNotFound is deleted item error");
	Check(Rules::IsDeletedItemError(86), "ItemDeleted is deleted item error");
	Check(!Rules::IsDeletedItemError(16), "Timeout is not deleted item error");
	Check(Rules::ShouldClearItemId(true, 9), "clear id on update FileNotFound");
	Check(Rules::ShouldClearItemId(true, 86), "clear id on update ItemDeleted");
	Check(!Rules::ShouldClearItemId(false, 9), "do not clear id on non-update FileNotFound");
	Check(!Rules::ShouldClearItemId(true, 16), "do not clear id on update Timeout");
	Check(std::string(Rules::DeletedItemMessage) ==
	          "This route was deleted from the Workshop. Share it again to make a new one.",
	      "deleted item message text");

	Check(Rules::ShouldPersistItemId(false, "12345"), "persist numeric id when not cleared");
	Check(Rules::ShouldPersistItemId(false, "1"), "persist stand-in id when not cleared");
	Check(!Rules::ShouldPersistItemId(false, ""), "do not persist empty id");
	Check(!Rules::ShouldPersistItemId(true, "12345"), "do not persist id when clearing");

	Check(Rules::ShouldOpenItemPage(true, false, false), "open page on ok when not riding");
	Check(Rules::ShouldOpenItemPage(false, true, false), "open page on legal agreement when not riding");
	Check(!Rules::ShouldOpenItemPage(true, false, true), "never open page over ride on ok");
	Check(!Rules::ShouldOpenItemPage(false, true, true), "never open page over ride on legal agreement");
	Check(!Rules::ShouldOpenItemPage(false, false, false), "do not open page on plain failure");

	// Route key matching for surviving reload/map switch.
	const Rules::FRouteKey A{"harbour_isle", "My Loop", {"QUAY", "J606_N"}, true};
	const Rules::FRouteKey B{"HARBOUR_ISLE", "My Loop", {"QUAY", "J606_N"}, true};
	const Rules::FRouteKey DiffTitle{"harbour_isle", "Other", {"QUAY", "J606_N"}, true};
	const Rules::FRouteKey DiffLoop{"harbour_isle", "My Loop", {"QUAY", "J606_N"}, false};
	const Rules::FRouteKey DiffStops{"harbour_isle", "My Loop", {"QUAY", "GW_N_FORK"}, true};
	const Rules::FRouteKey DiffMap{"vael", "My Loop", {"QUAY", "J606_N"}, true};
	Check(Rules::MatchesRouteKey(A, B), "route key ignores map id case");
	Check(!Rules::MatchesRouteKey(A, DiffTitle), "route key checks title");
	Check(!Rules::MatchesRouteKey(A, DiffLoop), "route key checks loop");
	Check(!Rules::MatchesRouteKey(A, DiffStops), "route key checks stops");
	Check(!Rules::MatchesRouteKey(A, DiffMap), "route key checks map");

	// Plain error messages.
	Check(std::string(Rules::PlainSteamError(1)).empty(), "EResultOK has empty error");
	Check(std::string(Rules::PlainSteamError(21)) == Rules::StartFromSteamMessage,
	      "not logged on uses start-from-steam copy");
	Check(!std::string(Rules::PlainSteamError(3)).empty(), "no connection message");
	Check(!std::string(Rules::PlainSteamError(15)).empty(), "access denied message");
	Check(!std::string(Rules::PlainSteamError(16)).empty(), "timeout message");
	Check(!std::string(Rules::PlainSteamError(84)).empty(), "rate limit message");
	Check(!std::string(Rules::PlainSteamError(999)).empty(), "unknown code fallback message");

	if (Failures > 0)
	{
		std::fprintf(stderr, "%d check(s) failed\n", Failures);
		return 1;
	}
	std::printf("workshop_rules_test: ok\n");
	return 0;
}
