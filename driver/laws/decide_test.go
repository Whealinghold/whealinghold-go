package laws_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/decide"
	"github.com/Whealinghold/whealinghold-go/driver/internal/llm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

const decideLawCap = 200

// DecideLaw (ADR 0009): over random calls with random usage (not above the reservation), failures, timeouts and bad
// replies, tokens spent or reserved never pass the budget; slots in use never pass the
// pool; a refused or failed call never yields an answer; a local_only call never reaches
// a hosted provider; and the ledger equals a plain model.
type DecideLaw struct {
	svc     *llm.Service
	outcome string // what the fake provider does next
	input   int64
	open    []decideOpen
	used    int64
	reached map[string]int // provider calls per alias
	sent    map[string]int // calls the model says must reach each alias
}

type decideOpen struct {
	r      *llm.Reservation
	req    vm.DecideRequest
	tokens int64
}

func (l *DecideLaw) Given() error {
	cfg, err := llm.ParseConfig([]byte(fmt.Sprintf(`{"daily_tokens":%d,"decide":{"concurrency":2,"queue":1,
	 "rate_per_user":"100000/sec","rate_per_file":"100000/sec","rate_global":"100000/sec",
	 "aliases":{"hosted":{"url":"https://h.example/x","model":"m"},"local":{"url":"http://127.0.0.1:9/x","model":"m","local":true}}}}`, decideLawCap)), func(string) string { return "" }, nil)
	if err != nil {
		return err
	}
	l.reached, l.sent = map[string]int{}, map[string]int{}
	l.outcome = "ok"
	prov := func(alias string) decide.Provider {
		return &decide.Fake{Func: func(context.Context, decide.Call) (decide.Reply, error) {
			l.reached[alias]++
			switch l.outcome {
			case "usage":
				return decide.Reply{Answers: map[string]decide.RawAnswer{"a": {Value: true}}, Input: l.input, HasUsage: true}, nil
			case "nousage":
				return decide.Reply{Answers: map[string]decide.RawAnswer{"a": {Value: true}}}, nil
			case "timeout":
				return decide.Reply{}, &decide.Error{Code: vm.LLMTimeout, Spent: true}
			case "refuse":
				return decide.Reply{}, &decide.Error{Code: vm.LLMRate}
			case "garbage":
				return decide.Reply{Answers: map[string]decide.RawAnswer{"a": {Value: "free text"}}}, nil
			}
			return decide.Reply{}, errors.New("raw provider text")
		}}
	}
	l.svc, err = llm.New(cfg, llm.Options{Providers: map[string]decide.Provider{"hosted": prov("hosted"), "local": prov("local")}})
	return err
}

func (l *DecideLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("admit", lexlegis.Inputs{lexlegis.In("alias", gen.Choice([]string{"hosted", "local"})),
			lexlegis.In("localOnly", gen.Bool()), lexlegis.In("n", gen.Int(1, 400))}, func(alias string, localOnly bool, n int) {
			req := vm.DecideRequest{Alias: alias, State: strings.Repeat("x", n), Purpose: "law", User: "u", Caller: "f",
				LocalOnly: localOnly, Questions: []vm.DecideQuestion{{ID: "a", Type: "boolean"}}}
			_, before := l.svc.Gate().Snapshot()
			pendingBefore := l.svc.Gate().DecidePending()
			r, code := l.svc.AdmitDecide(&req)
			_, after := l.svc.Gate().Snapshot()
			if (code == vm.LLMNotLocal) != (localOnly && alias == "hosted") {
				panic(fmt.Sprintf("not_local wrong: code %q alias %s local_only %v", code, alias, localOnly))
			}
			if code != "" {
				if after != before || l.svc.Gate().DecidePending() != pendingBefore {
					panic("a refused call changed the ledger")
				}
				return
			}
			l.open = append(l.open, decideOpen{r, req, after - before})
			l.used += after - before
		}),
		lexlegis.Action("run", lexlegis.Inputs{lexlegis.In("i", gen.Int(0, 9)),
			lexlegis.In("outcome", gen.Choice([]string{"usage", "nousage", "timeout", "refuse", "garbage", "raw"})), lexlegis.In("pct", gen.Int(0, 100))},
			func(i int, outcome string, pct int) {
				if len(l.open) == 0 {
					return
				}
				o := l.open[i%len(l.open)]
				l.open = append(l.open[:i%len(l.open)], l.open[i%len(l.open)+1:]...)
				input := o.tokens * int64(pct) / 100 // a provider that reports more than the reservation is outside this law, as in LLMBudgetLaw
				l.outcome, l.input = outcome, input
				l.sent[o.req.Alias]++
				if o.req.LocalOnly && o.req.Alias != "local" {
					panic("a local_only call was admitted for a hosted alias")
				}
				res, code, _ := l.svc.RunDecide(context.Background(), o.req, o.r)
				if (code == "") != (outcome == "usage" || outcome == "nousage") || (code != "") != (res.Answers == nil) {
					panic(fmt.Sprintf("outcome %s gave code %q and answers %v", outcome, code, res.Answers))
				}
				actual := o.tokens // kept: no usage, a timeout, a bad reply or a panic keep the estimate
				switch outcome {
				case "usage":
					actual = input
				case "refuse", "raw":
					actual = 0
				case "garbage":
					actual = o.tokens
				}
				if outcome == "usage" && input == 0 {
					actual = o.tokens // a zero count means "none reported"
				}
				l.used += actual - o.tokens
			}),
		lexlegis.Action("drop", lexlegis.Inputs{lexlegis.In("i", gen.Int(0, 9))}, func(i int) {
			if len(l.open) == 0 {
				return
			}
			o := l.open[i%len(l.open)]
			l.open = append(l.open[:i%len(l.open)], l.open[i%len(l.open)+1:]...)
			l.svc.Release(o.r)
			l.used -= o.tokens
		}),
	}
}

func (l *DecideLaw) Check(c *lexlegis.C) {
	_, used := l.svc.Gate().Snapshot()
	pending := l.svc.Gate().DecidePending()
	c.Verify(pending == len(l.open), "pending %d, model %d", pending, len(l.open))
	c.Verify(pending <= 3, "%d calls hold slots, the limit is 3", pending)
	c.Verify(used == l.used, "ledger %d, model %d", used, l.used)
	c.Verify(used >= 0 && used <= decideLawCap, "used %d is outside 0..%d", used, decideLawCap)
	for a, n := range l.reached {
		c.Verify(n == l.sent[a], "alias %s: provider saw %d calls, the model sent %d", a, n, l.sent[a])
	}
}

func TestDecideLaw(t *testing.T) { lexlegis.Run(t, func() *DecideLaw { return &DecideLaw{} }) }
