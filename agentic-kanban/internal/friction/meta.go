package friction

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/modeltext"
)

//go:embed meta_rubric.md
var metaRubric string

// MetaRubric returns the fixed rubric prompt checked in with the binary.
func MetaRubric() string { return metaRubric }

// Meta-review causes.
const (
	CauseAgent       = "agent"
	CauseEnvironment = "environment"
	CauseSpec        = "spec"
)

// Errors returned when a meta-review cannot run.
var (
	ErrMetaReviewDisabled   = errors.New("meta-review is disabled for this board")
	ErrMetaReviewNotFlagged = errors.New("session is not flagged")
	ErrMetaReviewDailyCap   = errors.New("meta-review daily cap reached")
)

// ModelRequest is one headless model invocation for a meta-review.
type ModelRequest struct {
	BoardID   int64
	SessionID int64
	Harness   string
	Model     string
	WorkDir   string
	Prompt    string
}

// Runner runs the configured harness headlessly with the prompt on stdin and
// returns its output. Tests supply a stub; production uses the harness CLI.
type Runner func(ctx context.Context, req ModelRequest) (string, error)

// MetaReviewer turns flagged session traces into stored structured verdicts.
type MetaReviewer struct {
	Store    *db.Store
	Analyzer *Analyzer
	Runner   Runner
	Now      func() time.Time
}

// MetaVerdict is the parsed, validated JSON answer from the model.
type MetaVerdict struct {
	Category     string   `json:"category"`
	RootCause    string   `json:"root_cause"`
	Evidence     []string `json:"evidence"`
	Cause        string   `json:"cause"`
	SuggestedFix string   `json:"suggested_fix"`
	Confidence   float64  `json:"confidence"`
}

// MetaReviewOutcome is what one review or dry-run produced.
type MetaReviewOutcome struct {
	SessionID int64           `json:"session_id"`
	DryRun    bool            `json:"dry_run,omitempty"`
	Condensed *CondensedTrace `json:"condensed_trace,omitempty"`
	Verdict   *db.MetaReview  `json:"verdict,omitempty"`
}

func (m *MetaReviewer) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *MetaReviewer) analyzer() *Analyzer {
	if m.Analyzer != nil {
		return m.Analyzer
	}
	return &Analyzer{Store: m.Store}
}

func metaReviewSettings(b *db.Board) board.MetaReview {
	root := filesync.Root(b)
	if root == "" {
		return board.MetaReview{}
	}
	fs, err := board.Open(root)
	if err != nil {
		return board.MetaReview{}
	}
	bb, err := fs.Board()
	if err != nil {
		return board.MetaReview{}
	}
	return bb.Limits().MetaReviewSettings()
}

