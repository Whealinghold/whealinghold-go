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
- **Accounts, phase 1** (ADR 0006): one account with several characters, roles on characters, hidden password prompt, argon2id hashing, reconnect rules, admin `/reset`, per-address connection limits, `lode/daemons/accounts` and `lode/daemons/login`.
- **Driver safety and operations**: optional master applies `lib_error` (file, line, message, connection), `valid_connect` (ban hook) and `shutdown`/`valid_shutdown`; slow-apply statistics (`-slow-apply`); per-connection input flood control (`-input-rate`, `-input-burst`); idle timeout (`-idle-timeout`, `set_idle_timeout` efun); `shutdown` efun with a countdown (`-shutdown-countdown`); Prometheus `/metrics` and `/healthz` (`-metrics-addr`); error reporting to Sentry (`-tracker-dsn`). See `operations.md`.
- **Outbound HTTP efun** (`http_request`): off by default; operator allow-list, named secrets, SSRF-safe dialer, size/time/rate limits, one log line per call. See `driver/http.md`.
- **Client protocols** (see `driver/networking.md`): EOR/GA prompt markers (`prompt(id, text)` efun ends with `IAC EOR`, or `IAC GA` for telnet clients without EOR); NAWS (`get_option(id, "width"/"height")`, optional `resize(self, id, width, height)` apply, coalesced and flood-limited); CHARSET (raises UTF-8); MCCP2 output compression (`-mccp`, on by default); MSSP (`-mssp`, `-mud-name`, `-mssp-hostname`, `-mssp-website`, optional `mssp(self)` apply, bounded and sanitized).
- **Client-to-lib GMCP**: optional master apply `gmcp(self, id, pkg, data)`, the `json_decode` efun, and the conventions doc `doc/contracts/gmcp.md`. The driver keeps `Core.Supports.*`.
- **Player bug reports** (lib, `lib/lode/daemons/bugs.lua`; see `doc/lib/bugs.md`, `doc/contracts/bugs.md`): `/bug`, `/typo` and `/idea` file a saved report with location and recent errors; `/bugs` lets holders of `bug.manage` list, claim, release, comment, close and reopen, and `bug.admin` purge and run `/bugs forward`; the reporter is told when it is closed, online or at next login. `lib_error` files automatic reports. Forwarding to Discord or a JSON endpoint goes through `http_request` and named secrets. Settings are in `lode/defaults/bugs.lua`; reports live under the protected `bug/` keys. Covered by `BugsLaw` and `ForwardLaw`.
- **Editor support for Lua** (see `doc/lib/editor.md`): `lib/.luarc.json`, `---@` stubs for every efun in `lib/stubs/efuns.lua` checked against the runtime and `efuns.md` by `TestEfunStubs`, and `just lua-check` (syntax and whitespace over `lib/`; not luacheck).
- **Object model, `destruct` and the declarative builder layer** (ADR 0010, ADR 0007; see `doc/contracts/object-model.md`, `doc/lib/objects.md`): environment, inventory and exits, saved objects rebuilt at boot, `destruct` with call_out cleanup by object, and `room { ... }` style builder files with readable errors. Covered by `ObjectModelLaw`, `ObjectPersistLaw` and the object model end-to-end tests.
- **LLM access** (`llm_complete`; see `driver/llm.md`, `contracts/llm.md`, `lib/llm.md`): off by default (`-llm-config`); operator aliases, endpoint and key; limits for concurrency, queue, prompt, tokens, timeout, reply size and rates per user, per file and overall; a daily token budget saved in `driver_llm_usage`; the `valid_model` hook; reply sanitising; `wheal_llm_*` metrics; `lode/daemons/llm.lua` escapes replies and gives a fallback. Covered by `LLMBudgetLaw`, `LLMRateLaw`, `LLMSanitizeLaw` and the LLM end-to-end tests.
- **Lode and game split** (ADR 0011; see `doc/lib/layout.md`): the shipped lib is `lib/lode/` (std, daemons, cmds, util, defaults, examples, master), the game is `lib/game/` (master, config, std, cmds, domains). The driver takes `-master` (default `game/master`). Config overlay (`lode/util/config.lua`), command registries (`Master:command`, `Cmd.add`) and a `requires_lode` version check. Not done: a public/internal list for `lode`, a migration runner for Lode's saved data, and moving the demo commands out of `lode/master.lua`.
- **Mail sender** (`lib/lode/daemons/mail.lua`, `Mail.send`; see `doc/contracts/mail.md`, `doc/lib/mail.md`): off by default. Recovery and notifications that use it are not built.
- **Accessibility, done rows**: the `{visual}`/`{reader}` lint and checklist, `Text.wrap` and `Text.wrap_for`, predictable prompts (`/prompt`), and the GMCP plain-text fallbacks. See the Accessibility section for what is left.
- **Slow-client drop and write-timeout tests** in `server` and `loop`; `ProtoLaw`, `ProtoMSSPLaw`, `ProtoFloodLaw`, `TelnetSplitLaw` and `MCCPLaw` cover the new protocol surface.

