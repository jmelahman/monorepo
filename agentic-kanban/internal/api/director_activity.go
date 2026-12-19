package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/activity"
)

// maxActivityWait bounds one GET /api/boards/{id}/wait; clients loop for
// longer.
const maxActivityWait = 5 * time.Minute

// waitActivity long-polls for what happened on a board since the consumer's
// last wait: GET /api/boards/{id}/wait?consumer=&kinds=a,b&skip_actor=&timeout=.
// It answers with the entries, or an empty list when the timeout passes.
func (h *handlers) waitActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	consumer := q.Get("consumer")
	if consumer == "" {
		h.httpError(w, errors.New("consumer is required"), 400)
		return
	}
	timeout := maxActivityWait
	if v := q.Get("timeout"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			h.httpError(w, fmt.Errorf("timeout: %w", err), 400)
			return
		}
		timeout = min(d, maxActivityWait)
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	// ?also= adds more boards, for a director that runs several.
	boards := []int64{pathID(r)}
	for v := range strings.SplitSeq(q.Get("also"), ",") {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			h.httpError(w, fmt.Errorf("also: %w", err), 400)
			return
		}
		if !slices.Contains(boards, id) {
			boards = append(boards, id)
		}
	}
	out, undo, err := h.feed.Take(ctx, boards, consumer, activityFilter(q.Get("kinds"), q.Get("skip_actor")))
	if len(boards) == 1 {
		for i := range out {
			out[i].BoardID = 0
		}
	}
	if err != nil && r.Context().Err() != nil {
		return // the client went away
	}
	if out == nil {
		out = []activity.Entry{}
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(out); err != nil || r.Context().Err() != nil {
		undo() // not delivered: the next wait returns these again
	}
}

// listActivity returns a board's recent activity after seq ?after=.
func (h *handlers) listActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var after int64
	if v := q.Get("after"); v != "" {
		var err error
		if after, err = strconv.ParseInt(v, 10, 64); err != nil {
			h.httpError(w, fmt.Errorf("after: %w", err), 400)
			return
		}
	}
	writeJSON(w, 200, h.feed.Since(pathID(r), after, activityFilter(q.Get("kinds"), q.Get("skip_actor"))))
}

func activityFilter(kinds, skipActor string) activity.Filter {
	f := activity.Filter{SkipActor: skipActor}
	for k := range strings.SplitSeq(kinds, ",") {
		if k = strings.TrimSpace(k); k != "" {
			f.Kinds = append(f.Kinds, k)
		}
	}
	return f
}
