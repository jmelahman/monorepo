package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/jobs"
)

// jobWaitTimeoutExitCode is EX_TEMPFAIL (75), distinct from a failed job (its
// own code, often 1), a job that timed out (124), and a canceled job (130).
const jobWaitTimeoutExitCode = 75

type jobWaitTimeoutError struct {
	id      int64
	job     *client.Job
	timeout time.Duration
	err     error
}

func (e jobWaitTimeoutError) Error() string {
	// Omit the inner request error so its "?timeout=240: context deadline
	// exceeded" text isn't misread as a 4-minute limit; Unwrap keeps errors.Is.
	if e.job != nil {
		return fmt.Sprintf("job %d is still %s after waiting %s (--timeout); the job was not canceled", e.id, describeJobState(*e.job), e.timeout)
	}
	return fmt.Sprintf("wait for job %d ended after %s (--timeout); the job was not canceled", e.id, e.timeout)
}

func (e jobWaitTimeoutError) Unwrap() error { return e.err }
func (e jobWaitTimeoutError) ExitCode() int { return jobWaitTimeoutExitCode }

// jobExitError carries a finished job's exit code out of `job wait` and `job
// submit --wait`, so the CLI exits with it.
type jobExitError struct {
	code int
	job  client.Job
}

func (e jobExitError) Error() string {
	if e.job.Error != "" {
		return fmt.Sprintf("job %d %s: %s", e.job.ID, e.job.State, e.job.Error)
	}
	return fmt.Sprintf("job %d %s", e.job.ID, e.job.State)
}

// ExitCode is the code the CLI exits with.
func (e jobExitError) ExitCode() int { return e.code }

// submitCommand preserves a single shell script verbatim. For argv, quote
// every word so the runner's sh -c won't parse nested scripts or expand data.
func submitCommand(args []string) string {
	if len(args) == 1 {
		return args[0]
	}
	words := make([]string, len(args))
	for i, arg := range args {
		words[i] = harness.ShellQuote(arg)
	}
	return strings.Join(words, " ")
}

