package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
)

func serverCmd() *cobra.Command {
	var serverURL string
	parent := &cobra.Command{
		Use:   "server",
		Short: "Deploy, roll back, or inspect the live kanban server",
		Long: `Deploy, roll back, or inspect the live kanban server.

"kanban server deploy" asks the running server to build a new binary from
master (web UI embedded), smoke-test it on a spare loopback port, swap it
atomically into place (keeping the previous binary as .prev), and restart.
Only the user or a board director may call deploy or rollback; worker
sessions are rejected with 403.`,
	}
	addServerFlag(parent, &serverURL)

	var (
		deployDryRun bool
		deployRef    string
		deployJSON   bool
	)
	deployCmd := &cobra.Command{
		Use:   "deploy",
		Short: "Build, smoke-test, swap, and restart the live server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runServerDeploy(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), client.ServerDeployArgs{
				DryRun: deployDryRun,
				Ref:    deployRef,
			}, deployJSON)
		},
	}
	deployCmd.Flags().BoolVar(&deployDryRun, "dry-run", false, "Build and smoke-test without swapping the binary or restarting")
	deployCmd.Flags().StringVar(&deployRef, "ref", "", "Git ref to build from (default: master)")
	deployCmd.Flags().BoolVar(&deployJSON, "json", false, "Print the raw JSON response")

	var rollbackJSON bool
	rollbackCmd := &cobra.Command{
		Use:   "rollback",
		Short: "Restore the previous server binary (.prev) and restart",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runServerRollback(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), rollbackJSON)
		},
	}
	rollbackCmd.Flags().BoolVar(&rollbackJSON, "json", false, "Print the raw JSON response")

	var versionJSON bool
	versionCmd := &cobra.Command{
		Use:   "version",
		Short: "Show the live server's deployed commit and binary path",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runServerVersion(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), versionJSON)
		},
	}
	versionCmd.Flags().BoolVar(&versionJSON, "json", false, "Print the raw JSON response")

	parent.AddCommand(deployCmd, rollbackCmd, versionCmd)
	return parent
}

func runServerDeploy(ctx context.Context, serverURL string, w io.Writer, args client.ServerDeployArgs, asJSON bool) error {
	res, err := client.New(serverURL, nil).ServerDeploy(ctx, args)
	if err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	}
	oldLabel := res.OldShort
	if oldLabel == "" {
		oldLabel = "unknown"
	}
	if res.DryRun {
		fmt.Fprintf(w, "Dry run succeeded: %s -> %s (ref %s, target %s)\n", oldLabel, res.NewShort, res.Ref, res.BinPath)
		return nil
	}
	fmt.Fprintf(w, "Deployed %s -> %s (ref %s, bin %s)\n", oldLabel, res.NewShort, res.Ref, res.BinPath)
	if res.PrevPath != "" {
		fmt.Fprintf(w, "Previous binary saved at %s\n", res.PrevPath)
	}
	if res.Restarting {
		fmt.Fprintln(w, "Server is restarting.")
	}
	return nil
}

func runServerRollback(ctx context.Context, serverURL string, w io.Writer, asJSON bool) error {
	res, err := client.New(serverURL, nil).ServerRollback(ctx)
	if err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	}
	oldLabel := res.OldShort
	if oldLabel == "" {
		oldLabel = "unknown"
	}
	newLabel := res.NewShort
	if newLabel == "" {
		newLabel = "previous"
	}
	fmt.Fprintf(w, "Rolled back %s -> %s (bin %s)\n", oldLabel, newLabel, res.BinPath)
	if res.Restarting {
		fmt.Fprintln(w, "Server is restarting.")
	}
	return nil
}

func runServerVersion(ctx context.Context, serverURL string, w io.Writer, asJSON bool) error {
	res, err := client.New(serverURL, nil).ServerVersion(ctx)
	if err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	}
	fmt.Fprintf(w, "version: %s\n", res.Version)
	if res.Commit != "" {
		fmt.Fprintf(w, "commit:  %s\n", res.Commit)
	}
	if res.PreviousCommit != "" {
		fmt.Fprintf(w, "prev:    %s\n", res.PreviousCommit)
	}
	if res.DeployedAt != "" {
		by := res.DeployedBy
		if by == "" {
			by = "unknown"
		}
		action := res.Action
		if action == "" {
			action = "deploy"
		}
		fmt.Fprintf(w, "last:    %s at %s by %s\n", action, res.DeployedAt, by)
	}
	if res.BinPath != "" {
		fmt.Fprintf(w, "binary:  %s (rollback available: %t)\n", res.BinPath, res.HasPrev)
	}
	if res.AgentsBinDir != "" {
		fmt.Fprintf(w, "agents:  %s\n", res.AgentsBinDir)
	} else if len(res.Harnesses) > 0 {
		fmt.Fprintln(w, "agents:  (PATH)")
	}
	for _, h := range res.Harnesses {
		switch {
		case h.Error != "" && h.Binary != "":
			fmt.Fprintf(w, "  %-9s %s (%s)\n", h.ID+":", h.Binary, h.Error)
		case h.Error != "":
			fmt.Fprintf(w, "  %-9s missing (%s)\n", h.ID+":", h.Error)
		case h.Version != "":
			fmt.Fprintf(w, "  %-9s %s (%s)\n", h.ID+":", h.Version, h.Binary)
		default:
			fmt.Fprintf(w, "  %-9s %s\n", h.ID+":", h.Binary)
		}
	}
	return nil
}
