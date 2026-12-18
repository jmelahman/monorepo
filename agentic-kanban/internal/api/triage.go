package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemone"
)

const (
	maxTriageStateBytes   = systemone.MaxStateBytes
	maxTriageSecurityList = 8
)

var triageDepthOptions = []systemone.Option{
	{Label: "skim the diff", Description: "low risk, small, routine change"},
	{Label: "full read", Description: "normal change; read the diff carefully"},
	{Label: "full read plus rerun checks", Description: "risky or broad change; inspect the diff and rerun tests/checks"},
}

// triageQuestions are the two typed questions asked about finished worker
// work. review_depth is a choice over the three review depths and
// attention_urgency is a noul (probability the director must act urgently).
func triageQuestions() []systemone.Question {
	return []systemone.Question{
		{
			ID:   "review_depth",
			Type: systemone.KindChoice,
			Instructions: "A coding worker just finished a ticket branch. Decide how deeply the " +
				"director should review the work before accepting or landing it. Routine, small, " +
				"well-reviewed changes can be skimmed; risky, broad, or subtle changes need a full " +
				"read or rerun checks.",
			Options: append([]systemone.Option(nil), triageDepthOptions...),
		},
		{
			ID:   "attention_urgency",
			Type: systemone.KindNoul,
			Instructions: "How urgently must the director act on this finished work? Answer true " +
				"when someone is waiting on the user, the auto-review failed or needs attention, " +
				"checks failed, or the diff touches security-relevant files; false when it is " +
				"routine and can wait for the next review slot.",
			True:  "the director should attend to this now",
			False: "routine; can wait for the next review slot",
		},
	}
}

// triageScore is the advisory result attached to a finished notice.
type triageScore struct {
	Depth     string
	DepthProb float64
	Urgency   float64
	Source    string
}

func (s triageScore) tag() string {
	return fmt.Sprintf("[triage depth=%s %.2f · urgency %.2f]", s.Depth, s.DepthProb, s.Urgency)
}

func (s triageScore) note() string {
	return fmt.Sprintf("Triage: depth=%s %.2f, urgency=%.2f (source: %s)", s.Depth, s.DepthProb, s.Urgency, s.Source)
}

// notifyWorker leaves scoring and cancellation to the director queue.
func (h *handlers) notifyWorker(ctx context.Context, boardID int64, n director.WorkerNotice) {
	if h == nil || h.director == nil {
		return
	}
	if h.triage == nil || !strings.HasPrefix(n.State, "finished") {
		h.director.NotifyWorker(ctx, boardID, n)
		return
	}
	h.director.NotifyWorkerWithTriage(ctx, boardID, n, func(ctx context.Context, n director.WorkerNotice) director.WorkerNotice {
		return h.triageWorkerNotice(ctx, boardID, n)
	})
}

// triageWorkerNotice scores a finished worker notice through the optional
// decision-model seam. It prefixes the notice with a compact triage tag and
// records one ticket note. Anything missing or failing fails open: the notice
// is returned unchanged and no note is written.
func (h *handlers) triageWorkerNotice(ctx context.Context, boardID int64, n director.WorkerNotice) director.WorkerNotice {
	if h == nil || h.triage == nil || !strings.HasPrefix(n.State, "finished") {
		return n
	}
	score, ok := h.scoreFinishedWork(ctx, n)
	if !ok || ctx.Err() != nil {
		return n
	}
	n.Tag = score.tag()
	noteCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	h.addTriageNote(noteCtx, boardID, n.Slug, score.note())
	return n
}

func (h *handlers) scoreFinishedWork(ctx context.Context, n director.WorkerNotice) (triageScore, bool) {
	if h.store == nil || n.SessionID == 0 {
		return triageScore{}, false
	}
	sess, err := h.store.GetSession(ctx, n.SessionID)
	if err != nil || sess == nil {
		log.Printf("triage: session %d: %v", n.SessionID, err)
		return triageScore{}, false
	}
	ticket, err := h.store.GetTicket(ctx, sess.TicketID)
	if err != nil || ticket == nil {
		log.Printf("triage: ticket for session %d: %v", n.SessionID, err)
		return triageScore{}, false
	}
	b, err := h.store.GetBoard(ctx, ticket.BoardID)
	if err != nil || b == nil {
		log.Printf("triage: board for ticket %s: %v", ticket.Slug, err)
		return triageScore{}, false
	}
	source := ""
	if s, ok := h.triage.(interface{ Source() string }); ok {
		source = strings.TrimSpace(s.Source())
	}
	if source != "kev" && source != "clef" {
		log.Printf("triage: decision backend source %q is not kev or clef, leaving notice unchanged", source)
		return triageScore{}, false
	}
	state := h.renderTriageState(ctx, b, sess, ticket, n)
	res, err := h.triage.Ask(ctx, state, triageQuestions())
	if err != nil {
		log.Printf("triage: decision model failed for %s, leaving notice unchanged: %v", ticket.Slug, err)
		return triageScore{}, false
	}
	depth, depthProb, ok := extractReviewDepth(res)
	if !ok {
		log.Printf("triage: response for %s missing a valid review_depth answer, leaving notice unchanged", ticket.Slug)
		return triageScore{}, false
	}
	urgency, ok := extractAttentionUrgency(res)
	if !ok {
		log.Printf("triage: response for %s missing a valid attention_urgency answer, leaving notice unchanged", ticket.Slug)
		return triageScore{}, false
	}
	return triageScore{Depth: depth, DepthProb: depthProb, Urgency: urgency, Source: source}, true
}

