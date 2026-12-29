package laws_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
)

// SecretHashLaw: Verify(Hash(p)) is true, a different password never verifies, a bad
// or out-of-bounds PHC string gives ErrBadHash and never panics, rehash is true
// exactly when the password matched and the stored cost is below the current cost,
// and Random(n) is 2n lower-case hex digits for n in 8..64, an error outside, and
// never repeats.
type SecretHashLaw struct {
	seen map[string]bool
	fail string // first broken rule, reported by Check
}

// cheap is the cost used for stored hashes; the currents are what Verify compares to.
var (
	secretCheap    = secret.Params{Memory: 8, Time: 1, Threads: 1}
	secretCurrents = []secret.Params{
		{Memory: 8, Time: 1, Threads: 1},  // same: no rehash
		{Memory: 16, Time: 1, Threads: 1}, // memory higher
		{Memory: 8, Time: 2, Threads: 1},  // time higher
		{Memory: 8, Time: 1, Threads: 2},  // threads higher
		{},                                // zero means Default, far above cheap
	}
)

// secretBad are broken or out-of-bounds hashes. The key and salt are valid base64.
var secretBad = map[string]string{
	"empty":        "",
	"junk":         "not a hash",
	"dollars":      "$$$$$$",
	"bcrypt":       "$2a$10$abcdefghijklmnopqrstuuabcdefghijklmnopqrstuvwxyz01234",
	"argon2i":      "$argon2i$v=19$m=8,t=1,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5",
	"old version":  "$argon2id$v=16$m=8,t=1,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5",
	"huge m":       "$argon2id$v=19$m=4294967295,t=1,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"m over limit": "$argon2id$v=19$m=262145,t=1,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"m below 8":    "$argon2id$v=19$m=7,t=1,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"huge t":       "$argon2id$v=19$m=8,t=4294967295,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"t over limit": "$argon2id$v=19$m=8,t=11,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"t zero":       "$argon2id$v=19$m=8,t=0,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"huge p":       "$argon2id$v=19$m=8,t=1,p=4294967295$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"p over limit": "$argon2id$v=19$m=8,t=1,p=17$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"p 256":        "$argon2id$v=19$m=8,t=1,p=256$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"p zero":       "$argon2id$v=19$m=8,t=1,p=0$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"negative m":   "$argon2id$v=19$m=-8,t=1,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"plus m":       "$argon2id$v=19$m=+8,t=1,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"overflow m":   "$argon2id$v=19$m=99999999999999999999,t=1,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"missing p":    "$argon2id$v=19$m=8,t=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"wrong order":  "$argon2id$v=19$t=1,m=8,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5",
	"short salt":   "$argon2id$v=19$m=8,t=1,p=1$c2FsdA$a2V5a2V5a2V5a2V5a2V5",
	"long salt":    "$argon2id$v=19$m=8,t=1,p=1$" + strings.Repeat("QUFB", 30) + "$a2V5a2V5a2V5a2V5a2V5",
	"short key":    "$argon2id$v=19$m=8,t=1,p=1$c2FsdHNhbHRzYWx0$a2V5",
	"long key":     "$argon2id$v=19$m=8,t=1,p=1$c2FsdHNhbHRzYWx0$" + strings.Repeat("QUFB", 30),
	"bad base64":   "$argon2id$v=19$m=8,t=1,p=1$!!!!!!!!!!!!$a2V5a2V5a2V5a2V5a2V5",
	"padded b64":   "$argon2id$v=19$m=8,t=1,p=1$c2FsdHNhbHRzYQ==$a2V5a2V5a2V5a2V5a2V5",
	"extra field":  "$argon2id$v=19$m=8,t=1,p=1$c2FsdHNhbHRzYWx0$a2V5a2V5a2V5a2V5a2V5$x",
	"nul bytes":    "$argon2id$v=19$m=8,t=1,p=1$\x00\x00\x00$\x00",
}

