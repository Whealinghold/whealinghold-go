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
// every counter and histogram series only goes up between scrapes, a counter shows
// what was added, histogram buckets are cumulative and end at the count, and the
// labels stay bounded: "apply" has at most MaxKeys+1 values, every other label at most 10.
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
	// Keys are full series names, so a labelled counter is checked as exactly what it shows.
	counters := map[string]func(int64){
		"wheal_connections_total":                                        func(n int64) { set.ConnsTotal.Add(n) },
		"wheal_events_total":                                             func(n int64) { set.Events.Add(n) },
		"wheal_applies_total":                                            func(n int64) { set.Applies.Add(n) },
		"wheal_apply_errors_total":                                       func(n int64) { set.ApplyErrors.Add(n) },
		"wheal_flood_disconnects_total":                                  func(n int64) { set.FloodDrops.Add(n) },
		"wheal_idle_disconnects_total":                                   func(n int64) { set.IdleKicks.Add(n) },
		"wheal_slow_client_disconnects_total":                            func(n int64) { set.SlowDrops.Add(n) },
		`wheal_refused_connections_total{reason="ban"}`:                  func(n int64) { set.BanRefusals.Add(n) },
		`wheal_refused_connections_total{reason="per_ip_limit"}`:         func(n int64) { set.PerIPRefusals.Add(n) },
		"wheal_work_busy_total":                                          func(n int64) { set.WorkBusy.Add(n) },
		`wheal_apply_aborts_total{reason="timeout"}`:                     func(n int64) { set.AbortTimeout.Add(n) },
		`wheal_apply_aborts_total{reason="memory"}`:                      func(n int64) { set.AbortMemory.Add(n) },
		`wheal_apply_aborts_total{reason="heap"}`:                        func(n int64) { set.AbortHeap.Add(n) },
		`wheal_apply_aborts_total{reason="panic"}`:                       func(n int64) { set.AbortPanic.Add(n) },
		"wheal_mccp_connections_total":                                   func(n int64) { set.MCCPStarts.Add(n) },
		`wheal_output_bytes_total{compressed="false"}`:                   func(n int64) { set.OutPlain.Add(n) },
		`wheal_output_bytes_total{compressed="true"}`:                    func(n int64) { set.OutZlib.Add(n) },
		"wheal_mccp_uncompressed_bytes_total":                            func(n int64) { set.OutZlibRaw.Add(n) },
		"wheal_input_bytes_total":                                        func(n int64) { set.InBytes.Add(n) },
		"wheal_mssp_requests_total":                                      func(n int64) { set.MSSPRequests.Add(n) },
		`wheal_gmcp_messages_total{direction="in",outcome="delivered"}`:  func(n int64) { set.GMCPInOK.Add(n) },
		`wheal_gmcp_messages_total{direction="in",outcome="dropped"}`:    func(n int64) { set.GMCPInDropped.Add(n) },
		`wheal_gmcp_messages_total{direction="out",outcome="delivered"}`: func(n int64) { set.GMCPOutOK.Add(n) },
		`wheal_gmcp_messages_total{direction="out",outcome="dropped"}`:   func(n int64) { set.GMCPOutDrop.Add(n) },
		`wheal_http_rejected_total{reason="rate"}`:                       func(n int64) { set.HTTPRejectRate.Add(n) },
		`wheal_http_rejected_total{reason="concurrency"}`:                func(n int64) { set.HTTPRejectConc.Add(n) },
		`wheal_http_rejected_total{reason="queue"}`:                      func(n int64) { set.HTTPRejectQ.Add(n) },
		"wheal_http_requests_total":                                      func(n int64) { set.HTTPCalls.Add(n) },
		`wheal_log_messages_total{level="warn"}`:                         func(n int64) { set.LogWarn.Add(n) },
		`wheal_log_messages_total{level="error"}`:                        func(n int64) { set.LogError.Add(n) },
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
		lexlegis.Action("http_took", lexlegis.Inputs{lexlegis.In("ms", gen.Int(0, 20_000))},
			func(ms int) { set.HTTPDur.Observe(time.Duration(ms) * time.Millisecond) }),
		lexlegis.Action("gauges", lexlegis.Inputs{lexlegis.In("n", gen.Int(0, 300)), lexlegis.In("stop", gen.Int(0, 1))},
			func(n, stop int) {
				set.Conns.Store(int64(n))
				set.HTTPInFlight.Store(int64(n))
				set.EventsQueue.Store(int64(n))
				set.StopAt.Store(int64(stop) * time.Now().Add(time.Duration(n)*time.Second).UnixNano())
			}),
	}
}

// labelPair is one name="value" of a label set.
type labelPair struct{ name, val string }

