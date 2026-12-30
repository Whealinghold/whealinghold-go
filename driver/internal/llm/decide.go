package llm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Whealinghold/whealinghold-go/driver/internal/decide"
	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// secretName is the httpx secret that holds a decide alias's key.
func secretName(alias string) string { return "decide-" + alias }

// newDecideClient builds the private client that may reach only the decide alias hosts,
// and one provider per alias (the guessed JSON adapter unless a test gives its own).
func (s *Service) newDecideClient(o Options) error {
	d := s.cfg.Decide
	var hosts []string
	secrets := map[string]string{}
	for name, a := range s.cfg.Aliases {
		if !a.Decide {
			continue
		}
		u, err := url.Parse(a.URL)
		if err != nil {
			return errors.New("a decide alias url is not valid")
		}
		hosts = append(hosts, allowEntry(u))
		if a.Key != "" {
			secrets[secretName(name)] = a.Key
		}
		if a.Local {
			if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !httpx.BlockedAddr(ip) {
				slog.Warn("a decide alias is marked local but its address is public", "alias", name)
			}
		}
	}
	pol, err := httpx.ParseAllow(hosts, d.AllowIP)
	if err != nil {
		return errors.New("a decide alias url or allow_ip is not a valid host or address")
	}
	s.dhc, err = httpx.New(httpx.Config{
		Policy: pol, Secrets: secrets, Timeout: d.Timeout,
		MaxRequest: 1 << 20, MaxResponse: d.MaxResponse, Concurrency: d.Concurrency,
		Rate: 1000, Burst: 10000, // our own limits are the real ones (Gate)
		Resolver: o.Resolver, RootCAs: o.RootCAs, Now: o.Now,
	})
	if err != nil {
		return errors.New("cannot build the decide HTTP client")
	}
	if s.prov == nil {
		s.prov = map[string]decide.Provider{}
	}
	for name, a := range s.cfg.Aliases {
		if _, ok := s.prov[name]; !ok && a.Decide {
			j := &decide.JSON{Client: s.dhc, URL: a.URL, Format: decide.DefaultFormat}
			if a.Key != "" {
				j.Secret = secretName(name)
			}
			s.prov[name] = j
		}
	}
	return nil
}

// DecideConcurrency, DecideCapacity and DecideQueueCap size the decide pool.
func (s *Service) DecideConcurrency() int { return s.cfg.Decide.Concurrency }
func (s *Service) DecideCapacity() int    { return s.cfg.Decide.Concurrency + s.cfg.Decide.Queue }
func (s *Service) DecideQueueCap() int    { return s.cfg.Decide.Queue }

// decideEstimate counts input tokens from bytes: four bytes per token, rounded up.
func decideEstimate(req *vm.DecideRequest) int64 {
	n := len(req.State)
	for _, q := range req.Questions {
		n += len(q.ID) + len(q.Type) + 16
		for _, o := range q.Options {
			n += len(o) + 1
		}
	}
	return int64(n+3) / 4
}

// AdmitDecide checks req in the order of contracts/decide.md (alias and kind,
// local_only, sizes, then the gate: rates, budget, queue). It does no I/O. The returned
// reservation must be given to RunDecide, or to Release.
func (s *Service) AdmitDecide(req *vm.DecideRequest) (*Reservation, vm.LLMError) {
	if code := s.PrecheckDecide(req); code != "" {
		return nil, code
	}
	d := s.cfg.Decide
	if len(req.State) > d.MaxState || len(req.Questions) > d.MaxQuestions {
		return nil, vm.LLMTooLarge
	}
	for _, q := range req.Questions {
		if len(q.Options) > d.MaxOptions {
			return nil, vm.LLMTooLarge
		}
	}
	user := req.User
	if user == "" {
		user = "\x00anonymous"
	}
	return s.gate.Admit(req.Alias, user, req.Caller, decideEstimate(req))
}

// PrecheckDecide runs the checks that come before the valid_model hook: alias and kind,
// then local_only. It does no I/O.
func (s *Service) PrecheckDecide(req *vm.DecideRequest) vm.LLMError {
	a, ok := s.cfg.Aliases[req.Alias]
	if s.cfg.Decide == nil || !ok || !a.Decide || !ValidName(req.Purpose) || len(req.User) > maxUser || vm.CheckQuestions(req.Questions) != nil || !utf8Valid(req.State) {
		return vm.LLMBadRequest
	}
	if req.LocalOnly && !a.Local {
		return vm.LLMNotLocal
	}
	return ""
}

// DecideOutcome is what RunDecide reports besides the result, for the log and metrics.
type DecideOutcome struct {
	Input int64
	Took  time.Duration
}

// RunDecide makes the call for an admitted request and settles its reservation. It never
// returns provider text. It must run off the game loop.
func (s *Service) RunDecide(ctx context.Context, req vm.DecideRequest, r *Reservation) (res vm.DecideResult, code vm.LLMError, out DecideOutcome) {
	start := s.now()
	a := s.cfg.Aliases[req.Alias]
	spent := false // true once the request may have cost tokens
	defer func() {
		out.Took = s.now().Sub(start)
		if p := recover(); p != nil {
			slog.Error("decide panicked", "type", fmt.Sprintf("%T", p))
			res, code, spent = vm.DecideResult{}, vm.LLMUnavailable, true
		}
		switch {
		case out.Input > 0:
			s.gate.Settle(r, out.Input)
		case spent:
			s.gate.Settle(r, r.tokens) // cost unknown: keep the whole reservation
		default:
			s.gate.Release(r)
		}
		if s.sink != nil && (spent || out.Input > 0) {
			s.sink.add(r.day, req.Alias, store.Usage{Calls: 1, Prompt: out.Input})
		}
	}()
	cctx, cancel := context.WithTimeout(ctx, a.Timeout)
	defer cancel()
	rep, err := s.prov[req.Alias].Decide(cctx, decide.Call{Model: a.Model, State: req.State, Questions: req.Questions, Caller: req.Caller})
	var pe *decide.Error
	if err != nil {
		if !errors.As(err, &pe) {
			return res, vm.LLMUnavailable, out // a provider that breaks the interface
		}
		spent = pe.Spent
		if pe.Kind != "" {
			s.upstream("decide", req.Alias, pe.Kind)
		}
		return res, pe.Code, out
	}
	spent = true
	if rep.HasUsage {
		out.Input = max(rep.Input, 0)
	}
	answers, err := decide.CheckReply(req.Questions, rep)
	if err != nil {
		slog.Warn("decide provider sent a reply that does not match the questions", "alias", req.Alias)
		s.upstream("decide", req.Alias, "bad_reply")
		return res, vm.LLMUnavailable, out
	}
	return vm.DecideResult{Answers: answers, Input: out.Input}, "", out
}

func utf8Valid(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }
