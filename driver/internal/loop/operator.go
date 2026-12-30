package loop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/sched"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// operatorState holds the one result of an operator run.
type operatorState struct {
	done bool
	text string
	ok   bool
}

// OperatorResult is the operator_result efun (vm.OperatorHost).
func (g *game) OperatorResult(text string, ok bool) error {
	switch {
	case g.op == nil:
		return errors.New("not in operator mode")
	case g.op.done:
		return errors.New("the result was already given")
	}
	g.op.done, g.op.text, g.op.ok = true, text, ok
	return nil
}

// RunOperator starts the lib with no clients, calls its operator(args) apply once and
// returns the text it gave and whether it succeeded. The lib may answer at once or call
// operator_result later; timeout bounds the wait. It opens nothing: cfg should carry
// no HTTP, IdP or LLM. Finished store loads, hashing and call_outs run while it waits.
func RunOperator(ctx context.Context, cfg Config, newRuntime vm.Factory, args []string, timeout time.Duration) (string, bool, error) { //nolint:gocritic // named results would be shadowed by the locals below
	if cfg.Metrics == nil {
		cfg.Metrics = metrics.NewSet()
	}
	ctx, cancel := context.WithCancel(ctx)
	g := &game{cfg: cfg, sched: sched.New(maxCallOuts), conns: make(map[vm.ConnID]*client),
		ctx: ctx, loaded: make(chan func() error, maxLoaded), work: make(chan workItem, workQueue), op: &operatorState{}}
	var pool sync.WaitGroup
	defer pool.Wait() // deferred first, runs last: no worker outlives the run
	defer cancel()
	for range workers {
		pool.Go(g.workLoop)
	}
	rt, err := newRuntime(g)
	if err != nil {
		return "", false, err
	}
	g.rt = rt
	if c, ok := rt.(io.Closer); ok {
		defer c.Close() // the Lua state, as Run does
	}
	runner, ok := rt.(vm.OperatorRunner)
	if !ok {
		return "", false, errors.New("the runtime has no operator apply")
	}
	text, ready, err := runner.Operator(args)
	if err != nil {
		return "", false, err
	}
	switch {
	case g.op.done:
		return g.op.text, g.op.ok, nil
	case ready:
		return text, true, nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	due := time.NewTimer(time.Hour)
	defer due.Stop()
	for !g.op.done {
		var dueC <-chan time.Time
		if t, ok := g.sched.Next(); ok {
			due.Reset(time.Until(t))
			dueC = due.C
		}
		select {
		case fn := <-g.loaded:
			if err := fn(); err != nil {
				return "", false, fmt.Errorf("the operator command failed: %w", err)
			}
		case <-dueC:
			g.runDue()
		case <-timer.C:
			return "", false, errors.New("the operator command gave no result in time")
		case <-ctx.Done():
			return "", false, errors.New("stopped")
		}
	}
	return g.op.text, g.op.ok, nil
}
