package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/testenv"
)

func TestDecisionCLIWithLocalKevProtocol(t *testing.T) {
	server := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			State     string                     `json:"state"`
			Questions map[string]json.RawMessage `json:"questions"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/systemone" {
			t.Error("unexpected decision request method or path")
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var response string
		switch {
		case strings.Contains(req.State, "already removed"):
			// An invalid wake probability should be unscored and fail open.
			response = `{"answers":{"triage":{"type":"choice","choice":"batch as low-signal noise","confidence":1}}}`
		case req.Questions["triage"] != nil:
			response = `{"answers":{"triage":{"type":"choice","choice":"wake the SRE agent","confidence":0.7,"probabilities":{"wake the SRE agent":0.7,"batch as low-signal noise":0.3}}}}`
		case req.Questions["review_depth"] != nil && req.Questions["attention_urgency"] != nil:
			response = `{"answers":{"review_depth":{"type":"choice","choice":"full read","confidence":1,"probabilities":{"skim the diff":0,"full read":1,"full read plus rerun checks":0}},"attention_urgency":{"type":"noul","noul":0.7}}}`
		default:
			t.Error("missing decision questions")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, response)
	}))
	defer server.Close()

	var out bytes.Buffer
	err := run(t.Context(), []string{"-endpoint", server.URL + "/v1/systemone", "-model", "protocol-test", "-thresholds", ".7"}, &out, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "incomplete eval") {
		t.Fatalf("want incomplete eval error, got %v", err)
	}
	assertReport(t, out.String(),
		"SRE error pre-triage (positive = wake): n=10 (positive=5 negative=5), scored=9, unscored=1",
		`unscored "stopped-worktree": request or response error`,
		"0.7 (scored only) 9 5 4 0 0 55.6% 100.0%",
		"0.7 (fail open) 10 5 5 0 0 50.0% 100.0%",
		"Finished-work review depth (scored only, n=10): exact accuracy 20.0%",
	)
}

func TestDecisionCLIRequiresIsolatedEndpoint(t *testing.T) {
	if err := run(t.Context(), []string{"-model", "test"}, io.Discard, io.Discard); err == nil {
		t.Fatal("ran without an explicit endpoint")
	}
	for _, endpoint := range []string{"http://127.0.0.1:7474/v1/systemone", "http://192.0.2.1:8085/v1/systemone"} {
		err := run(t.Context(), []string{"-model", "test", "-endpoint", endpoint}, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "loopback IP") {
			t.Fatalf("did not reject disallowed endpoint before dialing: %v", err)
		}
	}
}
