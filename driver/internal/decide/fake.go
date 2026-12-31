package decide

import (
	"context"
	"sync"
)

// Fake is a Provider for tests: it answers with Func, or with Reply when Func is nil,
// and counts its calls. Err, if set, is returned instead.
type Fake struct {
	Reply Reply
	Err   error
	Func  func(ctx context.Context, c Call) (Reply, error)

	mu    sync.Mutex
	calls []Call
}

func (f *Fake) Decide(ctx context.Context, c Call) (Reply, error) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	switch {
	case f.Func != nil:
		return f.Func(ctx, c)
	case f.Err != nil:
		return Reply{}, f.Err
	}
	return f.Reply, nil
}

// Calls returns a copy of the calls made so far.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}
