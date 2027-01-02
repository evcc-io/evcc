# API Security & Authentication

How evcc authenticates HTTP requests and how endpoints are classified by
sensitivity.

## Threat Model

evcc is designed for use within a trusted home network. The auth layer
protects credential management, configuration changes, and system operations
(logs, backup/restore/reset, shutdown). Read-only state and basic charging
controls are intentionally unauthenticated.

"Trusted network" means devices on the network, not websites opened in a
browser on it. See [Cross-Origin Protection](#cross-origin-protection).

## Cross-Origin Protection

Browser requests from foreign origins are rejected, independent of auth:

- The API sends no CORS headers and routes do not answer `OPTIONS`, so other
  sites cannot read responses or pass a preflight.
- Non-GET requests get a 403 unless `Sec-Fetch-Site` is `same-origin`. Without
  `Sec-Fetch-Site` (plain HTTP), the `Origin` must pass the host check below.
- The websocket handshake is rejected unless the `Origin` passes the host check.
  Chrome sends no `Sec-Fetch-Site` on websocket handshakes, so it cannot be used
  there.
- Host check: the `Origin` host equals `Host` or the first `X-Forwarded-Host`
  entry. If that header carries no port, or the default port of the `Origin`
  scheme, only the hostname is compared.
- Requests without an `Origin` header (integrations, scripts) pass.

The host check is relaxed on purpose, so reverse proxies work without config:

- A header without port covers proxies that drop it from `Host` (nginx `$host`,
  Nginx Proxy Manager). Trade-off: behind such a proxy, or directly on port 80
  or 443, pages from the same hostname on another port are trusted. They can
  read the websocket and, over plain HTTP, write with the login cookie.
- `X-Forwarded-Host` covers proxies that replace `Host` with the upstream
  address (Apache without `ProxyPreserveHost`). Web pages cannot set this header
  on a websocket handshake or on a write without a preflight, and non-browser
  clients skip the check anyway, so it adds no attack path.

### Reverse proxies

A reverse proxy must forward either the original `Host` or `X-Forwarded-Host`.
Home Assistant Ingress forwards both unchanged, so the proxy in front of Home
Assistant decides. If neither header carries the public hostname, the websocket
fails and the UI shows as offline. Over plain HTTP, writes fail as well. The log
then contains `request Origin "…" is not authorized for Host "…"` for the
websocket and `cross-origin request detected…` for writes.

| Proxy   | Setting                                       |
| ------- | --------------------------------------------- |
| nginx   | `proxy_set_header Host $host;`, port optional |
| Apache  | none, `X-Forwarded-Host` is set by default    |
| Caddy   | none, `reverse_proxy` keeps `Host` by default |
| Traefik | none, `Host` is kept by default               |

## Custom Extension Service

`EVCC_CUSTOM_EXT_PORT` proxies a local web service under `/ext/`, also via
remote access. The service is trusted code on `127.0.0.1`, shipped by the
vendor of the device, and shares evcc's origin:

- Cookies pass unchanged in both directions, including the session cookie. This
  is on purpose: the service can check the user's session against the API. Its
  own cookies apply to the whole origin, so it must not set a cookie named
  `auth` or use `Domain=`.
- Response headers pass unchanged except `Location`: redirects to the
  service's own paths are moved below `/ext/`. The headers act on the whole
  origin, so the service must not send a basic auth challenge.
- `Authorization` is removed. Via remote access it carries the per-device basic
  auth credentials.
- The websocket origin check of `/ws` applies to `/ext/` too. It protects the
  service against other sites, not evcc against the service.

## Auth Modes

| Mode       | Trigger               | Behavior                                          |
|------------|-----------------------|---------------------------------------------------|
| `Enabled`  | default               | password required; JWT or API key accepted        |
| `Disabled` | `--disable-auth` flag | all auth checks skipped                           |
| `Locked`   | demo mode             | mutating endpoints return 403; reads still work   |

Mode is fixed at startup. The frontend mirrors the mode so admin actions can
be greyed out and a banner shown.

## Endpoint Sensitivity Tiers

Three tiers, by what the caller has to prove:

**Public.** No auth. State, loadpoint controls, login. Anyone on the
network can read and operate.

**Secure.** Requires a valid session: either the auth cookie (browser, JWT)
or an API key in the `Authorization: Bearer …` header (automation). Used
for configuration and system administration.

**Critical.** Secure plus an additional admin-password check inside the
handler. Used for destructive or credential-scoped operations.

For some Critical endpoints (backup, restore, reset) the password check is
**skipped when the caller is authenticated via API key**, so unattended automation
doesn't need to embed the admin password. For credential-management
endpoints (rotate API key, change admin password) the password check is
**strict**: a leaked API key must not be able to rotate itself or change
the admin password.

Disabling auth short-circuits all checks.

### Backup encryption

The backup contains all stored credentials. `GET /api/db/backup` encrypts it
when the `X-Backup-Password` header is set and names the file `.db.age`.
The format is a passphrase protected [age](https://age-encryption.org) file,
so `age -d` opens it without evcc. Without the header the plain database is
returned. An empty header is rejected with 400, so an unset value never
yields a plain file by accident.

`POST /api/db/restore` accepts both formats and detects encryption by the
file header. An encrypted file needs `X-Backup-Password`. A missing or wrong
password is answered with 422, before anything is restored.

The backup password is independent of the auth mode, so API-key callers and
instances with disabled auth can encrypt too. The UI sends the admin password
as backup password by convention. It asks for a dedicated one when auth is
disabled, or on restore when the file was encrypted with another password.

Automatic backups are encrypted with their own backup password, never the
admin password: the schedule runs without a user, so the password is stored
with the backup configuration. The API and the published state return it
masked as `***`, saving the mask keeps it. Encrypted files are named
`.db.gz.age` and restore like manual ones. Without encryption they are plain
gzip files.

Both password headers accept the password as UTF-8 bytes or as RFC 2047
encoded word (`=?UTF-8?B?…?=`). The UI sends non-ASCII passwords as encoded
word: browsers and iOS send header values as Latin-1, and the Android app
rejects non-ASCII values.

## Sessions

Two transports, no overlap:

- Browsers use a session cookie (JWT, 90-day TTL, issued on login).
- Automation uses an API key in the `Authorization: Bearer …` header.

API keys are random alphanumeric strings prefixed `evcc_`. The prefix makes
leaked keys recognizable to secret-scanning tools.

A single API key per installation; regenerating replaces the previous one.
Plaintext is shown to the user **once** at generation time and cannot be
retrieved afterwards.

## Credential Storage

Admin password and API key are stored as bcrypt hashes, never in plaintext.
The JWT signing secret is a per-installation random value. Device and service
credentials are stored in readable form, see
[Security Model](security-model.md#data-at-rest).

Removing the admin password (CLI recovery) also clears the JWT secret and the
API key, which invalidates all outstanding sessions and any previously-issued
API key. Regenerating the API key replaces the stored hash; the previous key
stops working immediately.

## API Key Lifecycle

Two operations:

- **Status.** Whether a key is configured. Secure tier; never returns
  plaintext.
- **Regenerate.** Critical tier, strict password check. Returns the new
  plaintext key exactly once.

There is no delete operation: regenerating and discarding the new key
achieves the same effect (the previous key stops working immediately).

## Endpoint Matrix

| Endpoint category                            | Tier      | Additional Requirements            |
|----------------------------------------------|-----------|------------------------------------|
| State / read-only / basic charging control   | Public    |                                    |
| Set or update admin password                 | Public    | admin password                     |
| Configuration                                | Secure    |                                    |
| Charging session edit / delete               | Secure    |                                    |
| Configuration embedding a script plugin       | Critical  | api key or admin password          |
| System: logs, cache, shutdown                | Secure    |                                    |
| API key status                               | Secure    |                                    |
| System: backup / restore / reset             | Critical  | api key or admin password          |
| Automatic backup: save / remove / run        | Critical  | api key or admin password          |
| API key regenerate                           | Critical  | admin password                     |

Device test, create, and update (`/api/config/test/{class}` and `/api/config/devices/{class}`)
instantiate a config immediately, so a `script` plugin in the payload runs a shell command on the
server. Because that command could read credentials a session is not otherwise allowed to see (for
example the contents of the database), these requests are treated as Critical when the config embeds
a script plugin, at any nesting depth. A session caller must supply the admin password in the
`X-Admin-Password` header; an API-key caller passes without it. The `go` (yaegi) and `js` (otto)
plugins are excluded: their interpreters are sandboxed to pure computation and cannot read files,
spawn processes, or open network connections.

**Public** endpoints accept any caller. **Secure** endpoints require a
valid session (cookie or API key). **Critical** endpoints require extra
authentication in the form of an admin password (or, for some, an API
key).

## Frontend

Auth management lives under **General Config → Security**, which links to
two sub-flows: change admin password, and manage the API key. The API key
flow has a reveal view that shows the plaintext exactly once with a
copy-to-clipboard link.

When auth is disabled, the security modals show a warning banner and
disable all action buttons. This is UI-only; the backend still accepts the
underlying calls so legitimate automation against a disabled-auth instance
keeps working.

## OpenAPI

The OpenAPI spec declares two security schemes (cookie and bearer);
protected operations accept either.
