# Who, titles and badges: the contract

Status: proposed. Nothing is built.
Decision: `adr/0059-who-titles-and-badges.md`.
Builder help: `lib/lode/help/builder/who.md` (planned).

One daemon, `lode/daemons/who.lua` (`Who`). It lists the players online. Each
line is built from **fields**, files an author adds, changes or removes. This
file holds the rules a test checks. The reasons are in the ADR.

## 1. The command and the line

- W1. `who` lists the players online. `who <text>` lists those whose name
  starts with `<text>`, case ignored. The verb is `texts.verbs.who`.
- W2. The first line is the count: "3 players online." The next lines are one
  for each player, in name order, case ignored. Each line is the text of
  every field, in order, joined by ", " and ended with ".":
  "Ann, level 12, Wanderer, Guide."
- W3. At most `max_lines` player lines (default 40) are shown. Then one line
  says how many are left and how to narrow: "And 12 more. Type who and
  the start of a name." A prefix with no match says so in one sentence.
- W4. The words of a line never depend on colour or client (W11). Reader mode
  gets the same words. There is no bracket, rule, column or padding.
- W5. Only characters are listed, never an account name. A link-dead
  character is not listed. NPCs are never listed.

## 2. Who is listed

- W6. `Who.listed(viewer, who)` decides whether `who` shows a character.
  `Who.reachable(viewer, who)` decides whether `tell` may find one. Both are
  false for a character a staff invisible flag hides from a viewer of a lower
  role, and for a link-dead character. The preference `who_hide` (default
  off) makes only `listed` false: the player is left out of `who` and can
  still be told by name. The viewer always sees themself. Vis (light, hiding)
  never filters `who` (ADR 0050).
- W7. `Who.online(viewer)` is the one list that `who` and the name match of
  `tell` (ADR 0053) both use. No other code walks the players to find a name.

## 3. Fields

A field is a file `whofields/<id>.lua`, merged by id over `lode/`, the kits
and `game/`. `false` removes one, except `name`.

| Field | Rule |
|---|---|
| `id` | `^[a-z][a-z0-9_]{0,15}$` |
| `order` | a whole number. Lower comes first. Ties break by id |
| `text(who, viewer)` | plain words, or `nil` to show nothing for this player |
| `role` | the Theme role that paints the text (W11) |
| `colour` | optional decorative default for that role |

- W8. Lode ships: `name` (order 10), `level` (20), `title` (30), `badges`
  (40), `staff` (50). `name` is first, always, and cannot be removed or
  moved: the seal puts it first.
- W9. `level` shows `texts.level` ("level 12") when `who:who_level()` gives a
  whole number. The default returns `nil`, so a game with no levels shows
  nothing. `std` holds no level (`conventions.md`).
- W10. A field's text is checked each time: a string, no control character,
  no newline, at most `field_max` characters (default 40), and under `pcall`.
  A bad text or an error drops that field for that line and logs once. The
  line is at most `line_max` characters (default 160): later fields are
  dropped first. Field text is plain: `Who` escapes it once, then paints it.
  A field never returns markup.
- W11. **Colour is decoration.** `Who` paints a field with
  `Theme.paint(viewer, role, text)`. Lode ships the roles `who_name`,
  `who_level`, `who_title`, `who_badge` and `who_staff`, with no default
  colour. A player may recolour them (`/colour`). No word may depend on a
  colour, and nothing is sent as colour alone. A law renders a line with
  colour off and on and with every preset: the text with markup stripped is
  the same.
- W12. A field that reads reputation shows only what the viewer may see. A
  hidden measure (ADR 0018) is never shown.

## 4. Titles and badges

- W13. A **title** file `whotitles/<id>.lua` has `text` (at most
  `title_max` characters), optional `needs` (a needs text, ADR 0029),
  optional `earned` (a reputation title id, ADR 0018), `order` and `colour`.
  A player may pick a title they meet. It is checked each time it is shown:
  a title whose `needs` no longer hold shows nothing, and no one is told.
- W14. `/title` lists the titles the player may pick, as one sentence.
  `/title <id>` picks one. `/title none` clears. With `title_mode` `free` or
  `both`, `/title say <text>` sets freeform text.
- W15. Freeform text: at most `title_max` characters (default 24), made of
  letters, digits, spaces, apostrophes, hyphens and full stops, trimmed, runs
  of spaces made one. Anything else is refused with one sentence. It is
  never markup. `Living:can_title(text)` is a policy, default `true`, that a
  game may refuse with a sentence. A staff command clears another player's
  title.
- W16. `title_mode` is `"list"`, `"free"`, `"both"` (default) or `"off"`. The
  choice is saved as preferences `title_id` and `title_text`: one is set.
- W17. A **badge** file `whobadges/<id>.lua` has `text`, `needs`, `order` and
  `colour`. The player does not choose it: it shows when `needs` hold (a tag,
  an effect, a status, a reputation band, a role). The `badges` field shows
  every badge that holds, in order. A badge is words, never a bracket or a
  symbol. Example words: "Guide", "Newcomer", "Guild of Smiths".
- W18. `staff` shows the role word of a moderator or admin. A game removes
  it with `false`.

## 5. Presentation

- W21. `Who.entries(viewer, prefix)` is the data: an array in name order,
  already filtered by `listed` (W6). Each entry is `{ name, fields }`, where
  `fields` maps a field id to its text. The text is already escaped (W10), so
  a renderer cannot inject markup. `Who.entries` is also what W19 sends.
- W22. `Who.render(entries, viewer)` makes the text. Lode ships the plain
  version (W1 to W3). A game sets `render` in `game/config/who.lua` to a
  function that returns text, for example a `Box.draw_for` table.
- W23. Lode wraps a game's text: `{visual}` around the game's text, and the
  plain version of W1 to W3 as its `{reader}` twin, so reader mode always
  gets the plain lines. A renderer cannot remove the twin, the count line or
  the narrowing by prefix.
- W24. A renderer runs under `pcall` and the one-second limit. An error, a
  non-string result, a control character outside markup, or a result over
  `render_max` characters (default 4000) falls back to the plain version and
  logs once. The renderer wraps its own lines to the client's width, as
  `Box.draw_for` does.
- W25. Colour in a renderer is decoration (W11). The words in the plain
  twin are the meaning.

## 6. Settings

`game/config/who.lua` over `lode/defaults/who.lua`: `max_lines` 40,
`line_max` 160, `field_max` 40, `title_max` 24, `title_mode`, `render` (a
function, default the plain version), `render_max` 4000, `texts` (`header`,
`more`, `none_matching`, `level`, `sep`, `verbs`). Each number is
a whole number of 1 or more, or the file fails to load.

## 7. GMCP and metrics

- W19. `Who.List` is sent when the player types `who`, and never pushed when
  someone logs in or out. It carries each field id and its plain text. The
  text lines are always sent too (`contracts/gmcp.md`).
- W20. No new metric. `command` already counts `who`.

## 8. Lint

`Lint.register("who", fn)` reports a bad id or order, a duplicate id, a field
with no `text`, an unknown Theme role, a title or badge whose `needs` does
not parse (ADR 0029), a `text` over its limit or with a brace, an
`earned` id that names no reputation title, and a `render` that is not a
function.
