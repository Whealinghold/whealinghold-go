# LLM access (operator guide)

The `llm_complete` efun (contract: `contracts/llm.md`, decision: ADR 0008) lets the lib ask
a language model behind an OpenAI-compatible endpoint, for example a LiteLLM gateway. The
code is in `driver/internal/llm` (config, limits, client, sanitiser), `loop/llm.go` (the
worker pool) and `vm/luart/llm.go` (the efun). **It is off unless `-llm-config` names a
file.** The lib names an alias and never sees the endpoint, the key or the real model.

## How a call runs

1. The efun checks the shape of the request and asks the master's `valid_model` hook. A
   denial is delivered as `"refused"`.
2. On the game loop the driver admits the call: the alias, prompt size and `max_tokens`
   are checked, one slot of the pool is taken, one token is taken from each rate bucket
   and the daily budget is reserved. This is memory only, no I/O. A refusal is delivered
   as a zero-delay `call_out`, never inline.
3. One of the LLM workers (their own pool, apart from hashing and `http_request`) sends
   the call through a private `httpx` client that may reach only the endpoint: no
   redirects, no proxy, TLS 1.2 or newer, a hard response size cap, and the SSRF guard.
4. The reply is checked, sanitised and returned to the loop as its own apply. The budget
   is settled with the provider's reported usage.
5. At shutdown queued calls are dropped, running ones are cancelled and the callback is
   not called. `Run` waits for the workers.

## Setting

One flag, `-llm-config PATH` (env `LLM_CONFIG`). Empty means off: every call is delivered
as `"disabled"`. The key, endpoint and limits are in the file, not in flags, because a
process list shows flags. A bad file stops the driver with exit code 2 and a message that
names the field, never a value.

```json
{
  "endpoint": "https://litellm.internal:4000/v1/chat/completions",
  "key_env": "LLM_API_KEY",
  "allow_ip": ["10.0.0.0/8"],
  "concurrency": 2, "queue": 16, "timeout": "30s", "max_response": 65536,
  "daily_tokens": 500000,
  "rate_per_user": "6/min", "rate_per_file": "30/min", "rate_global": "120/min",
  "aliases": {
    "chat": {"model": "gpt-x", "max_tokens": 300, "max_prompt_bytes": 8192, "timeout": "20s", "daily_tokens": 200000}
  }
}
```

| Field | Default | Rule |
|---|---|---|
| `endpoint` | required | `https://` or `http://` URL, no `user:pass@`. Only this host and port can be reached. |
| `key_env` or `key_file` | one required | Where the key comes from. Not empty, no CR, LF or NUL. A key file loses a trailing newline. |
| `allow_ip` | none | Private or local addresses or CIDR ranges the endpoint may resolve to. An endpoint that is an IP literal is allowed itself. There is no "allow all private" switch. |
| `concurrency` | 2 | Calls in flight, 1 to 32. |
| `queue` | 16 | Calls waiting for a worker, 1 to 256. A fuller pool gives `"busy"`. |
| `timeout` | `30s` | One call, 1s to 5m. An alias may set a shorter one. |
| `max_response` | 65536 | Gateway body bytes, 1024 to 1048576. A bigger body is `"too_large"`, never a cut-off. |
| `daily_tokens` | required | Tokens per UTC day for the whole driver. |
| `rate_per_user`, `rate_per_file`, `rate_global` | `6/min`, `30/min`, `120/min` | `N/sec`, `N/min` or `N/hour`. Token buckets: `N` is the burst. |
| `aliases.NAME` | at least one | `NAME` matches `[a-z0-9_-]{1,32}`. `model` (required, the real name), `max_tokens` (default 256, the cap and the default), `max_prompt_bytes` (default 8192), `timeout`, `daily_tokens` (at most the global one). |

Unknown fields are an error. The driver sends only `model`, `messages`, `max_tokens`,
`stream: false` and `n: 1`: no `tools`, no `response_format`, nothing the lib chooses.

## Limits and the budget

- The `user` the lib gives is not trusted: the per-file and global rates hold whatever it
  says. A call with no `user` shares one "anonymous" bucket.
- Before the call the driver reserves the prompt estimate (one token per 3 bytes, plus 4
  per message) and `max_tokens` against the global and the alias budget. If either would
  pass, the call is `"budget"`. When the reply arrives the reservation becomes the
  provider's `prompt_tokens + completion_tokens`. A reply with no usage, a timeout and a
  cancelled call keep the full reservation (the cost is unknown). A call refused before
  it was sent, or answered with an error status, gives its reservation back.
