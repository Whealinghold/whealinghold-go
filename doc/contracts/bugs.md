# Player bug reports

Status: **built** (`lib/lode/daemons/bugs.lua`, `lib/lode/util/json.lua`): filing, the `/bugs` verbs, notification, persistence, protection, the `lib_error` capture, automatic reports and forwarding. This is the contract the code must meet. Change it
first if the code forces a change. It lives in the lib (`lib/lode/daemons/bugs.lua`). The
driver is unchanged. The operator and wizard guide is `doc/lib/bugs.md`.

## Files

| File | Role |
|---|---|
| `lib/lode/daemons/bugs.lua` | The one trusted service. Owns the `bug/` key family. Loaded like accounts. |
| `lib/lode/util/json.lua` | A small JSON encoder: `encode(value)` returns a string. See "JSON encoder". |
| `lib/lode/defaults/bugs.lua`, `lib/game/config/bugs.lua` | Settings: shipped defaults, and the game's override laid over them. Every key optional, typed defaults (same loader pattern as accounts settings). |
| `lib/lode/master.lua` | Four small edits: `PROTECTED["bug/"] = "lode/daemons/bugs.lua"`; dispatch of `/bug /typo /idea /bugs`; a `lib_error` apply that calls `bugs:on_error`; a call to `bugs:boot()` at start and `bugs:greet(...)` when a character enters. |
| `lib/lode/daemons/accounts.lua` | One new method `Accounts:audit(kind, by, fields)` wrapping the existing `audit/` save. `bugs.lua` may not write `audit/` itself. |
| `lib/lode/defaults/accounts.lua` | New permissions in `roles`: `bug.manage` and `bug.admin`. |

No Go change. `json_encode` is not an efun. The lib encoder is a stopgap that a
future efun can replace.

## Keys

One protected prefix, one owner. `valid_list` already refuses overlapping prefixes
(`""`, `"b"`, `"bug"`, `"bug/r/"`) for every other caller. A test must prove it.

| Key | Value |
|---|---|
| `bug/meta` | `{next, open, notify, fwd}`. See below. |
| `bug/r/<id>` | One report. `<id>` is the integer id zero-padded to 8 digits, so sorted listing equals id order. |

`bug/meta` fields:

| Field | Meaning | Cap |
|---|---|---|
| `next` | Next id to hand out. | |
| `open` | Array of ids with status `open` or `claimed`. | `max_open` |
| `notify` | `{[character_lower] = {id, ...}}`: closed reports whose offline reporter was not told yet. | 20 ids per name, 500 names |
| `fwd` | Array of ids whose forward state is `pending`. | 200 |

Players see the id as a plain number: "report 17". The record is authoritative. The
`meta` sets are indexes. If an index and a record disagree, the record wins, and
boot repairs the index.

## Id allocation

- `next` is held in memory. `file()` does `id = next; next = id + 1` with no yield,
  so no two reports share an id in one process.
- After allocating, the service calls `save_object("bug/r/<id>", rec)` then
  `save_object("bug/meta", meta)`. A restore always sees an earlier save.
- Boot restores `bug/meta` and runs `list_objects("bug/r/")`. It sets
  `next = max(meta.next, highest listed id + 1)`. That closes the crash window
  between the two saves. Ids are never reused.
- The service is **not ready** until `meta`, the listing and every open record have
  arrived. Until then `/bug` says "Bug reports are starting up. Try again in a
  moment." and nothing is allocated. Never guess `next = 1`.
- If a boot call raises (persistence not up) or returns `err`, retry with `call_out`
  every 10 seconds. If the listing says "use a longer prefix" (10000 keys), the
  service goes **degraded**: reads work, filing is refused with "Reports are not
  being accepted right now.", and one log line is written. `max_reports` makes this
  unreachable in normal use.
- If `meta` is missing or corrupt but records exist, rebuild `open` and `next` from
  the listing: restore every key, keep those not closed.

## Record shape

