package server

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/client"
)

const (
	// historyJobs is how many recent jobs `job submit` reports.
	historyJobs = 5
	// overrunSlack is how far past its expected time a job may run without
	// counting as an overrun.
	overrunSlack = 1.1
)

// printRunHistory tells the submitter of j how long their recent jobs on its
// resource took beside what they expected. It is advice about a job already
// queued, so a failure to list is ignored.
func printRunHistory(ctx context.Context, c *client.Client, j client.Job, w io.Writer) {
	if j.Resource == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	jobs, err := c.ListJobs(ctx, client.ListJobsArgs{BoardID: j.BoardID, Resource: j.Resource})
	if err != nil {
		return
	}
	fmt.Fprint(w, runHistory(j, jobs))
}

// runHistory renders the report for j from the jobs on its resource. A worker
// is its session; the director's jobs on a board have none.
func runHistory(j client.Job, jobs []client.Job) string {
	took := func(o client.Job) time.Duration { return o.FinishedAt.Sub(*o.StartedAt) }
	ratio := func(o client.Job) float64 {
		return took(o).Seconds() / float64(o.ExpectSec)
	}
	var past []client.Job
	for _, o := range jobs {
		if o.ID == j.ID || o.SessionID != j.SessionID || !o.Done() ||
			o.ExpectSec <= 0 || o.StartedAt == nil || o.FinishedAt == nil {
			continue
		}
		// A job that failed or was canceled early says nothing about how long
		// the work takes; one that was already over its time does.
		if o.State != "succeeded" && ratio(o) <= 1 {
			continue
		}
		past = append(past, o)
	}
	if len(past) == 0 {
		return ""
	}
	slices.SortFunc(past, func(a, b client.Job) int { return b.FinishedAt.Compare(*a.FinishedAt) })
	past = past[:min(len(past), historyJobs)]

	lines := make([]string, len(past))
	ratios := make([]float64, len(past))
	over := 0
	for i, o := range past {
		lines[i] = fmt.Sprintf("%s/%s", formatRuntime(took(o)), formatExpect(o.ExpectSec))
		ratios[i] = ratio(o)
		if ratios[i] > overrunSlack {
			over++
		}
	}
	out := fmt.Sprintf("Your recent %s jobs, took/expected (newest first): %s\n", j.Resource, strings.Join(lines, ", "))
	// "Often" is at least two, and more than half.
	if over < 2 || over*2 <= len(past) {
		return out
	}
	slices.Sort(ratios)
	median := (ratios[(len(ratios)-1)/2] + ratios[len(ratios)/2]) / 2
	if j.ExpectSec <= 0 {
		return out + fmt.Sprintf("They often overrun: typically %.1fx the expected time.\n", median)
	}
	better := time.Duration(float64(j.ExpectSec) * median * float64(time.Second))
	better = (better + time.Minute - 1).Truncate(time.Minute)
	return out + fmt.Sprintf("They often overrun: for a job like this one, --expect %s is nearer than %s.\n",
		formatExpect(int(better/time.Second)), formatExpect(j.ExpectSec))
}
