# infish — bound targets and masking (design)

## Intent

A stored service is bound to one target: project, environment and secret path,
picked from dropdowns fetched through its own cURL (never typed by hand). Keys
the human marks as masked are shown with a prefix/suffix mask in every CLI
output, so an agent reading through `infish` never sees the full value. The real
value stays visible in `infish ui`, which is loopback-only and token-gated.

## Config file

`curls/infish/<service>.json`, next to `<service>.curl`:

```json
{
  "project": "my-project-a1b2",
  "environment": "prod",
  "path": "/apis",
  "maskedKeys": ["DB_PASSWORD", "JWT_SECRET"]
}
```

- Same name rules and `0700`/`0600` as the cURL store; written atomically.
- Absent config = unbound service; behaviour unchanged.
- Deleting a service deletes both files.

## CLI

With `-s NAME`, the config fills whatever arguments are omitted:

```sh
infish -s api secrets                 # project/environment/path from config
infish -s api get DB_HOST             # same target, one key
infish -s api export                  # same target
infish -s api folders                 # same target
infish -s api secrets --path /chatbot # explicit flag still wins
infish -s api secrets other-proj prod # explicit args still win
```

Without a config, the current required-argument behaviour is unchanged.

Masking applies to `secrets`, `get` and `export`; `--no-values` is unaffected.

- Masking keeps a short prefix and suffix and replaces the middle with one
  asterisk per hidden character, so the masked text has the same length as the
  value: `sk-a****wxyz`.
- Up to 4 characters: all asterisks. 5-8 characters: first and last character
  visible.
- Masked keys are matched exactly, per service.
- Nothing else changes: masked values are not sent anywhere, not written to
  disk, and the audit line still has no values.
- This is prevention, not a secrecy boundary: a human can always read the value
  in the Infisical web UI or in `infish ui`.

## UI

**Add flow.** Saving a cURL (new or edited) redirects to
`/configure?service=NAME` instead of the list.

**Configure page** (`/configure?service=NAME[&project=..&env=..&path=..]`):

1. Reads the stored cURL, lists projects (dropdown).
2. Project chosen → lists environments (dropdown).
3. Environment chosen → lists folders at the current path (dropdown of `/` plus
   subfolders; choosing one navigates into it, with a `..` link back).
4. At the chosen target, lists secret keys with a **mask** checkbox each; keys
   already masked in the config are pre-checked.
5. **Save target** posts the project, environment, path and masked key list,
   returns to the list. **Clear** removes the config.

The page only uses the read-only client (`Projects`, `Environments`, `Folders`,
`Secrets`); no Infisical writes exist.

**Browse** uses the config as its default target: a configured service opens
straight at its project/environment/path. Values stay visible there (the human's
view); masked keys carry a `masked in CLI` badge. Folder and selector links keep
working as before.

**List** shows whether a service is bound and how many keys are masked, plus a
`configure` link.

## Tests

- Store: config round-trip, atomic write, invalid name, missing config,
  sanitised fields, delete.
- CLI: config fills project/env/path; explicit args and `--path` override; masked
  value rendered as `sk-a***wxyz`; short value as `***`; `export` emits the
  masked form; `--no-values` unchanged; unbound service still requires args.
- UI: configure page lists fetched projects, then envs, then folders; saving
  writes the config and checks; masked pre-check; browse starts at the bound
  target; delete removes the config; all existing tests pass.

## Non-goals

- Per-key masking for `--curl`/`--curl-file`/stdin (no service config to read).
- Hiding values from `infish ui` (that is the human's view by design).
- Server-enforced secrecy.
