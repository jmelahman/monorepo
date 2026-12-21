package api

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

// insightsReports builds numbered reports for a cache test. Each build waits
// for takes, so a test in a synctest bubble decides what happens during it.
type insightsReports struct {
	builds int
	takes  time.Duration
	err    error
}

func (r *insightsReports) load(ctx context.Context) ([]byte, error) {
	r.builds++
	body := []byte{'0' + byte(r.builds)}
	select {
	case <-time.After(r.takes):
		return body, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func wantReport(t *testing.T, c *insightsCache, r *insightsReports, want string) {
	t.Helper()
	got, err := c.get(t.Context(), insightsKey{hours: 24}, time.Second, r.load)
	if err != nil || string(got) != want {
		t.Fatalf("report = %q, %v, want %q", got, err, want)
	}
}

func TestInsightsCacheClientLeavingKeepsBuild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c insightsCache
		r := &insightsReports{takes: 30 * time.Second}
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if _, err := c.get(ctx, insightsKey{hours: 24}, time.Second, r.load); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("abandoned request = %v", err)
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		wantReport(t, &c, r, "1")
		if r.builds != 1 {
			t.Fatalf("report was built %d times, want the abandoned build reused", r.builds)
		}
	})
}

func TestInsightsCacheFirstReportIsPreparing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c insightsCache
		r := &insightsReports{takes: 4500 * time.Millisecond}
		start := time.Now()
		for range 2 {
			if _, err := c.get(t.Context(), insightsKey{hours: 24}, 2*time.Second, r.load); !errors.Is(err, errInsightsPreparing) {
				t.Fatalf("first request = %v, want preparing", err)
			}
		}
		if waited := time.Since(start); waited != 4*time.Second {
			t.Fatalf("two requests waited %v, want 2s each", waited)
		}
		wantReport(t, &c, r, "1")
		if r.builds != 1 {
			t.Fatalf("report was built %d times, want 1 shared build", r.builds)
		}
	})
}

func TestInsightsCacheServesStaleReportAfterEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c insightsCache
		r := &insightsReports{}
		wantReport(t, &c, r, "1")

		r.takes = 30 * time.Second
		c.invalidate()
		start := time.Now()
		wantReport(t, &c, r, "1")
		wantReport(t, &c, r, "1")
		if waited := time.Since(start); waited != 0 {
			t.Fatalf("stale report took %v, want it at once", waited)
		}
		// An edit during the rebuild: its report is served, then replaced.
		synctest.Wait()
		c.invalidate()
		time.Sleep(30 * time.Second)
		synctest.Wait()
		wantReport(t, &c, r, "2")
		time.Sleep(30 * time.Second)
		synctest.Wait()
		wantReport(t, &c, r, "3")
		if r.builds != 3 {
			t.Fatalf("report was built %d times, want 3", r.builds)
		}
	})
}

func TestInsightsCacheExpiresAndDoesNotSlide(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c insightsCache
		r := &insightsReports{}
		wantReport(t, &c, r, "1")
		time.Sleep(insightsCacheTTL - time.Second)
		wantReport(t, &c, r, "1")
		synctest.Wait()
		if r.builds != 1 {
			t.Fatal("cache hit rebuilt the report")
		}
		time.Sleep(time.Second)
		wantReport(t, &c, r, "1")
		synctest.Wait()
		wantReport(t, &c, r, "2")
	})
}

func TestInsightsCacheKeepsReportWhenRebuildFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c insightsCache
		r := &insightsReports{}
		wantReport(t, &c, r, "1")
		r.err = errors.New("boom")
		c.invalidate()
		wantReport(t, &c, r, "1")
		synctest.Wait()
		wantReport(t, &c, r, "1")
		synctest.Wait()
		r.err = nil
		wantReport(t, &c, r, "1")
		synctest.Wait()
		wantReport(t, &c, r, "4")

		// A deleted board takes its last report with it.
		r.err = db.ErrNotFound
		c.invalidate()
		wantReport(t, &c, r, "4")
		synctest.Wait()
		if _, err := c.get(t.Context(), insightsKey{hours: 24}, time.Second, r.load); !errors.Is(err, db.ErrNotFound) {
			t.Fatalf("deleted board = %v, want not found", err)
		}
	})
}

func TestInsightsCacheReportsFirstBuildFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c insightsCache
		r := &insightsReports{takes: 5 * time.Second, err: errors.New("boom")}
		get := func() error {
			_, err := c.get(t.Context(), insightsKey{hours: 24}, time.Second, r.load)
			return err
		}
		if err := get(); !errors.Is(err, errInsightsPreparing) {
			t.Fatalf("first request = %v, want preparing", err)
		}
		time.Sleep(10 * time.Second)
		if err := get(); !errors.Is(err, r.err) {
			t.Fatalf("request after a failed build = %v, want its error", err)
		}
		r.err, r.takes = nil, 0
		wantReport(t, &c, r, "2")

		_, err := c.get(t.Context(), insightsKey{hours: 1}, time.Second, func(context.Context) ([]byte, error) { panic("boom") })
		if err == nil {
			t.Fatal("a panicking build returned no error")
		}
	})
}

func TestInsightsCacheStopsBuildsWithServer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		c := insightsCache{ctx: ctx}
		r := &insightsReports{takes: time.Hour}
		if _, err := c.get(t.Context(), insightsKey{hours: 24}, time.Second, r.load); !errors.Is(err, errInsightsPreparing) {
			t.Fatal(err)
		}
		cancel()
		synctest.Wait() // the bubble fails if the build outlives this
		if c.entries[insightsKey{hours: 24}].build != nil {
			t.Fatal("build kept running after the server stopped")
		}
	})
}
