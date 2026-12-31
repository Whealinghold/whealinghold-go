package loop_test

import (
	"bytes"
	"context"
	"crypto/x509"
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

const decideKey = "sk-decide-key-0123456789"

// decideLib: "ask ALIAS [local] TEXT" asks one question of each type. "flood N" pcalls N asks.
const decideLib = `local M = {}
function M:connect(id) self.id = id end
function M:valid_model(caller, kind, req) return not (self.deny) end
function M:input(id, line)
  self.id = id
  local cmd, alias, rest = line:match("^(%S+)%s*(%S*)%s*(.*)$")
  if cmd == "ask" then
    local lo = false
    if rest:sub(1, 6) == "local " then lo, rest = true, rest:sub(7) end
    decide({model = alias, purpose = "e2e", user = "ann", local_only = lo, state = rest,
      questions = {topic = {type = "choice", options = {"bug", "idea"}}, abuse = {type = "boolean"}, anger = {type = "score", min = 0, max = 100}}}, self, "answered")
    send(id, "sent;")
  elseif cmd == "deny" then self.deny = true; send(id, "denied;")
  elseif cmd == "flood" then
    self.want = tonumber(alias)
    for i = 1, self.want do
      pcall(decide, {model = "judge", purpose = "e2e", user = "u" .. i, state = "x", questions = {a = {type = "boolean"}}}, self, "counted")
    end
  end
end
function M:answered(res, err)
  if err then send(self.id, "err=" .. err .. ";") else
    local a = res.answers
    send(self.id, "topic=" .. a.topic.value .. " p=" .. tostring(a.topic.probs.bug) .. " abuse=" .. tostring(a.abuse.value) .. " anger=" .. a.anger.value .. " in=" .. res.usage.input .. ";")
  end
end
function M:counted(res, err) self.errs = self.errs or {}; local k = err or "ok"; self.errs[k] = (self.errs[k] or 0) + 1
  self.n = (self.n or 0) + 1
  if self.n == self.want then
    local parts = {}
    for name, n in pairs(self.errs) do parts[#parts + 1] = name .. "=" .. n end
    table.sort(parts)
    send(self.id, "done:" .. table.concat(parts, ",") .. ";")
  end
end
return M`

const decideOKBody = `{"answers":{"topic":{"value":"bug","probs":{"bug":0.8,"idea":0.2}},"abuse":{"value":false,"p":0.1},"anger":{"value":35,"confidence":0.5}},"usage":{"input_tokens":21}}`

func newDecideE2E(t *testing.T, h http.HandlerFunc, daily string) (*e2e, *metrics.Set) {
	t.Helper()
	e := &e2e{t: t, events: make(chan server.Event, 64), done: make(chan struct{}), logs: new(bytes.Buffer)}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&syncWriter{w: e.logs}, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.hits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "master.lua"), []byte(decideLib), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := llm.ParseConfig([]byte(`{"daily_tokens":`+daily+`,"decide":{"concurrency":1,"queue":2,"timeout":"5s",
	  "rate_per_user":"1000/min","rate_per_file":"1000/min","rate_global":"1000/min",
	  "aliases":{"judge":{"url":"`+srv.URL+`/v1/systemone","model":"real-jev","key_env":"K"},
	             "kev":{"url":"`+srv.URL+`/v1/systemone","model":"real-kev","local":true}}}}`), func(string) string { return decideKey }, nil)
	if err != nil {
		t.Fatal(err)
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

func decideServer(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, decideOKBody) }

func TestDecideE2EHappyPathAndPrivacy(t *testing.T) {
	var auth string
	e, set := newDecideE2E(t, func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		decideServer(w, r)
	}, "100000")
	e.say("ask judge SECRET-PLAYER-TEXT")
	out := e.wait("in=21;")
	if !strings.Contains(out, "topic=bug p=0.8 abuse=false anger=35") || auth != "Bearer "+decideKey {
		t.Fatalf("out %q auth %q", out, auth)
	}
	if set.DecideCalls.Get("judge", "ok") != 1 || set.DecideInput.Get("judge") != 21 {
		t.Errorf("metrics")
	}
	logs := e.logText()
	for _, bad := range []string{decideKey, "SECRET-PLAYER-TEXT", "real-jev"} {
		if strings.Contains(logs, bad) || strings.Contains(out, bad) {
			t.Errorf("%q leaked", bad)
		}
	}
	if !strings.Contains(logs, "decide") || !strings.Contains(logs, "purpose=e2e") {
		t.Errorf("no metadata line: %s", logs)
	}
	var m bytes.Buffer
	metrics.Sources{Set: set}.Write(&m)
	if !strings.Contains(m.String(), `wheal_decide_calls_total{alias="judge",outcome="ok"} 1`) || strings.Contains(m.String(), decideKey) {
		t.Errorf("metrics text")
	}
}

