package loop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// SecretLaw drives the game with random lines, secrets, kicks and disconnects on
// three clients (some telnet, some not). It holds that:
//   - a line taken by ReadSecret goes to its callback and never to Runtime.Input;
//   - echo is on again whenever no secret is pending (and off while one is, for
//     a telnet client; a plain client never sees an echo byte);
//   - Runtime.Disconnect is called exactly once per connection, however it ended.
type SecretLaw struct {
	g  *game
	rt *rec

	conns   map[vm.ConnID]*server.Conn // the network's view: still open, even if kicked
	live    map[vm.ConnID]bool         // the loop's view
	telnet  map[vm.ConnID]bool
	pending map[vm.ConnID]bool
	echoOff map[vm.ConnID]bool // what the client's terminal is doing, from the bytes sent
	sawEcho map[vm.ConnID]bool
	opened  map[vm.ConnID]int // connections made on this id

	wantInputs  []string
	wantSecrets []string
	gotSecrets  []string
	n           int
	bad         []string
}

func (l *SecretLaw) Given() error {
	l.rt = &rec{}
	l.g = newGame(l.rt)
	l.conns, l.live, l.telnet = map[vm.ConnID]*server.Conn{}, map[vm.ConnID]bool{}, map[vm.ConnID]bool{}
	l.pending, l.echoOff, l.sawEcho, l.opened = map[vm.ConnID]bool{}, map[vm.ConnID]bool{}, map[vm.ConnID]bool{}, map[vm.ConnID]int{}
	return nil
}

func (l *SecretLaw) pick(f func(id vm.ConnID) bool) func() []vm.ConnID {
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

func (l *SecretLaw) Actions() []lexlegis.ActionDef {
	in := func(f func(id vm.ConnID) bool) lexlegis.Input { return lexlegis.In("id", gen.Choice(l.pick(f))) }
	idle := in(func(id vm.ConnID) bool { return l.conns[id] == nil })
	open := in(func(id vm.ConnID) bool { return l.conns[id] != nil })
	live := in(func(id vm.ConnID) bool { return l.live[id] })
	return []lexlegis.ActionDef{
		lexlegis.Action("connect", lexlegis.Inputs{idle, lexlegis.In("telnet", gen.Choice([]bool{true, false}))},
			func(id vm.ConnID, tn bool) {
				l.conns[id] = join(l.g, int64(id), "203.0.113.5:4000", tn)
				l.live[id], l.telnet[id] = true, tn
				l.pending[id], l.echoOff[id], l.sawEcho[id] = false, false, false
				l.opened[id]++
				l.track(id)
			}),
		// A line from an open connection. The network may deliver one after a kick, too.
		lexlegis.Action("line", lexlegis.Inputs{open}, func(id vm.ConnID) {
			l.n++
			text := fmt.Sprintf("line%d", l.n)
			switch {
			case l.live[id] && l.pending[id]:
				l.pending[id] = false
				l.wantSecrets = append(l.wantSecrets, text)
			case l.live[id]:
				l.wantInputs = append(l.wantInputs, fmt.Sprintf("%d:%s", id, text))
			}
			line(l.g, l.conns[id], text)
			l.track(id)
		}),
		lexlegis.Action("secret", lexlegis.Inputs{live}, func(id vm.ConnID) {
			hidden, err := l.g.ReadSecret(id, "pw: ", func(s string) error { l.gotSecrets = append(l.gotSecrets, s); return nil })
			switch {
			case l.pending[id] && err == nil:
				l.fail("a second ReadSecret on %d was accepted", id)
			case !l.pending[id] && err != nil:
				l.fail("ReadSecret on %d failed: %v", id, err)
			case err == nil && hidden != l.telnet[id]:
				l.fail("ReadSecret on %d: hidden = %v for telnet = %v", id, hidden, l.telnet[id])
			}
			if err == nil {
				l.pending[id] = true
			}
			l.track(id)
		}),
		lexlegis.Action("kick", lexlegis.Inputs{live}, func(id vm.ConnID) {
			l.g.Kick(id, "bye\n")
			l.g.finish("apply", 0, nil) // the apply that called Kick ends
			l.live[id], l.pending[id] = false, false
			l.track(id)
		}),
		lexlegis.Action("disconnect", lexlegis.Inputs{open}, func(id vm.ConnID) {
			l.g.handle(server.Event{Kind: server.Disconnect, Conn: l.conns[id]})
			l.track(id)
			l.live[id], l.pending[id] = false, false
			delete(l.conns, id)
		}),
	}
}

func (l *SecretLaw) fail(format string, a ...any) { l.bad = append(l.bad, fmt.Sprintf(format, a...)) }

// track reads what was sent to id and follows the client's echo setting.
func (l *SecretLaw) track(id vm.ConnID) {
	c := l.conns[id]
	if c == nil {
		return
	}
	out := strings.Join(c.Take(), "")
	for i := 0; i+3 <= len(out); i++ {
		switch out[i : i+3] {
		case echoOff:
			l.echoOff[id], l.sawEcho[id] = true, true
		case echoOn:
			l.echoOff[id] = false
		}
	}
}

func (l *SecretLaw) Check(c *lexlegis.C) {
	c.Verify(len(l.bad) == 0, "disagreement: %v", l.bad)
	c.Verify(strings.Join(l.rt.inputs, " ") == strings.Join(l.wantInputs, " "), "Runtime.Input got %q, want %q", l.rt.inputs, l.wantInputs)
	c.Verify(strings.Join(l.gotSecrets, " ") == strings.Join(l.wantSecrets, " "), "secrets %q, want %q", l.gotSecrets, l.wantSecrets)
	for _, in := range l.rt.inputs {
		for _, s := range l.gotSecrets {
			c.Verify(!strings.HasSuffix(in, ":"+s), "secret %q reached Runtime.Input", s)
		}
	}
	for _, id := range ids {
		wantOff := l.pending[id] && l.telnet[id]
		c.Verify(l.echoOff[id] == wantOff, "client %d: echo off = %v, want %v (secret pending = %v)", id, l.echoOff[id], wantOff, l.pending[id])
		c.Verify(l.telnet[id] || !l.sawEcho[id], "client %d never negotiated telnet but got echo bytes", id)
		live := 0
		if l.live[id] {
			live = 1
		}
		c.Verify(l.rt.disconnects[id] == l.opened[id]-live, "client %d: %d connections, %d live, Disconnect called %d times", id, l.opened[id], live, l.rt.disconnects[id])
	}
}

func TestSecretLaw(t *testing.T) {
	lexlegis.Run(t, func() *SecretLaw { return &SecretLaw{} })
}
