# ADR 0054: Unknown input

Status: proposed. Nothing is built. Owner: Andy.

A line that is not a command gets a short reply, not chat. The reply says it
may be a typo, suggests the nearest commands, and points to help topics. The
owner of the game can change the words, the limits or the whole handler.

## Context

Facts we checked:

- `Master:input` runs a line through `Cmd.run`. A line that no command takes
  falls to the end and is **said to everyone on the server**. A word above the
  player's role, and a command whose `accepts` refuses the arguments, end the
  same way (`doc/lib/commands.md`, "Rules"). So `lokk` is shouted to the
  server, and the player gets no sign that it was a typo.
- `Master:input` tries, in order: `Cmd.run` for commands that work during a
  question, an open question (`lode/util/modal.lua`, which takes the line
  before any command), a leading `'`, `Cmd.run`, then the game's slash table
  (`Master:command("/name", fn)`, kept in `self.slash`), and last chat. A
  slash verb is a command file with `slash = true`, found as `/name`. A plain
  game verb is `Cmd.add(verb, fn)`. `self.slash` verbs are not in the command
  index, so a suggestion must read both.
- The `'` prefix forces chat. ADR 0053 adds `say` and leaves the bare line to
  this ADR: it is not speech.
- `lode/util/suggest.lua` has `Suggest.distance` and `Suggest.hint`, used for
  builder files. The help command lists the topics a player may read
  (`doc/lib/texts.md`), and a player never sees builder or driver topics.
- The command audit holds who and which command, **never the arguments**. A
  typo may hold a password typed at the wrong prompt, so the reply must not
  echo or log the whole line.
- `AGENTS.md`: a listener cannot glance twice. A reply must be short, in a
  steady order, and must not depend on timing.

What a player needs: to know at once that the line did nothing, that it was
not said to anyone, and what to try next.

What the owner needs: their own words and their own rules, with no edit to
Lode. A game with a chatty world wants a typo said aloud. A game for
newcomers wants a link to its own start topic.

Alternatives we weighed:

- **Keep a bare line as chat** (the first draft of ADR 0053). It spreads typos
  and private text to a room. Speech is now `say` or `'`.
- **One fixed message.** Simple, but a game cannot rename "help" or add its
  start topic, and it is no help on which word was meant.
- **A function in a config file.** Config is data (ADR 0020 keeps functions
  out of it). The handler is a program named by path.
- **Log every unknown line to help authors.** It stores what may be a
  password. A count of words, without the lines, is left to a later ADR.

## Decision

A line that no command takes goes to the **unknown handler**. The default is
`lode/cmds/unknown.lua`. No driver change, no efun, nothing saved.

### 1. What reaches it

- A line whose first word is not a command, or is a command above the
  player's role, or whose `accepts` refused it, and that is not in
  `self.slash` either. `Master:input` calls the handler at the last step,
  where it now says the line as chat.
- **Every unknown word gets the reply, plain or slash.** `/mpa` is unknown
  like `lokk`. Today an unknown slash word falls to chat too, so the handler
  also takes it. The reply then suggests slash verbs, as below. Nothing a
  player types that is not a command is ever said aloud.
- A plain word above the player's role gets the same reply as an unknown
  word, so it does not show that the command exists. A slash verb above the
  role keeps today's "You may not do that." (`doc/lib/commands.md`).
- A blank line does nothing and says nothing.
- `say <text>` and `'<text>` are commands and never reach it.
- The handler says nothing to the room, and no other player hears anything.

### 2. The default reply

Up to three sentences, always in this order:

1. The word: `I do not know the word "lokk". It may be a typo.`
2. The nearest commands, if any: `Did you mean look or lock?`
3. The topics: `Help topics that may fit: look, locks. Type help <topic>.`
   With none: `Type help for the list of topics.`

- **The word** is the first word of the line, lower case, cut to 24
  characters, and escaped. The rest of the line is never echoed and never
  logged.
- **Commands** are the verbs the player may run now: their role and below, no
  verb above it. They come from the command index (files, aliases and `Cmd.add`
  verbs) and from `self.slash`. A channel id (a `Cmd.add` verb, ADR 0053)
  counts only for a character who may join the channel, so a restricted
  channel is never suggested to anyone else. A slash word is matched only
  against slash verbs, and a plain word only against plain verbs. A player
  is never told that a command they may not use exists. The match is an
  edit distance of at most 2 (`Suggest.distance`), or a prefix of at least
  3 letters. The list is the
  nearest first, then in alphabetical order, at most `suggest_max` (default 3),
  and joined with `Text.list` using "or".
- **Topics** are the help topics the player may read, matched the same way,
  at most `topics_max` (default 3). A game may add fixed topics in
  `topics`, shown as a fourth sentence, such as `New here? Type help start.`
- **A known verb that refused.** When the word is a command the player has,
  but it did not accept the arguments, the first sentence changes: `I cannot
  use "go" that way.` Then the topics sentence offers the topic of that
  verb if there is one, else the general one.
- The reply has no colour, no brackets and no timer. A reader and a screen get
  the same words.

### 3. The owner's three levels

From small to large, as ADR 0020 does for hooks:

1. **Words.** `texts.unknown` in `game/config/commands.lua` over Lode's
   defaults. Each sentence is a template: `word`, `known`, `did_you_mean`,
   `topics`, `no_topics` and `start`. A template may use `{word}`, `{list}`
   and `{topic}`, and the lint rejects any other field.
2. **Settings.** `suggest_max`, `topics_max`, `topics` (a list of topic names
   that always show) and `distance` (default 2). Each must be a whole number
   of 1 or more, or a list of valid topic names, or the file fails to load
   with a message. `suggest_max = 0` shows no command sentence.
