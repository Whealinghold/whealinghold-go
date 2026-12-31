package idp

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/go-ldap/ldap/v3"
)

// dirServer is a tiny LDAP server over TLS: simple binds and one search by uid.
type dirServer struct {
	ln      net.Listener
	ca      string // PEM file of its certificate
	conns   atomic.Int32
	hang    bool
	users   map[string]string // dn -> password
	entries []dirEntry
	filters chan string
}

type dirEntry struct{ dn, uid, uuid, name string }

func newDir(t *testing.T) *dirServer {
	t.Helper()
	tlsSrv := httptest.NewTLSServer(nil)
	t.Cleanup(tlsSrv.Close)
	cert := tlsSrv.TLS.Certificates[0]
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	d := &dirServer{ln: ln, filters: make(chan string, 16), users: map[string]string{"cn=svc,dc=x": "svcpw"}}
	d.ca = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(d.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsSrv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go d.serve()
	return d
}

func (d *dirServer) serve() {
	for {
		c, err := d.ln.Accept()
		if err != nil {
			return
		}
		d.conns.Add(1)
		go d.handle(c)
	}
}

func resp(id int64, tag ber.Tag, code int64, extra ...*ber.Packet) []byte {
	p := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
	p.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, id, ""))
	r := ber.Encode(ber.ClassApplication, ber.TypeConstructed, tag, nil, "")
	r.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, code, ""))
	r.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", ""))
	r.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", ""))
	for _, e := range extra {
		r.AppendChild(e)
	}
	p.AppendChild(r)
	return p.Bytes()
}

func attr(name, val string) *ber.Packet {
	a := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
	a.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, name, ""))
	set := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSet, nil, "")
	set.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, val, ""))
	a.AppendChild(set)
	return a
}

func (d *dirServer) handle(c net.Conn) {
	defer c.Close()
	for {
		pk, err := ber.ReadPacket(c)
		if err != nil {
			return
		}
		if d.hang {
			time.Sleep(10 * time.Second)
			return
		}
		id := pk.Children[0].Value.(int64)
		op := pk.Children[1]
		switch op.Tag {
		case 0: // bind
			dn := op.Children[1].Value.(string)
			pw := op.Children[2].Data.String()
			want, ok := d.users[dn]
			code := int64(49)
			if pw == "" || dn == "" {
				code = 0 // the unsafe thing many directories do: an empty password is an anonymous bind
			} else if ok && want == pw {
				code = 0
			}
			c.Write(resp(id, 1, code))
		case 3: // search
			f := op.Children[6]
			val := ""
			if len(f.Children) == 2 {
				val = f.Children[1].Data.String()
			}
			d.filters <- ber.DecodePacket(f.Bytes()).Data.String() + "|" + val
			for _, e := range d.entries {
				if e.uid != val {
					continue
				}
				entry := ber.Encode(ber.ClassApplication, ber.TypeConstructed, 4, nil, "")
				entry.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, e.dn, ""))
				attrs := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
				attrs.AppendChild(attr("entryUUID", e.uuid))
				attrs.AppendChild(attr("displayName", e.name))
				entry.AppendChild(attrs)
				p := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSequence, nil, "")
				p.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, id, ""))
				p.AppendChild(entry)
				c.Write(p.Bytes())
			}
			c.Write(resp(id, 5, 0))
		default: // unbind
			return
		}
	}
}

