package idp

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testClientSecret = "s3cr3t-client-value"

// fake is a TLS identity provider for the tests.
type fake struct {
	srv  *httptest.Server
	ec   *ecdsa.PrivateKey
	rsa  *rsa.PrivateKey
	mu   sync.Mutex
	poll []string // token answers, used in order; the last repeats
	// knobs
	kid          string
	issuerLie    string // discovery says this issuer
	deviceRedir  bool
	deviceStatus int
	userCode     string
	interval     int64 // the device endpoint's poll interval, seconds
	verifyHost   string
	auth         []string // Authorization headers the token endpoint saw
	jwksHits     atomic.Int32
	tokenHits    atomic.Int32
}

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{kid: "k1", userCode: "ABCD-EFGH"}
	f.ec, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	var err error
	if f.rsa, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		iss := f.srv.URL
		if f.issuerLie != "" {
			iss = f.issuerLie
		}
		fmt.Fprintf(w, `{"issuer":%q,"device_authorization_endpoint":%q,"token_endpoint":%q,"jwks_uri":%q}`,
			iss, f.srv.URL+"/device", f.srv.URL+"/token", f.srv.URL+"/jwks")
	})
	mux.HandleFunc("/device", func(w http.ResponseWriter, r *http.Request) {
		if f.deviceRedir {
			http.Redirect(w, r, "https://evil.example/device", http.StatusFound)
			return
		}
		if f.deviceStatus != 0 {
			w.WriteHeader(f.deviceStatus)
			return
		}
		vh := f.srv.URL
		if f.verifyHost != "" {
			vh = f.verifyHost
		}
		fmt.Fprintf(w, `{"device_code":"dev-code-123","user_code":%q,"verification_uri":%q,"expires_in":600,"interval":%d}`, f.userCode, vh+"/activate", f.interval)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		f.tokenHits.Add(1)
		f.mu.Lock()
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		ans := "{}"
		if len(f.poll) > 0 {
			ans = f.poll[0]
			if len(f.poll) > 1 {
				f.poll = f.poll[1:]
			}
		}
		f.mu.Unlock()
		if strings.HasPrefix(ans, "500") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if strings.Contains(ans, `"error"`) {
			w.WriteHeader(http.StatusBadRequest)
		}
		fmt.Fprint(w, ans)
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		f.jwksHits.Add(1)
		b := func(x *big.Int) string { return base64.RawURLEncoding.EncodeToString(x.FillBytes(make([]byte, 32))) }
		keys := fmt.Sprintf(`{"kty":"EC","crv":"P-256","kid":%q,"x":%q,"y":%q}`, f.kid, b(f.ec.X), b(f.ec.Y))
		keys += fmt.Sprintf(`,{"kty":"RSA","kid":"r1","n":%q,"e":"AQAB"}`, base64.RawURLEncoding.EncodeToString(f.rsa.N.Bytes()))
		fmt.Fprintf(w, `{"keys":[%s]}`, keys)
	})
	f.srv = httptest.NewTLSServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) provider() Provider {
	return Provider{Name: "corp", Type: KindOIDC, Issuer: f.srv.URL, ClientID: "wheal", ClientSecret: testClientSecret, Scopes: []string{"openid"}}
}

