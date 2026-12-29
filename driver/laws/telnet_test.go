package laws_test

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"

	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
)

// pieces are the building blocks of a client's byte stream, by name so a
// failure report is readable.
var pieces = map[string]string{
	"text":     "hello",
	"cr":       "\r",
	"lf":       "\n",
	"nul":      "\x00",
	"iac":      "\xff",
	"iac-iac":  "\xff\xff",
	"will-tt":  "\xff\xfb\x18",
	"wont-tt":  "\xff\xfc\x18",
	"will-x":   "\xff\xfb\x01",
	"do-x":     "\xff\xfd\x01",
	"do-gmcp":  "\xff\xfd\xc9",
	"dont":     "\xff\xfe\xc9",
	"is-name":  "\xff\xfa\x18\x00XTERM\xff\xf0",
	"is-mtts":  "\xff\xfa\x18\x00MTTS 77\xff\xf0",
	"gmcp-msg": "\xff\xfa\xc9Core.Supports.Set [\"Room 1\"]\xff\xf0",
	"sb-open":  "\xff\xfa\x18",
	"sb-iac":   "\xff\xfa\xc9a\xff\xffb\xff\xf0",
	"sb-junk":  "\xff\xfa\xc9x\xff\x01",
	"nop":      "\xff\xf1",

	"will-naws":   "\xff\xfb\x1f",
	"naws-80x24":  "\xff\xfa\x1f\x00\x50\x00\x18\xff\xf0",
	"naws-ffwide": "\xff\xfa\x1f\x00\xff\xff\x00\x18\xff\xf0",
	"naws-big":    "\xff\xfa\x1f\xff\xff\xff\xff\x00\x18\xff\xf0",
	"do-charset":  "\xff\xfd\x2a",
	"cs-accepted": "\xff\xfa\x2a\x02UTF-8\xff\xf0",
	"cs-rejected": "\xff\xfa\x2a\x03\xff\xf0",
	"cs-request":  "\xff\xfa\x2a\x01;LATIN-1;UTF-8\xff\xf0",
	"do-eor":      "\xff\xfd\x19",
	"do-mssp":     "\xff\xfd\x46",
}

func pieceNames() []string {
	names := make([]string, 0, len(pieces))
	for n := range pieces {
		names = append(names, n)
	}
	slices.Sort(names) // a stable order, so a seed repeats a run
	return names
}

// queue is a source that hands out the chunks it was given, then EOF.
type queue struct{ q [][]byte }

func (s *queue) Read(p []byte) (int, error) {
	if len(s.q) == 0 {
		return 0, io.EOF
	}
	n := copy(p, s.q[0])
	if n == len(s.q[0]) {
		s.q = s.q[1:]
	} else {
		s.q[0] = s.q[0][n:]
	}
	return n, nil
}

// outcome is everything a Reader says about a stream.
type outcome struct {
	data    []byte
	replies []byte
	gmcp    []string
	resize  [][2]int
	mssp    int
	caps    telnet.Caps
	settled bool
}

func (o outcome) String() string {
	return fmt.Sprintf("data=%q replies=%q gmcp=%q resize=%v mssp=%d caps=%+v settled=%v", o.data, o.replies, o.gmcp, o.resize, o.mssp, o.caps, o.settled)
}

// follow builds a Reader over src that records what it says into o.
func follow(src io.Reader, o *outcome) *telnet.Reader {
	r := telnet.NewReader(src, func(b []byte) { o.replies = append(o.replies, b...) }, nil)
	r.OnGMCP = func(pkg, data string) { o.gmcp = append(o.gmcp, pkg+" "+data) }
	r.OnResize = func(w, h int) { o.resize = append(o.resize, [2]int{w, h}) }
	r.OnMSSP = func() { o.mssp++ }
	return r
}

// drain moves the decoded data out of r.
func drain(r *telnet.Reader, o *outcome) {
	buf := make([]byte, 64)
	for r.Buffered() > 0 {
		n, _ := r.Read(buf)
		o.data = append(o.data, buf[:n]...)
	}
}

// TelnetSplitLaw: what a Reader makes of a stream does not depend on where the
// network happened to cut it.
type TelnetSplitLaw struct {
	src   *queue
	r     *telnet.Reader
	got   outcome
	whole []byte // everything fed so far, as one stream
}

func (l *TelnetSplitLaw) Given() error {
	l.src = &queue{}
	l.r = follow(l.src, &l.got)
	return nil
}

func (l *TelnetSplitLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("feed", lexlegis.Inputs{
			lexlegis.In("piece", gen.Choice(pieceNames())),
			lexlegis.In("cut", gen.Int(0, 6)),
		}, func(name string, cut int) {
			b := []byte(pieces[name])
			l.whole = append(l.whole, b...)
			cut = min(cut, len(b))
			for _, part := range [][]byte{b[:cut], b[cut:]} { // two reads, cut anywhere
				if len(part) > 0 {
					l.src.q = append(l.src.q, part)
					l.r.Fill() //nolint:errcheck // EOF after the queue empties is expected
				}
			}
			drain(l.r, &l.got)
		}),
	}
}

func (l *TelnetSplitLaw) Check(c *lexlegis.C) {
	l.got.caps, l.got.settled = l.r.Caps(), l.r.Settled()

	var want outcome
	r := follow(bytes.NewReader(l.whole), &want)
	for r.Fill() == nil { // the whole stream in as few reads as the buffer allows
	}
	drain(r, &want)
	want.caps, want.settled = r.Caps(), r.Settled()

	c.Verify(l.got.String() == want.String(), "split stream gave\n  %s\nwhole stream gave\n  %s", l.got, want)
	c.Verify(!strings.Contains(string(l.got.data), "\x00"), "NUL reached the data: %q", l.got.data)
}

func TestTelnetSplitLaw(t *testing.T) {
	lexlegis.Run(t, func() *TelnetSplitLaw { return &TelnetSplitLaw{} })
}
