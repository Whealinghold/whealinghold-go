package server

import (
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"
)

// A peer that never reads must not hold the writer past its write deadline (10 s,
// the real one), and the socket must then be closed.
func TestWriteLoopDeadlineOnStalledPeer(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("waits for the real 10 s write deadline")
	}
	srv, cli := net.Pipe() // a pipe has no buffer: the first write blocks until read
	defer cli.Close()
	conn := newConn(1, "203.0.113.5:1")
	done := make(chan struct{})
	start := time.Now()
	go func() { writeLoop(srv, conn, slog.Default()); close(done) }()
	conn.Send("hello")
	select {
	case <-done:
	case <-time.After(writeTimeout + 3*time.Second):
		t.Fatal("writer still blocked well past the write deadline")
	}
	if el := time.Since(start); el < writeTimeout-time.Second {
		t.Fatalf("writer gave up after %v, before the %v deadline", el, writeTimeout)
	}
	cli.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := cli.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("peer read after timeout = %v, want EOF (socket closed)", err)
	}
}

// Over real TCP: a client that never reads stalls the writer, Send reports full,
// and once the loop closes the Conn every goroutine ends within the write deadline
// (the reader reports Disconnect, Serve returns).
func TestStalledClientGoroutinesExit(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("waits for the real 10 s write deadline")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan Event, 16)
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, ln, events) }()

	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close() // never read from c

	conn := (<-events).Conn // Connect, after the 250 ms hold
	chunk := strings.Repeat("x", 1<<20)
	full := false
	for range 400 { // 400 MB offered: far more than socket buffers plus the queue
		if !conn.Send(chunk) {
			full = true
			break
		}
		time.Sleep(time.Millisecond) // let the writer take what the kernel will hold
	}
	if !full {
		t.Fatal("Send never reported a full buffer for a client that does not read")
	}
	closedAt := time.Now()
	conn.Close()
	for ev := range events {
		if ev.Kind != Disconnect {
			continue
		}
		el := time.Since(closedAt)
		if el < writeTimeout-time.Second || el > writeTimeout+3*time.Second {
			t.Fatalf("Disconnect %v after Close, want about the %v write deadline", el, writeTimeout)
		}
		break
	}
	cancel()
	select {
	case <-served:
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return: a connection goroutine leaked")
	}
}

// New clients are held up to negotiationWait for a terminal-type answer, so a
// silent one pays about that, and one that sends data at once pays nothing.
func TestNegotiationHold(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan Event, 16)
	go Serve(ctx, ln, events) //nolint:errcheck // ends on cancel

	connectIn := func(first string) time.Duration {
		start := time.Now()
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if first != "" {
			io.WriteString(c, first)
		}
		for {
			select {
			case ev := <-events:
				if ev.Kind == Connect {
					return time.Since(start)
				} // else the previous client's Disconnect
			case <-time.After(2 * time.Second):
				t.Fatal("no Connect")
			}
		}
	}
	if el := connectIn(""); el < negotiationWait-20*time.Millisecond || el > time.Second {
		t.Errorf("silent client: Connect after %v, want about %v", el, negotiationWait)
	}
	if el := connectIn("hi\n"); el > negotiationWait/2 {
		t.Errorf("client that sent data at once: Connect after %v, want no hold", el)
	}
}
