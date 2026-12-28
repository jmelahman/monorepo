package systemone

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jmelahman/kanban/internal/testenv"
)

func TestKevAskMatchesHandlerShape(t *testing.T) {
	var got struct {
		State     string                     `json:"state"`
		Questions map[string]json.RawMessage `json:"questions"`
	}
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/systemone" {
			t.Errorf("request = %s %s; want POST /v1/systemone", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		// Shape from kev-go/serve.go: model, rounded per-question answers,
		// usage, latency_ms.
		_, _ = w.Write([]byte(`{
			"model": "kev-latest",
			"answers": {
				"triage": {
					"type": "choice",
					"choice": "wake the SRE agent",
					"confidence": 0.8333,
					"probabilities": {
						"wake the SRE agent": 0.8,
						"batch as low-signal noise": 0.2
					}
				},
				"urgent": {"type": "noul", "noul": 0.25},
				"sev": {
					"type": "score",
					"score": 1.2,
					"legend": {"0": "minor", "1": "major"},
					"probabilities": {"0": 0.3, "1": 0.7},
					"confidence": 0.5
				}
			},
			"usage": {"input_tokens": 12, "output_tokens": 8},
			"latency_ms": 1.0
		}`))
	}))
	defer srv.Close()

	client := newKev(srv.URL+"/v1/systemone", &http.Client{Timeout: time.Second})
	res, err := client.Ask(context.Background(), "boom in boundary", []Question{
		{
			ID:           "triage",
			Type:         KindChoice,
			Instructions: "Should an SRE agent be woken now?",
			Options: []Option{
				{Label: "wake the SRE agent", Description: "wake now"},
				{Label: "batch as low-signal noise"},
			},
		},
		{ID: "urgent", Type: KindNoul, Instructions: "Is it urgent?", True: "outage", False: "noise"},
		{
			ID:           "sev",
			Type:         KindScore,
			Instructions: "How severe?",
			Options:      []Option{{Label: "minor"}, {Description: "major"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "boom in boundary" {
		t.Errorf("state = %q", got.State)
	}
	choice := got.Questions["triage"]
	if !strings.Contains(string(choice), `"type":"choice"`) ||
		!strings.Contains(string(choice), `"criteria":{"wake the SRE agent":"wake now","batch as low-signal noise":null}`) {
		t.Errorf("choice request = %s", choice)
	}
	if noul := string(got.Questions["urgent"]); !strings.Contains(noul, `"criteria":{"true":"outage","false":"noise"}`) {
		t.Errorf("noul request = %s", noul)
	}
	if sev := string(got.Questions["sev"]); !strings.Contains(sev, `"criteria":["minor","major"]`) {
		t.Errorf("score request = %s", sev)
	}

	triage := res["triage"]
	if triage.Type != KindChoice || triage.Choice != "wake the SRE agent" {
		t.Errorf("triage = %+v", triage)
	}
	if p := triage.Probabilities["wake the SRE agent"]; p != 0.8 {
		t.Errorf("wake probability = %v; want 0.8", p)
	}
	if p := triage.Probabilities["batch as low-signal noise"]; p != 0.2 {
		t.Errorf("batch probability = %v; want 0.2", p)
	}
	if res["urgent"].Noul != 0.25 || res["urgent"].Probabilities["true"] != 0.25 || res["urgent"].Probabilities["false"] != 0.75 {
		t.Errorf("urgent = %+v", res["urgent"])
	}
	if res["sev"].Score != 1.2 || res["sev"].Probabilities["1"] != 0.7 {
		t.Errorf("sev = %+v", res["sev"])
	}
}

func TestKevTruncatesLongState(t *testing.T) {
	var got struct {
		State string `json:"state"`
	}
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"model":"kev-latest","answers":{"q":{"type":"noul","noul":0.1}},"usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer srv.Close()

	long := strings.Repeat("é", MaxStateBytes)
	client := newKev(srv.URL, &http.Client{Timeout: time.Second})
	if _, err := client.Ask(context.Background(), long, []Question{{ID: "q", Type: KindNoul, Instructions: "?"}}); err != nil {
		t.Fatal(err)
	}
	if len(got.State) > MaxStateBytes {
		t.Fatalf("sent state is %d bytes; cap is %d", len(got.State), MaxStateBytes)
	}
	if !utf8.ValidString(got.State) {
		t.Fatal("truncated state is not valid UTF-8")
	}
	if !strings.HasSuffix(got.State, "[truncated]") {
		t.Errorf("truncated state missing marker: %q", got.State)
	}
}

func TestClefAskRequestAndWrappedResponse(t *testing.T) {
	t.Setenv("KANBAN_CLEF_TOKEN", "secret-token")
	var got struct {
		Model     string                     `json:"model"`
		State     string                     `json:"state"`
		Questions map[string]json.RawMessage `json:"questions"`
	}
	var gotAuth, gotPath string
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		// Cloudflare's REST surface wraps model output in result.
		_, _ = w.Write([]byte(`{"success":true,"result":{
			"model":"clef-flash",
			"answers":{"triage":{"type":"choice","choice":"batch as low-signal noise","confidence":0.9,
				"probabilities":{"wake the SRE agent":0.1,"batch as low-signal noise":0.9}}},
			"usage":{"input_tokens":20,"output_tokens":0}
		},"errors":[],"messages":[]}`))
	}))
	defer srv.Close()

	client := newClef(srv.URL, "acct-123", "clef-flash", &http.Client{Timeout: time.Second})
	res, err := client.Ask(context.Background(), "state text", []Question{{
		ID:           "triage",
		Type:         KindChoice,
		Instructions: "Wake?",
		Options:      []Option{{Label: "wake the SRE agent"}, {Label: "batch as low-signal noise"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/accounts/acct-123/ai/run/@cf/cloudflare/clef-flash" {
		t.Errorf("path = %q", gotPath)
	}
	if gotAuth != "Bearer secret-token" {
		t.Errorf("Authorization header = %q", gotAuth)
	}
	if got.Model != "clef-flash" || got.State != "state text" {
		t.Errorf("request model/state = %q %q", got.Model, got.State)
	}
	if p := res["triage"].Probabilities["batch as low-signal noise"]; p != 0.9 {
		t.Errorf("noise probability = %v; want 0.9", p)
	}
}

func TestClefDefaultsAndRequiresToken(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"model":"clef","answers":{"q":{"type":"noul","noul":0.1}},"usage":{"input_tokens":1,"output_tokens":0}}`))
	}))
	defer srv.Close()

	t.Setenv("KANBAN_CLEF_TOKEN", "")
	client := newClef(srv.URL, "acct", "", &http.Client{Timeout: time.Second})
	if _, err := client.Ask(context.Background(), "x", []Question{{ID: "q", Type: KindNoul, Instructions: "?"}}); err == nil {
		t.Fatal("expected error when token is missing")
	}

	t.Setenv("KANBAN_CLEF_TOKEN", "tok")
	if _, err := client.Ask(context.Background(), "x", []Question{{ID: "q", Type: KindNoul, Instructions: "?"}}); err != nil {
		t.Fatalf("Ask with token: %v", err)
	}
}

func TestClefRejectsUnknownModel(t *testing.T) {
	t.Setenv("KANBAN_CLEF_TOKEN", "tok")
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request to %s", r.URL.Path)
	}))
	defer srv.Close()
	client := newClef(srv.URL, "acct", "../clef-other", &http.Client{Timeout: time.Second})
	if _, err := client.Ask(context.Background(), "x", []Question{{ID: "q", Type: KindNoul, Instructions: "?"}}); err == nil || !strings.Contains(err.Error(), "clef or clef-flash") {
		t.Fatalf("err = %v; want unknown model error", err)
	}
	if _, err := FromConfig("clef", "", "acct", "clef-other"); err == nil {
		t.Fatal("FromConfig should reject unknown clef model")
	}
}

func TestClefRequestErrorHidesAccountID(t *testing.T) {
	t.Setenv("KANBAN_CLEF_TOKEN", "secret-token")
	srv := testenv.NewServer(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	baseURL := srv.URL
	srv.Close()
	const accountID = "secret-account-id"
	client := newClef(baseURL, accountID, "clef", &http.Client{Timeout: time.Second})
	_, err := client.Ask(context.Background(), "x", []Question{{ID: "q", Type: KindNoul, Instructions: "?"}})
	if err == nil {
		t.Fatal("expected request error for closed server")
	}
	for _, secret := range []string{accountID, "secret-token", baseURL + "/accounts"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error leaked %q: %v", secret, err)
		}
	}
}

func TestErrorStatusFails(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"state exceeds 65536 tokens"}`, http.StatusUnprocessableEntity)
	}))
	defer srv.Close()

	client := newKev(srv.URL, &http.Client{Timeout: time.Second})
	if _, err := client.Ask(context.Background(), "x", []Question{{ID: "q", Type: KindNoul, Instructions: "?"}}); err == nil || !strings.Contains(err.Error(), "422") {
		t.Fatalf("err = %v; want HTTP 422", err)
	}
}

