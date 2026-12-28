// Package systemone talks to external decision models (a local kev-go server
// or Cloudflare's hosted clef) over HTTP. Neither model is loaded in-process.
//
// Callers treat every error as "no score" and keep their existing behavior:
// decision models are advisory and fail open.
package systemone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// DefaultTimeout bounds one decision-model request. The server never holds a
// notice beyond its configured timeout, and an answer or error releases it
// immediately.
const DefaultTimeout = 30 * time.Second

// MaxStateBytes caps the state text sent to a model. kev-go returns an
// OverflowError for states over its token limit, and error stacks can be long,
// so callers truncate before they get there.
const MaxStateBytes = 4096

// Kind is a System One question type.
type Kind string

const (
	KindNoul   Kind = "noul"
	KindChoice Kind = "choice"
	KindScore  Kind = "score"
)

// Option is one choice option or one score rubric level. For a choice, Label
// is the option key and Description optionally explains it. For a score, the
// level text is Description when set, otherwise Label.
type Option struct {
	Label       string
	Description string
}

// Question is one typed decision question. ID keys the answer in the result.
type Question struct {
	ID           string
	Type         Kind
	Instructions string
	// Options holds the choice criteria in order (2..255 for choice) or the
	// ordered score levels (2..10 for score).
	Options []Option
	// True and False optionally describe noul's two outcomes.
	True, False string
}

// Answer is the decoded answer to one question. Probabilities holds the
// probability per option label (choice), per level index ("0", "1", ...) for
// score, or "false"/"true" for noul.
type Answer struct {
	Type          Kind
	Choice        string
	Confidence    float64
	Score         float64
	Noul          float64
	Probabilities map[string]float64
}

// Result maps question IDs to their answers.
type Result map[string]Answer

// Asker is the common decision-model interface.
type Asker interface {
	Ask(ctx context.Context, state string, questions []Question) (Result, error)
}

// TruncateState cuts s to at most MaxStateBytes without splitting a UTF-8
// rune. A marker is appended when text was dropped.
func TruncateState(s string) string {
	if len(s) <= MaxStateBytes {
		return s
	}
	const marker = "\n[truncated]"
	cut := MaxStateBytes - len(marker)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], " \t\r\n") + marker
}

// FromConfig constructs the configured backend. An empty backend returns
// (nil, nil), meaning decision pre-triage is off.
func FromConfig(backend, endpoint, accountID, model string) (Asker, error) {
	switch strings.ToLower(strings.TrimSpace(backend)) {
	case "":
		return nil, nil //nolint:nilnil // no backend configured is intentional and valid
	case "kev":
		if strings.TrimSpace(endpoint) == "" {
			return nil, errors.New("decision.endpoint is required for the kev backend")
		}
		return NewKevWithModel(strings.TrimSpace(endpoint), strings.TrimSpace(model)), nil
	case "clef":
		if strings.TrimSpace(accountID) == "" {
			return nil, errors.New("decision.account_id is required for the clef backend")
		}
		model = strings.TrimSpace(model)
		if model == "" {
			model = "clef"
		}
		if !validClefModel(model) {
			return nil, fmt.Errorf("decision.model must be clef or clef-flash, got %q", model)
		}
		return NewClef(strings.TrimSpace(accountID), model), nil
	default:
		return nil, fmt.Errorf("unknown decision.backend %q (want kev or clef)", backend)
	}
}

// orderedChoice preserves choice criteria key order in JSON, because the
// model reads options in the order the request gives them.
type orderedChoice []Option

