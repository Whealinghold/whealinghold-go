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
| NAWS (31) | done | window size; `Resize` event, `get_option(id, "width"/"height")`, the `resize` apply |
| GMCP (201) | done | structured data (JSON) beside the text, e.g. map positions |
| ECHO (1) | done, server side | hide a password while it is typed (below) |
| CHARSET (42) | done | raises UTF-8 when the client agrees (a `Terminal` event) |
| EOR (25) | done | the `prompt` efun ends a prompt with `IAC EOR`, or `IAC GA` for telnet clients without EOR |
| MSSP (70) | done, on by default | server status block, from a snapshot (below) |
| MCCP2 (86) | done, on by default | output compression; `-mccp=false` turns it off (below) |

"Reader done" means `internal/telnet` handles it; the server, loop and lib do
not use it yet.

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

## NAWS, CHARSET, EOR and MSSP at the byte level

The greeting is `IAC DO TTYPE`, `IAC WILL GMCP`, `IAC DO NAWS`,
`IAC WILL CHARSET`, `IAC WILL EOR`, `IAC WILL MSSP`. Each option is acted on
once; `WONT`/`DONT` are never answered, so a refused option is never asked again.

```
NAWS     client: IAC WILL NAWS
         client: IAC SB NAWS w-hi w-lo h-hi h-lo IAC SE   (any 0xFF byte doubled)
CHARSET  client: IAC DO CHARSET
         server: IAC SB CHARSET REQUEST ";UTF-8" IAC SE
         client: IAC SB CHARSET ACCEPTED "UTF-8" IAC SE   (REJECTED changes nothing)
         client: IAC SB CHARSET REQUEST <sep><name><sep><name>... IAC SE
         server: IAC SB CHARSET ACCEPTED "UTF-8" IAC SE   (if UTF-8 is listed)
                 IAC SB CHARSET REJECTED IAC SE           (otherwise)
EOR      client: IAC DO EOR              sets Caps.EOR; no reply
         prompt: IAC EOR (239) if Caps.EOR, else IAC GA (249)
MSSP     client: IAC DO MSSP             calls OnMSSP; the owner sends
         server: IAC SB MSSP MSSP_VAR name MSSP_VAL value ... IAC SE
```

- NAWS: the size is ignored unless the client sent `WILL NAWS`, is not exactly
  4 bytes, has a zero side, or is over 1000 columns or 500 rows. `OnResize(w, h)`
  fires only when the size differs from the last good one.
- CHARSET: UTF-8 is raised only (never lowered, so `MTTS` bits stay). We answer
  at most 8 client requests. `[TTABLE]` requests are skipped (no tables).
  Names compare without case.
- EOR: we never offer SUPPRESS-GO-AHEAD.
- MSSP: `MSSP()` removes the bytes 0x00, 0x01 and 0x02 (and invalid UTF-8) from names and
  values, drops empty names, and leaves out any variable that would take the
  block over 4096 bytes.

## MCCP2 output compression

On by default (`-mccp`). The library entry points `ServeFlood` and `ServeMCCP(..., false)`
do not offer it; `server.ServeOptions` with `Options{MCCP: true}` does, and `main`
passes the flag. When on, the
greeting ends with `IAC WILL MCCP2` (`telnet.GreetingMCCP()`).

```
server: IAC WILL MCCP2                 (in the greeting)
client: IAC DO MCCP2
server: IAC SB MCCP2 IAC SE            (plain; everything after these bytes is one zlib stream)
server: <zlib data ...>                (flushed after every write)
```

- Only the writer goroutine switches. The reader answers `DO MCCP2` once by
  queueing the start sequence (`telnet.MCCPStart()`) on the control queue; the
  writer writes it, then makes a zlib writer. Everything it writes later (text,
  ECHO and GMCP bytes, replies) goes through it, so order is exact. Negotiation
  replies queued before the start stay plain.
- Each write ends with a sync flush (zlib `Z_SYNC_FLUSH`), so a prompt is never
  held back in the compressor. An empty write sends nothing.
- On close (a kick text, a flood bye, shutdown) the writer flushes the queue
  through the compressor, finishes the stream (final block and checksum), then
  closes the socket. A write error skips this.
- Over TLS the compression is inside the TLS stream, so TLS sees only
  ciphertext of the compressed bytes.
- `DONT MCCP2` is ignored: we send nothing and do not end the stream. A client
  that sent `DO` and then changes its mind is not supported. A `DO MCCP2` we
  never offered gets `WONT MCCP2`. MCCP version 1 (option 85) is refused.
- Resources: the zlib writer (a few hundred KB) exists only from the agreement,
  at level 4 (`mccpLevel`, a constant: text shrinks well, CPU stays low). It is
  taken from a `sync.Pool` and put back when the writer goroutine ends, on every
  exit path, so no goroutine or buffer outlives the connection.
