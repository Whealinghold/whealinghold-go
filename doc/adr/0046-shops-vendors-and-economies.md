# ADR 0046: Shops, vendors and economies

Status: proposed. Nothing is built. Owner: Andy.

A vendor is any NPC or object that sells and buys for money. A price is the
result of one pipeline event. An economy is an optional module that changes
that price. A game with no economy pays nothing for the idea.

Words such as smith, sword and fair are example words only. Lode names none
of them (ADR 0027, vocabulary).

## Context

Facts we checked:

- There is no shop code. ADR 0035 gives money (`Money.pay`, `Money.grant`,
  `Money.charge`, `wallet_pay` with a `reason`) and leaves shops to "a game
  rule". It also leaves open "an NPC changer with a float".
- ADR 0020 gives the event pipeline: stages, named hooks, a pure preview, a
  `seal` that only tightens, and core hooks. Its "Extending later" section
  says a shop sale cannot be hooked until Lode emits an event for it.
- ADR 0021 and ADR 0035 both leave the worth of an item to the game. A price
  is a number that Lode stores and never spends on its own, which ADR 0027
  allows ("Quantities that Lode holds are mechanism").
- ADR 0022 gives item condition and leaves "selling a broken item" open.
  ADR 0023 gives stacks, `Stack.place`, `Stack.split` and a quantity grammar
  for `get` and `drop`. ADR 0025 leaves "selling salvage to a merchant" open.
- ADR 0038 and ADR 0039 rebuild NPCs from files at boot and do not save
  them. An NPC's money is reset to its file (ADR 0035). Carried things drop
  when an NPC dies.
- `doc/lib/modal.md` has `Menu.pick` and `Modal` for a question with an
  answer. `doc/lib/conventions.md` says a player setting is a preference.
- `std` owns relationships and events. The game owns rules. A price list is a
  rule, so the shop is a daemon and a trait, not `std`.

What an author needs:

- A shopkeeper in a few lines of data, with no code.
- A vending machine and a market stall from the same data.
- Prices that react to the world (a fair, a shortage, a faction) through a
  small file, with no edit to Lode.
- A guarantee that the shop cannot be turned into a money machine by one
  rule going wrong.

What a screen-reader player needs:

- A list they can hear once and then use by number.
- A price that is never higher than the one they heard.
- One short sentence for each result, and one line of reason for a list.

Alternatives we weighed:

- **A shop as a class** that authors extend. It makes every shop code, and a
  rule for all shops needs an edit to each. ADR 0007 says builder code stays
  declarative.
- **Prices fixed in a table** on the vendor. Simple, but an economy then has
  nowhere to plug in, and every item is priced once for each vendor.
- **One price formula with knobs** (`inflation`, `scarcity`). It fits one
  kind of game. An economy is a game rule, so Lode gives a seam and not a
  formula.
- **Economy as a hook only.** The pipeline already allows it, but two
  authors would each invent how state is kept and how a reason is spoken.
  One small module shape, built on the same hook, fixes that.

## Decision

A **vendor** is data on an NPC or object. A **quote** is the price of a
trade, made by the pure event `shop_quote`. A **trade** is `Shop.buy` or
`Shop.sell`, which run a quote and then a `wallet_pay` and an `item_give`
together. An **economy** is a file
that adds a factor to quotes. No driver change. Nothing in this ADR moves
money without `Money` (ADR 0035).

### The vendor

A `vendor` field on an NPC file (ADR 0038) or an object file (a stall, a
machine, a chest with `persist = true`):

    vendor = {
      currency = "coin",                -- default: the default currency
      sell = 100,                       -- percent of value, default 100
      buy  = 40,                        -- percent of value, default 40
      buys = { tags = { "weapon", "armor" } },   -- or "all"; default: nothing
      economy = "port_market",          -- id, a list, or false; see below
      float = { refill = 10 },          -- optional; see "Purse"
      stock = {
        { item = "game/items/sword", count = 3,
          restock = { every = 1800, amount = 1 } },
        { item = "game/items/bread" },                 -- no count: infinite
        { item = "game/items/token_sword", price = 20 },  -- fixed price
      },
    }