func (c orderedChoice) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, opt := range c {
		if i > 0 {
			b.WriteByte(',')
		}
		key, err := json.Marshal(opt.Label)
		if err != nil {
			return nil, err
		}
		b.Write(key)
		b.WriteByte(':')
		if opt.Description == "" {
			b.WriteString("null")
		} else {
			val, err := json.Marshal(opt.Description)
			if err != nil {
				return nil, err
			}
			b.Write(val)
		}
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

type noulCriteria struct {
	True  string `json:"true,omitempty"`
	False string `json:"false,omitempty"`
}

type wireQuestion struct {
	Type         Kind   `json:"type"`
	Instructions string `json:"instructions"`
	Criteria     any    `json:"criteria,omitempty"`
}

func buildQuestions(questions []Question) (map[string]wireQuestion, error) {
	if len(questions) == 0 {
		return nil, errors.New("at least one question is required")
	}
	out := make(map[string]wireQuestion, len(questions))
	for i, q := range questions {
		id := strings.TrimSpace(q.ID)
		if id == "" {
			return nil, fmt.Errorf("question %d has no id", i)
		}
		if _, dup := out[id]; dup {
			return nil, fmt.Errorf("duplicate question id %q", id)
		}
		if strings.TrimSpace(q.Instructions) == "" {
			return nil, fmt.Errorf("question %q has no instructions", id)
		}
		wq := wireQuestion{Type: q.Type, Instructions: q.Instructions}
		switch q.Type {
		case KindNoul:
			if q.True != "" || q.False != "" {
				wq.Criteria = noulCriteria{True: q.True, False: q.False}
			}
		case KindChoice:
			if len(q.Options) == 0 {
				return nil, fmt.Errorf("choice question %q has no options", id)
			}
			opts := make(orderedChoice, 0, len(q.Options))
			for _, opt := range q.Options {
				if strings.TrimSpace(opt.Label) == "" {
					return nil, fmt.Errorf("choice question %q has an empty option label", id)
				}
				opts = append(opts, opt)
			}
			wq.Criteria = opts
		case KindScore:
			if len(q.Options) == 0 {
				return nil, fmt.Errorf("score question %q has no levels", id)
			}
			levels := make([]string, 0, len(q.Options))
			for _, opt := range q.Options {
				level := opt.Description
				if level == "" {
					level = opt.Label
				}
				if strings.TrimSpace(level) == "" {
					return nil, fmt.Errorf("score question %q has an empty level", id)
				}
				levels = append(levels, level)
			}
			wq.Criteria = levels
		default:
			return nil, fmt.Errorf("question %q has unknown type %q", id, q.Type)
		}
		out[id] = wq
	}
	return out, nil
}

type wireAnswer struct {
	Type          Kind                `json:"type"`
	Noul          *float64            `json:"noul"`
	Choice        string              `json:"choice"`
	Confidence    *float64            `json:"confidence"`
	Score         *float64            `json:"score"`
	Probabilities map[string]*float64 `json:"probabilities"`
}

type wireResponse struct {
	Model   string                `json:"model"`
	Answers map[string]wireAnswer `json:"answers"`
}

func validProbability(p *float64) bool { return p != nil && *p >= 0 && *p <= 1 }

func decodeAnswers(body []byte, expected map[string]wireQuestion) (Result, string, error) {
	raw := body
	// Cloudflare's REST endpoint may wrap the model output in its standard
	// {success, result} envelope; accept either that or the direct schema.
	var envelope struct {
		Success *bool           `json:"success"`
		Result  json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err == nil && envelope.Success != nil {
		if !*envelope.Success {
			return nil, "", errors.New("decision endpoint reported success=false")
		}
		if len(envelope.Result) > 0 {
			raw = envelope.Result
		}
	}
	var resp wireResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, "", fmt.Errorf("decode decision response: %w", err)
	}
	out := make(Result, len(expected))
	for id, q := range expected {
		wa, ok := resp.Answers[id]
		if !ok {
			return nil, "", fmt.Errorf("decision response is missing answer %q", id)
		}
		if wa.Type != q.Type {
			return nil, "", fmt.Errorf("answer %q: expected %q, got %q", id, q.Type, wa.Type)
		}
		ans := Answer{Type: wa.Type, Choice: wa.Choice, Probabilities: map[string]float64{}}
		if wa.Confidence != nil {
			if !validProbability(wa.Confidence) {
				return nil, "", fmt.Errorf("answer %q: invalid confidence", id)
			}
			ans.Confidence = *wa.Confidence
		}
		switch q.Type {
		case KindNoul:
			if !validProbability(wa.Noul) {
				return nil, "", fmt.Errorf("answer %q: missing or invalid noul", id)
			}
			ans.Noul = *wa.Noul
			ans.Probabilities["true"] = ans.Noul
			ans.Probabilities["false"] = 1 - ans.Noul
		case KindChoice, KindScore:
			var labels []string
			switch criteria := q.Criteria.(type) {
			case orderedChoice:
				for _, opt := range criteria {
					labels = append(labels, opt.Label)
				}
				if wa.Confidence == nil || !slices.Contains(labels, wa.Choice) {
					return nil, "", fmt.Errorf("answer %q: missing confidence or invalid choice", id)
				}
			case []string:
				if wa.Score == nil {
					return nil, "", fmt.Errorf("answer %q: missing score", id)
				}
				ans.Score = *wa.Score
				for i := range criteria {
					labels = append(labels, strconv.Itoa(i))
				}
			}
			if len(labels) == 0 || len(wa.Probabilities) != len(labels) {
				return nil, "", fmt.Errorf("answer %q: unexpected probability keys", id)
			}
			var sum float64
			for _, label := range labels {
				p := wa.Probabilities[label]
				if !validProbability(p) {
					return nil, "", fmt.Errorf("answer %q: missing or invalid probability for %q", id, label)
				}
				ans.Probabilities[label] = *p
				sum += *p
			}
			// Allow for kev rounding each probability to four decimal places.
			if math.Abs(sum-1) > 0.00005*float64(len(labels))+1e-12 {
				return nil, "", fmt.Errorf("answer %q: probabilities do not sum to one", id)
			}
		default:
			return nil, "", fmt.Errorf("answer %q: unknown type %q", id, q.Type)
		}
		out[id] = ans
	}
	return out, strings.TrimSpace(resp.Model), nil
}

type callMetaKey struct{}

type callMeta struct {
	model string
}

func withCallMeta(ctx context.Context, m *callMeta) context.Context {
	return context.WithValue(ctx, callMetaKey{}, m)
}

func setCallMetaModel(ctx context.Context, model string) {
	if model == "" {
		return
	}
	if m, _ := ctx.Value(callMetaKey{}).(*callMeta); m != nil {
		m.model = model
	}
}

// IsTimeout reports whether a failed decision-model call timed out rather than
// failing for another reason (transport error, HTTP status, invalid answer).
func IsTimeout(err error, ctxErr error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctxErr, context.DeadlineExceeded) {
		return true
	}
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		return true
	}
	return false
}

