package loop

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// httpLoop runs the loop with an HTTP client that may reach srv, and returns the
// host's HTTP side.
func httpLoop(t *testing.T, srv *httptest.Server, conc int) (vm.HTTPHost, context.CancelFunc, <-chan struct{}) {
	t.Helper()
	pol, err := httpx.ParseAllow([]string{"http://" + strings.TrimPrefix(srv.URL, "http://")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cl, err := httpx.New(httpx.Config{Policy: pol, Concurrency: conc, Rate: 1000, Burst: 1000})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	hc, done := make(chan vm.Host, 1), make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, make(chan server.Event), Config{Heartbeat: time.Hour, HTTP: cl}, func(h vm.Host) (vm.Runtime, error) { hc <- h; return &rec{}, nil })
	}()
	return (<-hc).(vm.HTTPHost), cancel, done
}

func TestHTTPNotConfigured(t *testing.T) {
	h, _, _ := runLoop(t)
	err := h.(vm.HTTPHost).HTTPRequest(vm.HTTPRequest{Method: "GET", URL: "https://x.test"}, func(vm.HTTPResponse, error) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatal(err)
	}
}

func TestHTTPResultRunsAsApply(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("hi")) }))
	defer srv.Close()
	h, _, _ := httpLoop(t, srv, 2)
	got := make(chan vm.HTTPResponse, 2)
	cb := func(r vm.HTTPResponse, err error) error { got <- r; return err }
	for range 2 {
		if err := h.HTTPRequest(vm.HTTPRequest{Method: "GET", URL: srv.URL}, cb); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		select {
		case r := <-got:
			if r.Status != 200 || string(r.Body) != "hi" {
				t.Fatalf("%+v", r)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("callback never ran")
		}
	}
}

func TestHTTPQueueFullIsBusy(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	h, _, _ := httpLoop(t, srv, 1)
	defer close(release)
	cb := func(vm.HTTPResponse, error) error { return nil }
	req := vm.HTTPRequest{Method: "GET", URL: srv.URL}
	if err := h.HTTPRequest(req, cb); err != nil {
		t.Fatal(err)
	}
	<-started // the worker holds it; the queue is empty again
	for range httpQueue {
		if err := h.HTTPRequest(req, cb); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.HTTPRequest(req, cb); !errors.Is(err, ErrBusy) {
		t.Fatalf("want busy, got %v", err)
	}
}

func TestHTTPShutdownCancelsAndDrops(t *testing.T) {
	inFlight, cancelled := make(chan struct{}, 1), make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case inFlight <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		select {
		case cancelled <- struct{}{}:
		default:
		}
	}))
	defer srv.Close()
	h, cancel, stopped := httpLoop(t, srv, 1)
	cb := func(vm.HTTPResponse, error) error { t.Error("callback ran after shutdown"); return nil }
	for range 5 { // one running, four queued
		if err := h.HTTPRequest(vm.HTTPRequest{Method: "GET", URL: srv.URL}, cb); err != nil {
			t.Fatal(err)
		}
	}
	<-inFlight
	cancel()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return: an HTTP worker is stuck")
	}
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("the server never saw the request cancelled")
	}
	time.Sleep(50 * time.Millisecond)
}
