package session

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/jmelahman/kanban/internal/testenv"
)

func TestCheckSameOrigin(t *testing.T) {
	cases := []struct {
		name    string
		origin  string
		host    string
		allowed []string
		xfp     string
		tls     bool
		want    bool
	}{
		{"same host and port", "http://localhost:7474", "localhost:7474", nil, "", false, true},
		{"case-insensitive host", "http://LocalHost:7474", "localhost:7474", nil, "", false, true},
		{"https same host over tls", "https://localhost:7474", "localhost:7474", nil, "", true, true},
		{"https origin over plain http", "https://localhost:7474", "localhost:7474", nil, "", false, false},
		{"https origin behind tls proxy", "https://localhost:7474", "localhost:7474", nil, "https", false, true},
		{"configured host over tls proxy", "https://kanban.example.com", "kanban.example.com", []string{"kanban.example.com"}, "https", false, true},
		{"matching unconfigured host", "http://evil.example", "evil.example", nil, "", false, false},
		{"cross-origin attacker", "https://evil.com", "localhost:7474", nil, "", false, false},
		{"same hostname different port", "http://localhost:5173", "localhost:7474", nil, "", false, false},
		{"missing origin header", "", "localhost:7474", nil, "", false, false},
		{"malformed origin", "http://[bad", "localhost:7474", nil, "", false, false},
		{"origin with userinfo", "http://user@localhost:7474", "localhost:7474", nil, "", false, false},
		{"origin with path", "http://localhost:7474/x", "localhost:7474", nil, "", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			SetAllowedHosts(tc.allowed)
			t.Cleanup(func() { SetAllowedHosts(nil) })
			r := httptest.NewRequest(http.MethodGet, "/ws/sessions/1/shell", nil)
			r.Host = tc.host
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.xfp != "" {
				r.Header.Set("X-Forwarded-Proto", tc.xfp)
			}
			if tc.tls {
				r.TLS = &tls.ConnectionState{}
			}
			if got := CheckSameOrigin(r); got != tc.want {
				t.Fatalf("CheckSameOrigin(origin=%q host=%q allowed=%v xfp=%q tls=%v) = %v, want %v", tc.origin, tc.host, tc.allowed, tc.xfp, tc.tls, got, tc.want)
			}
		})
	}
}

func TestCheckSameOrigin_KeyedEnvAllowedHosts(t *testing.T) {
	t.Setenv("KANBAN_ALLOWED_HOSTS", "kanban.lan, other.example:8443")
	r := httptest.NewRequest(http.MethodGet, "/ws/sessions/1/pty", nil)
	r.Host = "kanban.lan:7474"
	r.Header.Set("Origin", "http://kanban.lan:7474")
	if !CheckSameOrigin(r) {
		t.Fatal("env-configured host rejected")
	}
	r.Host = "other.example:8443"
	r.Header.Set("Origin", "http://other.example:8443")
	if !CheckSameOrigin(r) {
		t.Fatal("env-configured host:port rejected")
	}
	r.Host = "other.example:7474"
	if CheckSameOrigin(r) {
		t.Fatal("host with wrong port accepted")
	}
}

func TestAllowedHost(t *testing.T) {
	SetAllowedHosts([]string{"kanban.example.com", "proxy.example:8443"})
	t.Cleanup(func() { SetAllowedHosts(nil) })
	for _, host := range []string{"localhost", "localhost:7474", "127.0.0.1:7474", "[::1]:7474", "kanban.example.com", "kanban.example.com:7474", "proxy.example:8443"} {
		if !AllowedHost(host) {
			t.Errorf("AllowedHost(%q) = false, want true", host)
		}
	}
	for _, host := range []string{"", "evil.example", "evil.example:7474", "proxy.example:7474", "localhost:bad", "127.0.0.1:99999"} {
		if AllowedHost(host) {
			t.Errorf("AllowedHost(%q) = true, want false", host)
		}
	}
}

// TestUpgrader_RejectsCrossOrigin exercises the package-level upgrader end to
// end: a real WebSocket handshake with Origin: https://evil.com must be
// rejected with 403 before the handler can touch the session container.
func TestUpgrader_RejectsCrossOrigin(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Mirror the production path: rely on the package upgrader to enforce origin.
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_ = conn.Close()
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	hdr := http.Header{}
	hdr.Set("Origin", "https://evil.com")

	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err == nil {
		_ = conn.Close()
		t.Fatalf("expected handshake to fail with cross-origin request")
	}
	if resp == nil {
		t.Fatalf("expected HTTP response on failed upgrade, got nil (err=%v)", err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("upgrade status = %d, want 403", resp.StatusCode)
	}
}

// TestUpgrader_RejectsSpoofedHost covers DNS rebinding: Origin and Host name
// the same attacker domain, so only the Host allowlist rejects it.
func TestUpgrader_RejectsSpoofedHost(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_ = conn.Close()
	}))
	defer srv.Close()

	u := strings.TrimPrefix(srv.URL, "http://")
	conn, err := net.Dial("tcp", u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = fmt.Fprintf(conn, "GET /ws/sessions/1/pty HTTP/1.1\r\nHost: evil.example\r\nOrigin: http://evil.example\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("upgrade status with spoofed Host = %d, want 403", resp.StatusCode)
	}
}

func TestUpgrader_AllowsSameOrigin(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_ = conn.Close()
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	hdr := http.Header{}
	hdr.Set("Origin", "http"+strings.TrimPrefix(srv.URL, "http"))

	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err != nil {
		t.Fatalf("same-origin upgrade failed: err=%v resp=%v", err, resp)
	}
	_ = conn.Close()
}
