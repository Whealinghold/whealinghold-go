package loop_test

import (
	"bytes"
	"context"
	"crypto/x509"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/llm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/loop"
	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

const llmKey = "sk-e2e-key-0123456789"

// llmLib: "ask TEXT" asks once; "flood N" pcalls N asks and counts raised errors;
// "bad" makes a call with an unknown field.
const llmLib = `local M = {}
function M:connect(id) self.id = id end
function M:input(id, line)
  self.id = id
  local cmd, rest = line:match("^(%S+)%s*(.*)$")
  if cmd == "ask" then
    llm_complete({model = "chat", purpose = "e2e", user = "ann",
      messages = {{role = "system", content = "SYSTEM-PROMPT"}, {role = "user", content = rest}}}, self, "answered")
    send(id, "sent;")
  elseif cmd == "flood" then
    local raised = 0
    for i = 1, tonumber(rest) do
      if not pcall(llm_complete, {model = "chat", purpose = "e2e", user = "u" .. i,
        messages = {{role = "user", content = "x"}}}, self, "counted") then raised = raised + 1 end
    end
    send(id, "raised=" .. raised .. ";")
  elseif cmd == "bad" then
    local ok, err = pcall(llm_complete, {model = "chat", purpose = "e2e", extra = 1, messages = {{role = "user", content = "x"}}}, self, "answered")
    send(id, "ok=" .. tostring(ok) .. ";")
  end
end
function M:answered(res, err)
  if err then send(self.id, "err=" .. err .. ";") else send(self.id, "text=" .. escape(res.text) .. " fin=" .. res.finish .. " tok=" .. res.usage.prompt .. "/" .. res.usage.completion .. ";") end
end
function M:counted(res, err) self.errs = self.errs or {}; local k = err or "ok"; self.errs[k] = (self.errs[k] or 0) + 1
  if self.errs.n then self.errs.n = self.errs.n + 1 else self.errs.n = 1 end
  if self.errs.n == self.want then
    local parts = {}
    for name, n in pairs(self.errs) do if name ~= "n" then parts[#parts + 1] = name .. "=" .. n end end
    table.sort(parts)
    send(self.id, "done:" .. table.concat(parts, ",") .. ";")
  end
end
function M:lib_error(file, line, msg, conn) send(conn, "LIBERR " .. msg .. ";") end
return M`

func newLLME2E(t *testing.T, lib string, h http.HandlerFunc, mut func(*llm.Config)) (*e2e, *metrics.Set) {
	t.Helper()
	e := &e2e{t: t, events: make(chan server.Event, 64), done: make(chan struct{}), logs: new(bytes.Buffer)}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&syncWriter{w: e.logs}, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.hits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body) // reading the body lets the server notice a closed connection
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "master.lua"), []byte(lib), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := llm.ParseConfig([]byte(`{"endpoint":"`+srv.URL+`/v1/chat/completions","key_env":"K","daily_tokens":100000,
	  "rate_per_user":"1000/min","rate_per_file":"1000/min","rate_global":"1000/min","concurrency":1,"queue":2,
	  "aliases":{"chat":{"model":"real-model","max_tokens":50}}}`), func(string) string { return llmKey }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if mut != nil {
		mut(cfg)
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	svc, err := llm.New(cfg, llm.Options{RootCAs: pool})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	set := metrics.NewSet()
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	t.Cleanup(cancel)
	go func() {
		defer close(e.done)
		//nolint:contextcheck // the Lua runtime factory takes no context
		_ = loop.Run(ctx, e.events, loop.Config{Heartbeat: time.Hour, LLM: svc, Metrics: set}, luart.Factory(luart.Config{LibDir: dir}))
	}()
	e.conn = server.NewConn(1, "e2e")
	e.events <- server.Event{Kind: server.Connect, Conn: e.conn}
	return e, set
}

func gatewayOK(content string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":`+fmt.Sprintf("%q", content)+`}}],"usage":{"prompt_tokens":11,"completion_tokens":4}}`)
	}
}

