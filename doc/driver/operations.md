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
| `/healthz` | liveness: `200 ok`, or `503` when the game loop has not ticked for 3 heartbeats (6 s by default) |
| `/readyz` | readiness: `200 ok`, or `503` while the lib loads, during a shutdown countdown, or when the store queue is full |

`/healthz` checks progress, not just that the process runs. The loop stores the
time of each heartbeat tick, so an apply stuck past its timeout, or a loop that
is deadlocked, turns it red. A fresh driver starts healthy, and so does one whose
lib is still loading (a slow load is not a stall). Restart on `/healthz`; stop
routing traffic on `/readyz`. `/healthz` stays `200` during a shutdown countdown,
`/readyz` does not.

Every series below is present from the first scrape, at 0, except the `apply`
series (they appear after the first apply of that key) and the tracker series
(only with a tracker). Duration histograms are classic Prometheus histograms
(`_bucket{le}`, `_sum`, `_count`).

| Metric | Type | Meaning |
|---|---|---|
| `wheal_build_info{version,go_version}` | gauge | always 1; which build runs |
| `wheal_start_time_seconds` | gauge | Unix time the driver started; a jump means a restart |
| `wheal_shutting_down`, `wheal_shutdown_remaining_seconds` | gauge | 1 while a shutdown countdown runs, and its seconds left |
| `wheal_connections` | gauge | clients connected now |
| `wheal_connections_total` | counter | clients that reached the game loop, `valid_connect` refusals included (per-address limit refusals are not: see `wheal_refused_connections_total`) |
| `wheal_refused_connections_total{reason}` | counter | `ban`: refused by `valid_connect`; `per_ip_limit`: refused at accept by `-max-conn-per-ip` |
| `wheal_events_total` | counter | network events the loop handled |
| `wheal_events_queue_depth`, `wheal_events_queue_capacity` | gauge | events waiting for the loop, and the queue size; depth near capacity means the loop is saturated |
| `wheal_applies_total`, `wheal_apply_errors_total` | counter | lib applies run, and failed for any reason |
| `wheal_apply_aborts_total{reason}` | counter | applies the runtime stopped: `timeout`, `memory` (per-apply growth), `heap` (whole heap), `panic`. Also counted in `wheal_apply_errors_total` |
| `wheal_apply_duration_seconds` | histogram | all applies together, buckets 0.1 ms to 1 s (the default `-timeout`); watch the p99 move toward the timeout |
| `wheal_slow_applies_total` | counter | applies at least `-slow-apply` long |
| `wheal_apply_seconds_total{apply}`, `wheal_apply_calls_total{apply}` | counter | time and calls by lib file and function, sorted by key |
| `wheal_save_queue_depth` | gauge | store jobs waiting |
| `wheal_save_failures_total` | counter | saves that failed in the database (data lost) |
| `wheal_load_failures_total` | counter | loads and lists that failed in the database (a missing key is not a failure) |
| `wheal_store_duration_seconds{op}` | histogram | database call time; `op` is `save`, `load` or `list` |
| `wheal_store_busy_total` | counter | store calls refused, queue full |
| `wheal_work_busy_total` | counter | `work` calls refused, pool queue full |
| `wheal_http_requests_total`, `wheal_http_denied_total`, `wheal_http_failures_total` | counter | outbound calls run, refused by policy, and ended in an error (denied ones included, so do not add denied to failures) |
| `wheal_http_in_flight` | gauge | outbound calls being made now |
| `wheal_http_request_duration_seconds` | histogram | outbound call time, denied and failed ones included; buckets 10 ms to 10 s |
| `wheal_http_rejected_total{reason}` | counter | refused by the driver's own limits: `rate` (per host), `concurrency`, `queue` (wait queue full). `rate` and `concurrency` are also in `wheal_http_failures_total` |
| `wheal_llm_calls_total{alias,outcome}`, `wheal_llm_purpose_total`, `wheal_llm_tokens_total{alias,kind}`, `wheal_llm_in_flight`, `wheal_llm_queue_depth`, `wheal_llm_budget_used_tokens`, `wheal_llm_budget_tokens`, `wheal_llm_call_duration_seconds`, `wheal_llm_upstream_errors_total{api,alias,kind}`, `wheal_llm_usage_flush_failures_total` | mixed | LLM access, only non-zero with `-llm-config`. Meaning of each is in `llm.md`. Settings: `-llm-config` / `LLM_CONFIG` (the file is described in `llm.md`) |
| `wheal_idp_flows_total{provider,outcome}`, `wheal_idp_requests_total{provider,step,class}`, `wheal_idp_ldap_binds_total{outcome}`, `wheal_idp_rejected_total{reason}`, `wheal_idp_flows_active` | mixed | External identity, only non-zero with `-idp-config`. Flags and meaning in `idp.md` |
| `wheal_decide_calls_total{alias,outcome}`, `wheal_decide_input_tokens_total{alias}`, `wheal_decide_in_flight`, `wheal_decide_queue_depth`, `wheal_decide_queue_capacity`, `wheal_decide_call_duration_seconds` | mixed | `decide` access, only non-zero with a `decide` section in the `-llm-config` file. Budget gauges are the LLM's. See `decide.md` |
| `wheal_flood_disconnects_total`, `wheal_idle_disconnects_total` | counter | clients dropped for flooding, or idling |
| `wheal_slow_client_disconnects_total` | counter | clients dropped because their output buffer was full |
| `wheal_mccp_connections_total` | counter | MCCP2 sessions started |
| `wheal_output_bytes_total{compressed}` | counter | bytes written to sockets; `true` is what left inside MCCP2 streams |
| `wheal_mccp_uncompressed_bytes_total` | counter | the same MCCP2 text before compression; this divided by `wheal_output_bytes_total{compressed="true"}` is the ratio |
| `wheal_input_bytes_total` | counter | bytes read from sockets |
| `wheal_mssp_requests_total` | counter | MSSP requests answered |
| `wheal_gmcp_messages_total{direction,outcome}` | counter | `in`: from clients, `dropped` means a bad package name or body (Core.Supports.* is the driver's and not counted); `out`: from the lib, `dropped` means the client did not ask for the package or was dropped |
| `wheal_call_outs_pending` | gauge | pending call_outs |
| `wheal_log_messages_total{level}` | counter | log records at `warn`, and at `error` or above, whatever `-log-level` is |
| `wheal_tracker_dropped_total`, `wheal_tracker_failed_total` | counter | error reports dropped (queue full), and not delivered (only with a tracker) |
| `wheal_heap_bytes`, `wheal_heap_limit_bytes` | gauge | Go heap in use, and the `-heap` setting in bytes |
| `wheal_goroutines`, `wheal_gc_pause_seconds_total` | gauge, counter | goroutines now (a climb is a leak), and total collector pause |
| `wheal_loop_heartbeat_age_seconds` | gauge | seconds since the last heartbeat tick: 0 up to the tick period (2 s), so it shows a stuck loop, not loop latency |

Metrics the lib makes with `metric_count`, `metric_gauge` and `metric_observe`
appear as `wheal_lib_<name>{label="..."}` (`contracts/efuns.md`). Every command
that runs is counted by the base command class (`lib/lode/cmds/command.lua`,
`doc/lib/commands.md`):

| Metric | Type | Meaning |
|---|---|---|
| `wheal_lib_command{label}` | counter | runs of each command; the label is the file name, so an alias counts with its command |
| `wheal_lib_command_role{label}` | counter | command runs by the role of the player |
| `wheal_lib_command_denied{label}` | counter | slash commands refused to a role below the command's folder |

The calendar and clocks (`lib/lode/daemons/time.lua`) make 18 more names, all
starting `time_`: state and save gauges, config errors, queries, staff changes,
and boundary events. `doc/lib/calendar.md` ("Metrics") lists each one. Watch
`wheal_lib_time_state` (2 is degraded), `wheal_lib_time_unsaved` (1 for long
means the store is failing) and `wheal_lib_time_config_errors`.

The encounter clock (`lib/lode/std/encounter.lua`) makes 7 more names, all
starting `encounter_`: hook errors, fights started and ended, rounds per fight,
fighter presence, refused joins and the size of the books.
`doc/lib/encounter.md` ("Metrics") lists each one. Watch
`wheal_lib_encounter_hook_errors` (a game hook is breaking and ending fights)
and `wheal_lib_encounter_fighters` (a value that never falls back is a leak).

The label is a command name or a role, a small fixed set. Lib metrics are
limited to 64 names and 512 series in all, so a game with very many commands may
hit that limit. The lib ignores the error and the extra commands go uncounted.

Label cardinality: `apply` (the lib file and function) is bounded by the
apply-time table, at most 256 keys plus `(other)` (see `contracts/applies.md`).
Every other label is a fixed enum of at most 4 values (`reason`, `op`, `level`,
`direction`, `outcome`, `compressed`), plus the single `version` and `go_version`
of `wheal_build_info`. Players, addresses, hosts, URLs and other lib strings are
never labels.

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
