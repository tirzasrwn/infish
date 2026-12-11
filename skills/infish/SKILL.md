---
name: infish
description: Read-only Infisical secrets inspection through the infish CLI, fed by a cURL copied from the Infisical web UI. Use to list projects and environments, read one secret or a whole environment, export a dotenv, or debug missing/expired sessions, 401/403, or wrong-host errors. Never use the Infisical API directly, the Infisical CLI, or read `curls/infish/` files.
---

# infish

`infish` is a read-only CLI for humans and AI agents. The human copies a request
from their logged-in Infisical browser tab; the CLI replays it against a fixed
`GET` allowlist on that same host. It can read secrets and nothing else. Every
change happens in the Infisical web UI.

## Rules

1. **Use `infish` for all Infisical inspection.** Never call the Infisical API
   with `curl` directly, never use the `infisical` CLI or SDK, and never read
   `.env`, `curls/infish/`, or any file holding a session cookie or token.
2. **Writes are impossible by design.** Only `GET` to the allowlisted endpoints
   is sent, plus one `POST /api/v1/auth/token` refresh exchange. Do not try to
   create, update or delete secrets, folders or projects; tell the human to do it
   in the web UI.
3. **One cURL, one instance.** Use the cURL you were given (or the stored service
   the human named). Never edit its host, port, project id, environment or
   cookie, and never try another instance or account.
4. **Never print credentials.** Do not echo the `Authorization` token, the
   `refreshToken` cookie, or a stored `curls/infish/*.curl` file. Secret *values* come
   back in command output; that is fine when the task needs them, but do not
   paste them into chat, logs, commits or issues unless asked.
5. **Read-only is not a permission boundary.** The copied browser session has
   the human's full privileges. Read only what the task needs; a Viewer role on
   the human's Infisical account is what actually limits damage.
6. **Respect masked keys.** A service can mark keys as masked; `infish` then
   returns `sk-a***wxyz` instead of the value. Never try to reconstruct it, never
   run `infish ui` to read the real value behind the human's back, and never ask
   the human to unmask a key you were not asked to use.

## Get a session

The human does one of:

- DevTools → Network → any `/api/...` request → Copy as cURL, then pastes it or
  pipes it: `xclip -selection clipboard -o | infish projects`.
- Saves it once: `infish ui`, paste under a service name (`curls/infish/<service>.curl`).
  Then agents call `infish -s <service> ...`.

A Chrome "Copy as cURL" carries both `Authorization: Bearer ...` and the
`refreshToken` cookie; `infish` ignores the `Accept-Encoding` header and
decompresses itself. A cURL with only the refresh cookie still works: `infish`
mints an access token from it and retries once on 401.

## Commands

```bash
infish projects                                  # [{id,name,slug}]
infish envs <project>                            # [{name,slug}]
infish folders <project> <env> [--path /]
infish secrets <project> <env> [--path /] [--no-values] [--recursive]
infish get <project> <env> KEY [--path /]
infish export <project> <env> [--path /]         # dotenv lines

infish -s api projects                           # stored curls/infish/api.curl
infish --curl-file req.curl secrets demo prod
infish --table ...                               # aligned columns for humans
```

- `<project>` is an ID or slug. `<env>` is the environment slug (`dev`,
  `staging`, `prod`, ...). Run `projects` and `envs` first when unsure.
- Output is JSON by default, sorted by key. Agents should parse JSON; use
  `--table` only when showing output to a human.
- `--no-values` keeps keys/metadata without values; use it when only names
  matter.
- `export` prints dotenv. Never redirect it into a tracked file.
- `infish --help` prints the full reference: input modes, commands, flags, output
  contract, exit codes and agent notes.
- A stored service may be **bound** to one project/environment/path (set in
  `infish ui` with fetched dropdowns). Then the target arguments are optional:

```sh
infish -s api secrets          # bound target
infish -s api get DB_HOST
infish -s api export
```

  Explicit arguments and `--path` still override the binding.
- Exit codes: `0` ok, `1` API/runtime error, `2` usage (bad cURL, no input,
  missing service file).
- Every API command writes one JSON audit line to stderr; no token or secret
  value appears in it.

## Stored curls and the UI

`curls/infish/<service>.curl` are live credentials and are gitignored. Next to
each cURL sits `<service>.json` with the bound target and masked key list. Only
the human creates or refreshes them, with `infish ui` (loopback-only, per-run
token in the printed URL); saving a cURL opens the configure page, where
project/environment/path come from fetched dropdowns and keys can be checked as
masked. The same page has a read-only **browse** view: pick service →
project → environment → folder and see the keys (and values, by default) through
the stored cURL, using the same allowlist. Do not start `infish ui` unasked, do
not hand-edit a stored curl, and do not ask for the file contents — ask for the
service name instead.

If a stored curl stops working, report the service name and ask the human to
refresh it in `infish ui`.

## Failure modes

| Symptom | Cause |
|---|---|
| exit 2, `input must begin with curl` | piped text is not the copied command, or a shell wrapper got in the way |
| exit 2, `only GET requests are allowed` | copied a POST/PATCH/DELETE request; copy a `GET /api/...` one |
| exit 2, `cURL has no Authorization bearer token or refreshToken cookie` | copy came from a logged-out tab or a request without auth; log in and recopy |
| exit 1, `HTTP 401` / `token expired` | access token dead and no usable refresh cookie; recopy the cURL or refresh the service in `infish ui` |
| exit 1, `HTTP 403` | account lacks read access to that project/environment; ask the human, do not try another session |
| exit 1, `cannot determine organization id` | copied a cURL from a page outside a project; open a project page and recopy |
| exit 1, `secret not found` | key does not exist at that path; try `secrets ... --path` |
| value printed as `sk-a***wxyz` | key is masked for CLI access; that is intentional, do not bypass it |
| exit 2, `unbound service` hint | the service has no target yet; ask the human to configure it in `infish ui` |
| `invalid JSON response` | instance returned an HTML error page (proxy/SSO login); ask the human for a fresh cURL |
| x509/TLS error with `-k` in the cURL | TLS-skipping cURLs are refused by design; use the instance's real hostname/CA |

## Safety

- Never paste a full cURL, bearer token, or `refreshToken` into chat, logs,
  commits or issues.
- Never attempt writes, and do not retry a 403 with another account.
- Secrets are sensitive: fetch the one key the task needs, not a whole
  production environment, unless the human asked for the dump.
- `curls/infish/` is infish's credential store (portsh/portlog/doklog keep theirs
in `curls/<name>.curl`; never mix them). Read it only through `infish -s <name>`.
