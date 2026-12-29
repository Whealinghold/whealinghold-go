// Package httpx is the driver's outbound HTTP client for the http_request efun
// (doc/driver/http.md). It holds the policy (which hosts and addresses may be
// reached), the limits and the secrets, and it knows nothing about the lib or the
// game loop. Every error it returns is a fixed sentence: it never repeats a URL,
// a header or a secret.
package httpx

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// Denial reasons. They are safe to show the lib.
var (
	ErrHostDenied = errors.New("host not allowed")
	ErrIPDenied   = errors.New("address not allowed")
	ErrScheme     = errors.New("only https is allowed for this host")
)

// blocked are the address ranges nobody may reach unless the operator lists the
// address. IPv4-mapped IPv6 addresses are unmapped first. 64:ff9b::/96 (NAT64),
// 2002::/16 (6to4) and ::/96 (IPv4-compatible) can hide an IPv4 address, so they are
// blocked whole.
var blocked = mustPrefixes(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.168.0.0/16", "224.0.0.0/4", "240.0.0.0/4",
	"::/96", "64:ff9b::/96", "2002::/16", "fc00::/7", "fe80::/10", "ff00::/8",
)

func mustPrefixes(s ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(s))
	for i, p := range s {
		out[i] = netip.MustParsePrefix(p)
	}
	return out
}

// BlockedAddr reports whether a is in a range that is refused by default.
func BlockedAddr(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsUnspecified() || a.IsLoopback() || a.IsMulticast() || a.IsLinkLocalUnicast() || a.IsPrivate() {
		return true
	}
	for _, p := range blocked {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

type rule struct {
	host   string // exact host, or the suffix (with its dot) when wild
	wild   bool
	port   int  // 0 means the scheme's default port
	httpOK bool // plain http is allowed for this entry
}

// Policy decides which URLs and addresses are allowed.
type Policy struct {
	rules []rule
	ips   []netip.Prefix // addresses the operator listed
}

// ParseAllow reads the operator's host list. Each entry is
// [http://]host[:port] or [http://]*.suffix[:port]. Without "http://" only https is
// allowed. Without a port only the scheme's default port (443, or 80 for http://) is.
// An entry that is an IP address also allows that address even if it is a private
// one. ips are extra addresses or CIDR ranges to allow the same way.
func ParseAllow(hosts, ips []string) (*Policy, error) {
	p := &Policy{}
	for _, e := range hosts {
		r := rule{}
		if rest, ok := strings.CutPrefix(e, "http://"); ok {
			r.httpOK, e = true, rest
		} else if rest, ok := strings.CutPrefix(e, "https://"); ok {
			e = rest
		}
		if h, port, ok := splitPort(e); ok {
			n, err := strconv.Atoi(port)
			if err != nil || n < 1 || n > 65535 {
				return nil, fmt.Errorf("bad port in allowed host %q", e)
			}
			r.port, e = n, h
		}
		if s, ok := strings.CutPrefix(e, "*."); ok {
			r.wild, e = true, "."+s
		}
		e = strings.ToLower(strings.TrimSuffix(e, "."))
		if !validHost(strings.TrimPrefix(e, ".")) || (r.wild && e == ".") {
			return nil, fmt.Errorf("bad allowed host %q", e)
		}
		r.host = e
		if a, err := netip.ParseAddr(strings.Trim(strings.TrimPrefix(e, "."), "[]")); err == nil {
			if r.wild {
				return nil, fmt.Errorf("a wildcard cannot be an address: %q", e)
			}
			p.ips = append(p.ips, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
		}
		p.rules = append(p.rules, r)
	}
	for _, s := range ips {
		pf, err := netip.ParsePrefix(s)
		if err != nil {
			a, aerr := netip.ParseAddr(s)
			if aerr != nil {
				return nil, fmt.Errorf("bad allowed address %q", s)
			}
			a = a.Unmap()
			pf = netip.PrefixFrom(a, a.BitLen())
		}
		p.ips = append(p.ips, pf)
	}
	return p, nil
}

// splitPort splits "host:123" and "[::1]:123"; a bare IPv6 literal has no port.
func splitPort(e string) (host, port string, ok bool) {
	if strings.HasPrefix(e, "[") {
		i := strings.LastIndex(e, "]:")
		if i < 0 {
			return e, "", false
		}
		return e[:i+1], e[i+2:], true
	}
	if strings.Count(e, ":") != 1 {
		return e, "", false
	}
	h, pt, _ := strings.Cut(e, ":")
	return h, pt, true
}

// validHost accepts ASCII hostnames and IP literals. Non-ASCII names must be given
// as punycode, so the allow-list comparison is on exactly what is resolved.
func validHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	if _, err := netip.ParseAddr(strings.Trim(h, "[]")); err == nil {
		return true
	}
	for _, c := range h {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '.' {
			return false
		}
	}
	return !strings.HasPrefix(h, ".") && !strings.Contains(h, "..")
}

// CheckURL checks scheme, host and port against the allow list. u must already be
// parsed; userinfo is refused here too.
func (p *Policy) CheckURL(u *url.URL) error {
	if u.User != nil {
		return errors.New("credentials in the url are not allowed")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return ErrScheme
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !validHost(host) {
		return ErrHostDenied
	}
	port := 443
	if u.Scheme == "http" {
		port = 80
	}
	if s := u.Port(); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 65535 {
			return ErrHostDenied
		}
		port = n
	}
	seen := false // the host matched a rule, but maybe not the scheme
	for _, r := range p.rules {
		if !r.matches(host) {
			continue
		}
		if r.port != 0 && r.port != port {
			continue
		}
		if r.port == 0 && port != defaultPort(u.Scheme) {
			continue
		}
		seen = true
		if u.Scheme == "https" || r.httpOK {
			return nil
		}
	}
	if seen {
		return ErrScheme
	}
	return ErrHostDenied
}

func defaultPort(scheme string) int {
	if scheme == "http" {
		return 80
	}
	return 443
}

func (r rule) matches(host string) bool {
	if r.wild {
		return len(host) > len(r.host) && strings.HasSuffix(host, r.host)
	}
	return host == strings.Trim(r.host, "[]")
}

// CheckIP refuses a connect address in a blocked range unless the operator listed it.
func (p *Policy) CheckIP(a netip.Addr) error {
	a = a.Unmap()
	for _, pf := range p.ips {
		if pf.Contains(a) {
			return nil
		}
	}
	if BlockedAddr(a) {
		return ErrIPDenied
	}
	return nil
}
