package laws_test

import (
	"context"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/go-ldap/ldap/v3"
	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/idp"
)

// IdPFlowLaw: over random begin, claim, finish and disconnect steps, the flow table
// equals a plain model. Live flows never pass the global or the per-address cap; a
// ticket is handed out once, and only to the file that began it; a closed connection
// leaves no flow behind; and when every connection is gone the table is empty.
type IdPFlowLaw struct {
	svc   *idp.Service
	model []*mflow
	flows map[string]*idp.Flow
	seen  []string // every ticket ever issued, live or not
}

type mflow struct {
	ticket  string
	conn    int
	ip      string
	claimed bool
}

const (
	lawMaxFlows = 4
	lawPerIP    = 2
)

var lawIPs = map[int]string{1: "10.1.1.1", 2: "10.1.1.1", 3: "10.1.1.2", 4: "10.1.1.3", 5: "10.1.1.3"}

// lawIdP is one fake provider for every run of the law; TestIdPFlowLaw starts and stops it.
var lawIdP *httptest.Server

func (l *IdPFlowLaw) Given() error {
	pool := x509.NewCertPool()
	pool.AddCert(lawIdP.Certificate())
	svc, err := idp.New([]idp.Provider{{Name: "corp", Type: idp.KindOIDC, Issuer: lawIdP.URL, ClientID: "c", Scopes: []string{"openid"}}},
		idp.Settings{RootCAs: pool, AllowIP: []string{"127.0.0.0/8"}, MaxFlows: lawMaxFlows, MaxFlowsPerIP: lawPerIP})
	l.svc, l.flows = svc, map[string]*idp.Flow{}
	return err
}

func (l *IdPFlowLaw) count(pred func(*mflow) bool) int {
	n := 0
	for _, f := range l.model {
		if pred(f) {
			n++
		}
	}
	return n
}

func (l *IdPFlowLaw) drop(match func(*mflow) bool) {
	kept := l.model[:0]
	for _, f := range l.model {
		if match(f) {
			delete(l.flows, f.ticket)
		} else {
			kept = append(kept, f)
		}
	}
	l.model = kept
}

func (l *IdPFlowLaw) Actions() []lexlegis.ActionDef {
	pick := func(n string) lexlegis.Input { return lexlegis.In(n, gen.Int(0, 11)) }
	return []lexlegis.ActionDef{
		lexlegis.Action("begin", lexlegis.Inputs{lexlegis.In("conn", gen.Int(1, 5))}, func(conn int) {
			ip := lawIPs[conn]
			f, err := l.svc.Admit(context.Background(), "corp", idp.KindOIDC, int64(conn), ip, "lode/daemons/login.lua")
			want := len(l.model) < lawMaxFlows && l.count(func(m *mflow) bool { return m.ip == ip }) < lawPerIP
			if (err == nil) != want {
				panic(fmt.Sprintf("admit: err=%v, model says allowed=%v", err, want))
			}
			if err != nil {
				return
			}
			info, code := l.svc.Begin(f)
			if code != "" {
				panic("begin failed: " + string(code))
			}
			l.model = append(l.model, &mflow{ticket: info.Ticket, conn: conn, ip: ip})
			l.flows[info.Ticket] = f
			l.seen = append(l.seen, info.Ticket)
		}),
		lexlegis.Action("claim", lexlegis.Inputs{pick("i"), lexlegis.In("owner", gen.Bool())}, func(i int, owner bool) {
			if len(l.seen) == 0 {
				return
			}
			ticket := l.seen[i%len(l.seen)]
			caller := "builder/evil.lua"
			if owner {
				caller = "lode/daemons/login.lua"
			}
			var m *mflow
			for _, f := range l.model {
				if f.ticket == ticket {
					m = f
				}
			}
			want := m != nil && owner && !m.claimed
			_, err := l.svc.Claim(ticket, caller)
			if (err == nil) != want {
				panic(fmt.Sprintf("claim: err=%v, model says ok=%v", err, want))
			}
			if err == nil {
				m.claimed = true
			}
		}),
		lexlegis.Action("finish", lexlegis.Inputs{pick("i")}, func(i int) {
			if len(l.model) == 0 {
				return
			}
			m := l.model[i%len(l.model)]
			l.flows[m.ticket].Done("ok")
			l.drop(func(x *mflow) bool { return x == m })
		}),
		lexlegis.Action("disconnect", lexlegis.Inputs{lexlegis.In("conn", gen.Int(1, 5))}, func(conn int) {
			l.svc.CancelConn(int64(conn))
			l.drop(func(m *mflow) bool { return m.conn == conn })
		}),
		lexlegis.Action("everyone leaves", lexlegis.Inputs{}, func() {
			for conn := 1; conn <= 5; conn++ {
				l.svc.CancelConn(int64(conn))
			}
			l.drop(func(*mflow) bool { return true })
			if n := l.svc.Live(); n != 0 {
				panic(fmt.Sprintf("%d flows left after every connection closed", n))
			}
		}),
	}
}