```
id, rev, kind, status, created, updated,
reporter   = {account, name}          -- name: character; auto reports: {name = "system"}
location   = {id, name}
text,                                  -- cleaned player text, cap text_max
errors     = {{fp, file, line, message, count, last}, ...},   -- at most errors_per_report
comments   = {{by, at, text}, ...},    -- at most comments_max
claimed_by,                            -- character name or nil
resolution, resolution_text,           -- set on close
closed_by, closed_at,
notified,                              -- true once the reporter was told (or not needed)
auto,                                  -- true if filed by lib_error
count,                                 -- auto reports: times seen
forward    = {state, tries, next_at}   -- see Forwarding; nil when forwarding is off
purged                                 -- true: tombstone, text and names blanked
```

`rev` is an integer. Every mutation increments it. A record stays under 1 MiB
because every field is capped.

| Field | Values |
|---|---|
| `kind` | `bug`, `typo`, `idea`, `error` and `note` (automatic only) |
| `status` | `open`, `claimed`, `closed` |
| `resolution` | `fixed`, `wontfix`, `duplicate`, `invalid`, `done` |
| `forward.state` | `pending`, `sent`, `failed`, `skipped` |

## Lifecycle

| From | Action | To | Who |
|---|---|---|---|
| (none) | file | `open` | any logged-in character; `error` only by `lib_error` |
| `open` | claim | `claimed` | `bug.manage` |
| `claimed` | claim by another | `claimed` | `bug.manage` with rank >= the claimer's rank ("take over") |
| `claimed` | release | `open` | the claimer, or `bug.manage` with rank >= the claimer's rank |
| `open`, `claimed` | close | `closed` | `bug.manage` |
| `closed` | reopen | `open` | `bug.manage`; clears the resolution, sets `notified = false`, adds a system comment |

Comments are allowed in every status except a purged record. Anything else is
refused with the matching sentence:

| Case | Text |
|---|---|
| No such id, or purged | `There is no report N.` (same text for both, so ids cannot be probed) |
| Already closed | `Report N is already closed.` |
| Already claimed | `Report N is already claimed by NAME.` |
| Not claimed | `Report N is not claimed.` |
| Rank too low | `You may not do that.` (never names a permission) |
| Record changed under the command | `Report N changed. Try again.` |

Every transition is idempotent: a repeated close changes nothing and sends no second
notification. `rank` comes from `role_order` in the accounts config. The claimer's
role is read live from their session while they play. A claimer who is offline counts
at the rank they had when they claimed (`claimed_rank` in the record), because reading
their account would need three asynchronous reads. A record without `claimed_rank`
counts as rank 0.

## Concurrent edits

Persistence replies arrive as separate applies, so state can move between request and
reply.

- Records with status `open` or `claimed` are loaded at boot and held live in
  memory. A mutation changes the memory record first (`rev + 1`), then saves it.
  Two commands in one process cannot lose each other's change.
- A closed record is restored on demand. The service keeps `busy[id]` while a
  restore-modify-save is in flight. A second command on a busy id replies
  "Report N is being updated. Try again."
- Every restore callback carries the `rev` the request saw (the analogue of
  `reset_since` and `lock_since`). If the in-memory copy has a different `rev` when
  the reply arrives, the reply is dropped and the command answers "Report N
  changed. Try again."
- A save that fails (`save_failed(key, reason)`) is logged. The record is marked
  `unsaved` in memory and saved again on the next `pump` tick, at most 5 tries.
  The player was already told it was filed. That is deliberate: do not make a player
  wait for the database.

## Commands

All verbs of one wizard command, plus three player commands. Output is plain
sentences, one fact per line, no tables. See `doc/lib/bugs.md` for examples.

