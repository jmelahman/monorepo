// Package main implements the fixed-task worker-routing evaluation runner.
//
// It has three subcommands:
//
//	plan   print the fixed task set and attempt plan (never starts a model)
//	run    print the plan by default; only --execute --confirm-paid starts agents
//	report summarise recorded results and write an anonymised blind-review bundle
//	review record elapsed blind-review time against one blind item
//
// No command in this package touches the live kanban server, its service or
// its data directory. Starting paid attempts is always an explicit command the
// director runs; the planning and test paths never call a model.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out, stderr io.Writer) error {
	if len(args) == 0 {
		return usageError(errors.New("expected a subcommand: plan, run, report or review"))
	}
	switch args[0] {
	case "plan":
		fs := flag.NewFlagSet("plan", flag.ContinueOnError)
		fs.SetOutput(stderr)
		tasksDir := fs.String("tasks", defaultTasksDir, "embedded task directory")
		var jsonOut bool
		fs.BoolVar(&jsonOut, "json", false, "print the plan as JSON")
		dry := fs.Bool("dry-run", true, "print the plan without starting anything (always true for plan)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		_ = dry
		tasks, err := loadTasks(*tasksDir)
		if err != nil {
			return err
		}
		plan := buildPlan(tasks)
		if jsonOut {
			return writeJSON(out, plan)
		}
		return renderPlan(out, plan)

	case "run":
		fs := flag.NewFlagSet("run", flag.ContinueOnError)
		fs.SetOutput(stderr)
		tasksDir := fs.String("tasks", defaultTasksDir, "embedded task directory")
		outDir := fs.String("out", defaultOutDir, "directory for worktrees, results and blind-review artifacts")
		taskFilter := fs.String("task", "", "run only one task id")
		routeFilter := fs.String("route", "", "run only one route id")
		execute := fs.Bool("execute", false, "start real agent attempts (requires --confirm-paid)")
		confirmPaid := fs.Bool("confirm-paid", false, "confirm paid model calls are approved for this run")
		dryRun := fs.Bool("dry-run", false, "print the plan and exit without starting anything")
		keep := fs.Bool("keep-worktrees", false, "keep attempt worktrees after recording results")
		timeout := fs.Duration("timeout", 30*time.Minute, "per-attempt agent timeout")
		checkTimeout := fs.Duration("check-timeout", 10*time.Minute, "per-check timeout")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		tasks, err := loadTasks(*tasksDir)
		if err != nil {
			return err
		}
		if *taskFilter != "" {
			tasks = filterTasks(tasks, func(t Task) bool { return t.ID == *taskFilter })
			if len(tasks) == 0 {
				return fmt.Errorf("unknown task %q", *taskFilter)
			}
		}
		plan := buildPlan(tasks)
		if *routeFilter != "" {
			if !planHasRoute(plan, *routeFilter) {
				return fmt.Errorf("unknown route %q", *routeFilter)
			}
			plan.FilterRoute(*routeFilter)
		}
		if *dryRun || !*execute {
			if *execute && !*confirmPaid {
				return errors.New("--execute starts real paid model attempts; also pass --confirm-paid")
			}
			return renderPlan(out, plan)
		}
		if !*confirmPaid {
			return errors.New("refusing to start paid model attempts without --confirm-paid")
		}
		if *outDir == "" {
			return errors.New("--out is required when executing")
		}
		opts := RunOptions{
			OutDir:        *outDir,
			KeepWorktrees: *keep,
			Timeout:       *timeout,
			CheckTimeout:  *checkTimeout,
			ConfirmPaid:   *confirmPaid,
			RouteFilter:   *routeFilter,
			TasksDir:      *tasksDir,
		}
		return executePlan(ctx, plan, opts, out)
	case "report":
		fs := flag.NewFlagSet("report", flag.ContinueOnError)
		fs.SetOutput(stderr)
		resultsPath := fs.String("results", filepath.Join(defaultOutDir, "results.json"), "recorded results.json")
		blindDir := fs.String("blind-out", "", "write an anonymised blind-review bundle here")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		results, err := loadResults(*resultsPath)
		if err != nil {
			return err
		}
		if *blindDir != "" {
			if err := writeBlindBundle(*blindDir, results); err != nil {
				return err
			}
		}
		return renderReport(out, results)
	case "review":
		fs := flag.NewFlagSet("review", flag.ContinueOnError)
		fs.SetOutput(stderr)
		resultsPath := fs.String("results", filepath.Join(defaultOutDir, "results.json"), "recorded results.json")
		blindID := fs.String("blind-id", "", "blind item id being reviewed (keeps review blind)")
		duration := fs.Duration("duration", 0, "elapsed time spent reviewing the blind item")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *blindID == "" {
			return errors.New("--blind-id is required")
		}
		if *duration <= 0 {
			return errors.New("--duration must be positive")
		}
		results, err := loadResults(*resultsPath)
		if err != nil {
			return err
		}
		found := false
		for i := range results.Attempts {
			if results.Attempts[i].BlindID == *blindID {
				results.Attempts[i].ReviewDurationMS = duration.Milliseconds()
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("unknown blind id %q", *blindID)
		}
		if err := saveResults(*resultsPath, results); err != nil {
			return err
		}
		fmt.Fprintf(out, "recorded review time %s for %s\n", *duration, *blindID)
		return nil
	default:
		return usageError(fmt.Errorf("unknown subcommand %q (use plan, run, report or review)", args[0]))
	}
}

func usageError(err error) error {
	return fmt.Errorf("%w\nusage: go run ./evals/routing <plan|run|report|review> [flags]", err)
}

func filterTasks(tasks []Task, keep func(Task) bool) []Task {
	var out []Task
	for _, t := range tasks {
		if keep(t) {
			out = append(out, t)
		}
	}
	return out
}
