# Efuns: functions the lib calls on the driver

Registered as Lua globals in `driver/internal/vm/luart/objects.go` and `objmodel.go`. Keep this file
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
keys must be strings, functions and objects (registered handles) are errors, and
nesting stops at 16 levels.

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
  pending. Only the lib file that scheduled a call can cancel it: from any other
  file it returns `false` and changes nothing, so builder code cannot stop the
  lib's timers.
- `remove_call_outs(obj)` cancels the pending calls on `obj` that the calling
  file scheduled and returns how many. `obj` must be a live object. `destruct` does this for you.
- The method runs under the same time limit as any apply. If it errors, or the
  object no longer has the method, the error is logged and the call is dropped.
  A call never repeats by itself.
- Calls run in due order, and equal times in the order scheduled. A call added
  while others run waits for the next round, so a method that calls
  `call_out(self, "me", 0)` cannot starve the network.
- `obj` must be a live object (see `objectp`). Destructing an object cancels its
  pending calls, and a call that still arrives for a destructed object is dropped.
  At most 256 pending calls per object.
- Errors: the object has no such method now (this catches typos at once), `obj` is
  not a live object, a bad delay (NaN or infinite), more than 16 arguments, or too many
  pending calls (256 on one object, 100000 in all).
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
values"), the table cannot be encoded as JSON or is over 1 MiB, or holds an object
(`save_object: value.items[2] is an object; save its path or id`), the master's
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

- `path` is relative to the lib root: `"lode/std/room"`, `"/lode/std/room"` and
  `"lode/std/room.lua"` are the same program.
- Errors: bad path (`..`, absolute, symlink out of the lib), file not found,
  syntax or runtime error in the file, the file does not return a table, an
  inherit cycle.

```lua
local Living = inherit("lode/std/living")
local Player = setmetatable({}, {__index = Living})
```

## `clone_object(path)`

Make a new object of the program at `path` and call its `create()` if it has
one. Returns the object. Loads the program first if needed. The driver records
the program path and the calling file (`object_path`, `object_maker`).

- The master's optional `valid_clone(self, caller, path)` is asked first. No hook
  means yes. `false`, `nil`, any other value or an error means no, and the call
  raises. The hook may not clone, destruct, move, save or restore.
- `create()` runs inside the caller's apply, under its time limit. If it raises
  or times out, the half-made object is unregistered and the error propagates, so
  no half-built object survives. `create` and `remove` may nest 16 deep
  (`apply nesting too deep`).
- At most `-max-objects` live objects (a soft cap: dropped clones leave the count
  after a garbage collection): `too many objects (100000); most are lode/std/item`.
- The master cannot be cloned after boot. Other errors are those of `load_object`.

```lua
local p = clone_object("lode/std/player")
```

## `get_object(path)`

The one object (the *blueprint*) of a program: made on the first call (`create()`
runs once), the same table after that. Rooms and services are blueprints; items and
NPCs are clones. Same checks and caps as `clone_object`, including `valid_clone`.
A failed load or `create()` caches nothing: the next call tries again. A program
whose `create()` is still running that is asked for again raises
`blueprint cycle: a -> b -> a`. `destruct` forgets the blueprint, so the next call
makes a fresh one. `update` keeps it, with its identity and fields.

## `find_object(path)`

The blueprint of `path` if it is loaded, else `nil`. Never loads anything.

## `objectp(x)`

`true` only for an object the driver made that has not been destructed. `false` for
a destructed object, a forged `setmetatable({}, Class)`, a class table, and any
other value. Never raises. This is the one liveness test: do not test a handle by
its fields.

## `object_name(obj)`

`"path"` for a blueprint, `"path#serial"` for a clone, for logs and messages. Never
build a key from it. Works on a destructed object. Raises for a non-object.

## `has_program(path)`

`true` if the lib has a program file for `path` (a regular file inside the lib
root). It reveals nothing `load_object` would not. Use it to check exits.

## `read_text(path)`

