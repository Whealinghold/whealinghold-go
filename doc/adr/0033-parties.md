# ADR 0033: Parties

Status: proposed. Nothing is built. Owner: Andy.

## Context

A party is a set of players who act together: they share quest credit
(ADR 0032), fight as one group (the tactical combat PRD), and talk to each
other. `doc/lib/conventions.md` already names it as the example of what `std`
may own ("who is in a party, who leads it, who invited whom"). No party code
exists.

Facts we checked:

- **A party is not a fight.** A player may be in a party and stay in town
  while the others fight. So membership cannot depend on an encounter, and
  an encounter holds only the members who join it.
- `doc/prd/tactical-combat.md` (draft) has groups with a leader, a formation
  of rows and a facing (R45 to R52). Feet are the truth, and a row is worked
  out from position and never stored (R47, R49). A party is the usual source
  of a group, but a monster pack and a lone fighter are groups with no party.
- ADR 0032 reads the party only through `Quests.party_of`. This ADR gives
  that call its real source.
- `std` owns **relationships and events**. The game owns quantities and
  rules (`doc/lib/conventions.md`). A party size limit is a policy with a
  dull default, not a rule of play.
- A setting a player can change is a preference (`doc/lib/prefs.md`). An
  invite is a message to another player, so it needs a way to be refused.
- ADR 0031 fog rule: a message never holds the name of a room the character
  does not know. A roster that says where each member is must obey it.
- **Death is a rule of play,** so `std` cannot decide it
  (`doc/lib/conventions.md`). A party that follows a leader who may be dead
  must ask a hook what "down" means.
- `Living:go` resolves an exit and moves. ADR 0029 gates exits there, and
  gates only `via = "exit"`. A follower must pass the same gates, so it must
  walk the exit and never teleport.
- Genre words (`tank`, `healer`) belong in a kit, not in Lode code or
  defaults (ADR 0027). A game with no kit must still work.
- **A dropped connection destructs the character outside a fight.**
  `Master:disconnect` keeps a character (link dead) only while a fight holds
  it (`doc/lib/encounter.md`, "When a player drops"). So with no grace, one
  network drop in town would end a membership, and take the lead from a
  leader. Players on weak connections would lose their party most.

## Decision

One `std` relationship: a party is a leader and an ordered list of members.
It lives in memory only. It knows nothing of combat, rows, feet or quests.

### 1. The rules

- A player is in **at most one** party.
- **Anyone in a party may invite** by default. The hook
  `can_invite(party, by, who)` (default `true`) lets a game allow only the
  leader, or anyone it likes. A player in no party who invites makes a new
  party and is its leader (`party` is `nil` in the hook). So two players
  with no party form one by the first invite being accepted.
- **Only the leader may kick** by default. The hook `can_kick(party, by,
  who)` (default: `by` is the leader) lets a game widen or narrow that. A
  member may always leave. **A leader can never be kicked**: `std` checks
  this before it asks the hook, so no game rule can break it.
- A party has **two or more** members. When the count falls to one the party
  ends, and the last member is told.
- **Leader succession.** When the leader leaves, or leaves the world, the
  hook `next_leader(party)` names the new leader from the members left. The
  default is the member who joined earliest. Everyone hears one sentence. A
  hook that names no member, or one who is not in the party, is logged and
  the default is used, so a party always has a leader.
- **Settings** in `game/config/party.lua` over `lode/defaults/party.lua`:
  - `party_max` (default 6), with the hook `max_size(party)`. An invite to a
    full party is refused to the inviter. A load-time check (ADR 0032 lint)
    reads the setting. A check during play asks the hook.
  - `recruit_roles` (default 6): role words in one `party recruit`.
  - `search_lines` (default 10): lines in one `party search`.
  - `party_grace` (default 120): seconds a dropped member's place is held
    (below).
  Each must be a whole number of 1 or more, or the file fails to load with a
  message. Invites and requests to join have no limits of their own here:
  they are requests of `Requests` (ADR 0055), whose limits and rate are in
  one place, `game/config/requests.lua`.
- **Not saved.** A party is never written to the store. A reboot ends every
  party. A code `update` does not, because the registry is a field of a
  daemon. No key, no `chardoc` document. A quest's own saved state is not
  touched (ADR 0032): a party quest survives a reboot, and its `shared` credit
  resumes when the players form a party again.