| Command | Who | Effect |
|---|---|---|
| `/bug <text>` `/typo <text>` `/idea <text>` | any character | File a report of that kind. |
| `/bugs` or `/bugs open [page]` | `bug.manage` | List `open` and `claimed` reports, oldest first, `page_size` per page. Memory only, no I/O. |
| `/bugs claimed [page]` | `bug.manage` | Same list, claimed only. |
| `/bugs closed [before <n>]` | `bug.manage` | Closed reports, newest first. Reads from storage; scans at most 100 keys per command. |
| `/bugs show <n>` | `bug.manage` | Every field, then errors, then comments. |
| `/bugs claim <n>` / `release <n>` | `bug.manage` | See lifecycle. |
| `/bugs comment <n> <text>` | `bug.manage` | Add a comment. |
| `/bugs close <n> <resolution> [text]` | `bug.manage` | Close. `resolution` is required and one of the five names. |
| `/bugs reopen <n>` | `bug.manage` | See lifecycle. |
| `/help`, `/bugs help` | none | `Bugs:help(conn)`: one fact per line; lines for `bug.manage` and `bug.admin` appear only for holders. |
| `/bugs forward` | `bug.admin` | Show forwarding counts and the last problem. |
| `/bugs forward retry <n\|all>` | `bug.admin` | Set `failed` (and `skipped`) back to `pending`. |
| `/bugs purge <n>` | `bug.admin` | Tombstone a report (see Privacy). |

A character without the permission gets "You may not do that." for any `/bugs` verb.
`/bugs` with an unknown verb prints one usage line. Player filing needs no permission.

### Filing

1. Not ready or degraded: refuse (texts above).
2. Clean the text (`Bugs.clean`, below). Empty: `Usage: /bug <what went wrong>. Do not put passwords in a report.`
3. Longer than `text_max` after cleaning: refuse, never cut: `That is too long. Keep it under N characters.`
4. Limits (see Limits). Refusal texts are listed there.
5. Locate (see Location hook), attach errors, allocate the id, save, update `meta`.
6. Reply, two lines: `Report 17 filed. Thank you.` then `A wizard will see it. You will be told when it is closed.` If forwarding is on, add `It may also be sent to an outside tracker.`

The reply never echoes the report text.

### Text rules

`Bugs.clean(s, max)` runs on every player string before it is stored (report text,
comment, resolution text):

- Invalid UTF-8: refuse with `That text has characters I can't use.`
- Remove control characters (below 0x20, DEL), including ESC, CR, NUL. A newline or
  tab becomes one space.
- Remove bidi overrides (U+202A to U+202E, U+2066 to U+2069) and zero-width characters
  (U+200B to U+200D, U+FEFF).
- Collapse runs of spaces. Trim.
- Cut-to-fit is done by the caller: `clean` returns the string and the caller compares
  its byte length with the cap.

Stored text is cleaned, not markup-safe. **Every** string a player or the error ring
produced goes through `escape()` just before every `send` to any client: report text,
comment text, resolution text, character names, location names, error messages. The
reporter's own `send` of their text is not needed (it is never echoed).

## Location hook

```lua
Bugs.locate = function(player) return id, name end   -- both strings
```

Default: if `player.location` is a function, return `player:location()`; else return
`"none", "an unknown place"`. Rooms plug in by replacing `Bugs.locate` (or by
defining `Player:location()`). Rules:

- Called under `pcall`. On error or a non-string result use the default.
- Both strings are cleaned and cut to 64 bytes. They are never a connection id, an
  address or a client-supplied string.
- A hook failure never loses a report.
- Until rooms exist every location id is `"none"`. Then "the errors in that room" is
  the errors from the same character in the last 15 minutes (see below).

## Applies used

| Apply | Use |
|---|---|
| `lib_error(file, line, message, conn)` | `bugs:on_error`, wrapped in `pcall`. Never raises. |
| `save_failed(key, reason)` | Log, mark `unsaved`, retry. |
| `valid_save`, `valid_restore`, `valid_list` | `bug/` is in `PROTECTED`. |
| login completion (`Master:enter` or the accounts attach point) | `bugs:greet(name)`. The implementer finds the exact point. |
| `call_out` method names on the service | `pump`, `boot_retry`. Results arrive as methods named `got_meta`, `got_list`, `got_record`, `got_closed`, `posted`. They are looked up by name, so a reload takes effect. |

