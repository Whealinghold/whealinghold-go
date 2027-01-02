# ADR 0059: Who, titles and badges

Status: proposed. Nothing is built. Owner: Andy.

`who` lists the players online. Each player is one short line made of
**fields**: a name, a level, a title, badges. Lode ships a base set of
fields. A game adds a field, changes one, or removes one by adding a file.
A player may choose a **title**, from a list the author writes or (if the
author allows it) in their own words. Colour is allowed and is decoration
only.

Example words (Wanderer, Guide, Guild of Smiths) are examples only.

## Context

Facts we checked:

- There is no `who` command. The roadmap lists "who" as open under
  Communications. ADR 0050 says `who` and `tell` are not filtered by light or
  hiding: presence on the server is not presence in the room.
- ADR 0053: `tell` matches names against online characters, and a link-dead
  character is "not online". A `who` that lists a name `tell` cannot reach,
  or the reverse, would be a bug. ADR 0053 also has no brackets in a line, so
  a reader does not say "left bracket".
- `doc/lib/conventions.md`: `std` owns no quantity. A level is a quantity, so
  Lode cannot read one. Anything a player can change is a preference.
  Colour a player may want to change goes through a Theme role, and no role
  carries meaning by colour.
- ADR 0018: reputation has bands and, in phase 2, titles that stay once
  earned. A measure may be hidden and must not be shown.
- ADR 0029: the needs grammar can test a reputation band, an effect, a status
  or a tag, and Lode has one parser for it.
- The word **tag** already means an opaque string on a species or an item.
  What `who` shows next to a name is called a **badge** here.
- ADR 0027 sets the vocabulary, the metric budget and the build order.

What an author needs:

- Fields as data: add a file and a new piece of text shows in `who`, or
  remove one, with no code edit to Lode.
- Titles the author chooses, some open to everyone and some earned by a
  reputation band, a tag or a status. Optionally, a title a player writes.
- Badges that show by rule (a guide, a guild member, a newcomer).
- Colour for style, in the author's or the player's taste.

What a screen-reader player needs:

- One short line for each player, in a steady order: name, then the rest.
  A line can be stopped after any player.
- No brackets, rules, columns or padding. Every word is the same whatever
  the colour.
- A long list is cut, and the listener is told how many are left and how to
  narrow it.

Alternatives we weighed:

- **One sentence for every player** ("Ann, Bo and Cy"). It is fine for a
  name, but with a level, a title and badges it is a long run that cannot
  be stopped part way. One line for each player is easier to hear.
- **A fixed table with columns.** Columns are padding, and a reader says the
  blanks. The field list gives the same data with no layout.
- **Show the level in `std`.** `std` holds no quantity. A hook on the living
  returns it, with a default of nothing.
- **Let a player type colour codes in a title.** It would let a player inject
  markup. The colour belongs to the field, and the player only writes words.
- **A fixed look with settings for it.** Every game wants a different table.
  A replaceable `render` over plain data lets it draw what it likes, and
  Lode keeps the accessible twin.
- **Store a player's `who` choices in a new document.** A title is a
  preference, and preferences already exist.

## Decision

One daemon, `lode/daemons/who.lua` (`Who`). Fields, titles and badges are
data files in the style of ADR 0007. No driver change and no efun. The
contract is `doc/lib/who.md` (rules W1 and on).

### 1. The command and the line

    > who
    3 players online.
    Ann, level 12, Wanderer, Guide.
    Bo, level 5.
    Cy, level 30, Sky Ranger, moderator.

- `who` lists. `who <text>` lists the players whose name starts with it.
- The first line is the count. Then one line for each player, in name order,
  case ignored. Each line is the text of each field in order, joined by ", "
  and ended with a full stop.
- At most 40 player lines. Then one line: "And 12 more. Type who and the
  start of a name." A prefix that matches no one says so in one sentence.
- Characters only, never an account name, so `who` does not tell a listener
  which characters belong to one person. NPCs are not listed.

### 2. Who is listed

There is one list, `Who.online(viewer)`, and two gates on it:

- `Who.listed(viewer, who)`: does `who` show this character?
- `Who.reachable(viewer, who)`: may `tell` find this character by name?

Both are false for a link-dead character, and for a character a **staff
invisible flag** hides from a lower role. `tell` uses `reachable` for its name
match, so `who` and `tell` agree (this amends ADR 0053 part 5).

The player preference `who_hide` (off by default) makes only `listed` false.
The player is left out of `who` but can still be told by name, because they
chose privacy from the list, not from tells (`tells off` is their tool for
that). The viewer always sees themself. Light and hiding never filter `who`
(ADR 0050).

**Design question for Andy:** should a player be allowed to hide from `who`
at all? A game that wants every player visible removes the preference. Lode
ships it because a list of who is online is also a list of who is not.

### 3. Fields

A field is a file, `whofields/<id>.lua`:

    -- lode/whofields/level.lua
    return whofield {
      id = "level", order = 20, role = "who_level",
      text = function(who, viewer)
        local n = who:who_level()
        if n then return Who.text("level", { n = n }) end
      end,
    }

