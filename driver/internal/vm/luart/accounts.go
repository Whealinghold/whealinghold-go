package luart

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// maxSecret is the longest password hash_password and check_password accept.
const maxSecret = 1024

// registerAccountEfuns adds the login and password efuns (doc/contracts/accounts.md).
func (r *Runtime) registerAccountEfuns(efuns map[string]lua.LGFunction) {
	efuns["read_secret"] = r.efunReadSecret
	efuns["hash_password"] = r.efunHashPassword
	efuns["check_password"] = r.efunCheckPassword
	efuns["random_secret"] = func(L *lua.LState) int {
		s, err := secret.Random(L.CheckInt(1))
		if err != nil {
			L.ArgError(1, err.Error())
		}
		L.Push(lua.LString(s))
		return 1
	}
	efuns["digest"] = func(L *lua.LState) int {
		L.Push(lua.LString(secret.Digest(L.CheckString(1))))
		return 1
	}
	efuns["kick"] = func(L *lua.LState) int {
		r.host.Kick(vm.ConnID(L.CheckInt64(1)), L.CheckString(2))
		return 0
	}
	efuns["peer_address"] = func(L *lua.LState) int {
		if a := r.host.PeerAddress(vm.ConnID(L.CheckInt64(1))); a != "" {
			L.Push(lua.LString(a))
		} else {
			L.Push(lua.LNil)
		}
		return 1
	}
	efuns["set_idle_timeout"] = func(L *lua.LState) int {
		id, secs := vm.ConnID(L.CheckInt64(1)), L.CheckNumber(2)
		if secs < 0 || secs > 86400 { // the host checks the lower bound; this keeps the Duration from overflowing
			L.ArgError(2, "seconds must be 0 or from 10 to 86400")
		}
		if err := r.host.SetIdleTimeout(id, time.Duration(float64(secs)*float64(time.Second))); err != nil {
			L.RaiseError("set_idle_timeout: %s", err)
		}
		return 0
	}
	efuns["shutdown"] = func(L *lua.LState) int {
		secs := L.OptNumber(1, 0)
		if secs < 0 || secs > 3600 {
			L.ArgError(1, "seconds must be from 0 to 3600")
		}
		// Unlike valid_save, no hook means no: stopping the game is never open by default.
		if _, ok := L.GetField(r.master, "valid_shutdown").(*lua.LFunction); !ok {
			L.RaiseError("shutdown: permission denied")
		}
		if err := r.checkAccess(L, "valid_shutdown", "", func(string) error { return nil }); err != nil {
			L.RaiseError("shutdown: %s", err)
		}
		if err := r.host.Shutdown(time.Duration(float64(secs) * float64(time.Second))); err != nil {
			L.RaiseError("shutdown: %s", err)
		}
		return 0
	}
	efuns["time"] = func(L *lua.LState) int {
		L.Push(lua.LNumber(r.now().Unix()))
		return 1
	}
	efuns["bind_connection"] = func(L *lua.LState) int {
		id := vm.ConnID(L.CheckInt64(1))
		switch v := L.Get(2).(type) {
		case *lua.LNilType:
			delete(r.bound, id)
		case *lua.LTable:
			r.bound[id] = v
		default:
			L.ArgError(2, "table or nil expected")
		}
		return 0
	}
}

// asyncOK refuses to start background work from inside a valid_* hook, as
// checkAccess does for saving and restoring.
func (r *Runtime) asyncOK(L *lua.LState, efun string) {
	if r.inHook {
		L.RaiseError("%s: not allowed inside a valid_* hook", efun)
	}
}

// checkMethod checks that arg n names a method obj has.
func checkMethod(L *lua.LState, obj *lua.LTable, n int) string {
	m := L.CheckString(n)
	if _, ok := L.GetField(obj, m).(*lua.LFunction); !ok {
		L.ArgError(n, fmt.Sprintf("object has no method %q", m))
	}
	return m
}

func checkSecret(L *lua.LState, n int) string {
	s := L.CheckString(n)
	if s == "" || len(s) > maxSecret {
		L.ArgError(n, fmt.Sprintf("must be 1 to %d bytes", maxSecret))
	}
	return s
}

