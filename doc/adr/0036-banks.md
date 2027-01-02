# ADR 0036: Banks

Status: proposed. Nothing is built. Owner: Andy.

Stands on ADR 0035 (currencies and wallets). It amends 0035 and 0027 where
marked.

## Context

A wallet (ADR 0035) is money a character carries. It weighs something and
a thief can take it. A game wants a safe place for money: a bank. It wants
one bank by default, several banks when it asks for them, a balance at each
bank in each currency, banking rooms, and objects such as an ATM that reach
a bank from anywhere the author puts one.

The owner's rules for every bank:

- A character can **deposit, withdraw and transfer** to another character, and
  to their own account at another bank.
- A transfer needs **no acceptance.** A character who is offline **still has a
  working account:** money can arrive, and the bank can act on it.
- **Every banking action has a configurable fee,** a flat amount, a percentage
  or both. Fees are a money sink. **There is no interest** (it is a faucet
  that is hard to balance).
- **Every bank action is logged** and the log is **kept for 60 real days.**
- A character can **see a bank statement** of their own actions with a
  running balance.

Facts we checked:

- ADR 0035: a balance is one whole number in a currency's smallest unit.
  Every change goes through `Money` and an event. `Money.weight` and
  `wallet_steal` act on a wallet only. A sink is a `wallet_pay` with no `to`.
- `doc/contracts/object-model.md`, rule 5: a change that spans two keys is not
  one transaction. A crash between the two writes can lose or copy money.
- ADR 0027: `chardoc` is one document for each character, with a version, a
  failed-read rule and deletion through `Characters.forget`. ADR 0030:
  `delete_object` is a real delete.
- `doc/driver/persistence.md`: a key is at most 128 bytes and a value at most
  1 MiB. Scanning keys has a cap, so the lib must compute the keys it wants.
- The `log` efun writes a line to the server log. A role permission such as
  `bug.manage` guards a staff command (`doc/lib/bugs.md`).
- ADR 0029: the `needs` grammar gates who may use a thing. ADR 0034: a
  trait put on a room or an item through a schema field, with a lint.
- Rooms and items take their fields from `lode/std/schema.lua`. A new
  field is a schema change.

## Decision

### A bank is data

`game/config/banks.lua`, layered Lode, each kit, then the game, merged by id
(`false` removes an entry), as in ADR 0027.

    return {
      default = "bank",
      keep_days = 60,                         -- the ledger; never below 60
      ledger_cap = 2000,                      -- entries in the wallet document
      transfer_rate = 10,                     -- transfers a minute, each sender
      fee_currency = nil,                     -- default currency of ADR 0035
      fees = {                                -- the default for every bank
        deposit = 0, withdraw = 0, balance = 0, statement = 0,
        transfer = { percent = 1 },
        -- exchange: unset, so the fee of ADR 0035 applies
      },
      banks = {
        bank = {
          name = "the bank", ids = { "bank" },
          currencies = true,                  -- true, or { "coin" }
        },
        ironvault = {
          name = "the Ironvault", currencies = { "coin" },
          fees = { withdraw = { flat = 5, percent = 1 } },
        },
      },
    }

- A bank id matches `^[a-z][a-z0-9_]{0,31}$`. `ids` are the words a player
  types to name it ("at ironvault"). `name` is the words said aloud.
- **Lode's default** is one bank, `bank`, that takes every currency. A game
  with no file has a bank.
- A bank is not an object and not a place. It is an **identity** that points
  share. Any number of rooms and objects can belong to one bank, and every one
  of them shows the same account.
- **A character name may not equal a bank id or one of its `ids`.** The
  accounts daemon refuses such a new name. This keeps `transfer 5 gold to
  ironvault` unambiguous: a bank word means the player's own account there.

### Banking fees

**Every banking action has a fee,** and the fee is a **sink**: money that
leaves the game (`wallet_pay` with no `to`, `reason = "bank_fee"`). The
actions are `deposit`, `withdraw`, `transfer`, `exchange`, `balance` and
`statement`.

