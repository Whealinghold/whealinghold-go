package idp

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
)

// Errors the efun raises at once. Each is a fixed sentence.
var (
	ErrUnknown = errors.New("unknown identity provider")
	ErrKind    = errors.New("this provider does not support that call")
	ErrBusy    = errors.New("busy")
	ErrTicket  = errors.New("bad ticket")
)

// Settings are the operator's limits, and a few hooks for tests and metrics.
type Settings struct {
	Timeout       time.Duration // one call to a provider
	Concurrency   int           // calls in flight to providers, and LDAP checks at once
	MaxFlows      int           // sign-ins and checks at once
	MaxFlowsPerIP int
	FlowTimeout   time.Duration // longest a sign-in may take
	AllowIP       []string      // private addresses a provider may be on

	RootCAs *x509.CertPool   // tests: the CA of a fake provider
	Now     func() time.Time // tests
	// Resolver is for tests; nil is the system resolver.
	Resolver httpx.Resolver
	// DefaultInterval is the poll gap when the provider gives none; SlowDown is added on
	// slow_down. Tests make them small.
	DefaultInterval, SlowDown time.Duration
	// LDAPRate is binds per second per provider (burst 10 times it); 0 means 2.
	LDAPRate float64

	OnReject  func(reason string)                // cap, ip_cap or rate
	OnFlow    func(provider, outcome string)     // a finished sign-in
	OnRequest func(provider, step, class string) // an outbound request: class is 2xx..5xx, error or blocked
	OnLDAP    func(outcome string)               // a finished LDAP check
	OnActive  func(delta int)                    // flows started (+1) and ended (-1)
}

func (s *Settings) fill() {
	if s.Timeout <= 0 {
		s.Timeout = 10 * time.Second
	}
	if s.Concurrency <= 0 {
		s.Concurrency = 4
	}
	if s.MaxFlows <= 0 {
		s.MaxFlows = 64
	}
	if s.MaxFlowsPerIP <= 0 {
		s.MaxFlowsPerIP = 2
	}
	if s.FlowTimeout <= 0 {
		s.FlowTimeout = 10 * time.Minute
	}
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.DefaultInterval <= 0 {
		s.DefaultInterval = 5 * time.Second
	}
	if s.SlowDown <= 0 {
		s.SlowDown = 5 * time.Second
	}
	if s.LDAPRate <= 0 {
		s.LDAPRate = 2
	}
}

type provider struct {
	Provider
	hosts, vhosts map[string]bool // lower-case host[:port]
	secretName    string          // the httpx secret holding the basic credential
	ldapCA        *x509.CertPool

	mu       sync.Mutex // guards the fields below
	disc     bool       // discovery has run
	keys     []pubKey
	keysAt   time.Time
	refetch  time.Time // last refetch for an unknown kid
	tokens   float64   // LDAP bucket
	tokensAt time.Time
}

// Service holds the providers, the tickets and the limits. Its methods are safe for
// concurrent use: the game loop admits calls, and goroutines run them.
type Service struct {
	set   Settings
	provs map[string]*provider
	order []string
	hc    *httpx.Client
	pol   *httpx.Policy
	sem   chan struct{} // LDAP checks at once

	mu    sync.Mutex
	flows map[string]*Flow
	perIP map[string]int
}

// ProviderInfo is what the lib may know of a provider.
type ProviderInfo struct {
	Name string
	Kind Kind
}

