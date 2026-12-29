package laws_test

import (
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
)

// LimiterLaw: with -max-conn-per-ip = 3, the open count per address never passes 3,
// Acquire says yes exactly when the address has a free slot, a refused Acquire takes
// no slot, a Release frees exactly one, and addresses do not disturb each other.
// (The IPv4-in-IPv6 folding lives in the unexported peerIP, so it is not covered here.)
type LimiterLaw struct {
	l    *server.Limiter
	open map[string]int
}

const limiterMax = 3

var limiterAddrs = []string{"10.0.0.1", "10.0.0.2", "::1", "2001:db8::1"}

func (l *LimiterLaw) Given() error {
	l.l, l.open = server.NewLimiter(limiterMax), map[string]int{}
	return nil
}

func (l *LimiterLaw) Actions() []lexlegis.ActionDef {
	ip := lexlegis.In("ip", gen.Choice(limiterAddrs))
	return []lexlegis.ActionDef{
		lexlegis.Action("acquire", lexlegis.Inputs{ip}, func(ip string) {
			want := l.open[ip] < limiterMax
			if got := l.l.Acquire(ip); got != want {
				panic("Acquire(" + ip + ") answered wrongly")
			}
			if want {
				l.open[ip]++
			}
		}),
		lexlegis.Action("release", lexlegis.Inputs{ip}, func(ip string) {
			if l.open[ip] == 0 {
				return // Release is only for connections Acquire allowed
			}
			l.l.Release(ip)
			l.open[ip]--
		}),
	}
}

// Check probes each address: it has a free slot exactly when the model says so.
// The probe takes a slot, so it gives it back.
func (l *LimiterLaw) Check(c *lexlegis.C) {
	for _, ip := range limiterAddrs {
		free := l.open[ip] < limiterMax
		got := l.l.Acquire(ip)
		c.Verify(got == free, "%s: %d open, probe answered %v", ip, l.open[ip], got)
		if got {
			l.l.Release(ip)
		}
	}
}

func TestLimiterLaw(t *testing.T) { lexlegis.Run(t, func() *LimiterLaw { return &LimiterLaw{} }) }

// Zero or negative max means no limit, and a nil Limiter allows everything.
func TestLimiterNoLimit(t *testing.T) {
	for _, max := range []int{0, -1} {
		l := server.NewLimiter(max)
		for range 10_000 {
			if !l.Acquire("10.0.0.1") {
				t.Fatalf("max %d refused a connection", max)
			}
		}
		l.Release("10.0.0.1")
	}
}