func (f *fake) service(t *testing.T, mod func(*Provider), set Settings) *Service {
	t.Helper()
	p := f.provider()
	if mod != nil {
		mod(&p)
	}
	pool := x509.NewCertPool()
	pool.AddCert(f.srv.Certificate())
	set.RootCAs, set.AllowIP = pool, []string{"127.0.0.0/8"}
	if set.DefaultInterval == 0 {
		set.DefaultInterval, set.SlowDown = 5*time.Millisecond, 5*time.Millisecond
	}
	s, err := New([]Provider{p}, set)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func seg(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

// token signs claims with ES256, with header fields from hdr.
func (f *fake) token(hdr, claims map[string]any) string {
	if hdr["alg"] == nil {
		hdr["alg"] = "ES256"
	}
	if hdr["kid"] == nil {
		hdr["kid"] = f.kid
	}
	in := seg(hdr) + "." + seg(claims)
	sum := sha256.Sum256([]byte(in))
	r, s, _ := ecdsa.Sign(rand.Reader, f.ec, sum[:])
	sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	return in + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (f *fake) good(over map[string]any) map[string]any {
	c := map[string]any{"iss": f.srv.URL, "aud": "wheal", "sub": "user-1", "name": "Ann", "exp": time.Now().Add(time.Hour).Unix()}
	for k, v := range over {
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
	}
	return c
}

func (f *fake) answer(a ...string) { f.mu.Lock(); f.poll = a; f.mu.Unlock() }

func idAnswer(tok string) string {
	return fmt.Sprintf(`{"id_token":%q,"access_token":"AT-never-shown"}`, tok)
}

// run drives Admit, Begin, Claim and Wait the way the loop does.
func run(t *testing.T, s *Service) (Info, Claims, Code, Code) {
	t.Helper()
	fl, err := s.Admit(context.Background(), "corp", KindOIDC, 1, "10.0.0.1", "lode/daemons/login.lua")
	if err != nil {
		t.Fatal(err)
	}
	info, bc := s.Begin(fl)
	if bc != "" {
		fl.Done(string(bc))
		return info, Claims{}, bc, ""
	}
	wf, err := s.Claim(info.Ticket, "lode/daemons/login.lua")
	if err != nil {
		t.Fatal(err)
	}
	cl, wc := s.Wait(wf)
	wf.Done(string(wc))
	return info, cl, "", wc
}

func TestDeviceFlow(t *testing.T) {
	f := newFake(t)
	s := f.service(t, nil, Settings{})
	f.answer(`{"error":"authorization_pending"}`, `{"error":"slow_down"}`, `{"error":"authorization_pending"}`, idAnswer(f.token(map[string]any{}, f.good(nil))))
	info, cl, bc, wc := run(t, s)
	if bc != "" || wc != "" {
		t.Fatalf("codes %q %q", bc, wc)
	}
	if cl.Subject != "user-1" || cl.Name != "Ann" || cl.Issuer != f.srv.URL {
		t.Fatalf("claims %+v", cl)
	}
	if info.Code != "ABCD-EFGH" || !strings.HasPrefix(info.URL, f.srv.URL) || len(info.Ticket) != 32 {
		t.Fatalf("info %+v", info)
	}
	if got := f.auth[0]; !strings.HasPrefix(got, "Basic ") {
		t.Fatalf("token endpoint saw %q", got)
	}
	if s.Live() != 0 {
		t.Fatal("the flow table is not empty")
	}
	for _, v := range []string{info.URL, info.Code, info.Ticket, cl.Subject, cl.Name, cl.Issuer} {
		for _, secret := range []string{testClientSecret, "dev-code-123", "AT-never-shown"} {
			if strings.Contains(v, secret) {
				t.Fatalf("%q leaked into %q", secret, v)
			}
		}
	}
}

func TestWaitOutcomes(t *testing.T) {
	f := newFake(t)
	for name, tc := range map[string]struct {
		ans  []string
		want Code
	}{
		"denied":    {[]string{`{"error":"access_denied"}`}, Denied},
		"expired":   {[]string{`{"error":"expired_token"}`}, Expired},
		"5xx":       {[]string{"500"}, Unavailable},
		"no token":  {[]string{`{"x":1}`}, Denied},
		"bad token": {[]string{idAnswer("a.b.c")}, Denied},
	} {
		t.Run(name, func(t *testing.T) {
			s := f.service(t, nil, Settings{})
			f.answer(tc.ans...)
			_, _, bc, wc := run(t, s)
			if bc != "" || wc != tc.want {
				t.Fatalf("got %q %q, want %q", bc, wc, tc.want)
			}
		})
	}
}

func TestFlowTimeout(t *testing.T) {
	f := newFake(t)
	s := f.service(t, nil, Settings{FlowTimeout: 60 * time.Millisecond})
	f.answer(`{"error":"authorization_pending"}`)
	_, _, bc, wc := run(t, s)
	if bc != "" || wc != Timeout {
		t.Fatalf("got %q %q", bc, wc)
	}
}

func TestBeginFailures(t *testing.T) {
	f := newFake(t)
	s := f.service(t, nil, Settings{})
	f.deviceRedir = true
	if _, _, bc, _ := run(t, s); bc != Unavailable {
		t.Fatalf("a redirect gave %q", bc)
	}
	f.deviceRedir, f.deviceStatus = false, 500
	if _, _, bc, _ := run(t, s); bc != Unavailable {
		t.Fatalf("a 500 gave %q", bc)
	}
	f.deviceStatus, f.userCode = 0, "AB CD\x1b[31m"
	if _, _, bc, _ := run(t, s); bc != Unavailable {
		t.Fatalf("a bad code gave %q", bc)
	}
	f.userCode, f.verifyHost = "ABCD", "https://phish.example"
	if _, _, bc, _ := run(t, s); bc != Unavailable {
		t.Fatalf("a sign-in page on a foreign host gave %q", bc)
	}
	s2 := f.service(t, func(p *Provider) { p.VerificationHosts = []string{"phish.example"} }, Settings{})
	if _, _, bc, _ := run(t, s2); bc != "" {
		t.Fatalf("a listed verification host gave %q", bc)
	}
}

func TestDiscovery(t *testing.T) {
	f := newFake(t)
	f.issuerLie = "https://other.example"
	s := f.service(t, nil, Settings{})
	if _, _, bc, _ := run(t, s); bc != Unavailable {
		t.Fatalf("a document with another issuer gave %q", bc)
	}
	f.issuerLie = ""
	// An endpoint on a host the provider does not own is refused.
	p := s.provs["corp"]
	if p.endpointOK("https://evil.example/token") || p.endpointOK("http://"+strings.TrimPrefix(f.srv.URL, "https://")+"/token") {
		t.Fatal("an endpoint outside the provider's hosts, or over http, was accepted")
	}
	if !p.endpointOK(f.srv.URL + "/token") {
		t.Fatal("an endpoint on the provider's host was refused")
	}
}

func TestVerifyToken(t *testing.T) {
	f := newFake(t)
	s := f.service(t, nil, Settings{})
	p := s.provs["corp"]
	keys, ok := s.keysFor(context.Background(), p, "k1", "t")
	if !ok {
		t.Fatal("no keys")
	}
	now := time.Now()
	verify := func(tok string) error { _, err := verifyToken(tok, keys, now, f.srv.URL, "wheal"); return err }
	if err := verify(f.token(map[string]any{}, f.good(nil))); err != nil {
		t.Fatalf("valid token refused: %v", err)
	}
	valid := f.token(map[string]any{}, f.good(nil))
	parts := strings.Split(valid, ".")
	hmac := seg(map[string]any{"alg": "HS256", "kid": "k1"}) + "." + parts[1] + "." + parts[2]
	none := seg(map[string]any{"alg": "none", "kid": "k1"}) + "." + parts[1] + "."
	for name, tok := range map[string]string{
		"alg none":        none,
		"alg HS256":       hmac,
		"alg swap":        f.token(map[string]any{"alg": "RS256"}, f.good(nil)),
		"crit header":     f.token(map[string]any{"crit": []string{"x"}}, f.good(nil)),
		"wrong iss":       f.token(map[string]any{}, f.good(map[string]any{"iss": "https://x.example"})),
		"wrong aud":       f.token(map[string]any{}, f.good(map[string]any{"aud": "other"})),
		"aud list miss":   f.token(map[string]any{}, f.good(map[string]any{"aud": []string{"a", "b"}})),
		"expired":         f.token(map[string]any{}, f.good(map[string]any{"exp": now.Add(-time.Hour).Unix()})),
		"no exp":          f.token(map[string]any{}, f.good(map[string]any{"exp": nil})),
		"nbf future":      f.token(map[string]any{}, f.good(map[string]any{"nbf": now.Add(time.Hour).Unix()})),
		"iat future":      f.token(map[string]any{}, f.good(map[string]any{"iat": now.Add(time.Hour).Unix()})),
		"unknown kid":     f.token(map[string]any{"kid": "nope"}, f.good(nil)),
		"tampered claims": parts[0] + "." + seg(f.good(map[string]any{"sub": "admin"})) + "." + parts[2],
		"oversize":        strings.Repeat("a", maxToken+1),
		"two parts":       parts[0] + "." + parts[1],
	} {
		if verify(tok) == nil {
			t.Errorf("%s: token accepted", name)
		}
	}
	if err := verify(f.token(map[string]any{}, f.good(map[string]any{"aud": []string{"a", "wheal"}}))); err != nil {
		t.Errorf("aud list with the client id refused: %v", err)
	}
	if err := verify(f.token(map[string]any{}, f.good(map[string]any{"exp": now.Add(-30 * time.Second).Unix()}))); err != nil {
		t.Errorf("a token inside the clock skew refused: %v", err)
	}
	if validSubject("") || validSubject("a\x00b") || validSubject(strings.Repeat("x", 256)) {
		t.Error("a bad subject was accepted")
	}
}

func TestRSAToken(t *testing.T) {
	f := newFake(t)
	s := f.service(t, nil, Settings{})
	keys, _ := s.keysFor(context.Background(), s.provs["corp"], "r1", "t")
	in := seg(map[string]any{"alg": "RS256", "kid": "r1"}) + "." + seg(f.good(nil))
	sum := sha256.Sum256([]byte(in))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, f.rsa, crypto.SHA256, sum[:])
	if _, err := verifyToken(in+"."+base64.RawURLEncoding.EncodeToString(sig), keys, time.Now(), f.srv.URL, "wheal"); err != nil {
		t.Fatalf("RS256 refused: %v", err)
	}
	in2 := seg(map[string]any{"alg": "PS256", "kid": "r1"}) + "." + seg(f.good(nil))
	sum2 := sha256.Sum256([]byte(in2))
	pss, _ := rsa.SignPSS(rand.Reader, f.rsa, crypto.SHA256, sum2[:], &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
	if _, err := verifyToken(in2+"."+base64.RawURLEncoding.EncodeToString(pss), keys, time.Now(), f.srv.URL, "wheal"); err != nil {
		t.Fatalf("PS256 refused: %v", err)
	}
}

func TestJWKSRefetchIsLimited(t *testing.T) {
	f := newFake(t)
	s := f.service(t, nil, Settings{})
	p := s.provs["corp"]
	for range 5 {
		s.keysFor(context.Background(), p, "unknown", "t")
	}
	if n := f.jwksHits.Load(); n != 1 { // the fill; the unknown kid must wait out the gap
		t.Fatalf("%d fetches of the key set, want 1", n)
	}
	p.mu.Lock()
	p.refetch = time.Time{}
	p.mu.Unlock()
	s.keysFor(context.Background(), p, "unknown", "t")
	s.keysFor(context.Background(), p, "unknown", "t")
	if n := f.jwksHits.Load(); n != 2 {
		t.Fatalf("%d fetches of the key set, want 2", n)
	}
}

func TestAdmitLimitsAndTickets(t *testing.T) {
	f := newFake(t)
	var rejected []string
	s := f.service(t, nil, Settings{MaxFlows: 3, MaxFlowsPerIP: 2, OnReject: func(r string) { rejected = append(rejected, r) }})
	ctx := context.Background()
	a, err := s.Admit(ctx, "corp", KindOIDC, 1, "1.1.1.1", "lode/daemons/login.lua")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Admit(ctx, "corp", KindOIDC, 2, "1.1.1.1", "lode/daemons/login.lua"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Admit(ctx, "corp", KindOIDC, 3, "1.1.1.1", "x"); !errors.Is(err, ErrBusy) {
		t.Fatalf("third flow from one address: %v", err)
	}
	if _, err := s.Admit(ctx, "corp", KindOIDC, 4, "2.2.2.2", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Admit(ctx, "corp", KindOIDC, 5, "3.3.3.3", "x"); !errors.Is(err, ErrBusy) {
		t.Fatalf("flow over the global cap: %v", err)
	}
	if len(rejected) != 2 || rejected[0] != "ip_cap" || rejected[1] != "cap" {
		t.Fatalf("rejections %v", rejected)
	}
	if _, err := s.Admit(ctx, "nope", KindOIDC, 1, "9.9.9.9", "x"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("unknown provider: %v", err)
	}
	if _, err := s.Admit(ctx, "corp", KindLDAP, 1, "9.9.9.9", "x"); !errors.Is(err, ErrKind) {
		t.Fatalf("wrong kind: %v", err)
	}
	// A ticket before Begin does not work; after Begin only its own file gets it, once.
	if _, err := s.Claim(a.Ticket, "lode/daemons/login.lua"); !errors.Is(err, ErrTicket) {
		t.Fatalf("claim before begin: %v", err)
	}
	info, bc := s.Begin(a)
	if bc != "" {
		t.Fatal(bc)
	}
	if _, err := s.Claim(info.Ticket, "builder/evil.lua"); !errors.Is(err, ErrTicket) {
		t.Fatalf("claim by another file: %v", err)
	}
	if _, err := s.Claim(info.Ticket, "lode/daemons/login.lua"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(info.Ticket, "lode/daemons/login.lua"); !errors.Is(err, ErrTicket) {
		t.Fatalf("second claim: %v", err)
	}
	s.CancelConn(1)
	s.CancelConn(2)
	s.CancelConn(4)
	deadline := time.Now().Add(2 * time.Second)
	for s.Live() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if s.Live() != 0 || len(s.perIP) != 0 {
		t.Fatalf("table not empty: %d flows, %d addresses", s.Live(), len(s.perIP))
	}
	if _, err := s.Claim(info.Ticket, "lode/daemons/login.lua"); !errors.Is(err, ErrTicket) {
		t.Fatal("a cancelled ticket still works")
	}
}

func TestLoadFile(t *testing.T) {
	env := map[string]string{"CS": "shh", "BP": "pw"}
	getenv := func(k string) string { return env[k] }
	read := func(p string) ([]byte, error) {
		if p == "/cfg" {
			return []byte(cfg), nil
		}
		return nil, fmt.Errorf("no %s", p)
	}
	cfg = `{"providers":[{"name":"corp","type":"oidc","issuer":"https://id.example.com","client_id":"x","client_secret":"env:CS"},
	 {"name":"dir","type":"ldap","url":"ldaps://ldap.example.com","bind_dn":"cn=svc","bind_password":"env:BP","base_dn":"dc=x"}]}`
	ps, err := LoadFile("/cfg", getenv, read)
	if err != nil || ps[0].ClientSecret != "shh" || ps[1].Filter != "(uid=%s)" || ps[1].SubjectAttr != "entryUUID" {
		t.Fatalf("%v %+v", err, ps)
	}
	for name, bad := range map[string]string{
		"plain secret":  `{"providers":[{"name":"a","type":"oidc","issuer":"https://i.example","client_id":"x","client_secret":"plainvalue"}]}`,
		"unset env":     `{"providers":[{"name":"a","type":"oidc","issuer":"https://i.example","client_id":"x","client_secret":"env:NOPE"}]}`,
		"reserved name": `{"providers":[{"name":"local","type":"oidc","issuer":"https://i.example","client_id":"x"}]}`,
		"http issuer":   `{"providers":[{"name":"a","type":"oidc","issuer":"http://i.example","client_id":"x"}]}`,
		"plain ldap":    `{"providers":[{"name":"a","type":"ldap","url":"ldap://h","bind_dn":"x","bind_password":"env:BP","base_dn":"y"}]}`,
		"bad filter":    `{"providers":[{"name":"a","type":"ldap","url":"ldaps://h","bind_dn":"x","bind_password":"env:BP","base_dn":"y","filter":"(uid=%s)(x=%s)"}]}`,
		"unknown field": `{"providers":[{"name":"a","type":"oidc","issuer":"https://i.example","client_id":"x","secret":"v"}]}`,
		"duplicate":     `{"providers":[{"name":"a","type":"oidc","issuer":"https://i.example","client_id":"x"},{"name":"a","type":"oidc","issuer":"https://i.example","client_id":"x"}]}`,
		"empty":         `{"providers":[]}`,
		"endpoint http": `{"providers":[{"name":"a","type":"oidc","issuer":"https://i.example","client_id":"x","token_url":"http://i.example/t"}]}`,
		"trailing json": `{"providers":[{"name":"a","type":"oidc","issuer":"https://i.example","client_id":"x"}]} {}`,
	} {
		cfg = bad
		_, err := LoadFile("/cfg", getenv, read)
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "plainvalue") || strings.Contains(err.Error(), "shh") {
			t.Errorf("%s: the error shows a value: %v", name, err)
		}
	}
}

var cfg string

func TestSanitisers(t *testing.T) {
	if got := cleanText("\x1b[31mBob\x07\u202e{x}"); got != "Bob{x}" {
		t.Errorf("cleanText: %q", got)
	}
	if got := cleanText(strings.Repeat("é", 100)); len(got) != 64 {
		t.Errorf("cleanText cut: %d bytes", len(got))
	}
	hosts := map[string]bool{"id.example.com": true}
	for raw, want := range map[string]bool{
		"https://id.example.com/activate":                    true,
		"http://id.example.com/activate":                     false,
		"https://evil.example/activate":                      false,
		"https://id.example.com/a\x1b[1m":                    false,
		"https://u:p@id.example.com/":                        false,
		"https://id.example.com/" + strings.Repeat("a", 200): false,
		"https://id.example.com/{red}":                       false,
	} {
		if _, ok := cleanURL(raw, hosts); ok != want {
			t.Errorf("cleanURL(%q) = %v", raw, ok)
		}
	}
	for c, want := range map[string]bool{"ABCD-1234": true, "AB CD": false, "": false, "A\x00": false, strings.Repeat("A", 33): false} {
		if _, ok := cleanCode(c); ok != want {
			t.Errorf("cleanCode(%q) = %v", c, ok)
		}
	}
}

func TestIntervalIsClamped(t *testing.T) {
	f := newFake(t)
	s := f.service(t, nil, Settings{})
	for iv, want := range map[int64]time.Duration{1 << 62: maxInterval, 3600: maxInterval, 7: 7 * time.Second, -5: 5 * time.Millisecond, 0: 5 * time.Millisecond} {
		f.interval = iv
		fl, err := s.Admit(context.Background(), "corp", KindOIDC, 1, "10.0.0.1", "lode/daemons/login.lua")
		if err != nil {
			t.Fatal(err)
		}
		if _, c := s.Begin(fl); c != "" {
			t.Fatal(c)
		}
		if fl.interval != want {
			t.Errorf("interval %d gave %v, want %v", iv, fl.interval, want)
		}
		fl.Done("")
	}
}

// Our own concurrency limit refusing a poll is not the provider failing.
func TestLocalRefusalIsNotAFailure(t *testing.T) {
	f := newFake(t)
	s := f.service(t, nil, Settings{Concurrency: 1, MaxFlowsPerIP: 100})
	f.answer(`{"error":"authorization_pending"}`, idAnswer(f.token(map[string]any{}, f.good(nil))))
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fl, err := s.Admit(context.Background(), "corp", KindOIDC, 1, fmt.Sprintf("10.0.0.%d", i), "lode/daemons/login.lua")
			if err != nil {
				t.Error(err)
				return
			}
			info, bc := s.Begin(fl)
			for bc == Unavailable { // Begin shares the one slot too
				fl.Done("")
				if fl, err = s.Admit(context.Background(), "corp", KindOIDC, 1, fmt.Sprintf("10.0.0.%d", i), "lode/daemons/login.lua"); err != nil {
					t.Error(err)
					return
				}
				info, bc = s.Begin(fl)
			}
			wf, err := s.Claim(info.Ticket, "lode/daemons/login.lua")
			if err != nil {
				t.Error(err)
				return
			}
			_, wc := s.Wait(wf)
			wf.Done(string(wc))
			if wc == Unavailable {
				t.Error("a local refusal ended a sign-in")
			}
		}()
	}
	wg.Wait()
}

func TestRequestClass(t *testing.T) {
	for _, c := range []struct {
		status int
		err    error
		want   string
	}{{200, nil, "2xx"}, {401, nil, "4xx"}, {503, nil, "5xx"}, {0, errors.New("x"), "error"}} {
		if got := requestClass(c.status, c.err); got != c.want {
			t.Errorf("%d %v: %q, want %q", c.status, c.err, got, c.want)
		}
	}
}
