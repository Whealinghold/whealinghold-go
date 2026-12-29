// Package server accepts TCP connections and turns them into events for the
// game loop. Named server, not net, so it does not shadow the standard library.
package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
)

const (
	writeTimeout = 10 * time.Second
	maxEarlyGMCP = 16 // GMCP messages kept from before Connect
	// How long a new client may take to answer the terminal-type request before
	// we let the lib greet it with the defaults. Clients that answer (almost all
	// telnet clients) do so in milliseconds; only silent ones pay this.
	negotiationWait = 250 * time.Millisecond
)

// TLSListener makes ln speak telnet over TLS (1.2 or newer) with cert.
func TLSListener(ln net.Listener, cert tls.Certificate) net.Listener {
	return tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
}

// Serve accepts connections on ln and sends their events to the game loop.
// It owns ln and closes it. It returns when ctx is cancelled or Accept fails,
// after every connection goroutine has exited (so queued output is flushed).
func Serve(ctx context.Context, ln net.Listener, events chan<- Event) error {
	return ServeIDs(ctx, ln, events, new(atomic.Int64))
}

// ServeIDs is Serve with a shared connection counter. Listeners that feed one
// game loop must share one, so connection ids stay unique across them.
func ServeIDs(ctx context.Context, ln net.Listener, events chan<- Event, nextID *atomic.Int64) error {
	return ServeLimited(ctx, ln, events, nextID, nil)
}

// tooMany is what a client over the per-address limit is told before it is closed.
const tooMany = "Too many connections from your address.\r\n"

// ServeLimited is ServeIDs with a per-address connection limit. Listeners that
// share one Limiter share one count. A nil limiter means no limit. A connection
// over the limit is told why and closed at once; the game loop never hears of it.
func ServeLimited(ctx context.Context, ln net.Listener, events chan<- Event, nextID *atomic.Int64, lim *Limiter) error {
	return ServeFlood(ctx, ln, events, nextID, lim, nil)
}

// ServeFlood is ServeLimited with an input rate limit per connection. Lines over the
// limit are dropped here, before the game loop sees them. The first one of a run is
// answered with a notice; a client that keeps it up is disconnected.
func ServeFlood(ctx context.Context, ln net.Listener, events chan<- Event, nextID *atomic.Int64, lim *Limiter, flood *Flood) error {
	slog.Info("listening", "addr", ln.Addr().String())

	// Our own ctx, so Accept failing also stops the connections.
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait() // deferred first, runs second: wait for connections
	defer cancel()  // runs first: tell connections to stop

	// Accept does not take a ctx, so closing the listener is how we wake it.
	go func() {
		<-ctx.Done()
		ln.Close()
	}()

	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil // shutting down, not a failure
			}
			return err
		}
		ip := peerIP(c.RemoteAddr().String())
		if !lim.Acquire(ip) {
			wg.Go(func() {
				c.SetWriteDeadline(time.Now().Add(writeTimeout))
				io.WriteString(c, tooMany) //nolint:errcheck // closing anyway
				c.Close()
			})
			continue
		}
		conn := newConn(nextID.Add(1), c.RemoteAddr().String())
		wg.Go(func() {
			defer lim.Release(ip)
			handleConn(ctx, c, conn, events, flood)
		})
	}
}

