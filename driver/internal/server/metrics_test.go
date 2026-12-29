package server

import (
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
)

// Output bytes are split by whether they went through the zlib stream, and the raw
// size of the compressed part is kept so the ratio can be worked out.
func TestOutputByteCounters(t *testing.T) {
	t.Parallel()
	set := metrics.NewSet()
	conn := newConn(1, "203.0.113.5:1")
	conn.m = set
	s, wait := startWriter(conn)
	conn.Send("plain ")
	waitFor(t, "plain text", func() bool { return string(s.bytes()) == "plain " })
	conn.sendCtl(telnet.MCCPStart())
	settle(conn)
	text := strings.Repeat("compress me ", 50)
	conn.Send(text)
	conn.Close()
	wait()
	total := int64(len(s.bytes()))
	if got, want := set.OutPlain.Load(), int64(len("plain ")+len(start)); got != want {
		t.Errorf("plain bytes %d, want %d", got, want)
	}
	if got := set.OutZlib.Load(); got != total-set.OutPlain.Load() || got == 0 {
		t.Errorf("zlib bytes %d, socket got %d in all, %d of them plain", got, total, set.OutPlain.Load())
	}
	if got := set.OutZlibRaw.Load(); got != int64(len(text)) {
		t.Errorf("raw bytes %d, want %d", got, len(text))
	}
	if set.OutZlib.Load() >= set.OutZlibRaw.Load() {
		t.Error("repetitive text did not shrink")
	}
	if set.MCCPStarts.Load() != 1 {
		t.Errorf("mccp starts %d", set.MCCPStarts.Load())
	}
}

// A refused per-address connection, input bytes and an MSSP request are counted.
func TestServeCounters(t *testing.T) {
	set := metrics.NewSet()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan Event, 16)
	t.Cleanup(func() { close(events) }) // runs after the server has stopped
	done := make(chan struct{})
	opt := Options{Metrics: set, MSSP: new(MSSP)}
	opt.MSSP.Set([]telnet.MSSPVar{{Name: "NAME", Value: "x"}})
	go func() { ServeOptions(ctx, ln, events, new(atomic.Int64), NewLimiter(1), nil, opt); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	go func() { // the game loop's part
		for ev := range events {
			if ev.Kind == Disconnect {
				ev.Conn.Close()
			}
		}
	}()

	_, first := attempt(t, ln)
	if got, _ := attempt(t, ln); got != "refused" {
		t.Fatalf("second connection %s", got)
	}
	// IAC DO MSSP, then a line.
	if _, err := first.Write([]byte{255, 253, 70, 'h', 'i', '\r', '\n'}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "counters", func() bool {
		return set.InBytes.Load() >= 7 && set.MSSPRequests.Load() == 1 && set.PerIPRefusals.Load() == 1
	})
}