func (l *IdPFlowLaw) Check(c *lexlegis.C) {
	c.Verify(l.svc.Live() == len(l.model), "table holds %d flows, model %d", l.svc.Live(), len(l.model))
	c.Verify(l.svc.Live() <= lawMaxFlows, "%d flows live, cap %d", l.svc.Live(), lawMaxFlows)
	for _, t := range l.seen {
		if _, live := l.flows[t]; !live {
			_, err := l.svc.Claim(t, "lode/daemons/login.lua")
			c.Verify(err != nil, "an ended ticket still works")
		}
	}
}

func TestIdPFlowLaw(t *testing.T) {
	lawIdP = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "https://" + r.Host
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			fmt.Fprintf(w, `{"issuer":%q,"device_authorization_endpoint":%q,"token_endpoint":%q,"jwks_uri":%q}`, base, base+"/d", base+"/t", base+"/j")
		case "/d":
			fmt.Fprintf(w, `{"device_code":"dc","user_code":"AB-12","verification_uri":%q,"expires_in":600}`, base+"/a")
		}
	}))
	defer lawIdP.Close()
	lexlegis.Run(t, func() *IdPFlowLaw { return &IdPFlowLaw{} })
}

// LDAPFilterLaw: whatever a player types as a user name, the filter built from the
// operator's template is one equality assertion on the template's attribute, holding
// exactly that name. Nothing typed can add, widen or end a clause.
type LDAPFilterLaw struct{}

var filterNames = []string{"ann", "*", "a*b", "a)(uid=*", "(|(uid=*))", `a\b`, "a\x00b", ")(", "uid=x", "\\2a", "é", "a b", "", "x)(objectClass=*"}

func (l *LDAPFilterLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("build", lexlegis.Inputs{
			lexlegis.In("a", gen.Choice(filterNames)), lexlegis.In("b", gen.Choice(filterNames)), lexlegis.In("tmpl", gen.Choice([]string{"(uid=%s)", "(sAMAccountName=%s)", "(mail=%s)"})),
		}, func(a, b, tmpl string) {
			user := a + b
			f := idp.BuildFilter(tmpl, user)
			pk, err := ldap.CompileFilter(f)
			if err != nil {
				panic(fmt.Sprintf("%q built an unparseable filter %q: %v", user, f, err))
			}
			attr := tmpl[1 : len(tmpl)-4]
			if pk.Tag != ldap.FilterEqualityMatch || len(pk.Children) != 2 || pk.Children[0].Data.String() != attr || pk.Children[1].Data.String() != user {
				panic(fmt.Sprintf("%q built %q: not one equality assertion", user, f))
			}
		}),
		lexlegis.Action("login", lexlegis.Inputs{lexlegis.In("n", gen.Int(0, 80)), lexlegis.In("p", gen.Int(0, 1100)), lexlegis.In("nul", gen.Bool())}, func(n, p int, nul bool) {
			user, pass := make([]byte, n), make([]byte, p)
			for i := range user {
				user[i] = 'a'
			}
			for i := range pass {
				pass[i] = 'p'
			}
			if nul && p > 0 {
				pass[p/2] = 0
			}
			want := n >= 1 && n <= 64 && p >= 1 && p <= 1024 && (!nul || p <= 0)
			if got := idp.CheckLogin(string(user), string(pass)); got != want {
				panic("CheckLogin(" + strconv.Itoa(n) + "," + strconv.Itoa(p) + ") = " + strconv.FormatBool(got))
			}
		}),
	}
}

func (l *LDAPFilterLaw) Given() error { return nil }

func (l *LDAPFilterLaw) Check(c *lexlegis.C) {
	c.Verify(!idp.CheckLogin("ann", ""), "an empty password was accepted")
	c.Verify(idp.CheckLogin("ann", "pw"), "a plain login was refused")
}

func TestLDAPFilterLaw(t *testing.T) {
	lexlegis.Run(t, func() *LDAPFilterLaw { return &LDAPFilterLaw{} })
}