func (l *SecretHashLaw) Given() error { l.seen, l.fail = map[string]bool{}, ""; return nil }

func (l *SecretHashLaw) Actions() []lexlegis.ActionDef {
	var bad []string
	for k := range secretBad {
		bad = append(bad, k)
	}
	slices.Sort(bad)
	currents := make([]int, len(secretCurrents))
	for i := range currents {
		currents[i] = i
	}
	return []lexlegis.ActionDef{
		lexlegis.Action("roundtrip", lexlegis.Inputs{lexlegis.In("pw", gen.String()), lexlegis.In("other", gen.String()), lexlegis.In("cur", gen.Choice(currents))},
			func(pw, other string, cur int) {
				phc, err := secret.Hash(pw, secretCheap)
				if err != nil {
					l.fail = fmt.Sprint(err)
					return
				}
				ok, rehash, err := secret.Verify(pw, phc, secretCurrents[cur])
				if err != nil || !ok {
					l.fail = fmt.Sprint(fmt.Sprintf("own hash did not verify: ok=%v err=%v", ok, err))
					return
				}
				c, s := secretCurrents[cur], secretCheap
				if c == (secret.Params{}) {
					c = secret.Default
				}
				if want := s.Memory < c.Memory || s.Time < c.Time || s.Threads < c.Threads; rehash != want {
					l.fail = fmt.Sprint(fmt.Sprintf("rehash=%v, want %v (stored %+v, current %+v)", rehash, want, s, c))
					return
				}
				if other != pw {
					ok, rehash, err := secret.Verify(other, phc, secretCurrents[cur])
					if ok || rehash || err != nil {
						l.fail = fmt.Sprint(fmt.Sprintf("other password: ok=%v rehash=%v err=%v", ok, rehash, err))
						return
					}
				}
			}),
		lexlegis.Action("malformed", lexlegis.Inputs{lexlegis.In("name", gen.Choice(bad)), lexlegis.In("pw", gen.String())},
			func(name, pw string) {
				ok, rehash, err := secret.Verify(pw, secretBad[name], secret.Params{})
				if ok || rehash || !errors.Is(err, secret.ErrBadHash) {
					l.fail = fmt.Sprint(fmt.Sprintf("%s: ok=%v rehash=%v err=%v", name, ok, rehash, err))
					return
				}
			}),
		lexlegis.Action("junk", lexlegis.Inputs{lexlegis.In("phc", gen.String())}, func(phc string) {
			// Random text must be rejected, and never panic.
			if ok, _, err := secret.Verify("x", phc, secret.Params{}); ok || !errors.Is(err, secret.ErrBadHash) {
				l.fail = fmt.Sprint(fmt.Sprintf("%q: ok=%v err=%v", phc, ok, err))
				return
			}
		}),
		lexlegis.Action("random", lexlegis.Inputs{lexlegis.In("n", gen.Int(-5, 80))}, func(n int) {
			s, err := secret.Random(n)
			if n < 8 || n > 64 {
				if err == nil {
					l.fail = fmt.Sprint(fmt.Sprintf("Random(%d) succeeded", n))
					return
				}
				return
			}
			if err != nil || len(s) != 2*n || strings.Trim(s, "0123456789abcdef") != "" {
				l.fail = fmt.Sprint(fmt.Sprintf("Random(%d) = %q, %v", n, s, err))
				return
			}
			if l.seen[s] {
				l.fail = fmt.Sprint("Random repeated " + s)
				return
			}
			l.seen[s] = true
		}),
	}
}

func (l *SecretHashLaw) Check(c *lexlegis.C) { c.Verify(l.fail == "", "%s", l.fail) }

func (*SecretHashLaw) Runs() int { return 60 } // each hash costs a little

func TestSecretHashLaw(t *testing.T) {
	lexlegis.Run(t, func() *SecretHashLaw { return &SecretHashLaw{} })
}
