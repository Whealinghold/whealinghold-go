package laws_test

import (
	"fmt"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/llm"
)

func llmLawConfig(extra string) *llm.Config {
	src := `{"endpoint":"https://gw.example/v1","key_env":"K","daily_tokens":1000,"concurrency":2,"queue":3,` + extra + `
	 "aliases":{"a":{"model":"m","daily_tokens":600},"b":{"model":"m"}}}`
	c, err := llm.ParseConfig([]byte(src), func(string) string { return "k" }, nil)
	if err != nil {
		panic(err)
	}
	return c
}

type llmClock struct{ t time.Time }

func (c *llmClock) now() time.Time { return c.t }

// LLMBudgetLaw: over random admit, settle, release and clock steps, tokens spent or
// reserved today never pass the daily cap (global or per alias) when calls cost no more
// than they reserved; pool slots in use never pass concurrency + queue; a refused call
// changes nothing; the ledger equals a plain model; the day rolls at UTC midnight.
type LLMBudgetLaw struct {
	g     *llm.Gate
	clk   *llmClock
	open  []openRes
	day   string
	used  int64
	alias map[string]int64
}

type openRes struct {
	r      *llm.Reservation
	alias  string
	tokens int64
	day    string
}

func (l *LLMBudgetLaw) Given() error {
	l.clk = &llmClock{time.Date(2026, 1, 1, 22, 0, 0, 0, time.UTC)}
	l.g = llm.NewGate(llmLawConfig(`"rate_per_user":"100000/sec","rate_per_file":"100000/sec","rate_global":"100000/sec",`), l.clk.now)
	l.day, l.alias = "2026-01-01", map[string]int64{}
	return nil
}

func (l *LLMBudgetLaw) roll() {
	if d := l.clk.t.UTC().Format(time.DateOnly); d != l.day {
		l.day, l.used, l.alias = d, 0, map[string]int64{}
	}
}

func (l *LLMBudgetLaw) drop(i int) { l.open = append(l.open[:i], l.open[i+1:]...) }

func (l *LLMBudgetLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("admit", lexlegis.Inputs{lexlegis.In("alias", gen.Choice([]string{"a", "b"})), lexlegis.In("tokens", gen.Int(1, 500))}, func(alias string, tokens int) {
			l.roll()
			before, beforeUsed := len(l.open), l.used
			r, code := l.g.Admit(alias, "u", "f", int64(tokens))
			if code != "" {
				if p, used := l.g.Snapshot(); p != before || used != beforeUsed {
					panic(fmt.Sprintf("a refused call (%s) changed the ledger: pending %d->%d used %d->%d", code, before, p, beforeUsed, used))
				}
				return
			}
			l.open = append(l.open, openRes{r, alias, int64(tokens), l.day})
			l.used += int64(tokens)
			l.alias[alias] += int64(tokens)
		}),
		lexlegis.Action("settle", lexlegis.Inputs{lexlegis.In("i", gen.Int(0, 9)), lexlegis.In("pct", gen.Int(0, 100))}, func(i, pct int) {
			if len(l.open) == 0 {
				return
			}
			o := l.open[i%len(l.open)]
			actual := o.tokens * int64(pct) / 100
			l.g.Settle(o.r, actual)
			l.roll()
			if o.day == l.day {
				l.used += actual - o.tokens
				l.alias[o.alias] += actual - o.tokens
			}
			l.drop(i % len(l.open))
		}),
		lexlegis.Action("release", lexlegis.Inputs{lexlegis.In("i", gen.Int(0, 9))}, func(i int) {
			if len(l.open) == 0 {
				return
			}
			o := l.open[i%len(l.open)]
			l.g.Release(o.r)
			l.roll()
			if o.day == l.day {
				l.used -= o.tokens
				l.alias[o.alias] -= o.tokens
			}
			l.drop(i % len(l.open))
		}),
		lexlegis.Action("advance", lexlegis.Inputs{lexlegis.In("mins", gen.Int(0, 90))}, func(mins int) {
			l.clk.t = l.clk.t.Add(time.Duration(mins) * time.Minute)
		}),
	}
}

func (l *LLMBudgetLaw) Check(c *lexlegis.C) {
	l.roll()
	pending, used := l.g.Snapshot()
	c.Verify(pending == len(l.open), "pending %d, model %d", pending, len(l.open))
	c.Verify(pending <= 2+3, "%d calls hold slots, the limit is 5", pending)
	c.Verify(used == l.used, "ledger %d, model %d", used, l.used)
	c.Verify(used >= 0 && used <= 1000, "used %d is outside 0..1000", used)
	for a, n := range l.alias {
		c.Verify(n >= 0 && n <= map[string]int64{"a": 600, "b": 1000}[a], "alias %s used %d", a, n)
	}
}

