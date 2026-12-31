package laws_test

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// libHost records what the lib sends, as markup (before rendering). It also
// plays the driver's part in logins: it keeps the password prompt that is
// pending per connection, and runs background work at once but delivers it on
// pump.
type libHost struct {
	sent    map[vm.ConnID]string
	prompts map[vm.ConnID]string // prompts are kept apart: their format may change
	secrets map[vm.ConnID]func(string) error
	jobs    []func() error
}

func (h *libHost) ReadSecret(id vm.ConnID, _ string, fn func(string) error) (bool, error) {
	if h.secrets == nil {
		h.secrets = map[vm.ConnID]func(string) error{}
	}
	h.secrets[id] = fn
	return true, nil
}
func (h *libHost) Kick(vm.ConnID, string)                        {}
func (h *libHost) PeerAddress(vm.ConnID) string                  { return "203.0.113.1" }
func (h *libHost) Shutdown(time.Duration) error                  { return nil }
func (h *libHost) SetIdleTimeout(vm.ConnID, time.Duration) error { return nil }
func (h *libHost) Work(run func() any, done func(any) error) error {
	res := run()
	h.jobs = append(h.jobs, func() error { return done(res) })
	return nil
}

func (h *libHost) Send(id vm.ConnID, text string) { h.sent[id] += text }
func (h *libHost) Prompt(id vm.ConnID, text string) {
	if h.prompts == nil {
		h.prompts = map[vm.ConnID]string{}
	}
	h.prompts[id] += text
}
func (h *libHost) Option(vm.ConnID, string) (string, error)                      { return "off", nil }
func (h *libHost) SetOption(vm.ConnID, string, string) error                     { return nil }
func (h *libHost) CallOut(vm.ConnID, time.Duration, func() error) (int64, error) { return 0, nil }
func (h *libHost) RemoveCallOut(int64) bool                                      { return false }
func (h *libHost) Save(string, []byte) error                                     { return nil }
func (h *libHost) Load(string, func([]byte, bool, error) error) error            { return nil }
func (h *libHost) List(string, func([]string, error) error) error                { return nil }
func (h *libHost) GMCP(vm.ConnID, string, string) (bool, error)                  { return false, nil }

// ChatLaw: the real lib, run in the real Lua runtime, behaves like a simple
// model of a chat room: who is connected, and exactly what each client was told.
type ChatLaw struct {
	rt        *luart.Runtime
	host      *docHost
	made      map[vm.ConnID]bool // accounts registered so far
	connected map[vm.ConnID]bool
	expect    map[vm.ConnID]string // the text each client should have received
	beats     int
	dir       string // a copy of the lib with a silent start room
}

var ids = []vm.ConnID{1, 2, 3}

func (l *ChatLaw) Given() error {
	l.host = &docHost{libHost: libHost{sent: map[vm.ConnID]string{}}, docs: map[string]string{}}
	l.made = map[vm.ConnID]bool{}
	l.connected = map[vm.ConnID]bool{}
	l.expect = map[vm.ConnID]string{}
	dir, err := os.MkdirTemp("", "chatlaw")
	if err != nil {
		return err
	}
	l.dir = dir
	if err := os.CopyFS(dir, os.DirFS("../../lib")); err != nil {
		return err
	}
	if err := quietWorld(dir); err != nil {
		return err
	}
	rt, err := luart.New(luart.Config{LibDir: dir, Master: "game/master", Argon2: secret.Params{Memory: 64, Time: 1, Threads: 1}}, l.host)
	l.rt = rt
	if err != nil {
		return err
	}
	return l.pump()
}

// pump delivers finished loads and background work, as the loop would.
func (l *ChatLaw) pump() error {
	for len(l.host.loads) > 0 || len(l.host.jobs) > 0 {
		jobs := append(l.host.loads, l.host.jobs...)
		l.host.loads, l.host.jobs = nil, nil
		for _, f := range jobs {
			if err := f(); err != nil {
				return err
			}
		}
	}
	return nil
}

const chatPassword = "correct horse"

// pass answers the password prompt a connection is waiting on, if any.
func (l *ChatLaw) pass(id vm.ConnID) error {
	fn := l.host.secrets[id]
	if fn == nil {
		return nil
	}
	delete(l.host.secrets, id)
	if err := fn(chatPassword); err != nil {
		return err
	}
	return l.pump()
}

func (l *ChatLaw) line(id vm.ConnID, s string) error {
	if err := l.rt.Input(id, s); err != nil {
		return err
	}
	return l.pump()
}

