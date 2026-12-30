package idp

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
)

// JWTLaw: the valid token always verifies, and a token that differs from it in one
// field (a claim changed, a header changed, the signature changed, a part dropped)
// never does.
type JWTLaw struct {
	key  *ecdsa.PrivateKey
	keys []pubKey
	now  time.Time
}

func (l *JWTLaw) Given() error {
	var err error
	l.key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	l.keys = []pubKey{{kid: "k", key: &l.key.PublicKey}}
	l.now = time.Now()
	return err
}

func jseg(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (l *JWTLaw) sign(hdr, claims map[string]any) string {
	in := jseg(hdr) + "." + jseg(claims)
	sum := sha256.Sum256([]byte(in))
	r, s, _ := ecdsa.Sign(rand.Reader, l.key, sum[:])
	return in + "." + base64.RawURLEncoding.EncodeToString(append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...))
}

func (l *JWTLaw) validClaims() map[string]any {
	return map[string]any{"iss": "https://id.example", "aud": "wheal", "sub": "u", "exp": l.now.Add(time.Hour).Unix()}
}

func (l *JWTLaw) verify(tok string) error {
	_, err := verifyToken(tok, l.keys, l.now, "https://id.example", "wheal")
	return err
}

func (l *JWTLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("valid", lexlegis.Inputs{lexlegis.In("name", gen.Choice([]string{"a", "Ann", "é", ""}))}, func(name string) {
			c := l.validClaims()
			c["name"] = name
			if err := l.verify(l.sign(map[string]any{"alg": "ES256", "kid": "k"}, c)); err != nil {
				panic("a valid token was refused")
			}
		}),
		lexlegis.Action("claim", lexlegis.Inputs{
			lexlegis.In("field", gen.Choice([]string{"iss", "aud", "exp", "nbf", "iat", "sub"})),
			lexlegis.In("bad", gen.Int(0, 3)),
		}, func(field string, bad int) {
			c := l.validClaims()
			day := 24 * time.Hour
			switch field {
			case "iss":
				c["iss"] = []any{"https://id.example.evil", "", "HTTPS://ID.EXAMPLE", 7}[bad]
			case "aud":
				c["aud"] = []any{"other", "", []string{"x", "y"}, 5}[bad]
			case "exp":
				c["exp"] = []any{l.now.Add(-time.Hour).Unix(), 0, "soon", l.now.Add(-day).Unix()}[bad]
			case "nbf":
				c["nbf"] = l.now.Add(time.Hour).Unix() + int64(bad)
			case "iat":
				c["iat"] = l.now.Add(time.Hour).Unix() + int64(bad)
			case "sub":
				delete(c, "sub") // a missing subject is caught by validSubject, after verification
				got, err := verifyToken(l.sign(map[string]any{"alg": "ES256", "kid": "k"}, c), l.keys, l.now, "https://id.example", "wheal")
				if err == nil && validSubject(got.Sub) {
					panic("a token with no subject was accepted")
				}
				return
			}
			if l.verify(l.sign(map[string]any{"alg": "ES256", "kid": "k"}, c)) == nil {
				panic(fmt.Sprintf("a token with a bad %s (%d) was accepted", field, bad))
			}
		}),
		lexlegis.Action("header", lexlegis.Inputs{
			lexlegis.In("alg", gen.Choice([]string{"none", "HS256", "RS256", "PS256", "ES384", "es256", ""})), lexlegis.In("kid", gen.Choice([]string{"k", "other", ""})),
		}, func(alg, kid string) {
			err := l.verify(l.sign(map[string]any{"alg": alg, "kid": kid}, l.validClaims()))
			// Only ES256 with the right kid (or no kid, one key) is valid for an EC key.
			if err == nil && alg != "ES256" {
				panic(fmt.Sprintf("alg %q kid %q was accepted", alg, kid))
			}
		}),
		lexlegis.Action("signature", lexlegis.Inputs{lexlegis.In("at", gen.Int(0, 63)), lexlegis.In("bit", gen.Int(0, 7))}, func(at, bit int) {
			tok := l.sign(map[string]any{"alg": "ES256", "kid": "k"}, l.validClaims())
			parts := strings.Split(tok, ".")
			sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
			sig[at] ^= 1 << bit
			if l.verify(parts[0]+"."+parts[1]+"."+base64.RawURLEncoding.EncodeToString(sig)) == nil {
				panic("a token with a changed signature was accepted")
			}
		}),
		lexlegis.Action("truncate", lexlegis.Inputs{lexlegis.In("n", gen.Int(0, 2))}, func(n int) {
			tok := l.sign(map[string]any{"alg": "ES256", "kid": "k"}, l.validClaims())
			parts := strings.Split(tok, ".")
			if l.verify(strings.Join(parts[:n], ".")) == nil || l.verify(tok+".x") == nil {
				panic("a malformed token was accepted")
			}
		}),
	}
}

func (l *JWTLaw) Check(c *lexlegis.C) {
	c.Verify(l.verify(l.sign(map[string]any{"alg": "ES256", "kid": "k"}, l.validClaims())) == nil, "the valid token no longer verifies")
}

func TestJWTLaw(t *testing.T) {
	lexlegis.Run(t, func() *JWTLaw { return &JWTLaw{} })
}
