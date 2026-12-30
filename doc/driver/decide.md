# System One decisions (operator guide)

The `decide` efun (contract: `contracts/decide.md`, decision: ADR 0009) lets the lib ask a
fast, non-generative model typed questions: a boolean, a choice or a score, answered with
probabilities, never text. The code is in `driver/internal/decide` (types, reply checker,
the JSON adapter, a test fake), `driver/internal/llm` (config, admission, the run),
`loop/decide.go` (the worker pool) and `vm/luart/decide.go` (the efun). **It is off unless
the `-llm-config` file has a `decide` section.** It shares that file, the daily token ledger
and the `valid_model` hook with `llm_complete` (`driver/llm.md`). It has its own pool, queue
and rates, so the two cannot starve each other.

## UNVERIFIED: the provider wire format

The provider API reference was not available when this was built, and the sources we read
disagree (ADR 0009). **Nothing here was tried against Jev or Kev.** The adapter in
`driver/internal/decide/jsonadapter.go` is a guess of an OpenAI-style JSON API:

```
POST <alias url>      Authorization: Bearer <key>      Content-Type: application/json
{"model": "<real name>", "state": "...",
 "questions": {"topic": {"type": "choice", "options": ["a", "b"]},
               "abuse": {"type": "boolean"},
               "anger": {"type": "score", "min": 0, "max": 100}}}
-->  200 {"answers": {"topic": {"value": "a", "probs": {"a": 0.8, "b": 0.2}},
                      "abuse": {"value": false, "p": 0.04},
                      "anger": {"value": 35, "confidence": 0.6}},
           "usage": {"input_tokens": 210}}
```

Every name above is a guess: the path, the type names, `answers`, `value`, `probs`, `p`,
`confidence`, `usage.input_tokens`, the auth header and the status codes. They sit in one
table (`DefaultFormat`) in that file. To fit the real API, read the provider's reference
and change the table (and the request builder if the shape differs). The reply checker, the
limits and the lib contract do not change. Before you rely on it: try it against a local Kev
and against Jev, and build the small labelled evaluation set from ADR 0009. Claims of
calibration are the vendors'.

## Setting

No new flag. Add a `decide` object to the `-llm-config` JSON file. The top-level `endpoint`,
`key_env`/`key_file` and `aliases` (the `llm_complete` part) may then be left out, and
`daily_tokens` is still required: it is the one daily budget. If `key_env`, `key_file` or
`aliases` is set without an `endpoint`, the file is rejected (they would be ignored).
A `usage.input_tokens` above 4 times the largest state (4194304) is treated as no usage:
the estimate stays reserved.

```json
{
  "daily_tokens": 500000,
  "decide": {
    "allow_ip": ["10.0.0.0/8"],
    "concurrency": 8, "queue": 64, "timeout": "2s", "max_response": 65536,
    "max_state": 8192, "max_questions": 8, "max_options": 32,
    "rate_per_user": "60/min", "rate_per_file": "300/min", "rate_global": "1200/min",
    "aliases": {
      "judge": {"url": "https://api.jev.example/v1/systemone", "model": "jev-1", "key_env": "JEV_KEY"},
      "kev":   {"url": "http://127.0.0.1:8000/v1/systemone", "model": "kev-9b", "local": true}
    }
  }
}
```

| Field | Default | Rule |
|---|---|---|
| `allow_ip` | none | Private or local addresses or ranges an alias host may resolve to. A URL that is an IP literal is allowed itself. |
| `concurrency`, `queue` | 8, 64 | Calls in flight (1 to 64) and waiting (1 to 1024). A fuller pool gives `"busy"`. |
| `timeout` | `2s` | One call, 1s to 5m. An alias may set a shorter one. |
| `max_response` | 65536 | Body bytes, 1024 to 1048576. More is `"too_large"`. |
| `max_state`, `max_questions`, `max_options` | 8192, 8, 32 | Limits the lib's request must meet, else `"too_large"`. |
| `rate_per_user`, `rate_per_file`, `rate_global` | `60/min`, `300/min`, `1200/min` | As in `llm.md`, but separate buckets from the LLM's. |
| `aliases.NAME` | at least one | `NAME` matches `[a-z0-9_-]{1,32}` and must not be an `llm_complete` alias. `url` and `model` required; `local` (default false); `key_env` or `key_file` (optional, at most one); `timeout`; `daily_tokens` (at most the global one). |

Unknown fields are an error. A bad file stops the driver with exit code 2 and a message
that names the field, never a value.

## How a call runs

As for `llm_complete`: the efun checks shape and asks `valid_model`; the loop admits the call
(alias and kind, `local_only`, sizes, rate, budget, queue slot, memory only); one of the
decide workers sends it through a private `httpx` client that may reach only the alias
hosts (no redirects, no proxy, TLS 1.2 or newer, size cap, SSRF guard); the reply is checked
strictly (`contracts/decide.md`) and returned as its own apply.

## Budget

One ledger in tokens per UTC day, saved in `driver_llm_usage` under the decide alias name
(input tokens go in the prompt column). The driver reserves ceil(bytes of `state` and
questions / 4) before the call and corrects it to the provider's `usage.input`. A reply
with no usage and a timeout keep the estimate. A call refused before it was sent, or
answered with an error status, gives it back. Output is free for Jev, so there is no
`max_tokens`. See `llm.md` for the rest (restart, several processes).

## Local models and `local_only`

Mark an alias `"local": true` only if its server runs on your own hardware. A call with
`local_only = true` to any other alias fails with `"not_local"` before anything is sent. The
label is yours: the driver trusts it, and warns at start if a `local` alias URL is an IP
literal that is not private or loopback. For a Kev on a private address, list the address
in `allow_ip` (or use the IP literal in the URL).

## Secrets and privacy

The key is held by the `httpx` client and sent as `Authorization: Bearer`; a server that
echoes it gets `[redacted]`. It is never in a log, an error, the metrics or a lib value.
Provider error bodies are never forwarded. `state` is personal data that leaves the server
on a hosted alias; it is never logged. The log has one line per call: `decide alias purpose
caller input_tokens ms outcome`.

## Metrics

| Metric | Type | Meaning |
|---|---|---|
| `wheal_decide_calls_total{alias,outcome}` | counter | Calls by alias and outcome: `ok` or a code. Alias `-` is a call refused before an alias was known. |
| `wheal_decide_input_tokens_total{alias}` | counter | Provider-reported input tokens. |
| `wheal_decide_in_flight`, `wheal_decide_queue_depth`, `wheal_decide_queue_capacity` | gauge | The pool. |
| `wheal_decide_call_duration_seconds` | histogram | Time at the provider. |
| `wheal_limit_hits_total{limit="decide_busy"\|"decide_rate"\|"decide_budget"}` | counter | Calls refused by a limit. |

Failures below the outcome code are in `wheal_llm_upstream_errors_total{api="decide"}` (see `llm.md`).
The budget gauges are the LLM's (`wheal_llm_budget_*`): the ledger is shared.

## Not done

Response caching, a second adapter (a local classifier, or an LLM asked for a constrained
answer), a per-purpose `local_only` rule, and the lib wrapper for common cases (moderation,
triage). A budget shared by several driver processes is not done either.
