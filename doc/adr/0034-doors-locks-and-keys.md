# ADR 0034: Doors, locks and keys

Status: proposed. Nothing is built. Owner: Andy.

## Context

ADR 0029 gates an exit by who the walker is (a band, an effect, a tag). It
leaves "doors with locks, containers" to "a later ADR". ADR 0031 leaves doors
and locks on the map. This is that ADR.

A door is a thing in the world. A player can open it, lock it, pick it, bash
it, or get someone else to open it. A chest is the same thing with a lid. We
want one mechanism for both, with several ways through, which an author can
shape without editing Lode.

Facts we checked:

- `exits` takes a path or `{ to, needs, deny }` (ADR 0029), plus `label` on
  a direction exit (ADR 0031). `links` take the same fields as an exit
  (ADR 0031). Any other field is a load error today. A `door` field is a
  schema change.
- Two rooms share one door. State kept in both rooms would drift apart. A door
  that is only an object placed in one room is invisible to the exits line, to
  the map and to `Map.route` (ADRs 0031, 0032).
- `doc/contracts/object-model.md` already lists `state/...` (saved by
  `lode/std/persistent.lua`) as the place for "singleton state such as a
  door".
- There is no container class in `lode/std` yet (ADR 0048 adds the
  `container` form, which uses this lock trait). Any object can hold
  others, and `Living` looks inside a container for a word. A chest is an
  item that uses the lock trait below.
- `std` owns relationships and events. The game owns quantities
  (`doc/lib/conventions.md`). Difficulty, hp and skill are quantities.
- A game file cannot replace a Lode code file (`doc/lib/layout.md`). An
  override is data, or a file in a folder that an ADR allows by name (ADR
  0020 does this for hooks).
- ADR 0027: kits hold genre words and numbers, layered Lode, kit, game. ADR
  0020: events have stages, and a hook may cancel with a sentence. ADR 0016: a
  timed action takes ticks and can be interrupted. ADR 0028: statuses.
  ADR 0022: condition, and a tool is a tag that is carried (ADR 0027).

## Decision

### A door is declared on the exit

    exits = {
      north = { to = "game/domains/keep/yard", door = "keep_gate" },
    }

- `door` is a door id (`^[a-z][a-z0-9_]{0,31}$`). The room on the other side
  declares the same id on its reverse exit. One door, two faces.
- The definition is one file, `game/doors/<id>.lua` (ADR 0007 style):

      door {
        name  = "iron-banded gate",
        ids   = { "gate", "door" },
        desc  = "Oak planks, banded with black iron.",
        state = "locked",            -- closed (default), open or locked
        lock  = { key = "keep_gate", methods = { pick = "hard", bash = "hard" } },
        reset = "persist",           -- the default
      }

- `lode/daemons/doors.lua` holds the registry and owns each door's state. A
  room that loads gets a **face**: a small object in the room, so `look gate`,
  `open gate` and `open north` all find it. A face is not listed with the
  room's items, because the exits line names it. Both faces read one state.
- **Load errors,** with a did-you-mean hint: a door id with no file; a door
  on more than two exits; two exits that are not opposite directions (a
  warning, and none for a link); a `state` of `locked` with no `lock`.
  A door with one exit is allowed (a trapdoor you cannot come back up).
- **Amendment to ADR 0029:** the exit field list gains `door`, and so does a
  link's (ADR 0031). The exit still resolves to a plain path in `self.exits`
  (a link in `self.links`), and a door adds a third table, `self.exit_doors`:
  direction or link key to door id. A room with no door has none. A door on
  a link has its other face on the return exit or link, and the check for
  opposite directions is skipped for it.
- **Needs stays on the exit.** A door holds physical state. The question "may
  this walker pass at all" is `needs` (ADR 0029). Both can apply to one exit.

### States

A door or a container is `open`, `closed` or `locked`, and may also be
`broken`. `std` owns these and the events. `broken` means it was forced. It
cannot be closed again, or locked, until a repair clears it (a
`lockable_use` with `action = "repair"`). A game that wants a repair
command writes one. `std` does not decide how.

**Quantities are not in `std`.** Damage done by a bash, a jam, a trap's
charge: the kit and the game keep these in an opaque `game` table on the
door's saved state. `std` saves it and never reads it.

### Keys

A **key id** is a plain string. A lock has `key = "keep_gate"` or a list. An
item has `key = "keep_gate"` or a list. They fit when the lists share an id.
So a master key is an item with a list, and a lock may take more than one key.
Matching is by id, never by the item's name.

- Only keys the character **carries directly** count (not in a bag).
- `key_use = "once"` on a key item destroys it after one unlock. The default
  is `keep`.