func TestLLME2EHappyPathEscapesAndCounts(t *testing.T) {
	e, set := newLLME2E(t, llmLib, gatewayOK("hi {red}there"), nil)
	e.say("ask SECRET-PLAYER-TEXT")
	out := e.wait("tok=11/4;")
	if !strings.Contains(out, "text=hi {red}there fin=stop") { // escaped: the renderer shows the braces, no colour
		t.Fatalf("out %q", out)
	}
	if set.LLMCalls.Get("chat", "ok") != 1 || set.LLMTokens.Get("chat", "prompt") != 11 || set.LLMTokens.Get("chat", "completion") != 4 || set.LLMPurpose.Get("e2e", "ok") != 1 {
		t.Errorf("metrics: calls=%d", set.LLMCalls.Get("chat", "ok"))
	}
	logs := e.logText()
	for _, bad := range []string{llmKey, "SECRET-PLAYER-TEXT", "SYSTEM-PROMPT", "real-model"} {
		if strings.Contains(logs, bad) || strings.Contains(out, bad) {
			t.Errorf("%q leaked into the log or client output", bad)
		}
	}
	if !strings.Contains(logs, "llm_complete") || !strings.Contains(logs, "purpose=e2e") {
		t.Errorf("no metadata line: %s", logs)
	}
	var m bytes.Buffer
	metrics.Sources{Set: set}.Write(&m)
	if !strings.Contains(m.String(), `wheal_llm_calls_total{alias="chat",outcome="ok"} 1`) || strings.Contains(m.String(), llmKey) {
		t.Errorf("metrics text: %s", m.String())
	}
}

func TestLLME2EDisabledIsDelivered(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "master.lua"), []byte(llmLib), 0o600); err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		//nolint:contextcheck // the Lua runtime factory takes no context
		_ = loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour}, luart.Factory(luart.Config{LibDir: dir}))
	}()
	e := &e2e{t: t, events: events, conn: server.NewConn(1, "e2e")}
	events <- server.Event{Kind: server.Connect, Conn: e.conn}
	e.say("ask hello")
	e.wait("sent;err=disabled;")
}

func TestLLME2EBudgetAndBadArgs(t *testing.T) {
	e, _ := newLLME2E(t, llmLib, gatewayOK("x"), func(c *llm.Config) {
		c.DailyTokens = 40
		a := c.Aliases["chat"]
		a.DailyTokens = 40
		c.Aliases["chat"] = a
	})
	e.say("ask hello") // reserves about 56 tokens: over 40
	e.wait("err=budget;")
	e.say("bad")
	e.wait("ok=false;")
	if e.hits.Load() != 0 {
		t.Fatal("the gateway was called")
	}
}

func TestLLME2EGatewayErrorIsFixedCode(t *testing.T) {
	e, _ := newLLME2E(t, llmLib, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "boom "+llmKey+" SECRET-PLAYER-TEXT")
	}, nil)
	e.say("ask SECRET-PLAYER-TEXT")
	out := e.wait("err=unavailable;")
	if strings.Contains(out+e.logText(), llmKey) || strings.Contains(e.logText(), "SECRET-PLAYER-TEXT") {
		t.Fatalf("leak: %s", e.logText())
	}
}

func TestLLME2EFloodBusyThenDelivered(t *testing.T) {
	release := make(chan struct{})
	e, _ := newLLME2E(t, strings.Replace(llmLib, "self.want", "20", 1), func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		gatewayOK("ok")(w, r)
	}, nil)
	e.say("flood 20") // 1 worker + 2 queued are admitted; 17 get busy through the callback
	e.wait("raised=0;")
	close(release)
	e.wait("done:busy=17,ok=3;")
}

func TestLLME2EShutdownInFlight(t *testing.T) {
	base := runtime.NumGoroutine()
	inFlight := make(chan struct{}, 1)
	e, _ := newLLME2E(t, llmLib, func(w http.ResponseWriter, r *http.Request) {
		select {
		case inFlight <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}, nil)
	e.say("ask one")
	e.say("ask two")
	<-inFlight
	e.cancel()
	select {
	case <-e.done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return with a call in flight")
	}
	for _, s := range e.conn.Take() {
		e.text.WriteString(s)
	}
	if strings.Contains(e.text.String(), "err=") || strings.Contains(e.text.String(), "text=") {
		t.Fatalf("callback ran after shutdown: %q", e.text.String())
	}
	for range 100 {
		if runtime.NumGoroutine() <= base+2 { // the usage sink and httptest server wind down on cleanup
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("goroutines %d > %d", runtime.NumGoroutine(), base)
}