3. **The handler.** `unknown = "game/util/my_unknown"` in the same file names
   a program that inherits `lode/cmds/unknown`. It may override any of four
   methods, so a game changes one piece and keeps the rest:
   - `info(who, line)` builds the table `{ word, known, verbs, topics }`;
   - `verbs(who, word)` and `topics(who, word)` find the candidates;
   - `reply(who, info)` builds the text and shows it.
   A game that wants a line said aloud names the shipped
   `lode/cmds/unknown_say`, which calls `Comm.say(who, line)`. That goes to
   the room, not to the whole server as today's bare line does (the
   server-wide line is now the `ooc` channel of ADR 0053). A game that
   wants a typo counted or an LLM suggestion (ADR 0008) does it in `reply`.
- A handler that raises an error is caught. The default reply is shown
  and the error is logged once for that handler, so a typo in the owner's
  code never leaves a player with silence.
- The path is checked at boot. A path that does not load, or does not
  inherit, is reported by `check-game` and ignored at boot, with the default
  used.

### 4. Which verbs are slash verbs

Decided. It replaces the older reason, that a plain verb steals chat lines,
which ends here because a typo is no longer chat.

- A **plain verb** is something a character does in the world: `look`, `get`,
  `go`, `say`, `tell`, `whisper`, and a channel id (ADR 0053).
- A **slash verb** is a control outside the story: session, settings, help
  about the game, reports, and every staff tool: `/save`, `/set`, `/pace`,
  `/channels`, `/ignore`, `/history`, `/lock`.
- **Existing verbs do not move.** `/last`, `/left`, `/choose` and `/report`
  stay slash, because a game may already rely on them. The rule guides new
  commands and the `slash` field of `doc/lib/commands.md`, whose sentence
  "for commands that are not words a player might chat" changes to this rule
  when it is built.
- A plain word may be a typo or a sentence, so it never runs a staff tool.

### 5. Limits, privacy and metrics

- Work is bounded: the verb list and the topic list are small, each edit
  distance is on words of at most 24 characters, and the lists are cut at
  `suggest_max` and `topics_max`.
- The reply is a fixed length. The driver's input flood control already
  limits how often a player can trigger it.
- Nothing is saved. The audit holds no arguments, and the handler stores
  nothing about the line.
- One metric, `command_unknown`, a counter with no label. It is one more
  lib metric name (ADR 0027 budget). A count of the words people mistype is
  **not** kept, because a word is not a label.

### 6. Calls

    Unknown.handle(who, line)     -- the master calls this
    Unknown.info(who, line) -> { word, known, verbs, topics }

`Master:input` calls the configured handler where it now says the line. The
command files are unchanged.

## Builder and player documentation

- **In-game help:** `lib/lode/help/builder/unknown-input.md` (the three
  levels, the methods, an example) indexed in `help/builder/index.md`. It
  ends with "See `doc/lib/commands.md`". The player help `commands` says that
  a line that is not a command is not said aloud, and how to speak.
- **Repo doc:** `doc/lib/commands.md` gains a section "Unknown input" when
  this is built, and its rule "A plain word above your role is chat" changes.
  The lines of the doc stay within 80 characters.

## Dependencies and build order

Needs nothing. It is a change to `Master:input`, the new files and the
defaults. It is built **with ADR 0053's first step**, because 0053 removes
the bare line as chat. A game that has not built 0053 can still use it.

## Consequences

- **A line that was chat is now a reply.** The world is quieter, and a typo
  cannot leak. The help, the `first-hour` tutorial and ADR 0053's text say
  so. ADR 0053 has no setting for a bare line: the choice is this handler.
- **ADR 0053 already says so.** A bare line gets this ADR's reply. `say` and
  `'` are the ways to speak. A game wanting a chat-on-typo world (to the
  room) names `lode/cmds/unknown_say`.
- **`doc/lib/commands.md`** changes first, as `AGENTS.md` asks, when this is
  built.
- Needs a lexlegis law with a model of a player, roles, verbs and topics:
  - a line that no command takes, plain or slash, reaches nobody but the
    player, and a plain word above the role gets the unknown reply;
  - a blank line says nothing;
  - the reply names the word, escaped and at most 24 characters, and never
    the rest of the line;
  - a command above the player's role is never suggested, and a builder
    topic is never offered to a player;
  - suggestions are the same for the same state, nearest first, then in
    alphabetical order, and at most `suggest_max`;
  - a known verb that refused gets the changed first sentence;
  - each of the three levels overrides, and a handler that errors gives the
    default reply and one log line;
  - with `suggest_max = 0` no command sentence shows, and the help sentence
    still does;
  - `unknown_say` says the line to the room, and nothing else does.
  It runs with no kit and with the fantasy kit, and is checked with mutation
  tests through `scripts/capped` (`AGENTS.md`).
- **Accessibility:** at most three short sentences in one order, no colour,
  no timer, the first word echoed once, escaped and cut to 24 characters,
  and a path to help on every reply. The rest of the line is never echoed, so
  a password of several words is not. A one-word password typed at the wrong
  prompt would be echoed: see "Not decided here".

## Not decided here

- **Echoing the word.** The reply says the first word so a listener can
  tell a typo from a wrong command. A one-word secret typed into the command
  line is then echoed back once (it is never logged). Choices: echo only when
  a command or topic is near (no echo, and "I do not know that word", when
  none is), or accept it. Decide before this is built.
- **A typo report for builders:** the most common unknown words, kept as
  counts with no lines, so an author can add an alias.
- **Learning corrections** ("you typed lokk, I ran look"). A reply that runs
  a guessed command could do harm, so it is a separate decision.
- **Other languages** for the reply and for the verbs.
