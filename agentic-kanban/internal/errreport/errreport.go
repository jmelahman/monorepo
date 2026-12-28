// Package errreport routes captured backend panics, HTTP 5xx errors, and
// frontend exceptions into kanban tickets on a dedicated "Errors" board.
//
// It is opt-in: the reporter no-ops unless Config.Enabled is true (set via
// `[errors] enabled = true` in .kanban.toml). A nil receiver is also a valid
// no-op so call sites can wire the reporter unconditionally without nil
// checks.
//
// Dedup: a sha256 fingerprint over (source, title, top stack frames) is
// stored on each ticket. Subsequent captures with the same fingerprint update
// the existing open ticket (appending a "Seen again at <time>" line, bumping
// the occurrence count in the title, and moving it back to the "New" column
// so the recurrence is visible) instead of creating a new one. Only archived
// tickets free the fingerprint — non-archived "Resolved" tickets still match,
// since unresolving a still-recurring error would be misleading.
package errreport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/slug"
	"github.com/jmelahman/kanban/internal/systemone"
)

// Config controls reporter behavior. Enabled gates all ticket creation;
// BoardName is the display name of the dedicated errors board (defaults to
// "Errors"). Resolve from .kanban.toml via ResolveConfig.
type Config struct {
	Enabled   bool
	BoardName string
	// NotifyStaff names a staff agent (configured via board.json's
	// director.staff) to alert when a new error ticket is filed or when a
	// recurring ticket's batched repeats are flushed. Empty disables alerts.
	NotifyStaff string
	// NotifyBoard names the board that runs NotifyStaff, by id, slug or
	// name. Empty targets the errors board itself.
	NotifyBoard string
	// NotifyBatch is the minimum interval between repeat alerts for one
	// error ticket. Zero uses DefaultNotifyBatch (5m).
	NotifyBatch time.Duration
	// DecisionBackend optionally pre-triages new error alerts through an
	// external decision model: "kev" or "clef". Empty keeps alerts immediate.
	DecisionBackend   string
	DecisionEndpoint  string
	DecisionAccountID string
	DecisionModel     string
	DecisionThreshold float64
	// DecisionThresholdSet distinguishes an explicit 0 from an unset field.
	// ResolveConfig sets it when [decision].sre_threshold is present.
	DecisionThresholdSet bool
	// DecisionTimeout bounds one pre-triage call. Zero uses
	// systemone.DefaultTimeout (30s).
	DecisionTimeout time.Duration
}

// StaffSender delivers one line of text to a named staff agent on a board.
// The director package's SendStaff method implements it.
type StaffSender interface {
	SendStaff(ctx context.Context, boardID int64, name, text string) error
}

// Reporter funnels captured errors into the errors board. Safe for
// concurrent use; a single instance lives for the process lifetime.
type Reporter struct {
	store *db.Store
	cfg   Config
	// symbols rewrites browser stacks using the built frontend's source maps.
	// Nil when no frontend is embedded.
	symbols *symbolicator

	mu        sync.Mutex
	boardID   int64 // 0 until ensureBoard succeeds; cached afterwards
	newColID  int64 // first column ("New") on the errors board
	investCol int64 // "Investigating" column on the errors board, 0 if absent
	reporting bool  // re-entrancy guard: blocks recursion if Report's own writes log errors

	sender StaffSender
	// decision pre-triages new alerts; nil keeps the current immediate path.
	decision systemone.Asker
	// notifyMu guards the pending alert batch, worker state, sender and decision.
	notifyMu    sync.Mutex
	pending     map[int64]*pendingAlert
	order       []int64
	overflow    int
	sending     bool
	timer       *time.Timer
	lastAttempt time.Time
}

// reportResult is what one intake call produced for the asynchronous alert
// pipeline; delivery happens after the reporting guard is released.
type reportResult struct {
	boardID int64
	created *db.Ticket
	source  string
	repeat  *repeatAlert
}

