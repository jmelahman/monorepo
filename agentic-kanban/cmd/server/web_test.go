package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jmelahman/kanban/internal/session"
)

// newProxiedBackend starts a stand-in kanban backend and a `kanban web`
// handler in front of it, returning the front's base URL.
func newProxiedBackend(t *testing.T, backend http.Handler) *url.URL {
	t.Helper()
	back := httptest.NewServer(backend)
	t.Cleanup(back.Close)
	target, err := parseBackendURL(back.URL)
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(newWebHandler(target))
	t.Cleanup(front.Close)
	u, err := url.Parse(front.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestWebProxiesAPI(t *testing.T) {
	var gotHost, gotBody, gotForwardedFor string
	front := newProxiedBackend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/boards" || r.URL.RawQuery != "x=1" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		gotHost, gotBody, gotForwardedFor = r.Host, string(b), r.Header.Get("X-Forwarded-For")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":7}`)
	}))

	req, _ := http.NewRequest(http.MethodPost, front.String()+"/api/boards?x=1", strings.NewReader(`{"name":"b"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", "10.9.9.9")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated || string(body) != `{"id":7}` {
		t.Fatalf("got %d %q, want 201 and the backend's body", resp.StatusCode, body)
	}
	if gotBody != `{"name":"b"}` {
		t.Fatalf("backend saw body %q", gotBody)
	}
	if gotForwardedFor != "127.0.0.1" {
		t.Fatalf("backend saw X-Forwarded-For %q, want only the address the proxy saw", gotForwardedFor)
	}
	if gotHost != front.Host {
		t.Fatalf("backend saw Host %q, want the browser-facing %q", gotHost, front.Host)
	}
}

func TestWebDoesNotProxyOtherPaths(t *testing.T) {
	front := newProxiedBackend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("backend received %s, which should be served locally", r.URL.Path)
	}))
	for _, path := range []string{"/", "/metrics", "/prometheus/api/v1/query", "/apiary"} {
		resp, err := http.Get(front.String() + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
}

func TestWebReportsUnreachableBackend(t *testing.T) {
	back := httptest.NewServer(http.NotFoundHandler())
	target, _ := parseBackendURL(back.URL)
	back.Close()
	front := httptest.NewServer(newWebHandler(target))
	defer front.Close()

	resp, err := http.Get(front.URL + "/api/boards")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("got %d, want 502", resp.StatusCode)
	}
}

// A streamed chunk must reach the client while the response is still open; a
// buffering proxy would only deliver it once the backend hangs up.
func TestWebStreamsWithoutBuffering(t *testing.T) {
	for _, contentType := range []string{"text/event-stream", "text/plain"} {
		t.Run(contentType, func(t *testing.T) {
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			front := newProxiedBackend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", contentType)
				_, _ = io.WriteString(w, "data: first\n\n")
				_ = http.NewResponseController(w).Flush()
				select {
				case <-release:
				case <-r.Context().Done():
				}
			}))

			resp, err := http.Get(front.String() + "/api/events")
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()

			line := make(chan string, 1)
			go func() {
				s, _ := bufio.NewReader(resp.Body).ReadString('\n')
				line <- s
			}()
			select {
			case got := <-line:
				if got != "data: first\n" {
					t.Fatalf("got %q", got)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("chunk was not delivered while the stream was open")
			}
		})
	}
}

// The backend guards its PTY WebSockets with session.CheckSameOrigin. Through
// the proxy the browser's Origin names the front server, so the upgrade only
// passes if the proxy forwards the browser's Host.
// See REGRESSIONS.md: "Proxying `/ws` must preserve `Host`".
func TestWebProxiesPTYWebSocket(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: session.CheckSameOrigin}
	front := newProxiedBackend(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			mt, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if err := conn.WriteMessage(mt, append([]byte("echo:"), msg...)); err != nil {
				return
			}
		}
	}))
	wsURL := fmt.Sprintf("ws://%s/ws/sessions/1/pty", front.Host)

	conn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {front.String()}})
	if err != nil {
		t.Fatalf("same-origin upgrade through the proxy failed: %v", err)
	}
	defer conn.Close()
	if err := conn.WriteMessage(websocket.TextMessage, []byte("ls")); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil || string(msg) != "echo:ls" {
		t.Fatalf("got %q, %v", msg, err)
	}

	// The proxy must not turn a cross-site page into a same-origin one.
	_, resp, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {"http://evil.example"}})
	if err == nil {
		t.Fatal("cross-origin upgrade was accepted")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin upgrade: got %v, want 403", resp)
	}
}

