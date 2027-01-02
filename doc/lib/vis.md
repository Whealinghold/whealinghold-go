# Vision, stealth and senses: the contract

Status: proposed. Nothing in this file is built. Decisions: ADR 0050 (light,
sight and hidden things), ADR 0051 (stealth, cover and attention) and ADR
0052 (blinding and deafening). This file holds the fields, calls and rules.
The ADRs hold the reasons. When they differ, change this file first, then
the code.

`doc/contracts/object-model.md` and `areas.md` describe what is built. The
fields below go there only when they are built. The NPC fields of ADR 0051
are in `npc.md` (N18, N19).

The rule of `conventions.md` holds: Lode stores the numbers, the gate, the
one-write methods and the notices. Every penalty, every rogue verb and every
reaction is the game's.

## 1. Fields

| On | Field | Shape | Rule |
|---|---|---|---|
| room | `light` | whole number, -100 to 100, default 0 | V1 |
| room | `cover` | list of spots, or `false` | V20 |
| room | `dark_desc` | text for the `dark` outcome | V6 |
| area | `cover` | default list of spots | V21 |
| item | `light`, `lit` | number, boolean (default true) | V2 |
| item, exit, living | `conceal` | whole number, 0 to 100 | V10 |
| species | `sight` | `{ from, to }`, -100 to 100 | V3 |
| species | `notice` | whole number, 0 to 100 | V11 |
| cover spot | `name`, `conceal`, `holds`, `conceal_spot` | text, 1 to 100, 1 up, 0 to 100 | V20 |

An unknown field is an error with a did-you-mean hint, as for `room { }`.

## 2. Light and sight (ADR 0050)

- **V1. Light.** `Room:light()` is the room's own light (pure and quick).
  `Vis.light(room)` adds every counting source, clamps to -100..100, and
  visits at most `vis.walk_cap` (default 200) objects.
- **V2. A source** is an item with `light` and `lit` that is in the room, or
  carried by a living there, and not in a closed holder. `lit` is saved in the
  reserved key `_lit`, and only when it differs from the file.
- **V3. Sight.** `Living:sight()` gives `from` and `to`. The default is the
  species' `sight`, else `vis.sight` (-50 to 50). `Sight.mod(who, id, {...})`
  and `Sight.unmod` add to it. A modifier has no timer.
- **V3a. `Vis.touch(who)`** works the outcome (and hearing, V36) out again
  and is the one owner of `sense_change`. It runs on `Sight.mod`,
  `Sight.unmod`, `Vis.set_lit(item, bool)`, a light source entering or
  leaving a room or a holder in it, `Gear.changed`, and
  `Vis.touch_room(room)` from a game's clock subscriber.
- **V4. The outcome.** `Vis.outcome(who, room)` answers `blind`, `dark`,
  `dazzled` or `seen`, and a detail (`partial` or `full`) from `vis.edge`
  (default 25).
- **V5. The gate.** `Vis.sees(viewer, thing)` decides, in this order:
  outcome not `seen` sees no item and no living; a `conceal` above 0 is seen
  only if found or `conceal <= notice()`; `viewer:can_see(thing)`. Every list,
  every name match and every room line about an actor (V32) goes through it.
  A name match skips an unseen thing and goes on to the next. `who`, `tell`
  and a viewer's own inventory are not filtered. In a fight, a fighter may
  name an opponent it is already fighting even unseen (`sees = false`).
- **V6. Sentences** are `texts.vis`: `dark`, `dazzled`, `blind`, `found`,
  `nothing`. One sentence when the outcome changes, never when the number
  does. A status's own start or stop text replaces it (one sentence).
- **V7. No event kind.** `Vis.find(who, thing, how)` is the one write of
  the found set. It asks `who:can_find(thing, how)`, whose default checks
  `conceal` against `notice()` and then the config functions
  `vis.find_rules`. Notices (`Events.notify`): `sense_change` (V3a) and
  `vis_find` (after a find). Metric `vis{event}`: `dark`, `dazzled`, `blind`,
  `found_passive`, `found_search`, `walk_cap`, `deaf`.

## 3. Hidden things (ADR 0050)

- **V10. `conceal`** is 0 (not hidden) to 100. A thing is seen if the viewer
  has found it or `conceal <= notice()`.
- **V11. `Living:notice()`** is 0 to 100 (default `vis.notice`, 0).
  `Notice.mod` and `Notice.unmod` add to it.
- **V12. `search`** finds everything whose `conceal <= notice() +
  vis.search_bonus` (default 25), once, with no timer. Nothing found says
  `texts.vis.nothing`, the same whatever the room holds.
- **V13. Found is remembered.** An exit in `chardoc` key `vis/<name>` (room id
  and direction, at most 512). An item or a living in memory until logout.
  `Vis.conceal` on a living clears every found entry about it.
- **V14. Words.** Each verb is `texts.verbs.<name>` in its system's config
  (`search` in `vis`; `hide`, `unhide`, `stealth`, `case` in `stealth`). A
  game renames it, or sets `false` to ship no verb (needs a `Cmd` change,
  ADR 0050).

## 4. Cover and attention (ADR 0051)

- **V20. Cover.** A spot has `name`, `conceal` (1 to 100), `holds` (default 1)
  and optionally `conceal_spot`. `hide <spot>` runs `Vis.conceal(who,
  "cover", n)`, a modifier that adds to the character's own `conceal`. With
  no cover: `texts.no_cover`. The fallback (`stealth.fallback`,
  default `false`) is one spot for a room with none, at or below a set light.
