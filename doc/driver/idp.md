# External identity (`idp_*`): operator guide

The driver signs people in with an OIDC provider (device-code flow) or an LDAP directory, and
hands the lib **verified claims only**: `{issuer, subject, name}`. The lib never sees a token,
a device code, a client secret or a bind password. The contract is in `contracts/efuns.md`
(`idp_providers`, `idp_begin`, `idp_wait`, `idp_password`) and `contracts/accounts.md`. The
reasons are in `adr/0006-accounts-and-login.md`. Code: `driver/internal/idp`.

It is **off by default**: with no `-idp-config` the efuns raise `identity providers are not
configured`. Plain OAuth2 providers with no ID token (a `userinfo` endpoint) are not built.

## Turning it on

`-idp-config PATH` (env `IDP_CONFIG`) names a JSON file. It is read once at start; a change needs
a restart. Secrets in it are **references**, `env:VAR` or `file:PATH`. A plain value is refused,
so a secret cannot be committed by mistake. Then name the providers in
`lib/game/config/accounts.lua` (`providers = { "local", "corp" }`); a name the driver does not have is
logged at boot and not offered.

```json
{ "providers": [
  { "name": "corp", "type": "oidc",
    "issuer": "https://login.example.com",
    "client_id": "wheal", "client_secret": "env:CORP_SECRET",
    "scopes": ["openid", "profile"] },
  { "name": "dir", "type": "ldap",
    "url": "ldaps://ldap.example.com",
    "bind_dn": "cn=wheal,ou=svc,dc=example,dc=com", "bind_password": "file:/run/secrets/ldap",
    "base_dn": "ou=people,dc=example,dc=com", "filter": "(uid=%s)",
    "subject_attr": "entryUUID", "name_attr": "displayName" }
] }
```

A bad file, a missing variable or an unreadable secret file exits with status 2 and an error
that names the provider and the setting, never the value.

### OIDC provider (`"type": "oidc"`)

| Field | Meaning |
|---|---|
| `name` | `a-z0-9_-`, at most 32. `local` is reserved. It is the key family `identity/<name>/...`, so do not rename a provider that has users. |
| `issuer` | `https` URL. The ID token's `iss` must equal it exactly. |
| `client_id`, `client_secret` | The secret is optional: without it the client is public. With it the driver uses `client_secret_basic`. |
| `scopes` | Default `openid profile`. |
| `device_url`, `token_url`, `jwks_url` | Optional. Anything left out is found at `<issuer>/.well-known/openid-configuration`, whose `issuer` must equal the configured one. |
| `hosts` | More `host[:port]` the endpoints may be on, lower case. By default only the issuer's host and the hosts of the URLs you wrote. A discovery document **cannot** widen this: an endpoint on another host is refused. Many real providers split hosts (the issuer on one, the token endpoint on another): list them. |
| `verification_hosts` | Hosts the sign-in page shown to the player may be on, besides the above (Google shows `www.google.com`). |

The sign-in page (`url`) is shown to a player only if it is `https`, at most 200 bytes,
free of control characters and on one of those hosts. The code must be `A-Za-z0-9-`, at most 32.
Otherwise the sign-in fails as `unavailable`: a provider that is not trusted cannot show a player a
phishing link or a terminal escape.

ID tokens: only `RS256`, `PS256` and `ES256` are accepted, and the algorithm must fit the key
type, so `none` and `HS*` are refused. The driver checks signature, `iss`, `aud` (contains the
client id), `exp`, `nbf` and `iat` (60 s of clock skew) and a non-empty `sub` of at most 255
printable bytes. Keys come from `jwks_url`, are cached for 10 minutes, and an unknown `kid` causes
at most one refetch per 30 s. RSA keys under 2048 bits are ignored. The display name is `name`, or
`preferred_username`; control characters and terminal escapes are stripped and it is cut to 64
bytes. The e-mail address is never read.

The flow: `idp_begin` asks the provider for a device code (one goroutine per live flow); the lib
shows the player `url` and `code`; `idp_wait` polls the token endpoint at the provider's interval
(a `slow_down` adds 5 s) until the player finishes, refuses, the code expires (`expired`) or
`-idp-flow-timeout` passes (`timeout`). Three failed polls in a row end it as `unavailable`.

### LDAP provider (`"type": "ldap"`)

| Field | Meaning |
|---|---|
| `url` | `ldaps://host[:port]`, or `ldap://host[:port]` with `"starttls": true`. **Plain `ldap://` is refused.** TLS 1.2 or later, certificate and name always verified. |
| `ca_file` | A PEM file of CAs to trust instead of the system pool. |
| `bind_dn`, `bind_password`, `base_dn` | The service account that searches, and where. The password is a reference. |
| `filter` | One `%s`, the escaped user name. Default `(uid=%s)`. |
| `subject_attr` | The stable id. Default `entryUUID`. Do not use `uid`: it can be reused. It must be printable text, so a binary `objectGUID` does not work. |
| `name_attr` | Default `displayName`, then `cn`. |