- **Catalogue lines are templates.** A line is cloned when it sells. It is
  never an object in the vendor's inventory, so it never drops or saves.
- `count` is both the start and the maximum. A line with no `count` is
  infinite. A finite line restocks **lazily**: the shop reads the clock when
  someone looks, and adds `amount` for each `every` real seconds that passed,
  up to `count`. There is no timer for each vendor (the pattern of ADR 0017).
- `price` on a line is a fixed price in the vendor's currency. It replaces
  the value and the margin. Quotes, economies and hooks still apply to it,
  and `economy = false` on the vendor turns the economy off for it.
- A vendor with no `buys` buys nothing. `buys` is a filter on item tags
  (ADR 0027), or `"all"`.
- **Items a player sold** are real objects in the vendor's inventory and are
  listed after the catalogue. They merge through `Stack.place` (ADR 0023).
  They are kept up to `shop.resale_cap` lines (default 50, a setting). Past
  it the oldest is destroyed, and no money is owed. They are not saved, as
  for any NPC, and they drop if the vendor dies (ADR 0039). A persistent
  object vendor saves them under the reserved key `_stock` (the pattern of
  `_wallet` in ADR 0035).
- The field is checked when the file loads, with the did-you-mean errors of
  the other builder files.

### Item worth

An item file or a material file may set `value`: a whole number, in the
smallest unit of the default currency. Lode never guesses one. An item with no
`value`, or `0`, cannot be bought from a player.

- A stack (ADR 0023) is worth `value` for each unit. A material's `value` is
  used when the item has none. How quality changes it is a game hook.
- **Other currencies.** The quote converts from the default currency to the
  vendor's with the `rate` of ADR 0035. It rounds for the vendor (below) and
  takes no changer's fee. A vendor whose currency has `exchange = false`
  (a token) prices with a fixed `price` on each line.
- **Partly used things.** The base step multiplies the worth by
  `item:worth_fraction()`. The default is 1. A consumable returns its
  portions left over its portions (ADR 0049).
- **Condition.** If ADR 0022 is built, the base hook scales the worth by
  `shop.condition_worth[band]`, a percent that defaults to 100 for a band not
  named. A game may set a broken item to 10 or to 0. If it is not built, the
  step is skipped (ADR 0027, "Waves are an order of value").

### The quote: `shop_quote`

A pure kind (ADR 0020). It has no `apply`. It is run with `Events.preview`, so
it never writes, counts no event and calls no `after` hook.

Data: `vendor`, `who` (the other party), `side`, `item` (an object, or a
catalogue line's template), `count`, `currency`, `value`, `price` (the total
for `count`), `reasons`. `side` is `"sell"` when the vendor sells to `who`,
and `"buy"` when the vendor buys from `who`.

| Stage | What runs |
|-------|-----------|
| `base` | Lode's `shop_quote.worth`: value, count, condition, currency. Then `shop_quote.margin`: the vendor's `sell` or `buy` percent. Core. |
| `modify` | Game hooks (reputation, faction, skill, a festival), then Lode's `shop_quote.economy`, at `order` 50 |
| `cap` | `shop_quote.band`: the price stays within `shop.band` (default `{ min = 50, max = 300 }`), as a percent of the price after `base`. Tunable |
| `seal` | The two invariants below. Not a hook |

- **Whole numbers.** Every step rounds to a whole number of the smallest
  unit. The price a player pays is rounded **up**. The price a vendor pays is
  rounded **down**. The rounding always favours the vendor, as in ADR 0035's
  fee.
- **The seal, rule 1.** A total price is at least 1. A `buy` quote of 0 cancels
  with "The smith is not interested."
- **The seal, rule 2.** At one vendor, for the same item and count, the price
  the vendor pays is below the price it asks. When the quote is on the `buy`
  side, the seal runs the `sell` quote of the same item and takes the lower of
  the two less 1. Nothing a hook or an economy does can make a buy-then-sell
  at one vendor profit.
