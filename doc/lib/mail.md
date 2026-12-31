# Outbound mail: operator and builder guide

Status: **built**, as a sender only. The contract is `doc/contracts/mail.md`. It lives in the lib
(`lib/lode/daemons/mail.lua`). Mail is **off** until you set it up.

## Turn it on

1. Pick a provider that has an HTTP API: Resend, Postmark, or anything that takes a JSON POST.
2. Turn on outbound HTTP in the driver and allow the provider's host (`doc/driver/http.md`).
3. Store two secrets for the driver: the whole endpoint URL (for example `https://api.resend.com/emails`)
   and the API token. Name them `mail_url` and `mail_token`, or pick names and set `url_secret` and
   `auth_secret`.
4. Create `lib/game/config/mail.lua` (it returns a table, laid over the shipped `lib/lode/defaults/mail.lua`): set `kind` (`"resend"`, `"postmark"` or `"json"`) and `from` (an address
   the provider has verified for you).
5. Run `update("game/config/mail")` or restart.

Put no URL and no token in the config file. A literal `url` key is ignored.

If a setting cannot work (no `from`, a `postmark` or `resend` kind without `auth_secret`), mail stays
off and `send` returns `nil, "off"`.

## Send from lib code

```lua
local Mail = load_object("lode/daemons/mail")
local ok, why = Mail.send("player@example.org", "Your code", "Hello,\nYour code is 123456.")
if not ok then log("mail: not sent: " .. why) end
```

`send` returns at once. Delivery happens in the background, one request at a time, with retries. If
the provider is down for long, messages are dropped after `tries` failures. Check the log for
`mail: dropped a message`. The log never holds the address or text.

Do not pass player text as `subject` without thinking: it is cleaned (control characters and line
breaks are removed) and refused if too long, but it is still text the player chose.

## What to expect

- A recipient gets at most `per_recipient` messages per `rate_window`. This protects an inbox and your
  sender reputation. Raise it only for a reason.
- At most `queue_max` messages wait. When it is full, `send` says `full`.
- A message can be delivered twice (at least once). Make messages safe to read twice.
- The queue is in memory. A restart loses unsent messages.
- A 4xx answer (a wrong key, an unverified sender) drops the message at once: look at the log line,
  which names the status.

## Adding a provider

Add a row to `PRESETS` in `lib/lode/daemons/mail.lua`. See the table in the contract. Providers that need
form-encoded bodies, multi-step auth or SMTP need driver work and are out of scope.

## Next step: password recovery

Not built. It needs a design first, because it joins this sender to accounts:

- an email address per account, and how it is proved (a confirm mail) before it can be used for recovery;
- a one-time code: how long it lives, hashed at rest, one use, attempts limited, tied to the account;
- what recovery may do (set a new password only, never bypass a second factor or a lock set by an admin);
- abuse: mail bombing a victim (`per_recipient` helps), and account enumeration (the same reply whether
  or not the address exists);
- the queue must survive a restart for this use, or the player must be able to ask again at once.

`lib/lode/daemons/accounts.lua` and `lib/lode/master.lua` are not changed by the sender.
