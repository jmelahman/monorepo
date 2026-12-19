// Package triage scores finished worker turns with an optional decision model
// and renders the compact state sent to it.
package triage

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemone"
)

const maxSecurityList = 8

var depthOptions = []systemone.Option{
	{Label: "skim the diff", Description: "low risk, small, routine change"},
	{Label: "full read", Description: "normal change; read the diff carefully"},
	{Label: "full read plus rerun checks", Description: "risky or broad change; inspect the diff and rerun tests/checks"},
}

// Questions are the two typed questions asked about finished worker work.
// review_depth is a choice over the three review depths and attention_urgency
// is a noul (probability the director must act urgently).
func Questions() []systemone.Question {
	return []systemone.Question{
		{
			ID:   "review_depth",
			Type: systemone.KindChoice,
			Instructions: "A coding worker just finished a ticket branch. Decide how deeply the " +
				"director should review the work before accepting or landing it. Routine, small, " +
				"well-reviewed changes can be skimmed; risky, broad, or subtle changes need a full " +
				"read or rerun checks.",
			Options: append([]systemone.Option(nil), depthOptions...),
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

// Score is the advisory result attached to a finished notice.
type Score struct {
	Depth     string
	DepthProb float64
	Urgency   float64
	Source    string
}

func (s Score) Tag() string {
	return fmt.Sprintf("[triage depth=%s %.2f · urgency %.2f]", s.Depth, s.DepthProb, s.Urgency)
}

func (s Score) Note() string {
	return fmt.Sprintf("Triage: depth=%s %.2f, urgency=%.2f (source: %s)", s.Depth, s.DepthProb, s.Urgency, s.Source)
}

// ExtractReviewDepth reads the chosen review depth and its probability from a
// validated decision-model result.
func ExtractReviewDepth(res systemone.Result) (string, float64, bool) {
	ans, ok := res["review_depth"]
	if !ok || ans.Type != systemone.KindChoice {
		return "", 0, false
	}
	p, ok := ans.Probabilities[ans.Choice]
	if !ok {
		return "", 0, false
	}
	short := map[string]string{
		"skim the diff":               "skim",
		"full read":                   "full",
		"full read plus rerun checks": "full+checks",
	}[ans.Choice]
	if short == "" {
		return "", 0, false
	}
	return short, p, true
}

// ExtractAttentionUrgency reads the urgency probability from a validated
// decision-model result.
func ExtractAttentionUrgency(res systemone.Result) (float64, bool) {
	ans, ok := res["attention_urgency"]
	if !ok || ans.Type != systemone.KindNoul {
		return 0, false
	}
	return ans.Noul, true
}

// StateInput is the finished worker work rendered for the decision model.
type StateInput struct {
	Board    *db.Board
	Session  *db.Session
	Ticket   *db.Ticket
	Sessions *session.Manager
	State    string
	Summary  string
}

// RenderState builds a compact, bounded state for the decision model: ticket
// identity, harness, auto-review verdict, diffstat by file category, commit
// count, ticket age, and urgency signals.
func RenderState(ctx context.Context, in StateInput) string {
	b, sess, ticket := in.Board, in.Session, in.Ticket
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
	if harnessID == "" && in.Sessions != nil {
		if id, running := in.Sessions.AgentHarness(sess.ID); running && id != "" {
			harnessID = id
		}
	}
	if harnessID == "" {
		harnessID = "unknown"
	}

	autoReview := "none"
	if in.State != "finished" {
		autoReview = compactOneLine(in.State, 160)
		if detail := compactOneLine(in.Summary, 300); detail != "" {
			autoReview += " — " + detail
		}
	}

	stats, security, commits := diffStats(ctx, b, sess)
	failedChecks := failedCheckSignal(in.State + " " + in.Summary)

	secList := "none"
	if len(security) > 0 {
		if len(security) > maxSecurityList {
			security = append(security[:maxSecurityList], fmt.Sprintf("… +%d more", len(security)-maxSecurityList))
		}
		secList = strings.Join(security, ", ")
	}

	var st strings.Builder
	fmt.Fprintf(&st, "Finished worker turn for ticket %q (%s).\n", title, ticket.Slug)
	fmt.Fprintf(&st, "harness: %s\n", harnessID)
	fmt.Fprintf(&st, "auto-review: %s\n", autoReview)
	if in.State == "finished" {
		if summary := compactOneLine(in.Summary, 300); summary != "" {
			fmt.Fprintf(&st, "worker summary: %s\n", summary)
		}
	}
	fmt.Fprintf(&st, "diffstat: %s\n", stats)
	fmt.Fprintf(&st, "commits: %d\n", commits)
	fmt.Fprintf(&st, "ticket age: %s\n", formatTicketAge(ticket.CreatedAt))
	fmt.Fprintf(&st, "signals: waiting-on-user=%s failed-checks=%s security-relevant-paths=%s\n",
		yesNo(needsUser), failedChecks, secList)
	return systemone.TruncateState(st.String())
}

func compactOneLine(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	if maxRunes <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return strings.TrimSpace(string(r[:maxRunes-1])) + "…"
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

type categoryStat struct {
	files      int
	insertions int
	deletions  int
}

func (s categoryStat) String() string {
	return fmt.Sprintf("%d files +%d/-%d", s.files, s.insertions, s.deletions)
}

type diffEntry struct {
	oldPath    string
	newPath    string
	insertions int
	deletions  int
}

// diffStats renders the branch diffstat by file category, lists
// security-relevant paths, and counts commits ahead of the base branch.
func diffStats(ctx context.Context, b *db.Board, sess *db.Session) (string, []string, int) {
	paths := session.ResolvePaths(b, nil)
	branch := strings.TrimSpace(sess.BranchName)
	categories := []string{"go", "web", "native", "docs", "other"}
	byCat := map[string]*categoryStat{}
	for _, c := range categories {
		byCat[c] = &categoryStat{}
	}
	if !paths.HasRepo || branch == "" || strings.HasPrefix(branch, "-") {
		return formatStats(categories, byCat), nil, 0
	}
	base := strings.TrimSpace(b.BaseBranch)
	if base == "" {
		base, _ = git.DefaultBranch(paths.RepoPath)
	}
	if base == "" || strings.HasPrefix(base, "-") {
		return formatStats(categories, byCat), nil, 0
	}
	commits := commitsAhead(ctx, paths.RepoPath, branch, base)
	// #nosec G204 -- refs were validated above (no leading dash), repo path comes from the board.
	cmd := exec.CommandContext(ctx, "git", "-C", paths.RepoPath, "diff", "--numstat", "-z", "-M", base+"..."+branch, "--")
	out, err := cmd.Output()
	if err != nil {
		return formatStats(categories, byCat), nil, commits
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
	return formatStats(categories, byCat), security, commits
}

func commitsAhead(ctx context.Context, repoPath, branch, base string) int {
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
func parseNumstatZ(out string) []diffEntry {
	fields := strings.Split(out, "\x00")
	var entries []diffEntry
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
		entry := diffEntry{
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

func formatStats(categories []string, byCat map[string]*categoryStat) string {
	parts := make([]string, 0, len(categories))
	for _, c := range categories {
		stat := byCat[c]
		if stat == nil {
			stat = &categoryStat{}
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
