package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
)

// ProtoFloodLaw: a client sends any mix of GMCP frames, lines and window sizes (some
// out of range, some with 0xFF bytes) through a flood bucket that is spent on tokens
// only. The loop side sees Connect first, then each kind in the order sent, only the GMCP frames
// and lines the bucket paid for (together with resizes at most the burst), never one
// after Disconnect (resizes aside: they are timed and the loop ignores a stale one),
// and every Resize inside 1..1000 by 1..500.
type ProtoFloodLaw struct {
	c      net.Conn
	cancel context.CancelFunc
	mu     sync.Mutex
	evs    []Event
	burst  int
	seq    int
	disc   chan struct{}
}

func (l *ProtoFloodLaw) Runs() int { return 25 }

func (l *ProtoFloodLaw) Given() error {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	l.burst, l.seq, l.evs, l.disc = 5, 0, nil, make(chan struct{})
	events := make(chan Event, 4096)
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	go ServeFlood(ctx, ln, events, new(atomic.Int64), nil, &Flood{Rate: 0.0001, Burst: l.burst}) //nolint:errcheck
	go func() {
		for {
			select {
			case ev := <-events:
				l.mu.Lock()
				l.evs = append(l.evs, ev)
				l.mu.Unlock()
				if ev.Kind == Disconnect {
					ev.Conn.Close()
					close(l.disc)
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	l.c, err = net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		return err
	}
	l.c.Write([]byte{255, 253, 201, 255, 251, 31}) //nolint:errcheck // DO GMCP, WILL NAWS
	return nil
}

func nawsFrame(w, h int) []byte {
	out := []byte{255, 250, 31}
	for _, b := range []byte{byte(w >> 8), byte(w), byte(h >> 8), byte(h)} {
		out = append(out, b)
		if b == 255 {
			out = append(out, 255)
		}
	}
	return append(out, 255, 240)
}

func (l *ProtoFloodLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("gmcp", lexlegis.Inputs{}, func() {
			l.seq++
			fmt.Fprintf(l.c, "\xff\xfa\xc9Test.Ping {\"n\":%d}\xff\xf0", l.seq)
		}),
		lexlegis.Action("line", lexlegis.Inputs{}, func() { l.seq++; fmt.Fprintf(l.c, "L%d\r\n", l.seq) }),
		lexlegis.Action("naws", lexlegis.Inputs{lexlegis.In("w", gen.Choice([]int{0, 1, 80, 255, 1000, 1001, 65535})), lexlegis.In("h", gen.Choice([]int{0, 1, 24, 500, 501, 65535}))},
			func(w, h int) { l.c.Write(nawsFrame(w, h)) }), //nolint:errcheck
	}
}

func (l *ProtoFloodLaw) Check(c *lexlegis.C) {
	l.mu.Lock()
	defer l.mu.Unlock()
	paid := 0
	for _, ev := range l.evs {
		if ev.Kind != Connect && ev.Kind != Disconnect {
			paid++
		}
	}
	c.Verify(paid <= l.burst, "%d events passed a bucket of %d", paid, l.burst)
}

func (l *ProtoFloodLaw) AfterRun() error {
	defer l.cancel()
	l.c.(*net.TCPConn).CloseWrite() //nolint:errcheck
	select {
	case <-l.disc:
	case <-time.After(3 * time.Second):
		return fmt.Errorf("no Disconnect")
	}
	time.Sleep(2 * resizeGap) // a pending Resize may still land
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.evs) == 0 || l.evs[0].Kind != Connect {
		return fmt.Errorf("first event is not Connect: %v", l.evs)
	}
	paid, gone := 0, false
	last := map[Kind]int{}
	for _, ev := range l.evs[1:] {
		switch ev.Kind {
		case Disconnect:
			gone = true
			continue
		case Resize:
			paid++
			if ev.W < 1 || ev.W > 1000 || ev.H < 1 || ev.H > 500 {
				return fmt.Errorf("Resize %dx%d out of bounds", ev.W, ev.H)
			}
			continue
		case Connect:
			return fmt.Errorf("second Connect")
		}
		if gone {
			return fmt.Errorf("%v event after Disconnect", ev.Kind)
		}
		paid++
		n := 0
		if ev.Kind == GMCP {
			var v struct{ N int }
			if json.Unmarshal([]byte(ev.Data), &v) != nil || ev.Pkg != "Test.Ping" {
				return fmt.Errorf("bad GMCP %q %q", ev.Pkg, ev.Data)
			}
			n = v.N
		} else {
			fmt.Sscanf(ev.Line, "L%d", &n)
		}
		if n <= last[ev.Kind] {
			return fmt.Errorf("event %d arrived after %d", n, last[ev.Kind])
		}
		last[ev.Kind] = n
	}
	if paid > l.burst {
		return fmt.Errorf("%d events passed a bucket of %d", paid, l.burst)
	}
	return nil
}

func TestProtoFloodLaw(t *testing.T) {
	lexlegis.Run(t, func() *ProtoFloodLaw { return &ProtoFloodLaw{} })
}
