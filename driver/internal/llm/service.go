package llm

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/decide"
	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

const (
	maxMessages = 32
	maxUser     = 64
	keySecret   = "llm_key"
)

// Options are the parts a test replaces. The zero value is production.
type Options struct {
	Usage UsageStore // nil keeps the totals in memory only
	// OnUsageFail is called for each failed write of the totals; OnUpstream for each
	// gateway or provider failure below the outcome code (api is "llm" or "decide").
	OnUsageFail func()
	OnUpstream  func(api, alias, kind string)
	RootCAs     *x509.CertPool
	Resolver    httpx.Resolver
	Now         func() time.Time
	// Providers replace the JSON adapter of a decide alias (tests).
	Providers map[string]decide.Provider
}

// Service admits and runs llm_complete calls. It is safe for concurrent use: Admit
// runs on the game loop, Run on the pool workers.
type Service struct {
	cfg  *Config
	gate *Gate
	hc   *httpx.Client // nil without an llm_complete endpoint
	dhc  *httpx.Client // nil without a decide section
	prov map[string]decide.Provider
	sink *sink
	now  func() time.Time
	onUp func(api, alias, kind string)
	once sync.Once
}

// New builds the service: a private HTTP client that may reach only the endpoint.
func New(cfg *Config, o Options) (*Service, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	s := &Service{cfg: cfg, now: o.Now, prov: o.Providers, onUp: o.OnUpstream}
	if cfg.Endpoint != "" {
		if err := s.newLLMClient(o); err != nil {
			return nil, err
		}
	}
	if cfg.Decide != nil {
		if err := s.newDecideClient(o); err != nil {
			s.Close()
			return nil, err
		}
	}
	s.gate = NewGate(cfg, o.Now)
	if o.Usage != nil {
		ctx, cancel := context.WithTimeout(context.Background(), flushTimeout)
		defer cancel()
		day := o.Now().UTC().Format(time.DateOnly)
		got, err := o.Usage.LoadUsage(ctx, day)
		if err != nil {
			s.Close() // the HTTP clients are already open
			return nil, errors.New("cannot load today's usage from the database")
		}
		for a, u := range got {
			s.gate.seed(day, a, u.Prompt+u.Completion)
		}
		s.sink = newSink(o.Usage, o.OnUsageFail)
	}
	return s, nil
}

func (s *Service) upstream(api, alias, kind string) {
	if s.onUp != nil {
		s.onUp(api, alias, kind)
	}
}

// Concurrency is the number of workers; Capacity is workers plus queue, the most calls
// that can be admitted and not yet finished.
func (s *Service) Concurrency() int { return s.cfg.Concurrency }
func (s *Service) Capacity() int    { return s.cfg.Concurrency + s.cfg.Queue }
func (s *Service) QueueCap() int    { return s.cfg.Queue }

// DailyTokens is the global budget, for the metrics.
func (s *Service) DailyTokens() int64 { return s.cfg.DailyTokens }

// Gate gives the budget figures.
func (s *Service) Gate() *Gate { return s.gate }

// Close flushes the usage totals. Call it before the database closes.
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		if s.hc != nil {
			s.hc.Close()
		}
		if s.dhc != nil {
			s.dhc.Close()
		}
		if s.sink != nil {
			s.sink.close()
		}
	})
}

// promptEstimate counts tokens from bytes: three bytes per token, rounded up, so it is
// above the real count for English text, plus a few tokens of framing per message.
func promptEstimate(msgs []vm.LLMMessage) (size int, tokens int64) {
	for _, m := range msgs {
		size += len(m.Content)
		tokens += int64(len(m.Content)+2)/3 + 4
	}
	return size, tokens
}

