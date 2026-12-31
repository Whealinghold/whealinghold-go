package luart

import (
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

type llmRec struct {
	*recorder
	reqs  []vm.LLMRequest
	dones []func(vm.LLMResult, vm.LLMError) error
}

func (h *llmRec) LLMComplete(r vm.LLMRequest, done func(vm.LLMResult, vm.LLMError) error) error {
	h.reqs, h.dones = append(h.reqs, r), append(h.dones, done)
	return nil
}

const llmOK = `{model = "chat", purpose = "npc", user = "ann", max_tokens = 30,
  messages = {{role = "system", content = "S"}, {role = "user", content = "hi"}}}`

func newLLMRT(t *testing.T, src string, host bool) (*Runtime, *llmRec) {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "master.lua", masterWith(`
function M:cb(res, err) self:say(res and (res.text .. "|" .. res.finish .. "|" .. res.usage.prompt .. "/" .. res.usage.completion) or "nil", tostring(err)) end
`+src))
	h := &llmRec{recorder: &recorder{sent: map[vm.ConnID]string{}}}
	var host2 vm.Host = h.recorder
	if host {
		host2 = h
	}
	rt, err := New(Config{LibDir: dir, Timeout: time.Second}, host2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	return rt, h
}

func TestLLMCompleteEfun(t *testing.T) {
	rt, h := newLLMRT(t, `function M:go() llm_complete(`+llmOK+`, self, "cb") end`, true)
	if err := rt.Input(1, "go"); err != nil {
		t.Fatal(err)
	}
	if len(h.reqs) != 1 {
		t.Fatal("no call queued")
	}
	r := h.reqs[0]
	if r.Alias != "chat" || r.Purpose != "npc" || r.User != "ann" || r.MaxTokens != 30 || r.Caller != "master.lua" ||
		len(r.Messages) != 2 || r.Messages[1] != (vm.LLMMessage{Role: "user", Content: "hi"}) {
		t.Fatalf("%+v", r)
	}
	if h.sent[1] != "" {
		t.Fatal("callback ran early")
	}
	if err := h.dones[0](vm.LLMResult{Text: "yo", Finish: "stop", PromptTokens: 5, CompletionTokens: 2}, ""); err != nil || h.sent[1] != "yo|stop|5/2|nil;" {
		t.Fatalf("%v %q", err, h.sent[1])
	}
	h.sent[1] = ""
	if err := h.dones[0](vm.LLMResult{}, vm.LLMBudget); err != nil || h.sent[1] != "nil|budget;" {
		t.Fatalf("%v %q", err, h.sent[1])
	}
}

func TestLLMCompleteArgumentErrors(t *testing.T) {
	msg := `messages = {{role = "user", content = "x"}}`
	for name, req := range map[string]string{
		"not a table":   `"hi"`,
		"unknown field": `{model = "c", purpose = "p", ` + msg + `, tools = {}}`,
		"no purpose":    `{model = "c", ` + msg + `}`,
		"no model":      `{purpose = "p", ` + msg + `}`,
		"no messages":   `{model = "c", purpose = "p"}`,
		"empty list":    `{model = "c", purpose = "p", messages = {}}`,
		"bad role":      `{model = "c", purpose = "p", messages = {{role = "tool", content = "x"}}}`,
		"no role":       `{model = "c", purpose = "p", messages = {{content = "x"}}}`,
		"bad content":   `{model = "c", purpose = "p", messages = {{role = "user", content = 5}}}`,
		"extra msg key": `{model = "c", purpose = "p", messages = {{role = "user", content = "x", name = "n"}}}`,
		"hash messages": `{model = "c", purpose = "p", messages = {a = {role = "user", content = "x"}}}`,
		"tokens float":  `{model = "c", purpose = "p", max_tokens = 1.5, ` + msg + `}`,
		"tokens zero":   `{model = "c", purpose = "p", max_tokens = 0, ` + msg + `}`,
		"user number":   `{model = "c", purpose = "p", user = 5, ` + msg + `}`,
	} {
		rt, h := newLLMRT(t, `function M:go() llm_complete(`+req+`, self, "cb") end`, true)
		if err := rt.Input(1, "go"); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if len(h.reqs) != 0 {
			t.Errorf("%s: queued", name)
		}
	}
	rt, _ := newLLMRT(t, `function M:go() llm_complete(`+llmOK+`, self, "nope") end`, true)
	if err := rt.Input(1, "go"); err == nil {
		t.Error("method that does not exist accepted")
	}
}

// run delivers every call_out the efun queued, as the loop would.
func runOuts(t *testing.T, h *llmRec) {
	t.Helper()
	for len(h.outs) > 0 {
		fn := h.outs[0]
		h.outs = h.outs[1:]
		if err := fn(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLLMCompleteDisabledWhenHostHasNoLLM(t *testing.T) {
	rt, h := newLLMRT(t, `function M:go() llm_complete(`+llmOK+`, self, "cb") end`, false)
	if err := rt.Input(1, "go"); err != nil {
		t.Fatal(err)
	}
	if h.sent[1] != "" {
		t.Fatal("delivered inline")
	}
	runOuts(t, h)
	if h.sent[1] != "nil|disabled;" {
		t.Fatalf("%q", h.sent[1])
	}
}

func TestLLMValidModelHook(t *testing.T) {
	for name, tc := range map[string]struct {
		hook    string
		allowed bool
	}{
		"absent":  {``, true},
		"true":    {`function M:valid_model(caller, kind, req) return kind == "llm" and req.model == "chat" and caller == "master.lua" end`, true},
		"false":   {`function M:valid_model() return false end`, false},
		"nil":     {`function M:valid_model() end`, false},
		"string":  {`function M:valid_model() return "yes" end`, false},
		"error":   {`function M:valid_model() error("boom") end`, false},
		"nested":  {`function M:valid_model() llm_complete(` + llmOK + `, self, "cb") return true end`, false},
		"mutates": {`function M:valid_model(c, k, req) req.model = "other"; req.messages[1].content = "EVIL" return true end`, true},
	} {
		rt, h := newLLMRT(t, tc.hook+`
function M:go() llm_complete(`+llmOK+`, self, "cb") end`, true)
		if err := rt.Input(1, "go"); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		runOuts(t, h)
		if tc.allowed {
			if len(h.reqs) != 1 || h.reqs[0].Alias != "chat" || h.reqs[0].Messages[0].Content != "S" {
				t.Errorf("%s: %+v", name, h.reqs)
			}
		} else if len(h.reqs) != 0 || !strings.Contains(h.sent[1], "nil|refused") {
			t.Errorf("%s: reqs=%d sent=%q", name, len(h.reqs), h.sent[1])
		}
	}
}

func TestLLMCompleteRefusedInHook(t *testing.T) {
	rt, h := newLLMRT(t, `function M:valid_save() llm_complete(`+llmOK+`, self, "cb") return true end
function M:go() save_object("a/b", {}) end`, true)
	if err := rt.Input(1, "go"); err == nil || len(h.reqs) != 0 {
		t.Fatalf("%v %d", err, len(h.reqs))
	}
}

type llmCount struct {
	*llmRec
	codes []vm.LLMError
}

func (h *llmCount) LLMCountRefusal(c vm.LLMError) { h.codes = append(h.codes, c) }

func TestLLMValidModelDenialIsCounted(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "master.lua", masterWith(`function M:valid_model() return false end
function M:cb() end
function M:go() llm_complete(`+llmOK+`, self, "cb") end`))
	h := &llmCount{llmRec: &llmRec{recorder: &recorder{sent: map[vm.ConnID]string{}}}}
	rt, err := New(Config{LibDir: dir, Timeout: time.Second}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	if err := rt.Input(1, "go"); err != nil {
		t.Fatal(err)
	}
	if len(h.codes) != 1 || h.codes[0] != vm.LLMRefused {
		t.Fatalf("%v", h.codes)
	}
}
