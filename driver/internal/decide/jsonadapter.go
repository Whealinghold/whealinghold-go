package decide

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// maxInputTokens bounds a provider's usage claim: 4 tokens per byte of the largest state.
const maxInputTokens = 4 * vm.MaxDecideState

// Format is every provider-specific name the JSON adapter uses.
//
// UNVERIFIED: these are guesses of a /v1/systemone style API. The provider's API
// reference was not available, and the sources we read disagree (ADR 0009). Fit them
// to the real reference before you rely on the adapter; nothing else needs to change.
type Format struct {
	Boolean, Choice, Score string // question type names
	Answers, Value         string // reply: the answers object, and the value in each
	Probs, P, Confidence   string // reply: per-type probability fields
	Usage, InputTokens     string // reply: the usage object and its input count
}

// DefaultFormat is the guess documented in driver/decide.md.
var DefaultFormat = Format{
	Boolean: "boolean", Choice: "choice", Score: "score",
	Answers: "answers", Value: "value", Probs: "probs", P: "p", Confidence: "confidence",
	Usage: "usage", InputTokens: "input_tokens",
}

// JSON is the adapter for a JSON-over-HTTP provider. Secret names a secret held by
// Client (never a value); empty sends no key.
type JSON struct {
	Client *httpx.Client
	URL    string
	Secret string
	Format Format
}

// Decide posts the call and returns the raw reply. It never returns provider text: a
// failure is an *Error with a fixed code.
func (j *JSON) Decide(ctx context.Context, c Call) (Reply, error) {
	f := j.Format
	qs := make(map[string]any, len(c.Questions))
	for _, q := range c.Questions {
		switch q.Type {
		case "boolean":
			qs[q.ID] = map[string]any{"type": f.Boolean}
		case "choice":
			qs[q.ID] = map[string]any{"type": f.Choice, "options": q.Options}
		default:
			qs[q.ID] = map[string]any{"type": f.Score, "min": q.Min, "max": q.Max}
		}
	}
	body, err := json.Marshal(map[string]any{"model": c.Model, "state": c.State, "questions": qs})
	if err != nil {
		return Reply{}, &Error{Code: vm.LLMBadRequest}
	}
	hdr := []httpx.Header{{Name: "content-type", Value: "application/json"}}
	if j.Secret != "" {
		hdr = append(hdr, httpx.Header{Name: "authorization", Secret: j.Secret, Prefix: "Bearer "})
	}
	resp, err := j.Client.Do(ctx, httpx.Request{Method: "POST", URL: j.URL, Body: body, Headers: hdr, Caller: c.Caller})
	if err != nil {
		return Reply{}, transportError(ctx, err)
	}
	switch resp.Status {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return Reply{}, &Error{Code: vm.LLMBadRequest}
	case http.StatusTooManyRequests:
		return Reply{}, &Error{Code: vm.LLMRate}
	default:
		slog.Warn("decide provider answered", "status", resp.Status)
		return Reply{}, &Error{Code: vm.LLMUnavailable, Kind: StatusKind(resp.Status)}
	}
	rep, ok := parseReply(f, resp.Body)
	if !ok {
		slog.Warn("decide provider sent a reply we cannot use")
		return Reply{}, &Error{Code: vm.LLMUnavailable, Spent: true, Kind: "bad_reply"}
	}
	return rep, nil
}

// transportError maps an httpx error (a fixed sentence) to a code.
func transportError(ctx context.Context, err error) error {
	var he *httpx.Error
	msg := ""
	if errors.As(err, &he) {
		msg = he.Msg
	}
	switch msg {
	case "failed: timeout":
		return &Error{Code: vm.LLMTimeout, Spent: true}
	case "failed: response is too big":
		return &Error{Code: vm.LLMTooLarge, Spent: true}
	case "failed: request error", "failed: unsupported content encoding":
		return &Error{Code: vm.LLMUnavailable, Spent: true, Kind: "transport"}
	}
	if ctx.Err() == nil {
		slog.Warn("decide provider call failed", "error", msg)
	}
	return &Error{Code: vm.LLMUnavailable, Kind: "transport"}
}

func parseReply(f Format, body []byte) (Reply, bool) {
	var top map[string]any
	if json.Unmarshal(body, &top) != nil {
		return Reply{}, false
	}
	answers, ok := top[f.Answers].(map[string]any)
	if !ok {
		return Reply{}, false
	}
	rep := Reply{Answers: make(map[string]RawAnswer, len(answers))}
	for id, v := range answers {
		a, ok := v.(map[string]any)
		if !ok {
			return Reply{}, false
		}
		probs, _ := a[f.Probs].(map[string]any)
		rep.Answers[id] = RawAnswer{Value: a[f.Value], Probs: probs, P: a[f.P], Confidence: a[f.Confidence]}
	}
	if u, ok := top[f.Usage].(map[string]any); ok {
		// A count above the cap is a faulty provider: treat it as no usage, so the
		// estimate stays reserved.
		if n, ok := number(u[f.InputTokens]); ok && n >= 0 && n <= maxInputTokens {
			rep.Input, rep.HasUsage = int64(n), true
		}
	}
	return rep, true
}
