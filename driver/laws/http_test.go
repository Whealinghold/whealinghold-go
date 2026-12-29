package laws_test

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
)

// HTTPPolicyLaw: for random URLs and addresses, the outbound HTTP policy equals a plain
// model. A URL is allowed exactly when some listed rule fits its host, port and scheme
// (and it has no credentials). An address is refused exactly when it is in a blocked
// class and the operator did not list it. Nothing blocked gets through, and nothing
// listed is refused. A secret binding allows a host exactly when it equals an entry or
// ends in ".suffix" of a wildcard entry.
type HTTPPolicyLaw struct{ p *httpx.Policy }

// The operator's list for the law.
var (
	httpLawHosts = []string{"api.example.com", "*.hooks.test", "http://plain.test", "svc.test:8443", "http://192.168.5.5:8080", "[fd00::7]:9"}
	httpLawIPs   = []string{"198.51.100.0/24", "100.64.9.9", "fd00:1::/32"}
)

// modelRule is one allowed (host, scheme, port) combination. An entry with no port
// allows each scheme on its own default port; "http://" in the entry adds plain http.
type modelRule struct {
	host   string
	wild   bool
	scheme string
	port   int
}

var httpModel = []modelRule{
	{"api.example.com", false, "https", 443}, {"hooks.test", true, "https", 443},
	{"plain.test", false, "https", 443}, {"plain.test", false, "http", 80},
	{"svc.test", false, "https", 8443},
	{"192.168.5.5", false, "https", 8080}, {"192.168.5.5", false, "http", 8080},
	{"fd00::7", false, "https", 9},
}

var httpLawURLHosts = []string{
	"api.example.com", "API.EXAMPLE.COM", "api.example.com.", "x.api.example.com", "example.com", "evilapi.example.com",
	"a.hooks.test", "a.b.hooks.test", "hooks.test", "xhooks.test", "plain.test", "svc.test", "other.test",
	"192.168.5.5", "192.168.5.6", "[fd00::7]", "[::1]", "127.0.0.1", "169.254.169.254", "xn--nxasmq6b.test",
}

func (l *HTTPPolicyLaw) Given() error {
	p, err := httpx.ParseAllow(httpLawHosts, httpLawIPs)
	l.p = p
	return err
}

