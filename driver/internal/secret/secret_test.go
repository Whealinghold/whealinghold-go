package secret

import (
	"errors"
	"strings"
	"testing"
)

var cheap = Params{Memory: 64, Time: 1, Threads: 1}

func TestHashVerify(t *testing.T) {
	h, err := Hash("hunter2", cheap)
	if err != nil || !strings.HasPrefix(h, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Fatalf("hash=%q err=%v", h, err)
	}
	if strings.Contains(h, "hunter2") {
		t.Fatal("hash contains the secret")
	}
	if ok, re, err := Verify("hunter2", h, cheap); !ok || re || err != nil {
		t.Errorf("good: ok=%v rehash=%v err=%v", ok, re, err)
	}
	if ok, _, err := Verify("hunter3", h, cheap); ok || err != nil {
		t.Errorf("wrong secret: ok=%v err=%v", ok, err)
	}
	h2, _ := Hash("hunter2", cheap)
	if h == h2 {
		t.Error("two hashes share a salt")
	}
}

// Known answer: the same inputs as the argon2 reference README (password,
// somesalt, t=2, m=64MiB, p=4, 24 bytes). The README's own output is for argon2i
// (45d7ac72...); this pins argon2id as x/crypto computes it, so a change in the
// PHC encoding or the variant is caught.
func TestKnownAnswer(t *testing.T) {
	const phc = "$argon2id$v=19$m=65536,t=2,p=4$c29tZXNhbHQ$F1jG2CV3/Nr+yRuIsPKw0J9r4s7cJHBU"
	if ok, re, err := Verify("password", phc, Params{65536, 2, 4}); !ok || re || err != nil {
		t.Errorf("ok=%v rehash=%v err=%v", ok, re, err)
	}
	if ok, _, _ := Verify("Password", phc, Params{65536, 2, 4}); ok {
		t.Error("wrong secret verified")
	}
}

func TestRehash(t *testing.T) {
	h, _ := Hash("pw", cheap)
	for _, c := range []Params{{128, 1, 1}, {64, 2, 1}, {64, 1, 2}} {
		if ok, re, _ := Verify("pw", h, c); !ok || !re {
			t.Errorf("current %v: ok=%v rehash=%v", c, ok, re)
		}
	}
	if _, re, _ := Verify("pw", h, Params{32, 1, 1}); re {
		t.Error("stronger stored hash flagged for rehash")
	}
	// zero current means Default, which is much stronger than cheap
	if _, re, _ := Verify("pw", h, Params{}); !re {
		t.Error("zero current should mean defaults")
	}
}

func TestTamper(t *testing.T) {
	h, _ := Hash("pw", cheap)
	f := strings.Split(h, "$")
	flip := func(s string) string {
		b := []byte(s)
		if b[0] == 'A' {
			b[0] = 'B'
		} else {
			b[0] = 'A'
		}
		return string(b)
	}
	f[5] = flip(f[5])
	if ok, _, err := Verify("pw", strings.Join(f, "$"), cheap); ok || err != nil {
		t.Errorf("tampered key: ok=%v err=%v", ok, err)
	}
	f = strings.Split(h, "$")
	f[4] = flip(f[4])
	if ok, _, _ := Verify("pw", strings.Join(f, "$"), cheap); ok {
		t.Error("tampered salt verified")
	}
}

func TestBadHashes(t *testing.T) {
	h, _ := Hash("pw", cheap)
	f := strings.Split(h, "$")
	with := func(i int, v string) string {
		g := slicesClone(f)
		g[i] = v
		return strings.Join(g, "$")
	}
	for name, bad := range map[string]string{
		"empty":       "",
		"garbage":     "hello",
		"bcrypt":      "$2a$10$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ012345",
		"argon2i":     with(1, "argon2i"),
		"version":     with(2, "v=16"),
		"huge memory": with(3, "m=4194304,t=1,p=1"),
		"huge time":   with(3, "m=64,t=1000,p=1"),
		"huge p":      with(3, "m=64,t=1,p=200"),
		"zero t":      with(3, "m=64,t=0,p=1"),
		"overflow":    with(3, "m=99999999999,t=1,p=1"),
		"signed":      with(3, "m=+64,t=1,p=1"),
		"order":       with(3, "t=1,m=64,p=1"),
		"short salt":  with(4, "AAAA"),
		"short key":   with(5, "AAAA"),
		"not base64":  with(5, "!!!!"),
		"extra field": h + "$x",
	} {
		ok, re, err := Verify("pw", bad, cheap)
		if ok || re || !errors.Is(err, ErrBadHash) {
			t.Errorf("%s: ok=%v rehash=%v err=%v", name, ok, re, err)
		}
	}
}

func slicesClone(s []string) []string { return append([]string(nil), s...) }

func TestRandomDigest(t *testing.T) {
	a, err := Random(16)
	b, _ := Random(16)
	if err != nil || len(a) != 32 || a == b || strings.ToLower(a) != a {
		t.Errorf("a=%q b=%q err=%v", a, b, err)
	}
	for _, n := range []int{-1, 0, 7, 65} {
		if _, err := Random(n); err == nil {
			t.Errorf("Random(%d) accepted", n)
		}
	}
	if x, err := Random(64); err != nil || len(x) != 128 {
		t.Errorf("Random(64) = %d, %v", len(x), err)
	}
	if got := Digest("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("digest=%s", got)
	}
}
