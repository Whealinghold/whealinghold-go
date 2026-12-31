// Package loop is the game loop: the one goroutine that owns all game state.
// It routes events from the network to the lib (vm.Runtime) and implements the
// efuns the lib calls back (vm.Host).
package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
	"github.com/Whealinghold/whealinghold-go/driver/internal/idp"
	"github.com/Whealinghold/whealinghold-go/driver/internal/llm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
	"github.com/Whealinghold/whealinghold-go/driver/internal/sched"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// ReaderPolicy says what the driver does when a client declares it is used with
// a screen reader (MTTS bit 64).
type ReaderPolicy int

const (
	ReaderAuto   ReaderPolicy = iota // turn reader mode on
	ReaderHint                       // leave it off; the lib can see the claim with get_option(id, "mtts_reader")
	ReaderIgnore                     // act as if the bit was never sent
)

// ParseReaderPolicy reads "auto", "hint" or "ignore".
func ParseReaderPolicy(s string) (ReaderPolicy, error) {
	switch s {
	case "auto":
		return ReaderAuto, nil
	case "hint":
		return ReaderHint, nil
	case "ignore":
		return ReaderIgnore, nil
	}
	return 0, fmt.Errorf("reader policy must be auto, hint or ignore, not %q", s)
}

// Config is the loop's startup settings. The zero value works: no heartbeat
// ticks would be wrong, so set Heartbeat.
type Config struct {
	Heartbeat time.Duration
	Reader    ReaderPolicy
	// Banner shows the driver name, version and what was detected, to each client that
	// connects. Off by default.
	Banner  bool
	Version string
	// Store runs the lib's saves and loads off the loop. The caller owns it: it
	// closes it after Run returns, which finishes the queued saves. Nil means no
	// persistence: save_object and restore_object fail.
	Store *store.Worker
	// IdleTimeout drops a client that sends no input for this long, after a warning.
	// 0 means never. The lib can change it per connection with set_idle_timeout.
	IdleTimeout time.Duration
	// Stop, when closed, starts a graceful stop with Countdown. Nil means never.
	Stop <-chan struct{}
	// Countdown is how long a graceful stop takes. 0 stops after one shutdown apply.
	Countdown time.Duration
	// Metrics gets the loop's counters and heartbeat. Nil means a private set nobody reads.
	Metrics *metrics.Set
	// HTTP sends the lib's http_request calls. Nil means the efun fails: not configured.
	HTTP *httpx.Client
	// LLM serves the lib's llm_complete calls. Nil means every call is delivered as "disabled".
	LLM *llm.Service
	// IdP serves the idp_* efuns (doc/driver/idp.md). Nil means they fail: not configured.
	IdP *idp.Service
	// MSSP receives the server status snapshot (see mssp.go). Nil means MSSP is off.
	MSSP *server.MSSP
	// MSSPVars are the fixed MSSP variables (NAME, and HOSTNAME, WEBSITE if set). The
	// loop adds PLAYERS and UPTIME, and the lib's extras; these keys win over the lib's.
	MSSPVars []telnet.MSSPVar
}

// client is one connection and how to render output for it.
type client struct {
	conn    *server.Conn
	profile render.Profile  // zero value: no colour, ASCII, not a screen reader
	set     map[string]bool // options the player set; negotiation never overrides these

	declaredReader bool // the client said it uses a screen reader (kept even when policy does not act on it)

	eor  bool // the client agreed to EOR: prompts end with IAC EOR
	w, h int  // window size from NAWS, 0 if unknown

	gmcp     bool            // the client accepted GMCP
	supports map[string]bool // GMCP packages it asked for, lower case, no version ("room.info", "char")

	since  time.Time     // when it connected, for the session length
	inputs int           // lines it sent, to spot clients that never typed
	last   time.Time     // when the client last sent a line (or connected)
	idle   time.Duration // drop after this long without input; 0 means never
	warned bool          // the idle warning was sent since the last input

	secret func(string) error // set while a ReadSecret waits for this client's next line
	hidden bool               // echo was turned off for that secret
}

const (
	maxSupports = 64     // GMCP packages kept per client
	maxCallOuts = 100000 // pending call_outs
	maxLoaded   = 64     // finished loads waiting for the loop; the store worker waits when it is full
)

var (
	errNoStore = errors.New("persistence is not configured")
	errNoConn  = errors.New("no such connection")
)