- **V21. An area default.** `area.lua` may set `cover`. A room's own list is
  merged by id over it. A spot set to `false` removes it. `cover = false`
  removes all, and blocks the fallback.
- **V22. Attention.** An NPC holds 0 to 100 for each subject (a character or a
  cover spot), at most `stealth.track_cap` (8). It rises only at event points
  (arrive, step, act, cross, noise), never by waiting. It falls by
  `stealth.decay`, computed from the second of the last change. A number
  is kept after a cover breaks.
- **V22a. Config functions** (merged by layer, ADR 0027), replaced or
  removed by name: `stealth.gain_rules.escalate` (a `seen` cause goes to
  `searching`, then `spotted`), `stealth.hide_rules.not_in_fight`,
  `stealth.hide_rules.watched` (refused while a seeing NPC is `searching`
  or `spotted` about you) and `stealth.cross_open` (a crossing is open
  ground for one point). `stealth.case_lines` adds lines to `case`.
- **V23. Bands** (ADR 0051): `unaware` 0, `curious` 25, `searching` 60,
  `spotted` 100. `near_cap` (40) is above `curious` and below `searching`.
- **V24. Calls.** `Stealth.noise`, `Stealth.gain`, `Stealth.lower`,
  `Stealth.hide`, `Stealth.cross`, `Stealth.break` and `Stealth.state`.
  Commands: `hide`, `unhide`, `stealth`, `case`.
- **V25. No event kind** (ADR 0051, "Methods, not events"). `Stealth.gain`
  and `Stealth.lower` are the one write of the number, clamped to 0 to 100.
  They ask `npc:attention_amount(...)`. `Stealth.hide`, `Stealth.cross`
  and `Stealth.break` are the one write of the hide. They refuse a full
  spot themselves, and ask `who:can_hide(spot)` and
  `who:crossing_open(from, to)`. `on_attention` may be a table of steps or
  the NPC's own function. The notice `stealth_change` follows each write
  of the hide. An attack from hiding gives `living_attack`
  `data.from_hiding` and `data.target_attention`, read before the hide
  ends in its `apply`. Metric `stealth{event}`: `hide`, `break`,
  `curious`, `searching`, `spotted`, `case`, `track_cap`.

## 5. Senses, blinding and deafening (ADR 0052)

- **V30. Two grants.** Lode reads `blind` and `deaf` (ADR 0028 grants). A
  status, a worn item or a natural ability may carry them. A number above 0
  counts as `true`.
- **V31. Asking.** `Senses.blind(who)`, `Senses.deaf(who)`,
  `Senses.sees(viewer, thing)` (the gate of V5) and `Senses.hears(listener,
  source)`. `Living:can_hear(source)` defaults to true.
- **V32. Room lines.** `Room:tell_room(text, except, sense, opts)`.
  `except` is a living or a list. `sense` is `"sight"`, `"sound"` or nil
  (everyone). A blind living skips `sight` lines and a deaf one skips
  `sound` lines. With `opts.actor`, each listener that does not see the
  actor (V5) gets `opts.someone` for a line that is not `sight`, and
  otherwise nothing. A private line is never filtered. Nothing says a line
  was left out.
- **V33. A status that blinds or deafens must end.** It sets `ticks` or
  `duration`, and Lode clamps it to `senses.max_seconds` (300) or
  `senses.max_ticks` (100). Its start text may hold `{duration}`, filled once
  in coarse words ("3 rounds", "about a minute"), and never counted down.
- **V34. Combat.** `living_attack` data gains `sees` and `seen` (booleans from
  `Senses.sees`), set in `base` and shown by `Combat.preview`. Lode ships no
  penalty. The kit sample hook reads `combat.penalty.blind` and
  `combat.penalty.unseen`, both 0 by default.
- **V35. Curing.** `Senses.cure(who, "sight" | "hearing", opts)` removes every
  dispellable status that grants the matching grant (`opts.max` limits it).
  It answers the number removed and `still`. The effect verb is `cure`. A worn
  item and a natural grant are not touched. `still` says so in one sentence
  (`texts.senses.still_blind`, `still_deaf`, and the `_plain` forms).
- **V36. The notice.** `sense_change` with `sense = "hearing"` (from and to
  are booleans), sent only by `Vis.touch` (V3a). No new kind.

## 6. Limits, saved data and lint

- **Saved data:** the `vis/<name>` document (V13), and `_lit` on an item. The
  outcome, attention, cover spots and every modifier are in memory.
- **`check-game` checks:** every item in ADRs 0050 to 0052 under "Tooling and
  lint": a number out of range, a band list that does not start or end at the
  right edge, an unreachable `conceal`, a hidden exit that is the only way, a
  cover room that may have forgotten cover, a `cure` with no `sense`, and a
  status that blinds or deafens with no time.

## 7. Accessibility

- A change of what you can see or hear is one sentence, once. A cure says what
  it did and when it could not. A time is said once and never counted down.
- A hidden thing, a filtered line and an absent thing sound the same.
- Every outcome still gives an exits line.
- A guard's change of state is one sentence, coalesced, and the player can ask
  for it (`stealth`). Nothing rises because a listener waited.
