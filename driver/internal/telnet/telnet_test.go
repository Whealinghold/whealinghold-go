package telnet

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

type result struct {
	data    string
	replies []byte
	caps    []Caps
}

// run feeds chunks to a Reader one Read at a time and collects everything.
func run(t *testing.T, chunks ...string) result {
	t.Helper()
	var res result
	var src io.Reader = &chunked{chunks: chunks}
	r := NewReader(src, func(b []byte) { res.replies = append(res.replies, b...) }, func(c Caps) { res.caps = append(res.caps, c) })
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	res.data = string(b)
	return res
}

// chunked returns one chunk per Read, so tests can split a command anywhere.
type chunked struct{ chunks []string }

func (c *chunked) Read(p []byte) (int, error) {
	if len(c.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, c.chunks[0])
	c.chunks[0] = c.chunks[0][n:]
	if c.chunks[0] == "" {
		c.chunks = c.chunks[1:]
	}
	return n, nil
}

func TestDataPassthrough(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain", "hello\r\n", "hello\r\n"},
		{"escaped IAC", "a\xff\xffb", "a\xffb"},
		{"NUL dropped", "a\x00b", "ab"},
		{"CR NUL is Enter", "hi\r\x00", "hi\r\n"},
		{"NOP and GA ignored", "a\xff\xf1b\xff\xf9c", "abc"},
		{"command removed", "a\xff\xfb\x01b", "ab"},
		{"sub-negotiation removed", "a\xff\xfa\x1f\x00\x50\x00\x18\xff\xf0b", "ab"},
		{"IAC inside sub-negotiation", "a\xff\xfa\x63\xff\xff\xff\xf0b", "ab"},
		{"malformed sub-negotiation dropped", "a\xff\xfa\x63\xff\x01b", "ab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := run(t, tt.in).data; got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSplitAcrossReads(t *testing.T) {
	// Every possible split point of a command in the middle of text.
	in := "ab\xff\xfb\x18cd\xff\xfa\x18\x00MTTS 13\xff\xf0ef\xff\xffg"
	want := run(t, in)
	for i := 1; i < len(in); i++ {
		got := run(t, in[:i], in[i:])
		if got.data != want.data || !bytes.Equal(got.replies, want.replies) || len(got.caps) != len(want.caps) {
			t.Fatalf("split at %d: got %+v, want %+v", i, got, want)
		}
	}
	if want.data != "abcdef\xffg" {
		t.Errorf("data = %q", want.data)
	}
	// and one byte at a time
	r := NewReader(iotest.OneByteReader(bytes.NewReader([]byte(in))), nil, nil)
	if b, _ := io.ReadAll(r); string(b) != want.data {
		t.Errorf("one byte at a time: %q", b)
	}
}

func TestSmallReadBuffer(t *testing.T) {
	r := NewReader(bytes.NewReader([]byte("hello world")), nil, nil)
	var got []byte
	p := make([]byte, 2)
	for {
		n, err := r.Read(p)
		got = append(got, p[:n]...)
		if err != nil {
			break
		}
	}
	if string(got) != "hello world" {
		t.Errorf("got %q", got)
	}
}

func ttypeIS_(s string) string { return "\xff\xfa\x18\x00" + s + "\xff\xf0" }

func TestTTYPEFlow(t *testing.T) {
	res := run(t,
		"\xff\xfb\x18", // WILL TTYPE
		ttypeIS_("MUDLET"),
		ttypeIS_("XTERM-256COLOR"),
		ttypeIS_("MTTS 13"),
	)
	wantReplies := bytes.Repeat([]byte{iac, sb, optTTYPE, ttypeSEND, iac, se}, 3)
	if !bytes.Equal(res.replies, wantReplies) {
		t.Errorf("replies = %v, want three SEND requests", res.replies)
	}
	want := []Caps{
		{Colour: ANSI16},              // "MUDLET"
		{Colour: ANSI256},             // "XTERM-256COLOR"
		{Colour: ANSI256, UTF8: true}, // "MTTS 13" = ANSI + UTF-8 + 256
	}
	if len(res.caps) != len(want) {
		t.Fatalf("caps = %+v, want %+v", res.caps, want)
	}
	for i := range want {
		if res.caps[i] != want[i] {
			t.Errorf("caps[%d] = %+v, want %+v", i, res.caps[i], want[i])
		}
	}
}

func TestMTTSBits(t *testing.T) {
	tests := []struct {
		name  string
		names []string
		want  Caps
	}{
		{"nothing", nil, Caps{}},
		{"dumb", []string{"DUMB"}, Caps{}},
		{"unknown name", []string{"SomeClient"}, Caps{}},
		{"ansi bit", []string{"MTTS 1"}, Caps{Colour: ANSI16}},
		{"utf8 only", []string{"MTTS 4"}, Caps{UTF8: true}},
		{"truecolor bit", []string{"MTTS 265"}, Caps{Colour: TrueColour, UTF8: false}},
		{"screen reader", []string{"MTTS 65"}, Caps{Colour: ANSI16, Reader: true}},
		{"name truecolor", []string{"ANSI-TRUECOLOR"}, Caps{Colour: TrueColour}},
		{"vague name never lowers", []string{"MTTS 8", "ANSI"}, Caps{Colour: ANSI256}},
		{"garbage bits", []string{"MTTS banana"}, Caps{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := capsOf(tt.names); got != tt.want {
				t.Errorf("capsOf(%q) = %+v, want %+v", tt.names, got, tt.want)
			}
		})
	}
}

func TestTTYPEIgnoredUnlessAccepted(t *testing.T) {
	res := run(t, ttypeIS_("MTTS 255"))
	if len(res.caps) != 0 {
		t.Errorf("unsolicited TTYPE should be ignored, got %+v", res.caps)
	}
}

func TestClientRefusesTTYPE(t *testing.T) {
	res := run(t, "\xff\xfc\x18", "hello\n") // WONT TTYPE
	if len(res.replies) != 0 || len(res.caps) != 0 || res.data != "hello\n" {
		t.Errorf("got %+v", res)
	}
}

// A client that keeps asking for options must not make us reply forever.
func TestNoNegotiationLoops(t *testing.T) {
	var in string
	for range 1000 {
		in += "\xff\xfb\x03" + "\xff\xfd\x03" + "\xff\xfb\x18" // WILL SGA, DO SGA, WILL TTYPE
	}
	res := run(t, in)
	want := append([]byte{iac, dont, 3, iac, wont, 3}, bytes.Repeat([]byte{iac, sb, optTTYPE, ttypeSEND, iac, se}, 3)...)
	if !bytes.Equal(res.replies, want) {
		t.Errorf("got %d reply bytes, want %d: %v", len(res.replies), len(want), res.replies)
	}
}

func TestWontAndDontGetNoReply(t *testing.T) {
	if res := run(t, "\xff\xfc\x01\xff\xfe\x01"); len(res.replies) != 0 {
		t.Errorf("replied to WONT/DONT: %v", res.replies)
	}
}

func TestOversizeSubnegotiationIgnored(t *testing.T) {
	big := make([]byte, maxSB*4)
	for i := range big {
		big[i] = 'M'
	}
	res := run(t, "\xff\xfb\x18", ttypeIS_(string(big)), "ok\n")
	if len(res.caps) != 0 || res.data != "ok\n" {
		t.Errorf("got caps %+v data %q", res.caps, res.data)
	}
}

func TestTTYPEAnswersBounded(t *testing.T) {
	in := "\xff\xfb\x18"
	for range 100 {
		in += ttypeIS_("MTTS 1")
	}
	if res := run(t, in); len(res.caps) != 1 {
		t.Errorf("expected exactly one change, got %d", len(res.caps))
	}
}

func FuzzReader(f *testing.F) {
	for _, s := range []string{"", "\xff", "\xff\xfa", "\xff\xfa\x18\x00MTTS 9\xff\xf0", "a\xff\xff", "\xff\xfb\x18\xff\xfa\x18\x00\xff\xf0"} {
		f.Add(s, 1)
	}
	f.Fuzz(func(t *testing.T, s string, chunk int) {
		chunk = max(1, chunk%64)
		var chunks []string
		for len(s) > 0 {
			n := min(chunk, len(s))
			chunks = append(chunks, s[:n])
			s = s[n:]
		}
		res := run(t, chunks...)
		if len(res.replies) > 2*256*3+3*6 { // at most one DONT and one WONT per option, plus three requests
			t.Fatalf("too many reply bytes: %d", len(res.replies))
		}
	})
}

func TestSettled(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want bool
	}{
		{"silent", nil, false},
		{"refused", []string{"\xff\xfc\x18"}, true},
		{"accepted, no answer yet", []string{"\xff\xfb\x18"}, false},
		{"one answer", []string{"\xff\xfb\x18", ttypeIS_("XTERM")}, false},
		{"MTTS ends it", []string{"\xff\xfb\x18", ttypeIS_("MTTS 1")}, true},
		{"repeat ends it", []string{"\xff\xfb\x18", ttypeIS_("A"), ttypeIS_("A")}, true},
		{"three answers", []string{"\xff\xfb\x18", ttypeIS_("A"), ttypeIS_("B"), ttypeIS_("C")}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewReader(&chunked{chunks: tt.in}, nil, nil)
			io.Copy(io.Discard, r)
			if r.Settled() != tt.want {
				t.Errorf("Settled() = %v, want %v", r.Settled(), tt.want)
			}
		})
	}
}

