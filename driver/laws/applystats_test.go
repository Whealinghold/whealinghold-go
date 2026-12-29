package laws_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/applystats"
)

// ApplyStatsLaw: however many distinct keys builder code produces, the table never
// holds more than MaxKeys plus "(other)", no apply is lost (counts and total time
// add up to what was recorded), and a key that fit keeps exact figures.
type ApplyStatsLaw struct {
	s     *applystats.Stats
	n     int
	total time.Duration
	exact map[string]applystats.Entry // model for the keys that fit
}

func (l *ApplyStatsLaw) Given() error {
	l.s, l.n, l.total, l.exact = applystats.New(0), 0, 0, map[string]applystats.Entry{}
	return nil
}

func (l *ApplyStatsLaw) Actions() []lexlegis.ActionDef {
	keys := make([]string, 400)
	for i := range keys {
		keys[i] = fmt.Sprintf("f%d.lua:x", i)
	}
	return []lexlegis.ActionDef{
		lexlegis.Action("record", lexlegis.Inputs{lexlegis.In("key", gen.Choice(keys)), lexlegis.In("ms", gen.Choice([]int{0, 1, 5, 90}))},
			func(k string, ms int) {
				d := time.Duration(ms) * time.Millisecond
				l.s.Record(k, d)
				l.n++
				l.total += d
				if e, ok := l.exact[k]; ok || len(l.exact) < applystats.MaxKeys {
					e.Key, e.Count, e.Total, e.Max = k, e.Count+1, e.Total+d, max(e.Max, d)
					l.exact[k] = e
				}
			}),
	}
}

func (l *ApplyStatsLaw) Check(c *lexlegis.C) {
	snap := l.s.Snapshot()
	var n int
	var total time.Duration
	for _, e := range snap {
		n += int(e.Count)
		total += e.Total
		if want, ok := l.exact[e.Key]; ok {
			c.Verify(e == want, "%s: got %+v, want %+v", e.Key, e, want)
		}
	}
	c.Verify(len(snap) <= applystats.MaxKeys+1, "%d keys", len(snap))
	c.Verify(n == l.n && total == l.total, "recorded %d/%v, snapshot has %d/%v", l.n, l.total, n, total)
}

func (*ApplyStatsLaw) MaxActions() int { return 600 }

func TestApplyStatsLaw(t *testing.T) {
	lexlegis.Run(t, func() *ApplyStatsLaw { return &ApplyStatsLaw{} })
}
