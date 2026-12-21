package api

import (
	"net/http"
	"strconv"
)

// APIVersion is the version of the HTTP API this server speaks. Bump it
// whenever an endpoint a client depends on is added, or its request or
// response shape changes, and bump the matching constants the clients were
// built for in the same commit:
//
//   - web/src/api/apiVersion.ts (WEB_API_VERSION)
//   - native/linux/src/api/version.rs (API_VERSION)
//
// TestAPIVersion_ClientsMatch fails until they agree. A server too old to
// send the version counts as 0, so clients built for 1 or later notice it.
// See docs/guide/api-versions.md.
const APIVersion = 10

// APIVersionHeader carries APIVersion on every response.
const APIVersionHeader = "X-Kanban-Api-Version"

// apiVersionString is APIVersion as the header sends it.
var apiVersionString = strconv.Itoa(APIVersion)

// withAPIVersion stamps APIVersionHeader on every response, so a client can
// check the server's version off any call it already makes.
func withAPIVersion(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(APIVersionHeader, apiVersionString)
		next.ServeHTTP(w, r)
	})
}

// versionResp is GET /api/version: the build plus the API version.
type versionResp struct {
	BuildInfo
	APIVersion int `json:"api_version"`
}

func (h *handlers) version(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, versionResp{BuildInfo: h.build, APIVersion: APIVersion})
}
