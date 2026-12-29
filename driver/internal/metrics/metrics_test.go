package metrics

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/applystats"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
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

func TestHealthzAllowsSlowLibLoad(t *testing.T) {
	s := NewSet()
	s.Loading.Store(true)
	s.Beat.Store(time.Now().Add(-time.Minute).UnixNano())
	h := Sources{Set: s, Heartbeat: time.Second}.Handler()
	if w := get(t, h, "/healthz"); w.Code != 200 {
		t.Errorf("healthz while loading: %d", w.Code)
	}
	if w := get(t, h, "/readyz"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("readyz while loading: %d", w.Code)
	}
	s.Beat.Store(time.Now().Add(-LoadGrace - time.Second).UnixNano())
	if w := get(t, h, "/healthz"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("healthz for a load past the grace: %d", w.Code)
	}
	s.Loading.Store(false)
	if w := get(t, h, "/healthz"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("healthz after loading with a stale beat: %d", w.Code)
	}
}

func TestReadyz(t *testing.T) {
	s := NewSet()
	w := store.NewWorker(store.NewMemory(), 1, time.Second)
	defer w.Close()
	src := Sources{Set: s, Store: w, Heartbeat: time.Second}
	h := src.Handler()
	if r := get(t, h, "/readyz"); r.Code != 200 {
		t.Fatalf("fresh: %d", r.Code)
	}
	s.StopAt.Store(time.Now().Add(5 * time.Second).UnixNano())
	if r := get(t, h, "/readyz"); r.Code != http.StatusServiceUnavailable || !strings.Contains(r.Body.String(), "shutting down") {
		t.Errorf("during countdown: %d %q", r.Code, r.Body.String())
	}
	if r := get(t, h, "/healthz"); r.Code != 200 {
		t.Errorf("liveness must stay green during the countdown: %d", r.Code)
	}
	body := get(t, h, "/metrics").Body.String()
	for _, want := range []string{"wheal_shutting_down 1", "wheal_shutdown_remaining_seconds 4."} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}

// Every series the driver promises is in the scrape from the first one, at zero.
func TestFirstScrapeHasEverySeries(t *testing.T) {
	st := store.NewWorker(store.NewMemory(), 4, time.Second)
	defer st.Close()
	src := Sources{Set: NewSet(), Stats: applystats.New(0), Store: st, Tracker: fakeTracker{}, Heartbeat: time.Second, Version: "v1", HeapLimit: 1 << 30}
	body := get(t, src.Handler(), "/metrics").Body.String()
	for _, want := range []string{
		`wheal_build_info{version="v1",go_version="go`, "wheal_start_time_seconds ", "wheal_shutting_down 0",
		`wheal_apply_aborts_total{reason="timeout"} 0`, `wheal_apply_aborts_total{reason="memory"} 0`,
		`wheal_apply_aborts_total{reason="heap"} 0`, `wheal_apply_aborts_total{reason="panic"} 0`,
		`wheal_apply_duration_seconds_bucket{le="+Inf"} 0`, "wheal_apply_duration_seconds_count 0",
		`wheal_refused_connections_total{reason="ban"} 0`, `wheal_refused_connections_total{reason="per_ip_limit"} 0`,
		"wheal_slow_client_disconnects_total 0", "wheal_mccp_connections_total 0",
		`wheal_output_bytes_total{compressed="true"} 0`, `wheal_output_bytes_total{compressed="false"} 0`,
		"wheal_mccp_uncompressed_bytes_total 0", "wheal_input_bytes_total 0", "wheal_mssp_requests_total 0",
		`wheal_gmcp_messages_total{direction="in",outcome="dropped"} 0`, `wheal_gmcp_messages_total{direction="out",outcome="delivered"} 0`,
		"wheal_http_in_flight 0", `wheal_http_rejected_total{reason="queue"} 0`, "wheal_http_request_duration_seconds_count 0",
		`wheal_store_duration_seconds_bucket{op="save",le="0.001"} 0`, `wheal_store_duration_seconds_count{op="load"} 0`,
		`wheal_store_duration_seconds_count{op="list"} 0`, "wheal_load_failures_total 0",
		"wheal_events_queue_depth 0", `wheal_log_messages_total{level="warn"} 0`, `wheal_log_messages_total{level="error"} 0`,
		"wheal_tracker_failed_total 7", "wheal_tracker_dropped_total 3", "wheal_goroutines ", "wheal_heap_limit_bytes 1073741824",
		"wheal_gc_pause_seconds_total ",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
}

type fakeTracker struct{}

func (fakeTracker) Dropped() int64 { return 3 }
func (fakeTracker) Failed() int64  { return 7 }

// Apply series come out in key order, so a scrape's diff is stable.
func TestApplySeriesAreSorted(t *testing.T) {
	st := applystats.New(0)
	st.Record("b.lua:x", time.Second) // the slowest, which Snapshot would list first
	st.Record("a.lua:x", time.Millisecond)
	st.Record("c.lua:x", time.Millisecond)
	body := get(t, Sources{Set: NewSet(), Stats: st, Heartbeat: time.Second}.Handler(), "/metrics").Body.String()
	ia, ib, ic := strings.Index(body, `calls_total{apply="a.lua`), strings.Index(body, `calls_total{apply="b.lua`), strings.Index(body, `calls_total{apply="c.lua`)
	if ia >= ib || ib >= ic {
		t.Errorf("order %d %d %d", ia, ib, ic)
	}
	if !strings.Contains(body, `wheal_apply_duration_seconds_bucket{le="1"} 3`) || !strings.Contains(body, `wheal_apply_duration_seconds_bucket{le="0.001"} 2`) {
		t.Errorf("histogram:\n%s", body)
	}
}

func TestStoreDurationsAndLoadFailures(t *testing.T) {
	w := store.NewWorker(store.NewMemory(), 8, time.Second)
	done := make(chan struct{})
	_ = w.Save("a", []byte("1"))
	_ = w.Load("missing", func([]byte, error) {})
	_ = w.List("", func([]string, error) { close(done) })
	<-done
	w.Close()
	if w.Durations(store.OpSave).Count() != 1 || w.Durations(store.OpLoad).Count() != 1 || w.Durations(store.OpList).Count() != 1 {
		t.Errorf("counts %d %d %d", w.Durations(store.OpSave).Count(), w.Durations(store.OpLoad).Count(), w.Durations(store.OpList).Count())
	}
	if w.LoadFailed() != 0 {
		t.Error("a missing key is not a load failure")
	}
}

func TestCountLogs(t *testing.T) {
	s := NewSet()
	var out strings.Builder
	inner := slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelError}) // WARN would be dropped by it
	l := slog.New(CountLogs(inner, s)).With("k", "v")
	l.Debug("d")
	l.Info("i")
	l.Warn("w")
	l.Warn("w2")
	l.Error("e")
	if s.LogWarn.Load() != 2 || s.LogError.Load() != 1 {
		t.Errorf("warn %d error %d", s.LogWarn.Load(), s.LogError.Load())
	}
	if strings.Contains(out.String(), "msg=w") || !strings.Contains(out.String(), "msg=e") || !strings.Contains(out.String(), "k=v") {
		t.Errorf("inner output: %q", out.String())
	}
}
