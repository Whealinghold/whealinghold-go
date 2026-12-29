package laws_test

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/applystats"
	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
)

// MetricsLaw: whatever counters are bumped and whatever apply keys are recorded
// (quotes, backslashes, newlines, junk), /metrics output is valid Prometheus text,
// every counter series only goes up between scrapes, a counter shows what was added,
// and the labels stay bounded: one label name ("apply"), at most MaxKeys+1 values.
type MetricsLaw struct {
	src  metrics.Sources
	prev map[string]float64
	adds map[string]int64
}

var (
	metricName   = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
	metricSample = regexp.MustCompile(`^([a-zA-Z_:][a-zA-Z0-9_:]*)(\{.*\})? (\S+)$`)
)

func (l *MetricsLaw) Given() error {
	l.src = metrics.Sources{Set: metrics.NewSet(), Stats: applystats.New(0), Heartbeat: time.Second}
	l.prev, l.adds = map[string]float64{}, map[string]int64{}
	return nil
}

func (l *MetricsLaw) Actions() []lexlegis.ActionDef {
	set := l.src.Set
	counters := map[string]func(int64){
		"wheal_connections_total":         func(n int64) { set.ConnsTotal.Add(n) },
		"wheal_events_total":              func(n int64) { set.Events.Add(n) },
		"wheal_applies_total":             func(n int64) { set.Applies.Add(n) },
		"wheal_apply_errors_total":        func(n int64) { set.ApplyErrors.Add(n) },
		"wheal_flood_disconnects_total":   func(n int64) { set.FloodDrops.Add(n) },
		"wheal_idle_disconnects_total":    func(n int64) { set.IdleKicks.Add(n) },
		"wheal_refused_connections_total": func(n int64) { set.BanRefusals.Add(n) },
		"wheal_work_busy_total":           func(n int64) { set.WorkBusy.Add(n) },
	}
	var names []string
	for k := range counters {
		names = append(names, k)
	}
	slices.Sort(names)
	nasty := []string{`a"b`, `a\b`, "a\nb", `\`, `"`, "\n", `a\"b`, "ünï", "{}=,", "", "\r\n# TYPE x gauge", "\xff\xfe", "a\xc3"}
	return []lexlegis.ActionDef{
		lexlegis.Action("bump", lexlegis.Inputs{lexlegis.In("name", gen.Choice(names)), lexlegis.In("n", gen.Int(0, 50))},
			func(name string, n int) {
				counters[name](int64(n))
				l.adds[name] += int64(n)
			}),
		lexlegis.Action("record", lexlegis.Inputs{lexlegis.In("key", gen.String()), lexlegis.In("ms", gen.Int(0, 20))},
			func(k string, ms int) { l.src.Stats.Record(k, time.Duration(ms)*time.Millisecond) }),
		lexlegis.Action("record_nasty", lexlegis.Inputs{lexlegis.In("key", gen.Choice(nasty))},
			func(k string) { l.src.Stats.Record(k, time.Millisecond) }),
		lexlegis.Action("record_many", lexlegis.Inputs{lexlegis.In("from", gen.Int(0, 100_000))}, func(from int) {
			for i := range 300 { // more distinct keys than the table holds
				l.src.Stats.Record(fmt.Sprintf("k%d", from+i), time.Millisecond)
			}
		}),
	}
}

func (l *MetricsLaw) Check(c *lexlegis.C) {
	var buf bytes.Buffer
	l.src.Write(&buf)
	text := buf.String()
	types := map[string]string{}
	values := map[string]int64{}
	applyLabels := map[string]bool{}
	seen := map[string]bool{}
	c.Verify(strings.HasSuffix(text, "\n"), "output does not end with a newline")
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if rest, ok := strings.CutPrefix(line, "# TYPE "); ok {
			f := strings.Fields(rest)
			c.Verify(len(f) == 2 && metricName.MatchString(f[0]) && (f[1] == "counter" || f[1] == "gauge"), "bad TYPE line %q", line)
			c.Verify(types[f[0]] == "", "TYPE for %s twice", f[0])
			types[f[0]] = f[1]
			continue
		}
		if strings.HasPrefix(line, "# HELP ") {
			continue
		}
		m := metricSample.FindStringSubmatch(line)
		c.Verify(m != nil, "line is not a sample: %q", line)
		if m == nil {
			return
		}
		name, labels, val := m[1], m[2], m[3]
		f, err := strconv.ParseFloat(val, 64)
		c.Verify(err == nil, "bad value in %q", line)
		c.Verify(types[name] != "", "sample %q before its TYPE", line)
		series := name + labels
		c.Verify(!seen[series], "series %s twice", series)
		seen[series] = true
		if labels != "" {
			k, ok := parseApplyLabel(labels)
			c.Verify(ok, "bad label set in %q", line)
			c.Verify(utf8.ValidString(k), "label value is not valid UTF-8 in %q", line)
			applyLabels[k] = true
		}
		if types[name] == "counter" {
			c.Verify(f >= l.prev[series], "counter %s went down: %v -> %v", series, l.prev[series], f)
			l.prev[series] = f
		}
		if n, err := strconv.ParseInt(val, 10, 64); err == nil {
			values[name] = n
		}
	}
	for name, want := range l.adds {
		c.Verify(values[name] == want, "%s = %d, want %d", name, values[name], want)
	}
	c.Verify(len(applyLabels) <= applystats.MaxKeys+1, "%d distinct apply labels", len(applyLabels))
}

// parseApplyLabel reads `{apply="..."}` with Prometheus escapes (\\ \" \n) and
// nothing else: one label, closed quote, no stray text.
func parseApplyLabel(s string) (string, bool) {
	rest, ok := strings.CutPrefix(s, `{apply="`)
	if !ok || !strings.HasSuffix(rest, `"}`) {
		return "", false
	}
	rest = strings.TrimSuffix(rest, `"}`)
	var out strings.Builder
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '"', '\n':
			return "", false
		case '\\':
			i++
			if i == len(rest) {
				return "", false
			}
			switch rest[i] {
			case '\\', '"':
				out.WriteByte(rest[i])
			case 'n':
				out.WriteByte('\n')
			default:
				return "", false
			}
		default:
			out.WriteByte(rest[i])
		}
	}
	return out.String(), true
}

func (*MetricsLaw) Runs() int       { return 30 } // each scrape reads runtime stats
func (*MetricsLaw) MaxActions() int { return 10 }

func TestMetricsLaw(t *testing.T) { lexlegis.Run(t, func() *MetricsLaw { return &MetricsLaw{} }) }
