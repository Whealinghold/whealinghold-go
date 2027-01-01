package luart

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// maxDelaySeconds caps a call_out delay (a year), so the arithmetic cannot overflow.
const maxDelaySeconds = 365 * 24 * 3600

// registerEfuns exposes the driver's functions to the lib. Keep this list in
// step with doc/contracts/efuns.md.
func (r *Runtime) registerEfuns() {
	efuns := map[string]lua.LGFunction{
		// send(id, text): write text to a client.
		"send": func(ls *lua.LState) int {
			r.host.Send(vm.ConnID(ls.CheckInt64(1)), ls.CheckString(2))
			return 0
		},
		// escape(text): make player text safe to embed in markup.
		"escape": func(ls *lua.LState) int {
			ls.Push(lua.LString(render.Escape(ls.CheckString(1))))
			return 1
		},
		// get_option(id, name) / set_option(id, name, value): output options.
		"get_option": func(ls *lua.LState) int {
			v, err := r.host.Option(vm.ConnID(ls.CheckInt64(1)), ls.CheckString(2))
			if err != nil {
				ls.RaiseError("%s", err)
			}
			if name := ls.CheckString(2); name == "width" || name == "height" {
				n, _ := strconv.Atoi(v)
				ls.Push(lua.LNumber(n)) // a number; 0 when the client sent no size
				return 1
			}
			ls.Push(lua.LString(v))
			return 1
		},
		// prompt(id, text): send text, then the marker that ends a prompt line (IAC EOR,
		// IAC GA or nothing, by client). Markup rules and delivery are those of send.
		"prompt": func(ls *lua.LState) int {
			id, text := vm.ConnID(ls.CheckInt64(1)), ls.CheckString(2)
			if p, ok := r.host.(vm.Prompter); ok {
				p.Prompt(id, text)
			} else {
				r.host.Send(id, text)
			}
			return 0
		},
		"set_option": func(ls *lua.LState) int {
			err := r.host.SetOption(vm.ConnID(ls.CheckInt64(1)), ls.CheckString(2), ls.CheckString(3))
			if err != nil {
				ls.RaiseError("%s", err)
			}
			return 0
		},
		// gmcp(id, package, value): send structured data to a client that asked
		// for it. value is a string, number, boolean, nil or table (encoded as
		// JSON). Returns true if sent, false if the client has no GMCP or did not
		// ask for the package, so the lib can send text instead.
		"gmcp": func(ls *lua.LState) int {
			v, err := toJSON(ls.Get(3), 0, r.isObject, "")
			var b []byte
			if err == nil {
				b, err = json.Marshal(v)
			}
			if err != nil {
				ls.RaiseError("gmcp: %s", err)
			}
			sent, err := r.host.GMCP(vm.ConnID(ls.CheckInt64(1)), ls.CheckString(2), string(b))
			if err != nil {
				ls.RaiseError("%s", err)
			}
			ls.Push(lua.LBool(sent))
			return 1
		},
		// json_decode(text): JSON text to a Lua value. Returns nil, message for text
		// that is too long (over 64 KiB), too deep (over 16 levels) or not JSON.
		"json_decode": func(ls *lua.LState) int {
			s := ls.CheckString(1)
			var v any
			err := fmt.Errorf("json_decode: text over %d bytes", maxDecodeJSON)
			if len(s) <= maxDecodeJSON {
				err = json.Unmarshal([]byte(s), &v)
			}
			var lv = lua.LNil
			if err == nil {
				lv, err = toLua(ls, v, 0)
			}
			if err != nil {
				ls.Push(lua.LNil)
				ls.Push(lua.LString(err.Error()))
				return 2
			}
			ls.Push(lv)
			return 1
		},
		// call_out(obj, "method", seconds, ...): later, call obj:method(...) as its
		// own apply on the game loop. The method is looked up when the call runs,
		// so a reload in between takes effect. Returns a handle.
		"call_out": r.efunCallOut,
		// remove_call_out(handle): cancel. Returns true if it was still pending.
		"remove_call_out": func(ls *lua.LState) int {
			ls.Push(lua.LBool(r.cancel(ls.CheckInt64(1), callerFile(ls))))
			return 1
		},
		// remove_call_outs(obj): cancel the pending call_outs on obj that the calling file scheduled.
		// Returns how many. remove_call_out(h) likewise cancels only the calling file's own.
		"remove_call_outs": func(ls *lua.LState) int {
			_, rec := r.checkObject(ls, 1)
			n, file := 0, callerFile(ls)
			for h := range rec.calls {
				if r.cancel(h, file) {
					n++
				}
			}
			ls.Push(lua.LNumber(n))
			return 1
		},
		// save_object, restore_object, list_objects: persistence.
		"save_object":    r.efunSave,
		"restore_object": r.efunRestore,
		"list_objects":   r.efunList,
		// load_object(path) / inherit(path): load a program, return its class.
		"load_object": r.efunLoad,
		"inherit":     r.efunLoad,
		// object_path(obj): the program path the driver made obj from, or nil. The
		// driver records it, so lib code cannot fake it. Works on a dead object.
		"object_path": func(ls *lua.LState) int {
			if _, rec := r.object(ls.Get(1)); rec != nil {
				ls.Push(lua.LString(rec.path))
			} else {
				ls.Push(lua.LNil)
			}
			return 1
		},
		// object_maker(obj): the lib file ("master.lua") whose code called
		// clone_object for obj, or nil. Recorded by the driver like object_path.
		"object_maker": func(ls *lua.LState) int {
			if _, rec := r.object(ls.Get(1)); rec != nil && rec.maker != "" {
				ls.Push(lua.LString(rec.maker))
			} else {
				ls.Push(lua.LNil)
			}
			return 1
		},
		// update(path): reload a program in place; live objects see the change.
		"update": func(ls *lua.LState) int {
			if err := r.reload(ls.CheckString(1)); err != nil {
				ls.RaiseError("%s", err)
			}
			return 0
		},
		// log(text): write to the driver log.
		"log": func(ls *lua.LState) int {
			slog.Info("lib", "text", ls.CheckString(1)) // not "msg": the record already has that key
			return 0
		},
	}
	r.registerObjectEfuns(efuns)
	r.registerAccountEfuns(efuns)
	r.registerHTTPEfuns(efuns)
	r.registerLLMEfuns(efuns)
	r.registerDecideEfuns(efuns)
	r.registerIdPEfuns(efuns)
	r.registerMetricEfuns(efuns)
	for name, fn := range efuns {
		r.L.SetGlobal(name, r.L.NewFunction(fn))
	}
}