- **Shape.** A fee is a number (a percent), or a table
  `{ percent = 1, flat = 5 }`. Either part may be left out. `flat` is a number
  in the smallest unit of the currency of the action, or a table by currency
  id,
  `{ coin = 5, scrip = 1 }`. A currency that is not listed has a flat fee of 0.
- **Amount.** `fee = flat + ceil(amount * percent / 100)`, in the currency of
  the action. The percent part rounds up in the bank's favour, and is at
  least 1 when `percent` is above 0. The two parts are added.
- **Layers.** The top `fees` is the default for every bank. A bank's own `fees`
  replaces it for each action it names. A **point's** `fee` (same shape) is a
  surcharge added to the bank's, for every action at that point, so an ATM can
  charge more than the counter. A `modify` hook on the event may change the
  fee, and never below 0.
- **Defaults.** Lode ships a transfer fee of 1 percent and no other. A game
  raises them, or gives each action its own. The fee for `exchange` at a
  point falls back to ADR 0035's changer fee when a bank names none.
- **Who pays, and on top.** The fee is paid by the side the money leaves, in
  addition to the amount moved, so the recipient always gets the whole
  amount:
  - `deposit`: the carried wallet pays `amount + fee`, the account gets
    `amount`.
  - `withdraw`: the account pays `amount + fee`, the wallet gets `amount`.
  - `transfer`: the source account pays `amount + fee`, the destination
    account gets `amount`.
  - `exchange`: the fee is in ADR 0035's rule, on the wallet.
  - `balance` and `statement` have no amount. Only the **flat** part
    applies, in `fee_currency` (default: the default currency), and the
    account at the bank they read pays it. A `balance` that the account
    cannot pay is refused and says what it costs. **A `statement` is always
    shown:** if the account cannot pay, the fee is waived and the reply says
    so, because the record of your own actions must stay readable.
- **`all`** (`deposit all`, `withdraw all`, `transfer all to ...`) moves the
  most that leaves enough for the fee. The sentence names both.
- **It is told first and after.** `bank fees` says each action's fee in words
  (below), so a player learns the cost before acting. Every reply names the
  fee it took. An action whose amount is too small to cover its fee, or
  leaves less than 1 after it, is refused: "That is too little to move."

### Accounts

A character has **one account for each bank, and in it one balance for each
currency,** in the smallest unit. An account opens by itself at the first
deposit or the first transfer in. There is no opening step and no cost.

- **Amendment to ADR 0035, persistence.** The saved wallet document gains the
  accounts: `wallet/<name>` is
  `{ version = 1, b = { coin = 12345 }, k = { bank = { coin = 900 } },
  n = 17, nl = 15, l = { ... } }`. `b` is the wallet, `k` the accounts, `n`
  the count of bank actions written to the ledger, `nl` that count at the
  last logout, and `l` the ledger itself (see "The ledger", phase 1).
  They are **one key on purpose.** A deposit, a withdrawal and a transfer to
  your own account at another bank move money from one number to another
  inside one document, so one save is the whole change, and a crash can
  neither copy nor lose money.
- `max_balance` (ADR 0035) applies to each account balance.
- A bank balance has **no weight** and **cannot be stolen** (`wallet_steal`
  reads the wallet only). That is the point of a bank. A game rule of death
  or robbery that touches an account is a hook it writes, and it goes through
  `Bank.adjust`, so it is logged.
- A deleted character's documents are deleted, accounts and ledger (ADR
  0027, ADR 0030).
- **An away character's account works.** Every call of the `Bank` API takes a
  character name as well as a living, and changes the account whether or not
  the character is online (see "Transfers").
- **At login** a character whose `n` is above `nl` hears one sentence: "Your
  bank account changed while you were away: 2 new entries. Type statement to
  read them." The sentence is not repeated.

### Points: where a bank can be used