func (l *MetricsLaw) Check(c *lexlegis.C) {
	var buf bytes.Buffer
	l.src.Write(&buf)
	text := buf.String()
	types := map[string]string{}
	values := map[string]int64{}
	valueSets := map[string]map[string]bool{} // label name -> values seen
	seen := map[string]bool{}
	lastLE := map[string]float64{} // histogram series (without le) -> previous bucket count
	infCount := map[string]float64{}
	histCount := map[string]float64{}
	c.Verify(strings.HasSuffix(text, "\n"), "output does not end with a newline")
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if rest, ok := strings.CutPrefix(line, "# TYPE "); ok {
			f := strings.Fields(rest)
			c.Verify(len(f) == 2 && metricName.MatchString(f[0]) && (f[1] == "counter" || f[1] == "gauge" || f[1] == "histogram"), "bad TYPE line %q", line)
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
		base, suffix := name, ""
		if types[name] == "" {
			for _, sfx := range []string{"_bucket", "_sum", "_count"} {
				if b, ok := strings.CutSuffix(name, sfx); ok && types[b] == "histogram" {
					base, suffix = b, sfx
				}
			}
		}
		c.Verify(types[base] != "", "sample %q before its TYPE", line)
		series := name + labels
		c.Verify(!seen[series], "series %s twice", series)
		seen[series] = true
		pairs, ok := parseLabels(labels)
		c.Verify(ok, "bad label set in %q", line)
		var le string
		var rest []string
		for _, p := range pairs {
			c.Verify(utf8.ValidString(p.val), "label value is not valid UTF-8 in %q", line)
			if p.name == "le" {
				le = p.val
				continue
			}
			rest = append(rest, p.name+"="+p.val)
			if valueSets[p.name] == nil {
				valueSets[p.name] = map[string]bool{}
			}
			valueSets[p.name][p.val] = true
		}
		hkey := base + "|" + strings.Join(rest, ",")
		switch {
		case types[base] == "counter" || suffix == "_bucket" || suffix == "_count" || suffix == "_sum":
			c.Verify(f >= l.prev[series], "%s went down: %v -> %v", series, l.prev[series], f)
			l.prev[series] = f
		}
		switch suffix {
		case "_bucket":
			c.Verify(le != "", "bucket without le: %q", line)
			c.Verify(f >= lastLE[hkey], "buckets of %s are not cumulative", hkey)
			lastLE[hkey] = f
			if le == "+Inf" {
				infCount[hkey] = f
			}
		case "_count":
			histCount[hkey] = f
		}
		if n, err := strconv.ParseInt(val, 10, 64); err == nil {
			values[series] = n
		}
	}
	for k, n := range infCount {
		c.Verify(histCount[k] == n, "%s: +Inf bucket %v != count %v", k, n, histCount[k])
	}
	for name, want := range l.adds {
		c.Verify(values[name] == want, "%s = %d, want %d", name, values[name], want)
	}
	for name, vs := range valueSets {
		limit := 10 // every label but apply is an enum
		if name == "apply" {
			limit = applystats.MaxKeys + 1
		}
		c.Verify(len(vs) <= limit, "label %s has %d distinct values", name, len(vs))
	}
}

// parseLabels reads `{a="x",b="y"}` with Prometheus escapes (\\ \" \n) and nothing
// else: closed quotes, no stray text. An empty string is an empty set.
func parseLabels(s string) ([]labelPair, bool) {
	if s == "" {
		return nil, true
	}
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil, false
	}
	s = s[1 : len(s)-1]
	var out []labelPair
	for s != "" {
		eq := strings.Index(s, `="`)
		if eq <= 0 || !metricName.MatchString(s[:eq]) {
			return nil, false
		}
		name := s[:eq]
		s = s[eq+2:]
		var val strings.Builder
		i := 0
		for ; i < len(s); i++ {
			if s[i] == '"' {
				break
			}
			switch s[i] {
			case '\n':
				return nil, false
			case '\\':
				i++
				if i == len(s) {
					return nil, false
				}
				switch s[i] {
				case '\\', '"':
					val.WriteByte(s[i])
				case 'n':
					val.WriteByte('\n')
				default:
					return nil, false
				}
			default:
				val.WriteByte(s[i])
			}
		}
		if i == len(s) {
			return nil, false
		}
		out = append(out, labelPair{name, val.String()})
		s = s[i+1:]
		if s != "" {
			if s[0] != ',' || len(s) == 1 {
				return nil, false
			}
			s = s[1:]
		}
	}
	return out, true
}

func (*MetricsLaw) Runs() int       { return 30 } // each scrape reads runtime stats
func (*MetricsLaw) MaxActions() int { return 10 }

func TestMetricsLaw(t *testing.T) { lexlegis.Run(t, func() *MetricsLaw { return &MetricsLaw{} }) }