func (r *Runtime) efunLoad(ls *lua.LState) int {
	class, err := r.load(ls.CheckString(1))
	if err != nil {
		ls.RaiseError("%s", err)
	}
	ls.Push(class)
	return 1
}

// key normalizes a lib path ("/lode/std/room", "lode/std/room.lua") to "lode/std/room".
func key(path string) string {
	return strings.TrimSuffix(strings.TrimPrefix(path, "/"), ".lua")
}

// load returns the class for path, running its file the first time.
func (r *Runtime) load(path string) (*lua.LTable, error) {
	k := key(path)
	if c, ok := r.classes[k]; ok {
		return c, nil
	}
	if r.loading[k] {
		return nil, fmt.Errorf("inherit cycle through %q", k)
	}
	r.loading[k] = true
	defer delete(r.loading, k)

	c, err := r.exec(k)
	if err != nil {
		return nil, err
	}
	r.classes[k] = c
	r.objEvent("program_load", false)
	return c, nil
}

// exec runs the file for program k and returns the class table it returns.
func (r *Runtime) exec(k string) (*lua.LTable, error) {
	name := k + ".lua"
	if !fs.ValidPath(name) { // rejects "..", empty elements, absolute paths
		return nil, fmt.Errorf("bad path %q", k)
	}
	f, err := r.root.Open(name) // also refuses symlinks that leave the lib
	if err != nil {
		return nil, fmt.Errorf("load %q: %w", k, err)
	}
	defer f.Close()

	fn, err := r.L.Load(f, name)
	if err != nil {
		return nil, err
	}
	env, err := r.fileEnv(k)
	if err != nil {
		return nil, err
	}
	if env != nil {
		r.L.SetFEnv(fn, env)
	}
	if err := r.L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}); err != nil {
		return nil, r.hintConstructor(err, env)
	}
	ret := r.L.Get(-1)
	r.L.Pop(1)
	class, ok := ret.(*lua.LTable)
	if !ok {
		return nil, fmt.Errorf("%s must return a class table, got %s", name, ret.Type())
	}
	if class.RawGetString("__index") == lua.LNil {
		class.RawSetString("__index", class) // so instances find the class's methods
	}
	return class, nil
}

