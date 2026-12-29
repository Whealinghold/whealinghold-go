# Efuns: functions the lib calls on the driver

Registered as Lua globals in `driver/internal/vm/luart/objects.go`. Keep this file
and that list in step. Efuns run on the game loop goroutine, inside an apply.
They never block and never call back into the lib (runtime.md, rules 4 and 5).
On an error, an efun raises a Lua error. The lib can catch it with `pcall`, or it
ends the apply and the driver logs it.

## `send(id, text)`

Queue `text` for the client `id`. `text` is markup: the driver renders it for that
client's options (`doc/driver/output.md`), so `{red}` becomes the right colour code,
or nothing. Player-written text must go through `escape()` first. `id` is the connection id the driver passed to
an apply. Sending to a client that is gone does nothing. If the client is too
slow (output buffer full), the driver drops it and calls `disconnect` after the
current apply returns.

```lua
send(id, "Welcome.\n")
```

## `escape(text)`

Return `text` made safe to embed in markup: every `{` is doubled, so it renders
as itself. Use it on anything a player wrote.

```lua
send(id, name .. " says: " .. escape(line) .. "\n")
```

## `get_option(id, name)` and `set_option(id, name, value)`

Read or change how output is rendered for client `id`. Options:

| name | values | default |
|---|---|---|
| `colour` | `none`, `16`, `256`, `truecolor` | `none` |
| `utf8` | `on`, `off` | `off` |
| `reader` | `on`, `off` (screen-reader mode) | `off` |

Two more names are read-only with `get_option` (`on` or `off`): `gmcp` (the
client accepted GMCP) and `mtts_reader` (the client said it uses a screen
reader; always `off` under the `ignore` policy).

Two more are read-only numbers: `width` and `height`, the client's window size in
columns and rows from NAWS. They are `0` when the client never reported one (no NAWS,
or an invalid size). Read them in `connect` or `resize` to wrap text.

Errors: unknown option, bad value, or a client that is gone. A failed
`set_option` changes nothing. The driver will also set `colour` and `utf8`
itself once telnet negotiation exists. A later `set_option` always wins.

```lua
local ok, err = pcall(set_option, id, "colour", "256")
```

## `prompt(id, text)`

Like `send`, then ends the prompt line for the client with a marker, so clients that
show prompts apart from output (Mudlet, TinTin++) can place it. `text` is markup and
is rendered exactly as `send` renders it; the marker is added after rendering, so it
is never escaped, coloured or counted as text. The marker is `IAC EOR` if the client
agreed to EOR, `IAC GA` if it speaks telnet but did not, and nothing for a raw socket
(`nc`, bots), which gets plain text. It goes through the same queue as `send`, so it
keeps its order, and it is compressed with the rest under MCCP2. Use `prompt` for the
line that waits for input; use `send` for everything else. `read_secret` prompts are
sent with `send`: no marker, because the echo-off bytes follow at once. A client that
is gone is a no-op.

```lua
prompt(id, "{green}HP 10/10{/}> ")
```

## `json_decode(text)`

Turns JSON text into a Lua value: objects and arrays become tables, `null`
becomes `nil`. Returns `nil, message` (it does not raise) for text over 64 KiB,
nesting over 16 levels, trailing data or invalid JSON, so it is safe on client
data. Use it on the `data` of the `gmcp` apply (`doc/contracts/gmcp.md`).

```lua
local v, err = json_decode(data)
if not v then return end
```

## `gmcp(id, package, value)`

Sends structured data to client `id` (see `doc/driver/networking.md`). `value`
is a string, number, boolean, `nil` or table, encoded as JSON. A table with keys
`1..n` is an array; any other table is an object (an empty one is `{}`). Object
keys must be strings, functions are errors, and nesting stops at 16 levels.

Returns `true` if sent. Returns `false` if the client has no GMCP or did not ask
for `package`, so the lib can send text instead. Errors: a bad package name, a
value that cannot be encoded, or a client that is gone. `get_option(id, "gmcp")`
says `on` or `off` without sending anything.

```lua
if not gmcp(id, "Room.Info", {name = "Start", x = 0, y = 0, z = 0}) then
  send(id, "You are at Start.\n")
end
```