func TestParseBackendURL(t *testing.T) {
	for _, bad := range []string{"", "devbox:7474", "localhost", "ftp://devbox", "http://"} {
		if _, err := parseBackendURL(bad); err == nil {
			t.Errorf("parseBackendURL(%q) accepted", bad)
		}
	}
	if _, err := parseBackendURL("https://devbox.tailnet.ts.net"); err != nil {
		t.Errorf("https URL rejected: %v", err)
	}
}

// Proxied WebSockets must survive beyond any shortened read timeout. The web
// server deliberately has no ReadTimeout because ReverseProxy doesn't clear
// the hijacked connection's deadline; setting the package var to 200ms makes
// a regression that re-adds it fail after the sleep.
func TestWebProxiedWebSocketSurvivesReadTimeout(t *testing.T) {
	old := readTimeout
	readTimeout = 200 * time.Millisecond
	t.Cleanup(func() { readTimeout = old })

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			mt, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if err := conn.WriteMessage(mt, append([]byte("echo:"), msg...)); err != nil {
				return
			}
		}
	}))
	t.Cleanup(backend.Close)
	target, err := parseBackendURL(backend.URL)
	if err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	srv := newWebServer(addr, target, context.Background())
	if srv.ReadTimeout != 0 {
		t.Fatalf("kanban web server has ReadTimeout %v, want 0", srv.ReadTimeout)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	wsURL := fmt.Sprintf("ws://%s/ws/sessions/1/pty", addr)
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {"http://" + addr}})
	if err != nil {
		t.Fatalf("dial proxied websocket: %v (resp %v)", err, resp)
	}
	defer conn.Close()

	time.Sleep(3 * readTimeout)
	if err := conn.WriteMessage(websocket.TextMessage, []byte("after-timeout")); err != nil {
		t.Fatalf("write after timeout: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read after timeout: %v", err)
	}
	if string(msg) != "echo:after-timeout" {
		t.Fatalf("got %q, want echo:after-timeout", msg)
	}
}

// Open SSE streams and activity long-polls only end when their request
// context is cancelled. Serve must cancel the BaseContext before Shutdown,
// or Shutdown waits out its 10s timeout.
func TestServeShutdownCancelsOpenStreams(t *testing.T) {
	baseCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()

	started := make(chan struct{})
	stream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: ready\ndata: {}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(started)
		<-r.Context().Done()
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	srv := newServeHTTPServer(addr, stream, nil, baseCtx)
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	resp, err := http.Get("http://" + addr + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-started

	cancelRequests()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Shutdown(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Shutdown with open stream: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Shutdown blocked on an open stream after BaseContext cancellation")
	}
}

// A terminal-style WebSocket through the real serve handler stack (including
// the status recorder and gzip writer hijack delegates) must also survive a
// shortened ReadTimeout: gorilla clears the hijacked conn's deadline.
func TestServeWebSocketSurvivesReadTimeout(t *testing.T) {
	old := readTimeout
	readTimeout = 200 * time.Millisecond
	t.Cleanup(func() { readTimeout = old })

	upgrader := websocket.Upgrader{CheckOrigin: session.CheckSameOrigin}
	echo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			mt, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if err := conn.WriteMessage(mt, append([]byte("echo:"), msg...)); err != nil {
				return
			}
		}
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	srv := newServeHTTPServer(addr, logRequests(compressResponses(echo)), nil, context.Background())
	if srv.ReadTimeout != readTimeout {
		t.Fatalf("serve server ReadTimeout = %v, want %v", srv.ReadTimeout, readTimeout)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	wsURL := fmt.Sprintf("ws://%s/ws/sessions/1/pty", addr)
	hdr := http.Header{
		"Origin":          {"http://" + addr},
		"Accept-Encoding": {"gzip"},
	}
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err != nil {
		t.Fatalf("dial websocket: %v (resp %v)", err, resp)
	}
	defer conn.Close()

	time.Sleep(3 * readTimeout)
	if err := conn.WriteMessage(websocket.TextMessage, []byte("after-timeout")); err != nil {
		t.Fatalf("write after timeout: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read after timeout: %v", err)
	}
	if string(msg) != "echo:after-timeout" {
		t.Fatalf("got %q, want echo:after-timeout", msg)
	}
}
