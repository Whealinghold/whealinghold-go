# Player bug reports: operator and wizard guide

Status: **built**, including forwarding and automatic error reports. The contract is `doc/contracts/bugs.md`. This guide
says how to use it. It lives in the lib (`lib/lode/daemons/bugs.lua`).

## For players

| Command | Use |
|---|---|
| `/bug <text>` | Something is broken. |
| `/typo <text>` | A spelling or wording mistake. |
| `/idea <text>` | A suggestion. |

```
> /bug The door in the square sticks when I open it.
Report 17 filed. Thank you.
A wizard will see it. You will be told when it is closed.
```

- Do not put passwords or private details in a report. Wizards read it.
- The text must be 500 bytes or less. Longer text is refused, not cut.
- You may send 3 reports in 10 minutes. Alt characters share a smaller account budget.
- The report keeps your character name, where you were, and the recent errors there.
  It keeps no address and no input line.
- When a wizard closes it you hear: `Your report 17 was closed. Resolution: fixed.`
  If you are offline you hear it when you next enter the game.

## For wizards

You need the `bug.manage` permission (default for `wizard` and `admin`). Every
verb is part of `/bugs`.

```
> /bugs
Showing open reports 1 to 2 of 2.
Report 17. Bug. Open. Filed by Aria. 2 days ago.
Text: The door in the square sticks when I open it.
Report 21. Typo. Claimed by Borin. 3 hours ago.
Text: "recieve" in the help for tell.

> /bugs show 17
Report 17.
Kind: Bug.
Status: Open.
Filed by: Aria.
Filed: 2026-12-27 14:02 UTC.
Where: the town square.
Text: The door in the square sticks when I open it.
Errors in that place: 1.
Error 1: std/door.lua line 12, seen 4 times: attempt to index a nil value.
Comments: 0.

> /bugs claim 17
Report 17 claimed.
> /bugs comment 17 Fixed the hinge in the area file.
Comment added to report 17.
> /bugs close 17 fixed The hinge is fixed.
Report 17 closed.
```

| Command | Effect |
|---|---|
| `/bugs [open] [page]` | Open and claimed reports, oldest first. |
| `/bugs claimed [page]` | Claimed reports only. |
| `/bugs closed [before N]` | Closed reports, newest first, from storage. Scans at most 100 reports. Use `before N` for the next batch. |
| `/bugs show N` | One report in full. |
| `/bugs claim N` | Take it. A report claimed by someone of higher rank is refused. |
| `/bugs release N` | Give it back. You may release your own, or a claim of equal or lower rank. |
| `/bugs comment N <text>` | Add a note. Players never see comments. |
| `/bugs close N <resolution> [text]` | Resolutions: `fixed`, `wontfix`, `duplicate`, `invalid`, `done`. For a duplicate, name the other report in the text. The reporter sees the resolution and the text, not your name. |
| `/bugs reopen N` | Open a closed report again. The reporter will be told again when it closes. |
| `/help` or `/bugs help` | Anyone. Lists the report commands; wizards and admins also see their own. |
| `/bugs forward` | (`bug.admin`) Forwarding counts and the last problem. |
| `/bugs forward retry N` or `all` | (`bug.admin`) Try failed forwards again. |
| `/bugs purge N` | (`bug.admin`) Blank a report (privacy takedown). |

Notes:

- Automatic reports (kind `error`) come from the `lib_error` apply. The reporter is
  `system`. They carry the error and a count, no player text. Nobody is told when
  you close one.
- "Where" is `an unknown place` until rooms exist. Then errors are matched to the
  place. Until then they are matched to the reporter's own recent errors.
- A report can change under you. If you see `Report N changed. Try again.`, run the
  command again.
- Every action you take is written to the audit log.

## Accessibility

- Output is plain sentences, one fact per line. There are no tables.
- Ids, kinds and statuses are always words ("Report 17. Bug. Open."), so a screen
  reader reads them in order.
- v1 uses no colour and no `{visual}` decoration. Any decoration added later goes in
  `{visual}` and carries no information.

## Operator: settings

Put overrides in `lib/game/config/bugs.lua` (laid over the shipped `lib/lode/defaults/bugs.lua`). Every key is optional. Run `update("game/config/bugs")` or restart.

```lua
return {
  text_max = 500, comment_max = 500, resolution_text_max = 200, comments_max = 20,
  errors_per_report = 5, error_msg_max = 256, page_size = 10,
  rate_limit = 3, rate_window = 600, rate_account = 5,
  max_open = 500, max_open_each = 5, max_reports = 9000,
  error_ring = 50,
  auto_report = true, auto_min_count = 1, auto_rate = 5, auto_window = 600,
  auto_max_open = 50, auto_reopen_after = 86400,
  forward = {
    kind = "none",             -- "none" | "discord" | "json"
    url_secret = "bug_webhook",
    -- auth_secret = "bug_token",
    kinds = { "bug", "error" },
    names = false,             -- send the character name to the outside service
    max = 1500, tries = 6, gap = 15,
  },
}
```

