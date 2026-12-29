package loop_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/loop"
	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/fake"
)

type client struct {
	net.Conn
	r *bufio.Reader
}

func dial(t *testing.T, addr string) *client {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &client{c, bufio.NewReader(c)}
}

// greeting reads the telnet greeting the server sends first: the offers in telnet.Greeting.
func (c *client) greeting(t *testing.T) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	want := telnet.Greeting()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(c.r, got); err != nil || string(got) != string(want) {
		t.Fatalf("greeting = %q, %v", got, err)
	}
}

// expect reads lines until one contains want.
func (c *client) expect(t *testing.T, want string) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		line, err := c.r.ReadString('\n')
		if err != nil {
			t.Fatalf("waiting for %q: %v", want, err)
		}
		if strings.Contains(line, want) {
			return
		}
	}
}

// start runs a server and a game loop on a random port.
func start(t *testing.T, heartbeat time.Duration) (addr string, cancel context.CancelFunc, serveDone <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 16)
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, ln, events) }()
	go loop.Run(ctx, events, loop.Config{Heartbeat: heartbeat}, fake.New) //nolint:errcheck // fake never fails
	return ln.Addr().String(), cancel, done
}

func TestChatBroadcast(t *testing.T) {
	addr, _, _ := start(t, time.Hour)

	a, b := dial(t, addr), dial(t, addr)
	a.expect(t, "Welcome") // both registered once they get their welcome
	b.expect(t, "Welcome")

	a.Write([]byte("hi there\n"))
	a.expect(t, ": hi there") // sender sees it too
	b.expect(t, ": hi there")

	a.Close()
	b.expect(t, "left")
}

func TestHeartbeat(t *testing.T) {
	addr, _, _ := start(t, 20*time.Millisecond)
	a := dial(t, addr)
	a.expect(t, "tick 2") // more than one tick arrives
}

func TestShutdown(t *testing.T) {
	addr, cancel, serveDone := start(t, time.Hour)
	a := dial(t, addr)
	a.expect(t, "Welcome")

	cancel()

	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("Serve returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}

	// The server closed our socket: reads drain, then hit EOF.
	a.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		if _, err := a.r.ReadString('\n'); err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("want EOF, got %v", err)
			}
			return
		}
	}
}

// optRuntime is a tiny lib: "set N V" sets an option, anything else is sent
// back as markup.
type optRuntime struct{ host vm.Host }

func (optRuntime) Connect(vm.ConnID) error    { return nil }
func (optRuntime) Disconnect(vm.ConnID) error { return nil }
func (optRuntime) Heartbeat() error           { return nil }
func (o optRuntime) Input(id vm.ConnID, line string) error {
	if f := strings.Fields(line); len(f) == 2 && f[0] == "get" {
		v, err := o.host.Option(id, f[1])
		o.host.Send(id, render.Escape(v)+" "+render.Escape(fmt.Sprint(err))+"\n")
		return nil
	}
	if f := strings.Fields(line); len(f) == 3 && f[0] == "set" {
		if err := o.host.SetOption(id, f[1], f[2]); err != nil {
			o.host.Send(id, "error: "+render.Escape(err.Error())+"\n")
		}
		return nil
	}
	o.host.Send(id, line+"\n")
	return nil
}

func TestRenderPerClient(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 16)
	go server.Serve(ctx, ln, events)                                                                                               //nolint:errcheck
	go loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour}, func(h vm.Host) (vm.Runtime, error) { return optRuntime{h}, nil }) //nolint:errcheck

	a, b := dial(t, ln.Addr().String()), dial(t, ln.Addr().String())
	a.greeting(t)
	b.greeting(t)
	line := func(c *client) string {
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		s, err := c.r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	a.Write([]byte("set colour 16\n"))
	a.Write([]byte("{red}é\n"))
	b.Write([]byte("{red}é\n"))
	b.Write([]byte("set colour pink\n"))
	b.Write([]byte("set bogus on\n"))

	if got, want := line(a), "\x1b[31m?\r\n"; got != want { // é is not ASCII yet; the reset follows the newline
		t.Errorf("a: got %q, want %q", got, want)
	}
	if got, want := line(b), "?\r\n"; got != want { // b never set colour
		t.Errorf("b: got %q, want %q", got, want)
	}
	if got := line(b); !strings.Contains(got, "error: colour must be") {
		t.Errorf("bad value: got %q", got)
	}
	if got := line(b); !strings.Contains(got, `error: unknown option "bogus"`) {
		t.Errorf("bad name: got %q", got)
	}
}

