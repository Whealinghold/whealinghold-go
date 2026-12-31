package httpx

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Fixed limits. The operator sets the rest in Config.
const (
	MaxURL         = 2048
	MaxHeaders     = 16
	MaxHeaderBytes = 4096 // names and values together
	UserAgent      = "Wheal"
)

// Resolver looks up a host name. *net.Resolver has this method.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Config is the operator's settings. Zero limits are replaced by the defaults.
type Config struct {
	Policy  *Policy
	Secrets map[string]string // name -> value; never printed
	// Bindings limits a secret to some hosts. A secret with no entry may go to any
	// allowed host.
	Bindings map[string]Binding

	Timeout     time.Duration // whole call, including the body
	MaxRequest  int           // request body bytes
	MaxResponse int64         // response body bytes; more is an error, not a truncation
	Concurrency int           // calls in flight at once
	Rate        float64       // calls per second per host
	Burst       int
	Resolver    Resolver       // nil is the system resolver
	RootCAs     *x509.CertPool // nil is the system pool; verification is always on
	Now         func() time.Time
	OnResult    func(denied, failed bool, took time.Duration)           // metrics hook, may be nil
	OnCall      func(host string, denied bool, status int, failed bool) // per-call hook for metrics; host is "" when denied; may be nil
	OnReject    func(reason string)                                     // a call refused by our own limits: "rate" or "concurrency"; may be nil
}

// Request is one call. A header value is Value, or the secret named Secret with Prefix
// put in front ("Bearer "). The URL is URL, or the secret named URLSecret.
type Request struct {
	Method, URL, URLSecret string
	Headers                []Header
	Body                   []byte
	Caller                 string // lib file, for the log
}

type Header struct{ Name, Value, Secret, Prefix string }

type Response struct {
	Status  int
	Headers map[string]string // allowlisted, lower-case names
	Body    []byte
}

// Error is what the lib may be told. Msg never holds a URL, header or secret.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func fail(format string, a ...any) error { return &Error{fmt.Sprintf(format, a...)} }

var errBlockedIP = errors.New("blocked address")

// Client sends the requests. It is safe for concurrent use.
type Client struct {
	cfg  Config
	tr   *http.Transport
	hc   *http.Client
	sem  chan struct{}
	mu   sync.Mutex
	rate map[string]*bucket
	// dialHook, tests only: maps the address about to be dialled, to stand in for a
	// name that answers differently at connect time. Nil in production.
	dialHook func(string) string
}

type bucket struct {
	tokens float64
	last   time.Time
}

// New builds a client with defaults filled in. Policy must be set.
func New(cfg Config) (*Client, error) {
	if cfg.Policy == nil {
		return nil, errors.New("httpx: no policy")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	if cfg.MaxRequest <= 0 {
		cfg.MaxRequest = 64 << 10
	}
	if cfg.MaxResponse <= 0 {
		cfg.MaxResponse = 1 << 20
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 4
	}
	if cfg.Rate <= 0 {
		cfg.Rate = 1
	}
	if cfg.Burst <= 0 {
		cfg.Burst = 5
	}
	if cfg.Resolver == nil {
		cfg.Resolver = net.DefaultResolver
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	for name, v := range cfg.Secrets {
		if !validSecretName(name) || v == "" || strings.ContainsAny(v, "\r\n\x00") {
			return nil, fmt.Errorf("httpx: secret %q is empty or has control characters", name)
		}
	}
	c := &Client{cfg: cfg, sem: make(chan struct{}, cfg.Concurrency), rate: map[string]*bucket{}}
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: SafeControl(cfg.Policy)}
	c.tr = &http.Transport{
		Proxy:                  nil, // never HTTP_PROXY from the environment
		DialContext:            c.dial(dialer),
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: cfg.RootCAs},
		TLSHandshakeTimeout:    5 * time.Second,
		DisableKeepAlives:      true, // no idle connection outlives the call
		DisableCompression:     true,
		MaxResponseHeaderBytes: 16 << 10,
		ForceAttemptHTTP2:      false,
	}
	c.hc = &http.Client{
		Transport:     c.tr,
		Jar:           nil, // no cookies
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return c, nil
}

func validSecretName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

// control runs on the address the socket is really about to connect to, so a name
// that resolves differently a second time cannot get around the check.
func (c *Client) control(network, address string, rc syscall.RawConn) error {
	return SafeControl(c.cfg.Policy)(network, address, rc)
}

// SafeControl is a net.Dialer Control function that refuses an address the policy blocks.
func SafeControl(p *Policy) func(string, string, syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || p.CheckIP(ap.Addr()) != nil {
			return errBlockedIP
		}
		return nil
	}
}