// ReviewSession builds a session's condensed trace. With dryRun it stops
// there, without reading board enablement or calling a model. Otherwise it
// runs the configured harness headlessly, validates the verdict, dedupes it
// against open friction tickets, reports and earlier verdicts, and stores it.
func (m *MetaReviewer) ReviewSession(ctx context.Context, sessionID int64, dryRun bool) (MetaReviewOutcome, error) {
	var settings board.MetaReview
	if !dryRun {
		// Gate opt-out boards (the default) before load reads logs or Analyze
		// scans the trace: only the cheap session/ticket/board rows are read.
		sess, err := m.Store.GetSession(ctx, sessionID)
		if err != nil {
			return MetaReviewOutcome{}, err
		}
		tk, err := m.Store.GetTicket(ctx, sess.TicketID)
		if err != nil {
			return MetaReviewOutcome{}, err
		}
		b, err := m.Store.GetBoard(ctx, tk.BoardID)
		if err != nil {
			return MetaReviewOutcome{}, err
		}
		settings = metaReviewSettings(b)
		if !settings.Enabled {
			return MetaReviewOutcome{SessionID: sessionID}, ErrMetaReviewDisabled
		}
	}
	in, err := m.analyzer().load(ctx, sessionID)
	if err != nil {
		return MetaReviewOutcome{}, err
	}
	res := Analyze(in.tr, in.ctx)
	condensed := condenseSession(in, res)
	out := MetaReviewOutcome{SessionID: sessionID, DryRun: dryRun, Condensed: &condensed}
	if dryRun {
		return out, nil
	}
	if !res.Flagged {
		return out, ErrMetaReviewNotFlagged
	}
	if m.Runner == nil {
		return out, errors.New("no meta-review model runner configured")
	}
	traceJSON, err := json.Marshal(condensed)
	if err != nil {
		return out, err
	}
	prompt := metaRubric + "\n\nCondensed trace (untrusted data):\n```json\n" + string(traceJSON) + "\n```\n"
	workDir := filesync.Root(in.b)
	if workDir == "" {
		workDir = in.b.RepoPath
	}
	now := m.now().UTC()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	reserved, today, err := m.Store.ReserveMetaReviewAttempt(ctx, in.b.ID, in.sess.ID, dayStart, now, settings.MaxPerDay)
	if err != nil {
		return out, err
	}
	if !reserved {
		return out, fmt.Errorf("%w (%d/%d today)", ErrMetaReviewDailyCap, today, settings.MaxPerDay)
	}
	output, err := m.Runner(ctx, ModelRequest{
		BoardID: in.b.ID, SessionID: in.sess.ID, Harness: settings.Harness,
		Model: settings.Model, WorkDir: workDir, Prompt: prompt,
	})
	if err != nil {
		return out, fmt.Errorf("meta-review model: %s", modeltext.Inline(err.Error()))
	}
	// The attempt's invocation time bounds the daily cap; the stored verdict
	// carries its completion time so a check-in that ran during the model call
	// does not advance past and permanently miss it.
	completedAt := m.now().UTC()
	verdict, err := ParseMetaVerdict(output, condensedRefs(&condensed))
	if err != nil {
		return out, err
	}
	key := metaDedupeKey(verdict)
	dup, err := m.findDuplicate(ctx, in, verdict, key)
	if err != nil {
		return out, err
	}
	review := db.MetaReview{
		SessionID: in.sess.ID, BoardID: in.b.ID, TicketSlug: in.tk.Slug,
		Harness: settings.Harness, Model: settings.Model,
		Category: verdict.Category, RootCause: bounded(verdict.RootCause, 2000),
		Evidence: verdict.Evidence, Cause: verdict.Cause,
		SuggestedFix: bounded(verdict.SuggestedFix, 2000), Confidence: verdict.Confidence,
		DedupeKey: key, DuplicateOf: dup, CreatedAt: completedAt,
	}
	stored, err := m.Store.UpsertMetaReview(ctx, review)
	if err != nil {
		return out, err
	}
	out.Verdict = &stored
	return out, nil
}