- A lock with no `key` cannot be opened by a key. A plot door says so.
- Re-keying (a player's own house lock) is not decided here.

### Commands and events

`open`, `close`, `lock`, `unlock` are commands of the lock trait. Each works
on a door (by its id words, or by a direction: `open north`) or on a
container. `lock` and `unlock` use a key from the list above. They are
neutral words, renamed through `texts` (ADR 0027).

One event kind (ADR 0020), `lockable_use`. It is a kind because a rule
from outside the lock (rain, a class, a festival) may change a pick or
bash chance (ADR 0020, "What earns a kind"). Data:
`{ who, thing, action, method, dir, key, tool, skill, chance }`. `thing`
is the door or the container. `action` is the state change: `"open"`,
`"close"`, `"lock"`, `"unlock"`, `"force"` or `"repair"`. `method` is the
word of the way through, `"key"`, `"pick"`, `"bash"`, `"magic"`,
`"remote"` or any a game registers. `apply` writes the state once. `who`,
`thing`, `action`, `dir` and `key` are fixed fields (ADR 0020), so a hook
cannot point the event at another door or key, or turn an unlock into an
open.

- **Seals** (ADR 0020), keyed by `action`, which no game file can remove
  or defeat: `open` cancels when the thing is locked ("The gate is
  locked.") or broken-shut; `lock` cancels when it is open or broken.
- **Everything else is a hook** a game can add, replace or remove by name.
  A hook that cares about one action checks `ev.data.action`. A `chance`
  field is set by the method and a `modify` hook changes it (rain, a
  class, a festival). The rule of ADR 0020 holds: a change a hook made is
  never silent.
- **Moving through a door.** The `living_move` seal (ADR 0029) also checks
  the door when `via = "exit"`, after the exit rule. It cancels with a
  refusal if the exit has a door that is not open. The builder list names
  this check `living_move.door`. `to` and `dir` are fixed (ADR 0029), so a
  hook cannot redirect a walk past a shut door. Teleport, recall and staff
  moves pass, as in ADR 0029.

### Ways through

A **method** is a named way to change a lock's state.

| Method | Ships in | What it does |
|--------|----------|--------------|
| `key` | `std` | A carried key whose id fits. Unlocks or locks. |
| `pick` | fantasy kit | A timed action (ADR 0016). Needs a tool tag. May jam or trip a status (ADR 0028) on a bad fail. |
| `bash` | fantasy kit | Forces a door open or a lid off. Adds damage to the thing. At its limit the thing is `broken`. Noisy. |
| `magic` | the game | A spell calls `Lockable.try(who, thing, "magic", data)`. |
| `remote` | the game | A lever, plate or NPC calls `Lockable.try(lever, door, "remote", data)`. |

`std` ships only `key`, because the rest have numbers and genre words. The
kit ships `pick` and `bash` as samples that work out of the box.
`Lockable.try(who, thing, method, data)` is the one way in. It emits the
event of the change, so a lever runs the same hooks and seals as a key.
Nothing writes a lock's state outside the pipeline.

**A method is a file.** `lockmethods/<name>.lua` in `lode/kits/<kit>/` and
`game/`. It is one `lock_method { }` call:

    lock_method {
      verb  = "pick",
      tool  = "lockpick",      -- a tag that is carried (ADR 0027)
      skill = "lockpicking",   -- optional: fills data.skill
      ticks = 3,               -- a timed action; omit for instant
      noise = 1,
      chance = function(who, thing, spec) ... end,
      done  = function(ev) ... end,   -- the apply, for an unlock
      fail  = function(ev) ... end,
    }

- **Layers as in ADR 0027:** Lode, each kit in order, then the game. A later
  file with the same name replaces the earlier one. `methods = { pick = false }`
  in `game/config/locks.lua` removes a method. A game adds a new method with a
  new file.
- **Numbers are config.** `game/config/locks.lua` overlays the kit: the
  difficulty **bands** (`trivial`, `easy`, `fair`, `hard`, `master`, each with
  a `from`), the ticks for a pick, the damage a bash does, and a base chance.
  A lock says `pick = "hard"` (a band) or `pick = 55` (a number). `false` says
  "this way is impossible here". A method not listed is impossible, except
  `key`: the lock's own `key` field says whether a key works (see "Keys"),
  so the example above needs no `key` entry in `methods`.
- **Skill is not ours.** `chance` starts from the kit's base chance. A method
  may name a `skill` id. Then the event's `data.skill` is
  `who:skill_level(id)`, the skill seam of ADR 0045, which answers 0 when
  the game does not define it. A game adds a `modify` hook that turns
  `data.skill` into a change of `chance`. Lode ships no formula.

### Walking into a door (auto-open)

A preference `door_auto` (`lode/util/prefs.lua`), on by default. When on,
`Living:go` meets a shut door and tries the `key` method first, then opens it,
then walks. One line speaks all of it: "You unlock the gate with the brass
key, open it and go north." It never picks or bashes by itself (they are
noisy and have a cost). A follower (ADR 0033, `follow = true`) never
auto-opens. It follows through a door the leader opened, or stays.

With the preference off, or without the key, the refusal is one sentence:
"The gate is locked." or "The gate is closed."

### Persistence and reset

- **Doors:** `state/door/<id>`, saved by `lode/std/persistent.lua`. The prefix
  is added to `PROTECTED`. One key for each door, written when it changes.
- **Containers:** the lock state goes in the item's saved state under the
  reserved key `_lock` (the pattern of ADR 0022).
- **`reset`** is a per-door setting:
  - `"persist"`, the default: the state is kept across restarts.
  - `"boot"`: the door returns to its file's `state` at every start.
  - `{ after = <seconds> }`: it returns to its file's `state` (and is no longer
    `broken`) that long after it last changed. The check is **lazy**, as in ADR
    0017: a read works out the state from the time and the file, with no
    timer, so nothing changes while a listener is in the middle of a
    sentence. A read never writes (ADR 0027, "Read does not write"), so a
    seal or a preview may read a door. The saved key is rewritten at the
    door's next change. No sentence is sent when the time passes: the next
    `look`, exits line or refusal says the state in its usual words.