// New constructs a Reporter. cfg.BoardName falls back to "Errors" when empty.
func New(store *db.Store, cfg Config) *Reporter {
	if cfg.BoardName == "" {
		cfg.BoardName = "Errors"
	}
	if cfg.DecisionBackend == "clef" && cfg.DecisionModel == "" {
		cfg.DecisionModel = "clef"
	}
	cfg.DecisionThreshold = effectiveDecisionThreshold(cfg.DecisionThreshold, cfg.DecisionThresholdSet)
	r := &Reporter{store: store, cfg: cfg}
	if cfg.DecisionBackend != "" {
		decision, err := systemone.FromConfig(cfg.DecisionBackend, cfg.DecisionEndpoint, cfg.DecisionAccountID, cfg.DecisionModel)
		if err != nil {
			log.Printf("errreport: decision pre-triage disabled: %v", err)
		} else {
			r.decision = systemone.Record(decision, systemone.SiteErrorPreTriage, store)
		}
	}
	return r
}

// SetSourceMaps points the reporter at the built frontend so minified browser
// stack frames are rewritten to original source locations before a ticket is
// filed. Call once at startup, before the reporter is in use; nil disables it.
func (r *Reporter) SetSourceMaps(fsys fs.FS) {
	if r == nil {
		return
	}
	r.symbols = newSymbolicator(fsys)
}

// SetStaffSender wires the delivery edge for SRE staff alerts. A nil sender
// disables delivery; the reporter keeps filing tickets either way.
func (r *Reporter) SetStaffSender(s StaffSender) {
	if r == nil {
		return
	}
	r.notifyMu.Lock()
	r.sender = s
	r.notifyMu.Unlock()
}

// SetDecisionModel wires the optional pre-triage decision model. A nil model
// disables pre-triage and restores immediate alerting.
func (r *Reporter) SetDecisionModel(m systemone.Asker) {
	if r == nil {
		return
	}
	m = systemone.Record(m, systemone.SiteErrorPreTriage, r.store)
	r.notifyMu.Lock()
	r.decision = m
	r.notifyMu.Unlock()
}

// Report files (or updates) a ticket for the given error.
//
// source identifies the capture site ("panic", "http", "boundary",
// "react-query", "frontend"); title is a one-line summary used as the ticket
// title; stack is a multi-line stack trace (may be empty); meta is an
// optional bag of context (request path, URL, user agent, …) rendered into
// the ticket body.
//
// Never propagates errors and never panics: a nil receiver, a disabled
// reporter, a re-entrant call, or a downstream DB failure all return
// silently after best-effort logging.
func (r *Reporter) Report(ctx context.Context, source, title, stack string, meta map[string]string) {
	if r == nil || !r.cfg.Enabled {
		return
	}
	// Symbolicate before fingerprinting: raw frames carry the bundle's content
	// hash, so the same bug would otherwise get a new ticket on every build.
	// Done ahead of the re-entrancy guard because decoding a map is slow and
	// reports arriving while the guard is held are dropped.
	stack = r.symbols.symbolicate(stack)
	r.mu.Lock()
	if r.reporting {
		r.mu.Unlock()
		return
	}
	r.reporting = true
	r.mu.Unlock()

	var res reportResult
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("errreport: panic during Report: %v", rec)
			}
		}()
		res = r.record(ctx, source, title, stack, meta)
	}()

	// Release the re-entrancy guard before enqueueing alerts; enqueueing
	// never blocks on a staff agent's terminal anyway, but this keeps error
	// intake free of any delivery path.
	r.mu.Lock()
	r.reporting = false
	r.mu.Unlock()

	switch {
	case res.created != nil:
		r.enqueueNew(res.boardID, res.created, res.source)
	case res.repeat != nil:
		r.enqueueRepeat(res.boardID, *res.repeat)
	}
}

