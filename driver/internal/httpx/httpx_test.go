package httpx

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeResolver struct {
	mu      sync.Mutex
	answers map[string][][]netip.Addr // per host: one answer per call, the last repeats
	calls   map[string]int
}

func (f *fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	a := f.answers[host]
	if len(a) == 0 {
		return nil, errors.New("no such host")
	}
	i := min(f.calls[host], len(a)-1)
	f.calls[host]++
	return a[i], nil
}

func ips(s ...string) []netip.Addr {
	var out []netip.Addr
	for _, x := range s {
		out = append(out, netip.MustParseAddr(x))
	}
	return out
}

// logs captures the default logger for the test.
func logs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&b, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &b
}

func policy(t *testing.T, hosts, ipl []string) *Policy {
	t.Helper()
	p, err := ParseAllow(hosts, ipl)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// local starts a plain http server and a client that may reach it (its address is
// listed, so loopback is allowed for it only).
func local(t *testing.T, h http.HandlerFunc, mod func(*Config)) (*Client, string) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	cfg := Config{Policy: policy(t, []string{"http://" + host}, nil)}
	if mod != nil {
		mod(&cfg)
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c, srv.URL
}

func get(c *Client, u string) (Response, error) {
	return c.Do(context.Background(), Request{Method: "GET", URL: u})
}

func TestCheckURL(t *testing.T) {
	p := policy(t, []string{"api.example.com", "*.hooks.test", "http://plain.test", "svc.test:8443", "[::1]:9"}, nil)
	for _, tc := range []struct {
		url string
		ok  bool
	}{
		{"https://api.example.com/x?y=1", true},
		{"https://API.example.com./x", true},
		{"https://api.example.com:443/", true},
		{"https://api.example.com:8443/", false}, // other port than the default
		{"http://api.example.com/", false},       // https only unless listed
		{"https://example.com/", false},
		{"https://evilapi.example.com/", false},
		{"https://api.example.com.evil.test/", false},
		{"https://a.hooks.test/", true},
		{"https://a.b.hooks.test/", true},
		{"https://hooks.test/", false}, // the wildcard excludes the apex
		{"https://xhooks.test/", false},
		{"http://plain.test/", true},
		{"https://plain.test/", true},
		{"http://plain.test:81/", false},
		{"https://svc.test:8443/", true},
		{"https://svc.test/", false},
		{"http://[::1]:9/", false}, // plain http not listed for it
		{"https://[::1]:9/", true},
		{"ftp://api.example.com/", false},
		{"https://user:pw@api.example.com/", false},
		{"https://user@api.example.com/", false},
		{"https://api.exämple.com/", false},
		{"https:///path", false},
	} {
		u, err := url.Parse(tc.url)
		if err != nil {
			t.Fatal(tc.url, err)
		}
		if got := p.CheckURL(u) == nil; got != tc.ok {
			t.Errorf("%s: allowed=%v, want %v", tc.url, got, tc.ok)
		}
	}
}

func TestParseAllowBad(t *testing.T) {
	for _, e := range []string{"", "*.", "a b", "exa_mple.com", "x:0", "x:99999", "*.1.2.3.4", "ex..com", "ünï.test"} {
		if _, err := ParseAllow([]string{e}, nil); err == nil {
			t.Errorf("%q accepted", e)
		}
	}
	if _, err := ParseAllow(nil, []string{"nope"}); err == nil {
		t.Error("bad ip accepted")
	}
}

func TestBlockedClasses(t *testing.T) {
	deny := []string{
		"127.0.0.1", "127.255.255.254", "10.0.0.1", "10.255.255.255", "172.16.0.1", "172.31.255.255",
		"192.168.1.1", "169.254.169.254", "169.254.0.1", "100.64.0.1", "100.127.255.255", "0.0.0.0", "0.1.2.3",
		"224.0.0.1", "239.255.255.255", "255.255.255.255", "240.0.0.1",
		"::1", "::", "fc00::1", "fd12:3456::1", "fe80::1", "febf::1", "ff02::1",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "::ffff:192.168.0.1", "::ffff:100.64.0.1",
		"64:ff9b::7f00:1", "2002:7f00:1::1", "::7f00:1",
	}
	for _, s := range deny {
		if err := policy(t, nil, nil).CheckIP(netip.MustParseAddr(s)); err == nil {
			t.Errorf("%s allowed", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "1.1.1.1", "172.15.255.255", "172.32.0.1", "100.63.255.255", "100.128.0.1", "2606:4700::1111", "::ffff:8.8.8.8"} {
		if err := policy(t, nil, nil).CheckIP(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s refused", s)
		}
	}
	// the operator can list an address, a mapped form of it, or a range
	p := policy(t, nil, []string{"10.1.2.3", "192.168.0.0/16", "fd00::/8"})
	for _, s := range []string{"10.1.2.3", "::ffff:10.1.2.3", "192.168.9.9", "fd12::1"} {
		if p.CheckIP(netip.MustParseAddr(s)) != nil {
			t.Errorf("listed %s refused", s)
		}
	}
	if p.CheckIP(netip.MustParseAddr("10.1.2.4")) == nil {
		t.Error("unlisted neighbour allowed")
	}
}

func TestGetBasics(t *testing.T) {
	var gotUA, gotCookie, gotHost string
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { proxied.Add(1) }))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("http_proxy", proxy.URL)
	c, u := local(t, func(w http.ResponseWriter, r *http.Request) {
		gotUA, gotCookie, gotHost = r.UserAgent(), r.Header.Get("Cookie"), r.Host
		http.SetCookie(w, &http.Cookie{Name: "a", Value: "b"})
		w.Header().Set("X-Internal", "secret-ish")
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("hello"))
	}, nil)
	for range 2 { // the second call would carry a cookie if there were a jar
		res, err := get(c, u+"/p?q=1")
		if err != nil || res.Status != 200 || string(res.Body) != "hello" {
			t.Fatalf("%+v %v", res, err)
		}
		if res.Headers["content-type"] != "text/plain" || res.Headers["x-internal"] != "" || res.Headers["set-cookie"] != "" {
			t.Fatalf("headers %v", res.Headers)
		}
	}
	if gotUA != "Wheal" || gotCookie != "" || gotHost == "" {
		t.Fatalf("ua %q cookie %q", gotUA, gotCookie)
	}
	if proxied.Load() != 0 {
		t.Fatal("HTTP_PROXY was used")
	}
	if c.tr.Proxy != nil { // Go skips proxies for loopback targets, so the server test above cannot see this
		t.Fatal("the transport may use a proxy")
	}
}