A **point** is a room or an object that belongs to a bank. Both use one
trait, `lode/std/bank_point`, through a `bank` field:

    room { bank = "bank", ... }                    -- a banking room

    item {                                         -- an ATM
      name = "ATM", ids = { "atm", "machine" }, bank = "bank",
      services = { "balance", "withdraw" }, fee = { flat = 2 }, max = 50000,
    }

An NPC can be a point too (a banker who is a person), and so can any other
object. The field is the same everywhere, and it is a schema change.

| Field | Meaning | Default |
|-------|---------|---------|
| `bank` | a bank id, or a table of the fields below with `id` | required |
| `services` | which of `balance`, `deposit`, `withdraw`, `transfer`, `exchange` this point gives | all |
| `fee` | a fee (same shape as above) added to the bank's for each action here | none |
| `max` | the most one action may move, in the smallest unit | none |
| `reach` | `"room"`, `"carried"` or `"both"` | `"room"` |
| `needs` | a needs text (ADR 0029) for who may use it, and `deny` for the refusal | open to all |

- A point is **in reach** when it is the room the character is in, an object
  in that room, or (only with `reach = "carried"` or `"both"`) an object the
  character carries. A handheld terminal is a carried point. A wall ATM is
  not.
- A point **does not know about time.** A closed bank, a power cut or a
  guard who is away is a hook on the event (below) that cancels with a
  sentence. Hours are a game rule.
- **Several points in reach.** If they share one bank it is used. If they name
  different banks, the player says which: `deposit 5 gold at ironvault`. With
  one bank in a game, a player never types a bank.

### Commands

`bank`, `deposit`, `withdraw`, `transfer`, `statement`, and `exchange` (ADR
0035, when the game has more than one currency). Each word is in `texts`.
All but `statement` exist for a character only while a point is in reach.
Elsewhere: "You are not at a bank."

    deposit 5 gold              deposit all
    withdraw 5 gold 3 copper    withdraw 200          -- smallest unit
    transfer 5 gold to Ana      transfer 5 gold to ironvault    -- my account
    bank                        bank all              bank fees
    statement                   statement 30 days     statement at ironvault

- Amounts use `Money.parse` (ADR 0035): a unit word names the currency, and a
  bare number is the smallest unit of the default currency.
- `all` means every currency the bank takes, in one sentence.
- `bank` says the accounts at the bank in reach. `bank all` says every
  account, at any point. `bank fees` says the fee of each action at this point,
  one short sentence each. `wealth` (ADR 0035) says only what is carried, and
  a game may turn on `remote_balance` to let `bank` work anywhere.
- **`statement` works anywhere by default.** It only reads the character's own
  record, so it needs no point. A game may set `remote_statement = false` to
  make it a point service like the rest.
- **`exchange` at a point** changes the carried wallet at the bank's rate and
  fee. The point is the changer (ADR 0035). It does not change a balance
  inside an account.

### Transfers

`transfer <amount> to <who>` moves money from the player's account at the
bank in reach. `<who>` is either:

- **one of the player's own banks** (a bank id or one of its `ids`): the money
  goes to **the player's own account at that bank.** Both accounts are in one
  document, so the move is atomic and instant. The other bank must take the
  currency. The fee is the source bank's and the point's. No acceptance is
  involved.
- **a character** that exists (the accounts daemon says so) and is not the
  sender: the money goes to **that character's account at the same bank.** The
  account opens by itself. **No one accepts a transfer.** The recipient
  cannot refuse or delay it, and nothing waits for a login.

**An away character's account works.** The bank edits a character's document
whether or not they are online, through `Chardoc.edit(name, fn, done)` (an
amendment to ADR 0027, below):

- If the character is online, the edit applies to the document in memory at
  once, in the same game tick.
- If they are away, the edits for one name run **one at a time**: the document
  is read, `fn` is applied, the document is saved, and `done` runs. A login of
  that name waits until the queue for it is empty, so an edit and a login can
  never lose each other's write. A queue holds at most 50 edits for one name,
  and a transfer that cannot join it is refused before anything is debited:
  "Ana's account is busy. Try again soon."
