package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// ShutdownLaw runs the real loop (Run) with the real Lua runtime and a small
// master, with fake connections. Random connects, lines, saves, call_outs,
// disconnects and valid_shutdown policy changes are followed by stop requests
// (the signal, or the shutdown efun from a client), repeated requests and a
// forced second signal. It holds that:
//   - the shutdown apply runs only for a stop the model says was accepted (a
//     signal, or an efun call that valid_shutdown allows; no hook, false or an
//     error means no), at most once per second, from the requested time down to a
//     final 0, never below zero, and a later request never restarts it;
//   - every connected client is told each apply it was connected for, in order;
//   - Run returns after the countdown (not before it), at once on force, and the
//     loop keeps answering input meanwhile;
//   - every save queued before exit is in the store after the store worker closes;
//   - no goroutine outlives Run.
type ShutdownLaw struct {
	mem    *store.Memory
	worker *store.Worker
	dir    string

	events chan server.Event
	stop   chan struct{}
	cancel context.CancelFunc
	done   chan struct{} // closed when Run has returned
	runErr error
	endAt  time.Time

	goroutines int
	conns      map[vm.ConnID]*server.Conn
	text       map[*server.Conn]string // everything each client was sent
	gone       []*server.Conn          // clients that disconnected
	obs        *server.Conn            // sees every apply

	mode      string // valid_shutdown policy, as the master has it: allow, deny, err
	signalled bool
	forced    bool
	started   bool
	startedAt time.Time
	secs      int // seconds the accepted request asked for
	saves     map[string]int
	callouts  map[string][]shutCallOut
	bad       []string
}

type shutCallOut struct {
	n  int
	at time.Time
}

const shutMaster = `local M = {}
function M:create() self.id = 1; self.c = {} end
function M:connect(id) self.c[id] = true end
function M:disconnect(id) self.c[id] = nil end
function M:heartbeat() end
function M:valid_shutdown(caller)
  if self.mode == "err" then error("boom") end
  return self.mode ~= "deny"
end
function M:input(id, line)
  local cmd, arg = line:match("^(%S+)%s*(.*)$")
  self.id = id
  self[cmd](self, arg)
end
function M:ping() send(self.id, "pong;") end
function M:mode_(arg) self.mode = arg end
function M:save(arg) local k, n = arg:match("(%S+) (%S+)"); save_object("notes/" .. k, {n = tonumber(n)}) end
function M:co(arg) local k, n = arg:match("(%S+) (%S+)"); call_out(self, "fire", 0, k, n) end
function M:fire(k, n) save_object("notes/co" .. k, {n = tonumber(n)}) end
function M:stop(arg) shutdown(tonumber(arg)) end
function M:shutdown(n)
  for id in pairs(self.c) do send(id, "down " .. n .. ";") end
  save_object("notes/down", {n = n})
end
return M`

var (
	shutDown    = regexp.MustCompile(`down (-?\d+);`)
	shutKeys    = []string{"a", "b", "c"}
	shutSecs    = []string{"0", "1", "-1", "7200"}
	shutModes   = []string{"allow", "deny", "err"}
	shutPlayers = []vm.ConnID{1, 2, 3}
)

func (l *ShutdownLaw) Runs() int       { return 30 } // each run may take real seconds
func (l *ShutdownLaw) MaxActions() int { return 16 }

func (l *ShutdownLaw) BeforeRun() error {
	l.goroutines = runtime.NumGoroutine()
	return nil
}