// A read timeout must not end the stream: the next Read tries the source again.
func TestTimeoutIsNotSticky(t *testing.T) {
	src := &flaky{}
	r := NewReader(src, nil, nil)
	p := make([]byte, 8)
	if _, err := r.Read(p); !errors.Is(err, errTimeout) {
		t.Fatalf("first read: %v, want timeout", err)
	}
	if n, err := r.Read(p); err != nil || string(p[:n]) != "hi" {
		t.Fatalf("second read: %q, %v", p[:n], err)
	}
}

var errTimeout = io.ErrNoProgress

type flaky struct{ calls int }

func (f *flaky) Read(p []byte) (int, error) {
	f.calls++
	if f.calls == 1 {
		return 0, errTimeout
	}
	return copy(p, "hi"), nil
}

func TestGMCPFraming(t *testing.T) {
	got := GMCP("Room.Info", "{\"s\":\"\xff\"}")
	want := "\xff\xfa\xc9Room.Info {\"s\":\"\xff\xff\"}\xff\xf0" // 0xFF doubled
	if string(got) != want {
		t.Errorf("GMCP = %q, want %q", got, want)
	}
}

func TestGMCPReceive(t *testing.T) {
	type msg struct{ pkg, data string }
	var got []msg
	var caps []Caps
	in := "\xff\xfa\xc9Early.Msg 1\xff\xf0" + // before DO GMCP: ignored
		"\xff\xfd\xc9" + // DO GMCP
		"\xff\xfa\xc9Core.Supports.Set [\"Room 1\"]\xff\xf0" +
		"\xff\xfa\xc9Core.Ping\xff\xf0" + // no data
		"\xff\xfa\xc9 oops\xff\xf0" + // no package name
		"\xff\xfd\xc9" // a repeat changes nothing
	r := NewReader(&chunked{chunks: []string{in}}, nil, func(c Caps) { caps = append(caps, c) })
	r.OnGMCP = func(p, d string) { got = append(got, msg{p, d}) }
	io.Copy(io.Discard, r)
	want := []msg{{"Core.Supports.Set", `["Room 1"]`}, {"Core.Ping", ""}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("messages = %v, want %v", got, want)
	}
	if len(caps) != 1 || !caps[0].GMCP || !r.Caps().GMCP {
		t.Errorf("caps = %v, want one change with GMCP", caps)
	}
}