func TestMethodsAndBody(t *testing.T) {
	var method, body string
	c, u := local(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		method, body = r.Method, string(b)
	}, func(c *Config) { c.MaxRequest = 8; c.Rate, c.Burst = 1000, 1000 })
	do := func(m, b string) error {
		_, err := c.Do(context.Background(), Request{Method: m, URL: u, Body: []byte(b)})
		return err
	}
	if err := do("post", "12345678"); err != nil || method != "POST" || body != "12345678" {
		t.Fatal(err, method, body)
	}
	for _, tc := range []struct{ m, b string }{{"POST", "123456789"}, {"TRACE", ""}, {"CONNECT", ""}, {"", ""}, {"GET", "x"}, {"HEAD", "x"}} {
		if do(tc.m, tc.b) == nil {
			t.Errorf("%q with %q accepted", tc.m, tc.b)
		}
	}
	for _, m := range []string{"PUT", "PATCH", "DELETE", "HEAD"} {
		if err := do(m, ""); err != nil {
			t.Errorf("%s: %v", m, err)
		}
	}
}

func TestDeniedHostNeverDials(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	_, port, _ := strings.Cut(strings.TrimPrefix(srv.URL, "http://"), ":")
	res := &fakeResolver{answers: map[string][][]netip.Addr{
		"api.example.com": {ips("127.0.0.1")},
		"mixed.test":      {ips("8.8.8.8", "10.0.0.5")},
	}}
	c, err := New(Config{Policy: policy(t, []string{"http://api.example.com:" + port, "http://mixed.test:" + port}, nil), Resolver: res})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"api.example.com", "mixed.test", "other.test"} {
		_, err := get(c, "http://"+h+":"+port+"/")
		if err == nil {
			t.Errorf("%s reached", h)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("server hit %d times", hits.Load())
	}
}

