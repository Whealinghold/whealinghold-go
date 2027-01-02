# ADR 0053: Communication

Status: proposed. Nothing is built. Owner: Andy.

Players talk in four ways: `say` to the room, `whisper` to one person in the
room, `tell` to one person anywhere, and a **channel** to everyone who has it
on. A party has its own channel. All four go through one daemon, `Comm`, and
one event kind, `comm_send`, so an author learns one hook point and a listener
hears every line in the same order.

Words such as gossip, hiss and eavesdrop are example words only.

## Context

Facts we checked:

- Today any line that is not a command is **said to everyone** on the server
  (`Master:input`, with `'` as a forced chat prefix). There is no room
  speech, no channel, no `tell`. `doc/lib/emoji.md` says a future channel
  daemon must use `Emoji.expand`. The roadmap lists "Channels, tell, who" and
  `Comm.Channel.Text` and `Comm.Channel.List` are already in
  `doc/contracts/gmcp.md`.
- ADR 0052: a line to a room may have a sense. `say` is a `sound`, so a deaf
  living does not get it. **A private line is never filtered**: `tell`, the
  channels, status sentences. ADR 0050: a hidden thing cannot be told from an
  absent one, and a viewer that cannot see a living gets no name for it.
  ADR 0051: `Stealth.noise` and `Stealth.break` exist. ADR 0052 also says
  "nothing says what was left out".
- ADR 0033: a party is in memory only, has a roster and a "held" state for a
  dropped member, and leaves `party say` and any channel "not decided here".
  It must follow the fog rule: a message never holds a room name.
- ADR 0012: a species has opaque fields that `std` stores and never reads.
  There is no speech field yet.
- ADR 0020: a kind has fixed stages (`base`, `modify`, `cap`, `seal`, `apply`,
  `after`). A seal may only **tighten**. A core hook cannot be removed.
- ADR 0027: one metric name for each system, one `event` label of at most 8
  values. Per-character documents go through `chardoc`, and deleted with the
  character. ADR 0027 keeps a closed list of 22 Lode kinds, and
  `comm_send` is on it.
- ADR 0038: NPCs `say` in idle lines and routines, under a speech floor.
- `doc/lib/commands.md`: the audit log holds who and which command,
  **never the arguments**. A word that may start a chat line is a slash
  command (Q18). That reason ends with ADR 0054, which adds a rule by kind of
  command instead.
- `/last` already means fight reports (`doc/lib/encounter.md`). The roadmap's
  "Channel and tell history" needs another word.

What an author needs:

- Channels as data: add one file, and players get an on/off channel. No code.
- A species that sounds different, in one field, and a status (drunk, a mask)
  that changes how someone sounds, with no edit to Lode.
- A whisper that a skill can overhear, and a silence that stops speech, as
  hooks on the same kind as everything else.
- A party channel that is the same thing as any other channel.

What a screen-reader player needs:

- Speech takes time and cannot be glanced at twice (`AGENTS.md`). A line is
  one sentence in a steady order: who, how, then the words. A line has a
  length limit, so one message is never a monologue.
- A respelled accent ("Yessss, I ssee") is read badly by a synthesiser. A
  listener in reader mode must get the plain words, and the verb still tells
  how they were said.
- A missed line can be heard again: a short history, on request.
- A channel can be turned off. A busy channel must not bury a `tell`.
- The words must be the same on the screen and in GMCP, and GMCP never
  replaces them.

Alternatives we weighed:

- **Keep one global chat and add `tell`.** Room speech is then a sound
  nobody hears, and ADR 0052's `sound` sense has no speech to filter.
- **Every mode its own class and its own hook names.** Four systems with
  four override points. One kind with a `mode` field is one point.
- **A voice as a function on the species.** The body then holds code, and
  `std` would run it. A voice is data with an optional function, in a file a
  game can add, like a damage type (ADR 0042).
- **Respell the text for every listener.** A synthesiser reads it badly.
  Markup already splits what a screen shows from what is spoken
  (`{visual}` and `{reader}`, ADR 0004).
- **A tell that fails loudly when the target ignores you.** It tells the
  speaker who ignores them, and invites a fight. The sentence is the same for
  "tells are off" and "you are ignored".
- **Store a history of every private line.** It is a privacy cost and a
  deletion duty (ADR 0030) for little gain. History is in memory only.

## Decision

One daemon, `lode/daemons/comm.lua` (`Comm`). One new event kind,
`comm_send`. Channels and voices are data files. No driver change, no efun.
One saved document for each character, `comm/<name>`, through `chardoc` (ADR
0027), holding only the opt-outs: channels a player changed and the ignore
list.

### 1. Four modes

