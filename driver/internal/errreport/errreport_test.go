package errreport

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type collect struct {
	mu sync.Mutex
	ev []Event
}

func (c *collect) Send(_ context.Context, e Event) error {
	c.mu.Lock()
	c.ev = append(c.ev, e)
	c.mu.Unlock()
	return nil
}

func TestReportsErrorsOnlyAndScrubs(t *testing.T) {
	c := &collect{}
	r := New(c)
	log := slog.New(r.Handler(slog.NewTextHandler(io.Discard, nil)))
	log.Info("fine", "err", "x")
	log.Error("lib error", "apply", "input", "conn", 7, "remote", "203.0.113.9:5000",
		"err", "std/login.lua:12: bad password=hunter2 from 203.0.113.9:4000 bob@example.com [::1] postgres://u:pw@db/x")
	log.Error("lib error", "apply", "secret", "err", "std/login.lua:3: hunter2")
	r.Close(time.Second)
	if len(c.ev) != 2 {
		t.Fatalf("want 2 events, got %d", len(c.ev))
	}
	e := c.ev[0]
	if e.Apply != "input" || e.File != "std/login.lua" {
		t.Errorf("apply/file: %+v", e)
	}
	for _, bad := range []string{"hunter2", "203.0.113.9", "bob@", "::1", ":pw@"} {
		if strings.Contains(e.Err, bad) || strings.Contains(e.Message, bad) {
			t.Errorf("%q leaked: %+v", bad, e)
		}
	}
	if s := c.ev[1]; strings.Contains(s.Err, "hunter2") || s.File != "" {
		t.Errorf("secret apply leaked: %+v", s)
	}
}

type stuck struct{ release chan struct{} }

func (s stuck) Send(ctx context.Context, _ Event) error {
	select {
	case <-s.release:
	case <-ctx.Done():
	}
	return nil
}

func TestFullQueueDropsWithoutBlocking(t *testing.T) {
	s := stuck{make(chan struct{})}
	r := New(s)
	log := slog.New(r.Handler(slog.NewTextHandler(io.Discard, nil)))
	done := make(chan struct{})
	go func() {
		for range 3 * queueDepth {
			log.Error("boom")
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("logging blocked on a stuck tracker")
	}
	if r.Dropped() < queueDepth {
		t.Errorf("dropped %d", r.Dropped())
	}
	r.Close(50 * time.Millisecond) // gives up on the stuck sink
	log.Error("after close")       // must not panic
}

func TestSentrySink(t *testing.T) {
	var got string
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		got, auth = req.URL.Path+"\n"+string(b), req.Header.Get("X-Sentry-Auth")
	}))
	defer srv.Close()
	s, err := NewSentry("http://abc@" + strings.TrimPrefix(srv.URL, "http://") + "/42")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), Event{Time: time.Now(), Message: "lib error", Apply: "input", File: "a.lua", Err: "oops"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "/api/42/envelope/\n") || !strings.Contains(got, `"apply":"input"`) || !strings.Contains(auth, "sentry_key=abc") {
		t.Errorf("path/body %q auth %q", got, auth)
	}
	for _, bad := range []string{"", "nonsense", "https://host/1", "https://k@host", "https://k@host/a/b"} {
		if _, err := NewSentry(bad); err == nil || strings.Contains(err.Error(), bad+"x") {
			t.Errorf("DSN %q accepted", bad)
		}
	}
}

func TestScrubCompressedIPv6(t *testing.T) {
	for _, in := range []string{"bad address fe80::1234", "from 2001:db8::1 x", "::1 up", "a 2001:db8:0:0:0:0:0:1 b"} {
		out := scrub(in)
		if !strings.Contains(out, "[addr]") || strings.ContainsAny(out, "0123456789") && strings.Contains(out, "::") || strings.Contains(out, "2001") || strings.Contains(out, "fe80") {
			t.Errorf("scrub(%q) = %q", in, out)
		}
	}
}
