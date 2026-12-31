package llm

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

const testKey = "sk-test-key-0123456789"

type fake struct {
	srv  *httptest.Server
	mu   sync.Mutex
	body []byte
	auth string
	hits int
}

func newFake(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) *fake {
	t.Helper()
	f := &fake{}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.body, f.auth, f.hits = b, r.Header.Get("Authorization"), f.hits+1
		f.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func reply(content, finish string, p, c int) string {
	b, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"finish_reason": finish, "message": map[string]any{"role": "assistant", "content": content}}},
		"usage":   map[string]any{"prompt_tokens": p, "completion_tokens": c},
	})
	return string(b)
}

func newSvc(t *testing.T, f *fake, mut func(*Config), u UsageStore) *Service {
	t.Helper()
	cfg, err := parse(goodCfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Endpoint, cfg.Key = f.srv.URL+"/v1/chat/completions", testKey
	cfg.Timeout = 2 * time.Second
	a := cfg.Aliases["chat"]
	a.Timeout = cfg.Timeout
	cfg.Aliases["chat"] = a
	cfg.User, cfg.File, cfg.G = Rate{1000, time.Second}, Rate{1000, time.Second}, Rate{1000, time.Second}
	if mut != nil {
		mut(cfg)
	}
	pool := x509.NewCertPool()
	pool.AddCert(f.srv.Certificate())
	s, err := New(cfg, Options{RootCAs: pool, Usage: u})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func call(t *testing.T, s *Service, req vm.LLMRequest) (vm.LLMResult, vm.LLMError) {
	t.Helper()
	if req.Alias == "" {
		req.Alias = "chat"
	}
	if req.Purpose == "" {
		req.Purpose = "test"
	}
	if req.Messages == nil {
		req.Messages = []vm.LLMMessage{{Role: "user", Content: `hi "there"} {"x":1`}}
	}
	r, code := s.Admit(&req)
	if code != "" {
		return vm.LLMResult{}, code
	}
	res, code, _ := s.Run(context.Background(), req, r)
	return res, code
}

func TestRunOK(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, reply("Hello \x1b[31m{red}", "stop", 12, 3))
	})
	s := newSvc(t, f, nil, nil)
	res, code := call(t, s, vm.LLMRequest{User: "ann"})
	if code != "" || res.Text != "Hello [31m{red}" || res.Finish != "stop" || res.PromptTokens != 12 || res.CompletionTokens != 3 {
		t.Fatalf("%+v %q", res, code)
	}
	if f.auth != "Bearer "+testKey {
		t.Errorf("auth %q", f.auth)
	}
	var sent map[string]any // only the fixed fields go out, and the lib's quotes stay inside the string
	if err := json.Unmarshal(f.body, &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 5 || sent["model"] != "real-model-x" || sent["stream"] != false || sent["n"] != float64(1) || sent["max_tokens"] != float64(100) {
		t.Errorf("body %s", f.body)
	}
	if m := sent["messages"].([]any)[0].(map[string]any); m["content"] != `hi "there"} {"x":1` {
		t.Errorf("message %v", m)
	}
	if _, used := s.Gate().Snapshot(); used != 15 {
		t.Errorf("settled to %d", used)
	}
}

