package loop

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

func connPick(f func(id vm.ConnID) bool) func() []vm.ConnID {
	return func() []vm.ConnID {
		var out []vm.ConnID
		for _, id := range ids {
			if f(id) {
				out = append(out, id)
			}
		}
		return out
	}
}

// ---- BanLaw ----

// connGuardRT is a rec whose valid_connect answers come from a per-address table.
type connGuardRT struct {
	rec
	outcome map[string]string // ip -> allow | deny | err-true | err-false
	asked   []string
	gmcps   int
}

func (r *connGuardRT) ValidConnect(ip string) (bool, error) {
	r.asked = append(r.asked, ip)
	switch r.outcome[ip] {
	case "allow":
		return true, nil
	case "err-true": // an error must win over the true
		return true, errors.New("hook failed")
	case "err-false":
		return false, errors.New("hook failed")
	}
	return false, nil // deny; also what a nil from the lib becomes
}

var connAddrs = []string{"198.51.100.1", "198.51.100.2", "203.0.113.7"}
var connOutcomes = []string{"allow", "deny", "err-true", "err-false"}

// BanLaw: with a valid_connect hook, a refused client is told why, closed, and never
// reaches the lib (no Connect, Input or Disconnect); an admitted one behaves as
// without a hook, and gets Disconnect exactly once.
type BanLaw struct {
	g  *game
	rt *connGuardRT

	conns    map[vm.ConnID]*server.Conn // network view
	admitted map[vm.ConnID]bool         // the current connection on the id was let in
	admits   map[vm.ConnID]int          // connections let in, per id
	ended    map[vm.ConnID]int          // of those, how many ended
	got      map[vm.ConnID]string       // bytes sent to the current connection
	refusals int
	connects int
	inputs   []string
	n        int
}

func (l *BanLaw) Given() error {
	l.rt = &connGuardRT{outcome: map[string]string{}}
	l.g = newGame(l.rt)
	l.conns, l.admitted = map[vm.ConnID]*server.Conn{}, map[vm.ConnID]bool{}
	l.admits, l.ended, l.got = map[vm.ConnID]int{}, map[vm.ConnID]int{}, map[vm.ConnID]string{}
	return nil
}

func (l *BanLaw) Actions() []lexlegis.ActionDef {
	free := lexlegis.In("id", gen.Choice(connPick(func(id vm.ConnID) bool { return l.conns[id] == nil })))
	open := lexlegis.In("id", gen.Choice(connPick(func(id vm.ConnID) bool { return l.conns[id] != nil })))
	return []lexlegis.ActionDef{
		lexlegis.Action("hook", lexlegis.Inputs{lexlegis.In("ip", gen.Choice(connAddrs)), lexlegis.In("outcome", gen.Choice(connOutcomes))},
			func(ip, outcome string) { l.rt.outcome[ip] = outcome }),
		lexlegis.Action("connect", lexlegis.Inputs{free, lexlegis.In("ip", gen.Choice(connAddrs))}, func(id vm.ConnID, ip string) {
			c := server.NewConn(int64(id), ip+":4000")
			l.conns[id], l.got[id] = c, ""
			l.admitted[id] = l.rt.outcome[ip] == "allow" // a stale outcome is "deny": fail closed
			if l.admitted[id] {
				l.admits[id]++
				l.connects++
			} else {
				l.refusals++
			}
			l.g.handle(server.Event{Kind: server.Connect, Conn: c})
			l.take(id)
		}),
		lexlegis.Action("input", lexlegis.Inputs{open}, func(id vm.ConnID) {
			l.n++
			text := fmt.Sprintf("line%d", l.n)
			if l.admitted[id] {
				l.inputs = append(l.inputs, fmt.Sprintf("%d:%s", id, text))
			}
			line(l.g, l.conns[id], text)
			l.take(id)
		}),
		lexlegis.Action("gmcp", lexlegis.Inputs{open}, func(id vm.ConnID) {
			l.g.handle(server.Event{Kind: server.GMCP, Conn: l.conns[id], Pkg: "Core.Supports.Set", Data: `["Room 1"]`})
			l.take(id)
		}),
		lexlegis.Action("disconnect", lexlegis.Inputs{open}, func(id vm.ConnID) {
			l.g.handle(server.Event{Kind: server.Disconnect, Conn: l.conns[id]})
			l.take(id)
			if l.admitted[id] {
				l.ended[id]++
			}
			delete(l.conns, id)
			l.admitted[id] = false
		}),
	}
}

func (l *BanLaw) take(id vm.ConnID) { l.got[id] += sent(l.conns[id]) }

