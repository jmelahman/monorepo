package api

import (
	"fmt"
	"mime"
	"net/http"
	"strings"

	"github.com/jmelahman/kanban/internal/attachstore"
	"github.com/jmelahman/kanban/internal/session"
)

// maxJSONBodyBytes caps every JSON request body. Tickets, config edits and
// error reports are all well under this; the bound keeps an unauthenticated
// client from growing server memory without limit.
const maxJSONBodyBytes = 1 << 20

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPatch, http.MethodPut, http.MethodDelete:
		return true
	}
	return false
}

// withSecurity is the HTTP boundary for the unauthenticated API. It:
//   - rejects /api and /ws requests whose Host isn't loopback or configured
//     (DNS rebinding);
//   - rejects mutating /api requests with a mismatched Origin;
//   - requires mutating /api bodies to be application/json (so a browser
//     can't send a CORS-simple text/plain POST);
//   - refuses oversized declared bodies early (413; decodeBody enforces the
//     same cap while reading chunked or unread bodies).
func withSecurity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ws/") {
			if !session.AllowedHost(r.Host) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "Host is not allowed"})
				return
			}
			if strings.HasPrefix(r.URL.Path, "/api/") && isMutatingMethod(r.Method) {
				if r.Header.Get("Origin") != "" && !session.CheckSameOrigin(r) {
					writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-origin request rejected"})
					return
				}
				if isAttachUploadRoute(r.Method, r.URL.Path) {
					if r.ContentLength > attachstore.MaxBytes {
						writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{
							"error": fmt.Sprintf("request body too large (limit %d bytes / %d MiB)", attachstore.MaxBytes, attachstore.MaxBytes>>20),
						})
						return
					}
					if !validUploadContentType(r) {
						writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "Content-Type must be an image or video type, or application/octet-stream"})
						return
					}
				} else {
					if r.ContentLength > maxJSONBodyBytes {
						writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{
							"error": fmt.Sprintf("request body too large (limit %d bytes)", maxJSONBodyBytes),
						})
						return
					}
					if !validRequestContentType(r) {
						writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "Content-Type must be application/json"})
						return
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// validRequestContentType enforces application/json for mutating requests that
// carry a body. Bodyless mutations (POST /api/sessions/{id}/stop, DELETE
// /api/tickets/{id}) are allowed without a Content-Type, matching the CLI,
// hooks and native clients; a set Content-Type must still be JSON.
func validRequestContentType(r *http.Request) bool {
	hasBody := r.ContentLength != 0 || len(r.TransferEncoding) > 0
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		return !hasBody
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	return mediaType == "application/json"
}

// isAttachUploadRoute reports whether method and path match
// POST /api/boards/{id}/files/{slug}/attach/upload, which accepts raw media
// bytes up to attachstore.MaxBytes instead of a 1 MiB JSON body.
func isAttachUploadRoute(method, path string) bool {
	if method != http.MethodPost {
		return false
	}
	rest, ok := strings.CutPrefix(path, "/api/boards/")
	if !ok {
		return false
	}
	rest, ok = strings.CutSuffix(rest, "/attach/upload")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	return len(parts) == 3 && parts[0] != "" && parts[1] == "files" && parts[2] != ""
}

// validUploadContentType allows only non-CORS-simple binary/image/video types
// on the media upload route so browsers cannot send cross-origin simple POSTs.
func validUploadContentType(r *http.Request) bool {
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	switch mediaType {
	case "application/octet-stream", "image/png", "image/jpeg", "image/webp", "image/gif", "video/mp4", "video/webm":
		return true
	default:
		return false
	}
}