// game is the loop's state. Only the loop goroutine touches it.
type game struct {
	cfg   Config
	sched *sched.Scheduler // pending call_outs
	conns map[vm.ConnID]*client
	drops []vm.ConnID // slow clients dropped during the current apply
	rt    vm.Runtime

	stopAt time.Time    // when the countdown ends; zero if none is running
	cdTick *time.Ticker // one tick a second while counting down
	cdDue  bool         // a shutdown apply is due

	ctx     context.Context
	loaded  chan func() error // finished loads and Work results, to run as applies
	work    chan workItem     // queued Work, taken by the pool
	httpq   chan httpJob      // queued http_request calls (http.go)
	llmq    chan llmJob       // admitted llm_complete calls (llm.go)
	decq    chan decideJob    // admitted decide calls (decide.go)
	idpPool *sync.WaitGroup   // runs the idp_* goroutines; nil before Run starts them (idp.go)
	op      *operatorState    // set only in operator mode (operator.go)

	started   time.Time        // for MSSP UPTIME
	msspExtra []telnet.MSSPVar // the lib's extra MSSP variables, bounded, from the last mssp apply
	msspLibAt time.Time        // when the lib was last asked
}

// List is the list_objects efun (vm.Host); see Load.
func (g *game) List(prefix string, fn func([]string, error) error) error {
	if g.cfg.Store == nil {
		return errNoStore
	}
	return g.cfg.Store.List(prefix, func(keys []string, err error) { // runs on the worker goroutine
		select {
		case g.loaded <- func() error { return fn(keys, err) }:
		case <-g.ctx.Done():
		}
	})
}

// Save and Load are the save_object and restore_object efuns (vm.Host). The
// store worker does the database work; a finished load comes back over g.loaded
// and runs as an apply, so the lib is never called from another goroutine.
func (g *game) Save(key string, data []byte) error {
	if g.cfg.Store == nil {
		return errNoStore
	}
	return g.cfg.Store.Save(key, data)
}

func (g *game) Load(key string, fn func([]byte, bool, error) error) error {
	if g.cfg.Store == nil {
		return errNoStore
	}
	return g.cfg.Store.Load(key, func(data []byte, err error) { // runs on the worker goroutine
		found := err == nil
		if errors.Is(err, store.ErrNotFound) {
			err = nil
		}
		select {
		case g.loaded <- func() error { return fn(data, found, err) }:
		case <-g.ctx.Done(): // shutting down: nobody will run it
		}
	})
}

// runDue runs the call_outs that are due, one apply each. Calls added while it
// runs wait for the next round, so a call_out of 0 that re-adds itself cannot
// starve the network.
func (g *game) runDue() {
	maxID := g.sched.LastID()
	for {
		fn, ok := g.sched.PopDue(time.Now(), maxID)
		if !ok {
			return
		}
		g.cfg.Metrics.CallOutsRun.Add(1)
		g.cfg.Metrics.CallOutLate.Observe(max(0, time.Since(g.sched.LastDue())))
		g.finish("call_out", 0, fn())
	}
}

// CallOut and RemoveCallOut are the call_out efuns (vm.Host).
func (g *game) CallOut(owner vm.ConnID, delay time.Duration, fn func() error) (int64, error) {
	if _, ok := g.conns[owner]; owner != 0 && !ok {
		return 0, fmt.Errorf("no such connection")
	}
	h, err := g.sched.Add(time.Now(), delay, owner, fn)
	if errors.Is(err, sched.ErrFull) {
		g.cfg.Metrics.Limits.Add(1, "call_outs")
	}
	return h, err
}

func (g *game) RemoveCallOut(handle int64) bool { return g.sched.Remove(handle) }

// ErrBusy is what Work returns when its queue is full.
var ErrBusy = errors.New("busy")

// The Work pool: a few workers, so slow jobs (password hashing) cannot use every
// core, and a queue, so a burst waits instead of piling up goroutines.
const (
	workers   = 2
	workQueue = 64
)

type workItem struct {
	run  func() any
	done func(any) error
}

// Work is the efun behind slow jobs (vm.Host). run executes on a pool worker;
// its result returns over g.loaded and done runs as an apply, like a finished load.
func (g *game) Work(run func() any, done func(any) error) error {
	if run == nil || done == nil {
		return errors.New("work needs a function and a callback")
	}
	select {
	case g.work <- workItem{run, done}:
		return nil
	default:
		g.cfg.Metrics.WorkBusy.Add(1)
		g.cfg.Metrics.Limits.Add(1, "work_queue")
		return ErrBusy
	}
}

