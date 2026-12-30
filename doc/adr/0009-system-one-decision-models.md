# ADR 0009: System One decision models through a `decide` efun

Status: accepted. Built (`decide`, `contracts/decide.md`), with a test fake and a guessed JSON
adapter. The wire format is not confirmed (see "What we have not verified"); confirm it
against the provider's own API reference before you rely on it.

## Context

A *System One* model is a fast, non-generative model. It does not write text. The caller
sends a situation and a set of typed questions, and gets back typed answers with
probabilities or confidence. The name comes from Kahneman's fast and slow thinking.

Two models matter to us (found by web search, September to December 2026):

- **Jev**, from TypeSafe AI. Hosted and proprietary, in public beta, no public SLA. It
  takes a state string and typed questions and returns an answer per question: a
  distribution over the options of a choice, a calibrated value for a score. Reported
  latency is about 70 to 500 ms and the price about $0.042 per million input tokens,
  with output free.
- **Kev**, an open reconstruction of Jev's interface. Open weights (families on Qwen
  bases, 0.5B up to 9B and larger), run on your own hardware, and the official Jev SDK is
  said to work against a local Kev server by changing the base URL.

Gateways such as LiteLLM are reported to expose a matching `/v1/systemone` route.

How they differ from the LLM in ADR 0008:

| | LLM (ADR 0008) | System One (this ADR) |
|---|---|---|
| Output | free text | answers to declared questions only |
| Latency | seconds | well under a second |
| Cost per call | high | very low |
| Prompt injection | can produce arbitrary text | can only skew a choice |
| Self-hosting | possible through a gateway | the main open option (Kev) |

For a MUD this fits tasks with a fixed set of answers: flagging abusive or spam chat,
triaging a player's bug report (category, severity, likely duplicate), matching loose
text to a known command or exit ("head to the pub"), routing a help question, and
letting an NPC pick among actions from a probability distribution.

## Decision

**A `decide` efun on the shared model machinery from ADR 0008.** Same operator
configuration file, worker pool, budgets, accounting, metadata-only logging, and
off-by-default rule. Same optional master hook, renamed so one hook covers both:
`valid_model(self, caller, kind, request)` where `kind` is `"llm"` or `"decide"`.

```lua
decide({
  model     = "judge",                              -- an alias the operator configured
  state     = "Player says: ...",                   -- the situation, as text
  questions = {
    topic = { type = "choice",  options = {"bug", "idea", "chat"} },
    abuse = { type = "boolean" },
    anger = { type = "score", min = 0, max = 100 },
  },
  purpose    = "report-triage",                     -- required, for logs and metrics
  user       = "ann",
  local_only = true,                                -- optional: refuse a hosted alias
}, obj, "method")
-- later: obj:method(result, err)
--   result.answers.topic = {value = "bug", probs = {bug = 0.81, idea = 0.12, chat = 0.07}}
--   result.answers.abuse = {value = false, p = 0.04}
--   result.answers.anger = {value = 35, confidence = 0.62}
--   result.usage         = {input = 210}
--   err = nil or "disabled", "busy", "budget", "rate", "timeout", "too_large",
--         "bad_request", "refused", "unavailable", "not_local"
```

- The shape is ours and independent of any provider. An *adapter* in the driver turns it
  into a provider's request and maps the reply back. If a provider gives no
  probabilities, `probs`, `p` or `confidence` is nil and `value` is still set.
- Question types in version 1: `boolean`, `choice` (with `options`), `score` (with `min`
  and `max`). Images and bounding boxes are not offered.
- Limits are set by the operator, with small defaults: at most 8 questions, 32 options per
  choice, 8 KiB of `state`, a 2 s timeout, and more concurrent calls than the LLM pool
  because calls are quick.
- The first adapter speaks the `/v1/systemone` style API, so one adapter covers the hosted
  Jev API, a gateway in front of it, and a local Kev server. The operator picks the URL.
  Other adapters (a small local classifier, or an LLM asked for a constrained answer as a
  fallback) can sit behind the same efun later.
- `local_only` lets the lib refuse any alias the operator has not marked local. The
  operator marks an alias local only when its server runs on their own hardware. This is
  how sensitive text (private messages, say) stays on the server.

**Output is constrained, so it is much safer than free text, but it is advice.**

- No free text reaches the lib or a player. A prompt injection in `state` can push an
  answer, not write one.
- The probabilities may be badly calibrated. The vendor claims are self-reported, and a
  third-party check found confident answers on chance events. The lib must not use an
  answer to decide permissions, bans, or anything security-relevant. For moderation it
  should flag for a human, not punish.
- A failed call must never break the game. Every call has a fallback.

## What we have not verified

The research is from blogs and vendor pages, not from the providers' API reference. They
disagree on details such as question type names (`boolean` or another name), access (a
waitlist or self-serve), and the current version. No page showed a response example.
The adapter that was built (`driver/decide.md`) is a guess behind one mapping table. Before you rely on it we must read the provider's own docs, and ideally try both
Jev and a local Kev. Claims such as "cannot hallucinate" are the vendor's and are not
independently checked. Kev's licence is not stated in the sources we read.

## Consequences

- A cheap, fast model can sit on the hot path (for example checking every chat line)
  where an LLM could not.
- A self-hosted Kev gives an option where player text never leaves the server.
- We depend on a young, beta provider for the hosted path. The adapter boundary keeps that
  contained.
- We should build a small evaluation set of our own labelled examples (chat that is abusive
  or not, bug reports by category) and measure any model on it before relying on it.
- Tests use a fake provider. A lexlegis law checks that spend stays within the budget and
  that a refused or failed call never reaches the lib as an answer.

## Alternatives not taken

- **Ask the LLM efun for JSON answers.** Slower, costlier, and free text can still leak
  through, with no calibrated probabilities.
- **Train and ship our own classifier in Go.** Possible later as another adapter, and the
  efun would not change. It is more work than starting with an existing model.
- **Keyword and regex filters only.** Cheap, but they miss meaning and are easy to dodge.

## Open questions

- Which of Jev or a local Kev (and which size) is accurate enough on MUD text? The
  evaluation set answers this.
- Should the driver cache identical requests for a short time?
- Is `local_only` enough, or does the operator need a per-purpose rule?
- Whether to add a second, provider-neutral way to run a fixed local classifier.
