# Documentation index

Every document under `doc/` (the root `README.md` is the front door), with what it holds and when to read it. Paths are relative to `doc/`.
For the folder layout and the Wheal/Lode names, see `README.md`.

| Filename | Summary | Questions it answers, and when to read it |
|---|---|---|
| [README.md](README.md) | The names (Wheal is the driver, Lode is the lib) and a tree of the doc folder. | Where does a doc live? Read first, when you are new. It may lag behind this index. |
| [documentation_index.md](documentation_index.md) | This file. | Which doc answers my question? Read before you search. |
| [roadmap.md](roadmap.md) | What is built, under way and planned, with rough sizes and which side (driver or lib) each item lives on. | What is done? What comes next? Is X planned? Read before you propose or start a feature. |
| [contributing.md](contributing.md) | How to work on Wheal: `just` recipes, lint, hooks, tests, commits. | How do I run, test or commit? Read before your first change. |
| **Decisions (adr/)** | | |
| [adr/0001-own-language.md](adr/0001-own-language.md) | Superseded. Why we once chose our own LPC-like language, with the alternatives compared. | Why not our own language? Read only for the alternatives analysis. |
| [adr/0002-persistence-backend.md](adr/0002-persistence-backend.md) | SQL database: SQLite in dev, Postgres in prod. | Why SQL and not files? Read before you change storage. |
| [adr/0003-gopher-lua.md](adr/0003-gopher-lua.md) | The lib runs on Lua through gopher-lua. Supersedes 0001. | Why Lua? What are the VM limits and trade-offs? Read before you change the runtime or the sandbox. |
| [adr/0004-semantic-output-markup.md](adr/0004-semantic-output-markup.md) | The lib writes semantic markup. The driver renders it for each client. | Why does the lib never write escape codes? Read before you touch output or accessibility. |
| [adr/0005-own-migration-runner.md](adr/0005-own-migration-runner.md) | A small migration runner of our own, for SQLite and Postgres. | How do schema changes ship? Read before you add a table or migration. |
| [adr/0006-accounts-and-login.md](adr/0006-accounts-and-login.md) | One account with several characters, login, roles, and the phase 1 and phase 2 split. | Why is login shaped this way? What is planned for external identity? Read before you change accounts. |
| [adr/0007-declarative-builder-code.md](adr/0007-declarative-builder-code.md) | Builder code stays declarative and close to boilerplate. | Why do builders write `room { ... }` and not classes? Read before you change the builder layer. |
| [adr/0008-llm-access.md](adr/0008-llm-access.md) | Accepted, phase 1 built. LLM access through a dedicated efun, with limits, budgets and the questions that stay open. | Why is `llm_complete` shaped this way? What was decided and what is left? Read before you change it. |
| [adr/0009-system-one-decision-models.md](adr/0009-system-one-decision-models.md) | Accepted, adapter unverified. A `decide` efun for fast, non-generative models that return typed answers. | How do moderation or triage use small models? What do we not know about the providers? Read before you change `decide`. |
| [adr/0010-object-model.md](adr/0010-object-model.md) | The driver owns identity and containment. The lib owns everything else. | Why is the object model split this way? Read before you change environment, inventory or `destruct`. |
| [adr/0011-lode-and-game-split.md](adr/0011-lode-and-game-split.md) | Accepted and built. Lode is shipped and replaced as a whole. The game owns `game/` and extends by inheritance, registration and config overlay. | Why are there two directories? Why can a game not shadow a Lode file? Read before you change the layout or the master. |
| [adr/0012-species-and-worn-gear.md](adr/0012-species-and-worn-gear.md) | Built. Species, opaque tags and worn gear in `std`: why the body is a lib detail, state lives on the item, and `std` stays genre-neutral. | Why is the body model shaped this way? What is deferred? Read before you change species, tags or wearing. |
| [adr/0013-calendar-and-clocks.md](adr/0013-calendar-and-clocks.md) | Built. Calendars as data, clocks as derived state, the year as a calendar property, accuracy as a ceiling. | Why is game time shaped this way? What is decided and what is left? Read before you change calendars, clocks or the Time daemon. |
| [adr/0014-areas.md](adr/0014-areas.md) | Built. An area is a `std` concept with an optional `area.lua`, opaque world and owner. | Why do rooms get an area? What does `std` store and never read? Read before you derive anything from an area. |
| [adr/0015-player-stats.md](adr/0015-player-stats.md) | Proposed. Player stats and achievements as an optional lib daemon: named counters, one protected saved document per character, batched flushes. | Is stats a driver feature? How do counters survive restarts without flooding the store? Read before you build or change stats. |
| [adr/0016-timed-actions.md](adr/0016-timed-actions.md) | Proposed. A shared timed action in `std` for spells, skills and crafting: ticks, built-in and raised interrupts, hooks, who counts the ticks. | How does a spell take several ticks? What interrupts it? Read before you build spells, skills or any action that takes time. |
| [adr/0017-pulses-and-item-heartbeats.md](adr/0017-pulses-and-item-heartbeats.md) | Proposed. Named pulses counted in heartbeats, spread over any interval, with caps and lazy catch-up, so a game defines regen and items and gear can take part. | How does a game get regen ticks? How do NPCs and items receive heartbeats without costing too much? Read before you build regen, pulses or heartbeat hooks. |
| [adr/0018-reputation.md](adr/0018-reputation.md) | Proposed. Reputation as an optional lib daemon: game-defined measures, standing per nested area that bubbles up at a reduced effect, bands and titles, a one-line author API (acts, conditions, hooks), overrides that merge by id, an optional starter kit and text-as-data, one protected saved document per character, ordered batched flushes and lazy decay. | Is reputation a driver feature? How do measures that go down survive restarts without flooding the store? Read before you build or change reputation. |
| [adr/0019-religion.md](adr/0019-religion.md) | Proposed. Religion as a lib daemon on top of reputation: game-defined pantheons and gods as forces, favor and grace, following several gods only if they are all allied, boons by band, rites as timed actions, clergy ranks granted only by a skill, automatic wrath, and optional avatars that are ordinary monsters. One file for each god, defaults so a god needs two fields, and overrides that merge by id. | How does a game make religion a power source? Which gods may a character follow together? Read before you build or change religion, ranks or avatars. |
| [adr/0020-event-pipeline.md](adr/0020-event-pipeline.md) | Proposed. One event pipeline in the lib: open kinds, fixed stages, one file per named hook that an author adds, replaces or removes, and one place that writes state. | Can an author change what a key event does without editing Lode? Where does a hook go, and who writes state? Read before you add a hook point to a system. |
| [adr/0021-equipment-grades.md](adr/0021-equipment-grades.md) | Proposed. Eleven named equipment grades, one for each band of item levels, as game data with the names in an optional fantasy kit. The grade word shows in every item line. Read before you add item levels or item quality. |
| [adr/0022-item-condition.md](adr/0022-item-condition.md) | Proposed. Item durability and condition: changes only by events, a broken item counts for zero stats, and repair is a skill (armor, jewelry, weapons). Stacks have none. Read before you add item wear or repair. |
| [adr/0023-stacks-and-materials.md](adr/0023-stacks-and-materials.md) | Proposed. Stackable items, and materials as game data with numeric properties that map to named tiers for display. |
| [adr/0024-recipes-and-crafting.md](adr/0024-recipes-and-crafting.md) | Proposed. Recipes as data files, crafting as a timed action, and item quality taken from the properties of the inputs. |
| [adr/0025-salvage.md](adr/0025-salvage.md) | Proposed. Salvage turns items into materials and always loses something: a clamped yield rate, a quality loss, and a preview before anything is destroyed. |
| [adr/0026-sockets-and-sets.md](adr/0026-sockets-and-sets.md) | Proposed. Sockets that hold other items, and sets whose bonuses depend on how many pieces are worn, both as hooks with no genre words. |
| [adr/0027-kits-and-shared-rules.md](adr/0027-kits-and-shared-rules.md) | Proposed. The kit layer (`lode/kits/<genre>/`), the shared per-character document helper, the vocabulary, the item line and the metric budget. |
| [adr/0028-gear-effects.md](adr/0028-gear-effects.md) | Proposed. Gear that acts on its wearer: passive grants such as flying, carried hooks, and tick hooks such as regeneration. |
| [adr/0029-gated-exits.md](adr/0029-gated-exits.md) | Proposed. Exits that need a reputation band, an effect or a tag, with a spoken refusal. |
| [adr/0030-delete-object.md](adr/0030-delete-object.md) | Proposed. A driver `delete_object` efun, so a deleted character's saved documents are really deleted. |
| **Contracts (contracts/): the driver and lib boundary** | | |
| [contracts/efuns.md](contracts/efuns.md) | Every function the lib may call on the driver: arguments, returns, errors. | What does efun X do? Is there an efun for Y? Read when you write lib code, or add an efun (keep it in step with the Go list). |
| [contracts/applies.md](contracts/applies.md) | The functions the driver calls on the master object, and their limits. | When does the driver call my code? What happens on error or timeout? Read when you write or debug the master object. |
| [contracts/master-object.md](contracts/master-object.md) | The optional `valid_*` hooks and the master object's duties. | How do I guard keys or connections? Read when you add a protection hook. |
| [contracts/object-model.md](contracts/object-model.md) | Source of truth for clone, blueprint, environment, inventory, `destruct`, saving and rebuild. | How do objects live, move and persist? Read before you change anything about objects. |
| [contracts/accounts.md](contracts/accounts.md) | Accounts, characters, login flow, reconnect rules, admin `/reset`. | How does login work exactly? Read before you change accounts or login. |
| [contracts/gmcp.md](contracts/gmcp.md) | GMCP package names, JSON shapes, limits, plain-text fallbacks. | What do we send a GMCP client, and what text goes with it? Read when you add or change a package. |
| [contracts/bugs.md](contracts/bugs.md) | The contract for player bug reports: keys, lifecycle, forwarding. | What must the bug system do? Read before you change `lib/lode/daemons/bugs.lua`. |
| [contracts/llm.md](contracts/llm.md) | The `llm_complete` efun: request, delivered results and error codes, the `valid_model` hook, limits, and the rule that a reply is untrusted. | What can the lib ask a model and what comes back? Read before you use or change `llm_complete`. |
| [contracts/decide.md](contracts/decide.md) | The `decide` efun: typed questions, answers with probabilities, error codes, `local_only`, the `valid_model` hook, and the rule that an answer is advice. | What can the lib ask a decision model and what comes back? Read before you use or change `decide`. |
| [contracts/mail.md](contracts/mail.md) | The outbound mail sender. It sends through `http_request`. | What can `Mail.send` do and refuse? Read before you use or change mail. |
| **Driver (driver/): how the driver works inside** | | |
| [driver/architecture.md](driver/architecture.md) | Threading model: one game-loop goroutine, I/O goroutines, channels, shutdown, event types. | Where does code run? Why are there no locks in the lib? Read before you add a goroutine or channel. |
| [driver/runtime.md](driver/runtime.md) | The `vm` package: `Runtime` and `Host`, the only place driver and lib meet. | How does the driver call the lib, and the lib the driver? Read before you add an apply or efun. |
| [driver/networking.md](driver/networking.md) | Connections, telnet negotiation, GMCP, MCCP, MSSP, NAWS, EOR, limits. | How does a client connect and what do we negotiate? Read when you debug a client or add a protocol. |
| [driver/output.md](driver/output.md) | Markup, client profiles, the renderer, reader mode. | How does `{red}` become bytes? What is reader mode? Read when you change output. |
| [driver/persistence.md](driver/persistence.md) | The `Store` interface, SQLite and Postgres portability rules, key rules. | How is data stored and what may a key look like? Read before you change storage code. |
| [driver/operations.md](driver/operations.md) | Metrics (driver and lib, including command counts), `/healthz`, error reporting to Sentry, safety flags. | How do I monitor or tune a running server? Read when you deploy or debug in production. |
| [driver/http.md](driver/http.md) | The `http_request` efun: allow-list, secrets, SSRF guard, limits. The LLM gateway has its own efun and settings (`driver/llm.md`). | How do I let the lib call a web service safely? Read when you configure or change outbound HTTP. |
| [driver/llm.md](driver/llm.md) | Operator guide to LLM access: the `-llm-config` file, limits, the daily budget and its table, secrets, privacy, metrics. | How do I turn on and limit the model? What does it cost and log? Read when you configure or change LLM access. |
| [driver/idp.md](driver/idp.md) | Operator guide to external identity: the `-idp-config` file (OIDC and LDAP), host rules, limits, metrics, and the `wheal operator` command. | How do I let players sign in with a provider or directory? How do I get a locked-out admin back in? Read when you configure or change `idp_*`. |
| [driver/decide.md](driver/decide.md) | Operator guide to `decide`: the `decide` section of the `-llm-config` file, the guessed wire format (unverified), budget, `local_only`, metrics. | How do I turn on a decision model such as Jev or Kev? What is unverified? Read when you configure or change `decide`. |
| [driver/laws.md](driver/laws.md) | Laws (lexlegis): rules checked over random call sequences. | How do I write a law? What does a pass mean? Read when you test the loop, store or protection code. |
| **Lib (lib/): how the standard lib is built and used** | | |
| [lib/conventions.md](lib/conventions.md) | Lib rules: programs, inheritance, state, paths, what `std` may and may not own, output, the accessibility checklist, bug reports. | How do I write lib code? What belongs in `std`? Read before you write or review lib code. |
| [lib/first-hour.md](lib/first-hour.md) | Built. A tutorial for a new author: start the server, add rooms, an item, an NPC and a command, change a setting, check the game. A test plays it. | How do I make my first game? What is possible? Read first, when you start a game on Lode. |
| [lib/lint.md](lib/lint.md) | Built. `just check-game`: what the game check loads and reports, and the small registry other systems use to add their own checks. | How do I find the mistakes in my game? How does a system add a linter? Read when you check a game or add a system with settings. |
| [lib/layout.md](lib/layout.md) | The `lode/` (shipped) and `game/` (yours) split, how a game extends Lode, and how to upgrade. | Where does my game code go? How do I change a setting or add a command without editing Lode? Read before you start a game on Lode. |
| [lib/traits.md](lib/traits.md) | Traits (`uses`) versus `inherit`, and the `lode/std/persistent` trait. | How do I share behaviour? How do I save an object's state? Read when you add a class or saved state. |
| [lib/objects.md](lib/objects.md) | Builder guide to rooms, items and NPCs in the `room { ... }` style. | How do I make a room, item or NPC? Read when you build an area. |
| [lib/accounts.md](lib/accounts.md) | The finished accounts system, its config and override points. | How do I set up or change accounts? Read when you operate or customise login. |
| [lib/bugs.md](lib/bugs.md) | Operator and wizard guide to `/bug`, `/typo`, `/idea` and `/bugs`. | How do players report, and how do wizards handle reports? Read when you run the bug system. |
| [lib/llm.md](lib/llm.md) | Builder guide to `lode/daemons/llm.lua`: asking a model with player text kept apart, an escaped reply and a fixed fallback. | How do I call the model safely from lib code? Read before you add NPC dialogue or any model use. |
| [lib/mail.md](lib/mail.md) | How to turn on the mail sender and pick a provider. | How do I enable mail? Read when you set up outbound email. |
| [lib/texts.md](lib/texts.md) | Help topics and static screens (welcome, motd, goodbye) as text files, with `game/` over `lode/`. | How do I add or change help? How do I change the welcome screen? Read when you write help or set up a site. |
| [lib/box.md](lib/box.md) | Builder guide to `lode/util/box.lua`: bordered boxes with a title, styles, and how they look for each client. | How do I draw a box around text? What does a screen reader get? Read when you write output with a border. |
| [lib/prefs.md](lib/prefs.md) | Player preferences: the `Prefs` schema, `/pref`, the prompt template and fields, game defaults, and how old `/prompt` and `/brief` data moved in. | How do I add a player option or a prompt field? Read when you add a setting a player can change. |
| [lib/theme.md](lib/theme.md) | Colour themes: roles, presets, the colour words, `Theme.paint`, `/colour`, and copying between characters. | How do I let players recolour output? How do I add a role or a preset? Read when you write output a player may want to colour. |
| [lib/modal.md](lib/modal.md) | Builder guide to asking a player a question: `Menu.pick` for a numbered list, and `Modal` for the player's next line as an answer. | How do I ask the player to pick something or confirm? Read when you write a choice, a shop or a confirmation. |
| [lib/species.md](lib/species.md) | Built, with wearing and saving (see slots.md). Species and tags: the definition format, composition from a base, shipped bases, game species, and genre neutrality. | How do I give a creature a body and tags? How do I compose a monster? Read when you add a species or a creature type. |
| [lib/slots.md](lib/slots.md) | Built, with the `covers` field and the verbs. Slots, layers, the `covers` grammar, wearing rules, hooks and the saved form. | How does an item say what it covers? How is worn state kept and saved? Read when you add wearable items or change wearing. |
| [lib/emoji.md](lib/emoji.md) | Builder guide to `{emoji:name}`, `Emoji.expand` for player shortcodes, the width rule and the `emoji` option. | How do I put an emoji in text? How do player `:smile:` codes stay safe? Read when you write chat or text with emoji. |
| [lib/areas.md](lib/areas.md) | Built. The `area.lua` file: fields, how the area of a room is found, defaults and the API. | How does an area say which world it is in? Read when you group rooms or bind them to a clock. |
| [lib/calendar.md](lib/calendar.md) | Built. The contract for calendars, clocks, accuracy levels, the saved `time/clocks` document, `/time`, events and metrics. | How do I add a calendar or a world's clock? How exact is the time shown? What is saved and what is emitted? Read before you build or change the calendar. |
| [lib/commands.md](lib/commands.md) | Built. Commands as one file each in `cmds/<role>s/`, the `command` ancestor, aliases, audit and metrics. | How do I add a command for a role? Where do I log or count every command? Read when you add or change a command. |
| [lib/encounter.md](lib/encounter.md) | Built. The encounter clock's saved pace (`pace` preference, `/pace`, how a change lands), the kept reports and `/last` and `/report`, the rules for a fighter whose player is gone and link dead: a dropped player in a fight is kept, returns, or is let go. | How does a player's pace reach the fight? What happens to a fighter that disconnects or quits? How is the round report sent? What is not built? Read before you build combat commands or touch the disconnect path. |
| [lib/report.md](lib/report.md) | Built. The round report kit in `lode/util/report.lua`: `self:event{...}`, the word budget, order and cuts, the tail, wrapping to the client width, the `report_length` setting, the errors for a bad event, `Report.check` and the reader test kit. | How do I write fight text a screen-reader player can follow? How long may a report be? What is not built? Read before you write fight messages or change the report. |
| [lib/editor.md](lib/editor.md) | Lua editor setup: `.luarc.json`, efun stubs, `just lua-check`. | How do I get completion and checks in VS Code? Read when you start writing lib code. |
| **Product requirements (prd/)** | | |
| [prd/tactical-combat.md](prd/tactical-combat.md) | Draft. What optional ranged and tactical combat should be like for players and authors: battle map, groups and party rows over feet, two-speed encounter clock, text-first view. | What should combat feel like? What is in and out of scope? Read before you design or build combat. |

## How to regenerate this file

Regenerate when a doc under `doc/` is added, renamed, removed or changes what it covers.

1. List the docs: `find doc -name '*.md' | sort`. Skip nothing except files outside `doc/`.
2. For each file, read the title and the first paragraph, and skim the headings. Read more if the
   opening does not say what the file holds.
3. Write one row per file, in the folder order above: top level, `adr/`, `contracts/`, `driver/`, `lib/`.
   Keep the bold group rows.
4. Fill the three columns:
   - **Filename:** the path relative to `doc/`, as a link.
   - **Summary:** what the file contains, in one sentence. Say its status when it is not built
     or not accepted (for example "Proposed", "Superseded").
   - **Questions it answers, and when to read it:** the questions a reader would have when this file
     is the right place to look, then the moment to open it (for example "before you change X").
     Write it from the reader's need, not from the file's headings.
5. Do not copy rules or numbers into the table. Link to the file and let it hold the detail.
6. Check that every file from step 1 has a row, and every row's file exists.

Read receipt: V9TCDDH5