// Admit checks req against the alias, fills in MaxTokens, and takes the pool slot,
// the rates and the budget. The returned reservation must be given to Run, or to Release.
func (s *Service) Admit(req *vm.LLMRequest) (*Reservation, vm.LLMError) {
	a, ok := s.cfg.Aliases[req.Alias]
	if !ok || a.Decide || !ValidName(req.Purpose) || len(req.User) > maxUser || len(req.Messages) == 0 || len(req.Messages) > maxMessages {
		return nil, vm.LLMBadRequest
	}
	for _, m := range req.Messages {
		if m.Role != "system" && m.Role != "user" && m.Role != "assistant" {
			return nil, vm.LLMBadRequest
		}
	}
	if req.MaxTokens == 0 {
		req.MaxTokens = a.MaxTokens
	}
	if req.MaxTokens < 1 || req.MaxTokens > a.MaxTokens {
		return nil, vm.LLMBadRequest
	}
	n, est := promptEstimate(req.Messages)
	if n > a.MaxPromptBytes {
		return nil, vm.LLMTooLarge
	}
	user := req.User
	if user == "" {
		user = "\x00anonymous" // cannot clash with a name a lib may give: that has no NUL
	}
	return s.gate.Admit(req.Alias, user, req.Caller, est+int64(req.MaxTokens))
}

// Release gives a reservation back when its call is dropped before Run.
func (s *Service) Release(r *Reservation) { s.gate.Release(r) }

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatBody is everything the driver sends. The lib cannot add a field to it.
type chatBody struct {
	Model     string        `json:"model"`
	Messages  []chatMessage `json:"messages"`
	MaxTokens int           `json:"max_tokens"`
	Stream    bool          `json:"stream"`
	N         int           `json:"n"`
}