func jobCmd() *cobra.Command {
	var serverURL string
	parent := &cobra.Command{
		Use:   "job",
		Short: "Queue and watch long-running jobs",
		Long: `Queue and watch long-running jobs: builds, renders, test suites.

A job runs a shell command in a copy of a session's sandbox. Jobs that name the
same --resource run one at a time, so agents can share one editor or GPU
without colliding. A queued job may start ahead of earlier ones that expect at
least 3 times as long as its --expect, and one with --expect <= 10m also ahead
of any that expect over 10m or state nothing. Equal jobs keep their order.
Each queued job is passed at most twice, and never once it has waited 60m; a
running job is never interrupted. The director or the user can move a queued
job to the front with "job first". Every job has a time limit; --stall flags a
job whose log stops growing, without stopping it.

Inside a session, --session defaults to $KANBAN_SESSION_ID and the server to
$KANBAN_API_URL.`,
	}
	addServerFlag(parent, &serverURL)
	cl := func(cmd *cobra.Command) *client.Client { return client.New(resolveURL(cmd, serverURL), nil) }

	var (
		sub       client.SubmitJobArgs
		timeout   time.Duration
		stall     time.Duration
		expect    time.Duration
		subWait   bool
		subJSON   bool
		sessionID int64
	)
	submit := &cobra.Command{
		Use:   "submit [flags] -- <command>...",
		Short: "Queue a job",
		Long:  "Queue a job. After --, pass one shell script or a command and its literal arguments.",
		Example: `  kanban job submit --resource unreal --timeout 40m --stall 8m \
    --artifact 'out/stills/*.png' -- nix run --offline .#vv -- python3 scripts/oc.py build-level`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			workerID := os.Getenv("KANBAN_SESSION_ID")
			switch {
			case sessionID != 0:
			case workerID != "":
				id, err := parseInt64(workerID, "$KANBAN_SESSION_ID")
				if err != nil {
					return err
				}
				sessionID = id
			default:
				// A director has a board but no session: its jobs run at
				// the board's checkout.
				id, err := envBoard(sub.BoardID)
				if err != nil {
					return errors.New("--session or --board is required outside a session")
				}
				sub.BoardID = id
			}
			sub.SessionID = sessionID
			sub.Command = submitCommand(args)
			sub.TimeoutSec = int(timeout / time.Second)
			sub.StallSec = int(stall / time.Second)
			if expect < 0 {
				return errors.New("--expect must not be negative")
			}
			sub.ExpectSec = int(expect.Round(time.Second) / time.Second)
			c := cl(cmd)
			j, err := c.SubmitJob(cmd.Context(), sub)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			printRunHistory(cmd.Context(), c, j, cmd.ErrOrStderr())
			if !subWait {
				if subJSON {
					return printJob(out, j)
				}
				fmt.Fprintf(out, "job %d %s\n", j.ID, describeJobState(j))
				if workerID != "" {
					fmt.Fprintf(out, "Next: kanban job wait %d  (don't end your turn while it runs)\n", j.ID)
				}
				return nil
			}
			if !subJSON {
				fmt.Fprintf(cmd.ErrOrStderr(), "job %d %s\n", j.ID, describeJobState(j))
			}
			return waitJob(cmd.Context(), c, j.ID, out, !subJSON, subJSON)
		},
	}
	f := submit.Flags()
	f.Int64Var(&sessionID, "session", 0, "Session whose sandbox the job runs in (default $KANBAN_SESSION_ID)")
	f.Int64Var(&sub.BoardID, "board", 0, "Without a session, run at this board's checkout in its director's sandbox (default $KANBAN_BOARD_ID)")
	f.StringVar(&sub.Name, "name", "", "Short name for the job")
	f.StringVar(&sub.Resource, "resource", "", "Resource the job holds while it runs, e.g. unreal")
	f.StringVar(&sub.Dir, "dir", "", "Directory to run in, relative to the workspace (default the workspace)")
	f.StringArrayVar(&sub.Env, "env", nil, "KEY=VALUE to set for the job (repeatable)")
	f.DurationVar(&timeout, "timeout", time.Hour, "Stop the job after this long (at most 24h)")
	f.DurationVar(&stall, "stall", 0, "Flag the job as stalled when its log doesn't grow for this long")
	f.DurationVar(&expect, "expect", 0, "Expected runtime (e.g. 5m). The job may start ahead of queued ones expecting 3x as long, and if at most 10m also ahead of any over 10m or unstated; each is passed at most twice, and not after waiting 60m")
	f.StringArrayVar(&sub.Artifacts, "artifact", nil, "Glob of files the job makes, relative to its directory (repeatable)")
	f.BoolVar(&subWait, "wait", false, "Wait for the job, stream its log and exit with its exit code")
	f.BoolVar(&subJSON, "json", false, "Print the job as JSON")

	var (
		lsAll, lsJSON bool
		ls            client.ListJobsArgs
	)
	list := &cobra.Command{
		Use:   "list",
		Short: "List jobs (running, queued in start order, then finished newest first)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ls.Active = !lsAll
			if ls.BoardID == 0 {
				ls.BoardID, _ = envBoard(0)
			}
			jobs, err := cl(cmd).ListJobs(cmd.Context(), ls)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if lsJSON {
				return writeJSONOut(out, jobs)
			}
			tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tSTATE\tRESOURCE\tEXPECT\tLEFT\tTICKET\tAGE\tNAME")
			now := time.Now()
			for _, j := range jobs {
				fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%d\t%s\t%s\n", j.ID, describeJobState(j), dash(j.Resource),
					formatExpect(j.ExpectSec), formatTimeLeft(j, now), j.TicketID, time.Since(j.CreatedAt).Round(time.Second), jobLabel(j))
			}
			return tw.Flush()
		},
	}
	list.Flags().BoolVarP(&lsAll, "all", "a", false, "Include finished jobs")
	list.Flags().BoolVar(&lsJSON, "json", false, "Print JSON")
	list.Flags().Int64Var(&ls.BoardID, "board", 0, "Only this board's jobs (default $KANBAN_BOARD_ID)")
	list.Flags().Int64Var(&ls.TicketID, "ticket", 0, "Only this ticket's jobs")
	list.Flags().StringVar(&ls.Resource, "resource", "", "Only jobs on this resource")
	list.Flags().IntVar(&ls.Limit, "limit", 50, "At most this many jobs")

	show := &cobra.Command{
		Use:   "show <id>",
		Short: "Print a job as JSON",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseInt64(args[0], "job id")
			if err != nil {
				return err
			}
			j, err := cl(cmd).GetJob(cmd.Context(), id)
			if err != nil {
				return err
			}
			return printJob(cmd.OutOrStdout(), j)
		},
	}

	var follow bool
	logCmd := &cobra.Command{
		Use:   "log <id>",
		Short: "Print a job's log",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseInt64(args[0], "job id")
			if err != nil {
				return err
			}
			return streamJobLog(cmd.Context(), cl(cmd), id, cmd.OutOrStdout(), follow)
		},
	}
	logCmd.Flags().BoolVarP(&follow, "follow", "f", false, "Keep printing until the job ends")

	var (
		waitLog     bool
		waitJSON    bool
		waitTimeout time.Duration
	)
	wait := &cobra.Command{
		Use:   "wait <id>",
		Short: "Wait for a job to end and exit with its exit code",
		Long: `Wait for a job to end and exit with its exit code: 0 when it succeeded,
its own code when it failed, 124 when it timed out, 130 when it was canceled,
and 75 when --timeout passes while the job is still queued or running.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseInt64(args[0], "job id")
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if waitTimeout < 0 {
				return errors.New("--timeout must not be negative")
			}
			if waitTimeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, waitTimeout)
				defer cancel()
			}
			c := cl(cmd)
			err = waitJob(ctx, c, id, cmd.OutOrStdout(), waitLog, waitJSON)
			if waitTimeout > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) && errors.Is(err, context.DeadlineExceeded) {
				var current *client.Job
				getCtx, getCancel := context.WithTimeout(context.WithoutCancel(cmd.Context()), 5*time.Second)
				if j, getErr := c.GetJob(getCtx, id); getErr == nil {
					if j.Done() {
						getCancel()
						return finishJob(j, cmd.OutOrStdout(), waitJSON)
					}
					current = &j
				}
				getCancel()
				return jobWaitTimeoutError{id: id, job: current, timeout: waitTimeout, err: err}
			}
			return err
		},
	}
	wait.Flags().DurationVar(&waitTimeout, "timeout", 0, "Limit how long to wait without canceling the job (0 waits indefinitely)")
	wait.Flags().BoolVar(&waitLog, "log", false, "Stream the job's log while waiting")
	wait.Flags().BoolVar(&waitJSON, "json", false, "Print the finished job as JSON")

	cancel := &cobra.Command{
		Use:   "cancel <id>",
		Short: "Stop a queued or running job",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseInt64(args[0], "job id")
			if err != nil {
				return err
			}
			j, err := cl(cmd).CancelJob(cmd.Context(), id)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "job %d %s\n", j.ID, describeJobState(j))
			return nil
		},
	}

	first := &cobra.Command{
		Use:   "first <id>",
		Short: "Move a queued job to the front of its resource's queue",
		Long: `Move a queued job to the front of its resource's queue.

It starts when the running job ends, which is never stopped or disturbed. No
job passes a moved job, and of two moved jobs the later move goes first.
Only the board's director or the user may do this: worker sessions are refused.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseInt64(args[0], "job id")
			if err != nil {
				return err
			}
			j, err := cl(cmd).MoveJobFirst(cmd.Context(), id)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "job %d %s\n", j.ID, describeJobState(j))
			return nil
		},
	}

	var holdPID int
	hold := &cobra.Command{
		Use:   "hold <resource>",
		Short: "Keep a resource for yourself while a process runs",
		Long: `Keep a resource for yourself, for example while you play a game on the GPU
that "unreal" jobs use. While the process runs, no job starts on the resource,
and a running one is frozen until the process ends. Frozen time doesn't count
toward the job's time limit, stall watch or expected time.

The hold belongs to --pid, by default the shell that runs this command, and
ends with it, also after a crash or a server restart. "kanban job release" ends
it by hand. Only the user may hold: sessions and jobs are refused.`,
		Example: `  kanban job hold unreal --pid $$   # in a launch script
  kanban job release unreal`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cl(cmd).HoldResource(cmd.Context(), args[0], holdPID, jobs.ProcStartTime(holdPID)); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "holding %s while process %d runs\n", args[0], holdPID)
			return nil
		},
	}
	hold.Flags().IntVar(&holdPID, "pid", os.Getppid(), "Process the hold belongs to")

	release := &cobra.Command{
		Use:   "release <resource>",
		Short: "End every hold on a resource",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := cl(cmd).ReleaseHold(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "released %d hold(s) on %s\n", n, args[0])
			return nil
		},
	}

	parent.AddCommand(submit, list, show, logCmd, wait, cancel, first, hold, release)
	return parent
}