// workLoop is one pool worker. It ends when ctx does; queued work is dropped.
func (g *game) workLoop() {
	for g.ctx.Err() == nil { // select picks at random when both are ready: stop first
		select {
		case <-g.ctx.Done():
			return
		case it := <-g.work:
			t := time.Now()
			res := runWork(it.run)
			g.cfg.Metrics.WorkDur.Observe(time.Since(t))
			select {
			case g.loaded <- func() error { return it.done(res) }:
			case <-g.ctx.Done():
				return
			}
		}
	}
}

// runWork calls run and turns a panic into an error result. The panic value is
// not kept: the job may be holding a secret.
func runWork(run func() any) (res any) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("work panicked", "type", fmt.Sprintf("%T", r))
			res = errors.New("work panicked")
		}
	}()
	return run()
}

// ReadSecret is the efun for hidden input such as a password (vm.Host). The next
// line from the client goes to fn, never to Runtime.Input and never to a log.
// hidden is true only when the client has shown it speaks telnet: then we ask it
// to stop echoing. A client that never sent a telnet command (a raw socket) would
// show the request as junk, so it gets the prompt alone and hidden is false.
func (g *game) ReadSecret(id vm.ConnID, prompt string, fn func(string) error) (bool, error) {
	cl, ok := g.conns[id]
	if !ok {
		return false, errNoConn
	}
	if cl.secret != nil {
		return false, errors.New("a secret is already being read from this connection")
	}
	g.Send(id, prompt)     // no prompt marker: the echo-off bytes follow it at once
	if g.conns[id] != cl { // the prompt filled the buffer and the client was dropped
		return false, errNoConn
	}
	cl.hidden = cl.conn.Telnet()
	if cl.hidden && !cl.conn.Send(string(telnet.EchoOff())) {
		g.drop(id, cl, "slow")
		return false, errNoConn
	}
	cl.secret = fn
	return cl.hidden, nil
}

// endSecret forgets a pending secret and, if echo was turned off, turns it on and
// sends the newline the player's Enter did not show.
func (cl *client) endSecret() {
	if cl.secret == nil {
		return
	}
	cl.secret = nil
	text := "\r\n"
	if cl.hidden {
		text += string(telnet.EchoOn())
	}
	cl.conn.Send(text) // best effort: a full buffer means the client is being dropped anyway
}

// Kick sends text and closes the connection once it is flushed (vm.Host). Close
// lets the writer drain what is queued, and each write is bounded by the server's
// write timeout, so the wait is bounded too. The lib hears Disconnect once, when
// the current apply returns.
func (g *game) Kick(id vm.ConnID, text string) { g.kick(id, text, "kick") }

// kick is Kick with the reason it is counted under: "kick" (the lib), "idle".
func (g *game) kick(id vm.ConnID, text, reason string) {
	cl, ok := g.conns[id]
	if !ok {
		return
	}
	cl.endSecret()
	g.Send(id, text)
	if g.conns[id] != cl { // Send dropped it
		return
	}
	g.drop(id, cl, reason)
}

// ended counts a client that is gone: why, how long it stayed, and whether it ever typed.
func (g *game) ended(cl *client, reason string) {
	m := g.cfg.Metrics
	m.Disconnects.Add(1, reason)
	m.SessionDur.Observe(time.Since(cl.since))
	if cl.inputs == 0 {
		m.NoInputConns.Add(1)
	}
}

// drop removes a client, closes it and queues its Disconnect for finish.
func (g *game) drop(id vm.ConnID, cl *client, reason string) {
	g.ended(cl, reason)
	delete(g.conns, id)
	g.cancelIdP(id)
	cl.conn.Close()
	g.drops = append(g.drops, id)
}

// PeerAddress is the peer_address efun (vm.Host).
func (g *game) PeerAddress(id vm.ConnID) string {
	if cl, ok := g.conns[id]; ok {
		return cl.conn.IP()
	}
	return ""
}

// renderColour maps what telnet reports to what the renderer understands.
var renderColour = [...]render.Colour{
	telnet.None: render.None, telnet.ANSI16: render.ANSI16,
	telnet.ANSI256: render.ANSI256, telnet.TrueColour: render.TrueColour,
}

// negotiated applies what the client reported, except for options the player
// chose themselves.
func (cl *client) negotiated(c telnet.Caps, p ReaderPolicy) {
	cl.gmcp, cl.eor = c.GMCP, c.EOR
	if !cl.set["colour"] {
		cl.profile.Colour = renderColour[c.Colour]
	}
	if !cl.set["utf8"] {
		cl.profile.UTF8 = c.UTF8
	}
	cl.declaredReader = c.Reader && p != ReaderIgnore
	if !cl.set["reader"] && p == ReaderAuto {
		cl.profile.Reader = c.Reader
	}
}