| Mode | Command | Who gets it | Sense | Voiced |
|------|---------|-------------|-------|--------|
| `say` | `say <text>`, `'<text>` | livings in the speaker's room | sound | yes |
| `whisper` | `whisper <name> <text>` | one living in the same room | sound | yes |
| `tell` | `tell <name> <text>`, `reply <text>` | one player, online, anywhere | none: private | no |
| `channel` | `<id> <text>`, `party say <text>` | everyone with that channel on | none: private | no |

- **Voiced** means the species voice (part 2) gives the line its verb and its
  respelling. `tell` and a channel are **telepathic**: no voice, no sound, so a
  deafened or mute character may still use them. That a mode is voiced is
  `comm.modes.<mode>.voiced` in config, so a game may change it.
- `tell` needs no skill and has no range. The policy `Living:can_tell(to)`
  has a dull default of `true`, so a game may gate it (a skill, a ward, a
  cost).
- **A bare line is not speech.** A line that is not a command goes to the
  unknown-input reply (ADR 0054): it may be a typo, and it is never said to
  anyone. To speak a player types `say <text>` or `'<text>`. A game that
  wants chat on a typo names the shipped handler `lode/cmds/unknown_say`,
  which says the line to the room. Today's bare line goes to the whole
  server (`Master:input`), so this is not the old behaviour: the old one
  is the `ooc` channel.
- **Words are data** (ADR 0027): each verb this ADR adds (`say`,
  `whisper`, `tell`, `reply`, `/channels`, `/ignore`, `/history`) is
  `texts.verbs.<name>` in `game/config/comm.lua`. A game renames one, or
  sets it to `false` to ship no verb and write its own command. This
  needs the `Cmd` change named in Consequences. `'` is not a word and
  stays.
- NPCs use the same `say`. An NPC's idle line and a routine's `say` call
  `Comm.say(npc, text)`, so its species voice and a listener's deafness
  apply, and ADR 0038's speech floor still decides whether it may speak.
  An NPC never uses `tell`, a channel or `whisper` (they are not on the
  allow-list).

### 2. Voices and the speech modifier

A **voice** is a file, `voices/<id>.lua`, in the style of ADR 0007:

    -- lode/kits/fantasy/voices/hiss.lua
    return voice {
      id = "hiss", verb = "hisses",
      letters = { s = "ss", z = "zz" },        -- each letter, case kept
      words   = { yes = "yessss" },            -- whole words, case kept
    }

- `verb` is a word or two, at most 24 characters: "says", "hisses", "growls".
  It is **always spoken**, in every mode that is voiced, so the way someone
  sounds never depends on a spelling a synthesiser reads badly.
- `letters` and `words` respell the text. `fn(text)` may replace them for a
  voice that needs code. It runs under `pcall`. An error is logged once and
  the plain text is used. The driver's one-second apply limit still applies.
- Lode ships one voice, `normal` (verb "says", no respelling). The fantasy
  kit ships a few samples (`hiss`, `growl`) as examples, and the fixture kit
  ships one with no fantasy word, so a law can prove the lib has none.
- **The species names its voice.** A species gains an optional field
  `voice = "<id>"` (amends ADR 0012 and `doc/lib/species.md`). It is an
  opaque string to `std`, composed like `tags`: a base's voice is inherited
  and a field replaces it. `Living:voice()` returns the id: the species'
  voice, else `normal`. A game overrides the method for a status or an item
  (a mask, a polymorph). A drunk is one hook that changes `ev.data.heard`.
  An unknown id is `normal`, and `check-game` reports it.
- **The speaker hears themselves plain.** "You say, ..." has the cleaned
  words (`plain`, part 8). Everyone else gets the respelled words. Nobody
  gets a voice they did not ask for on a `tell`.
- **What a listener gets.** The line has two halves that markup already
  splits. Every text is escaped **once**, in `apply`, after the respelling
  and after every hook:

      Ann hisses, "{visual}Yessss, I ssee.{/visual}{reader}Yes, I see.{/reader}"

  A client in reader mode gets the plain words with the verb. A player who
  finds respelled text hard to read may set `speech_respell off` (a
  preference, on by default), and then gets the plain words on a screen too.
  So the accessible way is the default for a reader, and the sighted player
  can opt out. Respelling may at most double the text and never adds a
  newline, a brace or a control character: the seal (part 8) checks.
- **Language** (understanding a voice) is **not decided here**. The seam is
  `ev.data.lines`, a table from a listener to the words that listener
  gets. A `modify` hook may set an entry (a later language system is such
  a hook, and hooks may not run at `apply`, ADR 0020). The seal checks each
  entry as it checks `heard`, and `apply` gives a listener its entry, else
  `heard`. The speaker's text never changes.

### 3. Say