Files merge by id over `lode/`, the kits and `game/`, and a game sets one to
`false` to remove it. A game adds a field with its own file. For example, a
field that shows a guild needs about ten lines.

Lode ships five fields:

| Field | Order | Shows |
|-------|-------|-------|
| `name` | 10 | the character's name. Always first, cannot be removed |
| `level` | 20 | "level 12", when `who:who_level()` gives a number |
| `title` | 30 | the title the player chose, if it still holds |
| `badges` | 40 | every badge whose `needs` hold |
| `staff` | 50 | "moderator" or "admin", for those roles |

- **Level.** `Living:who_level()` is a policy with a dull default of `nil`.
  A game or kit overrides it to return a whole number. A game with no levels
  shows nothing. `std` never learns what a level is.
- **Checks on every text.** A field's text is plain words: a string, no
  control character, no newline, at most 40 characters, run under `pcall`. A
  bad text or an error drops that field for that line and logs once. A line
  is at most 160 characters, and later fields go first. `Who` escapes each
  text once and then paints it, so a field that returns markup cannot inject
  any. The seal puts `name` first whatever a file says.
- **Reputation.** A field that reads reputation shows only what the viewer
  may see, and a hidden measure is never shown (ADR 0018).

### 4. Titles and badges

A **title** is a file, `whotitles/<id>.lua`:

    return whotitle {
      id = "wanderer", text = "Wanderer", colour = "green",
    }
    return whotitle {
      id = "renowned", text = "the Renowned", order = 5,
      needs = "rep:renown>=high",        -- a needs text (ADR 0029)
      earned = "renowned",               -- or an ADR 0018 title id
    }

- A player picks a title they meet: `/title` lists them in one sentence,
  `/title wanderer` picks, `/title none` clears. A title whose `needs` no
  longer hold shows nothing, and no one is told. An author who wants a title
  to stay once earned uses `earned` (ADR 0018: titles stay).
- **Freeform** is the author's switch, `title_mode`: `list` (files only),
  `free` (freeform only), `both` (default) or `off`. With freeform on,
  `/title say Sky Ranger` sets words the player wrote. They must be at most
  24 characters of letters, digits, spaces, apostrophes, hyphens and full
  stops, or the player is told why not. A title is never markup.
  `Living:can_title(text)` is a policy with a default of `true` that a game
  replaces to block words (it may call `decide`, ADR 0009, as advice), and
  a staff command clears another player's title.
- A choice is saved as two preferences, `title_id` and `title_text`. Only
  one is set. A title is a setting a player can change, so it is a
  preference (`conventions.md`).

**Design question for Andy:** `both` is the default because your example
has a player titling themselves. A public game with no moderation may prefer
`list`, since a freeform title is text every player sees. It is one line of
config.

A **badge** is a file, `whobadges/<id>.lua`, with `text`, `needs`, `order` and
`colour`. The player does not choose it. It shows while its `needs` hold:

    return whobadge { id = "guide", text = "Guide", needs = "tag:guide" }

A badge is words, never a bracket or a symbol, so "Guild of Smiths" is said
as it is written. The `staff` field is a badge of the role, and a game
removes it with `false`.

### 5. Colour

Colour is allowed and is **decoration only**.

- Each field, title and badge file may name a `colour` (a Theme colour word).
  `Who` paints the text with `Theme.paint(viewer, role, text)`, so the file's
  colour is the default for that entry and a player may recolour it with
  `/colour` or a preset (`doc/lib/theme.md`). Lode ships the roles
  `who_name`, `who_level`, `who_title`, `who_badge` and `who_staff`, with no
  default colour, so a new player sees no colour until a game sets one.
- **No word depends on a colour.** Green does not mean a guide and red does
  not mean danger. The meaning is in the text ("Guide"), and the colour is
  style. Reader mode and a client with colour off get the same words.
- The player never types colour. A title is escaped, and only the file's
  colour is applied.
- A law renders the line with colour off, with colour on and with every
  preset, and the text with markup stripped is the same.

### 6. Presentation

The data and the look are apart. The data is `Who.entries(viewer, prefix)`: an
array in name order, already filtered by `listed`, with one entry for each
player:

    { { name = "Ann", fields = { level = "level 12", title = "Wanderer",
                                 badges = "Guide" } },
      { name = "Bo",  fields = { level = "level 5" } } }

The look is `Who.render(entries, viewer)`. Lode ships the plain one of part
1. A game replaces it in `game/config/who.lua`:

    render = function(entries, viewer)
      return Box.draw_for(viewer, my_table(entries),
                          { title = "Online", style = "double" })
    end

- **The accessible way is the easy way.** `Who` wraps the game's text in
  `{visual}` and adds the plain lines of part 1 as its `{reader}` twin. A
  reader-mode client always gets the plain lines, and a game cannot drop them
  by mistake. The count line and `who <text>` stay in Lode.
- **Text is escaped before the renderer sees it**, so a title a player typed
  cannot inject markup through a table.
