# infish ui — secret browser (design)

## Intent

Make `infish ui` a central read-only browser: pick a stored service, then a
project, environment and folder, and see only the secrets at that target. This
replaces the earlier rule "the UI never contacts Infisical": the UI now reads
through the same `internal/infisical` client, so the read-only allowlist, host
pinning and token handling stay identical.

## Flow

1. `GET /` — unchanged: list/add/edit/delete stored `curls/infish/<service>.curl`.
   Each row gains a **browse** link.
2. `GET /browse?service=api` — read the stored cURL, list projects (id + name).
   No project selected yet.
3. `GET /browse?service=api&project=my-project-a1b2` — list environments
   and show folders + secrets at `/`.
4. `GET /browse?service=api&project=...&env=prod&path=/apis` — show folders and
   the secret table at that path. Folder names link to their path.

Every selector is a plain `<form method="get">` with a submit button; no JS.
`values=0` hides the VALUE column (keys and metadata only). Default shows values.

## Read-only guarantee

- The UI server reads `curls/infish/<service>.curl` itself; the cURL content is
  never rendered or sent to the browser.
- All Infisical calls go through `infisical.Client`, so only the allowlisted
  `GET`s (plus the existing refresh POST) are possible.
- No mutation of Infisical state exists in any route. Write routes stay limited
  to editing the local cURL store.
- Project/env/path inputs are validated by the client (`safePathSegment`,
  `pathOrRoot`) and passed as query values; they never build arbitrary paths.

## Security

- Loopback + per-run token + Origin check unchanged. Secrets are only reachable
  with the printed token.
- `Cache-Control: no-store`, `X-Frame-Options: DENY`,
  `Content-Security-Policy: frame-ancestors 'none'`, `X-Content-Type-Options:
  nosniff` stay; add `Referrer-Policy: no-referrer` so a secret never travels in
  a Referer.
- `html/template` escapes all values; a secret containing HTML is text.
- Values live only in the response body, never in logs or the audit line.
- The audit line is still written by the client per API call, without values.

## Code placement

- `internal/ui`: a `browser` interface (`Projects`, `Environments`, `Folders`,
  `Secrets`) satisfied by `*infisical.Client`, an injectable constructor
  (`open func(curl string) (browser, error)`, default `infisical.New`) so tests
  use a fake, and the browse handler + template additions.
- `internal/infisical`: unchanged.
- `cmd/infish`: unchanged (`ui.Serve(Options)` signature stays).

## Tests

- `/browse` without a service → prompt to pick one, no API call.
- Fake browser: project list rendered; env/folder/secret selection sends the
  right project/env/path; `values=0` hides values; values HTML-escaped.
- Stored cURL never appears in any response body.
- Unauthenticated `/browse` is 401 like the rest.
- Existing CRUD tests still pass.

## Non-goals

- Editing secrets in the browser.
- Query caching or live refresh.
- Listing projects across organizations (the token carries one org).