func TestTelnetNegotiation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 16)
	go server.Serve(ctx, ln, events)                                                                                               //nolint:errcheck
	go loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour}, func(h vm.Host) (vm.Runtime, error) { return optRuntime{h}, nil }) //nolint:errcheck

	const will = "\xff\xfb\x18"
	is := func(s string) string { return "\xff\xfa\x18\x00" + s + "\xff\xf0" }
	line := func(c *client) string {
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		s, err := c.r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	negotiate := func(c *client, answers ...string) {
		c.greeting(t)
		c.Write([]byte(will))
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		reqs := make([]byte, 18) // three IAC SB TTYPE SEND IAC SE
		if _, err := io.ReadFull(c.r, reqs); err != nil || string(reqs[:6]) != "\xff\xfa\x18\x01\xff\xf0" {
			t.Fatalf("TTYPE requests = %q, %v", reqs, err)
		}
		for _, a := range answers {
			c.Write([]byte(is(a)))
		}
	}

	// A modern client: negotiated colour is used without any /set.
	a := dial(t, ln.Addr().String())
	negotiate(a, "MUDLET", "XTERM-256COLOR", "MTTS 13")
	a.Write([]byte("{red}é\n"))
	if got, want := line(a), "\x1b[31mé\r\n"; got != want { // MTTS 13 includes UTF-8
		t.Errorf("negotiated client: got %q, want %q", got, want)
	}

	// The player's own setting beats a later negotiation.
	b := dial(t, ln.Addr().String())
	negotiate(b, "XTERM-256COLOR")
	b.Write([]byte("set colour none\n"))
	b.Write([]byte(is("MTTS 13")))
	b.Write([]byte("{red}y\n"))
	if got, want := line(b), "y\r\n"; got != want {
		t.Errorf("explicit setting overridden: got %q, want %q", got, want)
	}

	// A client that never answers keeps the conservative defaults.
	c := dial(t, ln.Addr().String())
	c.greeting(t)
	c.Write([]byte("{red}é\n"))
	if got, want := line(c), "?\r\n"; got != want {
		t.Errorf("silent client: got %q, want %q", got, want)
	}
}

// greeter sends a coloured welcome from the connect apply.
type greeter struct{ optRuntime }

func (g greeter) Connect(id vm.ConnID) error {
	g.host.Send(id, "{green}welcome\n")
	return nil
}

func TestWelcomeUsesNegotiatedProfile(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 16)
	go server.Serve(ctx, ln, events)                                                                                                        //nolint:errcheck
	go loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour}, func(h vm.Host) (vm.Runtime, error) { return greeter{optRuntime{h}}, nil }) //nolint:errcheck

	line := func(c *client) string {
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		s, err := c.r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	// Answers promptly: the very first line is coloured, and it does not wait
	// for the timeout.
	a := dial(t, ln.Addr().String())
	a.greeting(t)
	start := time.Now()
	a.Write([]byte("\xff\xfb\x18"))
	a.SetReadDeadline(time.Now().Add(2 * time.Second))
	io.ReadFull(a.r, make([]byte, 18))                // the three TTYPE requests
	a.Write([]byte("\xff\xfa\x18\x00MTTS 9\xff\xf0")) // ANSI + 256 colours
	if got, want := line(a), "\x1b[32mwelcome\r\n"; got != want {
		t.Errorf("negotiated welcome: got %q, want %q", got, want)
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Errorf("welcome took %v after the client answered; it should not wait for the timeout", d)
	}

	// Silent: still greeted, with the defaults.
	b := dial(t, ln.Addr().String())
	b.greeting(t)
	if got, want := line(b), "welcome\r\n"; got != want {
		t.Errorf("silent welcome: got %q, want %q", got, want)
	}
}

// gmcpRuntime: "gmcp PKG JSON" calls the gmcp efun and replies with what it returned.
type gmcpRuntime struct{ optRuntime }

func (g gmcpRuntime) Input(id vm.ConnID, line string) error {
	f := strings.SplitN(line, " ", 3)
	if len(f) != 3 || f[0] != "gmcp" {
		return nil
	}
	sent, err := g.host.GMCP(id, f[1], f[2])
	if err != nil {
		g.host.Send(id, "error: "+render.Escape(err.Error())+"\n")
		return nil
	}
	g.host.Send(id, "sent="+map[bool]string{true: "yes", false: "no"}[sent]+"\n")
	return nil
}