// A name with a blocked answer is refused, and the socket-level check refuses a blocked
// address whatever the resolver said.
func TestRebinding(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	_, port, _ := strings.Cut(strings.TrimPrefix(srv.URL, "http://"), ":")
	res := &fakeResolver{answers: map[string][][]netip.Addr{"rebind.test": {ips("203.0.113.9", "127.0.0.1")}}}
	c, _ := New(Config{Policy: policy(t, []string{"http://rebind.test:" + port}, nil), Resolver: res})
	// One blocked answer refuses the whole call before any socket opens, so the public
	// address (203.0.113.9) is never dialled.
	if _, err := get(c, "http://rebind.test:"+port+"/"); err == nil || !strings.HasPrefix(err.Error(), "denied") {
		t.Fatalf("rebind: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatal("private address reached")
	}
	// The socket-level check refuses a blocked address whatever the resolver said before.
	for _, a := range []string{"127.0.0.1:80", "[::1]:80", "10.0.0.1:80", "169.254.169.254:80", "[::ffff:10.0.0.1]:80", "junk"} {
		if c.control("tcp", a, nil) == nil {
			t.Errorf("control let %s through", a)
		}
	}
	if c.control("tcp", "8.8.8.8:443", nil) != nil {
		t.Error("control refused a public address")
	}
}

func TestNoRedirects(t *testing.T) {
	var second atomic.Int32
	c, u := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/next" {
			second.Add(1)
			return
		}
		http.Redirect(w, r, "/next", http.StatusFound)
	}, nil)
	res, err := get(c, u)
	if err != nil || res.Status != 302 || second.Load() != 0 {
		t.Fatalf("%+v %v %d", res, err, second.Load())
	}
	if _, ok := res.Headers["location"]; ok {
		t.Fatal("location header exposed")
	}
}

func TestResponseCap(t *testing.T) {
	big := strings.Repeat("x", 1000)
	c, u := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chunked" {
			for range 100 {
				io.WriteString(w, big)
				w.(http.Flusher).Flush()
			}
			return
		}
		io.WriteString(w, big)
	}, func(c *Config) { c.MaxResponse = 1000; c.Rate, c.Burst = 1000, 1000 })
	if res, err := get(c, u); err != nil || len(res.Body) != 1000 {
		t.Fatalf("exact fit: %d %v", len(res.Body), err)
	}
	if _, err := get(c, u+"/chunked"); err == nil || !strings.Contains(err.Error(), "too big") {
		t.Fatalf("chunked: %v", err)
	}
	c.cfg.MaxResponse = 999
	if _, err := get(c, u); err == nil || !strings.Contains(err.Error(), "too big") {
		t.Fatalf("content-length: %v", err)
	}
}

func TestGzipBomb(t *testing.T) {
	var sent atomic.Int64
	c, u := local(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		z.Write(make([]byte, 8<<20))
		z.Close()
		sent.Store(int64(b.Len()))
		w.Write(b.Bytes())
	}, nil)
	res, err := get(c, u)
	if err == nil || len(res.Body) != 0 {
		t.Fatalf("encoded body accepted: %d %v", len(res.Body), err)
	}
	if sent.Load() > 1<<20 {
		t.Fatal("test bomb is not small on the wire")
	}
}

func TestTimeout(t *testing.T) {
	c, u := local(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}, func(c *Config) { c.Timeout = 100 * time.Millisecond })
	start := time.Now()
	if _, err := get(c, u); err == nil || !strings.Contains(err.Error(), "timeout") || time.Since(start) > time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
}

func TestCancel(t *testing.T) {
	c, u := local(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, nil)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := c.Do(ctx, Request{Method: "GET", URL: u}); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatal(err)
	}
}