## Under way

Nothing yet.

## Next

### Driver safety and operations
| Item | Why | Size |
|---|---|---|
| **Remaining master hooks** (`valid_read`, `valid_write`) | Part of the privilege model. They wait for a file efun, and ship with the first one | S |

### Client protocol support
| Item | What for | Size |
|---|---|---|
| **MSDP** (optional, only if a client needs it) | An alternative to GMCP that some clients use | S |

### Accessibility
The driver already has reader mode and the `{visual}` and `{reader}` tags (ADR 0004). This is
what is left to make Wheal and Lode good for screen-reader players. There is no accessibility
protocol beyond the MTTS screen-reader flag, so most of it is lib work and testing.

| Item | What for | Size |
|---|---|---|
| **Use the tags in the lib, and lint for them** | Today only the `/map` demo uses `{visual}`, and nothing uses `{reader}`. Add a checklist to `doc/lib/conventions.md` and a check that flags a `{visual}` block with no `{reader}` alternative where the content carries information. Can share the Lua style check | S. **Built:** checklist in `doc/lib/conventions.md`, and `driver/internal/render/a11y_lint_test.go` flags a `{visual}` with no `{reader}` within 3 lines in `lib/`; `-- a11y:decorative` waives |
| **Line wrapping to the client's width** | Needs NAWS (client protocol batch). A `wrap(text, width)` helper, so narrow terminals do not break words oddly | S. **Built:** `Text.wrap` and `Text.wrap_for(id, text)` in `lib/lode/util/text.lua`; callers must use them (nothing wraps automatically yet) |
| **Predictable prompts** | Needs EOR/GA. Short, consistent prompts the player can turn off or change | S. **Built:** `lib/lode/cmds/prompt.lua`: `/prompt on|off|set|reset`, saved per character, on by default |
| **Reader-friendly defaults when reader mode is on** | Lib policy: one-sentence room summaries and exits, spelled-out numbers ("20 of 30"), no blank-line padding | S. **Built:** one `Room:describe`, with a spoken exits sentence and no padding; `Text.pair`, `Text.of` and `Text.list` for numbers and lists |
| **Brief mode for travel** | Moving from room to room should not read every description. `/brief on` shows only the room title when you move; `look` is always full | S. **Built:** `/brief on\|off`, saved per character, off by default; offered once to readers at login |
| **GMCP plain-text fallbacks, and the `{reader}` question** | In `doc/contracts/gmcp.md`: for each package, what text the lib sends when the client did not subscribe. Decide whether GMCP replaces `{reader}` text for clients that support it | S. **Built:** decided: GMCP never replaces text or `{reader}`; per-package table in `doc/contracts/gmcp.md` |
| **Channel and tell history** (`/history`) | Speech cannot be glanced at again, so a missed line is gone. A replay buffer fixes that | S. **Not started:** designed in ADR 0053 (`/last` is taken by fight reports) |
| **Test with real screen-reader players** | A short beta with a few blind players. Code review cannot judge how the output sounds | S |

