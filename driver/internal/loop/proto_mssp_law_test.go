package loop

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/sched"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// ProtoMSSPLaw: whatever the lib's mssp apply returns (control bytes, 0x01, 0x02, 0xFF,
// huge values, many pairs, names that clash with the driver's), the bytes a client gets
// after IAC DO MSSP are one well-formed IAC SB MSSP ... IAC SE: at most 4100 bytes, no
// byte 0x00, 0x01-as-content or 0xFF inside a name or value, no empty name, the driver's
// NAME, WEBSITE, PLAYERS and UPTIME exactly once with the driver's values (also against
// differently cased lib keys), and at most 32 lib pairs of at most 64 + 256 bytes.
// Real sockets (loopback), no running loop: refreshMSSP is called directly.

type msspRuntime struct{ extra map[string]string }

func (msspRuntime) Connect(vm.ConnID) error       { return nil }
func (msspRuntime) Input(vm.ConnID, string) error { return nil }
func (msspRuntime) Disconnect(vm.ConnID) error    { return nil }
func (msspRuntime) Heartbeat() error              { return nil }

type libMSSP struct{ msspRuntime }

func (r *libMSSP) MSSP() (map[string]string, error) { return r.extra, nil }

type ProtoMSSPLaw struct {
	g      *game
	rt     *libMSSP
	addr   string
	cancel context.CancelFunc
}

func (l *ProtoMSSPLaw) Runs() int { return 40 }

func (l *ProtoMSSPLaw) Given() error {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	snap := new(server.MSSP)
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel, l.addr = cancel, ln.Addr().String()
	events := make(chan server.Event, 64)
	go func() { // stand in for the loop: close what disconnects
		for {
			select {
			case ev := <-events:
				if ev.Kind == server.Disconnect {
					ev.Conn.Close()
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	go server.ServeOptions(ctx, ln, events, new(atomic.Int64), nil, nil, server.Options{MSSP: snap}) //nolint:errcheck
	l.rt = &libMSSP{}
	l.g = &game{cfg: Config{Metrics: metrics.NewSet(), MSSP: snap, MSSPVars: []telnet.MSSPVar{{Name: "NAME", Value: "Wheal"}, {Name: "WEBSITE", Value: "https://x.test"}}},
		sched: sched.New(maxCallOuts), conns: map[vm.ConnID]*client{}, rt: l.rt, started: time.Unix(1700000000, 0)}
	l.g.refreshMSSP(true) // a client that asks before the first snapshot gets no reply
	return nil
}

func (l *ProtoMSSPLaw) AfterRun() error { l.cancel(); return nil }

var (
	msspKeys = []string{"GAME", "B\x01x", "NAME", "name", "Players", "uptime", "WebSite", "X\xffY", "", "\x00", "K" + strings.Repeat("k", 100), "é", "\x02\x02", "SPIDER\xfe"}
	msspVals = []string{"v", "a\x01b\x02c\xffd\x00e", strings.Repeat("v", 300), strings.Repeat("w", 5000), "", "\xff\xff\xff", "999"}
)

func (l *ProtoMSSPLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("lib", lexlegis.Inputs{lexlegis.In("n", gen.Choice([]int{0, 1, 5, 14, 40, 120})), lexlegis.In("s", gen.Choice([]int{0, 3, 7})), lexlegis.In("fat", gen.Choice([]bool{false, true}))},
			func(n, s int, fat bool) {
				m := map[string]string{}
				for i := 0; i < n; i++ {
					k := fmt.Sprintf("k%d", i)
					if i < len(msspKeys) {
						k = msspKeys[(i+s)%len(msspKeys)]
					}
					m[k] = msspVals[(i*3+s)%len(msspVals)]
					if fat { // enough to pass the 4096-byte block even after the per-value cut
						m[k] = msspVals[3]
					}
				}
				l.rt.extra = m
				l.g.refreshMSSP(true)
			}),
		lexlegis.Action("players", lexlegis.Inputs{lexlegis.In("n", gen.Choice([]int{0, 1, 2, 3}))}, func(n int) {
			l.g.conns = map[vm.ConnID]*client{}
			for i := 0; i < n; i++ {
				l.g.conns[vm.ConnID(i+1)] = &client{}
			}
			l.g.refreshMSSP(false)
		}),
	}
}

func (l *ProtoMSSPLaw) Check(c *lexlegis.C) {
	conn, err := net.Dial("tcp4", l.addr)
	if err != nil {
		c.Verify(false, "dial: %v", err)
		return
	}
	defer conn.Close()
	conn.Write([]byte{255, 253, 70}) //nolint:errcheck // IAC DO MSSP
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var got []byte
	buf := make([]byte, 4096)
	head := []byte{255, 250, 70}
	for {
		if i := bytes.Index(got, head); i >= 0 && bytes.Contains(got[i:], []byte{255, 240}) {
			break
		}
		n, err := conn.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			c.Verify(false, "no MSSP frame (%v), got %q", err, got)
			return
		}
	}
	i := bytes.Index(got, head)
	body, _, _ := bytes.Cut(got[i+3:], []byte{255, 240})
	c.Verify(len(body)+5 <= 4100, "frame is %d bytes", len(body)+5)
	c.Verify(!bytes.ContainsAny(body, "\x00\xff"), "frame body has 0x00 or 0xFF: %q", body)

	type pair struct{ name, val string }
	var pairs []pair
	for _, part := range bytes.Split(body, []byte{1}) { // VAR name VAL value
		if len(part) == 0 {
			continue
		}
		name, val, ok := bytes.Cut(part, []byte{2})
		c.Verify(ok && len(name) > 0 && !bytes.Contains(val, []byte{2}), "malformed pair %q", part)
		pairs = append(pairs, pair{string(name), string(val)})
	}
	own := map[string]string{"NAME": "Wheal", "WEBSITE": "https://x.test", "PLAYERS": strconv.Itoa(len(l.g.conns)), "UPTIME": "1700000000"}
	seen := map[string]int{}
	extra := 0
	for _, p := range pairs {
		up := strings.ToUpper(p.name)
		if want, ok := own[up]; ok {
			seen[up]++
			c.Verify(p.name == up && p.val == want, "driver key %q = %q, want %s = %q", p.name, p.val, up, want)
			continue
		}
		extra++
		c.Verify(len(p.name) <= maxMSSPName && len(p.val) <= maxMSSPValue, "extra %q too long (%d, %d)", p.name, len(p.name), len(p.val))
	}
	c.Verify(extra <= maxMSSPExtra, "%d extra pairs", extra)
	for k := range own {
		c.Verify(seen[k] == 1, "driver key %s appears %d times", k, seen[k])
	}
}

func TestProtoMSSPLaw(t *testing.T) {
	lexlegis.Run(t, func() *ProtoMSSPLaw { return &ProtoMSSPLaw{} })
}