// Run handles events until ctx is cancelled. Network events become applies on
// the runtime that newRuntime builds. Every cfg.Heartbeat it calls the
// heartbeat apply. It returns an error only if the runtime cannot be built.
func Run(ctx context.Context, events <-chan server.Event, cfg Config, newRuntime vm.Factory) error {
	if cfg.Metrics == nil {
		cfg.Metrics = metrics.NewSet()
	}
	// Made before the runtime: the lib may start a load while it boots, and the store
	// worker reads g.ctx when it answers. It is cancelled when Run returns, so the
	// workers started below end even on a finished countdown.
	ctx, cancel := context.WithCancel(ctx)
	g := &game{cfg: cfg, sched: sched.New(maxCallOuts), conns: make(map[vm.ConnID]*client),
		ctx: ctx, loaded: make(chan func() error, maxLoaded), work: make(chan workItem, workQueue)}
	g.initLLM()
	g.initDecide()
	g.initHTTP() // before the runtime exists: its efuns may queue calls at once
	rt, err := newRuntime(g)
	cfg.Metrics.Beat.Store(time.Now().UnixNano()) // a slow load must not look like a stall
	cfg.Metrics.LibLoadedAt.Store(time.Now().Unix())
	cfg.Metrics.Loading.Store(false) // loaded or failed, the lib is no longer loading
	if err != nil {
		cancel()
		return err
	}
	g.rt = rt
	g.started = time.Now()
	g.cfg.Metrics.WorkCap.Store(workQueue)
	g.cfg.Metrics.LoadedCap.Store(maxLoaded)
	g.cfg.Metrics.HTTPQueueCap.Store(httpQueue)
	defer func() { // clients still here when the loop ends
		for _, cl := range g.conns {
			g.ended(cl, "shutdown")
		}
	}()
	g.refreshMSSP(true)
	var pool sync.WaitGroup
	defer pool.Wait() // deferred first, runs last: no worker outlives Run
	defer cancel()    // workers watch g.ctx: this ends them
	for range workers {
		pool.Go(g.workLoop)
	}
	g.startHTTP(&pool)
	g.startLLM(&pool)
	g.startIdP(&pool)
	g.startDecide(&pool)
	if c, ok := rt.(io.Closer); ok {
		defer c.Close()
	}
	if sf, ok := rt.(vm.SaveFailer); ok && cfg.Store != nil {
		g.hookSaveFailures(sf)
		defer cfg.Store.OnSaveFail(nil)
	}

	defer func() {
		if g.cdTick != nil {
			g.cdTick.Stop()
		}
	}()
	stop := cfg.Stop
	tick := time.NewTicker(cfg.Heartbeat)
	defer tick.Stop()
	timer := time.NewTimer(time.Hour) // fires when the earliest call_out is due
	defer timer.Stop()

	for {
		var due <-chan time.Time // nil (never ready) when nothing is pending
		if t, ok := g.sched.Next(); ok {
			timer.Reset(time.Until(t))
			due = timer.C
		}
		var cd <-chan time.Time // nil until a countdown runs
		if g.cdTick != nil {
			cd = g.cdTick.C
		}
		var t0 time.Time // when this wake-up began, for wheal_loop_iteration_seconds
		select {
		case <-stop:
			t0 = time.Now()
			stop = nil
			_ = g.Shutdown(cfg.Countdown) // cannot fail: a stop is not yet under way
		case <-cd:
			t0 = time.Now()
			g.cdDue = true
		case <-due:
			t0 = time.Now()
			g.runDue()
		case fn := <-g.loaded:
			t0 = time.Now()
			g.finish("store", 0, fn())
		case <-ctx.Done():
			return nil // connection goroutines see ctx too and close themselves
		case <-tick.C:
			t0 = time.Now()
			g.beat(t0)
		case ev := <-events:
			t0 = time.Now()
			g.handle(ev)
		}
		g.cfg.Metrics.LoopIter.Observe(time.Since(t0))
		g.sampleQueues(len(events))
		if g.cdDue && g.countdownStep() { // never inside another apply: the efun only sets cdDue
			return nil // the caller closes the store worker, which finishes the queued saves
		}
	}
}