### Objects and lifecycle
| Item | Why | Size |
|---|---|---|
| **Persistent call_outs** (optional) | Timers survive a reboot | M |

### Builder tooling
| Item | Why | Size |
|---|---|---|
| **Debug Adapter Protocol (DAP) endpoint** | Builders set breakpoints and step through lib code from VS Code. A breakpoint stops the one game-loop goroutine, so it runs only on a dev instance with no players, and the driver refuses to start it otherwise. Off by default, bound to localhost, token-authenticated, tied to the privilege model. The per-apply time limit must pause at a breakpoint. First check how far gopher-lua's debug hooks go; line breakpoints may need work in the VM. The object model is built | M to L |
| **Custom language server** (only if needed) | Not needed while the builder layer is plain Lua, because the Lua language server plus the stubs above covers it. Revisit if ADR 0007 turns into a separate language | M |

## Integrations

### Outbound HTTP efun (built, see `driver/http.md`)
A generic, async `http_request` for webhooks (Discord, Slack), issue trackers and email
providers. Runs on a worker pool, never on the game loop. Safety rules from the start:

- The operator lists the allowed hosts. Anything else is refused.
- Size, time and rate limits. Secrets (tokens) are held by the driver and referenced by name, so the lib never sees them.
- Calls are logged without secrets.

Size: M. Several features below depend on it.

### LLM access (built, see `driver/llm.md`)
Status: **built** December 2026: `llm_complete`, the `-llm-config` file, the pool, per-call limits, the daily budget with `driver_llm_usage`, `valid_model`, sanitising, metrics, and the `lode/daemons/llm.lua` helper. Not built: streaming, tool calling, caching, reply moderation. The original plan:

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
evaluation set to measure any model on MUD text. Size: M.
Status: **built, adapter unverified.** The efun, limits, shared budget, `local_only`, strict reply
checking and a fake provider exist (`contracts/decide.md`, `driver/decide.md`). The wire format
is a guess behind one table and was never tried against Jev or Kev. Not built: the lib wrapper,
caching, other adapters.

### Structured API and web client
Covered by the transports discussion: WebSockets plus a small browser client first, then a
JSON API (not gRPC) once a real consumer exists. Both depend on accounts and login. Sizes: M and L.

### External identity (accounts phase 2)
Status: **built**. OIDC by device-code flow, LDAP bind, the `idp_*` efuns and the `wheal operator`
command. Guide: `doc/driver/idp.md`. Not built: plain OAuth2 with no ID token, `elevated_providers`,
and cancelling a sign-in while it waits.

### Mail and notifications
Status: **sender built** (`lib/lode/daemons/mail.lua`, `Mail.send`). It is off by default. Contract:
`doc/contracts/mail.md`; guide: `doc/lib/mail.md`. Not built: password recovery and
notifications that use it (recovery needs a design first, see the guide), and a queue that
survives a restart.

## Lib features (not driver work)

These live in `lib/`, built on the efuns above.

- **Bug reports, not done.** LLM or System One triage of reports, a retention sweep, and a `/bugs mine` command.
- **Communications.** Channels, tell, say, whisper and party chat are designed in ADR 0053 (proposed). Who, titles and badges are designed in ADR 0059 (proposed). Still open: mail and boards, with GMCP `Comm.Channel` for clients that show channel windows. Moderation tools (mute, filters) and a Discord bridge once the API exists.
- **Moderation and support.** Reports on players, an audit trail, and session transcripts (snoop) for wizards if we decide privacy allows it. Needs a policy first.
- **LLM-backed content.** NPC dialogue, help search, moderation assistance. The efun and `lode/daemons/llm.lua` exist (see `lib/llm.md`); no feature uses them yet.
- Standard rooms, items and NPCs now that the object model is built.