func (l *BanLaw) Check(c *lexlegis.C) {
	c.Verify(l.rt.connects == l.connects, "Runtime.Connect called %d times, want %d", l.rt.connects, l.connects)
	c.Verify(strings.Join(l.rt.inputs, " ") == strings.Join(l.inputs, " "), "Runtime.Input got %q, want %q", l.rt.inputs, l.inputs)
	c.Verify(len(l.rt.asked) == l.connects+l.refusals, "hook asked %d times for %d connections", len(l.rt.asked), l.connects+l.refusals)
	for _, ip := range l.rt.asked {
		c.Verify(!strings.Contains(ip, ":"), "hook was given %q, want the address without the port", ip)
	}
	c.Verify(int(l.g.cfg.Metrics.BanRefusals.Load()) == l.refusals, "BanRefusals = %d, want %d", l.g.cfg.Metrics.BanRefusals.Load(), l.refusals)
	for _, id := range ids {
		live := 0
		if l.conns[id] != nil && l.admitted[id] {
			live = 1
		}
		c.Verify(l.rt.disconnects[id] == l.admits[id]-live, "client %d: %d admitted, %d live, Disconnect called %d times", id, l.admits[id], live, l.rt.disconnects[id])
		c.Verify(l.ended[id] == l.rt.disconnects[id], "client %d: %d ended, Disconnect called %d times", id, l.ended[id], l.rt.disconnects[id])
		conn := l.conns[id]
		if conn == nil {
			continue
		}
		if l.admitted[id] {
			c.Verify(!strings.Contains(l.got[id], refused) && !connClosed(conn), "client %d was let in but got %q, closed=%v", id, l.got[id], connClosed(conn))
		} else {
			c.Verify(l.got[id] == refused && connClosed(conn), "client %d was refused but got %q, closed=%v", id, l.got[id], connClosed(conn))
		}
	}
}

func TestBanLaw(t *testing.T) { lexlegis.Run(t, func() *BanLaw { return &BanLaw{} }) }

// ---- IdleLaw ----

type connIdleState struct {
	conn    *server.Conn
	live    bool          // the loop still knows it
	limit   time.Duration // the model's idle limit
	last    time.Time     // the model's last input
	warns   int           // warnings since the last input or limit change
	secret  bool
	dropped bool
	bye     string
}

// IdleLaw drives sweepIdle on a virtual clock (the test pins each connection's last
// input to it). A client is warned at most once per quiet spell, dropped only once
// its limit has passed with no input and always then, input restarts the clock, a
// limit of 0 never drops, a pending read_secret changes none of this, and a dropped
// client gets Disconnect exactly once.
type IdleLaw struct {
	g      *game
	rt     *rec
	now    time.Time
	st     map[vm.ConnID]*connIdleState
	opened map[vm.ConnID]int
	n      int
	bad    []string
}

const connBaseIdle = time.Minute

func (l *IdleLaw) Given() error {
	l.rt = &rec{}
	l.g = newGame(l.rt)
	l.g.cfg.IdleTimeout = connBaseIdle
	l.now = time.Now()
	l.st, l.opened = map[vm.ConnID]*connIdleState{}, map[vm.ConnID]int{}
	return nil
}

func (l *IdleLaw) fail(format string, a ...any) { l.bad = append(l.bad, fmt.Sprintf(format, a...)) }

// read collects what was sent to id and counts the idle messages in it.
func (l *IdleLaw) read(id vm.ConnID) (warned, bye bool) {
	s := l.st[id]
	out := sent(s.conn)
	if n := strings.Count(out, "idle a while"); n > 0 {
		s.warns += n
		warned = true
	}
	return warned, strings.Contains(out, "idle too long")
}

var connLimits = []time.Duration{0, -time.Second, time.Second, 9 * time.Second, 10 * time.Second, 12 * time.Second,
	40 * time.Second, 90 * time.Second, 24 * time.Hour, 24*time.Hour + time.Second}
var connAdvance = []time.Duration{0, time.Second, 5 * time.Second, 20 * time.Second, 31 * time.Second, 70 * time.Second, 25 * time.Hour}