func TestConcurrencyLimit(t *testing.T) {
	rejected := make(chan string, 4)
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	c, u := local(t, func(w http.ResponseWriter, r *http.Request) { started <- struct{}{}; <-release }, func(c *Config) {
		c.Concurrency, c.Rate, c.Burst = 2, 1000, 1000
		c.OnReject = func(r string) { rejected <- r }
	})
	errs := make(chan error, 2)
	for range 2 {
		go func() { _, err := get(c, u); errs <- err }()
	}
	<-started
	<-started
	if _, err := get(c, u); err == nil || err.Error() != "busy" {
		t.Fatalf("third call: %v", err)
	}
	if r := <-rejected; r != "concurrency" {
		t.Errorf("reject reason %q", r)
	}
	close(release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := get(c, u); err != nil { // slots came back
		t.Fatal(err)
	}
}

func TestRateLimit(t *testing.T) {
	now := time.Unix(1000, 0)
	var rejects []string
	var results int
	c, u := local(t, func(http.ResponseWriter, *http.Request) {}, func(c *Config) {
		c.Rate, c.Burst, c.Now = 1, 2, func() time.Time { return now }
		c.OnReject = func(r string) { rejects = append(rejects, r) }
		c.OnResult = func(_, _ bool, took time.Duration) {
			results++
			if took < 0 {
				t.Errorf("negative duration %v", took)
			}
		}
	})
	for range 2 {
		if _, err := get(c, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := get(c, u); err == nil || err.Error() != "rate limited" {
		t.Fatalf("third: %v", err)
	}
	if len(rejects) != 1 || rejects[0] != "rate" || results != 3 {
		t.Errorf("rejects %v, results %d: a rate-limited call is still a result", rejects, results)
	}
	now = now.Add(1500 * time.Millisecond)
	if _, err := get(c, u); err != nil {
		t.Fatalf("after refill: %v", err)
	}
	if _, err := get(c, u); err == nil {
		t.Fatal("refill was too generous")
	}
}

func TestHeaders(t *testing.T) {
	var got http.Header
	c, u := local(t, func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone() }, func(c *Config) {
		c.Rate, c.Burst = 1000, 1000
		c.Secrets = map[string]string{"tok": "s3cr3t-token"}
	})
	do := func(hs ...Header) error {
		_, err := c.Do(context.Background(), Request{Method: "GET", URL: u, Headers: hs})
		return err
	}
	if err := do(Header{Name: "X-Thing", Value: "1"}, Header{Name: "Authorization", Secret: "tok", Prefix: "Bearer "}); err != nil {
		t.Fatal(err)
	}
	if got.Get("X-Thing") != "1" || got.Get("Authorization") != "Bearer s3cr3t-token" {
		t.Fatalf("%v", got)
	}
	for _, n := range []string{"Host", "Cookie", "Proxy-Authorization", "Proxy-Foo", "Content-Length", "Transfer-Encoding", "Connection",
		"Authorization", "User-Agent", "Accept-Encoding", "X-Forwarded-For", "Te", "Upgrade", "bad name", "", "x\r\ny"} {
		if err := do(Header{Name: n, Value: "v"}); err == nil {
			t.Errorf("header %q accepted", n)
		}
	}
	for _, v := range []string{"a\r\nX-Evil: 1", "a\nb", "a\x00b", "a\x7fb"} {
		if err := do(Header{Name: "X-A", Value: v}); err == nil {
			t.Errorf("value %q accepted", v)
		}
	}
	var many []Header
	for i := range MaxHeaders + 1 {
		many = append(many, Header{Name: "x-" + strings.Repeat("a", i+1), Value: "1"})
	}
	if do(many...) == nil {
		t.Error("too many headers")
	}
	if do(Header{Name: "x-a", Value: strings.Repeat("v", MaxHeaderBytes)}) == nil {
		t.Error("headers too big")
	}
}

func TestSecrets(t *testing.T) {
	const tok = "TOPSECRET-abc123"
	buf := logs(t)
	var gotPath, gotAuth string
	c, u := local(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.RequestURI(), r.Header.Get("Authorization")
		io.WriteString(w, "you sent "+r.Header.Get("Authorization")+" to "+r.URL.Path) // an echoing server
		w.Header().Set("Etag", tok)
	}, nil)
	c.cfg.Secrets = map[string]string{"api": tok, "hook": u + "/hooks/" + tok + "?k=" + tok}
	res, err := c.Do(context.Background(), Request{Method: "GET", URLSecret: "hook",
		Headers: []Header{{Name: "Authorization", Secret: "api", Prefix: "Bearer "}}, Caller: "lib/x.lua"})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/hooks/"+tok+"?k="+tok || gotAuth != "Bearer "+tok {
		t.Fatalf("not substituted: %q %q", gotPath, gotAuth)
	}
	if strings.Contains(string(res.Body), tok) {
		t.Fatalf("echoed secret reached the lib: %q", res.Body)
	}
	// errors: unknown names, both url and secret, blocked host through a secret url
	c.cfg.Secrets["bad"] = "https://evil.test/hooks/" + tok
	for _, r := range []Request{
		{Method: "GET", URL: u, Headers: []Header{{Name: "Authorization", Secret: "nope"}}},
		{Method: "GET", URLSecret: "nope"},
		{Method: "GET", URL: u, URLSecret: "api"},
		{Method: "GET", URLSecret: "bad"},
		{Method: "GET", URLSecret: "api"}, // a token is not a url
	} {
		_, err := c.Do(context.Background(), r)
		if err == nil {
			t.Errorf("%+v accepted", r)
		} else if strings.Contains(err.Error(), tok) || strings.Contains(err.Error(), "evil.test") {
			t.Errorf("error leaks: %v", err)
		}
	}
	if !strings.Contains(buf.String(), "http_request") || !strings.Contains(buf.String(), "lib/x.lua") {
		t.Fatalf("no log line: %s", buf)
	}
	if strings.Contains(buf.String(), tok) || strings.Contains(buf.String(), "k=") || strings.Contains(buf.String(), "/hooks") {
		t.Fatalf("log leaks: %s", buf)
	}
}

