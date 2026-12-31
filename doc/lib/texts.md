# Help topics and screens

Help topics are markdown files (`.md`). The static screens (welcome, message of
the day, goodbye) are plain text files (`.txt`). A site owner or a builder edits
a file and does not write Lua. A file in `game/` replaces the file of the same
name in `lode/`, so a game can change any shipped text and add its own.

```
lib/
  lode/                          shipped, replaced on upgrade
    help/player/                 for everyone: index.md, commands.md, ...
    help/builder/                for builders: rooms.md, items.md, ...
    help/driver/                 for builders: what the driver gives the lib
    screens/                     welcome.txt, goodbye.txt
  game/                          yours
    help/player/                 your topics, and replacements for Lode topics
    help/builder/
    help/driver/
    screens/                     welcome.txt, motd.txt, goodbye.txt
```

## Lookup

`lode/util/texts.lua` is the one finder. `Texts.find(kind, name, ext)` reads
`game/<kind>/<name>.<ext>` and then `lode/<kind>/<name>.<ext>`. The first file
it finds wins. `ext` is `txt` or `md`, and the default is `txt`. A missing file
is not an error.

- **Help.** `help <topic>` (also `/help`) looks in `help/player`. A role with
  the `build` permission (`wizard` and `admin` by default, see `accounts.md`)
  looks in `help/builder` first, then `help/driver`, then `help/player`. A
  player never sees builder or driver topics. The driver topics say what the
  driver gives the lib: efuns, markup, client options and limits. The topic
  is lower-cased, a leading `/` is dropped, and spaces become `-`, so
  `help /brief` and `help Brief` both read `brief.md`. `help`
  alone shows `index.md` and the list of topics the player can read. Text the
  player typed is escaped when it is echoed.
- **Screens.** Each call site has a fallback, so a missing or broken file never
  stops a login.
  - `welcome`: shown when a client connects, before login (`Login:greeting`).
  - `motd`: shown after the character enters the game. Lode ships none, so
    nothing shows until you add one.
  - `goodbye`: sent when the player types `/quit`.
  - A file that holds only blank lines shows nothing. This hides a shipped
    screen.

A topic or screen name is lower case letters, digits, `-` and `_`, up to 40
characters. Anything else is refused before a path is built.

## Writing a file

- **Help is markdown.** Start with a `# Title` heading. The player sees the
  markdown as written, so use only simple forms: headings, short paragraphs,
  `-` lists and backticks around commands. Wrap lines at 80 characters or fewer
  (`doc/contributing.md`, "Docs"). A test fails the build for a shipped help
  file that breaks this. It is the standard for your own `game/help` files too.
- **Screens are text.** They are wrapped to the client's width, so a paragraph
  needs no hard line breaks.
- Both are markup (`doc/driver/output.md`): `{green}...{/}` works, and a reader
  sees the `{reader}` half of a pair and not the `{visual}` half. Do not use
  colour as the only signal. To show a tag as text, as in a code example,
  double the brace: `{{green}` shows `{green}`.
- A file is read each time it is used, so an edit shows at once with no
  `update`. The limit is 64 KiB.

## Not done

- No variables in screens (the player's name, the number online).
- Help is shown as markdown source. It is not rendered.
- No `banned` screen: the lockout texts are still in
  `lode/daemons/accounts.lua` and `login.lua`.

The efuns are `read_text` and `list_text` (`doc/contracts/efuns.md`). Each reads
only inside `lib/`, and only `.txt` and `.md` files.