type chatReply struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content      *string         `json:"content"`
			ToolCalls    json.RawMessage `json:"tool_calls"`
			FunctionCall json.RawMessage `json:"function_call"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		Prompt     int64 `json:"prompt_tokens"`
		Completion int64 `json:"completion_tokens"`
	} `json:"usage"`
}

// Outcome is what Run reports besides the result, for the log and the metrics.
type Outcome struct {
	Prompt, Completion int64
	Took               time.Duration
}

// Run makes the call for an admitted request and settles its reservation. It never
// returns a gateway error text. It must run off the game loop.
func (s *Service) Run(ctx context.Context, req vm.LLMRequest, r *Reservation) (res vm.LLMResult, code vm.LLMError, out Outcome) {
	start := s.now()
	a := s.cfg.Aliases[req.Alias]
	spent := false // true once the request may have reached the provider
	defer func() {
		out.Took = s.now().Sub(start)
		if p := recover(); p != nil {
			slog.Error("llm_complete panicked", "type", fmt.Sprintf("%T", p))
			res, code = vm.LLMResult{}, vm.LLMUnavailable
		}
		s.settle(r, req.Alias, out, spent)
	}()
	body := chatBody{Model: a.Model, MaxTokens: req.MaxTokens, N: 1}
	for _, m := range req.Messages {
		body.Messages = append(body.Messages, chatMessage(m))
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return res, vm.LLMBadRequest, out
	}
	cctx, cancel := context.WithTimeout(ctx, a.Timeout)
	defer cancel()
	spent = true
	resp, err := s.hc.Do(cctx, httpx.Request{
		Method: "POST", URL: s.cfg.Endpoint, Body: raw, Caller: req.Caller,
		Headers: []httpx.Header{{Name: "authorization", Secret: keySecret, Prefix: "Bearer "}, {Name: "content-type", Value: "application/json"}},
	})
	if err != nil {
		code = classify(err)
		if code == vm.LLMUnavailable {
			s.upstream("llm", req.Alias, "transport")
		}
		if code == vm.LLMUnavailable && ctx.Err() == nil {
			slog.Warn("llm gateway call failed", "alias", req.Alias, "error", err.Error())
		}
		spent = code == vm.LLMTimeout || code == vm.LLMTooLarge || (code == vm.LLMUnavailable && isTransport(err))
		return res, code, out
	}
	if code = s.statusError(req.Alias, resp.Status); code != "" {
		spent = false
		return res, code, out
	}
	res, code = s.reply(req, resp.Body, &out)
	return res, code, out
}

// statusError maps a gateway status to a code; "" means the call went through.
func (s *Service) statusError(alias string, status int) vm.LLMError {
	switch status {
	case http.StatusOK:
		return ""
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return vm.LLMBadRequest
	case http.StatusTooManyRequests:
		return vm.LLMBusy
	}
	slog.Warn("llm gateway answered", "alias", alias, "status", status)
	s.upstream("llm", alias, decide.StatusKind(status))
	return vm.LLMUnavailable
}

// reply reads the gateway's answer and records the tokens it used in out.
func (s *Service) reply(req vm.LLMRequest, body []byte, out *Outcome) (vm.LLMResult, vm.LLMError) {
	var rep chatReply
	if err := json.Unmarshal(body, &rep); err != nil || len(rep.Choices) == 0 || rep.Choices[0].Message.Content == nil {
		slog.Warn("llm gateway sent a reply we cannot use", "alias", req.Alias)
		s.upstream("llm", req.Alias, "bad_reply")
		return vm.LLMResult{}, vm.LLMUnavailable
	}
	out.Prompt, out.Completion = max(rep.Usage.Prompt, 0), max(rep.Usage.Completion, 0)
	c := rep.Choices[0]
	if hasValue(c.Message.ToolCalls) || hasValue(c.Message.FunctionCall) || c.FinishReason == "tool_calls" || c.FinishReason == "function_call" {
		return vm.LLMResult{}, vm.LLMUnavailable
	}
	if c.FinishReason == "content_filter" {
		return vm.LLMResult{}, vm.LLMRefused
	}
	text := Sanitize(*c.Message.Content)
	if len(text) > max(1024, req.MaxTokens*8) {
		return vm.LLMResult{}, vm.LLMTooLarge
	}
	return vm.LLMResult{Text: text, Finish: Sanitize(c.FinishReason), PromptTokens: int(out.Prompt), CompletionTokens: int(out.Completion)}, ""
}

// settle returns or charges the reservation once the call is over.
func (s *Service) settle(r *Reservation, alias string, out Outcome, spent bool) {
	switch {
	case out.Prompt+out.Completion > 0:
		s.gate.Settle(r, out.Prompt+out.Completion)
	case spent:
		s.gate.Settle(r, r.tokens) // cost unknown: keep the whole reservation
	default:
		s.gate.Release(r)
	}
	if s.sink != nil && (spent || out.Prompt+out.Completion > 0) {
		s.sink.add(r.day, alias, store.Usage{Calls: 1, Prompt: out.Prompt, Completion: out.Completion})
	}
}

func hasValue(b json.RawMessage) bool {
	t := bytes.TrimSpace(b)
	return len(t) > 0 && !bytes.Equal(t, []byte("null")) && !bytes.Equal(t, []byte("[]"))
}

// classify maps an httpx error (a fixed sentence) to a code.
func classify(err error) vm.LLMError {
	switch err.Error() {
	case "failed: timeout":
		return vm.LLMTimeout
	case "failed: response is too big":
		return vm.LLMTooLarge
	}
	return vm.LLMUnavailable
}

// isTransport reports whether the request may have been sent (so it may have cost).
func isTransport(err error) bool {
	msg := err.Error()
	return msg == "failed: request error" || msg == "failed: unsupported content encoding"
}

// allowEntry is the -http-allow style entry that permits exactly the host and port of u.
func allowEntry(u *url.URL) string {
	entry := u.Host
	if u.Port() == "" {
		entry = u.Hostname()
		if strings.Contains(entry, ":") {
			entry = "[" + entry + "]"
		}
	}
	if u.Scheme == "http" {
		entry = "http://" + entry
	}
	return entry
}

// newLLMClient builds the private HTTP client that may reach only the llm endpoint.
func (s *Service) newLLMClient(o Options) error {
	cfg := s.cfg
	u, err := url.Parse(cfg.Endpoint)
	if err != nil {
		return errors.New("bad endpoint")
	}
	pol, err := httpx.ParseAllow([]string{allowEntry(u)}, cfg.AllowIP)
	if err != nil {
		return errors.New("endpoint or allow_ip is not a valid host or address")
	}
	s.hc, err = httpx.New(httpx.Config{
		Policy: pol, Secrets: map[string]string{keySecret: cfg.Key}, Timeout: cfg.Timeout,
		MaxRequest: 1 << 20, MaxResponse: cfg.MaxResponse, Concurrency: cfg.Concurrency,
		Rate: 100, Burst: 1000, // our own limits are the real ones (Gate)
		Resolver: o.Resolver, RootCAs: o.RootCAs, Now: o.Now,
	})
	if err != nil {
		return errors.New("cannot build the HTTP client")
	}
	return nil
}

// HasLLM and HasDecide say which efuns the file turned on.
func (s *Service) HasLLM() bool    { return s.hc != nil }
func (s *Service) HasDecide() bool { return s.cfg.Decide != nil }
