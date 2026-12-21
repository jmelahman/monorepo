package api

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/git"
)

// versionControlManual is the row for landed commits that no ticket's landing
// note claims.
const versionControlManual = "Manual"

// InsightsVersionControlRow is one harness row (or a nested observed-model
// row) of the version-control section. Commit counts and line totals come from
// git history in the report window; commits not claimed by any landed ticket
// belong to "Manual". Test lines are split out from non-test lines. Rework is
// the share of lines added in the window that do not survive git blame at the
// commit fourteen days later (or HEAD for younger commits). Follow-up fixes
// count landed tickets whose files received a conventional fix(...) commit or
// that were reopened within seven days of landing. Change size is the median
// landed-ticket diff measured from its landing commits.
type InsightsVersionControlRow struct {
	Harness       string `json:"harness"`
	ObservedModel string `json:"observed_model,omitempty"`
	SmallSample   bool   `json:"small_sample"`

	LandedCommits int `json:"landed_commits"`
	LandedTickets int `json:"landed_tickets"`
	FilesTouched  int `json:"files_touched"`

	LinesAdded          int `json:"lines_added"`
	LinesRemoved        int `json:"lines_removed"`
	TestLinesAdded      int `json:"test_lines_added"`
	TestLinesRemoved    int `json:"test_lines_removed"`
	NonTestLinesAdded   int `json:"non_test_lines_added"`
	NonTestLinesRemoved int `json:"non_test_lines_removed"`

	ReworkAddedLines int      `json:"rework_added_lines"`
	ReworkedLines    int      `json:"reworked_lines"`
	ReworkRate       *float64 `json:"rework_rate,omitempty"`

	FollowUpFixTickets int      `json:"follow_up_fix_tickets"`
	FollowUpFixRate    *float64 `json:"follow_up_fix_rate,omitempty"`

	ChangeSizeTickets int      `json:"change_size_tickets"`
	MedianChangeLines *float64 `json:"median_change_lines,omitempty"`
	MedianChangeFiles *float64 `json:"median_change_files,omitempty"`

	Models []InsightsVersionControlRow `json:"models,omitempty"`
}

// InsightsVersionControl is the version-control section of GET /api/insights.
type InsightsVersionControl struct {
	Harnesses []InsightsVersionControlRow `json:"harnesses"`
}

type versionControlAcc struct {
	commits                           int
	files                             map[string]struct{}
	additions, deletions              int
	testAdditions, testDeletions      int
	reworkAdded, reworked             int
	landedTickets, followUpFixTickets int
	changeLines, changeFiles          []float64
	models                            map[string]*versionControlAcc
}

func newVersionControlAcc() *versionControlAcc {
	return &versionControlAcc{files: map[string]struct{}{}, models: map[string]*versionControlAcc{}}
}

func versionControlAccFor(accs map[string]*versionControlAcc, id string) *versionControlAcc {
	a := accs[id]
	if a == nil {
		a = newVersionControlAcc()
		accs[id] = a
	}
	return a
}

func (a *versionControlAcc) model(name string) *versionControlAcc {
	m := a.models[name]
	if m == nil {
		m = newVersionControlAcc()
		a.models[name] = m
	}
	return m
}

func (a *versionControlAcc) addCommit(repo string, c git.CommitChange, r insightsRework, reworkOK bool) {
	a.commits++
	for _, path := range c.Paths {
		a.files[repo+"\x00"+path] = struct{}{}
	}
	a.additions += c.Additions
	a.deletions += c.Deletions
	a.testAdditions += c.TestAdditions
	a.testDeletions += c.TestDeletions
	if reworkOK {
		a.reworkAdded += r.added
		a.reworked += r.reworked
	}
}