| Key | Meaning |
|---|---|
| `text_max`, `comment_max`, `resolution_text_max`, `comments_max` | Size caps (bytes, bytes, bytes, count). |
| `errors_per_report` | Errors attached to a report. |
| `error_msg_max` | Bytes kept of an error message. |
| `page_size` | Lines per list page. |
| `rate_limit`, `rate_window`, `rate_account` | Reports per window, per character and per account. Wizards are exempt. |
| `max_open_each` | Open plus claimed reports one account may have. Past it, `/bug` is refused with a message naming the count. Wizards are exempt. Stops one account filling `max_open`. |
| `max_open` | Open plus claimed reports. At the cap, filing is refused. |
| `max_reports` | Every report ever stored. Keep it under 10000: that is the listing limit. |
| `error_ring` | Errors kept in memory. Lost at restart. |
| `auto_report` | Let `lib_error` file reports. |
| `auto_min_count` | Times an error must repeat before it files. |
| `auto_rate`, `auto_window`, `auto_max_open` | Bound an error storm. |
| `auto_reopen_after` | Seconds before a closed error files again. |
| `forward.*` | See below. |

Give roles the permissions in `lib/game/config/accounts.lua`:

```lua
roles = {
  player = {},
  wizard = { "build", "bug.manage" },
  admin  = { "build", "bug.manage", "bug.admin", "account.reset", "account.lock", "role.set" },
},
```

Reports are saved under the protected prefix `bug/`. Only `lode/daemons/bugs.lua` can read or
write it. Builder code cannot.

## Operator: forwarding

Forwarding is off. Turn it on in three steps. The driver does the HTTP; the lib only
names secrets. See `doc/driver/http.md` for every flag.

1. Make a secret. The whole webhook URL is the secret, since a Discord URL is a token.
   ```
   export DISCORD_BUG_URL='https://discord.com/api/webhooks/123/abc'
   wheal ... -http-allow discord.com \
             -http-secrets 'bug_webhook=env:DISCORD_BUG_URL'
   ```
   Or `bug_webhook=file:/run/secrets/bug_webhook`. Keep the allow list tight: any
   allowed host can receive any secret the lib names.
2. In `game/config/bugs.lua`: `forward = { kind = "discord", url_secret = "bug_webhook" }`.
3. Restart. File a test `/bug`. Check `/bugs forward`.

### Discord

- Payload is `{"content": ..., "allowed_mentions": {"parse": []}}`. A player cannot
  ping `@everyone`, a role or a user. Markdown and mention characters in player text
  are neutralised as well.
- Content is cut to 1500 characters (Discord allows 2000).
- Discord rate-limits a webhook. The pump sends one request at a time, every 15
  seconds at most, and honours `retry-after`.

### Generic tracker (`kind = "json"`)

1. Point a secret at the tracker's intake URL: `-http-secrets 'bug_webhook=env:TRACKER_URL'`.
2. If it needs a token, add a second secret and name it:
   `-http-secrets 'bug_webhook=env:TRACKER_URL,bug_token=env:TRACKER_TOKEN'` and
   `forward = { kind = "json", auth_secret = "bug_token" }`. It is sent as
   `Authorization: Bearer <token>`.
3. The tracker receives this JSON for each new report:
   ```json
   {"id": 17, "kind": "bug", "status": "open", "location": "the town square",
    "text": "...", "reporter": "a player", "auto": false, "created": 1767000000,
    "errors": [{"file": "std/door.lua", "line": 12, "count": 4, "message": "..."}]}
   ```
   Delivery is at least once. Use `id` to deduplicate.

### Behaviour and privacy

- Only new reports are sent. Closes and comments stay in the game.
- The character name is replaced by `a player` unless `forward.names = true`. Account
  ids, addresses and wizard comments are never sent.
- Report text is sent to a third party. Players are told so when forwarding is on.
- A 5xx or 429 is retried with a growing delay, up to 6 times. A 403, a bad URL or
  a redirect fails at once. Failed reports stay in the game; fix the cause, then
  `/bugs forward retry all`.
- If the driver has no `-http-allow`, forwarding turns itself off for that run, with
  one log line, and reports stay queued.
- No URL, token or response body is logged or stored.

## Operator: rooms and the location hook

There are no rooms yet. The location is `an unknown place`. When rooms exist, define
`Player:location()` returning `id, name`, or set `Bugs.locate = function(player) ... end`
returning two strings. The hook runs under `pcall`. A broken hook falls back to the
default and never loses a report.

## Operator: care and limits

- Reports are kept until a wizard with `bug.admin` purges them. `max_reports` stops
  filing before storage grows too large. There is no automatic retention in v1.
- The error ring and the rate-limit counters are lost at restart.
- The scrubber removes addresses, URLs, `password=`-style pairs and long tokens from
  error text. It is best effort. If a player pastes a secret into a report, a wizard
  can purge it.
