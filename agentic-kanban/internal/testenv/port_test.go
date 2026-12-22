package testenv

import (
	"net/http"
	"testing"
)

func TestListenLoopbackAndServer(t *testing.T) {
	a := ListenLoopback(t)
	b := ListenLoopback(t)
	if a.Addr().String() == b.Addr().String() {
		t.Fatalf("two listeners got the same address %s", a.Addr())
	}
	srv := NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}
