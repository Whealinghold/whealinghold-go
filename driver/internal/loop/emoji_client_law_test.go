package loop

import (
	"context"
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// EmojiClientLaw runs the real loop (Run) with the real Lua runtime and the
// shipped lib's chat path (lode/master.lua), through a test master that only
// skips the login, with fake clients: three that connect with different
// terminals, change them (terminal events, /set utf8, reader, emoji, colour,
// good and bad) and chat lines that hold shortcodes, hostile markup and, at
// times, more than 10 shortcodes. It holds that:
//   - every client is sent, for every chat line, exactly
//     render.Render(<the model's markup>, <that client's profile now>), where
//     the markup comes from an independent Go model of the lib's rule (escape,
//     then :name: becomes {emoji:name}) and the real renderer is the oracle for
//     the drawing, so the law needs no copy of the emoji table. The sender sees
//     its own line the same way, by its own profile;
//   - get_option agrees with the model for emoji, utf8, reader and colour;
//   - "/set" lists the four options with the model's values;
//   - a {red} or {reader} a player typed is shown as text, to every client,
//     and no client gets a colour sequence from a chat line.
type EmojiClientLaw struct {
	mem    *store.Memory
	worker *store.Worker
	dir    string

	events chan server.Event
	cancel context.CancelFunc
	done   chan struct{}
	runErr error

	m     map[vm.ConnID]*modelClient
	seg   map[vm.ConnID]string // what each client was sent since the last reset
	bad   []string
	lines int
}

const emojiMaster = `local Base = inherit("lode/master")
local M = setmetatable({}, {__index = Base})
local names = {"alpha", "bravo", "charlie"}
function M:connect(id) self:enter(id, names[id] or ("obs" .. id), "player") end
function M:input(id, line)
  if line == "SYNC" then return send(id, "pong;") end
  local name = line:match("^OPT (%w+)$")
  if name then return send(id, "opt:" .. name .. "=" .. get_option(id, name) .. ";") end
  return Base.input(self, id, line)
end
return M`

var emojiNames = map[vm.ConnID]string{1: "alpha", 2: "bravo", 3: "charlie"}

var emojiCaps = map[string]telnet.Caps{
	"none":     {},
	"ansi16":   {Colour: telnet.ANSI16},
	"256-utf8": {Colour: telnet.ANSI256, UTF8: true},
	"true":     {Colour: telnet.TrueColour, UTF8: true},
	"utf8":     {UTF8: true},
}

var emojiCapNames = []string{"ansi16", "256-utf8", "none", "true", "utf8"}

var emojiChatTokens = []string{
	":smile:", ":wave:", ":heart:", ":party:", ":fire:", ":star:", ":nope:", ":Smile:", ":a b:", "::", ":", "12:30:45",
	"{red}", "{reader}", "{/reader}", "{visual}", "{emoji:smile}", "{{", "{", "}", ":wave::fire:", ":x" + strings.Repeat("y", 24) + ":",
	"hello", "world", "\u00e9", "\u202e", "\u200b", "\U0001F600",
}

func (l *EmojiClientLaw) Runs() int       { return 25 } // each run loads the Lua lib
func (l *EmojiClientLaw) MaxActions() int { return 20 }

func (l *EmojiClientLaw) Given() error {
	dir, err := os.MkdirTemp("", "emojiclient")
	if err != nil {
		return err
	}
	l.dir = dir
	if err := os.CopyFS(dir, os.DirFS("../../../lib")); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "t"), 0o700); err != nil {
		return err
	}
	// The shipped default is a prompt line after each command; this law reads exact output.
	if err := os.MkdirAll(filepath.Join(dir, "game/config"), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "game/config/prefs.lua"), []byte("return { prompt = false }"), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "t/master.lua"), []byte(emojiMaster), 0o600); err != nil {
		return err
	}
	l.mem = store.NewMemory()
	l.worker = store.NewWorker(l.mem, 4096, time.Second)
	l.events = make(chan server.Event)
	l.done = make(chan struct{})
	l.m, l.seg, l.bad, l.lines = map[vm.ConnID]*modelClient{}, map[vm.ConnID]string{}, nil, 0
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	lc := luart.Config{LibDir: dir, Master: "t/master", Timeout: 5 * time.Second, Argon2: secret.Params{Memory: 64, Time: 1, Threads: 1}}
	go func() {
		l.runErr = Run(ctx, l.events, Config{Heartbeat: time.Hour, Store: l.worker}, luart.Factory(lc)) //nolint:contextcheck // vm.Factory takes no context: each apply builds its own timeout context in luart.guard
		close(l.done)
	}()
	return nil
}

