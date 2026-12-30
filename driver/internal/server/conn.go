package server

import (
	"net"
	"net/netip"
	"sync"
	"sync/atomic"

	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
)

// Kind says what happened on a connection.
type Kind int

const (
	Connect Kind = iota + 1
	Input        // one line from the client
	Disconnect
	Terminal // negotiation learned what the client can display
	GMCP     // a GMCP message from the client
	Resize   // the client's window size changed (NAWS); Event.W and H hold the latest
)

// Event is what connection goroutines send to the game loop.
type Event struct {
	Kind Kind
	Conn *Conn
	Line string      // only for Input
	Pkg  string      // only for GMCP: the package name, e.g. "Core.Supports.Set"
	Data string      // only for GMCP: the JSON text, possibly empty
	W, H int         // for Resize and Connect: window columns and rows, 0 if unknown
	Caps telnet.Caps // for Connect (what was negotiated before it) and Terminal (later changes)
}

// Conn is the game loop's handle on one client. It holds no socket: a writer
// goroutine drains out and writes to the socket.
//
// out is never closed. Close signals the writer through done instead, so Send
// can never panic and Close is safe to call from anywhere, any number of times.
type Conn struct {
	ID     int64
	Remote string
	m      *metrics.Set // counts bytes and MCCP sessions; nil when no metrics are wanted
	out    chan string
	ctl    chan []byte // telnet replies from the reader goroutine
	done   chan struct{}
	once   sync.Once
	telnet atomic.Bool            // the client has sent a telnet command, so it speaks telnet
	size   atomic.Uint64          // latest NAWS size: width<<32 | height, 0 if unknown
	resize atomic.Bool            // a Resize event is already scheduled for this connection
	why    atomic.Pointer[string] // why the driver itself ended the connection ("flood"), nil if it did not
	tls    bool                   // the connection came in over the TLS listener
}

// Why is the reason the driver closed the connection on its own ("flood"), or "" if it did not.
func (c *Conn) Why() string {
	if p := c.why.Load(); p != nil {
		return *p
	}
	return ""
}

// TLS reports whether the client came in over TLS.
func (c *Conn) TLS() bool { return c.tls }

// QueueLen and QueueCap are how full the client's output queue is, and its size.
func (c *Conn) QueueLen() int { return len(c.out) }
func (c *Conn) QueueCap() int { return cap(c.out) }

// Telnet reports whether the client has shown it speaks telnet (it sent at
// least one telnet command). Only then is it safe to send it protocol bytes
// such as "stop echoing". Safe to call from any goroutine.
func (c *Conn) Telnet() bool { return c.telnet.Load() }

// SetTelnet is for tests that drive the game loop with a Conn from NewConn.
func (c *Conn) SetTelnet(v bool) { c.telnet.Store(v) }

// Size is the latest window size the client reported, or 0, 0.
func (c *Conn) Size() (w, h int) { v := c.size.Load(); return int(v >> 32), int(v & 0xffffffff) }

// IP is the client's address without the port ("203.0.113.5", "::1"), in one
// canonical form (an IPv4 address in IPv6 dress is shown as IPv4, a zone is dropped).
func (c *Conn) IP() string { return peerIP(c.Remote) }

// peerIP drops the port from a "host:port" string and canonicalises the host.
// Something that is not an address is returned as it is.
func peerIP(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Unmap().WithZone("").String()
	}
	return host
}

const (
	outBuffer = 64
	ctlBuffer = 16
)

func newConn(id int64, remote string) *Conn {
	return &Conn{ID: id, Remote: remote, out: make(chan string, outBuffer), ctl: make(chan []byte, ctlBuffer), done: make(chan struct{})}
}

// Send queues s for the client without blocking. It returns false when the
// buffer is full: the client is too slow and the caller should drop it.
func (c *Conn) Send(s string) bool {
	select {
	case c.out <- s:
		return true
	default:
		return false
	}
}

// sendCtl queues telnet protocol bytes. Unlike Send, a full buffer just drops
// them: the client then keeps its defaults, which is the safe outcome.
func (c *Conn) sendCtl(b []byte) {
	select {
	case c.ctl <- b:
	default:
	}
}

// Close tells the writer to flush what is already queued, then close the
// socket. It is idempotent.
func (c *Conn) Close() { c.once.Do(func() { close(c.done) }) }

// NewConn makes a Conn with no socket behind it, for tests that drive the game
// loop directly. Read what was sent with Take.
func NewConn(id int64, remote string) *Conn { return newConn(id, remote) }

// Take returns everything queued for the client and removes it. Use it only on a
// Conn from NewConn, where no writer goroutine is draining the queue.
func (c *Conn) Take() []string {
	var out []string
	for {
		select {
		case s := <-c.out:
			out = append(out, s)
		default:
			return out
		}
	}
}