// hookSaveFailures hands failed saves to the lib's save_failed apply, on the loop.
func (g *game) hookSaveFailures(sf vm.SaveFailer) {
	g.cfg.Store.OnSaveFail(func(key string, err error) { // runs on the worker goroutine
		reason := "database error"
		if errors.Is(err, context.DeadlineExceeded) {
			reason = "timeout"
		}
		select {
		case g.loaded <- func() error { return sf.SaveFailed(key, reason) }:
		case <-g.ctx.Done():
		}
	})
}

// beat is one heartbeat tick: gauges, the lib's heart_beat, idle checks.
func (g *game) beat(t0 time.Time) {
	g.cfg.Metrics.Beat.Store(t0.UnixNano())
	g.sampleOutput()
	g.refreshLLMGauges() // the budget resets at the UTC day, with no call to notice it
	g.finish("heartbeat", 0, g.rt.Heartbeat())
	g.sweepIdle(time.Now())
	g.refreshMSSP(false)
}

// sampleQueues records the queue depths after each wake-up.
func (g *game) sampleQueues(events int) {
	m := g.cfg.Metrics
	m.WorkQueue.Store(int64(len(g.work)))
	m.LoadedQueue.Store(int64(len(g.loaded)))
	m.HTTPQueue.Store(int64(len(g.httpq)))
	m.Conns.Store(int64(len(g.conns)))
	m.CallOuts.Store(int64(g.sched.Len()))
	m.EventsQueue.Store(int64(events))
}

// countdownStep calls the lib's shutdown apply with the seconds left. It reports true
// when the countdown has ended and Run must return.
func (g *game) countdownStep() bool {
	g.cdDue = false
	left := max(0, int((time.Until(g.stopAt)+time.Second-1)/time.Second))
	if s, ok := g.rt.(vm.Shutdowner); ok {
		g.finish("shutdown", 0, s.Shutdown(left))
	}
	return left == 0
}

// maxCountdown is the longest stop the lib may ask for.
const maxCountdown = time.Hour

// Shutdown is the shutdown efun (vm.Host) and the signal path. It only records the
// stop; the loop calls the lib's shutdown apply after the current apply ends.
// Input, call_outs and new connections carry on during the countdown.
func (g *game) Shutdown(d time.Duration) error {
	if d < 0 || d > maxCountdown {
		return errors.New("seconds must be from 0 to 3600")
	}
	if g.cdTick != nil {
		return errors.New("already shutting down")
	}
	g.stopAt, g.cdDue = time.Now().Add(d), true
	g.cfg.Metrics.StopAt.Store(g.stopAt.UnixNano())
	g.cdTick = time.NewTicker(time.Second)
	return nil
}

func (g *game) handle(ev server.Event) {
	id := vm.ConnID(ev.Conn.ID)
	_, known := g.conns[id]
	g.cfg.Metrics.Events.Add(1)

	switch ev.Kind {
	case server.Connect:
		g.cfg.Metrics.ConnsTotal.Add(1)
		if !g.admit(id, ev.Conn) {
			break
		}
		cl := &client{conn: ev.Conn, since: time.Now(), last: time.Now(), idle: g.cfg.IdleTimeout}
		cl.negotiated(ev.Caps, g.cfg.Reader)
		g.countClient(cl, ev.Conn)
		cl.w, cl.h = ev.W, ev.H
		g.conns[id] = cl
		g.intro(id, cl)
		g.finish("connect", id, g.rt.Connect(id))
	case server.Input:
		if !known { // ignore clients we already dropped
			break
		}
		g.conns[id].last, g.conns[id].warned = time.Now(), false
		g.conns[id].inputs++
		if fn := g.conns[id].secret; fn != nil { // a secret: not input, never logged
			g.conns[id].endSecret()
			g.finish("secret", id, fn(ev.Line))
			break
		}
		t := time.Now()
		err := g.rt.Input(id, ev.Line)
		g.cfg.Metrics.InputDur.Observe(time.Since(t))
		g.finish("input", id, err)
	case server.Terminal:
		if known {
			g.conns[id].negotiated(ev.Caps, g.cfg.Reader)
			slog.Debug("terminal", "conn", id, "profile", g.conns[id].profile)
		}
	case server.Resize:
		if known {
			cl := g.conns[id]
			cl.w, cl.h = ev.W, ev.H
			if rr, ok := g.rt.(vm.ResizeReceiver); ok {
				g.finish("resize", id, rr.Resize(id, ev.W, ev.H))
			}
		}
	case server.GMCP:
		if known {
			ok := g.conns[id].clientGMCP(id, ev.Pkg, ev.Data)
			switch {
			case ok:
				g.cfg.Metrics.GMCPInOK.Add(1)
			case !strings.HasPrefix(strings.ToLower(ev.Pkg), "core.supports."): // those are the driver's, not dropped
				g.cfg.Metrics.GMCPInDropped.Add(1)
			}
			if ok {
				if gr, ok := g.rt.(vm.GMCPReceiver); ok {
					g.finish("gmcp", id, gr.GMCP(id, ev.Pkg, ev.Data))
				}
			}
		}
	case server.Disconnect:
		if known {
			reason := ev.Conn.Why()
			if reason == "" {
				reason = "client"
			}
			g.ended(g.conns[id], reason)
			g.conns[id].endSecret()
			delete(g.conns, id)
			g.cancelIdP(id)
			g.sched.RemoveOwner(id)
			ev.Conn.Close()
			g.finish("disconnect", id, g.rt.Disconnect(id))
		}
	}
}

