package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/jmelahman/kanban/cmd/server"
	"github.com/jmelahman/kanban/internal/lfs"
	"github.com/jmelahman/kanban/internal/sshsig"
)

func main() {
	// Kanban is its own gpg.ssh.program when [git] sign_commits is on, and git
	// execs that program directly (no shell) with ssh-keygen's arguments, so
	// there is no room for a subcommand name: a leading -Y is the signal.
	// Cobra would reject it as an unknown flag anyway.
	if len(os.Args) > 1 && os.Args[1] == "-Y" {
		os.Exit(sshsig.Main(os.Args[1:]))
	}
	if len(os.Args) > 1 && os.Args[1] == lfs.Command {
		os.Exit(lfs.Main())
	}
	lfs.Install()

	if err := server.Root().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		// Commands that mirror another process's result (`kanban job wait`)
		// carry its exit code.
		var coded interface{ ExitCode() int }
		if errors.As(err, &coded) {
			os.Exit(coded.ExitCode())
		}
		os.Exit(1)
	}
}