func readLimited(r io.Reader) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, 1<<20))
}

func postJSON(ctx context.Context, client *http.Client, endpoint string, headers map[string]string, payload any, expected map[string]wireQuestion) (Result, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode decision request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return nil, errors.New("invalid decision endpoint")
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		// *url.Error embeds the full request URL. For clef that URL contains
		// the account id, which must never reach logs; report only the cause.
		if uerr, ok := errors.AsType[*url.Error](err); ok {
			err = uerr.Err
		}
		return nil, fmt.Errorf("decision request failed: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := readLimited(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read decision response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("decision endpoint returned HTTP %d", resp.StatusCode)
	}
	res, model, err := decodeAnswers(respBody, expected)
	if err != nil {
		return nil, err
	}
	setCallMetaModel(ctx, model)
	return res, nil
}

type callTimeoutKey struct{}
type backgroundKey struct{}

// WithCallTimeout attaches a per-call execution timeout to ctx. For queued
// single-request backends like Kev, the timer starts once the call acquires
// the backend slot so waiting in the queue does not eat its limit (any shorter
// deadline already on ctx still applies).
func WithCallTimeout(ctx context.Context, d time.Duration) context.Context {
	if d <= 0 {
		return ctx
	}
	return context.WithValue(ctx, callTimeoutKey{}, d)
}

func callTimeoutFromContext(ctx context.Context) time.Duration {
	if d, ok := ctx.Value(callTimeoutKey{}).(time.Duration); ok && d > 0 {
		return d
	}
	return 0
}

// WithBackground marks a decision call as background priority (such as a
// periodic check-in) so interactive notices and permission hints waiting on
// a single-request backend are served ahead of it.
func WithBackground(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundKey{}, true)
}

func isBackgroundContext(ctx context.Context) bool {
	bg, _ := ctx.Value(backgroundKey{}).(bool)
	return bg
}

// queuedAsker is implemented by single-request backends (Kev and Recorders
// wrapping Kev) that start per-call timeouts after acquiring their slot.
type queuedAsker interface {
	isQueuedAsker() bool
}