func TestDecideE2ELocalOnlyBudgetAndHookSendNothing(t *testing.T) {
	e, _ := newDecideE2E(t, decideServer, "100000")
	e.say("ask judge local CANARY")
	e.wait("err=not_local;")
	e.say("deny")
	e.wait("denied;")
	e.say("ask kev local CANARY")
	e.wait("err=refused;")
	// A denying hook never sees a call that fails the earlier checks.
	e.say("ask nope CANARY")
	e.wait("err=bad_request;")
	e.say("ask judge local CANARY")
	e.wait("err=not_local;")
	if e.hits.Load() != 0 {
		t.Fatalf("the provider saw %d requests", e.hits.Load())
	}
	if strings.Contains(e.logText(), "CANARY") {
		t.Fatal("state in the log")
	}
	b, _ := newDecideE2E(t, decideServer, "1")
	b.say("ask judge hello")
	b.wait("err=budget;")
	if b.hits.Load() != 0 {
		t.Fatal("the provider was called over budget")
	}
}

func TestDecideE2ELocalOnlyReachesLocalAlias(t *testing.T) {
	e, _ := newDecideE2E(t, decideServer, "100000")
	e.say("ask kev local hello")
	e.wait("in=21;")
}

func TestDecideE2EProviderErrorIsFixedCode(t *testing.T) {
	e, _ := newDecideE2E(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "boom "+decideKey+" SECRET-PLAYER-TEXT")
	}, "100000")
	e.say("ask judge SECRET-PLAYER-TEXT")
	out := e.wait("err=unavailable;")
	if strings.Contains(out+e.logText(), decideKey) || strings.Contains(e.logText(), "SECRET-PLAYER-TEXT") {
		t.Fatalf("leak: %s", e.logText())
	}
}

func TestDecideE2EFloodBusyThenDelivered(t *testing.T) {
	release := make(chan struct{})
	e, _ := newDecideE2E(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		_, _ = io.WriteString(w, `{"answers":{"a":{"value":true}}}`)
	}, "100000")
	e.say("flood 10") // 1 worker + 2 queued are admitted, the rest are busy
	time.Sleep(200 * time.Millisecond)
	close(release)
	e.wait("done:busy=7,ok=3;")
}

func TestDecideE2EDisabledAndShutdown(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "master.lua"), []byte(decideLib), 0o600); err != nil {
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
	e.say("ask judge hello")
	e.wait("sent;err=disabled;")

	base := runtime.NumGoroutine()
	inFlight := make(chan struct{}, 1)
	e2, _ := newDecideE2E(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case inFlight <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}, "100000")
	e2.say("ask judge one")
	<-inFlight
	e2.cancel()
	select {
	case <-e2.done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return with a call in flight")
	}
	for _, s := range e2.conn.Take() {
		e2.text.WriteString(s)
	}
	if strings.Contains(e2.text.String(), "err=") || strings.Contains(e2.text.String(), "topic=") {
		t.Fatalf("callback ran after shutdown: %q", e2.text.String())
	}
	for range 100 {
		if runtime.NumGoroutine() <= base+4 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("goroutines %d > %d", runtime.NumGoroutine(), base)
}
