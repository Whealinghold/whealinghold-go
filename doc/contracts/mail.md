# Outbound mail

Status: **built** (`lib/lode/daemons/mail.lua`, `lib/lode/defaults/mail.lua`). It is a lib service. The driver is
unchanged: it sends through `http_request` (`doc/contracts/efuns.md`). The operator guide is
`doc/lib/mail.md`.

## Interface

```lua
local ok, why = load_object("lode/daemons/mail").send(to, subject, body)
```

`send` checks the message and queues it. It never blocks and never raises. It returns `true`, or
`nil` and a reason. The checks run in this order, and the first one that fails gives the reason:

| `why` | Cause |
|---|---|
| `off` | `kind` is `none`, or the settings cannot work (see "Settings"). |
| `address` | `to` is not a plain ASCII address (see below). |
| `utf8` | `subject` or `body` is a string but not valid UTF-8. A value that is not a string gives `subject` or `body`. |
| `subject` | Empty after cleaning, or longer than `subject_max` bytes after cleaning. |
| `body` | Empty after cleaning, or longer than `body_max` bytes after cleaning. |
| `full` | `queue_max` messages are waiting. |
| `rate` | The recipient already has `per_recipient` accepted messages inside `rate_window`. |

`load_object("lode/daemons/mail").valid_address(s)` is the address check alone. `status()` returns
`{queued, sent, dropped, busy, off}`.

Text that is far over its cap (four times) is refused with `subject` or `body` before it is scanned.

## What is safe

- **Address.** One `@`. The local part is at most 64 bytes of letters, digits and
  ``!#$%&'*+/=?^_`{|}~.-``, with no leading, trailing or double dot. The domain has at least two labels
  of letters, digits and hyphen (no leading or trailing hyphen, at most 63 bytes each), and its last
  label is not all digits. At most 254 bytes. No quotes, comments, display names, IDN, address
  literals, spaces, commas, angle brackets, control bytes or bytes above 127. So one address cannot
  end a header line or name a second recipient.
- **Subject.** CR, LF and tab become a space. Other control characters, C1 controls, zero-width and
  bidi characters, line and paragraph separators and the BOM are removed. Runs of spaces become one
  and the ends are trimmed. It is always one line.
- **Body.** `\r\n` and lone `\r` become `\n`. Other control characters (not `\n`), C1 controls, the BOM
  are removed. U+2028 and U+2029 become `\n`.
- **Not cut.** A message over a cap is refused, never shortened.
- **Encoding.** The request body is built by `lode/util/json`, so text cannot break the JSON.
- **Secrets.** The URL and the token are never in `game/config/mail.lua`. They are named secrets
  (`url_secret`, `auth_secret`), sent as `{secret = name}` in `http_request`, as the bug forwarding does
  (`doc/contracts/bugs.md`). A literal `url` key is ignored. Logs and `status()` never hold an address,
  a subject, a body, a URL or a token. The reply body is never kept.

## Delivery

One request is in flight at a time. The oldest message that is due goes first. Messages are
**at least once**: a message leaves the queue only on a 2xx, a fatal answer or the tries cap, so a
message whose reply was lost, or a provider that accepted it and answered with an error, can be
delivered twice. The queue is in memory. A restart drops it.

| Answer | Result |
|---|---|
| 2xx | Sent. |
| 429 or 5xx | Retry. If `retry-after` is a number, the wait is at least that many seconds (at most 3600). |
| other status (3xx, 4xx) | Fatal: dropped, with a log line. |
| `err` starts with `denied` or `bad request` | Fatal. |
| any other `err` (timeout, `rate limited`, `busy`) | Retry. |
| `http_request` refused at once | Retry (the attempt counts). |
| `http_request` says outbound http is not configured | Mail stops for this run, with one log line. The queue is kept. |

A retry waits `max(backoff * 2^(tries-1), retry-after)` seconds, at most 3600 for each part, counted
from the failure. A message is dropped after `tries` failures. The next message is tried `gap`
seconds after an answer.

## Providers

A provider is a row of data in `PRESETS` in `lib/lode/daemons/mail.lua`: the JSON field names, whether the
recipient is a list, extra fixed fields, and the header that carries the token.

| `kind` | Body fields | Token |
|---|---|---|
| `json` | `from`, `to`, `subject`, `text` | `Authorization: Bearer`, optional |
| `resend` | `from`, `to` (list of one), `subject`, `text` | `Authorization: Bearer`, required |
| `postmark` | `From`, `To`, `Subject`, `TextBody`, `MessageStream: "outbound"` | `X-Postmark-Server-Token`, required |

To add a provider, add a row. No other code changes.

## Settings (`game/config/mail.lua` over `lode/defaults/mail.lua`)

Missing or wrongly typed keys use the default. Numbers are whole and at least 1.

| Key | Default | |
|---|---|---|
| `kind` | `"none"` | `none`, `json`, `resend`, `postmark`. Anything else is `none`. |
| `url_secret` | `"mail_url"` | Secret holding the endpoint URL. |
| `auth_secret` | `"mail_token"` | Secret holding the token. For `json`, if the key is absent no token is sent. |
| `from` | `""` | Sender address. It must pass `valid_address`, or mail is `none`. |
| `queue_max` | 100 | |
| `tries` | 6 | |
| `gap` | 5 | seconds |
| `backoff` | 30 | seconds |
| `subject_max`, `body_max` | 150, 4000 | bytes |
| `per_recipient`, `rate_window` | 3, 3600 | per lower-cased address |
| `recipients_max` | 2000 | addresses remembered for the rate limit. When full, expired ones are swept, and a new address is refused with `rate` if none expired. |

## Not in this contract

Password recovery, notifications, an outbox on disk, and bounce handling.

## Tests

`driver/internal/vm/luart/mail_lib_test.go` (addresses, injection, presets, retries, bounds) and the
law `driver/laws/mail_test.go` (a model of the table above, with a fake provider).
