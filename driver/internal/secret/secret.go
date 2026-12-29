// Package secret hashes and checks passwords (argon2id, PHC strings) and makes
// random tokens. See doc/contracts/accounts.md. Nothing here logs, and no error
// carries a secret or a hash.
package secret

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Params are the argon2id cost parameters.
type Params struct {
	Memory  uint32 // KiB
	Time    uint32
	Threads uint8
}

// Default is the OWASP minimum for argon2id.
var Default = Params{Memory: 19456, Time: 2, Threads: 1}

// Bounds on a stored hash, so a crafted one cannot make the driver allocate
// gigabytes or spin for minutes.
const (
	maxMemory  = 256 * 1024 // KiB
	maxTime    = 10
	maxThreads = 16
	saltLen    = 16
	keyLen     = 32
)

// ErrBadHash means the PHC string is malformed, unsupported or out of bounds.
var ErrBadHash = errors.New("bad hash")

var b64 = base64.RawStdEncoding

func (p Params) orDefault() Params {
	if p == (Params{}) {
		return Default
	}
	return p
}

// Hash returns the PHC string for secret. A zero p means Default.
func Hash(secret string, p Params) (string, error) {
	p = p.orDefault()
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", errors.New("no randomness")
	}
	key := argon2.IDKey([]byte(secret), salt, p.Time, p.Memory, p.Threads, keyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.Memory, p.Time, p.Threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Verify checks secret against the PHC string phc. rehash is true when ok and
// the stored parameters are weaker than current (zero means Default).
func Verify(secret, phc string, current Params) (ok, rehash bool, err error) {
	p, salt, want, err := parse(phc)
	if err != nil {
		return false, false, err
	}
	got := argon2.IDKey([]byte(secret), salt, p.Time, p.Memory, p.Threads, uint32(len(want))) //nolint:gosec // G115: parse limits want to 16..64 bytes
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return false, false, nil
	}
	c := current.orDefault()
	return true, p.Memory < c.Memory || p.Time < c.Time || p.Threads < c.Threads, nil
}

// parse reads "$argon2id$v=19$m=..,t=..,p=..$salt$key" strictly.
func parse(phc string) (p Params, salt, key []byte, err error) {
	f := strings.Split(phc, "$")
	if len(f) != 6 || f[0] != "" || f[1] != "argon2id" || f[2] != "v="+strconv.Itoa(argon2.Version) {
		return p, nil, nil, ErrBadHash
	}
	kv := strings.Split(f[3], ",")
	if len(kv) != 3 {
		return p, nil, nil, ErrBadHash
	}
	var v [3]uint64
	for i, name := range []string{"m=", "t=", "p="} {
		s, ok := strings.CutPrefix(kv[i], name)
		if !ok || s == "" || s[0] == '+' || s[0] == '-' {
			return p, nil, nil, ErrBadHash
		}
		if v[i], err = strconv.ParseUint(s, 10, 32); err != nil {
			return p, nil, nil, ErrBadHash
		}
	}
	if v[0] < 8 || v[0] > maxMemory || v[1] < 1 || v[1] > maxTime || v[2] < 1 || v[2] > maxThreads {
		return p, nil, nil, ErrBadHash
	}
	// v[i] were checked against maxMemory, maxTime and maxThreads just above.
	p = Params{Memory: uint32(v[0]), Time: uint32(v[1]), Threads: uint8(v[2])} //nolint:gosec // G115: bounded by the checks above
	if salt, err = b64.Strict().DecodeString(f[4]); err != nil || len(salt) < 8 || len(salt) > 64 {
		return p, nil, nil, ErrBadHash
	}
	if key, err = b64.Strict().DecodeString(f[5]); err != nil || len(key) < 16 || len(key) > 64 {
		return p, nil, nil, ErrBadHash
	}
	return p, salt, key, nil
}

// Random returns n random bytes (8 to 64) as lower-case hex.
func Random(n int) (string, error) {
	if n < 8 || n > 64 {
		return "", errors.New("n must be 8 to 64")
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", errors.New("no randomness")
	}
	return hex.EncodeToString(b), nil
}

// Digest returns the SHA-256 of text as lower-case hex.
func Digest(text string) string {
	s := sha256.Sum256([]byte(text))
	return hex.EncodeToString(s[:])
}
