// Package idp is the driver's external identity: the OIDC device-code flow and the LDAP
// bind behind the idp_* efuns (doc/driver/idp.md, doc/contracts/accounts.md). It holds
// the providers, their secrets and the tickets. It knows nothing about the lib or the
// game loop. Every error it hands out is a fixed code: never a URL, a token or a
// secret.
package idp

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// Kind is how a provider checks a person.
type Kind string

const (
	KindOIDC Kind = "oidc"
	KindLDAP Kind = "ldap"
)

// Provider is one entry of the operator's file. In the file, ClientSecret and
// BindPassword are references (env:VAR or file:PATH); LoadFile replaces them with the
// values. Nothing here is ever shown to the lib.
type Provider struct {
	Name string `json:"name"`
	Type Kind   `json:"type"`

	// OIDC. The endpoints may be left out: discovery from Issuer fills them in.
	Issuer            string   `json:"issuer"`
	ClientID          string   `json:"client_id"`
	ClientSecret      string   `json:"client_secret"` // empty means a public client
	Scopes            []string `json:"scopes"`
	DeviceURL         string   `json:"device_url"`
	TokenURL          string   `json:"token_url"`
	JWKSURL           string   `json:"jwks_url"`
	Hosts             []string `json:"hosts"`              // more hosts the endpoints may be on
	VerificationHosts []string `json:"verification_hosts"` // hosts the sign-in page may be on, besides the above

	// LDAP.
	URL          string `json:"url"` // ldaps://host[:port], or ldap://host[:port] with StartTLS
	StartTLS     bool   `json:"starttls"`
	CAFile       string `json:"ca_file"`
	BindDN       string `json:"bind_dn"`
	BindPassword string `json:"bind_password"`
	BaseDN       string `json:"base_dn"`
	Filter       string `json:"filter"`       // one %s, the escaped user name; default (uid=%s)
	SubjectAttr  string `json:"subject_attr"` // stable id; default entryUUID
	NameAttr     string `json:"name_attr"`    // display name; default displayName
}

// file is the shape of the -idp-config file.
type file struct {
	Providers []Provider `json:"providers"`
}

var nameRE = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// Load limits.
const maxProviders = 16

// LoadFile reads the provider file. read returns a file's bytes and getenv an
// environment variable. An error names the provider and the setting, never a value.
func LoadFile(path string, getenv func(string) string, read func(string) ([]byte, error)) ([]Provider, error) {
	raw, err := read(path)
	if err != nil {
		return nil, errors.New("cannot read the file")
	}
	var f file
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("bad JSON: %s", jsonErrText(err))
	}
	if dec.More() {
		return nil, errors.New("bad JSON: data after the document")
	}
	if len(f.Providers) == 0 || len(f.Providers) > maxProviders {
		return nil, fmt.Errorf("providers must hold 1 to %d entries", maxProviders)
	}
	seen := map[string]bool{}
	for i := range f.Providers {
		p := &f.Providers[i]
		if err := p.resolve(getenv, read); err != nil {
			return nil, fmt.Errorf("provider %q: %w", safeName(p.Name), err)
		}
		if seen[p.Name] {
			return nil, fmt.Errorf("provider %q is listed twice", p.Name)
		}
		seen[p.Name] = true
	}
	return f.Providers, nil
}

// jsonErrText keeps a syntax position and drops anything that could echo the file.
func jsonErrText(err error) string {
	var se *json.SyntaxError
	if errors.As(err, &se) {
		return fmt.Sprintf("syntax error at byte %d", se.Offset)
	}
	var ue *json.UnmarshalTypeError
	if errors.As(err, &ue) {
		return "wrong type for field " + ue.Field
	}
	if strings.Contains(err.Error(), "unknown field") {
		return "unknown field"
	}
	return "invalid"
}

func safeName(n string) string {
	if nameRE.MatchString(n) {
		return n
	}
	return "?"
}

// secretRef reads env:VAR or file:PATH. A plain value is refused, so a secret cannot sit
// in the file by mistake.
func secretRef(ref string, getenv func(string) string, read func(string) ([]byte, error)) (string, error) {
	var v string
	switch {
	case strings.HasPrefix(ref, "env:"):
		v = getenv(ref[4:])
	case strings.HasPrefix(ref, "file:"):
		b, err := read(ref[5:])
		if err != nil {
			return "", errors.New("cannot read its file")
		}
		v = strings.TrimRight(string(b), "\r\n")
	default:
		return "", errors.New("must be env:VAR or file:PATH, not the value")
	}
	if v == "" || strings.ContainsAny(v, "\x00\r\n") {
		return "", errors.New("is empty, not set or has control characters")
	}
	return v, nil
}

func (p *Provider) resolve(getenv func(string) string, read func(string) ([]byte, error)) error {
	if !nameRE.MatchString(p.Name) || p.Name == "local" {
		return errors.New("name must be 1 to 32 of a-z 0-9 _ - and not \"local\"")
	}
	var err error
	switch p.Type {
	case KindOIDC:
		return p.resolveOIDC(getenv, read)
	case KindLDAP:
		return p.resolveLDAP(getenv, read)
	default:
		err = errors.New("type must be oidc or ldap")
	}
	return err
}

