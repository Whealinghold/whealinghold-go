// Package telnet strips telnet commands out of a client's byte stream and
// works out what the client can display. It does no I/O of its own: Reader
// wraps an io.Reader, and everything it wants to say back goes to a callback.
// See doc/driver/networking.md.
//
// It negotiates two options. TTYPE (terminal type, with the MTTS extension)
// tells us the colour level, UTF-8 and screen reader flag. GMCP carries
// structured data (JSON) beside the text, for clients that want it. A client
// that ignores us, or is not a telnet client at all, gives no Caps and the
// caller keeps its conservative defaults.
package telnet

import (
	"io"
	"strconv"
	"strings"
)

// Telnet bytes (RFC 854) and the TTYPE option (RFC 1091).
const (
	iac  = 255
	dont = 254
	do   = 253
	wont = 252
	will = 251
	sb   = 250
	se   = 240

	optECHO   = 1
	optTTYPE  = 24
	optGMCP   = 201
	ttypeIS   = 0
	ttypeSEND = 1

	maxSB    = 4096 // longest sub-negotiation we keep; longer ones are ignored
	maxNames = 8    // terminal type answers we keep
	askTTYPE = 3    // MTTS: name, terminal type, MTTS bits
)

// Colour is the colour level a client reports.
type Colour int

const (
	None Colour = iota
	ANSI16
	ANSI256
	TrueColour
)

// Caps is what negotiation learned about a client.
type Caps struct {
	Colour Colour
	UTF8   bool
	Reader bool // the client says it is used with a screen reader (MTTS bit 64)
	GMCP   bool // the client accepted GMCP
}

// Greeting is what the server sends first: it asks the client to send its
// terminal type and offers GMCP. A client that does not speak telnet will show
// these bytes as junk.
func Greeting() []byte { return []byte{iac, do, optTTYPE, iac, will, optGMCP} }

// EchoOff asks the client to stop echoing what the player types (the server
// says IAC WILL ECHO: it will do the echoing, and sends none). Use it for a
// password. EchoOn undoes it (IAC WONT ECHO). Only send them to a client that
// speaks telnet, or the player sees the bytes as junk.
func EchoOff() []byte { return []byte{iac, will, optECHO} }
func EchoOn() []byte  { return []byte{iac, wont, optECHO} }

// GMCP frames one message for the client: "Package.Name json". Any 0xFF byte
// is doubled, as telnet requires inside a sub-negotiation.
func GMCP(pkg, json string) []byte {
	out := []byte{iac, sb, optGMCP}
	for _, b := range []byte(pkg + " " + json) {
		if b == iac {
			out = append(out, iac)
		}
		out = append(out, b)
	}
	return append(out, iac, se)
}

type state int

const (
	data state = iota
	sawIAC
	sawCmd // after WILL/WONT/DO/DONT, waiting for the option byte
	inSB
	sawSBIAC
)

// Reader returns the data bytes of src with telnet commands removed. Replies
// and results go to the callbacks, which run on the goroutine calling Read.
// A Reader is not safe for concurrent use.
type Reader struct {
	src   io.Reader
	reply func([]byte)
	caps  func(Caps)

	// OnGMCP, if set, receives each GMCP message the client sends, once the
	// client has accepted GMCP. data is the raw JSON text (possibly empty).
	OnGMCP func(pkg, data string)

	// OnTelnet, if set, is called once, when the first telnet command arrives.
	// A client that never sends one is not known to speak telnet.
	OnTelnet func()
	seen     bool

	raw  [4096]byte
	buf  []byte // backing store for out
	out  []byte // decoded bytes not yet returned
	err  error  // error from src, returned (once) when out is drained
	st   state
	cmd  byte
	sb   []byte
	sbOK bool // false once the current sub-negotiation overflowed
	cr   bool // the previous data byte was CR

	ttype            bool // client accepted TTYPE
	gmcp             bool // client accepted GMCP
	done             bool // the TTYPE exchange is over: answered, or refused
	names            []string
	last             Caps
	refDont, refWont [256]bool // options already refused, so we never loop
}

// NewReader wraps src. reply receives bytes to send to the client, and caps
// receives the client's capabilities whenever they change. Either may be nil.
func NewReader(src io.Reader, reply func([]byte), caps func(Caps)) *Reader {
	return &Reader{src: src, reply: reply, caps: caps}
}

// Settled reports whether the terminal-type exchange is over, because the
// client answered fully or refused. A client that stays silent is never settled.
func (r *Reader) Settled() bool { return r.done }

// Caps returns what has been learned so far (the zero value if nothing).
func (r *Reader) Caps() Caps { return r.last }

// Fill reads from the source once and decodes it. Data is kept for Read. It
// returns after one source read even if that produced no data (for example it
// was only negotiation), which lets a caller stop waiting as soon as Settled.
func (r *Reader) Fill() error {
	n, err := r.src.Read(r.raw[:])
	if len(r.out) == 0 {
		r.out = r.buf[:0]
	}
	r.out = r.decode(r.raw[:n], r.out)
	if cap(r.out) > cap(r.buf) {
		r.buf = r.out[:0]
	}
	return err
}

// Buffered is the number of data bytes Fill has decoded that Read has not
// returned yet.
func (r *Reader) Buffered() int { return len(r.out) }

