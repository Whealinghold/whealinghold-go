package luart

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
)

// efunSave is save_object(key, table).
func (r *Runtime) efunSave(ls *lua.LState) int {
	key, val := ls.CheckString(1), ls.CheckTable(2)
	if err := r.checkAccess(ls, "valid_save", key, store.CheckKey); err != nil {
		ls.RaiseError("save_object: %s", err)
	}
	v, err := toJSON(val, 0, r.isObject, "")
	var b []byte
	if err == nil {
		b, err = json.Marshal(v)
	}
	if err == nil && len(b) > store.MaxData {
		err = store.ErrTooBig
	}
	if err == nil {
		err = r.host.Save(key, b)
	}
	if err != nil {
		ls.RaiseError("save_object: %s", err)
	}
	return 0
}

// efunRestore is restore_object(key, obj, "method"). Later, as its own apply,
// the driver calls obj:method(key, data, err): data is the saved table, or nil
// if nothing was saved; err is nil unless the read failed.
func (r *Runtime) efunRestore(ls *lua.LState) int {
	key, obj, method := ls.CheckString(1), ls.CheckTable(2), ls.CheckString(3)
	if _, ok := ls.GetField(obj, method).(*lua.LFunction); !ok {
		ls.ArgError(3, fmt.Sprintf("object has no method %q", method))
	}
	if err := r.checkAccess(ls, "valid_restore", key, store.CheckKey); err != nil {
		ls.RaiseError("restore_object: %s", err)
	}
	err := r.host.Load(key, func(data []byte, found bool, lerr error) error {
		var val = lua.LNil
		if lerr == nil && found {
			val, lerr = fromJSON(r.L, data)
		}
		var errv = lua.LNil
		if lerr != nil {
			errv, val = lua.LString(lerr.Error()), lua.LNil
		}
		return r.callMethod("restore_object", obj, method, lua.LString(key), val, errv)
	})
	if err != nil {
		ls.RaiseError("restore_object: %s", err)
	}
	return 0
}

// efunList is list_objects(prefix, obj, "method"). Later, as its own apply, the
// driver calls obj:method(prefix, keys, err): keys is a sorted array of the
// saved keys that start with prefix; err is a string if the listing failed.
func (r *Runtime) efunList(ls *lua.LState) int {
	prefix, obj, method := ls.CheckString(1), ls.CheckTable(2), ls.CheckString(3)
	if _, ok := ls.GetField(obj, method).(*lua.LFunction); !ok {
		ls.ArgError(3, fmt.Sprintf("object has no method %q", method))
	}
	if err := r.checkAccess(ls, "valid_list", prefix, store.CheckPrefix); err != nil {
		ls.RaiseError("list_objects: %s", err)
	}
	err := r.host.List(prefix, func(keys []string, lerr error) error {
		var list, errv = lua.LNil, lua.LNil
		if lerr != nil {
			errv = lua.LString(lerr.Error())
		} else {
			t := r.L.CreateTable(len(keys), 0)
			for i, k := range keys {
				t.RawSetInt(i+1, lua.LString(k))
			}
			list = t
		}
		return r.callMethod("list_objects", obj, method, lua.LString(prefix), list, errv)
	})
	if err != nil {
		ls.RaiseError("list_objects: %s", err)
	}
	return 0
}

// checkAccess validates key, then asks the master's hook (valid_save or
// valid_restore, or valid_clone and valid_destruct with args) whether the calling code may use it. No hook means yes. A hook
// that returns anything but true, or that fails, means no: it fails closed.
// See doc/contracts/master-object.md.
func (r *Runtime) checkAccess(ls *lua.LState, hook, key string, valid func(string) error, args ...lua.LValue) error {
	return r.checkAccessSkipping(ls, "", hook, key, valid, args...)
}

// checkAccessSkipping is checkAccess where the caller named to the hook is the first lib
// file on the stack other than skip (a wrapper such as lode/daemons/llm.lua).
func (r *Runtime) checkAccessSkipping(ls *lua.LState, skip, hook, key string, valid func(string) error, args ...lua.LValue) error {
	if err := valid(key); err != nil {
		return err
	}
	if r.inHook {
		return fmt.Errorf("not allowed inside a %s hook", hook)
	}
	fn, ok := ls.GetField(r.master, hook).(*lua.LFunction)
	if !ok {
		return nil
	}
	caller := callerFileExcept(ls, skip)
	if args == nil {
		args = []lua.LValue{lua.LString(key)} // the hook gets the key unless the caller passes something else, such as an object
	}
	r.inHook = true
	err := ls.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, append([]lua.LValue{r.master, lua.LString(caller)}, args...)...)
	r.inHook = false
	if err != nil {
		slog.Error("lib error", "hook", hook, "caller", caller, "key", key, "err", err)
		return fmt.Errorf("denied: %s failed", hook)
	}
	ret := ls.Get(-1)
	ls.Pop(1)
	if ret != lua.LTrue {
		slog.Warn("lib access denied", "hook", hook, "caller", caller, "key", key)
		return fmt.Errorf("permission denied for %q", key)
	}
	return nil
}

// callerFile is the lib file ("lode/std/player.lua") of the nearest Lua function on
// the stack, which is the code that called the efun. The driver sets that name
// when it loads a file, and the lib has no load(), so lib code cannot forge it.
// It looks past Go frames such as pcall. It returns "" if there is none.
func callerFile(ls *lua.LState) string { return callerFileExcept(ls, "") }

// callerFileExcept is callerFile that skips frames from the file skip.
func callerFileExcept(ls *lua.LState, skip string) string {
	for level := 1; ; level++ {
		dbg, ok := ls.GetStack(level)
		if !ok {
			return ""
		}
		if _, err := ls.GetInfo("S", dbg, lua.LNil); err == nil && dbg.Source != "" && dbg.Source != skip {
			return dbg.Source
		}
	}
}

// fromJSON is the reverse of toJSON: objects and arrays become tables, null
// becomes nil. It is what restore_object hands to the lib.
func fromJSON(ls *lua.LState, b []byte) (lua.LValue, error) {
	var v any
	if err := json.NewDecoder(bytes.NewReader(b)).Decode(&v); err != nil {
		return nil, fmt.Errorf("saved data is not valid JSON: %w", err)
	}
	return toLua(ls, v, 0)
}

func toLua(ls *lua.LState, v any, depth int) (lua.LValue, error) {
	if depth > maxJSONDepth {
		return nil, fmt.Errorf("saved data nested too deeply")
	}
	switch v := v.(type) {
	case nil:
		return lua.LNil, nil
	case bool:
		return lua.LBool(v), nil
	case float64:
		return lua.LNumber(v), nil
	case string:
		return lua.LString(v), nil
	case []any:
		t := ls.CreateTable(len(v), 0)
		for i, x := range v {
			lv, err := toLua(ls, x, depth+1)
			if err != nil {
				return nil, err
			}
			t.RawSetInt(i+1, lv)
		}
		return t, nil
	case map[string]any:
		t := ls.CreateTable(0, len(v))
		for k, x := range v {
			lv, err := toLua(ls, x, depth+1)
			if err != nil {
				return nil, err
			}
			t.RawSetString(k, lv)
		}
		return t, nil
	}
	return nil, fmt.Errorf("unexpected %T in saved data", v)
}
