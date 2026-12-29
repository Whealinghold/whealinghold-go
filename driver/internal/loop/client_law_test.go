package loop

import (
	"encoding/json"
	"fmt"
	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
	"github.com/Whealinghold/whealinghold-go/driver/internal/sched"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// The ClientLaws drive the game directly, the way the network and the lib do,
// with no sockets: events in (connect, terminal, GMCP, disconnect) and efun
// calls out (send, set_option, gmcp). Each law keeps a model of every client
// and requires that exactly the right bytes reach exactly the right client.
// The three laws differ only in the reader policy.

// The laws make thousands of terminal changes; keep the log out of the output.
func init() { slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil))) }

type nopRuntime struct{}

func (nopRuntime) Connect(vm.ConnID) error       { return nil }
func (nopRuntime) Input(vm.ConnID, string) error { return nil }
func (nopRuntime) Disconnect(vm.ConnID) error    { return nil }
func (nopRuntime) Heartbeat() error              { return nil }

// modelClient is what we expect to be true of one client.
type modelClient struct {
	conn     *server.Conn
	profile  render.Profile
	set      map[string]bool // options the player chose
	declared bool            // the client said "screen reader"
	gmcp     bool
	supports map[string]bool
	expect   string // bytes the client should have been sent
	got      string // bytes it was sent
}

var capsByName = map[string]telnet.Caps{
	"none":      {},
	"ansi16":    {Colour: telnet.ANSI16},
	"256-utf8":  {Colour: telnet.ANSI256, UTF8: true},
	"true-utf8": {Colour: telnet.TrueColour, UTF8: true},
	"reader":    {Reader: true},
	"reader-16": {Colour: telnet.ANSI16, Reader: true},
	"gmcp":      {GMCP: true},
	"all":       {Colour: telnet.TrueColour, UTF8: true, Reader: true, GMCP: true},
}

var texts = []string{"{red}é{/}\n", "{visual}MAP{/visual}ok\n", "{reader}alt{/reader}\n", "plain\n", "{c200}x{/}{{\n"}

var lists = map[string]string{
	"room": `["Room 1"]`, "room-info-v2": `["room.info 2"]`, "char-room": `["Char 1","Room 1"]`,
	"upper": `["ROOM 1"]`, "empty": `[]`, "null": `null`, "bad": `{nope`, "blank": `[" ",""]`, "dup": `["Room 1","Room 1"]`,
}

var (
	supportMsgs = []string{"Core.Supports.Set", "Core.Supports.Add", "Core.Supports.Remove", "core.supports.set", "Core.Hello", "Other.Thing"}
	gmcpPkgs    = []string{"Room.Info", "Room.Map", "room.info", "Char.Vitals", "Core.Ping", "Room", "Bad..Name", ""}
	gmcpData    = []string{"{}", "[1,2]", "{nope"}
	optionNames = []string{"colour", "utf8", "reader", "bogus"}
	optionVals  = []string{"none", "16", "256", "truecolor", "on", "off", "pink"}
	ids         = []vm.ConnID{1, 2, 3}
	pkgPattern  = regexp.MustCompile(`^[A-Za-z0-9_]+(\.[A-Za-z0-9_]+)*$`)
)

