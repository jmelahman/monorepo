package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
)

// requestActor is who an edit's history names: an explicit body as wins,
// else the X-Kanban-Actor header, else a worker session, else user.
func requestActor(r *http.Request, as string) string {
	if as = strings.TrimSpace(as); as != "" {
		return as
	}
	if a := strings.TrimSpace(r.Header.Get(ActorHeader)); a != "" {
		return a
	}
	if strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		return "worker"
	}
	return "user"
}

func (h *handlers) boardForSession(ctx context.Context, sess *db.Session) (*db.Board, error) {
	_, board, _, err := h.ticketBoard(ctx, sess.TicketID)
	return board, err
}

// sessionProjectRoot is the host directory the agent actually works in: the
// worktree root descended into the board's project_dir. Host-side discovery
// (tasks, plans) has to agree with the container's working directory or it
// reads the wrong tree. Falls back to the worktree root when the board can't
// be loaded, which is what every caller did before project_dir existed.
func (h *handlers) sessionProjectRoot(ctx context.Context, sess *db.Session) string {
	board, err := h.boardForSession(ctx, sess)
	if err != nil {
		return sess.WorktreePath
	}
	return session.ResolvePaths(board, sess).ProjectRoot(sess.WorktreePath)
}

// ticketBoard fetches a ticket and its parent board in one go. The returned
// status is the HTTP code callers should pass to httpError when err != nil:
// 404 if the ticket lookup failed (typically ErrNotFound), 500 otherwise.
func (h *handlers) ticketBoard(ctx context.Context, id int64) (*db.Ticket, *db.Board, int, error) {
	t, err := h.store.GetTicket(ctx, id)
	if err != nil {
		return nil, nil, 404, err
	}
	board, err := h.store.GetBoard(ctx, t.BoardID)
	if err != nil {
		return nil, nil, 500, err
	}
	return t, board, 0, nil
}

// helpers

func pathID(r *http.Request) int64 {
	v := r.PathValue("id")
	id, _ := strconv.ParseInt(v, 10, 64)
	return id
}

// decodeBody is the single funnel for JSON request bodies. Centralizing the
// size cap here keeps every handler bounded; h.httpError turns the resulting
// *http.MaxBytesError into 413.
func decodeBody[T any](r *http.Request) (T, error) {
	var v T
	if r.Body == nil {
		return v, io.EOF
	}
	r.Body = http.MaxBytesReader(nil, r.Body, maxJSONBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return v, err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return v, io.EOF
	}
	err = json.Unmarshal(body, &v)
	return v, err
}

// decodeOptionalBody decodes a body when present, treating an empty body as
// the zero value.
func decodeOptionalBody[T any](r *http.Request) (T, error) {
	v, err := decodeBody[T](r)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return v, err
}

// ActorHeader names who is making a request, such as the director, so the
// activity it causes can be told apart from the user's.
const ActorHeader = "X-Kanban-Actor"

// SessionIDHeader identifies a worker session calling back into the server
// (populated by the CLI from $KANBAN_SESSION_ID).
const SessionIDHeader = "X-Kanban-Session-ID"

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeSSEHeaders sets the standard Server-Sent Events response headers.
// Call before the first Flush on any SSE handler.
func writeSSEHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
}

// httpError writes a JSON error response and, for 5xx codes, files a kanban
// ticket via the reporter (a no-op when the reporter is disabled or nil).
// 4xx codes are user/client errors and are not reported.
//
// 502 Bad Gateway is the one 5xx we skip: it means an upstream dependency (the
// GitHub API) was unreachable — a transient outage or the operator being
// offline, not a server bug. Reporting it just spams the errors board with a
// recurring ticket every time GitHub hiccups.
func (h *handlers) httpError(w http.ResponseWriter, err error, code int) {
	// Client disconnected mid-request — nobody to respond to, and not a
	// server bug worth reporting.
	if errors.Is(err, context.Canceled) {
		return
	}
	if maxBytes, ok := errors.AsType[*http.MaxBytesError](err); ok {
		code = http.StatusRequestEntityTooLarge
		err = fmt.Errorf("request body too large (limit %d bytes)", maxBytes.Limit)
	}
	log.Printf("http %d: %v", code, err)
	writeJSON(w, code, map[string]string{"error": err.Error()})
	if code >= 500 && code != http.StatusBadGateway && h.reporter != nil {
		h.reporter.Capture(context.Background(), "http", err)
	}
}

type reportFrontendErrorReq struct {
	Message   string            `json:"message"`
	Stack     string            `json:"stack"`
	Source    string            `json:"source"`
	URL       string            `json:"url"`
	UserAgent string            `json:"user_agent"`
	Meta      map[string]string `json:"meta"`
}

// reportFrontendError accepts error reports from the React app's
// ErrorBoundary, global React Query onError, window error/unhandledrejection
// listeners, and the long-task observer. Always returns 204.
//
// Every accepted report is also logged to the server's default logger so it
// shows up in the server log (journalctl for the systemd unit) regardless of whether the errreport ticket
// reporter is enabled — that's the path operators rely on to see UI errors
// without having to ask the user to open DevTools.
func (h *handlers) reportFrontendError(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[reportFrontendErrorReq](r)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			h.httpError(w, err, http.StatusRequestEntityTooLarge)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if req.Message != "" {
		source := strings.TrimSpace(req.Source)
		if source == "" {
			source = "frontend"
		}
		logClientError(source, req)
		if h.reporter != nil {
			meta := map[string]string{
				"url":        req.URL,
				"user_agent": req.UserAgent,
			}
			for k, v := range req.Meta {
				if _, taken := meta[k]; taken {
					continue
				}
				meta[k] = v
			}
			h.reporter.Report(r.Context(), source, req.Message, req.Stack, meta)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// Caps applied before logging so a malicious or runaway client can't fill the
// container's log volume with a single multi-megabyte payload.
const (
	clientLogMessageMax = 1024
	clientLogStackMax   = 8192
	clientLogFieldMax   = 512
)

// logClientError writes a single-line summary plus the (truncated) stack to
// the default logger. Free-text fields are emitted via %q so embedded
// newlines/quotes can't break the one-line-per-event grep contract.
func logClientError(source string, req reportFrontendErrorReq) {
	msg := truncate(req.Message, clientLogMessageMax)
	url := truncate(req.URL, clientLogFieldMax)
	ua := truncate(req.UserAgent, clientLogFieldMax)
	stack := truncate(req.Stack, clientLogStackMax)
	if stack == "" {
		log.Printf("client error: source=%s url=%s ua=%q message=%q", source, url, ua, msg)
		return
	}
	log.Printf("client error: source=%s url=%s ua=%q message=%q\n%s", source, url, ua, msg, stack)
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "...[truncated]"
}

// fsCheck reports whether a host path is visible to the kanban server and, if
// so, whether it looks like a git repo. Paths outside the kanban container's
// mounts return "unknown" — they may still be valid host paths that dockerd
// can mount; we just can't see them from here.
func (h *handlers) fsCheck(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		h.httpError(w, errors.New("path required"), 400)
		return
	}
	state := "unknown"
	if info, err := os.Stat(path); err == nil {
		if info.IsDir() {
			if g, err := os.Stat(filepath.Join(path, ".git")); err == nil && (g.IsDir() || g.Mode().IsRegular()) {
				state = "git"
			} else {
				state = "not_git"
			}
		} else {
			state = "not_git"
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"state": state})
}
