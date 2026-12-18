// Package perftest counts the work a handler does, for benchmarks that gate
// on it: SQL statements run against the "sqlite" driver and files opened
// under watched directories. It wraps the real edges from outside, so the
// code under test needs no seam. It is a test helper: import it only from
// _test.go files and the perf fixture.
package perftest

import (
	"fmt"
	"sync"
	"sync/atomic"

	"modernc.org/sqlite"
)

var (
	installOnce sync.Once
	queries     atomic.Int64
)

// Install starts counting statements on every connection the "sqlite" driver
// opens from now on. A connection opened before Install is not counted, so
// call it before db.Open. It is idempotent and cannot be undone: the count
// is process-wide, so benchmarks that read it must not run in parallel.
func Install() {
	installOnce.Do(func() {
		sqlite.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, _ string) error {
			reg, ok := conn.(sqlite.AuthorizerRegisterer)
			if !ok {
				return fmt.Errorf("perftest: sqlite conn %T cannot register an authorizer", conn)
			}
			return reg.RegisterAuthorizer(countStatement)
		})
	})
}

// countStatement is a SQLite authorizer: SQLite calls it for each action of
// each statement it compiles. A statement's top-level verb comes through
// once (a subselect adds one SELECT), so counting verbs counts statements.
// Actions run by a trigger or view carry its name and are not counted, nor
// are the per-column reads.
func countStatement(action sqlite.AuthorizerActionCode, _, _, _, triggerOrView string) sqlite.AuthorizerReturnCode {
	if triggerOrView == "" && statementVerbs[action] {
		queries.Add(1)
	}
	return sqlite.AuthorizerOK
}

// statementVerbs are the authorizer actions that start a statement.
var statementVerbs = map[sqlite.AuthorizerActionCode]bool{
	sqlite.AuthSelect: true, sqlite.AuthInsert: true, sqlite.AuthUpdate: true, sqlite.AuthDelete: true,
	sqlite.AuthTransaction: true, sqlite.AuthSavepoint: true, sqlite.AuthPragma: true,
}

// Queries is the number of statements compiled on counted connections so
// far. Take the difference across the code being measured.
func Queries() int64 { return queries.Load() }

// Counts is the work one call did, averaged over the measured calls.
type Counts struct {
	Queries float64
	Opens   float64
}

// Measure calls fn once to warm caches, then n more times, and returns what
// the n calls did per call. w may be nil, which leaves Opens at zero.
func Measure(w *FileWatch, n int, fn func()) (Counts, error) {
	if n <= 0 {
		n = 1
	}
	fn()
	if _, err := w.Drain(); err != nil {
		return Counts{}, err
	}
	q0 := Queries()
	var opens int64
	for range n {
		fn()
		// Drain after every call: inotify merges an event into an identical
		// unread one, so leaving events queued across calls would make the
		// count depend on how they interleave.
		o, err := w.Drain()
		if err != nil {
			return Counts{}, err
		}
		opens += o
	}
	return Counts{
		Queries: float64(Queries()-q0) / float64(n),
		Opens:   float64(opens) / float64(n),
	}, nil
}
