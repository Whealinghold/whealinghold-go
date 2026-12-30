package idp

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"time"
)

// ID token checks. Only RS256, PS256 and ES256 are accepted, and the algorithm must fit
// the key's type, so "none", HS256 keyed with a public key, and mixing are all refused.

const (
	maxToken = 16 << 10
	maxKeys  = 32
	skew     = 60 * time.Second
)

var errToken = errors.New("bad token")

type jwk struct {
	Kty, Kid, Use, Alg, Crv, N, E, X, Y string
}

// pubKey is a verification key from a JWKS.
type pubKey struct {
	kid, alg string // alg is the key's own alg, "" if the JWKS did not say
	key      crypto.PublicKey
}

func b64(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }

// parseKeys reads a JWKS document. Keys it cannot use are skipped, not fatal.
func parseKeys(body []byte) []pubKey {
	var doc struct{ Keys []jwk }
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	var out []pubKey
	for i := range doc.Keys {
		k := &doc.Keys[i]
		if len(out) >= maxKeys {
			break
		}
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		switch k.Kty {
		case "RSA":
			n, e := b64(k.N)
			ev, e2 := b64(k.E)
			if len(n) == 0 || e != nil || e2 != nil || len(ev) == 0 || len(ev) > 4 {
				continue
			}
			exp := new(big.Int).SetBytes(ev)
			pk := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(exp.Int64())}
			if pk.N.BitLen() < 2048 || pk.E < 3 {
				continue
			}
			out = append(out, pubKey{k.Kid, k.Alg, pk})
		case "EC":
			x, e := b64(k.X)
			y, e2 := b64(k.Y)
			if k.Crv != "P-256" || e != nil || e2 != nil {
				continue
			}
			if len(x) != 32 || len(y) != 32 {
				continue
			}
			pk, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
			if err != nil { // also checks the point is on the curve
				continue
			}
			out = append(out, pubKey{k.Kid, k.Alg, pk})
		}
	}
	return out
}

type jwtHeader struct {
	Alg, Kid, Typ string
	Crit          []string
}

type idClaims struct {
	Iss  string          `json:"iss"`
	Sub  string          `json:"sub"`
	Aud  json.RawMessage `json:"aud"`
	Exp  *float64        `json:"exp"`
	Nbf  *float64        `json:"nbf"`
	Iat  *float64        `json:"iat"`
	Name string          `json:"name"`
	User string          `json:"preferred_username"`
}

// tokenKid returns the key id in the token's header, without trusting anything else.
func tokenKid(tok string) string {
	h, _, ok := strings.Cut(tok, ".")
	if !ok || len(tok) > maxToken {
		return ""
	}
	raw, err := b64(h)
	if err != nil {
		return ""
	}
	var hd jwtHeader
	if json.Unmarshal(raw, &hd) != nil {
		return ""
	}
	return hd.Kid
}

// verifyToken checks the signature against keys, then issuer, audience and the times.
func verifyToken(tok string, keys []pubKey, now time.Time, iss, aud string) (idClaims, error) {
	var c idClaims
	if len(tok) > maxToken {
		return c, errToken
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return c, errToken
	}
	rawH, err := b64(parts[0])
	if err != nil {
		return c, errToken
	}
	var hd jwtHeader
	if json.Unmarshal(rawH, &hd) != nil || len(hd.Crit) > 0 {
		return c, errToken
	}
	sig, err := b64(parts[2])
	if err != nil {
		return c, errToken
	}
	key, ok := pickKey(keys, hd)
	if !ok || !verifySig(hd.Alg, key, []byte(parts[0]+"."+parts[1]), sig) {
		return c, errToken
	}
	rawP, err := b64(parts[1])
	if err != nil || json.Unmarshal(rawP, &c) != nil {
		return c, errToken
	}
	if c.Iss != iss || c.Exp == nil || !audOK(c.Aud, aud) {
		return c, errToken
	}
	t := func(f float64) time.Time { return time.Unix(int64(f), 0) }
	if !now.Before(t(*c.Exp).Add(skew)) || (c.Nbf != nil && t(*c.Nbf).After(now.Add(skew))) || (c.Iat != nil && t(*c.Iat).After(now.Add(skew))) {
		return c, errToken
	}
	return c, nil
}

// pickKey finds the key the header names. Without a kid it takes the only key.
func pickKey(keys []pubKey, h jwtHeader) (pubKey, bool) {
	var found []pubKey
	for _, k := range keys {
		if h.Kid == "" || k.kid == h.Kid {
			found = append(found, k)
		}
	}
	if len(found) != 1 || (h.Kid == "" && len(keys) != 1) {
		return pubKey{}, false
	}
	k := found[0]
	return k, k.alg == "" || k.alg == h.Alg
}

func verifySig(alg string, k pubKey, signed, sig []byte) bool {
	sum := sha256.Sum256(signed)
	switch pk := k.key.(type) {
	case *rsa.PublicKey:
		switch alg {
		case "RS256":
			return rsa.VerifyPKCS1v15(pk, crypto.SHA256, sum[:], sig) == nil
		case "PS256":
			return rsa.VerifyPSS(pk, crypto.SHA256, sum[:], sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) == nil
		}
	case *ecdsa.PublicKey:
		if alg == "ES256" && len(sig) == 64 {
			return ecdsa.Verify(pk, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
		}
	}
	return false
}

func audOK(raw json.RawMessage, want string) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one == want
	}
	var many []string
	if json.Unmarshal(raw, &many) != nil {
		return false
	}
	for _, a := range many {
		if a == want {
			return true
		}
	}
	return false
}