### Proposed systems with an ADR (not built)

Each has a proposed ADR. The order to build them is the table in ADR 0027,
"Build order". All are lib work except the three driver changes named.

| Item | ADR | Side |
|---|---|---|
| Kit layer, `chardoc`, `Characters`, `label()`, tags | 0027 | lib |
| `delete_object` efun | 0030 | driver |
| Event pipeline | 0020 | lib |
| Equipment grades, item condition | 0021, 0022 | lib |
| Timed actions, pulses, gear effects and statuses | 0016, 0017, 0028 | lib |
| Player stats | 0015 | lib |
| Stacks and materials, crafting, sockets and sets, salvage | 0023 to 0026 | lib |
| Gated exits, reputation, patrons | 0029, 0018, 0019 | lib |
| NPC spawn and reset, behaviour, loadout, loot points, drops, corpses | 0038, 0039 | lib |
| Combat, damage and death (vitals, events, the combat fight) | 0040 | lib |
| Limb damage and severing (optional) | 0041 | lib |
| Damage types and defenses | 0042 | lib |
| Damage over time and healing over time | 0043 | lib |
| Damage pipeline, mitigation hooks and helpers | 0044 | lib |
| Skills and spells: phases, target modes, effect verbs | 0045 | lib |
| Shops, vendors and economy modules | 0046 | lib |
| Weight, capacity, fixed items, interaction hooks | 0047 | lib |
| Item forms: equippable, wearable, wieldable, and the container trait | 0048 | lib |
| Consumables: food, drink, one-use items | 0049 | lib |
| Light, sight ranges, hidden exits and items | 0050 | lib |
| Stealth: cover, attention states, casing | 0051 | lib |
| Blinding and deafening: grants, senses, combat exposure | 0052 | lib |
| Communication: say, whisper, tell, channels, voices, ignore, history | 0053 | lib |
| Unknown-input reply and the slash-verb rule | 0054 | lib |
| Giving and receiving: NPC hand-in for quests, offers between players | 0055 | lib |
| Pronouns and gender | 0057 | lib |
| Emotes: groups, adverbs, targets, freeform | 0058 | lib |
| Who list, titles and badges | 0059 | lib |
| Object targeting: all, counts, except, tags | 0060 | lib |
| Directions, room ids, map, Mudlet package | 0031 parts 1 to 4 | lib |
| WebSocket transport and browser client | 0031 part 5 | driver and lib |
| Quests and the quest helper | 0032 | lib |
| Parties | 0033 | lib |
| Doors, locks and keys | 0034 | lib |
| Currencies and wallets, banks | 0035, 0036 | lib |
| Time zones (`time_parts` and two more efuns), `Dt` | 0037 | driver and lib |

## Tooling and project

- `git init`, the remote, and CI (`just test-postgres` in CI).
- A `just` recipe or two for common tasks as they appear.
- `lexlegis` CLI support for laws that live under `driver/` (laws run through `just laws` today).

## Suggested order

1. Driver safety and operations: done (see Built). `valid_read` and `valid_write` wait for a file efun.
2. The client protocol batch: done (see Built). MSDP stays optional.
3. The outbound HTTP efun: done (see Built).
4. Player bug reports with forwarding: done (see Built). Object model, `destruct`, the builder layer, editor support and the mail sender are done too (see Built).
5. The LLM efun: done (see Built). The System One `decide` efun is built too (adapter unverified). Next: check
   the adapter against Jev or Kev, and the evaluation set.
6. TLS-fronted web: WebSockets and a browser client, then the JSON API.
7. Accounts phase 2: external identity and the operator command (built).
8. Deployment: metrics and the health check are built. Wire them into your deployment.
