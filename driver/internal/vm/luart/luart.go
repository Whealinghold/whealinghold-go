// Package luart is the Lua implementation of vm.Runtime, built on gopher-lua.
// See doc/adr/0003-gopher-lua.md and doc/driver/runtime.md.
//
// A *program* is a Lua file that returns a class table. An *object* is a table
// whose metatable is its class. Lib code is sandboxed (no os, io, load...) and
// every apply runs under a time limit.
package luart

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/applystats"
	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// Config configures the runtime.
type Config struct {
	LibDir      string            // root of the lib
	Master      string            // program path of the master, without .lua; default "master"
	Timeout     time.Duration     // limit for one apply; default 1s
	Memory      int64             // most the heap may grow during one apply, in bytes; default 256 MiB
	Heap        int64             // most the whole heap may hold while lib code runs, in bytes; default 1 GiB
	Argon2      secret.Params     // password hashing cost; the zero value means the OWASP minimum
	Now         func() time.Time  // the clock time() reads; default time.Now
	Stats       *applystats.Stats // times each apply by lib file and function; nil means off
	MaxObjects  int               // most live objects, a soft cap; default 100000
	MaxContents int               // most objects one container holds; default 1024
	// OnAbort, if set, hears of each apply the runtime stopped, with the reason:
	// "timeout", "memory", "heap" or "panic". It runs on the game loop goroutine.
	OnAbort func(reason string)
	// OnObject, if set, hears of object model events: "blueprint", "clone", "destruct",
	// "program_load", "reload_ok", "reload_error", "refused_objects", "refused_contents".
	// live is the live object count, or -1 when the event did not change it.
	OnObject func(event string, live int)
}

// Runtime runs the lib. Like all lib state it belongs to the game loop
// goroutine: an lua.LState is not safe for concurrent use.
type Runtime struct {
	L                       *lua.LState
	host                    vm.Host
	root                    *os.Root // confines file access to the lib directory
	timeout                 time.Duration
	memory                  int64
	heap                    int64
	classes                 map[string]*lua.LTable // loaded programs by path
	objs                    objects                // the object registry: program, maker, containment
	blueprints              map[string]*lua.LTable // program path -> its one blueprint (held strongly)
	bpLoading               map[string]bool        // blueprints whose create() is running
	bpStack                 []string               // the same, in order, for the cycle message
	masterKey               string                 // program path of the master (Config.Master)
	depth                   int                    // nested create/remove/prelude calls in this apply
	tomb                    *lua.LTable            // metatable of destructed objects
	lastGC                  time.Time              // last collection forced at the object cap
	maxObjects, maxContents int
	inPrelude               bool
	loading                 map[string]bool       // programs being loaded now (cycle check)
	master                  *lua.LTable           // the master object
	pending                 map[int64]pendingCall // call_out handle -> who it is for and who scheduled it
	argon2                  secret.Params
	now                     func() time.Time
	bound                   map[vm.ConnID]*lua.LTable // connection -> login object (bind_connection)
	stats                   *applystats.Stats
	onAbort                 func(reason string)
	onObject                func(event string, live int)
	inHook                  bool // a valid_* hook is running; it may not save or restore
}

// Factory returns a vm.Factory for cfg.
func Factory(cfg Config) vm.Factory {
	return func(host vm.Host) (vm.Runtime, error) { return New(cfg, host) }
}

