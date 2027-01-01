# Laws (lexlegis)

A law is a rule that must always hold. [lexlegis](https://github.com/quodlex/lexlegis-go)
runs many random sequences of calls and checks the rule after each one. When a
rule breaks it shrinks the sequence and prints a seed that repeats it. **A pass
is not proof**, only that the search found no failure.

Run them with `just laws`. They also run in plain `go test ./...`.

## Where they live, and why not `laws/`

lexlegis expects laws under `./laws` at the module root, and its `go tool
lexlegis` command only looks there. Our packages are `driver/internal/...`, and
Go forbids importing those from the root. So the laws live in `driver/laws/`
and run with `go test`. We lose the command's exit codes and its check for
duplicate law names. If that matters in CI, expose what the laws need through a
small non-internal package, then move them.

The module depends on an unreleased version (a pseudo-version of `main`).

## The laws

| Law | Rule |
|---|---|
| `TelnetSplitLaw` | What the telnet reader makes of a byte stream (data, replies, GMCP messages, window sizes, charset and MSSP results, caps) is the same wherever the network cuts it. |
| `MCCPLaw` | (in `driver/internal/server`) For any mix of writes, with the MCCP2 start sequence queued at any point, the client sees exactly what an uncompressed connection would deliver: plain bytes before the start, the same bytes out of the zlib stream after it (readable after every write), and a cleanly finished stream after close. |
| `ChatLaw` | The real `lib/` in the real Lua runtime matches a simple model of a chat room: exactly what each client was sent, across connects, chat (with markup escaped and `:name:` shortcodes turned into `{emoji:name}` tags), disconnects and heartbeats. |
| `AccountsLaw`, `AccountsRanksLaw`, `AccountsOneLaw` | The real `lib/lode/daemons/accounts.lua`, `lode/daemons/login.lua` and `lode/master.lua` in the real Lua runtime (in-memory store, fake clock, cheap argon2) match a model of accounts. Each action is a whole client script: register, log in (repeated wrong passwords, lockouts, forced change after a reset, elevated-role re-check), play, chat, leave, `/reset`, wait. Checked: a wrong or locked login never gets in; lockouts follow `max_failures` and `lockout_seconds`; only the first account's first character gets the first-account role; a typed password is never sent to a client or stored (only hashes; a temporary password goes once to the admin); a character has one connection (takeover closes the old one, `Disconnect` runs once); a takeover announces neither "joined" nor "left", and any other enter or leave (including a `/reset` kick) announces it to everyone playing; a client that goes quiet mid-login stays until `login_timeout`, is then kicked with `Disconnect` once, and holds no name;  `/reset` obeys permission, rank, rate limit and kicks the target; abandoned registrations free their name; a builder file cannot save, read or list `account/`, `identity/`, `name/`, `audit/`. The second law uses a config where every character may `/reset`, to test equal and higher ranks. The third uses `multiplay = "one"`: a second character of a playing account is refused with the lib's message and the connection closes, while a takeover of the same character still works. A `relogin` action aims at online characters so takeovers and refusals are common; each test fails if it never saw one. |
| `AccountsLockLaw` | The real accounts lib with `staff_lockout` cycling over `"normal"`, `"off"` and `"address"`, one per run. A staff account, a player and an unknown name are attacked and logged in to from three addresses, and an admin uses `/lock` and `/unlock`. Checked against a model of the documented rules: an account an admin locked never logs in (the right password gets the lock message) until unlocked; in `"address"` mode the owner from another address gets in; in `"off"` mode a staff name is not refused because of its own failures, and a wrong password still looks locked; `"normal"` follows the ordinary lockout; a failure never reveals a lock; the lock flag in the store equals the model; no typed password is sent or stored. |
| `BugsLaw` | The real `lib/lode/daemons/bugs.lua`, accounts and master, in the real Lua runtime (in-memory store, fake clock), match a model of player bug reports. A fixed cast: players (one account with two characters), two wizards, a senior wizard and an admin. Each action is one command (or a fixed script): `/bug`, `/typo`, `/idea` with hostile text (markup, ESC, bidi and zero-width characters, invalid UTF-8, caps, a 120 KB paste), `/bugs` list, show, claim, release, comment, close, reopen, purge, restarts that lose or stale `bug/meta`, and logins. Checked: every reply is exactly the model's text; ids are unique and never reused; the per-character and per-account rate limits, the repeat check, `max_open` and `max_reports`; permissions and rank rules (a takeover or release needs the claimer's rank, also when the claimer is offline); a reporter is told once per close (online at once, offline at the next login, at most 5 at a time then a count) and a reopen or purge cancels a pending notice; the stored records, the index and the audit entries equal the model after every action; nothing a player typed reaches a client unescaped, as a control or bidi character, or after a purge; no password is stored; a builder file cannot save, read or list any `bug/` key or prefix. Rare cases are fixed scripts so every run set reaches them. |
| `ForwardLaw` | The real bug service forwarding to a fake Discord or JSON endpoint (five configs: both kinds, with and without names, and a literal `url` that must switch forwarding off), with `lib_error` filing reports on its own. The fake HTTP host answers 2xx, 429 (with `retry-after` values good and bad), 5xx, 3xx, 4xx, driver errors, "busy" and "not configured", and the server restarts with a request in flight. Checked against the contract's delivery table: one request in flight; a report is sent only while pending, not before its backoff (`max(retry-after, 30 * 2^(tries-1))`, capped at an hour), not after `forward.tries`, not when purged, and nothing at all after "not configured" until a restart or an admin retry; a fatal answer fails at once; 20 failures in a row rest the pump an hour; an admin retry puts a failed report back; every queued report ends sent or failed once the service answers 200; Discord bodies always carry `allowed_mentions.parse = []`, stay within `forward.max`, hold no live `@`, `<`, `>` or markdown; no body, stored record or client output holds a secret, URL, address, account id or (with `names` off) a character name; the request names only the secret, never a URL; an error storm files at most `auto_rate` reports per window and `auto_max_open` open ones, one per fingerprint. |
| `LLMBudgetLaw` | The LLM admission gate over random admit, settle, release and clock steps (alias and global budgets, 5 pool slots, UTC midnight rollover): the ledger equals a plain model, spend and reservations never pass the daily cap (global or alias), pending calls never pass concurrency plus queue, and a refused call changes nothing. |
| `LLMRateLaw` | Varying `user` (and the anonymous caller) does not beat the per-file or global rate: over any run each user, each file and the total stay within burst plus elapsed time times rate. |
| `LLMSanitizeLaw` | For random bytes plus tricky fragments (ESC, IAC, C1, bidi, zero-width), a model reply is valid UTF-8, holds no forbidden code point, and cleaning is idempotent. |
| `HTTPPolicyLaw` | The outbound HTTP policy equals a plain model, for random URLs (host case, trailing dot, wildcard and apex, port, scheme, credentials) and random IPv4, IPv6 and IPv4-mapped addresses: a URL is allowed exactly when a listed rule fits its host, port and scheme; an address is refused exactly when it is in a blocked class and not listed by the operator. Nothing blocked gets through and nothing listed is refused. Pure policy (no sockets): the dial-time check, rebinding and redirects are in the `httpx` tests. |
| `StoreMemoryLaw`, `StoreSQLiteLaw` | Through the store worker, any mix of saves and loads behaves like a map: a load sees the saves queued before it, a key never saved is not found, keys do not disturb each other, and a listing is exactly the sorted keys with that prefix. Same law on each backend. |
| `ProtectionLaw` | A tiny lib with the `player/` policy of `lib/lode/master.lua`, and two files (the player file and a builder's) trying saves and loads on random keys. Only the allowed saves, loads and listings happen, the builder never changes or reads a `player/` key, and the lib's replies match the model. |
| `KeyLaw` | `store.CheckKey` accepts exactly the keys the documented grammar allows, for any mix of pieces glued together. |
| `ClientAutoLaw`, `ClientHintLaw`, `ClientIgnoreLaw` | Drive the game loop with no sockets: connect, terminal changes, `/set`, text, GMCP from the client, `gmcp()`, disconnect, across three clients. Every client gets exactly the bytes its own model says (colour, UTF-8, reader mode, subscriptions) and `get_option` agrees. One law per reader policy. |
| `ProtoLaw` | (in `driver/internal/loop`, no sockets) Connects (raw, telnet, EOR), window sizes, terminal changes, `prompt` and `send`, GMCP from the client, events for unknown or gone clients, across three clients. `get_option` width and height equal the last size the loop was given (0 if none); a `prompt` is the rendered text plus `IAC EOR` if the client agreed to EOR, else `IAC GA` if it speaks telnet, else nothing, and `send` never carries a marker; the lib hears a client's GMCP in order, only between `Connect` and `Disconnect`, never `Core.Supports.*`, never a bad package name or bad JSON; resize and GMCP for a client the loop does not know change nothing. |
| `ProtoMSSPLaw` | (in `driver/internal/loop`, loopback sockets, no loop) Whatever the lib's `mssp` apply returns (names that clash with the driver's in any case, empty names, bytes 0x00, 0x01, 0x02, 0xFF, 5000-byte values, up to 120 pairs), a client that sends `DO MSSP` gets one well-formed `IAC SB MSSP ... IAC SE` of at most 4100 bytes, with no 0x00 or 0xFF inside, no empty or malformed pair, the driver's `NAME`, `WEBSITE`, `PLAYERS` and `UPTIME` once each with the driver's values, and at most 32 lib pairs of at most 64 + 256 bytes. |
| `ProtoFloodLaw` | (in `driver/internal/server`, loopback socket, tiny refill rate) A client sends any mix of GMCP frames, lines and window sizes (out of range, with 0xFF bytes). The loop gets `Connect` first, each kind in the order sent, no line or GMCP after `Disconnect`, at most the burst of events in all (resizes pay a token too), and every `Resize` is 1..1000 by 1..500. |
| `SecretLaw` | Drive the loop with no sockets: connects (telnet or not), lines, `ReadSecret`, `Kick`, disconnects. A line taken by `ReadSecret` goes to its callback and never to `Runtime.Input`; echo is on whenever no secret is pending (and a non-telnet client never gets an echo byte); `Disconnect` runs exactly once per connection, even after a kick. |
| `FloodLaw` | Whatever the arrival pattern, the per-connection input bucket lets through at most its burst plus what the rate refills over the elapsed time. |
| `ApplyStatsLaw` | However many distinct keys are recorded, the apply-time table holds at most 256 plus `(other)`, no apply is lost (counts and total time add up), and a key that fits keeps exact figures. |
| `ErrReportLaw` | However many records of any level are logged, logging never blocks, only error-level ones reach the tracker, and each is either delivered or counted as dropped. |
| `ShutdownLaw` | Run the real loop with the real Lua runtime and fake clients: connects, lines, saves, call_outs, disconnects, `valid_shutdown` changes, then signals, `shutdown` efun calls (allowed, denied or erroring hook) and a forced second stop. The shutdown apply runs only for an accepted stop (an unprivileged efun call never starts one), falls strictly from the requested time to a final 0 and never restarts; each connected client hears the applies it was connected for; `Run` returns after the countdown, at once on force, while input is still answered; every queued save is in the store once the worker closes; no goroutine outlives `Run`. Real time: the countdown ticks each second. |
| `LimiterLaw` | With `-max-conn-per-ip` 3, `Acquire` says yes exactly when the address has a free slot, a refused one takes no slot, a `Release` frees exactly one, and addresses do not disturb each other. (A plain test covers max 0 or less meaning no limit. The IPv4-in-IPv6 folding is in the unexported `peerIP`, not covered.) |
| `SecretHashLaw` | `Verify(Hash(p))` is true, any other password is false, malformed or out-of-bounds PHC strings (huge or zero m, t, p, bad salt or key, junk) give `ErrBadHash` and never panic, `rehash` is true exactly when the stored cost is below the current one, and `Random(n)` is `2n` lower-case hex digits for n in 8..64, an error outside, and never repeats. |
| `MetricsLaw` | Whatever counters are bumped and apply keys recorded (quotes, backslashes, newlines), the `/metrics` text parses, counter and histogram series never go down between scrapes, counters show what was added, histogram buckets are cumulative and end at the count, and labels stay bounded: `apply` at most `MaxKeys`+1 values, every other label at most 10. |
| `BanLaw` | With a `valid_connect` hook (true allows; false, nil or an error refuses, even `true` plus an error), random connects from several addresses with changing hook answers, lines, GMCP and disconnects: a refused client is told why and closed, and never causes `Connect`, `Input` or `Disconnect`; an allowed one behaves as with no hook; `Disconnect` runs exactly once per admitted client. |
| `IdleLaw` | On a virtual clock (`sweepIdle` with a chosen time), with random input, time jumps, `set_idle_timeout` (0 off, 10s to 24h, else an error) and `read_secret` waits: a client is warned at most once per quiet spell and only inside the warning window, dropped (and always dropped) only once its limit has passed with no input, input restarts the clock, a limit of 0 is never warned or dropped, a pending secret changes nothing, and a dropped client gets `Disconnect` exactly once. |
| `ObjectModelLaw` | (written from `contracts/object-model.md`, not from the code; own tiny lib, `-max-objects 20`, `-max-contents 3`, call_outs held by the test host) Random clone, move (to nowhere, to itself, into a descendant, into a full container, too deep, onto a dead object), destruct (with `remove`), call_out, `remove_call_outs`, a 260-call_out flood on one object, `get_object`, `find_object` and destruct of a blueprint, and firing every pending call_out, against a model. After each step: `environment` and `all_inventory` equal the model (arrival order, contents spilled to the environment on destruct), an object is in at most one inventory, there is no cycle, a refused move changes nothing and gives one of the reasons the contract allows, a dead handle fails every use (`objectp` false, `environment`, `all_inventory`, `move_object`, `call_out`, field read, `setmetatable`, `remove_call_outs` raise; a second `destruct` returns false), `remove` runs once, no call_out of a dead or cancelled object is pending or fires, 256 pending per object, a blueprint is one object, `create` runs once and runs again after the blueprint is destructed, and the object cap refuses a clone without leaving a half-made object. Rare outcomes (loop, full, deep, cap, call_out cap, dead use) are fixed scenarios in `TestObjectModelRareCases`, which also checks a tally. |
| `ObjectPersistLaw` | A test lib that follows the contract's persistence rules (a container is one document built from live contents; a room is not saved before its restore finished; a failed restore never overwrites stored data; an item whose uid is live is skipped). Random spawn, move (rooms and nested bags), bump, destroy, save, load, restart of the runtime on the same store, a damaged stored document, and `save_object` of a value that holds an object. Checked: the live contents of a loaded room equal the model, the stored document equals the model's last save of that room (and the damaged one is untouched), a room that did not load is neither changed nor saved, a restart then load rebuilds exactly the saved contents in order with the same state, a copy left in a second saved room after a move (the crash window) is made once, and `save_object` refuses an object and writes nothing. Fixed scenario in `TestObjectPersistRareCases`. |
| `ObjectProtectionLaw` | The real `lib/lode/master.lua` (through `game/master`) in the real runtime, with a builder file (`domains/evil.lua`) run from the lib's own config reads at random moments (connects, time passing). The builder never saves, restores or lists a key under `world/`, `player/`, `bug/` or `state/` (a listing is refused when its prefix could match one), never clones or `get_object`s a protected program (`lode/std/player`, `lode/daemons/world`, `lode/daemons/accounts`, `lode/daemons/bugs`, `lode/daemons/login`), never destructs the world service, which is still alive afterwards; its own open key and program still work. |
| `BoxLaw` | (in `driver/internal/vm/luart`) The real `lode/util/box.lua` with random text (wide characters, `{{`, over-long words, blank lines), title, style, width and border colour, valid and invalid. Every line is as wide as the box (only a word wider than the inner width may overflow); the corner matches the style; a colour or gradient never changes the shape; a bad colour gives no tag; a gradient starts on its first stop and ends on its last; no tag shows as text on a colour client; a client with no UTF-8 and no colour gets ASCII only; a screen reader hears the title and then the words of the text, with no border. |
| `EmojiRenderLaw` | (in `driver/internal/render`, pure, no Lua) Random pieces (words, known, unknown and malformed `{emoji:NAME}` tags, `{{`, `{visual}` and `{reader}` blocks, colour tags, raw glyphs with joiners, skin tones, flags and selectors, invalid UTF-8, ESC and other control bytes, bare joiners) rendered under any mix of UTF-8, reader, `NoEmoji` and colour level. The pieces whose output is known, rendered alone, equal a model of `output.md` exactly (SGR removed). Always: a client without UTF-8 gets pure ASCII, a UTF-8 client valid UTF-8, a reader gets no table emoji for a tag, at most 10 tags are drawn, an unknown name is `:NAME:`, `NoEmoji` gives the 2-character stand-in, no colour leaks (every escape is an SGR and the last is the reset), output is at most 4 bytes per input byte plus a constant, and no data is lost: an ASCII sentinel after any input, also right after it, is still the end of the output (a real bug of this kind was found: invalid bytes plus U+FE0F swallowed later text). |
| `EmojiExpandLaw` | (in `driver/internal/vm/luart`) The real `lode/util/emoji.lua` with hostile player text (markup, braces, colons, times, upper case, a space inside a name, digit-first and 25-character names, side-by-side shortcodes, invalid UTF-8, bidi and zero-width characters). The result equals an independent Go model (escape, then a letter-first `:name:` of at most 24 characters becomes `{emoji:name}`); every `{` in it is half of `{{` or starts a valid `{emoji:name}`, so a player can never write another tag, and a colour or reader client sees no colour from it. |
| `EmojiWidthLaw` | (in `driver/internal/vm/luart`) The real `lode/util/text.lua` and `box.lua` with random text of ASCII, known tags, raw glyphs (skin tone, joiner, flag, selector) and spacing of several widths. `Text.width_of` equals the columns of the rendered text (a Go count that does not look at the lib); every row of `Box.draw` is exactly the box width for a UTF-8 client (several styles, widths and titles) and as many characters for an ASCII client; every row of `Text.wrap_for` is at most the window width. The accepted exceptions are kept out of the generator and listed in the law's comment: more than 10 tags in a call, unknown names, a bare U+2B50, U+2705, U+274C or U+2753, a bare U+2640 or U+2642 after a joiner. |
| `EmojiClientLaw` | (in `driver/internal/loop`, real `Run`, real Lua runtime, fake clients) The shipped chat path of `lode/master.lua` through a test master that only skips the login. Three clients connect with different terminals and change them over time (terminal events, good and bad `/set utf8`, `reader`, `emoji` and `colour`), and chat lines with shortcodes, hostile markup and more than 10 shortcodes. Every client gets exactly `render.Render` of the model's markup (an independent Go model of the expansion) under its own current profile, the sender too; `get_option` and the `/set` list agree with the model; a typed `{red}` or `{reader}` is shown as text and no chat line carries colour. The real renderer is the oracle, so this law checks the lib and the loop, not the emoji table (the render law does). It found a data race in `Run` (a load started while the lib boots read `g.ctx` while `Run` replaced it), fixed in `loop.go` and covered by `TestLoadDuringBoot`. |
| `RolesLaw` | The real accounts lib with a fixed cast (the first account is site owner, the rest players) and random `/promote` by any character, of any character (or one that does not exist), with the role spelt several ways or wrongly. Only an admin or a site owner changes a role, never their own; the stored roles equal the model after every step; each accepted change is audited once, and setting the role someone already has is not. |
| `ArgsLaw` | (in `driver/internal/vm/luart`) The real `lode/util/args.lua` with a "cast" syntax (first = spell, `at` = target, `with` = extra, spell needed) on random lines: parts of 0 to 3 words, the markers in either order, in any case, with extra spaces, sometimes a marker twice. The result equals an independent Go model of `doc/lib/commands.md`: the parts joined by single spaces, or the first error in reading order (usage, nothing after a marker, marker twice). Lines of 40 words parse and 41 are refused, and random junk never raises and never gives an empty part. |
| `CommandRoleLaw` | (in `driver/internal/vm/luart`) The real `lode/cmds/cmd.lua` and `command.lua` with the six shipped roles and a folder of test commands for each (a verb with an alias, a slash verb, two that a permission also grants). A random role types a verb, alias or slash verb in any case with spaces around, or a word that is no command. A role runs its own folder and every one below, and any command whose permission it holds; a plain word above it is chat (`false`, no output), a slash verb above it is refused; the command is told the lower-case verb and the trimmed rest. |
| `PrefsLaw` | The real `lode/util/prefs.lua` and `prefstore.lua` through `/pref` and a reconnect, against a model of one player's saved options. A bad value (or an unknown name or field) changes nothing; a good one is what `/pref <name>` then shows; setting a format turns the prompt on; a reset returns the game default; option names are not case-sensitive; every value survives leaving and coming back. |
| `ColourLaw` | (in `driver/internal/vm/luart`) The real `lode/util/colour.lua` on random colour texts (ANSI and bright names, xterm names in any case with `_` or `-`, `c0` to `c255`, bare numbers, hex, `bold`, `none`, leading zeros, out-of-range numbers, junk, 0 to 10 words, odd spacing). A text is accepted exactly when the documented grammar says so (an optional leading `bold`, then 1 to 8 colours, or `none`/`default` alone); an accepted one gives the tag the grammar names and a `#rrggbb` form for every stop; a refusal is the one fixed sentence and never echoes the input; and the markup draws on every colour level with no tag left in the text. |
| `ThemeLaw` | The real `lode/util/theme.lua` in the real accounts world (alice is driven, bob is a bystander). Random `/colour <role> <value>` with valid, gradient, `none` and bad values, `/colour reset`, presets (case, `none`, `reset`, unknown) and a relog, against a model of alice's saved colours. A bad value changes nothing and gets its fixed refusal (a gradient on any role but `box_border` is refused); a good one is what `/colour <role>` then shows, with the right source (yours, preset or default: her own value beats the preset, `none` means the role default and skips the preset); it survives a relog; bob never changes; `/pref` never lists a colour option. |
| `ThemeCopyLaw` | The real theme code and accounts service with two accounts of two characters each, all playing. Random role and preset changes, `/colour reset`, relogs and `/colour copy` from any name (own, sibling, other account, wrong case, unknown). A copy makes the target's colours equal the source's exactly when both are on one account, they differ and the source has something to copy; otherwise nothing changes. Copying never writes the source's saved document, nor that of any character but the target. |
| `MenuLaw` | The real `lode/util/modal.lua` and `menu.lua` with two players and random `/pick` and `/nest` menus and answers (number, key, prefix, ambiguous prefix, `q`, `?`, empty, a command). While a question is open the next line is its answer and never a command; replies match a model of each player's stack; one player's menu never reaches the other; enough cancels always free a player. |
| `HelpLaw` | The real `lode/util/help.lua` for each shipped role and random topics (shipped, junk, traversal, markup). Builder and driver topics are readable only by roles that can build, player topics by everyone, and junk never fails or echoes a tag unescaped. |
| `CoversParseLaw` | (in `driver/internal/vm/luart`) The real `lode/util/covers.lua` (`parse_covers` and `parse_counts`) on random lists (clean, hostile and plain entries, layers and kinds inside and outside the slot vocabulary, counts `*0` to `*17`, `*all`, `?`, leading zeros, UTF-8, over-long entries, more than 8 or 32 entries) against an independent Go parser. Both accept or both reject; accepted lists give the same kind, layer, count, `all` and optional fields; every rejection names the list and the index of the bad entry. |
| `SpeciesLaw` | (in `driver/internal/vm/luart`) The real `lode/util/species.lua` on random species (names, inline tables, a catalogue of game species files: chains to and past the base depth of 4, cycles, a lode/game name clash, negative counts, bodies at the 64-slot cap, tag floods, deep or large `game` tables, broken source) against a Go model. Same error or same body, tags and `game` table; the `game` table is a deep copy that never shares a table with the input or the file, and is not inherited through `base`. |
| `WearLaw` | The real `lode/std/wearer.lua`, `living.lua` and `hooks.lua` in the real runtime (one wearer, a second creature, a room, 20 items of 10 kinds of cover, 5 bodies including none and 27 slots) against a model of slot occupancy. Random wear, unwear, move to the pack, the floor or another creature, species change, `refresh_body`, `can_wear`, `on_wear`, `can_remove` and `on_remove` hooks (refuse, give a reason, raise, change the list they were given, never return), forged `worn` fields (also read by the next wear, unwear or move), and destruct. The result of each call, the slots each item holds (first free slot, layers, `*all`, optional parts), what a refused call leaves behind, and the hook counters equal the model. |
| `WornPersistLaw` | The real world service, player file and wearer in the accounts-less test world (each run starts a world). Random give, wear, remove, drop, take, plant, species change and relog, where a relog first damages the stored record (species file gone or broken, species edited, bad `w`, a node for a non-persistent item, `w` on a floor node, slots copied from another node). `w` is stored only for items held by a living thing; a bad or stale claim is dropped on login; a species that does not resolve keeps the record byte for byte and the session is not saved; floor documents never hold `w`. |
| `CalendarModelLaw` | (in `driver/internal/vm/luart`) The real `lode/util/calendar.lua` on random calendars (odd months and days, a random leap rule, eras, seasons, dayparts, moons, no week) and both shipped ones. `fields()` and `seconds()` equal a naive Go model that loops over years (the Gregorian one also equals Go's `time` package out to 2^52 seconds). Every bad argument (a bad second, a bad date part, not a table) gets the exact message of the doc and never raises. |
| `CalendarRoundTripLaw` | Fields then seconds is the identity for random seconds and for the far end (2^52 and just under it) of random calendars and both shipped ones, seconds then fields gives the date back, and a second or a date past 2^52 is refused, never counted. |
| `CalendarConfigLaw` | `Calendar.check` on specs built from a valid random calendar and then left valid, set to each limit, or broken in one or two places (every cap, name rule, ascending rule, leap rule, shape, unknown key, `base`, `add` and `remove`). A valid or at-the-limit spec is accepted and behaves as the model says. A broken one is refused with a message that starts with the field's path. Both sides of every numeric limit, name length and list cap are tried. A hook is accepted only from `game/`. `cal:extras` keeps exactly the listed short string values, counts what it drops and what fails, and never changes the caller's fields. `check` stays silent in the metrics. |
| `CalendarMergeLaw` | (real files on disk, one runtime per run, metrics counted) `Config.get("calendar")` equals the shipped defaults with `game/config/calendar.lua` laid over key by key, and a file that is missing, empty, a non-table, unparsable, raising or loading a missing file is the defaults or an error as documented. `Calendar.load` of game calendars composed over shipped ones and over each other (chains to 4, replaced keys, `add`, `remove`) equals the model of the same edits at random seconds and dates. Unknown base, a loop, a chain of 5, a bad file, a bad name and a game file named like a shipped one are each refused and counted once in `time_config_errors{calendar}`, and the shipped name works again when the file is removed. A month removed and added back under the same name goes to the end. The `fields` hook of a file: a game file's hook runs and a game file based on it inherits it, a hook that raises counts one failure and adds nothing, and a hook in a file under `lode/` (or in a game file based on one) is refused and counted. |
| `ClockLaw` | (in `driver/internal/vm/luart`, `time_law_test.go`) The real `lode/daemons/time.lua` (four clocks: rates 1, 10000, 0.001 and 2, offsets, two calendars) against a plain Go model written from the contract. Random advance, a wall clock that steps back, `set` (valid, below zero after the offset, above 2^52, fractional, not a number), `pause`, `resume`, unknown clock names, a config edit through `update()` and `Time:reload()` (rate, offset, origin, calendar, an unknown field, a clock dropped or added, bad values), the calendar fields of a clock, values on the edge of each field (rate, origin, offset at their limits), `accuracy_max` against swapped accuracy levels, the `default` clock and the `worlds` map (also a file the clock loader must refuse whole). What a caller sees (`now` of each clock and of the default, `status` with rate and ceiling, `world_clock`), the saved document, the gauges, `time_changes` and the counters `time_reloads`, `time_rebases`, `time_saves` and `time_state_loads` equal the model after every step; a running clock never goes back unless something moved it; a rate change never rewrites the past. |
| `TimeServiceLaw` | (same file, real master, real store host, fake clock) The same model plus the store: restarts across downtime, a saved document that is missing, not a table, newer, without a clock list, with too many records (also one that grew past 64 with our own clocks and so cannot be read again) or with a bad record, a read that arrives late, answers an error or raises, a save that raises (kept and retried by the pump every 10 s) or fails later (`save_failed`), the retry of a read at 30 s, 60 s ... 300 s, and a builder file trying `restore_object`, `save_object`, `list_objects` and `clone_object` on the clocks. While loading or held, changes are refused and nothing is written; a document that could not be read is never overwritten (byte for byte); a bad record is replaced and the others kept; a lost write is retried until it lands. |
| `AreaFileLaw` | (in `driver/internal/vm/luart`, `area_law_test.go`) `Area.of` on random `area.lua` files (good, boundary and hostile fields, bad directory names), written, removed and `update()`d at random, against a model of the per-directory cache (a file that runs is cached, `update` of a missing or raising file keeps the old one), the `time_area_loads` and `time_config_errors{area}` counts, the 64-text log memory, the `game` copy, every path shape, and `Area.resolve_clock` with known, unknown and hostile (control bytes, 300 characters, a number) room clocks. A `flood` action asks for up to 70 distinct unknown names to reach the 64-text cap; no log line holds a control byte. |
| `ClockBindingLaw` | (same file, real master, real `Input`, three clients, real store) Players move between rooms of four areas while area files and the clock registry change under them and players log out and in. A living in the void or in an item gets the default area and the registry's default clock. Each player's clock and area name, the screen of the mover and of the others, the fallback count and the one log line per unknown name equal a model of the four-step lookup (room, area, world, default). |
| `AccuracyLaw` | (in `driver/internal/vm/luart`, `accuracy_law_test.go`) The real `lode/util/timefmt.lua` against a Go model of the format grammar. A calendar config (valid and hostile level lists, valid and hostile sentences) is written and read back: a bad list gives the shipped levels, each bad sentence its own shipped one, with the reasons counted. `effective` gives the less exact of a pref and a ceiling, a ceiling that is not a level fails closed, a pref that is not one counts as the first, and each fallback is counted. Random formats are accepted or refused with the model's exact reason (padding, lone and bad braces, unknown fields, control characters, length). `render` of random valid formats with hostile words, missing moons and extras escapes every value and says nothing when every token is empty. |
| `TimeVerbLaw` | (same package, `time_verb_law_test.go`; real master, real `Input`, real prefs store, three clients, a moving fake wall clock, Go's `time` package as the calendar) Players move among six rooms whose clock comes from the room, the area, a world or the site default, set `time` and `accuracy` prefs (valid, wrong case, junk, reset), type `time`, `date` and lines that only start like them (chat for everyone), turn reader mode on and off, log out and in, and one clock stops answering. Each client is sent exactly the model's sentence (the less exact of pref and ceiling, `home` and `off` honoured, empty levels and failing clocks with their own text), bystanders are sent nothing, a daypart ceiling never shows a clock time, and the `time_queries` counters match. |
| `TimeVerbGameLaw` | (same file) The same with a game's own levels and sentences, and a ceiling that is one of them. |
| `TimeVerbFallbackLaw` | (same file) The same with a game file whose levels and sentences are bad: the shipped ones serve and the verbs and prefs still work. |
| `TimeCommandParseLaw` | (in `driver/internal/vm/luart`, `time_staff_law_test.go`; one site owner on the real `Input`, a fake wall clock) `/time set`, `pause` and `resume` against a Go model of the clocks (Go's `time` package for the standard calendar, a plain 12 by 30 loop for the simple one, a rate-24 clock, and the always-present `main`). Date pieces at their boundaries (leap days, the epoch, the 2^52 second limit, digit counts, month names in any case), hostile strings (markup, ESC, very long, odd clock names) and random fragments. Each line gets the answer of its class (done, wrong shape, no such month, wrong time shape, a part out of range, beyond what a clock can count, no such clock, already paused, not paused, usage), one line, markup escaped, never a Lua error. A bad line changes no clock, no saved record, no save, no audit line; the metrics, the saved document and the date of every clock equal the model after each step, including after a wall clock jump that pins a clock at 2^52. A bare `/time` equals the model's text. |
| `TimeStaffLaw`, `TimeStaffCustomLaw` | (same file; real accounts and master, six or five characters on the real `Input`, a room on the earth clock and a room on the far clock) One character per role of the shipped table, then one per role of a game's own table (a role with `build` only, one with `build` and `time.set`, one with neither). Random `/time`, `set`, `pause`, `resume`, junk subcommands, the player verbs `time` and `date` in each room, walks, wall clock jumps, `/promote` (or a stored role edit where the game has no admin folder) and full server restarts on the same store. Without `build` the answer is "You may not do that." and nothing else happens; with `build` but without `time.set` it is the same plus one refusal log line and `time_changes{denied}`; with both the model's answer. Nobody else is sent anything. Every step compares the saved clock document, the metrics, the audit lines and what a character sees from `time` and `date` with the model, so a staff change is seen by players and survives a restart. |
| `TimeEventLaw` | (in `driver/internal/vm/luart`, `time_events_law_test.go`; the real Time daemon, a fake wall clock, four clocks on two calendars) Boundary events against a model that counts boundaries from the clock arithmetic (Go's `time` for the standard calendar) and replays every tick. `on` and `off` with good and hostile arguments, six subscribers (plain, raising, one that scribbles on its fields), destructed and revived ones, events switched off and on in the config, `reload`, and `set`, `pause` and `resume` with jumps both ways. Each boundary kind fires once per tick with `skipped = n - 1`; a jump back sends nothing and moves the index; a raising subscriber does not stop the others and counts `time_hook_failures{event}`; a destructed one is pruned; the subscribers, the gauge and the refusal counters match; and after a call that arms the timer, 61 s of wall time always gives a tick. |
| `TimeEventClockLaw` | (same file; real accounts and master, a staff client and a player on the real `Input`) The same events with the clocks changed the way staff change them: `/time set`, `pause` and `resume` typed by the boss (the player is refused), `/time` showing the events flag, the subscriber count and each clock running or paused, rate edits and clocks dropped or brought back with `update` and `reload`, and restarts across downtime that drop the subscribers. |
| `TimeFeatureLaw` | (in `driver/internal/vm/luart`, `time_feature_law_test.go`; the end-to-end law of the calendar feature, built on `TimeStaffLaw`'s model and cast) One character per shipped role on the real accounts, master, `Input` and store; two clocks on two calendars (the far one, in the `outer` world, with a ceiling of `minute`); two areas. Random `/time`, `set`, `pause`, `resume`, promotions, walks, wall clock jumps and full restarts as in `TimeStaffLaw`, plus the `time` and `accuracy` prefs (valid, wrong case, junk) and the verbs `time` and `date`. A character sees exactly the sentence the model gives for the room's clock (or the home clock), the pref and the ceiling: never finer than the ceiling, nothing under `off`, and a staff change or a pref survives a restart. Roles, the saved clocks, the metrics and the audit lines are checked after every step as in `TimeStaffLaw`. The coarser levels depend on the calendar and belong to `TimeVerbLaw`. |
| `TestObjectModelE2E` (not a law) | Real lib, real runtime, fake clock, in-memory store: a player drops a persistent item in a room, the floor is saved only after the debounce, the runtime restarts on the same store, the player logs back into the room she left, the floor is rebuilt from its document, and the item is on the floor once. |

The client laws live in `driver/internal/loop/client_law_test.go`, because they
need the loop's private state. They use `server.NewConn` and `Conn.Take`, which
make a connection with no socket.

The object laws were checked the same way (each failed with a short sequence, the code restored with a byte-for-byte comparison): the loop check removed (`move 1 -> 1` accepted), teardown not removing call_outs (flood, destruct), teardown not spilling contents, the full check off by one (only the fixed scenario reaches it, the random law does not), a new arrival put first in an inventory, `save_object` accepting an object, the hook caller forged as `master.lua`, and the hooks' answers ignored (the builder saved and restored `world/` keys). The e2e test failed when arrays stopped being encoded, and when moves stopped relinking.

Notes on the object laws. The contract does not say whether the master and services count against `-max-objects`, so the model allows a refusal one object early. It also does not define "depth" exactly: the laws read it as the number of containers above an object, so a chain of 17 objects is allowed and 18 is not. `all_inventory` is capped at `max-contents` while destruct spill is not, so the model never destructs into a state above the cap. The e2e test is the only one that boots the real world service; the other two object laws use their own small libs, so they test the driver's mechanism and the contract's rules, not `lode/daemons/world`.

The emoji laws were checked the same way (each failed with a short sequence,
the code restored byte for byte): the cap of 10 dropped, unknown names drawn as
nothing, a non-UTF-8 client sent a raw rune, the reader word swapped for the
stand-in, `NoEmoji` ignored, the old `emojiRun` that returned the length of the
decoded runes (it fails only with the sentinel placed right after the input),
`Emoji.expand` without `escape`, without the letter-first rule and without the
24-character limit, `Text.width_of` counting a tag as 1 and not joining glyphs
at a joiner or selector, and `/set emoji` or `get_option` reversed.
The client law cannot see the cap or the table, as it uses the renderer as its
oracle.

The slots laws were checked the same way (each failed with a short sequence,
the code restored byte for byte). `CoversParseLaw`: a count of 17 allowed,
`*all` with a number, a kind that ends in a digit, `?` allowed in counts,
`kind@layer` twice allowed, 9 parts allowed, the error without the index.
`SpeciesLaw`: a remove below zero allowed, tag removal ignored, a base depth of
5 and of 3, the `game` table shared and not copied, the lode/game clash
allowed, the slot cap at 63 and 65, the tag cap at 17, the game table
inherited through `base`, the game entry cap at 63 and 65, empty kinds not
dropped. `WearLaw`: the last free slot taken, a partial wear left after a
refusal, the layer rule of `can_remove` removed, `release` not refusing a worn
item, `refresh_body` and `set_species` not clearing, a hook given the live
list, a duplicate claim not found, `*all` taking what is free, a raising
`can_wear` allowing, `can_remove` not asked, `on_remove` not told, and no scan
before wear, unwear or release. `WornPersistLaw`: `w` written for floor items,
a floor node's `w` trusted, the species not saved, restored or kept by
`set_species`, `w` not saved for a player, no refresh after the unpack, and
`no_save` not set when a species does not resolve. Two changes survive and are
equivalent: `w` read without the shape check (the next scan clears it) and the
species restored after the unpack (the refresh follows it). `WearLaw` found a
real bug on its first run: an optional part the body cannot hold (`arm?` on a
body with no arms) made every scan clear the item's `worn` field, so the item
was worn for one call only. `Wearer.assign` now skips such parts as the
planner does. `Object:move` clearing `worn` lives in `lode/std/object.lua`
and was not mutated.

The calendar laws were checked the same way (each failed with a short
sequence, the code restored byte for byte). `CalendarModelLaw`: the third leap
term dropped, the epoch leap count not subtracted, the moon shift ignored, the
last second allowed to be 2^52 + 1, a day limit one too high, the season wrap
dropped, the era year off by one, minutes divided by the wrong unit.
`CalendarRoundTripLaw`: a date counted from day 0, the last second one too
high, the overflow limit doubled. `CalendarConfigLaw`: the `except`, `unless`,
day, epoch year, moon period and epoch weekday limits moved by one, the leap
extra compared with `>=`, the name limit at 25, the hook allowed outside
`game/`, unlisted names kept from a hook, the hook given the live fields, the
hook failure counter removed, the built-in field check removed.
`CalendarMergeLaw`: the override applied under the defaults, every Config error
swallowed as "no overrides", a missing file inside the config taken for no
file, the shipped-name check removed, the loop check removed, the chain limit
at 5, `remove` ignored, and the error counter removed. Equivalent changes that
survive: the hour taken modulo the day length (it never exceeds it), a shorter
minimum year in the year search (only a wider search), and a leap least common
multiple of exactly 10^9 (no numbers up to 100000 reach it).
A second review added: the era boundary years (first second of an era and the
second before it), a month replaced in one file by `remove` then `add`, and the
hook of calendar files. Its mutations were all caught: the era start compared
with `<`, the era year off by one, the open era year, the daypart and season
boundaries, the daypart wrap, the moon shift, the third leap term when absent,
the hook limit at 65 bytes, the month, moon and day limits, `add` applied before
`remove`, the hook check made only for the first file, the hook not inherited,
a `false` override dropped by `Config.get`, and the chain limit moved by one.
`TestCalendarLogMemoryCap` covers the 64-text log memory.

`AreaFileLaw` and `ClockBindingLaw` were checked by breaking
`lode/std/area.lua`, `room.lua` and `living.lua` (each failed with a short
sequence, the file restored and compared byte for byte): the directory length
cap off by one, the log-once memory removed, a broken file counted as `default`,
`game()` returning the stored table, the fallback count removed, the world step
skipped, the room's own clock not passed, the area step skipped, an unknown
clock name returned instead of skipped (no log), `Living:clock` ignoring the
room, and a broken file counted as `ok`.

`AccuracyLaw`, `TimeVerbLaw`, `TimeVerbGameLaw` and `TimeVerbFallbackLaw` were
checked by breaking `lode/util/timefmt.lua`, `lode/cmds/players/time.lua` and
`date.lua`, and the pref default in `master.lua` (each failed, the file
restored and compared byte for byte): `effective` taking the finer level, a
ceiling that is not a level failing open, the fallback not counted for a
ceiling, `escape` removed from a rendered value, the all-empty check removed,
padding `:07` to `:09` accepted, the format length cap off by one, an empty
sentence accepted, 17 levels allowed, bad levels returned instead of the
shipped ones, a bad sentence kept instead of its shipped one, `home` ignored,
the ceiling ignored, an empty level counted as a query, `off` showing the wrong
sentence, `time flies` taken as the verb, `date` showing the time, the default
accuracy moved to the last level, a failing clock not counted as `error`, and
`home` changing the sentence. Sequences of 1 to 3 steps for the verb laws.
A second review added the `validate_name` action (token name length edges),
a `needs_extra` check on every validate, and the plain tests
`TestTimeVerbExtrasAndMoons` (a moon and a `fields` hook through the verbs) and
`TestTimeVerbPrefSurvivesLevelChange`. It then broke: the moon name cap off by
one (29 to 30), the extra name cap off by one, `needs_extra` always false, the
verb never asking for extras or always asking, the ceiling read from the
default clock, the `date` query counted as `time`, a pref that is not a level
counting as the last, a ceiling that is not a level not counted, and an empty
level counted as an `error`. All failed.

`ClockLaw` and `TimeServiceLaw` were checked by breaking `time.lua` (and one
line of `master.lua`): `floor` made `ceil`, the anchor not moved by a re-base (a
pause lost the time), the offset ignored by `set`, the "already paused" check
removed, the wall clock not held at the anchor, the lower clamp removed, the
unknown-clock refusal not counted, writes allowed while held, the retry delay
times 4, no pump after a failed save, a newer document accepted, no re-base on a
rate change, a replaced document left in `degraded`, `save_failed` not marking
the state unsaved, changes allowed while loading, a bad record kept, and the
`time/` prefix removed from the protected keys. All failed with sequences of 1
to 4 steps. Survivors: a `replaced` document not forcing a save (equivalent, a
new record always does) and dropping bad records of clocks that are not in
config (no sequence reached it). A second pass broke the limits (origin,
offset and rate bounds, 64 records), the order of re-base and rate, the default
clock, the world map and four counters; all failed. Survivors: a retry delay
not reset after a good read (equivalent: a failed read cannot follow a good one
in the same daemon) and the status fields that always equal the clock's. Known
and left out of the "never goes back"
check: above 2^51 seconds a re-base clamps the anchor before the offset is
added, so a clock with a negative offset can fall by that offset (a date 140
million years away).

`TimeCommandParseLaw`, `TimeStaffLaw` and `TimeStaffCustomLaw` were checked by
breaking `staff_time.lua`, `time.lua` and `calendar.lua` (each restored and
compared byte for byte): the year digit cap 16 to 17, the month name looked up
without lower-casing, `escape` removed from the month message, the 2^52 limit
doubled, `set` not moving the real anchor, `pause` without a re-base, the
refusal not counted, the upper clamp of a game second removed, the audit line
renamed, the hour digit cap 9 to 10, the `build` check removed, `time.set`
checked as `build`, the denied log line renamed, `resume` not moving the
anchor, the change counter removed, the clock name lower-cased before the
lookup, and no save after `pause`. All failed with sequences of 1 to 3 steps.
The laws send hostile bytes but not `\v` or non-ASCII blanks (the Lua `%s`
and Go `\s` differ there). They do not make saves fail (`TimeServiceLaw` does).

`TimeEventLaw` and `TimeEventClockLaw` were checked by breaking `time.lua`
(restored and compared byte for byte): `skipped` off by one, `>` changed to
`>=`, a raising subscriber no longer isolated by `hooks.notify`, the fields not
copied for each subscriber, the destructed not pruned, the events-off refusal
removed, the timer cap 60 s to 600 s, `reload` and `change` not setting the
timer, the subscriber gauge not updated, the subscribers of a dropped clock
kept, the season wrap before the first season, the hour boundary taken from
the day length, and the re-base on a rate change removed. Every one failed
with 1 to 4 steps in one or both laws (the backward-jump case is rare:
only `TimeEventLaw` found it, after many runs). The tick is seen through a
hook on `Time.tick`
that copies the stale-timer guard, so a mutation of that guard alone changes
only how events are split between ticks and is not caught; the timer tests
cover it. The 1000-subscriber limit is left to `TestTimeEventLimit`.

A second review added the `time_changes` and `time_reloads` counters to the
model, and the `jump_cycle` and `resub_cycle` actions in both laws. They
caught: a kept baseline that a second subscriber resets (`on` moving it), a
stale baseline after a kind is emptied, `set` refusing second 0, the count
of `time_changes` labelled wrongly, a lost `time_reloads` count, `~=` for
`>` in the send test, no subscriber recount after a tick, the status
`events` flag always true, `off` count tested before the object check, and
a day boundary taken from the hour length. A timer armed for a paused clock
is not caught by the laws (an extra tick changes nothing a subscriber sees); only
`TestTimeEventPauseAndResume` finds it.

A third review added the `set_edge` action to `ClockLaw` and
`TimeServiceLaw` (the first and last game second a clock can hold, and one
outside each, through the clock's offset) and a leak check to the event laws
(a subscriber must never see what an earlier one wrote into its copy of the
fields, moon table included). Mutations caught: `set` refusing the last second
(`>=` for `>`) or the first (`<=` for `<`), a moon table shared between
subscribers, fields not copied, the season wrap `<=`, `skipped > 1` for the
metric, `~=` for `>` in the send test, the calendar change resetting the
anchor, a new clock starting at 0, the clamp above 2^52 removed, `resume` not
moving the anchor, and in the format, area and calendar code a level name
limit of 25, padding `:07`, `}}` not read, a repeated level name allowed, `date`
formats not checked, the text limit, the default padding, a literal-only
format shown as empty, an unknown text key not reported, the ceiling one level
too fine, the hour and minute limits of `seconds`, the hook value limit, the
dropped-field count, the season and weekday arithmetic, the world step before
the area step, the area load count on every lookup, the 64-text log cap, and
the `game` copy made shallow. Survivors, all equivalent: `floor` for `ceil`
in the timer delay and a 2 s minimum timer (the next tick sees the boundary
within a second), the subscriber count going below 0 (a tick recounts it), the
retry delay not reset after a good read, and `escape` on a clock name in
`/time` (a clock name is a plain word).

`TimeFeatureLaw` was checked by breaking `lode/cmds/players/time.lua` (restored
and compared byte for byte): the ceiling ignored (an exact time on the far
clock, seen in 1 step), `home` treated as `local`, and `off` ignored. Each
failed with 2 to 4 steps. Three more: the pref ignored (always `exact`), the
`off` sentence replaced by `no_time`, and the pref error list joined with `;`
(1 to 2 steps each). The model's `ceil` field is also compared against the
`/time` overview, so a ceiling that is not shown is caught.

Each law was checked by breaking the code on purpose: dropping the parser state
between reads, removing `escape` from the lib, letting negotiation override a
player's `/set colour`, and matching GMCP packages without their parents. Each
failed with a short sequence.

Not a law, but covered by plain tests with real sockets (`server/slow_test.go`,
`loop/slow_test.go`; the 10 s ones skip under `-short`): the 10 s write deadline,
the goroutines of a stalled client ending, a client whose queue fills being
dropped with one `Disconnect` while another client is still served, `Kick`
text flushed to a slow reader, shutdown with a stalled client, and the 250 ms
negotiation hold. Not covered: a client that reads just fast enough to keep each
write under the deadline (see networking.md). The laws for accounts do not model `multiplay = "any"`, a reset landing in the middle of
another client's login, or real argon2 cost; the luart tests cover some of these.

### EncounterLaw (the encounter clock)

`driver/internal/vm/luart/encounter_law_test.go` runs two encounters
(`lode/std/encounter.lua`) on one clock with six fighters, against a Go model
written from `doc/prd/tactical-combat.md` (U3: R18 to R33, R55, R60 to R62,
R80 to R88, R97 and R98; R65, a U8 rule, shapes the words of the three
presence lines), not from the Lua. The model comments say which rules come
from the PRD. The actions are start in any mode, add, remove, choose (and let the round
come), melee, paces (also ones that are not a positive number), destroy,
respawn, finish with and without a reason, game numbers (calm, cap, lengths, the
default action; a calm of 0, a cap or length of nothing or less), every hook
that raises or answers with the wrong type (length, pace_cap), rules that act on
their own fight (end it, restart it, remove, destroy, take out and put back or
add a fighter, also in the middle of a round) and about 100 tour scenarios for
the edges. A mode
the PRD does not list is modelled as slow and fixed. The arguments the hooks
get (the round number, the joiner, the reason the fight ended) and the words of
every message are compared too, as the lib's own contract: the PRD names none
of them. The mode can be set while a fight runs, a value that is not an object
is offered as a fighter, and only nil counts as no choice (false is an action,
also from `default_action`). A fight can start with the mode `create` gave it,
a "plain" fight runs the std defaults of `in_melee`, `pace`, `act`, `on_round`
and `on_join` (nothing happens), and a fighter with no `tell` method hears
nothing. Each hook that raises must leave one log line that names the hook, the
encounter and the error. `on_pace` must see the new `floor` already set, and
`finish()` with no reason gives `on_end` nil: the PRD is silent, so the law pins
what the lib does (the pins are listed in the law's header).
A `calm_rounds` under 1 counts as 1 (R97, scenario `calm0`), and `finish()` on
a fight that is not running frees its fighters and tells nobody (R98, scenario
`unstarted`). A round that breaks outside the rules (R99) is not in the law: it
cannot raise a hook the clock guards. The unit tests `TestEncounterBrokenRound`
and `TestEncounterTimedOutRound` cover it, and the law proves that the guard
leaves no timer behind in a healthy round.
A player's pace comes from the saved `pace` preference unless the game's
`pace(f)` answers (R28). The law sets it in range, out of range, as garbage
and for an NPC (`set_pace`), changes it in the middle of a round (R62), and
makes it win or lose against the hook. Players have an odd uid, NPCs an even
one. A fighter whose link is dead (`present` answers false) holds position
with the default action, ignores a choice made before, is told to the others
once, drops out after `absent_rounds` missed rounds, and no longer counts
toward the pace floor (R60). The law also covers a fighter that comes back, one
with the highest pace gone, one destroyed, joined, removed or taken out by a
rule while gone, a fight that starts again, two fights, and each of the new
hooks raising. The PRD gives no number for "a few rounds" and no words for the
three lines (R65 asks only for short ones, with no countdown), so the law pins
the lib: 3 rounds, and the words in `doc/lib/encounter.md`. The law's header
lists each rule the PRD leaves open. Only an answer of `false`
from `present` means gone: the law gives nil, 0 and a string for a dead link,
and a link field that is not `true`, and the fighter is there. A rule that
destroys the actor in its own act, or takes a gone actor out with a limit of 0,
must not tell the others that it dropped out.
The law also checks that a hook which ends the fight from inside
(`calm_rounds`, `on_speed`, and `on_pace` while `start()` runs) stops the round,
that a count kept for a destroyed fighter is dropped, that a saved pace written
on an NPC is no pace, and that a builder file cannot clone the daemon.
After every round the whole state must equal the model, the daemon's books
must match, and each running fight must have exactly one timer. In a second
with no round due, only the round numbers and the timers are compared: this
keeps the law short: 256 runs, about 15 s plain and about 2 minutes under
`-race`. Every named coverage key is reached at least three times as often as
its floor, so a floor is not missed by one hit.

It must also die under mutation. `just mutate-encounter` breaks the lib one
small change at a time (the list is in `encounter_mutants_test.go`) and fails
for each change the law lets pass. Run it after you change `encounter.lua`,
`daemons/encounters.lua` or the law. The recipe runs under `scripts/capped`
(4 CPUs, 16G of RAM, one heavy command at a time), as every mutation run must.

### LinkdeadLaw (link dead in a fight)

`driver/internal/vm/luart/linkdead_law_test.go` (PRD S89, R101 and R102) runs
two characters on the real master and accounts. They connect, drop, quit, log
in again and are put in fights, and time goes by, against a model that says
where each one is: offline, live (one connection) or kept (link dead). The
link dead limit is 20 seconds in the law (`linkdead_seconds`, clamped to at
least 10 in the real settings).

After every step: a name has one object and at most one open connection. A
kept character is flagged, is in a fight and is younger than the limit. A live
one is not flagged and holds a session. A kept character that comes back is the
same object and is present in its fight. A drop outside a fight, and any
take-over, keeps nothing. A kept character is let go when its fight ends or
when the limit passes, and the law checks that both ways happen (coverage keys
`reaped_time` and `reaped_fight`).

It must die under mutation too. `just mutate-linkdead` breaks the master and
the settings one small change at a time (the list is in
`linkdead_mutants_test.go`), and the law or the unit tests in
`linkdead_test.go` must fail for each. It is capped like the other mutation
recipe.

### ReportLaw (the round report)

`driver/internal/vm/luart/report_law_test.go` sends random events through
`lode/util/report.lua` (`doc/lib/report.md`): words, priorities, groups, rows,
nearest, events about the listener (as a list or one fighter), round lengths
from half a second to 20, the three `report_length` settings, client widths
from 20 to 120 (and none) and both reader modes. A Go model written from the
PRD (U8: R63 to R66, R71) says what the listener must hear. The law checks that
the words of the text are the model's, in order, so nothing is lost or moved;
that the spoken words never pass the budget, with the header and the tail
counted and the floor of 12 fixed; that the tail count is exact and only
present when something was cut; that no event left out outranks one that was
kept; that under 60 columns each event and the tail begin a line and the
header is a line of its own; and that no line is wider than the client unless
it is one word. Kinds of case make the rare outcomes sure: a report that
adds up to the budget exactly, one with exactly one event cut, ties only, the
listener only, no events, and the listener's event alone in a report of the
floor's size. `arNeedMin` checks that each is reached at least ten times.

It must die under mutation too. `just mutate-encounter` also breaks the report
kit and the clock's report hook one small change at a time (the list,
`repMutants`, is in `encounter_mutants_test.go`), and the law or the unit
tests in `report_test.go` must fail for each. It runs with the same CPU and
memory cap as the other mutation recipe.

## Writing one

- One struct per law, with `Given`, `Actions` and `Check`. Name it `...Law`.
- Keep a model of the expected state in the struct and compare in `Check`.
- Use `gen.Choice` with a function for ids that depend on state, and sort the list.
- Give raw bytes names (see `pieces`), so reports are readable.
- Lua runs cost a setup each; lower `Runs()` for such laws.
- A law needs a coverage check (`arNeedMin`: the behaviours that must be
  reached, with a count) and, for lib code, a mutation proof: break the code on
  purpose and the law must fail. A law that only passes proves little.
- A rare outcome that matters gets a fixed script (an action or a scenario run
  before the law), so no run depends on luck. A test that must also see other
  outcomes wraps the run in `reach`, which runs the law again (at most three
  runs, tallies add up) while an outcome is missing. The test fails only if
  three runs did not reach it.
