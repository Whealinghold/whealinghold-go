// Package server accepts TCP connections and turns them into events for the
// game loop. Named server, not net, so it does not shadow the standard library.
package server

import (
	"bufio"
	"compress/zlib"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
)

const (
	writeTimeout = 10 * time.Second
	maxEarlyGMCP = 16 // GMCP messages kept from before Connect
	// How long a new client may take to answer the terminal-type request before
	// we let the lib greet it with the defaults. Clients that answer (almost all
	// telnet clients) do so in milliseconds; only silent ones pay this.
	negotiationWait = 250 * time.Millisecond
	// A window resize is passed on at most this often per client.
	resizeGap = 200 * time.Millisecond
	// How long a TLS client has to finish its handshake.
	tlsHandshakeWait = 10 * time.Second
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
	return ServeMCCP(ctx, ln, events, nextID, lim, flood, false)
}

// ServeMCCP is ServeFlood with MCCP2 output compression offered to clients when
// mccp is true. The safe default (ServeFlood) is off. Compression sits inside TLS.
func ServeMCCP(ctx context.Context, ln net.Listener, events chan<- Event, nextID *atomic.Int64, lim *Limiter, flood *Flood, mccp bool) error {
	return ServeOptions(ctx, ln, events, nextID, lim, flood, Options{MCCP: mccp})
}

// Options are the optional telnet features of a listener.
type Options struct {
	MCCP bool  // offer MCCP2 output compression
	MSSP *MSSP // answer MSSP requests from this snapshot; nil means MSSP is not answered
	// Metrics, if set, counts refusals, bytes, MCCP sessions and MSSP requests.
	Metrics *metrics.Set
}

// MSSP holds the frame sent to a client that asks for MSSP. The game loop builds it
// (Set); connection goroutines only read it, so no lib code runs on them.
type MSSP struct{ frame atomic.Pointer[[]byte] }

// Set replaces the snapshot with the given variables.
func (m *MSSP) Set(vars []telnet.MSSPVar) {
	b := telnet.MSSP(vars)
	m.frame.Store(&b)
}

// ServeOptions is ServeFlood with the telnet features in opt.
func ServeOptions(ctx context.Context, ln net.Listener, events chan<- Event, nextID *atomic.Int64, lim *Limiter, flood *Flood, opt Options) error {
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
			if opt.Metrics != nil {
				opt.Metrics.PerIPRefusals.Add(1)
			}
			wg.Go(func() {
				_ = c.SetWriteDeadline(time.Now().Add(writeTimeout))
				io.WriteString(c, tooMany) //nolint:errcheck // closing anyway
				c.Close()
			})
			continue
		}
		conn := newConn(nextID.Add(1), c.RemoteAddr().String())
		conn.m = opt.Metrics
		_, conn.tls = c.(*tls.Conn)
		wg.Go(func() {
			defer lim.Release(ip)
			handleConn(ctx, c, conn, events, flood, opt)
		})
	}
}

var flooding = "flood"

