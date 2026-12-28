package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/systemone"
)

const (
	maxDecisionExpectedBytes = 256
	maxDecisionNoteBytes     = 2048
)

// DecisionCallView is the HTTP representation of a recorded decision-model
// call, with decoded answers (including full probabilities) and reviews.
type DecisionCallView struct {
	ID         int64                               `json:"id"`
	CallSite   string                              `json:"call_site"`
	BoardID    int64                               `json:"board_id,omitempty"`
	Subject    string                              `json:"subject,omitempty"`
	Backend    string                              `json:"backend"`
	Model      string                              `json:"model,omitempty"`
	Status     string                              `json:"status"`
	LatencyMS  int64                               `json:"latency_ms"`
	State      string                              `json:"state,omitempty"`
	Answer     map[string]systemone.RecordedAnswer `json:"answer,omitempty"`
	Applied    bool                                `json:"applied"`
	Outcome    string                              `json:"outcome,omitempty"`
	Error      string                              `json:"error,omitempty"`
	QueueDepth *int                                `json:"queue_depth,omitempty"`
	CreatedAt  time.Time                           `json:"created_at"`
	Reviews    []db.DecisionReview                 `json:"reviews"`
}

func makeDecisionCallView(c db.DecisionCall, reviews []db.DecisionReview, includeState bool) DecisionCallView {
	if reviews == nil {
		reviews = []db.DecisionReview{}
	}
	v := DecisionCallView{
		ID:         c.ID,
		CallSite:   c.CallSite,
		BoardID:    c.BoardID,
		Subject:    c.Subject,
		Backend:    c.Backend,
		Model:      c.Model,
		Status:     c.EffectiveStatus(),
		LatencyMS:  c.LatencyMS,
		Answer:     systemone.ParseAnswer(c.Answer),
		Applied:    c.Applied,
		Outcome:    c.Outcome,
		Error:      c.Error,
		QueueDepth: c.QueueDepth,
		CreatedAt:  c.At,
		Reviews:    reviews,
	}
	if includeState {
		v.State = c.State
	}
	return v
}

// authorizeDecisionReview restricts decision call inspection and review to
// the director and the user. Worker sessions and other actors are refused so
// workers cannot inspect other sessions' state prompts or alter accuracy.
func authorizeDecisionReview(r *http.Request) (string, error) {
	if strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		return "", errors.New("worker sessions may not access decision reviews; only the director or user may")
	}
	actor := strings.TrimSpace(r.Header.Get(ActorHeader))
	switch actor {
	case "", "user":
		return "user", nil
	case director.Actor:
		return director.Actor, nil
	default:
		return "", fmt.Errorf("actor %q may not access decision reviews; only the director or user may", actor)
	}
}

func (h *handlers) listDecisionCalls(w http.ResponseWriter, r *http.Request) {
	if _, err := authorizeDecisionReview(r); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	q := r.URL.Query()
	filter := db.DecisionCallFilter{
		CallSite: strings.TrimSpace(q.Get("site")),
		Model:    strings.TrimSpace(q.Get("model")),
	}
	if u := strings.ToLower(strings.TrimSpace(q.Get("unreviewed"))); u != "" {
		switch u {
		case "1", "true", "yes":
			filter.Unreviewed = true
		case "0", "false", "no":
			filter.Unreviewed = false
		default:
			h.httpError(w, fmt.Errorf("invalid unreviewed flag %q", u), http.StatusBadRequest)
			return
		}
	}
	if s := strings.TrimSpace(q.Get("since")); s != "" {
		since, err := parseDecisionSince(s, time.Now().UTC())
		if err != nil {
			h.httpError(w, err, http.StatusBadRequest)
			return
		}
		filter.Since = since
	}
	if l := strings.TrimSpace(q.Get("limit")); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n <= 0 || n > 500 {
			h.httpError(w, errors.New("limit must be an integer between 1 and 500"), http.StatusBadRequest)
			return
		}
		filter.Limit = n
	}
	rows, err := h.store.ListDecisionCallsFiltered(r.Context(), filter)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	calls := make([]DecisionCallView, 0, len(rows))
	for _, row := range rows {
		calls = append(calls, makeDecisionCallView(row.Call, row.Reviews, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"calls": calls})
}