// record files or updates the ticket and returns what alert to enqueue. It
// runs inside Report's panic guard.
func (r *Reporter) record(ctx context.Context, source, title, stack string, meta map[string]string) reportResult {
	boardID, newColID, investColID, err := r.ensureBoard(ctx)
	if err != nil {
		log.Printf("errreport: ensure errors board: %v", err)
		return reportResult{}
	}

	fp := computeFingerprint(source, title, stack)
	if existing, err := r.store.FindOpenTicketByFingerprint(ctx, boardID, fp); err == nil && existing != nil {
		investigating := investColID != 0 && existing.ColumnID == investColID
		occurrences := strings.Count(existing.Body, "Seen again at") + 2
		baseTitle := stripOccurrenceCount(existing.Title)
		existing.Title = titleWithCount(baseTitle, occurrences)
		existing.Body = appendOccurrence(existing.Body, time.Now().UTC())
		if err := r.store.UpdateTicket(ctx, existing); err != nil {
			log.Printf("errreport: update existing ticket %d: %v", existing.ID, err)
		}
		// Bump the ticket back to the top of "New" so a recurrence is visible
		// in the UI, except while it is Investigating: triaged tickets stay
		// put (and keep their mute) across restarts. A no-op when already at
		// (newCol, 0).
		if !investigating {
			if err := r.store.MoveTicket(ctx, existing.ID, newColID, 0); err != nil {
				log.Printf("errreport: bump existing ticket %d: %v", existing.ID, err)
			}
		}
		return reportResult{
			boardID: boardID,
			repeat: &repeatAlert{
				ticketID:      existing.ID,
				slug:          existing.Slug,
				title:         baseTitle,
				occurrences:   occurrences,
				investigating: investigating,
			},
		}
	}

	t := &db.Ticket{
		BoardID:     boardID,
		ColumnID:    newColID,
		Title:       truncateTitle(title),
		Slug:        fingerprintSlug(fp),
		Body:        formatBody(source, stack, meta),
		Fingerprint: fp,
	}
	if err := r.store.CreateTicket(ctx, t); err != nil {
		log.Printf("errreport: create ticket: %v", err)
		return reportResult{boardID: boardID}
	}
	return reportResult{boardID: boardID, created: t, source: source}
}

// AddNote appends note to an existing open error ticket matching the same
// fingerprint Report would use for source/title/stack. It never creates a
// ticket or changes the occurrence count, and is a no-op when no matching
// open ticket exists. Used for recovery markers on long-window monitors.
func (r *Reporter) AddNote(ctx context.Context, source, title, stack, note string) {
	if r == nil || !r.cfg.Enabled || strings.TrimSpace(note) == "" {
		return
	}
	stack = r.symbols.symbolicate(stack)
	r.mu.Lock()
	if r.reporting {
		r.mu.Unlock()
		return
	}
	r.reporting = true
	r.mu.Unlock()

	func() {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("errreport: panic during AddNote: %v", rec)
			}
		}()
		boardID, _, _, err := r.ensureBoard(ctx)
		if err != nil {
			log.Printf("errreport: ensure errors board: %v", err)
			return
		}
		fp := computeFingerprint(source, title, stack)
		existing, err := r.store.FindOpenTicketByFingerprint(ctx, boardID, fp)
		if err != nil || existing == nil {
			return
		}
		existing.Body = appendNote(existing.Body, note)
		if err := r.store.UpdateTicket(ctx, existing); err != nil {
			log.Printf("errreport: add note to ticket %d: %v", existing.ID, err)
		}
	}()

	r.mu.Lock()
	r.reporting = false
	r.mu.Unlock()
}

func appendNote(body, note string) string {
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if body != "" {
		body += "\n---\n"
	}
	body += strings.TrimSpace(note) + "\n"
	return body
}

// Capture grabs the current goroutine's stack and reports err. Convenience
// wrapper for instrumented call sites (handlers.reportError, …).
func (r *Reporter) Capture(ctx context.Context, source string, err error) {
	if r == nil || !r.cfg.Enabled || err == nil {
		return
	}
	r.Report(ctx, source, err.Error(), captureStack(2), nil)
}

