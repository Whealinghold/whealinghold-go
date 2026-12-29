package loop

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
)

// guarded is a rec with a valid_connect hook.
type guarded struct {
	rec
	allow bool
	err   error
	asked []string
}

func (r *guarded) ValidConnect(ip string) (bool, error) {
	r.asked = append(r.asked, ip)
	return r.allow, r.err
}

func TestValidConnect(t *testing.T) {
	for name, tc := range map[string]struct {
		allow bool
		err   error
		in    bool
	}{
		"allowed": {allow: true, in: true},
		"denied":  {},
		"error":   {allow: true, err: errors.New("boom")}, // fails closed even if it also said true
	} {
		t.Run(name, func(t *testing.T) {
			rt := &guarded{allow: tc.allow, err: tc.err}
			g := newGame(rt)
			c := join(g, 1, "203.0.113.5:4000", false)
			if len(rt.asked) != 1 || rt.asked[0] != "203.0.113.5" {
				t.Errorf("hook asked %q, want the address without the port", rt.asked)
			}
			if tc.in {
				if rt.connects != 1 || g.conns[1] == nil {
					t.Error("an allowed client must connect")
				}
				return
			}
			if out := sent(c); out != refused {
				t.Errorf("client was sent %q, want the refusal", out)
			}
			// The reader goroutine still reports what it saw. None of it may reach the lib.
			line(g, c, "hello")
			g.handle(server.Event{Kind: server.GMCP, Conn: c, Pkg: "Core.Hello"})
			g.handle(server.Event{Kind: server.Disconnect, Conn: c})
			if rt.connects != 0 || len(rt.disconnects) != 0 || len(rt.inputs) != 0 || len(g.conns) != 0 {
				t.Errorf("a refused client reached the lib: %+v", rt)
			}
		})
	}
}

func TestNoConnectGuardAllows(t *testing.T) {
	rt := &rec{}
	g := newGame(rt)
	join(g, 1, "203.0.113.5:4000", false)
	if rt.connects != 1 {
		t.Error("a runtime without valid_connect must let everyone in")
	}
}

func TestIdleTimeout(t *testing.T) {
	rt := &rec{}
	g := newGame(rt)
	g.cfg.IdleTimeout = time.Minute
	c := join(g, 1, "203.0.113.5:4000", false)
	sent(c)
	now := time.Now()

	g.sweepIdle(now.Add(10 * time.Second))
	if out := sent(c); out != "" {
		t.Errorf("early sweep sent %q", out)
	}
	g.sweepIdle(now.Add(50 * time.Second)) // inside the last quarter
	if out := sent(c); !strings.Contains(out, "disconnected in") {
		t.Errorf("no warning: %q", out)
	}
	g.sweepIdle(now.Add(55 * time.Second))
	if out := sent(c); out != "" {
		t.Errorf("the warning was sent twice: %q", out)
	}
	line(g, c, "still here") // input resets the clock and the warning
	g.conns[1].last = now
	g.sweepIdle(now.Add(70 * time.Second))
	if rt.disconnects[1] != 1 || len(g.conns) != 0 {
		t.Fatalf("idle client not dropped: disconnects %v", rt.disconnects)
	}
	if out := sent(c); !strings.Contains(out, "idle too long") {
		t.Errorf("no goodbye: %q", out)
	}
}

func TestIdleSecretCountsAsActivityAndIdleToo(t *testing.T) {
	g := newGame(&rec{})
	g.cfg.IdleTimeout = time.Minute
	c := join(g, 1, "203.0.113.5:4000", true)
	g.ReadSecret(1, "Password: ", func(string) error { return nil }) //nolint:errcheck
	sent(c)
	start := g.conns[1].last
	g.sweepIdle(start.Add(2 * time.Minute)) // a client that never answers the prompt is idle
	if len(g.conns) != 0 {
		t.Error("a client stuck at a secret prompt must still time out")
	}
	c = join(g, 2, "203.0.113.5:4001", true)
	g.ReadSecret(2, "Password: ", func(string) error { return nil }) //nolint:errcheck
	g.conns[2].last = time.Now().Add(-50 * time.Second)
	line(g, c, "pw")
	if time.Since(g.conns[2].last) > time.Second {
		t.Error("the secret line must count as input")
	}
}

func TestSetIdleTimeout(t *testing.T) {
	g := newGame(&rec{})
	g.cfg.IdleTimeout = time.Minute
	join(g, 1, "203.0.113.5:4000", false)
	for _, d := range []time.Duration{time.Second, -time.Second, 25 * time.Hour} {
		if g.SetIdleTimeout(1, d) == nil {
			t.Errorf("%v accepted", d)
		}
	}
	if g.SetIdleTimeout(9, time.Minute) == nil {
		t.Error("an unknown connection must be an error")
	}
	if err := g.SetIdleTimeout(1, 0); err != nil {
		t.Fatal(err)
	}
	g.sweepIdle(time.Now().Add(24 * time.Hour))
	if len(g.conns) != 1 {
		t.Error("0 must turn the check off for this connection")
	}
	if err := g.SetIdleTimeout(1, time.Hour); err != nil || g.conns[1].idle != time.Hour {
		t.Errorf("set to an hour: %v %v", err, g.conns[1].idle)
	}
}

func TestSetIdleTimeoutRearmsWarning(t *testing.T) {
	g := newGame(&rec{})
	join(g, 1, "203.0.113.5:4000", false)
	g.conns[1].warned = true
	if err := g.SetIdleTimeout(1, time.Hour); err != nil || g.conns[1].warned {
		t.Errorf("a new limit must clear warned: %v %v", err, g.conns[1].warned)
	}
}
