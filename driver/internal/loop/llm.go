package loop

import (
	"log/slog"
	"sync"

	"github.com/Whealinghold/whealinghold-go/driver/internal/llm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

type llmJob struct {
	req  vm.LLMRequest
	res  *llm.Reservation
	done func(vm.LLMResult, vm.LLMError) error
}

// LLMComplete is the llm_complete efun (vm.LLMHost). Admission is memory only, so it
// runs here on the loop. An admitted call waits in a queue for one of the LLM workers,
// which are separate from the Work and HTTP pools. A refusal is delivered as a
// zero-delay call_out, never inline, so the lib is not re-entered.
func (g *game) LLMComplete(req vm.LLMRequest, done func(vm.LLMResult, vm.LLMError) error) error {
	m := g.cfg.Metrics
	if g.cfg.LLM == nil || g.llmq == nil {
		m.LLMCalls.Add(1, "-", string(vm.LLMDisabled))
		return g.llmRefuse(done, vm.LLMDisabled)
	}
	r, code := g.cfg.LLM.Admit(&req)
	if code == "" {
		select {
		case g.llmq <- llmJob{req, r, done}: // never full: the gate admits at most the queue's capacity
			g.updateLLMGauges()
			return nil
		default:
			g.cfg.LLM.Release(r)
			code = vm.LLMBusy
		}
	}
	alias := req.Alias
	if code == vm.LLMBadRequest {
		alias = "-" // the lib chose it, so it is not a label
	}
	m.LLMCalls.Add(1, alias, string(code))
	if code == vm.LLMBusy || code == vm.LLMRate || code == vm.LLMBudget {
		m.Limits.Add(1, "llm_"+string(code))
	}
	return g.llmRefuse(done, code)
}

// LLMCountRefusal records a refusal made before admission, in the efun. Alias is "-"
// because the lib chose it.
func (g *game) LLMCountRefusal(code vm.LLMError) {
	g.cfg.Metrics.LLMCalls.Add(1, "-", string(code))
}

func (g *game) llmRefuse(done func(vm.LLMResult, vm.LLMError) error, code vm.LLMError) error {
	_, err := g.CallOut(0, 0, func() error { return done(vm.LLMResult{}, code) })
	return err
}

func (g *game) initLLM() {
	if g.cfg.LLM == nil {
		return
	}
	g.cfg.Metrics.LLMBudgetCap.Store(g.cfg.LLM.DailyTokens()) // the ledger is shared with decide
	if g.cfg.LLM.HasLLM() {
		g.llmq = make(chan llmJob, g.cfg.LLM.Capacity())
		g.cfg.Metrics.LLMQueueCap.Store(int64(g.cfg.LLM.QueueCap()))
	}
}

// startLLM starts one worker per allowed call in flight. They end with g.ctx.
func (g *game) startLLM(pool *sync.WaitGroup) {
	if g.llmq == nil {
		return
	}
	for range g.cfg.LLM.Concurrency() {
		pool.Go(g.llmLoop)
	}
}

func (g *game) llmLoop() {
	for g.ctx.Err() == nil {
		select {
		case <-g.ctx.Done():
			return
		case j := <-g.llmq:
			res, code := g.doLLM(j)
			select {
			case g.loaded <- func() error { return j.done(res, code) }:
			case <-g.ctx.Done():
				return
			}
		}
	}
}

// doLLM runs one call and records it. The log line and the metrics hold metadata
// only: never the prompt, the reply or the key.
func (g *game) doLLM(j llmJob) (vm.LLMResult, vm.LLMError) {
	m := g.cfg.Metrics
	m.LLMInFlight.Add(1)
	defer m.LLMInFlight.Add(-1)
	res, code, out := g.cfg.LLM.Run(g.ctx, j.req, j.res)
	outcome := string(code)
	if code == "" {
		outcome = "ok"
	}
	m.LLMCalls.Add(1, j.req.Alias, outcome)
	m.LLMPurpose.Add(1, j.req.Purpose, outcome)
	m.LLMTokens.Add(out.Prompt, j.req.Alias, "prompt")
	m.LLMTokens.Add(out.Completion, j.req.Alias, "completion")
	m.LLMDur.Observe(out.Took)
	g.updateLLMGauges()
	slog.Info("llm_complete", "alias", j.req.Alias, "purpose", j.req.Purpose, "caller", j.req.Caller,
		"prompt_tokens", out.Prompt, "completion_tokens", out.Completion, "ms", out.Took.Milliseconds(), "outcome", outcome)
	return res, code
}

// refreshLLMGauges is the heartbeat's refresh, so a quiet server still shows today's budget.
func (g *game) refreshLLMGauges() {
	if g.cfg.LLM == nil {
		return
	}
	g.updateLLMGauges()
	g.updateDecideGauges()
}

func (g *game) updateLLMGauges() {
	if g.cfg.LLM == nil || !g.cfg.LLM.HasLLM() {
		return
	}
	pending, used := g.cfg.LLM.Gate().Snapshot()
	g.cfg.Metrics.LLMQueue.Store(int64(max(0, pending-int(g.cfg.Metrics.LLMInFlight.Load()))))
	g.cfg.Metrics.LLMBudgetUsed.Store(used)
}
