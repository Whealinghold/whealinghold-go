package loop

import (
	"errors"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
)

func TestMetricsCounters(t *testing.T) {
	g := newGame(&rec{})
	m := g.cfg.Metrics
	c := server.NewConn(1, "192.0.2.1:1")
	g.handle(server.Event{Kind: server.Connect, Conn: c})
	g.handle(server.Event{Kind: server.Input, Conn: c, Line: "hi"})
	g.finish("input", 1, errors.New("boom"))
	g.finish("idle", 0, nil) // not an apply
	if m.ConnsTotal.Load() != 1 || m.Events.Load() != 2 || m.Applies.Load() != 3 || m.ApplyErrors.Load() != 1 {
		t.Errorf("conns %d events %d applies %d errors %d", m.ConnsTotal.Load(), m.Events.Load(), m.Applies.Load(), m.ApplyErrors.Load())
	}
	g.conns[1].idle, g.conns[1].last = 10*time.Second, time.Now().Add(-time.Minute)
	g.sweepIdle(time.Now())
	if m.IdleKicks.Load() != 1 {
		t.Errorf("idle kicks %d", m.IdleKicks.Load())
	}
	for range workQueue + 1 {
		g.Work(func() any { return nil }, func(any) error { return nil })
	}
	if m.WorkBusy.Load() < 1 {
		t.Error("a full work queue was not counted")
	}
}