func TestGMCP(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 16)
	go server.Serve(ctx, ln, events)                                                                                                            //nolint:errcheck
	go loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour}, func(h vm.Host) (vm.Runtime, error) { return gmcpRuntime{optRuntime{h}}, nil }) //nolint:errcheck

	line := func(c *client) string {
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		s, err := c.r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	// Accepts GMCP and asks for "Room" (sent before Connect finished, so it is
	// delivered right after it). Room.Info is wanted, Char.Vitals is not.
	a := dial(t, ln.Addr().String())
	a.greeting(t)
	a.Write([]byte("\xff\xfd\xc9\xff\xfa\xc9Core.Supports.Set [\"Room 1\"]\xff\xf0"))
	a.Write([]byte("gmcp Room.Info {\"x\":1}\n"))
	frame := "\xff\xfa\xc9Room.Info {\"x\":1}\xff\xf0" // arrives before the reply that follows it
	if got := line(a); got != frame+"sent=yes\r\n" {
		t.Errorf("got %q, want the frame then sent=yes", got)
	}
	a.Write([]byte("gmcp Char.Vitals {}\n"))
	if got := line(a); got != "sent=no\r\n" {
		t.Errorf("unasked package: got %q", got)
	}
	a.Write([]byte("gmcp Room.Info {nope\n"))
	if got := line(a); !strings.Contains(got, "invalid JSON") {
		t.Errorf("bad json: got %q", got)
	}
	a.Write([]byte("gmcp ..x 1\n"))
	if got := line(a); !strings.Contains(got, "bad GMCP package") {
		t.Errorf("bad package: got %q", got)
	}
	a.Write([]byte("\xff\xfa\xc9Core.Supports.Add [\"Char 1\"]\xff\xf0gmcp Char.Vitals {}\n"))
	if got := line(a); got != "\xff\xfa\xc9Char.Vitals {}\xff\xf0sent=yes\r\n" {
		t.Errorf("after Supports.Add: got %q", got)
	}

	// A client that never accepted GMCP gets nothing, even if it lists packages.
	b := dial(t, ln.Addr().String())
	b.greeting(t)
	b.Write([]byte("\xff\xfa\xc9Core.Supports.Set [\"Room 1\"]\xff\xf0gmcp Room.Info {}\n"))
	if got := line(b); got != "sent=no\r\n" {
		t.Errorf("non-GMCP client: got %q", got)
	}
}

// recvRuntime answers a client GMCP message by sending it back as text.
type recvRuntime struct{ optRuntime }

func (r recvRuntime) GMCP(id vm.ConnID, pkg, data string) error {
	r.host.Send(id, "got "+pkg+" "+render.Escape(data)+"\n")
	return nil
}

func TestClientGMCPApply(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 16)
	go server.Serve(ctx, ln, events)                                                                                                            //nolint:errcheck
	go loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour}, func(h vm.Host) (vm.Runtime, error) { return recvRuntime{optRuntime{h}}, nil }) //nolint:errcheck

	a := dial(t, ln.Addr().String())
	a.greeting(t)
	// Early message (before Connect) is delivered after it; Core.Supports.* and
	// bad names or JSON never reach the lib. The text line proves the order.
	a.Write([]byte("\xff\xfd\xc9\xff\xfa\xc9Custom.Ping {\"n\":1}\xff\xf0\xff\xfa\xc9Core.Supports.Set [\"Room 1\"]\xff\xf0" +
		"\xff\xfa\xc9..x 1\xff\xf0\xff\xfa\xc9Bad.Json {nope\xff\xf0\xff\xfa\xc9Core.Hello {}\xff\xf0hi\n"))
	want := []string{"got Custom.Ping {\"n\":1}\r\n", "got Core.Hello {}\r\n", "hi\r\n"}
	for _, w := range want {
		a.SetReadDeadline(time.Now().Add(2 * time.Second))
		got, err := a.r.ReadString('\n')
		if err != nil || !strings.HasSuffix(got, w) { // others may add greeting bytes
			t.Fatalf("got %q (%v), want %q", got, err, w)
		}
	}
}

func TestReaderPolicy(t *testing.T) {
	for _, tt := range []struct {
		policy   loop.ReaderPolicy
		hidden   bool   // {visual} text is hidden, so reader mode is on
		declared string // get mtts_reader
	}{
		{loop.ReaderAuto, true, "on"},
		{loop.ReaderHint, false, "on"},
		{loop.ReaderIgnore, false, "off"},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		events := make(chan server.Event, 16)
		go server.Serve(ctx, ln, events)                                                                                                                  //nolint:errcheck
		go loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour, Reader: tt.policy}, func(h vm.Host) (vm.Runtime, error) { return optRuntime{h}, nil }) //nolint:errcheck

		c := dial(t, ln.Addr().String())
		c.greeting(t)
		c.Write([]byte("\xff\xfb\x18"))
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		io.ReadFull(c.r, make([]byte, 18))
		c.Write([]byte("\xff\xfa\x18\x00MTTS 65\xff\xf0")) // ANSI + screen reader
		c.Write([]byte("{visual}map{/visual}x\nget mtts_reader\n"))

		line := func() string {
			c.SetReadDeadline(time.Now().Add(2 * time.Second))
			s, err := c.r.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
		want := "mapx\r\n"
		if tt.hidden {
			want = "x\r\n"
		}
		if got := line(); !strings.HasSuffix(got, want) {
			t.Errorf("policy %d: got %q, want suffix %q", tt.policy, got, want)
		}
		if got := line(); !strings.HasPrefix(got, tt.declared+" ") {
			t.Errorf("policy %d: mtts_reader = %q, want %q", tt.policy, got, tt.declared)
		}
	}
}