// Reload re-runs a program's file and updates its class table in place. Live
// objects and subclasses keep their identity and see the new code at once. If
// the new file fails (syntax error, runtime error), the old code stays.
func (r *Runtime) Reload(path string) error { return r.guard(func() error { return r.reload(path) }) }

func (r *Runtime) reload(path string) (err error) {
	defer func() {
		if err != nil {
			r.objEvent("reload_error", false)
		} else {
			r.objEvent("reload_ok", false)
		}
	}()
	k := key(path)
	fresh, err := r.exec(k) // run first: nothing changes if it fails
	if err != nil {
		return err
	}
	old, ok := r.classes[k]
	if !ok {
		r.classes[k] = fresh
		return nil
	}

	var keys []lua.LValue
	old.ForEach(func(k, _ lua.LValue) { keys = append(keys, k) })
	for _, k := range keys {
		old.RawSet(k, lua.LNil)
	}
	fresh.ForEach(func(k, v lua.LValue) { old.RawSet(k, v) })
	if old.RawGetString("__index") == fresh {
		old.RawSetString("__index", old)
	}
	r.L.SetMetatable(old, r.L.GetMetatable(fresh))
	return nil
}

const maxCallOutArgs = 16

// efunCallOut is call_out(obj, method, seconds, ...).
func (r *Runtime) efunCallOut(ls *lua.LState) int {
	obj, rec := r.checkObject(ls, 1)
	method := ls.CheckString(2)
	secs := float64(ls.CheckNumber(3))
	if math.IsNaN(secs) || math.IsInf(secs, 0) {
		ls.ArgError(3, "delay must be a finite number")
	}
	if _, ok := ls.GetField(obj, method).(*lua.LFunction); !ok { // catch a typo now, not seconds later
		ls.ArgError(2, fmt.Sprintf("object has no method %q", method))
	}
	var args []lua.LValue
	for i := 4; i <= ls.GetTop(); i++ {
		args = append(args, ls.Get(i))
	}
	if len(args) > maxCallOutArgs {
		ls.ArgError(4, fmt.Sprintf("at most %d arguments", maxCallOutArgs))
	}
	if len(rec.calls) >= maxCallOutsPerObj || len(r.pending) >= maxCallOutsTotal {
		ls.RaiseError("call_out: too many pending call_outs (%d on %s, %d in all)", len(rec.calls), rec.name(), len(r.pending))
	}
	delay := time.Duration(min(max(secs, 0), maxDelaySeconds) * float64(time.Second))

	var h int64
	h, err := r.host.CallOut(0, delay, func() error {
		r.forgetCall(h)
		return r.callMethod("call_out", obj, method, args...)
	})
	if err != nil {
		ls.RaiseError("%s", err)
	}
	r.pending[h] = pendingCall{rec, callerFile(ls)}
	if rec.calls == nil {
		rec.calls = map[int64]struct{}{}
	}
	rec.calls[h] = struct{}{}
	ls.Push(lua.LNumber(h))
	return 1
}

// forgetCall drops call_out h from the indexes (by handle and by object).
func (r *Runtime) forgetCall(h int64) {
	if p, ok := r.pending[h]; ok {
		delete(p.rec.calls, h)
		delete(r.pending, h)
	}
}

// pendingCall is a scheduled call_out: its target and the lib file that scheduled it. Only
// that file may cancel it, so a builder's code cannot stop the lib's timers.
type pendingCall struct {
	rec  *objRec
	file string
}

// cancel removes call_out h if file scheduled it. It reports whether one was still pending.
func (r *Runtime) cancel(h int64, file string) bool {
	if p, ok := r.pending[h]; !ok || p.file != file {
		return false
	}
	r.forgetCall(h)
	return r.host.RemoveCallOut(h)
}