func TestFromConfigEmptyAndValidation(t *testing.T) {
	if a, err := FromConfig("", "", "", ""); a != nil || err != nil {
		t.Fatalf("empty backend = (%v, %v); want (nil, nil)", a, err)
	}
	if _, err := FromConfig("kev", "", "", ""); err == nil {
		t.Error("kev without endpoint should error")
	}
	if _, err := FromConfig("clef", "", "", ""); err == nil {
		t.Error("clef without account id should error")
	}
	if _, err := FromConfig("wat", "", "", ""); err == nil {
		t.Error("unknown backend should error")
	}
	kev, err := FromConfig("kev", "http://127.0.0.1:8085/v1/systemone", "", "")
	if err != nil {
		t.Fatalf("kev FromConfig: %v", err)
	}
	if src, ok := kev.(interface{ Source() string }); !ok || src.Source() != "kev" {
		t.Errorf("kev source = %v, %v; want kev", src, ok)
	}
	clef, err := FromConfig("clef", "", "acct", "clef-flash")
	if err != nil {
		t.Fatalf("clef FromConfig: %v", err)
	}
	if src, ok := clef.(interface{ Source() string }); !ok || src.Source() != "clef" {
		t.Errorf("clef source = %v, %v; want clef", src, ok)
	}
}