- Security: the client controls only whether we compress, once per connection.
  We never decompress client data, so there is no decompression-bomb risk. The
  usual BREACH/CRIME caveat (an attacker who can inject text and watch sizes)
  applies to secrets only; passwords are never echoed to clients.

## Wiring: resize, prompts and MSSP

- **NAWS.** The reader keeps the latest size on the `Conn` and sends at most one
  `Resize` event per 200 ms per connection (charged to the flood bucket; over the
  limit the report is dropped like a line). The size known at connect rides on the
  `Connect` event, so `connect` already sees it. The loop keeps it per client for
  `get_option(id, "width")` and `"height"` (`0` when unknown) and calls the optional
  `resize` apply.
- **CHARSET.** The reader's caps callback raises UTF-8 through the same `Terminal`
  event as TTYPE; a player's own `set_option("utf8", ...)` still wins.
- **Prompts.** The `prompt` efun renders like `send`, then the loop appends the marker:
  `IAC EOR` if the client agreed to EOR, `IAC GA` if it has sent a telnet command,
  nothing otherwise. It is the last bytes of one queued string, so ordering, MCCP2 and
  the flood and slow-client rules are those of `send`. `read_secret` does not use it.
- **MSSP.** A connection goroutine never calls the lib. The loop builds a snapshot
  (`server.MSSP`, behind an atomic pointer) at start and on each heartbeat:
  `NAME` (`-mud-name`), optional `HOSTNAME` and `WEBSITE`, `PLAYERS` (connected
  count) and `UPTIME` (start time, unix seconds), then the extras from the master's
  optional `mssp(self)`, which is asked at start and then once a minute. The driver's
  names win over the lib's (compared without case); extras are bounded (32 pairs,
  names 64 bytes, values 256 bytes, whole block 4096 bytes) and stripped of the MSSP
  marker bytes. `OnMSSP` queues the snapshot frame. A client that asks before the
  loop has built the first snapshot (the first moments after start) gets no reply.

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
A client that never reads is dropped by the 10 s write deadline; a client that
trickles bytes just under it is not (each write gets a fresh 10 s), so a flush at
close can last longer. Tests: `server/slow_test.go`, `loop/slow_test.go`.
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
| `-master` | `MASTER` | `game/master` | The master object inside the lib, without `.lua`. It inherits `lode/master`. |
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
| `-mccp` | `MCCP` | on | Offer MCCP2 output compression. `-mccp=false` turns it off. |
| `-mssp` | `MSSP` | on | Answer MSSP requests. `-mssp=false` turns it off (a client that asks then gets no reply). |
| `-mud-name` | `MUD_NAME` | `Wheal` | `NAME` in the MSSP block. Not empty, at most 256 bytes. |
| `-mssp-hostname` | `MSSP_HOSTNAME` | empty | `HOSTNAME` in the MSSP block; empty means not sent. |
| `-mssp-website` | `MSSP_WEBSITE` | empty | `WEBSITE` in the MSSP block; empty means not sent. |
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
- **From the client to the lib.** Every client message except
  `Core.Supports.Set/Add/Remove` (the driver keeps that list and the lib never
  sees it) goes to the master's optional `gmcp(self, id, pkg, data)` apply, with
  `data` as raw JSON text (`""` if the client sent none). `Core.Hello` and
  `Core.Ping` do reach it. The loop drops a message whose package name is bad
  or whose body is not JSON, and one from a connection that is gone. Each frame
  already paid a token from the same flood bucket as a text line, so a client
  cannot flood the lib with GMCP; sustained overflow kicks it. Messages sent
  during negotiation arrive right after `Connect`. Errors go to `lib_error`
  like any apply. See `doc/contracts/gmcp.md`.
- **Package names are the lib's choice.** `Room.Info` with `x`, `y`, `z` is a
  convention several mappers understand, but the driver does not care.

## Known limits

- A client that is not telnet (`nc`, a raw socket bot) sees the greeting bytes
  (`telnet.Greeting`, 18 bytes, 21 with the MCCP2 offer) as junk at the start. Real telnet and MUD clients
  swallow them. If this matters, add a switch to skip the greeting.
- A new connection is held for up to 250 ms (`negotiationWait`) before the lib
  hears `connect`, so the welcome line already uses the negotiated profile. The
  wait ends as soon as the client has fully answered or refused TTYPE, so
  clients that speak telnet pay a few milliseconds. A silent client (`nc`, a
  bot) pays the whole 250 ms, then gets the defaults. The `Connect` event
  carries what was negotiated; later changes arrive as `Terminal` events.
- Unix `telnet` in line mode, and clients that send `IAC` commands we ignore
  (AYT, etc.), are not tested.
