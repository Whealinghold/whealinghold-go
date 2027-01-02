# ADR 0035: Currencies and wallets

Status: proposed. Nothing is built. Owner: Andy.

## Context

Lode has no money. A game needs one currency by default, more than one when
it wants them, units inside a currency (platinum, gold, silver, copper) that
the author can change to suit any genre, exchange between currencies, a
weight for carried money, and theft. An author must not do the money work
themselves: no change-making, no rounding, no parsing of "5 gold 3 copper".
They set a config and override it where they need to.

Facts we checked:

- There is no money, shop or price code. The only mentions are "price" as a
  game rule that ADRs 0021 and 0024 leave to the game.
- `std` owns relationships and events. The game owns quantities
  (`doc/lib/conventions.md`). ADR 0027 allows a few numbers that Lode stores
  and never spends: level, durability, condition, a stack's count, a
  material's properties. A balance is the same kind of number.
- ADR 0027 gives kits, `chardoc` (one saved document for each character),
  `texts` (words as data) and the vocabulary. ADR 0020 gives events with
  stages and hooks. ADR 0034 uses the same pattern for lock methods.
- The lib runs on Lua 5.1. Numbers are doubles, exact as whole numbers to
  about 9e15. `math.floor` keeps a rule whole.
- `take` and `drop` match one word only. ADR 0023 notes that there is no
  quantity grammar.
- No weight or carrying capacity existed in Lode when this ADR was written.
  ADR 0047 adds them.

Alternatives we weighed:

- **Coins as items,** one object for each denomination. It gives weight and
  theft for free, but it brings back change-making, merging, and a purse full
  of objects. It makes a game with one currency pay for a problem that only a
  few games want.
- **A balance for each unit.** A wallet holds `{gold=3, silver=2}`. Spending
  six copper then needs a change algorithm, and every add and remove checks
  for a borrow. The only gain is a real "I have no small coins" moment.
- **One whole number in the smallest unit** (chosen). Units are for saying
  and reading. Weight is derived. It is the smallest design that gives
  weight and theft.

## Decision

### Balance

A **balance** is one whole number for each currency, counted in the
**smallest unit** of that currency. Units are for display and for what a
player types. Changing gold into silver is never an action: there is nothing
to change, because a balance has no denominations.

- `max_balance` (default 1e12, a setting) keeps every sum exact. An add that
  would pass it is refused with a spoken sentence, and is never wrapped.
- A balance is never negative and never fractional. `Money` rejects a value
  that is not a whole number, or not finite, when it is given.

### Configuration

`game/config/currency.lua`, layered Lode, each kit in order, then the game
(ADR 0027), merged by id. `false` removes an entry from a lower layer.

    return {
      default = "coin",
      max_balance = 1e12,
      exchange = { fee = 5, min = 1 },        -- percent, smallest units
      steal = { max_percent = 10 },
      currencies = {
        coin = {
          show  = "all",                      -- all | top2 | base
          units = {
            { id = "copper",   value = 1,       weight = 20 },
            { id = "silver",   value = 100,     weight = 20, short = "sp" },
            { id = "gold",     value = 10000,   weight = 20, short = "gp" },
            { id = "platinum", value = 1000000, weight = 20, short = "pp" },
          },
        },
        scrip = { rate = 50, fee = 2, units = { { id = "scrip", value = 1 } } },
      },
    }

- **Lode's default** is one currency, `coin`, with one unit, `coin`, no
  weight, and nothing else. A game with no file has money. The fantasy kit
  (ADR 0027) ships the four units above. A second test kit, with credits,
  keeps a fantasy assumption from slipping into `std`.
- **Currencies merge by id, and `units` is replaced whole.** A layer that
  sets `units` on a currency replaces the lower layer's list. Units are not
  merged by id, so the fantasy kit's `copper` does not sit beside Lode's
  `coin` unit as a second unit of value 1.
- `value` is in smallest units and must be a whole number. The first unit is
  `1`. `short` is an extra word a player may type.
- **A unit id is unique across all currencies.** This is what lets a player
  type "5 gold" and never a currency name.
