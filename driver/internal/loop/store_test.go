package loop_test

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/loop"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// storeRuntime: "save K V" saves V under K, "load K" reads it back and says it,
// from the apply the driver runs when the read finishes.
type storeRuntime struct{ optRuntime }

func (s storeRuntime) Input(id vm.ConnID, line string) error {
	f := strings.Fields(line)
	switch {
	case len(f) == 3 && f[0] == "save":
		if err := s.host.Save(f[1], []byte(f[2])); err != nil {
			s.host.Send(id, "error: "+err.Error()+"\n")
		}
	case len(f) == 2 && f[0] == "list":
		err := s.host.List(f[1], func(keys []string, err error) error {
			s.host.Send(id, "keys "+strings.Join(keys, ",")+"\n")
			return nil
		})
		if err != nil {
			s.host.Send(id, "error: "+err.Error()+"\n")
		}
	case len(f) == 2 && f[0] == "load":
		err := s.host.Load(f[1], func(data []byte, found bool, err error) error {
			s.host.Send(id, "loaded "+string(data)+" found="+map[bool]string{true: "yes", false: "no"}[found]+"\n")
			return nil
		})
		if err != nil {
			s.host.Send(id, "error: "+err.Error()+"\n")
		}
	}
	return nil
}

func startStore(t *testing.T, w *store.Worker) (*client, context.CancelFunc, chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 16)
	go server.Serve(ctx, ln, events) //nolint:errcheck
	done := make(chan struct{})
	go func() {
		loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour, Store: w}, func(h vm.Host) (vm.Runtime, error) { return storeRuntime{optRuntime{h}}, nil }) //nolint:errcheck
		close(done)
	}()
	c := dial(t, ln.Addr().String())
	c.greeting(t)
	return c, cancel, done
}

func TestStore(t *testing.T) {
	mem := store.NewMemory()
	w := store.NewWorker(mem, 16, time.Second)
	c, cancel, done := startStore(t, w)

	// A load queued after a save sees it, and the answer arrives as an apply.
	c.Write([]byte("save notes/a hello\nload notes/a\nload notes/none\n"))
	c.expect(t, "loaded hello found=yes")
	c.expect(t, "loaded  found=no")

	c.Write([]byte("save notes/b x\nlist notes/\nlist Bad\n"))
	c.expect(t, "error: ") // refused at once; the listing arrives later
	c.expect(t, "keys notes/a,notes/b")

	// Bad requests are errors to the caller, not crashes.
	c.Write([]byte("save Bad/Key x\n"))
	c.expect(t, "error: ")

	// Saves queued just before shutdown are written: the caller closes the
	// worker after Run returns, and Close finishes the queue.
	c.Write([]byte("save notes/last bye\n"))
	time.Sleep(50 * time.Millisecond) // let the loop take the line
	cancel()
	<-done
	w.Close()
	if got, err := mem.Load(context.Background(), "notes/last"); err != nil || string(got) != "bye" {
		t.Fatalf("last save lost: %q, %v", got, err)
	}
}

func TestNoStore(t *testing.T) {
	c, _, _ := startStore(t, nil)
	c.Write([]byte("save a/b x\nload a/b\nlist a\n"))
	c.expect(t, "error: persistence is not configured")
	c.expect(t, "error: persistence is not configured")
	c.expect(t, "error: persistence is not configured")
}

type failingStore struct{ store.Store }

func (failingStore) Save(context.Context, string, []byte) error { return errors.New("boom") }

type failRuntime struct{ storeRuntime }

func (f failRuntime) SaveFailed(key, reason string) error {
	f.host.Send(1, "save failed: "+key+" ("+reason+")\n")
	return nil
}

// A failed background save reaches the lib as an apply.
func TestSaveFailedReachesLib(t *testing.T) {
	w := store.NewWorker(failingStore{store.NewMemory()}, 16, time.Second)
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan server.Event, 16)
	go server.Serve(ctx, ln, events)                                                                                                                                    //nolint:errcheck
	go loop.Run(ctx, events, loop.Config{Heartbeat: time.Hour, Store: w}, func(h vm.Host) (vm.Runtime, error) { return failRuntime{storeRuntime{optRuntime{h}}}, nil }) //nolint:errcheck
	c := dial(t, ln.Addr().String())
	c.greeting(t)
	c.Write([]byte("save notes/a hello\n"))
	c.expect(t, "save failed: notes/a (database error)")
}