// ApplyCallTimeout prepares ctx for a call with execution limit d. For a
// queued backend (Kev), d is applied after acquiring the backend's slot so
// queued calls do not eat each other's limit; for non-queued backends (Clef
// or test doubles), d is applied immediately via context.WithTimeout.
func ApplyCallTimeout(ctx context.Context, asker Asker, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		d = DefaultTimeout
	}
	if q, ok := asker.(queuedAsker); ok && q.isQueuedAsker() {
		return WithCallTimeout(ctx, d), func() {}
	}
	return context.WithTimeout(ctx, d)
}

// priorityGate serializes requests to a single-request server (like kev-go or
// llama.cpp) while letting interactive callers run ahead of queued background
// callers (like periodic check-ins).
type priorityGate struct {
	mu          sync.Mutex
	busy        bool
	interactive []chan struct{}
	background  []chan struct{}
}

func (g *priorityGate) acquire(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	g.mu.Lock()
	if !g.busy {
		g.busy = true
		g.mu.Unlock()
		return nil
	}
	ch := make(chan struct{})
	bg := isBackgroundContext(ctx)
	if bg {
		g.background = append(g.background, ch)
	} else {
		g.interactive = append(g.interactive, ch)
	}
	g.mu.Unlock()

	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		g.mu.Lock()
		// Remove ch if still queued; if release already handed ownership to
		// us (closed ch), pass ownership on so the gate never deadlocks.
		removed := removeWaiter(&g.interactive, ch) || removeWaiter(&g.background, ch)
		if !removed {
			g.releaseLocked()
		}
		g.mu.Unlock()
		return ctx.Err()
	}
}

func (g *priorityGate) release() {
	g.mu.Lock()
	g.releaseLocked()
	g.mu.Unlock()
}

func (g *priorityGate) releaseLocked() {
	if len(g.interactive) > 0 {
		next := g.interactive[0]
		g.interactive = g.interactive[1:]
		close(next)
		return
	}
	if len(g.background) > 0 {
		next := g.background[0]
		g.background = g.background[1:]
		close(next)
		return
	}
	g.busy = false
}

func removeWaiter(q *[]chan struct{}, target chan struct{}) bool {
	for i, ch := range *q {
		if ch == target {
			*q = append((*q)[:i], (*q)[i+1:]...)
			return true
		}
	}
	return false
}

// Kev is a client for a server exposing kev-go's Model.Handler (POST
// /v1/systemone). Requests are serialized through gate because local kev
// serves one request at a time.
type Kev struct {
	endpoint string
	model    string
	client   *http.Client
	gate     *priorityGate

	mu            sync.RWMutex
	observedModel string
}

// Source names the configured backend for call-site notes.
func (k *Kev) Source() string { return "kev" }

func (k *Kev) isQueuedAsker() bool { return k != nil }