// New builds the service. The HTTP client it uses is its own: its allow list is the
// hosts of these providers, so turning on external identity never opens http_request.
func New(provs []Provider, set Settings) (*Service, error) {
	set.fill()
	s := &Service{set: set, provs: map[string]*provider{}, flows: map[string]*Flow{}, perIP: map[string]int{},
		sem: make(chan struct{}, set.Concurrency)}
	secrets := map[string]string{}
	var allow []string
	for i := range provs {
		pc := provs[i]
		p := &provider{Provider: pc, tokens: 10 * set.LDAPRate, tokensAt: set.Now()}
		switch p.Type {
		case KindOIDC:
			iu, _ := url.Parse(p.Issuer)
			p.hosts = map[string]bool{strings.ToLower(iu.Host): true}
			for _, e := range []string{p.DeviceURL, p.TokenURL, p.JWKSURL} {
				if u, err := url.Parse(e); e != "" && err == nil {
					p.hosts[strings.ToLower(u.Host)] = true
				}
			}
			for _, h := range p.Hosts {
				p.hosts[h] = true
			}
			p.vhosts = map[string]bool{}
			for h := range p.hosts {
				p.vhosts[h] = true
				allow = append(allow, h)
			}
			for _, h := range p.VerificationHosts {
				p.vhosts[h] = true
			}
			if b := p.basic(); b != "" {
				p.secretName = "idp-" + p.Name
				secrets[p.secretName] = b
			}
		case KindLDAP:
			u, _ := url.Parse(p.URL)
			if _, err := netip.ParseAddr(u.Hostname()); err == nil {
				allow = append(allow, u.Hostname()) // an address literal is the operator's word
			}
			if p.CAFile != "" {
				pem, err := os.ReadFile(p.CAFile)
				if err != nil {
					return nil, fmt.Errorf("provider %q: cannot read ca_file", p.Name)
				}
				p.ldapCA = x509.NewCertPool()
				if !p.ldapCA.AppendCertsFromPEM(pem) {
					return nil, fmt.Errorf("provider %q: ca_file holds no certificate", p.Name)
				}
			}
		}
		s.provs[p.Name] = p
		s.order = append(s.order, p.Name)
	}
	sort.Strings(s.order)
	pol, err := httpx.ParseAllow(dedupe(allow), set.AllowIP)
	if err != nil {
		return nil, fmt.Errorf("-idp-allow-ip or a provider host: %w", err)
	}
	s.pol = pol
	s.hc, err = httpx.New(httpx.Config{
		Policy: pol, Secrets: secrets, Timeout: set.Timeout, MaxRequest: 16 << 10, MaxResponse: 256 << 10,
		Concurrency: set.Concurrency, Rate: pollRate(set), Burst: set.MaxFlows + 10, Resolver: set.Resolver, RootCAs: set.RootCAs, Now: set.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("idp http client: %w", err)
	}
	return s, nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

// Providers lists the providers by name, without any setting.
func (s *Service) Providers() []ProviderInfo {
	out := make([]ProviderInfo, 0, len(s.order))
	for _, n := range s.order {
		out = append(out, ProviderInfo{n, s.provs[n].Type})
	}
	return out
}

// Close drops idle connections.
func (s *Service) Close() { s.hc.Close() }

// Flow is one sign-in or one LDAP check, from admission to its end.
type Flow struct {
	Ticket string
	Conn   int64
	IP     string
	Caller string

	svc      *Service
	p        *provider
	ctx      context.Context
	cancel   context.CancelFunc
	state    int // guarded by svc.mu: 0 admitted, 1 begun (has device code), 2 waiting
	device   string
	interval time.Duration
	deadline time.Time
	ended    bool
}

// Ctx is the flow's context: it ends at the deadline, on Done and on shutdown.
func (f *Flow) Ctx() context.Context { return f.ctx }

// Provider is the name of the flow's provider.
func (f *Flow) Provider() string { return f.p.Name }

// Admit takes a slot for a call on provider name of the wanted kind, for connection conn
// at address ip, made by the lib file caller. ctx is the driver's: shutdown ends the
// flow. ErrBusy means a limit was hit.
func (s *Service) Admit(ctx context.Context, name string, want Kind, conn int64, ip, caller string) (*Flow, error) {
	p := s.provs[name]
	if p == nil {
		return nil, ErrUnknown
	}
	if p.Type != want {
		return nil, ErrKind
	}
	tok, err := secret.Random(16)
	if err != nil {
		return nil, ErrBusy
	}
	limit := s.set.FlowTimeout
	if want == KindLDAP {
		limit = 3 * s.set.Timeout
		if !p.take(s.set) {
			s.reject("rate")
			return nil, ErrBusy
		}
	}
	s.mu.Lock()
	if len(s.flows) >= s.set.MaxFlows {
		s.mu.Unlock()
		s.reject("cap")
		return nil, ErrBusy
	}
	if s.perIP[ip] >= s.set.MaxFlowsPerIP {
		s.mu.Unlock()
		s.reject("ip_cap")
		return nil, ErrBusy
	}
	fctx, cancel := context.WithTimeout(ctx, limit)
	f := &Flow{Ticket: tok, Conn: conn, IP: ip, Caller: caller, svc: s, p: p, ctx: fctx, cancel: cancel}
	s.flows[tok] = f
	s.perIP[ip]++
	s.mu.Unlock()
	if s.set.OnActive != nil {
		s.set.OnActive(1)
	}
	context.AfterFunc(fctx, func() { s.remove(f) }) // an expired, cancelled or finished flow leaves the table
	return f, nil
}

func (s *Service) reject(reason string) {
	if s.set.OnReject != nil {
		s.set.OnReject(reason)
	}
}

func (s *Service) remove(f *Flow) {
	s.mu.Lock()
	if _, ok := s.flows[f.Ticket]; !ok {
		s.mu.Unlock()
		return
	}
	delete(s.flows, f.Ticket)
	s.perIP[f.IP]--
	if s.perIP[f.IP] <= 0 {
		delete(s.perIP, f.IP)
	}
	s.mu.Unlock()
	if s.set.OnActive != nil {
		s.set.OnActive(-1)
	}
}

// Claim hands out a begun flow for idp_wait: once, and only to the file that began it.
func (s *Service) Claim(ticket, caller string) (*Flow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.flows[ticket]
	if f == nil || f.Caller != caller || f.state != 1 || f.ctx.Err() != nil {
		return nil, ErrTicket
	}
	f.state = 2
	return f, nil
}

// Done ends a flow and counts its outcome. Call it once per flow, when the callback is
// about to be delivered or has been dropped.
func (f *Flow) Done(outcome string) {
	s := f.svc
	s.mu.Lock()
	if f.ended {
		s.mu.Unlock()
		return
	}
	f.ended = true
	s.mu.Unlock()
	defer s.remove(f) // now, not when the context's callback gets to run
	if f.p.Type == KindLDAP {
		if s.set.OnLDAP != nil {
			s.set.OnLDAP(outcome)
		}
	} else if s.set.OnFlow != nil {
		s.set.OnFlow(f.p.Name, outcome)
	}
	f.cancel()
}

// CancelConn ends every flow of a connection that closed. Their callbacks are dropped.
func (s *Service) CancelConn(conn int64) {
	s.mu.Lock()
	var hit []*Flow
	for _, f := range s.flows {
		if f.Conn == conn {
			hit = append(hit, f)
		}
	}
	s.mu.Unlock()
	for _, f := range hit {
		f.Done("cancelled")
	}
}

// Live is how many flows are in the table.
func (s *Service) Live() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.flows)
}

// ldapOnly bucket: a per-provider rate, so the game cannot be used as a password oracle.
func (p *provider) take(set Settings) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := set.Now()
	p.tokens = min(10*set.LDAPRate, p.tokens+now.Sub(p.tokensAt).Seconds()*set.LDAPRate)
	p.tokensAt = now
	if p.tokens < 1 {
		return false
	}
	p.tokens--
	return true
}

// logFail records a failure with the provider and a fixed reason. Never a URL or a value.
func logFail(p *provider, what string) {
	slog.Warn("idp", "provider", p.Name, "failure", what)
}

// pollRate is calls per second per host: every flow polling at the default interval,
// twice over, so honest sign-ins never starve each other.
func pollRate(set Settings) float64 {
	return max(5, 2*float64(set.MaxFlows)/set.DefaultInterval.Seconds())
}
