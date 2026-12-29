package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/applystats"
)

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestMetricsText(t *testing.T) {
	s := NewSet()
	s.Applies.Add(3)
	s.ApplyErrors.Add(1)
	st := applystats.New(time.Millisecond)
	st.Record(`std/a"b.lua:input`, 5*time.Millisecond) // slow, and a label that needs escaping
	w := get(t, Sources{Set: s, Stats: st, Heartbeat: time.Second}.Handler(), "/metrics")
	body := w.Body.String()
	for _, want := range []string{
		"wheal_applies_total 3", "wheal_apply_errors_total 1", "wheal_slow_applies_total 1",
		`wheal_apply_calls_total{apply="std/a\"b.lua:input"} 1`, "wheal_heap_bytes", "wheal_call_outs_pending 0",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
	if strings.Contains(body, "wheal_save_queue_depth") {
		t.Error("store metrics shown with no store")
	}
}

func TestHealthz(t *testing.T) {
	s := NewSet()
	src := Sources{Set: s, Heartbeat: 100 * time.Millisecond}
	if w := get(t, src.Handler(), "/healthz"); w.Code != 200 {
		t.Fatalf("fresh loop: %d", w.Code)
	}
	s.Beat.Store(time.Now().Add(-time.Second).UnixNano()) // the loop stopped ticking
	if w := get(t, src.Handler(), "/healthz"); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("stalled loop: %d", w.Code)
	}
	s.Beat.Store(time.Now().UnixNano())
	if w := get(t, src.Handler(), "/healthz"); w.Code != 200 {
		t.Fatalf("recovered loop: %d", w.Code)
	}
}
