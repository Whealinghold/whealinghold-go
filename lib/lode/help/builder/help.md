# Writing help and screens

Help topics are markdown files:

- `game/help/player/<topic>.md` is for everyone.
- `game/help/builder/<topic>.md` is for builders.

A file in `game/` replaces the Lode topic of the same name. Start with a
`# Title` heading and keep lines to 80 characters or fewer.

Screens are plain text files in `game/screens/`: `welcome.txt`, `motd.txt`
and `goodbye.txt`. They may use the colour markup.

See `doc/lib/texts.md`.
