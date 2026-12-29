package main

import (
	"math"
	"testing"
	"time"
)

func TestParseTimeout(t *testing.T) {
	for in, want := range map[string]time.Duration{"1s": time.Second, "500ms": 500 * time.Millisecond, "1m": time.Minute, "10ms": 10 * time.Millisecond} {
		if got, err := parseTimeout(in); err != nil || got != want {
			t.Errorf("%q: got %v, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "1", "fast", "0s", "-1s", "1ms", "2m", "1h"} {
		if d, err := parseTimeout(in); err == nil {
			t.Errorf("%q accepted as %v", in, d)
		}
	}
}

func TestDBLabel(t *testing.T) {
	for in, want := range map[string]string{
		"sqlite:x.db":                 "sqlite:x.db",
		"postgres://u:secret@host/db": "postgres:(hidden)",
		"":                            ":(hidden)",
	} {
		if got := dbLabel(in); got != want {
			t.Errorf("dbLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckTLS(t *testing.T) {
	for _, c := range []struct {
		addr, cert, key string
		ok              bool
	}{
		{"", "", "", true},
		{"", "c", "k", true},
		{":4443", "c", "k", true},
		{":4443", "", "k", false},
		{":4443", "c", "", false},
		{":4443", "", "", false},
	} {
		if err := checkTLS(c.addr, c.cert, c.key); (err == nil) != c.ok {
			t.Errorf("checkTLS(%q, %q, %q) = %v", c.addr, c.cert, c.key, err)
		}
	}
}

func TestBadRate(t *testing.T) {
	for _, r := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1} {
		if !badRate(r, 20) {
			t.Errorf("rate %v accepted", r)
		}
	}
	if badRate(10, 20) || badRate(0, 0) || !badRate(10, 0) {
		t.Error("ordinary rate/burst pairs misjudged")
	}
}
