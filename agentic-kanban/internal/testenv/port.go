package testenv

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
)

// Test ports are chosen below Linux's default ephemeral range (32768+) so an
// OS-assigned listener, such as deploy's smoke-test child, cannot land on one.
const (
	firstTestPort = 20000
	testPortCount = 12000
)

var nextTestPort atomic.Uint64

// reserveLoopback finds a free loopback port, takes an exclusive cross-process
// lock for it before binding, and returns either the bound listener or just
// the locked address. The lock is held until the test ends, even after a
// listener for that port is closed, so a server restart can reclaim the same
// port while every other test listener skips it. Lock files stay in a fixed
// directory because parallel shells can have different $TMPDIRs.
func reserveLoopback(t testing.TB, keepListener bool) (net.Listener, string) {
	t.Helper()
	lockDir := filepath.Join("/tmp", fmt.Sprintf("kanban-test-ports-%d", os.Getuid()))
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		t.Fatalf("make port lock dir: %v", err)
	}
	seed := uint64(os.Getpid())*2654435761 + nextTestPort.Add(1)*40503
	for offset := range testPortCount {
		port := firstTestPort + int((seed+uint64(offset))%testPortCount)
		lockPath := filepath.Join(lockDir, fmt.Sprintf("port-%d.lock", port))
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("open port lock %s: %v", lockPath, err)
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			_ = f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				continue
			}
			t.Fatalf("lock test port %d: %v", port, err)
		}
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			_ = f.Close()
			continue
		}
		releaseLock := func() {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			_ = f.Close()
		}
		if keepListener {
			t.Cleanup(func() {
				_ = ln.Close()
				releaseLock()
			})
			return ln, addr
		}
		_ = ln.Close()
		t.Cleanup(releaseLock)
		return nil, addr
	}
	t.Fatalf("no free loopback port in %d-%d", firstTestPort, firstTestPort+testPortCount-1)
	return nil, ""
}

// ListenLoopback returns an unstarted-free TCP listener on 127.0.0.1 whose
// port is locked for the rest of the test.
func ListenLoopback(t testing.TB) net.Listener {
	t.Helper()
	ln, _ := reserveLoopback(t, true)
	return ln
}

// StartServer starts an httptest.Server on an already locked listener and
// closes it before the test ends.
func StartServer(t testing.TB, ln net.Listener, h http.Handler) *httptest.Server {
	t.Helper()
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: h}}
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// NewServer is httptest.NewServer on a locked loopback port.
func NewServer(t testing.TB, h http.Handler) *httptest.Server {
	t.Helper()
	return StartServer(t, ListenLoopback(t), h)
}

// ReserveLoopbackAddr returns a locked 127.0.0.1:port address for a server
// started separately. The lock stays held until the test ends, so restarts
// can reuse the address.
func ReserveLoopbackAddr(t testing.TB) string {
	t.Helper()
	_, addr := reserveLoopback(t, false)
	return addr
}