func (l *IdleLaw) Actions() []lexlegis.ActionDef {
	free := lexlegis.In("id", gen.Choice(connPick(func(id vm.ConnID) bool { return l.st[id] == nil })))
	open := lexlegis.In("id", gen.Choice(connPick(func(id vm.ConnID) bool { return l.st[id] != nil })))
	live := lexlegis.In("id", gen.Choice(connPick(func(id vm.ConnID) bool { return l.st[id] != nil && l.st[id].live })))
	return []lexlegis.ActionDef{
		lexlegis.Action("connect", lexlegis.Inputs{free}, func(id vm.ConnID) {
			c := join(l.g, int64(id), "203.0.113.5:4000", true)
			l.g.conns[id].last = l.now
			l.st[id] = &connIdleState{conn: c, live: true, limit: connBaseIdle, last: l.now}
			l.opened[id]++
			sent(c)
		}),
		lexlegis.Action("input", lexlegis.Inputs{open}, func(id vm.ConnID) {
			s := l.st[id]
			l.n++
			line(l.g, s.conn, fmt.Sprintf("l%d", l.n))
			if s.live {
				l.g.conns[id].last = l.now
				s.last, s.warns, s.secret = l.now, 0, false
			}
			l.read(id)
		}),
		lexlegis.Action("secret", lexlegis.Inputs{live}, func(id vm.ConnID) {
			s := l.st[id]
			_, err := l.g.ReadSecret(id, "pw: ", func(string) error { return nil })
			if (err == nil) == s.secret {
				l.fail("ReadSecret(%d) err=%v with secret pending=%v", id, err, s.secret)
			}
			s.secret = true
			l.read(id)
		}),
		lexlegis.Action("set_idle", lexlegis.Inputs{live, lexlegis.In("d", gen.Choice(connLimits))}, func(id vm.ConnID, d time.Duration) {
			s := l.st[id]
			err := l.g.SetIdleTimeout(id, d)
			ok := d == 0 || (d >= 10*time.Second && d <= 24*time.Hour)
			if (err == nil) != ok {
				l.fail("SetIdleTimeout(%d, %v): err=%v, want accepted=%v", id, d, err, ok)
			}
			if err == nil {
				s.limit, s.warns = d, 0
			}
		}),
		lexlegis.Action("advance", lexlegis.Inputs{lexlegis.In("d", gen.Choice(connAdvance))}, func(d time.Duration) { l.now = l.now.Add(d) }),
		lexlegis.Action("sweep", nil, l.sweep),
		lexlegis.Action("disconnect", lexlegis.Inputs{open}, func(id vm.ConnID) {
			l.g.handle(server.Event{Kind: server.Disconnect, Conn: l.st[id].conn})
			delete(l.st, id)
			l.g.finish("apply", 0, nil)
		}),
	}
}

func (l *IdleLaw) sweep() {
	before := map[vm.ConnID]int{}
	for id := range l.st {
		before[id] = l.rt.disconnects[id]
	}
	l.g.sweepIdle(l.now)
	for id, s := range l.st {
		if !s.live {
			if l.rt.disconnects[id] != before[id] {
				l.fail("%d was dropped already but Disconnect ran again", id)
			}
			continue
		}
		elapsed := l.now.Sub(s.last)
		warned, bye := l.read(id)
		switch {
		case s.limit > 0 && elapsed >= s.limit: // past the limit: must go
			if !bye || !connClosed(s.conn) || l.g.conns[id] != nil || l.rt.disconnects[id] != before[id]+1 {
				l.fail("%d idle %v of %v but not dropped (goodbye=%v closed=%v known=%v disconnects=%d)", id, elapsed, s.limit, bye, connClosed(s.conn), l.g.conns[id] != nil, l.rt.disconnects[id])
			}
			s.live, s.dropped, s.secret = false, true, false
		default: // must stay
			if bye || connClosed(s.conn) || l.g.conns[id] == nil || l.rt.disconnects[id] != before[id] {
				l.fail("%d dropped after %v of %v", id, elapsed, s.limit)
			}
			if s.limit == 0 && warned {
				l.fail("%d warned with the limit off", id)
			}
			if warned && elapsed < s.limit-min(30*time.Second, s.limit/4) {
				l.fail("%d warned too early: %v of %v", id, elapsed, s.limit)
			}
			if s.limit > 0 && !warned && s.warns == 0 && elapsed >= s.limit-min(30*time.Second, s.limit/4) {
				l.fail("%d inside the warning window (%v of %v) but not warned", id, elapsed, s.limit)
			}
		}
		if s.warns > 1 {
			l.fail("%d warned %d times in one quiet spell", id, s.warns)
		}
	}
}

func (l *IdleLaw) Check(c *lexlegis.C) {
	c.Verify(len(l.bad) == 0, "disagreement: %v", l.bad)
	for _, id := range ids {
		live := 0
		if s := l.st[id]; s != nil && s.live {
			live = 1
		}
		c.Verify(l.rt.disconnects[id] == l.opened[id]-live, "client %d: %d connections, %d live, Disconnect ran %d times", id, l.opened[id], live, l.rt.disconnects[id])
	}
}

func TestIdleLaw(t *testing.T) { lexlegis.Run(t, func() *IdleLaw { return &IdleLaw{} }) }