- `rate` is the worth of the smallest unit against one game-chosen
  reference, a number above 0, default 1. `exchange = false` on a currency
  makes it unexchangeable (a quest token).
- `weight` is the weight of one coin of that unit, in the game's own weight
  unit. Lode never reads it as anything but a number. Omit it for weightless
  money.

### Parsing and speaking

- `Money.parse(text)` returns `amount, currency`, or nothing and one short
  error. It accepts "5 gold 3 copper", "5 gold and 3 copper" and "5gp". A
  **bare number is the smallest unit** of the default currency. A word that
  names no unit is an error that says so. Two currencies in one text are an
  error.
- `Money.format(currency, amount)` gives words only: "3 gold, 2 silver and
  5 copper" (`Text.list`). `show = "top2"` keeps the two largest non-zero
  units, and `"base"` says the whole number in the smallest unit. Zero reads
  "no money". There is no digit grouping and no symbol: `short` is input only.
- The plural and the list word come from `texts.money`. A unit with no plural
  in `texts` takes an "s", and the lint warns for a word that needs more.

### Events

Money moves in three kinds (ADR 0020). `apply` writes once, so a fault never
leaves half a trade.

| Kind | Data | Meaning |
|------|------|---------|
| `wallet_pay` | `from, to, currency, amount, reason` | Any move. A `nil` `from` is a faucet. A `nil` `to` is a sink. |
| `wallet_exchange` | `who, changer, from, to, amount, rate, fee, gets` | One currency into another. |
| `wallet_steal` | `thief, victim, currency, amount, method, chance, noticed` | Theft. Its `apply` is a `wallet_pay` with `reason = "stolen"`. |

- `reason` is a word a game chooses (`loot`, `quest`, `shop`, `tax`). Lode's
  own are `stolen`, `exchange_fee`, `paid` and `dropped`. It is the audit
  trail of the economy. The events count in `events{family}` (ADR 0020), and
  nothing new is added to the metric budget.
- **The API is the only way to change a balance:** `Money.pay(from, to,
  amount, currency, reason)`, `Money.grant(to, amount, currency, reason)`,
  `Money.charge(from, amount, currency, reason)`, `Money.balance(who,
  currency)`. Author code uses the same calls as Lode.
- **Fixed fields** (ADR 0020): `from`, `to` and `currency` of `wallet_pay`,
  `who`, `changer`, `from` and `to` of `wallet_exchange`, and `thief` and
  `victim` of `wallet_steal`. A hook may change an amount, never whose money
  it is.
- **The seal** of each kind checks the final data, after every hook: the
  payer's balance is enough, the amount is whole and above 0, and the
  result is under `max_balance`. A failure cancels with one sentence. So a
  tax hook that raises `amount` can never overdraw a wallet. Everything else
  is a `modify` or `after` hook a game can add or replace by name: a tax, a
  cap, a festival bonus, a level limit.

### Exchange and the changer's fee

`Money.exchange(who, from, to, amount, opts)`:

1. `gross = floor(amount * rate_from / rate_to)`, in the smallest unit of the
   target currency.
2. `fee = max(exchange.min, ceil(gross * pct / 100))`. The percent is `opts.fee`
   if a changer supplies one, else the target currency's `fee`, else
   `exchange.fee`. **The default is 5 percent,** the money changer's cut.
3. `gets = gross - fee`. If `gets` is below 1 the event is cancelled with
   "That is too little to change."

- Rounding always favours the changer: the fee rounds up, the rest rounds
  down. A `modify` hook may change `rate`, `fee` or `gets` (a town rate, a
  faction discount, a daily swing). The seal cancels an exchange whose `fee`
  is below 0 or whose `gets` is below 1, and logs a negative fee as a hook
  fault.
- **The fee is a sink** (`reason = "exchange_fee"`). An NPC changer that
  should keep it adds an `after` hook that grants it. A game with one
  currency never meets the exchange.
- A law checks that a round trip from A to B and back never returns more than
  it started with, and returns less while `fee` is above 0.