// IsBlocked reports whether err came from SafeDial or SafeControl refusing an address.
func IsBlocked(err error) bool { return errors.Is(err, errBlockedIP) }

func (c *Client) dial(d *net.Dialer) func(context.Context, string, string) (net.Conn, error) {
	return SafeDial(c.cfg.Policy, c.cfg.Resolver, d, func(t string) string {
		if c.dialHook != nil {
			return c.dialHook(t)
		}
		return t
	})
}

// SafeDial returns a dial function that resolves once, refuses the whole call if any
// answer is blocked, and dials the addresses as literals. d should have SafeControl as
// its Control, which checks each address again. hook may be nil (tests only).
func SafeDial(p *Policy, r Resolver, d *net.Dialer, hook func(string) string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		var ips []netip.Addr
		if a, err := netip.ParseAddr(host); err == nil {
			ips = []netip.Addr{a}
		} else if ips, err = r.LookupNetIP(ctx, "ip", host); err != nil || len(ips) == 0 {
			return nil, errors.New("lookup failed")
		}
		for _, a := range ips {
			if p.CheckIP(a) != nil {
				return nil, errBlockedIP
			}
		}
		var last error
		for _, a := range ips {
			target := net.JoinHostPort(a.String(), port)
			if hook != nil {
				target = hook(target)
			}
			conn, err := d.DialContext(ctx, network, target)
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
}

// responseHeaders are the only response headers the lib sees.
var responseHeaders = map[string]bool{
	"content-type": true, "content-length": true, "content-language": true, "retry-after": true,
	"date": true, "etag": true, "last-modified": true, "cache-control": true,
	"x-ratelimit-limit": true, "x-ratelimit-remaining": true, "x-ratelimit-reset": true,
}

var methods = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true}

// forbidden request headers: the lib may not set them at all, secret or not.
func forbiddenHeader(n string) bool {
	switch n {
	case "host", "cookie", "cookie2", "content-length", "transfer-encoding", "connection", "keep-alive",
		"te", "trailer", "upgrade", "accept-encoding", "user-agent", "expect", "forwarded", "via",
		"x-forwarded-for", "x-forwarded-host", "x-forwarded-proto", "x-real-ip", "set-cookie":
		return true
	}
	return strings.HasPrefix(n, "proxy-") || strings.HasPrefix(n, "sec-")
}