- `fn` is a pure function of the document. It may return an error, and then
  nothing is saved: a credit that would pass `max_balance` fails with "Ana
  cannot hold that much."

Order of a transfer to a character: the sender's debit is saved first, then the
recipient's edit runs. If the edit fails (a read error, a full account), the
sender is credited back with a ledger entry of kind `refund` and is told. A
crash between the two can lose the money and never copy it. A law checks that
no sequence of calls and failed saves produces more money than it began with.

- **Both sides are told.** The sender hears one sentence. An online recipient
  hears "Ana sends you 5 gold. You have 12 gold at the bank." An away recipient
  hears the login sentence (see "Accounts").
- A sender can make at most `transfer_rate` transfers a minute (default 10),
  so a flood cannot fill a ledger.

### Events

One kind (ADR 0020), `bank_action`. It is a kind because fees and limits
come from outside rules (a tax, a closed bank) and the seal keeps the
balance. `data.action` says which action it is. `apply` writes once.

| `action` | Data |
|------|------|
| `deposit` | `who, bank, point, currency, amount, fee` |
| `withdraw` | `who, bank, point, currency, amount, fee` |
| `transfer` | `who, to, to_bank, bank, point, currency, amount, fee` |
| `adjust` | `who, bank, currency, delta, reason` |

`who` and `to` are character names. `to` is nil for a transfer to the
player's own account, and then `to_bank` names the other bank. A hook
that cares about one action checks `ev.data.action`.

- **Fixed fields** (ADR 0020): `action`, `who`, `to`, `to_bank`, `bank`,
  `point` and `currency`, for every action that has them. A hook may
  change an amount or a fee, never the action, whose account, which bank
  or which point.
- **The seal** is keyed by `action`. It checks the final data, after every
  hook. For `deposit`, `withdraw` and `transfer`: the
  source has `amount + fee`, with the fee as hooks left it; the fee is whole
  and not below 0; the bank takes the currency; the amount is whole and
  above 0; the result is under `max_balance`; the point's `services` and
  `max`; the point's `needs`. A failure cancels with one sentence that says
  what is wrong. So a hook that raises a fee can never overdraw an account.
  The daemon may ask the same questions early, in `base`, for a quicker
  refusal, but the guarantee is the seal's. For `adjust`: the `delta` is
  whole, and the result is not below 0 and under `max_balance`.
- **`adjust`** is the one way a hook or a staff command changes an
  account for any other reason: a refund, a fine, a death rule, a fix. It takes
  a `reason` word and a signed `delta`. It works on an away character.
- **Everything else is a hook:** a limit each day, a closed bank, a level
  rule, a tax. A hook may change `fee` and may cancel with a sentence. The
  seal then checks the fee and the balance again.
- **API:** `Bank.balance(who, bank, currency)`, `Bank.deposit`,
  `Bank.withdraw`, `Bank.transfer`, `Bank.adjust`, `Bank.points(who)`. Author
  code uses the same calls. **Nothing else changes an account,** and each
  call writes its ledger entry (below).

### The ledger

**Every change to an account, and every bank action at a point, is one
ledger entry.** This is the record the statement reads, and it is the log the
owner asked for.

- **What is logged:** deposit, withdraw, transfer out, transfer in, the move
  to or from the player's own account at another bank, the fee of each, an
  `exchange` at a point, a `fee` for `balance` or `statement`, an `adjust`
  (with its `reason`), a `refund`, and a `recovered` entry (phase 2). A
  refused
  action changes nothing and writes no entry. Staff reads are logged
  separately (see "Staff").