// countClient records what a new client negotiated and how it came in.
func (g *game) countClient(cl *client, c *server.Conn) {
	get := func(name string) string { v, _ := cl.profile.Get(name); return v }
	m := g.cfg.Metrics
	m.Clients.Add(1, get("colour"), get("utf8"), get("reader"), onOff(cl.gmcp), onOff(cl.eor))
	if c.TLS() {
		m.Transports.Add(1, "tls")
	} else {
		m.Transports.Add(1, "plain")
	}
}

// sampleOutput records the fullest client output queue; a queue at capacity means a slow client.
func (g *game) sampleOutput() {
	most, size := 0, 0
	for _, cl := range g.conns {
		most, size = max(most, cl.conn.QueueLen()), cl.conn.QueueCap()
	}
	g.cfg.Metrics.OutQueueMax.Store(int64(most))
	if size > 0 {
		g.cfg.Metrics.OutQueueCap.Store(int64(size))
	}
}

// refused is what a client the lib's valid_connect hook turned away is told.
const refused = "You are not allowed to connect.\r\n"

// admit asks the lib's valid_connect hook (if the runtime has one) whether a new
// client may connect. A refused client is told why and closed, and is never entered in
// g.conns, so the lib hears nothing more of it: no Connect, no Disconnect. A failing
// hook refuses too.
func (g *game) admit(id vm.ConnID, c *server.Conn) bool {
	cg, ok := g.rt.(vm.ConnectGuard)
	if !ok {
		return true
	}
	allowed, err := cg.ValidConnect(c.IP())
	if err != nil {
		allowed = false
		g.report("valid_connect", id, err)
	}
	if !allowed {
		g.cfg.Metrics.BanRefusals.Add(1)
		slog.Info("connection refused", "conn", id, "remote", c.IP()) // a ban is expected, so not a warning
		c.Send(refused)
		c.Close()
	}
	return allowed
}

// Idle limits for SetIdleTimeout.
const (
	minIdle  = 10 * time.Second
	maxIdle  = 24 * time.Hour
	idleWarn = 30 * time.Second // the warning comes this long before the drop, or a quarter of the limit if that is less
)

// SetIdleTimeout is the set_idle_timeout efun (vm.Host). The new limit counts from the
// client's last input.
func (g *game) SetIdleTimeout(id vm.ConnID, d time.Duration) error {
	cl, ok := g.conns[id]
	if !ok {
		return errNoConn
	}
	if d != 0 && (d < minIdle || d > maxIdle) {
		return fmt.Errorf("idle timeout must be 0 or from %v to %v", minIdle, maxIdle)
	}
	cl.idle, cl.warned = d, false // a new limit earns a new warning
	return nil
}

// sweepIdle warns the clients that are near their idle limit and kicks those past it.
func (g *game) sweepIdle(now time.Time) {
	for id, cl := range g.conns {
		if cl.idle <= 0 {
			continue
		}
		left := cl.idle - now.Sub(cl.last)
		switch {
		case left <= 0:
			slog.Info("idle timeout", "conn", id)
			g.cfg.Metrics.IdleKicks.Add(1)
			g.kick(id, "\nYou were idle too long. Goodbye.\n", "idle")
		case left <= min(idleWarn, cl.idle/4) && !cl.warned:
			cl.warned = true
			g.Send(id, fmt.Sprintf("\nYou have been idle a while. You will be disconnected in %d seconds.\n", int(left.Round(time.Second)/time.Second)))
		}
	}
	g.finish("idle", 0, nil) // tell the lib about the clients just kicked
}