- **Leaving the world ends membership, after a grace.** A member who types
  `quit` leaves the party at once, as for "leave". A member whose connection
  drops is **held**: the daemon keeps their place by name for `party_grace`
  seconds. Outside a fight the character object is gone, and the daemon
  holds only the name. In a fight the encounter keeps the character (link
  dead), and the grace starts only when the encounter lets it go.
  - A held member is listed as "away" in the roster. They count as down for
    the guide (part 4), so a held leader is not followed. A held leader is
    still the leader. The invites a held member sent are dropped.
  - If that name logs in before the grace ends, they are in the party again.
    The party hears one sentence ("Ann is back."). Nothing else changes.
  - When the grace ends, the heartbeat removes them, with the reason `"quit"`.
    Nothing is timed for each player, as for link dead, so there is no timer
    to cancel. The grace is never spoken as a countdown.
  - A deleted character is removed at once, with the reason `"deleted"`.

### 2. Invites

- `party invite <name>`. The target must be a player who is online. The
  invite is a request of kind `party_invite` through `Requests` (ADR 0055),
  and a message to them: "Ann invites you to a party. Type party accept."
  One sentence, escaped, no timer.
- An invite **has no timeout.** It ends when the target accepts or declines,
  joins another party, or when the inviter leaves the party they invited for
  or leaves the world. The party daemon ends it with `Requests.cancel`.
  `Requests` holds it in memory, one for each inviter and target, within its
  limits.
- `party accept [name]` and `party decline [name]`. Without a name they act on
  the only pending invite, or list the names if there are several.
- **A player may refuse invites.** The preference `party_invites` (`on` by
  default, `off`) is in `lode/util/prefs.lua`. It is the opt-out of the
  kinds `party_invite` and `party_request`. With it off, or when the target
  ignores the inviter (ADR 0053), the inviter hears the same sentence,
  "<name> is not taking party invites.", and nothing is queued.
- **A rate limit**: the rate of `Requests` counts every invite and request
  from one player, so a player cannot flood another. A player who is
  refused says nothing more than the sentence above.
- Accepting joins the party if it is not full and the invite is still valid.
  If the party is full or gone, the player is told in one sentence.

### 3. Leaving and kicking

- `party leave` removes the player. `party kick <name>` is for the leader
  only and refuses the leader's own name ("Use party leave."). The kicked
  member hears "Ann removed you from the party." The party hears one
  sentence.
- A member who leaves keeps nothing from the party. What they earned, a
  quest credit for one, is theirs (ADR 0032).

### 4. Following the leader

- The preference `party_follow` (`off` by default, `on`) lets a member follow
  the party's guide. `party follow on|off` is a short way into `/pref`. It is
  a preference, so it is saved for the character, outlives any party and
  outlives a reboot. It does nothing outside a party. The default is `off`:
  a body that moves by itself is a surprise, and a listener cannot see it
  coming (`AGENTS.md`, "Accessibility").
- The **guide** is the party's leader. If the leader is **down** (part 5), the
  guide is the emergency leader. If that one is down too, or none is set,
  there is no guide and nobody follows.
- **Down** is a hook, `is_down(party, who)`, default `false` (with ADR 0040
  built, `Combat.is_down(who)` or dead). A game says
  what dead, a ghost or unconscious means. `std` never reads a hit point.
- **When the guide walks an exit**, each member follows if **all** hold:
  - `party_follow` is on, and the member is not the guide;
  - the member is in the room the guide has just left;
  - the member is not down, not held (part 1), and not in an encounter. A
    walk out of a fight would be a flee, which is a rule of play that the
    encounter owns, so a follow never takes a fighter out of one;
  - the hook `can_follow(party, who, dir)` agrees (default `true`).
- **A follow is a walk.** The member calls the same `Living:go` that a typed
  direction calls, as `Living:go(dir, { follow = true, done = fn })`. This
  is a new optional argument (ADR 0029 amendment). `Living:go` puts
  `follow = true` in the `living_move` data and passes `done` to
  `Events.run`, so every gate, hook and seal of ADR 0029 and ADR 0020
  runs. A member who fails a gate hears the usual refusal ("You cannot go
  up. You need flight.") and stays. It is never a teleport (`via` stays
  `"exit"`).
- **How a follow starts.** An `after` hook on `living_move` sees the
  guide's walk. It calls `Living:go(dir, { follow = true, done = fn })` for
  each member who is meant to follow, in join order. An `Events.run` made
  in an `after` hook is queued (ADR 0020), so each follow is a follow-up
  that runs after the guide's move has finished, in that order. The hook
  skips a move that has `follow = true`, so a follow never starts another
  follow: there is no chain and no loop. The cost is at most `party_max`
  moves.
