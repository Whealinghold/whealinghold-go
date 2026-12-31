package llm

import (
	"sync"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// maxBuckets bounds each rate map: a lib can invent user names without end.
const maxBuckets = 1024

type bucket struct {
	tokens float64
	last   time.Time
}

// Reservation is the budget one admitted call holds until Settle or Release.
type Reservation struct {
	Alias  string
	tokens int64
	day    string
	done   bool
	p      *pool
}

// pool is one kind of call (llm_complete or decide): its slots and its rate buckets.
// The token ledger is shared.
type pool struct {
	slots, pending int     // slots is concurrency + queue
	rates          [3]Rate // user, file, global
	users, files   map[string]*bucket
	global         bucket
}

func newPool(slots int, user, file, global Rate, now time.Time) *pool {
	return &pool{slots: slots, rates: [3]Rate{user, file, global}, users: map[string]*bucket{}, files: map[string]*bucket{},
		global: bucket{tokens: float64(global.N), last: now}}
}

// Gate is admission control: pool slots, rates and the daily token budget. It does no
// I/O, so the game loop may call it. One mutex covers every check and every change,
// so two callers cannot both pass a limit that only one may.
type Gate struct {
	mu    sync.Mutex
	cfg   *Config
	now   func() time.Time
	llm   *pool
	dec   *pool // nil without a decide section
	day   string
	used  int64            // tokens spent or reserved today, all aliases
	alias map[string]int64 // ... per alias
}

// NewGate builds the admission gate; now is the clock (tests pass their own).
func NewGate(cfg *Config, now func() time.Time) *Gate {
	g := &Gate{cfg: cfg, now: now, alias: map[string]int64{}}
	g.day = now().UTC().Format(time.DateOnly)
	g.llm = newPool(cfg.Concurrency+cfg.Queue, cfg.User, cfg.File, cfg.G, now())
	if d := cfg.Decide; d != nil {
		g.dec = newPool(d.Concurrency+d.Queue, d.User, d.File, d.G, now())
	}
	return g
}

// seed adds tokens already spent today (loaded from the database at start).
func (g *Gate) seed(day, alias string, tokens int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if day == g.day {
		g.used += tokens
		g.alias[alias] += tokens
	}
}

// roll starts a new day's ledger when the UTC date changed. Callers hold g.mu.
func (g *Gate) roll(now time.Time) {
	if d := now.UTC().Format(time.DateOnly); d != g.day {
		g.day, g.used, g.alias = d, 0, map[string]int64{}
	}
}

func take(m map[string]*bucket, key string, r Rate, now time.Time) *bucket {
	b := m[key]
	if b == nil {
		if len(m) >= maxBuckets { // drop buckets that have refilled completely, else one at random
			for k, o := range m {
				if refill(o, r, now) >= float64(r.N) {
					delete(m, k)
				}
			}
			for k := range m {
				if len(m) < maxBuckets {
					break
				}
				delete(m, k)
			}
		}
		b = &bucket{tokens: float64(r.N), last: now}
		m[key] = b
	}
	refill(b, r, now)
	return b
}

func refill(b *bucket, r Rate, now time.Time) float64 {
	b.tokens = min(float64(r.N), b.tokens+now.Sub(b.last).Seconds()*float64(r.N)/r.Per.Seconds())
	b.last = now
	return b.tokens
}

// Admit takes a pool slot, one token from each of the three rate buckets and tokens
// from the daily budget, or refuses and changes nothing (apart from creating idle buckets).
func (g *Gate) Admit(alias, user, file string, tokens int64) (*Reservation, vm.LLMError) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	g.roll(now)
	a, ok := g.cfg.Aliases[alias]
	if !ok {
		return nil, vm.LLMBadRequest
	}
	p := g.llm
	if a.Decide {
		p = g.dec
	}
	if p == nil {
		return nil, vm.LLMBadRequest
	}
	if p.pending >= p.slots {
		return nil, vm.LLMBusy
	}
	ub, fb := take(p.users, user, p.rates[0], now), take(p.files, file, p.rates[1], now)
	refill(&p.global, p.rates[2], now)
	if ub.tokens < 1 || fb.tokens < 1 || p.global.tokens < 1 {
		return nil, vm.LLMRate
	}
	if g.used+tokens > g.cfg.DailyTokens || g.alias[alias]+tokens > a.DailyTokens {
		return nil, vm.LLMBudget
	}
	ub.tokens--
	fb.tokens--
	p.global.tokens--
	p.pending++
	g.used += tokens
	g.alias[alias] += tokens
	return &Reservation{Alias: alias, tokens: tokens, day: g.day, p: p}, ""
}

// Settle replaces the reservation by what the call really cost. Actual may pass the
// reservation (a bad prompt estimate): the ledger then records the real figure.
func (g *Gate) Settle(r *Reservation, actual int64) { g.finish(r, actual) }

// Release gives the reservation back: the call never reached the provider.
func (g *Gate) Release(r *Reservation) { g.finish(r, 0) }

func (g *Gate) finish(r *Reservation, actual int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if r == nil || r.done {
		return
	}
	r.done = true
	r.p.pending--
	g.roll(g.now())
	if r.day == g.day { // a reservation of an earlier day was never in today's ledger
		g.used += actual - r.tokens
		g.alias[r.Alias] += actual - r.tokens
	}
}

// Snapshot returns the figures the law and the metrics read: calls holding an
// llm_complete slot, and tokens used today by both kinds.
func (g *Gate) Snapshot() (pending int, used int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.roll(g.now())
	return g.llm.pending, g.used
}

// DecidePending is the number of decide calls holding a slot.
func (g *Gate) DecidePending() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.dec == nil {
		return 0
	}
	return g.dec.pending
}