- A container takes the same `reset` field and the same three values.

### Speaking

- **The exits line names a shut door,** in the form of ADR 0029: "Exits:
  south, north (closed door) and east (locked door)." A door that is open or
  broken adds nothing. When a door and a gate both apply: "north (locked door
  and barred)". The words are `texts.door_closed`, `texts.door_locked`.
- One sentence for each event, the same words in the room line, `exits` and the
  refusal. The door's `name` is used, never its id.
- **A timed pick** is a start line ("You start to pick the lock.") and one
  result line. There is no countdown and no "click in three seconds".
- **Noise** is one line to the rooms next to the door: "You hear hammering to
  the north." A direction, never the name of a room the listener does not know
  (ADR 0031 fog rule).
- `look lock` gives the band name, in the player's own terms, and how much it
  says depends on the looker. One sentence.
- A container's lock is told on its item line only in `examine` (ADR 0027:
  nothing else goes on the line).

### Tooling and lint

- `Lint.register("doors", fn)` reports: a door id with no file; a door on more
  than two exits, or on exits that are not opposites; a `lock.methods` word
  that no `lockmethods/` file or built-in names; a band name that is not in
  `config/locks.lua`; a `key` string that no item and no lock uses (a warning:
  a lock nobody can open except by force is sometimes wanted); a `pick` on a
  door when the game has no tag-carrying tool item; a `reset` that is not one
  of the three forms.
- The builder command that lists a room shows each exit's door and its state.

## Consequences

- No driver change. The work is `lode/daemons/doors.lua`, `lode/std/lockable`
  (a trait, ADR 0007 style), the `door` field in the prelude, `Living:go`
  (the auto-open and the door check of the `living_move` seal), the one
  kind `lockable_use`, four commands, the `door_auto` preference, a lint,
  the kit's `pick` and `bash`, a guide in `doc/lib/`, and a builder help topic.
- Amendments: ADR 0029 (the `door` field, and the "Not decided" line on doors
  and containers) and ADR 0031 (the deferred line on doors and locks).
- Needs a lexlegis law with a model of rooms, doors and livings over: all
  six actions; a key that fits, a master key and a key that does not;
  `key_use = "once"`; a method removed by `false`; a locked door and a walk
  (refused), a teleport (passes), a follower (no auto-open); auto-open with the
  preference on and off; `pick` with and without a tool, a jam, and an
  interrupt; `bash` to `broken` and a repair; both faces of one door
  showing one state; a container with a `reset`; each of the three `reset`
  forms read after a long gap; a cancelled event says why; and the exits line
  before and after. It runs with no kit and with the fantasy kit. It is
  checked with mutation tests through `scripts/capped` (`AGENTS.md`).
- Metrics: none new. Events count in `events{family}` (ADR 0020).
- Accessibility: the state told before the walk, one sentence for each event,
  no countdown, no colour, no sound-only clue, and the fewest commands for the
  common case (auto-open). A reader can hear that a door is locked from the
  exits line and never has to try it.

## Not decided here

- **Re-keying,** a player house's own lock, and key copying as a recipe
  (ADR 0024 can do the recipe once `key` can be set on a crafted item).
- **Hidden and secret doors.** ADR 0050: a secret door is an exit with both
  `door` and `conceal`.
- **NPCs.** Whether a walking NPC auto-opens a door, and whether it needs the
  key in its inventory.
- **`Map.route` and the helper.** Decided in ADR 0031: with `passable`, a
  door counts as a block unless the walk would get through it.
- **Doors on the map** (ADR 0031) and in `Room.Info` over GMCP: the state is
  not sent yet. The text carries it.
- **Traps** on a lock, beyond a status that a `fail` function applies.
- **`or` and `not`** in a lock's rule. The way through is a list of methods.
- **Sound through a shut door,** and seeing through an open one.
