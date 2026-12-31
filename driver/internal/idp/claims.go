package idp

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Code is why a sign-in did not work. These four are the only errors the lib is told.
type Code string

const (
	Denied      Code = "denied"
	Expired     Code = "expired"
	Timeout     Code = "timeout"
	Unavailable Code = "unavailable"
)

// Claims are what the lib gets after the driver verified an identity.
type Claims struct{ Issuer, Subject, Name string }

// Info is what the player is shown for a device-code sign-in.
type Info struct {
	URL, Code, Ticket string
	ExpiresIn         int
}

// Limits on what an identity provider can make the lib hold or a player see.
const (
	maxSubject = 255
	maxName    = 64
	maxURL     = 200
	maxCode    = 32
)

var ansiRE = regexp.MustCompile(`\x1b\[[0-?]*[\x20-\x2f]*[\x40-\x7e]`)

// cleanText removes terminal escapes and anything that is not printable, then cuts to
// maxName bytes on a character boundary.
func cleanText(s string) string {
	s = ansiRE.ReplaceAllString(s, "")
	var b strings.Builder
	for _, r := range s {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > maxName {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// validSubject says whether a provider's subject may be kept as it is. A subject is an
// identity key, so it is refused, never cleaned.
func validSubject(s string) bool {
	if s == "" || len(s) > maxSubject || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

var codeRE = regexp.MustCompile(`^[A-Za-z0-9-]{1,32}$`)

func cleanCode(s string) (string, bool) { return s, codeRE.MatchString(s) }

// cleanURL accepts the sign-in page only if it is https, short, free of control
// characters and on a host the operator named. A provider that is not trusted could
// otherwise show the player a phishing link.
func cleanURL(raw string, hosts map[string]bool) (string, bool) {
	if raw == "" || len(raw) > maxURL {
		return "", false
	}
	for _, r := range raw {
		if r <= ' ' || r == 0x7f || r > unicode.MaxASCII || r == '{' || r == '}' {
			return "", false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || !hosts[strings.ToLower(u.Host)] {
		return "", false
	}
	return u.String(), true
}