// intro writes the optional driver banner, before the lib's welcome.
func (g *game) intro(id vm.ConnID, cl *client) {
	if g.cfg.Banner {
		p := cl.profile
		g.Send(id, fmt.Sprintf("{bold}Wheal{/} %s\n", g.cfg.Version))
		var colour string
		switch p.Colour {
		case render.TrueColour:
			colour = gradient("truecolour")
		case render.ANSI256:
			colour = "{c39}xterm-256{/}"
		case render.ANSI16:
			colour = "{green}ansi{/}"
		default:
			colour = "no colour"
		}
		enc := "ASCII"
		if p.UTF8 {
			enc = "UTF-8"
		}
		g.Send(id, fmt.Sprintf("Detected: %s, %s, GMCP %s, screen reader %s\n", colour, enc, onOff(cl.gmcp), onOff(p.Reader)))
	}
}

// Send is the efun the lib uses to write to a client (vm.Host).
func (g *game) Send(id vm.ConnID, text string) { g.write(id, text, false) }

// Prompt is the prompt efun (vm.Prompter): Send, then the marker that ends a prompt.
func (g *game) Prompt(id vm.ConnID, text string) { g.write(id, text, true) }

// write renders text for the client and queues it. The prompt marker is added after
// rendering, so it is never escaped, filtered or counted as text.
func (g *game) write(id vm.ConnID, text string, prompt bool) {
	cl, ok := g.conns[id]
	if !ok {
		return
	}
	c := cl.conn
	g.cfg.Metrics.OutMessages.Add(1)
	out := render.Render(text, cl.profile)
	if prompt {
		switch {
		case cl.eor:
			out += string(telnet.PromptEOR())
		case c.Telnet():
			out += string(telnet.PromptGA())
		}
	}
	if !c.Send(out) {
		// Too slow. Drop it now, and tell the lib once the current apply returns,
		// so the lib is never called back from inside its own call.
		g.cfg.Metrics.SlowDrops.Add(1)
		slog.Warn("output buffer full, dropping client", "conn", id)
		g.drop(id, cl, "slow")
	}
}

// Option and SetOption are the get_option/set_option efuns (vm.Host).
func (g *game) Option(id vm.ConnID, name string) (string, error) {
	cl, ok := g.conns[id]
	if !ok {
		return "", fmt.Errorf("no such connection")
	}
	switch name {
	case "width":
		return strconv.Itoa(cl.w), nil
	case "height":
		return strconv.Itoa(cl.h), nil
	case "gmcp":
		return onOff(cl.gmcp), nil
	case "mtts_reader":
		return onOff(cl.declaredReader), nil
	}
	return cl.profile.Get(name)
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// GMCP is the gmcp efun (vm.Host).
func (g *game) GMCP(id vm.ConnID, pkg, data string) (bool, error) {
	cl, ok := g.conns[id]
	if !ok {
		return false, fmt.Errorf("no such connection")
	}
	if !validPackage(pkg) {
		return false, fmt.Errorf("bad GMCP package name %q", pkg)
	}
	if !json.Valid([]byte(data)) {
		return false, fmt.Errorf("GMCP %s: invalid JSON", pkg)
	}
	if !cl.wants(pkg) {
		g.cfg.Metrics.GMCPOutDrop.Add(1)
		return false, nil
	}
	if !cl.conn.Send(string(telnet.GMCP(pkg, data))) { // same queue as text, so order is kept
		g.cfg.Metrics.SlowDrops.Add(1)
		g.cfg.Metrics.GMCPOutDrop.Add(1)
		slog.Warn("output buffer full, dropping client", "conn", id)
		g.drop(id, cl, "slow")
		return false, nil
	}
	g.cfg.Metrics.GMCPOutOK.Add(1)
	return true, nil
}

// validPackage accepts "Word.Word.Word" (letters, digits, underscore).
func validPackage(p string) bool {
	if p == "" {
		return false
	}
	for _, part := range strings.Split(p, ".") {
		if part == "" {
			return false
		}
		for _, r := range part {
			if r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
				return false
			}
		}
	}
	return true
}

// wants reports whether the client asked for pkg: it listed pkg itself or a
// parent, so "Room" covers "Room.Info". A client that listed nothing gets nothing.
func (cl *client) wants(pkg string) bool {
	if !cl.gmcp {
		return false
	}
	pkg = strings.ToLower(pkg)
	for {
		if cl.supports[pkg] {
			return true
		}
		i := strings.LastIndexByte(pkg, '.')
		if i < 0 {
			return false
		}
		pkg = pkg[:i]
	}
}