## Efuns used

`save_object`, `restore_object`, `list_objects`, `call_out`, `send`, `escape`,
`time`, `log`, `digest`, `json_decode` (tests only), `http_request`. No new efun.

## Capturing errors (`lib_error`)

`bugs:on_error(file, line, message, conn)`:

1. If `file == ""` and the message is the driver's fixed text, store the entry as
   fingerprint `withheld` with **no message**. The driver may be hiding a
   `ReadSecret` line, so the lib cannot tell. Do not guess.
2. Otherwise clean the message, cut to `error_msg_max` (256) bytes, and scrub it:
   replace IPv4 and IPv6 addresses, `user@host`, `http(s)://` URLs, `secret=...` and
   `password=...` pairs, and runs of 24 or more hex or base64 characters with
   `[removed]`. This is best effort. The docs say so.
3. Fingerprint: `digest(file .. ":" .. line .. ":" .. normalised)` cut to 16 hex.
   Normalising replaces digit runs with `#`, quoted strings with `"?"` and `0x...`
   addresses with `0x#`.
4. Location: if `conn ~= 0` and a session exists, `Bugs.locate(player)` and the
   character name. Otherwise `nil` and no character.

The **ring** is memory only, lost at restart on purpose. It holds `error_ring` (50)
entries `{fp, file, line, message, count, first, last, loc, char}`. A repeated
fingerprint adds 1 to `count` and sets `last`; it does not add an entry. When the
ring is full the entry with the oldest `last` is evicted.

**Attaching to a player report.** Copy up to `errors_per_report` (5) entries with
`last` in the last 15 minutes, newest first:

- if the reporter's location id is not `"none"`: entries whose `loc.id` equals it;
- else: entries whose `char` equals the reporter's name.

Copy only `{fp, file, line, message, count, last}`. Never a stack, an input line or a
connection id. `char` is not copied.

**Automatic reports.** With `auto_report = true`:

- When a fingerprint has been seen `auto_min_count` times (default 1) and has no
  `open` or `claimed` auto report, file `kind = "error"`, `auto = true`, reporter
  `{name = "system"}`, text `Error in FILE line LINE.`, and the one error entry.
- Remember `fp -> id` in memory. A repeat while that report is open adds 1 to its
  `count`; save at most once a minute per report.
- If that report is closed, a repeat files a new auto report only after
  `auto_reopen_after` (86400) seconds.
- Limits: `auto_rate` reports per `auto_window` seconds for the whole process, and at
  most `auto_max_open` open auto reports. Past a limit only the ring counts. A hostile
  builder file that errors in a loop makes at most `auto_rate` reports a window.
- Auto reports are dropped above `max_open`. No notification is sent for them (no reporter).
- `withheld` fingerprints never file an auto report (no text to act on). They show in
  nowhere except the ring count.

## Notes from lib code (proposed, ADR 0039)

Status: proposed, not built. A system in the lib may tell wizards about a
fault in a game file that is not a Lua error, such as an NPC that was refused
an item. It calls `Bugs.note(file, message)`.

- `file` is the game file the note is about, for example an NPC path. `message`
  is one short sentence with no player text. Both go through the scrub and
  the cut of `on_error`. The fingerprint is `digest(file .. ":0:" ..
  normalised)`, so a repeat adds 1 to `count` and files nothing new.
- The note enters the ring and files an automatic report like an error, with
  `kind = "note"` (automatic only, like `error`), reporter `{name = "system"}`
  and text `Note about FILE.` The one entry carries the message.
- Notes have their own limits so that they never starve real errors:
  `note_rate` per `auto_window` and at most `note_max_open` open note reports
  (defaults 10 and 50). They do not count against `auto_rate` or
  `auto_max_open`. Past a limit only the ring counts.
- `Bugs.note` never raises. It is a function on the daemon, not an apply, and
  it refuses nothing by caller: it carries no player text, so there is nothing
  to forge. `/bugs` lists a note as kind `Note`.

