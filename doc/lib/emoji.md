# Emoji

Status: built. The contract is in `driver/output.md`
("Emoji") and ADR 0004 ("Amendment: emoji").

Players and builders can put a small, fixed set of emoji in text. The driver
draws each one to suit the client. The lib's part is small: turn what a player
types into safe tags, and count width right.

## For builders: write the tag

In text you wrote (a room description, an item, a message), write the tag:

```lua
room { short = "Market Square",
  long = "Bunting hangs overhead. {emoji:party} Everyone is cheerful." }
```

- `{emoji:NAME}`: `NAME` is one of the names in `driver/output.md`: smile,
  grin, laugh, wink, sad, cry, angry, surprised, thinking, heart, thumbsup,
  thumbsdown, clap, wave, fire, star, sun, moon, rain, snow, check, cross,
  warning, question, party.
- Each client gets the emoji, a 2-character ASCII stand-in such as `:)`, or in
  reader mode the spoken word ("smiling face").
- A name not in the table shows as `:NAME:`, so a typo is visible.
- You cannot add names. The table is in the driver and is the same for every
  game. This keeps it free of any one genre.
- **An emoji never carries meaning alone.** The text must read well without it.
  Write "You win. {emoji:party}", not "{emoji:party}". Do not use one in place
  of a word, a status or an exit.

## For players: shortcodes

A player types `:smile:` in chat and others see the emoji. `/set emoji off`
shows the ASCII stand-in instead, even on a UTF-8 client. See
`help emoji`.

## `lode/util/emoji.lua`

```lua
local Emoji = load_object("lode/util/emoji")
self:say(p:name() .. ": " .. Emoji.expand(line) .. "\n")
```

`Emoji.expand(text)` is for player text. It does two steps in this order:

1. `escape(text)`: every `{` becomes `{{`, so no tag survives.
2. Each `:name:` whose `name` matches `^[a-z][a-z0-9_]{0,23}$` becomes
   `{emoji:name}`.

The order is the rule. Only the name character set can reach a tag, so a
player still cannot type `{red}` or `{reader}`. The lib has no allow-list: an
unknown name reaches the driver and shows as `:name:`. A name must start with a
letter, so a time such as `12:30:45` is left alone and does not use up the cap.

`expand` already escapes. Do not escape the result again, and do not call it on
text you wrote yourself (write the tag instead).

The default "said to everyone" chat in `lode/master.lua` uses `expand`. There
is no channel daemon yet. When one exists it must use `expand` too.

## Width

An emoji is 2 columns wide. `Text.width_of` in `lode/util/text.lua` is the one
function that counts width. `Text.wrap`, `Text.wrap_for` and `Box.draw` all use
it, so they get the rule for free:

- `{emoji:NAME}` counts 2, and so does the ASCII stand-in (always 2 characters).
- A raw emoji, with any joined parts (variation selector, skin tone, joiner),
  is one glyph of 2.
- In reader mode the spoken word may be longer, so a wrapped line can run a few
  characters over. Readers get no drawn border, so a box is not affected.

Do not count width yourself.

## The `emoji` option

`/set emoji on|off` (default on). Off gives the ASCII stand-in to a UTF-8
client. Reader mode still gets the word. Like the other `/set` options it lasts
for the session.

## What a player can still type

A player who types a raw emoji (a UTF-8 client) sends it as it is, and others
with UTF-8 see it. A client without UTF-8 should get `[emoji]` where it used to
get `?` (see `driver/output.md`, "Raw emoji in player text"). A raw emoji has no
reader word, so a screen reader says whatever it says.

See `help emoji` and `help markup`.
