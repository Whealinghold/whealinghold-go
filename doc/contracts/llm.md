# LLM access: `llm_complete`

Source of truth for the `llm_complete` efun (ADR 0008). The operator guide (config file,
limits, metrics) is `doc/driver/llm.md`. The efun entry is in `efuns.md`.

**Off unless the operator sets `-llm-config`.** The lib never sees the endpoint, the key
or the real model name. It names an alias the operator defined.

## Call

```lua
llm_complete({
  model = "chat", messages = {{role = "system", content = "..."}, {role = "user", content = "..."}},
  max_tokens = 200, purpose = "npc-dialogue", user = "ann",
}, obj, "method")
-- later, as its own apply: obj:method(result, err)
```

Request fields. Unknown fields are an error.

| Field | Rule |
|---|---|
| `model` | Required string. Must name a configured alias, or the call fails with `"bad_request"`. |
| `messages` | Required, 1 to 32 entries `{role, content}`. `role` is `system`, `user` or `assistant`. `content` is a string. The total size is capped by the alias (`max_prompt_bytes`). |
| `max_tokens` | Optional integer, 1 up to the alias cap. Default: the alias cap. It is always sent to the provider. |
| `purpose` | Required, matches `[a-z0-9_-]{1,32}`. Shown in logs and metrics. |
| `user` | Optional string, up to 64 bytes. Used for the per-user rate. Absent means one shared "anonymous" bucket. |

## Delivery

The callback always runs as a later apply, never inside the `llm_complete` call.

- Success: `result = {text, finish, usage = {prompt, completion}}`, `err = nil`.
  `usage` holds the provider's token counts (0 when it reported none).
- Failure: `result = nil`, `err` is one of these fixed strings:

| `err` | Meaning |
|---|---|
| `"disabled"` | No `-llm-config`, or the host has no LLM support. |
| `"busy"` | The pool queue is full, or the gateway answered 429. |
| `"budget"` | The call would pass the daily token budget (global or alias). |
| `"rate"` | The per-user, per-file or global rate limit is used up. |
| `"timeout"` | The gateway did not answer in time. |
| `"too_large"` | The prompt is over the alias cap, or the reply is over the size cap. |
| `"bad_request"` | Unknown alias, or the gateway rejected the request (400, 413 or 422). |
| `"refused"` | `valid_model` denied the call, or the provider filtered the reply (`content_filter`). |
| `"unavailable"` | Anything else: 401, 403, 5xx, a network error, a bad reply, a reply with tool calls. The real cause goes to the driver log only. |

The driver never forwards a gateway error text: it can echo the prompt or the key.
Policy refusals are delivered through the callback, not raised, so the lib has one code
path and a failed call cannot break the game. Only programming errors are raised at once:
a bad argument, `obj` without `method`, or a call from inside a `valid_*` hook. (This
differs from `http_request`, which raises "not configured".) At shutdown, queued calls
are dropped, running ones are cancelled and the callback is not called.

## Access hook

`valid_model(self, caller, kind, request)` is optional (`master-object.md`).
`kind` is `"llm"`. `request` is a copy of the request table; changing it
changes nothing. No hook allows the call. Anything but `true` (or an error)
denies it, and the callback gets `"refused"`. The hook may not call
`llm_complete`. `caller` is the file that bucket rates use: the first lib file
on the stack other than `lode/daemons/llm.lua`, so a call through the wrapper
names the feature, not the wrapper.

## Limits (operator settings)

Calls in flight, queue length, prompt size, `max_tokens`, timeout, reply size, a daily
token budget (global and per alias), and rates per `user`, per calling lib file and
overall. The lib supplies `user`, so it is not trusted: the file and global rates hold
whatever `user` says. The file is the first lib file on the stack other than `lode/daemons/llm.lua`, so a feature that calls through the wrapper gets its own file bucket and its own `caller`. The budget is reserved before the call (prompt estimate plus
`max_tokens`) and corrected with the provider's usage when the reply arrives. Daily
totals are saved in `driver_llm_usage` (UTC day), so a restart keeps them. A crash can
lose the last second of usage. With several driver processes on one database each keeps
its own in-memory budget, so the total can pass the cap by the number of processes.

## The reply is untrusted data

- The driver removes invalid UTF-8, control characters (all below space except newline
  and tab, DEL, and the C1 range), the escape and telnet bytes, and bidirectional and
  zero-width formatting characters, and every other Unicode format (Cf) character
  (tag block, variation selectors, soft hyphen and the like). It does **not** escape `{`.
- **The lib must pass `text` through `escape()` before it sends it to a client.** A reply
  can contain `{red}` or `{reader}`.
- The lib must never use a reply to decide a game rule or a permission, and must not save
  it where other code trusts it.
- Put player text in `user` messages only. `lode/daemons/llm.lua` does this for the builder.
- Version 1 has no tool calling and no streaming. A reply with tool calls is
  `"unavailable"`.

## Privacy

Prompts and replies are not logged. The driver logs and counts only metadata: alias,
purpose, calling file, token counts, duration and outcome. Sending player text to a third
party is the operator's decision.
