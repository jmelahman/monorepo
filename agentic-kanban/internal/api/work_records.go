package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/session"
)

// fileDifficultyReq sets a ticket's difficulty estimate.
type fileDifficultyReq struct {
	Difficulty string `json:"difficulty"`
	As         string `json:"as"`
}

// fileVerdictReq is the director's verdict on a ticket's work.
type fileVerdictReq struct {
	Verdict string `json:"verdict"` // approve or changes
	Reason  string `json:"reason,omitempty"`
	Text    string `json:"text,omitempty"`
}

// setFileDifficulty records a difficulty estimate:
// POST /api/boards/{id}/files/{slug}/difficulty {"difficulty": "M", "as": "director"}.
func (h *handlers) setFileDifficulty(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	req, err := decodeBody[fileDifficultyReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	h.writeFile(w, r, http.StatusOK, func(fs *board.Store) (board.Ticket, error) {
		return fs.SetDifficulty(slug, req.Difficulty, requestActor(r, req.As))
	})
}

// addFileVerdict records the director's review verdict and writes its
// "Review:" note: POST /api/boards/{id}/files/{slug}/verdict
// {"verdict": "changes", "reason": "bug", "text": "..."}.
func (h *handlers) addFileVerdict(w http.ResponseWriter, r *http.Request) {
	slug, ok := h.fileSlug(w, r)
	if !ok {
		return
	}
	// A worker mustn't sign off its own work.
	actor := strings.TrimSpace(r.Header.Get(ActorHeader))
	if r.Header.Get(SessionIDHeader) != "" || (actor != "" && actor != director.Actor) {
		h.httpError(w, errors.New("only the director or the user gives a review verdict"), http.StatusForbidden)
		return
	}
	req, err := decodeBody[fileVerdictReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	ctx := r.Context()
	tip := h.reviewTip(ctx, pathID(r), slug)
	note, v, err := directorVerdict(req, tip)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	h.writeFile(w, r, http.StatusOK, func(fs *board.Store) (board.Ticket, error) {
		t, err := fs.AddNote(slug, note)
		if err != nil {
			return t, err
		}
		if dt, err := h.findTicket(ctx, pathID(r), t.Slug); err != nil {
			log.Printf("record verdict on %s: %v", t.Slug, err)
		} else {
			h.recordVerdict(ctx, dt.ID, v)
		}
		return t, nil
	})
}

// directorVerdict checks a verdict on the branch's commit tip ("" when it has
// none) and returns its note and record. Only an approval sets the note's
// ReviewedSHA, which lets the commit land.
func directorVerdict(req fileVerdictReq, tip string) (board.Note, db.Verdict, error) {
	text, reason := strings.TrimSpace(req.Text), db.ParseVerdictReason(req.Reason)
	v := db.Verdict{Source: db.VerdictFromDirector, Commit: tip, At: time.Now()}
	note := board.Note{Author: director.Actor}
	switch strings.ToLower(strings.TrimSpace(req.Verdict)) {
	case "approve":
		if strings.TrimSpace(req.Reason) != "" {
			return note, v, errors.New("an approval takes no reason")
		}
		v.Verdict, note.ReviewedSHA, note.Text = db.VerdictApproved, tip, "Review: approved"
		if text != "" {
			note.Text += " — " + text
		}
	case "changes":
		if reason == "" {
			return note, v, fmt.Errorf("reason must be one of: %s", strings.Join(db.VerdictReasons, ", "))
		}
		if text == "" {
			return note, v, errors.New("text is required: say what needs to change")
		}
		v.Verdict, v.Reason = db.VerdictChanges, reason
		note.Text = fmt.Sprintf("%s (%s): %s", board.ChangesNeededPrefix, strings.ReplaceAll(reason, "-", " "), text)
		if tip != "" {
			note.Text += board.ReviewedSuffix(tip)
		}
	default:
		return note, v, errors.New("verdict must be approve or changes")
	}
	return note, v, nil
}

// reviewTip is the commit a director's review of the ticket covers: the tip of
// the branch that would land, or "" when there is none.
func (h *handlers) reviewTip(ctx context.Context, boardID int64, slug string) string {
	b, err := h.store.GetBoard(ctx, boardID)
	if err != nil {
		return ""
	}
	repo := session.ResolvePaths(b, nil).RepoPath
	t, _ := h.findTicket(ctx, b.ID, slug)
	branch, err := h.resolveLandBranch(ctx, b, repo, t, slug, "")
	if err != nil {
		return ""
	}
	tip, _ := git.BranchTip(repo, branch)
	return tip
}

// recordVerdict stores a verdict whose note is already written, so a failure
// here is only logged.
func (h *handlers) recordVerdict(ctx context.Context, ticketID int64, v db.Verdict) {
	if err := h.store.AddVerdict(context.WithoutCancel(ctx), ticketID, v); err != nil {
		log.Printf("record %s verdict on ticket %d: %v", v.Source, ticketID, err)
	}
}

// noEstimateWarning is what a dispatch without a difficulty estimate returns.
const noEstimateWarning = "no difficulty estimate: set one with `kanban files difficulty %s S|M|L`"

// storeEstimates stores a ticket's estimates before its worker starts, so the
// last of them stands as the forecast. It returns a warning when there is none.
func (h *handlers) storeEstimates(ctx context.Context, b *db.Board, slug string) string {
	root := filesync.Root(b)
	if root == "" {
		return ""
	}
	fs, err := board.Open(root)
	if err != nil {
		log.Printf("estimates of %s: %v", slug, err)
		return ""
	}
	t, err := fs.Get(slug)
	if err != nil {
		log.Printf("estimates of %s: %v", slug, err)
		return ""
	}
	if t.Difficulty == "" {
		return fmt.Sprintf(noEstimateWarning, slug)
	}
	if err := h.store.AddEstimates(ctx, b.ID, map[string][]db.Estimate{slug: filesync.Estimates(&t)}); err != nil {
		log.Printf("estimates of %s: %v", slug, err)
	}
	return ""
}