func TestParseReaderPolicy(t *testing.T) {
	for s, want := range map[string]loop.ReaderPolicy{"auto": loop.ReaderAuto, "hint": loop.ReaderHint, "ignore": loop.ReaderIgnore} {
		if got, err := loop.ParseReaderPolicy(s); err != nil || got != want {
			t.Errorf("%q: got %v, %v", s, got, err)
		}
	}
	if _, err := loop.ParseReaderPolicy("maybe"); err == nil {
		t.Error("bad value accepted")
	}
}

// callOutRuntime: "after MS word" schedules a send, "cancel N" cancels a handle,
// "mine MS word" schedules one owned by the sender.
type callOutRuntime struct{ optRuntime }

func (c callOutRuntime) Input(id vm.ConnID, line string) error {
	f := strings.Fields(line)
	say := func(word string) func() error {
		return func() error { c.host.Send(id, word+"\n"); return nil }
	}
	ms := func() time.Duration { n, _ := strconv.Atoi(f[1]); return time.Duration(n) * time.Millisecond }
	switch {
	case len(f) == 3 && f[0] == "after":
		h, _ := c.host.CallOut(0, ms(), say(f[2]))
		c.host.Send(id, "handle "+strconv.FormatInt(h, 10)+"\n")
	case len(f) == 3 && f[0] == "mine":
		c.host.CallOut(id, ms(), say(f[2])) //nolint:errcheck
	case len(f) == 2 && f[0] == "cancel":
		h, _ := strconv.ParseInt(f[1], 10, 64)
		c.host.Send(id, "cancelled "+strconv.FormatBool(c.host.RemoveCallOut(h))+"\n")
	}
	return nil
}

func TestCallOut(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 16)
	go server.Serve(ctx, ln, events)                                                                                                               //nolint:errcheck
	go loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour}, func(h vm.Host) (vm.Runtime, error) { return callOutRuntime{optRuntime{h}}, nil }) //nolint:errcheck

	a, b := dial(t, ln.Addr().String()), dial(t, ln.Addr().String())
	a.greeting(t)
	b.greeting(t)
	line := func(c *client) string {
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		s, err := c.r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(s)
	}

	// Due order, not request order. The loop is idle between them, so the timer must wake it.
	a.Write([]byte("after 120 late\nafter 40 early\nafter 80 cancelme\n"))
	for _, want := range []string{"handle 1", "handle 2", "handle 3"} {
		if got := line(a); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	a.Write([]byte("cancel 3\ncancel 3\n"))
	for _, want := range []string{"cancelled true", "cancelled false"} {
		if got := line(a); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	start := time.Now()
	if got := line(a); got != "early" {
		t.Errorf("first call_out = %q, want early", got)
	}
	if got := line(a); got != "late" {
		t.Errorf("second call_out = %q, want late (the cancelled one must not run)", got)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}

	// A call_out owned by a client that disconnects never runs; b stays up and
	// would see it if it were delivered to the wrong place.
	a.Write([]byte("mine 100 ghost\n"))
	time.Sleep(20 * time.Millisecond)
	a.Close()
	b.Write([]byte("after 200 marker\n"))
	if got := line(b); got != "handle 5" { // 4 was the ghost's
		t.Fatalf("got %q", got)
	}
	if got := line(b); got != "marker" {
		t.Errorf("got %q, want marker", got)
	}
}

func TestBanner(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 16)
	go server.Serve(ctx, ln, events)                                                                    //nolint:errcheck
	go loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour, Banner: true, Version: "9.9"}, fake.New) //nolint:errcheck
	c := dial(t, ln.Addr().String())
	c.expect(t, "Wheal 9.9")
	c.expect(t, "Detected: no colour, ASCII, GMCP off, screen reader off")
	c.expect(t, "Welcome")
}

func TestGradient(t *testing.T) {
	got := loop.Gradient("ab")
	if got != "{#ff5f6d}a{#47e8d0}b{/}" {
		t.Fatalf("gradient = %q", got)
	}
}