func (l *ShutdownLaw) Given() error {
	l.dir = filepath.Join(os.TempDir(), fmt.Sprintf("shutlaw-%d-%d", os.Getpid(), time.Now().UnixNano()))
	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(l.dir, "master.lua"), []byte(shutMaster), 0o644); err != nil {
		return err
	}
	l.mem = store.NewMemory()
	l.worker = store.NewWorker(l.mem, 4096, time.Second)
	l.events = make(chan server.Event)
	l.stop = make(chan struct{})
	l.done = make(chan struct{})
	l.conns, l.text, l.saves, l.callouts = map[vm.ConnID]*server.Conn{}, map[*server.Conn]string{}, map[string]int{}, map[string][]shutCallOut{}
	l.mode = "allow"
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	cfg := shutCfg(l)
	go func() {
		l.runErr = Run(ctx, l.events, cfg, luart.Factory(luart.Config{LibDir: l.dir, Timeout: time.Second})) //nolint:contextcheck // vm.Factory takes no context: each apply builds its own timeout context in luart.guard
		l.endAt = time.Now()
		close(l.done)
	}()
	l.obs = server.NewConn(100, "observer")
	l.text[l.obs] = ""
	l.send(server.Event{Kind: server.Connect, Conn: l.obs})
	return nil
}

func shutCfg(l *ShutdownLaw) Config {
	return Config{Heartbeat: 20 * time.Millisecond, Store: l.worker, Stop: l.stop, Countdown: time.Second}
}

// send hands an event to the loop. It says false if Run has returned; a loop
// that takes seconds to read one event is a failure (the loop is blocked).
func (l *ShutdownLaw) send(ev server.Event) bool {
	select {
	case l.events <- ev:
		return true
	case <-l.done:
		return false
	case <-time.After(3 * time.Second):
		l.bad = append(l.bad, "the loop did not take an event within 3s")
		return false
	}
}

func (l *ShutdownLaw) drain() {
	for c := range l.text {
		for _, s := range c.Take() {
			l.text[c] += s
		}
	}
}

func shutDowns(s string) []int {
	var out []int
	for _, m := range shutDown.FindAllStringSubmatch(s, -1) {
		n, _ := strconv.Atoi(m[1])
		out = append(out, n)
	}
	return out
}

