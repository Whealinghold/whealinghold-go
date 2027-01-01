package loop_test

import (
	"context"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/loop"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

const mb = 1 << 20

// slowRT is a lib for the slow-client tests. "blast N" sends N chunks of 64 KB, "stall N" N chunks of 1 MB,
// "kick N" sends N MB then kicks with kickBye, "ping" answers pong.
type slowRT struct {
	host vm.Host
	mu   sync.Mutex
	disc map[vm.ConnID]int
}

const kickBye = "BYE-MARKER\r\n" // the renderer turns \n into \r\n

func (r *slowRT) Connect(vm.ConnID) error { return nil }
func (r *slowRT) Heartbeat() error        { return nil }
func (r *slowRT) Disconnect(id vm.ConnID) error {
	r.mu.Lock()
	r.disc[id]++
	r.mu.Unlock()
	return nil
}
func (r *slowRT) disconnects(id vm.ConnID) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.disc[id]
}
func (r *slowRT) Input(id vm.ConnID, line string) error {
	var n int
	switch {
	case line == "ping":
		r.host.Send(id, "pong\n")
	case sscan(line, "blast ", &n): // n KB-chunks of 64 KB, small so the apply stays short
		for range n {
			r.host.Send(id, strings.Repeat("x", 64<<10))
		}
	case sscan(line, "stall ", &n):
		for range n {
			r.host.Send(id, strings.Repeat("x", mb))
		}
	case sscan(line, "kick ", &n):
		for range n {
			r.host.Send(id, strings.Repeat("x", mb))
		}
		r.host.Kick(id, "BYE-MARKER\n")
	}
	return nil
}

func sscan(line, prefix string, n *int) bool {
	if !strings.HasPrefix(line, prefix) {
		return false
	}
	*n = 0
	for _, c := range line[len(prefix):] {
		*n = *n*10 + int(c-'0')
	}
	return true
}

// startSlow runs a server and loop with slowRT. stopped closes when both have returned.
func startSlow(t *testing.T) (addr string, rt *slowRT, cancel context.CancelFunc, stopped <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rt = &slowRT{disc: map[vm.ConnID]int{}}
	events := make(chan server.Event, 16)
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() { server.Serve(ctx, ln, events) })
	wg.Go(func() {
		loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour}, func(h vm.Host) (vm.Runtime, error) { rt.host = h; return rt, nil })
	})
	go func() { wg.Wait(); close(done) }()
	return ln.Addr().String(), rt, cancel, done
}

// pingOK sends ping and waits for pong; it returns how long that took.
func (c *client) pingOK(t *testing.T) time.Duration {
	t.Helper()
	start := time.Now()
	c.Write([]byte("ping\n"))
	c.expectWithin(t, "pong", 2*stallLimit) // the caller compares the wait with stallLimit
	return time.Since(start)
}

// stallLimit is the longest a healthy client may wait while another client is dropped.
const stallLimit = 5 * time.Second

func skipShort(t *testing.T) {
	t.Helper()
	t.Parallel()
	if testing.Short() {
		t.Skip("waits for the real 10 s write deadline")
	}
}

// Rule 3 of architecture.md: when conn.out fills the loop drops the client and the
// lib hears Disconnect exactly once, even though the reader goroutine reports its
// own Disconnect ten seconds later. Another client stays served the whole time.
func TestSlowClientDropped(t *testing.T) {
	skipShort(t)
	addr, rt, _, _ := startSlow(t)
	slow, other := dial(t, addr), dial(t, addr)
	slow.pingOK(t) // admitted
	other.pingOK(t)

	slow.Write([]byte("blast 3000\n")) // slow never reads again
	// The apply that fills the queue must not stall the loop for the other client.
	var worst time.Duration
	deadline := time.Now().Add(3 * time.Second)
	for rt.disconnects(1) == 0 && time.Now().Before(deadline) {
		worst = max(worst, other.pingOK(t))
		time.Sleep(20 * time.Millisecond)
	}
	if rt.disconnects(1) != 1 {
		t.Fatalf("slow client not dropped: Disconnect count %d", rt.disconnects(1))
	}
	// The fault to catch is a loop stalled for the 10 s write deadline. The bound is 5 s and
	// not 1 s because a CI runner under -race, with other packages running, took 1.7 s.
	if worst > stallLimit {
		t.Errorf("the other client waited %v for a reply while the slow one was dropped", worst)
	}
	if d := other.pingOK(t); d > stallLimit {
		t.Errorf("other client ping after the drop took %v", d)
	}

	// Let the stalled writer hit its deadline and the reader report its own
	// Disconnect: the lib must not hear of it again.
	slow.SetReadDeadline(time.Now().Add(20 * time.Second))
	if _, err := io.Copy(io.Discard, slow.Conn); err == nil {
		t.Log("slow client saw a clean EOF")
	}
	time.Sleep(300 * time.Millisecond)
	if n := rt.disconnects(1); n != 1 {
		t.Errorf("lib heard Disconnect %d times for the dropped client, want 1", n)
	}
	if n := rt.disconnects(2); n != 0 {
		t.Errorf("the other client was disconnected %d times", n)
	}
}

// A Kick to a client that reads slowly still arrives whole, last, before the close.
func TestKickFlushedToSlowReader(t *testing.T) {
	skipShort(t)
	addr, rt, _, _ := startSlow(t)
	c := dial(t, addr)
	c.pingOK(t)
	c.Write([]byte("kick 20\n"))       // 20 MB then the goodbye: more than the kernel buffers
	time.Sleep(500 * time.Millisecond) // the writer is blocked on us meanwhile
	c.SetReadDeadline(time.Now().Add(9 * time.Second))
	all, err := io.ReadAll(c.r)
	if err != nil {
		t.Fatalf("reading to the close: %v (got %d bytes)", err, len(all))
	}
	if !strings.HasSuffix(string(all), kickBye) {
		t.Fatalf("stream does not end with the kick text; tail %q", all[max(0, len(all)-40):])
	}
	if n := strings.Count(string(all), "x"); n != 20*mb {
		t.Errorf("got %d filler bytes, want %d: output was lost before the kick", n, 20*mb)
	}
	time.Sleep(200 * time.Millisecond)
	if n := rt.disconnects(1); n != 1 {
		t.Errorf("lib heard Disconnect %d times after Kick, want 1", n)
	}
}

// Shutdown must not hang on a client whose writer is stuck: it ends within the write
// deadline (10 s) plus a margin.
func TestShutdownWithStalledClient(t *testing.T) {
	skipShort(t)
	addr, rt, cancel, stopped := startSlow(t)
	slow, other := dial(t, addr), dial(t, addr)
	slow.pingOK(t)
	other.pingOK(t)
	slow.Write([]byte("stall 40\n")) // stalls the writer but stays under the queue limit
	time.Sleep(500 * time.Millisecond)
	if rt.disconnects(1) != 0 {
		t.Skip("40 MB fit in this host's socket buffers or overflowed the queue; cannot make a stall without a drop")
	}
	start := time.Now()
	cancel()
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("shutdown hung on a stalled client")
	}
	t.Logf("shutdown took %v", time.Since(start))
}
