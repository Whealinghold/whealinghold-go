package server

import (
	"context"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	l := NewLimiter(2)
	first, second := l.Acquire("a"), l.Acquire("a")
	if !first || !second {
		t.Fatal("first two from a must be allowed")
	}
	if l.Acquire("a") {
		t.Error("third from a must be refused")
	}
	if !l.Acquire("b") {
		t.Error("b has its own count")
	}
	l.Release("a")
	if !l.Acquire("a") {
		t.Error("a slot must be free after Release")
	}
	if l.Acquire("a") {
		t.Error("a refused connection must not have been counted, nor a release freed two")
	}
	for range 5 { // releasing more than acquired must not go negative and open the gate
		l.Release("zzz")
	}
	z1, z2, z3 := l.Acquire("zzz"), l.Acquire("zzz"), l.Acquire("zzz")
	if !z1 || !z2 || z3 {
		t.Error("extra Release changed the limit")
	}
}

func TestLimiterOff(t *testing.T) {
	for _, l := range []*Limiter{nil, NewLimiter(0), NewLimiter(-1)} {
		for range 100 {
			if !l.Acquire("a") {
				t.Fatal("no limit means every connection is allowed")
			}
		}
		l.Release("a")
	}
}

func TestPeerIP(t *testing.T) {
	tests := map[string]string{
		"203.0.113.5:4000":       "203.0.113.5",
		"[::1]:4000":             "::1",
		"[2001:db8::7]:1":        "2001:db8::7",
		"[::ffff:203.0.113.5]:9": "203.0.113.5", // IPv4 in IPv6 dress is the same address
		"[fe80::1%eth0]:9":       "fe80::1",
		"[2001:DB8:0:0::7]:1":    "2001:db8::7",
		"test":                   "test",
	}
	for in, want := range tests {
		if got := peerIP(in); got != want {
			t.Errorf("peerIP(%q) = %q, want %q", in, got, want)
		}
	}
}

// listen starts Serve on a loopback listener that shares lim and ids, and
// answers every Disconnect the way the game loop does.
func listen(t *testing.T, network, addr string, lim *Limiter, ids *atomic.Int64, events chan Event) net.Listener {
	t.Helper()
	ln, err := net.Listen(network, addr)
	if err != nil {
		t.Skipf("cannot listen on %s: %v", addr, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { ServeLimited(ctx, ln, events, ids, lim); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return ln
}

// attempt connects and says what happened: "refused" if the server sent the
// limit message, "accepted" if it greeted with telnet bytes.
func attempt(t *testing.T, ln net.Listener) (string, net.Conn) {
	t.Helper()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	n, err := io.ReadAtLeast(c, buf, 1)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(buf[:n]), "Too many connections from your address.") {
		if _, err := io.ReadAll(c); err != nil { // and then it is closed
			t.Fatalf("not closed after the message: %v", err)
		}
		return "refused", c
	}
	return "accepted", c
}

func TestServeLimitSharedAndReleased(t *testing.T) {
	for _, family := range []struct{ network, addr string }{{"tcp4", "127.0.0.1:0"}, {"tcp6", "[::1]:0"}} {
		t.Run(family.network, func(t *testing.T) {
			lim := NewLimiter(1)
			var ids atomic.Int64
			events := make(chan Event, 16)
			go func() { // the game loop's part: close a connection after its Disconnect
				for ev := range events {
					if ev.Kind == Disconnect {
						ev.Conn.Close()
					}
				}
			}()
			t.Cleanup(func() { close(events) })
			a := listen(t, family.network, family.addr, lim, &ids, events)
			b := listen(t, family.network, family.addr, lim, &ids, events)

			if got, first := attempt(t, a); got != "accepted" {
				t.Fatalf("first connection %s", got)
			} else {
				if got, _ := attempt(t, b); got != "refused" {
					t.Errorf("second connection on the other listener %s, want refused (limit is shared)", got)
				}
				if got, _ := attempt(t, a); got != "refused" {
					t.Errorf("second connection on the same listener %s, want refused", got)
				}
				first.Close()
			}
			// The first one ends; its slot comes back, on either listener.
			deadline := time.Now().Add(3 * time.Second)
			for {
				got, c := attempt(t, b)
				if got == "accepted" {
					c.Close()
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("slot was not released after the connection ended")
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

// A refused connection must not reach the game loop.
func TestRefusedConnectionSendsNoEvent(t *testing.T) {
	lim := NewLimiter(1)
	var ids atomic.Int64
	events := make(chan Event, 16)
	a := listen(t, "tcp4", "127.0.0.1:0", lim, &ids, events)
	_, first := attempt(t, a)
	defer first.Close()
	ev := <-events
	if ev.Kind != Connect {
		t.Fatalf("first event %v", ev.Kind)
	}
	if got, _ := attempt(t, a); got != "refused" {
		t.Fatalf("second %s", got)
	}
	select {
	case ev := <-events:
		t.Errorf("refused connection produced event kind %v", ev.Kind)
	case <-time.After(400 * time.Millisecond):
	}
	if ids.Load() != 1 {
		t.Errorf("ids = %d; a refused connection must not take an id", ids.Load())
	}
}