// login connects id and takes it through the login: a new account the first
// time, the same account afterwards. The login text is not part of the model;
// only the welcome and what follows is.
func (l *ChatLaw) login(id vm.ConnID) error {
	start := len(l.host.sent[id])
	if err := l.rt.Connect(id); err != nil {
		return err
	}
	if err := l.pump(); err != nil {
		return err
	}
	acct := name(id)
	steps := []func() error{func() error { return l.line(id, acct) }, func() error { return l.pass(id) }, func() error { return l.line(id, acct) }, func() error { return l.pass(id) }}
	if !l.made[id] {
		l.made[id] = true
		steps = []func() error{
			func() error { return l.line(id, "new") }, func() error { return l.line(id, acct) },
			func() error { return l.pass(id) }, func() error { return l.pass(id) }, func() error { return l.line(id, acct) },
		}
	}
	for _, f := range steps {
		if err := f(); err != nil {
			return err
		}
	}
	sent := l.host.sent[id]
	i := strings.Index(sent[start:], "{green}Welcome{/}")
	if i < 0 {
		return fmt.Errorf("client %d did not get in: %q", id, sent[start:])
	}
	l.host.sent[id] = sent[:start] + sent[start+i:]
	return nil
}

func (l *ChatLaw) AfterRun() error {
	if l.dir != "" {
		defer os.RemoveAll(l.dir)
	}
	if l.rt != nil {
		return l.rt.Close()
	}
	return nil
}

// say is what the lib's Master:say does: tell everyone connected.
func (l *ChatLaw) say(text string) {
	for id := range l.connected {
		l.expect[id] += text
	}
}

// pick lists ids that are (or are not) connected, in a stable order.
func (l *ChatLaw) pick(connected bool) func() []vm.ConnID {
	return func() []vm.ConnID {
		var out []vm.ConnID
		for _, id := range ids {
			if l.connected[id] == connected {
				out = append(out, id)
			}
		}
		return out
	}
}

func (l *ChatLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("connect", lexlegis.Inputs{lexlegis.In("id", gen.Choice(l.pick(false)))},
			func(id vm.ConnID) error {
				l.connected[id] = true
				l.expect[id] += "{green}Welcome{/}, you are " + name(id) + ".\n"
				l.say("* " + name(id) + " joined\n")
				return l.login(id)
			}),
		lexlegis.Action("say", lexlegis.Inputs{
			lexlegis.In("id", gen.Choice(l.pick(true))),
			lexlegis.In("text", gen.String()),
		}, func(id vm.ConnID, text string) error {
			// "x" first: a line that starts with "/" is a command, not chat.
			line := "x" + text
			l.say(name(id) + ": " + expandShortcodes(strings.ReplaceAll(line, "{", "{{")) + "\n")
			return l.rt.Input(id, line)
		}),
		lexlegis.Action("disconnect", lexlegis.Inputs{lexlegis.In("id", gen.Choice(l.pick(true)))},
			func(id vm.ConnID) error {
				delete(l.connected, id)
				l.say("* " + name(id) + " left\n")
				return l.rt.Disconnect(id)
			}),
		lexlegis.Action("heartbeat", nil, func() error {
			l.beats++
			l.say(fmt.Sprintf("* tick %d\n", l.beats))
			return l.rt.Heartbeat()
		}),
	}
}

func name(id vm.ConnID) string { return fmt.Sprintf("user%d", id) }

var shortcode = regexp.MustCompile(`:([a-z][a-z0-9_]*):`)

// expandShortcodes is the model of lode/util/emoji.lua's expand, applied to text that is
// already escaped: a :name: of at most 24 characters becomes {emoji:name}, anything else stays.
func expandShortcodes(escaped string) string {
	return shortcode.ReplaceAllStringFunc(escaped, func(m string) string {
		if n := m[1 : len(m)-1]; len(n) <= 24 {
			return "{emoji:" + n + "}"
		}
		return m
	})
}

func (l *ChatLaw) Check(c *lexlegis.C) {
	for _, id := range ids {
		c.Verify(l.host.sent[id] == l.expect[id], "client %d was sent\n  %q\nwant\n  %q", id, l.host.sent[id], l.expect[id])
		if l.expect[id] != "" { // a client that got in is prompted (the format is not fixed)
			c.Verify(strings.Contains(l.host.prompts[id], ">"), "client %d got no prompt: %q", id, l.host.prompts[id])
		}
	}
}

func (*ChatLaw) Runs() int       { return 200 } // each run loads the Lua lib
func (*ChatLaw) MaxActions() int { return 15 }

func TestChatLaw(t *testing.T) {
	lexlegis.Run(t, func() *ChatLaw { return &ChatLaw{} })
}
