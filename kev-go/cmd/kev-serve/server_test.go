package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const idleTimeout = time.Minute

type fakeLoader struct {
	loads   atomic.Int32
	closes  atomic.Int32
	entered chan struct{}
	finish  chan struct{}
}

func (f *fakeLoader) load() (model, error) {
	return &fakeModel{loader: f, id: f.loads.Add(1)}, nil
}

type fakeModel struct {
	loader *fakeLoader
	id     int32
	closed atomic.Bool
}

func (m *fakeModel) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if m.loader.entered != nil {
			m.loader.entered <- struct{}{}
			<-m.loader.finish
		}
		if m.closed.Load() {
			http.Error(w, "model already closed", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(strconv.FormatInt(int64(m.id), 10)))
	})
}

func (m *fakeModel) Close() {
	m.closed.Store(true)
	m.loader.closes.Add(1)
}

func post(h http.Handler) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/systemone", nil))
	return w
}

func checkModel(t *testing.T, w *httptest.ResponseRecorder, want string) {
	t.Helper()
	if w.Code != http.StatusOK || w.Body.String() != want {
		t.Fatalf("inference = %d %q, want 200 %q", w.Code, w.Body, want)
	}
}

func checkHealth(t *testing.T, h http.Handler, loaded bool) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	want := `{"loaded":` + strconv.FormatBool(loaded) + "}"
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != want {
		t.Fatalf("health = %d %q, want 200 %s", w.Code, w.Body, want)
	}
}

func TestServerUnloadsWhenIdleAndReloads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeLoader{}
		h := newServer(idleTimeout, f.load)
		checkHealth(t, h, false)
		if n := f.loads.Load(); n != 0 {
			t.Fatalf("health triggered %d loads", n)
		}
		checkModel(t, post(h), "1")

		time.Sleep(idleTimeout / 2)
		checkHealth(t, h, true)
		time.Sleep(idleTimeout/2 + time.Nanosecond)
		synctest.Wait()
		checkHealth(t, h, false)
		if n := f.closes.Load(); n != 1 {
			t.Fatalf("idle timeout closed %d models, want 1", n)
		}
		checkModel(t, post(h), "2")
		checkHealth(t, h, true)
		time.Sleep(idleTimeout)
		synctest.Wait()
		if n := f.closes.Load(); n != 2 {
			t.Fatalf("second idle timeout closed %d models in total, want 2", n)
		}
	})
}

func TestServerStaysLoadedUntilLastRequestFinishes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeLoader{entered: make(chan struct{}), finish: make(chan struct{})}
		defer close(f.finish)
		h := newServer(idleTimeout, f.load)
		done := make(chan *httptest.ResponseRecorder, 2)
		go func() { done <- post(h) }()
		<-f.entered
		f.finish <- struct{}{}
		checkModel(t, <-done, "1")

		// Start overlapping requests while an idle timer is pending.
		time.Sleep(idleTimeout / 2)
		for range 2 {
			go func() { done <- post(h) }()
			<-f.entered
		}
		time.Sleep(2 * idleTimeout)
		synctest.Wait()
		checkHealth(t, h, true)
		f.finish <- struct{}{}
		checkModel(t, <-done, "1")

		// Finishing only one request must not start the idle countdown.
		time.Sleep(2 * idleTimeout)
		synctest.Wait()
		if n := f.closes.Load(); n != 0 {
			t.Fatalf("closed %d models with a request in flight", n)
		}
		f.finish <- struct{}{}
		checkModel(t, <-done, "1")

		time.Sleep(idleTimeout - time.Nanosecond)
		checkHealth(t, h, true)
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		checkHealth(t, h, false)
		if n := f.closes.Load(); n != 1 {
			t.Fatalf("closed %d models after both requests finished, want 1", n)
		}
	})
}

func TestServerZeroIdleTimeoutKeepsModelLoaded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeLoader{}
		h := newServer(0, f.load)
		checkModel(t, post(h), "1")
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		checkHealth(t, h, true)
		checkModel(t, post(h), "1")
		if n := f.closes.Load(); n != 0 {
			t.Fatalf("disabled idle timeout closed %d models", n)
		}
	})
}