## Reporter notification

On close the service sends the reporter (if the character is online by name):

```
Your report 17 was closed. Resolution: fixed.
Note: <escaped resolution text>        -- only if text was given
```

It names no wizard. Then `notified = true` is saved. If the reporter is offline,
`meta.notify[name_lower]` gets the id (caps above; beyond the cap the oldest id is
dropped and the report stays `notified = false`). `bugs:greet(name)` runs when that
character enters: it restores each listed report, tells the player if it is still
`closed` (a reopened report sends nothing), up to 5 per login, then
`You have N more report updates. They are listed under /bugs.`... only the reporter's
own count is told: `You have N more report updates.` The remaining ids stay in
`notify`. `notified = true` and the `meta` change are saved after the send. Worst
case after a failed save the player hears it twice. Notification never blocks a
close. Reopen sets `notified = false`. Reopen adds a system comment only while the report has room for one, and drops the reporter's empty notify list.

## Forwarding

Off by default. Forwarding is mechanism in the driver (`http_request`) and policy
here. The lib never sees a URL or a token: it names secrets (`doc/driver/http.md`).

- `forward.kind`: `"none"` (default, `http_request` is never called), `"discord"` or
  `"json"`.
- `forward.url_secret` (default `"bug_webhook"`) is the secret that holds the whole
  URL. `forward.auth_secret` (default none) is an optional secret for an
  `Authorization` header, sent as `{secret = ..., prefix = "Bearer "}`. A literal
  `url` or token key in `game/config/bugs.lua` is **rejected at load** with a log line, so
  a token cannot be committed.
- Only creation is forwarded. Close, comment and reopen are not.
- Which reports: `forward.kinds` (default `{"bug", "error"}`).
- A new matching report gets `forward = {state = "pending", tries = 0, next_at = now}`
  and its id goes in `meta.fwd`. The report is saved regardless of what happens to the
  forward.

### Delivery

`pump()` runs by `call_out` every `forward.gap` seconds (default 15) and once at boot.
At most one request is in flight. Each run takes the oldest id in `meta.fwd` whose
`next_at <= time()` and sends it. At boot, `meta.fwd` is the queue: a report that was
in flight at a crash is simply `pending`, so delivery is **at least once**. The payload
carries the id, so a tracker can deduplicate.

`http_request` raising `"outbound http is not configured"` marks forwarding
**disabled for this process**: reports stay `pending`, one log line is written, no
retry loop. `"busy"` backs off like a failure. `/bugs forward` shows the problem.

The callback is `posted(res)` with the id in a table passed to the method name, not a
closure. It looks the report up by id. A reply for a report that is gone, purged or
already `sent` is ignored.

| Response | Result |
|---|---|
| 2xx | `sent`; remove from `meta.fwd`; save both. |
| 429, 5xx, `rate limited`, `busy`, `failed: ...` | `tries + 1`; `next_at = now + max(retry_after, min(3600, 30 * 2^tries))`; `retry-after` is used only if it is a number, capped at 3600. After `forward.tries` (6) the state is `failed`. |
| 3xx (not followed), other 4xx, `denied: ...`, `bad request: ...` | `failed` at once. A wrong webhook does not fix itself. |
| 20 failures in a row | The pump pauses for one hour and logs once. |

The response body is never stored, shown or logged. The only text kept from a failure
is the driver's fixed `err` sentence (it never holds a URL or a secret).
`/bugs forward retry` puts `failed` reports back to `pending`.

### Payloads

Built by hand from cleaned text. The reporter's character name is included only when
`forward.names = true` (default false: the value is `"a player"`). No account id, no
address, no role, no comments.

Discord (`kind = "discord"`):

```
{"content": "<tag> <text>", "allowed_mentions": {"parse": []}}
```

- `allowed_mentions.parse = []` is always present, so `@everyone`, `@here`, user and
  role mentions never ping.
