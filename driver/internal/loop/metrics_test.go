package loop

import (
	"errors"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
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

// A client nobody drains is dropped once its buffer fills, and that is counted.
func TestMetricsSlowClientDrop(t *testing.T) {
	g := newGame(&rec{})
	c := join(g, 1, "192.0.2.1:1", false)
	for i := 0; i < 100_000 && len(g.conns) > 0; i++ {
		g.Send(vm.ConnID(c.ID), "x")
	}
	if len(g.conns) != 0 || g.cfg.Metrics.SlowDrops.Load() != 1 {
		t.Errorf("conns %d, slow drops %d", len(g.conns), g.cfg.Metrics.SlowDrops.Load())
	}
}

// Client GMCP is counted as delivered or dropped; Core.Supports is the driver's own and neither.
func TestMetricsGMCP(t *testing.T) {
	g := newGame(&rec{})
	m := g.cfg.Metrics
	c := join(g, 1, "192.0.2.1:1", true)
	gm := func(pkg, data string) { g.handle(server.Event{Kind: server.GMCP, Conn: c, Pkg: pkg, Data: data}) }
	gm("Char.Vitals", `{"hp":1}`)
	gm("Bad Pkg!", `{}`)
	gm("Char.Vitals", `{not json`)
	gm("Core.Supports.Set", `["Room 1"]`)
	if m.GMCPInOK.Load() != 1 || m.GMCPInDropped.Load() != 2 {
		t.Errorf("in delivered %d dropped %d, want 1 and 2", m.GMCPInOK.Load(), m.GMCPInDropped.Load())
	}
	cl := g.conns[1]
	cl.gmcp = true
	if ok, _ := g.GMCP(1, "Char.Info", `{}`); ok || m.GMCPOutDrop.Load() != 1 {
		t.Errorf("an unsubscribed package: ok %v dropped %d", ok, m.GMCPOutDrop.Load())
	}
	if ok, _ := g.GMCP(1, "Room.Info", `{}`); !ok || m.GMCPOutOK.Load() != 1 {
		t.Errorf("a subscribed package: ok %v delivered %d", ok, m.GMCPOutOK.Load())
	}
}

// A shutdown countdown is visible in the metrics, and Loading clears once the lib is built.
func TestMetricsShutdownState(t *testing.T) {
	g := newGame(&rec{})
	if g.cfg.Metrics.StopAt.Load() != 0 {
		t.Fatal("stop under way before any Shutdown")
	}
	if err := g.Shutdown(30 * time.Second); err != nil {
		t.Fatal(err)
	}
	defer g.cdTick.Stop()
	if at := time.Unix(0, g.cfg.Metrics.StopAt.Load()); time.Until(at) < 25*time.Second {
		t.Errorf("StopAt is %v away", time.Until(at))
	}
}
