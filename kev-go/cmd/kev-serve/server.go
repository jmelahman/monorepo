package main

import (
	"encoding/json"
	"log"
	"net/http"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

type model interface {
	Handler() http.Handler
	Close()
}

type server struct {
	load func() (model, error)
	idle time.Duration

	// Health must not wait for a load or start one.
	loaded atomic.Bool

	// mu serializes loads, unloading and changes to the active request count.
	mu      sync.Mutex
	current model
	handler http.Handler
	active  int
	timer   *time.Timer
}

func newServer(idle time.Duration, load func() (model, error)) http.Handler {
	s := &server{idle: idle, load: load}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /v1/systemone", s.systemOne)
	return mux
}

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Loaded bool `json:"loaded"`
	}{s.loaded.Load()})
}

func (s *server) systemOne(w http.ResponseWriter, r *http.Request) {
	h, err := s.acquire()
	if err != nil {
		http.Error(w, "model unavailable", http.StatusServiceUnavailable)
		return
	}
	defer s.release()
	h.ServeHTTP(w, r)
}

func (s *server) acquire() (http.Handler, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		start := time.Now()
		m, err := s.load()
		elapsed := time.Since(start)
		if err != nil {
			log.Printf("model load failed after %s: %v", elapsed, err)
			return nil, err
		}
		s.current, s.handler = m, m.Handler()
		s.loaded.Store(true)
		log.Printf("model loaded in %s", elapsed)
	}
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.active++
	return s.handler, nil
}

func (s *server) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active--
	if s.active != 0 || s.idle == 0 {
		return
	}

	since := time.Now()
	var timer *time.Timer
	timer = time.AfterFunc(s.idle, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		// Stop does not wait for a callback already started. Only the
		// current timer can unload; a new request invalidates it.
		if s.timer != timer {
			return
		}
		s.timer = nil
		start := time.Now()
		s.loaded.Store(false)
		s.current.Close()
		s.current, s.handler = nil, nil
		// Close releases checkpoint files; weights and caches are Go heap
		// objects. Return idle heap pages even if no more requests arrive.
		debug.FreeOSMemory()
		log.Printf("model unloaded in %s after %s idle", time.Since(start), start.Sub(since))
	})
	s.timer = timer
}