// Model names the configured model, or the last model reported by the server
// when none was configured.
func (k *Kev) Model() string {
	if k == nil {
		return ""
	}
	if k.model != "" {
		return k.model
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.observedModel
}

// NewKev returns a kev driver posting to endpoint (for example
// http://127.0.0.1:8085/v1/systemone).
func NewKev(endpoint string) *Kev {
	return NewKevWithModel(endpoint, "")
}

// NewKevWithModel returns a kev driver tagged with the configured model name.
func NewKevWithModel(endpoint, model string) *Kev {
	k := newKev(endpoint, &http.Client{})
	k.model = strings.TrimSpace(model)
	return k
}

// NewFixtureKev restricts offline fixture runs to a local kev endpoint. It
// never follows redirects or uses a proxy, and rejects the live kanban port.
func NewFixtureKev(endpoint string) (*Kev, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "/v1/systemone" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("judge endpoint must be a local HTTP /v1/systemone URL")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	port, portErr := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || !ip.IsLoopback() || portErr != nil || port == 0 || port == 7474 {
		return nil, errors.New("judge endpoint requires a loopback IP and an explicit port other than 7474")
	}
	return newKev(endpoint, &http.Client{
		Transport:     &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}), nil
}

func newKev(endpoint string, client *http.Client) *Kev {
	return &Kev{endpoint: strings.TrimSpace(endpoint), client: client, gate: &priorityGate{}}
}

type kevRequest struct {
	State     string                  `json:"state"`
	Questions map[string]wireQuestion `json:"questions"`
}

// Ask sends one System One request to the kev-go endpoint.
func (k *Kev) Ask(ctx context.Context, state string, questions []Question) (Result, error) {
	if k == nil || k.endpoint == "" {
		return nil, errors.New("kev decision endpoint is not configured")
	}
	qs, err := buildQuestions(questions)
	if err != nil {
		return nil, err
	}
	if k.gate != nil {
		if err := k.gate.acquire(ctx); err != nil {
			return nil, fmt.Errorf("decision request failed: %w", err)
		}
		defer k.gate.release()
	}
	reqCtx := ctx
	var cancel context.CancelFunc
	if d := callTimeoutFromContext(ctx); d > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	} else if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		reqCtx, cancel = context.WithTimeout(ctx, DefaultTimeout)
		defer cancel()
	}
	payload := kevRequest{State: PrepareState(state), Questions: qs}
	var meta callMeta
	res, err := postJSON(withCallMeta(reqCtx, &meta), k.client, k.endpoint, nil, payload, qs)
	if err == nil && meta.model != "" {
		if k.model == "" {
			k.mu.Lock()
			k.observedModel = meta.model
			k.mu.Unlock()
		}
		setCallMetaModel(ctx, meta.model)
	}
	return res, err
}

// Clef is a client for Cloudflare Workers AI's hosted clef model. The auth
// token is read from KANBAN_CLEF_TOKEN at request time and never logged.
type Clef struct {
	accountID string
	model     string
	baseURL   string
	client    *http.Client
}

// Source names the configured backend for call-site notes.
func (c *Clef) Source() string { return "clef" }

// Model names the hosted model (clef or clef-flash) for recorded calls.
func (c *Clef) Model() string { return c.model }

// NewClef returns a clef driver for accountID. An empty model defaults to
// "clef".
func NewClef(accountID, model string) *Clef {
	return newClef("https://api.cloudflare.com/client/v4", accountID, model, &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	})
}

func newClef(baseURL, accountID, model string, client *http.Client) *Clef {
	model = strings.TrimSpace(model)
	if model == "" {
		model = "clef"
	}
	return &Clef{
		accountID: strings.TrimSpace(accountID),
		model:     model,
		baseURL:   strings.TrimRight(baseURL, "/"),
		client:    client,
	}
}

type clefRequest struct {
	Model     string                  `json:"model"`
	State     string                  `json:"state"`
	Questions map[string]wireQuestion `json:"questions"`
	Images    []string                `json:"images,omitempty"`
}

func validClefModel(model string) bool {
	return model == "clef" || model == "clef-flash"
}

// Ask sends one request to Cloudflare's clef model.
func (c *Clef) Ask(ctx context.Context, state string, questions []Question) (Result, error) {
	return c.ask(ctx, state, questions, nil)
}

func (c *Clef) ask(ctx context.Context, state string, questions []Question, images []string) (Result, error) {
	if c == nil || c.accountID == "" {
		return nil, errors.New("clef decision account id is not configured")
	}
	if !validClefModel(c.model) {
		return nil, errors.New("clef decision model must be clef or clef-flash")
	}
	token := strings.TrimSpace(os.Getenv("KANBAN_CLEF_TOKEN"))
	if token == "" {
		return nil, errors.New("KANBAN_CLEF_TOKEN is not set")
	}
	qs, err := buildQuestions(questions)
	if err != nil {
		return nil, err
	}
	reqCtx := ctx
	var cancel context.CancelFunc
	if d := callTimeoutFromContext(ctx); d > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	} else if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		reqCtx, cancel = context.WithTimeout(ctx, DefaultTimeout)
		defer cancel()
	}
	endpoint := c.baseURL + "/accounts/" + url.PathEscape(c.accountID) +
		"/ai/run/@cf/cloudflare/" + url.PathEscape(c.model)
	payload := clefRequest{Model: c.model, State: PrepareState(state), Questions: qs, Images: images}
	return postJSON(reqCtx, c.client, endpoint, map[string]string{"Authorization": "Bearer " + token}, payload, qs)
}