// Limit go test arguments to flags and package paths so a later count
// such as "passed, 0 failed" cannot become the command's outcome.
const goTestCommand = `go test(?: (?:-[\w.=/-]+|[\w.-]*/[\w./-]+))*`

var (
	failedCheckReport = regexp.MustCompile(`\b(?:checks?|tests?|build|lint|ci|` + goTestCommand + `):? (?:have |has )?failed\b`)
	passedCheckReport = regexp.MustCompile(`\b(?:checks|tests|ci|` + goTestCommand + `):? (?:have |has )?passed\b`)
)

func failedCheckSignal(report string) string {
	evidence := strings.ToLower(report)
	switch {
	case failedCheckReport.MatchString(evidence):
		return "yes"
	case passedCheckReport.MatchString(evidence):
		return "no"
	default:
		return "unknown"
	}
}

// renderTriageState builds a compact, bounded state for the decision model:
// ticket identity, harness, auto-review verdict, diffstat by file category,
// commit count, ticket age, and urgency signals.
func (h *handlers) renderTriageState(ctx context.Context, b *db.Board, sess *db.Session, ticket *db.Ticket, n director.WorkerNotice) string {
	title := ticket.Title
	needsUser := false
	if root := filesync.Root(b); root != "" {
		if fs, err := board.Open(root); err == nil {
			if ft, err := fs.Get(ticket.Slug); err == nil {
				if ft.Title != "" {
					title = ft.Title
				}
				needsUser = ft.NeedsUser != nil && strings.TrimSpace(ft.NeedsUser.Answer) == ""
			}
		}
	}
	harnessID := strings.TrimSpace(sess.Harness)
	if harnessID == "" && h.sessions != nil {
		if id, running := h.sessions.AgentHarness(sess.ID); running && id != "" {
			harnessID = id
		}
	}
	if harnessID == "" {
		harnessID = "unknown"
	}

	autoReview := "none"
	if n.State != "finished" {
		autoReview = compactOneLine(n.State, 160)
		if detail := compactOneLine(n.Summary, 300); detail != "" {
			autoReview += " — " + detail
		}
	}

	stats, security, commits := h.triageDiff(ctx, b, sess)
	failedChecks := failedCheckSignal(n.State + " " + n.Summary)

	secList := "none"
	if len(security) > 0 {
		if len(security) > maxTriageSecurityList {
			security = append(security[:maxTriageSecurityList], fmt.Sprintf("… +%d more", len(security)-maxTriageSecurityList))
		}
		secList = strings.Join(security, ", ")
	}

	var st strings.Builder
	fmt.Fprintf(&st, "Finished worker turn for ticket %q (%s).\n", title, ticket.Slug)
	fmt.Fprintf(&st, "harness: %s\n", harnessID)
	fmt.Fprintf(&st, "auto-review: %s\n", autoReview)
	if n.State == "finished" {
		if summary := compactOneLine(n.Summary, 300); summary != "" {
			fmt.Fprintf(&st, "worker summary: %s\n", summary)
		}
	}
	fmt.Fprintf(&st, "diffstat: %s\n", stats)
	fmt.Fprintf(&st, "commits: %d\n", commits)
	fmt.Fprintf(&st, "ticket age: %s\n", formatTicketAge(ticket.CreatedAt))
	fmt.Fprintf(&st, "signals: waiting-on-user=%s failed-checks=%s security-relevant-paths=%s\n",
		yesNo(needsUser), failedChecks, secList)
	return truncateTriageState(st.String())
}

type triageCategoryStat struct {
	files      int
	insertions int
	deletions  int
}

func (s triageCategoryStat) String() string {
	return fmt.Sprintf("%d files +%d/-%d", s.files, s.insertions, s.deletions)
}

type triageDiffEntry struct {
	oldPath    string
	newPath    string
	insertions int
	deletions  int
}