// sync waits until the loop has handled everything sent so far, by a round trip.
func (l *ShutdownLaw) sync(c *server.Conn) {
	if !l.send(server.Event{Kind: server.Input, Conn: c, Line: "ping"}) {
		return
	}
	limit := time.After(3 * time.Second)
	for {
		l.drain()
		if n := len(l.text[c]); n >= 5 && l.text[c][n-5:] == "pong;" {
			l.text[c] = l.text[c][:n-5]
			return
		}
		select {
		case <-l.done:
			l.drain()
			return
		case <-limit:
			l.bad = append(l.bad, "no reply to a line within 3s: the loop is blocked")
			return
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func (l *ShutdownLaw) free() []vm.ConnID {
	var out []vm.ConnID
	for _, id := range shutPlayers {
		if l.conns[id] == nil {
			out = append(out, id)
		}
	}
	return out
}

func (l *ShutdownLaw) used() []vm.ConnID {
	var out []vm.ConnID
	for _, id := range shutPlayers {
		if l.conns[id] != nil {
			out = append(out, id)
		}
	}
	return out
}

func (l *ShutdownLaw) line(id vm.ConnID, s string) bool {
	return l.send(server.Event{Kind: server.Input, Conn: l.conns[id], Line: s})
}

func (l *ShutdownLaw) accept(secs int) {
	if !l.started {
		l.started, l.startedAt, l.secs = true, time.Now(), secs
	}
}

func (l *ShutdownLaw) Actions() []lexlegis.ActionDef {
	connected := lexlegis.In("id", gen.Choice(l.used))
	key := lexlegis.In("key", gen.Choice(shutKeys))
	n := lexlegis.In("n", gen.Int(1, 1000))
	return []lexlegis.ActionDef{
		lexlegis.Action("connect", lexlegis.Inputs{lexlegis.In("id", gen.Choice(l.free))}, func(id vm.ConnID) {
			c := server.NewConn(int64(id), "test")
			if l.send(server.Event{Kind: server.Connect, Conn: c}) {
				l.conns[id], l.text[c] = c, ""
			}
		}),
		lexlegis.Action("save", lexlegis.Inputs{connected, key, n}, func(id vm.ConnID, k string, n int) {
			if l.line(id, fmt.Sprintf("save %s %d", k, n)) {
				l.saves["notes/"+k] = n
			}
		}),
		lexlegis.Action("call_out", lexlegis.Inputs{connected, key, n}, func(id vm.ConnID, k string, n int) {
			if l.line(id, fmt.Sprintf("co %s %d", k, n)) {
				l.callouts["notes/co"+k] = append(l.callouts["notes/co"+k], shutCallOut{n, time.Now()})
			}
		}),
		lexlegis.Action("policy", lexlegis.Inputs{connected, lexlegis.In("mode", gen.Choice(shutModes))}, func(id vm.ConnID, m string) {
			if l.line(id, "mode_ "+m) {
				l.mode = m
			}
		}),
		lexlegis.Action("ping", lexlegis.Inputs{connected}, func(id vm.ConnID) { l.sync(l.conns[id]) }),
		lexlegis.Action("efun_stop", lexlegis.Inputs{connected, lexlegis.In("mode", gen.Choice(shutModes)), lexlegis.In("secs", gen.Choice(shutSecs))}, func(id vm.ConnID, m, s string) {
			if l.line(id, "mode_ "+m) { // the policy in force when the efun runs
				l.mode = m
			}
			if !l.line(id, "stop "+s) {
				return
			}
			secs, _ := strconv.Atoi(s)
			if l.mode == "allow" && secs >= 0 && secs <= 3600 {
				l.accept(secs)
			}
			l.sync(l.conns[id])
		}),
		lexlegis.Action("signal", lexlegis.Inputs{}, func() {
			select {
			case <-l.done:
				return
			default:
			}
			if l.signalled {
				return
			}
			l.signalled = true
			close(l.stop)
			if l.started { // already counting: the signal is ignored
				return
			}
			l.accept(1) // Config.Countdown
			l.waitFor(func() bool { l.drain(); return len(shutDowns(l.text[l.obs])) > 0 }, "the signal did not start the countdown within 3s")
		}),
		lexlegis.Action("force", lexlegis.Inputs{}, func() {
			if l.forced {
				return
			}
			l.forced = true
			l.cancel()
			select {
			case <-l.done:
			case <-time.After(time.Second):
				l.bad = append(l.bad, "Run did not return within 1s of a forced stop")
			}
		}),
		lexlegis.Action("wait", lexlegis.Inputs{lexlegis.In("ms", gen.Choice([]int{20, 1100}))}, func(ms int) {
			select {
			case <-l.done:
			case <-time.After(time.Duration(ms) * time.Millisecond):
			}
		}),
		lexlegis.Action("disconnect", lexlegis.Inputs{connected}, func(id vm.ConnID) {
			c := l.conns[id]
			l.send(server.Event{Kind: server.Disconnect, Conn: c})
			delete(l.conns, id)
			l.gone = append(l.gone, c)
		}),
	}
}

func (l *ShutdownLaw) waitFor(ok func() bool, msg string) {
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if ok() {
			return
		}
	}
	l.bad = append(l.bad, msg)
}

func (l *ShutdownLaw) Check(c *lexlegis.C) {
	c.Verify(len(l.bad) == 0, "%v", l.bad)
	l.drain()
	seq := shutDowns(l.text[l.obs])
	c.Verify(l.started == (len(seq) > 0), "countdown started=%v by the model, but the lib heard %v", l.started, seq)
	for i, v := range seq {
		c.Verify(v >= 0 && v <= l.secs, "time left %d outside 0..%d: %v", v, l.secs, seq)
		c.Verify(i == 0 || v < seq[i-1], "time left did not fall at each apply (a second countdown, or a repeat): %v", seq)
		c.Verify(v != 0 || i == len(seq)-1, "an apply after the final 0: %v", seq)
	}
	c.Verify(len(seq) <= l.secs+1, "%d applies for a %ds countdown: %v", len(seq), l.secs, seq)
}

// AfterRun lets Run finish, then checks what must hold once it has returned.
func (l *ShutdownLaw) AfterRun() error {
	defer os.RemoveAll(l.dir)
	if l.cancel == nil {
		return nil
	}
	if !l.started && !l.forced {
		l.cancel() // never asked to stop: a plain context cancel ends Run
	}
	limit := time.Second
	if l.started && !l.forced {
		limit += max(0, time.Until(l.startedAt.Add(time.Duration(l.secs)*time.Second)))
	}
	select {
	case <-l.done:
	case <-time.After(limit + time.Second):
		l.cancel()
		return fmt.Errorf("Run did not return after a %ds countdown (started=%v forced=%v)", l.secs, l.started, l.forced)
	}
	l.drain()
	var fails []string
	bad := func(f string, a ...any) { fails = append(fails, fmt.Sprintf(f, a...)) }
	fails = append(fails, l.bad...)
	if l.runErr != nil {
		bad("Run returned %v", l.runErr)
	}
	seq := shutDowns(l.text[l.obs])
	if l.started && !l.forced {
		if len(seq) == 0 || seq[len(seq)-1] != 0 {
			bad("the countdown ended without a final 0: %v", seq)
		}
		if took, want := l.endAt.Sub(l.startedAt), time.Duration(l.secs)*time.Second; took < want-50*time.Millisecond {
			bad("Run returned after %v, before the %v countdown", took, want)
		}
	}

	// Each client heard a contiguous run of the applies, and one still connected heard the end.
	for _, c := range append(l.gone, shutConns(l)...) {
		got := shutDowns(l.text[c])
		if len(got) == 0 {
			continue
		}
		i := 0
		for i < len(seq) && seq[i] != got[0] {
			i++
		}
		if i+len(got) > len(seq) || fmt.Sprint(seq[i:i+len(got)]) != fmt.Sprint(got) {
			bad("client %d heard %v, not a run of the applies %v", c.ID, got, seq)
		}
	}
	if l.started && !l.forced {
		for _, c := range shutConns(l) {
			if got := shutDowns(l.text[c]); len(got) == 0 || got[len(got)-1] != 0 {
				bad("client %d was connected at the end but heard %v", c.ID, got)
			}
		}
	}

	l.worker.Close() // as the caller does after Run: finishes the queued saves
	load := func(key string) (int, bool) {
		data, err := l.mem.Load(context.Background(), key)
		if err != nil {
			return 0, false
		}
		var v struct{ N int }
		_ = json.Unmarshal(data, &v)
		return v.N, true
	}
	for key, want := range l.saves {
		if got, ok := load(key); !ok || got != want {
			bad("save %s: store has %d (found=%v), want %d", key, got, ok, want)
		}
	}
	if len(seq) > 0 {
		if got, ok := load("notes/down"); !ok || got != seq[len(seq)-1] {
			bad("the save in the last shutdown apply (%v) is %d (found=%v)", seq, got, ok)
		}
	}
	for key, list := range l.callouts {
		got, ok := load(key)
		last := list[len(list)-1]
		if ok {
			found := false
			for _, c := range list {
				found = found || c.n == got
			}
			if !found {
				bad("call_out save %s has %d, never scheduled: %v", key, got, list)
			}
		}
		if !l.forced && !l.endAt.IsZero() && l.endAt.Sub(last.at) > 300*time.Millisecond && (!ok || got != last.n) {
			bad("call_out save %s is %d (found=%v), want %d: a due call_out was lost at exit", key, got, ok, last.n)
		}
	}

	// No goroutine outlives Run (the worker is closed, the pool is gone).
	for end := time.Now().Add(2 * time.Second); runtime.NumGoroutine() > l.goroutines && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > l.goroutines {
		buf := make([]byte, 1<<16)
		bad("%d goroutines after Run, %d before\n%s", n, l.goroutines, buf[:runtime.Stack(buf, true)])
	}
	if len(fails) > 0 {
		return fmt.Errorf("%v", fails)
	}
	return nil
}

func shutConns(l *ShutdownLaw) []*server.Conn {
	var out []*server.Conn
	for _, id := range l.used() {
		out = append(out, l.conns[id])
	}
	return out
}

func TestShutdownLaw(t *testing.T) {
	lexlegis.Run(t, func() *ShutdownLaw { return &ShutdownLaw{} })
}
