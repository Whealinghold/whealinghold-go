package luart

import (
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

type decRec struct {
	*recorder
	reqs  []vm.DecideRequest
	dones []func(vm.DecideResult, vm.LLMError) error
	codes []vm.LLMError
	pre   vm.LLMError
}

func (h *decRec) Decide(r vm.DecideRequest, done func(vm.DecideResult, vm.LLMError) error) error {
	h.reqs, h.dones = append(h.reqs, r), append(h.dones, done)
	return nil
}
func (h *decRec) DecidePrecheck(vm.DecideRequest) vm.LLMError { return h.pre }
func (h *decRec) DecideCountRefusal(c vm.LLMError)            { h.codes = append(h.codes, c) }

const decOK = `{model = "judge", purpose = "triage", user = "ann", local_only = true, state = "PLAYER TEXT",
  questions = {topic = {type = "choice", options = {"bug", "idea"}}, abuse = {type = "boolean"},
  anger = {type = "score", min = 0, max = 100}}}`

func newDecRT(t *testing.T, src string, host bool) (*Runtime, *decRec) {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "master.lua", masterWith(`
function M:cb(res, err)
  if err then self:say("nil", err) return end
  local a = res.answers
  self:say(tostring(a.topic.value), tostring(a.topic.probs and a.topic.probs.bug), tostring(a.abuse.value), tostring(a.abuse.p), tostring(a.anger.value), tostring(a.anger.confidence), tostring(res.usage.input))
end
`+src))
	h := &decRec{recorder: &recorder{sent: map[vm.ConnID]string{}}}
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

func (h *decRec) outsRun(t *testing.T) {
	t.Helper()
	for len(h.outs) > 0 {
		fn := h.outs[0]
		h.outs = h.outs[1:]
		if err := fn(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDecideEfun(t *testing.T) {
	rt, h := newDecRT(t, `function M:go() decide(`+decOK+`, self, "cb") end`, true)
	if err := rt.Input(1, "go"); err != nil {
		t.Fatal(err)
	}
	if len(h.reqs) != 1 {
		t.Fatal("no call queued")
	}
	r := h.reqs[0]
	if r.Alias != "judge" || r.Purpose != "triage" || r.User != "ann" || !r.LocalOnly || r.State != "PLAYER TEXT" || r.Caller != "master.lua" ||
		len(r.Questions) != 3 || r.Questions[0].ID != "abuse" || r.Questions[1].ID != "anger" || r.Questions[1].Max != 100 ||
		r.Questions[2].ID != "topic" || len(r.Questions[2].Options) != 2 {
		t.Fatalf("%+v", r)
	}
	p, c := 0.9, 0.5
	res := vm.DecideResult{Input: 12, Answers: map[string]vm.DecideAnswer{
		"topic": {Value: "bug", Probs: map[string]float64{"bug": 0.7}},
		"abuse": {Value: false, P: &p},
		"anger": {Value: 35.0, Confidence: &c},
	}}
	if err := h.dones[0](res, ""); err != nil || h.sent[1] != "bug|0.7|false|0.9|35|0.5|12;" {
		t.Fatalf("%v %q", err, h.sent[1])
	}
	h.sent[1] = ""
	res.Answers = map[string]vm.DecideAnswer{"topic": {Value: "idea"}, "abuse": {Value: true}, "anger": {Value: 1.0}}
	if err := h.dones[0](res, ""); err != nil || h.sent[1] != "idea|nil|true|nil|1|nil|12;" {
		t.Fatalf("absent probabilities are nil: %v %q", err, h.sent[1])
	}
	h.sent[1] = ""
	if err := h.dones[0](vm.DecideResult{}, vm.LLMNotLocal); err != nil || h.sent[1] != "nil|not_local;" {
		t.Fatalf("%v %q", err, h.sent[1])
	}
}

func TestDecideArgumentErrors(t *testing.T) {
	base := func(extra string) string {
		return `{model = "j", purpose = "p", state = "s", questions = {a = {type = "boolean"}}` + extra + `}`
	}
	for name, req := range map[string]string{
		"not a table":    `"hi"`,
		"unknown field":  base(`, tools = {}`),
		"no purpose":     `{model = "j", state = "s", questions = {a = {type = "boolean"}}}`,
		"no model":       `{purpose = "p", state = "s", questions = {a = {type = "boolean"}}}`,
		"no state":       `{model = "j", purpose = "p", questions = {a = {type = "boolean"}}}`,
		"no questions":   `{model = "j", purpose = "p", state = "s"}`,
		"empty":          `{model = "j", purpose = "p", state = "s", questions = {}}`,
		"local string":   base(`, local_only = "yes"`),
		"user number":    base(`, user = 5`),
		"state number":   `{model = "j", purpose = "p", state = 5, questions = {a = {type = "boolean"}}}`,
		"state NUL":      `{model = "j", purpose = "p", state = "a\0b", questions = {a = {type = "boolean"}}}`,
		"state utf8":     `{model = "j", purpose = "p", state = "\255", questions = {a = {type = "boolean"}}}`,
		"list questions": `{model = "j", purpose = "p", state = "s", questions = {{type = "boolean"}}}`,
		"bad id":         `{model = "j", purpose = "p", state = "s", questions = {Bad = {type = "boolean"}}}`,
		"no type":        `{model = "j", purpose = "p", state = "s", questions = {a = {}}}`,
		"bad type":       `{model = "j", purpose = "p", state = "s", questions = {a = {type = "text"}}}`,
		"extra field":    `{model = "j", purpose = "p", state = "s", questions = {a = {type = "boolean", x = 1}}}`,
		"no options":     `{model = "j", purpose = "p", state = "s", questions = {a = {type = "choice"}}}`,
		"dup options":    `{model = "j", purpose = "p", state = "s", questions = {a = {type = "choice", options = {"x", "x"}}}}`,
		"option number":  `{model = "j", purpose = "p", state = "s", questions = {a = {type = "choice", options = {1}}}}`,
		"option ctrl":    `{model = "j", purpose = "p", state = "s", questions = {a = {type = "choice", options = {"a\nb"}}}}`,
		"option empty":   `{model = "j", purpose = "p", state = "s", questions = {a = {type = "choice", options = {""}}}}`,
		"score no max":   `{model = "j", purpose = "p", state = "s", questions = {a = {type = "score", min = 0}}}`,
		"score order":    `{model = "j", purpose = "p", state = "s", questions = {a = {type = "score", min = 5, max = 1}}}`,
		"score nan":      `{model = "j", purpose = "p", state = "s", questions = {a = {type = "score", min = 0, max = 0/0}}}`,
		"score inf":      `{model = "j", purpose = "p", state = "s", questions = {a = {type = "score", min = 0, max = 1/0}}}`,
	} {
		rt, h := newDecRT(t, `function M:go() decide(`+req+`, self, "cb") end`, true)
		if err := rt.Input(1, "go"); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if len(h.reqs) != 0 {
			t.Errorf("%s: queued", name)
		}
	}
	rt, _ := newDecRT(t, `function M:go() decide(`+decOK+`, self, "nope") end`, true)
	if err := rt.Input(1, "go"); err == nil {
		t.Error("method that does not exist accepted")
	}
}

func TestDecideDisabledWhenHostHasNone(t *testing.T) {
	rt, h := newDecRT(t, `function M:go() decide(`+decOK+`, self, "cb") end`, false)
	if err := rt.Input(1, "go"); err != nil {
		t.Fatal(err)
	}
	if h.sent[1] != "" {
		t.Fatal("delivered inline")
	}
	h.outsRun(t)
	if h.sent[1] != "nil|disabled;" {
		t.Fatalf("%q", h.sent[1])
	}
}

func TestDecideValidModelHook(t *testing.T) {
	for name, tc := range map[string]struct {
		hook    string
		allowed bool
	}{
		"absent":  {``, true},
		"true":    {`function M:valid_model(caller, kind, req) return kind == "decide" and req.model == "judge" and req.n_questions == 3 and req.state_len == 11 and req.local_only == true and req.state == nil and req.questions == nil end`, true},
		"false":   {`function M:valid_model() return false end`, false},
		"nil":     {`function M:valid_model() end`, false},
		"string":  {`function M:valid_model() return "yes" end`, false},
		"error":   {`function M:valid_model() error("boom") end`, false},
		"nested":  {`function M:valid_model() decide(` + decOK + `, self, "cb") return true end`, false},
		"mutates": {`function M:valid_model(c, k, req) req.model = "other" return true end`, true},
	} {
		rt, h := newDecRT(t, tc.hook+`
function M:go() decide(`+decOK+`, self, "cb") end`, true)
		if err := rt.Input(1, "go"); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		h.outsRun(t)
		if tc.allowed {
			if len(h.reqs) != 1 || h.reqs[0].Alias != "judge" {
				t.Errorf("%s: %+v", name, h.reqs)
			}
		} else if len(h.reqs) != 0 || !strings.Contains(h.sent[1], "nil|refused") || len(h.codes) != 1 {
			t.Errorf("%s: reqs=%d sent=%q", name, len(h.reqs), h.sent[1])
		}
	}
}

func TestDecideRefusedInHook(t *testing.T) {
	rt, h := newDecRT(t, `function M:valid_save() decide(`+decOK+`, self, "cb") return true end
function M:go() save_object("a/b", {}) end`, true)
	if err := rt.Input(1, "go"); err == nil || len(h.reqs) != 0 {
		t.Fatalf("%v %d", err, len(h.reqs))
	}
}

// A precheck failure skips the hook: the host delivers the refusal, not "refused".
func TestDecidePrecheckRunsBeforeHook(t *testing.T) {
	rt, h := newDecRT(t, `function M:valid_model() return false end
function M:go() decide(`+decOK+`, self, "cb") end`, true)
	h.pre = vm.LLMBadRequest
	if err := rt.Input(1, "go"); err != nil {
		t.Fatal(err)
	}
	if len(h.reqs) != 1 || len(h.codes) != 0 || strings.Contains(h.sent[1], "refused") {
		t.Fatalf("reqs=%d codes=%v sent=%q", len(h.reqs), h.codes, h.sent[1])
	}
}
