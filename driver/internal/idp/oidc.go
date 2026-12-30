package idp

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
)

const (
	deviceGrant   = "urn:ietf:params:oauth:grant-type:device_code"
	maxTransient  = 3 // failed polls in a row before the sign-in gives up
	keyTTL        = 10 * time.Minute
	refetchGap    = 30 * time.Second
	maxExpiresIn  = 15 * 60
	maxInterval   = 60 * time.Second
	refusedWait   = 50 * time.Millisecond
	defaultExpire = 600
)

// call sends one request to a provider endpoint through the IdP-only HTTP client.
func (s *Service) call(ctx context.Context, p *provider, step, method, endpoint string, form url.Values, auth bool, caller string) (status int, body []byte, err error) {
	req := httpx.Request{Method: method, URL: endpoint, Caller: caller}
	if form != nil {
		req.Body = []byte(form.Encode())
		req.Headers = append(req.Headers, httpx.Header{Name: "content-type", Value: "application/x-www-form-urlencoded"})
	}
	req.Headers = append(req.Headers, httpx.Header{Name: "accept", Value: "application/json"})
	if auth && p.secretName != "" {
		req.Headers = append(req.Headers, httpx.Header{Name: "authorization", Secret: p.secretName, Prefix: "Basic "})
	}
	for {
		res, err := s.hc.Do(ctx, req)
		if httpx.IsLocalRefusal(err) { // our own rate or slot limit, not the provider: try again
			select {
			case <-ctx.Done():
			case <-time.After(refusedWait):
				continue
			}
		}
		if err != nil {
			s.countRequest(p, step, requestClass(0, err))
			return 0, nil, err
		}
		s.countRequest(p, step, requestClass(res.Status, nil))
		return res.Status, res.Body, nil
	}
}

func (s *Service) countRequest(p *provider, step, class string) {
	if s.set.OnRequest != nil {
		s.set.OnRequest(p.Name, step, class)
	}
}

func requestClass(status int, err error) string {
	switch {
	case httpx.IsBlocked(err):
		return "blocked"
	case err != nil:
		return "error"
	}
	return strconv.Itoa(status/100) + "xx"
}

// endpointOK is an endpoint a discovery document named: https, and on this provider's
// own hosts. A document cannot widen the allow list.
func (p *provider) endpointOK(raw string) bool {
	u, err := httpsURL(raw, false)
	return err == nil && p.hosts[strings.ToLower(u.Host)]
}

// discover fills in the endpoints the operator left out. It runs at most once per
// success; the issuer in the document must be the configured one.
func (s *Service) discover(ctx context.Context, p *provider) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.disc || (p.DeviceURL != "" && p.TokenURL != "" && p.JWKSURL != "") {
		p.disc = true
		return true
	}
	st, body, err := s.call(ctx, p, "discovery", "GET", strings.TrimSuffix(p.Issuer, "/")+"/.well-known/openid-configuration", nil, false, "idp")
	if err != nil || st != 200 {
		logFail(p, "discovery failed")
		return false
	}
	var d struct {
		Issuer, DeviceAuthorizationEndpoint, TokenEndpoint, JWKSURI string
	}
	// The fields have snake_case names.
	var raw map[string]any
	if json.Unmarshal(body, &raw) != nil {
		logFail(p, "discovery is not JSON")
		return false
	}
	str := func(k string) string { v, _ := raw[k].(string); return v }
	d.Issuer, d.DeviceAuthorizationEndpoint, d.TokenEndpoint, d.JWKSURI = str("issuer"), str("device_authorization_endpoint"), str("token_endpoint"), str("jwks_uri")
	if d.Issuer != p.Issuer {
		logFail(p, "discovery issuer differs")
		return false
	}
	for _, e := range []struct {
		dst *string
		val string
	}{{&p.DeviceURL, d.DeviceAuthorizationEndpoint}, {&p.TokenURL, d.TokenEndpoint}, {&p.JWKSURL, d.JWKSURI}} {
		if *e.dst != "" {
			continue
		}
		if !p.endpointOK(e.val) {
			logFail(p, "discovery endpoint is missing or on a host that is not allowed")
			return false
		}
		*e.dst = e.val
	}
	p.disc = true
	return true
}

func codeFromErr(ctx context.Context) Code {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return Timeout
	}
	return Unavailable
}