// ensureBoard returns the cached errors-board id and "New" column id,
// creating both lazily on first call. Holds r.mu so concurrent first calls
// don't race to create duplicate boards.
func (r *Reporter) ensureBoard(ctx context.Context) (int64, int64, int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.boardID != 0 && r.newColID != 0 {
		return r.boardID, r.newColID, r.investCol, nil
	}

	boardSlug := slug.Make(r.cfg.BoardName, "errors")
	board, err := r.store.GetBoardBySlug(ctx, boardSlug)
	if errors.Is(err, db.ErrNotFound) {
		board = &db.Board{
			Name:       r.cfg.BoardName,
			Slug:       boardSlug,
			Kind:       db.BoardKindErrors,
			BaseBranch: "main",
		}
		if err := r.store.CreateBoardRaw(ctx, board); err != nil {
			return 0, 0, 0, fmt.Errorf("create board: %w", err)
		}
		columns := []db.Column{
			{BoardID: board.ID, Name: "New", Position: 0},
			{BoardID: board.ID, Name: "Investigating", Position: 1},
			{BoardID: board.ID, Name: "Resolved", Position: 2},
		}
		for i := range columns {
			if err := r.store.CreateColumn(ctx, &columns[i]); err != nil {
				return 0, 0, 0, fmt.Errorf("create column %s: %w", columns[i].Name, err)
			}
		}
		r.boardID = board.ID
		r.newColID = columns[0].ID
		r.investCol = columns[1].ID
		return r.boardID, r.newColID, r.investCol, nil
	}
	if err != nil {
		return 0, 0, 0, fmt.Errorf("lookup board: %w", err)
	}
	// The kind only steers board inference; failing to stamp it must not
	// cost the report.
	if err := r.stampKind(ctx, board); err != nil {
		log.Printf("errreport: %v", err)
	}

	cols, err := r.store.ListColumns(ctx, board.ID)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("list columns: %w", err)
	}
	if len(cols) == 0 {
		return 0, 0, 0, fmt.Errorf("errors board %q has no columns", r.cfg.BoardName)
	}
	r.boardID = board.ID
	r.newColID = cols[0].ID
	for _, c := range cols {
		if c.Name == "Investigating" {
			r.investCol = c.ID
			break
		}
	}
	return r.boardID, r.newColID, r.investCol, nil
}

// AdoptBoard stamps the errors kind on an existing errors board that predates
// the kind column, so it stops competing with the project's own board in
// directory-based board inference before the first error is ever reported.
// Call once at startup. A no-op when disabled or when the board doesn't
// exist yet — it never creates one.
func (r *Reporter) AdoptBoard(ctx context.Context) error {
	if r == nil || !r.cfg.Enabled {
		return nil
	}
	board, err := r.store.GetBoardBySlug(ctx, slug.Make(r.cfg.BoardName, "errors"))
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lookup board: %w", err)
	}
	return r.stampKind(ctx, board)
}

func (r *Reporter) stampKind(ctx context.Context, board *db.Board) error {
	if board.Kind == db.BoardKindErrors {
		return nil
	}
	if err := r.store.SetBoardKind(ctx, board.ID, db.BoardKindErrors); err != nil {
		return fmt.Errorf("mark errors board: %w", err)
	}
	board.Kind = db.BoardKindErrors
	return nil
}

