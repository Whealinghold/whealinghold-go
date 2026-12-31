package llm

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/decide"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

const decideCfg = `{"daily_tokens":1000,"decide":{"concurrency":2,"queue":1,"max_state":100,"max_questions":2,"max_options":3,
 "rate_per_user":"1000/sec","rate_per_file":"1000/sec","rate_global":"1000/sec",
 "aliases":{"judge":{"url":"https://api.example/v1/systemone","model":"jev-real","key_env":"K"},
            "kev":{"url":"http://127.0.0.1:9/v1/systemone","model":"kev-real","local":true}}}}`

func decideSvc(t *testing.T, cfg string, f *decide.Fake) *Service {
	t.Helper()
	c, err := parse(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(c, Options{Providers: map[string]decide.Provider{"judge": f, "kev": f}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func dreq(alias string) vm.DecideRequest {
	return vm.DecideRequest{Alias: alias, State: "hello", Purpose: "p", User: "u", Caller: "f.lua",
		Questions: []vm.DecideQuestion{{ID: "abuse", Type: "boolean"}}}
}

func okReply(input int64, has bool) decide.Reply {
	return decide.Reply{Answers: map[string]decide.RawAnswer{"abuse": {Value: true, P: 0.9}}, Input: input, HasUsage: has}
}

func TestDecideConfigOnlyDecide(t *testing.T) {
	c, err := parse(decideCfg)
	if err != nil {
		t.Fatal(err)
	}
	a := c.Aliases["kev"]
	if !a.Decide || !a.Local || c.Aliases["judge"].Local || c.Aliases["judge"].Key != "sk-secret-key" || a.Key != "" || c.Decide.Concurrency != 2 || c.Endpoint != "" {
		t.Fatalf("%+v %+v", a, c.Decide)
	}
	d, _ := parse(`{"daily_tokens":10,"decide":{"aliases":{"j":{"url":"https://x.example/","model":"m"}}}}`)
	if d.Decide.Concurrency != 8 || d.Decide.Queue != 64 || d.Decide.Timeout != 2*time.Second || d.Decide.MaxState != 8192 || d.Decide.MaxQuestions != 8 || d.Decide.MaxOptions != 32 {
		t.Fatalf("defaults %+v", d.Decide)
	}
}

func TestDecideConfigRejects(t *testing.T) {
	for name, src := range map[string]string{
		"no url":              strings.Replace(decideCfg, `"url":"https://api.example/v1/systemone"`, `"url":""`, 1),
		"userinfo":            strings.Replace(decideCfg, "https://api", "https://u:p@api", 1),
		"no model":            strings.Replace(decideCfg, `"model":"jev-real"`, `"model":""`, 1),
		"unknown":             strings.Replace(decideCfg, `"queue":1`, `"queue":1,"x":1`, 1),
		"two keys":            strings.Replace(decideCfg, `"key_env":"K"`, `"key_env":"K","key_file":"f"`, 1),
		"alias timeout":       strings.Replace(decideCfg, `"key_env":"K"`, `"key_env":"K","timeout":"3s"`, 1),
		"budget":              strings.Replace(decideCfg, `"key_env":"K"`, `"key_env":"K","daily_tokens":5000`, 1),
		"bad rate":            strings.Replace(decideCfg, `"1000/sec","rate_per_file"`, `"x","rate_per_file"`, 1),
		"no aliases":          `{"daily_tokens":10,"decide":{"aliases":{}}}`,
		"key no endpoint":     strings.Replace(decideCfg, `"decide"`, `"key_env":"K","decide"`, 1),
		"aliases no endpoint": strings.Replace(decideCfg, `"decide"`, `"aliases":{"a":{"model":"m"}},"decide"`, 1),
		"llm clash": `{"endpoint":"https://gw.example/v1","key_env":"K","daily_tokens":10,"aliases":{"judge":{"model":"m"}},
			"decide":{"aliases":{"judge":{"url":"https://x.example/","model":"m"}}}}`,
		"queue": strings.Replace(decideCfg, `"queue":1`, `"queue":0,"concurrency":99`, 1),
	} {
		if _, err := parse(src); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "sk-secret-key") {
			t.Errorf("%s: error holds the key", name)
		}
	}
	if _, err := ParseConfig([]byte(strings.Replace(decideCfg, `"key_env":"K"`, `"key_env":"K"`, 1)), func(string) string { return "" }, nil); err == nil {
		t.Error("an empty key was accepted")
	}
}

func TestDecideAdmitOrderAndKinds(t *testing.T) {
	f := &decide.Fake{Reply: okReply(0, false)}
	s := decideSvc(t, decideCfg, f)
	for name, tc := range map[string]struct {
		mut  func(*vm.DecideRequest)
		code vm.LLMError
	}{
		"unknown alias": {func(r *vm.DecideRequest) { r.Alias = "nope" }, vm.LLMBadRequest},
		"bad purpose":   {func(r *vm.DecideRequest) { r.Purpose = "Bad Purpose" }, vm.LLMBadRequest},
		"bad question":  {func(r *vm.DecideRequest) { r.Questions[0].ID = "Bad" }, vm.LLMBadRequest},
		"not local":     {func(r *vm.DecideRequest) { r.LocalOnly = true }, vm.LLMNotLocal},
		"big state":     {func(r *vm.DecideRequest) { r.State = strings.Repeat("x", 101) }, vm.LLMTooLarge},
		"many q": {func(r *vm.DecideRequest) {
			r.Questions = []vm.DecideQuestion{{ID: "a", Type: "boolean"}, {ID: "b", Type: "boolean"}, {ID: "c", Type: "boolean"}}
		}, vm.LLMTooLarge},
		"many options": {func(r *vm.DecideRequest) {
			r.Questions = []vm.DecideQuestion{{ID: "a", Type: "choice", Options: []string{"1", "2", "3", "4"}}}
		}, vm.LLMTooLarge},
		"not local beats too large": {func(r *vm.DecideRequest) { r.LocalOnly, r.State = true, strings.Repeat("x", 500) }, vm.LLMNotLocal},
	} {
		req := dreq("judge")
		req.Questions = append([]vm.DecideQuestion(nil), req.Questions...)
		tc.mut(&req)
		if r, code := s.AdmitDecide(&req); code != tc.code || r != nil {
			t.Errorf("%s: %q", name, code)
		}
	}
	if _, used := s.Gate().Snapshot(); used != 0 || s.Gate().DecidePending() != 0 {
		t.Fatal("a refused call changed the ledger")
	}
	local := dreq("kev")
	local.LocalOnly = true
	if r, code := s.AdmitDecide(&local); code != "" {
		t.Fatalf("local alias refused: %q", code)
	} else {
		s.Release(r)
	}
	// An llm_complete call may not name a decide alias.
	if _, code := s.Admit(&vm.LLMRequest{Alias: "judge", Purpose: "p", Messages: []vm.LLMMessage{{Role: "user", Content: "x"}}}); code != vm.LLMBadRequest {
		t.Fatalf("llm used a decide alias: %q", code)
	}
}

func TestDecideRunSettlesUsage(t *testing.T) {
	f := &decide.Fake{Reply: okReply(7, true)}
	s := decideSvc(t, decideCfg, f)
	req := dreq("judge")
	r, code := s.AdmitDecide(&req)
	if code != "" {
		t.Fatal(code)
	}
	if _, used := s.Gate().Snapshot(); used != decideEstimate(&req) || used < 1 {
		t.Fatalf("reserved %d", used)
	}
	res, code, out := s.RunDecide(context.Background(), req, r)
	if code != "" || out.Input != 7 || res.Input != 7 || res.Answers["abuse"].Value != true {
		t.Fatalf("%q %+v %+v", code, res, out)
	}
	if _, used := s.Gate().Snapshot(); used != 7 || s.Gate().DecidePending() != 0 {
		t.Fatalf("settled to %d", used)
	}
	if c := f.Calls(); len(c) != 1 || c[0].Model != "jev-real" || c[0].State != "hello" {
		t.Fatalf("%+v", c)
	}
}

func TestDecideRunFailurePaths(t *testing.T) {
	for name, tc := range map[string]struct {
		f        *decide.Fake
		code     vm.LLMError
		wantUsed func(est int64) int64
	}{
		"no usage keeps estimate": {&decide.Fake{Reply: okReply(0, false)}, "", func(e int64) int64 { return e }},
		"provider error releases": {&decide.Fake{Err: &decide.Error{Code: vm.LLMRate}}, vm.LLMRate, func(int64) int64 { return 0 }},
		"timeout keeps estimate":  {&decide.Fake{Err: &decide.Error{Code: vm.LLMTimeout, Spent: true}}, vm.LLMTimeout, func(e int64) int64 { return e }},
		"foreign error":           {&decide.Fake{Err: errors.New("raw provider text PLAYER")}, vm.LLMUnavailable, func(int64) int64 { return 0 }},
		"bad reply keeps usage":   {&decide.Fake{Reply: decide.Reply{Answers: map[string]decide.RawAnswer{"abuse": {Value: "yes"}}, Input: 5, HasUsage: true}}, vm.LLMUnavailable, func(int64) int64 { return 5 }},
		"panic keeps estimate":    {&decide.Fake{Func: func(context.Context, decide.Call) (decide.Reply, error) { panic("boom PLAYER") }}, vm.LLMUnavailable, func(e int64) int64 { return e }},
	} {
		s := decideSvc(t, decideCfg, tc.f)
		req := dreq("judge")
		r, _ := s.AdmitDecide(&req)
		res, code, _ := s.RunDecide(context.Background(), req, r)
		if code != tc.code || (code != "" && res.Answers != nil) {
			t.Errorf("%s: code %q", name, code)
		}
		if _, used := s.Gate().Snapshot(); used != tc.wantUsed(decideEstimate(&req)) || s.Gate().DecidePending() != 0 {
			t.Errorf("%s: used %d", name, used)
		}
	}
}

func TestDecideSharedBudgetAndSeparatePool(t *testing.T) {
	cfg := `{"endpoint":"https://gw.example/v1","key_env":"K","daily_tokens":30,"concurrency":1,"queue":1,
	 "rate_per_user":"1000/sec","rate_per_file":"1000/sec","rate_global":"1000/sec",
	 "aliases":{"chat":{"model":"m","max_tokens":10}},
	 "decide":{"concurrency":1,"queue":1,"rate_per_user":"1000/sec","rate_per_file":"1000/sec","rate_global":"1000/sec",
	 "aliases":{"judge":{"url":"https://api.example/v1","model":"m"}}}}`
	f := &decide.Fake{Reply: okReply(0, false)}
	s := decideSvc(t, cfg, f)
	// fill the llm pool: decide still has its own slots
	for range 2 {
		if _, code := s.Admit(&vm.LLMRequest{Alias: "chat", Purpose: "p", MaxTokens: 1, Messages: []vm.LLMMessage{{Role: "user", Content: "x"}}}); code != "" {
			t.Fatal(code)
		}
	}
	_, used := s.Gate().Snapshot()
	req := dreq("judge")
	var rs []*Reservation
	var last vm.LLMError
	for range 3 {
		r, code := s.AdmitDecide(&req)
		if r != nil {
			rs = append(rs, r)
		}
		last = code
	}
	if len(rs) == 0 || len(rs) > 2 || last == "" {
		t.Fatalf("%d admitted, last %q", len(rs), last)
	}
	if _, u2 := s.Gate().Snapshot(); u2 <= used || u2 > 30 {
		t.Fatalf("ledger not shared: %d -> %d", used, u2)
	}
}

func TestDecideConcurrentAdmitStaysInBudget(t *testing.T) {
	cfg := strings.Replace(decideCfg, `"daily_tokens":1000`, `"daily_tokens":50`, 1)
	s := decideSvc(t, cfg, &decide.Fake{Reply: okReply(0, false)})
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			req := dreq("judge")
			if r, code := s.AdmitDecide(&req); code == "" {
				s.Release(r)
			}
		})
	}
	wg.Wait()
	if p, used := s.Gate().Snapshot(); used != 0 || p != 0 || s.Gate().DecidePending() != 0 {
		t.Fatalf("%d %d", p, used)
	}
}