func (h *handlers) getDecisionCall(w http.ResponseWriter, r *http.Request) {
	if _, err := authorizeDecisionReview(r); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		h.httpError(w, errors.New("decision call id must be a positive integer"), http.StatusBadRequest)
		return
	}
	call, reviews, err := h.store.GetDecisionCall(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			h.httpError(w, fmt.Errorf("decision call %d not found", id), http.StatusNotFound)
			return
		}
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, makeDecisionCallView(*call, reviews, true))
}

type reviewDecisionRequest struct {
	Question string `json:"question"`
	Verdict  string `json:"verdict"`
	Expected string `json:"expected"`
	Note     string `json:"note"`
}

func (h *handlers) reviewDecisionCall(w http.ResponseWriter, r *http.Request) {
	reviewer, err := authorizeDecisionReview(r)
	if err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		h.httpError(w, errors.New("decision call id must be a positive integer"), http.StatusBadRequest)
		return
	}
	var req reviewDecisionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.httpError(w, fmt.Errorf("invalid json: %w", err), http.StatusBadRequest)
		return
	}
	verdict := strings.ToLower(strings.TrimSpace(req.Verdict))
	if !db.ValidDecisionVerdict(verdict) {
		h.httpError(w, fmt.Errorf("verdict must be correct, wrong, or unsure, got %q", req.Verdict), http.StatusBadRequest)
		return
	}
	expected := strings.TrimSpace(req.Expected)
	if len(expected) > maxDecisionExpectedBytes {
		h.httpError(w, fmt.Errorf("expected exceeds %d bytes", maxDecisionExpectedBytes), http.StatusBadRequest)
		return
	}
	note := strings.TrimSpace(req.Note)
	if len(note) > maxDecisionNoteBytes {
		h.httpError(w, fmt.Errorf("note exceeds %d bytes", maxDecisionNoteBytes), http.StatusBadRequest)
		return
	}

	call, _, err := h.store.GetDecisionCall(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			h.httpError(w, fmt.Errorf("decision call %d not found", id), http.StatusNotFound)
			return
		}
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	if call.Error != "" || call.EffectiveStatus() != systemone.StatusOK {
		h.httpError(w, fmt.Errorf("cannot review call #%d (%s): timeouts and errors are tracked separately and do not count as wrong answers", id, call.EffectiveStatus()), http.StatusBadRequest)
		return
	}
	answers := systemone.ParseAnswer(call.Answer)
	if len(answers) == 0 {
		h.httpError(w, fmt.Errorf("cannot review call #%d: call has no recorded answer", id), http.StatusBadRequest)
		return
	}
	qids := slices.Sorted(maps.Keys(answers))
	question := strings.TrimSpace(req.Question)
	if question == "" {
		if len(qids) == 1 {
			question = qids[0]
		} else {
			h.httpError(w, fmt.Errorf("call #%d has multiple questions (%s); specify question", id, strings.Join(qids, ", ")), http.StatusBadRequest)
			return
		}
	} else if _, ok := answers[question]; !ok {
		h.httpError(w, fmt.Errorf("call #%d has no question %q (available: %s)", id, question, strings.Join(qids, ", ")), http.StatusBadRequest)
		return
	}

	review, err := h.store.UpsertDecisionReview(r.Context(), db.DecisionReview{
		CallID:     id,
		QuestionID: question,
		Verdict:    verdict,
		Expected:   expected,
		Note:       note,
		Reviewer:   reviewer,
		ReviewedAt: time.Now().UTC(),
	})
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	h.invalidateInsights()
	writeJSON(w, http.StatusOK, review)
}

func parseDecisionSince(s string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	if len(s) >= 2 && s[len(s)-1] == 'd' {
		if days, err := strconv.Atoi(s[:len(s)-1]); err == nil && days > 0 {
			return now.Add(-time.Duration(days) * 24 * time.Hour), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("invalid since %q: want a positive duration (e.g. 24h, 7d) or RFC3339 timestamp", s)
}
