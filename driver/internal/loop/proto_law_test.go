package loop

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
	"github.com/Whealinghold/whealinghold-go/driver/internal/sched"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// ProtoLaw drives the loop with no sockets: connects (raw or telnet, with a size),
// resizes, terminal changes (UTF-8, EOR), prompts and GMCP from the client, across
// three clients. Checked against a model:
//   - width and height are the last size the loop was given (Connect or Resize), 0 if none;
//   - a prompt is the rendered text plus IAC EOR if the client agreed to EOR, else IAC GA
//     if it speaks telnet, else nothing, and never anything else;
//   - the lib hears a client's GMCP (not Core.Supports.*, only valid package and JSON)
//     in order, only between its Connect and its Disconnect; events for a client the
//     loop does not know (never connected, or gone) change and reach nothing.
// The flood bucket sits in the server; see ProtoFloodLaw in package server.

type protoRuntime struct{ log []string }

func (r *protoRuntime) Connect(id vm.ConnID) error    { r.add("connect", id, ""); return nil }
func (r *protoRuntime) Input(vm.ConnID, string) error { return nil }
func (r *protoRuntime) Disconnect(id vm.ConnID) error { r.add("disconnect", id, ""); return nil }
func (r *protoRuntime) Heartbeat() error              { return nil }
func (r *protoRuntime) add(kind string, id vm.ConnID, s string) {
	r.log = append(r.log, fmt.Sprintf("%s %d %s", kind, id, s))
}
func (r *protoRuntime) GMCP(id vm.ConnID, pkg, data string) error {
	r.add("gmcp", id, pkg+" "+data)
	return nil
}
func (r *protoRuntime) Resize(id vm.ConnID, w, h int) error {
	r.add("resize", id, fmt.Sprintf("%dx%d", w, h))
	return nil
}

type protoClient struct {
	conn   *server.Conn
	telnet bool
	eor    bool
	utf8   bool
	w, h   int
	expect string
}

type ProtoLaw struct {
	g    *game
	rt   *protoRuntime
	m    map[vm.ConnID]*protoClient
	gone map[vm.ConnID]*server.Conn // conns of clients that disconnected
	want []string                   // what the lib should have heard, in order
	bad  []string
}

func (l *ProtoLaw) Given() error {
	l.rt = &protoRuntime{}
	l.g = &game{cfg: Config{Metrics: metrics.NewSet()}, sched: sched.New(maxCallOuts), conns: map[vm.ConnID]*client{}, rt: l.rt}
	l.m, l.gone, l.want, l.bad = map[vm.ConnID]*protoClient{}, map[vm.ConnID]*server.Conn{}, nil, nil
	return nil
}

func (l *ProtoLaw) idsIn(connected bool) func() []vm.ConnID {
	return func() []vm.ConnID {
		var out []vm.ConnID
		for _, id := range ids {
			if _, ok := l.m[id]; ok == connected {
				out = append(out, id)
			}
		}
		return out
	}
}

var (
	protoWidths  = []int{0, 1, 80, 1000}
	protoHeights = []int{0, 1, 24, 500}
	protoKinds   = []string{"raw", "telnet", "eor"}
	protoPkgs    = []string{"Core.Hello", "Core.Ping", "Room.Info", "core.supports.set", "Core.Supports.Add", "Bad..Name", "", "Char.Vitals"}
	protoData    = []string{"", "{}", "[1]", "{nope", `["Room 1"]`}
	protoText    = []string{"HP> ", "é> ", "{red}x{/}> "}
)

