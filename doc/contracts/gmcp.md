# GMCP conventions

How the lib talks GMCP with clients. The transport is in `doc/driver/networking.md`
(offer, subscriptions, limits). This page is what goes on top: the package names,
their JSON, and the rules the std lib follows.

Status: the driver side is built (`gmcp` efun, `gmcp` apply, `json_decode`). The std
lib does not send these packages yet. That is later work, and this page is its spec.
The names and shapes are the common ones several MUD clients (Mudlet, MUSHclient,
Blightmud) already understand.

## Rules

- **Names** are `Word.Word.Word`: letters, digits, underscore. Standard packages use
  `Capital.Case`. Lib-specific packages use the prefix `Lode.` (for example
  `Lode.Quest.Update`), so they never clash with a standard one.
- **Versions.** The client names a version in `Core.Supports` (`"Room 1"`). The
  driver drops it and matches the package or a parent. A shape never changes
  in a breaking way. If it has to, add a new package name, do not reuse the old one.
- **Subscription.** The lib sends only what the client asked for. `gmcp(id, pkg,
  value)` returns `false` when the client has no GMCP or did not list `pkg` (or a
  parent such as `Room`). Use that to fall back to text, or to skip. Never keep a
  second list in the lib.
- **JSON.** `value` is encoded by the driver: tables with keys `1..n` are arrays,
  others are objects (`{}` when empty). Numbers are numbers, not strings. Send ids
  and counts as numbers, names as strings.
- **Size.** Keep a message small (a few hundred bytes). The client's own messages are
  cut at 4096 bytes by the reader; keep ours under that too.
- **Privacy.** No passwords, no secrets, no other player's address or account name.
  Only what the character could see in the game anyway.
- **Order.** A message goes through the same queue as text, so it arrives in the
  order the lib sent it.

## Client to lib

| Package | Handled by | Notes |
|---|---|---|
| `Core.Supports.Set`, `.Add`, `.Remove` | the driver | Body is a list of `"Package version"`. The lib never sees these. At most 64 packages per client. |
| `Core.Hello` | the lib (`gmcp` apply) | `{"client": "Mudlet", "version": "4.17"}`. The lib may log it or pick quirks. Untrusted text: do not show it to other players unescaped. |
| `Core.Ping`, `Core.KeepAlive` | the lib | Optional. The idle timer already counts input only; the lib decides whether a ping counts. |
| anything else | the lib (`gmcp` apply) | Custom client packages. The lib decides. |

The master's optional `gmcp(self, id, pkg, data)` apply gets them. `data` is the raw
JSON text, so the lib decodes it only when it needs to:

```lua
function Master:gmcp(id, pkg, data)
  if pkg == "Core.Hello" then
    local v = json_decode(data)       -- nil, message on bad or oversized JSON
    if v then log_client(id, v.client, v.version) end
  end
end
```

The driver has already checked the package name and that `data` is JSON (or empty),
cut each frame at 4096 bytes, and charged each frame one token of the same flood bucket
as an input line, so a client that spams GMCP is dropped like one that spams text.
Messages sent during negotiation arrive right after `connect`. A failing `gmcp`
apply goes to `lib_error` like any other. A client message is hostile input: check
types after `json_decode` and never trust a field to be present.

## Lib to client

Standard packages the std lib will send, all subscription checked:

| Package | JSON | When |
|---|---|---|
| `Char.Vitals` | `{"hp": 40, "maxhp": 50, "mana": 10, "maxmana": 20, "moves": 30, "maxmoves": 40}` | Vitals change. Send at most once per tick, not per point lost. Fields that do not apply to a character may be left out. |
| `Char.Status` | `{"name": "Bob", "level": 3, "state": "standing"}` | Login, and when a field changes. Only changed fields need to be sent. |
| `Room.Info` | `{"num": 12, "name": "The square", "area": "Town", "exits": {"n": 13, "e": 14}, "x": 0, "y": 0, "z": 0}` | On entering a room. `num` is a number or string id the client can use as a map key. `exits` maps a direction to the room id it leads to. `x`, `y`, `z` are optional map coordinates. |
| `Room.Players` | `[{"name": "Alice"}, {"name": "Bob"}]` | After `Room.Info`, when who is in the room changes. Only players this one can see. |
| `Comm.Channel.Text` | `{"channel": "gossip", "talker": "Alice", "text": "hello"}` | A line on a channel, sent beside the plain text. `text` has markup stripped. |
| `Comm.Channel.List` | `[{"name": "gossip", "caption": "Gossip"}]` | Login, and when the player's channels change. |
| `Who.List` | `[{"name": "Alice", "fields": {"level": "level 12", "title": "Wanderer"}}]` | When the player types `who`. Never pushed on login or logout. Each value is plain text, markup stripped. |

Unlisted packages are not part of the std lib. Builders that add one use the `Lode.`
prefix and document it next to the code that sends it.

## Plain-text fallback, and `{reader}`

**Decision: GMCP never replaces text.** Every fact a package carries is also sent as text, always,
whether or not the client subscribed. GMCP is data for panels and mappers, sent beside the text.
Reasons: a screen-reader player may use a client that shows no panels, and the lib cannot
know what the client does with a package (`gmcp()` only says it was accepted). `{reader}` text
does not change with GMCP: it depends on reader mode alone. The one exception is data with
no text meaning (map coordinates). Use `gmcp()`'s result only to skip work, never to skip text.

| Package | Text the lib sends (subscribed or not) |
|---|---|
| `Char.Vitals` | The prompt and the score line, with `Text.pair`: "HP 20/30" on screen, "HP 20 of 30" in reader mode. |
| `Char.Status` | The login line and the score line (name, level, state in words). |
| `Room.Info` | The room name, description and exits as sentences, as on every look. `x`, `y`, `z` have no text. A map drawn in text goes in `{visual}` with a `{reader}` twin. |
| `Room.Players` | The "Also here: ..." line of the room text. |
| `Comm.Channel.Text` | The channel line itself. The package is a copy for client-side logs and panels. |
| `Comm.Channel.List` | The `channels` command lists them as text. |
| `Who.List` | The `who` lines themselves. |

Status: this is the rule the std lib will follow when it sends these packages. The `/map` demo
in `lode/master.lua` is the only sender today and follows it for coordinates only.
