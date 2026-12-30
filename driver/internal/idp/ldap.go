package idp

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"

	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
)

const (
	maxUser     = 64
	maxPassword = 1024
)

// BuildFilter puts the escaped user name into the provider's filter template. The name
// can only ever be the value of the one assertion the operator wrote.
func BuildFilter(tmpl, user string) string {
	return strings.Replace(tmpl, "%s", ldap.EscapeFilter(user), 1)
}

// CheckLogin says whether a user name and password may be sent to a directory. An empty
// password is refused here, before any connection: most directories treat it as an
// anonymous bind that succeeds.
func CheckLogin(user, pass string) bool {
	if user == "" || len(user) > maxUser || pass == "" || len(pass) > maxPassword || strings.ContainsRune(pass, 0) {
		return false
	}
	for _, r := range user {
		if r < ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

// Password checks a user against the directory: a search with the service account for
// exactly one entry, then a bind as the DN that was found. It runs in its own goroutine.
// Every answer except a broken directory is Denied, whether the user exists or not.
func (s *Service) Password(f *Flow, user, pass string) (Claims, Code) {
	p := f.p
	if !CheckLogin(user, pass) {
		return Claims{}, Denied
	}
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-f.ctx.Done():
		return Claims{}, codeFromErr(f.ctx)
	}
	conn, err := s.dialLDAP(f.ctx, p)
	if err != nil {
		logFail(p, "ldap connect failed")
		return Claims{}, codeFromErr(f.ctx)
	}
	defer conn.Close()
	stop := context.AfterFunc(f.ctx, func() { conn.Close() }) // a cancelled flow does not wait on the socket
	defer stop()
	conn.SetTimeout(s.set.Timeout)

	if err := conn.Bind(p.BindDN, p.BindPassword); err != nil {
		logFail(p, "ldap service account bind failed")
		return Claims{}, codeFromErr(f.ctx)
	}
	req := ldap.NewSearchRequest(p.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, int(s.set.Timeout/time.Second)+1, false,
		BuildFilter(p.Filter, user), []string{p.SubjectAttr, p.NameAttr, "cn"}, nil)
	res, err := conn.Search(req)
	if err != nil && !ldap.IsErrorWithCode(err, ldap.LDAPResultSizeLimitExceeded) {
		logFail(p, "ldap search failed")
		return Claims{}, codeFromErr(f.ctx)
	}
	if err != nil || len(res.Entries) != 1 {
		return Claims{}, Denied // none, or more than one: never guess
	}
	e := res.Entries[0]
	if err := conn.Bind(e.DN, pass); err != nil {
		if ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) {
			return Claims{}, Denied
		}
		logFail(p, "ldap user bind failed")
		return Claims{}, codeFromErr(f.ctx)
	}
	sub := e.GetAttributeValue(p.SubjectAttr)
	if !validSubject(sub) {
		logFail(p, "ldap subject attribute is missing or not printable")
		return Claims{}, Unavailable
	}
	name := e.GetAttributeValue(p.NameAttr)
	if name == "" {
		name = e.GetAttributeValue("cn")
	}
	return Claims{Issuer: "ldap:" + p.Name, Subject: sub, Name: cleanText(name)}, ""
}

// dialLDAP connects with the address guard, TLS 1.2 or later and verification on. Plain
// ldap:// is only ever used to start TLS. It never follows referrals (go-ldap does not).
func (s *Service) dialLDAP(ctx context.Context, p *provider) (*ldap.Conn, error) {
	u, err := url.Parse(p.URL)
	if err != nil {
		return nil, err
	}
	d := &net.Dialer{Timeout: s.set.Timeout, Control: httpx.SafeControl(s.pol)}
	tc := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname(), RootCAs: p.ldapCA}
	if u.Scheme == "ldaps" {
		return ldap.DialURL(p.URL, ldap.DialWithDialer(d), ldap.DialWithTLSConfig(tc))
	}
	c, err := ldap.DialURL(p.URL, ldap.DialWithDialer(d))
	if err != nil {
		return nil, err
	}
	// StartTLS has no timeout of its own: bound its reply, and close the socket when the
	// flow ends so a silent directory cannot hold a slot (Password re-arms both).
	c.SetTimeout(s.set.Timeout)
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if err := c.StartTLS(tc); err != nil {
		c.Close()
		return nil, errors.New("starttls failed")
	}
	return c, nil
}