- **Price moves only here.** A trade takes its price from the quote. A
  hook on the trade's `wallet_pay` (a tax, ADR 0035) may change the amount
  paid, but `Shop.buy` and `Shop.sell` check the previewed amount first
  (see "Trading"), so no such hook can charge more than the player heard
  or undo rule 2. An author changes a price in one place and the trace
  (ADR 0020, "Tooling") explains it.
- **Across vendors** the seal does nothing. Two vendors with two economies may
  differ, and a trader may carry goods between them. That is a game the
  author designs. The band bounds the profit to a known factor of the base
  price, and the lint warns when `buy` at one vendor can pass `sell` at
  another inside the band.

### Economies

An **economy** is one file, `game/economies/<id>.lua`, with one `economy { }`
call (ADR 0007). Lode and a kit may ship some in `economies/` too. A game file
with the same id replaces it, as for a hook.

    -- game/economies/port_market.lua
    economy {
      factor = function(q)
        local fair = find_object("game/daemons/calendar"):is_fair()
        if fair and q.side == "sell" then
          return 1150, "Prices are high during the fair."
        end
      end,
      settled = function(t)        -- optional
        -- t: the same fields as q, plus t.price (paid) and t.count
      end,
    }

- **`factor(q)`** is pure: it runs in a preview, so it reads and never writes.
  It returns a whole number in **permille** (1000 is no change) and an
  optional one-sentence reason, or nothing for no change. A result that is
  not a whole number above 0 is ignored, logged, and counted as `econ_error`.
- **`q`** is read-only: `vendor`, `side`, `item` with its id and tags and
  material, `count`, `who`, `currency`, `area`, `price` so far.
- **`settled(t)`** runs after a completed trade: `Shop.buy` and `Shop.sell`
  call it, with the rights of an `after` hook, once the batch lands. It may
  keep the economy's own state (below) and call other systems' APIs. It never
  changes the trade.
- **State.** `Economy.state(id)` returns the economy's one saved table. It is
  saved as the world document `economy/<id>`, flushed in batches like ADR 0015
  counters, with a size limit in `game/config/shop.lua`. The prefix is added to
  `PROTECTED`. An economy that needs no memory never calls it.
- **Which economy.** A vendor's `economy` (an id, a list, or `false` for none),
  else the room's area (ADR 0014; the key `economy` in the area's opaque data,
  which `std` never reads and this daemon does), else `shop.economy` in the
  config, else none. The first one found wins: layers do not stack. A list
  on one vendor is applied **in order, multiplying**. With none found,
  `shop_quote.economy` does nothing and costs nothing.
- **Errors.** An economy runs inside the one hook `shop_quote.economy`, so it
  has the protections of ADR 0020: `pcall`, restored `data`, and after three
  strikes (errors or timeouts) it is disabled until reloaded. A disabled
  economy counts as a factor of 1000.
- **Reasons.** A reason is kept only if its factor moved the price by at least
  `shop.reason_over` percent (default 5). A list says one reason, the one the
  most of its lines share (a tie goes to the first). A single `value` or
  `buy` says the reason of that quote. A player never hears a reason for each
  line.
- **A shipped example.** `lode/economies/market.lua` is a neutral supply and
  demand economy. What players sell to a market raises its pressure for that
  item id, and a lower price follows. The pressure halves each `half_life`
  real seconds (lazily, at the next quote), and it remembers at most
  `max_items` ids. It is named by a vendor or an area. No other economy is on
  by default.
- **What else fits.** A season or a festival, a faction's war, money supply
  (an economy may read the `wallet_pay` reasons, ADR 0035), a regional rate.
  Each is a file of a few lines. Lode ships none but `market`.

### Purse

- **Default: an infinite purse.** The vendor pays with `Money.grant` from
  nothing and takes with `Money.charge` into nothing, with `reason = "shop"`.
  The audit trail of ADR 0035 already counts these. The spread between `sell`
  and `buy` is the money sink.
