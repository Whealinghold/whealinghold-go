package loop_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/idp"
	"github.com/Whealinghold/whealinghold-go/driver/internal/loop"
	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

const (
	idpClientSecret = "client-secret-value-xyz"
	idpDeviceCode   = "device-code-value-xyz"
	idpAccessToken  = "access-token-value-xyz"
	idpUserPassword = "user-password-value-xyz"
)

const idpLib = `local M = {}
function M:connect(id) self.id = id end
function M.valid_idp(self, caller, provider) return caller == "master.lua" end
function M:input(id, line)
  self.id = id
  local cmd, a = line:match("^(%S+)%s*(.*)$")
  if cmd == "begin" then idp_begin("corp", id, self, "began")
  elseif cmd == "wait" then idp_wait(a, self, "claimed")
  elseif cmd == "flood" then
    local busy = 0
    for _ = 1, tonumber(a) do
      if not pcall(idp_begin, "corp", id, self, "began") then busy = busy + 1 end
    end
    send(id, "busy=" .. busy .. ";")
  end
end
function M:began(info, err)
  send(self.id, "info=" .. (err or (info.url .. " " .. info.code .. " " .. info.ticket)) .. ";")
end
function M:claimed(c, err) send(self.id, "claims=" .. (err or (c.subject .. "," .. c.name)) .. ";") end
function M:lib_error(file, line, msg, conn) send(conn, "LIBERR " .. msg .. ";") end
return M`

// idpServer is a small identity provider: it answers the token poll at once with an ID
// token, or keeps saying "pending" when pending is set.
func idpServer(t *testing.T, pending *atomic.Bool) *httptest.Server {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	var srv *httptest.Server
	seg := func(v any) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"issuer":%q,"device_authorization_endpoint":%q,"token_endpoint":%q,"jwks_uri":%q}`,
			srv.URL, srv.URL+"/device", srv.URL+"/token", srv.URL+"/jwks")
	})
	mux.HandleFunc("/device", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"device_code":%q,"user_code":"ABCD-1234","verification_uri":%q,"expires_in":600,"interval":1}`, idpDeviceCode, srv.URL+"/activate")
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		if pending.Load() {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"authorization_pending"}`)
			return
		}
		in := seg(map[string]any{"alg": "ES256", "kid": "k"}) + "." + seg(map[string]any{
			"iss": srv.URL, "aud": "wheal", "sub": "user-42", "name": "Ann", "exp": time.Now().Add(time.Hour).Unix()})
		sum := sha256.Sum256([]byte(in))
		r, s, _ := ecdsa.Sign(rand.Reader, key, sum[:])
		sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
		fmt.Fprintf(w, `{"id_token":%q,"access_token":%q}`, in+"."+base64.RawURLEncoding.EncodeToString(sig), idpAccessToken)
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"keys":[{"kty":"EC","crv":"P-256","kid":"k","x":%q,"y":%q}]}`,
			base64.RawURLEncoding.EncodeToString(key.X.FillBytes(make([]byte, 32))), base64.RawURLEncoding.EncodeToString(key.Y.FillBytes(make([]byte, 32))))
	})
	srv = httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

type idpE2E struct {
	*e2e
	svc  *idp.Service
	set  *metrics.Set
	srv  *httptest.Server
	stop context.CancelFunc
}