// New loads the lib's master object.
func New(cfg Config, host vm.Host) (*Runtime, error) {
	root, err := os.OpenRoot(cfg.LibDir)
	if err != nil {
		return nil, fmt.Errorf("open lib dir: %w", err)
	}
	if cfg.Master == "" {
		cfg.Master = "master"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = time.Second
	}
	if cfg.Memory <= 0 {
		cfg.Memory = defaultMemory
	}
	if cfg.Heap <= 0 {
		cfg.Heap = defaultHeap
	}
	if cfg.MaxObjects <= 0 {
		cfg.MaxObjects = defaultMaxObjects
	}
	if cfg.MaxContents <= 0 {
		cfg.MaxContents = defaultMaxContents
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	r := &Runtime{
		argon2:   cfg.Argon2,
		now:      cfg.Now,
		stats:    cfg.Stats,
		onAbort:  cfg.OnAbort,
		onObject: cfg.OnObject,
		bound:    map[vm.ConnID]*lua.LTable{},
		// RegistryMaxSize bounds the Lua data stack. There is no heap limit (ADR 0003).
		L:          lua.NewState(lua.Options{SkipOpenLibs: true, RegistryMaxSize: 1 << 20}),
		host:       host,
		root:       root,
		masterKey:  key(cfg.Master),
		timeout:    cfg.Timeout,
		memory:     cfg.Memory,
		heap:       cfg.Heap,
		classes:    map[string]*lua.LTable{},
		loading:    map[string]bool{},
		pending:    map[int64]pendingCall{},
		blueprints: map[string]*lua.LTable{},
		bpLoading:  map[string]bool{},
		maxObjects: cfg.MaxObjects, maxContents: cfg.MaxContents,
	}
	r.openLibs()
	limitStringRep(r.L, r.memory)
	r.registerEfuns()

	err = r.guard(func() error {
		m, err := r.make(r.masterKey, false)
		r.master = m
		return err
	})
	if err != nil {
		r.Close()
		return nil, fmt.Errorf("load master: %w", err)
	}
	return r, nil
}

// Close releases the Lua state and the lib directory.
func (r *Runtime) Close() error {
	r.L.Close()
	r.objs.clear()
	return r.root.Close()
}

// openLibs opens only the safe standard libraries. No os, io, debug or package,
// and the base functions that load code or files are removed.
func (r *Runtime) openLibs() {
	for _, lib := range []struct {
		name string
		open lua.LGFunction
	}{
		{lua.BaseLibName, lua.OpenBase},
		{lua.TabLibName, lua.OpenTable},
		{lua.StringLibName, lua.OpenString},
		{lua.MathLibName, lua.OpenMath},
	} {
		r.L.Push(r.L.NewFunction(lib.open))
		r.L.Push(lua.LString(lib.name))
		r.L.Call(1, 0)
	}
	for _, name := range []string{"dofile", "loadfile", "load", "loadstring", "print", "collectgarbage"} {
		r.L.SetGlobal(name, lua.LNil)
	}
}

// guard runs fn under the apply time and memory limits and turns a Go panic into an error.
func (r *Runtime) guard(fn func() error) (err error) {
	parent, stop := context.WithCancelCause(context.Background())
	ctx, cancel := context.WithTimeout(parent, r.timeout)
	defer cancel()
	defer stop(nil)
	go watch(ctx, stop, heapBytes(), r.memory, r.heap)
	defer func() {
		switch cause := context.Cause(parent); {
		case errors.Is(cause, errMemory):
			err = fmt.Errorf("%w (limit %d MiB)", errMemory, r.memory>>20)
			r.aborted("memory")
		case errors.Is(cause, errHeap):
			err = fmt.Errorf("%w (limit %d MiB)", errHeap, r.heap>>20)
			r.aborted("heap")
		// The VM raises ctx.Err() as a Lua error string, so match its text, not just the clock.
		case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) && strings.Contains(err.Error(), context.DeadlineExceeded.Error()):
			r.aborted("timeout")
		}
	}()
	r.L.SetContext(ctx)
	defer r.L.RemoveContext()
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("lib panic: %v", p)
			r.aborted("panic")
		}
	}()
	return fn()
}

// objEvent tells OnObject of an object model event; withCount adds the live count.
func (r *Runtime) objEvent(event string, withCount bool) {
	if r.onObject == nil {
		return
	}
	live := -1
	if withCount {
		live = r.objs.liveCount()
	}
	r.onObject(event, live)
}

func (r *Runtime) aborted(reason string) {
	if r.onAbort != nil {
		r.onAbort(reason)
	}
}

// call runs an apply on the master object.
func (r *Runtime) call(apply string, args ...lua.LValue) error {
	return r.guard(func() error {
		fn, ok := r.L.GetField(r.master, apply).(*lua.LFunction)
		if !ok {
			return fmt.Errorf("master has no %s()", apply)
		}
		defer r.observe(fn, apply)()
		return r.L.CallByParam(lua.P{Fn: fn, NRet: 0, Protect: true},
			append([]lua.LValue{r.master}, args...)...)
	})
}

// observe starts timing an apply of fn; call the result when it ends. The key is the
// lib file fn was loaded from and the apply name, so it stays small.
func (r *Runtime) observe(fn *lua.LFunction, name string) func() {
	if r.stats == nil {
		return func() {}
	}
	start := time.Now()
	return func() { r.stats.Record(fn.Proto.SourceName+":"+name, time.Since(start)) }
}

// maxErrMsg caps the message lib_error gets.
const maxErrMsg = 1024

var errPos = regexp.MustCompile(`(?s)^([^\s:]+):(\d+): (.*)$`)