// Read implements io.Reader. It never returns 0, nil.
func (r *Reader) Read(p []byte) (int, error) {
	for len(r.out) == 0 {
		if err := r.err; err != nil {
			r.err = nil // not sticky: a read timeout is not the end of the stream
			return 0, err
		}
		r.err = r.Fill()
	}
	n := copy(p, r.out)
	r.out = r.out[n:]
	return n, nil
}

func (r *Reader) decode(in, dst []byte) []byte {
	for _, b := range in {
		switch r.st {
		case data:
			switch b {
			case iac:
				r.st = sawIAC
			case 0: // NUL is padding, except CR NUL, which is how some clients send Enter
				if r.cr {
					dst = append(dst, '\n')
				}
				r.cr = false
			default:
				dst = append(dst, b)
				r.cr = b == '\r'
			}
		case sawIAC:
			r.st = data
			switch b {
			case iac:
				dst = append(dst, iac)
			case will, wont, do, dont:
				r.cmd, r.st = b, sawCmd
			case sb:
				r.sb, r.sbOK, r.st = r.sb[:0], true, inSB
			} // anything else (NOP, GA, ...) is ignored
		case sawCmd:
			if !r.seen {
				r.seen = true
				if r.OnTelnet != nil {
					r.OnTelnet()
				}
			}
			r.negotiate(r.cmd, b)
			r.st = data
		case inSB:
			if b == iac {
				r.st = sawSBIAC
			} else {
				r.addSB(b)
			}
		case sawSBIAC:
			switch b {
			case se:
				if r.sbOK {
					r.subneg(r.sb)
				}
				r.st = data
			case iac:
				r.addSB(iac)
				r.st = inSB
			default: // malformed: abandon the sub-negotiation
				r.st = data
			}
		}
	}
	return dst
}

func (r *Reader) addSB(b byte) {
	if len(r.sb) >= maxSB {
		r.sbOK = false
		return
	}
	r.sb = append(r.sb, b)
}

func (r *Reader) say(b ...byte) {
	if r.reply != nil {
		r.reply(b)
	}
}

// negotiate answers an option command. We reply at most once per option, and
// never to WONT or DONT (ECHO is ours to offer, see EchoOff: DO and DONT ECHO are swallowed), so two confused ends cannot loop (RFC 1143).
func (r *Reader) negotiate(cmd, opt byte) {
	switch cmd {
	case will:
		switch {
		case opt == optTTYPE && !r.ttype:
			r.ttype = true
			for range askTTYPE {
				r.say(iac, sb, optTTYPE, ttypeSEND, iac, se)
			}
		case opt != optTTYPE && !r.refDont[opt]:
			r.refDont[opt] = true
			r.say(iac, dont, opt)
		}
	case wont:
		if opt == optTTYPE {
			r.done = true
		}
	case do:
		if opt == optECHO { // the client agrees to our WILL ECHO: nothing to answer, or we would undo it
			return
		}
		if opt == optGMCP { // we offered it in Greeting
			if !r.gmcp {
				r.gmcp = true
				r.last.GMCP = true
				if r.caps != nil {
					r.caps(r.last)
				}
			}
		} else if !r.refWont[opt] {
			r.refWont[opt] = true
			r.say(iac, wont, opt)
		}
	}
}

func (r *Reader) subneg(s []byte) {
	if len(s) >= 1 && s[0] == optGMCP {
		if r.gmcp && r.OnGMCP != nil {
			pkg, data, _ := strings.Cut(string(s[1:]), " ")
			if pkg != "" {
				r.OnGMCP(pkg, data)
			}
		}
		return
	}
	if !r.ttype || len(s) < 2 || s[0] != optTTYPE || s[1] != ttypeIS || len(r.names) >= maxNames {
		return
	}
	name := string(s[2:])
	again := len(r.names) > 0 && r.names[len(r.names)-1] == name // end of the client's list
	r.names = append(r.names, name)
	r.done = r.done || again || len(r.names) >= askTTYPE || strings.HasPrefix(strings.ToLower(name), "mtts ")
	c := capsOf(r.names)
	c.GMCP = r.last.GMCP
	if c != r.last {
		r.last = c
		if r.caps != nil {
			r.caps(c)
		}
	}
}

// capsOf combines everything the client has said. Each answer can only raise
// the colour level, so a vague name never undoes a precise MTTS flag.
func capsOf(names []string) Caps {
	var c Caps
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if v, ok := strings.CutPrefix(n, "mtts "); ok {
			bits, _ := strconv.Atoi(v)
			if bits&1 != 0 {
				c.Colour = max(c.Colour, ANSI16)
			}
			if bits&8 != 0 {
				c.Colour = max(c.Colour, ANSI256)
			}
			if bits&256 != 0 {
				c.Colour = max(c.Colour, TrueColour)
			}
			c.UTF8 = c.UTF8 || bits&4 != 0
			c.Reader = c.Reader || bits&64 != 0
			continue
		}
		c.Colour = max(c.Colour, colourOfName(n))
	}
	return c
}

// colourOfName guesses from a client or terminal name ("XTERM-256COLOR").
// "DUMB" and anything unknown give None.
func colourOfName(n string) Colour {
	switch {
	case strings.Contains(n, "truecolor"), strings.Contains(n, "24bit"), strings.Contains(n, "direct"):
		return TrueColour
	case strings.Contains(n, "256color"):
		return ANSI256
	}
	for _, known := range []string{"ansi", "xterm", "vt100", "vt220", "linux", "rxvt", "screen", "tmux", "mudlet", "tintin", "mushclient"} {
		if strings.Contains(n, known) {
			return ANSI16
		}
	}
	return None
}
