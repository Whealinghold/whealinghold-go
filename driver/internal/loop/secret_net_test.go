package loop_test

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/loop"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// accountRuntime has two commands: "kick" kicks the sender; "secret" asks for a
// hidden line and then reports its length.
type accountRuntime struct{ h vm.Host }

func (accountRuntime) Connect(vm.ConnID) error    { return nil }
func (accountRuntime) Disconnect(vm.ConnID) error { return nil }
func (accountRuntime) Heartbeat() error           { return nil }
func (r accountRuntime) Input(id vm.ConnID, line string) error {
	switch line {
	case "kick":
		r.h.Kick(id, "Goodbye.\n")
	case "secret":
		_, err := r.h.ReadSecret(id, "Password: ", func(s string) error {
			r.h.Send(id, "got "+string(rune('0'+len(s)))+"\n")
			return nil
		})
		return err
	default:
		r.h.Send(id, "input "+line+"\n")
	}
	return nil
}

func startAccounts(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 16)
	go server.Serve(ctx, ln, events)                                                                                                   //nolint:errcheck
	go loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour}, func(h vm.Host) (vm.Runtime, error) { return accountRuntime{h}, nil }) //nolint:errcheck
	return ln.Addr().String()
}

func TestKickDeliversTextThenCloses(t *testing.T) {
	c := dial(t, startAccounts(t))
	c.greeting(t)
	c.Write([]byte("kick\n"))
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	rest, err := io.ReadAll(c.r) // EOF means the server closed after flushing
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rest), "Goodbye.") {
		t.Errorf("got %q, want the kick text before the close", rest)
	}
}

func TestReadSecretOverTelnet(t *testing.T) {
	c := dial(t, startAccounts(t))
	c.greeting(t)
	c.Write([]byte("\xff\xfb\x18")) // WILL TTYPE: this client speaks telnet
	c.Write([]byte("secret\n"))
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	var got strings.Builder
	read := func(until string) {
		t.Helper()
		for !strings.Contains(got.String(), until) {
			b, err := c.r.ReadByte()
			if err != nil {
				t.Fatalf("waiting for %q, have %q: %v", until, got.String(), err)
			}
			got.WriteByte(b)
		}
	}
	read("Password: ")
	read("\xff\xfb\x01")                // IAC WILL ECHO; TTYPE requests may sit in between
	c.Write([]byte("\xff\xfd\x01hi\n")) // DO ECHO, then the password
	read("got 2")
	c.Write([]byte("look\n"))
	read("input look")
	out := got.String()
	if strings.Count(out, "\xff\xfc\x01") != 1 || strings.Index(out, "\xff\xfc\x01") > strings.Index(out, "got 2") {
		t.Errorf("want exactly one IAC WONT ECHO, before the reply: %q", out)
	}
	if strings.Contains(out, "hi\r\n") && strings.Contains(out, "input hi") {
		t.Errorf("the secret came back as input: %q", out)
	}
}

func TestReadSecretPlainSocketGetsNoTelnetBytes(t *testing.T) {
	c := dial(t, startAccounts(t))
	c.greeting(t)
	c.Write([]byte("secret\nhi\n"))
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	for _, want := range []string{"Password: \r\n", "got 2\r\n"} { // prompt, our newline, reply
		line, err := c.r.ReadString('\n')
		if err != nil || line != want {
			t.Fatalf("line %q, %v, want %q: no telnet bytes for a client that never negotiated", line, err, want)
		}
	}
}