// triageDiff renders the branch diffstat by file category, lists
// security-relevant paths, and counts commits ahead of the base branch.
func (h *handlers) triageDiff(ctx context.Context, b *db.Board, sess *db.Session) (string, []string, int) {
	paths := session.ResolvePaths(b, nil)
	branch := strings.TrimSpace(sess.BranchName)
	categories := []string{"go", "web", "native", "docs", "other"}
	byCat := map[string]*triageCategoryStat{}
	for _, c := range categories {
		byCat[c] = &triageCategoryStat{}
	}
	if !paths.HasRepo || branch == "" || strings.HasPrefix(branch, "-") {
		return formatTriageStats(categories, byCat), nil, 0
	}
	base := strings.TrimSpace(b.BaseBranch)
	if base == "" {
		base, _ = git.DefaultBranch(paths.RepoPath)
	}
	if base == "" || strings.HasPrefix(base, "-") {
		return formatTriageStats(categories, byCat), nil, 0
	}
	commits := triageCommitsAhead(ctx, paths.RepoPath, branch, base)
	// #nosec G204 -- refs were validated above (no leading dash), repo path comes from the board.
	cmd := exec.CommandContext(ctx, "git", "-C", paths.RepoPath, "diff", "--numstat", "-z", "-M", base+"..."+branch, "--")
	out, err := cmd.Output()
	if err != nil {
		return formatTriageStats(categories, byCat), nil, commits
	}
	var security []string
	seenSecurity := map[string]bool{}
	addSecurity := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" || !isSecurityRelevantPath(path) || seenSecurity[path] {
			return
		}
		seenSecurity[path] = true
		security = append(security, path)
	}
	for _, entry := range parseNumstatZ(string(out)) {
		path := entry.newPath
		if path == "" {
			path = entry.oldPath
		}
		if path == "" {
			continue
		}
		stat := byCat[fileCategory(path)]
		stat.files++
		stat.insertions += entry.insertions
		stat.deletions += entry.deletions
		addSecurity(entry.oldPath)
		addSecurity(entry.newPath)
	}
	slices.Sort(security)
	return formatTriageStats(categories, byCat), security, commits
}

func triageCommitsAhead(ctx context.Context, repoPath, branch, base string) int {
	// #nosec G204 -- refs were validated by the caller (no leading dash).
	cmd := exec.CommandContext(ctx, "git", "-C", repoPath, "rev-list", "--count", base+".."+branch, "--")
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0
	}
	return n
}

// parseNumstatZ decodes `git diff --numstat -z -M` output. Normal entries are
// "ins\tdel\tpath\0"; rename/copy entries are "ins\tdel\t\0old\0new\0".
func parseNumstatZ(out string) []triageDiffEntry {
	fields := strings.Split(out, "\x00")
	var entries []triageDiffEntry
	for i := 0; i < len(fields); {
		rec := fields[i]
		if rec == "" {
			i++
			continue
		}
		parts := strings.SplitN(rec, "\t", 3)
		if len(parts) != 3 {
			i++
			continue
		}
		entry := triageDiffEntry{
			insertions: parseNumstatCount(parts[0]),
			deletions:  parseNumstatCount(parts[1]),
		}
		if parts[2] == "" {
			if i+2 >= len(fields) {
				break
			}
			entry.oldPath = strings.TrimSpace(fields[i+1])
			entry.newPath = strings.TrimSpace(fields[i+2])
			i += 3
		} else {
			entry.newPath = strings.TrimSpace(parts[2])
			i++
		}
		if entry.oldPath != "" || entry.newPath != "" {
			entries = append(entries, entry)
		}
	}
	return entries
}

func parseNumstatCount(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0 // binary files report "-"
	}
	return n
}

func formatTriageStats(categories []string, byCat map[string]*triageCategoryStat) string {
	parts := make([]string, 0, len(categories))
	for _, c := range categories {
		stat := byCat[c]
		if stat == nil {
			stat = &triageCategoryStat{}
		}
		parts = append(parts, fmt.Sprintf("%s %s", c, stat.String()))
	}
	return strings.Join(parts, "; ")
}

func fileCategory(path string) string {
	p := strings.ToLower(filepath.ToSlash(strings.TrimSpace(path)))
	base := filepath.Base(p)
	ext := filepath.Ext(p)
	switch {
	case strings.HasPrefix(p, "docs/") || ext == ".md" || ext == ".mdx" || ext == ".rst":
		return "docs"
	case strings.HasPrefix(p, "web/") || isOneOf(ext, ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".css", ".scss", ".html", ".vue", ".svelte"):
		return "web"
	case strings.HasPrefix(p, "native/") || strings.HasPrefix(p, "desktop/") || isOneOf(ext, ".rs", ".swift", ".kt", ".kts", ".java", ".m", ".mm", ".c", ".cc", ".cpp", ".h", ".hpp"):
		return "native"
	case ext == ".go" || base == "go.mod" || base == "go.sum":
		return "go"
	default:
		return "other"
	}
}

