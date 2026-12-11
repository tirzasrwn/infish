# infish — read-only Infisical browser-session CLI

> Superseded in part by `2026-12-11-service-only-cli-design.md`: the CLI now
> exposes only `infish <service> [KEY]`, not per-resource commands.

## Intent

`infish` lets a human or an AI agent read Infisical secrets from the command
line using a cURL request copied from the Infisical web UI (DevTools → Copy as
cURL). Read-only by construction: the tool only ever sends `GET` to a fixed
endpoint allowlist on the host that appears in the copied cURL. All changes are
made in the web UI.

Same family as `portsh`, `portlog`, `doksh`, `doklog`, `pinhole`.

## Goals

- Zero long-lived configuration: paste a copied cURL, get secrets.
- Never write: no `POST`/`PUT`/`PATCH`/`DELETE` except the auth refresh call
  used to mint an access token from the `refreshToken` cookie (option 3).
- Never print credentials: the bearer token, cookies and `refreshToken` never
  appear in stdout, stderr or audit records.
- JSON output by default so agents can parse it; `--table` for humans.
- Optional local store `curls/infish/<service>.curl` (kept apart from the portsh/portlog/doklog
  `curls/` store) so an agent can call `infish -s api secrets <project> prod`
  without handling the cURL itself.
- Optional loopback-only web editor (`infish ui`) to refresh/edit stored cURLs,
  plus a read-only secret browser (see the UI secret browser design).

## Non-goals

- No writes to Infisical (create/update/delete secret, folder, project).
- No server-enforced read-only: the copied browser session carries the user's
  full privileges. The allowlist is accident prevention; the real boundary is
  the role of the account whose session was copied (use a Viewer account if
  that matters).
- No machine identity / Universal Auth login flow. Session cURL only.
- No MCP server.

## Commands

```text
infish projects
infish envs <project>
infish folders <project> <env> [--path /]
infish secrets <project> <env> [--path /] [--no-values] [--recursive]
infish get <project> <env> KEY [--path /]
infish export <project> <env> [--path /]        # dotenv to stdout

infish ui [--addr 127.0.0.1:0] [--no-open]
```

`<project>` accepts a project ID or slug. `<env>` is the environment slug
(`dev`, `staging`, `prod`, ...).

Global input flags (mutually exclusive, first match wins):

```text
--curl-file PATH        read the copied cURL from a file
--curl TEXT             inline cURL (rarely useful in a shell)
-s, --service NAME      read curls/infish/<NAME>.curl
stdin                   pipe: xclip -selection clipboard -o | infish projects
```

Exit codes: `0` ok, `1` runtime/API error, `2` usage error.

Every API command writes one JSON audit line to stderr:
`{"cmd":"secrets","project":"...","env":"...","path":"/","status":200,"ms":42}`.
No token, cookie or secret value in the audit line.

## Endpoints (GET only, fixed allowlist)

| Purpose | Method + path |
|---|---|
| refresh access token | `POST /api/v1/auth/token` (cookie `refreshToken`, option 3 only) |
| list projects | `GET /api/v2/organizations/{orgId}/workspaces` |
| project environments | `GET /api/v1/workspace/{projectId}` |
| project by slug | `GET /api/v1/workspace/slug/{slug}` (fallback) |
| list folders | `GET /api/v1/folders?workspaceId&environment&path` |
| list secrets | `GET /api/v3/secrets/raw?workspaceId&environment&secretPath&viewSecretValue&recursive&include_imports` |

Only the host from the supplied cURL is contacted. Redirects are not followed.
Any other method or path is refused before a request is made.

## Auth modes

**1. One-shot cURL.** Parse the copied request: scheme+host, `Authorization:
Bearer`, cookies, and any other headers required by the instance (e.g.
`X-Infisical-*`). Use as-is. Expires when the browser's access token expires.

**2. Stored cURL.** `curls/infish/<service>.curl` holds the copied request; commands
accept the service name instead of reading stdin. `curls/` is gitignored along
with `*.curl` and `/curl.txt`.

**3. Refresh-cookie renewal.** The copied cURL from a logged-in browser also
contains the httpOnly `refreshToken` cookie. When enabled (`--renew`, or a
stored cURL that contains `refreshToken`), `infish` calls
`POST /api/v1/auth/token` with that cookie to mint a fresh access token, so a
stored cURL keeps working for the refresh token's lifetime. Token is cached in
memory only and refreshed once on `401`. The refresh cookie is never logged.

If neither a bearer token nor a refresh cookie is present, fail with usage
error `2`.

## Output

- Default: JSON. Secrets: `[{"key":"DB_URL","value":"...","type":"shared","path":"/","comment":""}]`.
  Values included by default; `--no-values` replaces `value` with `""`.
- `--table`: aligned columns (`KEY  TYPE  PATH` plus `VALUE` unless
  `--no-values`).
- Never redact the key names; only values are what the caller asked for.

## Storage and UI

`internal/store`: directory `$INFISH_CURLS_DIR` or `./curls/infish` (its own
subdirectory, so it never collides with the `curls/<service>.curl` store that
`portsh`, `portlog`, `doksh` and `doklog` share in the same project); names validated
`^[a-z0-9][a-z0-9_-]*$`; files written atomically `0600`, directory `0700`.

`infish ui`: loopback-only editor for the same store, plus a read-only browser
that reads through a stored cURL (`/browse`, see
`2026-12-11-ui-secret-browser-design.md`). Per-run random token in the URL,
HttpOnly cookie after first load, no cross-origin mutation, `-addr` refused when
not loopback. Lists, edits, adds and deletes `curls/infish/<service>.curl`.
Saving a name that exists under a different service is refused. The browser only
sends the client allowlist; no writes.

## Layout

```text
cmd/infish/main.go        CLI entrypoint, flags, output formatting
internal/infisical        cURL parsing, auth, GET-only client, commands
internal/store            curls/infish store
internal/ui               embedded editor (ui.html)
```

## Tests

- cURL parse: bearer, cookies, host pinning, refusal of other hosts/methods.
- refresh: cookie exchange, one retry on 401, no token in audit output.
- projects/envs/folders/secrets/get/export against `httptest` server.
- store: validation, atomic write, list/delete.
- ui: loopback-only bind, token gate, CRUD round-trip.
- Exit codes and `--table` output.

Bugs and changes come from the web UI, per the user's requirement.
