# Output markup

You never write terminal bytes. You write markup, and the driver turns it into
what each client can show.

- `{red}`, `{green}`, ... : the eight colours. `{bold}` makes text bold.
- `{c0}` to `{c255}`: a palette colour. `{#rrggbb}`: a 24-bit colour.
- `{/}`: clear colour and bold. Every `send` starts clean.
- `{visual}...{/visual}`: decoration. Hidden from screen-reader players.
- `{reader}...{/reader}`: spoken text. Shown only to screen-reader players.
- `{emoji:name}`: a symbol from a fixed list (`help emoji`). A client gets the
  emoji, a 2-character stand-in such as `:)`,
  or in reader mode the word ("smiling face"). An unknown name shows as
  `:name:`. At most 10 per message. An emoji never carries meaning alone.
- `{{`: a literal `{`.

A colour a client cannot show is lowered to the nearest it can, then dropped.
An unknown tag shows as text, so a typo is easy to see.

Escape player text with `escape(text)`. Without it, a player can type `{red}`
or `{reader}` and change what others see.

Put no meaning in colour alone, and give every `{visual}` block that carries
information a `{reader}` twin. To draw a bordered box, use `help box`.

Turn player text into safe emoji tags with `Emoji.expand`, not by hand.

See `doc/driver/output.md`.