- **An entry is plain data:**

      { s = 18,  t = 1798899900,  b = "bank",  c = "coin",  k = "deposit",
        a = 500, f = 25,  bal = 1400,  o = "Ana",  ob = nil,  p = "town/bank" }

  `s` is the sequence number of the character's ledger, `t` is real time in
  seconds (`time()`, UTC), `b` the bank, `c` the currency, `k` the kind, `a`
  the **signed change to that account balance, fee included when the account
  paid it,** `f` the fee, `bal` the **running balance after this entry,** `o`
  the other character for a transfer, `ob` the other bank for a move between
  the player's own accounts, and `p` the id of the room or object that was
  the point. A `fw = 1` says the fee was paid from the carried wallet (a
  deposit). An entry holds no free text from a player, only ids and one
  validated name.
- **The running balance is stored, not worked out.** `bal` is written with
  the entry, for that account (bank and currency). So the statement can be
  read from any window without the entries before it, and a dropped entry
  never breaks a balance.
- **Retention is `keep_days`, 60 by default, and never below 60.** The lint
  and the loader refuse a lower value. A game may raise it. No entry older
  than the limit is ever read by a command.

**Phase 1: a capped list in the wallet document.** This is what is built
first.

- **Where it lives.** The entries are a list, `l`, in the wallet document
  (ADR 0035), oldest first. The balance and its entry are in **one key**,
  so one save writes both. An action can never be missing from the ledger,
  and an entry never lacks its money. No day key, no sweep and no reconcile
  are needed.
- **The cap.** The list holds at most `ledger_cap` entries (default 2000,
  about 200 KB, well under the 1 MiB value limit). Each save first drops
  the entries older than `keep_days`. A character who makes fewer than
  about 33 bank actions a day keeps every entry for 60 days, which is most
  players. An away character's list is cut at its next edit or login, so an
  old entry may stay in the store, unread, until then.
- **At the cap.** When the list is full and no entry is older than
  `keep_days`, the oldest entry **merges** into the next entry of the same
  account: `a` and `f` add up, a count `m` adds up (1 when absent), the
  later `bal` and `t` stay, and `k` becomes `merged` when the kinds differ.
  No change is lost, the running balance stays right, and only the detail
  of the oldest entries is joined. The daemon logs once for the character.
- `n` in the wallet document is the number of actions written, so it is the
  last `s`, and `m` says how many actions a merged entry holds.

**Phase 2: day keys.** Built only when a measure shows characters whose
list would pass the cap, and used only for them.

- **Where it lives.** One key for each such character for each real day:
  `bankled/<name>/<yyyymmdd>` (UTC), a list of entries, saved through the
  `chardoc` rules of ADR 0027. The lib computes the keys it needs from the
  dates, so no scan is needed. A day document has at most 2000 entries.
  Past that, a new entry of the same kind, bank and currency merges into
  the last one, as in phase 1 (`a`, `f` and `m` add up, `bal` is the
  newest).
- **Deletion.** A day document is deleted when its date is more than
  `keep_days` days old (ADR 0030). So an entry lives at least 60 full days
  and at most 61. A daily sweep in the bank daemon deletes the one expired
  day for each such character, in slices of 20 characters for each
  `call_out` (a `call_out` never repeats, so each slice arms the next). It
  remembers the last day it finished in `state/banks`, so a server that was
  down for a week deletes the missed days when it starts. A character who
  logs in is purged at once.
- **A ledger and a balance are then two keys,** so rule 5 applies. The
  balance (the wallet document) is saved **first** and the ledger
  **second**, so a crash can leave an action missing from the ledger and
  never an entry without its money. When a ledger is read, the daemon
  compares `n` with the **sum of `m`** over its entries (not the count of
  entries, because a merged entry holds several actions). When the sum is
  lower, or the last `bal` does not equal the account, it adds one entry of
  kind `recovered` for the difference, with a `reason`, and logs an error
  once. The statement shows it. **A gap is never hidden.** An away
  character's entry is written the same way, through `Chardoc.edit`.
- **A server log line** is also written for each action with `log`: the
  bank, the kind and the currency. It holds no name and no amount, because
  logs are shipped to outside services.

### The statement

