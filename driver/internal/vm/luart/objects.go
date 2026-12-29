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
			v, err := toJSON(ls.Get(3), 0)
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
			h := ls.CheckInt64(1)
			delete(r.pending, h)
			ls.Push(lua.LBool(r.host.RemoveCallOut(h)))
			return 1
		},
		// remove_call_outs(obj): cancel every pending call_out on obj. Returns how many.
		"remove_call_outs": func(ls *lua.LState) int {
			obj := ls.CheckTable(1)
			n := 0
			for h, o := range r.pending {
				if o == obj {
					delete(r.pending, h)
					if r.host.RemoveCallOut(h) {
						n++
					}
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
		// clone_object(path): new object of a program; calls its create().
		"clone_object": func(ls *lua.LState) int {
			obj, err := r.clone(ls.CheckString(1))
			if err != nil {
				ls.RaiseError("%s", err)
			}
			ls.Push(obj)
			return 1
		},
		// object_path(obj): the program path clone_object made obj from, or nil. The
		// driver records it, so lib code cannot fake it.
		"object_path": func(ls *lua.LState) int {
			if o, ok := r.origins.get(ls.CheckTable(1)); ok {
				ls.Push(lua.LString(o.path))
			} else {
				ls.Push(lua.LNil)
			}
			return 1
		},
		// object_maker(obj): the lib file ("master.lua") whose code called
		// clone_object for obj, or nil. Recorded by the driver like object_path.
		"object_maker": func(ls *lua.LState) int {
			if o, ok := r.origins.get(ls.CheckTable(1)); ok && o.maker != "" {
				ls.Push(lua.LString(o.maker))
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
	r.registerAccountEfuns(efuns)
	r.registerHTTPEfuns(efuns)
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

// key normalizes a lib path ("/std/room", "std/room.lua") to "std/room".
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
	if err := r.L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}); err != nil {
		return nil, err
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

// clone makes a new object of program path and calls its create().
func (r *Runtime) clone(path string) (*lua.LTable, error) {
	class, err := r.load(path)
	if err != nil {
		return nil, err
	}
	obj := r.L.NewTable()
	r.L.SetMetatable(obj, class)
	r.origins.set(obj, key(path), callerFile(r.L)) // the file that called clone_object
	if r.master == nil && key(path) == "master" {
		r.master = obj // create() may save or list: the valid_* hooks need the master to exist
	}
	if create, ok := r.L.GetField(obj, "create").(*lua.LFunction); ok {
		if err := r.L.CallByParam(lua.P{Fn: create, NRet: 0, Protect: true}, obj); err != nil {
			return nil, err
		}
	}
	return obj, nil
}

// Reload re-runs a program's file and updates its class table in place. Live
// objects and subclasses keep their identity and see the new code at once. If
// the new file fails (syntax error, runtime error), the old code stays.
func (r *Runtime) Reload(path string) error { return r.guard(func() error { return r.reload(path) }) }

func (r *Runtime) reload(path string) error {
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
	obj, method := ls.CheckTable(1), ls.CheckString(2)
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
	delay := time.Duration(min(max(secs, 0), maxDelaySeconds) * float64(time.Second))

	var h int64
	h, err := r.host.CallOut(0, delay, func() error {
		delete(r.pending, h)
		return r.callMethod("call_out", obj, method, args...)
	})
	if err != nil {
		ls.RaiseError("%s", err)
	}
	r.pending[h] = obj
	ls.Push(lua.LNumber(h))
	return 1
}

// callMethod runs obj:method(args...) as its own apply, under the time limit.
// The method is looked up now, so it sees any reload since it was scheduled.
func (r *Runtime) callMethod(what string, obj *lua.LTable, method string, args ...lua.LValue) error {
	return r.guard(func() error {
		fn, ok := r.L.GetField(obj, method).(*lua.LFunction)
		if !ok {
			return fmt.Errorf("%s: object no longer has method %q", what, method)
		}
		defer r.observe(fn, method)()
		return r.L.CallByParam(lua.P{Fn: fn, NRet: 0, Protect: true}, append([]lua.LValue{obj}, args...)...)
	})
}