// efunReadSecret is read_secret(id, prompt, obj, "method"): returns whether the
// client was asked to hide its input. Later obj:method(id, line) runs.
func (r *Runtime) efunReadSecret(L *lua.LState) int {
	id, prompt, obj := vm.ConnID(L.CheckInt64(1)), L.CheckString(2), L.CheckTable(3)
	method := checkMethod(L, obj, 4)
	r.asyncOK(L, "read_secret")
	hidden, err := r.host.ReadSecret(id, prompt, func(line string) error {
		return r.callMethod("read_secret", obj, method, lua.LNumber(id), lua.LString(line))
	})
	if err != nil {
		L.RaiseError("read_secret: %s", err)
	}
	L.Push(lua.LBool(hidden))
	return 1
}

// work queues run on the driver's worker pool and delivers its result to
// obj:method as its own apply. Errors from the pool, like "busy", are raised.
func (r *Runtime) work(L *lua.LState, efun string, obj *lua.LTable, method string, run func() any, deliver func(any) []lua.LValue) {
	err := r.host.Work(run, func(res any) error {
		return r.callMethod(efun, obj, method, deliver(res)...)
	})
	if err != nil {
		L.RaiseError("%s", err)
	}
}

// efunHashPassword is hash_password(secret, obj, "method"). Later
// obj:method(hash, err) runs: hash is nil and err a generic string on failure.
func (r *Runtime) efunHashPassword(L *lua.LState) int {
	pw, obj := checkSecret(L, 1), L.CheckTable(2)
	method := checkMethod(L, obj, 3)
	r.asyncOK(L, "hash_password")
	p := r.argon2
	type result struct {
		hash string
		err  error
	}
	r.work(L, "hash_password", obj, method,
		func() any {
			h, err := secret.Hash(pw, p)
			return result{h, err}
		},
		func(a any) []lua.LValue {
			res := a.(result)
			if res.err != nil {
				slog.Error("hash_password failed") // the cause names no secret, but the lib needs none
				return []lua.LValue{lua.LNil, lua.LString("hash failed")}
			}
			return []lua.LValue{lua.LString(res.hash), lua.LNil}
		})
	return 0
}

// efunCheckPassword is check_password(secret, hash, obj, "method"). Later
// obj:method(ok, rehash, err) runs. A malformed hash gives ok=false, err="bad hash".
func (r *Runtime) efunCheckPassword(L *lua.LState) int {
	pw, phc, obj := checkSecret(L, 1), L.CheckString(2), L.CheckTable(3)
	if len(phc) > maxSecret {
		L.ArgError(2, "hash too long")
	}
	method := checkMethod(L, obj, 4)
	r.asyncOK(L, "check_password")
	p := r.argon2
	type result struct {
		ok, rehash bool
		err        error
	}
	r.work(L, "check_password", obj, method,
		func() any {
			ok, re, err := secret.Verify(pw, phc, p)
			return result{ok, re, err}
		},
		func(a any) []lua.LValue {
			res := a.(result)
			switch {
			case errors.Is(res.err, secret.ErrBadHash):
				return []lua.LValue{lua.LFalse, lua.LFalse, lua.LString("bad hash")}
			case res.err != nil:
				return []lua.LValue{lua.LFalse, lua.LFalse, lua.LString("check failed")}
			}
			return []lua.LValue{lua.LBool(res.ok), lua.LBool(res.rehash), lua.LNil}
		})
	return 0
}

// Connect asks the master to accept a connection. If the master returns a table,
// that table is the connection's login object: it gets the connection's input
// and disconnect until bind_connection moves or removes it.
func (r *Runtime) Connect(id vm.ConnID) error {
	return r.guard(func() error {
		fn, ok := r.L.GetField(r.master, "connect").(*lua.LFunction)
		if !ok {
			return errors.New("master has no connect()")
		}
		defer r.observe(fn, "connect")()
		if err := r.L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, r.master, lua.LNumber(id)); err != nil {
			return err
		}
		ret := r.L.Get(-1)
		r.L.Pop(1)
		if obj, ok := ret.(*lua.LTable); ok {
			r.bound[id] = obj
		}
		return nil
	})
}

// Input sends a line to the connection's login object, or else to the master.
func (r *Runtime) Input(id vm.ConnID, line string) error {
	if obj, ok := r.bound[id]; ok {
		return r.callMethod("input", obj, "input", lua.LString(line))
	}
	return r.call("input", lua.LNumber(id), lua.LString(line))
}

// Disconnect tells the connection's login object, or else the master. The
// binding ends whether or not the apply fails.
func (r *Runtime) Disconnect(id vm.ConnID) error {
	if obj, ok := r.bound[id]; ok {
		delete(r.bound, id)
		return r.callMethod("disconnect", obj, "disconnect")
	}
	return r.call("disconnect", lua.LNumber(id))
}
