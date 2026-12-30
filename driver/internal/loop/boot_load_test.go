package loop

import (
	"context"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// A lib that starts a load while it boots (the world service does) must not race
// with Run: the store worker answers on its own goroutine and reads the loop's
// context. Run with -race.
func TestLoadDuringBoot(t *testing.T) {
	worker := store.NewWorker(store.NewMemory(), 4096, time.Second)
	defer worker.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, make(chan server.Event), Config{Heartbeat: time.Hour, Store: worker}, func(h vm.Host) (vm.Runtime, error) {
			for range 5 {
				if err := h.Load("world/start", func([]byte, bool, error) error { return nil }); err != nil {
					return nil, err
				}
			}
			return nopRuntime{}, nil
		})
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
