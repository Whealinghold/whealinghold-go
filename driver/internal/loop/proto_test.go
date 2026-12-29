package loop_test

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/loop"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

const protoLib = `
local M = {}
function M:connect(id) send(id, "size " .. get_option(id, "width") .. "x" .. get_option(id, "height") .. "\n") end
function M:disconnect(id) end
function M:heartbeat() end
function M:resize(id, w, h) send(id, "resized " .. w .. "x" .. h .. "\n") end
function M:input(id, line)
  if line == "prompt" then prompt(id, "HP> ")
  elseif line == "info" then send(id, "utf8=" .. get_option(id, "utf8") .. "\n")
  else send(id, line .. "\n") end
end
function M:mssp()
  local t = { NAME = "Impostor", Name = "also", GAME = "tiny\1mud\255", PLAYERS = "999" }
  for i = 1, 200 do t["X" .. i] = string.rep("v", 300) end
  return t
end
return M
`

// protoServer runs the real server and loop over the luart runtime and a temp lib.
func protoServer(t *testing.T, mccp bool) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "master.lua"), []byte(protoLib), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 64)
	mssp := new(server.MSSP)
	go server.ServeOptions(ctx, ln, events, new(atomic.Int64), nil, nil, server.Options{MCCP: mccp, MSSP: mssp}) //nolint:errcheck
	go loop.Run(ctx, events, loop.Config{                                                                        //nolint:errcheck
		Heartbeat: time.Hour, MSSP: mssp,
		MSSPVars: []telnet.MSSPVar{{Name: "NAME", Value: "Test\x01MUD"}, {Name: "WEBSITE", Value: "https://mud.test"}},
	}, luart.Factory(luart.Config{LibDir: dir}))
	// The snapshot exists once the loop runs; a client that asks earlier gets no reply.
	p, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	readUntil(t, p, bufio.NewReader(p), "size 0x0\r\n")
	return ln.Addr().String()
}

// readUntil reads from r until the output ends with want, and returns everything read.
func readUntil(t *testing.T, c net.Conn, r io.Reader, want string) string {
	t.Helper()
	var got []byte
	b := make([]byte, 1)
	for !bytes.HasSuffix(got, []byte(want)) {
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		if _, err := io.ReadFull(r, b); err != nil {
			t.Fatalf("waiting for %q, got %q: %v", want, got, err)
		}
		got = append(got, b[0])
	}
	return string(got)
}

func naws(w, h int) string {
	return string([]byte{255, 250, 31, byte(w >> 8), byte(w), byte(h >> 8), byte(h), 255, 240})
}

func TestProtocolsEndToEnd(t *testing.T) {
	addr := protoServer(t, true)
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	r := bufio.NewReader(c)

	readUntil(t, c, r, string(telnet.GreetingMCCP()))
	c.Write([]byte("\xff\xfb\x1f" + naws(100, 30) + "\xff\xfd\x19\xff\xfd\x2a")) // WILL NAWS, size, DO EOR, DO CHARSET
	req := "\xff\xfa\x2a\x01;UTF-8\xff\xf0"
	readUntil(t, c, r, req)
	c.Write([]byte("\xff\xfa\x2a\x02UTF-8\xff\xf0\xff\xfd\x46")) // ACCEPTED UTF-8, DO MSSP

	// MSSP: the driver's keys win, control bytes are gone, the block is bounded.
	got := readUntil(t, c, r, "\xff\xf0")
	for got != "" && !strings.Contains(got, "\xff\xfa\x46") {
		got += readUntil(t, c, r, "\xff\xf0")
	}
	frame := got[strings.Index(got, "\xff\xfa\x46"):]
	for _, want := range []string{"\x01NAME\x02TestMUD", "\x01WEBSITE\x02https://mud.test", "\x01PLAYERS\x02", "\x01UPTIME\x02", "\x01GAME\x02tinymud"} {
		if !strings.Contains(frame, want) {
			t.Errorf("MSSP frame lacks %q: %q", want, frame[:min(len(frame), 300)])
		}
	}
	if strings.Contains(frame, "Impostor") || strings.Contains(frame, "also") || strings.Contains(frame, "999") || len(frame) > 4100 || strings.Count(frame, "\xff") != 2 {
		t.Errorf("MSSP frame not sanitized or bounded (%d bytes)", len(frame))
	}

	// The lib sees the size from before Connect; prompt carries IAC EOR; send does not.
	readUntil(t, c, r, "size 100x30\r\n")
	c.Write([]byte("info\nprompt\nplain\n"))
	readUntil(t, c, r, "utf8=on\r\n")
	if got := readUntil(t, c, r, "\xff\xef"); got != "HP> \xff\xef" {
		t.Errorf("prompt = %q", got)
	}
	if got := readUntil(t, c, r, "\n"); got != "plain\r\n" {
		t.Errorf("send after a prompt = %q", got)
	}

	// A resize reaches the lib's resize apply and get_option.
	c.Write([]byte(naws(120, 40)))
	readUntil(t, c, r, "resized 120x40\r\n")

	// Compression, end to end: after the start sequence everything is one zlib stream.
	c.Write([]byte("\xff\xfd\x56"))
	readUntil(t, c, r, string(telnet.MCCPStart()))
	c.Write([]byte("prompt\nhello\n"))
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	zr, err := zlib.NewReader(r) // the header comes with the first compressed output
	if err != nil {
		t.Fatal(err)
	}
	readUntil(t, c, zr, "HP> \xff\xef")
	readUntil(t, c, zr, "hello\r\n")
	c.Write([]byte(naws(90, 20)))
	readUntil(t, c, zr, "resized 90x20\r\n")
}

// A window drag makes many NAWS reports; the lib hears a few, ending with the last.
func TestResizeCoalesced(t *testing.T) {
	addr := protoServer(t, false)
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	r := bufio.NewReader(c)
	readUntil(t, c, r, string(telnet.Greeting()))
	c.Write([]byte("\xff\xfb\x1f"))
	readUntil(t, c, r, "size 0x0\r\n")
	var drag strings.Builder
	for w := 51; w <= 150; w++ {
		drag.WriteString(naws(w, 30))
	}
	c.Write([]byte(drag.String()))
	got := readUntil(t, c, r, "resized 150x30\r\n")
	if n := strings.Count(got, "resized"); n > 5 {
		t.Errorf("%d resize applies for a 100 step drag", n)
	}
}

// A raw socket (no telnet commands) gets plain text from prompt: no marker.
func TestPromptRawSocket(t *testing.T) {
	addr := protoServer(t, false)
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	r := bufio.NewReader(c)
	readUntil(t, c, r, string(telnet.Greeting()))
	c.Write([]byte("prompt\nplain\n"))
	if got := readUntil(t, c, r, "plain\r\n"); !strings.HasSuffix(got, "HP> plain\r\n") || strings.Contains(got[strings.Index(got, "size"):], "\xff") {
		t.Errorf("raw socket got %q", got)
	}
}
