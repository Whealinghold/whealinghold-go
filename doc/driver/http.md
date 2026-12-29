# Outbound HTTP

The `http_request` efun (see `contracts/efuns.md`) lets the lib call web services:
webhooks, issue trackers, mail providers, later the LLM gateway (ADR 0008). The code is
in `driver/internal/httpx` (client, policy, limits), `loop/http.go` (the worker pool) and
`vm/luart/http.go` (the efun). **It is off unless `-http-allow` is set.** The lib is not
trusted with it: the operator decides every host, every secret and every limit.

## How a call runs

1. The efun checks its arguments and queues the request (a bounded queue of 32; a full
   queue is `"busy"`). It returns at once. A `valid_*` hook may not call it.
2. One of the HTTP workers takes it. They are their own pool, with `-http-concurrency`
   workers, apart from the 2 hashing workers. The game loop never waits for the network.
3. The client checks the request, applies the policy, sends it, and reads the answer
   with a hard size cap.
4. The result returns to the loop as its own apply: `obj:method(response)`.
5. At shutdown the context is cancelled: running requests stop, queued ones are dropped,
   and `Run` waits for the workers. The callback is not called.

## Operator settings

Each is a flag with an environment variable (flag first, then variable, then default).

| Flag | Variable | Default | Meaning |
|---|---|---|---|
| `-http-allow` | `HTTP_ALLOW` | empty (off) | Comma list of allowed hosts (rules below) |
| `-http-allow-ip` | `HTTP_ALLOW_IP` | empty | Addresses or CIDR ranges that may be reached even if private or local |
| `-http-secrets` | `HTTP_SECRETS` | empty | `name=env:VAR` or `name=file:PATH`, comma-separated, each with an optional `@host\|*.suffix` binding |
| `-http-timeout` | `HTTP_TIMEOUT` | `10s` | Whole call, including the body; 100ms to 2m |
| `-http-max-request` | `HTTP_MAX_REQUEST` | 65536 | Request body bytes; 0 to 1048576 |
| `-http-max-response` | `HTTP_MAX_RESPONSE` | 1048576 | Response body bytes; 1024 to 16777216 |
| `-http-concurrency` | `HTTP_CONCURRENCY` | 4 | Calls in flight at once; 1 to 32 |
| `-http-rate` | `HTTP_RATE` | 1 | Calls per second to one host, kept over time; 0.01 to 100 |
| `-http-burst` | `HTTP_BURST` | 5 | Calls at once to one host before the rate applies; 1 to 1000 |

`-http-secrets` and `-http-allow-ip` without `-http-allow` are refused at startup. A bad
allow entry, a missing secret variable or an unreadable secret file stops the driver
with exit code 2 and a message that names the setting, never the value. Fixed limits (not
settings): URL 2048 bytes, 16 headers, 4096 bytes of headers.

## Host rules

An entry is `[http://]host[:port]` or `[http://]*.suffix[:port]`.

- Without `http://` only `https` is allowed. With it, plain `http` is allowed too, for
  that entry only.
- Without a port only the scheme's default port (443, or 80 for http) is allowed. With
  one, exactly that port.
- `*.example.com` matches `a.example.com` and `a.b.example.com`, not `example.com`.
- Host names are compared in lower case, without a trailing dot. Non-ASCII names must be
  written as punycode (`xn--...`); anything else is refused.
- An entry that is an IP address (`http://192.168.5.5:8080`, `[fd00::7]:9`) also lists
  that address as reachable, so you can call a service on your own network without
  opening the whole range.
- A URL with `user:pass@` is always refused.

## Address rules (SSRF)

The host is resolved once by the driver. **If any answer is in a blocked range, the call
is refused.** Then the dialer connects to the addresses as literals, and its `Control`
function checks the address the socket is really about to connect to. So a name that
answers differently the second time (DNS rebinding) cannot reach a blocked address.
Redirects are not followed, so they cannot either.

Blocked unless the operator lists the address (`-http-allow-ip`, or an IP entry in
`-http-allow`): `0.0.0.0/8`, `10.0.0.0/8`, `100.64.0.0/10` (carrier-grade NAT),
`127.0.0.0/8`, `169.254.0.0/16` (link-local, cloud metadata), `172.16.0.0/12`,
`192.168.0.0/16`, `224.0.0.0/4` (multicast), `240.0.0.0/4` (reserved, broadcast), `::/96`
(unspecified, loopback, IPv4-compatible), `fc00::/7`, `fe80::/10`, `ff00::/8`,
`64:ff9b::/96` (NAT64) and `2002::/16` (6to4). IPv4-mapped IPv6 addresses
(`::ffff:10.0.0.1`) are unmapped first, so they follow the IPv4 rules. NAT64 and 6to4 are
blocked whole because they can hide an IPv4 address.