- **A bad renderer falls back.** It runs under `pcall` and the one-second
  limit. An error, a non-string, a control character outside markup or a
  result over 4000 characters gives the plain lines and one log entry.
- **Width** is the renderer's job. `Box.draw_for` already sizes to the
  client's window.
- **Colour** in a renderer is decoration, as in part 5.

### 7. GMCP

`Who.List` is sent when the player types `who`: the `Who.entries` array, with
each field id and its plain text. It is never pushed when someone logs in or
out, so a client cannot learn who logged in without asking. The text lines are
always sent too, and GMCP never replaces them.

### 8. Settings, texts and metrics

`game/config/who.lua` over `lode/defaults/who.lua`: `max_lines` 40,
`line_max` 160, `field_max` 40, `title_max` 24, `title_mode` `"both"`, `render`,
`render_max` 4000, and `texts` (`header`, `more`, `none_matching`, `level`,
`sep`, and `verbs`). Words are data (ADR 0027). No new metric: `command` counts
`who`.

### 9. Calls

    Who.online(viewer) -> list       Who.listed(viewer, who) -> bool
    Who.entries(viewer, prefix) -> array
    Who.render(entries, viewer) -> text
    Who.reachable(viewer, who) -> bool
    Who.line(viewer, who) -> text    Who.title(who) -> text or nil
    Who.set_title(who, id_or_text) -> ok, reason

Policies on `Living`, each with a dull default: `who_level()` (`nil`) and
`can_title(text)` (`true`).

### 10. Lint

`Lint.register("who", fn)` reports a bad id or order, a duplicate id, a
field with no `text`, an unknown Theme role, a title or badge whose `needs`
does not parse, a text over its limit or with a brace, an `earned` id that
names no reputation title, and a `render` that is not a function.

## Builder and player documentation

- **In-game help:** `lib/lode/help/player/who.md` (who, titles, the
  `who_hide` and `title` settings) and `lib/lode/help/builder/who.md` (a
  field, a title, a badge, the colour rule, and `who_level`), indexed in
  `help/builder/index.md`. The builder topic ends with "See `doc/lib/who.md`".
- **Repo doc:** `doc/lib/who.md`, the contract. Indexed in
  `doc/documentation_index.md`.
- `who_hide` and the two title preferences go in the table of
  `doc/lib/prefs.md` when built.

## Dependencies and build order

After 0053 (the name match of `tell`). Soft: 0018 (`earned`, reputation
bands), 0029 (the needs parser for `needs`). Without them, `earned` and
`needs` are refused at load. Steps, each shippable alone:

1. The contract and docs.
2. `Who.online`, the `name` field and the command, with the gates in `tell`.
3. The `level`, `staff` and `badges` fields, and the Theme roles.
4. Titles, `/title`, freeform and `can_title`.
5. `Who.List` for GMCP.

## Consequences

- **No driver change and no efun.** The work is the daemon, the command, the
  three constructors, the renderer seam, the preferences, the Theme roles, the
  lint, help and a contract.
- **Contracts change first** (`AGENTS.md`): `doc/lib/who.md` is the contract.
  Amended: ADR 0053 (part 5: `tell` matches names through `Who.reachable`),
  `doc/contracts/gmcp.md` (`Who.List`), and ADR 0027 (the words **who
  field**, **title** and **badge**, and a row in the build order). ADR 0050's
  line that `who` is not filtered still holds.
- Needs a lexlegis law with a model of players, a staff flag, `who_hide`,
  link-dead characters, titles, badges and a hidden measure:
  - `who` lists exactly the players `listed` allows, and `tell` finds
    exactly the ones `reachable` allows;
  - a link-dead character is in neither;
  - the line of a player has `name` first and the fields in `order`;
  - a field that errors, returns markup, a newline or a long text drops
    out, and the other fields stay;
  - the text with markup stripped is the same with colour off and on;
  - a freeform title with markup or a banned character is refused, and a
    title that is stored never reaches a listener unescaped;
  - a title whose `needs` stopped holding shows nothing;
  - a hidden measure never appears in any field;
  - with no `who_level` override the line has no level;
  - a list over `max_lines` is cut and says how many are left;
  - with a game `render`, reader mode gets the plain lines, and a renderer
    that errors, returns a non-string or is too long falls back to them.
  It runs with no kit, the fantasy kit and the cyber fixture kit, and with
  each soft dependency absent. It is checked with mutation tests through
  `scripts/capped` (`AGENTS.md`).
- **Accessibility:** one short line for each player in a fixed order, no
  bracket, rule or column, the same words whatever the colour, a cut list
  that says how to narrow it, and a title the player writes that is plain
  text.

## Not decided here

- **Location in `who`.** Lode ships no area or room field, because a room
  name would break the fog rule of ADR 0031. A game may add a field.
- **Sorting** by anything but name, and **idle time**.
- **Account-wide titles**, and **guild or party grouping** in the list.
- **Moderation** of freeform titles beyond `can_title` and the staff clear.
  It needs the moderation policy of the roadmap.
- **A persistent "last seen"** for offline characters.
