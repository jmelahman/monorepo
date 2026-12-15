//go:build !unix

package board

import "os"

// Without flock, writers on one machine aren't serialized across processes.
// The server only runs on Linux; this keeps the CLI building elsewhere.

func lockFile(*os.File) error { return nil }

func unlockFile(*os.File) {}