Read a text file (`.txt` or `.md`) from the lib: help topics and screens
(`doc/lib/texts.md`). Returns the contents as a string, or `nil, reason`
where `reason` is `"not found"` (no such file, not a regular file, or a
symlink out of the lib) or `"too big"` (over 64 KiB). It is read-only and
confined to the lib directory, like `load_object`. Nothing is cached: each
call reads the file, so an edit shows at once.

- `path` is relative to the lib root, as for `load_object` (a leading `/` is
  allowed), and must end in `.txt` or `.md`.
- Errors: a path that does not end in `.txt` or `.md`, or is bad (`..`, an
  empty element).
- The text is the author's, so it is trusted as markup. Never build `path`
  from player text without checking it first (`lode/util/texts.lua` does this
  for you).

```lua
local text, why = read_text("game/screens/welcome.txt")
```

## `list_text(dir)`

The names of the `.txt` and `.md` files directly in `dir` (a lib path with no
trailing slash), with the extension, as a sorted array. A missing directory
gives an empty array. Only regular files are listed. At most 1000 names come
back. Errors: a bad `dir` (`..`, an empty element).

```lua
for _, name in ipairs(list_text("game/help/player")) do ... end
-- "magic.md", ...
```

## `list_programs(dir)`

The program names in `dir` (a lib path with no trailing slash): the regular
`.lua` files directly in it, without the extension, as a sorted array. Each
name joined to `dir` is a path `load_object` takes. A missing directory gives an
empty array. Only regular files are listed, so a symlink out of the lib is
skipped. At most 1000 names come back. Errors: a bad `dir` (`..`, an empty
element). It reveals what `has_program` would, so it needs no hook.

```lua
for _, name in ipairs(list_programs("lode/cmds/players")) do ... end
-- "drop", "get", "look", ...
```

## `list_dirs(dir)`

The names of the directories directly in `dir` (a lib path with no trailing
slash), as a sorted array. A missing directory gives an empty array. Only real
directories are listed, so a symlink out of the lib is skipped. At most 1000
names come back. Errors: a bad `dir` (`..`, an empty element). The check for a
game (`lode/util/lint.lua`) uses it to find every area. It reveals what
`list_programs` would, so it needs no hook.

```lua
for _, name in ipairs(list_dirs("game/domains")) do ... end
-- "town", "harbour", ...
```

## `destruct(obj)`

Destroy an object. Returns `true`, or `false` if `obj` is not a live object or is
already being destructed. Raises for the master, and when the master's
`valid_destruct(self, caller, obj)` refuses (same rules as `valid_clone`).

1. The object is marked dying, and its optional `remove(self)` runs, in the same
   apply and time limit. A `remove` that errors or times out is logged and
   teardown goes on, so a broken object can still be destructed. While dying,
   `move_object` into it returns `false, "dying"`.
2. Teardown runs in Go and cannot fail half way: remaining contents move to the
   object's environment (appended, not capped), or to nowhere; the object leaves
   its environment; its call_outs are removed; a connection bound to it is given
   back (as `bind_connection(id, nil)`); a blueprint is forgotten; all its fields
   are cleared and it becomes a tombstone.

The wipe is immediate: after `destruct(self)` a method must not touch `self`.
Reading or writing a field of a tombstone raises `destructed object lode/std/item#41`,
`tostring` gives `<destructed lode/std/item#41>`, and `setmetatable` on it fails.
Callbacks that arrive for a destructed object (`restore_object`, `list_objects`,
`hash_password`, `http_request`, `llm_complete`, `decide`, `read_secret`, `call_out`) are dropped with a debug
log.

## `environment(obj)`

The object that holds `obj`, or `nil`. `obj` must be a live object.

## `all_inventory(obj)`

A new array of the objects `obj` holds, in arrival order (at most `-max-contents`).
Changing it changes nothing, so destructing while iterating is safe.

## `move_object(obj, dest)`

Put `obj` into `dest` (`nil` means nowhere). Returns `true`, or `false, reason`.
Nothing changes on failure; no applies run (the lib does vetoes and notices, see
`doc/contracts/object-model.md`).