- **`float`.** With `float` set, the vendor uses its own wallet, which starts
  as the NPC's `money` field (ADR 0035, ADR 0039). It pays with `Money.pay`
  and is paid by it. It refuses a buy it cannot afford: "The smith cannot
  afford that." `refill` is a percent of the starting purse that returns each
  real hour, lazily, so that a poor shop recovers. Without `refill` the purse
  is the vendor's lot until the next boot or reset, as for any NPC money.
- A persistent object vendor keeps its purse under `_wallet`.

### Trading: `Shop.buy` and `Shop.sell`

A trade is not an event kind of its own (ADR 0020, "What earns a kind",
and the list in ADR 0027). It is two kinds run together: a `wallet_pay`
(ADR 0035, `reason = "shop"`) and an `item_give` (ADR 0055, `via =
"trade"`). Their seals hold the balance, `max_balance`, the carry limit
and the receiver's consent. The quote's seal holds the no-profit rule.

`Shop.buy(who, vendor, line, count)` makes the quote, clones the goods
(or takes a plain item from stock), and runs one `Transfer.batch` (ADR
0055) of two moves: the goods from the vendor to the buyer, then the
payment from the buyer to the vendor's float (or to `nil`, the sink, for
an infinite purse). `Shop.sell(who, vendor, item, count)` splits the count
off a stack and runs the batch the other way: the item to the vendor, then
the payment from the float (or from `nil`, the faucet) to the seller. The
item is then placed in stock.

- **The previewed amount.** The batch previews both moves before either is
  written. If the buy's payment comes out above the price the player heard,
  it is treated as a higher price (see "A stale price"). If a sale would pay
  more than its quote, it is refused and logged. The check is in `Shop.buy`
  and `Shop.sell`, not in a hook, so no hook skips it.
- **Goods first.** The goods move before the money, so a payment refused at
  commit (a state change between preview and commit) never leaves a buyer
  charged with nothing. That case is logged and counted as `refused`.
- **Checks** in `Shop.buy` and `Shop.sell`, before the batch (a game cannot
  remove them):
  - the two are in the same room and both are living, and the vendor is not
    down and not in a fight (ADR 0040);
  - the count is a whole number above 0, and the stock has that many;
  - the buyer can pay and the result is under `max_balance` (the seal of
    `wallet_pay` checks it again). Whether the buyer can carry the goods is
    the `item_give` check (`Weight.fits`, ADR 0047), which runs in the
    batch's preview, before any money moves;
  - a seller carries the item, does not wear it, and it is not a container
    with things in it ("Empty it first."), so a bag is never sold by mistake;
  - the float (if any) can pay.
- **Everything else is a hook** (ADR 0020) on a kind the trade already
  runs: who may buy or sell (a faction, a level, a guild) is a `modify` hook
  on `shop_quote` that cancels with one sentence; a tax is a hook on
  `wallet_pay`; a thanks, `Rep.act`, `Stats.add` or `Quests.check` is an
  `after` hook on `item_give` that reads `via = "trade"`.
- **Carrying.** ADR 0047 owns the rule. A buy that does not fit is refused
  with its sentence and never forced. A sale also asks the item's `can_drop`.
- **A stale price.** A player's last heard price for a line is kept in
  memory for that player and vendor. At `buy`, the quote is made again. If it
  is not higher than what the player heard, the trade goes on at the new
  price, and the result sentence says it. If it is higher, or the player never
  heard one, the price is **spoken and asked** through `Modal`, unless it is
  at most `shop.confirm_over` percent (default 50) of the buyer's balance and
  the preference allows it. The answer is quoted once more, and a price that
  rose again is refused with the new price. A player is never charged more than
  they heard.
- **Preference.** `confirm_buys` (ADR 0027, `doc/lib/prefs.md`): `off`,
  `big` (the default, the `confirm_over` rule) or `always`. It is a preference,
  not a new command.