- The command word is `exchange`, in `texts`. With one currency it does not
  exist, so a one-currency game has nothing to learn.

### Weight

Capacity is ADR 0047's. This ADR answers one question: how heavy is this
money?

- `Money.weight(holder)` is the sum over units of `count * weight`, where
  `count` comes from breaking the balance into the **fewest coins**, largest
  unit first. A balance of 10203 copper-units weighs one gold, two silver and
  three copper. So money gets lighter when you hold big units, as it does in
  the world.
- The same function weighs a **money item** (below), so a dropped purse is
  as heavy as the same money carried.
- `Weight.load` (ADR 0047) calls `Money.weight(who)`. A game that wants all
  money counted in the smallest unit sets `weigh = "base"` on the currency
  (the default is `"fewest"`). It is data, not a hook, because weight is a
  pure sum. A currency with no `weight` on any unit weighs 0.
- The lint warns when some units of a currency have a weight and others do
  not.

### Dropped money

One class, `lode/std/money_item`, holds `{ currency, amount }`. It merges with
another of the same currency in the same place, with no `max` (ADR 0023 has
the stack rules for things that have one). Its name is built by
`Money.format`, and its weight by `Money.weight`.

- A corpse, a drop and a quest reward make a money item. **Taking it destroys
  the item and credits the wallet** (`wallet_pay`, `reason = "loot"`), as if
  the money were picked up and put in the purse.
- `drop <amount>` makes one. It needs the first word of `drop` to parse as
  money, a small change to `drop` that the quantity grammar of ADR 0023
  will one day replace.

### Theft

Theft is a rule of play. Lode gives the event, a safe seal, and the numbers
that the kit and the game can change.

`Money.steal(thief, victim, want, opts)` emits `wallet_steal`.

- **The seal,** which no game file can remove or defeat: both are living;
  they are different; they are in the same room, so **nobody's wallet is
  touched while they are offline**; the amount is at most
  `steal.max_percent` of the victim's balance in that currency (default 10,
  rounded down), so one theft can never empty a wallet. The seal lowers an
  amount above the cap to the cap, after every hook.
- **Everything else is a hook:** who may be robbed (a peaceful room, staff, a
  level gap, a player-versus-player setting), the chance, whether the victim
  notices, and what follows (an act for reputation, ADR 0018; a guard). A game
  adds them by name, and a hook may cancel with a sentence.
- **The fantasy kit ships a command and a method.** `lockmethods/` (ADR 0034)
  is the pattern: `theftmethods/pickpocket.lua` is one `theft_method { }`
  call that sets the amount as a share of the cap, a chance and a notice
  chance. The numbers are in `config/currency.lua`. A game replaces the file,
  changes the numbers, or adds a method such as a cutpurse's blade.
- **Theft is told in words.** The thief hears one sentence with the amount.
  A victim who notices hears "Someone takes some of your coin." A victim who
  does not is never told an amount until they check. No timer and no colour.
- Money on the floor (a money item) is taken with `take`, and Lode needs no
  rule for it.

### Persistence

- **Players:** one `chardoc` family, `wallet/`, key `wallet/<name>`,
  `{ version = 1, b = { coin = 12345 } }`. ADR 0036 adds bank accounts `k`,
  a ledger count `n` and the ledger list `l` to the same document. The
  prefix is added to `PROTECTED`. A newer version is read as far as it can
  be and never overwritten (ADR 0027).
- **NPCs** are rebuilt from their files at boot and are not saved (ADRs 0019
  and 0028), and so is their money. An NPC file may set `money = { coin =
  500 }`, and the NPC starts with it at every boot. What an NPC gained or
  spent since is lost at a restart. We accept this, as for an NPC's statuses.
  ADR 0039 adds a range (`{ 20, 80 }`), one owner scale for every NPC, and
  drops with reason `loot`.
- **Persistent objects** (a chest with `persist = true`, object-model rule 8)
  keep their balance in the saved state under the reserved key `_wallet`
  (the pattern of ADR 0022 and ADR 0034). An object that is not saved starts
  from its file, as an NPC does.
