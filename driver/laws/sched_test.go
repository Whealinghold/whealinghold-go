package laws_test

import (
	"slices"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/sched"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// pending is the model of one scheduled call.
type pending struct {
	label  int
	handle int64
	due    time.Duration // offset from the start
	owner  vm.ConnID
}

// SchedLaw: the scheduler runs every call exactly once, in due order (ties in
// the order added), never early, never after it was removed, and never for an
// owner that was removed.
type SchedLaw struct {
	s      *sched.Scheduler
	now    time.Time
	start  time.Time
	model  []pending
	fired  []int
	labels int
}

func (l *SchedLaw) Given() error {
	l.start = time.Unix(1_000_000, 0)
	l.now = l.start
	l.s = sched.New(1000)
	return nil
}

func (l *SchedLaw) handles() []int64 {
	var out []int64
	for _, p := range l.model {
		out = append(out, p.handle)
	}
	slices.Sort(out)
	return out
}

func (l *SchedLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("add", lexlegis.Inputs{
			lexlegis.In("delay_ms", gen.Int(-5, 50)),
			lexlegis.In("owner", gen.Int(0, 3)),
		}, func(delayMS, owner int) error {
			l.labels++
			label := l.labels
			h, err := l.s.Add(l.now, time.Duration(delayMS)*time.Millisecond, vm.ConnID(owner), func() error {
				l.fired = append(l.fired, label)
				return nil
			})
			due := time.Duration(max(delayMS, 0)) * time.Millisecond
			l.model = append(l.model, pending{label, h, l.now.Sub(l.start) + due, vm.ConnID(owner)})
			return err
		}),
		lexlegis.Action("remove", lexlegis.Inputs{lexlegis.In("handle", gen.Choice(l.handles))}, func(h int64) {
			if !l.s.Remove(h) {
				l.fired = append(l.fired, -1) // the model says it was pending
			}
			l.model = slices.DeleteFunc(l.model, func(p pending) bool { return p.handle == h })
		}),
		lexlegis.Action("remove_owner", lexlegis.Inputs{lexlegis.In("owner", gen.Int(0, 3))}, func(owner int) {
			want := 0
			if owner != 0 {
				l.model = slices.DeleteFunc(l.model, func(p pending) bool {
					if p.owner == vm.ConnID(owner) {
						want++
						return true
					}
					return false
				})
			}
			if got := l.s.RemoveOwner(vm.ConnID(owner)); got != want {
				l.fired = append(l.fired, -2)
			}
		}),
		lexlegis.Action("advance_and_run", lexlegis.Inputs{
			lexlegis.In("ms", gen.Int(0, 30)),
			lexlegis.In("readd", gen.Bool()), // a callback adds a call that is due at once
		}, func(ms int, readd bool) error {
			l.now = l.now.Add(time.Duration(ms) * time.Millisecond)
			l.fired = l.fired[:0]
			maxID := l.s.LastID()
			startLabel := l.labels
			for {
				fn, ok := l.s.PopDue(l.now, maxID)
				if !ok {
					break
				}
				fn()       //nolint:errcheck
				if readd { // must wait for the next round, not run in this one
					readd = false
					l.labels++
					label := l.labels
					h, err := l.s.Add(l.now, 0, 0, func() error { l.fired = append(l.fired, label); return nil })
					if err != nil {
						return err
					}
					l.model = append(l.model, pending{label, h, l.now.Sub(l.start), 0})
				}
			}
			// What the model says is due, in order.
			elapsed := l.now.Sub(l.start)
			var due []pending
			for _, p := range l.model {
				if p.due <= elapsed && p.label <= startLabel {
					due = append(due, p)
				}
			}
			slices.SortStableFunc(due, func(a, b pending) int {
				if a.due != b.due {
					return int(a.due - b.due)
				}
				return a.label - b.label
			})
			var want []int
			for _, p := range due {
				want = append(want, p.label)
			}
			if !slices.Equal(l.fired, want) {
				l.fired = append([]int{-3}, l.fired...) // mark the mismatch; Check prints both
				l.fired = append(l.fired, -4)
				l.fired = append(l.fired, want...)
			}
			l.model = slices.DeleteFunc(l.model, func(p pending) bool { return p.due <= elapsed && p.label <= startLabel })
			return nil
		}),
	}
}

func (l *SchedLaw) Check(c *lexlegis.C) {
	c.Verify(!slices.ContainsFunc(l.fired, func(x int) bool { return x < 0 }),
		"scheduler disagrees with the model (-1 remove, -2 remove_owner, -3..-4 got|want): %v", l.fired)
	c.Verify(l.s.Len() == len(l.model), "pending = %d, model has %d", l.s.Len(), len(l.model))
	next, ok := l.s.Next()
	c.Verify(ok == (len(l.model) > 0), "Next ok = %v with %d pending", ok, len(l.model))
	if ok {
		first := slices.MinFunc(l.model, func(a, b pending) int { return int(a.due - b.due) })
		c.Verify(next.Sub(l.start) == first.due, "Next = %v, want %v", next.Sub(l.start), first.due)
	}
}

func TestSchedLaw(t *testing.T) {
	lexlegis.Run(t, func() *SchedLaw { return &SchedLaw{} })
}
