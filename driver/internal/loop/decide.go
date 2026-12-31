package loop

import (
	"log/slog"
	"sync"

	"github.com/Whealinghold/whealinghold-go/driver/internal/llm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

type decideJob struct {
	req  vm.DecideRequest
	res  *llm.Reservation
	done func(vm.DecideResult, vm.LLMError) error
}

// Decide is the decide efun (vm.DecideHost), shaped like LLMComplete: admission is memory
// only and runs here, an admitted call waits for one of the decide workers (their own
// pool), and a refusal is delivered as a zero-delay call_out, never inline.
func (g *game) Decide(req vm.DecideRequest, done func(vm.DecideResult, vm.LLMError) error) error {
	m := g.cfg.Metrics
	if g.decq == nil {
		m.DecideCalls.Add(1, "-", string(vm.LLMDisabled))
		return g.decideRefuse(done, vm.LLMDisabled)
	}
	r, code := g.cfg.LLM.AdmitDecide(&req)
	if code == "" {
		select {
		case g.decq <- decideJob{req, r, done}: // never full: the gate admits at most the queue's capacity
			g.updateDecideGauges()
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
	m.DecideCalls.Add(1, alias, string(code))
	if code == vm.LLMBusy || code == vm.LLMRate || code == vm.LLMBudget {
		m.Limits.Add(1, "decide_"+string(code))
	}
	return g.decideRefuse(done, code)
}

// DecidePrecheck is the part of admission that comes before the valid_model hook.
func (g *game) DecidePrecheck(req vm.DecideRequest) vm.LLMError {
	if g.decq == nil {
		return ""
	}
	return g.cfg.LLM.PrecheckDecide(&req)
}

// DecideCountRefusal records a refusal made before admission, in the efun.
func (g *game) DecideCountRefusal(code vm.LLMError) {
	g.cfg.Metrics.DecideCalls.Add(1, "-", string(code))
}

func (g *game) decideRefuse(done func(vm.DecideResult, vm.LLMError) error, code vm.LLMError) error {
	_, err := g.CallOut(0, 0, func() error { return done(vm.DecideResult{}, code) })
	return err
}

func (g *game) initDecide() {
	if g.cfg.LLM != nil && g.cfg.LLM.HasDecide() {
		g.decq = make(chan decideJob, g.cfg.LLM.DecideCapacity())
		g.cfg.Metrics.DecideQueueCap.Store(int64(g.cfg.LLM.DecideQueueCap()))
	}
}

// startDecide starts one worker per allowed call in flight. They end with g.ctx.
func (g *game) startDecide(pool *sync.WaitGroup) {
	if g.decq == nil {
		return
	}
	for range g.cfg.LLM.DecideConcurrency() {
		pool.Go(g.decideLoop)
	}
}

func (g *game) decideLoop() {
	for g.ctx.Err() == nil {
		select {
		case <-g.ctx.Done():
			return
		case j := <-g.decq:
			res, code := g.doDecide(j)
			select {
			case g.loaded <- func() error { return j.done(res, code) }:
			case <-g.ctx.Done():
				return
			}
		}
	}
}

// doDecide runs one call and records it. The log line and the metrics hold metadata
// only: never the state, the answers or the key.
func (g *game) doDecide(j decideJob) (vm.DecideResult, vm.LLMError) {
	m := g.cfg.Metrics
	m.DecideInFlight.Add(1)
	defer m.DecideInFlight.Add(-1)
	res, code, out := g.cfg.LLM.RunDecide(g.ctx, j.req, j.res)
	outcome := string(code)
	if code == "" {
		outcome = "ok"
	}
	m.DecideCalls.Add(1, j.req.Alias, outcome)
	m.DecideInput.Add(out.Input, j.req.Alias)
	m.DecideDur.Observe(out.Took)
	g.updateDecideGauges()
	slog.Info("decide", "alias", j.req.Alias, "purpose", j.req.Purpose, "caller", j.req.Caller,
		"state_bytes", len(j.req.State), "input_tokens", out.Input, "ms", out.Took.Milliseconds(), "outcome", outcome)
	return res, code
}

func (g *game) updateDecideGauges() {
	pending := g.cfg.LLM.Gate().DecidePending()
	g.cfg.Metrics.DecideQueue.Store(int64(max(0, pending-int(g.cfg.Metrics.DecideInFlight.Load()))))
	_, used := g.cfg.LLM.Gate().Snapshot()
	g.cfg.Metrics.LLMBudgetUsed.Store(used)
}