The check is a search with the service account (size limit 2, no referrals), then a bind as the DN
that was found. **The driver never builds a DN from the user name.** It needs exactly one match.
A wrong password and an unknown user are the same `denied`. An empty password, one with a NUL
byte, and a user name over 64 bytes or with a control character are refused with no network call
(many directories treat an empty password as an anonymous bind that succeeds). `issuer` of the
claims is `ldap:<name>`.

## Network safety

The IdP client is **separate from `http_request`**: its allow list is the hosts above, so turning on
external identity never lets the lib call those hosts, and the lib's `-http-allow` never opens IdP
hosts. It reuses the `httpx` machinery: no redirects, no proxy, TLS 1.2 or later, response size cap
(256 KiB), per-host rate limit (5/s, burst 10), error text that is a fixed sentence. The private
address block stays on: an address in a private, loopback or link-local range is refused after the
name is resolved (and again at connect time, so DNS rebinding does not help), including for LDAP.
`-idp-allow-ip` lists the exceptions (an internal LDAP server): addresses or CIDR ranges,
comma-separated. A host written as an IP address in `url` or `issuer` is an exception too, as with
`-http-allow`.

## Flags

| Flag (env) | Default | Meaning |
|---|---|---|
| `-idp-config` (`IDP_CONFIG`) | empty, off | The provider file. |
| `-idp-timeout` | 10s | One call to a provider, 100ms to 2m. |
| `-idp-concurrency` | 4 | Calls to providers in flight, and LDAP checks at once, 1 to 32. |
| `-idp-max-flows` | 64 | Sign-ins and LDAP checks under way, 1 to 10000. |
| `-idp-max-flows-per-ip` | 2 | The same, per client address, 1 to 100. |
| `-idp-flow-timeout` | 10m | Longest a device-code sign-in may take, 10s to 15m. |
| `-idp-allow-ip` | empty | Private addresses providers may be on. |
| `-operator-timeout` | 30s | Longest `wheal operator ...` waits, 1s to 10m. |

Over a cap, `idp_begin` and `idp_password` raise `busy`. LDAP checks are also limited to 2 per second
per provider (burst 20), so the game cannot be used as a password oracle; the lib adds its own
throttle per name and per address.

## Tickets and cancelling

`idp_begin` gives the lib an opaque ticket (16 random bytes, hex). A ticket works **once**, **only
for the lib file that began the flow**, and only until it expires. A flow belongs to a connection:
when the connection closes or is kicked the flow is cancelled, its goroutine ends and the callback
is never called. A flow whose lib never calls `idp_wait` ends at `-idp-flow-timeout` and holds a
per-address slot until then.

## Logs and metrics

A failure logs the provider name and a fixed reason (`warn`), never a URL, token, code, user name or
password. The `http_request` log line shows host, status and the caller, as for any outbound call.

| Metric | Meaning |
|---|---|
| `wheal_idp_flows_total{provider,outcome}` | Finished sign-ins: `ok`, `denied`, `expired`, `timeout`, `unavailable`, `cancelled`. |
| `wheal_idp_requests_total{provider,step,class}` | Requests to a provider: `step` is `discovery`, `device`, `token` or `jwks`; `class` is `2xx` to `5xx`, `error` or `blocked`. Says which step breaks when `flows_total` shows `unavailable`. |
| `wheal_idp_ldap_binds_total{outcome}` | LDAP checks by outcome. |
| `wheal_idp_rejected_total{reason}` | Calls refused by our own limits: `cap`, `ip_cap`, `rate`. |
| `wheal_idp_flows_active` | Flows in progress. |
| `wheal_limit_hits_total{limit="idp"}` | `busy` raised to the lib. |

## The operator command

`wheal [flags] operator ARG...` starts the lib with **no listener, no metrics page, no outbound
HTTP, no identity provider and no model**, calls the master's `operator(args)` apply once, prints the
answer on standard output and exits: 0 when the lib says it worked, 1 otherwise, and 1 after
`-operator-timeout` with no answer. Use the same `-db` and `-lib-dir` as the server. Flags go before
`operator`; everything after it belongs to the lib. The standard lib's commands:

```
wheal -db sqlite:game.db operator grant owner boss admin   # makes the account with a temporary password
wheal -db sqlite:game.db operator reset owner              # a new temporary password
wheal -db sqlite:game.db operator unlock owner
wheal -db sqlite:game.db operator unlink owner corp        # or: unlink corp:<subject> corp
wheal -db sqlite:game.db operator list-admins
```

The answer, including a temporary password, goes to standard output only and is never logged. It
may stay in a shell history or a CI log: run it somewhere that does not keep one. The command does not
log anyone in: it trusts shell and database access. A **running server keeps old sessions**, so
after a reset or a grant, `kick` the account or restart it. Do not run it against a SQLite file a live
server holds open (the second writer can lose a save); with Postgres the server may run. If a queued
save fails the command exits 1 and says so.

See `lib/accounts.md` for what the standard lib does with the identities.