func validHeaderName(n string) bool {
	if n == "" || len(n) > 128 {
		return false
	}
	for _, r := range n {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func validHeaderValue(v string) bool {
	for i := range len(v) {
		if v[i] < 0x20 && v[i] != '\t' || v[i] == 0x7f {
			return false
		}
	}
	return true
}

func (c *Client) reject(reason string) {
	if c.cfg.OnReject != nil {
		c.cfg.OnReject(reason)
	}
}

// IsLocalRefusal says whether err is this client's own rate or concurrency limit, not a
// failure of the remote host.
func IsLocalRefusal(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Msg == "rate limited" || e.Msg == "busy")
}

// Do sends r. It returns a *Error for anything the lib may be told about.
func (c *Client) Do(ctx context.Context, r Request) (resp Response, err error) {
	start := c.cfg.Now()
	host, denied := "", false
	defer func() {
		status := resp.Status
		reason := ""
		if err != nil {
			reason = err.Error()
		}
		if c.cfg.OnCall != nil {
			h := host
			if denied {
				h = ""
			}
			c.cfg.OnCall(h, denied, status, err != nil)
		}
		if c.cfg.OnResult != nil {
			c.cfg.OnResult(denied, err != nil, c.cfg.Now().Sub(start))
		}
		// One line, no URL, query, header or body: a path or query may hold a token.
		slog.Info("http_request", "host", host, "method", r.Method, "status", status, "bytes", len(resp.Body),
			"ms", c.cfg.Now().Sub(start).Milliseconds(), "caller", r.Caller, "error", reason)
	}()

	if err := c.checkRequest(&r); err != nil {
		return resp, err
	}
	method := r.Method
	raw, err := c.resolveURL(r)
	if err != nil {
		return resp, err
	}
	u, perr := url.Parse(raw)
	if perr != nil || len(raw) > MaxURL || !validHeaderValue(raw) || strings.ContainsAny(raw, " ") {
		return resp, fail("bad request: bad url")
	}
	if u.Host != "" {
		host = strings.ToLower(u.Hostname())
	}
	if perr := c.cfg.Policy.CheckURL(u); perr != nil {
		denied = true
		return resp, fail("denied: %s", perr)
	}
	if !c.bound(r, host) {
		denied = true
		return resp, fail("denied: secret not allowed for this host")
	}
	hdr, err := c.buildHeaders(r.Headers)
	if err != nil {
		return resp, err
	}
	if err := c.allow(host); err != nil {
		c.reject("rate")
		return resp, err
	}
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	default:
		c.reject("concurrency")
		return resp, fail("busy")
	}

	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	u.Fragment = ""
	req, rerr := http.NewRequestWithContext(ctx, method, u.String(), strings.NewReader(string(r.Body)))
	if rerr != nil {
		return resp, fail("bad request")
	}
	if len(r.Body) == 0 {
		req.Body, req.ContentLength = http.NoBody, 0
	}
	req.Header = hdr
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept-Encoding", "identity")
	res, derr := c.hc.Do(req)
	if derr != nil {
		return resp, c.classify(ctx, derr, &denied)
	}
	defer res.Body.Close()
	return c.readResponse(ctx, res, r, &denied)
}

// checkRequest upper-cases the method and checks it and the body.
func (c *Client) checkRequest(r *Request) error {
	r.Method = strings.ToUpper(r.Method)
	if !methods[r.Method] {
		return fail("bad request: method must be GET, POST, PUT, PATCH, DELETE or HEAD")
	}
	if len(r.Body) > c.cfg.MaxRequest {
		return fail("bad request: body is too big")
	}
	if len(r.Body) > 0 && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		return fail("bad request: %s takes no body", r.Method)
	}
	return nil
}

// readResponse reads a capped body and the allowed headers, with the secrets scrubbed.
func (c *Client) readResponse(ctx context.Context, res *http.Response, r Request, denied *bool) (resp Response, err error) {
	if enc := res.Header.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
		return resp, fail("failed: unsupported content encoding")
	}
	if res.ContentLength > c.cfg.MaxResponse {
		return resp, fail("failed: response is too big")
	}
	body, rerr := io.ReadAll(io.LimitReader(res.Body, c.cfg.MaxResponse+1))
	if rerr != nil {
		return resp, c.classify(ctx, rerr, denied)
	}
	if int64(len(body)) > c.cfg.MaxResponse {
		return resp, fail("failed: response is too big")
	}
	resp = Response{Status: res.StatusCode, Headers: map[string]string{}, Body: c.scrub(r, body)}
	for k, v := range res.Header {
		if k = strings.ToLower(k); responseHeaders[k] {
			resp.Headers[k] = string(c.scrub(r, []byte(strings.Join(v, ", "))))
		}
	}
	return resp, nil
}