## `call_out(obj, method, seconds, ...)`, `remove_call_out(handle)` and `remove_call_outs(obj)`

After `seconds`, calls `obj:method(...)` as its own apply on the game loop.
`seconds` may be fractional; a negative one means now; it is capped at a year.
Extra arguments (up to 16) are passed to the method. Returns a handle.

This is the LPC form: you name an object and a method, not a function. The
method is looked up when the call runs, not when it is scheduled, so an
`update()` in between takes effect. (A function value would keep the code it was
defined with, which is why the driver does not accept one.)

- `remove_call_out(handle)` cancels one call. It returns `true` if it was still
  pending.
- `remove_call_outs(obj)` cancels every pending call on `obj` and returns how
  many. Call it when an object goes away. The sample lib does it when a player
  disconnects.
- The method runs under the same time limit as any apply. If it errors, or the
  object no longer has the method, the error is logged and the call is dropped.
  A call never repeats by itself.
- Calls run in due order, and equal times in the order scheduled. A call added
  while others run waits for the next round, so a method that calls
  `call_out(self, "me", 0)` cannot starve the network.
- Errors: the object has no such method now (this catches typos at once), `obj` is
  not a table, a bad delay (NaN or infinite), more than 16 arguments, or too many
  pending calls (100000).
- Arguments are held until the call runs, so do not pass large tables you could
  pass by id instead.

```lua
local h = call_out(player, "ding", 3, "door")   -- player:ding("door") in 3 seconds
remove_call_out(h)
remove_call_outs(player)                         -- or: forget all of them
```

## `save_object(key, table)`