func (d *dirServer) service(t *testing.T, mod func(*Provider), set Settings) *Service {
	t.Helper()
	p := Provider{Name: "dir", Type: KindLDAP, URL: "ldaps://" + d.ln.Addr().String(), CAFile: d.ca, BindDN: "cn=svc,dc=x",
		BindPassword: "svcpw", BaseDN: "dc=x", Filter: "(uid=%s)", SubjectAttr: "entryUUID", NameAttr: "displayName"}
	if mod != nil {
		mod(&p)
	}
	if set.AllowIP == nil {
		set.AllowIP = []string{"127.0.0.0/8"}
	}
	set.LDAPRate = 1000
	s, err := New([]Provider{p}, set)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func check(t *testing.T, s *Service, user, pass string) (Claims, Code) {
	t.Helper()
	f, err := s.Admit(context.Background(), "dir", KindLDAP, 1, "10.0.0.1", "lode/daemons/login.lua")
	if err != nil {
		t.Fatal(err)
	}
	cl, code := s.Password(f, user, pass)
	f.Done(string(code))
	return cl, code
}

func TestLDAPPassword(t *testing.T) {
	d := newDir(t)
	d.users["uid=ann,dc=x"] = "annpw"
	d.users["uid=bob,dc=x"] = "bobpw"
	d.entries = []dirEntry{{"uid=ann,dc=x", "ann", "uuid-ann", "Ann \x1b[1mA"}, {"uid=bob,dc=x", "bob", "uuid-b1", "Bob"}, {"uid=bob2,dc=x", "bob", "uuid-b2", "Bob"}}
	s := d.service(t, nil, Settings{Timeout: 2 * time.Second})
	cl, code := check(t, s, "ann", "annpw")
	if code != "" || cl.Subject != "uuid-ann" || cl.Issuer != "ldap:dir" || cl.Name != "Ann A" {
		t.Fatalf("good login: %+v %q", cl, code)
	}
	for name, tc := range map[string][2]string{"wrong password": {"ann", "nope"}, "no such user": {"zed", "x"}, "two matches": {"bob", "bobpw"}} {
		if _, code := check(t, s, tc[0], tc[1]); code != Denied {
			t.Errorf("%s: %q", name, code)
		}
	}
	before := d.conns.Load()
	for name, tc := range map[string][2]string{"empty password": {"ann", ""}, "NUL in password": {"ann", "a\x00b"}, "empty user": {"", "x"}, "control in user": {"a\nb", "x"}, "long user": {strings.Repeat("a", 65), "x"}} {
		if _, code := check(t, s, tc[0], tc[1]); code != Denied {
			t.Errorf("%s: %q", name, code)
		}
	}
	if d.conns.Load() != before {
		t.Fatal("a refused login still reached the directory")
	}
}

func TestLDAPInjection(t *testing.T) {
	d := newDir(t)
	d.entries = []dirEntry{{"uid=ann,dc=x", "ann", "u", "Ann"}}
	s := d.service(t, nil, Settings{Timeout: 2 * time.Second})
	// "*" and "ann)(uid=*" must not match: the name is a value, not filter syntax.
	for _, u := range []string{"*", "ann)(uid=*", "a*", `ann\`} {
		if _, code := check(t, s, u, "x"); code != Denied {
			t.Errorf("%q gave %q", u, code)
		}
	}
}

func TestLDAPUnreachable(t *testing.T) {
	d := newDir(t)
	d.users["uid=ann,dc=x"] = "p"
	d.entries = []dirEntry{{"uid=ann,dc=x", "ann", "u", "Ann"}}
	s := d.service(t, func(p *Provider) { p.CAFile = "" }, Settings{Timeout: 2 * time.Second})
	// The test server's certificate is not in the system pool: verification must fail.
	if _, code := check(t, s, "ann", "p"); code != Unavailable {
		t.Fatalf("unverified certificate gave %q", code)
	}
	d.ln.Close()
	s = d.service(t, nil, Settings{Timeout: 2 * time.Second})
	if _, code := check(t, s, "ann", "p"); code != Unavailable {
		t.Fatalf("closed port gave %q", code)
	}
}

func TestLDAPHangs(t *testing.T) {
	d := newDir(t)
	d.hang = true
	s := d.service(t, nil, Settings{Timeout: 200 * time.Millisecond})
	start := time.Now()
	if _, code := check(t, s, "ann", "p"); code != Unavailable && code != Timeout {
		t.Fatalf("hung server gave %q", code)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("a hung server held the call too long")
	}
}

func TestLDAPBlockedAddress(t *testing.T) {
	d := newDir(t)
	// A name that resolves to loopback is blocked; only a literal address is the operator's word.
	_, port, _ := net.SplitHostPort(d.ln.Addr().String())
	s := d.service(t, func(p *Provider) { p.URL = "ldaps://localhost:" + port }, Settings{Timeout: time.Second, AllowIP: []string{"192.0.2.0/24"}})
	if _, code := check(t, s, "ann", "p"); code != Unavailable {
		t.Fatalf("a loopback directory without -idp-allow-ip gave %q", code)
	}
}

func TestBuildFilter(t *testing.T) {
	for _, u := range []string{"ann", "*", "a)(b", `a\b`, "a\x00b", "(|(uid=*))"} {
		f := BuildFilter("(uid=%s)", u)
		pk, err := ldap.CompileFilter(f)
		if err != nil {
			t.Fatalf("%q: %v", u, err)
		}
		if pk.Tag != ldap.FilterEqualityMatch || len(pk.Children) != 2 || pk.Children[1].Data.String() != u {
			t.Errorf("%q built %q: not one equality assertion on the name", u, f)
		}
	}
}

// A directory that accepts the connection and never answers StartTLS must not hold the
// call past the flow's limit.
func TestLDAPStartTLSSilent(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
		}
	}()
	d := newDir(t)
	s := d.service(t, func(p *Provider) { p.URL, p.StartTLS = "ldap://"+ln.Addr().String(), true }, Settings{Timeout: 200 * time.Millisecond})
	start := time.Now()
	if _, code := check(t, s, "ann", "p"); code != Unavailable && code != Timeout {
		t.Fatalf("silent directory gave %q", code)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("StartTLS held the call past the flow timeout")
	}
}
