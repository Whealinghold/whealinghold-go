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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
	"github.com/Whealinghold/whealinghold-go/driver/internal/loop"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

const e2eSecret = "s3cr3t-token-value"

// e2eLib: "get URL", "tok URL" (secret header), "flood URL N" (pcall N calls, count busy).
const e2eLib = `local M = {}
function M:connect(id) self.id = id end
function M:input(id, line)
  self.id = id
  local cmd, url, n = line:match("^(%S+)%s+(%S+)%s*(%S*)$")
  if cmd == "get" then
    http_request({url = url}, self, "got")
  elseif cmd == "tok" then
    http_request({url = url, headers = {["X-Token"] = {secret = "tok", prefix = "Bearer "}}}, self, "got")
  elseif cmd == "flood" then
    local busy = 0
    for _ = 1, tonumber(n) do
      if not pcall(http_request, {url = url}, self, "got") then busy = busy + 1 end
    end
    send(id, "busy=" .. busy .. ";")
  end
end
function M:got(res)
  send(self.id, "status=" .. res.status .. " err=" .. tostring(res.err) .. " body=" .. res.body .. ";")
end
function M:lib_error(file, line, msg, conn) send(conn, "LIBERR " .. msg .. ";") end
return M`

type e2e struct {
	t      *testing.T
	events chan server.Event
	conn   *server.Conn
	cancel context.CancelFunc
	done   chan struct{}
	text   strings.Builder
	logs   *bytes.Buffer
	hits   atomic.Int32
	token  atomic.Value // the X-Token header the server saw
}

// newE2E runs the real loop and luart over a temp lib, with a TLS server (handler h)
// that the HTTP client may reach, and one connected client.
func newE2E(t *testing.T, h http.HandlerFunc, conc int) (*e2e, *httptest.Server) {
	t.Helper()
	e := &e2e{t: t, events: make(chan server.Event, 64), done: make(chan struct{}), logs: new(bytes.Buffer)}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&syncWriter{w: e.logs}, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.hits.Add(1)
		e.token.Store(r.Header.Get("X-Token"))
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "master.lua"), []byte(e2eLib), 0o600); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	pol, err := httpx.ParseAllow([]string{strings.TrimPrefix(srv.URL, "https://")}, nil) // an IP entry also allows that address
	if err != nil {
		t.Fatal(err)
	}
	cl, err := httpx.New(httpx.Config{
		Policy: pol, RootCAs: pool, Concurrency: conc, Rate: 1000, Burst: 1000,
		Secrets: map[string]string{"tok": e2eSecret},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cl.Close)
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	t.Cleanup(cancel)
	go func() {
		defer close(e.done)
		//nolint:contextcheck // the Lua runtime factory takes no context
		_ = loop.Run(ctx, e.events, loop.Config{Heartbeat: time.Hour, HTTP: cl}, luart.Factory(luart.Config{LibDir: dir}))
	}()
	e.conn = server.NewConn(1, "e2e")
	e.events <- server.Event{Kind: server.Connect, Conn: e.conn}
	return e, srv
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func (e *e2e) say(line string) {
	e.events <- server.Event{Kind: server.Input, Conn: e.conn, Line: line}
}

// wait reads client output until it holds want, and returns everything so far.
func (e *e2e) wait(want string) string {
	e.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		for _, s := range e.conn.Take() {
			e.text.WriteString(s)
		}
		if strings.Contains(e.text.String(), want) {
			return e.text.String()
		}
		select {
		case <-deadline:
			e.t.Fatalf("waiting for %q, got %q", want, e.text.String())
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (e *e2e) logText() string {
	return e.logs.String()
}

func TestHTTPE2ERoundTrip(t *testing.T) {
	e, srv := newE2E(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "pong") }, 2)
	e.say("get " + srv.URL + "/x")
	e.wait("status=200 err=nil body=pong;")
	if e.hits.Load() != 1 {
		t.Fatalf("hits=%d", e.hits.Load())
	}
}

func TestHTTPE2EDeniedNeverHitsServer(t *testing.T) {
	e, _ := newE2E(t, func(http.ResponseWriter, *http.Request) {}, 2)
	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { e.hits.Add(1) }))
	defer other.Close()
	e.say("get " + other.URL)
	e.wait("status=0 err=denied: host not allowed")
	if e.hits.Load() != 0 {
		t.Fatal("the denied server was hit")
	}
}

func TestHTTPE2ESecretNeverLeaks(t *testing.T) {
	// The server echoes the secret back: the driver must scrub it.
	e, srv := newE2E(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Etag", r.Header.Get("X-Token"))
		_, _ = io.WriteString(w, "echo "+r.Header.Get("X-Token"))
	}, 2)
	e.say("tok " + srv.URL)
	out := e.wait("status=200")
	if got, _ := e.token.Load().(string); got != "Bearer "+e2eSecret {
		t.Fatalf("server saw %q", got)
	}
	if !strings.Contains(out, "[redacted]") {
		t.Fatalf("echo not scrubbed: %q", out)
	}
	if strings.Contains(out, e2eSecret) || strings.Contains(e.text.String(), e2eSecret) {
		t.Fatalf("secret reached the client: %q", e.text.String())
	}
	if strings.Contains(e.logText(), e2eSecret) || !strings.Contains(e.logText(), "http_request") {
		t.Fatalf("log: %s", e.logText())
	}
}

func TestHTTPE2EBusy(t *testing.T) {
	release := make(chan struct{})
	e, srv := newE2E(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		_, _ = io.WriteString(w, "late")
	}, 1)
	e.say("flood " + srv.URL + " 45") // 1 worker + 32 queued at most: at least 12 are busy
	out := e.wait("busy=")
	i := strings.Index(out, "busy=") + len("busy=")
	n, err := strconv.Atoi(out[i : strings.Index(out[i:], ";")+i])
	if err != nil || n < 12 || n > 44 {
		t.Fatalf("busy count %q (%v)", out[i:], err)
	}
	close(release)
}

func TestHTTPE2EShutdownInFlight(t *testing.T) {
	base := runtime.NumGoroutine()
	inFlight := make(chan struct{}, 1)
	e, srv := newE2E(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case inFlight <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		_, _ = io.WriteString(w, "never")
	}, 1)
	e.say("get " + srv.URL)
	e.say("get " + srv.URL) // queued behind the first
	<-inFlight
	e.cancel()
	select {
	case <-e.done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return with a request in flight")
	}
	for _, s := range e.conn.Take() {
		e.text.WriteString(s)
	}
	if strings.Contains(e.text.String(), "status=") {
		t.Fatalf("callback ran after shutdown: %q", e.text.String())
	}
	srv.Close()
	for range 100 { // goroutines end a moment after their work does
		if runtime.NumGoroutine() <= base {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	buf := make([]byte, 1<<16)
	t.Fatalf("goroutines %d > %d\n%s", runtime.NumGoroutine(), base, buf[:runtime.Stack(buf, true)])
}