// classify turns a transport error into a fixed sentence. The cause may hold the URL.
func (c *Client) classify(ctx context.Context, err error, denied *bool) error {
	switch {
	case errors.Is(err, errBlockedIP):
		*denied = true
		return fail("denied: %s", ErrIPDenied)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fail("failed: timeout")
	case ctx.Err() != nil:
		return fail("failed: cancelled")
	}
	return fail("failed: request error")
}

// scrub hides the secrets this call sent, in case the server echoes them back.
func (c *Client) scrub(r Request, b []byte) []byte {
	names := []string{r.URLSecret}
	for _, h := range r.Headers {
		names = append(names, h.Secret)
	}
	s := string(b)
	for _, n := range names {
		if v := c.cfg.Secrets[n]; v != "" && strings.Contains(s, v) {
			s = strings.ReplaceAll(s, v, "[redacted]")
		}
	}
	return []byte(s)
}

// bound reports whether every secret this call uses may go to host. The error the lib
// gets is fixed, so it never shows the secret or its binding.
func (c *Client) bound(r Request, host string) bool {
	names := []string{r.URLSecret}
	for _, h := range r.Headers {
		names = append(names, h.Secret)
	}
	for _, n := range names {
		if b, ok := c.cfg.Bindings[n]; ok && n != "" && !b.Allows(host) {
			return false
		}
	}
	return true
}

func (c *Client) resolveURL(r Request) (string, error) {
	switch {
	case r.URLSecret != "" && r.URL != "":
		return "", fail("bad request: give url or a secret, not both")
	case r.URLSecret != "":
		v, ok := c.cfg.Secrets[r.URLSecret]
		if !ok {
			return "", fail("bad request: unknown secret")
		}
		return v, nil
	case r.URL == "":
		return "", fail("bad request: no url")
	}
	return r.URL, nil
}

func (c *Client) buildHeaders(hs []Header) (http.Header, error) {
	if len(hs) > MaxHeaders {
		return nil, fail("bad request: too many headers")
	}
	out, size := http.Header{}, 0
	for _, h := range hs {
		name := strings.ToLower(h.Name)
		if !validHeaderName(name) {
			return nil, fail("bad request: bad header name")
		}
		if forbiddenHeader(name) {
			return nil, fail("bad request: header %s is not allowed", name)
		}
		val := h.Value
		if h.Secret != "" {
			s, ok := c.cfg.Secrets[h.Secret]
			if !ok {
				return nil, fail("bad request: unknown secret")
			}
			if !validHeaderValue(h.Prefix) {
				return nil, fail("bad request: bad header value")
			}
			val = h.Prefix + s
		} else if name == "authorization" {
			return nil, fail("bad request: authorization must come from a secret")
		}
		if !validHeaderValue(val) {
			return nil, fail("bad request: bad header value")
		}
		if size += len(name) + len(val); size > MaxHeaderBytes {
			return nil, fail("bad request: headers are too big")
		}
		out.Add(name, val)
	}
	return out, nil
}

// allow takes one token from host's bucket.
func (c *Client) allow(host string) error {
	now := c.cfg.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.rate) > 1024 { // wildcard rules allow unbounded host names
		c.rate = map[string]*bucket{}
	}
	b := c.rate[host]
	if b == nil {
		b = &bucket{tokens: float64(c.cfg.Burst), last: now}
		c.rate[host] = b
	}
	b.tokens = min(float64(c.cfg.Burst), b.tokens+now.Sub(b.last).Seconds()*c.cfg.Rate)
	b.last = now
	if b.tokens < 1 {
		return fail("rate limited")
	}
	b.tokens--
	return nil
}

// SortHeaders orders headers by name so a table walk is deterministic.
func SortHeaders(hs []Header) { sort.Slice(hs, func(i, j int) bool { return hs[i].Name < hs[j].Name }) }

// Close drops idle connections.
func (c *Client) Close() { c.tr.CloseIdleConnections() }

// Concurrency is how many calls may be in flight at once.
func (c *Client) Concurrency() int { return cap(c.sem) }