func TestParseSecrets(t *testing.T) {
	env := func(k string) string { return map[string]string{"A": "va", "E": ""}[k] }
	read := func(p string) ([]byte, error) {
		if p == "/ok" {
			return []byte("vb\n"), nil
		}
		return nil, errors.New("open /nope: no such file with SECRETPATH")
	}
	m, err := ParseSecrets("a=env:A, b=file:/ok", env, read)
	if err != nil || m["a"] != "va" || m["b"] != "vb" {
		t.Fatal(m, err)
	}
	for _, s := range []string{"a=env:E", "a=env:Z", "a=file:/nope", "a=plain", "A=env:A", "a", "=env:A"} {
		if _, err := ParseSecrets(s, env, read); err == nil {
			t.Errorf("%q accepted", s)
		} else if strings.Contains(err.Error(), "SECRETPATH") {
			t.Errorf("error passes the cause on: %v", err)
		}
	}
	if m, err := ParseSecrets("", env, read); err != nil || len(m) != 0 {
		t.Fatal(m, err)
	}
	if _, err := New(Config{Policy: policy(t, nil, nil), Secrets: map[string]string{"a": "x\r\ny"}}); err == nil {
		t.Error("secret with a newline accepted")
	}
}

func TestHTTPSOnlyAndTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "tls") }))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "https://")
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	good, _ := New(Config{Policy: policy(t, []string{host}, nil), RootCAs: pool})
	if res, err := get(good, srv.URL); err != nil || string(res.Body) != "tls" {
		t.Fatalf("%v", err)
	}
	if _, err := get(good, "http://"+host); err == nil { // plain http was not listed
		t.Fatal("plain http allowed")
	}
	bad, _ := New(Config{Policy: policy(t, []string{host}, nil)}) // system roots do not know the test CA
	if _, err := get(bad, srv.URL); err == nil {
		t.Fatal("unverified certificate accepted")
	}
}

func TestBadRequests(t *testing.T) {
	c, u := local(t, func(http.ResponseWriter, *http.Request) {}, nil)
	for _, r := range []Request{
		{Method: "GET"},
		{Method: "GET", URL: "://x"},
		{Method: "GET", URL: u + "/" + strings.Repeat("a", MaxURL)},
		{Method: "GET", URL: u + "/a b"},
		{Method: "GET", URL: u + "/\r\nX: y"},
		{Method: "GET", URL: "http://user:pw@" + strings.TrimPrefix(u, "http://")},
	} {
		if _, err := c.Do(context.Background(), r); err == nil {
			t.Errorf("%q accepted", r.URL)
		}
	}
}

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.DiscardHandler))
	os.Exit(m.Run())
}

