# System One decisions: `decide`

Source of truth for the `decide` efun (ADR 0009). The operator guide (config, limits,
metrics, the wire format) is `doc/driver/decide.md`. The efun entry is in `efuns.md`.

**Off unless the operator adds a `decide` section to the `-llm-config` file.** The lib
never sees the URL, the key or the real model name. It names an alias the operator defined.
A decision model returns typed answers, never text. The answer is advice.

> **Unverified.** The provider wire format (path, type names, usage key, auth, error
> shape) was not checked against Jev's or Kev's own API reference. The adapter is a guess
> behind one small mapping table (ADR 0009, "What we have not verified"). The lib contract
> below does not depend on it.

## Call

```lua
decide({
  model = "judge", purpose = "report-triage", user = "ann", local_only = true,
  state = "Player says: ...",
  questions = {
    topic = {type = "choice", options = {"bug", "idea", "chat"}},
    abuse = {type = "boolean"},
    anger = {type = "score", min = 0, max = 100},
  },
}, obj, "method")
-- later, as its own apply: obj:method(result, err)
```

Request fields. Unknown fields are an error.

| Field | Rule |
|---|---|
| `model` | Required string, an alias from the operator's `decide` section. An unknown name, or the name of an `llm_complete` alias, fails with `"bad_request"`. |
| `state` | Required string, valid UTF-8, no NUL. At most the alias limit (default 8192 bytes), else `"too_large"`. |
| `questions` | Required table `id -> question`, 1 to 64 entries in the efun, and at most the operator limit (default 8), else `"too_large"`. Id matches `[a-z][a-z0-9_]{0,31}`. |
| `purpose` | Required, `[a-z0-9_-]{1,32}`. Shown in logs. |
| `user` | Optional string, up to 64 bytes. Used for the per-user rate. |
| `local_only` | Optional boolean. If true, an alias the operator did not mark `local` fails with `"not_local"` before anything is sent. |

Questions:

| `type` | Fields | `value` in the answer |
|---|---|---|
| `boolean` | none | a boolean, plus `p` (the probability that it is true) |
| `choice` | `options`: 1 to 256 unique strings of 1 to 64 bytes, no control characters. The operator limit is 32 by default. | one of the options, plus `probs` (`option -> number`) |
| `score` | `min`, `max`: finite numbers, `min < max` | a number from `min` to `max`, plus `confidence` |

## Delivery

The callback always runs as a later apply, never inside the `decide` call.

- Success: `err = nil` and

```lua
result = {
  answers = {
    topic = {value = "bug", probs = {bug = 0.81, idea = 0.12, chat = 0.07}},
    abuse = {value = false, p = 0.04},
    anger = {value = 35, confidence = 0.62},
  },
  usage = {input = 210},   -- input tokens; 0 when the provider reported none
}
```

  `probs`, `p` and `confidence` are `nil` when the provider gave none, or gave one that was
  not a number from 0 to 1 (`probs`: a key that is not an option). `value` is always set.
  Probabilities are the model's own claim and are not promised to be calibrated.
- Failure: `result = nil` and `err` is one of the fixed strings of `llm.md`
  (`"disabled"`, `"busy"`, `"budget"`, `"rate"`, `"timeout"`, `"too_large"`,
  `"bad_request"`, `"refused"`, `"unavailable"`) or `"not_local"`. `"refused"` means the `valid_model` hook denied the call (the unverified adapter has no
  content-refusal signal). A provider answer of 429 is `"rate"`, 400, 413 and 422 are
  `"bad_request"`, and any other failure is `"unavailable"`.

The provider's reply is checked before the lib sees it: it must hold exactly the asked
ids; a `choice` value must equal one of the lib's options; a `boolean` value must be a
boolean; a `score` value must be a finite number from `min` to `max`. Anything else makes
the whole call `"unavailable"`. No string from the provider other than one of the lib's own
options reaches the lib. The provider's error text is never forwarded.

Policy refusals are delivered through the callback, not raised. Only programming errors
are raised at once: a bad argument, `obj` without `method`, or a call from inside a `valid_*`
hook. A host without decision support delivers `"disabled"`. At shutdown queued calls
are dropped, running ones are cancelled and the callback is not called.

## Access hook

`valid_model(self, caller, kind, request)` (`master-object.md`) is asked with `kind` =
`"decide"`. `request` is a fresh table `{model, purpose, user, local_only, n_questions,
state_len}`. It has no state text and no questions. No hook allows the call. Anything but
`true` (or an error) denies it and the callback gets `"refused"`. The hook may not call
`decide`.

## Limits and the budget

One daily token ledger covers `llm_complete` and `decide` (`driver/llm.md`,
`driver_llm_usage`). Before the call the driver reserves an estimate of the input
(one token per 4 bytes of `state` and of the question text, rounded up) and corrects it to
`usage.input` when the reply arrives. A reply without usage, and a timeout, keep the
estimate. Rates per `user`, per calling lib file and overall are the `decide` section's own
(a chatty decision call cannot use up the LLM's). `user` is the lib's word, so the file and
overall rates hold whatever it says. The pool is its own: a slow LLM cannot block `decide`.

Check order, cheapest first, nothing on the network until all pass: alias and kind,
`local_only` (`"not_local"`), the hook (`"refused"`), sizes (`"too_large"`), rate, budget,
queue (`"busy"`).

## What the lib must do with an answer

- It is advice. Never use it to decide a permission, a ban or anything security-relevant.
  For moderation, flag for a human.
- Player text in `state` can push an answer. It cannot write one.
- Every call needs a fallback for every `err`.
- `local_only = true` is the only protection that text stays on the server, and the
  operator owns the label.

## Privacy

`state` is not logged and not counted. The log has alias, purpose, calling file, bytes,
milliseconds and outcome.
