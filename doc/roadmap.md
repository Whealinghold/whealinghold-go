# Roadmap

What is built, what is under way, and what we plan. This is a list of intentions, not
a promise: an item gets an ADR or a contract doc before code, and the order can change.
Sizes are rough: **S** about a day, **M** a few days, **L** a week or more.

The driver does mechanism and security. The lib does policy and content. Each item says
which side it lives on, so we do not drift (see `driver/architecture.md`).

## Built

- Game loop with one owner goroutine, a store worker, and the `vm.Runtime`/`vm.Host` boundary.
- Telnet: negotiation with safe defaults, MTTS, GMCP, UTF-8, screen-reader policy, optional telnet over TLS.
- Semantic output markup and the renderer (colour levels, reader mode).
- Lua lib on gopher-lua: sandbox, per-apply time and memory limits, total heap limit, hot reload.
- `call_out` scheduler.
- Persistence: SQLite and Postgres, `save_object`, `restore_object`, `list_objects`, the `valid_*` key protection hooks, the optional `save_failed` apply.
- Lib traits and the persistent-state trait.
- Startup banner option.
- lexlegis laws for the loop, store, protection and keys.
- **Accounts, phase 1** (ADR 0006): one account with several characters, roles on characters, hidden password prompt, argon2id hashing, reconnect rules, admin `/reset`, per-address connection limits, `std/accounts` and `std/login`.
- **Driver safety and operations**: optional master applies `lib_error` (file, line, message, connection), `valid_connect` (ban hook) and `shutdown`/`valid_shutdown`; slow-apply statistics (`-slow-apply`); per-connection input flood control (`-input-rate`, `-input-burst`); idle timeout (`-idle-timeout`, `set_idle_timeout` efun); `shutdown` efun with a countdown (`-shutdown-countdown`); Prometheus `/metrics` and `/healthz` (`-metrics-addr`); error reporting to Sentry (`-tracker-dsn`). See `operations.md`.

## Under way

Nothing yet.

## Next

### Driver safety and operations
| Item | Why | Size |
|---|---|---|
| **Remaining master hooks** (`valid_read`, `valid_write`) | Part of the privilege model. They wait for a file efun, and ship with the first one | S |

### Client protocol support
We want all of these. Each is a small, separate piece of telnet work.

| Item | What for | Size |
|---|---|---|
| **EOR / GA prompt markers** | Clients show where a prompt ends (the GA indicator in Mudlet) | S |
| **NAWS** | Window size, so the lib can wrap text | S |
| **CHARSET** | Character set negotiation for older clients | S |
| **MCCP2** | Output compression | M |
| **MSSP** | Lets MUD listing sites read the name, player count and uptime | S |
| **Client-to-lib GMCP apply** | The lib receives client messages (`Core.Supports`, custom packages) | S |
| **GMCP conventions doc** | Standard packages (`Char`, `Room`, `Comm.Channel`) the std lib uses | S |
| **MSDP** (only if a client needs it) | An alternative to GMCP that some clients use | S |
| Slow-client drop and write-timeout tests | Close an untested path | S |

### Objects and lifecycle
| Item | Why | Size |
|---|---|---|
| **Object model** (`doc/contracts/object-model.md`) | Environment, inventory, exits, when objects save, how saved objects are rebuilt at boot. Needed before rooms | M |
| **`destruct`** and call_out cleanup by object | Lifecycle for rooms and NPCs; the owner mechanism exists in the scheduler but is unused | M |
| **Persistent call_outs** (optional) | Timers survive a reboot | M |
| **Declarative builder layer** (ADR 0007) | `room { ... }` style files, a prelude, readable errors. Waits on the object model | M |

### Builder tooling
| Item | Why | Size |
|---|---|---|
| **Debug Adapter Protocol (DAP) endpoint** | Builders set breakpoints and step through lib code from VS Code. A breakpoint stops the one game-loop goroutine, so it runs only on a dev instance with no players, and the driver refuses to start it otherwise. Off by default, bound to localhost, token-authenticated, tied to the privilege model. The per-apply time limit must pause at a breakpoint. First check how far gopher-lua's debug hooks go; line breakpoints may need work in the VM. Waits on the object model | M to L |
| **Custom language server** (only if needed) | Not needed while the builder layer is plain Lua, because the Lua language server plus the stubs above covers it. Revisit if ADR 0007 turns into a separate language | M |

## Integrations

### Outbound HTTP efun
A generic, async `http_request` for webhooks (Discord, Slack), issue trackers and email
providers. Runs on a worker pool, never on the game loop. Safety rules from the start:

- The operator lists the allowed hosts. Anything else is refused.
- Size, time and rate limits. Secrets (tokens) are held by the driver and referenced by name, so the lib never sees them.
- Calls are logged without secrets.

Size: M. Several features below depend on it.

### LLM access
The driver connects to an OpenAI-compatible endpoint, for example a LiteLLM gateway, and
offers the lib an efun such as `llm_complete(request, obj, "method")`. A dedicated efun, not just
the HTTP one, because the driver can then enforce things the lib should not control:

- The operator configures the endpoint, the key and the list of models the lib may use. The lib names a model alias and never sees the key.
- Limits: concurrency, tokens per call, a daily budget, a per-player rate, a timeout, a maximum response size. Over budget fails with a clear error.
- It runs asynchronously on the worker pool, like hashing. The result arrives as an apply.
- Calls are accounted (tokens, cost, caller file) and visible in metrics.
- Off by default. The decision is in ADR 0008.

Open questions (also listed in the ADR): how to treat prompt injection (player text in a prompt is untrusted, and the reply must pass through `escape` before it reaches a client), what personal data may leave the server, whether to support streaming replies, and whether to offer tool calling to the lib. Size: M.

### System One decision models
A `decide` efun for fast, non-generative models such as Jev (hosted, TypeSafe AI) and Kev
(open weights, self-hosted). The lib sends a situation and typed questions (boolean,
choice, score) and gets back answers with probabilities, never free text. It shares the
operator config, pool and budgets of the LLM efun, adds a `local_only` option to keep
sensitive text on the server, and fits chat moderation, bug-report triage and matching
loose text to commands. The decision is in ADR 0009. Before building, read the provider's
own API reference (our sources were secondary and disagree) and build a small labelled
evaluation set to measure any model on MUD text. Size: M, after the LLM efun's shared
machinery exists.

### Structured API and web client
Covered by the transports discussion: WebSockets plus a small browser client first, then a
JSON API (not gRPC) once a real consumer exists. Both depend on accounts and login. Sizes: M and L.

### External identity (accounts phase 2)
OIDC and OAuth2 by device-code flow, LDAP bind, the `idp_*` efuns, and the operator command
(`driver operator ...`) that lets a locked-out admin back in. See ADR 0006. Size: L.

### Mail and notifications
Email through an HTTP provider, for password recovery codes and notifications. Needs the
outbound HTTP efun. Size: S once that exists.

## Lib features (not driver work)

These live in `lib/`, built on the efuns above.

- **Player bug reports.** `/bug`, `/typo` and `/idea` create a saved report: reporter, location, text, status, and the recent errors in that room if any. Wizards list, claim, comment on and close reports, and the reporter is told when it is closed. A runtime error caught by the `lib_error` apply can file a report on its own. Optional forwarding to an issue tracker or a Discord channel through the outbound HTTP efun. Reports are saved under their own protected key family. Size: M. It needs only the existing persistence for a first version.
- **Communications.** Channels, tell, who, mail and boards, with GMCP `Comm.Channel` for clients that show channel windows. Moderation tools (mute, filters) and a Discord bridge once the API exists.
- **Moderation and support.** Reports on players, an audit trail, and session transcripts (snoop) for wizards if we decide privacy allows it. Needs a policy first.
- **LLM-backed content.** NPC dialogue, help search, moderation assistance. Only after the LLM efun exists and its rules are decided.
- Standard rooms, items and NPCs once the object model is decided.

## Tooling and project

- `git init`, the remote, and CI (`just test-postgres` in CI).
- A `just` recipe or two for common tasks as they appear.
- `lexlegis` CLI support for laws that live under `driver/` (laws run through `just laws` today).
- **Editor support for Lua.** Type stubs for the efuns (`---@` annotations) and a `.luarc.json` in `lib/`, so the standard Lua language server gives builders autocomplete, hover docs and argument warnings in VS Code. Generate the stubs from `doc/contracts/efuns.md`, or add a test that fails when a stub and an efun differ. Includes a Lua syntax and style check (luacheck or similar) for lib files. Size: S.

## Suggested order

1. Driver safety and operations: done (see Built). `valid_read` and `valid_write` wait for a file efun.
2. The client protocol batch: EOR, NAWS, CHARSET, MSSP, MCCP2, client-to-lib GMCP.
3. The outbound HTTP efun, then player bug reports with forwarding.
4. The object model, `destruct`, and the declarative builder layer.
5. The LLM efun and the System One `decide` efun (they share their machinery), after
   the evaluation set exists.
6. TLS-fronted web: WebSockets and a browser client, then the JSON API.
7. Accounts phase 2: external identity and the operator command.
8. Deployment: metrics and the health check are built. Wire them into your deployment.
