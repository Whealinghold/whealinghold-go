package loop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/sched"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

const (
	echoOff = "\xff\xfb\x01"
	echoOn  = "\xff\xfc\x01"
)

// rec is a Runtime that remembers what the loop told it.
type rec struct {
	mu          sync.Mutex
	inputs      []string
	connects    int
	disconnects map[vm.ConnID]int
}

func (r *rec) Connect(vm.ConnID) error { r.connects++; return nil }
func (r *rec) Input(id vm.ConnID, line string) error {
	r.inputs = append(r.inputs, fmt.Sprintf("%d:%s", id, line))
	return nil
}
func (r *rec) Disconnect(id vm.ConnID) error {
	if r.disconnects == nil {
		r.disconnects = map[vm.ConnID]int{}
	}
	r.disconnects[id]++
	return nil
}
func (r *rec) Heartbeat() error { return nil }

// newGame is a game with no network and no Run: tests call events and efuns directly.
func newGame(rt vm.Runtime) *game {
	return &game{cfg: Config{Reader: ReaderAuto, Metrics: metrics.NewSet()}, sched: sched.New(maxCallOuts), conns: map[vm.ConnID]*client{}, rt: rt}
}

// join connects a fake client; telnet says whether it has shown it speaks telnet.
func join(g *game, id int64, remote string, telnet bool) *server.Conn {
	c := server.NewConn(id, remote)
	c.SetTelnet(telnet)
	g.handle(server.Event{Kind: server.Connect, Conn: c})
	return c
}

func line(g *game, c *server.Conn, s string) {
	g.handle(server.Event{Kind: server.Input, Conn: c, Line: s})
}

func sent(c *server.Conn) string { return strings.Join(c.Take(), "") }