func (l *EmojiClientLaw) AfterRun() error {
	if l.cancel != nil {
		l.cancel()
		<-l.done
		l.worker.Close()
		os.RemoveAll(l.dir)
	}
	return l.runErr
}

func (l *EmojiClientLaw) send(ev server.Event) {
	select {
	case l.events <- ev:
	case <-l.done:
		panic("the loop has stopped")
	case <-time.After(5 * time.Second):
		panic("the loop did not take an event within 5s")
	}
}

func (l *EmojiClientLaw) drain() {
	for id, m := range l.m {
		l.seg[id] += strings.Join(m.conn.Take(), "")
	}
}

// sync waits until the loop has handled everything sent so far, by a round trip
// through client id, then collects what every client was sent.
func (l *EmojiClientLaw) sync(id vm.ConnID) {
	l.drain()
	before := strings.Count(l.seg[id], "pong;")
	l.send(server.Event{Kind: server.Input, Conn: l.m[id].conn, Line: "SYNC"})
	limit := time.After(5 * time.Second)
	for l.drain(); strings.Count(l.seg[id], "pong;") == before; l.drain() {
		select {
		case <-limit:
			panic("no reply to SYNC within 5s: the loop is blocked")
		case <-time.After(time.Millisecond):
		}
	}
}

func (l *EmojiClientLaw) reset() {
	l.drain()
	for id := range l.seg {
		l.seg[id] = ""
	}
}

func (l *EmojiClientLaw) ids(connected bool) func() []vm.ConnID {
	return func() []vm.ConnID {
		var out []vm.ConnID
		for _, id := range []vm.ConnID{1, 2, 3} {
			if _, ok := l.m[id]; ok == connected {
				out = append(out, id)
			}
		}
		return out
	}
}

// emojiExpandModel is lode/util/emoji.lua, written again from doc/lib/emoji.md.
var emojiShortcode = regexp.MustCompile(`:([a-z][a-z0-9_]*):`)

func emojiExpandModel(s string) string {
	s = strings.ReplaceAll(s, "{", "{{")
	return emojiShortcode.ReplaceAllStringFunc(s, func(m string) string {
		if n := m[1 : len(m)-1]; len(n) <= 24 {
			return "{emoji:" + n + "}"
		}
		return m
	})
}

// chatLines picks the lines "<name>: ..." out of what a client was sent. The lib
// sends other text too (welcomes, "joined", replies to /set); none starts like this.
func chatLines(s string) []string {
	var out []string
	for _, ln := range strings.SplitAfter(s, "\r\n") {
		for _, n := range emojiNames {
			if strings.HasPrefix(ln, n+": ") {
				out = append(out, ln)
			}
		}
	}
	return out
}

var optionLine = regexp.MustCompile(`^(colour|utf8|reader|emoji) = (.*)\r\n$`)

func emojiOptions(p render.Profile) [][2]string {
	onOff := func(b bool) string { return map[bool]string{true: "on", false: "off"}[b] }
	colour := map[render.Colour]string{render.None: "none", render.ANSI16: "16", render.ANSI256: "256", render.TrueColour: "truecolor"}[p.Colour]
	return [][2]string{{"colour", colour}, {"utf8", onOff(p.UTF8)}, {"reader", onOff(p.Reader)}, {"emoji", onOff(!p.NoEmoji)}}
}