func (a *versionControlAcc) row(harnessID, model string) InsightsVersionControlRow {
	row := InsightsVersionControlRow{
		Harness:             harnessID,
		ObservedModel:       model,
		SmallSample:         a.commits < 5,
		LandedCommits:       a.commits,
		LandedTickets:       a.landedTickets,
		FilesTouched:        len(a.files),
		LinesAdded:          a.additions,
		LinesRemoved:        a.deletions,
		TestLinesAdded:      a.testAdditions,
		TestLinesRemoved:    a.testDeletions,
		NonTestLinesAdded:   a.additions - a.testAdditions,
		NonTestLinesRemoved: a.deletions - a.testDeletions,
		ReworkAddedLines:    a.reworkAdded,
		ReworkedLines:       a.reworked,
		FollowUpFixTickets:  a.followUpFixTickets,
		ChangeSizeTickets:   len(a.changeLines),
	}
	if a.reworkAdded > 0 {
		v := float64(a.reworked) / float64(a.reworkAdded)
		row.ReworkRate = &v
	}
	if a.landedTickets > 0 {
		v := float64(a.followUpFixTickets) / float64(a.landedTickets)
		row.FollowUpFixRate = &v
	}
	if len(a.changeLines) > 0 {
		lines := distribution(slices.Clone(a.changeLines))
		files := distribution(slices.Clone(a.changeFiles))
		row.MedianChangeLines = lines.Median
		row.MedianChangeFiles = files.Median
	}
	if len(a.models) > 0 {
		names := make([]string, 0, len(a.models))
		for name := range a.models {
			names = append(names, name)
		}
		slices.Sort(names)
		row.Models = make([]InsightsVersionControlRow, 0, len(names))
		for _, name := range names {
			row.Models = append(row.Models, a.models[name].row(harnessID, name))
		}
	}
	return row
}

func pathsOverlap(a []string, set map[string]struct{}) bool {
	for _, p := range a {
		if _, ok := set[p]; ok {
			return true
		}
	}
	return false
}

func requestMatchesSHA(request, sha string) bool {
	return request != "" && strings.HasPrefix(sha, request)
}

// landedVersionControlTicket reports whether the cohort item actually landed
// in the report window. Harness quality keeps attempted/abandoned items in the
// same list; version control must not count them as landed tickets.
func landedVersionControlTicket(item harnessQualityTicket, since, now time.Time) bool {
	landedAt := item.et.landedAt
	return !landedAt.IsZero() && !landedAt.Before(since) && !landedAt.After(now)
}

func (a *versionControlAcc) addTicket(item harnessQualityTicket, stats map[ticketTurnKey]git.CommitNumstat, commits []git.CommitChange, requested []string, now time.Time) {
	a.landedTickets++
	until := item.et.landedAt.Add(insightsFollowUpWindow)
	if until.After(now) {
		until = now
	}
	followUp := ticketReopenedAfter(item.ticket.History, item.et.landedAt, until)
	ticketFiles := map[string]struct{}{}
	if st, ok := stats[item.key]; ok {
		a.changeLines = append(a.changeLines, float64(st.Lines))
		a.changeFiles = append(a.changeFiles, float64(st.Files))
		for _, p := range st.Paths {
			ticketFiles[p] = struct{}{}
		}
	}
	if len(ticketFiles) > 0 && !followUp {
		for _, c := range commits {
			if c.CommittedAt.Before(item.et.landedAt) || c.CommittedAt.After(until) {
				continue
			}
			own := false
			for _, req := range requested {
				if requestMatchesSHA(req, c.SHA) {
					own = true
					break
				}
			}
			if own || !subjectIsFixCommit(c.Subject) {
				continue
			}
			if pathsOverlap(c.Paths, ticketFiles) {
				followUp = true
				break
			}
		}
	}
	if followUp {
		a.followUpFixTickets++
	}
}

func anyRequestMatches(requested []string, sha string) bool {
	for _, req := range requested {
		if requestMatchesSHA(req, sha) {
			return true
		}
	}
	return false
}

func outOfScopeLandingClaims(files []insightsFileBoard, repo string, selectedKeys map[ticketTurnKey]bool, now time.Time) []string {
	var claims []string
	for _, fb := range files {
		if strings.TrimSpace(fb.repo) != repo {
			continue
		}
		for _, tk := range fb.tickets {
			key := ticketTurnKey{boardID: fb.id, slug: tk.Slug}
			if selectedKeys[key] {
				continue
			}
			landedAt, ok := latestLandingTime(tk.Notes, now)
			if !ok {
				continue
			}
			for _, sha := range latestLandingCommits(tk.Notes, landedAt) {
				sha = strings.ToLower(strings.TrimSpace(sha))
				if sha != "" {
					claims = append(claims, sha)
				}
			}
		}
	}
	return claims
}

