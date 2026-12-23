# API versions

The server, the web UI and the native Linux client each carry an API version: a single integer for the HTTP API. When a client talks to a server that speaks another version, it shows a banner instead of failing in ways that look like random bugs. That happens when the running server lags `master`, or when a page was loaded before the server was updated.

## What you see

| Client | Server is older | Server is newer |
| ------ | --------------- | --------------- |
| Web UI and desktop app | "The server is older than this page … deploy master." | "The server was updated … Reload to get the matching page", with a **Reload** button. |
| Native Linux client | "Server is older than this app … deploy master." | "Server is newer than this app … rebuild the app." |

The web UI is built into the server, so the two normally match. You see the banner when a tab is still open from before a deploy, or when [`kanban web`](/reference/cli) serves a newer page against an older server. Dismissing it hides it until the next mismatch.

A server from before API versions existed reports none. Clients count that as version 0, so it shows as older.

## How a client finds the version

- Every response from the server carries an `X-Kanban-Api-Version` header. The web UI reads it from each successful API call.
- [`GET /api/version`](/reference/api#server) and `GET /api/server/version` return it as `api_version`, next to the build's `version` and `commit`. The native client asks for it each time it connects or refreshes.

## When to bump it

Bump the version when you add an endpoint that a client calls, or change the request or response shape of one. Additions that clients don't depend on don't need a bump.

Change all three constants in the same commit:

- `APIVersion` in `internal/api/apiversion.go`
- `WEB_API_VERSION` in `web/src/api/apiVersion.ts`
- `API_VERSION` in `native/linux/src/api/version.rs`

`TestAPIVersion_ClientsMatch` in `go test ./internal/api` fails until the three agree.

Version 16 adds `kpis` to `GET /api/insights`, and `/api/insights/targets`. Version 12 replaces `quality_loop`, `harness_quality`, `version_control` and `model_efficiency` in `GET /api/insights` with `quality`, and drops the review counts from `efficiency` and `trends`. Older clients show those figures as empty. Version 8 adds `GET /api/director/resumed`. Version 7 adds `GET /api/sessions/{id}/worker-models`. It also includes the Progress screenshot deletion API from version 6.