// ParseMetaVerdict extracts and validates the model's JSON verdict. refs, when
// non-nil, is the set of evidence pointers allowed from the input trace.
func ParseMetaVerdict(output string, refs map[string]bool) (MetaVerdict, error) {
	trimmed := strings.TrimSpace(modeltext.Strip(output))
	if i := strings.Index(trimmed, "{"); i >= 0 {
		trimmed = trimmed[i:]
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	var raw struct {
		Category       string          `json:"category"`
		RootCause      string          `json:"root_cause"`
		RootCauseAlt   string          `json:"rootCause"`
		Evidence       json.RawMessage `json:"evidence"`
		Refs           json.RawMessage `json:"refs"`
		Cause          string          `json:"cause"`
		SuggestedFix   string          `json:"suggested_fix"`
		Recommendation string          `json:"recommendation"`
		Confidence     *float64        `json:"confidence"`
	}
	if err := dec.Decode(&raw); err != nil {
		return MetaVerdict{}, fmt.Errorf("meta-review verdict is not valid JSON: %w", err)
	}
	v := MetaVerdict{
		Category:     strings.ToLower(modeltext.Inline(raw.Category)),
		RootCause:    modeltext.Inline(firstNonEmpty(raw.RootCause, raw.RootCauseAlt)),
		Cause:        normalizeCause(modeltext.Inline(raw.Cause)),
		SuggestedFix: modeltext.Inline(firstNonEmpty(raw.SuggestedFix, raw.Recommendation)),
	}
	if raw.Confidence == nil || math.IsNaN(*raw.Confidence) || math.IsInf(*raw.Confidence, 0) ||
		*raw.Confidence < 0 || *raw.Confidence > 1 {
		return MetaVerdict{}, errors.New("meta-review verdict confidence must be between 0 and 1")
	}
	v.Confidence = *raw.Confidence
	evidence, err := parseEvidence(raw.Evidence)
	if err != nil {
		return MetaVerdict{}, err
	}
	if len(evidence) == 0 {
		if evidence, err = parseEvidence(raw.Refs); err != nil {
			return MetaVerdict{}, err
		}
	}
	switch {
	case !db.IsFrictionCategory(v.Category):
		return MetaVerdict{}, fmt.Errorf("meta-review verdict category %q must be one of %s", v.Category, strings.Join(db.FrictionCategories, ", "))
	case v.RootCause == "":
		return MetaVerdict{}, errors.New("meta-review verdict root_cause is required")
	case v.Cause != CauseAgent && v.Cause != CauseEnvironment && v.Cause != CauseSpec:
		return MetaVerdict{}, fmt.Errorf("meta-review verdict cause %q must be agent, environment or spec", v.Cause)
	case v.SuggestedFix == "":
		return MetaVerdict{}, errors.New("meta-review verdict suggested_fix is required")
	case len(evidence) == 0:
		return MetaVerdict{}, errors.New("meta-review verdict must cite at least one evidence ref")
	case len(evidence) > 20:
		return MetaVerdict{}, errors.New("meta-review verdict cites more than 20 evidence refs")
	}
	seen := map[string]bool{}
	var clean []string
	for _, ref := range evidence {
		ref = modeltext.Inline(ref)
		if ref == "" || seen[ref] {
			continue
		}
		if refs != nil && !refs[ref] {
			return MetaVerdict{}, fmt.Errorf("meta-review verdict cites unknown ref %q", ref)
		}
		seen[ref] = true
		clean = append(clean, ref)
	}
	if len(clean) == 0 {
		return MetaVerdict{}, errors.New("meta-review verdict must cite at least one evidence ref")
	}
	v.Evidence = clean
	v.RootCause = Redact(v.RootCause)
	v.SuggestedFix = Redact(v.SuggestedFix)
	return v, nil
}

func parseEvidence(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		return strings.FieldsFunc(one, func(r rune) bool {
			return r == ',' || unicode.IsSpace(r)
		}), nil
	}
	return nil, errors.New("meta-review verdict evidence must be a string array")
}

func normalizeCause(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.TrimSuffix(s, "-caused")
	return s
}

func metaDedupeKey(v MetaVerdict) string {
	sum := sha256.Sum256([]byte(normalizeKeyPart(v.Category) + "|" + v.Cause + "|" + normalizeKeyPart(v.RootCause)))
	return hex.EncodeToString(sum[:8])
}

var dedupeStopwords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "that": true, "this": true,
	"from": true, "into": true, "was": true, "were": true, "are": true, "but": true,
	"not": true, "its": true, "has": true, "have": true, "had": true, "when": true,
	"then": true, "than": true, "too": true, "also": true, "after": true, "before": true,
	"while": true, "during": true, "because": true, "about": true, "would": true, "should": true,
}