- A refused call never changes the ledger. A call that fails after admission still used
  one rate token.
- The day is the UTC date. Totals are added to `driver_llm_usage(day, alias, calls,
  prompt_tokens, completion_tokens)` by a background goroutine every second and on exit,
  and loaded at start, so a restart keeps the budget. A crash loses at most the last
  second. Two driver processes on one database each keep their own in-memory ledger, so
  together they can pass the cap by the number of processes. There is no price table:
  tokens are the unit, and cost stays with the gateway.
- A 429 from the gateway is `"busy"`. 401, 403, 5xx, a network error, bad JSON and a reply
  with tool calls are `"unavailable"`; the cause goes to the log (status or a fixed
  sentence, never the body).

## Secrets and privacy

- The key is held by the `httpx` client and sent as `Authorization: Bearer`. A server that
  echoes it back gets it replaced by `[redacted]`. It is never in a log, an error, the
  metrics or a lib value. Gateway error bodies are never forwarded: they often echo the
  request.
- Do not list the gateway host in `-http-allow` together with a secret holding the key.
- Prompts and replies are never logged. The log has one line per call, `llm_complete
  alias purpose caller prompt_tokens completion_tokens ms outcome`, and `httpx` adds its
  usual `http_request` line (host, status, bytes, no URL path or body).
- Sending player text to a third party is the operator's decision. Local models behind
  the gateway keep it on your side.
- The reply is data. The driver strips control characters, C1, invalid UTF-8 and bidi and
  zero-width characters, and rejects a reply over `max(1024, max_tokens * 8)` bytes. The
  lib must still `escape()` it (`lib/lode/daemons/llm.lua` does).

## Metrics

| Metric | Type | Meaning |
|---|---|---|
| `wheal_llm_calls_total{alias,outcome}` | counter | Calls by alias and outcome: `ok` or a code. Alias `-` is a call refused before an alias was known (disabled, bad request, a `valid_model` denial). A call on a host with no LLM support is not counted. |
| `wheal_llm_purpose_total{purpose,outcome}` | counter | Calls that reached a worker, by the lib's purpose label. |
| `wheal_llm_tokens_total{alias,kind}` | counter | Provider-reported tokens, `kind` is `prompt` or `completion`. |
| `wheal_llm_in_flight` | gauge | Calls being made now. |
| `wheal_llm_queue_depth`, `wheal_llm_queue_capacity` | gauge | Calls waiting, and how many may. |
| `wheal_llm_budget_used_tokens`, `wheal_llm_budget_tokens` | gauge | Spent or reserved today, and the daily cap. |
| `wheal_llm_call_duration_seconds` | histogram | Time at the gateway. |
| `wheal_llm_upstream_errors_total{api,alias,kind}` | counter | Failures below the outcome code, for `llm_complete` (`api="llm"`) and `decide` (`api="decide"`). `kind` is `transport`, `status_4xx` (often a bad key or model), `status_5xx` (the provider) or `bad_reply` (the provider changed its answer). |
| `wheal_llm_usage_flush_failures_total` | counter | Failed writes of the daily totals to `driver_llm_usage`. They are retried every second. A rising count means the budget is not persisted and a crash loses more than a second of usage. |
| `wheal_limit_hits_total{limit="llm_busy"\|"llm_rate"\|"llm_budget"}` | counter | Calls refused by a limit. |

## Example: LiteLLM on the same host

```json
{"endpoint": "http://127.0.0.1:4000/v1/chat/completions", "key_file": "/etc/wheal/llm.key",
 "daily_tokens": 200000, "aliases": {"chat": {"model": "local-llama", "max_tokens": 200}}}
```

An IP-literal endpoint is allowed even though it is a loopback address. A host name that
resolves to a private address needs `allow_ip`.

## Decision models

The same file can hold a `decide` section for System One models (`decide.md`). It shares
the daily budget and its table, with its own pool and rates. With a `decide` section the
top-level `endpoint`, key and `aliases` become optional.

## Not done

Streaming, embeddings, tool calling, reply caching, a moderation call on replies, alias
fallback, a price table, and a budget shared by several driver processes. Each needs its
own decision (ADR 0008).
