package server

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBucket(t *testing.T) {
	t0 := time.Unix(1000, 0)
	b := NewBucket(Flood{Rate: 2, Burst: 3}, t0)
	for i := range 3 {
		if !b.Allow(t0) {
			t.Fatalf("line %d of the burst was dropped", i)
		}
	}
	if b.Allow(t0) || b.drops != 1 {
		t.Fatalf("the 4th line at once must be dropped and counted (drops %d)", b.drops)
	}
	if !b.Allow(t0.Add(500 * time.Millisecond)) { // 2/s: one token back
		t.Error("a token must come back after 0.5 s")
	}
	if b.Allow(t0.Add(500 * time.Millisecond)) {
		t.Error("only one token came back")
	}
	b.Allow(t0.Add(time.Hour)) // a long pause refills the Bucket and forgives the drops
	if b.drops != 0 {
		t.Errorf("drops = %d after a pause", b.drops)
	}
}

// A client that keeps flooding is told once, then disconnected; the loop gets
// Disconnect and none of the dropped lines.
func TestFloodKick(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	events := make(chan Event, 1024)
	ctx, cancel := ctxCancel(t)
	go ServeFlood(ctx, ln, events, new(atomic.Int64), nil, &Flood{Rate: 0.001, Burst: 5}) //nolint:errcheck // ends on cancel
	defer cancel()

	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	go func() {
		for ev := range events {
			if ev.Kind == Disconnect {
				ev.Conn.Close()
			}
		}
	}()
	fmt.Fprint(c, strings.Repeat("x\n", 5+floodKick+10))

	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	var got strings.Builder
	buf := make([]byte, 512)
	for {
		n, err := c.Read(buf)
		got.Write(buf[:n])
		if err != nil {
			break
		}
	}
	out := got.String()
	if strings.Count(out, floodNotice) != 1 || !strings.Contains(out, floodBye) {
		t.Errorf("client was sent %q, want the notice once, then the goodbye", out)
	}
}

func ctxCancel(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithCancel(context.Background())
}

// GMCP frames draw from the same Bucket as lines, so a GMCP flood is dropped and kicked.
func TestGMCPFloodKick(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	events := make(chan Event, 4096)
	ctx, cancel := ctxCancel(t)
	go ServeFlood(ctx, ln, events, new(atomic.Int64), nil, &Flood{Rate: 0.001, Burst: 5}) //nolint:errcheck // ends on cancel
	defer cancel()
	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprint(c, "\xff\xfd\xc9"+strings.Repeat("\xff\xfa\xc9Core.Ping\xff\xf0", 5+floodKick+10))
	n := 0
	deadline := time.After(3 * time.Second)
	for done := false; !done; {
		select {
		case ev := <-events:
			switch ev.Kind {
			case GMCP:
				n++
			case Disconnect:
				done = true
			}
		case <-deadline:
			t.Fatal("client was not kicked")
		}
	}
	if n > 5 {
		t.Errorf("%d GMCP events passed, want at most the burst of 5", n)
	}
}