- **The guide hears who stayed.** Each `done` notes whether its move landed
  (not `cancelled`, `failed` or `dropped`). `done` is called exactly once
  for each follow, before the guide's own `Events.run` returns (ADR 0020,
  "Results of a follow-up"). When the last answer arrives, and one or more
  members did not move, the guide hears one sentence after their own room:
  "Bo and Cy could not follow." (`Text.list`, join order). A screen-reader
  leader cannot see who is still behind, so this is not left to a look. A
  member who was not meant to follow (option off, in another room) is not
  named.
- **Only a walk is followed.** A teleport, `recall` or a staff move of the
  guide is not. A member who was away when the guide left is not pulled along.
- **Speaking.** One sentence to the follower: "You follow Ann north." The room
  then shows as a walk does, so brief mode applies (`player:see_room()`). The
  guide hears nothing extra when everyone followed. Toggling says one
  sentence: "You will follow your
  party's leader." or "You will not follow your party's leader."

### 5. The emergency leader

- The leader names one member with `party emergency <name>`. `party emergency
  off` clears it. Only the leader may set it, as only the leader may kick.
- **It does one thing:** it is the guide while the leader is down (part 4). It
  gives no other power: it cannot kick, and it is not the leader.
- It is **not** the successor. When the leader leaves, the earliest-joined
  member leads (part 1), whoever is the emergency leader. The emergency leader
  is a standing answer to "who do we follow if the leader falls". A game
  that wants a different successor says so in `next_leader` (part 1).
- It is cleared when that member leaves the party, when they become the
  leader, or when the party ends. The party hears one sentence when it is
  set, cleared, or used ("Ann is down. The party follows Bo.").
- It is in memory with the party. It is not saved.

### 6. Recruiting and search

- The **leader** sets what the party is looking for: `party recruit <role>
  ...` with up to `recruit_roles` role words, or `party recruit` with no word
  for "anyone".
  `party recruit off` stops. A party that is not recruiting is **never
  listed**. Recruiting ends by itself when the party is full or ends.
- **Roles are plain words.** They come from `roles` in `game/config/party.lua`
  over `lode/defaults/party.lua`: a list of ids (`^[a-z][a-z0-9_]{0,31}$`)
  with their names in `texts`. `std` treats them as opaque and never reads
  them. An unknown role is refused with a did-you-mean hint.
- **Guidance on the words.** A role says what the party lacks. It is not a
  class, so one role may suit many classes and one class many roles. Lode ships
  **no** role, because its defaults are genre-neutral. The `fantasy` kit
  (ADR 0027) ships four, one word to each job in a fight:
  - `tank`: takes the hits for the others, so stands in front;
  - `melee`: deals damage from close in;
  - `ranged`: deals damage from a distance;
  - `support`: heals, buffs or otherwise helps the others.

  They split by job and distance together. That is why `tank` and `melee`
  both exist. They line up with the rows and reach of the combat PRD, and
  `std` never reads that link. A game with no combat, or a different one,
  names its own in a kit or its config (`scout`, `talker`, `crafter`, or
  `hacker` and `face`). The fixture kit of ADR 0027 ships a second set so a
  law can prove no role word is in Lode code. With no role defined,
  recruiting still works and means "anyone".
- **`party search [role]`** lists the parties that are recruiting, for any
  player (in a party or not). With a role it lists the parties that want it
  or want "anyone". A line is one sentence: "Ann's party, 3 of 6, wants tank
  and support." Order is fixed: fewest open places first, then the party that
  formed first, then the leader's name. At most `search_lines` lines, then
  "And 4 more. Name a role to narrow the list." It names no room, for the
  fog rule of ADR 0031. It honours `party_invites`: a leader who has it off
  is not listed.
- **Asking to join.** `party request <leader>` sends the leader one sentence:
  "Bo asks to join your party. Type party invite Bo." The leader then
  invites as in part 2. `party withdraw` cancels. A request is a request of
  kind `party_request` through `Requests` (ADR 0055). It has no timeout,
  and ends when it is answered, withdrawn, or the asker joins a party.
  - Only a player in **no party** may ask. A member is told to leave first.
  - A request honours `party_invites` and the ignore list as an invite
    does. A leader who has it off, or who ignores the asker, gets no
    request, and the asker hears "<name> is not taking party invites." So
    naming a leader directly cannot get round the opt-out that hides them
    from search.
  - `Requests` limits them: one for each asker and leader, and the same
    limits and rate as every other request.

### 7. The object and its calls

