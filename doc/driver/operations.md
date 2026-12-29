# Operations: metrics, health and error reporting

Both features are off by default. They run on their own goroutines and never
block the game loop: the loop only does atomic adds and stores.

## Metrics and health check

`-metrics-addr ADDR` (env `METRICS_ADDR`) starts a small HTTP server. An address
with no host, such as `:9100`, binds to `127.0.0.1`. To expose it, give a host
(`0.0.0.0:9100`) and protect it yourself: there is no authentication.

| Path | Answer |
|---|---|
| `/metrics` | Prometheus text format (hand written, no client library) |
| `/healthz` | `200 ok`, or `503` when the game loop has not ticked for 3 heartbeats (6 s) |

`/healthz` checks progress, not just that the process runs. The loop stores the
time of each heartbeat tick, so an apply stuck past its timeout, or a loop that
is deadlocked, turns it red. A fresh driver starts healthy.

| Metric | Type | Meaning |
|---|---|---|
| `wheal_connections` | gauge | clients connected now |
| `wheal_connections_total` | counter | clients that connected, refused ones included |
| `wheal_events_total` | counter | network events the loop handled |
| `wheal_applies_total`, `wheal_apply_errors_total` | counter | lib applies run, and failed |
| `wheal_slow_applies_total` | counter | applies at least `-slow-apply` long |
| `wheal_apply_seconds_total{apply}`, `wheal_apply_calls_total{apply}` | counter | time and calls by lib file and function |
| `wheal_save_queue_depth` | gauge | store jobs waiting |
| `wheal_save_failures_total` | counter | saves that failed in the database (data lost) |
| `wheal_store_busy_total` | counter | store calls refused, queue full |
| `wheal_work_busy_total` | counter | `work` calls refused, pool queue full |
| `wheal_flood_disconnects_total`, `wheal_idle_disconnects_total`, `wheal_refused_connections_total` | counter | clients dropped for flooding, idling, or by `valid_connect` |
| `wheal_call_outs_pending` | gauge | pending call_outs |
| `wheal_tracker_dropped_total` | counter | error reports dropped (only with a tracker) |
| `wheal_heap_bytes` | gauge | Go heap in use |
| `wheal_loop_heartbeat_age_seconds` | gauge | time since the loop last ticked |

Label cardinality: the only label is `apply`, the lib file and function. The
apply-time table keeps at most 256 keys and counts the rest under `(other)`
(see `contracts/applies.md`). Players, addresses and other lib strings are never
labels.

## Error reporting to a tracker

`-tracker-dsn DSN` (env `TRACKER_DSN`) forwards error-level log records to a
Sentry-compatible server, for example `https://PUBLICKEY@host/PROJECTID`. The DSN
is a credential: keep it in the environment, not on a shared command line.

- A wrapper around the log handler queues each error record (64 deep) and a
  separate goroutine posts it as a Sentry envelope with a 5 s timeout, over
  `net/http`. There is no SDK. A full queue drops the record and counts it in
  `wheal_tracker_dropped_total`; logging never waits. On shutdown the queue gets
  3 s to drain.
- Each event carries the message, the `apply` name and the lib file (from a
  `file:line:` prefix of the error), as tags.
- Scrubbing: only the message, `apply` and `err` are forwarded, so connection
  ids, addresses, store keys and every other attribute stay out. In the text,
  IPv4 and IPv6 addresses, e-mail addresses, URL passwords and `password=`,
  `token=`, `key=` style values are replaced, and the text is cut at 1 KiB.
  Errors from a `ReadSecret` handler (hidden input) are reported as `(withheld)`.
  Lib error text is free-form, so a lib that puts personal data in `error()`
  text can still leak it; keep that text free of it.
- The sink is an interface (`errreport.Sink`), so another tracker is one file.

## Not implemented

`valid_read` and `valid_write` do not exist, because no file efun exists yet.
They ship with the first file efun (see `contracts/master-object.md`).
