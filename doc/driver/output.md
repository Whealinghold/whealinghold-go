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
- Next: a `style` module in the lib; GMCP; NAWS and CHARSET if needed.
- Decided: GMCP never replaces text or `{reader}`; see `doc/contracts/gmcp.md`.
- Decided: a room in reader mode is "You are in X.", the builder's description, one
  spoken exits sentence ("One exit: north.", "Exits: north and south.") and one sentence per
  object. Brief mode (`/brief`) shortens travel to the title alone; see `doc/lib/objects.md`.