- **The events count in `events{family}`** (ADR 0020): `shop_quote` under
  `shop`, and the trade's moves under `wallet` and `item`. `shop` is the
  `reason` of every `wallet_pay`.

### Commands and what the player hears

Four commands, as one file each (`doc/lib/commands.md`), with words in
`texts.shop` (ADR 0027): `list`, `buy`, `sell` and `value`.

- **Finding the vendor.** One vendor in the room is the one. With several,
  the command asks through `Menu.pick`, or the player names one:
  `list from smith`, `buy 2 bread from smith`.
- **`list`** speaks one header and then one line for each offer, in a fixed
  order: the catalogue in file order, then resold items, oldest first. Each
  line is a number, the item line (`label(item)`, ADR 0027), the price of one
  unit, and the stock only if it is finite:

      The smith sells:
      1. Iron sword, 12 gold.
      2. Arrows, 5 silver each, 40 left.
      Prices are high during the fair.

  The header says what the vendor does (sells, or sells and buys, or
  buys). A reader hears the same words on every list.
- **Numbers mean what was spoken.** `buy 2` uses the last list that this
  player heard from this vendor, not the current one, so a line that moved
  cannot change meaning. A line that has gone answers "That is no longer for
  sale."
- **`buy <name or number> [n]`** and **`sell <item> [n]`.** A count uses the
  quantity grammar of ADR 0023: `sell 3 arrows` splits 3 off the stack. With
  ADR 0023 not built, a count of 1 only.
- **`value <item>`** is a preview of a sale: "The smith would pay 5 gold for
  it." It never writes. With a number it quotes a catalogue line.
- **Results** are one sentence each: "You buy an iron sword for 12 gold.",
  "You sell 3 arrows for 6 silver." Refusals are short and say why: "You
  cannot afford that. It costs 12 gold.", "The smith is not interested.",
  "The smith cannot afford that.", "Empty it first." Money is always words
  (`Money.format`). No symbol, no timer and no colour carries meaning.
- **Vending objects** use the same commands. Their `texts` may say "machine"
  and "dispenses".

### Persistence and reset

- **Players** hold nothing new. A trade changes a wallet (ADR 0035) and an
  inventory (ADR 0010). `wallet/` and the item tree are already saved.
- **NPC vendors** are rebuilt from their file at boot, and at an area reset
  (ADR 0038). Their catalogue, restock clock, resold items and purse start
  again. We accept this as ADR 0035 does for NPC money.
- **Persistent object vendors** keep `_stock` and `_wallet` and a
  `restocked` time. Their catalogue still comes from the file.
- **Economies** keep `economy/<id>`. A newer version is read as far as it can
  be and never overwritten (ADR 0027). A missing or unreadable document is an
  empty state. Deleting a character deletes nothing here, because no economy
  key holds a name.

### Tooling and lint

`Lint.register("shop", fn)` reports:

- a catalogue line whose item does not exist, or has no `value` and no
  `price` (an error), or is worth 0;
- a `vendor.economy` or `shop.economy` that names no file, or an area that
  does;
- a vendor currency that is missing, or has `exchange = false` and lines with
  no `price`;
- a `buy` at or above `sell`, or a `sell` or `buy` below 0;
- `shop.band` with `min` above 100, `max` below 100, or `min` at or above
  `max`;
- an `economy` with no `factor`, or a `factor` that names a write API
  (a scan of the source, so it can miss some);
- a finite line with a `restock` that cannot reach `count`;
- two vendors in one area whose `buy` at one passes `sell` at the other
  inside the band (a warning, see "Across vendors");
- a `buys.tags` entry that no item uses (a warning).

A builder command lists a vendor's quote for an item, step by step, using
the trace of ADR 0020, so an author can answer "why was it 14 gold?".

### Metrics

One name, `shop{event}` (ADR 0027), with a fixed `event` label: `buy`,
`sell`, `refused`, `restock`, `stale`, `float_empty` and `econ_error`. Seven
values. No vendor, item or economy id is a label. The quote is a preview and
counts nothing.

