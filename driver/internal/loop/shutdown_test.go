package loop

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

type stopper struct {
	rec
	mu   sync.Mutex
	left []int
	host vm.Host
}

func (s *stopper) Shutdown(n int) error {
	s.mu.Lock()
	s.left = append(s.left, n)
	s.mu.Unlock()
	return nil
}

func TestShutdownCountdown(t *testing.T) {
	var rt *stopper
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- Run(context.Background(), make(chan server.Event), Config{Heartbeat: time.Hour, Stop: stop, Countdown: 2 * time.Second},
			func(h vm.Host) (vm.Runtime, error) { rt = &stopper{host: h}; return rt, nil })
	}()
	time.Sleep(50 * time.Millisecond)
	close(stop)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after the countdown")
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if n := len(rt.left); n < 2 || rt.left[0] != 2 || rt.left[n-1] != 0 {
		t.Fatalf("shutdown applies %v, want from 2 down to a final 0", rt.left)
	}
	for i := 1; i < len(rt.left); i++ {
		if rt.left[i] > rt.left[i-1] {
			t.Fatalf("time left went up: %v", rt.left)
		}
	}
}

func TestShutdownHost(t *testing.T) {
	g := newGame(&rec{})
	for _, d := range []time.Duration{-1, 2 * time.Hour} {
		if g.Shutdown(d) == nil {
			t.Errorf("%v accepted", d)
		}
	}
	if err := g.Shutdown(time.Second); err != nil || !g.cdDue {
		t.Fatalf("first stop: %v due=%v", err, g.cdDue)
	}
	g.cdTick.Stop()
	if g.Shutdown(time.Second) == nil {
		t.Error("a second stop must fail")
	}
}

func TestShutdownImmediate(t *testing.T) {
	var rt *stopper
	stop := make(chan struct{})
	close(stop)
	err := Run(context.Background(), make(chan server.Event), Config{Heartbeat: time.Hour, Stop: stop},
		func(h vm.Host) (vm.Runtime, error) { rt = &stopper{}; return rt, nil })
	if err != nil || len(rt.left) != 1 || rt.left[0] != 0 {
		t.Fatalf("err %v applies %v, want one call with 0", err, rt.left)
	}
}
