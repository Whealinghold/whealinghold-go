# Documentation

**Wheal** is the driver (`driver/`, binary `wheal`). **Lode** is the standard lib (`lib/`).

```
doc/
  README.md              this index
  roadmap.md             what is built, under way and planned
  contracts/             the driver <-> lib boundary (source of truth)
    efuns.md             driver functions the lib may call: name, args, returns, errors
    applies.md           lib functions the driver calls: master object, create, init, heart_beat
    master-object.md     what the master object must provide (connect, valid_* hooks)
    gmcp.md              GMCP packages, JSON shapes, naming, limits, client messages
    accounts.md          accounts, characters, login, admin reset (phase 1 built)
    bugs.md              player bug reports: keys, lifecycle, forwarding (built)
    object-model.md      object lifecycle: clone, blueprint, destruct, environment, inventory, saving and rebuild, decisions (built)
    lib-layout.md        required lib paths and file conventions
  driver/                how the driver works inside
    architecture.md      packages, goroutines, the single-threaded game loop
    networking.md        connections, input/output flow, telnet handling
    laws.md              random-sequence laws (lexlegis) and how to write them
    output.md            markup, client profiles, the renderer, screen-reader support
    persistence.md       Store interface, SQLite/Postgres portability rules
    runtime.md           the vm package interface and the runtime behind it (Lua)
    operations.md        metrics, health check, error reporting to a tracker, flags
    idp.md               external identity (OIDC, LDAP) and the operator command: config, limits, flags
    http.md              the outbound http_request efun: policy, secrets, limits, flags
  lib/                   how the mudlib is organised
    first-hour.md        tutorial: your first game in an hour (built)
    lint.md              `just check-game` and the linter registry (built)
    layout.md            lode/ (shipped) and game/ (yours): where code goes, how to extend, how to upgrade
    conventions.md       naming, directory structure, coding style
    domains.md           domain and wizard structure
    accounts.md          the standard accounts lib: settings, /quit, /reset, override points
    bugs.md              /bug /typo /idea and /bugs: wizard and operator guide (built)
    traits.md            traits (`uses`) and the persistent-state trait
    texts.md             help topics and static screens as text files: game/ over lode/
    emoji.md             emoji tags and :shortcodes:
    box.md               bordered boxes with a title (lode/util/box.lua)
    prefs.md             player preferences: Prefs, /pref, the prompt template
    theme.md             colour roles, presets and /colour
    modal.md             ask the player a question: Menu.pick and Modal (next line is the answer)
    species.md           species and tags: a body and opaque tags, composed from a base (built)
    slots.md             slots, layers and `covers`: what an item covers and how wearing works (wearing built)
    commands.md          commands by role, one file each, the ancestor class
    areas.md             `area.lua`: what an area is, its world and clock (built)
    calendar.md          calendars, clocks, accuracy, `/time`, saved clocks, events, metrics (built)
    encounter.md         the encounter clock: the saved pace, /pace, /last, /report and link dead (built)
    report.md            round reports: the word budget, order, cuts, wrapping, the reader kit and the reader test (built)
    npc.md               NPC contract: spawn, reset, routines, packs, loadout, loot points, corpses, attention (proposed)
    vis.md               light, sight, hidden things, stealth and blind/deaf senses: the contract (proposed)
    comm.md              say, whisper, tell, channels, voices: the contract (proposed)
    who.md               who, titles, badges: the contract (proposed)
    objects.md           builder guide: rooms, items and NPCs in the `room { ... }` style (designed)
  prd/                   product requirements: what a feature should do for its users
    tactical-combat.md   optional ranged and tactical combat (draft)
  contributing.md        working on Wheal: lint, hooks, tests, commits
  adr/                   one short file per decision: NNNN-title.md
    0001-own-language.md        superseded by 0003
    0002-persistence-backend.md
    0003-gopher-lua.md
    0004-semantic-output-markup.md
    0005-own-migration-runner.md
    0006-accounts-and-login.md
    0007-declarative-builder-code.md
    0008-llm-access.md
    0009-system-one-decision-models.md
    0010-object-model.md        driver owns identity and containment, lib owns policy
    0011-lode-and-game-split.md Lode ships, the game owns lib/game/
    0012-species-and-worn-gear.md species, opaque tags and worn gear in std
    0013-calendar-and-clocks.md calendars as data, clocks as derived state (built)
    0014-areas.md               areas and `area.lua` in std (built)
    0015-player-stats.md        player stats and achievements as a lib daemon (proposed)
    0016-timed-actions.md       spells and skills that take ticks, in std (proposed)
    0017-pulses-and-item-heartbeats.md  regen ticks, item heartbeats, gear contributions (proposed)
    0018-reputation.md          reputation measures, places and titles as a lib daemon (proposed)
    0019-religion.md            pantheons, gods, favor, rites and clergy ranks as a lib daemon (proposed)
    0020-event-pipeline.md      open event kinds, stages and named author hooks (proposed)
    0021-equipment-grades.md    eleven named item grades by level band (proposed)
    0022-item-condition.md      item condition by events, broken items and repair skills (proposed)
    0023-stacks-and-materials.md stackable items and materials with tiers (proposed)
    0024-recipes-and-crafting.md recipes as data and crafting by timed action (proposed)
    0025-salvage.md             salvage always loses something (proposed)
    0026-sockets-and-sets.md    sockets and set bonuses as hooks (proposed)
    0027-kits-and-shared-rules.md  kits, shared documents, vocabulary, item line (proposed)
    0028-gear-effects.md        gear grants, carried hooks and tick hooks (proposed)
    0029-gated-exits.md         exits that need a band, an effect or a tag (proposed)
    0030-delete-object.md       a real delete efun for saved keys (proposed)
    0031-maps-and-room-ids.md   maps, room ids, fog of war, Mudlet and web (proposed)
    0032-quests-and-the-helper.md  quests, and an optional helper that says the next command (proposed)
    0033-parties.md             parties: invite, kick, leader succession, memory only (proposed)
    0034-doors-locks-and-keys.md  doors on exits, locks, keys and ways through (proposed)
    0035-currencies-and-wallets.md  currencies with units, wallets, exchange, weight, theft (proposed)
    0036-banks.md               banks, accounts, ATMs, transfers, fees, a 60-day ledger, statements (proposed)
    0037-time-zones.md          UTC storage, a player time zone, and the Dt stdlib (proposed)
    0038-npc-lifecycle-and-behaviour.md  NPC spawn, lazy area reset, routines, packs, skills by tag (proposed)
    0039-npc-loadout-loot-and-corpses.md  loadout, pools, loot points and cap, drops, corpses (proposed)
    0040-combat-damage-and-death.md  meters, combat events, death, credit (proposed)
    0041-limb-damage-and-severing.md  optional limbs, aimed hits, severing (proposed)
    0042-damage-types-and-defenses.md  damage types as data, defenses as grants (proposed)
    0043-damage-over-time.md    poison, burn and bleed as statuses (proposed)
    0044-damage-pipeline-and-mitigation.md  hookable damage, shields, traces (proposed)
    0045-skills.md              skills and spells as data with phases (proposed)
    0046-shops-vendors-and-economies.md  shops, prices, economies (proposed)
    0047-weight-capacity-and-interaction-hooks.md  weight, capacity, item hooks (proposed)
    0048-item-forms.md          equippable, wearable, wieldable, container forms (proposed)
    0049-consumables.md         food, drink and one-use items (proposed)
    0050-visibility-light-and-hidden-things.md  light, sight ranges, hidden exits and items (proposed)
    0051-stealth-cover-and-attention.md  cover, attention states, casing (proposed)
    0052-blinding-and-deafening.md  blind and deaf grants, senses, combat exposure (proposed)
    0053-communication.md       say, whisper, tell, channels, voices, ignore (proposed)
    0054-unknown-input.md       a typo reply for a line no command takes (proposed)
    0055-giving-and-receiving.md  give to NPCs and players, wants, origin, offers (proposed)
    0056-virtual-room-servers.md  wilderness rooms from a grid and symbols (proposed)
    0057-pronouns-and-gender.md  pronoun sets, gender, player choice (proposed)
    0058-emotes.md              one emote command, groups, adverbs, targets, freeform (proposed)
    0059-who-titles-and-badges.md  who, fields, titles, badges, colour as decoration (proposed)
    0060-object-targeting.md    all, numbers, except, tags as target words (proposed)
```

## Rules

- `contracts/` is the source of truth. If code and contract disagree, one of
  them is a bug. Change the contract first, then the code.
- Each efun and apply gets one entry with: signature, behaviour, errors, and
  an example.
- A decision that is costly to undo gets an ADR: context, decision,
  consequences. Do not rewrite old ADRs. Add a new one that supersedes them.
- Create a file when it has content. This tree is the plan, not a set of
  empty stubs.

## CI and vulnerability scanning

`.github/workflows/ci.yml` runs on every push and pull request to `main`: gofmt,
`go vet`, golangci-lint, `go test -race ./...` (with a Postgres service, so the
store tests and the laws run on Postgres too), a build of `cmd/wheal`, and
`govulncheck`. Run the same checks locally with `just lint`, `just test-postgres`
and `just vuln`. See `contributing.md` for the whole workflow.