// emit sends ev to the game loop. It returns false if ctx ended first, so a
// reader never blocks forever once the loop has stopped.
func emit(ctx context.Context, events chan<- Event, ev Event) bool {
	select {
	case events <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

// handleConn is the reader goroutine. It owns reading; the writer goroutine
// owns writing and closing the socket. It returns only after the writer is done.
func handleConn(ctx context.Context, c net.Conn, conn *Conn, events chan<- Event, flood *Flood) {
	log := slog.With("conn", conn.ID, "remote", conn.Remote)

	// On shutdown, wake a Scan that is blocked on the socket.
	stop := context.AfterFunc(ctx, func() { c.SetReadDeadline(time.Now()) })
	defer stop()

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		writeLoop(c, conn, log)
	}()
	defer func() {
		select {
		case <-writerDone: // the loop closed conn after our Disconnect event
		case <-ctx.Done(): // the loop may be gone: end the writer ourselves
			conn.Close()
			<-writerDone
		}
	}()

	conn.sendCtl(telnet.Greeting()) // ask for the terminal type; no answer means defaults

	// Hold the Connect event until negotiation settles (or the wait ends), so the
	// lib's first output already uses the negotiated profile. The reader's
	// callbacks run on this goroutine, inside Read.
	var bk *Bucket
	if flood != nil && flood.Rate > 0 && flood.Burst > 0 {
		bk = NewBucket(*flood, time.Now())
	}
	// charge takes one token for a line or GMCP frame; false means drop it (and kick on sustained overflow).
	charge := func() bool {
		if bk == nil || bk.Allow(time.Now()) {
			return true
		}
		if bk.drops >= floodKick {
			log.Warn("flooding, dropping client")
			if flood.Kicks != nil {
				flood.Kicks.Add(1)
			}
			conn.Send(floodBye) // best effort: the writer flushes it before closing
			conn.Close()
		} else if bk.drops == 1 {
			conn.Send(floodNotice)
		}
		return false
	}
	connected := false
	var early []Event // GMCP sent during negotiation (often Core.Supports.Set): delivered right after Connect
	tr := telnet.NewReader(c, conn.sendCtl, func(caps telnet.Caps) {
		if connected {
			emit(ctx, events, Event{Kind: Terminal, Conn: conn, Caps: caps})
		}
	})
	tr.OnTelnet = func() { conn.telnet.Store(true) }
	tr.OnGMCP = func(pkg, data string) {
		if !charge() {
			return
		}
		ev := Event{Kind: GMCP, Conn: conn, Pkg: pkg, Data: data}
		switch {
		case connected:
			emit(ctx, events, ev)
		case len(early) < maxEarlyGMCP:
			early = append(early, ev)
		}
	}
	awaitNegotiation(ctx, c, tr)
	connected = true
	if !emit(ctx, events, Event{Kind: Connect, Conn: conn, Caps: tr.Caps()}) {
		return
	}
	for _, ev := range early {
		if !emit(ctx, events, ev) {
			return
		}
	}
	early = nil
	log.Info("connected")

	sc := bufio.NewScanner(tr) // default limit: 64 KB per line
	for sc.Scan() {
		if !charge() {
			if bk.drops >= floodKick {
				break
			}
			continue
		}
		if !emit(ctx, events, Event{Kind: Input, Conn: conn, Line: sc.Text()}) {
			return
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		log.Warn("read failed", "err", err)
	}
	log.Info("disconnected")
	emit(ctx, events, Event{Kind: Disconnect, Conn: conn})
}

// awaitNegotiation reads from tr until negotiation settles, data arrives, the
// stream ends, or negotiationWait passes. Anything it reads stays buffered in
// tr for the line scanner.
func awaitNegotiation(ctx context.Context, c net.Conn, tr *telnet.Reader) {
	c.SetReadDeadline(time.Now().Add(negotiationWait))
	for !tr.Settled() && tr.Buffered() == 0 {
		if err := tr.Fill(); err != nil {
			break // timeout, EOF or failure: the real read will see it again
		}
	}
	c.SetReadDeadline(time.Time{})
	if ctx.Err() != nil { // shutdown raced with us and our reset hid its deadline
		c.SetReadDeadline(time.Now())
	}
}

// writeLoop is the writer goroutine. It ends after conn.Close (flushing what is
// queued) or on a write error. Either way it closes the socket.
func writeLoop(c net.Conn, conn *Conn, log *slog.Logger) {
	defer c.Close()
	write := func(s string) bool {
		c.SetWriteDeadline(time.Now().Add(writeTimeout))
		if _, err := io.WriteString(c, s); err != nil {
			log.Warn("write failed", "err", err)
			return false
		}
		return true
	}
	for {
		select {
		case s := <-conn.out:
			if !write(s) {
				return
			}
		case b := <-conn.ctl:
			if !write(string(b)) {
				return
			}
		case <-conn.done:
			for { // flush what is already queued, then stop
				select {
				case s := <-conn.out:
					if !write(s) {
						return
					}
				default:
					return
				}
			}
		}
	}
}
