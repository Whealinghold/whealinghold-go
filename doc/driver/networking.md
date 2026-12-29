# Networking: connections and telnet

Code: `driver/internal/server` (sockets, goroutines) and
`driver/internal/telnet` (the protocol). The goroutine layout is in
`architecture.md`. What the driver does with the result is in `output.md`.

## Principle: conservative until proven otherwise

Every client starts with the lowest profile: no colour, ASCII, not a screen
reader. Negotiation can only raise it, and only when the client says so. A
client that never answers, or is not a telnet client at all, keeps the
defaults and still works. The player's own `set_option` always beats what
negotiation found (`loop.client.set` tracks which options the player chose).

## What we negotiate

| Option | Status | Why |
|---|---|---|
| TTYPE (24) with MTTS | done | colour level, UTF-8, screen-reader flag |
| NAWS (31) | not yet | window width; nothing uses it yet |
| GMCP (201) | done | structured data (JSON) beside the text, e.g. map positions |
| ECHO (1) | done, server side | hide a password while it is typed (below) |
| MCCP2 (86), MSSP (70), CHARSET (42) | not yet | |

Anything else the client offers (`WILL x`) gets `DONT x`, and anything it asks
of us (`DO x`) gets `WONT x`. ECHO is the exception: we offer it ourselves, so
the client's `DO ECHO` and `DONT ECHO` get no reply. That is sent once per option, and we never reply
to `WONT`/`DONT`, so a confused client cannot start a loop (RFC 1143).

## The TTYPE exchange

```
server: IAC DO TTYPE                       (sent first, on connect)
client: IAC WILL TTYPE
server: IAC SB TTYPE SEND IAC SE  x3       (MTTS: ask for all three at once)
client: IS "MUDLET"                        client name
client: IS "XTERM-256COLOR"                terminal type
client: IS "MTTS 13"                       capability bits
```

Bits we read (checked against the MTTS spec, tintin.mudhalla.net/protocols/mtts):
1 ANSI, 4 UTF-8, 8 256 colours, 64 screen reader, 256 truecolor.

Each answer is combined with the earlier ones, and the loop is told whenever the
result changes (a `Terminal` event). Rules:

- Colour only rises within one session of answers: a vague name like `ANSI`
  never lowers what `MTTS 8` said. Unknown and `DUMB` names give no colour.
- Names are a guess: `*256COLOR` gives 256, `*TRUECOLOR` gives truecolor, a
  short list of known names (xterm, ansi, vt100, mudlet, ...) gives 16.
- MTTS bit 64 turns reader mode on. That is the client declaring it, not us
  guessing. A sighted user can turn it off with `/set reader off`.
- At most 8 answers are kept, and a sub-negotiation over 256 bytes is ignored.

## Other things the reader does

- Removes all telnet commands from the data the line scanner sees. `IAC IAC`
  becomes a literal 0xFF.
- Drops NUL bytes. `CR NUL` (how some clients send Enter) becomes a newline.
- Handles a command split across reads at any byte.

## Output side

The writer sends rendered text as is. Rendered text is ASCII or valid UTF-8, so
it never contains 0xFF and needs no IAC escaping. Negotiation replies are made
by the reader goroutine and sent through a separate small channel (`Conn.ctl`)
to the same writer goroutine, so the socket still has one writer. If that
channel is full the reply is dropped, which leaves the client on its defaults.

## Hidden input (ECHO) and secrets

`Host.ReadSecret(id, prompt, fn)` reads one line the player must not see typed,
such as a password.