// syncBuf is a log sink that the loop goroutine and the test can use together.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// logs captures slog output for the test.
func logs(t *testing.T) *syncBuf {
	buf := &syncBuf{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	return buf
}

func TestReadSecretTelnet(t *testing.T) {
	buf := logs(t)
	rt := &rec{}
	g := newGame(rt)
	c := join(g, 1, "203.0.113.5:4000", true)
	sent(c)

	var got []string
	hidden, err := g.ReadSecret(1, "Password: ", func(s string) error { got = append(got, s); return nil })
	if err != nil || !hidden {
		t.Fatalf("ReadSecret = %v, %v; want hidden, nil", hidden, err)
	}
	if out := sent(c); out != "Password: "+echoOff {
		t.Errorf("sent %q, want the prompt then IAC WILL ECHO", out)
	}

	line(g, c, "hunter2")
	if len(got) != 1 || got[0] != "hunter2" {
		t.Errorf("callback got %q", got)
	}
	if len(rt.inputs) != 0 {
		t.Errorf("secret reached Runtime.Input: %q", rt.inputs)
	}
	if out := sent(c); out != "\r\n"+echoOn {
		t.Errorf("after the secret sent %q, want newline then IAC WONT ECHO", out)
	}
	if strings.Contains(buf.String(), "hunter2") {
		t.Errorf("secret was logged: %s", buf.String())
	}

	line(g, c, "look") // back to normal
	if len(rt.inputs) != 1 || rt.inputs[0] != "1:look" || len(got) != 1 {
		t.Errorf("inputs %q, secrets %q", rt.inputs, got)
	}
}

func TestReadSecretNotTelnet(t *testing.T) {
	g := newGame(&rec{})
	c := join(g, 1, "203.0.113.5:4000", false)
	sent(c)
	var got string
	hidden, err := g.ReadSecret(1, "Password: ", func(s string) error { got = s; return nil })
	if err != nil || hidden {
		t.Fatalf("ReadSecret = %v, %v; want not hidden, nil", hidden, err)
	}
	line(g, c, "pw")
	if got != "pw" {
		t.Errorf("callback got %q", got)
	}
	if out := sent(c); out != "Password: \r\n" {
		t.Errorf("sent %q: no telnet bytes may go to a client that has not shown it speaks telnet", out)
	}
}

func TestReadSecretErrors(t *testing.T) {
	g := newGame(&rec{})
	if _, err := g.ReadSecret(9, "p", func(string) error { return nil }); err == nil {
		t.Error("unknown connection must fail")
	}
	c := join(g, 1, "203.0.113.5:4000", true)
	sent(c)
	if _, err := g.ReadSecret(1, "p", func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	sent(c)
	if _, err := g.ReadSecret(1, "again", func(string) error { return nil }); err == nil {
		t.Error("a second pending ReadSecret must fail")
	}
	if out := sent(c); out != "" {
		t.Errorf("a refused ReadSecret sent %q", out)
	}
}

func TestReadSecretCallbackFailsEchoRestored(t *testing.T) {
	buf := logs(t)
	g := newGame(&rec{})
	c := join(g, 1, "203.0.113.5:4000", true)
	g.ReadSecret(1, "p", func(string) error { return errors.New("boom") })
	sent(c)
	line(g, c, "pw")
	if out := sent(c); out != "\r\n"+echoOn {
		t.Errorf("sent %q, want echo restored even though the callback failed", out)
	}
	if !strings.Contains(buf.String(), "boom") || strings.Contains(buf.String(), "pw") {
		t.Errorf("log: %s", buf.String())
	}
}

func TestReadSecretAgainFromCallback(t *testing.T) {
	g := newGame(&rec{})
	c := join(g, 1, "203.0.113.5:4000", true)
	var tries []string
	var ask func(string) error
	ask = func(s string) error {
		tries = append(tries, s)
		if len(tries) == 1 { // wrong password: ask again
			_, err := g.ReadSecret(1, "Again: ", ask)
			return err
		}
		return nil
	}
	g.ReadSecret(1, "p", ask)
	sent(c)
	line(g, c, "one")
	if out := sent(c); out != "\r\n"+echoOn+"Again: "+echoOff {
		t.Errorf("sent %q", out)
	}
	line(g, c, "two")
	if out := sent(c); out != "\r\n"+echoOn {
		t.Errorf("sent %q", out)
	}
	if fmt.Sprint(tries) != "[one two]" {
		t.Errorf("tries %v", tries)
	}
}

func TestReadSecretClientGoesFirst(t *testing.T) {
	rt := &rec{}
	g := newGame(rt)
	c := join(g, 1, "203.0.113.5:4000", true)
	called := false
	g.ReadSecret(1, "p", func(string) error { called = true; return nil })
	g.handle(server.Event{Kind: server.Disconnect, Conn: c})
	line(g, c, "late") // an event after the drop is ignored
	if called || len(rt.inputs) != 0 || rt.disconnects[1] != 1 || len(g.conns) != 0 {
		t.Errorf("called=%v inputs=%q disconnects=%v conns=%d", called, rt.inputs, rt.disconnects, len(g.conns))
	}
	// A new connection with the same id starts clean.
	c2 := join(g, 1, "203.0.113.5:4001", true)
	line(g, c2, "look")
	if len(rt.inputs) != 1 {
		t.Errorf("inputs %q", rt.inputs)
	}
}

func TestKick(t *testing.T) {
	rt := &rec{}
	g := newGame(rt)
	c := join(g, 1, "203.0.113.5:4000", true)
	sent(c)
	g.ReadSecret(1, "p", func(string) error { t.Error("callback ran for a kicked client"); return nil })
	sent(c)

	g.Kick(1, "Bye.\n")
	if rt.disconnects[1] != 0 {
		t.Error("Disconnect must wait for the end of the apply")
	}
	if out := sent(c); out != "\r\n"+echoOn+"Bye.\r\n" {
		t.Errorf("sent %q, want echo restored, then the text", out)
	}
	g.finish("apply", 0, nil) // the apply ends
	if rt.disconnects[1] != 1 {
		t.Errorf("disconnects = %v, want 1", rt.disconnects)
	}
	line(g, c, "x")
	g.handle(server.Event{Kind: server.Disconnect, Conn: c}) // the reader notices the close later
	if rt.disconnects[1] != 1 || len(rt.inputs) != 0 {
		t.Errorf("disconnects = %v, inputs %q", rt.disconnects, rt.inputs)
	}
	g.Kick(1, "again") // gone: nothing
	g.Kick(42, "nobody")
	g.finish("apply", 0, nil)
	if rt.disconnects[1] != 1 || sent(c) != "" {
		t.Error("kicking a gone connection must do nothing")
	}
}

func TestPeerAddress(t *testing.T) {
	g := newGame(&rec{})
	join(g, 1, "203.0.113.5:4000", false)
	join(g, 2, "[2001:db8::7]:4000", false)
	join(g, 3, "[::ffff:10.0.0.1]:4000", false)
	for id, want := range map[vm.ConnID]string{1: "203.0.113.5", 2: "2001:db8::7", 3: "10.0.0.1", 9: ""} {
		if got := g.PeerAddress(id); got != want {
			t.Errorf("PeerAddress(%d) = %q, want %q", id, got, want)
		}
	}
	g.Kick(1, "")
	if got := g.PeerAddress(1); got != "" {
		t.Errorf("after Kick PeerAddress = %q", got)
	}
}

// --- Work ---

// runLoop starts Run with a recording runtime and returns the host the lib sees.
func runLoop(t *testing.T) (host vm.Host, cancel context.CancelFunc, stopped <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	hc := make(chan vm.Host, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, make(chan server.Event), Config{Heartbeat: time.Hour}, func(h vm.Host) (vm.Runtime, error) { hc <- h; return &rec{}, nil }) //nolint:errcheck
	}()
	return <-hc, cancel, done
}

func TestWorkResultRunsAsApply(t *testing.T) {
	h, _, _ := runLoop(t)
	got := make(chan any, 1)
	if err := h.Work(func() any { return 42 }, func(r any) error { got <- r; return nil }); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-got:
		if r != 42 {
			t.Errorf("result %v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("done never ran")
	}
}

func TestWorkErrorFromDoneIsLogged(t *testing.T) {
	buf := logs(t)
	h, _, _ := runLoop(t)
	ran := make(chan struct{})
	h.Work(func() any { return nil }, func(any) error { defer close(ran); return errors.New("lib broke") })
	<-ran
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(buf.String(), "lib broke") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(buf.String(), "lib broke") {
		t.Errorf("error not logged: %s", buf.String())
	}
}

func TestWorkPanicBecomesError(t *testing.T) {
	buf := logs(t)
	h, _, _ := runLoop(t)
	got := make(chan any, 1)
	h.Work(func() any { panic("secret-in-panic") }, func(r any) error { got <- r; return nil })
	select {
	case r := <-got:
		if err, ok := r.(error); !ok || err == nil {
			t.Fatalf("result %#v, want an error", r)
		} else if strings.Contains(err.Error(), "secret-in-panic") {
			t.Errorf("panic value leaked into the error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("done never ran")
	}
	if strings.Contains(buf.String(), "secret-in-panic") {
		t.Errorf("panic value was logged: %s", buf.String())
	}
	// The pool still works.
	ok := make(chan struct{})
	h.Work(func() any { return nil }, func(any) error { close(ok); return nil })
	select {
	case <-ok:
	case <-time.After(2 * time.Second):
		t.Fatal("pool died after a panic")
	}
}

func TestWorkBusyAndLimits(t *testing.T) {
	h, _, _ := runLoop(t)
	release := make(chan struct{})
	started := make(chan struct{}, workers)
	block := func() any { started <- struct{}{}; <-release; return nil }
	var finished sync.WaitGroup
	done := func(any) error { finished.Done(); return nil }

	// Two jobs run at once and no more.
	for range workers {
		finished.Add(1)
		if err := h.Work(block, done); err != nil {
			t.Fatal(err)
		}
	}
	for range workers {
		<-started
	}
	for i := range workQueue { // the queue takes its 64
		finished.Add(1)
		if err := h.Work(func() any { <-release; return nil }, done); err != nil {
			t.Fatalf("queued job %d: %v", i, err)
		}
	}
	err := h.Work(func() any { return nil }, func(any) error { t.Error("a refused job's callback ran"); return nil })
	if err == nil || err.Error() != "busy" {
		t.Fatalf("full queue gave %v, want exactly \"busy\"", err)
	}
	close(release)
	finished.Wait()
	if err := h.Work(func() any { return nil }, func(any) error { return nil }); err != nil {
		t.Errorf("after draining: %v", err)
	}
}

func TestWorkShutdown(t *testing.T) {
	h, cancel, stopped := runLoop(t)
	release := make(chan struct{})
	started := make(chan struct{}, workers)
	var ran sync.WaitGroup
	for range workers + 10 { // two running, ten queued
		ran.Add(1)
		h.Work(func() any { started <- struct{}{}; <-release; return nil }, func(any) error { t.Error("done ran after shutdown"); return nil })
	}
	<-started
	<-started
	cancel()
	select {
	case <-stopped:
		t.Fatal("Run returned while jobs were still running")
	case <-time.After(50 * time.Millisecond):
	}
	close(release) // running jobs finish; their results find nobody and are dropped
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return: a worker is stuck")
	}
	time.Sleep(50 * time.Millisecond) // a late done would fail the test
	if err := h.Work(func() any { return nil }, func(any) error { return nil }); err != nil && err.Error() != "busy" {
		t.Errorf("Work after shutdown: %v", err)
	}
}

func TestWorkNilArguments(t *testing.T) {
	g := newGame(&rec{})
	g.work = make(chan workItem, 1)
	if g.Work(nil, func(any) error { return nil }) == nil || g.Work(func() any { return nil }, nil) == nil {
		t.Error("nil run or done must be refused")
	}
}

// errRuntime fails every input and records what lib_error is told.
type errRuntime struct {
	rec
	got  *[]string
	fail bool // lib_error itself fails
}

func (e *errRuntime) LibError(conn vm.ConnID, err error) error {
	*e.got = append(*e.got, fmt.Sprintf("%d:%v", conn, err))
	if e.fail {
		return errors.New("lib_error failed")
	}
	return nil
}

func TestLibErrorReported(t *testing.T) {
	var got []string
	g := newGame(&errRuntime{got: &got, fail: true})
	g.finish("input", 4, errors.New("std/x.lua:3: oops"))
	g.finish("input", 0, nil)
	// A failed secret handler's message may hold the line typed: it is withheld.
	g.finish("secret", 4, errors.New("bad password hunter2"))
	if len(got) != 2 || got[0] != "4:std/x.lua:3: oops" || strings.Contains(got[1], "hunter2") {
		t.Fatalf("got %q", got)
	}
}