`statement [count | days N] [at <bank>] [in <currency>]`. It shows the
character's own entries, oldest first, each with the running balance of that
account.

- **Default:** the last 10 entries. `statement 30` shows 30. `statement days
  7` shows the last seven days. `days` is at most `keep_days`. One line first
  says what is shown: "Showing 10 of 42 entries from 3 November to 2
  January. Times are in your time zone, London." Dates are shown in the
  player's zone (ADR 0037, `Dt.format`), named once in that line. The ledger
  itself stays in UTC.
- **Spoken form (reader mode and plain text):** one sentence for each entry,
  in the same order, the same words every time:
  "2 January, 14:05. Deposit of 5 gold at the bank. Fee 25 copper. Balance
  14 gold." A transfer: "Sent 5 gold to Ana. Fee 5 copper. Balance 9 gold."
  A move: "Moved 5 gold to the Ironvault. Balance 9 gold." The first line of a
  window gives the opening balance: "Balance before: 10 gold."
- **Screen form:** a table with the columns time, action, amount, fee and
  balance, drawn with `Box` (`doc/lib/box.md`) inside `{visual}`. Each row has
  its spoken twin in `{reader}` (`doc/lib/conventions.md`). Wide tables wrap to
  the client's width through `Text.wrap_for`.
- Amounts and balances are words (`Money.format`). A `recovered` entry says
  "The bank could not record a change of 5 gold." A merged entry says "13
  deposits, 6 gold in all.", or "13 actions" when the kinds differ.
- **GMCP:** `Lode.Bank.Statement` with the rows as data, and the text above as
  the plain-text fallback (`doc/contracts/gmcp.md`). Not sent unless asked.

### Staff

A role with the permission `bank.audit` can read any character's statement:
`/ledger <name> [days N]`. It works on a character that is away (a read of the
document and the ledger). Each use writes one server log line with the staff
name and the character looked at. Nobody can change a ledger entry. A
correction is an `adjust`, which is itself an entry.

### Speaking

- One short sentence for each action, and then the balance it leaves at that
  bank: "You withdraw 5 gold. A fee of 25 copper is taken. You have 12 gold
  and 3 silver at the bank."
- `bank fees` reads each fee as words: "Deposits are free. A withdrawal costs
  5 copper and 1 percent. A transfer costs 1 percent." Lists use `Text.list`.
- Every amount is words (`Money.format`). A `bank` with no money says "You
  have no money at the bank."
- A refusal names what is missing: "The bank does not take scrip." "You need
  105 copper with the fee, and have 100." "The machine gives 500 at most."
  "There is no one called Ana."
- No table, box or colour carries a balance alone. A box is decoration
  (`{visual}`) and the words are the content.
- A point that `needs` something the player lacks says so, with the same words
  as an exit (ADR 0029). The machine does not make the player guess.

### Tooling and lint

`Lint.register("banks", fn)` reports:

- a point whose `bank` names no bank, with a did-you-mean hint;
- a `services` word that is not one of the five;
- a bank whose `currencies` names a missing currency;
- a fee that is not a number or a table of `percent` and `flat`, a `percent`
  outside 0 to 100, a `flat` that is not a whole number, or a `flat` table that
  names a missing currency;
- a fee on `statement` (a warning: a player can lose the record of what
  happened to them, and the fee is waived if they cannot pay);
- a `max` that is not a whole number above 0;
- a `keep_days` below 60, or one that is not a whole number (an error);
- a `ledger_cap` that is not a whole number from 100 to 5000 (an error);
- a `transfer_rate` that is not a whole number above 0;
- a default bank that a layer removed;
- a bank that no room or object uses (a warning);
- a point whose `needs` does not parse (the parser of ADR 0029);
- a bank id that equals a command word.

The builder command that lists a room shows each point, its bank and its
services.

## Consequences