// emitM is emit that counts the times the queue was full, so a lagging loop shows in the metrics.
func emitM(m *metrics.Set, ctx context.Context, events chan<- Event, ev Event) bool {
	if m != nil {
		select {
		case events <- ev:
			return true
		default:
			m.EventBlocks.Add(1)
		}
	}
	return emit(ctx, events, ev)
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
func handleConn(ctx context.Context, c net.Conn, conn *Conn, events chan<- Event, flood *Flood, opt Options) {
	log := slog.With("conn", conn.ID, "remote", conn.Remote)
	emit := func(ctx context.Context, events chan<- Event, ev Event) bool { return emitM(conn.m, ctx, events, ev) }
	if !handshake(ctx, c, conn, log) {
		return
	}

	// On shutdown, wake a Scan that is blocked on the socket.
	stop := context.AfterFunc(ctx, func() { _ = c.SetReadDeadline(time.Now()) })
	defer stop()

	defer runWriter(ctx, c, conn, log)()

	if opt.MCCP {
		conn.sendCtl(telnet.GreetingMCCP())
	} else {
		conn.sendCtl(telnet.Greeting())
	}
	// ask for the terminal type; no answer means defaults

	// Hold the Connect event until negotiation settles (or the wait ends), so the
	// lib's first output already uses the negotiated profile. The reader's
	// callbacks run on this goroutine, inside Read.
	var bk *Bucket
	if flood != nil && flood.Rate > 0 && flood.Burst > 0 {
		bk = NewBucket(*flood, time.Now())
	}
	// charge takes one token for a line or GMCP frame; false means drop it (and kick on sustained overflow).
	charge := func() bool { return chargeLine(bk, flood, conn, log) }
	connected := false
	var early []Event // GMCP sent during negotiation (often Core.Supports.Set): delivered right after Connect
	var in io.Reader = c
	if conn.m != nil {
		in = countReader{c, &conn.m.InBytes}
	}
	tr := telnet.NewReader(in, conn.sendCtl, func(caps telnet.Caps) {
		if connected {
			emit(ctx, events, Event{Kind: Terminal, Conn: conn, Caps: caps})
		}
	})
	tr.MCCP2 = opt.MCCP
	tr.OnMSSP = func() {
		if conn.m != nil {
			conn.m.MSSPRequests.Add(1)
		}
		if f := opt.MSSP; f != nil {
			if b := f.frame.Load(); b != nil {
				conn.sendCtl(*b)
			}
		}
	}
	tr.OnResize = func(w, h int) {
		conn.size.Store(uint64(w)<<32 | uint64(h)) //nolint:gosec // G115: telnet bounds w and h to 1..maxCols/maxRows
		// Coalesce: at most one Resize event waits per connection, sent after a short
		// pause with the latest size, and it pays one token. A window drag costs a few.
		if connected && !conn.resize.Swap(true) {
			if !charge() {
				conn.resize.Store(false)
				return
			}
			time.AfterFunc(resizeGap, func() {
				conn.resize.Store(false)
				w, h := conn.Size()
				emit(ctx, events, Event{Kind: Resize, Conn: conn, W: w, H: h})
			})
		}
	}
	tr.OnMCCP = func() { conn.sendCtl(telnet.MCCPStart()) } // the writer sees it and starts compressing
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
	if awaitNegotiation(ctx, c, tr) && conn.m != nil {
		conn.m.NegTimeouts.Add(1)
	}
	connected = true
	w, h := conn.Size()
	if !emit(ctx, events, Event{Kind: Connect, Conn: conn, Caps: tr.Caps(), W: w, H: h}) {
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

// handshake completes a TLS handshake here, so a failure is counted instead of looking
// like a read error. It reports false when the connection is closed and must be dropped.
func handshake(ctx context.Context, c net.Conn, conn *Conn, log *slog.Logger) bool {
	tc, ok := c.(*tls.Conn)
	if !ok {
		return true
	}
	_ = tc.SetDeadline(time.Now().Add(tlsHandshakeWait))
	if err := tc.HandshakeContext(ctx); err != nil {
		if conn.m != nil {
			conn.m.TLSFails.Add(1)
		}
		log.Info("tls handshake failed", "err", err)
		tc.Close()
		return false
	}
	_ = tc.SetDeadline(time.Time{})
	return true
}

// runWriter runs the writer goroutine. The returned func waits for it to end, and
// ends it first when the context is done and the loop may be gone.
func runWriter(ctx context.Context, c net.Conn, conn *Conn, log *slog.Logger) func() {
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		writeLoop(c, conn, log)
	}()
	return func() {
		select {
		case <-writerDone: // the loop closed conn after our Disconnect event
		case <-ctx.Done(): // the loop may be gone: end the writer ourselves
			conn.Close()
			<-writerDone
		}
	}
}

// chargeLine takes one token for a line or GMCP frame; false means drop it (and kick
// on sustained overflow). A nil bucket never drops.
func chargeLine(bk *Bucket, flood *Flood, conn *Conn, log *slog.Logger) bool {
	if bk == nil || bk.Allow(time.Now()) {
		return true
	}
	if bk.drops >= floodKick {
		log.Warn("flooding, dropping client")
		if flood.Kicks != nil {
			flood.Kicks.Add(1)
		}
		conn.why.CompareAndSwap(nil, &flooding)
		conn.Send(floodBye) // best effort: the writer flushes it before closing
		conn.Close()
	} else if bk.drops == 1 {
		conn.Send(floodNotice)
	}
	return false
}

// awaitNegotiation reads from tr until negotiation settles, data arrives, the
// stream ends, or negotiationWait passes. Anything it reads stays buffered in
// tr for the line scanner.
// It reports whether the wait ran out.
func awaitNegotiation(ctx context.Context, c net.Conn, tr *telnet.Reader) (timedOut bool) {
	_ = c.SetReadDeadline(time.Now().Add(negotiationWait))
	for !tr.Settled() && tr.Buffered() == 0 {
		if err := tr.Fill(); err != nil {
			timedOut = errors.Is(err, os.ErrDeadlineExceeded) && ctx.Err() == nil
			break // timeout, EOF or failure: the real read will see it again
		}
	}
	_ = c.SetReadDeadline(time.Time{})
	if ctx.Err() != nil { // shutdown raced with us and our reset hid its deadline
		_ = c.SetReadDeadline(time.Now())
	}
	return timedOut
}

// mccpLevel is the zlib level: a modest one, since the writer is one goroutine
// per client and text compresses well even at low levels.
const mccpLevel = 4

// zpool holds idle zlib writers (each is a few hundred KB). A writer goes back
// after Close; Reset points it at the next socket.
var zpool = sync.Pool{New: func() any {
	zw, _ := zlib.NewWriterLevel(io.Discard, mccpLevel)
	return zw
}}

// writeLoop is the writer goroutine. It ends after conn.Close (flushing what is
// queued) or on a write error. Either way it closes the socket.
//
// MCCP2: after it writes the start sequence (telnet.MCCPStart, queued by the
// reader on DO MCCP2) every later write goes through one zlib stream, flushed
// after each write so nothing is held back. The stream is finished before the
// socket closes. The zlib writer exists only from the agreement on.
func writeLoop(c net.Conn, conn *Conn, log *slog.Logger) {
	defer c.Close()
	var zw *zlib.Writer
	defer func() { // runs before c.Close
		if zw != nil {
			_ = c.SetWriteDeadline(time.Now().Add(writeTimeout))
			zw.Close()
			zw.Reset(io.Discard)
			zpool.Put(zw)
		}
	}()
	write := func(s string) bool {
		if s == "" {
			return true
		}
		_ = c.SetWriteDeadline(time.Now().Add(writeTimeout))
		var err error
		if zw != nil {
			if _, err = io.WriteString(zw, s); err == nil {
				err = zw.Flush() // Z_SYNC_FLUSH
			}
			if conn.m != nil {
				conn.m.OutZlibRaw.Add(int64(len(s)))
			}
		} else {
			var n int
			n, err = io.WriteString(c, s)
			if conn.m != nil {
				conn.m.OutPlain.Add(int64(n))
			}
		}
		if err != nil {
			log.Warn("write failed", "err", err)
			return false
		}
		return true
	}
	start := string(telnet.MCCPStart())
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
			if zw == nil && string(b) == start { // only the reader queues this, and only after DO MCCP2
				zw, _ = zpool.Get().(*zlib.Writer) // the pool only holds *zlib.Writer
				if conn.m != nil {
					conn.m.MCCPStarts.Add(1)
					zw.Reset(countWriter{c, &conn.m.OutZlib})
				} else {
					zw.Reset(c)
				}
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

// countReader and countWriter add the bytes that pass through to a counter.
type countReader struct {
	io.Reader
	n *atomic.Int64
}

func (r countReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.n.Add(int64(n))
	return n, err
}

type countWriter struct {
	io.Writer
	n *atomic.Int64
}

func (w countWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.n.Add(int64(n))
	return n, err
}
