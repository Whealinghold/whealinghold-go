// Package sched holds the pending call_outs: calls the lib asked to run later.
// It has no clock and no goroutines. The caller passes the time in, which keeps
// it a plain data structure the game loop owns (and easy to test). Not safe for
// concurrent use.
package sched

import (
	"container/heap"
	"errors"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// ErrFull is returned by Add when the limit of pending calls is reached.
var ErrFull = errors.New("too many pending call_outs")

type entry struct {
	due   time.Time
	id    int64
	owner vm.ConnID // a connection, not an object: luart indexes call_outs by object itself (doc/contracts/object-model.md)
	fn    func() error
	index int // position in the heap, for Remove
}

// queue is a min-heap ordered by due time, then by id (so equal times run in
// the order they were added).
type queue []*entry

func (q queue) Len() int { return len(q) }
func (q queue) Less(i, j int) bool {
	if !q[i].due.Equal(q[j].due) {
		return q[i].due.Before(q[j].due)
	}
	return q[i].id < q[j].id
}
func (q queue) Swap(i, j int) { q[i], q[j] = q[j], q[i]; q[i].index, q[j].index = i, j }
func (q *queue) Push(x any) {
	e, _ := x.(*entry) // heap only passes *entry
	e.index = len(*q)
	*q = append(*q, e)
}
func (q *queue) Pop() any {
	old := *q
	e := old[len(old)-1]
	old[len(old)-1] = nil
	*q = old[:len(old)-1]
	return e
}

// Scheduler is a set of pending calls.
type Scheduler struct {
	q       queue
	byID    map[int64]*entry
	last    int64
	limit   int
	lastDue time.Time // due time of the call PopDue returned last
}

// New makes a Scheduler that holds at most limit pending calls.
func New(limit int) *Scheduler {
	return &Scheduler{byID: map[int64]*entry{}, limit: limit}
}

// Len is the number of pending calls.
func (s *Scheduler) Len() int { return len(s.q) }

// LastID is the handle of the most recent Add (0 if none). A caller that runs
// due calls passes it to PopDue, so calls added while it runs wait for the next round.
func (s *Scheduler) LastID() int64 { return s.last }

// Add schedules fn to run delay after now (a negative delay means now). owner
// is a connection whose calls RemoveOwner can cancel; 0 means no owner. It
// returns a handle for Remove.
func (s *Scheduler) Add(now time.Time, delay time.Duration, owner vm.ConnID, fn func() error) (int64, error) {
	if len(s.q) >= s.limit {
		return 0, ErrFull
	}
	s.last++
	e := &entry{due: now.Add(max(delay, 0)), id: s.last, owner: owner, fn: fn}
	heap.Push(&s.q, e)
	s.byID[e.id] = e
	return e.id, nil
}

// Remove cancels a pending call. It reports whether there was one.
func (s *Scheduler) Remove(id int64) bool {
	e, ok := s.byID[id]
	if ok {
		s.drop(e)
	}
	return ok
}

// RemoveOwner cancels every pending call of owner and returns how many. Owner 0
// cancels nothing.
func (s *Scheduler) RemoveOwner(owner vm.ConnID) int {
	if owner == 0 {
		return 0
	}
	n := 0
	for _, e := range s.byID { // the order does not matter: all of them go
		if e.owner == owner {
			s.drop(e)
			n++
		}
	}
	return n
}

func (s *Scheduler) drop(e *entry) {
	heap.Remove(&s.q, e.index)
	delete(s.byID, e.id)
}

// LastDue is when the call that PopDue returned last was due.
func (s *Scheduler) LastDue() time.Time { return s.lastDue }

// Next is when the earliest pending call is due.
func (s *Scheduler) Next() (time.Time, bool) {
	if len(s.q) == 0 {
		return time.Time{}, false
	}
	return s.q[0].due, true
}

// PopDue removes and returns the earliest call that is due at now and was added
// no later than maxID. Call it in a loop; between calls the caller may Remove
// others, and a removed call never comes out.
func (s *Scheduler) PopDue(now time.Time, maxID int64) (func() error, bool) {
	if len(s.q) > 0 && !s.q[0].due.After(now) {
		e := s.q[0]
		if e.id > maxID { // added during this round: it waits, but may hide an older one behind it
			return s.popOlder(now, maxID)
		}
		s.drop(e)
		s.lastDue = e.due
		return e.fn, true
	}
	return nil, false
}

// popOlder handles the rare case where the head is newer than maxID: it looks
// for the earliest due entry that is old enough.
func (s *Scheduler) popOlder(now time.Time, maxID int64) (func() error, bool) {
	var best *entry
	for _, e := range s.q {
		if e.id <= maxID && !e.due.After(now) && (best == nil || s.less(e, best)) {
			best = e
		}
	}
	if best == nil {
		return nil, false
	}
	s.drop(best)
	s.lastDue = best.due
	return best.fn, true
}

func (s *Scheduler) less(a, b *entry) bool {
	if !a.due.Equal(b.due) {
		return a.due.Before(b.due)
	}
	return a.id < b.id
}