// computeFingerprint hashes source + title + the first 3 non-runtime stack
// frames into a hex-encoded sha256 prefix. Stable across processes, so a
// recurring error always maps to the same fingerprint regardless of restarts.
func computeFingerprint(source, title, stack string) string {
	h := sha256.New()
	h.Write([]byte(source))
	h.Write([]byte{':'})
	h.Write([]byte(title))
	h.Write([]byte{':'})
	for _, f := range topStackFrames(stack, 3) {
		h.Write([]byte(f))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// browserFrameRE captures the location of a browser stack frame, in either
// the V8 form ("at fn (loc:1:2)", "at loc:1:2") or the SpiderMonkey /
// JavaScriptCore form ("fn@loc:1:2"). Go frames carry no column and don't match.
var browserFrameRE = regexp.MustCompile(`^(?:.*@|at (?:.* \()?)(\S+:\d+:\d+)\)?$`)

// topStackFrames extracts up to n source-location lines from a debug.Stack()
// or runtime.CallersFrames-rendered trace, skipping goroutine headers and
// runtime/* frames so the fingerprint stays stable when wrappers change.
func topStackFrames(stack string, n int) []string {
	if stack == "" {
		return nil
	}
	out := make([]string, 0, n)
	lines := strings.SplitSeq(stack, "\n")
	for ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "goroutine ") {
			continue
		}
		// Function-name lines from debug.Stack() don't start with whitespace
		// in our trimmed form; the file:line lines do. We only care about
		// file:line lines (more stable than function names which include
		// closure suffixes).
		if !strings.Contains(ln, ":") {
			continue
		}
		// Skip runtime frames so a panic's reflect/runtime epilogue doesn't
		// drown out the user code at the top.
		if strings.Contains(ln, "/runtime/") || strings.HasPrefix(ln, "runtime.") {
			continue
		}
		// A browser frame's function name is whatever the minifier picked
		// for this build; only its location identifies the frame.
		if m := browserFrameRE.FindStringSubmatch(ln); m != nil {
			ln = m[1]
		}
		out = append(out, ln)
		if len(out) >= n {
			break
		}
	}
	return out
}

// captureStack returns the current goroutine's call stack as a multi-line
// "func\n\tfile:line" string, skipping the requested number of frames plus
// captureStack itself. Mirrors runtime/debug's format closely enough for
// fingerprinting and ticket-body display.
func captureStack(skip int) string {
	pcs := make([]uintptr, 32)
	n := runtime.Callers(skip+1, pcs)
	if n == 0 {
		return ""
	}
	frames := runtime.CallersFrames(pcs[:n])
	var b strings.Builder
	for {
		f, more := frames.Next()
		fmt.Fprintf(&b, "%s\n\t%s:%d\n", f.Function, f.File, f.Line)
		if !more {
			break
		}
	}
	return b.String()
}

func truncateTitle(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 128 {
		return s[:125] + "..."
	}
	if s == "" {
		return "(unknown error)"
	}
	return s
}

// occurrenceSuffixRE matches a trailing " (×N)" recurrence counter so dedup
// can rewrite it on each new occurrence without the count compounding.
var occurrenceSuffixRE = regexp.MustCompile(` \(×\d+\)$`)

func stripOccurrenceCount(title string) string {
	return occurrenceSuffixRE.ReplaceAllString(title, "")
}

func titleWithCount(baseTitle string, count int) string {
	if count <= 1 {
		return baseTitle
	}
	return fmt.Sprintf("%s (×%d)", baseTitle, count)
}

func formatBody(source, stack string, meta map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**source:** `%s`\n", source)
	fmt.Fprintf(&b, "**first seen:** %s\n", time.Now().UTC().Format(time.RFC3339))
	if len(meta) > 0 {
		b.WriteString("\n")
		for k, v := range meta {
			if v == "" {
				continue
			}
			fmt.Fprintf(&b, "- **%s:** %s\n", k, v)
		}
	}
	if stack != "" {
		b.WriteString("\n```\n")
		b.WriteString(strings.TrimRight(stack, "\n"))
		b.WriteString("\n```\n")
	}
	return b.String()
}

func appendOccurrence(body string, t time.Time) string {
	suffix := "\n\n---\nSeen again at " + t.Format(time.RFC3339)
	return body + suffix
}

func fingerprintSlug(fp string) string {
	if len(fp) > 8 {
		fp = fp[:8]
	}
	return "err-" + fp
}
