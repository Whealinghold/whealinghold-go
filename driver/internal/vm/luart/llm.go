package luart

import (
	"fmt"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// Fixed shape limits of a request. The operator's alias limits are checked by the driver.
const (
	maxLLMMessages = 32
	maxLLMUser     = 64
	maxLLMContent  = 1 << 20 // keeps one table from filling the lib's memory budget; the alias cap is the real limit
)

// llmWrapperFile is the lib wrapper whose own frames never count as the caller.
const llmWrapperFile = "lode/daemons/llm.lua"

func (r *Runtime) registerLLMEfuns(efuns map[string]lua.LGFunction) {
	efuns["llm_complete"] = r.efunLLMComplete
}

// efunLLMComplete is llm_complete(request, obj, "method") (contracts/llm.md). Bad
// arguments raise. Every policy refusal, including a valid_model denial, is delivered
// as obj:method(nil, code) in a later apply.
func (r *Runtime) efunLLMComplete(ls *lua.LState) int {
	tbl, obj := ls.CheckTable(1), ls.CheckTable(2)
	method := checkMethod(ls, obj, 3)
	r.asyncOK(ls, "llm_complete")
	req := parseLLMRequest(ls, tbl)
	req.Caller = callerFileExcept(ls, llmWrapperFile) // the wrapper would otherwise be every caller
	deliver := func(res vm.LLMResult, code vm.LLMError) error {
		if code != "" {
			return r.callMethod("llm_complete", obj, method, lua.LNil, lua.LString(code))
		}
		out, usage := r.L.NewTable(), r.L.NewTable()
		usage.RawSetString("prompt", lua.LNumber(res.PromptTokens))
		usage.RawSetString("completion", lua.LNumber(res.CompletionTokens))
		out.RawSetString("text", lua.LString(res.Text))
		out.RawSetString("finish", lua.LString(res.Finish))
		out.RawSetString("usage", usage)
		return r.callMethod("llm_complete", obj, method, out)
	}
	refuse := func(code vm.LLMError) {
		if _, err := r.host.CallOut(0, 0, func() error { return deliver(vm.LLMResult{}, code) }); err != nil {
			ls.RaiseError("llm_complete: %s", err)
		}
	}
	h, ok := r.host.(vm.LLMHost)
	if !ok {
		refuse(vm.LLMDisabled)
		return 0
	}
	// The hook gets a fresh copy, so it cannot change what is sent.
	if err := r.checkAccessSkipping(ls, llmWrapperFile, "valid_model", "", func(string) error { return nil }, lua.LString("llm"), llmRequestTable(ls, req)); err != nil {
		if c, ok := r.host.(vm.LLMRefusalCounter); ok {
			c.LLMCountRefusal(vm.LLMRefused)
		}
		refuse(vm.LLMRefused)
		return 0
	}
	if err := h.LLMComplete(req, deliver); err != nil {
		ls.RaiseError("llm_complete: %s", err)
	}
	return 0
}

func llmRequestTable(ls *lua.LState, req vm.LLMRequest) *lua.LTable {
	t, msgs := ls.NewTable(), ls.NewTable()
	for _, m := range req.Messages {
		mt := ls.NewTable()
		mt.RawSetString("role", lua.LString(m.Role))
		mt.RawSetString("content", lua.LString(m.Content))
		msgs.Append(mt)
	}
	t.RawSetString("model", lua.LString(req.Alias))
	t.RawSetString("messages", msgs)
	t.RawSetString("purpose", lua.LString(req.Purpose))
	if req.MaxTokens > 0 {
		t.RawSetString("max_tokens", lua.LNumber(req.MaxTokens))
	}
	if req.User != "" {
		t.RawSetString("user", lua.LString(req.User))
	}
	return t
}

func parseLLMRequest(ls *lua.LState, t *lua.LTable) vm.LLMRequest {
	var req vm.LLMRequest
	havePurpose, haveMessages := false, false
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
		case "max_tokens":
			n, ok := v.(lua.LNumber)
			if !ok || n < 1 || n > 1<<20 || float64(n) != float64(int(n)) {
				ls.ArgError(1, "max_tokens must be a positive integer")
			}
			req.MaxTokens = int(n)
		case "messages":
			req.Messages, haveMessages = parseLLMMessages(ls, v), true
		default:
			ls.ArgError(1, fmt.Sprintf("unknown field %q", k.String()))
		}
	})
	switch {
	case req.Alias == "":
		ls.ArgError(1, "model is required")
	case !havePurpose:
		ls.ArgError(1, "purpose is required")
	case !haveMessages:
		ls.ArgError(1, "messages is required")
	}
	return req
}

func parseLLMMessages(ls *lua.LState, v lua.LValue) []vm.LLMMessage {
	mt, ok := v.(*lua.LTable)
	if !ok || mt.Len() < 1 || mt.Len() > maxLLMMessages {
		ls.ArgError(1, fmt.Sprintf("messages must be a list of 1 to %d entries", maxLLMMessages))
	}
	var msgs []vm.LLMMessage
	for i := 1; i <= mt.Len(); i++ {
		msgs = append(msgs, parseLLMMessage(ls, mt.RawGetInt(i)))
	}
	if mt.Len() != countKeys(mt) {
		ls.ArgError(1, "messages must be a list")
	}
	return msgs
}

func parseLLMMessage(ls *lua.LState, v lua.LValue) vm.LLMMessage {
	t, ok := v.(*lua.LTable)
	if !ok {
		ls.ArgError(1, "a message must be {role = ..., content = ...}")
	}
	var m vm.LLMMessage
	t.ForEach(func(k, val lua.LValue) {
		s, isStr := val.(lua.LString)
		switch k.String() {
		case "role":
			if !isStr || (s != "system" && s != "user" && s != "assistant") {
				ls.ArgError(1, "role must be system, user or assistant")
			}
			m.Role = string(s)
		case "content":
			if !isStr || len(s) > maxLLMContent {
				ls.ArgError(1, "content must be a string")
			}
			m.Content = string(s)
		default:
			ls.ArgError(1, fmt.Sprintf("unknown message field %q", k.String()))
		}
	})
	if m.Role == "" {
		ls.ArgError(1, "a message needs a role")
	}
	return m
}
