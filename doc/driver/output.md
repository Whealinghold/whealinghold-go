# Output: markup, profiles and rendering

The lib never writes terminal bytes. It writes **text with semantic markup**.
The driver turns that into the bytes one client can display. The decision is in
ADR 0004. The code is `driver/internal/render`, a pure function with no I/O:

```
Render(markup string, profile Profile) string
```

## Why

- Clients differ: no colour, 16, 256, truecolor, ASCII only, UTF-8, screen
  readers. The lib must not know or care.
- Old clients must keep working. Anything we cannot prove a client supports is
  off.
- Player-written text must not be able to send escape codes to other players.

## The profile

One per connection. The zero value is the most conservative client.

| Field | Default | Set by |
|---|---|---|
| `Colour` | none | TTYPE/MTTS negotiation, or the player's setting |
| `UTF8` | false (ASCII) | CHARSET/MTTS, or the player's setting |
| `Reader` | false | the player's setting only |
| `NoEmoji` | false (emoji on) | the player's `emoji` option |

A client that never answers our offers stays on the defaults. The player's own
setting always wins over what negotiation found, because detection is
unreliable. We never guess `Reader`: it turns on only when the client declares
it (MTTS bit 64) or the player sets it.

The profile lives on the loop's per-connection record (`loop.client`), so only
the loop goroutine touches it. The lib reads and writes it through the
`get_option`/`set_option` efuns (`contracts/efuns.md`). Telnet
negotiation (`networking.md`) raises it when the client reports more than the
defaults. A player's `set_option` always wins over negotiation.

## The markup

| Markup | Meaning |
|---|---|
| `{red}` `{green}` ... | the 8 named colours: black red green yellow blue magenta cyan white |
| `{bold}` | bold (use with a colour for the "bright" look) |
| `{c0}` ... `{c255}` | xterm palette index |
| `{#rrggbb}` | 24-bit colour |
| `{/}` or `{reset}` | clear colour and bold |
| `{visual}...{/visual}` | decorative content: shown normally, **hidden in reader mode** |
| `{reader}...{/reader}` | spoken alternative: shown **only in reader mode** |
| `{emoji:NAME}` | a symbol from the fixed table below, drawn for each client |
| `{{` | a literal `{` |

Rules:

- **Colour is downgraded, not dropped.** `{#ff8800}` becomes the nearest of 256
  colours, then the nearest of 16, then nothing. Palette indexes 0 to 15 use the
  classic codes, which every colour terminal understands.
- **Nothing leaks.** Open `{visual}`/`{reader}` blocks end at the end of the
  string. An active colour is reset at the end of the string. A tag cannot
  affect the next `send`.
- **Unknown tags are shown as text** (`{bogus}`), so a typo is visible, not
  silent. An unclosed `{` is also literal.
- **Blocks do not nest.** A second open tag of the same kind does nothing.
- **Reader mode strips all colour** and drops `{visual}` content.
- **Charset fallback.** Without UTF-8, common characters map to ASCII (box
  drawing to `+-|`, curly quotes to straight, `…` to `...`). Anything else
  becomes `?`. Invalid UTF-8 becomes U+FFFD, or `?` in ASCII.
- **Control bytes are removed**: ESC, other C0 controls, DEL and C1 controls.
  Only `\n` and `\t` survive, and `\n` becomes `\r\n`.

## Emoji: `{emoji:NAME}`

Status: built. The renderer and the `emoji` option are in
`driver/internal/render/emoji.go`, the width rule in `lode/util/text.lua`.
See ADR 0004, "Amendment: emoji".

`NAME` matches `^[a-z0-9_]{1,24}$`. Any other text after `emoji:` is not a
tag, so it is shown as text like any unknown tag (`{emoji:Bad Name}`).
For a valid `NAME`, `Render` writes the first rule that fits:

1. **Reader mode:** the spoken word ("smiling face"). No emoji, no stand-in.
2. **No UTF-8, or the player's `emoji` option is off:** the ASCII stand-in.
3. **Otherwise:** the emoji character or characters.

A `NAME` not in the table renders as the literal `:NAME:`. The lib needs no
allow-list and nothing is lost. A tag inside a hidden `{visual}` or `{reader}`
block writes nothing.

**Cap.** One `Render` call writes at most 10 emoji. The 11th and later valid
tags in the same call render as `:NAME:`. We chose the call, not the line,
because `Render` is a pure function over one string, and the lib sends one
chat line per call. Unknown names and hidden tags do not count.

**The table.** It is one Go table in `driver/internal/render`: fixed,
genre-neutral, about 25 entries, no game content. A test checks that every
entry has all four fields and a unique name. Every ASCII stand-in is exactly
2 characters, so a tag is 2 columns wide for the emoji and ASCII renderings
(see "Width").

