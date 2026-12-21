package client

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInsightsWaitsForPreparingReport(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"Insights report is being prepared","status":"preparing"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	raw, err := New(srv.URL, nil).Insights(t.Context(), 24, 0)
	if err != nil || string(raw) != `{"ok":true}` || calls != 2 {
		t.Fatalf("Insights = %s, %v after %d calls", raw, err, calls)
	}
}