- `say <text>` reaches every living in the room except the speaker. A listener
  who is deaf gets nothing, and is not told (`Senses.hears`, ADR 0052). With
  no `Senses` built the room hears all. `Room:tell_room` is **not** used for
  speech, because each listener may get different words (part 2). `Comm`
  uses the same two tests as `tell_room` with an actor (ADR 0052), so a
  `sound` line and a say agree.
- **Who said it.** The actor rule of `tell_room` (ADR 0052): a listener who
  cannot see the speaker (`Vis.sees`, ADR 0050: a dark room, a hidden
  speaker, a blind listener) hears "Someone says, ..." (`texts.someone`)
  and never the name. Lode has no second rule for this. The same test names
  the speaker in a whisper and in its notice.
- **Speaking ends a hide.** Aloud, a hidden speaker is no longer hidden. The
  tunable default hook `comm_send.breaks_hide` (ADR 0020), at `base`, sets
  `ev.data.break_hide` from `comm.breaks_hide.<mode>` (`say` true, `whisper`
  false). `apply` then runs `Stealth.break(speaker, "speech")` first, and
  only after it works out, for each listener, whether the speaker is seen.
  So no one hears "Someone says" from a place that the room says is empty
  (ADR 0050: a hidden thing cannot be told from an absent one). A game that
  lets a hidden character speak unheard of removes or replaces the hook.
- **Noise.** After the line, `Stealth.noise(room, amount, "speech", {who =
  speaker})` runs with `comm.noise.say` (default 0: Lode has no opinion, a kit
  sets it). A whisper uses `comm.noise.whisper` (default 0).
- **A reaction.** Every living in the room that hears gets the call
  `who:on_hear(ev.data)`, default nothing. `ev.data.plain` is the cleaned
  words (part 8: control characters gone, spaces joined, emoji expanded),
  not escaped and never respelled, so an NPC that matches a word matches
  it. Code that shows it escapes it first. It is
  the seam for NPC dialogue (ADR 0038, ADR 0008). It is a hook on a living,
  not a command, so it does not change the speech floor.
- **Directed speech** (`say to Bo ...`) is not decided here.

### 4. Whisper, and overhearing it

- `whisper <name> <text>`. The target must be in the **same room**, and
  `Living:can_whisper(to)` (default `true`) may refuse for a game (too far in
  a big hall). The target gets `Ann whispers to you, "..."` and the speaker
  gets `You whisper to Bo, "..."`. Whisper is voiced.
- **Only the target hears the words.** No one else does, and the target being
  deaf means the target gets nothing. The speaker is not told (ADR 0052:
  nothing says what was left out). That can mislead the speaker. We accept
  that over telling them a fact their character could not know.
- **A notice for the room.** By default the room sees that a whisper
  happened, never what: `Ann whispers to Bo.`, a `sight` line, so a blind
  listener does not get it and a deaf one does. It goes only to those who can
  see the speaker: it is `tell_room(line, { speaker, target }, "sight",
  { actor = speaker })` (ADR 0052), which leaves out both and gives no
  "Someone" form to a `sight` line. It is the social fact that a secret was
  passed.
  `comm.whisper_notice` (default `true`) turns it off.
  **Design question for Andy:** "audible only to the person" holds, but a
  room still learns that a whisper took place. Off is one line of config.
- **Overhearing is a hook, not a flag.** The `modify` stage of `comm_send` for a
  whisper may call `ev:overhear(who, how)`, with `how` `"full"` or `"part"`:

      -- lode/kits/fantasy/hooks/comm_send/eavesdrop.lua
      hook {
        stage = "modify", order = 50,
        run = function(ev)
          if ev.data.mode ~= "whisper" then return end
          for _, who in ipairs(ev.data.room:livings()) do
            if who ~= ev.data.speaker and who ~= ev.data.target
               and Effects.has(who, "eavesdrop") then
              ev:overhear(who, "part")
            end
          end
        end,
      }

  A skill or a status grants `eavesdrop` (ADR 0028, ADR 0045). Lode reads no
  grant of its own. The kit sample is the only one.
- `"full"` gives the words: `You overhear Ann whispering to Bo, "..."`.
  `"part"` gives about half: `Comm.partial(text, 2)` keeps every second word,
  in order, and marks each gap, so the same text gives the same result and a
  test can check it: `You overhear Ann whispering to Bo: "... meet ... at ...
  midnight ..."`. The kit's sample names the fraction. A game may write
  its own shape and set `ev.data.overheard[who]` to a string.
- **The seal applies.** An overhearer who is deaf, or who ignores the speaker,
  gets nothing, whatever the hook says, as a core rule (part 8). A hook cannot
  reach past an opt-out.