- Raises for misuse: `obj` or `dest` is not a live object, `obj` is the master, or
  called inside a `valid_*` hook.
- Returns `false` and a reason for a state failure: `"loop"` (`dest` is `obj` or
  inside it), `"full"` (`dest` holds `-max-contents`), `"deep"` (the nest would be
  deeper than 16, counting what `obj` holds), `"dying"` (`dest` is being
  destructed).
- Moving to the current environment is a no-op that returns `true`.

## `object_path(obj)`

Returns the program path the driver made `obj` from (`"lode/std/player"`), or `nil` if
`obj` is not an object. It also works on a destructed object, for logs. The driver
records it, so lib code cannot fake it. `lode/std/persistent.lua` uses it to keep each
program's saved state in its own key namespace.

## `object_maker(obj)`

Returns the lib file (`"lode/master.lua"`) whose code called `clone_object` or
`get_object` for `obj`, or `nil`. The driver records it, so lib code cannot fake it.
`lode/daemons/accounts.lua` serves records only when it was cloned by `lode/master.lua`, so a
builder who clones it gets nothing.

## `update(path)`

Reload a program in place. The file runs again and its class table is updated
with the new code. Existing objects and subclasses keep their identity and see
the new code at once. If the new file fails, the old code stays and the error is
raised. Object fields survive. File-level locals do not.

```lua
update("lode/std/player")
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

## `metric_count(name, n, label)`

Adds `n` (default 1, not negative) to the counter `name`. It shows on the driver's
`/metrics` page as `wheal_lib_<name>`, with the optional `label` as `label="..."`.
`name` is lower case letters, digits and `_`, starting with a letter, up to 48 long.
`label` is up to 32 of letters, digits and `_ . : -`: use a small fixed set (a
race, a command verb), never a player name. A name keeps the kind of its first use.
The driver allows 64 names and 512 series in all, and raises an error past that.
A bad name, label or value raises an error.

## `metric_gauge(name, value, label)`

Sets the gauge `name` to `value`, for a number that goes up and down (players
online, rooms loaded). Same names and limits as `metric_count`.

## `metric_observe(name, value, label)`

Records `value` (0 to 1e9) in the histogram `name`, for sizes and times (a fight
length, a shop price). Buckets are 0.001, 0.01, 0.1, 1, 10, 100, 1000 and 10000 in
the unit you use. Same names and limits as `metric_count`.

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
`obj:disconnect(id)` instead of the master's. `obj` must be a live object (it is
unbound if it is destructed). Pass `nil` to give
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

## `llm_complete(request, obj, "method")`

Ask a language model, off the game loop. Later, as its own apply, the driver calls
`obj:method(result, err)`. **Off unless the operator set `-llm-config`**: then `err` is
`"disabled"`. `request` has `model` (an alias), `messages`, `max_tokens`, `purpose`
(required) and `user`. `result` is `{text, finish, usage = {prompt, completion}}`; `err` is
`nil` or `"disabled"`, `"busy"`, `"budget"`, `"rate"`, `"timeout"`, `"too_large"`,
`"bad_request"`, `"refused"` or `"unavailable"`. Full rules are in `llm.md`.

- Errors raised at once: bad arguments (unknown field, no `purpose`, bad role), `obj` has
  no `method`, or the call is made from inside a `valid_*` hook. Every policy refusal is
  delivered through the callback instead.
- **`result.text` is untrusted.** Pass it through `escape()` before `send`, and never use
  it to decide a rule or a permission.

```lua
llm_complete({model = "chat", purpose = "npc-dialogue", user = name,
  messages = {{role = "system", content = "You are a gruff innkeeper."},
              {role = "user", content = line}}}, self, "answered")
function Innkeeper:answered(res, err)
  send(self.id, err and "He grunts.\n" or escape(res.text) .. "\n")