- No driver change. The work is `lode/daemons/banks.lua` (registry, events,
  fees; the sweep in phase 2), `lode/util/ledger.lua` (entries, the cap,
  merge and statement; day keys and reconcile in phase 2),
  `lode/std/bank_point` (a trait), the `bank`, `services`, `fee`, `max` and
  `reach` fields in the schema, six commands and `/ledger`, the change to
  the wallet document, the `bankled/` family (phase 2), the permission
  `bank.audit`, the name check in the accounts daemon, the lint, a guide in
  `doc/lib/`, and a builder help topic that shows a room, an ATM and a
  banker NPC.
- **Amendments to ADR 0027 (`chardoc`):**
  - phase 2 only: a family may hold several keys for one character
    (`<prefix><name>/<part>`), and `Characters.forget` deletes every key of
    the family it can compute, for the window `keep_days`;
  - `Chardoc.edit(name, fn, done)` changes a character's document whether the
    character is online or not, one edit at a time for each name, with a login
    waiting behind the queue;
  - phase 2 only: the prefix `bankled/` is added to `PROTECTED`.
- **Amendment to ADR 0035:** the saved document has `k`, `n`, `nl` and `l`,
  the bank
  item in "Not decided" is this ADR, and the bank's fee is a sink of reason
  `bank_fee`.
- Needs a lexlegis law with a model of characters, banks, points and a clock
  over: deposit, withdraw and transfer with no fee, a flat fee, a percent fee
  and both, rounded up, and `all` with a fee; a refused overdraw and a refused
  overflow; a transfer too small for its fee; a bank that does not take a
  currency; an ATM with a subset of services, a surcharge and a `max`; a room
  and an ATM of one bank showing one account; two banks held apart; a
  transfer to the player's own account at another bank, refused when that bank
  does not take the currency; a carried point and a placed one; a point with
  `needs`; the default bank and the removal of it; **a transfer to an online
  character and to an away one, with no acceptance, and a login that races an
  edit;** a full queue; a refused credit that refunds; a failed save between
  the halves of a transfer (money lost or kept, never copied); a fee on
  `balance` that is refused and a fee on `statement` that is waived; **every
  balance change is in exactly one ledger entry, and the sum of the entries'
  `a` equals the balance;** each `bal` equals the one before plus `a`; the
  sum of `m` equals `n`; a full list merges its oldest entries and keeps
  every `bal`; **nothing older than `keep_days` is readable, and nothing
  newer is dropped,** through a clock that jumps days; in phase 2, a crash
  between the wallet and the ledger gives one `recovered` entry, a day with
  more than 2000 entries merges and keeps `bal`, and the sweep catches up
  after a server that was down; a statement of a window
  that starts in the middle; staff read of an away character; and a model where
  theft never reaches an account. It runs with no kit, with the fantasy kit
  and with the cyber test kit, and is checked with mutation tests through
  `scripts/capped` (`AGENTS.md`).
- Metrics: none new. Events count in `events{family}` (ADR 0020).
- Accessibility: money and balance are spoken, one sentence for each action,
  the fee named before and after, a statement that reads in a fixed order with
  no table needed, no symbol, no colour and no timer.
- Storage: about 100 bytes for each entry, at most `ledger_cap` entries in
  the wallet document in phase 1. In phase 2, 60 day documents for each
  such character at most, and one deleted key for each of them each day.

## Not done on purpose

- **Interest.** An account earns nothing. Interest is a money faucet that is
  hard to keep in balance. Lode ships none and documents none. A game that
  wants one can write it with a hook that calls `Bank.adjust`, and it then owns
  that faucet.

## Not decided here

- **A daily limit.** It needs a saved counter, so it is a hook for now.
- **A bank with its own reserve,** a bank run, a robbery, or a bank that
  fails. A game may write the rules with the events.
- **Loans and debt.** A balance is never negative here.
- **Guild and clan accounts** shared by many characters.
- **A transfer that names a bank other than the one in reach** for the
  source, and a transfer from one character's account at one bank to another
  character's at a different bank.
- **Export of a statement** to a file or mail.
- **Hours.** A hook that cancels with a sentence.
