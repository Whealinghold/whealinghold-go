# ADR 0008: LLM access through a dedicated efun

Status: accepted. Phase 1 and the metrics half of phase 2 are built (December 2026). The contract
is `doc/contracts/llm.md`, the operator guide `doc/driver/llm.md`, the lib helper
`lib/std/llm.lua`.

Related: ADR 0009 adds a second efun, `decide`, for fast System One decision models
(Jev, Kev) on the same configuration, pool and budget machinery.

## Context

We want lib code to be able to use a language model: NPC dialogue, help search,
summaries, moderation help. The model sits behind an OpenAI-compatible endpoint. We
expect to use a LiteLLM gateway, which also gives us routing, fallbacks and local
models behind one API.

Calling a model is different from other outside calls:

- It costs money for every call, and a loop in builder code could spend a lot.
- Its output is untrusted text written by a system a player can steer through the prompt.
- Player text leaves our server, which is a privacy matter.
- It is slow (seconds), so it must never block the game loop.
- The credentials must not be readable by lib code.

The roadmap also plans a general outbound HTTP efun. The lib could use that to reach a
model, but it would then see the key and nothing would enforce a budget.

## Decision

**A dedicated efun family, off by default.** The driver owns the connection to the
gateway. The lib sends a request and gets an answer. The driver enforces the limits.

```lua
llm_complete({
  model      = "chat",                       -- an alias the operator configured
  messages   = { {role = "system", content = "..."}, {role = "user", content = "..."} },
  max_tokens = 200,
  purpose    = "npc-dialogue",               -- required; shown in logs and metrics
  user       = "ann",                        -- who it is for; used for rate limits
}, obj, "method")
-- later: obj:method(result, err)
--   result = {text = "...", finish = "stop", usage = {prompt = 120, completion = 41}}
--   err    = nil, or one of: "disabled", "busy", "budget", "rate", "timeout",
--            "too_large", "bad_request", "refused", "unavailable"
```

It is asynchronous like `hash_password`: the call returns at once, the work runs on a
bounded pool, and the result arrives as an apply on the game loop. The lib must handle
every error value, usually by falling back to fixed text. A failed call must never break
the game.

**The operator configures everything dangerous. The lib configures nothing.**

- The endpoint URL, the key (from an environment variable or a secret file, never in the
  lib), and a table of model aliases. An alias maps to a real model name and has its own
  limits. The lib names an alias and never sees the key or the real model.
- Limits: calls in flight (default 2), queue length (default 16), prompt size, `max_tokens`
  per call, timeout (default 30 s), a daily token budget for the whole driver, a rate per
  `user`, and a rate per calling lib file.
- Settings come from a file named by `-llm-config` / `LLM_CONFIG`. With no file, every
  call fails with `"disabled"`.

**Budgets are enforced before the call.** The driver reserves the call's `max_tokens`
against the daily budget, then corrects it with the provider's reported usage. A call
that would pass the budget fails with `"budget"`. Daily totals are saved in a driver
table (`driver_llm_usage`, the driver track from ADR 0002), so a restart does not reset
the budget.

**Rate limits do not trust `user`.** The lib supplies `user`, and builder code could
vary it to dodge a per-user limit. So the driver also limits per calling lib file and
overall.

**Access can be refused by the lib.** An optional master hook
`valid_model(self, caller, kind, request)` (`kind` is `"llm"` here and `"decide"` for the
System One efun of ADR 0009, so one hook covers both) follows the rules in `contracts/master-object.md`
(absent allows; anything but `true` denies). It lets the lib say which files may use the
model. Because the feature is off unless the operator enables it, an absent hook allowing
the call is acceptable.

**The reply is data, never an instruction.**

- Version 1 offers no tool calling. A model cannot call efuns, so a prompt injection can
  at worst produce bad text.
- The driver removes control characters from replies (everything below space except
  newline and tab, and the escape and telnet bytes) before the lib sees them.
- Reply text is still untrusted. The lib must pass it through `escape` before it sends it
  to a client, and must never use it to decide a game rule or a permission. The standard
  lib will wrap this in one helper so builders do not have to remember it.
- Player text belongs in `user` messages only. The driver cannot enforce that, so the
  standard lib's helpers do it.
- The reply size is capped.

**Privacy.** The prompt and reply are not logged by default. The driver logs metadata
only: alias, `purpose`, calling file, token counts, duration, and outcome. Sending
player text to a third party is the operator's decision. The contract and the operator
docs will say so plainly.

**No streaming in version 1.** A reply arrives whole.

## Consequences

- An operator who enables this runs or buys a gateway and watches its cost. The driver
  makes the limits hard, so a builder bug cannot spend more than the daily budget.
- Latency is a new kind of failure. Lib code needs a fallback for every call.
- Model output is not deterministic, so it must stay out of rules, permissions and saved
  data that other code trusts. The standard lib will say this in its guidance.
- The first use of the driver migration track: one table for usage.
- The same HTTP client and worker code as the planned outbound HTTP efun will back this
  one, but the two efuns and their configuration stay separate. The lib gets model access
  without ever getting general network access.
- Tests use a fake gateway (`httptest`). A lexlegis law drives random call sequences and
  checks that spend never passes the budget and that the pool never exceeds its limits.
- Metrics (tokens, cost, latency, errors, queue depth) go with the metrics work in the
  roadmap.

## Phases

1. The efun, the config file, the pool, per-call limits, the daily budget with its table,
   the master hook, sanitising, tests and a fake gateway.
2. Metrics, per-alias and per-file reporting, and a helper in the standard lib that
   escapes replies and falls back to fixed text.
3. Streaming replies, embeddings, and tool calling, each only if there is a need and its
   own ADR.

## Alternatives not taken

- **The lib calls a generic HTTP efun.** The lib would hold the key, and nothing would
  enforce a budget or sanitise the reply.
- **A provider SDK in the driver.** LiteLLM already presents one API for many providers.
- **Letting builders configure models in the lib.** Cost and credentials are the
  operator's, not the builders'.
- **Tool calling from the start.** It turns a prompt injection into an action. It needs
  its own design and ADR.

## Answers recorded when it was built

- Policy refusals (`disabled`, `busy`, `budget`, `rate`, `too_large`, `refused`) are
  delivered through the callback as `err`, never raised. Only bad arguments, a missing
  method and a call from inside a `valid_*` hook raise. This differs from `http_request`.
- `user` is optional. A call without it shares one anonymous rate bucket.
- The config file is JSON with unknown fields refused. Only tokens are counted, no price
  table. A 429 from the gateway is `"busy"`.
- No caching, no second moderation call, no alias fallback and no streaming in version 1.
- The budget is per driver process. Several processes on one database can together pass
  the cap by the number of processes.
- Prompts and replies are not logged, and there is no transcript. Abuse investigation
  has only the metadata (alias, purpose, file, token counts).

## Open questions

- What personal data may a prompt contain, and does the operator need a per-player opt-out?
- Should the driver cache identical prompts for a while to save cost? (Not in version 1.)
- Should the driver moderate replies (a second model call, or the gateway's own filter)? (Not in version 1.)
- Whether replies should be streamed to give a typing effect, and how that interacts with
  the apply model.
- How to keep a transcript for abuse investigation without breaking the privacy rule above.
- Whether a model alias needs a fallback alias, or the gateway handles that.