// clientGMCP handles a message from the client. Core.Supports.* is kept by the
// driver and not shown to the lib. It returns true if the lib should see the message
// (a sane package name and JSON); the rest is logged and dropped.
func (cl *client) clientGMCP(id vm.ConnID, pkg, data string) bool {
	switch strings.ToLower(pkg) {
	case "core.supports.set", "core.supports.add", "core.supports.remove":
		var list []string
		if err := json.Unmarshal([]byte(data), &list); err != nil {
			slog.Debug("bad GMCP supports list", "conn", id, "err", err)
			return false
		}
		if strings.EqualFold(pkg, "core.supports.set") || cl.supports == nil {
			cl.supports = make(map[string]bool)
		}
		for _, item := range list {
			name, _, _ := strings.Cut(strings.TrimSpace(item), " ") // "Room 1": drop the version
			if name == "" || len(cl.supports) >= maxSupports {
				continue
			}
			if strings.EqualFold(pkg, "core.supports.remove") {
				delete(cl.supports, strings.ToLower(name))
			} else {
				cl.supports[strings.ToLower(name)] = true
			}
		}
	case "core.hello":
		slog.Debug("gmcp hello", "conn", id, "data", data[:min(len(data), 256)])
		return cl.forward(id, pkg, data)
	default:
		return cl.forward(id, pkg, data)
	}
	return false
}

// forward checks a client message before the lib sees it: the package name must be
// valid and a non-empty body must be JSON.
func (cl *client) forward(id vm.ConnID, pkg, data string) bool {
	if validPackage(pkg) && (data == "" || json.Valid([]byte(data))) {
		return true
	}
	slog.Debug("gmcp from client dropped", "conn", id, "pkg", pkg[:min(len(pkg), 64)])
	return false
}

func (g *game) SetOption(id vm.ConnID, name, value string) error {
	cl, ok := g.conns[id]
	if !ok {
		return fmt.Errorf("no such connection")
	}
	if err := cl.profile.Set(name, value); err != nil {
		return err
	}
	if cl.set == nil {
		cl.set = make(map[string]bool)
	}
	cl.set[name] = true
	return nil
}

// finish ends an apply: log a lib error and tell the lib's lib_error apply (if it has
// one), then tell the lib about any clients dropped meanwhile. That notification can
// drop more clients, so loop. conn is the connection the apply was for, or 0.
func (g *game) finish(apply string, conn vm.ConnID, err error) {
	if apply != "idle" { // the idle sweep only flushes drops; it is not an apply
		g.cfg.Metrics.Applies.Add(1)
		g.cfg.Metrics.ApplyKinds.Add(1, apply)
		if err != nil {
			g.cfg.Metrics.ApplyErrors.Add(1)
			g.cfg.Metrics.ApplyKindErrs.Add(1, apply)
		}
	}
	g.report(apply, conn, err)
	for len(g.drops) > 0 {
		id := g.drops[0]
		g.drops = g.drops[1:]
		g.sched.RemoveOwner(id)
		g.report("disconnect", id, g.rt.Disconnect(id))
	}
}

// report logs a failed apply and passes it to lib_error. An error from lib_error
// itself is only logged, so it cannot recurse. A failed "secret" apply may hold the
// line the player typed in its message, so lib_error gets a fixed message instead.
func (g *game) report(apply string, conn vm.ConnID, err error) {
	if err == nil {
		return
	}
	slog.Error("lib error", "apply", apply, "conn", conn, "err", err)
	if er, ok := g.rt.(vm.ErrorReporter); ok {
		if apply == "secret" {
			err = errors.New("error while handling a hidden line (message withheld)")
		}
		if e := er.LibError(conn, err); e != nil {
			slog.Error("lib error in lib_error", "err", e)
		}
	}
}

// gradient colours text one letter at a time, from pink through gold to teal.
func gradient(text string) string {
	stops := [][3]float64{{255, 95, 109}, {255, 195, 113}, {71, 232, 208}}
	var b strings.Builder
	n := len(text)
	for i := range n {
		t := float64(i) / float64(max(n-1, 1)) * float64(len(stops)-1)
		k := min(int(t), len(stops)-2)
		f := t - float64(k)
		var c [3]int
		for j := range c {
			c[j] = int(stops[k][j] + (stops[k+1][j]-stops[k][j])*f + 0.5)
		}
		fmt.Fprintf(&b, "{#%02x%02x%02x}%c", c[0], c[1], c[2], text[i])
	}
	return b.String() + "{/}"
}

// Metric is the metric_* efuns' host side (vm.MetricsHost).
func (g *game) Metric(kind, name, label string, v float64) error {
	return g.cfg.Metrics.Lib.Record(kind, name, label, v)
}
