package vm

import (
	"errors"
	"math"
	"strings"
	"unicode/utf8"
)

// DecideHost is an optional interface of a Host: the decide efun (contracts/decide.md).
// A Host without it makes decide deliver "disabled".
type DecideHost interface {
	// Decide admits req and queues it on the decide pool, then returns at once. Later, as
	// its own apply, the driver calls done with the result, or with a non-empty code.
	// Every policy refusal is delivered through done too, never inline. At shutdown
	// queued calls are dropped, running ones cancelled, and done is then never called.
	Decide(req DecideRequest, done func(DecideResult, LLMError) error) error
}

// DecideRefusalCounter is optional on a DecideHost: the efun calls it when it refuses a
// call itself (a valid_model denial), so the refusal shows in the metrics.
type DecideRefusalCounter interface{ DecideCountRefusal(code LLMError) }

// DecidePrechecker is optional on a DecideHost: it runs the checks that precede the
// valid_model hook (alias and kind, local_only). A non-empty code means the hook must not
// run; the host's Decide then delivers the same refusal.
type DecidePrechecker interface {
	DecidePrecheck(req DecideRequest) LLMError
}

// LLMNotLocal is delivered when local_only is set and the alias is not marked local.
// Decide shares the other codes with llm_complete.
const LLMNotLocal LLMError = "not_local"

// Fixed shape ceilings the efun enforces. The operator's limits (smaller by default) are
// checked by the driver and give "too_large".
const (
	MaxDecideQuestions = 64
	MaxDecideOptions   = 256
	MaxDecideState     = 1 << 20
)

// DecideQuestion is one typed question. Type is "boolean", "choice" or "score".
type DecideQuestion struct {
	ID       string
	Type     string
	Options  []string // choice
	Min, Max float64  // score
}

// DecideRequest is one call, already checked for shape by the efun. Questions are in
// ID order.
type DecideRequest struct {
	Alias     string
	State     string
	Questions []DecideQuestion
	Purpose   string
	User      string
	Caller    string // the lib file that asked
	LocalOnly bool
}

// DecideAnswer is one checked answer. Value is a bool (boolean), a string (an option of
// the question) or a float64 (score). The pointers and Probs are nil when the provider
// gave none (or an unusable one).
type DecideAnswer struct {
	Value      any
	Probs      map[string]float64 // choice
	P          *float64           // boolean: probability of true
	Confidence *float64           // score
}

// DecideResult holds one answer per asked id. Input is the provider's input token count.
type DecideResult struct {
	Answers map[string]DecideAnswer
	Input   int64
}

// ValidQuestionID reports whether s matches [a-z][a-z0-9_]{0,31}.
func ValidQuestionID(s string) bool {
	if s == "" || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := range len(s) {
		if c := s[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// CheckQuestions checks the shape of qs against the contract. The error text names the
// problem and never a value.
func CheckQuestions(qs []DecideQuestion) error {
	if len(qs) == 0 || len(qs) > MaxDecideQuestions {
		return errors.New("questions must hold 1 to 64 entries")
	}
	seen := map[string]bool{}
	for _, q := range qs {
		if !ValidQuestionID(q.ID) || seen[q.ID] {
			return errors.New("a question id must be unique and match [a-z][a-z0-9_]{0,31}")
		}
		seen[q.ID] = true
		switch q.Type {
		case "boolean":
		case "choice":
			if len(q.Options) == 0 || len(q.Options) > MaxDecideOptions {
				return errors.New("a choice needs 1 to 256 options")
			}
			opt := map[string]bool{}
			for _, o := range q.Options {
				if o == "" || len(o) > 64 || opt[o] || !utf8.ValidString(o) || strings.IndexFunc(o, isControl) >= 0 {
					return errors.New("options must be unique strings of 1 to 64 bytes without control characters")
				}
				opt[o] = true
			}
		case "score":
			if math.IsNaN(q.Min) || math.IsNaN(q.Max) || math.IsInf(q.Min, 0) || math.IsInf(q.Max, 0) || q.Min >= q.Max {
				return errors.New("a score needs finite min below max")
			}
		default:
			return errors.New("a question type must be boolean, choice or score")
		}
	}
	return nil
}

func isControl(r rune) bool { return r < 0x20 || (r >= 0x7f && r < 0xa0) }
