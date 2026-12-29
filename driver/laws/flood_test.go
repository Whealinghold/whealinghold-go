package laws_test

import (
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
)

// FloodLaw: whatever the arrival pattern, a client never gets more lines through than
// the bucket holds at the start plus what the rate refills over the elapsed time.
type FloodLaw struct {
	b       *server.Bucket
	start   time.Time
	now     time.Time
	allowed int
}

const (
	floodRate  = 5.0
	floodBurst = 10
)

func (l *FloodLaw) Given() error {
	l.start = time.Unix(1_000_000, 0)
	l.now = l.start
	l.b = server.NewBucket(server.Flood{Rate: floodRate, Burst: floodBurst}, l.start)
	return nil
}

func (l *FloodLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("line", lexlegis.Inputs{lexlegis.In("gap_ms", gen.Int(0, 800))}, func(gapMS int) {
			l.now = l.now.Add(time.Duration(gapMS) * time.Millisecond)
			if l.b.Allow(l.now) {
				l.allowed++
			}
		}),
	}
}

func (l *FloodLaw) Check(c *lexlegis.C) {
	most := floodBurst + floodRate*l.now.Sub(l.start).Seconds()
	c.Verify(float64(l.allowed) <= most+1e-6, "%d lines allowed, at most %.2f possible", l.allowed, most)
}

func TestFloodLaw(t *testing.T) { lexlegis.Run(t, func() *FloodLaw { return &FloodLaw{} }) }