// Begin asks the provider for a device code. On success it returns what the player
// needs, with the ticket for Wait. It runs in its own goroutine.
func (s *Service) Begin(f *Flow) (Info, Code) {
	p := f.p
	if !s.discover(f.ctx, p) {
		return Info{}, Unavailable
	}
	form := url.Values{"client_id": {p.ClientID}, "scope": {strings.Join(p.Scopes, " ")}}
	st, body, err := s.call(f.ctx, p, "device", "POST", p.DeviceURL, form, true, f.Caller)
	if err != nil {
		return Info{}, codeFromErr(f.ctx)
	}
	var d struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		VerificationURL string `json:"verification_url"` // Google's name for it
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
	}
	if st != 200 || json.Unmarshal(body, &d) != nil || d.DeviceCode == "" || len(d.DeviceCode) > 2048 {
		logFail(p, "device authorization refused")
		return Info{}, Unavailable
	}
	uri := d.VerificationURI
	if uri == "" {
		uri = d.VerificationURL
	}
	link, ok := cleanURL(uri, p.vhosts)
	code, ok2 := cleanCode(d.UserCode)
	if !ok || !ok2 {
		logFail(p, "sign-in page or code is not acceptable")
		return Info{}, Unavailable
	}
	exp := d.ExpiresIn
	if exp <= 0 {
		exp = defaultExpire
	}
	exp = min(exp, maxExpiresIn)
	// Clamp before the multiply: a huge interval would overflow into a tight loop.
	iv := min(max(time.Duration(min(max(d.Interval, 0), 3600))*time.Second, s.set.DefaultInterval), maxInterval)
	s.mu.Lock()
	f.device, f.interval, f.state = d.DeviceCode, iv, 1
	f.deadline = time.Now().Add(time.Duration(exp) * time.Second) // real time: it pairs with the flow's context
	s.mu.Unlock()
	return Info{URL: link, Code: code, Ticket: f.Ticket, ExpiresIn: min(exp, int(s.set.FlowTimeout/time.Second))}, ""
}

// Wait polls the token endpoint until the player finishes, then verifies the ID token.
func (s *Service) Wait(f *Flow) (Claims, Code) {
	p := f.p
	ctx, cancel := context.WithDeadline(f.ctx, f.deadline)
	defer cancel()
	form := url.Values{"grant_type": {deviceGrant}, "device_code": {f.device}, "client_id": {p.ClientID}}
	iv, bad := f.interval, 0
	for {
		t := time.NewTimer(iv)
		select {
		case <-ctx.Done():
			t.Stop()
			switch {
			case f.ctx.Err() == nil:
				return Claims{}, Expired // the device code's own lifetime ended
			case errors.Is(f.ctx.Err(), context.DeadlineExceeded):
				return Claims{}, Timeout // -idp-flow-timeout
			}
			return Claims{}, Unavailable // cancelled: the connection closed or the driver stops
		case <-t.C:
		}
		st, body, err := s.call(ctx, p, "token", "POST", p.TokenURL, form, true, f.Caller)
		if err != nil {
			if ctx.Err() != nil {
				continue // the next turn ends the wait
			}
			bad++
			if bad >= maxTransient {
				return Claims{}, Unavailable
			}
			continue
		}
		var r struct {
			Error   string `json:"error"`
			IDToken string `json:"id_token"`
		}
		_ = json.Unmarshal(body, &r)
		switch {
		case st == 200 && r.IDToken != "":
			return s.verifyID(ctx, p, r.IDToken, f.Caller)
		case st >= 500:
			bad++
			if bad >= maxTransient {
				return Claims{}, Unavailable
			}
		case r.Error == "authorization_pending":
			bad = 0
		case r.Error == "slow_down":
			bad, iv = 0, iv+s.set.SlowDown
		case r.Error == "expired_token":
			return Claims{}, Expired
		default: // access_denied, invalid_grant, a 200 with no id_token, anything else
			return Claims{}, Denied
		}
	}
}

// verifyID checks the ID token and builds the claims the lib may see.
func (s *Service) verifyID(ctx context.Context, p *provider, tok, caller string) (Claims, Code) {
	keys, ok := s.keysFor(ctx, p, tokenKid(tok), caller)
	if !ok {
		return Claims{}, Unavailable
	}
	c, err := verifyToken(tok, keys, s.set.Now(), p.Issuer, p.ClientID)
	if err != nil || !validSubject(c.Sub) {
		logFail(p, "id token did not verify")
		return Claims{}, Denied
	}
	name := c.Name
	if name == "" {
		name = c.User
	}
	return Claims{Issuer: p.Issuer, Subject: c.Sub, Name: cleanText(name)}, ""
}

// keysFor returns the provider's signing keys. A kid it does not know triggers one
// refetch, and no more than one in refetchGap, so a stream of forged tokens cannot make
// the driver hammer the provider.
func (s *Service) keysFor(ctx context.Context, p *provider, kid, caller string) ([]pubKey, bool) {
	if !s.discover(ctx, p) {
		return nil, false
	}
	p.mu.Lock()
	have := p.keys
	age := s.set.Now().Sub(p.keysAt)
	known := false
	for _, k := range have {
		if kid == "" || k.kid == kid {
			known = true
		}
	}
	fresh := len(have) > 0 && age < keyTTL
	if fresh && known {
		p.mu.Unlock()
		return have, true
	}
	if fresh && !known && s.set.Now().Sub(p.refetch) < refetchGap {
		p.mu.Unlock()
		return have, true // verification will fail on the missing kid
	}
	p.refetch = s.set.Now()
	jwks := p.JWKSURL
	p.mu.Unlock()
	st, body, err := s.call(ctx, p, "jwks", "GET", jwks, nil, false, caller)
	if err != nil || st != 200 {
		logFail(p, "jwks fetch failed")
		return nil, false
	}
	keys := parseKeys(body)
	if len(keys) == 0 {
		logFail(p, "jwks has no usable key")
		return nil, false
	}
	p.mu.Lock()
	p.keys, p.keysAt = keys, s.set.Now()
	p.mu.Unlock()
	return keys, true
}
