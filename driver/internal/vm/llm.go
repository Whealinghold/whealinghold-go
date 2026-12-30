package vm

// LLMHost is an optional interface of a Host: the llm_complete efun. A Host without it
// makes llm_complete deliver "disabled".
type LLMHost interface {
	// LLMComplete admits req and queues it on the LLM pool, then returns at once. Later,
	// as its own apply, the driver calls done with the result, or with a non-empty
	// code. Every policy refusal (disabled, busy, budget, rate, ...) is delivered
	// through done too, never inline. It errors only if even that delivery is
	// impossible. At shutdown queued calls are dropped, running ones cancelled, and
	// done is then never called.
	LLMComplete(req LLMRequest, done func(LLMResult, LLMError) error) error
}

// LLMRefusalCounter is optional on an LLMHost. The efun calls it when it refuses a call
// itself (a valid_model denial), so the refusal shows in the metrics.
type LLMRefusalCounter interface{ LLMCountRefusal(code LLMError) }

// LLMError is the fixed code a failed llm_complete delivers (contracts/llm.md).
type LLMError string

const (
	LLMDisabled    LLMError = "disabled"
	LLMBusy        LLMError = "busy"
	LLMBudget      LLMError = "budget"
	LLMRate        LLMError = "rate"
	LLMTimeout     LLMError = "timeout"
	LLMTooLarge    LLMError = "too_large"
	LLMBadRequest  LLMError = "bad_request"
	LLMRefused     LLMError = "refused"
	LLMUnavailable LLMError = "unavailable"
)

func (e LLMError) Error() string { return string(e) }

type LLMMessage struct{ Role, Content string }

// LLMRequest is one call, already checked for shape by the efun. MaxTokens is 0 when
// the lib gave none (the alias default applies).
type LLMRequest struct {
	Alias     string
	Messages  []LLMMessage
	MaxTokens int
	Purpose   string
	User      string
	Caller    string // the lib file that asked
}

// LLMResult is a reply whose Text is untrusted.
type LLMResult struct {
	Text, Finish                   string
	PromptTokens, CompletionTokens int
}
