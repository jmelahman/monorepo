# Sharing routes on Steam Workshop: plan

26 December. Step 1 is built (`SharedRoute.h`, `tests/shared_route_test.cpp`); nothing in the game calls it yet.

**Custom routes can make 19 January, but it is tight. Player-made maps come after.** A custom route is only a list of up to 12 road junctions, so a shared one is a tiny data file that is safe to load. It depends on the v1.1 upload, the map picker landing, and Steamworks settings only the account holder can change. If the private test (step 5) isn't passing by **8 January**, release without it and add it in an update.

## What a rider sees

- **Share:** Routes > My routes > pick a route > **Share**. A page shows the name, a map picture drawn by the game, and "By submitting this item, you agree to the workshop terms of service" with a link. After upload, the route's Steam page opens. Sharing again after an edit updates the same item.
- **Browse:** **Find routes** opens the game's Workshop page in Steam, where riders search, vote, report and subscribe.
- **Ride:** subscribed routes appear in a new **Shared** tab once Steam has downloaded them, with distance and climb worked out by our game. **Edit copy** makes the rider's own version.
- **Remove:** **Remove** unsubscribes and hides the route at once; Steam deletes the file after the game closes [1]. Authors delete their own item on its Steam page. Riders who already have a copy may keep it [2].

## Treating a shared file as untrusted

The item holds one file, `route.json`: format version, map id, road-network version, loop yes/no, and the stops. It holds no name, distance, path or script. Today's `CustomRoutes.json` loader has none of these checks, so shared files get their own reader and are never written into that file. The rules follow Valve's advice for data-only items [7].

| Risk | Rule |
| --- | --- |
| Hidden content | Read only `route.json`, as a regular file inside the folder Steam gives us. Any extra file, link or unknown field rejects the item. Never load Unreal content from it. |
| Huge files or lists | Check size before reading: 16 KB at most. 2 to 12 stops, 64 characters each, shallow nesting only. Load at most 200 shared routes. |
| Bad numbers | The two versions must be whole numbers in a small range. Anything else rejects the file. |
| Unknown junctions | Every stop must exist on our road network and the route must connect. Otherwise it is listed as "no longer fits this map". |
| Names on screen | Use the item's Steam title, so what Valve moderates is what we show. Remove control and text-direction characters, cut to 48, draw as plain text. Without a title, name it after its first and last stops. |
| Map not installed | Greyed out: "Needs a map you don't have". Never fall back to Harbor Isle. |

One bad file never affects the others. The two unnamed forks are `URB_W_FORK` and `GW_N_FORK` (once `URB_W_6` and `GW_N_23`, which the game still reads); a world built before the rename keeps the old ids until its next rebuild. Raise `SharedRoute::RoadsVersion` when roads or junctions change.

## Linking the game to Steam

- Unreal's Steam plugin has no Workshop support. We need a small wrapper of our own around Valve's Workshop calls, using Unreal's `SteamShared` plugin to start Steam.
- **Linux:** the installed Unreal 5.8 already includes Steamworks SDK 1.64. A packaged game then needs `libsteam_api.so` to start at all, even without Steam, so the depot check must require it.
- **Windows:** needs `steam_api64.dll`, loaded only when used. Not checked: whether the Windows machine's Unreal has it.
- **Without Steam** (`play.sh`, developer builds, Steam closed): the game starts and riding and own routes work. Share and Find routes say "Start the game from Steam to share routes", and the Shared tab is empty. We must not turn on the setting that relaunches the game through Steam.
- **Steam in offline mode:** downloaded routes should still load, but Valve's pages don't say so. Unconfirmed; test it.
- Developer runs need a `steam_appid.txt` file, which must never ship [3].

## Steamworks settings (account holder only)

1. Set a Steam Cloud quota (it stores preview pictures) and tick **Enable ISteamUGC for file transfer** [1].
2. Set Workshop visibility to **Developers & Testers**, with a private Steam group for testers [4].
3. Upload the test build to a password-protected beta branch.
4. Before opening to everyone: header image, title, description and at least one public route [1].
5. Tick Steam Workshop on the store page only when it works in the build. Reviewers check it and ask how user content is moderated [5].

