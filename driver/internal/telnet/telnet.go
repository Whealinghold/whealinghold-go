// Package telnet strips telnet commands out of a client's byte stream and
// works out what the client can display. It does no I/O of its own: Reader
// wraps an io.Reader, and everything it wants to say back goes to a callback.
// See doc/driver/networking.md.
//
// It negotiates these options. TTYPE (terminal type, with the MTTS extension)
// tells us the colour level, UTF-8 and screen reader flag. GMCP carries
// structured data (JSON) beside the text. NAWS reports the window size,
// CHARSET can raise UTF-8, EOR marks the end of a prompt, and MSSP lets the
// owner publish server facts. Each option is answered at most once. A client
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

	optECHO    = 1
	optTTYPE   = 24
	optEOR     = 25
	optNAWS    = 31
	optCHARSET = 42
	optMSSP    = 70
	optMCCP2   = 86
	optGMCP    = 201
	eor        = 239
	ga         = 249
	ttypeIS    = 0
	ttypeSEND  = 1

	maxSB        = 4096 // longest sub-negotiation we keep; longer ones are ignored
	maxCols      = 1000 // NAWS sizes outside 1..max are ignored
	maxRows      = 500
	maxMSSP      = 4096 // longest MSSP block we build
	maxCSReplies = 8    // CHARSET REQUESTs we answer

	csREQUEST  = 1
	csACCEPTED = 2
	csREJECTED = 3
	msspVAR    = 1
	msspVAL    = 2

	maxNames = 8 // terminal type answers we keep
	askTTYPE = 3 // MTTS: name, terminal type, MTTS bits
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
	EOR    bool // the client agreed to prompts ended by IAC EOR (RFC 885)
}

// Greeting is what the server sends first: it asks for the terminal type and
// the window size, and offers GMCP, CHARSET, EOR and MSSP. A client that does
// not speak telnet will show these bytes as junk.
func Greeting() []byte {
	return []byte{iac, do, optTTYPE, iac, will, optGMCP, iac, do, optNAWS,
		iac, will, optCHARSET, iac, will, optEOR, iac, will, optMSSP}
}

// GreetingMCCP is Greeting plus the offer of MCCP2 (IAC WILL MCCP2). Use it
// only when compression is enabled, and set Reader.MCCP2 to match.
func GreetingMCCP() []byte { return append(Greeting(), iac, will, optMCCP2) }

// MCCPStart is the sub-negotiation that ends the plain stream: every byte the
// server sends after it is one zlib stream (the client's DO MCCP2 allows it).
func MCCPStart() []byte { return []byte{iac, sb, optMCCP2, iac, se} }

// PromptEOR ends a prompt for a client that sent DO EOR (Caps.EOR). PromptGA is
// the fallback for the others. We never offer SUPPRESS-GO-AHEAD.
func PromptEOR() []byte { return []byte{iac, eor} }
func PromptGA() []byte  { return []byte{iac, ga} }

// MSSPVar is one MSSP name and value.
type MSSPVar struct{ Name, Value string }

// MSSP frames the variables as one sub-negotiation. The bytes 0x00, 0x01, 0x02
// and invalid UTF-8 (which includes a raw 0xFF) are removed from names and
// values (they are MSSP's own markers or would need escaping). A variable that would take the block past 4096 bytes
// is left out.
func MSSP(vars []MSSPVar) []byte {
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == 0 || r == msspVAR || r == msspVAL || r == 0xFFFD {
				return -1
			}
			return r
		}, s)
	}
	out := []byte{iac, sb, optMSSP}
	for _, v := range vars {
		n, val := clean(v.Name), clean(v.Value)
		if n == "" || len(out)+len(n)+len(val)+4 > maxMSSP {
			continue
		}
		out = append(out, msspVAR)
		out = append(out, n...)
		out = append(out, msspVAL)
		out = append(out, val...)
	}
	return append(out, iac, se)
}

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

	// OnResize, if set, receives the window size (columns, rows) when a client
	// that accepted NAWS reports one that differs from the last.
	OnResize func(w, h int)

	// OnMSSP, if set, is called once when the client asks for MSSP; the owner
	// replies with MSSP().
	OnMSSP func()

	// MCCP2 says we offered MCCP2. Only then does DO MCCP2 call OnMCCP, once.
	// DONT MCCP2 is ignored: nothing is sent, and the stream is not ended.
	MCCP2  bool
	OnMCCP func()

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

	acc              [256]bool // options the client accepted (handled once)
	ttype            bool      // client accepted TTYPE
	gmcp             bool      // client accepted GMCP
	naws             bool      // client accepted NAWS
	charset          bool      // client accepted CHARSET
	csAsked          bool      // we sent a CHARSET REQUEST
	csReplies        int
	w, h             int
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

// The options we offer, by who speaks first. willOpt is for options we asked
// for with DO (the client answers WILL); doOpt is for options we offered with
// WILL (the client answers DO). The handler runs the first time only.
var (
	willOpt = map[byte]func(*Reader){optTTYPE: (*Reader).onTTYPE, optNAWS: func(r *Reader) { r.naws = true }}
	doOpt   = map[byte]func(*Reader){
		optGMCP:    func(r *Reader) { r.gmcp = true; r.set(func(c *Caps) { c.GMCP = true }) },
		optEOR:     func(r *Reader) { r.set(func(c *Caps) { c.EOR = true }) },
		optMSSP:    func(r *Reader) { r.mssp() },
		optCHARSET: (*Reader).onCharset,
	}
)

