# Communication: the contract

Status: proposed. Nothing is built. Decision: `adr/0053-communication.md`.
Builder help: `lib/lode/help/builder/channels.md` and `voices.md` (planned).

One daemon, `lode/daemons/comm.lua` (`Comm`), and one event kind,
`comm_send`. This file holds the rules a test checks. The reasons are in the
ADR.

## 1. Modes

| Mode | Command | Who gets it | Sense | Voiced |
|---|---|---|---|---|
| `say` | `say`, `'` | livings in the room | sound | yes |
| `whisper` | `whisper <name> <text>` | one living in the room | sound | yes |
| `tell` | `tell <name> <text>`, `reply` | one online player | private | no |
| `channel` | `<id> <text>`, `party say` | members with it on | private | no |

- C1. A private line is never filtered by a sense (ADR 0052).
- C2. The speaker always hears their own words, cleaned (`plain`, C10).
- C3. A bare line is not speech. It goes to the unknown-input reply (ADR 0054).
- C4. An NPC may `say`. It may not `tell`, `whisper` or use a channel.
- C4a. Each verb (`say`, `whisper`, `tell`, `reply`, `/channels`,
  `/ignore`, `/history`) is `texts.verbs.<name>`. A game renames it, or
  sets `false` to ship no verb (needs a `Cmd` change, ADR 0050). `'` stays.

## 2. Voices

| Field | Rule |
|---|---|
| `id` | `^[a-z][a-z0-9_]{0,31}$` |
| `verb` | 1 to 24 characters, no brace. Always spoken |
| `letters` | letter to replacement. Case kept |
| `words` | whole word to replacement. Case kept |
| `fn(text)` | optional. Under `pcall`. An error gives `plain` |

- C5. A species may set `voice = "<id>"`. `std` never reads it. An unknown
  id means `normal`.
- C6. `heard`, each `lines` entry and each `overheard` string is never more
  than twice `max_len`, and holds no newline, no control character and no
  more `{` or `}` than `plain`. The seal checks it. Every text is escaped
  once, in `apply`, after every hook.
- C7. A line to a listener is
  `<name> <verb>, "{visual}<heard>{/visual}{reader}<plain>{/reader}"`.
  With the `speech_respell` preference off the listener gets `plain` only.

## 3. The event

`comm_send` data: `mode, speaker, plain, heard, lines, target, channel,
room, audience, voice, overheard, notice, break_hide`. `lines` maps a
listener to its own words (the seam for languages).

| Stage | Rule |
|---|---|
| `base` | find the audience, the room, the voice and `plain`. The default hook `breaks_hide` sets `break_hide` |
| `modify` | the default hook `voice` sets `heard`. A hook may set `lines`, add an overhearer or a listener |
| `cap` | nothing from Lode (the seal holds the one length limit) |
| `seal` | tighten only: remove anyone who ignores the speaker, has the channel or `tells` off, or is deaf to a sound mode; check C6. Never add |
| `apply` | `Stealth.break` if `break_hide`; then for each listener the name or "Someone", escape, deliver, write history, set the `reply` target, send GMCP |
| `after` | `Stealth.noise`, `on_hear`, the metric |

- C8. No hook can deliver a line to someone who opted out.
- C9. Checks that need no event (empty, too long, `can_speak`, `can_tell`,
  `can_whisper`, channel off, rate) run first. A refusal makes no event.
- C10. `plain` has control characters and newlines removed, ends trimmed,
  runs of spaces made one, then `Emoji.expand`. It is not escaped until
  `apply` (C6).

## 4. Rules by mode

- C11. `say`: a listener who cannot see the speaker hears "Someone", the
  actor rule of `Room:tell_room` (`vis.md`, V32). A hide ends in `apply`,
  before the names are chosen, when `break_hide` is set (by default from
  `breaks_hide.say`).
- C12. `whisper`: same room. Only the target hears the words. The room sees
  "Ann whispers to Bo." (`tell_room` with `except` the speaker and the
  target, `sight`, actor Ann) unless `whisper_notice` is false. The speaker
  is not told if the target is deaf.
- C13. Overhearing is `ev:overhear(who, "full" | "part")` in a `modify`
  hook. `Comm.partial(text, n)` keeps every n-th word and marks gaps.
  The same input always gives the same output.
- C14. `tell`: the name matches an online character (`Who.reachable`, ADR
  0059), exact, else a unique prefix. No match and link dead give the same
  sentence. `tells off` and an ignore give the same sentence.
- C15. Channel: on when chosen on, or nothing chosen and `default`, and the
  speaker may join. Only choices are saved. A speaker with it off is told.
  A channel the character may not join does not exist for them: not
  listed, not suggested, and its verb gets the unknown-input reply.
- C16. `audience = "party"` reaches other members of the speaker's party
  with it on, never a held member. A party line holds no room name.
- C16a. `audience = "room"` reaches the other livings in the speaker's
  room who are players with the channel on. It is private: no voice, no
  sound sense, so a deaf listener gets it. Lode ships `looc` with it, and
  a game sets `default = false` to make a room in-character unless a player
  opts in. A speaker who is hidden (ADR 0051) is refused with
  `texts.cannot_while_hidden` before any event, because the line would show
  that someone is in the room (ADR 0050). The listener sees the speaker by
  name, as in any channel. Nobody is told who has it off.

## 5. Policies and hooks on `Living`

| Name | Default |
|---|---|
| `voice()` | the species' voice, else `normal` |
| `can_speak(mode, to)` | `true` (voiced modes only) |
| `can_tell(to)` | `true` |
| `can_whisper(to)` | `true` |
| `on_hear(data)` | nothing. `data.plain` is the cleaned words, not escaped |

## 6. Settings

`game/config/comm.lua` over `lode/defaults/comm.lua`: `max_len` 240, `rate` (per
mode, a minute), `history` 50 (at most 200), `ignore_max` 50, `whisper_notice`
true, `breaks_hide`, `noise`, `modes`. A bad value fails the load with a
message.

## 7. Saved and kept

- C17. One saved document for each character, `comm/<name>`: channel choices
  and the ignore list. Deleting the character deletes it (ADR 0030).
- C17a. The ignore list is owned here and read with `Comm.ignores`. It is
  also read by `Requests` (ADR 0055): a party invite, party request or gift
  offer from an ignored name is refused with the same sentence as an
  opt-out.
- C18. History is a ring in memory, for each online player, lost at
  disconnect. No private line is stored, and the audit log holds no text.

## 8. Metric

`comm{event}`: `say`, `whisper`, `tell`, `channel`, `refused`, `overheard`,
`ignored`, `filtered`. No id is a label.