## Valve's rules

- **Legal agreement:** an item stays hidden until its author accepts the Workshop Legal Agreement. Valve asks for the notice and page-opening described under Share [1]. Its page now points to the Steam Subscriber Agreement [2].
- **Rights:** authors confirm the work is their own and let Valve and other subscribers use it [2].
- **Conduct:** no illegal, sexual, abusive, infringing or advertising content [6].
- **Moderation:** Valve's staff handle reports and can pass items to us. We can hide or ban items and block authors [8]. An optional queue holds each new or changed item until we approve it [7].
- **Uploading:** not possible from a Family Sharing or free-weekend copy [4].
- **Unconfirmed:** whether adding Workshop to a live game triggers a new review, and how long it takes. Valve suggests submitting store pages 7 business days early [5], which gives the 8 January date.

## Testing before release

1. Without Steam: the file reader against good, broken and hostile samples, and the menus with a stand-in for Steam.
2. With Steam: the beta branch and hidden Workshop. One account shares, a second subscribes, rides, updates and removes. The second account needs its own copy of the game.
3. On Linux and Windows: Steam closed, Steam offline, and Steam's overlay over the game (unconfirmed with our Linux build).

## Steps

| | Step | Size | Unreal? |
| --- | --- | --- | --- |
| 1 | Shared file format, reader, hostile samples; fixed names for the two forks | M | Fork names only |
| 2 | Steam wrapper, stand-in for tests, packaging and depot check | M | Yes |
| 3 | Share page, map picture, Shared tab, Remove | M | Yes |
| 4 | Steamworks settings 1 to 3 | S | No, account holder |
| 5 | Private test on Linux and Windows, then fixes | M | Yes |
| 6 | Header image, starter routes, store page, open to everyone | S | No, account holder |

Step 1 can start now. Step 3 needs the map picker (`the-game-can-load-more-than-one-map`, part 2), which adds the map id to saved routes. Steps 2 and 4 wait for the v1.1 upload.

## Player-made maps, later

Finished Unreal content can carry game logic and is tied to one engine version, so we should not accept it from strangers. A map would instead be data: a height grid, roads, and placements chosen from our own scenery, which the game builds itself. That needs a published format, much larger limits, a way to build land and roads while the game runs, and an editing tool. It is L or bigger and needs its own plan. OpenStreetMap data must be credited.

## Questions for you

1. **Is 8 January the right cut-off?** Recommend yes: a late Workshop is better than a rushed release.
2. **Approve every route first, or publish at once?** Recommend publishing at once. Files are data only, so the risk is rude names, and Valve handles reports. The queue can be turned on if needed.
3. **Who watches reports?** Recommend you, weekly, since it needs your Steamworks account.
4. **Is Steam's own page enough for browsing at first?** Recommend yes.
5. **Can you provide a second Steam account with a key, and a Windows PC with Steam?** Recommend arranging both now; step 5 needs them.
6. **Will you publish 3 to 5 starter routes under your account?** Recommend yes. Valve requires at least one.

## Sources (read 26 Dec)

[1] [Implementation](https://partner.steamgames.com/doc/features/workshop/implementation) ·
[2] [Subscriber Agreement, section 6](https://store.steampowered.com/subscriber_agreement/), linked from the [Legal Agreement](https://steamcommunity.com/sharedfiles/workshoplegalagreement) ·
[3] [Steamworks API](https://partner.steamgames.com/doc/sdk/api) ·
[4] [Workshop](https://partner.steamgames.com/doc/features/workshop) ·
[5] [Review process](https://partner.steamgames.com/doc/store/review_process) ·
[6] [Online conduct](https://store.steampowered.com/online_conduct/) ·
[7] [Ready-to-use items](https://partner.steamgames.com/doc/features/workshop/readytouse) ·
[8] [Community moderation](https://partner.steamgames.com/doc/marketing/community_moderation)