func TestRunWithoutUsageKeepsReservation(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"ok"}}]}`)
	})
	s := newSvc(t, f, nil, nil)
	if _, code := call(t, s, vm.LLMRequest{MaxTokens: 50}); code != "" {
		t.Fatal(code)
	}
	if _, used := s.Gate().Snapshot(); used < 50 {
		t.Errorf("used %d", used)
	}
}

func TestRunStatusMapping(t *testing.T) {
	for status, want := range map[int]vm.LLMError{400: vm.LLMBadRequest, 422: vm.LLMBadRequest, 413: vm.LLMBadRequest, 429: vm.LLMBusy,
		401: vm.LLMUnavailable, 403: vm.LLMUnavailable, 500: vm.LLMUnavailable, 302: vm.LLMUnavailable} {
		f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "https://127.0.0.1:1/")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, "echo: "+testKey+" hi there")
		})
		s := newSvc(t, f, nil, nil)
		if _, code := call(t, s, vm.LLMRequest{}); code != want {
			t.Errorf("status %d: %q, want %q", status, code, want)
		}
		if _, used := s.Gate().Snapshot(); used != 0 {
			t.Errorf("status %d kept %d tokens reserved", status, used)
		}
	}
}

func TestRunBadReplies(t *testing.T) {
	big := strings.Repeat("x", 5000)
	cases := map[string]struct {
		body string
		want vm.LLMError
	}{
		"not json":      {`<html>`, vm.LLMUnavailable},
		"no choices":    {`{"choices":[]}`, vm.LLMUnavailable},
		"null content":  {`{"choices":[{"message":{"content":null}}]}`, vm.LLMUnavailable},
		"tool calls":    {`{"choices":[{"finish_reason":"tool_calls","message":{"content":"x","tool_calls":[{"id":"1"}]}}]}`, vm.LLMUnavailable},
		"filtered":      {reply("", "content_filter", 5, 0), vm.LLMRefused},
		"reply too big": {reply(big, "length", 5, 100), vm.LLMTooLarge},
	}
	for name, c := range cases {
		f := newFake(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, c.body) })
		s := newSvc(t, f, func(cfg *Config) { cfg.MaxResponse = 1 << 20 }, nil)
		if _, code := call(t, s, vm.LLMRequest{MaxTokens: 10}); code != c.want {
			t.Errorf("%s: %q, want %q", name, code, c.want)
		}
	}
}

func TestRunBodyTooBigAndTimeout(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, strings.Repeat("x", 3000)) })
	s := newSvc(t, f, func(c *Config) { c.MaxResponse = 1024 }, nil)
	if _, code := call(t, s, vm.LLMRequest{}); code != vm.LLMTooLarge {
		t.Errorf("big body: %q", code)
	}
	slow := newFake(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	s = newSvc(t, slow, func(c *Config) {
		c.Timeout = time.Second
		a := c.Aliases["chat"]
		a.Timeout = 200 * time.Millisecond
		c.Aliases["chat"] = a
	}, nil)
	if _, code := call(t, s, vm.LLMRequest{MaxTokens: 40}); code != vm.LLMTimeout {
		t.Errorf("timeout: %q", code)
	}
	if _, used := s.Gate().Snapshot(); used < 40 {
		t.Errorf("a timed-out call must keep its reservation, used %d", used)
	}
}

func TestAdmitRejectsBadRequests(t *testing.T) {
	f := newFake(t, nil)
	s := newSvc(t, f, nil, nil)
	msg := []vm.LLMMessage{{Role: "user", Content: "x"}}
	for name, req := range map[string]vm.LLMRequest{
		"alias":      {Alias: "other", Purpose: "p", Messages: msg},
		"purpose":    {Alias: "chat", Purpose: "Bad Purpose", Messages: msg},
		"role":       {Alias: "chat", Purpose: "p", Messages: []vm.LLMMessage{{Role: "tool", Content: "x"}}},
		"no message": {Alias: "chat", Purpose: "p"},
		"max_tokens": {Alias: "chat", Purpose: "p", Messages: msg, MaxTokens: 101},
		"user":       {Alias: "chat", Purpose: "p", Messages: msg, User: strings.Repeat("u", 65)},
	} {
		if _, code := s.Admit(&req); code != vm.LLMBadRequest {
			t.Errorf("%s: %q", name, code)
		}
	}
	big := vm.LLMRequest{Alias: "chat", Purpose: "p", Messages: []vm.LLMMessage{{Role: "user", Content: strings.Repeat("x", 9000)}}}
	if _, code := s.Admit(&big); code != vm.LLMTooLarge {
		t.Errorf("big prompt: %q", code)
	}
	if f.hits != 0 {
		t.Error("a refused call reached the gateway")
	}
}

type memUsage struct {
	mu   sync.Mutex
	rows map[string]store.Usage
}

func (m *memUsage) LoadUsage(_ context.Context, day string) (map[string]store.Usage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]store.Usage{}
	for k, v := range m.rows {
		if d, a, _ := strings.Cut(k, "|"); d == day {
			out[a] = v
		}
	}
	return out, nil
}

func (m *memUsage) AddUsage(_ context.Context, day, alias string, u store.Usage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := m.rows[day+"|"+alias]
	m.rows[day+"|"+alias] = store.Usage{Calls: o.Calls + u.Calls, Prompt: o.Prompt + u.Prompt, Completion: o.Completion + u.Completion}
	return nil
}

func TestUsagePersistsAndSeedsBudget(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, reply("ok", "stop", 40, 10)) })
	mu := &memUsage{rows: map[string]store.Usage{}}
	s := newSvc(t, f, nil, mu)
	if _, code := call(t, s, vm.LLMRequest{}); code != "" {
		t.Fatal(code)
	}
	s.Close() // flushes
	day := time.Now().UTC().Format(time.DateOnly)
	if got := mu.rows[day+"|chat"]; got != (store.Usage{Calls: 1, Prompt: 40, Completion: 10}) {
		t.Fatalf("saved %+v", got)
	}
	// A restart loads today's totals, so the budget is not reset.
	s2 := newSvc(t, f, nil, mu)
	if _, used := s2.Gate().Snapshot(); used != 50 {
		t.Fatalf("seeded %d", used)
	}
}

func TestUsageSQLRoundTrip(t *testing.T) {
	st, err := store.OpenSQLite(context.Background(), t.TempDir()+"/u.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	for range 2 {
		if err := st.AddUsage(ctx, "2026-01-01", "chat", store.Usage{Calls: 1, Prompt: 5, Completion: 7}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.LoadUsage(ctx, "2026-01-01")
	if err != nil || got["chat"] != (store.Usage{Calls: 2, Prompt: 10, Completion: 14}) {
		t.Fatalf("%v %+v", err, got)
	}
	if other, _ := st.LoadUsage(ctx, "2026-01-02"); len(other) != 0 {
		t.Fatal("another day")
	}
}

func TestNoSecretOrPromptInLogs(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)
	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, testKey+" TOP-SECRET-PROMPT")
	})
	s := newSvc(t, f, nil, nil)
	call(t, s, vm.LLMRequest{Messages: []vm.LLMMessage{{Role: "user", Content: "TOP-SECRET-PROMPT"}}})
	if out := buf.String(); strings.Contains(out, testKey) || strings.Contains(out, "TOP-SECRET-PROMPT") {
		t.Errorf("log leaks: %s", out)
	}
}

func TestUpstreamKinds(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		want   string
	}{"401": {401, "no", "status_4xx"}, "500": {500, "no", "status_5xx"}, "html": {200, "<html>", "bad_reply"}} {
		f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.body)
		})
		s := newSvc(t, f, nil, nil)
		var got []string
		s.onUp = func(api, alias, kind string) { got = append(got, api+"/"+alias+"/"+kind) }
		call(t, s, vm.LLMRequest{})
		if len(got) != 1 || got[0] != "llm/chat/"+c.want {
			t.Errorf("%s: %v, want kind %s", name, got, c.want)
		}
	}
}

type failUsage struct{ memUsage }

func (*failUsage) AddUsage(context.Context, string, string, store.Usage) error {
	return errors.New("down")
}

func TestSinkCountsFailedFlushAndKeepsRow(t *testing.T) {
	var fails atomic.Int64
	s := newSink(&failUsage{}, func() { fails.Add(1) })
	s.add("2026-01-01", "chat", store.Usage{Calls: 1})
	s.close()
	if fails.Load() == 0 || s.acc[usageKey{"2026-01-01", "chat"}].Calls != 1 {
		t.Fatalf("fails %d, acc %v", fails.Load(), s.acc)
	}
}