end
```

## `decide(request, obj, "method")`

Ask a fast decision model typed questions, off the game loop. Later, as its own apply, the
driver calls `obj:method(result, err)`. **Off unless the operator added a `decide` section to
the `-llm-config` file**: then `err` is `"disabled"`. `request` has `model` (an alias),
`state`, `questions`, `purpose` (required), `user` and `local_only`. `result` is
`{answers = {id = {value, probs | p | confidence}}, usage = {input}}`; `err` is `nil` or one
of the codes of `llm_complete`, or `"not_local"`. Full rules are in `decide.md`.

- Errors raised at once: bad arguments (unknown field, a bad question, no `purpose`), `obj`
  has no `method`, or the call is made from inside a `valid_*` hook. Every policy refusal is
  delivered through the callback instead.
- **An answer is advice.** Never use it to decide a permission or a ban.

```lua
decide({model = "judge", purpose = "chat-check", state = line,
  questions = {abuse = {type = "boolean"}}}, self, "checked")
function Chat:checked(res, err)
  if not err and res.answers.abuse.value then flag_for_a_human(self) end
end
```

## `idp_providers()`

Returns the identity providers the operator configured, as an array of `{name, kind}`
with `kind` `"oidc"` or `"ldap"`. It holds no URL, client id or secret. **Empty unless the
operator set `-idp-config`** (`driver/idp.md`). `local` is never listed: it is the lib's own.

## `idp_begin(provider, id, obj, "method")`

Start a device-code sign-in with the OIDC provider `provider` for connection `id`. Later,
as its own apply, the driver calls `obj:method(info, err)`. `info` is
`{url, code, expires_in, ticket}`: show the player `url` and `code`. `ticket` is an opaque
string for `idp_wait`. On failure `info` is `nil` and `err` is `"denied"`, `"expired"`,
`"timeout"` or `"unavailable"`. `id` ties the flow to a connection: the driver counts flows
per address, and cancels the flow when the connection closes, so the method is then never
called.

- Needs the master's `valid_idp(caller, provider)` to return `true`. **No hook means no.**
- Errors raised at once: bad arguments, `obj` has no `method`, no providers are configured,
  unknown provider, a provider that is not OIDC, a connection that is gone, the call is made
  from inside a `valid_*` hook, permission denied, or `"busy"` when a cap or queue is full
  (all flows, flows per address, the job queue).
- `url` and `code` are cleaned by the driver: `https` only, on a host of that provider,
  no control characters.

## `idp_wait(ticket, obj, "method")`

Wait until the player finishes the sign-in that `ticket` names. Later `obj:method(claims, err)`
runs. `claims` is `{issuer, subject, name}` after the driver checked signature, issuer,
audience and expiry. `issuer` is the configured provider issuer, `subject` is at most 255
printable bytes, `name` has control characters removed and is at most 64 bytes (still pass it
through `escape()`). `err` is `"denied"` (the player refused, or the token did not verify),
`"expired"`, `"timeout"` or `"unavailable"`. A ticket works once, only for the lib file that
began the flow, and only until it expires. Errors raised at once: bad arguments, a ticket that
is unknown, used, expired or owned by another file, `obj` has no `method`, or the call is made
from inside a `valid_*` hook.

## `idp_password(provider, id, username, password, obj, "method")`

Check a username and password against the LDAP provider `provider` (a search, then a bind
as the DN found; the driver never builds a DN from the username). Later
`obj:method(claims, err)` runs, `claims` as for `idp_wait`. `username` is 1 to 64 bytes with no
control characters; `password` is 1 to 1024 bytes with no NUL byte. An empty password is refused
at once, because many directories treat it as an anonymous bind that succeeds. A wrong
password and an unknown user are both `err = "denied"`; a directory that cannot be reached is
`"unavailable"` and a slow one `"timeout"`. Same hook, caps and raised errors as `idp_begin`,
and the provider must be LDAP. The password is not logged and not kept after the call.

## `operator_result(text, ok)`

Only in operator mode (`wheal ... operator ARG...`, `applies.md`): give the result of the
`operator` apply and end the run. `text` is printed to standard output, `ok` (default `true`)
picks exit code 0 or 1. In a normal run it raises `"not in operator mode"`.

Read receipt: NPFDPM8Y