func TestEchoBytes(t *testing.T) {
	if got := string(EchoOff()); got != "\xff\xfb\x01" {
		t.Errorf("EchoOff = %q, want IAC WILL ECHO", got)
	}
	if got := string(EchoOn()); got != "\xff\xfc\x01" {
		t.Errorf("EchoOn = %q, want IAC WONT ECHO", got)
	}
}

func TestEchoAnswersSwallowed(t *testing.T) {
	// The client's DO ECHO or DONT ECHO must leave no data and draw no reply:
	// a WONT ECHO back would switch echo on again.
	for _, in := range []string{"\xff\xfd\x01", "\xff\xfe\x01", "\xff\xfd\x01\xff\xfe\x01"} {
		res := run(t, "pa", in, "ss\r\n")
		if res.data != "pass\r\n" {
			t.Errorf("%q: data = %q, want %q", in, res.data, "pass\r\n")
		}
		if len(res.replies) != 0 {
			t.Errorf("%q: replies = %q, want none", in, res.replies)
		}
	}
	// Split across reads at every byte.
	res := run(t, "\xff", "\xfd", "\x01", "x\n")
	if res.data != "x\n" || len(res.replies) != 0 {
		t.Errorf("split: data = %q, replies = %q", res.data, res.replies)
	}
}