// aggregateVersionControl builds the per-harness and per-observed-model
// version-control section from the same landed-ticket attribution, ticket
// commit SHAs and diff-size measurements that aggregateHarnessQuality already
// computed, plus one cached git history read per repository. attributionFiles
// includes every board sharing those repositories (even when the report is
// board-scoped), so commits claimed by out-of-scope tickets are not mislabelled
// as Manual; they are left out of the scoped report instead.
func (h *handlers) aggregateVersionControl(ctx context.Context, resp *InsightsResponse, files, attributionFiles []insightsFileBoard, items []harnessQualityTicket, commitsByTicket map[ticketTurnKey][]string, stats map[ticketTurnKey]git.CommitNumstat, since, now time.Time) {
	repoByBoard := map[int64]string{}
	for _, fb := range files {
		if strings.TrimSpace(fb.repo) != "" {
			repoByBoard[fb.id] = fb.repo
		}
	}
	repoItems := map[string][]harnessQualityTicket{}
	for _, item := range items {
		if !landedVersionControlTicket(item, since, now) {
			continue
		}
		repo := repoByBoard[item.et.boardID]
		if repo == "" {
			continue
		}
		repoItems[repo] = append(repoItems[repo], item)
	}
	// Every selected repository is read, even when it has no landed tickets
	// in the window, so its unclaimed commits still appear under Manual.
	repos := map[string]struct{}{}
	for _, fb := range files {
		if repo := fb.repo; strings.TrimSpace(repo) != "" {
			repos[repo] = struct{}{}
		}
	}
	accs := map[string]*versionControlAcc{}
	for repo := range repos {
		repoItems := repoItems[repo]
		entry, err := h.insightsGit.get(ctx, repo)
		if err != nil {
			continue
		}
		rangeCommits := entry.commitsInRange(since, now)
		if len(rangeCommits) > 0 {
			itemByKey := make(map[ticketTurnKey]harnessQualityTicket, len(repoItems))
			selectedKeys := make(map[ticketTurnKey]bool, len(repoItems))
			for _, item := range repoItems {
				itemByKey[item.key] = item
				selectedKeys[item.key] = true
			}
			type commitRequest struct {
				sha string
				key ticketTurnKey
			}
			var requests []commitRequest
			for _, item := range repoItems {
				for _, sha := range commitsByTicket[item.key] {
					sha = strings.ToLower(strings.TrimSpace(sha))
					if sha != "" {
						requests = append(requests, commitRequest{sha: sha, key: item.key})
					}
				}
			}
			attributed := map[string]ticketTurnKey{}
			for _, c := range rangeCommits {
				for _, req := range requests {
					if requestMatchesSHA(req.sha, c.SHA) {
						attributed[c.SHA] = req.key
						break
					}
				}
			}
			// Collect landing commits from tickets on all boards sharing this
			// repository, not just the report's selected boards.
			outOfScopeClaims := outOfScopeLandingClaims(attributionFiles, repo, selectedKeys, now)
			rangeCommits = slices.DeleteFunc(rangeCommits, func(c git.CommitChange) bool {
				// The commit belongs to a ticket outside this report's scope;
				// exclude it rather than calling it Manual.
				_, ok := attributed[c.SHA]
				return !ok && anyRequestMatches(outOfScopeClaims, c.SHA)
			})
			rework := entry.rework(ctx, rangeCommits)
			for _, c := range rangeCommits {
				harnessID, modelID := versionControlManual, ""
				if key, ok := attributed[c.SHA]; ok {
					item := itemByKey[key]
					harnessID = item.harness
					if item.model != "" && item.model != breakdownMixed {
						modelID = item.model
					}
				}
				r, reworkOK := rework[c.SHA]
				a := versionControlAccFor(accs, harnessID)
				a.addCommit(repo, c, r, reworkOK)
				if modelID != "" {
					a.model(modelID).addCommit(repo, c, r, reworkOK)
				}
			}
		}
		// Landed tickets still contribute follow-up and change-size metrics
		// when their landing commit's committer date falls outside a short
		// report window.
		for _, item := range repoItems {
			a := versionControlAccFor(accs, item.harness)
			requested := commitsByTicket[item.key]
			a.addTicket(item, stats, entry.commits, requested, now)
			if item.model != "" && item.model != breakdownMixed {
				a.model(item.model).addTicket(item, stats, entry.commits, requested, now)
			}
		}
	}
	rows := make([]InsightsVersionControlRow, 0, len(accs))
	for id, a := range accs {
		rows = append(rows, a.row(id, ""))
	}
	slices.SortFunc(rows, func(a, b InsightsVersionControlRow) int {
		return cmp.Or(cmp.Compare(b.LandedCommits, a.LandedCommits), strings.Compare(a.Harness, b.Harness))
	})
	resp.VersionControl = InsightsVersionControl{Harnesses: rows}
}