- **The speaker and the target are not told** that someone overheard. A game
  that wants a chance to notice writes its own `after` hook on `comm_send`. The
  metric counts each overhear (`overheard`).

### 5. Tell

- `tell <name> <text>`. The name is matched against **online** characters,
  through `Who.reachable` (ADR 0059), so `who` and `tell` agree: the
  exact name, else a unique prefix, case ignored. More than one match lists the
  names in one sentence. No match, and a character who is link dead (kept
  only for a fight, so they cannot read), both answer "No one by that name is
  online." It is the same sentence, so the speaker learns nothing about a
  character who cannot be reached.
- The target gets `Ann tells you, "..."`. The speaker gets `You tell Bo, "..."`.
  It is private, so a deaf or blind target still gets it.
- `reply <text>` answers the last character who told you, kept in memory.
  With none it says "You have no one to reply to." `reply` alone names that
  character, so a listener can check before they speak.
- **Tells can be refused.** The preference `tells` (`on` by default, `off`)
  is in `lode/util/prefs.lua`. With it off, or when the target ignores the
  speaker, the speaker hears the **same** sentence: "Bo is not taking tells."
  Nothing is queued.
- Tell to yourself: "You cannot tell yourself." It is the only answer that
  needs no lookup.
- A private line is not written to the store and not to the audit log
  (`commands.md`: arguments are never logged). Lode keeps no copy beyond the
  history buffer of part 7.
- **Not decided here:** an away or busy note, and a tell to a character who is
  offline (that is mail, `doc/roadmap.md`).

### 6. Channels and the party channel

A **channel** is a file, `channels/<id>.lua`:

    -- lode/channels/ooc.lua
    return channel {
      id = "ooc", name = "OOC",
      default = true,        -- on for a character who never chose
      join = "player",       -- lowest role that may be on it
    }

| Field | Meaning |
|-------|---------|
| `id` | `^[a-z][a-z0-9_]{0,15}$`. It is the plain verb. |
| `name` | the word a player reads, for a line and for the list |
| `default` | whether a character who has not chosen is on it |
| `join` | lowest role that may be on it (`player`, `moderator`, ...) |
| `can_join(who)` | optional function: a game rule on top of `join` |
| `audience` | `"all"` (default), `"party"`, `"room"`, or `function(speaker) -> list` |
| `history` | lines kept for each listener, up to the global cap |

- **Lode ships three channels:** `ooc` (`default = true`, for everyone),
  `looc` (local OOC: `audience = "room"`, `default = true`, see below) and
  `staff` (`join = "moderator"`, `default = true` for those who may). All are
  neutral. A game adds its own files, or removes one with `false` (ADR 0027,
  merge by id). Lode ships `party` too, which exists when ADR 0033 does.
- **A channel a character may not join does not exist for them.** It is not
  in `/channels`, the unknown-input reply never suggests its id (ADR 0054),
  and `<id> <text>` or `/channels on <id>` gets the unknown-input reply, as
  a word that is not a command does. So `staff` is never shown to a player,
  and "Staff is off." is said only to someone who may join it.
- **On and off.** A channel is on for a character if they chose on, or they
  chose nothing and it is `default`, and they may join it. Only the
  **choices** are saved, so a new default channel turns on for everyone who
  never chose, and a character whose `join` rises stops getting it with no
  migration. `/channels` says it in one sentence: "Channels: OOC on, Staff
  off, Party on." (`Text.list`). `/channels on <id>` and `/channels off <id>`
  each answer one sentence: "OOC is off." Only a channel the character may
  join is listed or answered (above).
- **Speaking.** `<id> <text>`, for example `ooc hello`:
  "OOC, Ann: Hello." The speaker's own copy is
  "OOC, you: Hello." A character speaks only on a channel they have **on**:
  with it off they hear "OOC is off. Type /channels on ooc." This keeps
  a player from talking into a channel they cannot hear. A channel id is
  a **plain verb**, because speaking is something a character does (the rule
  of ADR 0054). `Comm` registers each id with `Cmd.add(id, fn)`. `Cmd.add`
  makes a verb for every role, with no audit, which suits a channel (the
  audit never holds text); `fn` checks `join` and `can_join` and gives the
  unknown-input reply to anyone else (above). `Cmd.add` already sets
  `needs_room = true`, so a player still arriving cannot speak, and no
  change is needed for that. **`Cmd.reload()` forgets added verbs** and
  gives no way to add them again (`lode/cmds/cmd.lua`), so this needs an
  amendment to `Cmd` first: verbs added with `Cmd.add` are kept across
  `Cmd.reload()` (see Consequences). **A sentence that starts
  with a channel id goes to the channel**, so an author picks ids that are not
  sentence starters (`ooc`, not `chat`). The speaker hears their own line
  back, so a mistake is heard at once. The lint warns on an id that is a
  common word, from a short list in `lode/defaults/comm.lua`.
  A line starts with the channel name first, then the speaker, then the words,
  the same order everywhere. It has no brackets, so a reader does not say
  "left bracket". The separator is a comma.