`lode/std/party.lua` is the class. The registry is a field of a daemon,
`lode/daemons/parties.lua`, so `update` keeps it. A player's party is the
field `party` on the player object (never saved).

    Party.of(who) -> party | nil
    party:leader(), party:members(), party:size(), party:has(who)
    Party.invite(from, to), Party.accept(who, from), Party.decline(who, from)
    Party.leave(who), Party.kick(by, who)
    party:guide() -> member | nil        (part 4)
    party:set_emergency(by, who|nil), party:emergency()
    party:recruit(by, roles|nil), party:recruiting() -> roles | nil
    Party.search(role|nil, opts) -> list of { party, roles }
    Party.request(who, leader), Party.withdraw(who)

- `members()` is in join order with the leader marked. A list for a party
  has the same order every time, so any text built from it is steady.
- **Policy hooks** on the class, each with a dull default (the conventions'
  term): `can_invite(party, by, who)` (`true`), `can_join(party, who)`
  (`true`), `can_kick(party, by, who)` (`by` is the leader),
  `next_leader(party)` (earliest joined), `max_size(party)` (`party_max`),
  `is_down(party, who)` (`false`) and `can_follow(party, who, dir)`
  (`true`). A game that wants a level range in a party overrides `can_join`.
  `std` never reads a level.
- **Event hooks**, each with a default that does nothing: `on_party_join`,
  `on_party_leave(party, who, reason)`, `on_party_lead(party, who)` and
  `on_party_end(party)`. `reason` is `"left"`, `"kicked"`, `"quit"` (typed
  `quit`, or a held place whose grace ended), `"deleted"` or `"ended"` (the
  party ended under them).
- **Notices, not event kinds** (ADR 0020, "What earns a kind"): after each
  event hook the party sends `party_join`, `party_leave`, `party_lead` or
  `party_end` with `Events.notify`, with `data = { party, who, reason }`
  (`who` is `nil` for `party_end`). No outside rule changes a join: a game
  refuses one with the policy hooks above. The party's own write keeps the
  size cap and the one-party rule, so no override can skip them. A follow
  is a `living_move` with `data.follow = true`, not a party notice. Until
  ADR 0020 is built the hooks above are the only seam (as ADR 0031 does
  for the map).
- **Position is not a party matter.** A party stores no row, formation or
  place. A member's default combat position is a personal preference (see
  "Consequences"), and rows and feet belong to the encounter.
- `Quests.party_of(who)` is `Party.of(who)` and its `members()` (ADR 0032).

### 8. Speaking

- `party` (no argument) gives the roster in one sentence: "Your party: Ann
  (leader), Bo and Cy." Leader first, then join order, with `Text.list`.
  A member in the same room as the asker is marked "here", and a held member
  "away". **No room names**, which keeps the fog rule of ADR 0031.
- One sentence for each change: joined, left, removed, away, back, new
  leader, party ended. The same words are sent to every member. The words
  come from `texts` (ADR 0027).
- Nothing is timed. No invite expires under a listener.
- `party say <text>` is decided in ADR 0053: the party channel. A held
  member is skipped, and a party line holds no room name.

### 9. Metrics

One name, `party{event}`, with 8 values, the most ADR 0027 allows: `invite`,
`join`, `leave`, `kick`, `lead`, `end`, `refused` and `follow`. A request to
join counts as an `invite`. `party recruit` and `party search` have no value
of their own: the command metric (`command`) counts every `party` command as
one series, and that is enough until a measure asks for more. No
player or party is a label (ADR 0027, metrics budget).

## Builder and player documentation

- **In-game help:** `lib/lode/help/player/party.md` for players (the
  commands and the `party_invites` and `party_follow` preferences), and a
  builder topic
  `lib/lode/help/builder/party.md` for the hooks. Both are indexed. The
  builder topic ends with "See `doc/lib/party.md`".
- **Repo doc:** `doc/lib/party.md` holds the contract: the rules of part 1,
  the settings, the grace, the calls, the hooks, the notices, following, the
  emergency leader, recruiting and search, the roles config, the sentences
  and the metric. It is indexed in `doc/documentation_index.md` and
  `doc/README.md`.
- `party_invites` and `party_follow` are added to the "Options Lode ships"
  table of `doc/lib/prefs.md` when they are built.
- Lines are at most 80 characters, and each example is loaded by a test.

## Dependencies and build order

1. **Contract and docs first:** `doc/lib/party.md`, the two help topics and
   the index. The PRD changes (R45, R46, R103, the edge cases, S39 and S92)
   and the ADR 0029 amendment are already written.