func TestParseBindings(t *testing.T) {
	b, err := ParseBindings("a=env:A@x.test|*.y.test, b=file:/f, c=env:C@z.test")
	if err != nil || len(b) != 2 || b["b"] != nil {
		t.Fatal(b, err)
	}
	for h, want := range map[string]bool{"x.test": true, "X.TEST.": true, "a.y.test": true, "y.test": false, "evilx.test": false, "x.test.evil": false} {
		if b["a"].Allows(h) != want {
			t.Errorf("a allows %q = %v", h, !want)
		}
	}
	for _, s := range []string{"a=env:A@", "a=env:A@x.test|", "a=env:A@https://x.test", "a=env:A@x.test:443", "a=env:A@*.", "a=env:A@bad_host"} {
		if _, err := ParseBindings(s); err == nil {
			t.Errorf("%q accepted", s)
		} else if strings.Contains(err.Error(), "x.test") {
			t.Errorf("error shows the binding: %v", err)
		}
	}
	if _, err := ParseBindings("k=env:K@[2001:db8::1]"); err == nil || !strings.Contains(err.Error(), "IPv6") {
		t.Errorf("IPv6 literal error should say IPv6 is unsupported: %v", err)
	}
	// ParseSecrets reads the same text and ignores the tail.
	env := func(string) string { return "v" }
	if m, err := ParseSecrets("a=env:A@x.test", env, nil); err != nil || m["a"] != "v" {
		t.Fatal(m, err)
	}
}

// A secret bound to other hosts is refused before anything is sent, whether it is the
// URL, a header value or a prefix; the error shows neither secret nor binding.
func TestSecretBinding(t *testing.T) {
	const tok = "BOUNDTOKEN-9"
	buf := logs(t)
	var hits atomic.Int32
	c, u := local(t, func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }, nil)
	host := strings.TrimPrefix(u, "http://")
	hostname, _, _ := strings.Cut(host, ":")
	c.cfg.Secrets = map[string]string{"k": tok, "free": "FREE", "url": u + "/x"}
	call := func(r Request) error { _, err := c.Do(context.Background(), r); return err }
	hdr := []Header{{Name: "X-Key", Secret: "k", Prefix: "Key "}}
	c.cfg.Bindings = map[string]Binding{"k": mustBinding(t, "other.test|*.elsewhere.test"), "url": mustBinding(t, "other.test")}
	for _, r := range []Request{
		{Method: "GET", URL: u, Headers: hdr},
		{Method: "GET", URLSecret: "url"},
		{Method: "GET", URL: u, Headers: []Header{{Name: "X-A", Secret: "free"}, hdr[0]}},
	} {
		err := call(r)
		if err == nil || err.Error() != "denied: secret not allowed for this host" {
			t.Errorf("%+v: %v", r, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("server hit %d times", hits.Load())
	}
	// Allowed host, and an unbound secret anywhere, go through.
	c.cfg.Bindings["k"] = mustBinding(t, hostname)
	c.cfg.Bindings["url"] = mustBinding(t, hostname)
	for _, r := range []Request{{Method: "GET", URL: u, Headers: hdr}, {Method: "GET", URLSecret: "url"},
		{Method: "GET", URL: u, Headers: []Header{{Name: "X-A", Secret: "free"}}}} {
		if err := call(r); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	if hits.Load() != 3 {
		t.Fatalf("hits %d", hits.Load())
	}
	if strings.Contains(buf.String(), tok) || strings.Contains(buf.String(), "elsewhere") {
		t.Fatalf("log leaks: %s", buf)
	}
}

func mustBinding(t *testing.T, hosts string) Binding {
	t.Helper()
	b, err := ParseBindings("n=env:N@" + hosts)
	if err != nil {
		t.Fatal(err)
	}
	return b["n"]
}

// The real rebinding order: the resolver answers public once (then private), the call
// is checked against the public answer, and the socket really connects to a private
// address. The connected-IP check in Control must still refuse it.
func TestRebindingAtConnect(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	_, port, _ := strings.Cut(strings.TrimPrefix(srv.URL, "http://"), ":")
	res := &fakeResolver{answers: map[string][][]netip.Addr{"rebind.test": {ips("203.0.113.9"), ips("127.0.0.1")}}}
	c, err := New(Config{Policy: policy(t, []string{"http://rebind.test:" + port}, nil), Resolver: res})
	if err != nil {
		t.Fatal(err)
	}
	c.dialHook = func(string) string { return "127.0.0.1:" + port } // the name now points inside
	_, err = get(c, "http://rebind.test:"+port+"/")
	if err == nil || err.Error() != "denied: "+ErrIPDenied.Error() {
		t.Fatalf("rebind at connect: %v", err)
	}
	if hits.Load() != 0 || res.calls["rebind.test"] != 1 {
		t.Fatalf("hits %d, lookups %d", hits.Load(), res.calls["rebind.test"])
	}
}