- A money item saves its currency and amount like any saved item.
- Deleting a character deletes `wallet/<name>` through `Characters.forget`
  (ADR 0027, ADR 0030).

### Commands

`wealth` (what you hold, and its weight if any), `pay <who> <amount>`,
`drop <amount>`, and `exchange <amount> for <currency>` with more than one
currency. Each word is in `texts`. No other command is needed for money.

- **`pay` is the money give of ADR 0055.** `pay Bo 50 gold` does what `give
  50 gold to Bo` does: to a player it is a request that Bo accepts, under
  the same `gifts` preference and ignore rule (ADR 0055, `Requests`), and
  to an NPC it asks the NPC's `can_receive`. Money never lands in a wallet
  that did not agree to it, except from a game rule (`Money.grant`,
  `Money.pay` from code).

### Tooling and lint

`Lint.register("currency", fn)` reports:

- a unit id used twice across currencies, or one that is a command or
  direction word;
- a `value` that is not a whole number, or a first unit that is not 1;
- a `rate` or `weight` below 0, or a `rate` of 0;
- a `fee` outside 0 to 100, or a `steal.max_percent` outside 1 to 100;
- a `show` that is not `all`, `top2` or `base`, or a `weigh` that is not
  `fewest` or `base`;
- a default currency that is missing or removed by a layer;
- an `exchange = false` on the default currency (a warning);
- a theft method or a `reason` that nothing names (a warning).

## Consequences

- No driver change. The work is `lode/util/money.lua` (pure: parse, format,
  breakdown, exchange maths), `lode/daemons/money.lua` (the events and the
  registry), `lode/std/wallet` (a trait) with a `money` field in the
  schema, `lode/std/money_item`, the
  `wallet/` chardoc family and the `PROTECTED` prefix, the commands, the lint,
  the fantasy kit's coinage and `theftmethods/pickpocket`, a guide in
  `doc/lib/`, and a builder help topic. `money.lua` is pure and can move to
  Go later if a measure says so (`AGENTS.md`).
- ADR 0027 is amended: the list of quantities that Lode holds as mechanism
  gains a wallet's balance.
- Needs a lexlegis law with a model of holders, wallets and rooms over: pay,
  grant and charge; a refused overdraw and a refused overflow, also after a
  `modify` hook raised the amount; a hook that changes a fixed field;
  units replaced whole by a kit; `pay` to a player that waits for consent;
  parse and format round trip for every unit; a bare number; fees and
  rounding, and the round trip that never profits; a currency with
  `exchange = false`; weight through the fewest-coin breakdown and the
  same weight for a money item;
  a theft that the cap cuts, a theft across two rooms, a theft of an offline
  wallet, a hook that cancels and a kit method that is removed; an NPC's
  money reset to its file at a reboot and a chest's kept; a merge of two
  money items; a chardoc read that fails, and a newer version. It runs with no
  kit, with the fantasy kit and with the cyber test kit. It is checked with
  mutation tests through `scripts/capped` (`AGENTS.md`).
- Accessibility: money is always words and whole numbers, one sentence for
  each event, the same words in `wealth`, in a trade and in a refusal, no
  symbol that carries meaning alone, no timer, no colour.

## Not decided here

- **Banks** are ADR 0036. Lode has no interest on accounts.
- **Shops.** ADR 0046 gives vendors, prices and economy modules. They call
  `Money.pay`, `Money.grant` and `Money.charge` with `reason = "shop"`.
- **Carry capacity.** ADR 0047. Its `Weight.load` adds `Money.weight`. Weights
  are whole numbers (ADR 0047), so a unit's `weight` is whole.
- **An NPC changer with a float,** so that it can run out of a currency.
  ADR 0046 gives a vendor a purse (`float`). A changer is not built on it yet.
- **Splitting loot in a party** (ADR 0033). A game rule that calls
  `Money.pay` for each member.
- **Fines, tolls and upkeep.** Sinks that a game writes as hooks.
- **A general quantity grammar** for `take`, `drop` and `put` (ADR 0023).
- **Prices as data** on items. ADR 0021 leaves what an item is worth to the
  game.