## Consequences

- No driver change. The work is `lode/daemons/shop.lua` (the events, the quote
  hooks, the stale-price memory), `lode/util/shop.lua` (pure: the price
  arithmetic, the rounding and the seal), `lode/std/vendor` as a trait on an
  NPC or object (the field and its check), `lode/daemons/economy.lua` (the
  registry and state), `lode/economies/market.lua`, the `economy { }`
  constructor, the four commands and their `texts`, the `confirm_buys`
  preference, the `economy/` prefix in `PROTECTED`, the lint, a guide
  `doc/lib/shops.md`, and a builder help topic in `lode/help/builder/`.
- The NPC schema (ADR 0038) and the object schema gain one optional field,
  `vendor`. Item and material files gain an optional `value`. The loot
  power cap of ADR 0039 counts item levels, and does not read `value`.
- ADR 0027 gains a build-order row, and `shop{event}` is added to its list of
  metric names. One event kind, `shop_quote`, is on the closed list of ADR
  0027. A trade adds no kind.
- ADR 0035's "Not decided here" is updated: shops and the changer's float
  are now this ADR.
- **Soft dependencies only.** The shop needs ADR 0020 and ADR 0035. It uses
  ADR 0023 (counts), ADR 0022 (condition worth), ADR 0038 (NPC vendors) and
  ADR 0018 (a discount hook) when they are built, and works without them. A
  law runs it with each absent.
- Needs a lexlegis law with a model of vendors, wallets, inventories and a
  clock over: the rounding for both sides and for another currency; the seal
  (no buy-then-sell profit at one vendor, for any factor an economy returns,
  and with 0, 1 and a large price); the band; a quote that is the same in a
  preview and in a trade; a stale price that rose, fell and was never heard;
  a `wallet_pay` hook that raises a buy (asked again) or a sale (refused);
  goods that land when the payment is refused at commit; stock and lazy
  restock (including a long gap and a vendor reset); the resale cap and a
  merge; a float that runs out and one that refills; a bag that is refused;
  a worn item; a vendor that is down or in a fight; numbers that mean the
  last list; an economy that raises, returns a bad value, times out three
  times, or is replaced by a game file; a list of economies; an economy from
  the vendor, the area and the config; and a `market` pressure that decays.
  It runs with no kit, with the fantasy kit and with the cyber test kit. It
  is checked with mutation tests through `scripts/capped` (`AGENTS.md`).
  A timeout cannot be tested in a law, and needs the driver test of ADR 0020.
- Accessibility: the same item line, in the same order, in a list, in a
  result and in a refusal; the price of one unit, in words; one reason for a
  list; numbers that mean what was heard; a price that is never higher than
  the one spoken; no timer and no colour.

## Not decided here

- **Player-run shops.** `Shop.buy` and `Shop.sell` take any two parties with a
  wallet and an inventory, so a player vendor is not ruled out. Its saving,
  its rent and its offline sales are a later ADR.
- **Auctions and a market board.** They need a saved order book. They could
  use `shop_quote` for a reserve price.
- **Repair and appraisal services** (ADR 0022). A vendor that repairs for
  coin is a game rule: a use of a `repair_<category>` skill through
  `Skills.use` (ADR 0045), and a `Money.charge`.
- **Selling salvage and a craft-loop lint** that compares `value` with the
  recipes of ADR 0024 and the yield of ADR 0025. The lint would need `value`
  on materials first.
- **Buying back what you sold** at the price you got. Resold items are
  ordinary stock here.
- **A haggle command.** A game can do it with a `modify` hook and a skill
  (ADR 0045).
- **A per-currency or per-area money scale** for vendors, as ADR 0039 left
  for loot. `shop.band` and an economy are the tools for now.
- **Stock that is saved for NPC vendors.** We accept the reset, as for NPC
  money. A game that wants a kept shop uses a persistent object.
- **How an economy reads another system's numbers,** such as a regional
  wealth. It uses that system's API, as any hook does.