func (l *ProtoLaw) Actions() []lexlegis.ActionDef {
	in := lexlegis.In("id", gen.Choice(l.idsIn(true)))
	return []lexlegis.ActionDef{
		lexlegis.Action("connect", lexlegis.Inputs{lexlegis.In("id", gen.Choice(l.idsIn(false))),
			lexlegis.In("kind", gen.Choice(protoKinds)), lexlegis.In("w", gen.Choice(protoWidths)), lexlegis.In("h", gen.Choice(protoHeights))},
			func(id vm.ConnID, kind string, w, h int) {
				c := &protoClient{conn: server.NewConn(int64(id), "test"), telnet: kind != "raw", eor: kind == "eor", w: w, h: h}
				c.conn.SetTelnet(c.telnet)
				l.m[id] = c
				delete(l.gone, id)
				l.want = append(l.want, fmt.Sprintf("connect %d ", id))
				l.g.handle(server.Event{Kind: server.Connect, Conn: c.conn, Caps: telnet.Caps{EOR: c.eor}, W: w, H: h})
			}),
		lexlegis.Action("resize", lexlegis.Inputs{in, lexlegis.In("w", gen.Choice(protoWidths[1:])), lexlegis.In("h", gen.Choice(protoHeights[1:]))},
			func(id vm.ConnID, w, h int) {
				c := l.m[id]
				c.w, c.h = w, h
				l.want = append(l.want, fmt.Sprintf("resize %d %dx%d", id, w, h))
				l.g.handle(server.Event{Kind: server.Resize, Conn: c.conn, W: w, H: h})
			}),
		lexlegis.Action("terminal", lexlegis.Inputs{in, lexlegis.In("eor", gen.Choice([]bool{false, true})), lexlegis.In("utf8", gen.Choice([]bool{false, true}))},
			func(id vm.ConnID, eor, utf8 bool) {
				c := l.m[id]
				c.telnet, c.eor, c.utf8 = true, eor, utf8 // a Terminal event only comes from a telnet client
				c.conn.SetTelnet(true)
				l.g.handle(server.Event{Kind: server.Terminal, Conn: c.conn, Caps: telnet.Caps{EOR: eor, UTF8: utf8}})
			}),
		lexlegis.Action("prompt", lexlegis.Inputs{in, lexlegis.In("text", gen.Choice(protoText)), lexlegis.In("plain", gen.Choice([]bool{false, true}))},
			func(id vm.ConnID, text string, plain bool) {
				c := l.m[id]
				out := render.Render(text, render.Profile{UTF8: c.utf8})
				if !plain {
					switch {
					case c.eor:
						out += "\xff\xef"
					case c.telnet:
						out += "\xff\xf9"
					}
					l.g.Prompt(id, text)
				} else { // send never carries a marker
					l.g.Send(id, text)
				}
				c.expect += out
			}),
		lexlegis.Action("client_gmcp", lexlegis.Inputs{in, lexlegis.In("pkg", gen.Choice(protoPkgs)), lexlegis.In("data", gen.Choice(protoData))},
			func(id vm.ConnID, pkg, data string) {
				l.expectGMCP(id, pkg, data)
				l.g.handle(server.Event{Kind: server.GMCP, Conn: l.m[id].conn, Pkg: pkg, Data: data})
			}),
		lexlegis.Action("ghost", lexlegis.Inputs{lexlegis.In("id", gen.Choice(l.idsIn(false))),
			lexlegis.In("pkg", gen.Choice(protoPkgs)), lexlegis.In("resize", gen.Choice([]bool{false, true}))},
			func(id vm.ConnID, pkg string, resize bool) {
				// events from a client the loop has never seen, or has dropped
				conn, ok := l.gone[id]
				if !ok {
					conn = server.NewConn(int64(id), "ghost")
				}
				if resize {
					l.g.handle(server.Event{Kind: server.Resize, Conn: conn, W: 80, H: 24})
				} else {
					l.g.handle(server.Event{Kind: server.GMCP, Conn: conn, Pkg: pkg, Data: "{}"})
				}
			}),
		lexlegis.Action("disconnect", lexlegis.Inputs{in}, func(id vm.ConnID) {
			c := l.m[id]
			l.want = append(l.want, fmt.Sprintf("disconnect %d ", id))
			l.g.handle(server.Event{Kind: server.Disconnect, Conn: c.conn})
			l.gone[id] = c.conn
			delete(l.m, id)
		}),
	}
}

func (l *ProtoLaw) expectGMCP(id vm.ConnID, pkg, data string) {
	switch strings.ToLower(pkg) {
	case "core.supports.set", "core.supports.add", "core.supports.remove":
		return
	}
	if pkgPattern.MatchString(pkg) && (data == "" || json.Valid([]byte(data))) {
		l.want = append(l.want, fmt.Sprintf("gmcp %d %s %s", id, pkg, data))
	}
}

func (l *ProtoLaw) Check(c *lexlegis.C) {
	c.Verify(strings.Join(l.rt.log, "|") == strings.Join(l.want, "|"), "lib heard\n  %q\nwant\n  %q", l.rt.log, l.want)
	for _, id := range ids {
		m, ok := l.m[id]
		if !ok {
			continue
		}
		got := strings.Join(m.conn.Take(), "")
		c.Verify(got == m.expect, "client %d was sent %q, want %q", id, got, m.expect)
		m.expect = ""
		for name, want := range map[string]int{"width": m.w, "height": m.h} {
			v, err := l.g.Option(id, name)
			c.Verify(err == nil && v == strconv.Itoa(want), "client %d %s = %q (%v), want %d", id, name, v, err, want)
		}
	}
}

func TestProtoLaw(t *testing.T) {
	lexlegis.Run(t, func() *ProtoLaw { return &ProtoLaw{} })
}