## Requests

- The client never uses `HTTP_PROXY` and friends. There is no proxy setting.
- TLS is always verified, version 1.2 or newer. No cookies. No redirects: a 3xx comes
  back as it is, and `Location` is not shown. Keep-alive is off, so no connection
  outlives a call. HTTP/2 is not used.
- The user agent is `Wheal`. The lib may not set `Host`, `Cookie`, `Content-Length`,
  `Transfer-Encoding`, `Connection`, `Keep-Alive`, `TE`, `Trailer`, `Upgrade`,
  `Expect`, `Accept-Encoding`, `User-Agent`, `Via`, `Forwarded`, `X-Forwarded-*`,
  `X-Real-IP`, `Proxy-*` or `Sec-*`. A refused header is an error, not a silent drop.
  Header values with control characters (CR, LF, NUL) are refused.
- `Accept-Encoding: identity` is sent and compression is not undone by the driver. A
  response with any other `Content-Encoding` is an error, so a compressed bomb never
  gets expanded.
- Only these response headers reach the lib (lower-case): `content-type`,
  `content-length`, `content-language`, `retry-after`, `date`, `etag`, `last-modified`,
  `cache-control`, `x-ratelimit-limit`, `x-ratelimit-remaining`, `x-ratelimit-reset`.
- A response body over `-http-max-response` is an error (`"failed: response is too big"`),
  never a truncation, so the lib cannot act on half a document.

## Secrets

`-http-secrets 'discord_webhook=env:DISCORD_WEBHOOK_URL,mail=file:/run/secrets/mail'`
defines secrets. Names are `a-z 0-9 _ -`, up to 64 characters. The value is read at start
and must be non-empty and have no CR, LF or NUL. The lib names a secret and the driver
puts the value in at send time:

```lua
url = {secret = "discord_webhook"}                                -- the whole URL
headers = {Authorization = {secret = "mail", prefix = "Bearer "}} -- a header value
```

A secret is a URL or a header value, nothing else. The URL from a secret goes through
the same host and address policy. The lib cannot read a secret. A secret never appears in
a log line, an error, the metrics or the response: errors are fixed sentences, and if a
server echoes a secret it sent back in the body or a header, the driver replaces it with
`[redacted]`. A name the operator did not define is `"bad request: unknown secret"`.

A secret may be bound to hosts: `mail=env:MAIL_KEY@api.mail.test|*.mail.test`. The tail
after the last `@` is host names or `*.suffix` entries (no scheme, no port) separated by
`|`. If a call uses a bound secret (as the URL, a header value or its prefix) for a
host outside the binding, nothing is sent and the lib gets `"denied: secret not allowed
for this host"`, counted in `wheal_http_denied_total`. The error and the log never show
the secret or the binding. The host is the one of the final request URL; for a secret
URL, that is the secret's own host. A secret with no `@` tail keeps the old behaviour:
any allowed host may receive it, so keep the allow list tight. A bad tail (empty, a
scheme or port, a bad name) stops startup. A file path that holds `@` is misread; bind
that secret or rename the file.

Limit: only the secrets used by that call are scrubbed, and only the exact value (not a
changed form of it, such as URL-encoded).

## Logging and metrics

One line per call, level info: `http_request host=... method=... status=... bytes=...
ms=... caller=lib/file.lua error=...`. It has the **host only**: no path, no query, no
headers, no body, because a path or query often holds a token (and a secret URL is a
path). `error` is the same fixed sentence the lib gets. The caller is the lib file that
made the call.

Counters in `/metrics`, no labels: `wheal_http_requests_total`, `wheal_http_denied_total`
(refused by the host or address policy), `wheal_http_failures_total` (any error, denied
ones included). A call refused as `"busy"` because the queue was full counts in
`wheal_work_busy_total`.

## Not done

- Redirects (a re-validated, capped redirect could come later).
- Response streaming, uploads from files, multipart helpers, HTTP/2, proxies, client
  certificates, a custom CA setting (the code has a hook for tests only).
- A per-call timeout or size chosen by the lib. Only the operator sets limits.
- Retries. The lib sees `"rate limited"`, `"busy"` and timeouts and decides.
- A binding is optional. Without one, any allowed host may receive any secret the lib
  names.