// LibError tells the master's lib_error(file, line, message, conn) that an apply
// failed. file and line come from the Lua error ("lode/std/player.lua:12: boom"); they are
// "" and 0 when the error has no position, such as a timeout. A master without
// lib_error() is not told. It runs under the usual time limit; an error here is
// returned to the caller, which only logs it.
func (r *Runtime) LibError(conn vm.ConnID, err error) error {
	if _, ok := r.L.GetField(r.master, "lib_error").(*lua.LFunction); !ok {
		return nil
	}
	msg := err.Error()
	var api *lua.ApiError
	if errors.As(err, &api) {
		if s, ok := api.Object.(lua.LString); ok {
			msg = string(s)
		}
	}
	file, line := "", 0
	if m := errPos.FindStringSubmatch(msg); m != nil {
		file, msg = m[1], m[3]
		_, _ = fmt.Sscan(m[2], &line) // the regexp matched digits only; line stays 0 on overflow
	}
	if len(msg) > maxErrMsg {
		msg = msg[:maxErrMsg]
	}
	return r.call("lib_error", lua.LString(file), lua.LNumber(line), lua.LString(msg), lua.LNumber(conn))
}

// Shutdown tells the master's shutdown(seconds_left) how long is left. A master
// without it is not told.
func (r *Runtime) Shutdown(secondsLeft int) error {
	if _, ok := r.L.GetField(r.master, "shutdown").(*lua.LFunction); !ok {
		return nil
	}
	return r.call("shutdown", lua.LNumber(secondsLeft))
}

// ValidConnect asks the master's valid_connect(ip) whether a client may connect. No
// hook means yes. Anything but true, or an error, means no (doc/contracts/master-object.md).
func (r *Runtime) ValidConnect(ip string) (ok bool, err error) {
	fn, isFn := r.L.GetField(r.master, "valid_connect").(*lua.LFunction)
	if !isFn {
		return true, nil
	}
	err = r.guard(func() error {
		defer r.observe(fn, "valid_connect")()
		r.inHook = true
		defer func() { r.inHook = false }()
		if err := r.L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, r.master, lua.LString(ip)); err != nil {
			return err
		}
		ok = r.L.Get(-1) == lua.LTrue
		r.L.Pop(1)
		return nil
	})
	return ok && err == nil, err
}

// SaveFailed tells the master a queued save did not reach the database. A master
// without save_failed() is not told; the driver log has the failure.
func (r *Runtime) SaveFailed(key, reason string) error {
	if _, ok := r.L.GetField(r.master, "save_failed").(*lua.LFunction); !ok {
		return nil
	}
	return r.call("save_failed", lua.LString(key), lua.LString(reason))
}

// GMCP gives the master's gmcp(self, id, pkg, data) a message from a client; data is
// the raw JSON text (use json_decode). A master without it ignores client GMCP.
func (r *Runtime) GMCP(id vm.ConnID, pkg, data string) error {
	if _, ok := r.L.GetField(r.master, "gmcp").(*lua.LFunction); !ok {
		return nil
	}
	return r.call("gmcp", lua.LNumber(id), lua.LString(pkg), lua.LString(data))
}

func (r *Runtime) Heartbeat() error { return r.call("heartbeat") }

// Resize gives the master's resize(self, id, width, height) a new window size. A
// master without it is not told (the size is still readable with get_option).
func (r *Runtime) Resize(id vm.ConnID, w, h int) error {
	if _, ok := r.L.GetField(r.master, "resize").(*lua.LFunction); !ok {
		return nil
	}
	return r.call("resize", lua.LNumber(id), lua.LNumber(w), lua.LNumber(h))
}

// maxMSSPRead bounds how many pairs of the master's mssp() table are read; the loop
// bounds the rest.
const maxMSSPRead = 256

// MSSP asks the master's mssp(self) for extra server-status variables: a table of
// name to string (numbers are accepted). Other pairs are skipped. A master without it
// has none.
func (r *Runtime) MSSP() (map[string]string, error) {
	fn, ok := r.L.GetField(r.master, "mssp").(*lua.LFunction)
	if !ok {
		return nil, nil
	}
	out := map[string]string{}
	err := r.guard(func() error {
		defer r.observe(fn, "mssp")()
		if err := r.L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, r.master); err != nil {
			return err
		}
		defer r.L.Pop(1)
		t, ok := r.L.Get(-1).(*lua.LTable)
		if !ok {
			return nil
		}
		n := 0
		t.ForEach(func(k, v lua.LValue) {
			ks, kok := k.(lua.LString)
			n++
			if n > maxMSSPRead || !kok {
				return
			}
			switch v := v.(type) {
			case lua.LString:
				out[string(ks)] = string(v)
			case lua.LNumber:
				out[string(ks)] = v.String()
			}
		})
		return nil
	})
	return out, err
}
