package server

import (
	"bytes"
	"compress/zlib"
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
)

// sink is a client's view of the socket: the bytes that arrived so far.
type sink struct {
	mu  sync.Mutex
	buf []byte
}

func (s *sink) bytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Clone(s.buf)
}

// startWriter runs writeLoop over a pipe and collects what the client sees.
func startWriter(conn *Conn) (s *sink, wait func()) {
	srv, cli := net.Pipe()
	s = &sink{}
	var wg sync.WaitGroup
	wg.Go(func() { writeLoop(srv, conn, slog.Default()) })
	wg.Go(func() {
		b := make([]byte, 512)
		for {
			n, err := cli.Read(b)
			s.mu.Lock()
			s.buf = append(s.buf, b[:n]...)
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	})
	return s, wg.Wait
}

// inflate returns what a client decompresses from b, and whether the stream ended cleanly.
func inflate(b []byte) ([]byte, bool) {
	zr, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, len(b) == 0
	}
	out, err := io.ReadAll(zr)
	return out, err == nil
}

// settle waits until the writer has taken everything queued, so the next Send
// or sendCtl cannot overtake it (the writer picks between the queues at random).
func settle(c *Conn) {
	for i := 0; i < 2000 && (len(c.out) > 0 || len(c.ctl) > 0); i++ {
		time.Sleep(time.Millisecond)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 2000; i++ {
		if ok() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

var start = string(telnet.MCCPStart())

// Plain before the start sequence, one zlib stream after it, each write
// readable at once (sync flush), and a kick text ends the stream cleanly.
func TestMCCPRoundTrip(t *testing.T) {
	t.Parallel()
	conn := newConn(1, "203.0.113.5:1")
	s, wait := startWriter(conn)
	conn.Send("plain ")
	waitFor(t, "plain text", func() bool { return string(s.bytes()) == "plain " })
	conn.sendCtl(telnet.MCCPStart())
	settle(conn)
	conn.Send("hello ")
	settle(conn)
	conn.sendCtl(telnet.EchoOff()) // negotiation after the start is compressed too
	settle(conn)
	conn.Send("world\r\n")
	want := "hello \xff\xfb\x01world\r\n"
	waitFor(t, "flushed data", func() bool {
		b := s.bytes()
		if !strings.HasPrefix(string(b), "plain "+start) {
			return false
		}
		got, _ := inflate(b[len("plain ")+len(start):])
		return string(got) == want
	})
	conn.Send("bye\r\n") // the kick text
	conn.Close()
	wait()
	b := s.bytes()
	got, clean := inflate(b[len("plain ")+len(start):])
	if string(got) != want+"bye\r\n" || !clean {
		t.Fatalf("after close got %q clean=%v", got, clean)
	}
}

// A client that never agrees gets no compression, and DONT MCCP2 changes nothing.
func TestMCCPNeverAgreed(t *testing.T) {
	t.Parallel()
	conn := newConn(1, "203.0.113.5:1")
	s, wait := startWriter(conn)
	conn.Send("a")
	conn.Send("b")
	conn.Close()
	wait()
	if string(s.bytes()) != "ab" {
		t.Fatalf("got %q", s.bytes())
	}
}

// End to end over TCP: with mccp on, a telnet client that says DO MCCP2 sees
// the start sequence and then a zlib stream; the lines it sends are still read.
// A client that answers DONT MCCP2 keeps getting plain text.
func TestMCCPServe(t *testing.T) {
	t.Parallel()
	for _, agree := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		events := make(chan Event, 16)
		done := make(chan error, 1)
		go func() { done <- ServeMCCP(ctx, ln, events, new(atomic.Int64), nil, nil, true) }()
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		reply := "\xff\xfe\x56" // IAC DONT MCCP2
		if agree {
			reply = "\xff\xfd\x56"
		}
		c.Write([]byte(reply + "hi\r\n"))
		var cn *Conn
		for ev := range events {
			if ev.Kind == Connect {
				cn = ev.Conn
			}
			if ev.Kind == Input {
				break
			}
		}
		settle(cn) // the writer takes the start sequence before our text
		cn.Send("one\r\n")
		cn.Send("two\r\n")
		cn.Close()
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		all, _ := io.ReadAll(c)
		g := string(telnet.GreetingMCCP())
		if !strings.HasPrefix(string(all), g) {
			t.Fatalf("no greeting with the offer: %q", all)
		}
		rest := string(all[len(g):])
		if agree {
			rest, _, _ = strings.Cut(rest, start)
			_, after, _ := strings.Cut(string(all), start)
			got, clean := inflate([]byte(after))
			if string(got) != "one\r\ntwo\r\n" || !clean {
				t.Fatalf("agree: got %q clean=%v raw %q", got, clean, after)
			}
		} else if !strings.HasSuffix(rest, "one\r\ntwo\r\n") || strings.Contains(rest, start) {
			t.Fatalf("dont: got %q", rest)
		}
		cancel()
		<-done
	}
}

// Many connections compress at once and finish with their own data intact.
func TestMCCPConcurrent(t *testing.T) {
	t.Parallel()
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			conn := newConn(int64(i), "203.0.113.5:1")
			s, wait := startWriter(conn)
			conn.sendCtl(telnet.MCCPStart())
			settle(conn)
			var want strings.Builder
			for j := range 50 {
				line := strings.Repeat("x", i+j) + "\r\n"
				want.WriteString(line)
				for !conn.Send(line) {
					time.Sleep(time.Millisecond)
				}
			}
			conn.Close()
			wait()
			got, clean := inflate(s.bytes()[len(start):])
			if string(got) != want.String() || !clean {
				t.Errorf("conn %d: %d bytes, want %d, clean=%v", i, len(got), want.Len(), clean)
			}
		})
	}
	wg.Wait()
}