func isOneOf(s string, options ...string) bool {
	return slices.Contains(options, s)
}

func isSecurityRelevantPath(path string) bool {
	p := strings.ToLower(filepath.ToSlash(path))
	base := filepath.Base(p)
	if strings.HasPrefix(base, ".env") {
		return true
	}
	segments := strings.SplitSeq(p, "/")
	for seg := range segments {
		for _, word := range []string{"auth", "credential", "crypto", "password", "permission", "secret", "security", "session", "sandbox", "token"} {
			if strings.Contains(seg, word) {
				return true
			}
		}
	}
	return strings.Contains(p, "migration")
}

func formatTicketAge(createdAt int64) string {
	if createdAt <= 0 {
		return "unknown"
	}
	d := max(time.Since(time.Unix(createdAt, 0)), 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd%dh", int(d.Hours()/24), int(d.Hours())%24)
	}
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// truncateTriageState caps the state at maxTriageStateBytes without splitting
// a UTF-8 rune, mirroring the shared decision client's cap.
func truncateTriageState(s string) string {
	if len(s) <= maxTriageStateBytes {
		return s
	}
	const marker = "\n[truncated]"
	cut := maxTriageStateBytes - len(marker)
	for cut > 0 && (s[cut]&0xc0) == 0x80 {
		cut--
	}
	return strings.TrimRight(s[:cut], " \t\r\n") + marker
}

func validProbability(p float64) bool {
	return !math.IsNaN(p) && !math.IsInf(p, 0) && p >= 0 && p <= 1
}

func extractReviewDepth(res systemone.Result) (string, float64, bool) {
	ans, ok := res["review_depth"]
	if !ok || ans.Type != systemone.KindChoice {
		return "", 0, false
	}
	labels := make([]string, 0, len(triageDepthOptions))
	for _, opt := range triageDepthOptions {
		labels = append(labels, opt.Label)
	}
	choice := strings.TrimSpace(ans.Choice)
	label := ""
	p := 0.0
	if len(ans.Probabilities) > 0 {
		if slices.Contains(labels, choice) {
			if v, ok := ans.Probabilities[choice]; ok && validProbability(v) && v > 0 {
				label, p = choice, v
			}
		}
		if label == "" {
			best := -1.0
			for _, candidate := range labels {
				v, ok := ans.Probabilities[candidate]
				if !ok || !validProbability(v) || v <= 0 || v <= best {
					continue
				}
				label, best = candidate, v
			}
			if label == "" {
				return "", 0, false
			}
			p = best
		}
	} else {
		if !slices.Contains(labels, choice) || !validProbability(ans.Confidence) || ans.Confidence <= 0 {
			return "", 0, false
		}
		label, p = choice, ans.Confidence
	}
	short := map[string]string{
		"skim the diff":               "skim",
		"full read":                   "full",
		"full read plus rerun checks": "full+checks",
	}[label]
	if short == "" {
		short = label
	}
	return short, p, true
}

func extractAttentionUrgency(res systemone.Result) (float64, bool) {
	ans, ok := res["attention_urgency"]
	if !ok || ans.Type != systemone.KindNoul {
		return 0, false
	}
	if p, ok := ans.Probabilities["true"]; ok {
		if !validProbability(p) {
			return 0, false
		}
		return p, true
	}
	if ans.Noul <= 0 || !validProbability(ans.Noul) {
		return 0, false
	}
	return ans.Noul, true
}

// addTriageNote records the advisory score on the ticket's board file. It is
// best-effort: a missing board file or write failure only logs, never blocks
// the director notice.
func (h *handlers) addTriageNote(ctx context.Context, boardID int64, slug, text string) {
	if strings.TrimSpace(text) == "" || strings.TrimSpace(slug) == "" {
		return
	}
	b, err := h.store.GetBoard(ctx, boardID)
	if err != nil {
		log.Printf("triage: note %s: get board %d: %v", slug, boardID, err)
		return
	}
	root := filesync.Root(b)
	if root == "" {
		return
	}
	fs, err := board.Open(root)
	if err != nil {
		log.Printf("triage: note %s: open board files: %v", slug, err)
		return
	}
	if _, err := fs.AddNote(slug, board.Note{Author: "triage", Text: text}); err != nil {
		if !errors.Is(err, board.ErrNotFound) {
			log.Printf("triage: note %s: %v", slug, err)
		}
		return
	}
	if h.kick != nil {
		h.kick(boardID)
	}
}
