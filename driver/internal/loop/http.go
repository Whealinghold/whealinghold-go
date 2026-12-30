package loop

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// httpQueue is how many outbound requests may wait for a free HTTP worker.
const httpQueue = 32

type httpJob struct {
	req  vm.HTTPRequest
	done func(vm.HTTPResponse, error) error
}

// HTTPRequest is the http_request efun (vm.HTTPHost). The request waits in a queue
// for one of the HTTP workers, which are separate from the Work pool so slow web
// servers cannot hold up password hashing.
func (g *game) HTTPRequest(req vm.HTTPRequest, done func(vm.HTTPResponse, error) error) error {
	if g.cfg.HTTP == nil || g.httpq == nil {
		return errors.New("outbound http is not configured")
	}
	select {
	case g.httpq <- httpJob{req, done}:
		return nil
	default:
		g.cfg.Metrics.WorkBusy.Add(1)
		g.cfg.Metrics.HTTPRejectQ.Add(1)
		g.cfg.Metrics.Limits.Add(1, "http_queue")
		return ErrBusy
	}
}

func (g *game) initHTTP() {
	if g.cfg.HTTP != nil {
		g.httpq = make(chan httpJob, httpQueue)
	}
}

// startHTTP starts the HTTP workers, one per allowed call in flight. They end with
// g.ctx: a running request is cancelled and queued ones are dropped.
func (g *game) startHTTP(pool *sync.WaitGroup) {
	if g.httpq == nil {
		return
	}
	for range g.cfg.HTTP.Concurrency() {
		pool.Go(g.httpLoop)
	}
}

func (g *game) httpLoop() {
	for g.ctx.Err() == nil {
		select {
		case <-g.ctx.Done():
			return
		case j := <-g.httpq:
			res, err := g.doHTTP(j.req)
			select {
			case g.loaded <- func() error { return j.done(res, err) }:
			case <-g.ctx.Done():
				return
			}
		}
	}
}

// doHTTP turns a panic into a generic error: the request may hold a secret.
func (g *game) doHTTP(r vm.HTTPRequest) (res vm.HTTPResponse, err error) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("http_request panicked", "type", fmt.Sprintf("%T", p))
			res, err = vm.HTTPResponse{}, errors.New("failed: internal error")
		}
	}()
	g.cfg.Metrics.HTTPInFlight.Add(1)
	defer g.cfg.Metrics.HTTPInFlight.Add(-1)
	req := httpx.Request{Method: r.Method, URL: r.URL, URLSecret: r.URLSecret, Body: r.Body, Caller: r.Caller}
	for _, h := range r.Headers {
		req.Headers = append(req.Headers, httpx.Header(h))
	}
	out, err := g.cfg.HTTP.Do(g.ctx, req)
	return vm.HTTPResponse{Status: out.Status, Headers: out.Headers, Body: out.Body}, err
}