// MCCPLaw: for any sequence of writes, with the start sequence at any point,
// the client sees exactly the bytes an uncompressed connection would have
// delivered: plain up to the start, and the same bytes out of the zlib stream
// after it, readable after every write, and cleanly ended after Close.
type MCCPLaw struct {
	conn    *Conn
	s       *sink
	wait    func()
	sent    string // everything written, as an uncompressed connection would deliver it
	before  int    // length of sent when the start was queued; -1 before
	started bool
}

func (l *MCCPLaw) Runs() int { return 100 }

func (l *MCCPLaw) Given() error {
	l.conn = newConn(1, "203.0.113.5:1")
	l.s, l.wait = startWriter(l.conn)
	l.sent, l.started = "", false
	return nil
}

func (l *MCCPLaw) idle() { settle(l.conn) }

func (l *MCCPLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("write", lexlegis.Inputs{lexlegis.In("text", gen.Choice([]string{
			"", "a", "hello world\r\n", "\x1b[31mred\x1b[0m", "\xff\xff", strings.Repeat("abc", 3000), strings.Repeat("z", 70000),
		}))}, func(s string) {
			for !l.conn.Send(s) {
				time.Sleep(time.Millisecond)
			}
			l.sent += s
			l.idle()
		}),
		lexlegis.Action("start", lexlegis.Inputs{}, func() {
			if !l.started {
				l.started, l.before = true, len(l.sent)
				l.sent += "\x00" // placeholder removed in split
				l.conn.sendCtl(telnet.MCCPStart())
				l.idle()
			}
		}),
	}
}

// split returns what a client reads: the plain part, and the decoded rest.
func (l *MCCPLaw) split(raw []byte) (plain, decoded string, ok bool) {
	if !l.started {
		return string(raw), "", true
	}
	pre, post, found := bytes.Cut(raw, []byte(start))
	if !found {
		return string(raw), "", false
	}
	out, _ := inflate(post)
	return string(pre), string(out), true
}

func (l *MCCPLaw) want() (plain, decoded string) {
	if !l.started {
		return l.sent, ""
	}
	return l.sent[:l.before], strings.TrimPrefix(l.sent[l.before:], "\x00")
}

func (l *MCCPLaw) Check(c *lexlegis.C) {
	wp, wd := l.want()
	var plain, decoded string
	for i := 0; i < 2000; i++ { // the client may need a moment to read what the writer wrote
		var ok bool
		plain, decoded, ok = l.split(l.s.bytes())
		if ok && plain == wp && decoded == wd {
			c.Verify(true, "")
			return
		}
		time.Sleep(time.Millisecond)
	}
	c.Verify(false, "client saw %d plain / %d decoded bytes, an uncompressed connection would deliver %d / %d", len(plain), len(decoded), len(wp), len(wd))
}

func (l *MCCPLaw) AfterRun() error {
	l.conn.Close()
	l.wait()
	if l.started {
		_, post, _ := bytes.Cut(l.s.bytes(), []byte(start))
		if _, clean := inflate(post); !clean {
			return io.ErrUnexpectedEOF
		}
	}
	return nil
}

func TestMCCPLaw(t *testing.T) {
	lexlegis.Run(t, func() *MCCPLaw { return &MCCPLaw{} })
}