func newIdPE2E(t *testing.T, pending *atomic.Bool, maxPerIP int) *idpE2E {
	t.Helper()
	e := &e2e{t: t, events: make(chan server.Event, 64), done: make(chan struct{}), logs: new(bytes.Buffer)}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&syncWriter{w: e.logs}, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	srv := idpServer(t, pending)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	set := metrics.NewSet()
	svc, err := idp.New([]idp.Provider{{Name: "corp", Type: idp.KindOIDC, Issuer: srv.URL, ClientID: "wheal", ClientSecret: idpClientSecret, Scopes: []string{"openid"}}},
		idp.Settings{RootCAs: pool, AllowIP: []string{"127.0.0.0/8"}, MaxFlowsPerIP: maxPerIP, DefaultInterval: 10 * time.Millisecond, SlowDown: 10 * time.Millisecond,
			OnReject: func(r string) { set.IdPRejected.Add(1, r) }, OnFlow: func(p, o string) { set.IdPFlows.Add(1, p, o) }, OnActive: func(d int) { set.IdPActive.Add(int64(d)) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "master.lua"), []byte(idpLib), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		defer close(e.done)
		//nolint:contextcheck // the Lua runtime factory takes no context
		_ = loop.Run(ctx, e.events, loop.Config{Heartbeat: time.Hour, IdP: svc, Metrics: set}, luart.Factory(luart.Config{LibDir: dir}))
	}()
	e.conn = server.NewConn(1, "198.51.100.7")
	e.events <- server.Event{Kind: server.Connect, Conn: e.conn}
	return &idpE2E{e2e: e, svc: svc, set: set, srv: srv, stop: cancel}
}

var infoRE = func(s string) (url, code, ticket string) {
	_, rest, _ := strings.Cut(s, "info=")
	rest, _, _ = strings.Cut(rest, ";")
	f := strings.Fields(rest)
	if len(f) != 3 {
		return "", "", ""
	}
	return f[0], f[1], f[2]
}

func TestIdPE2EFullFlowAndNoLeaks(t *testing.T) {
	var pending atomic.Bool
	e := newIdPE2E(t, &pending, 2)
	e.say("begin")
	e.wait("info=")
	out := e.wait(";")
	url, code, ticket := infoRE(out)
	if !strings.HasPrefix(url, e.srv.URL) || code != "ABCD-1234" || len(ticket) != 32 {
		t.Fatalf("info %q", out)
	}
	e.say("wait " + ticket)
	e.wait("claims=user-42,Ann;")
	e.say("wait " + ticket) // a ticket works once
	e.wait("LIBERR")
	// Nothing secret reached the lib, the log or the metrics page.
	var page bytes.Buffer
	metrics.Sources{Set: e.set}.Write(&page)
	if !strings.Contains(page.String(), `wheal_idp_flows_total{provider="corp",outcome="ok"} 1`) {
		t.Fatalf("no flow metric:\n%s", page.String())
	}
	for _, where := range []struct{ name, text string }{{"client", e.text.String()}, {"log", e.logText()}, {"metrics", page.String()}} {
		for _, secret := range []string{idpClientSecret, idpDeviceCode, idpAccessToken, idpUserPassword, "eyJ"} {
			if strings.Contains(where.text, secret) {
				t.Errorf("%q reached the %s", secret, where.name)
			}
		}
	}
	if e.svc.Live() != 0 {
		t.Fatal("the flow table is not empty")
	}
}

func TestIdPE2EDisconnectCancelsWait(t *testing.T) {
	var pending atomic.Bool
	pending.Store(true)
	e := newIdPE2E(t, &pending, 2)
	e.say("begin")
	_, _, ticket := infoRE(e.wait(";"))
	e.say("wait " + ticket)
	time.Sleep(50 * time.Millisecond) // polling
	e.events <- server.Event{Kind: server.Disconnect, Conn: e.conn}
	deadline := time.Now().Add(3 * time.Second)
	for e.svc.Live() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if e.svc.Live() != 0 {
		t.Fatal("the flow of a closed connection is still live")
	}
	pending.Store(false)
	time.Sleep(100 * time.Millisecond)
	for _, s := range e.conn.Take() {
		e.text.WriteString(s)
	}
	if strings.Contains(e.text.String(), "claims=") {
		t.Fatal("a callback arrived for a closed connection")
	}
	e.stop() // Run waits for its goroutines: it must return
	select {
	case <-e.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop did not stop: a goroutine is stuck")
	}
}

func TestIdPE2EFloodGetsBusy(t *testing.T) {
	var pending atomic.Bool
	pending.Store(true)
	e := newIdPE2E(t, &pending, 2)
	e.say("flood 50")
	out := e.wait("busy=")
	if !strings.Contains(out, "busy=48;") { // two flows per address, then busy
		t.Fatalf("got %q", out)
	}
	if e.svc.Live() > 2 {
		t.Fatalf("%d flows live", e.svc.Live())
	}
}