// httpsURL checks an endpoint: https, a host, no user info, query or fragment.
func httpsURL(raw string, allowQuery bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || (u.RawQuery != "" && !allowQuery) {
		return nil, errors.New("must be an https URL with a host, and no credentials, query or fragment")
	}
	for _, r := range raw {
		if r <= ' ' || r == 0x7f {
			return nil, errors.New("has a space or control character")
		}
	}
	return u, nil
}

func printable(s string, limit int) bool {
	if s == "" || len(s) > limit {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func (p *Provider) resolveOIDC(getenv func(string) string, read func(string) ([]byte, error)) error {
	if _, err := httpsURL(p.Issuer, false); err != nil {
		return fmt.Errorf("issuer %w", err)
	}
	if !printable(p.ClientID, 256) {
		return errors.New("client_id is missing or not printable text")
	}
	if p.ClientSecret != "" {
		v, err := secretRef(p.ClientSecret, getenv, read)
		if err != nil {
			return fmt.Errorf("client_secret %w", err)
		}
		p.ClientSecret = v
	}
	if len(p.Scopes) == 0 {
		p.Scopes = []string{"openid", "profile"}
	}
	for _, s := range p.Scopes {
		if !printable(s, 64) || strings.ContainsAny(s, " \"\\") {
			return errors.New("scopes must be words")
		}
	}
	for name, v := range map[string]string{"device_url": p.DeviceURL, "token_url": p.TokenURL, "jwks_url": p.JWKSURL} {
		if v == "" {
			continue
		}
		if _, err := httpsURL(v, false); err != nil {
			return fmt.Errorf("%s %w", name, err)
		}
	}
	for _, h := range append(append([]string{}, p.Hosts...), p.VerificationHosts...) {
		if h != strings.ToLower(h) || strings.ContainsAny(h, "/@ ?#") || h == "" {
			return errors.New("hosts and verification_hosts take host[:port] in lower case")
		}
	}
	return nil
}

// basic is the client_secret_basic credential. It is registered as an httpx secret, so
// the HTTP client scrubs it from any reply that echoes it.
func (p *Provider) basic() string {
	if p.ClientSecret == "" {
		return ""
	}
	// RFC 6749 2.3.1: the id and secret are form-encoded before the base64.
	return base64.StdEncoding.EncodeToString([]byte(url.QueryEscape(p.ClientID) + ":" + url.QueryEscape(p.ClientSecret)))
}

func (p *Provider) resolveLDAP(getenv func(string) string, read func(string) ([]byte, error)) (err error) {
	if err := p.checkLDAPURL(); err != nil {
		return err
	}
	if p.BindDN == "" || p.BaseDN == "" || !printable(p.BindDN, 512) || !printable(p.BaseDN, 512) {
		return errors.New("bind_dn and base_dn are required")
	}
	if p.BindPassword == "" {
		return errors.New("bind_password is required: a reference env:VAR or file:PATH")
	}
	if p.BindPassword, err = secretRef(p.BindPassword, getenv, read); err != nil {
		return fmt.Errorf("bind_password %w", err)
	}
	if err := p.defaultLDAPSearch(); err != nil {
		return err
	}
	if p.CAFile != "" {
		if _, err := read(p.CAFile); err != nil {
			return errors.New("cannot read ca_file")
		}
	}
	return nil
}

// checkLDAPURL accepts ldaps://, or ldap:// only with StartTLS.
func (p *Provider) checkLDAPURL() error {
	u, err := url.Parse(p.URL)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return errors.New("url must be ldaps://host[:port] or ldap://host[:port]")
	}
	switch u.Scheme {
	case "ldaps":
	case "ldap":
		if !p.StartTLS {
			return errors.New("plain ldap:// is refused: use ldaps://, or set starttls")
		}
	default:
		return errors.New("url must start with ldaps:// or ldap://")
	}
	return nil
}

// defaultLDAPSearch fills the filter and attribute defaults and checks them.
func (p *Provider) defaultLDAPSearch() error {
	if p.Filter == "" {
		p.Filter = "(uid=%s)"
	}
	if strings.Count(p.Filter, "%s") != 1 || !strings.HasPrefix(p.Filter, "(") || !printable(p.Filter, 256) {
		return errors.New("filter must be an LDAP filter with exactly one %s")
	}
	if p.SubjectAttr == "" {
		p.SubjectAttr = "entryUUID"
	}
	if p.NameAttr == "" {
		p.NameAttr = "displayName"
	}
	for _, a := range []string{p.SubjectAttr, p.NameAttr} {
		if !attrRE.MatchString(a) {
			return errors.New("subject_attr and name_attr must be attribute names")
		}
	}
	return nil
}

var attrRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)