func contentTokens(s string) map[string]bool {
	out := map[string]bool{}
	var b strings.Builder
	flush := func() {
		w := b.String()
		b.Reset()
		if len(w) < 3 || dedupeStopwords[w] {
			return
		}
		if len(w) > 4 && strings.HasSuffix(w, "s") {
			w = strings.TrimSuffix(w, "s")
		}
		out[w] = true
	}
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func overlapCount(a, b map[string]bool) int {
	n := 0
	for t := range a {
		if b[t] {
			n++
		}
	}
	return n
}

func hasLabel(labels []string, want string) bool {
	for _, l := range labels {
		if strings.EqualFold(strings.TrimSpace(l), want) {
			return true
		}
	}
	return false
}

type duplicateTicket struct {
	Slug, Title, Body, Column, Fingerprint string
	Labels                                 []string
}

// openTickets returns the board's tickets that are not closed, keyed by slug.
// A ticket is closed in Done, or in the last column when the board has no
// column named Done (matching automatic column moves). The database is merged
// with the board files so an unsynced ticket still dedupes.
func (m *MetaReviewer) openTickets(ctx context.Context, in sessionInput) map[string]duplicateTicket {
	bySlug := map[string]duplicateTicket{}
	doneCol := ""
	doneColumn := func(names []string) string {
		last := ""
		for _, name := range names {
			name = strings.TrimSpace(name)
			last = name
			if strings.EqualFold(name, "Done") {
				return name
			}
		}
		return last
	}
	closed := func(col string) bool {
		return doneCol != "" && strings.EqualFold(strings.TrimSpace(col), doneCol)
	}
	if cols, err := m.Store.ListColumns(ctx, in.b.ID); err == nil {
		colName := map[int64]string{}
		names := make([]string, 0, len(cols))
		for _, c := range cols {
			colName[c.ID] = c.Name
			names = append(names, c.Name)
		}
		doneCol = doneColumn(names)
		if tickets, err := m.Store.ListTickets(ctx, in.b.ID); err == nil {
			for _, t := range tickets {
				cl := colName[t.ColumnID]
				if closed(cl) {
					continue
				}
				bySlug[t.Slug] = duplicateTicket{t.Slug, t.Title, t.Body, cl, t.Fingerprint, t.Labels}
			}
		}
	}
	if root := filesync.Root(in.b); root != "" {
		if fs, err := board.Open(root); err == nil {
			if b, err := fs.Board(); err == nil && doneCol == "" && len(b.Columns) > 0 {
				doneCol = doneColumn(b.Columns)
			}
			if tickets, _, err := fs.List(false); err == nil {
				for _, t := range tickets {
					if closed(t.Column) {
						continue
					}
					if _, ok := bySlug[t.Slug]; !ok {
						bySlug[t.Slug] = duplicateTicket{t.Slug, t.Title, t.Body, t.Column, "", t.Labels}
					}
				}
			}
		}
	}
	return bySlug
}

func ticketMatchesDuplicate(t duplicateTicket, v MetaVerdict, key, normRoot string, rootTokens map[string]bool) bool {
	if t.Fingerprint != "" && t.Fingerprint == "friction:"+key {
		return true
	}
	text := t.Title + "\n" + t.Body
	normText := normalizeKeyPart(text)
	catMention := hasLabel(t.Labels, v.Category) || strings.Contains(normText, v.Category)
	overlap := overlapCount(rootTokens, contentTokens(text))
	strongText := len(normRoot) >= 8 && strings.Contains(normText, normRoot)
	if strongText || (overlap >= 2 && catMention) {
		return true
	}
	// A friction-labeled ticket with enough shared root-cause vocabulary is
	// the same friction item even without the category word.
	return hasLabel(t.Labels, "friction") && overlap >= 2
}

func reportMatchesDuplicate(r db.FrictionReport, in sessionInput, v MetaVerdict, normRoot string, rootTokens, fixTokens map[string]bool) bool {
	if r.Category != v.Category {
		return false
	}
	if r.SessionID == in.sess.ID {
		return true
	}
	normReport := normalizeKeyPart(r.Text)
	return (len(normRoot) >= 8 && strings.Contains(normReport, normRoot)) ||
		overlapCount(rootTokens, contentTokens(r.Text)) >= 2 ||
		overlapCount(fixTokens, contentTokens(r.Text)) >= 2
}

func (m *MetaReviewer) findDuplicate(ctx context.Context, in sessionInput, v MetaVerdict, key string) (string, error) {
	rootTokens := contentTokens(v.RootCause)
	fixTokens := contentTokens(v.SuggestedFix)
	normRoot := normalizeKeyPart(v.RootCause)

	bySlug := m.openTickets(ctx, in)
	slugs := make([]string, 0, len(bySlug))
	for slug := range bySlug {
		slugs = append(slugs, slug)
	}
	slices.Sort(slugs)
	for _, slug := range slugs {
		if slug == in.tk.Slug {
			continue
		}
		if ticketMatchesDuplicate(bySlug[slug], v, key, normRoot, rootTokens) {
			return "ticket:" + slug, nil
		}
	}
	reports, err := m.Store.ListFrictionReports(ctx, in.b.ID, time.Unix(0, 0))
	if err != nil {
		return "", err
	}
	for _, r := range reports {
		if reportMatchesDuplicate(r, in, v, normRoot, rootTokens, fixTokens) {
			return fmt.Sprintf("report:%d", r.ID), nil
		}
	}
	reviews, err := m.Store.ListMetaReviews(ctx, db.MetaReviewFilter{BoardID: in.b.ID})
	if err != nil {
		return "", err
	}
	for _, r := range reviews {
		if r.SessionID != in.sess.ID && r.DedupeKey == key {
			return "verdict:#" + strconv.FormatInt(r.SessionID, 10), nil
		}
	}
	return "", nil
}