- Defence in depth on every player-derived string: `@` becomes `@` followed by
  U+200B; `<` and `>` become `‹` and `›`; markdown characters ``\ * _ ~ ` | # [ ] ( )``
  are backslash-escaped. The cap (`forward.max`, default 1500 characters of the
  2000 Discord allows) applies **after** escaping and cuts at an escape boundary, so
  a trailing backslash cannot break the string.
- The tag is `[bug #17 in <location>]`. Content holds the tag, the cleaned text and at
  most 2 error lines (file, line, count).

Generic (`kind = "json"`):

```
{"id": 17, "kind": "bug", "status": "open", "location": "...", "text": "...",
 "reporter": "a player", "auto": false, "created": 1767000000,
 "errors": [{"file": "...", "line": 12, "count": 4, "message": "..."}]}
```

Headers: `Content-Type: application/json`, plus `Authorization` through the secret.

### JSON encoder

`lode/util/json.lua` `encode(v)`: strings, numbers, booleans, arrays (dense integer keys),
objects (string keys, sorted). It escapes `"`, `\`, bytes below 0x20, DEL, U+2028 and
U+2029 as `\uXXXX`, and replaces invalid UTF-8 with U+FFFD. It refuses functions,
cycles and NaN or infinity. The test round-trips random strings through `json_decode`.

## Permissions

Policy is in config, as for accounts. Names:

| Permission | Allows | Default roles |
|---|---|---|
| (none) | `/bug`, `/typo`, `/idea` | every logged-in character |
| `bug.manage` | list, show, claim, release, comment, close, reopen | `wizard`, `admin` |
| `bug.admin` | `forward`, `forward retry`, `purge` | `admin` |

`Accounts:can(cfg, role, permission)` is called with the **live** role of the acting
session. If accounts is not ready, deny (fail closed). The rank rules are in the
lifecycle table.

Every action by a wizard (claim, release, comment, close, reopen, forward retry,
purge) writes one audit entry through `Accounts:audit("bug.<verb>", by, {report = n})`.
The audit entry holds no report text.

## Config

`lib/lode/defaults/bugs.lua`. A missing or wrongly typed key uses its default.

| Key | Default | Meaning |
|---|---|---|
| `text_max` | 500 | bytes of report text |
| `comment_max` | 500 | bytes per comment |
| `resolution_text_max` | 200 | bytes of the close note |
| `comments_max` | 20 | comments per report |
| `errors_per_report` | 5 | attached errors |
| `error_msg_max` | 256 | bytes per stored error message |
| `page_size` | 10 | lines per list page |
| `rate_limit` | 3 | reports per `rate_window`, per character |
| `rate_window` | 600 | seconds |
| `rate_account` | 5 | reports per `rate_window`, per account across characters |
| `max_open_each` | 5 | open plus claimed reports per account (wizards and auto reports exempt) |
| `max_open` | 500 | `open` plus `claimed` reports; filing is refused at the cap |
| `max_reports` | 9000 | all reports ever stored; filing is refused at the cap |
| `error_ring` | 50 | entries in the memory ring |
| `auto_report` | true | `lib_error` may file reports |
| `auto_min_count` | 1 | times a fingerprint is seen before it files |
| `auto_rate` | 5 | auto reports per `auto_window` |
| `auto_window` | 600 | seconds |
| `auto_max_open` | 50 | open auto reports |
| `auto_reopen_after` | 86400 | seconds before a closed auto fingerprint files again |
| `forward` | table below | |

`forward` keys: `kind` (`"none"`), `url_secret` (`"bug_webhook"`), `auth_secret`
(none), `kinds` (`{"bug","error"}`), `names` (false), `max` (1500), `tries` (6),
`gap` (15).

Every key must appear in `doc/lib/bugs.md`. A test enforces it.

## Limits and refusal texts

| Limit | Text |
|---|---|
| per-character or per-account rate | `You are sending reports too fast. Try again in N minutes.` (never says which limit) |
| same cleaned text by the same character inside `rate_window` | `You already sent that.` |
| open reports of this account at `max_open_each` | `You already have N open reports. Wait until a wizard closes one.` |
| `max_open` or `max_reports` | `Bug reports are full right now. Please tell a wizard.` |
| degraded | `Reports are not being accepted right now.` |
| not ready | `Bug reports are starting up. Try again in a moment.` |
| text too long | `That is too long. Keep it under N characters.` |

- Rate state (timestamp lists) is in memory only. A restart gives a fresh budget. The
  global caps still bound the damage. This is accepted.
- A character with `bug.manage` is exempt from `rate_limit` and `rate_account`.
- Locked or muted accounts cannot file (the account service says so; if it has no
  such call yet, skip).
- Comment text, resolution text and comment count are capped as in the config.

## Privacy and retention

- Stored: character name, account id (internal, used only for the account rate limit
  and for purge), location, cleaned text, scrubbed errors, comments. Never stored:
  addresses, input lines, passwords, hidden `ReadSecret` text, stack traces, connection ids.
- Wizards see the character name, never the account id or login.
- Players cannot read reports in v1. They are told when their report closes.
- `/bugs purge <n>`: replace the record by a tombstone
  `{id, rev, kind, status = "closed", purged = true, created, closed_at}`, remove the
  id from `meta.open`, `meta.fwd` and `meta.notify`, write an audit entry. The key
  stays. `doc/driver/persistence.md` has no delete, so the tombstone is the final design. A forward reply that arrives later is ignored.
- **Retention in v1:** closed reports are kept until purged. `max_reports` keeps the
  listing under 10000 keys. A time-based sweep and `retention_days` are not built.
- The error ring is memory only.
- Forwarding sends player text to a third party. It is off by default and the player
  is told when it is on.

## Output and accessibility

- One fact per line. No tables, no box characters, no `|` columns.
- `/bugs` list line: `Report 17. Bug. Open. Filed by Aria. 2 days ago.` then
  `Text: <first 60 characters>.` A header `Showing open reports 11 to 20 of 34.` and a
  last line `More: /bugs open 3.` when there is a next page. Empty: `There are no open reports.`
- v1 uses no `{visual}` or `{reader}` tags and no colour. If decoration is added, it
  goes in `{visual}...{/visual}` and carries no information.
- Times are `YYYY-MM-DD HH:MM UTC` in `show`, and "N days ago" style in lists.

## Laws and tests

Driver-free Lua tests with `save_object`, `restore_object` and `list_objects` fakes,
in the style of the accounts tests.

1. Ids are unique and strictly increasing, including after a simulated restart with a
   stale `meta.next` and with a lost `meta` write.
2. `clean(s)` output has no byte below 0x20, no DEL, no bidi or zero-width character,
   is valid UTF-8, for any input.
3. Transition table: every (status, verb) pair is legal or leaves the record unchanged
   with the exact refusal text; a double close sends one notification; reopen resets `notified`.
4. A stale restore reply (`rev` moved) is dropped; a comment and a close racing both land.
5. Permissions and rank: no `bug.manage` means "You may not do that."; a lower rank
   cannot release or take over; every wizard action writes an audit entry; accounts not ready denies.
6. Protection: no caller but `lode/daemons/bugs.lua` can save, restore or list `bug/`, `bug/r/`,
   or the probes `""`, `"b"`, `"bug"`.
7. Escaping: report text, comments, resolution text, names, locations and error
   messages containing `{`, `@everyone`, `<@123>`, ESC sequences and a 100 KB paste never
   reach another client unescaped and never exceed caps. Spy on `send`.
8. Limits: every refusal text above, per-account across characters, wizard exemption.
9. Errors: same fingerprint with different digits counts once; the ring never exceeds
   `error_ring`; `file == ""` stores no message; IP, URL and long-token scrub; auto
   limits hold; `on_error` never raises; a `ReadSecret` message leaves no secret in any field.
10. Notification: online told once; offline told once at next login and `notify`
    cleared; a reopened report sends nothing; auto reports notify nobody; more than 5 gives the overflow line.
11. Forwarding: Discord payload parses with `json_decode`, always has
    `"allowed_mentions":{"parse":[]}`, no `@`, `<`, `>` in player text, at most 2000
    characters; `url` is only ever `{secret = ...}`; `json` encoder round-trips;
    500 then 200 gives one delivery; 429 honours `retry-after`; 403 fails at once; "not
    configured" disables without a retry loop; a restart resumes `meta.fwd`; a late reply for a `sent` or purged report is ignored.
12. Accessibility: no output line has a box-drawing or `|` character; every list line holds id, kind and status as words.
13. Docs: every config key has a default and appears in `doc/lib/bugs.md`.

## Not built in v1

Players reading their own reports (`/bugs mine`), editing after filing, forwarding
comments or closes, time-based retention, per-wizard watch lists, persisted error
history, a purge on account deletion hook (accounts would call `Bugs:forget(name)`; no call
site exists yet), a `json_encode` efun.


## As built (core)

- Boot on an empty database writes nothing; `bug/meta` is first written by the first report.
- Boot reads `meta.open` and every listed record whose id is at or above `meta.next`. If
  `meta` is missing or corrupt it reads every listed record. It then rewrites `meta.open`
  from the records and saves `meta` if anything changed.
- `/bugs <page>` is the same as `/bugs open <page>`.
- `/bugs closed` lists `page_size` closed reports per command, newest first, and prints
  `More: /bugs closed before N.` when it stopped early. One listing runs at a time.
- A reopened report is removed from the reporter's `meta.notify` list.
- `Bugs.locate`, `Bugs:recent_errors`, `Bugs:create_report`, `Bugs:queue_forward`, `Bugs:pump`,
  `Bugs:purged` and the `Bugs.verbs` table are the extension points (see the top of `bugs.lua`).
- The service refuses `command`, `greet` and `save_failed` from any object that the master
  did not make (`object_maker`).

## As built (errors and forwarding)

- `Master:lib_error` calls `bugs:on_error` under `pcall`. `on_error` refuses a caller that
  is not the master's own service object.
- The withheld case is `file == ""` and the driver's exact text
  `error while handling a hidden line (message withheld)`. A timeout also has `file == ""`
  but another text, so it is stored normally.
- Scrubbing is best effort: URLs, `user@host`, IPv4, IPv6, `secret|password|passwd|token|key`
  followed by `=` or `:` and a word, and runs of 24 or more base64 characters become
  `[removed]`. The fingerprint is taken after the scrub and the cut.
- After a restart the open automatic reports are found again by fingerprint
  (`on_ready`). A closed one is forgotten, so its error may file again at once.
- A report that matches `forward.kinds` is marked before its first save
  (`Bugs:queue_forward`). Its `forward` is `{state, tries, next_at, problem}`. `problem` is
  the driver's fixed error sentence or `http <status>`. If `meta.fwd` is full (200) the state is
  `skipped`.
- The backoff is `max(retry-after, min(3600, 30 * 2^(tries-1)))` seconds after the
  `tries`th failure. The wait is kept in memory only; after a restart every pending report
  is due at once (its `tries` count is kept).
- A reply for a closed report restores that record first. If that read fails, the report
  stays queued and is sent again.
- 20 failures in a row make the pump rest for an hour.
- `/bugs forward` shows: where it goes, a status line (`working`, `resting after many
  failures` or `outbound http is not configured`), the number waiting, and the number sent
  and failed since start (memory only), and the last problem.
- `/bugs forward retry all` looks at open and claimed reports only (failed ones are not
  indexed). Use `/bugs forward retry N` for a closed one. Either clears the "not configured"
  and "resting" states. The audit kind is `bug.forward_retry`.
- `/bugs show` prints `Forwarding: <state>, <n> attempts.` and the last problem.
- Discord: the cap is `min(forward.max, 2000)` bytes of escaped content. `forward.names`
  adds a `From:` line (not for automatic reports).
- `json_encode` stays absent. `lib/lode/util/json.lua` is tested by a round trip through `json_decode`.