- **Audience.** `audience = "all"` is every online character with the channel on
  and allowed. `"party"` is the speaker's party members, with the channel on
  (ADR 0033): never the speaker, and **never a held member** (a dropped
  member is gone and misses the line). A function gives a game its own:
  a guild, the speaker's area (`Area.of`, ADR 0014), a faction. It returns
  livings, and the seal (part 8) removes anyone who has the channel off.
- **Local OOC.** A player who wants to step outside the story for the
  people in the room ("brb, phone") uses `looc <text>`: "LOOC, Ann: brb." It
  is a channel with `audience = "room"`: every other player in the speaker's
  room who has it on. An in-character player simply has `looc` off
  (`/channels off looc`) and hears nothing of it. There is no IC or OOC
  state on a character, because a state cannot be heard: each line says
  what it is, in the fixed order of every channel line. Like `ignore`, the
  seal keeps the opt-out, and the speaker is **not told** who did not
  receive the line (that would show another player's settings). It is
  private and not voiced, so a deaf listener gets it and nothing is
  respelled. The default is on. An in-character game sets `default = false`
  in its `game/config/comm.lua` overlay, and then a player opts in, and a
  character with it off who tries to speak is told how to turn it on (as
  above). **A hidden speaker is refused before any event** with
  `texts.cannot_while_hidden` ("You cannot do that while hidden."), because
  the line would show that someone is in the room, and ADR 0050 says a
  hidden thing cannot be told from an absent one. A listener who cannot see
  the speaker is not a reason to drop the line: a blind player must still
  get it, so the speaker is named as in any channel. Without `Stealth` built
  nothing is hidden and the check does nothing.
- **The party channel is a channel.** `party say <text>` is the command ADR 0033
  left "not decided". The bare `party <text>` is not speech: `party` takes
  subcommands, and an unknown one gets the reply of ADR 0054.
  No party: "You are not in a party." A party line holds no room name, so the
  fog rule of ADR 0031 holds. A party that ends, or a member who leaves, just
  stops getting lines. Nothing is said.
- **Cost.** A channel line walks the online players once. It is bounded by
  `max_players`, and by the one-second apply limit, which a line of a few
  hundred listeners does not reach. A game past that sends in slices with
  `call_out`, as `chardoc` flushes (ADR 0027). Not built until a measure
  asks.
- **GMCP.** Each line also sends `Comm.Channel.Text`, and `Comm.Channel.List`
  goes at login and when a player's channels change (`contracts/gmcp.md`). The
  text is always sent too. The package is a copy for a client's own panel.
- A channel id may not equal a shipped command word or alias (plain or slash
  without the slash), `say`, `tell`, `whisper`, `reply`, `channels`,
  `history` or `ignore`. `check-game` reports
  it, and warns on an id that is a common word.

### 7. Who may speak, ignoring, and history

- **`Living:can_speak(mode, to)`** is a policy with a dull default of `true`.
  Called before any event is made, for a voiced mode only (`say`, `whisper`).
  A silence spell, a gag or a moderator's mute is a status and a game
  override of this method. A refusal is one sentence the hook returns, or
  `texts.cannot_speak` ("You cannot speak."). A mute that should also stop
  `tell` and channels says so in its own hook, by mode.
  Lode ships no mute, because a mute is a policy and it needs the moderation
  policy the roadmap asks for first.
- **Ignore.** `/ignore add <name>`, `/ignore remove <name>` and `/ignore` (the
  list, one sentence). It holds at most `comm.ignore_max` names (default 50),
  by **character name**, saved in the `comm/` document. An ignored character's
  `say`, `whisper`, `tell`, channel and party lines are not delivered to the
  one who ignores, and the speaker is **never told**. The list is also read
  by `Requests` (ADR 0055, `lode/util/requests.lua`): a party invite, a
  party request or a gift offer from an ignored name is refused with the
  same sentence as an opt-out, so the sender learns nothing. This ADR owns
  the list, and `Comm.ignores(who, name)` is the one way to read it.
  Speaking to an ignorer
  looks like speaking to anyone: the line is sent, and an ignorer does not
  hear it. A `tell` is the one mode that answers, and it gives the same
  sentence as `tells off` (part 5).
  An account-wide ignore is not decided here.
- **History.** Each online player has a ring of the last
  `comm.history` (default 50, at most 200) lines they received or sent, in
  memory only, lost at disconnect. `/history [n] [say|tell|<channel>]` says
  the last `n` (default 10, at most 50), **oldest first**, in the format they
  were first heard, with a line of the mode word for a `say` ("Say, Ann: ...")
  so a replayed line is not mistaken for a new one. It is a slash verb, a
  control outside the story (ADR 0054). It answers the roadmap's "Channel
  and tell history". A private line never reaches the store.

### 8. The pipeline and the seal

`comm_send` is the one new kind. `ev.data` is:

    { mode, speaker, plain, heard, lines, target, channel, room,
      audience, voice, overheard, notice, break_hide }

`plain` is the words as typed, cleaned (below), not escaped. `heard` is
the voiced text. `lines` maps a listener to its own words (part 2), empty
by default. Nothing is escaped until `apply`.

| Stage | Lode does | A hook may |
|-------|-----------|------------|
| `base` | finds the audience, the room, the voice, `plain`; `comm_send.breaks_hide` (a tunable default) sets `break_hide` | set a fact (for example a game's own audience) |
| `modify` | respells `heard` by the voice (`comm_send.voice`, a tunable default) | change `heard`, set `lines`, add an overhearer, add a listener |
| `cap` | nothing | tighten |
| `seal` | see below | cancel only |
| `apply` | `Stealth.break` if `break_hide`; then for each listener the name or "Someone", escapes, delivers, writes history, sets the `reply` target, sends GMCP | nothing |
| `after` | noise, the `on_hear` calls, the metric | react |

- **Before the event,** every call of part 10 first checks what needs no
  event: the text is not
  empty, `plain` is at most `comm.max_len` characters (default 240, and over
  it the speaker is told, not cut: "That is too long. Keep a line under 240
  characters."), `can_speak`, `can_tell`, `can_whisper`, the channel being on,
  and the rate. A refusal emits no event and counts `refused`. The rate is
  `comm.rate.<mode>` lines a minute, in memory. The sentence is "You are
  talking too fast." with no wait time, so nothing is timed for a listener.
  The driver's input flood control runs before all this.
- **Cleaning.** `plain` has its control characters and newlines removed, its
  ends trimmed, runs of spaces made one, then `Emoji.expand` (`emoji.md`).
  It is not escaped here. `apply` escapes every text it sends once, after
  the respelling and every hook, so nothing a player types, and nothing a
  voice or a hook writes, can inject markup, and nothing is escaped twice.
- **The seal is Lode code that only tightens.** After every hook, it:
  1. removes every audience member who ignores the speaker, who has a
     `tells` or channel opt-out for this line, or who is deaf when the mode
     has a sound sense;
  2. removes the speaker from their own audience (the speaker's copy is
     built separately);
  3. checks `heard`, each entry of `lines` and each string in `overheard`:
     no control character, no newline, no more `{` or `}` than `plain`
     has, and not over twice `max_len`. On a failure `heard` becomes
     `plain`, and a bad entry is dropped (the listener gets `heard`). This
     is the one length limit: `cap` cuts nothing;
  4. clears `overheard` and `lines` for anyone removed by 1.
  So **no hook, kit or game file can route a line to someone who opted out**,
  and a voice can never inject markup or grow without end.
- `hooks/comm_send/voice.lua` is the tunable default that respells. A game
  removes it with `hook { off = true }` for a world with no accents. The seal
  is not a hook, and the opt-outs cannot be removed.
- **Order in a room.** The listeners are in a fixed order (the order of the
  room's livings). Nothing here depends on it except the history order.

### 9. Settings, texts and metrics

`game/config/comm.lua` over `lode/defaults/comm.lua`:

| Setting | Default | Meaning |
|---------|---------|---------|
| `max_len` | 240 | longest `plain`, in characters |
| `rate` | `{ say = 30, whisper = 20, tell = 20, channel = 12 }` | lines a minute, per speaker and per mode (one value for every channel) |
| `history` | 50 | lines kept for each player (at most 200) |
| `ignore_max` | 50 | names on an ignore list |
| `whisper_notice` | `true` | the room sees that a whisper happened |
| `breaks_hide` | `{ say = true, whisper = false }` | speech ends a hide |
| `noise` | `{ say = 0, whisper = 0 }` | `Stealth.noise` amounts |
| `modes` | see part 1 | `voiced` for each mode |
| `texts.verbs` | the plain words | each verb's word, or `false` for none |

Each number must be a whole number of 1 or more (`breaks_hide` and `noise`
take 0), or the file fails to load with a message.

- **Texts** are data, in `texts` (ADR 0027): the line templates for each mode,
  `someone`, `unknown`, `cannot_speak`, `not_taking_tells`, `no_reply`,
  `too_fast`,
  `too_long`, `channel_off`, `not_in_party`, `cannot_while_hidden`. The
  defaults are neutral words.
- **Metric:** one name, `comm{event}`, with eight values: `say`, `whisper`,
  `tell`, `channel`, `refused`, `overheard`, `ignored` (a listener removed by
  an ignore) and `filtered` (removed by the seal for another reason). No
  speaker, listener, channel id or voice is a label. The `command` metric
  counts each verb already, so a channel's use is not counted again.
  `comm_send` counts in `events{family}` under the noun `comm` (ADR 0020).

### 10. Calls

    Comm.say(speaker, text)          Comm.whisper(speaker, to, text)
    Comm.tell(speaker, to, text)     Comm.reply(speaker, text)
    Comm.channel(speaker, id, text)  Comm.party(speaker, text)
    Comm.on(who, id) -> bool         Comm.set(who, id, bool)
    Comm.ignores(who, name) -> bool  Comm.partial(text, n) -> text
    Comm.history(who, n, filter) -> list of { mode, channel, text }

- Every call returns `ok, reason`. `reason` is the sentence to show. A command
  is a thin file over a call, as `doc/lib/commands.md` describes.
- Policies on `Living`, each with a dull default: `voice()`, `can_speak(mode,
  to)`, `can_tell(to)`, `can_whisper(to)`. Event hook on `Living`:
  `on_hear(data)`.

### 11. Lint

`Lint.register("comm", fn)` reports:

- a channel id that fails the pattern, repeats one, or equals a command word;
- a channel with an unknown `join` role, or `audience = "party"` with no
  parties (a note), or an `audience` that is not one of the four forms;
- a voice with no `verb`, a `verb` over 24 characters or with a brace, a
  `letters` or `words` entry whose result is more than double, and a
  voice whose `fn` grows a 240-character test string past the bound (an
  error);
- a species or a `voice()` override that names an unknown voice;
- a `comm.modes` or `rate` entry for a mode that does not exist;
- a `texts` template with an unknown field or with a `{visual}` block that
  has no `{reader}` twin (the lint of `conventions.md`).

## Builder and player documentation

- **In-game help:** `lib/lode/help/player/talking.md` (say, whisper, tell,
  reply, channels, ignore, history, and the `tells` and `speech_respell`
  preferences), and builder topics `lib/lode/help/builder/channels.md`
  (a channel file) and `.../voices.md` (a voice, and a species `voice`),
  each indexed in `help/builder/index.md`. The builder topics end with
  "See `doc/lib/comm.md`".
- **Repo doc:** `doc/lib/comm.md`, the contract (rules C1 and on). Indexed in
  `doc/documentation_index.md`. Lines are at most 80 characters, and each
  example is loaded by a test.
- `tells` and `speech_respell` go in the "Options Lode ships" table of
  `doc/lib/prefs.md` when built.

## Dependencies and build order

1. **Contract and docs first:** `doc/lib/comm.md` and the two help topics.
2. **Say, tell, whisper, channels, ignore and history.** Needs `chardoc` (ADR
   0027, wave 0) for the opt-outs, and ADR 0020 for the kind. Until the
   pipeline exists, `Comm` runs the same stages in a plain function with the
   same names (as ADR 0033 does for its hooks). `Senses.hears` and
   `Vis.sees` are used **only when built**: with neither, a room hears all
   and names are given. A law runs with each absent.
3. **Voices and the species field.** Needs the ADR 0012 amendment and the
   `voice { }` constructor. Not needed for steps 1 and 2.
4. **The party channel.** Needs ADR 0033. The channel file exists and is
   skipped until then.
5. **Overhearing and the speech noise.** Needs ADR 0051 and ADR 0028 for the
   kit sample. `Stealth.break` and `Stealth.noise` are called only if built.

Each step is shippable alone.

## Consequences

- **No driver change and no efun.** The work is `lode/daemons/comm.lua`, the
  commands, the `channel { }` and `voice { }` constructors, a `voice` field in
  the species schema, a default hook, the preferences, the lint, the kit
  samples, help and a contract.
- **Contracts change first** (`AGENTS.md`): `doc/lib/comm.md` is the contract.
  GMCP already names the two packages.
- **Other ADRs are amended.** ADR 0012 and `doc/lib/species.md`: an optional
  opaque `voice` field. ADR 0033: `party say` is decided here, and a held
  member is skipped. ADR 0027: the vocabulary gets **channel** (a named chat
  line with members) and **voice** (a species' way of speaking); `comm_send`
  is on its closed list of kinds (ignore, deafness, languages and hiding are
  rules from outside the speaker); the metric name `comm{event}`;
  and a row in the build order. ADR 0052: a `say` is a `sound` line sent by
  `Comm`, not by `tell_room`, with the same `Senses.hears` test. ADR 0038:
  an NPC's `say` goes through `Comm.say`.
- **Today's global chat changes.** The bare line reached every player. It now
  gets a typo reply (ADR 0054), and speech is `say` or `'`. The `ooc` channel
  is the server-wide line. The
  change is stated in the help and the `first-hour` tutorial.
- **Privacy:** no private line is stored or audited. History is memory only
  and gone at disconnect. A moderation log, a snoop and a mute need a policy
  first (`doc/roadmap.md`), and nothing here blocks one: the `comm_send`
  `after` stage is the place, and it sees `plain`.
- **`Cmd` changes first** (`doc/lib/commands.md`, `lode/cmds/cmd.lua`):
  shipped verbs take their word from `texts` and may be `false` (ADR 0050,
  Consequences), and verbs added with `Cmd.add` are kept across
  `Cmd.reload()`, so channel verbs survive a reload.
- Needs a lexlegis law with a model of players, a room, ignores, opt-outs,
  deafness, hiding and a party:
  - a `say` reaches exactly the livings in the room who can hear, and the
    speaker hears their own plain words;
  - a deaf living gets no `say` or `whisper` and still gets a `tell`, a channel
    line and a party line; a blind one gets all;
  - a line never reaches a character who ignores the speaker, has `tells` off,
    has the channel off or may not join it, whatever a hook adds;
  - a `whisper` reaches only its target, plus an overhearer a hook named, and a
    deaf or ignoring overhearer is removed; the room's notice never holds the
    words and goes only to those who can see the speaker;
  - `Comm.partial` gives the same output for the same input and keeps the
    order of the words;
  - a respelled text never grows past the bound, never holds a brace or a
    control character, and falls back to `plain` on a bad voice;
  - a reader-mode client gets `plain`, and the verb, in every voiced line;
  - `tell` to a link-dead or absent character gives one sentence, and to an
    ignorer gives the same sentence as `tells off`;
  - a hidden speaker is not heard as "Someone" (the hide ends first, in
    `apply`, before the names are chosen), and a dark room gives "Someone"
    and never a name;
  - a `lines` entry reaches only its listener, and a bad one is dropped by
    the seal; a voice that adds a brace falls back to `plain`; every text
    is escaped exactly once;
  - `looc` reaches exactly the other players in the speaker's room who
    have it on, including a deaf one, never a listener in another room,
    and a hidden speaker is refused and emits no event;
  - a channel the character may not join is not listed, not suggested,
    and answers with the unknown-input reply;
  - a party invite or gift offer from an ignored name is refused with the
    opt-out sentence (ADR 0055);
  - a party line reaches the other present members, never the speaker and never
    a held member, and holds no room name;
  - the rate limit refuses the line after the limit, without a wait time, and
    refusals send no event;
  - channels: an id that is a command word is reported; only choices are saved;
    a new default channel turns on for one who never chose; a `join` that
    rises stops delivery; a character who is off cannot speak on it;
  - history: oldest first, at the ring size, per player, never saved;
  - a character deleted has its `comm/` document deleted (ADR 0030);
  - nothing is stored for a private line, and the audit holds no text.
  It runs with no kit, the fantasy kit and the cyber fixture kit, and with
  each soft dependency absent. It is checked with mutation tests through
  `scripts/capped` (`AGENTS.md`).
- **Accessibility:** one sentence for each line, in one order (who or what
  channel, then the words); a fixed length limit; the plain words and the
  spoken verb in reader mode, with the respelling for the screen only; every
  line available again with `/history`; a channel that can be turned off, and a
  `tell` that a channel can never bury; no timer text, no colour as meaning,
  no brackets; GMCP never replaces the text.

## Not decided here

- **Languages.** Whether a listener understands a voice. The seam is
  `ev.data.lines`, set by a `modify` hook and checked by the seal (part 2).
- **Shout, yell and distance.** A sound in the next room. ADR 0052 has the
  same gap. `Comm` is one room for `say`.
- **Directed say** (`say to Bo ...`) and **poses**. Emotes are decided in
  ADR 0058, as a fifth mode of `Comm`.
- **Away or busy notes** on a `tell`, and **mail** to an offline character.
- **Moderation:** a mute, a word filter, a report of a line, a moderator's
  view of private text. These need the moderation policy of the roadmap. The
  seams are `can_speak`, a `seal` that cancels, and `after` on `comm_send`.
  A model filter is a game hook that calls `decide` (ADR 0009) and is advice
  only.
- **An account-wide ignore**, so an alt is ignored too.
- **Channel moderators, bans and invitations** for a private channel beyond
  `join` and `can_join`.
- **Saving history** across a reboot. It would be a stored private line.
- **A Discord or IRC bridge.** The roadmap keeps it for a later API.
- **Voice chat.** ADR 0052 has the same gap.