func modelURLAllowed(scheme, host string, port int, userinfo bool) bool {
	if userinfo || (scheme != "http" && scheme != "https") {
		return false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	host = strings.Trim(host, "[]")
	eff := port
	if eff == 0 {
		eff = 443
		if scheme == "http" {
			eff = 80
		}
	}
	for _, r := range httpModel {
		hostOK := host == r.host
		if r.wild {
			hostOK = strings.HasSuffix(host, "."+r.host)
		}
		if hostOK && eff == r.port && scheme == r.scheme {
			return true
		}
	}
	return false
}

// modelBlocked classifies by bytes, not by the netip helpers the driver uses.
func modelBlocked(a netip.Addr) bool {
	a = a.Unmap()
	if a.Is4() {
		b := a.As4()
		return b[0] == 0 || b[0] == 10 || b[0] == 127 || b[0] >= 224 ||
			(b[0] == 100 && b[1]&0xC0 == 64) || (b[0] == 169 && b[1] == 254) ||
			(b[0] == 172 && b[1]&0xF0 == 16) || (b[0] == 192 && b[1] == 168)
	}
	b := a.As16()
	zero12 := true
	for _, x := range b[:12] {
		zero12 = zero12 && x == 0
	}
	return zero12 || b[0]&0xFE == 0xFC || (b[0] == 0xFE && b[1]&0xC0 == 0x80) || b[0] == 0xFF ||
		(b[0] == 0x20 && b[1] == 0x02) ||
		(b[0] == 0 && b[1] == 0x64 && b[2] == 0xFF && b[3] == 0x9B && b[4]|b[5]|b[6]|b[7]|b[8]|b[9]|b[10]|b[11] == 0)
}

var modelListed = []netip.Prefix{
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("100.64.9.9/32"), netip.MustParsePrefix("fd00:1::/32"),
	netip.MustParsePrefix("192.168.5.5/32"), netip.MustParsePrefix("fd00::7/128"), // the IP hosts in the host list
}

func modelIPAllowed(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range modelListed {
		if p.Contains(a) {
			return true
		}
	}
	return !modelBlocked(a)
}

var v4Heads = []int{0, 1, 8, 10, 100, 127, 169, 172, 192, 198, 224, 240, 255}
var v6Heads = []string{"::", "::ffff:", "fc00::", "fd12::", "fe80::", "fec0::", "ff02::", "2606:4700::", "2002:1::", "64:ff9b::", "64:ff9a::", "fd00:1::", "fd00::", "100::"}

// Secret bindings: the operator's tail, and the plain model of what it allows.
var (
	httpLawBinding  = "api.example.com|*.hooks.test|192.168.5.5"
	httpLawBindHost = []string{"api.example.com", "API.EXAMPLE.COM.", "x.api.example.com", "evilapi.example.com", "a.hooks.test",
		"hooks.test", "xhooks.test", "a.b.hooks.test", "192.168.5.5", "192.168.5.55", "other.test", "api.example.com.evil.test"}
)

func modelBound(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "api.example.com" || host == "192.168.5.5" || strings.HasSuffix(host, ".hooks.test")
}

func (l *HTTPPolicyLaw) Actions() []lexlegis.ActionDef {
	oct := func(n string) lexlegis.Input { return lexlegis.In(n, gen.Int(0, 255)) }
	return []lexlegis.ActionDef{
		lexlegis.Action("url", lexlegis.Inputs{
			lexlegis.In("host", gen.Choice(httpLawURLHosts)), lexlegis.In("https", gen.Bool()),
			lexlegis.In("port", gen.Choice([]int{0, 0, 443, 80, 8443, 8080, 9, 81})), lexlegis.In("userinfo", gen.Bool()),
		}, func(host string, https bool, port int, userinfo bool) {
			scheme := map[bool]string{true: "https", false: "http"}[https]
			raw := scheme + "://"
			if userinfo {
				raw += "u:p@"
			}
			raw += host
			if port != 0 {
				raw += fmt.Sprintf(":%d", port)
			}
			u, err := url.Parse(raw + "/p?q=1")
			if err != nil {
				return
			}
			want := modelURLAllowed(scheme, host, port, userinfo)
			if got := l.p.CheckURL(u) == nil; got != want {
				panic(fmt.Sprintf("%s: policy allowed=%v, model %v", raw, got, want))
			}
		}),
		lexlegis.Action("bound", lexlegis.Inputs{lexlegis.In("host", gen.Choice(httpLawBindHost))}, func(host string) {
			b, err := httpx.ParseBindings("s=env:S@" + httpLawBinding)
			if err != nil {
				panic(err)
			}
			if got, want := b["s"].Allows(host), modelBound(host); got != want {
				panic(fmt.Sprintf("binding %q: allowed=%v, model %v", host, got, want))
			}
		}),
		lexlegis.Action("ip4", lexlegis.Inputs{
			lexlegis.In("head", gen.Choice(v4Heads)), oct("b"), oct("c"), oct("d"), lexlegis.In("mapped", gen.Bool()),
		}, func(h, b, c, d int, mapped bool) {
			s := fmt.Sprintf("%d.%d.%d.%d", h, b, c, d)
			if mapped {
				s = "::ffff:" + s
			}
			l.checkIP(s)
		}),
		lexlegis.Action("ip6", lexlegis.Inputs{
			lexlegis.In("head", gen.Choice(v6Heads)), lexlegis.In("tail", gen.Int(0, 0xFFFF)), lexlegis.In("tail2", gen.Int(0, 0xFFFF)),
		}, func(h string, t, t2 int) {
			s := h + fmt.Sprintf("%x:%x", t, t2)
			if h == "::ffff:" { // an IPv4-mapped form
				s = h + fmt.Sprintf("%d.%d.%d.%d", t>>8, t&255, t2>>8, t2&255)
			}
			l.checkIP(s)
		}),
	}
}

func (l *HTTPPolicyLaw) checkIP(s string) {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return // the generator may build text that is no address
	}
	want := modelIPAllowed(a)
	if got := l.p.CheckIP(a) == nil; got != want {
		panic(fmt.Sprintf("%s: policy allowed=%v, model %v", s, got, want))
	}
}

func (l *HTTPPolicyLaw) Check(c *lexlegis.C) {
	// The fixed points hold after any sequence.
	for _, s := range []string{"127.0.0.1", "169.254.169.254", "::1", "10.0.0.1", "::ffff:10.0.0.1"} {
		c.Verify(l.p.CheckIP(netip.MustParseAddr(s)) != nil, "%s was let through", s)
	}
	for _, s := range []string{"198.51.100.7", "192.168.5.5", "100.64.9.9", "fd00:1::9", "8.8.8.8"} {
		c.Verify(l.p.CheckIP(netip.MustParseAddr(s)) == nil, "listed or public %s was refused", s)
	}
}

func TestHTTPPolicyLaw(t *testing.T) {
	lexlegis.Run(t, func() *HTTPPolicyLaw { return &HTTPPolicyLaw{} })
}