func TestLLMBudgetLaw(t *testing.T) { lexlegis.Run(t, func() *LLMBudgetLaw { return &LLMBudgetLaw{} }) }

// LLMRateLaw: varying `user` does not beat the per-file or global rate. Over any run,
// calls admitted never pass the burst plus the time elapsed times the rate, for each
// user, each file and overall.
type LLMRateLaw struct {
	g       *llm.Gate
	clk     *llmClock
	elapsed float64 // seconds since start
	user    map[string]int
	file    map[string]int
	total   int
}

func (l *LLMRateLaw) Given() error {
	l.clk = &llmClock{time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	l.g = llm.NewGate(llmLawConfig(`"rate_per_user":"3/min","rate_per_file":"4/min","rate_global":"9/min",`), l.clk.now)
	l.user, l.file = map[string]int{}, map[string]int{}
	return nil
}

func (l *LLMRateLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("call", lexlegis.Inputs{
			lexlegis.In("user", gen.Choice([]string{"", "ann", "bob", "cy", "dee", "eve", "fay"})),
			lexlegis.In("file", gen.Choice([]string{"std/a.lua", "std/b.lua", "std/c.lua"})),
		}, func(user, file string) {
			r, code := l.g.Admit("b", user, file, 1)
			if code != "" {
				return
			}
			l.g.Release(r)
			l.user[user]++
			l.file[file]++
			l.total++
		}),
		lexlegis.Action("advance", lexlegis.Inputs{lexlegis.In("s", gen.Int(0, 40))}, func(s int) {
			l.clk.t = l.clk.t.Add(time.Duration(s) * time.Second)
			l.elapsed += float64(s)
		}),
	}
}

func (l *LLMRateLaw) Check(c *lexlegis.C) {
	within := func(n int, burst, perMin float64) bool { return float64(n) <= burst+l.elapsed*perMin/60+1e-9 }
	for u, n := range l.user {
		c.Verify(within(n, 3, 3), "user %q admitted %d in %.0fs", u, n, l.elapsed)
	}
	for f, n := range l.file {
		c.Verify(within(n, 4, 4), "file %q admitted %d in %.0fs", f, n, l.elapsed)
	}
	c.Verify(within(l.total, 9, 9), "admitted %d in %.0fs", l.total, l.elapsed)
}

func TestLLMRateLaw(t *testing.T) { lexlegis.Run(t, func() *LLMRateLaw { return &LLMRateLaw{} }) }

// LLMSanitizeLaw: for any bytes, a reply is valid UTF-8, holds no control character
// except newline and tab, no C1 character and no bidi or zero-width formatting
// character, and a clean reply is returned unchanged.
type LLMSanitizeLaw struct{ last string }

var llmFragments = []string{"", "\x1b[31m", "\xff\xfa", "\u202e", "\u2066x\u2069", "\u0085", "\r\n", "\u200b", "{red}", "\U0001F600", "\xc0\xaf"}

func (l *LLMSanitizeLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("sanitize", lexlegis.Inputs{
			lexlegis.In("a", gen.Int(0, 255)), lexlegis.In("b", gen.Int(0, 255)), lexlegis.In("c", gen.Int(0, 255)),
			lexlegis.In("frag", gen.Choice(llmFragments)), lexlegis.In("text", gen.String()),
		}, func(a, b, c int, frag, text string) {
			raw := string([]byte{byte(a), byte(b), byte(c)}) + frag + text + string([]byte{byte(c), byte(a)})
			out := llm.Sanitize(raw)
			if !utf8.ValidString(out) {
				panic(fmt.Sprintf("invalid UTF-8 from %q", raw))
			}
			for _, r := range out {
				if r != '\n' && r != '\t' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || r == 0x200b || r == 0xfeff) {
					panic(fmt.Sprintf("U+%04X survived from %q", r, raw))
				}
			}
			if llm.Sanitize(out) != out {
				panic("Sanitize is not idempotent")
			}
			l.last = out
		}),
	}
}

func (l *LLMSanitizeLaw) Given() error { return nil }

func (l *LLMSanitizeLaw) Check(c *lexlegis.C) {
	c.Verify(utf8.ValidString(l.last), "the last reply is not valid UTF-8")
}

func TestLLMSanitizeLaw(t *testing.T) {
	lexlegis.Run(t, func() *LLMSanitizeLaw { return &LLMSanitizeLaw{} })
}