func TestOnTelnet(t *testing.T) {
	count := func(chunks ...string) int {
		n := 0
		r := NewReader(&chunked{chunks: chunks}, nil, nil)
		r.OnTelnet = func() { n++ }
		io.ReadAll(r)
		return n
	}
	if n := count("plain text\r\n"); n != 0 {
		t.Errorf("plain text called OnTelnet %d times", n)
	}
	if n := count("a\xff\xfd\x01b\xff\xfb\x18"); n != 1 {
		t.Errorf("commands called OnTelnet %d times, want 1", n)
	}
}

// runWith is run with the reader exposed so callbacks can be set.
func runWith(set func(*Reader), chunks ...string) result {
	var res result
	r := NewReader(&chunked{chunks: chunks}, func(b []byte) { res.replies = append(res.replies, b...) }, func(c Caps) { res.caps = append(res.caps, c) })
	set(r)
	b, _ := io.ReadAll(r)
	res.data = string(b)
	return res
}

func TestGreetingOffers(t *testing.T) {
	want := "\xff\xfd\x18\xff\xfb\xc9\xff\xfd\x1f\xff\xfb\x2a\xff\xfb\x19\xff\xfb\x46"
	if got := string(Greeting()); got != want {
		t.Errorf("Greeting = %q, want %q", got, want)
	}
}

func TestNAWS(t *testing.T) {
	var sizes [][2]int
	set := func(r *Reader) { r.OnResize = func(w, h int) { sizes = append(sizes, [2]int{w, h}) } }
	size := func(w, h string) string { return "\xff\xfa\x1f" + w + h + "\xff\xf0" }
	res := runWith(set,
		size("\x00\x50", "\x00\x18"), // before WILL NAWS: ignored
		"\xff\xfb\x1f",
		size("\x00\x50", "\x00\x18"),               // 80x24
		size("\x00\x50", "\x00\x18"),               // unchanged
		size("\xff\xff\xff\xff", "\x00\x18"),       // doubled 0xFF bytes: 65535 columns, too big
		size("\x00\x00", "\x00\x18"),               // zero
		size("\x00\xff\xff", "\x00\x18"),           // doubled 0xFF in the width: 255x24
		size("\x00\x78", "\x01\xf5"),               // 501 rows, too many
		"\xff\xfa\x1f\x00\x64\x00", "\x32\xff\xf0", // 100x50 split across reads
		"\xff\xfa\x1f\x00\x64\xff\xf0", // short
	)
	want := [][2]int{{80, 24}, {255, 24}, {100, 50}}
	if len(sizes) != len(want) || sizes[0] != want[0] || sizes[1] != want[1] || sizes[2] != want[2] {
		t.Errorf("sizes = %v, want %v", sizes, want)
	}
	if len(res.replies) != 0 || res.data != "" {
		t.Errorf("replies %q data %q", res.replies, res.data)
	}
}

func TestCharset(t *testing.T) {
	req := "\xff\xfa\x2a\x01;UTF-8\xff\xf0"
	cases := []struct {
		name, in, reply string
		utf8            bool
	}{
		{"we ask, client accepts", "\xff\xfd\x2a\xff\xfa\x2a\x02UTF-8\xff\xf0", req, true},
		{"client rejects", "\xff\xfd\x2a\xff\xfa\x2a\x03\xff\xf0", req, false},
		{"accepted without our request", "\xff\xfa\x2a\x02UTF-8\xff\xf0", "", false},
		{"client requests utf-8", "\xff\xfd\x2a\xff\xfa\x2a\x01 LATIN-1 utf-8\xff\xf0", req + "\xff\xfa\x2a\x02UTF-8\xff\xf0", true},
		{"client requests other", "\xff\xfd\x2a\xff\xfa\x2a\x01;ISO-8859-1\xff\xf0", req + "\xff\xfa\x2a\x03\xff\xf0", false},
		{"ttable skipped", "\xff\xfd\x2a\xff\xfa\x2a\x01[TTABLE]\x01;UTF-8\xff\xf0", req + "\xff\xfa\x2a\x02UTF-8\xff\xf0", true},
		{"refused offer", "\xff\xfe\x2a", "", false},
	}
	for _, c := range cases {
		res := run(t, c.in)
		if string(res.replies) != c.reply {
			t.Errorf("%s: replies %q, want %q", c.name, res.replies, c.reply)
		}
		got := len(res.caps) > 0 && res.caps[len(res.caps)-1].UTF8
		if got != c.utf8 {
			t.Errorf("%s: UTF8 = %v, want %v", c.name, got, c.utf8)
		}
	}
	// A charset answer never lowers what MTTS said.
	res := run(t, "\xff\xfb\x18", ttypeIS_("MTTS 4"), "\xff\xfd\x2a\xff\xfa\x2a\x03\xff\xf0")
	if c := res.caps[len(res.caps)-1]; !c.UTF8 {
		t.Errorf("UTF8 lowered: %+v", c)
	}
	// Requests are answered a bounded number of times.
	res = run(t, "\xff\xfd\x2a"+strings.Repeat("\xff\xfa\x2a\x01;X\xff\xf0", 100))
	if n := strings.Count(string(res.replies), "\xff\xfa\x2a\x03"); n != maxCSReplies {
		t.Errorf("answered %d requests, want %d", n, maxCSReplies)
	}
}