func TestDecodeAnswersRejectsMalformedValues(t *testing.T) {
	for _, tc := range []struct {
		kind Kind
		body string
	}{
		{KindNoul, `{"type":"choice","confidence":1,"choice":"a","probabilities":{"a":1,"b":0}}`},
		{KindNoul, `{"type":"noul"}`},
		{KindNoul, `{"type":"noul","noul":null}`},
		{KindNoul, `{"type":"noul","noul":1.1}`},
		{KindScore, `{"type":"score","probabilities":{"0":1,"1":0}}`},
		{KindChoice, `{"type":"choice","choice":"a","probabilities":{"a":1,"b":0}}`},
		{KindChoice, `{"type":"choice","choice":"a","confidence":1,"probabilities":{"a":1}}`},
		{KindChoice, `{"type":"choice","choice":"a","confidence":1,"probabilities":{"a":1,"b":null}}`},
		{KindChoice, `{"type":"choice","choice":"a","confidence":1,"probabilities":{"a":1.1,"b":-0.1}}`},
		{KindChoice, `{"type":"choice","choice":"a","confidence":1,"probabilities":{"a":0,"b":0}}`},
	} {
		q := Question{ID: "q", Type: tc.kind, Instructions: "?", Options: []Option{{Label: "a"}, {Label: "b"}}}
		expected, err := buildQuestions([]Question{q})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := decodeAnswers([]byte(`{"answers":{"q":`+tc.body+`}}`), expected); err == nil {
			t.Errorf("accepted %s for %s", tc.body, tc.kind)
		}
	}
}

func TestDecodeExplicitZeroNoul(t *testing.T) {
	res, _, err := decodeAnswers([]byte(`{"answers":{"q":{"type":"noul","noul":0}}}`), map[string]wireQuestion{"q": {Type: KindNoul}})
	if err != nil || res["q"].Probabilities["false"] != 1 {
		t.Fatalf("zero noul: %v, %v", res, err)
	}
}

func TestKevSerializesRequestsAndQueuedCallsKeepFullLimit(t *testing.T) {
	var inFlight, maxInFlight atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(60 * time.Millisecond)
		_, _ = w.Write([]byte(`{"model":"kev-4b","answers":{"q":{"type":"noul","noul":0.4}}}`))
	}))
	defer srv.Close()

	kev := NewKev(srv.URL)
	qs := []Question{{ID: "q", Type: KindNoul, Instructions: "?"}}
	// Per-call limit (100ms) > single request (60ms), but < two serialized
	// requests (120ms): the second call must not lose its limit while queued.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := ApplyCallTimeout(context.Background(), kev, 100*time.Millisecond)
			defer cancel()
			_, errs[i] = kev.Ask(ctx, "state", qs)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("call %d failed: %v", i, err)
		}
	}
	if got := maxInFlight.Load(); got != 1 {
		t.Fatalf("max concurrent requests to kev = %d; want 1", got)
	}
}

func TestKevPriorityGateServesInteractiveBeforeBackground(t *testing.T) {
	started := make(chan string, 3)
	releaseFirst := make(chan struct{})
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			State string `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		started <- req.State
		if req.State == "first" {
			<-releaseFirst
		}
		_, _ = w.Write([]byte(`{"model":"kev-4b","answers":{"q":{"type":"noul","noul":0.2}}}`))
	}))
	defer srv.Close()

	kev := NewKev(srv.URL)
	qs := []Question{{ID: "q", Type: KindNoul, Instructions: "?"}}
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); _, _ = kev.Ask(context.Background(), "first", qs) }()
	if got := <-started; got != "first" {
		t.Fatalf("first started = %q", got)
	}
	// Queue a background check-in, then an interactive notice.
	go func() { defer wg.Done(); _, _ = kev.Ask(WithBackground(context.Background()), "checkin", qs) }()
	time.Sleep(15 * time.Millisecond)
	go func() { defer wg.Done(); _, _ = kev.Ask(context.Background(), "notice", qs) }()
	time.Sleep(15 * time.Millisecond)

	close(releaseFirst)
	second := <-started
	third := <-started
	wg.Wait()
	if second != "notice" || third != "checkin" {
		t.Fatalf("order after first = [%q, %q]; want [notice, checkin]", second, third)
	}
}

func TestKevRefusedConnectionReturnsImmediately(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()

	kev := NewKev(url)
	start := time.Now()
	_, err := kev.Ask(context.Background(), "state", []Question{{ID: "q", Type: KindNoul, Instructions: "?"}})
	if err == nil {
		t.Fatal("expected error for closed server")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("refused connection took %v; want immediate failure", elapsed)
	}
}
