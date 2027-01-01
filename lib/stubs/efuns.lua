---@meta
-- Type stubs for the driver's efuns. Never loaded by the driver: they exist
-- for the Lua language server. doc/contracts/efuns.md is the source of truth;
-- TestEfunStubs fails when this file and that document or the runtime differ.

---@alias ConnID integer a connection id the driver passed to an apply
---@alias Obj table a lib object (a table)

---Queue markup text for client `id`.
---@param id ConnID
---@param text string markup; run player-written text through `escape` first
function send(id, text) end

---Make text safe to embed in markup (every `{` is doubled).
---@param text string
---@return string
function escape(text) end

---Read an output option or a read-only client fact (`colour`, `utf8`, `reader`, `gmcp`, `mtts_reader`, `width`, `height`).
---@param id ConnID
---@param name string
---@return string|integer
function get_option(id, name) end

---Change how output is rendered for client `id`. Raises on an unknown option or bad value.
---@param id ConnID
---@param name "colour"|"utf8"|"reader"|"emoji"
---@param value string
function set_option(id, name, value) end

---Like `send`, then end the prompt line with EOR or GA.
---@param id ConnID
---@param text string markup
function prompt(id, text) end

---Decode JSON text (at most 64 KiB, 16 levels). Returns `nil, message` on failure.
---@param text string
---@return any value
---@return string? err
function json_decode(text) end

---Send a GMCP package to client `id`.
---@param id ConnID
---@param package string
---@param value any string, number, boolean, nil or table
function gmcp(id, package, value) end

---Later, call `obj:method(...)` as its own apply. Returns a handle.
---@param obj Obj
---@param method string
---@param seconds number
---@param ... any
---@return integer handle
function call_out(obj, method, seconds, ...) end

---Cancel a pending call_out that the calling file scheduled. True if it was still pending.
---@param handle integer
---@return boolean
function remove_call_out(handle) end

---Cancel the pending call_outs on `obj` that the calling file scheduled. Returns how many.
---@param obj Obj
---@return integer
function remove_call_outs(obj) end

---Save `table` under `key`; the write happens later, off the game loop.
---@param key string
---@param table table
function save_object(key, table) end

---Load the document under `key` and call `obj:method(doc)`.
---@param key string
---@param obj Obj
---@param method string
function restore_object(key, obj, method) end

---List the keys under `prefix` and call `obj:method(keys)`.
---@param prefix string
---@param obj Obj
---@param method string
function list_objects(prefix, obj, method) end

---Load the program at `path` and return its class table.
---@param path string relative to the lib root
---@return table class
function load_object(path) end

---Same as `load_object`, named for how it is used.
---@param path string relative to the lib root
---@return table class
function inherit(path) end

---Make a new object of a program; calls its `create()`.
---@param path string
---@return Obj
function clone_object(path) end

---The program path `clone_object` made `obj` from, or nil.
---@param obj Obj
---@return string?
function object_path(obj) end

---The lib file whose code called `clone_object` for `obj`, or nil.
---@param obj Obj
---@return string?
function object_maker(obj) end

---The program's one blueprint, made on first use (`create()` runs once).
---@param path string
---@return Obj
function get_object(path) end

---The blueprint of a program if it is loaded, else nil. Never loads.
---@param path string
---@return Obj?
function find_object(path) end

---True only for an object the driver made that is not destructed.
---@param x any
---@return boolean
function objectp(x) end

---`"path"` for a blueprint, `"path#serial"` for a clone. For logs, never for keys.
---@param obj Obj
---@return string
function object_name(obj) end

---True if the lib has a program file for `path`.
---@param path string
---@return boolean
function has_program(path) end

---Read a `.txt` or `.md` file in the lib. Returns the text, or nil and "not found" / "too big".
---@param path string
---@return string?
---@return string?
function read_text(path) end

---Names (with extension) of the `.txt` and `.md` files directly in `dir`, sorted. Empty if there is no such directory.
---@param dir string
---@return string[]
function list_text(dir) end

---Program names (no `.lua`) of the files directly in `dir`, sorted. Empty if there is no such directory.
---@param dir string
---@return string[]
function list_programs(dir) end

---The names of the directories directly in `dir`, sorted. A missing directory gives `{}`.
---@param dir string
---@return string[]
function list_dirs(dir) end

---Destroy an object: runs `remove()`, moves its contents out, then wipes it.
---@param obj Obj
---@return boolean
function destruct(obj) end

---The object that holds `obj`, or nil.
---@param obj Obj
---@return Obj?
function environment(obj) end

---A new array of what `obj` holds, in arrival order.
---@param obj Obj
---@return Obj[]
function all_inventory(obj) end

---Put `obj` into `dest` (nil is nowhere). Returns true, or false and a reason (`loop`, `full`, `deep`, `dying`).
---@param obj Obj
---@param dest Obj?
---@return boolean ok
---@return string? reason
function move_object(obj, dest) end

---Reload a program in place; live objects see the change.
---@param path string
function update(path) end

---Write a line to the driver log.
---@param text string
function log(text) end

---Ask client `id` for a hidden line, then call `obj:method(line)`.
---@param id ConnID
---@param prompt string
---@param obj Obj
---@param method string
function read_secret(id, prompt, obj, method) end

---Hash a password; calls `obj:method(hash)` later.
---@param secret string
---@param obj Obj
---@param method string
function hash_password(secret, obj, method) end