func (l *EmojiClientLaw) Actions() []lexlegis.ActionDef {
	connected := lexlegis.In("id", gen.Choice(l.ids(true)))
	caps := lexlegis.In("caps", gen.Choice(emojiCapNames))
	return []lexlegis.ActionDef{
		lexlegis.Action("connect", lexlegis.Inputs{lexlegis.In("id", gen.Choice(l.ids(false))), caps}, func(id vm.ConnID, c string) {
			m := &modelClient{conn: server.NewConn(int64(id), "test"), set: map[string]bool{}}
			m.negotiate(emojiCaps[c], ReaderAuto)
			l.m[id] = m
			l.send(server.Event{Kind: server.Connect, Conn: m.conn, Caps: emojiCaps[c]})
			l.sync(id)
		}),
		lexlegis.Action("terminal", lexlegis.Inputs{connected, caps}, func(id vm.ConnID, c string) {
			l.m[id].negotiate(emojiCaps[c], ReaderAuto)
			l.send(server.Event{Kind: server.Terminal, Conn: l.m[id].conn, Caps: emojiCaps[c]})
		}),
		lexlegis.Action("set", lexlegis.Inputs{connected,
			lexlegis.In("name", gen.Choice([]string{"emoji", "emoji", "utf8", "reader", "colour", "bogus"})),
			lexlegis.In("value", gen.Choice([]string{"on", "off", "on", "off", "none", "16", "256", "truecolor", "maybe"}))},
			func(id vm.ConnID, name, value string) {
				m := l.m[id]
				if emojiSet(&m.profile, name, value) {
					m.set[name] = true
				}
				l.send(server.Event{Kind: server.Input, Conn: m.conn, Line: "/set " + name + " " + value})
			}),
		lexlegis.Action("list", lexlegis.Inputs{connected}, func(id vm.ConnID) {
			l.sync(id)
			l.reset()
			l.send(server.Event{Kind: server.Input, Conn: l.m[id].conn, Line: "/set"})
			l.sync(id)
			var got [][2]string
			for _, ln := range strings.SplitAfter(l.seg[id], "\r\n") {
				if m := optionLine.FindStringSubmatch(ln); m != nil {
					got = append(got, [2]string{m[1], m[2]})
				}
			}
			if want := emojiOptions(l.m[id].profile); fmt.Sprint(got) != fmt.Sprint(want) {
				l.bad = append(l.bad, fmt.Sprintf("/set lists %v for client %d, model %v (sent %q)", got, id, want, l.seg[id]))
			}
		}),
		lexlegis.Action("chat", lexlegis.Inputs{connected,
			lexlegis.In("seed", gen.Int(0, 1<<30)), lexlegis.In("n", gen.Int(1, 8)), lexlegis.In("burst", gen.Int(0, 14))},
			func(id vm.ConnID, seed, n, burst int) {
				r := rand.New(rand.NewSource(int64(seed)))
				var b strings.Builder
				for i := range n {
					if i > 0 && r.Intn(2) == 0 {
						b.WriteString(" ")
					}
					b.WriteString(emojiChatTokens[r.Intn(len(emojiChatTokens))])
				}
				for range burst {
					b.WriteString(":" + []string{"smile", "fire", "wave", "nope"}[r.Intn(4)] + ":")
				}
				text := "x" + b.String() // a first word, so the lib reads it as chat and never as a command
				l.sync(id)
				l.reset()
				l.send(server.Event{Kind: server.Input, Conn: l.m[id].conn, Line: "'" + text})
				l.sync(id)
				markup := emojiNames[id] + ": " + emojiExpandModel(text) + "\n"
				for cid, m := range l.m {
					want := render.Render(markup, m.profile)
					got := chatLines(l.seg[cid])
					if len(got) != 1 || got[0] != want {
						l.bad = append(l.bad, fmt.Sprintf("client %d (profile %+v) was sent %q for %q, want [%q]", cid, m.profile, got, text, want))
						continue
					}
					if strings.Contains(got[0], "\x1b") {
						l.bad = append(l.bad, fmt.Sprintf("client %d got colour from a chat line: %q", cid, got[0]))
					}
					for _, typed := range []string{"{red}", "{reader}", "{visual}"} {
						if strings.Contains(text, typed) && !strings.Contains(got[0], typed) {
							l.bad = append(l.bad, fmt.Sprintf("client %d: the typed %s did not show as text: %q", cid, typed, got[0]))
						}
					}
				}
				l.lines++
			}),
		lexlegis.Action("options", lexlegis.Inputs{connected}, func(id vm.ConnID) {
			l.sync(id)
			l.reset()
			for _, o := range emojiOptions(l.m[id].profile) {
				l.send(server.Event{Kind: server.Input, Conn: l.m[id].conn, Line: "OPT " + o[0]})
				l.sync(id)
				if want := "opt:" + o[0] + "=" + o[1] + ";"; !strings.Contains(l.seg[id], want) {
					l.bad = append(l.bad, fmt.Sprintf("get_option(%d, %q) is not %q: %q", id, o[0], o[1], l.seg[id]))
				}
			}
		}),
	}
}

// emojiSet applies a player's /set to a profile as the doc says and reports whether it was valid.
func emojiSet(p *render.Profile, name, value string) bool {
	switch name {
	case "colour":
		c, ok := map[string]render.Colour{"none": render.None, "16": render.ANSI16, "256": render.ANSI256, "truecolor": render.TrueColour}[value]
		if ok {
			p.Colour = c
		}
		return ok
	case "utf8", "reader", "emoji":
		on, ok := map[string]bool{"on": true, "off": false}[value]
		if !ok {
			return false
		}
		switch name {
		case "utf8":
			p.UTF8 = on
		case "reader":
			p.Reader = on
		default:
			p.NoEmoji = !on
		}
		return true
	}
	return false
}

func (l *EmojiClientLaw) Check(c *lexlegis.C) {
	c.Verify(len(l.bad) == 0, "disagreement: %v", l.bad)
}

func TestEmojiClientLaw(t *testing.T) {
	lexlegis.Run(t, func() *EmojiClientLaw { return &EmojiClientLaw{} })
}
