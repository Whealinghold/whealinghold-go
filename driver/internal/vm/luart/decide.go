package luart

import (
	"fmt"
	"math"
	"slices"
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

func (r *Runtime) registerDecideEfuns(efuns map[string]lua.LGFunction) {
	efuns["decide"] = r.efunDecide
}

// efunDecide is decide(request, obj, "method") (contracts/decide.md). Bad arguments
// raise. Every policy refusal, including a valid_model denial, is delivered as
// obj:method(nil, code) in a later apply.
func (r *Runtime) efunDecide(ls *lua.LState) int {
	tbl, obj := ls.CheckTable(1), ls.CheckTable(2)
	method := checkMethod(ls, obj, 3)
	r.asyncOK(ls, "decide")
	req := parseDecideRequest(ls, tbl)
	req.Caller = callerFile(ls)
	deliver := func(res vm.DecideResult, code vm.LLMError) error {
		if code != "" {
			return r.callMethod("decide", obj, method, lua.LNil, lua.LString(code))
		}
		out, answers, usage := r.L.NewTable(), r.L.NewTable(), r.L.NewTable()
		for id, a := range res.Answers {
			answers.RawSetString(id, decideAnswerTable(r.L, a))
		}
		usage.RawSetString("input", lua.LNumber(res.Input))
		out.RawSetString("answers", answers)
		out.RawSetString("usage", usage)
		return r.callMethod("decide", obj, method, out)
	}
	refuse := func(code vm.LLMError) {
		if _, err := r.host.CallOut(0, 0, func() error { return deliver(vm.DecideResult{}, code) }); err != nil {
			ls.RaiseError("decide: %s", err)
		}
	}
	h, ok := r.host.(vm.DecideHost)
	if !ok {
		refuse(vm.LLMDisabled)
		return 0
	}
	// A bad alias or a local_only mismatch is refused before the hook sees the call.
	if pc, ok := r.host.(vm.DecidePrechecker); ok && pc.DecidePrecheck(req) != "" {
		if err := h.Decide(req, deliver); err != nil {
			ls.RaiseError("decide: %s", err)
		}
		return 0
	}
	// The hook gets a fresh copy with no state text, so it cannot change what is sent.
	hookReq := ls.NewTable()
	hookReq.RawSetString("model", lua.LString(req.Alias))
	hookReq.RawSetString("purpose", lua.LString(req.Purpose))
	hookReq.RawSetString("user", lua.LString(req.User))
	hookReq.RawSetString("local_only", lua.LBool(req.LocalOnly))
	hookReq.RawSetString("n_questions", lua.LNumber(len(req.Questions)))
	hookReq.RawSetString("state_len", lua.LNumber(len(req.State)))
	if err := r.checkAccess(ls, "valid_model", "", func(string) error { return nil }, lua.LString("decide"), hookReq); err != nil {
		if c, ok := r.host.(vm.DecideRefusalCounter); ok {
			c.DecideCountRefusal(vm.LLMRefused)
		}
		refuse(vm.LLMRefused)
		return 0
	}
	if err := h.Decide(req, deliver); err != nil {
		ls.RaiseError("decide: %s", err)
	}
	return 0
}

// decideAnswerTable turns a checked answer into {value, probs | p | confidence}.
func decideAnswerTable(ls *lua.LState, a vm.DecideAnswer) *lua.LTable {
	t := ls.NewTable()
	switch v := a.Value.(type) {
	case bool:
		t.RawSetString("value", lua.LBool(v))
	case string:
		t.RawSetString("value", lua.LString(v))
	case float64:
		t.RawSetString("value", lua.LNumber(v))
	}
	if a.P != nil {
		t.RawSetString("p", lua.LNumber(*a.P))
	}
	if a.Confidence != nil {
		t.RawSetString("confidence", lua.LNumber(*a.Confidence))
	}
	if a.Probs != nil {
		pt := ls.NewTable()
		for k, v := range a.Probs {
			pt.RawSetString(k, lua.LNumber(v))
		}
		t.RawSetString("probs", pt)
	}
	return t
}

func parseDecideRequest(ls *lua.LState, t *lua.LTable) vm.DecideRequest {
	var req vm.DecideRequest
	haveState, havePurpose, haveQuestions := false, false, false
	t.ForEach(func(k, v lua.LValue) {
		key, _ := k.(lua.LString)
		switch string(key) {
		case "model":
			s, ok := v.(lua.LString)
			if !ok || s == "" {
				ls.ArgError(1, "model must be an alias name")
			}
			req.Alias = string(s)
		case "purpose":
			s, ok := v.(lua.LString)
			if !ok || s == "" {
				ls.ArgError(1, "purpose must be a string")
			}
			req.Purpose, havePurpose = string(s), true
		case "user":
			s, ok := v.(lua.LString)
			if !ok || len(s) > maxLLMUser {
				ls.ArgError(1, fmt.Sprintf("user must be a string of up to %d bytes", maxLLMUser))
			}
			req.User = string(s)
		case "local_only":
			b, ok := v.(lua.LBool)
			if !ok {
				ls.ArgError(1, "local_only must be a boolean")
			}
			req.LocalOnly = bool(b)
		case "state":
			s, ok := v.(lua.LString)
			if !ok || len(s) > vm.MaxDecideState || !utf8.ValidString(string(s)) || slices.Contains([]byte(s), 0) {
				ls.ArgError(1, "state must be a string of valid UTF-8 without NUL")
			}
			req.State, haveState = string(s), true
		case "questions":
			qt, ok := v.(*lua.LTable)
			if !ok {
				ls.ArgError(1, "questions must be a table of id to question")
			}
			req.Questions, haveQuestions = parseDecideQuestions(ls, qt), true
		default:
			ls.ArgError(1, fmt.Sprintf("unknown field %q", k.String()))
		}
	})
	switch {
	case req.Alias == "":
		ls.ArgError(1, "model is required")
	case !havePurpose:
		ls.ArgError(1, "purpose is required")
	case !haveState:
		ls.ArgError(1, "state is required")
	case !haveQuestions:
		ls.ArgError(1, "questions is required")
	}
	return req
}

// parseDecideQuestion reads the fields of one question into q.
func parseDecideQuestion(ls *lua.LState, q *vm.DecideQuestion, fk, fv lua.LValue) {
	switch fk.String() {
	case "type":
		s, ok := fv.(lua.LString)
		if !ok {
			ls.ArgError(1, "a question type must be a string")
		}
		q.Type = string(s)
	case "options":
		ot, ok := fv.(*lua.LTable)
		if !ok || ot.Len() > vm.MaxDecideOptions || ot.Len() != countKeys(ot) {
			ls.ArgError(1, "options must be a list of strings")
		}
		for i := 1; i <= ot.Len(); i++ {
			s, ok := ot.RawGetInt(i).(lua.LString)
			if !ok {
				ls.ArgError(1, "options must be a list of strings")
			}
			q.Options = append(q.Options, string(s))
		}
	case "min", "max":
		n, ok := fv.(lua.LNumber)
		if !ok || math.IsNaN(float64(n)) || math.IsInf(float64(n), 0) {
			ls.ArgError(1, "min and max must be finite numbers")
		}
		if fk.String() == "min" {
			q.Min = float64(n)
		} else {
			q.Max = float64(n)
		}
	default:
		ls.ArgError(1, fmt.Sprintf("unknown question field %q", fk.String()))
	}
}

func parseDecideQuestions(ls *lua.LState, t *lua.LTable) []vm.DecideQuestion {
	var qs []vm.DecideQuestion
	t.ForEach(func(k, v lua.LValue) {
		id, ok := k.(lua.LString)
		qt, ok2 := v.(*lua.LTable)
		if !ok || !ok2 {
			ls.ArgError(1, "a question must be id = {type = ...}")
		}
		if len(qs) >= vm.MaxDecideQuestions {
			ls.ArgError(1, "too many questions")
		}
		q := vm.DecideQuestion{ID: string(id)}
		qt.ForEach(func(fk, fv lua.LValue) { parseDecideQuestion(ls, &q, fk, fv) })
		qs = append(qs, q)
	})
	slices.SortFunc(qs, func(a, b vm.DecideQuestion) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		}
		return 0
	})
	if err := vm.CheckQuestions(qs); err != nil {
		ls.ArgError(1, err.Error())
	}
	return qs
}