// callMethod runs obj:method(args...) as its own apply, under the time limit.
// The method is looked up now, so it sees any reload since it was scheduled.
func (r *Runtime) callMethod(what string, obj *lua.LTable, method string, args ...lua.LValue) error {
	if _, rec := r.object(obj); rec != nil && rec.dead {
		slog.Debug("dropped a callback for a destructed object", "what", what, "object", rec.name(), "method", method)
		return nil
	}
	return r.guard(func() error {
		fn, ok := r.L.GetField(obj, method).(*lua.LFunction)
		if !ok {
			return fmt.Errorf("%s: object no longer has method %q", what, method)
		}
		defer r.observe(fn, method)()
		return r.L.CallByParam(lua.P{Fn: fn, NRet: 0, Protect: true}, append([]lua.LValue{obj}, args...)...)
	})
}

// fileEnv runs the master's optional prelude(path) and builds the global environment
// for the file of program k: writes stay in the file, reads see the table prelude
// returned and then the shared globals. It is nil (the shared globals) for the master,
// before there is a master, while prelude itself runs, and when there is no prelude.
func (r *Runtime) fileEnv(k string) (*lua.LTable, error) {
	if r.master == nil || k == r.masterKey || r.inPrelude {
		return nil, nil
	}
	fn, ok := r.L.GetField(r.master, "prelude").(*lua.LFunction)
	if !ok {
		return nil, nil
	}
	r.inPrelude = true
	defer func() { r.inPrelude = false }()
	if err := r.nested(fn, 1, r.master, lua.LString(k)); err != nil {
		return nil, fmt.Errorf("prelude(%q): %w", k, err)
	}
	ret := r.L.Get(-1)
	r.L.Pop(1)
	if ret == lua.LNil {
		return nil, nil
	}
	l, ok := ret.(*lua.LTable)
	if !ok || r.L.GetMetatable(l) != lua.LNil {
		return nil, fmt.Errorf("prelude(%q) must return a plain table or nil", k)
	}
	if _, isObj := r.objs.get(l); isObj {
		return nil, fmt.Errorf("prelude(%q) must not return an object", k)
	}
	shared := r.L.NewTable()
	shared.RawSetString("__index", r.L.Get(lua.GlobalsIndex))
	r.L.SetMetatable(l, shared)
	mt := r.L.NewTable()
	mt.RawSetString("__index", l)
	env := r.L.NewTable()
	r.L.SetMetatable(env, mt)
	r.sealEnv(env, l, shared)
	return env, nil
}

// sealEnv closes the ways a file could reach the shared globals from its own environment:
// _G is the environment itself, getfenv and setfenv are refused, getmetatable will not show
// the environment's chain or the string metatable, and string, table and math are copies, so
// `string.rep = nil` changes only this file. Efuns are plain globals, so this is what keeps
// one file from replacing them for everyone.
func (r *Runtime) sealEnv(env, prelude, shared *lua.LTable) {
	globals := r.L.Get(lua.GlobalsIndex)
	env.RawSetString("_G", env)
	refuse := r.L.NewFunction(func(ls *lua.LState) int {
		ls.RaiseError("not available")
		return 0
	})
	env.RawSetString("getfenv", refuse)
	env.RawSetString("setfenv", refuse)
	env.RawSetString("getmetatable", r.L.NewFunction(func(ls *lua.LState) int {
		v := ls.CheckAny(1)
		switch v {
		case env, prelude, shared, globals:
			ls.Push(lua.LNil)
			return 1
		}
		if _, isString := v.(lua.LString); isString {
			ls.Push(lua.LNil)
		} else {
			ls.Push(ls.GetMetatable(v))
		}
		return 1
	}))
	for _, lib := range []string{lua.StringLibName, lua.TabLibName, lua.MathLibName} {
		src, ok := r.L.GetGlobal(lib).(*lua.LTable)
		if !ok {
			continue
		}
		cp := r.L.NewTable()
		src.ForEach(func(k, v lua.LValue) { cp.RawSet(k, v) })
		env.RawSetString(lib, cp)
	}
}