func (r *Reader) onTTYPE() {
	r.ttype = true
	for range askTTYPE {
		r.say(iac, sb, optTTYPE, ttypeSEND, iac, se)
	}
}

func (r *Reader) onCharset() {
	r.charset, r.csAsked = true, true
	r.say(append(append([]byte{iac, sb, optCHARSET, csREQUEST, ';'}, "UTF-8"...), iac, se)...)
}

func (r *Reader) mssp() {
	if r.OnMSSP != nil {
		r.OnMSSP()
	}
}

// set changes the caps and tells the owner if anything changed.
func (r *Reader) set(f func(*Caps)) {
	c := r.last
	f(&c)
	if c != r.last {
		r.last = c
		if r.caps != nil {
			r.caps(c)
		}
	}
}

// negotiate answers an option command. We reply at most once per option, and
// never to WONT or DONT (ECHO is ours to offer, see EchoOff: DO and DONT ECHO
// are swallowed), so two confused ends cannot loop (RFC 1143).
func (r *Reader) negotiate(cmd, opt byte) {
	switch cmd {
	case will:
		if h := willOpt[opt]; h != nil {
			if !r.acc[opt] {
				r.acc[opt] = true
				h(r)
			}
		} else if !r.refDont[opt] {
			r.refDont[opt] = true
			r.say(iac, dont, opt)
		}
	case wont:
		if opt == optTTYPE {
			r.done = true
		}
	case do:
		if opt == optMCCP2 && r.MCCP2 {
			if !r.acc[opt] {
				r.acc[opt] = true
				if r.OnMCCP != nil {
					r.OnMCCP()
				}
			}
			return
		}
		if opt == optECHO { // the client agrees to our WILL ECHO: nothing to answer, or we would undo it
			return
		}
		if h := doOpt[opt]; h != nil {
			if !r.acc[opt] {
				r.acc[opt] = true
				h(r)
			}
		} else if !r.refWont[opt] {
			r.refWont[opt] = true
			r.say(iac, wont, opt)
		}
	}
}

func (r *Reader) subneg(s []byte) {
	if len(s) == 0 {
		return
	}
	switch s[0] {
	case optGMCP:
		if r.gmcp && r.OnGMCP != nil {
			pkg, data, _ := strings.Cut(string(s[1:]), " ")
			if pkg != "" {
				r.OnGMCP(pkg, data)
			}
		}
	case optNAWS: // width, height: 16 bits each, IAC already undoubled
		if r.naws && len(s) == 5 {
			w, h := int(s[1])<<8|int(s[2]), int(s[3])<<8|int(s[4])
			if w >= 1 && w <= maxCols && h >= 1 && h <= maxRows && (w != r.w || h != r.h) {
				r.w, r.h = w, h
				if r.OnResize != nil {
					r.OnResize(w, h)
				}
			}
		}
	case optCHARSET:
		r.subCharset(s[1:])
	case optTTYPE:
		r.subTTYPE(s)
	}
}

// subCharset handles RFC 2066: our REQUEST was answered, or the client makes one.
func (r *Reader) subCharset(s []byte) {
	if !r.charset || len(s) == 0 {
		return
	}
	switch s[0] {
	case csACCEPTED:
		if r.csAsked && strings.EqualFold(string(s[1:]), "UTF-8") {
			r.set(func(c *Caps) { c.UTF8 = true })
		}
	case csREQUEST:
		if r.csReplies >= maxCSReplies {
			return
		}
		r.csReplies++
		list := s[1:]
		if t, ok := strings.CutPrefix(string(list), "[TTABLE]"); ok { // we have no translation tables: skip the version byte
			list = []byte(t)
			if len(list) > 0 {
				list = list[1:]
			}
		}
		if len(list) > 0 {
			for _, name := range strings.Split(string(list[1:]), string(list[:1])) {
				if strings.EqualFold(name, "UTF-8") {
					r.say(append(append([]byte{iac, sb, optCHARSET, csACCEPTED}, "UTF-8"...), iac, se)...)
					r.set(func(c *Caps) { c.UTF8 = true })
					return
				}
			}
		}
		r.say(iac, sb, optCHARSET, csREJECTED, iac, se)
	}
}

func (r *Reader) subTTYPE(s []byte) {
	if !r.ttype || len(s) < 2 || s[1] != ttypeIS || len(r.names) >= maxNames {
		return
	}
	name := string(s[2:])
	again := len(r.names) > 0 && r.names[len(r.names)-1] == name // end of the client's list
	r.names = append(r.names, name)
	r.done = r.done || again || len(r.names) >= askTTYPE || strings.HasPrefix(strings.ToLower(name), "mtts ")
	n := capsOf(r.names)
	r.set(func(c *Caps) { c.Colour, c.Reader, c.UTF8 = n.Colour, n.Reader, c.UTF8 || n.UTF8 })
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
