package metrics

import (
	"fmt"
	"strings"
	"testing"
)

func TestVecAndLibMetrics(t *testing.T) {
	s := NewSet()
	s.Disconnects.Add(2, "idle")
	s.HTTPByHost.Add(1, "api.example", "5xx")
	s.ObjectEvent("refused_objects", 7)
	if s.Limits.Get("objects") != 1 || s.Objects.Load() != 7 {
		t.Error("object refusal not counted as a limit hit with the live gauge")
	}
	for i := range maxSeries + 5 { // an unbounded label folds into "other"
		s.Limits.Add(1, fmt.Sprint("l", i))
	}
	if got := s.Limits.Get("other"); got < 5 {
		t.Errorf("other = %d, want 5", got)
	}
	l := s.Lib
	for _, c := range []struct {
		kind, name, label string
		v                 float64
		ok                bool
	}{
		{KindCounter, "logins", "ok", 2, true},
		{KindGauge, "logins", "", 1, false}, // kind is fixed on first use
		{KindGauge, "rooms", "", 40, true},
		{KindHist, "fight_len", "", 12, true},
		{KindCounter, "Bad", "", 1, false},
		{KindCounter, "logins", "bad label!", 1, false},
		{KindCounter, "logins", "ok", -1, false},
	} {
		if err := l.Record(c.kind, c.name, c.label, c.v); (err == nil) != c.ok {
			t.Errorf("%v: err %v", c, err)
		}
	}
	var b strings.Builder
	Sources{Set: s, Heartbeat: 1}.Write(&b)
	for _, want := range []string{
		`wheal_disconnects_total{reason="idle"} 2`, `wheal_http_calls_total{host="api.example",class="5xx"} 1`,
		`wheal_lib_logins{label="ok"} 2`, "wheal_lib_rooms 40", `wheal_lib_fight_len_bucket{le="10"} 0`, `wheal_lib_fight_len_bucket{le="100"} 1`,
		"wheal_loop_iteration_seconds_count", "wheal_objects 7",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
}