func sorted(keys map[string]string) []string {
	out := make([]string, 0, len(keys))
	for k := range keys {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func sortedCaps() []string {
	out := make([]string, 0, len(capsByName))
	for k := range capsByName {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// negotiate is what we expect a client's reported capabilities to do.
func (m *modelClient) negotiate(c telnet.Caps, policy ReaderPolicy) {
	m.gmcp = c.GMCP
	if !m.set["colour"] {
		m.profile.Colour = [...]render.Colour{render.None, render.ANSI16, render.ANSI256, render.TrueColour}[c.Colour]
	}
	if !m.set["utf8"] {
		m.profile.UTF8 = c.UTF8
	}
	m.declared = c.Reader && policy != ReaderIgnore
	if !m.set["reader"] && policy == ReaderAuto {
		m.profile.Reader = c.Reader
	}
}

func (m *modelClient) wants(pkg string) bool {
	if !m.gmcp {
		return false
	}
	parts := strings.Split(strings.ToLower(pkg), ".")
	for i := 1; i <= len(parts); i++ {
		if m.supports[strings.Join(parts[:i], ".")] {
			return true
		}
	}
	return false
}

// clientMessage is what we expect a Core.* message from the client to do.
func (m *modelClient) clientMessage(pkg, data string) {
	var list []string
	switch strings.ToLower(pkg) {
	case "core.supports.set", "core.supports.add", "core.supports.remove":
		if json.Unmarshal([]byte(data), &list) != nil {
			return
		}
	default:
		return
	}
	if strings.EqualFold(pkg, "core.supports.set") || m.supports == nil {
		m.supports = map[string]bool{}
	}
	for _, item := range list {
		f := strings.Fields(item)
		if len(f) == 0 {
			continue
		}
		name := strings.ToLower(f[0])
		if strings.EqualFold(pkg, "core.supports.remove") {
			delete(m.supports, name)
		} else {
			m.supports[name] = true
		}
	}
}

type clientBase struct {
	g      *game
	policy ReaderPolicy
	m      map[vm.ConnID]*modelClient
	bad    []string // disagreements found inside actions
}

func (b *clientBase) setup(policy ReaderPolicy) error {
	b.policy = policy
	b.g = &game{cfg: Config{Reader: policy, Metrics: metrics.NewSet()}, sched: sched.New(maxCallOuts), conns: map[vm.ConnID]*client{}, rt: nopRuntime{}}
	b.m = map[vm.ConnID]*modelClient{}
	return nil
}

func (b *clientBase) ids(connected bool) func() []vm.ConnID {
	return func() []vm.ConnID {
		var out []vm.ConnID
		for _, id := range ids {
			if _, ok := b.m[id]; ok == connected {
				out = append(out, id)
			}
		}
		return out
	}
}

func (b *clientBase) Actions() []lexlegis.ActionDef {
	connected := lexlegis.In("id", gen.Choice(b.ids(true)))
	caps := lexlegis.In("caps", gen.Choice(sortedCaps()))
	return []lexlegis.ActionDef{
		lexlegis.Action("connect", lexlegis.Inputs{lexlegis.In("id", gen.Choice(b.ids(false))), caps},
			func(id vm.ConnID, c string) {
				m := &modelClient{conn: server.NewConn(int64(id), "test"), set: map[string]bool{}}
				m.negotiate(capsByName[c], b.policy)
				b.m[id] = m
				b.g.handle(server.Event{Kind: server.Connect, Conn: m.conn, Caps: capsByName[c]})
			}),
		lexlegis.Action("terminal", lexlegis.Inputs{connected, caps}, func(id vm.ConnID, c string) {
			b.m[id].negotiate(capsByName[c], b.policy)
			b.g.handle(server.Event{Kind: server.Terminal, Conn: b.m[id].conn, Caps: capsByName[c]})
		}),
		lexlegis.Action("set_option", lexlegis.Inputs{connected,
			lexlegis.In("name", gen.Choice(optionNames)), lexlegis.In("value", gen.Choice(optionVals))},
			func(id vm.ConnID, name, value string) {
				m := b.m[id]
				err := b.g.SetOption(id, name, value)
				ok := modelSet(m, name, value)
				if (err == nil) != ok {
					b.bad = append(b.bad, fmt.Sprintf("set_option(%d, %s, %s): err=%v, model accepts=%v", id, name, value, err, ok))
				}
			}),
		lexlegis.Action("send", lexlegis.Inputs{connected, lexlegis.In("text", gen.Choice(texts))},
			func(id vm.ConnID, text string) {
				m := b.m[id]
				m.expect += render.Render(text, m.profile)
				b.g.Send(id, text)
			}),
		lexlegis.Action("client_gmcp", lexlegis.Inputs{connected,
			lexlegis.In("pkg", gen.Choice(supportMsgs)), lexlegis.In("list", gen.Choice(sorted(lists)))},
			func(id vm.ConnID, pkg, list string) {
				b.m[id].clientMessage(pkg, lists[list])
				b.g.handle(server.Event{Kind: server.GMCP, Conn: b.m[id].conn, Pkg: pkg, Data: lists[list]})
			}),
		lexlegis.Action("gmcp", lexlegis.Inputs{connected,
			lexlegis.In("pkg", gen.Choice(gmcpPkgs)), lexlegis.In("data", gen.Choice(gmcpData))},
			func(id vm.ConnID, pkg, data string) {
				m := b.m[id]
				sent, err := b.g.GMCP(id, pkg, data)
				valid := pkgPattern.MatchString(pkg) && json.Valid([]byte(data))
				want := valid && m.wants(pkg)
				if want {
					m.expect += string(telnet.GMCP(pkg, data))
				}
				if (err == nil) != valid || sent != want {
					b.bad = append(b.bad, fmt.Sprintf("gmcp(%d, %q, %s): sent=%v err=%v, model valid=%v sent=%v", id, pkg, data, sent, err, valid, want))
				}
			}),
		lexlegis.Action("disconnect", lexlegis.Inputs{connected}, func(id vm.ConnID) {
			b.g.handle(server.Event{Kind: server.Disconnect, Conn: b.m[id].conn})
			delete(b.m, id)
		}),
	}
}

// modelSet applies a player's /set to the model and says whether it is valid.
func modelSet(m *modelClient, name, value string) bool {
	switch name {
	case "colour":
		c, ok := map[string]render.Colour{"none": render.None, "16": render.ANSI16, "256": render.ANSI256, "truecolor": render.TrueColour}[value]
		if ok {
			m.profile.Colour = c
		}
		m.set[name] = m.set[name] || ok
		return ok
	case "utf8", "reader":
		on, ok := map[string]bool{"on": true, "off": false}[value]
		if ok && name == "utf8" {
			m.profile.UTF8 = on
		} else if ok {
			m.profile.Reader = on
		}
		m.set[name] = m.set[name] || ok
		return ok
	}
	return false
}

func (b *clientBase) Check(c *lexlegis.C) {
	c.Verify(len(b.bad) == 0, "disagreement: %v", b.bad)
	for _, id := range ids {
		m, ok := b.m[id]
		if !ok {
			continue
		}
		m.got += strings.Join(m.conn.Take(), "")
		c.Verify(m.got == m.expect, "client %d was sent\n  %q\nwant\n  %q", id, m.got, m.expect)

		onOff := func(v bool) string { return map[bool]string{true: "on", false: "off"}[v] }
		colour := map[render.Colour]string{render.None: "none", render.ANSI16: "16", render.ANSI256: "256", render.TrueColour: "truecolor"}[m.profile.Colour]
		for name, want := range map[string]string{
			"colour": colour, "utf8": onOff(m.profile.UTF8), "reader": onOff(m.profile.Reader),
			"gmcp": onOff(m.gmcp), "mtts_reader": onOff(m.declared),
		} {
			got, err := b.g.Option(id, name)
			c.Verify(err == nil && got == want, "client %d option %s = %q (%v), want %q", id, name, got, err, want)
		}
	}
}

type ClientAutoLaw struct{ clientBase }
type ClientHintLaw struct{ clientBase }
type ClientIgnoreLaw struct{ clientBase }

func (l *ClientAutoLaw) Given() error   { return l.setup(ReaderAuto) }
func (l *ClientHintLaw) Given() error   { return l.setup(ReaderHint) }
func (l *ClientIgnoreLaw) Given() error { return l.setup(ReaderIgnore) }

func TestClientAutoLaw(t *testing.T) {
	lexlegis.Run(t, func() *ClientAutoLaw { return &ClientAutoLaw{} })
}
func TestClientHintLaw(t *testing.T) {
	lexlegis.Run(t, func() *ClientHintLaw { return &ClientHintLaw{} })
}
func TestClientIgnoreLaw(t *testing.T) {
	lexlegis.Run(t, func() *ClientIgnoreLaw { return &ClientIgnoreLaw{} })
}
