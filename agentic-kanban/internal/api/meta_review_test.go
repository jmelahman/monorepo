package api

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/jmelahman/kanban/internal/sandbox"
)

func TestMetaReviewSandboxIDsUniqueAcrossConcurrentInvocations(t *testing.T) {
	const sessionID int64 = 42
	const n = 8
	type invocation struct {
		specKey   string
		sandboxID string
	}
	got := make([]invocation, n)
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			var key string
			sb, err := newMetaReviewSandbox(sessionID, func(k string) (sandbox.Spec, error) {
				key = k
				return sandbox.Spec{Direct: true, StateHome: "/state/" + k}, nil
			})
			if err != nil {
				errs[i] = err
				return
			}
			got[i] = invocation{specKey: key, sandboxID: sb.ID}
		}(i)
	}
	close(start)
	wg.Wait()
	seen := make(map[string]bool, n)
	prefix := fmt.Sprintf("meta-review-%d-", sessionID)
	for i, inv := range got {
		if errs[i] != nil {
			t.Fatalf("invocation %d: %v", i, errs[i])
		}
		if inv.specKey != inv.sandboxID {
			t.Errorf("invocation %d: spec key %q != sandbox ID %q", i, inv.specKey, inv.sandboxID)
		}
		if !strings.HasPrefix(inv.sandboxID, prefix) {
			t.Errorf("invocation %d: sandbox ID = %q; want prefix %q", i, inv.sandboxID, prefix)
		}
		if seen[inv.sandboxID] {
			t.Fatalf("duplicate sandbox ID %q for concurrent invocations", inv.sandboxID)
		}
		seen[inv.sandboxID] = true
	}
}