- **Echo.** The driver sends the prompt, then `IAC WILL ECHO`: "I will do the
  echoing", and sends none, so the client stops showing what is typed. When the
  line arrives it sends `CR LF` (the player's Enter was not shown) and `IAC WONT
  ECHO`, then calls `fn`. The client's `DO ECHO` / `DONT ECHO` answers are
  swallowed by the reader: no reply, no bytes in the line stream. A `WONT ECHO`
  back would turn echo on again.
- **What `hidden` means.** `hidden` is true only when the client has shown it
  speaks telnet, meaning it has sent at least one telnet command (every real
  client answers the greeting with `WILL TTYPE`, `DONT GMCP` or similar). A raw
  socket never does, would show the echo request as junk, and gets only the
  prompt and `hidden = false`; its input is not hidden and the lib can warn.
  A client that has sent nothing yet in its first moments counts as not telnet;
  the 250 ms connect wait makes that rare. TLS is the same as plain telnet.
- **The line is a secret.** It goes to `fn` as its own apply, never to
  `Runtime.Input`, and nothing in the driver logs input lines. Error text from
  `fn` is logged, so the lib must not put the line in an error.
- **Always restored.** Echo and the newline come back whether `fn` succeeds or
  fails, when the client disconnects, and when it is kicked. If the connection
  closes before the line, `fn` never runs and nothing is kept.
- Errors: unknown connection; a `ReadSecret` already pending on that connection
  (`fn` may call `ReadSecret` again, for a retry).

## Kick, peer address

`Host.Kick(id, text)` sends `text`, then closes the connection once the text is
flushed (the writer drains its queue before it closes the socket; each write is
limited to 10 s). The lib's `Disconnect` runs once, after the current apply.
`Host.PeerAddress(id)` is the IP without the port, with IPv4-in-IPv6 shown as
IPv4, or "" if the connection is gone. It is personal data.

## Per-address limit

`-max-conn-per-ip` (default 0, no limit) caps the connections open at once from
one IP, counted over every listener (plain and TLS). A connection over the cap
receives `Too many connections from your address.` and is closed at once; it
gets no id, no `Connect` event and is not counted. The count drops when a
connection ends. IPv4 and IPv6 are compared as addresses (not `host:port`); an
IPv6 client is one address, not a /64. Behind a proxy every client shares the
proxy's address, so leave the limit off or high there.

## Screen-reader flag (MTTS bit 64)

What the driver does with the flag is an operator setting, `-reader` (or
`READER_POLICY`):

| Policy | Reader mode | `get_option(id, "mtts_reader")` |
|---|---|---|
| `auto` (default) | turned on for that client | `on` |
| `hint` | stays off; the lib may offer it | `on` |
| `ignore` | stays off | `off` |

A player's own `/set reader` always wins.

## Startup settings

Flags beat env vars, which beat defaults. `just` loads a `.env` file into the
environment. Every setting is one field of `config.Config` (`driver/internal/config`).
`config.Load` reads the flags and the environment, and `Validate` checks the values
and reports every problem at once; the driver then exits with code 2. A set but
unusable environment variable (`IDLE_TIMEOUT=soon`) is an error, not ignored.
`main` maps the `Config` onto each package's own settings, such as `loop.Config`.
`wheal -h` lists every flag with its environment variable. To add a setting, add a
field, one line in `Load`, and its rule in `Validate`, with a test.

| Flag | Env var | Default | Meaning |
|---|---|---|---|
| `-addr` | `LISTEN_ADDR` | `:4000` | Where to listen. |
| `-lib-dir` | `LIB_DIR` | `lib` | Directory of the Lua lib. |
| `-log-format` | `LOG_FORMAT` | `text` | `json` for production logs on stdout; anything else is readable text on stderr. |
| `-reader` | `READER_POLICY` | `auto` | Screen-reader policy (above). |
| `-timeout` | `APPLY_TIMEOUT` | `1s` | Time limit for one run of lib code. |
| `-memory` | `APPLY_MEMORY` | `256` (MiB) | Most the heap may grow during one run of lib code. |
| `-heap` | `HEAP_LIMIT` | `1024` (MiB) | Most the whole heap may hold while lib code runs. |
| `-db` | `DATABASE_URL` | `sqlite:whealinghold.db` | `sqlite:PATH` or `postgres://...`. |
| `-tls-addr` | `TLS_ADDR` | empty (off) | Where to listen for telnet over TLS, such as `:4443`. Empty turns TLS off. |
| `-tls-cert` | `TLS_CERT` | empty | PEM certificate file. Needed with `-tls-addr`. |
| `-tls-key` | `TLS_KEY` | empty | PEM private key file. Needed with `-tls-addr`. |
| `-max-conn-per-ip` | `MAX_CONN_PER_IP` | `0` (no limit) | Most connections open at once from one address, over all ports. Shown in the `starting` log line. |
| `-banner` | `DRIVER_BANNER` | off | On connect, show "Wheal" and the version and what was detected (colour level, UTF-8, GMCP, reader). `1`, `true`, `yes` or `on` turn it on. |

The banner uses what was negotiated at connect time. A slow client can finish
negotiating after it, and the banner is not shown again.

## Telnet over TLS

With `-tls-addr` set, the driver also listens for telnet inside TLS (1.2 or
newer). It is the same game: both ports feed one game loop, and the greeting
and negotiation are the same bytes inside the TLS stream. The plain port stays
as it is, for old clients. Without `-tls-addr` nothing changes.

If `-tls-addr` is set without both `-tls-cert` and `-tls-key`, or the pair
cannot be loaded, the driver exits with code 2 at startup.

A dev certificate:

```sh
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes \
  -keyout key.pem -out cert.pem -days 30 -subj /CN=localhost \
  -addext subjectAltName=DNS:localhost,IP:127.0.0.1
just serve-tls   # does this into .dev-cert/ and starts the driver
```

Test with `openssl s_client -connect 127.0.0.1:4443 -quiet`. In production, a
reverse proxy (such as HAProxy or stunnel) can end TLS and forward to the plain
port instead.

## GMCP

GMCP is the channel for data that is not text: map positions, vitals, room
info. The driver owns the transport; the lib decides what to say.

- **Offer.** The greeting includes `IAC WILL GMCP`. A client that answers
  `DO GMCP` has GMCP. Everything else gets nothing, so a lib that never calls
  `gmcp()` costs nothing and a plain client never sees a byte of it.
- **Subscriptions.** Clients list what they want in `Core.Supports.Set` (also
  `.Add` and `.Remove`), for example `["Room 1", "Char 1"]`. The driver keeps
  that list per client and handles those messages itself. A package matches if
  the client listed it or a parent, so `Room` covers `Room.Info`. A client that
  accepted GMCP but listed nothing gets nothing, as the spec says.
- **Sending.** The `gmcp` efun returns `true` if sent, `false` if this client
  does not take it. The lib can then send a text version instead. The message
  goes through the same queue as text, so it arrives in order (the map update
  lands after the room description that was sent before it).
- **Early messages.** Clients usually send `Core.Supports.Set` during
  negotiation. The server keeps up to 16 such messages and delivers them right
  after `Connect`, so the lib's first `gmcp()` call in `connect` already sees
  the client's subscriptions.
- **Limits.** A sub-negotiation over 4096 bytes is ignored. At most 64
  subscribed packages per client. Package names are `Word.Word`, letters,
  digits and underscore only, and the JSON is checked before sending.
- **Not done.** Client messages other than `Core.*` are logged and dropped:
  there is no apply for them yet. Add one (`gmcp(id, pkg, data)` on the
  runtime) when a lib needs to react to client data.
- **Package names are the lib's choice.** `Room.Info` with `x`, `y`, `z` is a
  convention several mappers understand, but the driver does not care.

## Known limits

- A client that is not telnet (`nc`, a raw socket bot) sees the three greeting
  bytes `IAC DO TTYPE` as junk at the start. Real telnet and MUD clients
  swallow them. If this matters, add a switch to skip the greeting.
- A new connection is held for up to 250 ms (`negotiationWait`) before the lib
  hears `connect`, so the welcome line already uses the negotiated profile. The
  wait ends as soon as the client has fully answered or refused TTYPE, so
  clients that speak telnet pay a few milliseconds. A silent client (`nc`, a
  bot) pays the whole 250 ms, then gets the defaults. The `Connect` event
  carries what was negotiated; later changes arrive as `Terminal` events.
- Unix `telnet` in line mode, and clients that send `IAC` commands we ignore
  (AYT, etc.), are not tested.
