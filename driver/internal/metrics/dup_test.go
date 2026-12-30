package metrics

import (
	"strings"
	"testing"
)

// A metric family may have only one TYPE line, or a scraper rejects the page.
func TestNoDuplicateTypeLines(t *testing.T) {
	s := NewSet()
	s.Lib.Record(KindCounter, "x", "a", 1)
	var b strings.Builder
	Sources{Set: s, Heartbeat: 1}.Write(&b)
	seen := map[string]bool{}
	for l := range strings.Lines(b.String()) {
		if strings.HasPrefix(l, "# TYPE ") {
			n := strings.Fields(l)[2]
			if seen[n] {
				t.Errorf("duplicate TYPE for %s", n)
			}
			seen[n] = true
		}
	}
}
