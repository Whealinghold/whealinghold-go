// Package decide is the provider side of the decide efun (contracts/decide.md,
// driver/decide.md): a Provider interface, a strict checker for whatever a provider
// sends, a configurable JSON adapter and a fake for tests. It never logs state or a key,
// and passes no provider text to the lib except the lib's own option names.
package decide

import (
	"context"
	"errors"
	"math"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// Call is what a provider is asked. Model is the real model name.
type Call struct {
	Model     string
	State     string
	Questions []vm.DecideQuestion
	Caller    string
}

// RawAnswer is an answer as the provider sent it, not yet checked. Numbers are float64.
type RawAnswer struct {
	Value         any
	Probs         map[string]any
	P, Confidence any
}

// Reply is a provider's raw reply. HasUsage is false when it reported no usage.
type Reply struct {
	Answers  map[string]RawAnswer
	Input    int64
	HasUsage bool
}

// Provider answers typed questions. Implementations must return an *Error for a failure.
type Provider interface {
	Decide(ctx context.Context, c Call) (Reply, error)
}

// Error is a provider failure as a fixed code. Spent says the call may have cost tokens.
// It never holds provider text.
type Error struct {
	Code  vm.LLMError
	Spent bool
	Kind  string // transport, status_4xx, status_5xx or bad_reply, for the metrics; may be empty
}

// StatusKind is the metrics kind of an unexpected HTTP status.
func StatusKind(status int) string {
	if status >= 500 {
		return "status_5xx"
	}
	return "status_4xx"
}

func (e *Error) Error() string { return "decide: " + string(e.Code) }

var errBadReply = errors.New("the reply does not match the questions")

// number returns v as a finite float64.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// prob returns v as a probability, or nil when it is absent or not a number from 0 to 1.
func prob(v any) *float64 {
	if n, ok := number(v); ok && n >= 0 && n <= 1 {
		return &n
	}
	return nil
}

// CheckReply validates a raw reply against the questions that were asked. The reply must
// hold exactly the asked ids. A bad value fails the whole call. A bad probability only
// drops that probability (the value stays). Only the lib's own options can come back as
// text.
func CheckReply(qs []vm.DecideQuestion, rep Reply) (map[string]vm.DecideAnswer, error) {
	if len(rep.Answers) != len(qs) {
		return nil, errBadReply
	}
	out := make(map[string]vm.DecideAnswer, len(qs))
	for _, q := range qs {
		raw, ok := rep.Answers[q.ID]
		if !ok {
			return nil, errBadReply
		}
		var a vm.DecideAnswer
		switch q.Type {
		case "boolean":
			b, ok := raw.Value.(bool)
			if !ok {
				return nil, errBadReply
			}
			a.Value, a.P = b, prob(raw.P)
		case "choice":
			s, ok := raw.Value.(string)
			if !ok || !hasOption(q.Options, s) {
				return nil, errBadReply
			}
			a.Value, a.Probs = s, checkProbs(q.Options, raw.Probs)
		case "score":
			n, ok := number(raw.Value)
			if !ok || n < q.Min || n > q.Max {
				return nil, errBadReply
			}
			a.Value, a.Confidence = n, prob(raw.Confidence)
		default:
			return nil, errBadReply
		}
		out[q.ID] = a
	}
	return out, nil
}

func hasOption(opts []string, s string) bool {
	for _, o := range opts {
		if o == s {
			return true
		}
	}
	return false
}

// checkProbs keeps probs only if every key is an option and every value a probability.
func checkProbs(opts []string, in map[string]any) map[string]float64 {
	if len(in) == 0 || len(in) > len(opts) {
		return nil
	}
	out := make(map[string]float64, len(in))
	for k, v := range in {
		p := prob(v)
		if p == nil || !hasOption(opts, k) {
			return nil
		}
		out[k] = *p
	}
	return out
}
