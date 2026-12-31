package luart

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// /time while the clocks are loading, degraded (a failed read holds writes) or unsaved (a failed
// save). The laws never make the store fail, so these cases are written out here. The staff member
// must be told why, no clock may move, and nothing may be saved while writes are held.
func TestTimeStaffCommandDaemonStates(t *testing.T) {
	typed := func(h *timeHost, line string) string {
		h.take(1)
		h.line(1, line)
		return strings.TrimSpace(h.take(1))
	}
	boot := func(pre func(*timeHost)) *timeHost {
		h := newTimeLaw(t, tsRoomFiles(), pre, nil)
		t.Cleanup(func() { _ = h.rt.Close() })
		h.opts = map[string]string{}
		h.register(1, "root", "root")
		h.take(1)
		return h
	}

	t.Run("loading", func(t *testing.T) {
		h := boot(func(h *timeHost) { h.mute = true })
		if got := typed(h, "/time"); !strings.HasPrefix(got, "Clocks: loading") {
			t.Errorf("overview while loading: %q", got)
		}
		for _, l := range []string{"/time set earth 2030-3-5", "/time pause earth", "/time resume earth"} {
			if got := typed(h, l); got != "The clocks are still loading." {
				t.Errorf("%s: %q", l, got)
			}
		}
		if h.saveCall != 0 || h.metric("time_changes/refused") != 3 || h.metric("time_changes/set") != 0 {
			t.Errorf("saves %d, refused %v, set %v", h.saveCall, h.metric("time_changes/refused"), h.metric("time_changes/set"))
		}
		h.release()
		if got := typed(h, "/time set earth 2030-3-5"); got != "Done: set earth." {
			t.Errorf("after the read: %q", got)
		}
		if got := h.date("earth"); got != "2030-3-5 0:0:0" {
			t.Errorf("earth is %s", got)
		}
	})

	t.Run("degraded", func(t *testing.T) {
		h := boot(func(h *timeHost) { h.loadErr = errors.New("disk gone") })
		before := h.date("earth")
		if got := typed(h, "/time"); !strings.HasPrefix(got, "Clocks: degraded") || !strings.Contains(got, "(writes held: ") {
			t.Errorf("overview while degraded: %q", got)
		}
		for _, l := range []string{"/time set earth 2030-3-5", "/time pause far", "/time resume far", "/time set nowhere 2030-3-5"} {
			want := "The saved clock state is unavailable."
			if got := typed(h, l); got != want {
				t.Errorf("%s: %q", l, got)
			}
		}
		if h.saveCall != 0 || h.metric("time_changes/refused") != 4 || h.date("earth") != before {
			t.Errorf("saves %d, refused %v, earth %s (was %s)", h.saveCall, h.metric("time_changes/refused"), h.date("earth"), before)
		}
		h.loadErr = nil
		h.advance(10 * time.Minute) // the retry timer runs from 30 s
		h.take(1)
		if got := typed(h, "/time pause far"); got != "Done: pause far." {
			t.Errorf("after the retry: %q (state %s)", got, h.state())
		}
	})

	t.Run("unsaved", func(t *testing.T) {
		h := boot(nil)
		h.saveErr = errors.New("disk full")
		if got := typed(h, "/time set far 12-3-4 05:06:07"); got != "Done: set far." {
			t.Errorf("set with a failing store: %q", got)
		}
		if got := typed(h, "/time"); !strings.HasPrefix(got, "Clocks: ready, unsaved") {
			t.Errorf("overview with an unsaved change: %q", got)
		}
		if got := h.date("far"); got != "12-3-4 5:6:7" {
			t.Errorf("far is %s", got)
		}
		h.saveErr = nil
		h.advance(10 * time.Minute)
		h.take(1)
		if got := typed(h, "/time"); !strings.HasPrefix(got, "Clocks: ready\n") {
			t.Errorf("overview after the retry: %q", got)
		}
		if rec := h.record("far"); rec == nil || rec["anchor_game"] == float64(0) {
			t.Errorf("the retry saved %v", rec)
		}
	})
}