---Check a password against a hash; calls `obj:method(ok)` later.
---@param secret string
---@param hash string
---@param obj Obj
---@param method string
function check_password(secret, hash, obj, method) end

---`n` (8 to 64) random bytes as lower-case hex.
---@param n integer
---@return string
function random_secret(n) end

---SHA-256 of `text` as lower-case hex. Not for passwords.
---@param text string
---@return string
function digest(text) end

---Send `text` (markup) to connection `id`, then close it.
---@param id ConnID
---@param text string
function kick(id, text) end

---The client's address without the port, or nil if gone. Personal data.
---@param id ConnID
---@return string?
function peer_address(id) end

---Add `n` (default 1) to the counter `name`, shown on /metrics as `wheal_lib_<name>`. `label` is one small fixed value such as a race.
---@param name string
---@param n? number
---@param label? string
function metric_count(name, n, label) end

---Set the gauge `name` to `value`.
---@param name string
---@param value number
---@param label? string
function metric_gauge(name, value, label) end

---Record `value` in the histogram `name` (buckets 0.001 to 10000, in your unit).
---@param name string
---@param value number
---@param label? string
function metric_observe(name, value, label) end

---Start a graceful stop in `seconds` (0 to 3600, default 0). Needs `valid_shutdown`.
---@param seconds? integer
function shutdown(seconds) end

---Drop a connection after `seconds` without input (0 turns the check off, else 10 to 86400).
---@param id ConnID
---@param seconds integer
function set_idle_timeout(id, seconds) end

---The current unix time in seconds.
---@return integer
function time() end

---Hand connection `id` to `obj` (nil gives it back to the master).
---@param id ConnID
---@param obj Obj?
function bind_connection(id, obj) end

---Outbound HTTP request; calls `obj:method(result)` later. Off unless the operator allows it.
---@param request table see doc/driver/http.md
---@param obj Obj
---@param method string
function http_request(request, obj, method) end

---@class LLMMessage
---@field role "system"|"user"|"assistant"
---@field content string

---@class LLMRequest
---@field model string an alias the operator configured
---@field messages LLMMessage[] player text belongs in `user` messages only
---@field max_tokens integer?
---@field purpose string required, [a-z0-9_-]{1,32}
---@field user string? who it is for; used for rate limits

---@class LLMResult
---@field text string UNTRUSTED: pass it through escape() before send
---@field finish string
---@field usage {prompt: integer, completion: integer}

---@alias LLMError "disabled"|"busy"|"budget"|"rate"|"timeout"|"too_large"|"bad_request"|"refused"|"unavailable"

---Ask a language model; calls `obj:method(result, err)` later. Off unless the operator allows it.
---`result` is nil when `err` is set. See doc/contracts/llm.md.
---@param request LLMRequest
---@param obj Obj
---@param method string
function llm_complete(request, obj, method) end

---@class DecideQuestion
---@field type "boolean"|"choice"|"score"
---@field options? string[] for a choice: 1 to 256 unique strings
---@field min? number for a score
---@field max? number for a score

---@class DecideRequest
---@field model string alias the operator defined in the `decide` section
---@field state string the situation as text
---@field questions table<string, DecideQuestion> id -> question
---@field purpose string
---@field user? string
---@field local_only? boolean refuse an alias the operator did not mark local

---@class DecideAnswer
---@field value boolean|string|number
---@field probs? table<string, number> choice: probability per option
---@field p? number boolean: probability of true
---@field confidence? number score

---@class DecideResult
---@field answers table<string, DecideAnswer> ADVICE ONLY: never decide a permission or a ban with it
---@field usage {input: integer}

---@alias DecideError LLMError|"not_local"

---Ask a decision model typed questions; calls `obj:method(result, err)` later. Off unless the
---operator allows it. `result` is nil when `err` is set. See doc/contracts/decide.md.
---@param request DecideRequest
---@param obj Obj
---@param method string
function decide(request, obj, method) end

---@class IdPProvider
---@field name string
---@field kind "oidc"|"ldap"

---@class IdPInfo
---@field url string where the player signs in (https, on the provider's own host)
---@field code string the short code to type there
---@field expires_in integer seconds
---@field ticket string for idp_wait

---@class IdPClaims
---@field issuer string the provider's issuer, or "ldap:<name>"
---@field subject string stable id of the person, at most 255 printable bytes
---@field name string display name, control characters removed; still escape() it

---@alias IdPError "denied"|"expired"|"timeout"|"unavailable"

---The identity providers the operator set up with -idp-config. Empty when none. No URL or secret.
---@return IdPProvider[]
function idp_providers() end

---Start a device-code sign-in; calls `obj:method(info, err)` later. Needs `valid_idp`. See doc/contracts/efuns.md.
---@param provider string
---@param id integer connection id
---@param obj Obj
---@param method string
function idp_begin(provider, id, obj, method) end

---Wait for the sign-in a ticket names; calls `obj:method(claims, err)` later. A ticket works once, for the file that began it.
---@param ticket string
---@param obj Obj
---@param method string
function idp_wait(ticket, obj, method) end

---Check a user name and password against an LDAP provider; calls `obj:method(claims, err)` later. Needs `valid_idp`.
---@param provider string
---@param id integer connection id
---@param username string
---@param password string
---@param obj Obj
---@param method string
function idp_password(provider, id, username, password, obj, method) end

---Operator mode only: give the result of the `operator` apply and end the run.
---@param text string printed to standard output
---@param ok? boolean exit code 0 when true (the default)
function operator_result(text, ok) end
