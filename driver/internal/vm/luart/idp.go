package luart

import (
	"fmt"
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// Operator argument limits (doc/contracts/applies.md).
const (
	maxOperatorArgs  = 16
	maxOperatorArg   = 200
	maxIdPUser       = 64
	maxIdPTicket     = 128
	errIdPNotSetUp   = "identity providers are not configured"
	errNotOperatorMd = "not in operator mode"
)

func (r *Runtime) registerIdPEfuns(efuns map[string]lua.LGFunction) {
	efuns["idp_providers"] = r.efunIdPProviders
	efuns["idp_begin"] = r.efunIdPBegin
	efuns["idp_wait"] = r.efunIdPWait
	efuns["idp_password"] = r.efunIdPPassword
	efuns["operator_result"] = r.efunOperatorResult
}

// idpHost is the host, or a raised error when no provider is configured.
func (r *Runtime) idpHost(ls *lua.LState, efun string) vm.IdPHost {
	h, ok := r.host.(vm.IdPHost)
	if !ok || len(h.IdPProviders()) == 0 {
		ls.RaiseError("%s: %s", efun, errIdPNotSetUp)
	}
	return h
}

func (r *Runtime) efunIdPProviders(ls *lua.LState) int {
	out := ls.NewTable()
	if h, ok := r.host.(vm.IdPHost); ok {
		for _, p := range h.IdPProviders() {
			t := ls.NewTable()
			t.RawSetString("name", lua.LString(p.Name))
			t.RawSetString("kind", lua.LString(p.Kind))
			out.Append(t)
		}
	}
	ls.Push(out)
	return 1
}

// validIdP asks valid_idp(caller, provider). Unlike most hooks, no hook means no.
func (r *Runtime) validIdP(ls *lua.LState, efun, provider string) {
	if _, ok := ls.GetField(r.master, "valid_idp").(*lua.LFunction); !ok {
		ls.RaiseError("%s: permission denied", efun)
	}
	if err := r.checkAccess(ls, "valid_idp", "", func(string) error { return nil }, lua.LString(provider)); err != nil {
		ls.RaiseError("%s: %s", efun, err)
	}
}

func claimsTable(ls *lua.LState, c vm.IdPClaims) *lua.LTable {
	t := ls.NewTable()
	t.RawSetString("issuer", lua.LString(c.Issuer))
	t.RawSetString("subject", lua.LString(c.Subject))
	t.RawSetString("name", lua.LString(c.Name))
	return t
}

// efunIdPBegin is idp_begin(provider, id, obj, "method"): later obj:method(info, err).
func (r *Runtime) efunIdPBegin(ls *lua.LState) int {
	provider, id, obj := ls.CheckString(1), vm.ConnID(ls.CheckInt64(2)), ls.CheckTable(3)
	method := checkMethod(ls, obj, 4)
	r.asyncOK(ls, "idp_begin")
	h := r.idpHost(ls, "idp_begin")
	r.validIdP(ls, "idp_begin", provider)
	err := h.IdPBegin(provider, id, callerFile(ls), func(info vm.IdPInfo, code vm.IdPError) error {
		if code != "" {
			return r.callMethod("idp_begin", obj, method, lua.LNil, lua.LString(code))
		}
		t := r.L.NewTable()
		t.RawSetString("url", lua.LString(info.URL))
		t.RawSetString("code", lua.LString(info.Code))
		t.RawSetString("expires_in", lua.LNumber(info.ExpiresIn))
		t.RawSetString("ticket", lua.LString(info.Ticket))
		return r.callMethod("idp_begin", obj, method, t)
	})
	if err != nil {
		ls.RaiseError("idp_begin: %s", err)
	}
	return 0
}

// efunIdPWait is idp_wait(ticket, obj, "method"): later obj:method(claims, err).
func (r *Runtime) efunIdPWait(ls *lua.LState) int {
	ticket, obj := ls.CheckString(1), ls.CheckTable(2)
	if ticket == "" || len(ticket) > maxIdPTicket {
		ls.ArgError(1, "bad ticket")
	}
	method := checkMethod(ls, obj, 3)
	r.asyncOK(ls, "idp_wait")
	h := r.idpHost(ls, "idp_wait")
	err := h.IdPWait(ticket, callerFile(ls), r.claimsDeliver("idp_wait", obj, method))
	if err != nil {
		ls.RaiseError("idp_wait: %s", err)
	}
	return 0
}

func (r *Runtime) claimsDeliver(efun string, obj *lua.LTable, method string) func(vm.IdPClaims, vm.IdPError) error {
	return func(c vm.IdPClaims, code vm.IdPError) error {
		if code != "" {
			return r.callMethod(efun, obj, method, lua.LNil, lua.LString(code))
		}
		return r.callMethod(efun, obj, method, claimsTable(r.L, c))
	}
}

// efunIdPPassword is idp_password(provider, id, username, password, obj, "method").
func (r *Runtime) efunIdPPassword(ls *lua.LState) int {
	provider, id, user := ls.CheckString(1), vm.ConnID(ls.CheckInt64(2)), ls.CheckString(3)
	pass, obj := checkSecret(ls, 4), ls.CheckTable(5)
	if user == "" || len(user) > maxIdPUser || strings.ContainsFunc(user, func(c rune) bool { return c < ' ' || c == 0x7f }) {
		ls.ArgError(3, fmt.Sprintf("username must be 1 to %d bytes with no control characters", maxIdPUser))
	}
	if strings.ContainsRune(pass, 0) {
		ls.ArgError(4, "password must not hold a NUL byte")
	}
	method := checkMethod(ls, obj, 6)
	r.asyncOK(ls, "idp_password")
	h := r.idpHost(ls, "idp_password")
	r.validIdP(ls, "idp_password", provider)
	err := h.IdPPassword(provider, id, user, pass, callerFile(ls), r.claimsDeliver("idp_password", obj, method))
	if err != nil {
		ls.RaiseError("idp_password: %s", err)
	}
	return 0
}

// efunOperatorResult is operator_result(text, ok).
func (r *Runtime) efunOperatorResult(ls *lua.LState) int {
	text, ok := ls.CheckString(1), ls.OptBool(2, true)
	h, isOp := r.host.(vm.OperatorHost)
	if !isOp {
		ls.RaiseError("operator_result: %s", errNotOperatorMd)
	}
	if err := h.OperatorResult(text, ok); err != nil {
		ls.RaiseError("operator_result: %s", err)
	}
	return 0
}

// Operator runs the master's operator(args) apply (vm.OperatorRunner). It returns the
// text the apply returned, or ready false when the lib will call operator_result.
func (r *Runtime) Operator(args []string) (string, bool, error) { //nolint:gocritic // the three results are documented in the comment above
	fn, ok := r.L.GetField(r.master, "operator").(*lua.LFunction)
	if !ok {
		return "", false, fmt.Errorf("the lib has no operator apply")
	}
	if len(args) > maxOperatorArgs {
		return "", false, fmt.Errorf("at most %d arguments", maxOperatorArgs)
	}
	t := r.L.NewTable()
	for _, a := range args {
		if len(a) > maxOperatorArg {
			return "", false, fmt.Errorf("an argument is longer than %d bytes", maxOperatorArg)
		}
		t.Append(lua.LString(a))
	}
	var text string
	var ready bool
	err := r.guard(func() error {
		defer r.observe(fn, "operator")()
		if err := r.L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, r.master, t); err != nil {
			return err
		}
		defer r.L.Pop(1)
		if s, isStr := r.L.Get(-1).(lua.LString); isStr {
			text, ready = string(s), true
		}
		return nil
	})
	return text, ready, err
}