func TestEOR(t *testing.T) {
	res := run(t, "\xff\xfd\x19\xff\xfd\x19")
	if len(res.replies) != 0 || len(res.caps) != 1 || !res.caps[0].EOR {
		t.Errorf("replies %q caps %+v", res.replies, res.caps)
	}
	if res := run(t, "\xff\xfe\x19"); len(res.caps) != 0 || len(res.replies) != 0 {
		t.Errorf("DONT EOR: %+v", res)
	}
	if string(PromptEOR()) != "\xff\xef" || string(PromptGA()) != "\xff\xf9" {
		t.Errorf("prompt bytes %q %q", PromptEOR(), PromptGA())
	}
}

func TestMSSPOffer(t *testing.T) {
	n := 0
	res := runWith(func(r *Reader) { r.OnMSSP = func() { n++ } }, "\xff\xfd\x46\xff\xfd\x46", "\xff\xfe\x46")
	if n != 1 || len(res.replies) != 0 {
		t.Errorf("OnMSSP %d times, replies %q", n, res.replies)
	}
}

func TestMSSPFraming(t *testing.T) {
	got := MSSP([]MSSPVar{{"NAME", "Wheal"}, {"BAD\x01\x02\xff\x00", "a\x01b\x02c\xffd\x00e"}, {"", "x"}})
	want := "\xff\xfa\x46\x01NAME\x02Wheal\x01BAD\x02abcde\xff\xf0"
	if string(got) != want {
		t.Errorf("MSSP = %q, want %q", got, want)
	}
	big := MSSP([]MSSPVar{{"A", strings.Repeat("x", 5000)}, {"B", "ok"}})
	if string(big) != "\xff\xfa\x46\x01B\x02ok\xff\xf0" {
		t.Errorf("oversize var: %q", big)
	}
	many := make([]MSSPVar, 1000)
	for i := range many {
		many[i] = MSSPVar{"K", strings.Repeat("v", 100)}
	}
	if n := len(MSSP(many)); n > maxMSSP+2 {
		t.Errorf("block is %d bytes", n)
	}
}

func TestOptionsRefusedOnceAreNotAskedAgain(t *testing.T) {
	// WONT/DONT for what we offered draws no reply, however often it comes.
	res := run(t, strings.Repeat("\xff\xfc\x1f\xff\xfe\x2a\xff\xfe\x19\xff\xfe\x46\xff\xfe\xc9", 50))
	if len(res.replies) != 0 || len(res.caps) != 0 {
		t.Errorf("replies %q caps %+v", res.replies, res.caps)
	}
}

func TestMCCP2Offer(t *testing.T) {
	if got := string(GreetingMCCP()); got != string(Greeting())+"\xff\xfb\x56" {
		t.Errorf("GreetingMCCP = %q", got)
	}
	n := 0
	on := func(r *Reader) { r.MCCP2, r.OnMCCP = true, func() { n++ } }
	res := runWith(on, "\xff\xfd\x56\xff\xfd\x56", "\xff\xfe\x56\xff\xfd\x56")
	if n != 1 || len(res.replies) != 0 {
		t.Errorf("offered: OnMCCP %d times, replies %q", n, res.replies)
	}
	n = 0
	res = runWith(func(r *Reader) { r.OnMCCP = func() { n++ } }, "\xff\xfd\x56\xff\xfd\x56")
	if n != 0 || string(res.replies) != "\xff\xfc\x56" {
		t.Errorf("not offered: OnMCCP %d times, replies %q (want one WONT)", n, res.replies)
	}
}