| name | emoji | ascii | word |
|---|---|---|---|
| smile | U+1F642 | `:)` | smiling face |
| grin | U+1F600 | `:D` | grinning face |
| laugh | U+1F602 | `XD` | laughing face |
| wink | U+1F609 | `;)` | winking face |
| sad | U+1F641 | `:(` | sad face |
| cry | U+1F622 | `;(` | crying face |
| angry | U+1F620 | `:@` | angry face |
| surprised | U+1F62E | `:O` | surprised face |
| thinking | U+1F914 | `:?` | thinking face |
| heart | U+2764 U+FE0F | `<3` | heart |
| thumbsup | U+1F44D | `+1` | thumbs up |
| thumbsdown | U+1F44E | `-1` | thumbs down |
| clap | U+1F44F | `^^` | clapping hands |
| wave | U+1F44B | `o/` | waving hand |
| fire | U+1F525 | `/\` | fire |
| star | U+2B50 | `**` | star |
| sun | U+2600 U+FE0F | `(o` | sun |
| moon | U+1F319 | `C)` | moon |
| rain | U+1F327 U+FE0F | `//` | rain |
| snow | U+2744 U+FE0F | `*.` | snow |
| check | U+2705 | `OK` | check mark |
| cross | U+274C | `NO` | cross mark |
| warning | U+26A0 U+FE0F | `/!` | warning |
| question | U+2753 | `??` | question mark |
| party | U+1F389 | `*!` | party popper |

**An emoji never carries meaning alone.** The word and the stand-in exist so a
reader or a plain client loses nothing, but the text around the tag must still
make sense without it ("You win {emoji:party}", not "{emoji:party}").

**Width.** The driver does not count columns. The only place that does is the
lib (`lode/util/text.lua`, `Text.width_of`), and `Text.wrap`, `Text.wrap_for`
and `lode/util/box.lua` all use it. The rule there:

- `{emoji:NAME}` counts 2 columns, for every name, known or not. This is
  true for the emoji and for the ASCII stand-in. An unknown name renders as
  `:NAME:` and may be wider: that is a lib typo, not a case to align.
- A raw emoji counts 2: a rune in U+1F300 to U+1FAFF, or any rune followed by
  U+FE0F. A glyph is a run of emoji runes joined by U+200D (zero width joiner),
  U+FE0F, or a skin-tone modifier (U+1F3FB to U+1F3FF). The whole run is one
  glyph of width 2. A pair of regional indicators (a flag) is one glyph of 2.
- In reader mode the spoken word can be longer than 2. A reader gets no
  drawn borders, so a box has nothing to misalign, and a wrapped line may run
  a few characters over. We accept that.
- Wide CJK characters still count 1. That shortcut is older than emoji.

**Raw emoji in player text.** Today `Render` is not emoji aware. With UTF-8 on,
a rune of U+00A0 or above is written unchanged. With UTF-8 off, each such rune
that is not in the ASCII map becomes `?`, so one emoji can give several `?`
(a heart with its variation selector gives `??`). Now: a run of emoji runes
(one glyph, as in the width rule) becomes `[emoji]` for a client without
UTF-8. A UTF-8 client still gets the raw emoji unchanged, and the `emoji`
option does not touch raw emoji. Detection follows the width rule exactly, so a
bare U+2B50, U+2705, U+274C or U+2753 (no U+FE0F) is not a run and still gives
`?`.

**The `emoji` option.** `get_option(id, "emoji")` and `set_option` take `on`
or `off`, default `on`. Off sets `NoEmoji`, which gives the stand-in even to a
UTF-8 client. Reader mode still gets the word. Like `colour`, `utf8` and
`reader`, it lasts for the session and is not saved.

## Player text must be escaped

Player-written text is untrusted. If it contains `{red}` and the lib embeds it
raw, the player controls colour and can hide text from or show text to screen
readers. The lib must pass it through `escape()`:

```lua
send(id, name .. " says: " .. escape(line))
```

`escape` doubles every `{`. The control-byte stripping in `Render` already
stops raw terminal escapes, even if the lib forgets.

## Lib conventions for accessibility

These are in `lib/conventions.md`:

- Give every map, banner or ruler a `{visual}` block and, where the content
  carries information, a `{reader}` alternative ("You are in a clearing. Exits:
  north, east.").
- Never use colour as the only carrier of meaning.
- Output is append-only. No cursor movement, no redrawing in place.
- An emoji never carries meaning alone (see "Emoji").

## Pipeline

```
lib: send(id, markup)  ->  Host.Send  ->  loop: Render(markup, client.profile)  ->  conn.out  ->  writer goroutine
```

Every driver-to-client text passes through `game.Send`, so every byte is
rendered. A colour reset at the end of a string comes after the string's final
newline, so a line-based reader gets it with the next read.

Rendering is cheap string work, so it runs on the loop goroutine, which owns
the profile. The writer goroutine only writes bytes, plus MCCP2 compression
when it exists. Rendered text never contains 0xFF, so no IAC escaping is needed.

## Status

- Done: the `render` package (table and fuzz tests); a profile per connection;
  rendering in `game.Send`; the `escape`, `get_option` and `set_option` efuns;
  the demo lib command `/set colour 256` (also `utf8`, `reader`; `/set` lists
  them); a loop test that two clients get different bytes for the same text.
- Done: the telnet reader and TTYPE/MTTS negotiation feed the profile
  (`networking.md`).
- Done: `{emoji:NAME}`, the table, the cap, the `[emoji]` fallback and the
  `emoji` option in `render` (tests and fuzz). Done in the lib: the width rule
  (`Text.width_of`), `Emoji.expand` in chat and `emoji` in the `/set` listing.
- Next: a `style` module in the lib; GMCP; NAWS and CHARSET if needed.
- Decided: GMCP never replaces text or `{reader}`; see `doc/contracts/gmcp.md`.
- Decided: a room in reader mode is "You are in X.", the builder's description, one
  spoken exits sentence ("One exit: north.", "Exits: north and south.") and one sentence per
  object. Brief mode (`/brief`) shortens travel to the title alone; see `doc/lib/objects.md`.