// waitJob waits for a job, optionally streaming its log, prints the result
// and returns jobExitError when it didn't succeed.
func waitJob(ctx context.Context, c *client.Client, id int64, out io.Writer, withLog, asJSON bool) error {
	var (
		j   client.Job
		err error
	)
	if withLog {
		if err = streamJobLog(ctx, c, id, out, true); err != nil {
			return err
		}
	}
	j, err = c.WaitJob(ctx, id)
	if err != nil {
		return err
	}
	return finishJob(j, out, asJSON)
}

func finishJob(j client.Job, out io.Writer, asJSON bool) error {
	if asJSON {
		if err := printJob(out, j); err != nil {
			return err
		}
	}
	if code := jobExitCode(j); code != 0 {
		return jobExitError{code: code, job: j}
	}
	if !asJSON {
		fmt.Fprintf(out, "job %d %s\n", j.ID, describeJobState(j))
		for _, o := range j.Outputs {
			fmt.Fprintln(out, o)
		}
	}
	return nil
}

// streamJobLog prints the log; with follow, until the job ends.
func streamJobLog(ctx context.Context, c *client.Client, id int64, out io.Writer, follow bool) error {
	read := c.JobLog
	if follow {
		read = c.FollowJobLog
	}
	var offset int64
	for {
		next, state, err := read(ctx, id, offset, out)
		if err != nil {
			return err
		}
		done := state != "queued" && state != "running"
		if !follow || (done && next == offset) {
			return nil
		}
		if next == offset {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
		offset = next
	}
}

func jobExitCode(j client.Job) int {
	switch j.State {
	case "succeeded":
		return 0
	case "timed_out":
		return 124
	case "canceled":
		return 130
	}
	if j.ExitCode != nil && *j.ExitCode != 0 {
		return *j.ExitCode
	}
	return 1
}

func describeJobState(j client.Job) string {
	var notes []string
	if j.MovedBy != "" {
		notes = append(notes, "moved to front by "+j.MovedBy)
	}
	switch j.State {
	case "queued":
		if j.Position > 0 {
			notes = append(notes, strconv.Itoa(j.Position)+" ahead")
		}
		if j.PassedCount > 0 {
			notes = append(notes, fmt.Sprintf("passed %dx", j.PassedCount))
		}
		if j.WaitReason != "" {
			notes = append(notes, j.WaitReason)
		}
	case "running":
		if j.FrozenAt != nil {
			notes = append(notes, "frozen", j.WaitReason)
		}
		if j.Stalled {
			notes = append(notes, "stalled")
		}
		if j.OverranEstimate {
			notes = append(notes, "over estimate")
		}
	case "failed":
		if j.OOMKilled {
			notes = append(notes, "killed by kernel: out of memory")
		}
		if j.OverranEstimate {
			notes = append(notes, "over estimate")
		}
		if j.ExitCode != nil {
			notes = append(notes, "exit "+strconv.Itoa(*j.ExitCode))
		}
	default:
		if j.OverranEstimate {
			notes = append(notes, "over estimate")
		}
	}
	if len(notes) > 0 {
		return j.State + " (" + strings.Join(notes, ", ") + ")"
	}
	return j.State
}

func formatExpect(sec int) string {
	if sec <= 0 {
		return "-"
	}
	d := time.Duration(sec) * time.Second
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return d.String()
}

// formatTimeLeft says how much of a running job's expected time is left, or
// how far past it the job is.
func formatTimeLeft(j client.Job, now time.Time) string {
	if j.State != "running" || j.StartedAt == nil || j.ExpectSec <= 0 {
		return "-"
	}
	ran := now.Sub(*j.StartedAt) - time.Duration(j.FrozenMS)*time.Millisecond
	if j.FrozenAt != nil {
		ran -= now.Sub(*j.FrozenAt)
	}
	left := time.Duration(j.ExpectSec)*time.Second - ran
	if left < 0 {
		return formatRuntime(-left) + " over"
	}
	return formatRuntime(left) + " left"
}

// formatRuntime prints d to the minute, or to the second under a minute.
func formatRuntime(d time.Duration) string {
	if d < time.Minute {
		return d.Round(time.Second).String()
	}
	return strings.TrimSuffix(d.Round(time.Minute).String(), "0s")
}

func jobLabel(j client.Job) string {
	if j.Name != "" {
		return j.Name
	}
	const width = 60
	if len(j.Command) > width {
		return j.Command[:width-1] + "…"
	}
	return j.Command
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func printJob(w io.Writer, j client.Job) error { return writeJSONOut(w, j) }

func writeJSONOut(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