2. **The relationship:** `std/party.lua`, the daemon, the commands, the
   preferences, the hooks, recruiting and search, and the metric. Needs no
   other proposed ADR. The `fantasy` kit ships the four roles once ADR 0027
   builds kits.
   The grace needs one call in `Master:disconnect` and one in
   `Master:enter`, and a check on the heartbeat.
   **Following** needs an `after` hook on `living_move` (ADR 0020), and the
   optional `opts` argument of `Living:go`, with `follow` and `done`, that
   passes `done` to `Events.run`. It is built after ADR 0020 and ADR 0029
   change `Living:go`. Invites and requests need `Requests` (ADR 0055),
   which needs nothing else.
3. **ADR 0020 notices,** when they exist.
4. **Consumers:** ADR 0032 (`Quests.party_of`) and the encounter (groups
   built from members who join).

## Consequences

- **No driver change.** All of this is Lua.
- **Default combat position is a preference, not party state.** It is
  specified in PRD R103 and owned by the encounter feature, which registers
  it. It is not the in-fight `row` command of R52. The party never sees it.
- **The PRD changes** with this ADR. R45 now says a group exists only inside
  one encounter and is built from the party members who join it, so a
  member who stays in town is in the party and in no group. It also says who
  leads the group, and that the group leader follows the party leader when
  they join later or the party's lead changes. R46 and R103 place members
  by their preference. The edge cases, S39 and S92 change to match.
- **ADR 0029 is amended:** a follow is a walk, `Living:go` takes an optional
  `opts` with `follow` and `done`, and `living_move` data gains `follow`.
- **ADR 0032** keeps its seam. `Quests.party_of` defaults to `Party.of`, and
  the warning "no party support" goes away once this is built.
- **Laws** (lexlegis, run through `scripts/capped`). The model has players,
  invites, parties and a reboot:
  - a player is in at most one party, and a party has two or more members
    and at most `max_size`;
  - the leader is always a member. After a leader leaves, the new leader is
    the member `next_leader` names, or the earliest-joined member when the
    hook is the default or names no member;
  - a kick removes another member only when `can_kick` allows it (by default,
    only the leader's), and a leader is never kicked, whatever the hook says;
  - an invite is sent only when `can_invite` allows it (by default, any
    member), and an invite never makes a player join by itself;
  - a dropped member stays in the party until the grace ends or they quit,
    is never the guide while held, and is in it again if they log in before
    the grace ends;
  - an invite is dropped when it is answered, when the target joins another
    party, or when its inviter leaves;
  - a reboot leaves no party, and nothing is written to the store;
  - **following:** a member moves only if every condition of part 4 holds and
    only through a walk that passes the gates, never twice for one guide
    move, and never as the result of another follow. The guide is told, in
    one sentence after the last follow's `done`, the names of exactly the
    members who were meant to follow and did not;
  - the guide is the leader unless down, then the emergency leader unless
    down, then nobody, and nobody follows when there is no guide;
  - the emergency leader is a member and never the leader, is cleared in the
    three cases of part 5, and gives no power to kick;
  - a party appears in a search only while recruiting, never when full, in a
    fixed order, with only known role words, and never with a room name;
  - a request and an invite never make a player join by themselves, and
    one from a player the receiver ignores gets the same sentence as
    `party_invites` off;
  - with no kit there is no role word in Lode code, and the laws pass with
    both the `fantasy` kit and the fixture kit;
  - the roster text has the same order for the same state and never names a
    room.
- **Tests.** The commands and their sentences, the preference, the rate
  limit and the other settings, each hook with a game override, the grace
  (drop in town, drop in a fight, back in time, too late), a request to a
  leader with invites off, and each example in the docs.
- **Go or Lua.** Lua only.

## Not decided here

- **Moving at the guide's pace:** a member who cannot keep up, and waiting.
  Follow is one step per walk.
- **Open parties** that admit a requester with no answer.
- **A free-text recruiting note,** and a role the searcher sets for
  themselves to filter on. Free text needs the moderation rules of chat.
- **Passing the lead** to a chosen member (`party lead <name>`).
- **Party chat** (`party say`) is decided in ADR 0053.
- **Persisting a party** over a reboot, or across a logout. Parties are
  in-memory by decision.
- **Invite from the same room only.** The preference, the ignore list and
  the rate of `Requests` (ADR 0055) cover the first version.
- **Sharing experience, loot or a known map set** (ADR 0031) between
  members. Each is a rule of play or a separate ADR.
- **Raids and guilds,** a party of parties.
- **Followers and pets** as members.
