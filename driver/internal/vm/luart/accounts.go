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
	efuns["random_secret"] = func(ls *lua.LState) int {
		s, err := secret.Random(ls.CheckInt(1))
		if err != nil {
			ls.ArgError(1, err.Error())
		}
		ls.Push(lua.LString(s))
		return 1
	}
	efuns["digest"] = func(ls *lua.LState) int {
		ls.Push(lua.LString(secret.Digest(ls.CheckString(1))))
		return 1
	}
	efuns["kick"] = func(ls *lua.LState) int {
		r.host.Kick(vm.ConnID(ls.CheckInt64(1)), ls.CheckString(2))
		return 0
	}
	efuns["peer_address"] = func(ls *lua.LState) int {
		if a := r.host.PeerAddress(vm.ConnID(ls.CheckInt64(1))); a != "" {
			ls.Push(lua.LString(a))
		} else {
			ls.Push(lua.LNil)
		}
		return 1
	}
	efuns["set_idle_timeout"] = func(ls *lua.LState) int {
		id, secs := vm.ConnID(ls.CheckInt64(1)), ls.CheckNumber(2)
		if secs < 0 || secs > 86400 { // the host checks the lower bound; this keeps the Duration from overflowing
			ls.ArgError(2, "seconds must be 0 or from 10 to 86400")
		}
		if err := r.host.SetIdleTimeout(id, time.Duration(float64(secs)*float64(time.Second))); err != nil {
			ls.RaiseError("set_idle_timeout: %s", err)
		}
		return 0
	}
	efuns["shutdown"] = func(ls *lua.LState) int {
		secs := ls.OptNumber(1, 0)
		if secs < 0 || secs > 3600 {
			ls.ArgError(1, "seconds must be from 0 to 3600")
		}
		// Unlike valid_save, no hook means no: stopping the game is never open by default.
		if _, ok := ls.GetField(r.master, "valid_shutdown").(*lua.LFunction); !ok {
			ls.RaiseError("shutdown: permission denied")
		}
		if err := r.checkAccess(ls, "valid_shutdown", "", func(string) error { return nil }); err != nil {
			ls.RaiseError("shutdown: %s", err)
		}
		if err := r.host.Shutdown(time.Duration(float64(secs) * float64(time.Second))); err != nil {
			ls.RaiseError("shutdown: %s", err)
		}
		return 0
	}
	efuns["time"] = func(ls *lua.LState) int {
		ls.Push(lua.LNumber(r.now().Unix()))
		return 1
	}
	efuns["bind_connection"] = func(ls *lua.LState) int {
		id := vm.ConnID(ls.CheckInt64(1))
		switch v := ls.Get(2).(type) {
		case *lua.LNilType:
			delete(r.bound, id)
		case *lua.LTable:
			r.bound[id] = v
		default:
			ls.ArgError(2, "table or nil expected")
		}
		return 0
	}
}

// asyncOK refuses to start background work from inside a valid_* hook, as
// checkAccess does for saving and restoring.
func (r *Runtime) asyncOK(ls *lua.LState, efun string) {
	if r.inHook {
		ls.RaiseError("%s: not allowed inside a valid_* hook", efun)
	}
}

// checkMethod checks that arg n names a method obj has.
func checkMethod(ls *lua.LState, obj *lua.LTable, n int) string {
	m := ls.CheckString(n)
	if _, ok := ls.GetField(obj, m).(*lua.LFunction); !ok {
		ls.ArgError(n, fmt.Sprintf("object has no method %q", m))
	}
	return m
}

func checkSecret(ls *lua.LState, n int) string {
	s := ls.CheckString(n)
	if s == "" || len(s) > maxSecret {
		ls.ArgError(n, fmt.Sprintf("must be 1 to %d bytes", maxSecret))
	}
	return s
}

// efunReadSecret is read_secret(id, prompt, obj, "method"): returns whether the
// client was asked to hide its input. Later obj:method(id, line) runs.
func (r *Runtime) efunReadSecret(ls *lua.LState) int {
	id, prompt, obj := vm.ConnID(ls.CheckInt64(1)), ls.CheckString(2), ls.CheckTable(3)
	method := checkMethod(ls, obj, 4)
	r.asyncOK(ls, "read_secret")
	hidden, err := r.host.ReadSecret(id, prompt, func(line string) error {
		return r.callMethod("read_secret", obj, method, lua.LNumber(id), lua.LString(line))
	})
	if err != nil {
		ls.RaiseError("read_secret: %s", err)
	}
	ls.Push(lua.LBool(hidden))
	return 1
}

// work queues run on the driver's worker pool and delivers its result to
// obj:method as its own apply. Errors from the pool, like "busy", are raised.
func (r *Runtime) work(ls *lua.LState, efun string, obj *lua.LTable, method string, run func() any, deliver func(any) []lua.LValue) {
	err := r.host.Work(run, func(res any) error {
		return r.callMethod(efun, obj, method, deliver(res)...)
	})
	if err != nil {
		ls.RaiseError("%s", err)
	}
}

// efunHashPassword is hash_password(secret, obj, "method"). Later
// obj:method(hash, err) runs: hash is nil and err a generic string on failure.
func (r *Runtime) efunHashPassword(ls *lua.LState) int {
	pw, obj := checkSecret(ls, 1), ls.CheckTable(2)
	method := checkMethod(ls, obj, 3)
	r.asyncOK(ls, "hash_password")
	p := r.argon2
	type result struct {
		hash string
		err  error
	}
	r.work(ls, "hash_password", obj, method,
		func() any {
			h, err := secret.Hash(pw, p)
			return result{h, err}
		},
		func(a any) []lua.LValue {
			res, _ := a.(result) // work always hands back the result run built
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
func (r *Runtime) efunCheckPassword(ls *lua.LState) int {
	pw, phc, obj := checkSecret(ls, 1), ls.CheckString(2), ls.CheckTable(3)
	if len(phc) > maxSecret {
		ls.ArgError(2, "hash too long")
	}
	method := checkMethod(ls, obj, 4)
	r.asyncOK(ls, "check_password")
	p := r.argon2
	type result struct {
		ok, rehash bool
		err        error
	}
	r.work(ls, "check_password", obj, method,
		func() any {
			ok, re, err := secret.Verify(pw, phc, p)
			return result{ok, re, err}
		},
		func(a any) []lua.LValue {
			res, _ := a.(result) // work always hands back the result run built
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