Save `table` under `key` and return at once. The write happens later, off the game
loop. Raises an error if the key is bad (`doc/driver/persistence.md`, "Keys and
values"), the table cannot be encoded as JSON or is over 1 MiB, the master's
`valid_save` hook refuses, the write queue is full, or persistence is not
configured. If the database fails later, the driver logs it and calls the master's optional
`save_failed(key, reason)` apply (`doc/contracts/applies.md`).

```lua
save_object("player/" .. name, {name = name, level = 3, items = {"sword"}})
```

## `restore_object(key, obj, "method")`

Read `key`. Later, as its own apply, the driver calls `obj:method(key, data, err)`.
`data` is the saved table, or `nil` if nothing was saved. `err` is a string if the
read failed, otherwise `nil`. The method is checked now and looked up when the
call runs, so a reload in between takes effect. Errors as for `save_object`, with
`valid_restore` as the hook, and also if `obj` has no such method.

The object may be gone by the time the result arrives (the player left). Check
that before using it. A save made earlier by the same lib is always visible to
the restore.

```lua
function Player:recall() restore_object("player/" .. self.name, self, "recalled") end
function Player:recalled(key, data, err) if data then self.level = data.level end end
```

## `list_objects(prefix, obj, "method")`

List the saved keys that start with `prefix`. Later, as its own apply, the driver
calls `obj:method(prefix, keys, err)`. `keys` is an array of strings in sorted
order (empty if none), or `nil` with `err` set if the listing failed. An empty
prefix lists everything. The prefix may contain only `a-z`, `0-9`, `_`, `-` and
`/`. At most 10000 keys come back: with more, `err` says to use a longer prefix.
Errors as for `restore_object`, with the `valid_list` hook.

Use it to find saved objects at boot, for example every item dropped in a room.
Rooms and NPCs are scripts and are not listed; they are rebuilt from lib source.

```lua
list_objects("item/", self, "found")
function World:found(prefix, keys, err)
  for _, key in ipairs(keys) do restore_object(key, self, "rebuild") end
end
```

## `load_object(path)` and `inherit(path)`

Load the program at `path` and return its class table. The file runs the first
time only. Later calls return the same table. `inherit` is the same function,
named for how it is used.

- `path` is relative to the lib root: `"std/room"`, `"/std/room"` and
  `"std/room.lua"` are the same program.
- Errors: bad path (`..`, absolute, symlink out of the lib), file not found,
  syntax or runtime error in the file, the file does not return a table, an
  inherit cycle.

```lua
local Living = inherit("std/living")
local Player = setmetatable({}, {__index = Living})
```

## `clone_object(path)`

Make a new object of the program at `path` and call its `create()` if it has
one. Returns the object. Loads the program first if needed. Errors as for
`load_object`, plus any error raised by `create()`.

```lua
local p = clone_object("std/player")
```

## `object_path(obj)`

Returns the program path `clone_object` made `obj` from (`"std/player"`), or `nil` if
`obj` did not come from `clone_object`. The driver records it, so lib code cannot
fake it. `std/persistent.lua` uses it to keep each program's saved state in its own
key namespace.

## `object_maker(obj)`

Returns the lib file (`"master.lua"`) whose code called `clone_object` for `obj`, or
`nil`. The driver records it, so lib code cannot fake it. `std/accounts.lua` serves
records only when it was cloned by `master.lua`, so a builder who clones it gets
nothing.

## `update(path)`

Reload a program in place. The file runs again and its class table is updated
with the new code. Existing objects and subclasses keep their identity and see
the new code at once. If the new file fails, the old code stays and the error is
raised. Object fields survive. File-level locals do not.

```lua
update("std/player")
```

## `log(text)`

Write `text` to the driver log at info level.

## `read_secret(id, prompt, obj, "method")`

Send `prompt` (markup) to connection `id`, ask the client not to echo what it
types, and take that connection's **next line** out of normal input. Later, as its
own apply, the driver calls `obj:method(id, line)`. The line never reaches
`input()` and is never logged. Echo comes back on (and a newline is sent) when the
line arrives, even if the method fails. Returns `true` if the client was asked to
hide its input, `false` if it cannot (the prompt is still sent). The method is
looked up when it runs.

- Errors: the connection is gone, it already has a `read_secret` pending, `obj` has
  no `method`, or the call is made from inside a `valid_*` hook. If the connection
  closes first, the method is never called.

```lua
read_secret(id, "Password: ", self, "got_password")
```

## `hash_password(secret, obj, "method")`

Hash `secret` with argon2id on the driver's worker pool, off the game loop. Later,
as its own apply, the driver calls `obj:method(hash, err)`. `hash` is a PHC string
(`$argon2id$v=19$m=19456,t=2,p=1$...`). On failure `hash` is `nil` and `err` is the
short string `"hash failed"`.

- `secret` is a string of 1 to 1024 bytes.
- Errors: bad arguments, `obj` has no `method`, `"busy"` when the worker queue is
  full (try again later), or the call is made from inside a `valid_*` hook.
  No error ever contains the secret.

```lua
hash_password(pw, self, "hashed")
function Login:hashed(hash, err) self.hash = hash end
```

## `check_password(secret, hash, obj, "method")`

Check `secret` against the PHC string `hash`, on the worker pool. Later
`obj:method(ok, rehash, err)` runs. `rehash` is `true` when `ok` is true and the
stored parameters are weaker than the current ones: hash the password again and
save the new hash. A malformed or out-of-bounds hash gives `ok = false`,
`err = "bad hash"`. Otherwise `err` is `nil`.

- `secret` is 1 to 1024 bytes, `hash` at most 1024.
- Errors: as for `hash_password`. No error contains the secret or the hash.

```lua
check_password(pw, self.hash, self, "checked")
function Login:checked(ok, rehash, err) end
```

## `random_secret(n)`

Returns `n` random bytes (8 to 64) from the system source as lower-case hex (a
string of `2n` characters). Use it for tokens. Errors if `n` is out of range.

## `digest(text)`

Returns the SHA-256 of `text` as lower-case hex. It is not for passwords: use
`hash_password`. It suits tokens you store in place of the token itself.

## `kick(id, text)`

Send `text` (markup) to connection `id`, then close it. The lib's `disconnect`
follows once, after the current apply, as for any dropped client. Kicking a
connection that is gone does nothing.

## `peer_address(id)`

Returns the client's network address without the port (`"203.0.113.5"`, `"::1"`),
or `nil` if the connection is gone. It is personal data: do not log it or show it
to players.

## `shutdown([seconds])`

Start a graceful stop that ends in `seconds` (0 to 3600, default 0). The master's
`shutdown(seconds_left)` apply runs at once and then every second (see `applies.md`);
after the call with `0` the driver flushes the queued saves and exits. Input, call_outs
and new connections carry on during the countdown; the lib decides what to do with them.
The same countdown starts on SIGINT or SIGTERM, with the operator's
`-shutdown-countdown`. It needs the master's `valid_shutdown(caller)` hook to return
`true`; with no hook it is denied.

- Errors: `seconds` out of range, permission denied, or a stop already under way.

## `set_idle_timeout(id, seconds)`

Set how long connection `id` may send no input before the driver drops it. `0` turns
the check off for this connection; otherwise `seconds` is from 10 to 86400. The new
limit counts from the client's last line. The driver warns the client shortly before the
drop (30 seconds, or a quarter of the limit if that is less) and then closes it. The
lib's `disconnect` follows as for any dropped client. Every new connection starts
with the operator's `-idle-timeout` (default: never). A `read_secret` wait is not
special: the client must answer the prompt in time, and the line it sends counts as input.
Driver checks run on the heartbeat, so the drop can come a heartbeat (2 seconds) late.

- Errors: `seconds` is out of range, or the connection is gone.

## `time()`

Returns the current unix time in seconds, as an integer-valued number.

## `bind_connection(id, obj)`

Hand connection `id` to `obj`: the driver then calls `obj:input(id, line)` and
`obj:disconnect(id)` instead of the master's. `obj` is a table. Pass `nil` to give
the connection back to the master. The master's `connect` may return a table to
bind it from the start (`applies.md`). The binding ends when `disconnect` is
delivered, whether or not it fails.

```lua
bind_connection(id, player)   -- the player object now gets this client's input
bind_connection(id, nil)      -- the master gets it again
```

## `http_request(request, obj, "method")`

Call a web service, off the game loop. Later, as its own apply, the driver calls
`obj:method(response)`. It returns nothing. **Off unless the operator turned it on**
(`-http-allow`): otherwise it errors with `"outbound http is not configured"`.
Details and the operator's settings are in `driver/http.md`.

`request` is a table. Unknown fields are an error.

- `url`: a string, or `{secret = "name"}` to use a URL the operator stored (a webhook
  URL is itself a secret). `https` only, unless the operator allowed plain http for
  that host. No `user:pass@`. At most 2048 bytes.
- `method`: `GET` (default), `POST`, `PUT`, `PATCH`, `DELETE` or `HEAD`.
- `headers`: name to value. A value is a string, or `{secret = "name", prefix = "Bearer "}`.
  Up to 16 headers and 4096 bytes. `Authorization` is allowed only through a secret.
  `Host`, `Cookie`, `Content-Length`, `Transfer-Encoding`, `Connection`,
  `Accept-Encoding`, `User-Agent`, `Proxy-*` and `X-Forwarded-*` are refused.
- `body`: a string, not with `GET` or `HEAD`; the operator sets the size limit.

`response` is `{status, headers, body, err}`. On success `err` is `nil`, `status` is the
HTTP status (a 3xx is returned as it is: redirects are not followed), `headers` holds
only a short list of safe headers with lower-case names (`content-type`, `retry-after`,
`etag`, `date` and a few more) and `body` is the whole body, or the call fails: a
body over the limit is an error, never a cut-off. On failure `status` is `0`, `body` is
`""` and `err` is a fixed sentence such as `"denied: host not allowed"`,
`"denied: address not allowed"`, `"rate limited"`, `"busy"`, `"failed: timeout"`,
`"failed: response is too big"` or `"bad request: ..."`. `err` never holds a URL, a header
or a secret, and the driver hides a secret that a server echoes back.

- Errors raised at once: bad arguments, `obj` has no `method`, HTTP is not configured,
  `"busy"` when the queue is full, or the call is made from inside a `valid_*` hook.
  A secret name the operator never defined is not an error here: it shows up as
  `err = "bad request: unknown secret"` in the response.
- The lib cannot read a secret, and no secret reaches a log, an error or the response.
- At shutdown queued requests are dropped and running ones cancelled. The callback is
  then not called.

```lua
http_request({
  url = {secret = "discord_webhook"}, method = "POST",
  headers = {["Content-Type"] = "application/json"},
  body = '{"content": "The boss was slain."}',
}, self, "posted")
function Reporter:posted(res) if res.err then log("webhook: " .. res.err) end end
```

## Planned

The `idp_*` family is specified in `accounts.md` (phase 2). It is not built yet.
